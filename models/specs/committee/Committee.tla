----------------------------- MODULE Committee -----------------------------
(***************************************************************************)
(* The constitutional committee: the hot-key authorisations and the votes  *)
(* the network proposer casts for the committee's seats, the ledger rules *)
(* that accept or refuse them, and a cardano-node mempool's extra rule     *)
(* below protocol version 11.                                              *)
(*                                                                         *)
(* The ledger is the formal ledger spec, formal-ledger-specifications at  *)
(* f8059737f1db (src/Ledger/Conway/Specification/...):                    *)
(*   - Ledger.lagda.md LEDGER-V: CERTS runs first, then GOVS with the     *)
(*     certificate state AFTER the transaction's certificates (certState')*)
(*     and the enact state es. CERTS gets allColdCreds: the enacted       *)
(*     committee's cold credentials and those of proposed committees.     *)
(*   - Certs.lagda.md GOVCERT-ccreghot: ccreghot c mc needs               *)
(*     (c , nothing) not in ccHotKeys (c has not resigned) and c in       *)
(*     coldCreds; it sets ccHotKeys c to mc. mc = nothing is a           *)
(*     resignation (ResignCommitteeColdCertificate).                      *)
(*   - Gov.lagda.md GOV-Vote: the action exists, canVote (the committee   *)
(*     may not vote on NoConfidence or UpdateCommittee), isRegistered     *)
(*     (CC: just hot in the range of ccHotKeys restricted to the ENACTED  *)
(*     committee's cold credentials; no term check), and not expired.     *)
(*   - Ratify.lagda.md AcceptedByCC: the active members are the enacted   *)
(*     members whose term has not ended (currentEpoch <= term) and whose  *)
(*     hot key is registered and not resigned; an unvoted active member   *)
(*     counts no, abstain counts nothing; accepted when                  *)
(*     |active| >= ccMinSize and yes / (yes + no) >= the threshold, which *)
(*     for a ChangePParams is the committee's quorum, or 2 (never met)    *)
(*     when there is no committee (threshold, the CC column).             *)
(*     RATIFY-Accept / -Reject / -Continue, delayingAction (NoConfidence  *)
(*     and UpdateCommittee delay), govActionPriority (Gov.lagda.md).     *)
(*   - Enact.lagda.md Enact-NoConf (cc = nothing), Enact-UpdComm          *)
(*     ((new U old) restricted away from rem).                            *)
(*   - Epoch.lagda.md EPOCH: at the boundary into e the enact state       *)
(*     ratified at the boundary before (fut) becomes es, what it removed  *)
(*     goes, and RATIFIES runs over the rest with currentEpoch = e.      *)
(*                                                                         *)
(* The mempool is cardano-ledger's MEMPOOL rule, a separate layer the     *)
(* Agda spec does not have (cardano-ledger 085b8cc6b17c, eras/conway/    *)
(* impl/src/Cardano/Ledger/Conway/Rules/Mempool.hs mempoolTransition;    *)
(* Rules/Gov.hs unelectedCommitteeVoters; Governance.hs                   *)
(* authorizedElectedHotCommitteeCredentials): below major 11              *)
(* (hardforkConwayDisallowUnelectedCommitteeFromVoting) a committee vote  *)
(* whose hot key no elected, unresigned member has authorised IN THE      *)
(* STATE BEFORE THE TRANSACTION is refused with ConwayMempoolFailure,     *)
(* then LEDGER runs. The state before is the tip plus the transactions    *)
(* already in the mempool, so an authorisation waiting in the mempool     *)
(* counts. From 11 the check moves into GOV, after certificates.         *)
(*                                                                         *)
(* The engine side (internal/engine pace and intent, internal/build):     *)
(*   1. below 11 the proposer authorises a due seat's hot key in a        *)
(*      committee_auth transaction of its own, one at a time, and votes   *)
(*      only for seats whose authorisation the view shows; from 11 it    *)
(*      sends the vote due soonest at once, carrying the authorisation   *)
(*      when the view shows none (JointAuth);                             *)
(*   2. one committee vote in flight at a time (the pace's in-flight     *)
(*      guard on the committee_vote clock);                              *)
(*   3. the view's committee judgement (internal/chain ratify.go         *)
(*      committeePasses) is the ledger's AcceptedByCC: active seats and   *)
(*      the minimum size (committeeAccepts); Mutation BookSeats is the   *)
(*      code before it, which counted every seat the book names.         *)
(*                                                                         *)
(* Each *Bug.cfg replaces one rule (Mutation), lets the environment do    *)
(* what the devnet assumes it never does (Env), or denies a state that    *)
(* must be reachable (a probe), and names the property that breaks.      *)
(*                                                                         *)
(* Models cardano-continuum at the commit README.md pins; README.md has   *)
(* the code map and the drift table.                                      *)
(*   Decide      internal/engine/internal/pace/pop.go   committeeVote     *)
(*   Auth tx     internal/engine/internal/intent/spec.go buildCommitteeAuth*)
(*   Vote tx     internal/engine/internal/intent/spec.go buildCommitteeVote*)
(*   view        internal/chain/certs.go authHot, gov.go CommitteeVoted   *)
(*   tally       internal/chain/ratify.go committeeAccepts                *)
(*   Submit      internal/fakechain/txpool.go submit, unelected           *)
(***************************************************************************)
EXTENDS Integers, Sequences, FiniteSets

CONSTANTS
    NSeats,     \* committee seats; seat s's hot key is its own (one each)
    MinSize,    \* ccMinSize
    Term,       \* Term[s]: the last epoch seat s's term covers
    Life,       \* the parameter change A is open for votes to epoch Life
    StartPV,    \* the protocol major version at genesis
    ForkAt,     \* the major is 11 from the boundary into ForkAt on
    MaxEpoch,   \* the last epoch the run reaches (bound)
    MaxRb,      \* rollbacks of one block (bound)
    Choices,    \* the votes a seat may cast: a subset of {"yes","no","abs"}
    Env,        \* "none", "resign" (seat 1 resigns), "noconf" or "remove"
                \* (an UpdateCommittee removing seat NSeats) is proposed
    EnvPasses,  \* the DReps and pools pass Env's committee action
    Mutation    \* a set of rules replaced; see the *Bug.cfg files

ASSUME NSeats >= 1 /\ MinSize >= 0 /\ Life >= 0 /\ MaxEpoch >= 1 /\ MaxRb >= 0
ASSUME Env \in {"none", "resign", "noconf", "remove"}
ASSUME Mutation \subseteq {"Bundle", "BookSeats"}

Seats == 1..NSeats
\* The parameter change the committee votes on (A) and Env's committee
\* action (E), both proposed at genesis; ids in priority order.
A == 1
E == 2
Kinds == {"auth", "vote", "both", "resign"}
Tx == [kind : Kinds, seat : Seats, choice : Choices \cup {"-"}]
HotState == {"none", "hot", "res"}
VoteState == Choices \cup {"none"}
Epochs == 0..MaxEpoch
Major(e) == IF e >= ForkAt THEN 11 ELSE StartPV

\* The ledger state: epoch, major, ccHotKeys by seat (none, hot, res =
\* resigned), the enacted committee (on = it exists; mem), the actions held,
\* the seats' votes on A, fut (the last ratification, enacted at the next
\* boundary) and two flags folded over the boundaries: dis, the view's
\* committee judgement differed from AcceptedByCC; bad, a block failed
\* LEDGER (never, since a block only takes what the mempool accepted).
Committee == [on : BOOLEAN, mem : SUBSET Seats]
LState == [ep : Epochs, pv : {StartPV, 11}, hot : [Seats -> HotState],
           cc : Committee, held : SUBSET {A, E}, votes : [Seats -> VoteState],
           fut : [cc : Committee, gone : SUBSET {A, E}, enA : BOOLEAN],
           enA : BOOLEAN, dis : BOOLEAN, bad : BOOLEAN]

\* Terms for the configs: every seat's beyond the run, or the last seat's
\* ending with epoch 1.
TermFar == [s \in Seats |-> 100]
TermShort == [s \in Seats |-> IF s = NSeats THEN 1 ELSE 100]

Tick == [k |-> "tick"]
Block(t) == [k |-> "tx", tx |-> t]

VARIABLES
    chain,   \* the node's chain: blocks (one transaction each) and the epoch
             \* boundaries between them, oldest first
    mp,      \* the node's mempool, in order
    vlen,    \* the view has followed the first vlen items of chain
    rb,      \* rollbacks so far
    envDone, \* Env's resignation has been submitted
    errs,    \* the submissions refused: [kind, seat, mempool, ledger], the
             \* last two saying whether that layer accepted it
    drops    \* the transactions the mempool dropped on revalidation:
             \* [kind, why], why "rollback" or "tick"

vars == <<chain, mp, vlen, rb, envDone, errs, drops>>

Genesis == [ep |-> 0, pv |-> Major(0), hot |-> [s \in Seats |-> "none"],
            cc |-> [on |-> TRUE, mem |-> Seats],
            held |-> IF Env \in {"noconf", "remove"} THEN {A, E} ELSE {A},
            votes |-> [s \in Seats |-> "none"],
            fut |-> [cc |-> [on |-> TRUE, mem |-> Seats], gone |-> {}, enA |-> FALSE],
            enA |-> FALSE, dis |-> FALSE, bad |-> FALSE]

TypeOK ==
    /\ chain \in Seq([k : {"tick"}] \cup [k : {"tx"}, tx : Tx])
    /\ mp \in Seq(Tx)
    /\ vlen \in 0..Len(chain)
    /\ rb \in 0..MaxRb
    /\ envDone \in BOOLEAN
    /\ errs \subseteq [kind : Kinds, seat : Seats, mempool : BOOLEAN, ledger : BOOLEAN]
    /\ drops \subseteq [kind : Kinds, why : {"rollback", "tick"}]

-----------------------------------------------------------------------------
\* The ledger (the Agda spec).

Certs(t) == IF t.kind \in {"auth", "both", "resign"} THEN {t.seat} ELSE {}
Votes(t) == IF t.kind \in {"vote", "both"} THEN {t.seat} ELSE {}

\* In English: "Seat s's cold credential is one CERTS may authorise
\* (allColdCreds): a member of the enacted committee. A proposed
\* UpdateCommittee adds none: Env's only removes."
ColdOk(ls, s) == ls.cc.on /\ s \in ls.cc.mem

\* In English: "GOVCERT-ccreghot accepts t's certificate in state ls: the
\* seat has not resigned and its cold credential is allowed."
CertOk(ls, t) == \A s \in Certs(t) : ls.hot[s] # "res" /\ ColdOk(ls, s)

AfterCerts(ls, t) ==
    [ls EXCEPT !.hot = [s \in Seats |->
        IF s \in Certs(t) THEN (IF t.kind = "resign" THEN "res" ELSE "hot")
        ELSE ls.hot[s]]]

\* In English: "GOV-Vote accepts t's vote, judged on c, the state after
\* t's certificates: A is held and not expired, and the seat's hot key is
\* registered to a member of the enacted committee (isRegistered)."
VoteOk(c, t) ==
    \A s \in Votes(t) :
        /\ A \in c.held /\ c.ep <= Life
        /\ c.cc.on /\ s \in c.cc.mem /\ c.hot[s] = "hot"

\* In English: "LEDGER-V accepts t in state ls."
LedgerOk(ls, t) == CertOk(ls, t) /\ VoteOk(AfterCerts(ls, t), t)

Apply(ls, t) ==
    LET c == AfterCerts(ls, t) IN
    [c EXCEPT !.votes = [s \in Seats |-> IF s \in Votes(t) THEN t.choice ELSE c.votes[s]]]

\* In English: "The MEMPOOL rule's committee check: below 11, every
\* committee voter of t is an elected member whose hot key is authorised
\* and not resigned in ls, the state BEFORE t."
MempoolOk(ls, t) ==
    \/ ls.pv >= 11
    \/ \A s \in Votes(t) : ls.cc.on /\ s \in ls.cc.mem /\ ls.hot[s] = "hot"

Accepts(ls, t) == MempoolOk(ls, t) /\ LedgerOk(ls, t)

\* In English: "Ratify.lagda.md AcceptedByCC for A at the boundary into
\* e, from committee cc and hot keys hot: active members, unvoted as no,
\* abstain uncounted; quorum two thirds; no committee, never."
ActiveCC(cc, hot, e) ==
    IF cc.on THEN {s \in cc.mem : e <= Term[s] /\ hot[s] = "hot"} ELSE {}

CCAccepts(cc, hot, votes, e) ==
    LET act == ActiveCC(cc, hot, e)
        yes == Cardinality({s \in act : votes[s] = "yes"})
        tot == Cardinality({s \in act : votes[s] # "abs"})
    IN /\ cc.on
       /\ Cardinality(act) >= MinSize
       /\ tot > 0 /\ 3 * yes >= 2 * tot

\* In English: "The view's committee judgement on A from the votes it has
\* followed: BookSeats is the code before committeeAccepts (committeePasses):
\* yes over every book seat less the abstentions, two thirds. Otherwise the
\* proposed rule: AcceptedByCC over what the view knows, every seat a
\* member, the terms from genesis, a seat active once the view has seen
\* its authorisation (the view does not see resignations)."
ViewAccepts(hot, votes, e) ==
    IF "BookSeats" \in Mutation
    THEN LET yes == Cardinality({s \in Seats : votes[s] = "yes"})
             tot == NSeats - Cardinality({s \in Seats : votes[s] = "abs"})
         IN tot > 0 /\ 3 * yes >= 2 * tot
    ELSE CCAccepts([on |-> TRUE, mem |-> Seats],
                   [s \in Seats |-> IF hot[s] = "none" THEN "none" ELSE "hot"], votes, e)

EnactE(cc) ==
    IF Env = "noconf" THEN [on |-> FALSE, mem |-> {}]
    ELSE [cc EXCEPT !.mem = @ \ {NSeats}]

\* In English: "EPOCH at the boundary into e: es is fut's, what fut removed
\* goes, then RATIFIES in priority order over what is held: E first (CC
\* may not vote; DReps and pools as EnvPasses), accepted E delays A; A by
\* AcceptedByCC (DReps and pools always pass it). An action not accepted
\* whose last epoch has passed is removed (RATIFY-Reject). The view's
\* judgement on A is compared with AcceptedByCC whenever A is held."
Boundary(ls) ==
    LET e == ls.ep + 1
        cc == ls.fut.cc
        held == ls.held \ ls.fut.gone
        accE == E \in held /\ EnvPasses
        goneE == IF E \in held /\ (accE \/ Life < e) THEN {E} ELSE {}
        cc2 == IF accE THEN EnactE(cc) ELSE cc
        okA == CCAccepts(cc, ls.hot, ls.votes, e)
        accA == A \in held /\ okA /\ ~accE
        goneA == IF A \in held /\ (accA \/ Life < e) THEN {A} ELSE {}
        vOk == ViewAccepts(ls.hot, ls.votes, e)
    IN [ls EXCEPT !.ep = e, !.pv = Major(e), !.cc = cc, !.held = held,
                  !.enA = ls.enA \/ ls.fut.enA,
                  !.fut = [cc |-> cc2, gone |-> goneE \cup goneA, enA |-> accA],
                  !.dis = ls.dis \/ (A \in held /\ okA # vOk)]

RECURSIVE Fold(_, _)
Fold(sq, ls) ==
    IF sq = <<>> THEN ls
    ELSE LET it == Head(sq)
             nx == IF it.k = "tick" THEN Boundary(ls)
                   ELSE [Apply(ls, it.tx) EXCEPT !.bad = ls.bad \/ ~Accepts(ls, it.tx)]
         IN Fold(Tail(sq), nx)

RECURSIVE Pool(_, _)
\* The state after the mempool's transactions, applied on ls in order.
Pool(sq, ls) == IF sq = <<>> THEN ls ELSE Pool(Tail(sq), Apply(ls, Head(sq)))

RECURSIVE Keep(_, _, _)
\* In English: "Revalidate the mempool sq on ls: keep each transaction the
\* mempool still accepts, in order. Returns [kept, out]: kept and the
\* kinds dropped."
Keep(sq, ls, acc) ==
    IF sq = <<>> THEN acc
    ELSE LET t == Head(sq) IN
         IF Accepts(ls, t)
         THEN Keep(Tail(sq), Apply(ls, t), [acc EXCEPT !.kept = Append(@, t)])
         ELSE Keep(Tail(sq), ls, [acc EXCEPT !.out = @ \cup {t.kind}])

Tip == Fold(chain, Genesis)
\* The state a new transaction is judged on: the tip plus the mempool.
Pending == Pool(mp, Tip)

-----------------------------------------------------------------------------
\* The engine's view and decisions.

View == Fold(SubSeq(chain, 1, vlen), Genesis)
\* In English: "The view has seen seat s's authorisation (chain/certs.go
\* authHot: the book names hot keys, so a resignation is not seen)."
Seen(s) == \E i \in 1..vlen : chain[i].k = "tx" /\ chain[i].tx.kind \in {"auth", "both"}
                              /\ chain[i].tx.seat = s
\* In English: "An engine transaction of one of kinds ks is in flight: in
\* the mempool, or in a block the view has not reached."
InFlight(ks) ==
    \/ \E i \in 1..Len(mp) : mp[i].kind \in ks
    \/ \E i \in (vlen + 1)..Len(chain) : chain[i].k = "tx" /\ chain[i].tx.kind \in ks

\* In English: "The seats with a vote due on A: A open in the view and no
\* vote of the seat in it (pace committeeDue)."
Due == LET v == View IN
       IF A \in v.held /\ v.ep <= Life THEN {s \in Seats : v.votes[s] = "none"} ELSE {}
Min(S) == CHOOSE x \in S : \A y \in S : x <= y

\* In English: "Submit t: the mempool takes it if both layers accept it on
\* the pending state; otherwise the refusal is recorded."
Submit(t) ==
    LET p == Pending IN
    IF Accepts(p, t)
    THEN /\ mp' = Append(mp, t) /\ UNCHANGED errs
    ELSE /\ errs' = errs \cup {[kind |-> t.kind, seat |-> t.seat,
                                 mempool |-> MempoolOk(p, t), ledger |-> LedgerOk(p, t)]}
         /\ UNCHANGED mp

\* In English: "The proposer's committee decision (pace committeeVote),
\* with no committee vote in flight. Bundle (the code before the split)
\* sends the vote due soonest with its authorisation at every version.
\* Otherwise: from 11 the vote due soonest, carrying the authorisation
\* when the view has not seen one; below 11 a due seat the view has not
\* seen authorised gets an authorisation first, one in flight at a time,
\* else the soonest seat the view has seen authorised votes."
Decide ==
    /\ ~InFlight({"vote", "both"})
    /\ Due # {}
    /\ LET d == Due
           u == {s \in d : ~Seen(s)}
           au == d \ u
       IN \E c \in Choices :
            IF "Bundle" \in Mutation
            THEN Submit([kind |-> "both", seat |-> Min(d), choice |-> c])
            ELSE IF View.pv >= 11
            THEN Submit([kind |-> IF Seen(Min(d)) THEN "vote" ELSE "both", seat |-> Min(d), choice |-> c])
            ELSE IF u # {} /\ ~InFlight({"auth"})
            THEN Submit([kind |-> "auth", seat |-> Min(u), choice |-> "-"])
            ELSE /\ au # {}
                 /\ Submit([kind |-> "vote", seat |-> Min(au), choice |-> c])
    /\ UNCHANGED <<chain, vlen, rb, envDone, drops>>

\* In English: "Someone holding seat 1's cold key resigns it (Env resign):
\* the devnet's engine holds every cold key and never does."
Resign ==
    /\ Env = "resign" /\ ~envDone
    /\ envDone' = TRUE
    /\ LET t == [kind |-> "resign", seat |-> 1, choice |-> "-"] IN
       IF Accepts(Pending, t) THEN mp' = Append(mp, t) ELSE UNCHANGED mp
    /\ UNCHANGED <<chain, vlen, rb, errs, drops>>

-----------------------------------------------------------------------------
\* The node.

\* In English: "The node forges a block of the mempool's first
\* transaction."
Forge ==
    /\ mp # <<>>
    /\ chain' = Append(chain, Block(Head(mp)))
    /\ mp' = Tail(mp)
    /\ UNCHANGED <<vlen, rb, envDone, errs, drops>>

\* Revalidation after the tip moves: drops are recorded with why.
Reval(newTip, why) ==
    LET r == Keep(mp, newTip, [kept |-> <<>>, out |-> {}]) IN
    /\ mp' = r.kept
    /\ drops' = drops \cup {[kind |-> k, why |-> why] : k \in r.out}

\* In English: "The epoch turns (the first block after the boundary): the
\* mempool is revalidated on the new tip. The view has followed the whole
\* chain first: the view and the node share the epoch, as in
\* governance-change (a vote judged on a lagging view across its action's
\* last boundary is that model's VotesInTime)."
NextEpoch ==
    /\ Tip.ep < MaxEpoch
    /\ vlen = Len(chain)
    /\ chain' = Append(chain, Tick)
    /\ vlen' = Len(chain) + 1
    /\ Reval(Boundary(Tip), "tick")
    /\ UNCHANGED <<rb, envDone, errs>>

\* In English: "The node switches to a fork one item shorter: the last
\* block (or the boundary, when no block follows it) is gone, and its
\* transaction with it: cardano-node does not return a rolled-back
\* block's transactions to its mempool. The mempool is revalidated, and
\* the view rolls back with the chain."
Rollback ==
    /\ rb < MaxRb /\ chain # <<>>
    /\ rb' = rb + 1
    /\ chain' = SubSeq(chain, 1, Len(chain) - 1)
    /\ vlen' = IF vlen > Len(chain) - 1 THEN Len(chain) - 1 ELSE vlen
    /\ Reval(Fold(SubSeq(chain, 1, Len(chain) - 1), Genesis), "rollback")
    /\ UNCHANGED <<envDone, errs>>

\* In English: "The view follows one more item of the chain."
Follow ==
    /\ vlen < Len(chain)
    /\ vlen' = vlen + 1
    /\ UNCHANGED <<chain, mp, rb, envDone, errs, drops>>

Init ==
    /\ chain = <<>>
    /\ mp = <<>>
    /\ vlen = 0
    /\ rb = 0
    /\ envDone = FALSE
    /\ errs = {}
    /\ drops = {}

\* In English: "The run is over: the chain has reached its last epoch.
\* Before that NextEpoch is always possible, so any other state with no
\* step is a stuck engine or node, which TLC's deadlock check reports."
Done ==
    /\ Tip.ep = MaxEpoch
    /\ UNCHANGED vars

Next ==
    \/ Decide
    \/ Resign
    \/ Forge
    \/ NextEpoch
    \/ Rollback
    \/ Follow
    \/ Done

Spec == Init /\ [][Next]_vars

-----------------------------------------------------------------------------
\* Properties.

\* In English: "No transaction the engine submits is refused, by either
\* layer."
SubmitAccepted == errs = {}

\* In English: "Every refusal of an engine transaction is the mempool's
\* alone: the ledger rule (the Agda spec) would have accepted it."
LedgerAccepts == \A r \in errs : r.ledger

\* In English: "At every boundary at which the ledger holds A, the view's
\* committee judgement on A is AcceptedByCC."
CommitteeAgrees == ~Tip.dis

\* In English: "Every block passes LEDGER (a check on the model: blocks
\* only take what the mempool accepted on the same state)."
BlocksValid == ~Tip.bad

\* Probes: each is false in some reachable state of a passing config.
ProbeNoBundleLands == \A i \in 1..Len(chain) : chain[i].k = "tx" => chain[i].tx.kind # "both"
ProbeNoRollbackDrop == \A d \in drops : d.why # "rollback"
ProbeNoForkDrop == \A d \in drops : ~(d.why = "rollback" /\ d.kind = "both")
ProbeNoRatify == ~Tip.enA

=============================================================================
