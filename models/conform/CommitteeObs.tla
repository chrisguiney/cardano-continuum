---------------------------- MODULE CommitteeObs ----------------------------
(***************************************************************************)
(* Committee.tla with a history variable, obs, holding what the model      *)
(* decided at each ledger step, for the Agda replay (README.md): the       *)
(* block's transaction, a refused submission with the ledger layer's       *)
(* verdict and the mempool ahead of it, or a boundary's AcceptedByCC       *)
(* judgement on A, the actions it removes and the committee it enacts.     *)
(* obs adds no behaviour: every step is a step of Committee's Next, and   *)
(* obs is a function of the step.                                          *)
(*                                                                         *)
(* Stop is false once the chain reaches its last epoch, so a TLC         *)
(* simulation with -dumpTrace writes each walk out as a counterexample.   *)
(***************************************************************************)
EXTENDS Committee, TLC

VARIABLE obs

None == [op |-> "none"]

\* In English: "What the step from this state to the next decided."
Obs ==
    IF Len(chain') = Len(chain) + 1 /\ chain'[Len(chain')].k = "tx"
    THEN [op |-> "block", tx |-> chain'[Len(chain')].tx]
    ELSE IF Len(chain') = Len(chain) + 1
    THEN LET b == Boundary(Tip) IN
         [op |-> "tick",
          okA |-> CCAccepts(Tip.fut.cc, Tip.hot, Tip.votes, Tip.ep + 1),
          held |-> b.held, gone |-> b.fut.gone, cc |-> b.cc, fcc |-> b.fut.cc]
    ELSE IF Len(chain') = Len(chain) - 1
    THEN [op |-> "rollback"]
    ELSE IF errs' # errs
    THEN [op |-> "refuse", errs |-> errs' \ errs, pend |-> mp]
    ELSE None

OInit == Init /\ obs = None
ONext == Next /\ obs' = Obs
OSpec == OInit /\ [][ONext]_<<vars, obs>>

Stop == Tip.ep < MaxEpoch

=============================================================================
