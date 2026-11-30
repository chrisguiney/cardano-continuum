--------------------------- MODULE PriceFeedback ---------------------------
(***************************************************************************)
(* ADA/USD as engine state, a dealer market: each step's excess demand,    *)
(* the ADA the wallets wanted to buy less what they wanted to sell less a  *)
(* supply stream from outside, moves the next step's price against a book  *)
(* as deep as the active wallets make it. The supply restocks the          *)
(* exchanges' floats, which pay the buys out; a buy the floats cannot pay  *)
(* is refused but still heard. So dip buying can lift a crashed price that *)
(* an exogenous walk would leave down, while a standing net buy the supply *)
(* matches does not ratchet it.                                            *)
(*                                                                         *)
(* README.md pins the commit modelled, maps each action to its code and    *)
(* lists the drift. The code a step runs through:                          *)
(*   Quote    internal/engine/engine.go run: Price.Advance before every    *)
(*            event, so every read at a step reads the step's price        *)
(*            (internal/engine/internal/cohort/price.go Price.Advance,     *)
(*            the active wallets setting the depth and the supply)         *)
(*   Orders   the step's orders at that price: internal/agenda/trade.go    *)
(*            (a holder buys under the moving average, a trader chases     *)
(*            the trend, profit taking, a trader's panic; agenda.go Decide *)
(*            boosts them by internal/market/excite.go's heat), internal/  *)
(*            household/household.go                                       *)
(*            Tranche and Accrue (Dip, DCA, Momentum), internal/engine/    *)
(*            intents.go money (forced sale); each heard when decided      *)
(*            (internal/engine/intents.go intend and trade, cohort         *)
(*            Price.Want) and paid out of the floats if they can           *)
(*            (internal/engine/internal/intent/choose.go prepareTrade)     *)
(*   Restock  internal/engine/internal/restock/restock.go Round: the       *)
(*            supply into the floats and a pull of the floats toward       *)
(*            their target                                                 *)
(*   Move     internal/market/price.go next: the walk's step, the pull to  *)
(*            the fundamental, the excess demand's saturating impact       *)
(*   Jump     internal/market/curve.go step: a scheduled shock             *)
(*            (markets.ada.shocks) or a jump of the walk                   *)
(*   Crash    internal/engine/state.go Restore of the snapshot's price     *)
(*            section (internal/engine/wire.go snapshot.Price) and replay  *)
(*            of the log tail                                              *)
(*                                                                         *)
(* Log price lp is an integer in ticks, the fundamental at Fund. A step    *)
(* moves it by a noise in -Shock..Shock (the exogenous walk, adversarial   *)
(* in MaxNoise steps; a busy step of the trading clock reaches Busy ticks *)
(* and spends its square in Shock steps of that budget), the pull (Kappa  *)
(* ticks toward Fund past KGap) and                                        *)
(* the impact: the excess demand, saturated at Sat per wallet (tanh in the *)
(* code), over the depth WalletDepth * w, truncated toward zero and        *)
(* clamped at MaxImpact.                                                   *)
(*                                                                         *)
(* The book thins in turmoil (profile.Depth): a move of more than ThinAt   *)
(* ticks leaves the next step's book thin, which moves that step's noise   *)
(* and the excess demand over the depth ThinNum/ThinDen times as far (the  *)
(* code's 1/d, never past 1/dmin), the saturation still capping the        *)
(* impact; a jump meets no book. A quiet move refills it: the code's       *)
(* recent sd remembers about a step.                                       *)
(*                                                                         *)
(* Trades draw trades (profile.Excite): the agendas' flow on a side, a     *)
(* trader's or a holder's but not a household's DCA or forced sale, is     *)
(* ExHot/ExDen times as large in a step after that side's agendas traded,  *)
(* ExDen/ExDen after only the other side's did (the branching matrix's     *)
(* cross term), and ExCold/ExDen after neither did: the heat their trades  *)
(* left lifts the scores, and keep_rate's background, (I - n) mu, holds a  *)
(* side no trade has heated below its rate. ExHot = ExCold = ExDen is no   *)
(* excitation, and the heat then stays cold.                               *)
(*                                                                         *)
(* The flow rules, per wallet per step, in ADA, times the w wallets:       *)
(*   DCA       +Dca                                                        *)
(*   dip       +Dip per tick under Fund (holders, the Dip style)           *)
(*   take      -Take per tick over Fund (profit taking)                    *)
(*   momentum  +Mom or -Mom with the last move                             *)
(*   forced    -Forced in a step that spends one of MaxNoise (bills)       *)
(*   supply    S0 + Eta per tick over Fund, at least zero                  *)
(*   panic     -Panic for each class of Thresholds the fall over the last  *)
(*             Window moves reaches, once until the class re-arms when its *)
(*             trigger clears (internal/market alarm.go, fall.go)          *)
(* S0 = Dca makes the start, at Fund, the resting price (Rests).           *)
(*                                                                         *)
(* Rules the unmutated model states, each broken by one Mutation:          *)
(*   1. flow moves the price ("exogenous" drops impact and pull: the old   *)
(*      walk; "no_flow" keeps only the pull);                              *)
(*   2. the population and the supply lean against the price, not only    *)
(*      with it ("momentum_only" keeps momentum and forced sales alone);   *)
(*   3. a step's orders are quoted the price of the step, and their flow   *)
(*      moves the next ("move_first" moves the price before the step's     *)
(*      orders);                                                           *)
(*   4. the snapshot keeps the step's pending flow ("lossy_snapshot"       *)
(*      drops it, so a restart loses flow the chain already moved);        *)
(*   5. a class of traders panics once per episode ("no_refractory" lets   *)
(*      it panic every step its trigger holds);                            *)
(*   6. a thin book has a floor, dmin ("no_floor" thins it again by        *)
(*      ThinNum/ThinDen every turbulent step, to a share near zero).       *)
(* A market with no supply stream (S0 = 0) is a constant, not a mutation:  *)
(* the standing DCA buy then ratchets the price out of the band            *)
(* (PriceFeedbackRawFlowBug).                                              *)
(*                                                                         *)
(* Not modelled: currencies, exchanges' bases and spreads, the size of     *)
(* each order and which wallet places it, the separate exchanges (one      *)
(* float stands for them all), the moving average the dip buyers read      *)
(* (the fundamental stands in), the fundamental's trend and news, births   *)
(* and deaths, the panic's refractory time (a class re-arms as soon as its *)
(* trigger clears) and its threshold in volatilities (a class's threshold  *)
(* is in ticks).                                                           *)
(***************************************************************************)
EXTENDS Integers, FiniteSets, Sequences

CONSTANTS
    Lo, Hi,     \* the band lp must stay in: no absorbing zero, no blow-up
    Fund,       \* the fundamental's log price
    Starts,     \* the prices a behaviour may start at
    Jumps,      \* the prices one exogenous jump may land the price at
    MaxJumps,   \* exogenous jumps in a behaviour
    Tol,        \* a price within Tol ticks under its level before a jump has recovered
    Shock,      \* the exogenous walk moves at most this many ticks a step
    Busy,       \* ...or this many on a busy step of the trading clock (Shock: no clock)
    MaxNoise,   \* steps in a behaviour whose noise is not zero
    Kappa,      \* ticks a step the pull moves the price, past KGap
    KGap,       \* the pull acts past this many ticks from the fundamental
    Within,     \* steps after a jump the price has to recover in
    Wallets,    \* the population sizes a behaviour may run at
    WalletDepth,\* ADA of excess demand per wallet per tick of impact
    MaxImpact,  \* the most a step's excess demand moves the price
    Sat,        \* ADA per wallet a step's excess demand saturates at
    Dca, Dip, Take, Mom, Forced, \* the flow rules' sizes
    S0, Eta,    \* the supply per wallet at Fund, and per tick over it
    Target,     \* ADA per wallet the floats are pulled toward
    RhoLag,     \* a restock moves the floats 1/RhoLag of the way to Target
    MaxCrashes, \* restarts in a behaviour
    Thresholds, \* the falls, in ticks over Window steps, the traders panic at: one class each
    Window,     \* the steps the panic measures a fall over
    Panic,      \* ADA per wallet a class of traders sells when it panics
    ThinAt,     \* a move of more ticks than this thins the next step's book
    ThinNum, ThinDen, \* a thin book moves a step ThinNum/ThinDen as far: 1/dmin
    ExHot, ExCold, ExDen, \* an agenda side's flow is ExHot/ExDen as large after it traded, ExCold/ExDen after it did not
    Mutation    \* "none" or one rule broken (see the header)

ASSUME Starts \subseteq Lo..Hi /\ Jumps \subseteq Lo..Hi /\ MaxJumps \in Nat /\ Tol \in Nat /\ Fund \in Lo..Hi
ASSUME Shock \in Nat /\ MaxNoise \in Nat /\ Kappa \in Nat /\ Within \in Nat /\ WalletDepth > 0 /\ MaxImpact >= 0 /\ Sat > 0 /\ MaxCrashes \in Nat
ASSUME Wallets \subseteq Nat \ {0} /\ S0 \in Nat /\ Eta \in Nat /\ Target \in Nat /\ RhoLag \in Nat \ {0}
ASSUME Thresholds \subseteq Nat \ {0} /\ Panic \in Nat /\ Window \in Nat \ {0}
ASSUME Busy \in Nat /\ Busy >= Shock /\ (Busy = Shock \/ Shock > 0)
ASSUME ThinAt \in Nat /\ ThinNum \in Nat \ {0} /\ ThinDen \in Nat \ {0} /\ ThinNum >= ThinDen
ASSUME ExHot \in Nat /\ ExCold \in Nat /\ ExDen \in Nat \ {0} /\ ExCold <= ExDen /\ ExDen <= ExHot
ASSUME Mutation \in {"none", "exogenous", "no_flow", "momentum_only", "move_first", "lossy_snapshot", "no_refractory", "no_floor"}

VARIABLES
    w,        \* the active wallets: the population, fixed in a behaviour
    phase,    \* "quote", "orders", "restock" or "move": where the engine is in a step
    lp,       \* log price: the realised price of the current step
    last,     \* the last move's sign, which momentum follows
    quote,    \* the price quoted for the current step
    buy,      \* engine state: ADA wanted to buy in the step so far
    sell,     \* engine state: ADA wanted to sell in the step so far
    paid,     \* engine state: ADA the floats paid out to the step's buys
    floats,   \* chain: the ADA the exchanges' floats hold
    float,    \* chain: the floats' change in the step so far
    stocked,  \* chain: the ADA the step's restock moved into the floats
    fills,    \* the prices the step's orders were quoted
    crashes,  \* restarts so far
    jumps,    \* exogenous jumps so far
    noise,    \* steps so far whose noise was not zero
    pre,      \* the price before the last jump
    since,    \* steps since the last jump, up to Within + 1
    back,     \* the price has been back within Tol of pre since the last jump
    moves,    \* engine state: the last Window moves, oldest first (market State.Recent)
    fall,     \* engine state: the ticks the price fell over them, 0 for a rise
    fired,    \* engine state: the threshold classes that panicked and have not re-armed
    sold,     \* the panics of each class since it last re-armed
    thin,     \* engine state: how many times the book is thinned (market State.Swing)
    hotB,     \* engine state: the buys' heat, 2 if the agendas bought in the step before,
              \* 1 if only sold, 0 if neither (market State.Excite)
    hotS      \* engine state: the sales' heat, 2 if they sold, 1 if only bought, 0 if neither

vars == <<w, phase, lp, last, quote, buy, sell, paid, floats, float, stocked, fills, crashes, jumps, noise, pre, since, back, moves, fall, fired, sold, thin, hotB, hotS>>

Sign(n) == IF n > 0 THEN 1 ELSE IF n < 0 THEN -1 ELSE 0
Clamp(n, b) == IF n > b THEN b ELSE IF n < -b THEN -b ELSE n
Max(a, b) == IF a > b THEN a ELSE b
Min(a, b) == IF a < b THEN a ELSE b
\* Integer division truncated toward zero, so buys and sales are symmetric.
Div(n, d) == IF n >= 0 THEN n \div d ELSE -((-n) \div d)
Abs(n) == IF n < 0 THEN -n ELSE n

\* The book thins once, to its floor; with "no_floor" it thins again every
\* turbulent step, MaxThin times standing for a share near zero.
MaxThin == IF Mutation = "no_floor" THEN 8 ELSE 1

\* n moved through a book thinned thin times: ThinNum/ThinDen as far each.
Thinned(n) == Div(n * ThinNum ^ thin, ThinDen ^ thin)

RECURSIVE SumSeq(_)
SumSeq(ms) == IF ms = <<>> THEN 0 ELSE Head(ms) + SumSeq(Tail(ms))

Pull(p) ==
    IF Mutation \in {"exogenous", "momentum_only"} THEN 0
    ELSE IF p > Fund + KGap THEN -Kappa ELSE IF p < Fund - KGap THEN Kappa ELSE 0

\* The book is WalletDepth per active wallet deep, so every rule, scaled
\* by w, moves the price alike at any population.
Depth == WalletDepth * w

\* The supply stream at price p: S0 per wallet at the fundamental, Eta
\* more per tick over it (exp(eta (ln P - ln F)) in the code, linear here),
\* never negative. It scales with the wallets, so a population trading as
\* before rests at the same price at any size.
Leans == Mutation # "momentum_only"
Supply(p) == IF Leans THEN w * Max(0, S0 + Eta * (p - Fund)) ELSE 0

\* A step's excess demand as the book takes it: saturated at Sat per
\* wallet (depth * tanh(excess / depth) in the code), so one huge order
\* counts as no more than a full book.
Q(e) == Clamp(e, Sat * w)

\* The impact of the excess demand at price p, at most MaxImpact.
Impact(p) ==
    IF Mutation \in {"exogenous", "no_flow"} THEN 0
    ELSE Clamp(Div(Thinned(Q(buy - sell - Supply(p))), Depth), MaxImpact)

\* The shocks are adversarial in any MaxNoise steps and absent in the rest:
\* a step's noise, and a forced sale, each spend one. The walk's noise has
\* mean zero and bills are not unpaid every step, so neither pushes one way
\* forever. The market is calm until the first jump, so the crash lands on
\* a price at rest.
\* The trading clock (markets.ada.activity) moves variance between steps
\* without adding any: a busy step's noise may reach Busy ticks, and
\* spends its variance in steps of Shock's, ceil(n^2 / Shock^2) of the
\* budget, so the clock can bunch the noise into fewer, bigger steps but
\* not add to it. At Busy = Shock every step costs one, as without it.
Cost(n) == IF n = 0 THEN 0 ELSE IF Abs(n) <= Shock THEN 1 ELSE (n * n + Shock * Shock - 1) \div (Shock * Shock)
Calm == jumps = 0 \/ noise >= MaxNoise
Noise == IF Calm THEN {0} ELSE {n \in -Busy..Busy : noise + Cost(n) <= MaxNoise}
Forcing == IF Calm THEN {0} ELSE {0, Forced}

\* The step's orders at price p after a last move m, with or without a
\* forced sale: the ADA they want to buy and sell, per wallet times the
\* wallets. The agendas' part, dip buying, profit taking and momentum,
\* is apart from the households' DCA and forced sales: only it is
\* excited.
AgendaBuys(p, m) == w * (
    (IF Leans THEN Dip * (IF p < Fund THEN Fund - p ELSE 0) ELSE 0)
    + (IF m > 0 THEN Mom ELSE 0))
AgendaSells(p, m) == w * (
    (IF Leans THEN Take * (IF p > Fund THEN p - Fund ELSE 0) ELSE 0)
    + (IF m < 0 THEN Mom ELSE 0))
Buys(p, m) == w * (IF Leans THEN Dca ELSE 0) + AgendaBuys(p, m)
Sells(p, m, f) == AgendaSells(p, m) + w * f

\* Excitation (market Price.Boost): an agenda flow a of a side heated or
\* not by its trades in the step before. Excites is FALSE without one,
\* and the heat then never changes, so a config without excitation has
\* the states it had.
Excites == ExHot # ExDen \/ ExCold # ExDen
Boost(a, heat) == Div(a * (CASE heat = 2 -> ExHot [] heat = 1 -> ExDen [] OTHER -> ExCold), ExDen)
Heat(own, other) == IF ~Excites THEN 0 ELSE IF own > 0 THEN 2 ELSE IF other > 0 THEN 1 ELSE 0

\* The threshold classes that panic this step: triggered by the fall over
\* the window and armed. Each fires once and re-arms only once its trigger
\* has cleared, so it panics once per episode; "no_refractory" lets a
\* triggered class panic every step.
Panicking == {k \in Thresholds : k <= fall /\ (Mutation = "no_refractory" \/ k \notin fired)}

\* The phase after the restock: the move, or under "move_first" the next
\* quote, the move having come first.
AfterRestock == IF Mutation = "move_first" THEN "quote" ELSE "move"

Init ==
    /\ w \in Wallets
    /\ phase = "quote"
    /\ lp \in Starts
    /\ last = 0
    /\ quote = lp
    /\ buy = 0 /\ sell = 0 /\ paid = 0
    /\ floats = w * Target /\ float = 0 /\ stocked = 0
    /\ fills = {}
    /\ crashes = 0
    /\ jumps = 0
    /\ noise = 0
    /\ pre = lp
    /\ since = 0
    /\ back = TRUE
    /\ moves = <<>>
    /\ fall = 0
    /\ fired = {}
    /\ sold = [k \in Thresholds |-> 0]
    /\ thin = 0
    /\ hotB = 0 /\ hotS = 0

\* Market.Advance has run: reads at this step read lp. Under "move_first"
\* the quote is taken, then the price moves before the orders.
Quote ==
    /\ phase = "quote"
    /\ quote' = lp
    /\ phase' = IF Mutation = "move_first" THEN "move" ELSE "orders"
    /\ UNCHANGED <<w, lp, last, buy, sell, paid, floats, float, stocked, fills, crashes, jumps, noise, pre, since, back, moves, fall, fired, sold, thin, hotB, hotS>>

\* Every order of the step is quoted the current price and heard; the
\* floats take the sales and pay what they can of the buys, and a buy they
\* cannot pay is refused, still heard. The panicking classes sell Panic a
\* wallet each and fire. The agendas' part of each side, a trader's panic
\* included, is boosted by the heat their trades left the step before,
\* and heats the step after if it is not nothing.
Orders ==
    /\ phase = "orders"
    /\ fired' = fired \cup Panicking
    /\ sold' = [k \in Thresholds |-> sold[k] + (IF k \in Panicking THEN 1 ELSE 0)]
    /\ LET ab == AgendaBuys(lp, last)
           sa == AgendaSells(lp, last) + w * Panic * Cardinality(Panicking)
       IN /\ hotB' = Heat(ab, sa)
          /\ hotS' = Heat(sa, ab)
          /\ \E f \in Forcing :
              LET b == Buys(lp, last) - ab + Boost(ab, hotB)
                  s == Sells(lp, last, f) - AgendaSells(lp, last) + Boost(sa, hotS)
                  out == Min(b, floats + s)
              IN /\ buy' = buy + b
                 /\ sell' = sell + s
                 /\ paid' = paid + out
                 /\ floats' = floats + s - out
                 /\ float' = float + s - out
                 /\ fills' = fills \cup (IF b + s > 0 THEN {lp} ELSE {})
                 /\ noise' = IF f = 0 THEN noise ELSE noise + 1
    /\ phase' = "restock"
    /\ UNCHANGED <<w, lp, last, quote, stocked, crashes, jumps, pre, since, back, moves, fall, thin>>

\* restock Round: the supply into the floats, and 1/RhoLag of the floats'
\* gap to their target, either way, never below empty. The pull only moves
\* ADA between the floats and the source, so the price does not hear it.
Restock ==
    /\ phase = "restock"
    /\ LET r == Max(-floats, Supply(lp) + Div(w * Target - floats, RhoLag))
       IN /\ floats' = floats + r
          /\ float' = float + r
          /\ stocked' = stocked + r
    /\ phase' = AfterRestock
    /\ UNCHANGED <<w, lp, last, quote, buy, sell, paid, fills, crashes, jumps, noise, pre, since, back, moves, fall, fired, sold, thin, hotB, hotS>>

\* market price.next: the walk's tick, the pull and the step's excess
\* demand make the next step's price, and the flow starts again. The move
\* joins the window the panic reads next, and a fired class whose trigger
\* the new fall clears re-arms. A move past ThinAt thins the next step's
\* book, a quiet one refills it.
Window1(d) == IF Len(moves) < Window THEN Append(moves, d) ELSE Append(Tail(moves), d)
Fall(ms) == Max(0, -SumSeq(ms))
Step(d) ==
    /\ lp' = lp + d
    /\ last' = Sign(d)
    /\ moves' = Window1(d)
    /\ fall' = Fall(Window1(d))
    /\ fired' = {k \in fired : k <= Fall(Window1(d))}
    /\ sold' = [k \in Thresholds |-> IF k <= Fall(Window1(d)) THEN sold[k] ELSE 0]
    /\ thin' = IF Abs(d) > ThinAt THEN Min(thin + 1, MaxThin) ELSE 0
    /\ buy' = 0 /\ sell' = 0 /\ paid' = 0 /\ float' = 0 /\ stocked' = 0 /\ fills' = {}
    /\ phase' = IF Mutation = "move_first" THEN "orders" ELSE "quote"
    /\ UNCHANGED <<w, quote, floats, crashes, hotB, hotS>>

Move ==
    /\ phase = "move"
    /\ \E n \in Noise :
        /\ Step(Thinned(n) + Pull(lp) + Impact(lp))
        /\ noise' = noise + Cost(n)
    /\ since' = IF since > Within THEN since ELSE since + 1
    /\ back' = (back \/ lp' >= pre - Tol)
    /\ UNCHANGED <<jumps, pre>>

\* A jump of the exogenous walk (a crash, a pump, markets.ada.shocks) in
\* place of a step's noise: the step lands the price anywhere in Jumps,
\* the step's pull and impact included.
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
\* is the state round-tripped through Save and Load. The chain's floats
\* are not engine state and survive. "lossy_snapshot" saves no pending
\* flow.
Crash ==
    /\ crashes < MaxCrashes
    /\ crashes' = crashes + 1
    /\ IF Mutation = "lossy_snapshot"
       THEN buy' = 0 /\ sell' = 0 /\ paid' = 0
       ELSE UNCHANGED <<buy, sell, paid>>
    /\ UNCHANGED <<w, phase, lp, last, quote, floats, float, stocked, fills, jumps, noise, pre, since, back, moves, fall, fired, sold, thin, hotB, hotS>>

Engine == Quote \/ Orders \/ Restock \/ Move \/ Jump

Next == Engine \/ Crash

Spec == Init /\ [][Next]_vars

\* The engine keeps stepping; the noise stays adversarial while its budget
\* lasts.
FairSpec == Spec /\ WF_vars(Engine)

TypeOK ==
    /\ w \in Wallets
    /\ phase \in {"quote", "orders", "restock", "move"}
    /\ lp \in Int /\ quote \in Int
    /\ last \in {-1, 0, 1}
    /\ buy \in Nat /\ sell \in Nat /\ paid \in Nat /\ paid <= buy
    /\ floats \in Nat /\ float \in Int /\ stocked \in Int
    /\ fills \subseteq Int
    /\ crashes \in 0..MaxCrashes
    /\ jumps \in 0..MaxJumps
    /\ noise \in 0..MaxNoise
    /\ pre \in Int
    /\ since \in 0..Within + 1
    /\ back \in BOOLEAN
    /\ moves \in Seq(Int) /\ Len(moves) <= Window
    /\ fall \in Nat
    /\ fired \subseteq Thresholds
    /\ sold \in [Thresholds -> Nat]
    /\ thin \in 0..MaxThin
    /\ hotB \in 0..2 /\ hotS \in 0..2

\* The price stays in the band: it is never absorbed at zero (Lo) nor runs
\* away (Hi), with no floor or cap in the rules.
Bounded == lp \in Lo..Hi

\* The start is the resting price: until the first jump nothing moves it,
\* the standing buy met by the supply.
Rests == jumps = 0 => lp \in Starts

\* Every order of a step was quoted the price quoted for the step.
NoLookAhead == fills \subseteq {quote}

\* ADA paid out = ADA sold + restocked - the floats' change, step by step:
\* the flow the engine heard filled is the flow the chain moved.
FlowConserved == paid = sell + stocked - float

\* A crash is recovered within Within steps, back to within Tol of the
\* price before it: the flow recovers a crash quickly, not only
\* eventually.
QuickRecovery == back \/ since <= Within

\* Each class of traders panics at most once per episode, a run of steps
\* its trigger holds through: its panic's sale is bounded by one sale a
\* class, Panic * |Thresholds| a wallet in all.
PanicOnce == \A k \in Thresholds : sold[k] <= 1

\* Every crash is recovered, back to within Tol of the price before it.
Recovers == [](~back => <>back)

=============================================================================
