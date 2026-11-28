// Package conform turns TLC traces of the governance models into the replay
// script that models/conform/replay runs against the Haskell extracted
// from the Agda formal ledger spec: the committee model
// (models/specs/committee, run under models/conform/CommitteeObs.tla) by
// Write, and governance-change's HardFork.tla (under HardForkObs.tla) by
// WriteFork.
//
// Each trace state carries obs, what the model decided on the step into it.
// For the committee: a block's transaction (the ledger accepts it), a
// refused submission with the ledger layer's verdict and the mempool ahead
// of it, a boundary's AcceptedByCC judgement with what it removes and
// enacts, or a rollback. For HardFork.tla: a proposal landing or refused,
// the votes on an action passing, or a boundary's enact state.
// The script repeats those decisions one line per step, so the replay can
// require the spec to make each one the same way. The translation is
// pure: it reads decoded traces and writes text.
package conform
