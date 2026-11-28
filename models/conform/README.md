# models/conform: replaying model traces against the Agda spec

The governance models cite the formal ledger spec rule by rule, but a
citation is a reading. `make models-conform` checks the reading: it runs
TLC over the models, translates each ledger step of each trace into the
inputs of the Haskell code extracted from the Agda spec, and requires the
spec to decide every step as the model did.

Models replayed:

- [`specs/committee`](../specs/committee/README.md), every config;
- [`specs/governance-change`](../specs/governance-change/README.md)'s
  `HardFork.tla`, every `HardFork*.cfg`.

`ParamChange.tla` is not replayed: its ledger is the fake chain's, which
moves the parameter-change root at the ratifying boundary rather than the
next (its drift G1, deliberate), so a step-by-step replay would only
re-find that drift. `HardFork.tla` holds the same parameter-change chain
with the spec's timing (its H1, H6).

## What is checked

For each passing config, `WALKS` random simulation walks (TLC `-simulate`,
seeds 1 to `WALKS`), each to the run's last epoch: every step in them is
one the model allows. For each `*Bug.cfg`, the counterexample for the
property it names, which ends in the step the model forbids. The wrappers
[`CommitteeObs.tla`](CommitteeObs.tla) and [`HardForkObs.tla`](HardForkObs.tla)
add one history variable, `obs`, naming what each step decided; they add
no behaviour.

| Model step | Spec inputs | Required |
|---|---|---|
| committee: a block | `certsStep` (CERTS with `allColdCreds`) then `govStep` (GOVS) on the certificate state after the certificates: LEDGER-V | accepted |
| committee: a refused submission | the same, behind the mempool the model judged it behind | the spec's verdict is the model's ledger layer's (`ledger` in the refusal); the mempool layer has no Agda counterpart |
| committee: a boundary | EPOCH's governance part: the enact state ratified at the boundary before comes into force, its removals go, `ratifyStep` (RATIFIES) runs over the rest; `acceptedByCC` on A | the committee in force, the actions held, `AcceptedByCC`, the removals and the ratified committee are the model's |
| committee: a rollback | the replay drops its last state | - |
| HardFork: a proposal landing | `govStep` with the proposal (GOV-Propose: `validHFAction`, `hasParent`) | accepted exactly when the model accepted it |
| HardFork: an action's votes passing | the committee's one seat votes yes (`govStep`, GOV-Vote), when the spec still holds the action | accepted |
| HardFork: a boundary | as for the committee | the version and both roots in force, those ratified, and the removals are the model's |

Before the traces, the image must report every disagreement in
[`testdata/negative.script`](testdata/negative.script) (a vote before its
authorisation, a bundled authorisation and vote the model calls
ledger-invalid, a boundary that ignores `ccMinSize`, a version skip, a
wrong predecessor, a fork enacted a boundary early) and no more: a replay
that cannot disagree checks nothing.

The replay's ledger is set up so that the model's abstractions are exact:
committee seat s's cold credential is key hash `100 + s` and its hot key
`200 + s`; the DReps' and pools' thresholds are 0 (met with no stake) for
the actions the models let pass, and 1 (never met) for an Env action that
must not pass; the HardFork replay has one committee seat, authorised at
genesis, with `ccMinSize` 1, so an action passes exactly when the model's
`Approve` fired. The protocol parameters are mainnet-like; deposits are 0.

## Result

At `WALKS=10` (26 configs, 116 traces), 1,895 steps checked, 0
disagreements; the negative script's 6 disagreements all reported. The
replay agrees with the model's
reading of the spec, in particular that a committee vote carrying its own
hot-key authorisation is valid under the spec's LEDGER rule
(`CommitteeBundleBug`'s refusal is the mempool's alone), and that the
ledger accepts nothing with fewer active seats than `ccMinSize`
(`CommitteeBookSeatsBug`).

## Toolchain

[`Dockerfile`](Dockerfile) pins everything:

- GHC 9.6.7 and cabal-install 3.14.1.1: the official `haskell` image by its
  multi-architecture index digest;
- the spec: formal-ledger-specifications `master-artifacts` at `9d5f0538`,
  whose commit is "Artifacts generated from f8059737f1db...", the spec
  commit every model cites; the build refuses any other generating commit.
  That branch carries the Haskell the spec's own CI extracts with Agda
  (`nix build .#hs-src`), so no Agda or Nix toolchain is needed here;
- the one Hackage dependency, `ieee` 0.7, under a pinned `index-state`
  ([`cabal.project`](cabal.project)).

[`replay/`](replay) is the replay (`agda-replay`, reading the script on
stdin). `continuum conform` (`internal/conform`) writes the script from
the traces. [`../scripts/conform.sh`](../scripts/conform.sh) drives it all;
it needs Docker and `make models-install`, and takes the TLC lock the
model runner uses. The image build compiles the extracted spec, about four
minutes on a laptop; later builds reuse the layer.

CI: `.github/workflows/models-conform.yml`, manual dispatch only; a nightly
schedule is one line in it.
