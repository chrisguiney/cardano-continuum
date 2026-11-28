---------------------------- MODULE DexLiquidity ----------------------------
(***************************************************************************)
(* Liquidity providers depositing to and redeeming from the one market    *)
(* while traders swap against it, every call racing for the one pool      *)
(* output.                                                                 *)
(*                                                                         *)
(* README.md pins the commit modelled, maps each action to its code and   *)
(* lists the drift. The code a call runs through:                         *)
(*   Build    internal/engine/internal/intent/spec.go buildMarket and     *)
(*            buildTrade: read the pool output and datum from the view at *)
(*            build time; internal/build/dex.go Shares, Redeem and Fill   *)
(*            compute what the call moves from that datum                 *)
(*   Include  internal/fakechain: the UTXO rule (the pool output it       *)
(*            spends is the current one), then the market validator       *)
(*            (contracts/templates/validators/market.ak spend: deposits,  *)
(*            withdraws, the Trade product check) against the datum the   *)
(*            output it spends carries                                     *)
(*   Reject   internal/engine/internal/pay/retry.go Retry.Answer with     *)
(*            BadInputsUTxO: the pool output is gone; the call rebuilds   *)
(*   Sync     internal/chain View.Apply                                    *)
(*                                                                         *)
(* The pool is a record of reserves (ada, tok) and shares s. It opens     *)
(* (market.ak opens) with s the integer root of ada*tok, of which Minimum *)
(* are locked and the rest held by the opener. A deposit of dA lovelace   *)
(* adds dT = ceil(dA*T/A) tokens and mints min(dA*S/A, dT*S/T) shares,    *)
(* rounded down; a withdrawal of n shares pays floor(n*A/S) and           *)
(* floor(n*T/S); a swap of dx pays floor(y*dx/(x+dx)).                    *)
(*                                                                         *)
(* Rules the unmutated model states, each broken by one Mutation:        *)
(*   1. the validator lets a deposit mint at most its part, rounded down  *)
(*      ("mint_up" rounds it up);                                          *)
(*   2. the validator lets a withdrawal take at most its part, rounded    *)
(*      down ("redeem_up" rounds it up);                                   *)
(*   3. an opening locks Minimum shares no one holds ("no_lock" locks     *)
(*      none);                                                             *)
(*   4. a rebuild after losing the race recomputes the shares and tokens *)
(*      from the pool output it now spends ("stale_amounts" keeps the     *)
(*      first attempt's).                                                  *)
(*                                                                         *)
(* Not modelled: the 0.3% trade fee (it only grows the product), fees and *)
(* collateral amounts, the identity token and the opening's seed (Aiken   *)
(* tests pin them), rollbacks and reservations (specs/dex-contention),   *)
(* the oracle's expected set, several pools.                              *)
(***************************************************************************)
EXTENDS Integers, Sequences, FiniteSets

CONSTANTS
    Actors,    \* the market callers; the first opened the pool
    Opener,    \* the actor that opened the pool and holds its shares
    Ops,       \* calls each actor makes
    Patience,  \* attempts a call builds before giving up
    Amounts,   \* the sizes a call names: lovelace, tokens or shares
    OpenAda,   \* the opening lovelace reserve
    OpenTok,   \* the opening token reserve
    Mutation   \* "none" or one rule broken (see the header)

ASSUME Opener \in Actors /\ Ops >= 1 /\ Patience >= 1
ASSUME Amounts \subseteq (Nat \ {0}) /\ OpenAda > 0 /\ OpenTok > 0
ASSUME Mutation \in {"none", "mint_up", "redeem_up", "no_lock", "stale_amounts"}

Minimum == IF Mutation = "no_lock" THEN 0 ELSE 1

\* Integer root: the s with s*s <= x < (s+1)*(s+1).
Root(x) == CHOOSE s \in 0..x : s * s <= x /\ (s + 1) * (s + 1) > x

\* a*b/c rounded down or up (c > 0).
Floor(a, b, c) == (a * b) \div c
Ceil(a, b, c) == (a * b + c - 1) \div c

Pool(a, t, s) == [ada |-> a, tok |-> t, s |-> s]

Ops0 == {"deposit", "withdraw", "buy", "sell"}

\* What the builder computes from datum d for call op of size x: the next
\* pool and the shares minted (negative: burned). Rule 1 and rule 2 are
\* the rounding; the builder rounds as the validator allows.
Step(d, op, x) ==
    CASE op = "deposit" ->
            LET dT == Ceil(x, d.tok, d.ada)
                m  == IF Mutation = "mint_up"
                      THEN Ceil(x, d.s, d.ada)
                      ELSE IF Floor(x, d.s, d.ada) < Floor(dT, d.s, d.tok)
                           THEN Floor(x, d.s, d.ada) ELSE Floor(dT, d.s, d.tok)
            IN [next |-> Pool(d.ada + x, d.tok + dT, d.s + m), minted |-> m]
      [] op = "withdraw" ->
            LET oa == IF Mutation = "redeem_up" THEN Ceil(x, d.ada, d.s) ELSE Floor(x, d.ada, d.s)
                ot == IF Mutation = "redeem_up" THEN Ceil(x, d.tok, d.s) ELSE Floor(x, d.tok, d.s)
            IN [next |-> Pool(d.ada - oa, d.tok - ot, d.s - x), minted |-> -x]
      [] op = "buy" ->
            [next |-> Pool(d.ada + x, d.tok - Floor(d.tok, x, d.ada + x), d.s), minted |-> 0]
      [] op = "sell" ->
            [next |-> Pool(d.ada - Floor(d.ada, x, d.tok + x), d.tok + x, d.s), minted |-> 0]

\* The market validator's spend check of the move cur -> nxt minting m
\* (market.ak spend: deposits, withdraws, Trade). Rules 1 and 2 are the
\* rounding the validator allows.
Valid(cur, nxt, op, m) ==
    /\ m = nxt.s - cur.s
    /\ CASE op = "deposit" ->
              /\ m > 0 /\ nxt.ada >= cur.ada /\ nxt.tok >= cur.tok
              /\ IF Mutation = "mint_up"
                 THEN m * cur.ada < (nxt.ada - cur.ada) * cur.s + cur.ada
                 ELSE /\ m * cur.ada <= (nxt.ada - cur.ada) * cur.s
                      /\ m * cur.tok <= (nxt.tok - cur.tok) * cur.s
         [] op = "withdraw" ->
              /\ m < 0 /\ nxt.s >= Minimum
              /\ IF Mutation = "redeem_up"
                 THEN /\ (cur.ada - nxt.ada) * cur.s < -m * cur.ada + cur.s
                      /\ (cur.tok - nxt.tok) * cur.s < -m * cur.tok + cur.s
                 ELSE /\ (cur.ada - nxt.ada) * cur.s <= -m * cur.ada
                      /\ (cur.tok - nxt.tok) * cur.s <= -m * cur.tok
         [] op \in {"buy", "sell"} ->
              /\ m = 0
              /\ nxt.ada * nxt.tok >= cur.ada * cur.tok

\* Buildable reports a call the builder makes from datum d; any other is a
\* build error (internal/build/dex.go ErrMarketDrained), so it is never
\* sent: a deposit minting no share, a withdrawal leaving fewer than
\* Minimum shares or paying no lovelace, a swap paying nothing or the
\* whole reserve.
Buildable(d, op, x) ==
    LET mv == Step(d, op, x) IN
    d.ada > 0 /\ d.tok > 0 /\ d.s > 0 /\
    CASE op = "deposit"  -> mv.minted > 0
      [] op = "withdraw" -> d.s - x >= Minimum /\ mv.next.ada < d.ada
      [] op = "buy"      -> mv.next.tok < d.tok /\ mv.next.tok > 0
      [] op = "sell"     -> mv.next.ada < d.ada /\ mv.next.ada > 0

NoCall == [op |-> "none", x |-> 0, n |-> 0, ver |-> 0, move |-> [next |-> Pool(0, 0, 0), minted |-> 0]]

VARIABLES
    chain,    \* the pool's states on chain, oldest first; the output is the last
    seen,     \* the version (index into chain) the engine's view has
    held,     \* the shares each actor holds
    st,       \* each actor: idle, waiting (an attempt is out), building (refused)
    call,     \* each actor's call: what it does, its size, attempt and the move built
    done,     \* the calls each actor has finished
    lost      \* a call landed that failed the validator: collateral forfeited

vars == <<chain, seen, held, st, call, done, lost>>

Cur == chain[Len(chain)]

TypeOK ==
    /\ seen \in 1..Len(chain)
    /\ st \in [Actors -> {"idle", "waiting", "building"}]
    /\ done \in [Actors -> 0..Ops]
    /\ lost \in BOOLEAN

Init ==
    LET s == Root(OpenAda * OpenTok) IN
    /\ chain = <<Pool(OpenAda, OpenTok, s)>>
    /\ seen = 1
    /\ held = [a \in Actors |-> IF a = Opener THEN s - Minimum ELSE 0]
    /\ st = [a \in Actors |-> "idle"]
    /\ call = [a \in Actors |-> NoCall]
    /\ done = [a \in Actors |-> 0]
    /\ lost = FALSE

\* Choose: an idle actor picks its next call and builds the first attempt
\* against the pool its view has. A withdrawal names at most the shares
\* the actor holds (buildMarket caps it by the shares its inputs hold).
Choose(a, op, x) ==
    /\ st[a] = "idle"
    /\ done[a] < Ops
    /\ op = "withdraw" => x <= held[a]
    /\ Buildable(chain[seen], op, x)
    /\ call' = [call EXCEPT ![a] = [op |-> op, x |-> x, n |-> 1, ver |-> seen, move |-> Step(chain[seen], op, x)]]
    /\ st' = [st EXCEPT ![a] = "waiting"]
    /\ UNCHANGED <<chain, seen, held, done, lost>>

\* Rebuild: a refused call builds again against the pool its view now has
\* (rule 4: the move is recomputed from that pool's datum).
Rebuild(a) ==
    /\ st[a] = "building"
    /\ call[a].n < Patience
    /\ Buildable(chain[seen], call[a].op, call[a].x)
    /\ LET c == call[a]
           mv == IF Mutation = "stale_amounts" THEN c.move ELSE Step(chain[seen], c.op, c.x)
       IN call' = [call EXCEPT ![a] = [c EXCEPT !.n = c.n + 1, !.ver = seen, !.move = mv]]
    /\ st' = [st EXCEPT ![a] = "waiting"]
    /\ UNCHANGED <<chain, seen, held, done, lost>>

\* GiveUp: the call's patience is spent, or the pool its view has no
\* longer admits it (the rebuild fails to build).
GiveUp(a) ==
    /\ st[a] = "building"
    /\ call[a].n = Patience \/ ~Buildable(chain[seen], call[a].op, call[a].x)
    /\ st' = [st EXCEPT ![a] = "idle"]
    /\ done' = [done EXCEPT ![a] = @ + 1]
    /\ UNCHANGED <<chain, seen, held, call, lost>>

\* Include: the attempt spends the current pool output (phase 1), and the
\* validator judges its move against that output's datum (phase 2). A
\* move the validator refuses lands as a failed script: collateral goes,
\* the pool stays.
Include(a) ==
    /\ st[a] = "waiting"
    /\ call[a].ver = Len(chain)
    /\ LET mv == call[a].move IN
       IF Valid(Cur, mv.next, call[a].op, mv.minted)
       THEN /\ chain' = Append(chain, mv.next)
            /\ held' = [held EXCEPT ![a] = @ + mv.minted]
            /\ UNCHANGED lost
       ELSE /\ lost' = TRUE
            /\ UNCHANGED <<chain, held>>
    /\ st' = [st EXCEPT ![a] = "idle"]
    /\ done' = [done EXCEPT ![a] = @ + 1]
    /\ UNCHANGED <<seen, call>>

\* Reject: the attempt's pool output is gone (BadInputsUTxO, phase 1).
Reject(a) ==
    /\ st[a] = "waiting"
    /\ call[a].ver < Len(chain)
    /\ st' = [st EXCEPT ![a] = "building"]
    /\ UNCHANGED <<chain, seen, held, call, done, lost>>

\* Sync: the view catches up with the chain.
Sync ==
    /\ seen # Len(chain)
    /\ seen' = Len(chain)
    /\ UNCHANGED <<chain, held, st, call, done, lost>>

\* Done: every call ended; the run stops here, not stuck.
Done ==
    /\ \A a \in Actors : st[a] = "idle" /\ done[a] = Ops
    /\ UNCHANGED vars

\* A pool emptied of a reserve (rule 3 broken) admits no further call:
\* every formula divides by a reserve or the shares.
Live == Cur.ada > 0 /\ Cur.tok > 0 /\ Cur.s > 0

\* Emptied: a pool with an empty reserve is a terminal state of its own,
\* reachable only with rule 3 broken; NeverEmpty reports it.
Emptied == ~Live /\ UNCHANGED vars

Next ==
    \/ /\ Live
       /\ \/ \E a \in Actors, op \in Ops0, x \in Amounts : Choose(a, op, x)
          \/ \E a \in Actors : Rebuild(a) \/ Include(a)
    \/ \E a \in Actors : GiveUp(a) \/ Reject(a)
    \/ Sync
    \/ Done
    \/ Emptied

Spec == Init /\ [][Next]_vars

\* Fairness: the view syncs, actors rebuild, give up and are answered.
\* Choose is left unfair: an actor may stop calling, and Ends counts only
\* the calls made.
FairSpec ==
    /\ Spec
    /\ WF_vars(Sync)
    /\ \A a \in Actors : WF_vars(Rebuild(a)) /\ WF_vars(GiveUp(a)) /\ WF_vars(Include(a)) /\ WF_vars(Reject(a))

---------------------------------------------------------------------------
\* Safety.

\* In English: "a share is never worth less after any call: the reserves'
\* product per share squared never falls." A depositor never takes more
\* than its part and a redeemer never more than its part, so no call
\* dilutes the other holders.
ShareValueKept ==
    \A i \in 1..(Len(chain) - 1) :
        chain[i+1].ada * chain[i+1].tok * chain[i].s * chain[i].s
            >= chain[i].ada * chain[i].tok * chain[i+1].s * chain[i+1].s

\* In English: "the pool never empties: both reserves stay positive."
NeverEmpty == Cur.ada > 0 /\ Cur.tok > 0

\* In English: "no call that lost the race to another forfeits collateral:
\* a rebuild's move is valid against the output it spends."
CollateralSafe == ~lost

\* Liveness: every call made ends, by landing or by giving up.
Ends == []<>(\A a \in Actors : st[a] = "idle")

=============================================================================
