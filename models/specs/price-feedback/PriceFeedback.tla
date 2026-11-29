--------------------------- MODULE PriceFeedback ---------------------------
(***************************************************************************)
(* ADA/USD as engine state: each step's net order flow, less its moving    *)
(* average (the baseline), moves the next step's price against a book as   *)
(* deep as the active wallets make it, so dip buying can lift a crashed    *)
(* price that an exogenous walk would leave down, while a standing net     *)
(* buy does not ratchet it.                                                *)
(*                                                                         *)
(* README.md pins the commit modelled, maps each action to its code and    *)
(* lists the drift. The code a step runs through:                          *)
(*   Quote   internal/engine/engine.go run: Price.Advance before every     *)
(*           event, so every read at a step reads the step's price         *)
(*           (internal/engine/internal/cohort/price.go Price.Advance,      *)
(*           the active wallets setting the depth)                         *)
(*   Orders  the step's fills at that price: internal/agenda/trade.go      *)
(*           (a holder buys under the moving average, a trader chases      *)
(*           the trend, profit taking), internal/household/household.go    *)
(*           Tranche and Accrue (Dip, DCA, Momentum), internal/engine/     *)
(*           intents.go money (forced sale), each added to the step's      *)
(*           flow at submission (internal/engine/intents.go start,         *)
(*           cohort Price.Fill)                                            *)
(*   Move    internal/market/price.go next: the walk's step, the pull to   *)
(*           the fundamental, the excess flow's saturating impact, the     *)
(*           baseline's moving average                                     *)
(*   Jump    internal/market/curve.go step: a scheduled shock              *)
(*           (markets.ada.shocks) or a jump of the walk                    *)
(*   Crash   internal/engine/state.go Restore of the snapshot's price      *)
(*           section (internal/engine/wire.go snapshot.Price) and replay   *)
(*           of the log tail                                               *)
(*                                                                         *)
(* Log price lp is an integer in ticks, the fundamental at Fund. A step    *)
(* moves it by a noise in -Shock..Shock (the exogenous walk, adversarial   *)
(* in MaxNoise steps), the pull (Kappa ticks toward Fund past KGap) and    *)
(* the impact: the excess of the net flow over the baseline, over the      *)
(* depth WalletDepth * w, truncated toward zero and clamped at MaxImpact;  *)
(* the flow itself saturates at Sat per wallet before the baseline         *)
(* averages it (tanh in the code).                                         *)
(*                                                                         *)
(* The flow rules, per wallet per step, in ADA, times the w wallets:       *)
(*   DCA       +Dca                                                        *)
(*   dip       +Dip per tick under Fund (holders, the Dip style)           *)
(*   take      -Take per tick over Fund (profit taking)                    *)
(*   momentum  +Mom or -Mom with the last move                             *)
(*   forced    -Forced in a step that spends one of MaxNoise (bills)       *)
(*                                                                         *)
(* Rules the unmutated model states, each broken by one Mutation:          *)
(*   1. flow moves the price ("exogenous" drops impact and pull: the old   *)
(*      walk; "no_flow" keeps only the pull);                              *)
(*   2. the population leans against the price, not only with it           *)
(*      ("momentum_only" keeps momentum and forced sales alone);           *)
(*   3. a step's orders fill at the price quoted for the step, and their   *)
(*      flow moves the next ("move_first" moves the price before the       *)
(*      step's orders fill);                                               *)
(*   4. the snapshot keeps the step's pending flow ("lossy_snapshot"       *)
(*      drops it, so a restart loses flow the chain already moved);        *)
(*   5. only flow above or below the baseline moves the price ("raw_flow"  *)
(*      moves it by the whole flow, so the standing DCA buy ratchets it).  *)
(* A baseline that adapts within a crash (Lag small) is a constant, not a  *)
(* mutation: it takes the dip buying as normal before it has lifted the    *)
(* price (PriceFeedbackFastBaselineBug).                                   *)
(*                                                                         *)
(* Not modelled: currencies, exchanges' bases and spreads, the size of     *)
(* each order and which wallet places it, exchange floats running dry,     *)
(* the moving average the dip buyers read (the fundamental stands in),     *)
(* the fundamental's trend, births and deaths.                             *)
(***************************************************************************)
EXTENDS Integers, FiniteSets

CONSTANTS
    Lo, Hi,     \* the band lp must stay in: no absorbing zero, no blow-up
    Fund,       \* the fundamental's log price
    Starts,     \* the prices a behaviour may start at, its flow the baseline
    Jumps,      \* the prices one exogenous jump may land the price at
    MaxJumps,   \* exogenous jumps in a behaviour
    Tol,        \* a price within Tol ticks under its level before a jump has recovered
    Shock,      \* the exogenous walk moves at most this many ticks a step
    MaxNoise,   \* steps in a behaviour whose noise is not zero
    Kappa,      \* ticks a step the pull moves the price, past KGap
    KGap,       \* the pull acts past this many ticks from the fundamental
    Within,     \* steps after a jump the price has to recover in
    Wallets,    \* the population sizes a behaviour may run at
    WalletDepth,\* ADA of excess flow per wallet per tick of impact
    Lag,        \* the baseline takes 1/Lag of the excess a step
    MaxImpact,  \* the most a step's excess flow moves the price
    Sat,        \* ADA per wallet a step's net flow saturates at
    Dca, Dip, Take, Mom, Forced, \* the flow rules' sizes
    MaxCrashes, \* restarts in a behaviour
    Mutation    \* "none" or one rule broken (see the header)

ASSUME Starts \subseteq Lo..Hi /\ Jumps \subseteq Lo..Hi /\ MaxJumps \in Nat /\ Tol \in Nat /\ Fund \in Lo..Hi
ASSUME Shock \in Nat /\ MaxNoise \in Nat /\ Kappa \in Nat /\ Within \in Nat /\ WalletDepth > 0 /\ MaxImpact >= 0 /\ Sat > 0 /\ MaxCrashes \in Nat
ASSUME Wallets \subseteq Nat \ {0} /\ Lag \in Nat \ {0}
ASSUME Mutation \in {"none", "exogenous", "no_flow", "momentum_only", "move_first",
                     "lossy_snapshot", "raw_flow"}

VARIABLES
    w,        \* the active wallets: the population, fixed in a behaviour
    phase,    \* "quote", "orders" or "move": where the engine is in a step
    lp,       \* log price: the realised price of the current step
    last,     \* the last move's sign, which momentum follows
    quote,    \* the price quoted for the current step
    buy,      \* engine state: ADA bought in the step so far
    sell,     \* engine state: ADA sold in the step so far
    acc,      \* engine state: the baseline's accumulator, Lag times the baseline
    float,    \* chain: the exchanges' float change in the step so far
    fills,    \* the prices the step's orders filled at
    crashes,  \* restarts so far
    jumps,    \* exogenous jumps so far
    noise,    \* steps so far whose noise was not zero
    pre,      \* the price before the last jump
    since,    \* steps since the last jump, up to Within + 1
    back      \* the price has been back within Tol of pre since the last jump

vars == <<w, phase, lp, last, quote, buy, sell, acc, float, fills, crashes, jumps, noise, pre, since, back>>

Sign(n) == IF n > 0 THEN 1 ELSE IF n < 0 THEN -1 ELSE 0
Clamp(n, b) == IF n > b THEN b ELSE IF n < -b THEN -b ELSE n
\* Integer division truncated toward zero, so buys and sales are symmetric.
Div(n, d) == IF n >= 0 THEN n \div d ELSE -((-n) \div d)

Pull(p) ==
    IF Mutation \in {"exogenous", "momentum_only"} THEN 0
    ELSE IF p > Fund + KGap THEN -Kappa ELSE IF p < Fund - KGap THEN Kappa ELSE 0

\* The book is WalletDepth per active wallet deep, so every rule, scaled
\* by w, moves the price alike at any population.
Depth == WalletDepth * w

\* A step's net flow as the book takes it: saturated at Sat per wallet
\* (depth * tanh(flow / depth) in the code), so one huge order counts as
\* no more than a full book.
Q(net) == Clamp(net, Sat * w)

\* The baseline after a step: a moving average of the saturated flow that
\* keeps (Lag-1)/Lag of itself a step, as price.go next's base += a (q -
\* base). acc holds Lag times it: integer division of the average itself,
\* base + Div(q - base, Lag), would stop short of any flow within Lag of
\* it, so the baseline would never absorb a small lasting flow. Averaging
\* the saturated flow, not the raw one, is what keeps a huge order's echo
\* from moving the price by more than the order did. "raw_flow" has no
\* baseline.
NextAcc(net) == acc - Div(acc, Lag) + Q(net)
NextBase(net) == IF Mutation = "raw_flow" THEN 0 ELSE Div(NextAcc(net), Lag)

\* The impact of the saturated flow's excess over the new baseline, at
\* most MaxImpact (the code's linear impact of q - base is at most twice
\* impact).
Impact(net) ==
    IF Mutation \in {"exogenous", "no_flow"} THEN 0
    ELSE Clamp(Div(Q(net) - NextBase(net), Depth), MaxImpact)

\* The shocks are adversarial in any MaxNoise steps and absent in the rest:
\* a step's noise, and a forced sale, each spend one. The walk's noise has
\* mean zero and bills are not unpaid every step, so neither pushes one way
\* forever, and a flow that leans against the price only until the
\* baseline absorbs it would lose to an adversary that never tires. The
\* market is calm until the first jump, so the crash lands on a settled
\* price whose flow the baseline already holds.
Calm == jumps = 0 \/ noise >= MaxNoise
Noise == IF Calm THEN {0} ELSE -Shock..Shock
Forcing == IF Calm THEN {0} ELSE {0, Forced}

\* The step's orders at price p after a last move m, with or without a
\* forced sale: the ADA they buy and sell, per wallet times the wallets.
Leans == Mutation # "momentum_only"
Buys(p, m) == w * (
    (IF Leans THEN Dca + Dip * (IF p < Fund THEN Fund - p ELSE 0) ELSE 0)
    + (IF m > 0 THEN Mom ELSE 0))
Sells(p, m, f) == w * (
    (IF Leans THEN Take * (IF p > Fund THEN p - Fund ELSE 0) ELSE 0)
    + (IF m < 0 THEN Mom ELSE 0) + f)

Init ==
    /\ w \in Wallets
    /\ phase = "quote"
    /\ lp \in Starts
    /\ last = 0
    /\ quote = lp
    /\ buy = 0 /\ sell = 0 /\ float = 0
    /\ acc = Lag * Q(w * Dca)
    /\ fills = {}
    /\ crashes = 0
    /\ jumps = 0
    /\ noise = 0
    /\ pre = lp
    /\ since = 0
    /\ back = TRUE

\* Market.Advance has run: reads at this step read lp. Under "move_first"
\* the quote is taken, then the price moves before the orders fill.
Quote ==
    /\ phase = "quote"
    /\ quote' = lp
    /\ phase' = IF Mutation = "move_first" THEN "move" ELSE "orders"
    /\ UNCHANGED <<w, lp, last, buy, sell, acc, float, fills, crashes, jumps, noise, pre, since, back>>

\* Every order of the step fills at the current price and adds to the
\* step's flow; the exchanges' float pays the buys and takes the sales.
Orders ==
    /\ phase = "orders"
    /\ \E f \in Forcing :
        LET b == Buys(lp, last)
            s == Sells(lp, last, f)
        IN /\ buy' = buy + b
           /\ sell' = sell + s
           /\ float' = float - b + s
           /\ fills' = fills \cup (IF b + s > 0 THEN {lp} ELSE {})
           /\ noise' = IF f = 0 THEN noise ELSE noise + 1
    /\ phase' = IF Mutation = "move_first" THEN "quote" ELSE "move"
    /\ UNCHANGED <<w, lp, last, quote, acc, crashes, jumps, pre, since, back>>

\* market price.next: the walk's tick, the pull and the step's excess flow
\* make the next step's price; the baseline averages the flow in and the
\* flow starts again.
Step(d) ==
    /\ lp' = lp + d
    /\ last' = Sign(d)
    /\ acc' = NextAcc(buy - sell)
    /\ buy' = 0 /\ sell' = 0 /\ float' = 0 /\ fills' = {}
    /\ phase' = IF Mutation = "move_first" THEN "orders" ELSE "quote"
    /\ UNCHANGED <<w, quote, crashes>>

Move ==
    /\ phase = "move"
    /\ \E n \in Noise :
        /\ Step(n + Pull(lp) + Impact(buy - sell))
        /\ noise' = IF n = 0 THEN noise ELSE noise + 1
    /\ since' = IF since > Within THEN since ELSE since + 1
    /\ back' = (back \/ lp' >= pre - Tol)
    /\ UNCHANGED <<jumps, pre>>

\* A jump of the exogenous walk (a crash, a pump, markets.ada.shocks) in
\* place of a step's noise: the step lands the price anywhere in Jumps,
\* the step's pull and impact included, and the baseline averages the
\* step's flow in as in any step.
Jump ==
    /\ phase = "move"
    /\ jumps < MaxJumps
    /\ \E to \in Jumps : Step(to - lp)
    /\ jumps' = jumps + 1
    /\ pre' = lp
    /\ since' = 0
    /\ back' = (lp' >= lp - Tol)
    /\ UNCHANGED noise

\* A restart restores the snapshot and replays the log tail, which
\* reproduces the engine's state exactly when the snapshot is whole: so it
\* is the state round-tripped through Save and Load. The chain's float is
\* not engine state and survives. "lossy_snapshot" saves no pending flow.
Crash ==
    /\ crashes < MaxCrashes
    /\ crashes' = crashes + 1
    /\ IF Mutation = "lossy_snapshot"
       THEN buy' = 0 /\ sell' = 0
       ELSE UNCHANGED <<buy, sell>>
    /\ UNCHANGED <<w, phase, lp, last, quote, acc, float, fills, jumps, noise, pre, since, back>>

Engine == Quote \/ Orders \/ Move \/ Jump

Next == Engine \/ Crash

Spec == Init /\ [][Next]_vars

\* The engine keeps stepping; the noise stays adversarial while its budget
\* lasts.
FairSpec == Spec /\ WF_vars(Engine)

TypeOK ==
    /\ w \in Wallets
    /\ phase \in {"quote", "orders", "move"}
    /\ lp \in Int /\ quote \in Int
    /\ last \in {-1, 0, 1}
    /\ buy \in Nat /\ sell \in Nat /\ float \in Int
    /\ acc \in Int
    /\ fills \subseteq Int
    /\ crashes \in 0..MaxCrashes
    /\ jumps \in 0..MaxJumps
    /\ noise \in 0..MaxNoise
    /\ pre \in Int
    /\ since \in 0..Within + 1
    /\ back \in BOOLEAN

\* The price stays in the band: it is never absorbed at zero (Lo) nor runs
\* away (Hi), with no floor or cap in the rules.
Bounded == lp \in Lo..Hi

\* Every order of a step filled at the price quoted for the step.
NoLookAhead == fills \subseteq {quote}

\* ADA bought = ADA sold + the exchanges' float change, step by step: the
\* flow the next price applies is the flow the chain moved.
FlowConserved == buy = sell - float

\* A crash is recovered within Within steps, back to within Tol of the
\* price before it: the flow recovers a crash quickly, not only
\* eventually. The level is the price before the crash, not the
\* fundamental: the baseline has taken the flow at that level as normal,
\* so the flow lifts the price back to where it was, and only the pull
\* moves that level to the fundamental.
QuickRecovery == back \/ since <= Within

\* Every crash is recovered, back to within Tol of the price before it.
Recovers == [](~back => <>back)

=============================================================================
