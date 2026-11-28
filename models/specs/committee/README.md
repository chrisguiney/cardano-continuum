# committee: hot-key authorisation and committee votes

The network proposer votes for every constitutional committee seat with the
seat's hot key, which the seat's cold key must authorise first
(`ccreghot`). A live run's committee votes were refused by cardano-node:
the engine sent the authorisation and the vote in one transaction, which
the ledger rule accepts but a cardano-node mempool below protocol version
11 refuses (`ConwayMempoolFailure` "Unelected committee members are not
allowed to cast votes"). `Committee.tla` models the ledger rule, the
mempool rule as a separate layer, and the proposer's decision, and checks:

1. **Below 11 the authorisation goes first, on its own.** The proposer
   authorises a due seat's hot key in a `committee_auth` transaction, one in
   flight at a time, and votes only for seats whose authorisation its view
   has seen. From 11 it sends the vote due soonest at once, carrying the
   authorisation when the view has seen none (`JointAuth`).
2. **One committee vote in flight at a time** (the pace's in-flight guard
   on the `committee_vote` clock).
3. **The view's committee judgement is the ledger's.** At each boundary the
   view's verdict on an action is `AcceptedByCC`: only active seats
   (authorised, term not ended) count, an unvoted active seat is no, and
   fewer active seats than `ccMinSize` accept nothing
   (`internal/chain/ratify.go` `committeeAccepts`; before it the view
   counted every book seat, see [Findings](#findings)).

Run it with `models/scripts/run-model.sh specs/committee` from `models/`;
`make models-conform` replays its traces against the executable Agda spec
([`models/conform`](../../conform/README.md)).

## The two layers

The ledger is the formal ledger spec, read for this model, at
[IntersectMBO/formal-ledger-specifications](https://github.com/IntersectMBO/formal-ledger-specifications)
`f8059737f1db`, `src/Ledger/Conway/Specification/`:

- `Ledger.lagda.md` LEDGER-V runs CERTS, then GOVS with the certificate
  state **after** the transaction's certificates. So a vote whose hot key
  the same transaction authorises is valid.
- `Certs.lagda.md` GOVCERT-ccreghot: the cold credential has not resigned
  (`(c , nothing) ∉ ccKeys`) and is in `coldCreds` (`allColdCreds`: the
  enacted committee and proposed ones). `ccreghot c nothing` is a
  resignation.
- `Gov.lagda.md` GOV-Vote: the action is held and not expired, `canVote`
  (the committee may not vote on NoConfidence or UpdateCommittee), and
  `isRegistered`: the hot key is in the range of `ccHotKeys` restricted to
  the enacted committee. There is no term check: an expired member's vote
  is accepted and does not count.
- `Ratify.lagda.md` `AcceptedByCC`, RATIFY-Accept/Reject/Continue,
  `delayingAction`; `Enact.lagda.md` Enact-NoConf, Enact-UpdComm;
  `Epoch.lagda.md` EPOCH (ratify at e, enact at e + 1).

The mempool is cardano-ledger `085b8cc6b17c`
`eras/conway/impl/src/Cardano/Ledger/Conway/Rules/Mempool.hs`
(`mempoolTransition`), with `unelectedCommitteeVoters` (`Rules/Gov.hs`) and
`authorizedElectedHotCommitteeCredentials` (`Governance.hs`): below major 11
(`hardforkConwayDisallowUnelectedCommitteeFromVoting`), a committee voter
whose hot key no elected, unresigned member has authorised in the state
**before** the transaction is refused; then LEDGER runs. The state before is
the tip plus the transactions already in the mempool. The Agda spec has no
mempool; the model keeps the layer separate (`MempoolOk` beside
`LedgerOk`) and records which layer refused each submission.

## What the model contains

- **Seats**: three, each with its own hot key; `ccMinSize` 3, quorum two
  thirds, as the devnet's genesis (`internal/genesis/conway.go`).
- **Actions**: A, a parameter change the committee votes on, open to epoch
  `Life`; with `Env` `noconf` or `remove`, E, a NoConfidence or an
  UpdateCommittee removing seat 3, which the committee may not vote on and
  the DReps pass only when `EnvPasses`. Both proposed at genesis.
- **The chain**: a sequence of blocks (one transaction each) and epoch
  boundaries; the ledger state is its fold. The node forges the mempool's
  first transaction, turns the epoch (revalidating the mempool), and rolls
  back the last item (`MaxRb`): a rolled-back block's transaction is lost,
  as cardano-node does not return it to the mempool, and the mempool is
  revalidated.
- **The view** follows a prefix of the chain, catching up at each boundary.
- **The proposer** (`Decide`): rules 1 and 2. Votes are yes, no or abstain.
- **Env**: `resign` lets someone resign seat 1; `noconf` and `remove`
  hold E. The devnet assumes none of them happens (the engine holds every
  cold key; its DReps never favour such actions): each Env Bug config shows
  what breaks if the assumption fails.
- **The protocol version** moves from `StartPV` to 11 at the boundary into
  `ForkAt` (the hard fork's own rules are `governance-change`'s
  `HardFork.tla`).

## Not modelled

- Other voters (DReps, pools): A always passes them.
- Committee hot keys shared between seats, script credentials, and
  re-authorising a seat to a different hot key: the engine has one key per
  seat.
- The TTL of a vote: a vote still in the mempool when A's last epoch ends
  is dropped at the boundary (`ParamChange.tla`'s rule 4 shortens the TTL
  so it expires instead).
- The fork step's `hot_keys` scenario (`scenarioRoute.HotKeys`): it sends
  authorisations on their own, one kind in flight, which `Decide`'s
  authorisation already covers.

## Invariants

| Invariant | Says | Broken by |
|---|---|---|
| `TypeOK` | every variable has its shape | - |
| `BlocksValid` | every block passes LEDGER (a check on the model) | - |
| `LedgerAccepts` | every refusal of an engine transaction is the mempool's alone | `CommitteeResignBug`, `CommitteeNoConfidenceBug`, `CommitteeRemoveBug` |
| `SubmitAccepted` | no engine transaction is refused | `CommitteeBundleBug` |
| `CommitteeAgrees` | at every boundary holding A, the view's committee judgement is `AcceptedByCC` | `CommitteeBookSeatsBug` |

TLC's deadlock check is on: the run ends in `Done`, once the chain reaches
`MaxEpoch`; before that the epoch can always turn. There is no liveness
config: a rollback can drop a vote (`CommitteeProbeRollbackDropBug`), and
the proposer votes again once its view shows the seat unvoted, but whether
it does so before A expires depends on timing the model does not bound.

## Configs and state counts

All configs: three seats, `MinSize = 3`, `Life = 2`, `MaxEpoch = 3`,
`MaxRb = 1`, major 10 throughout, votes yes, no or abstain, `Env = "none"`,
unless noted. TLC 2.19, `-workers auto`, no symmetry (seats are numbers the
proposer orders).

| Config | Changes | Expected | TLC reported |
|---|---|---|---|
| `Committee` | none | all hold | 83,885 distinct, depth 27 |
| `CommitteeFork` | major 11 from epoch 2 | all hold | 95,334 distinct |
| `CommitteeExpiry` | seat 3's term ends with epoch 1 | all hold | 83,885 distinct |
| `CommitteeNoConfidence` | E a no-confidence, never passing | all hold | 83,885 distinct |
| `CommitteeRemove` | E removes seat 3, never passing | all hold | 83,885 distinct |
| `CommitteeBundleFixed` | `MaxEpoch = 2`, no rollback | all hold | 7,244 distinct |
| `CommitteeBookSeatsFixed` | `Committee`'s bounds | all hold | 83,885 distinct |
| `CommitteeBundleBug` | `Bundle`: every vote carries its authorisation; `CommitteeBundleFixed`'s bounds | `SubmitAccepted` | violated, the refusal `[kind "both", mempool FALSE, ledger TRUE]` |
| `CommitteeBookSeatsBug` | `BookSeats`: the view counts every book seat, no minimum size (the code before `committeeAccepts`) | `CommitteeAgrees` | violated |
| `CommitteeResignBug` | Env resigns seat 1 | `LedgerAccepts` | violated: the re-authorisation is refused (GOVCERT) |
| `CommitteeNoConfidenceBug` | E a no-confidence that passes, `Life = 3` | `LedgerAccepts` | violated: a vote with no committee (isRegistered) |
| `CommitteeRemoveBug` | E removes seat 3 and passes, `Life = 3` | `LedgerAccepts` | violated: the removed seat's vote |
| `CommitteeProbeBundleLandsBug` | probe, `CommitteeFork`'s bounds | `ProbeNoBundleLands` | violated: reachable |
| `CommitteeProbeForkDropBug` | probe, `CommitteeFork`'s bounds | `ProbeNoForkDrop` | violated: reachable |
| `CommitteeProbeRollbackDropBug` | probe | `ProbeNoRollbackDrop` | violated: reachable |
| `CommitteeProbeRatifyBug` | probe | `ProbeNoRatify` | violated: reachable |

The Expiry, NoConfidence and Remove configs have `Committee`'s distinct
count: the term and an action that never passes change verdicts, not
transitions. The probes show the passing configs reach a bundled vote in a
block at 11, a bundled vote dropped when a rollback takes the boundary into
11 back (the mempool is at 10 again), a vote dropped when a rollback takes
its seat's authorisation, and A ratified by the committee.

## Model first

The live refusal is `CommitteeBundleBug`: the engine as it was before
`04a78e9`, every committee vote carrying its seat's authorisation, refused
by the mempool rule alone (`ledger TRUE`). `CommitteeBundleFixed` is the
split `04a78e9` made, at the same bounds, and `CommitteeFork` the
`JointAuth` rule added after it. The fix landed before this model; the
model was written to it afterwards, so the Bug config reproduces the code
before the fix rather than preceding it. The Go tests that fail for the
reasons TLC prints:

- `TestCommitteeDecisionFollowsModel`
  (`internal/engine/internal/pace/committee_test.go`) is `Decide`'s table;
  it fails with the votes bundled below 11 (checked by forcing
  `JointAuth` on in `committeeVote`).
- `TestCommitteeVoteWithItsOwnAuthorisationRefused` and
  `TestCommitteeVoteAfterAuthorisationPassesMempoolRule`
  (`internal/fakechain/committee_test.go`) hold the fake chain's mempool to
  `MempoolOk`, the authorisation ahead in the mempool included.
- `TestCommitteeVotesAuthoriseThemselvesFromV11`
  (`internal/engine/gov_test.go`) is `CommitteeFork`'s rule end to end.

## Findings

- **The view's committee tally was not `AcceptedByCC`**
  (`CommitteeBookSeatsBug`, fixed). `internal/chain/ratify.go`
  `committeePasses` divided yes votes by every book seat less abstentions
  and had no minimum size. The ledger counts only active seats and accepts nothing with fewer
  than `ccMinSize` (3 on the devnet). TLC's trace: seats 1 and 2 authorised
  and voted yes, seat 3's authorisation not yet in a block at the boundary:
  the view passes A (2 of 3), the ledger does not (2 active seats). The
  view then believes A enacted when it is not, the parameter-change root
  diverges (`governance-change`'s `RootAgrees`), and the next change names
  a predecessor the ledger refuses. The split of `04a78e9` made the window
  real: authorisations and votes now land one by one. The proposed rule is
  `CommitteeBookSeatsFixed` (the view's `AcceptedByCC` over the seats whose
  authorisation it has seen, the genesis terms and `ccMinSize`), which
  `committeeAccepts` now is, with `chain.Config.CommitteeMinSize` (the
  engine passes its committee size, as the genesis sets `ccMinSize`) and
  `CommitteeTerm`. `TestCommitteeTallyIsAcceptedByCC`
  (`internal/chain/committee_test.go`) fails on `committeePasses` for the
  minimum size, an unauthorised seat and an ended term.
- **The view does not see committee changes** (the Env Bug configs). It
  records hot keys by book (`chain/certs.go` `authHot`) and ignores
  resignations, no-confidence and committee updates, so after any of them
  the proposer keeps voting and the ledger refuses the votes. The devnet
  assumes none happens; a scenario that resigns a seat or passes such an
  action breaks the assumption.
- **A rollback can drop a committee vote** without a refusal the engine
  sees (`CommitteeProbeRollbackDropBug`, `CommitteeProbeForkDropBug`): the
  vote waits in the mempool, the rollback takes the authorisation (or the
  boundary into 11) back, and the mempool drops the vote on revalidation.
  The vote is resent once the view shows the seat unvoted and its
  authorisation missing; nothing is lost but time.

## Code map

Models cardano-continuum at `5c3edd5`.

| Model | Code | What |
|---|---|---|
| `Decide` | `internal/engine/internal/pace/pop.go:219` (`committeeVote`), `:177` (`committeeDue`), `:268` (`seatDecision`); the in-flight guard `:421` (`Pop.Decide`'s `InFlight` on the clock's kind) | rules 1 and 2 |
| `Seen` | `internal/chain/certs.go:95` (`accounts.authHot`), `:107` (`HotAuthorized`), through `internal/engine/view.go:144` (`govView.HotAuthorized`) | the book's hot keys; no resignations |
| `View.pv >= 11` | `internal/engine/view.go:148` (`govView.JointAuth`) | the view's version at its tip |
| auth transaction | `internal/engine/internal/intent/spec.go:153` (`committee_auth`), `:262` (`buildCommitteeAuth`), `internal/build/gov.go:177` (`Gov.AuthorizeHot`) | |
| vote transaction | `internal/engine/internal/intent/spec.go:152` (`committee_vote`), `:243` (`buildCommitteeVote`), `internal/engine/internal/intent/choose.go:94` (`p.Auth`), `internal/build/gov.go:194` (`Gov.Vote`) | bundled when `Auth` |
| `Due` | `internal/engine/internal/pace/pop.go:177` (`committeeDue`), `internal/chain/gov.go:205` (`MayVote`), `:321` (`gov.CommitteeVoted`) | |
| `ViewAccepts` | `internal/chain/ratify.go:138` (`committeeAccepts`), `chain.Config` `CommitteeMinSize`, `CommitteeTerm` (`internal/chain/view.go`) set by `internal/engine/engine.go` | `BookSeats` is the code before it |
| `MempoolOk`, `Submit` | the node; the fake chain `internal/fakechain/txpool.go:20` (`txpool.submit`), `:54` (`unelected`) | |
| `LedgerOk`, `Boundary` | the node; the fake chain `internal/fakechain/state.go:295` (certificates), `internal/fakechain/ratify.go:243` (`committeeTally`) | not continuum code |
| `Forge`, `NextEpoch`, `Rollback`, `Follow`, `Resign`, `Done` | the node and the run | not code |

### Drift

Formal ledger spec at `f8059737f1db`; cardano-ledger at `085b8cc6b17c`.

| Id | Spec or code | Model | Why | Config |
|---|---|---|---|---|
| C1 | `Ledger.lagda.md` LEDGER-V, `Certs.lagda.md` GOVCERT-ccreghot, `Gov.lagda.md` GOV-Vote and `isRegistered` | as written, for one action and key hashes | - | all |
| C2 | `Ratify.lagda.md` `AcceptedByCC`, `threshold` (ChangePParams: the committee's quorum, or 2 with no committee) | as written; DReps and pools always pass A | the committee is what is modelled | all |
| C3 | `Epoch.lagda.md` EPOCH, `Ratify.lagda.md` RATIFY-*, `Enact.lagda.md` Enact-NoConf, Enact-UpdComm | as written for A and E, E first (`govActionPriority`), an accepted E delaying A | - | all |
| C4 | cardano-ledger `Mempool.hs` `mempoolTransition`, `unelectedCommitteeVoters` | a separate layer before LEDGER, judged on the tip plus the mempool | the Agda spec has no mempool | all |
| C5 | cardano-ledger GOV from major 11 checks elected voters after certificates | no check beyond the Agda's | the Agda's `isRegistered` already restricts to the enacted committee | `CommitteeFork` |
| C6 | the protocol version moves by a ratified hard fork | moves at a fixed boundary | `HardFork.tla` checks the fork | `CommitteeFork` |
| C7 | the view can lag the node across a boundary | the view catches up before each boundary | a vote judged on a lagging view across its action's last boundary is `ParamChange.tla`'s `VotesInTime` | all |
| C8 | cardano-ledger (`f649f975`, `Rules/Epoch.hs` `updateCommitteeState`) drops the hot keys, resignations included, of members no longer in the committee at each boundary; the Agda's `ccHotKeys` is never pruned | the Agda, as written | a removed seat is refused by `isRegistered` either way; the two differ only for a member removed and later re-elected, which can re-authorise in cardano-ledger but not in the spec, and no Env re-elects | `CommitteeRemoveBug` |
| C9 | the proposer chooses among due seats by expiry, then seat | the lowest due seat | one action | all |

## Reading a formula literally

The "In English" comments use the house readings from
`specs/engine-recovery/README.md`.
