# price-feedback

ADA/USD is engine state: each step's net order flow, what the wallets
bought less what they sold, moves the next step's price, beside the
exogenous walk and a weak pull to a fundamental. `PriceFeedback.tla` checks
the loop on a discretised log price: the price stays in a band with no floor
or cap in the rules, dip buying lifts any crash back above a threshold
against the worst bounded shocks, an order fills at the price quoted for its
step, and a restart loses no flow.

Run it with `make models` (all models) or
`models/scripts/run-model.sh specs/price-feedback`.

Models cardano-continuum at `666b14f`.

## The result in one paragraph

The price leans back only because the population does: dip buyers and
holders under water buy more the deeper the fall, profit takers sell more
the higher the rise, and their saturating impact beats the walk's largest
shock past a few ticks from the fundamental. The pull to the fundamental is
kept weak, one tick, no more than a shock, so it cannot recover a crash on
its own (`PriceFeedbackNoFlowBug`), and neither can the old exogenous walk
(`PriceFeedbackExogenousBug`); momentum and forced sales alone feed a fall
out of the band (`PriceFeedbackMomentumBug`). The engine's step order,
quote, then orders at that quote, then the price move from their flow, is
what keeps fills from seeing a price their own flow made
(`PriceFeedbackLookAheadBug`), and the snapshot must carry the step's
pending flow (`PriceFeedbackLossySnapshotBug`).

## What is modelled

- **The price**: log price `lp` in integer ticks, the fundamental at
  `Fund`, the band `Lo..Hi`, any start in `Starts`.
- **A step** in three phases: `Quote` (the engine has advanced to the
  step), `Orders` (every flow rule fills at the step's price, with or without
  a forced sale), `Move` (noise in `-Shock..Shock`, the pull, the impact).
- **The flow rules**: DCA buys a constant, dip buyers buy `Dip` per tick
  under the fundamental, profit takers sell `Take` per tick over it,
  momentum buys or sells `Mom` with the last move, a forced sale sells
  `Forced` in any step.
- **The exchanges' float change** in the step (chain state) against the
  engine's pending buy and sell (engine state).
- **A restart**: the engine's state round-tripped through the snapshot and
  the log tail, which reproduces it exactly when the snapshot is whole; the
  chain's float survives it.

## What is not modelled

- Order sizes, wallets, venues, currencies and spreads: the flow rules are
  the aggregate the agendas and households produce.
- Exchange floats running dry, refills, births and deaths.
- The fundamental's trend, the regime and jumps (the noise bounds a
  step's exogenous move instead), the tanh's shape (saturation only).
- No rule of the Agda formal ledger specification applies: the price is off
  chain, and no ledger rule governs it.

## Code map

| Action | Code | What it stands for |
| --- | --- | --- |
| `Quote` | internal/engine/engine.go:407 `run` calls `Price.Advance`; internal/engine/internal/cohort/price.go:35 `Price.Advance`; internal/market/price.go:116 `Price.Advance` | every event at a step reads the step's price |
| `Orders` | internal/agenda/trade.go:72 `trade` (momentum pull, a holder's dip buying), :94 `sell` (profit taking, panic); internal/household/household.go:160 `Tranche` (DCA, Dip, Momentum styles); internal/engine/intents.go:140 `money` (forced sale); internal/engine/intents.go:79 `start` calls internal/engine/internal/cohort/price.go:55 `Price.Fill`, internal/market/price.go:154 `Price.Fill` | each submitted trade adds its ADA to the step's flow at the step's price |
| `Move` | internal/market/price.go:128 `Price.next` | walk + pull + impact makes the next step's price |
| `Crash` | internal/engine/engine.go:263 `Snapshot` (`snapshot.Price`), internal/engine/state.go:69 `Restore`; internal/market/price.go:164 `Save`, :171 `Load` | the price state, pending flow included, survives a restart |
| `Bounded`, `Recovers` | internal/market/price_test.go `TestPriceStaysBounded`, `TestDipBuyingRecovers` | the same properties on the real price with the default parameters |
| `NoLookAhead` | internal/market/price_test.go `TestFillMovesOnlyTheNextStep` | a fill never moves its own step's price |
| `FlowConserved` | internal/market/price_test.go `TestSaveLoadContinues`; internal/engine/determinism_test.go `replayQuotes` | the snapshot and the log carry every input the price depends on |

## Drift

| Code | Model | Why | Config |
| --- | --- | --- | --- |
| impact is `impact * tanh(flow / depth)` | flow over `Depth` truncated, clamped at `MaxImpact` | saturation is what bounds a step; the curve's shape is not | - |
| the pull is `kappa (ln F - ln P) dt` | one tick toward `Fund` past `KGap` | weak means no stronger than a shock: the property that recovery needs the flow | `PriceFeedbackNoFlowBug` |
| the walk is a regime-switching random walk with jumps | adversarial noise in `-Shock..Shock` | recovery must hold against the worst bounded shock, not on average | `PriceFeedbackExogenousBug` |
| a trade counts at submission, even if it later gives up | every order fills | a refused order's flow is small and the rule is where it counts, not whether | - |
| reads past the engine's step are forecasts (the walk's moves from today's price) | not modelled | hazards thin against them and they move nothing | - |
| a restart loads the snapshot and replays the log tail | the state round-tripped through save and load | replay is deterministic, so the two agree exactly (specs/engine-recovery) | `PriceFeedbackLossySnapshotBug` |

## Invariants and properties

| Invariant | Says | Broken by |
| --- | --- | --- |
| `TypeOK` | every variable has its shape | - |
| `Bounded` | the price stays in `Lo..Hi`: no absorbing zero, no runaway | `PriceFeedbackMomentumBug` |
| `NoLookAhead` | every fill of a step was at the price quoted for it | `PriceFeedbackLookAheadBug` |
| `FlowConserved` | ADA bought = ADA sold + the exchanges' float change, step by step | `PriceFeedbackLossySnapshotBug` |
| `Recovers` (liveness, `FairSpec`) | from any price under `Threshold` the price gets back to it | `PriceFeedbackExogenousBug`, `PriceFeedbackNoFlowBug` |

## Configs

Every config: band `0..10`, fundamental 5, any start, threshold 4, shocks of
at most a tick, `KGap = 1`, `Depth = 2`, `MaxImpact = 2`, `Dca = 1`,
`Dip = 3`, `Take = 2`, `Mom = 2`, `Forced = 3`, one restart.

| Config | Mutation | Expected |
| --- | --- | --- |
| `PriceFeedback` | none | all invariants hold |
| `PriceFeedbackLive` | none | `Recovers` holds |
| `PriceFeedbackExogenousBug` | no impact, no pull: the old walk (`InBand` keeps it finite) | fails `Recovers`: the walk sits at a crash |
| `PriceFeedbackNoFlowBug` | the pull without the impact | fails `Recovers`: the pull and a shock cancel |
| `PriceFeedbackMomentumBug` | momentum and forced sales only | fails `Bounded`: a fall feeds itself |
| `PriceFeedbackLookAheadBug` | the price moves before the step's orders fill | fails `NoLookAhead` |
| `PriceFeedbackLossySnapshotBug` | the snapshot drops the pending flow | fails `FlowConserved`: a restart mid-step |

`verdicts.tsv` has the state counts. Gaps: the aggregate flow rules stand
for the agendas and households, whose real sensitivity to a drawdown
lab/price.ipynb measures from a run's Price records; exchange floats running
dry (a buy then has no venue) are not modelled.
