----------------------------- MODULE HardForkObs -----------------------------
(***************************************************************************)
(* governance-change's HardFork.tla with a history variable, obs, holding *)
(* what the model's ledger decided at each step, for the Agda replay      *)
(* (README.md): a proposal landing (accepted or refused), the votes on an *)
(* action passing, or a boundary's enact state, ratification and          *)
(* removals. obs adds no behaviour: every step is a step of HardFork's    *)
(* Next, and obs is a function of the step.                               *)
(*                                                                         *)
(* Stop is false once the run reaches its last epoch, so a TLC simulation *)
(* with -dumpTrace writes each walk out as a counterexample.              *)
(***************************************************************************)
EXTENDS HardFork, TLC

VARIABLE obs

None == [op |-> "none"]

\* In English: "What the step from this state to the next decided."
Obs ==
    IF epoch' = epoch + 1
    THEN [op |-> "tick", es |-> es', fut |-> fut']
    ELSE IF pend' # pend /\ pend' \subseteq pend
    THEN LET t == CHOOSE x \in pend \ pend' : TRUE IN
         [op |-> "land", k |-> t.k, prev |-> t.prev, ver |-> t.ver,
          ok |-> Len(props') = Len(props) + 1]
    ELSE IF ok' # ok
    THEN [op |-> "approve", id |-> CHOOSE i \in ok' \ ok : TRUE]
    ELSE None

OInit == Init /\ obs = None
ONext == Next /\ obs' = Obs
OSpec == OInit /\ [][ONext]_<<vars, obs>>

Stop == epoch < MaxEpoch

=============================================================================
