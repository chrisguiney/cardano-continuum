--------------------------- MODULE PriceFeedback ---------------------------
(***************************************************************************)
(* ADA/USD as engine state: each step's net order flow moves the next     *)
(* step's price, so dip buying can lift a crashed price that an exogenous *)
(* walk would leave down.                                                  *)
(*                                                                         *)
(* README.md pins the commit modelled, maps each action to its code and   *)
(* lists the drift. The code a step runs through:                         *)
(*   Quote   internal/engine/engine.go run: Market.Advance before every   *)
(*           event, so every read at a step reads the step's price        *)
(*           (internal/engine/internal/cohort/price.go Price.Advance)     *)
(*   Orders  the step's fills at that price: internal/agenda/trade.go     *)
(*           (momentum pull, profit taking, a holder's dip buying),       *)
(*           internal/household/household.go Tranche (DCA, Dip,           *)
(*           Momentum), internal/engine/intents.go money (forced sale),   *)
(*           each added to the step's flow at submission                  *)
(*           (internal/engine/intents.go start, cohort Price.Fill)        *)
(*   Move    internal/market/price.go next: the walk's step, the pull to  *)
(*           the fundamental, the flow's saturating impact                *)
(*   Crash   internal/engine/state.go Restore of the snapshot's price     *)
(*           section (internal/engine/wire.go snapshot.Price) and replay  *)
(*           of the log tail                                              *)
(*                                                                         *)
(* Log price lp is an integer in ticks, the fundamental at Fund. A step   *)
(* moves it by a noise in -Shock..Shock (the exogenous walk, adversarial),*)
(* the pull (a tick toward Fund past KGap: a weak kappa that cannot beat *)
(* the noise alone) and the impact: the net flow over Depth, truncated    *)
(* toward zero and saturated at MaxImpact (tanh in the code).             *)
(*                                                                         *)
(* The flow rules, per step, in ADA:                                       *)
(*   DCA       +Dca                                                        *)
(*   dip       +Dip per tick under Fund (holders under water, Dip style)  *)
(*   take      -Take per tick over Fund (profit taking)                    *)
(*   momentum  +Mom or -Mom with the last move                             *)
(*   forced    -Forced in any step, or nothing (bills unpaid)              *)
(*                                                                         *)
(* Rules the unmutated model states, each broken by one Mutation:         *)
(*   1. flow moves the price ("exogenous" drops impact and pull: the old  *)
(*      walk; "no_flow" keeps only the pull);                              *)
(*   2. the population leans against the price, not only with it          *)
(*      ("momentum_only" keeps momentum and forced sales alone);          *)
(*   3. a step's orders fill at the price quoted for the step, and their  *)
(*      flow moves the next ("move_first" moves the price before the      *)
(*      step's orders fill);                                               *)
(*   4. the snapshot keeps the step's pending flow ("lossy_snapshot"      *)
(*      drops it, so a restart loses flow the chain already moved).       *)
(*                                                                         *)
(* Not modelled: currencies, exchanges' bases and spreads, the size of    *)
(* each order and which wallet places it, exchange floats running dry,    *)
(* the fundamental's trend, births and deaths.                             *)
(***************************************************************************)
EXTENDS Integers, FiniteSets

CONSTANTS
    Lo, Hi,     \* the band lp must stay in: no absorbing zero, no blow-up
    Fund,       \* the fundamental's log price
    Starts,     \* the prices a behaviour may start at: any crash or pump
    Threshold,  \* a price at or above it has recovered
    Shock,      \* the exogenous walk moves at most this many ticks a step
    KGap,       \* the pull acts past this many ticks from the fundamental
    Depth,      \* ADA of net flow per tick of impact
    MaxImpact,  \* the impact's saturation
    Dca, Dip, Take, Mom, Forced, \* the flow rules' sizes
    MaxCrashes, \* restarts in a behaviour
    Mutation    \* "none" or one rule broken (see the header)

ASSUME Starts \subseteq Lo..Hi /\ Lo <= Threshold /\ Threshold <= Hi /\ Fund \in Lo..Hi
ASSUME Shock \in Nat /\ Depth > 0 /\ MaxImpact >= 0 /\ MaxCrashes \in Nat
ASSUME Mutation \in {"none", "exogenous", "no_flow", "momentum_only", "move_first", "lossy_snapshot"}

VARIABLES
    phase,    \* "quote", "orders" or "move": where the engine is in a step
    lp,       \* log price: the realised price of the current step
    last,     \* the last move's sign, which momentum follows
    quote,    \* the price quoted for the current step
    buy,      \* engine state: ADA bought in the step so far
    sell,     \* engine state: ADA sold in the step so far
    float,    \* chain: the exchanges' float change in the step so far
    fills,    \* the prices the step's orders filled at
    crashes   \* restarts so far

vars == <<phase, lp, last, quote, buy, sell, float, fills, crashes>>

Sign(n) == IF n > 0 THEN 1 ELSE IF n < 0 THEN -1 ELSE 0
Clamp(n, b) == IF n > b THEN b ELSE IF n < -b THEN -b ELSE n
\* Integer division truncated toward zero, so buys and sales are symmetric.
Div(n, d) == IF n >= 0 THEN n \div d ELSE -((-n) \div d)

Pull(p) ==
    IF Mutation \in {"exogenous", "momentum_only"} THEN 0
    ELSE IF p > Fund + KGap THEN -1 ELSE IF p < Fund - KGap THEN 1 ELSE 0

Impact(net) ==
    IF Mutation \in {"exogenous", "no_flow"} THEN 0
    ELSE Clamp(Div(net, Depth), MaxImpact)

\* The step's orders at price p after a last move m, with or without a
\* forced sale: the ADA they buy and sell.
Leans == Mutation # "momentum_only"
Buys(p, m) ==
    (IF Leans THEN Dca + Dip * (IF p < Fund THEN Fund - p ELSE 0) ELSE 0)
    + (IF m > 0 THEN Mom ELSE 0)
Sells(p, m, f) ==
    (IF Leans THEN Take * (IF p > Fund THEN p - Fund ELSE 0) ELSE 0)
    + (IF m < 0 THEN Mom ELSE 0) + f

Init ==
    /\ phase = "quote"
    /\ lp \in Starts
    /\ last = 0
    /\ quote = lp
    /\ buy = 0 /\ sell = 0 /\ float = 0
    /\ fills = {}
    /\ crashes = 0

\* Market.Advance has run: reads at this step read lp. Under "move_first"
\* the quote is taken, then the price moves before the orders fill.
Quote ==
    /\ phase = "quote"
    /\ quote' = lp
    /\ phase' = IF Mutation = "move_first" THEN "move" ELSE "orders"
    /\ UNCHANGED <<lp, last, buy, sell, float, fills, crashes>>

\* Every order of the step fills at the current price and adds to the
\* step's flow; the exchanges' float pays the buys and takes the sales.
Orders ==
    /\ phase = "orders"
    /\ \E f \in {0, Forced} :
        LET b == Buys(lp, last)
            s == Sells(lp, last, f)
        IN /\ buy' = buy + b
           /\ sell' = sell + s
           /\ float' = float - b + s
           /\ fills' = fills \cup (IF b + s > 0 THEN {lp} ELSE {})
    /\ phase' = IF Mutation = "move_first" THEN "quote" ELSE "move"
    /\ UNCHANGED <<lp, last, quote, crashes>>

\* market price.next: the walk's tick, the pull and the step's flow make
\* the next step's price; the flow starts again.
Move ==
    /\ phase = "move"
    /\ \E n \in -Shock..Shock :
        LET d == n + Pull(lp) + Impact(buy - sell)
        IN /\ lp' = lp + d
           /\ last' = Sign(d)
    /\ buy' = 0 /\ sell' = 0 /\ float' = 0 /\ fills' = {}
    /\ phase' = IF Mutation = "move_first" THEN "orders" ELSE "quote"
    /\ UNCHANGED <<quote, crashes>>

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
    /\ UNCHANGED <<phase, lp, last, quote, float, fills>>

Engine == Quote \/ Orders \/ Move

Next == Engine \/ Crash

Spec == Init /\ [][Next]_vars

\* The engine keeps stepping; the noise stays adversarial.
FairSpec == Spec /\ WF_vars(Engine)

TypeOK ==
    /\ phase \in {"quote", "orders", "move"}
    /\ lp \in Int /\ quote \in Int
    /\ last \in {-1, 0, 1}
    /\ buy \in Nat /\ sell \in Nat /\ float \in Int
    /\ fills \subseteq Int
    /\ crashes \in 0..MaxCrashes

\* The price stays in the band: it is never absorbed at zero (Lo) nor runs
\* away (Hi), with no floor or cap in the rules.
Bounded == lp \in Lo..Hi

\* Every order of a step filled at the price quoted for the step.
NoLookAhead == fills \subseteq {quote}

\* ADA bought = ADA sold + the exchanges' float change, step by step: the
\* flow the next price applies is the flow the chain moved.
FlowConserved == buy = sell - float

\* From any crashed price, however it got there, the price recovers to
\* Threshold.
Recovers == [](lp < Threshold => <>(lp >= Threshold))

\* Keeps an exogenous walk's state space finite in its liveness config; a
\* behaviour stuck at the band's floor is still a counterexample.
InBand == lp \in Lo..Hi
=============================================================================
