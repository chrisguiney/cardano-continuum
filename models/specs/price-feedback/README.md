# price-feedback

ADA/USD is engine state: each step's net order flow, what the wallets
bought less what they sold, less its moving average (the baseline), moves
the next step's price against a book as deep as the active wallets make it,
beside the exogenous walk and a weak pull to a fundamental.
`PriceFeedback.tla` checks the loop on a discretised log price: the price
stays in a band with no floor or cap in the rules, a strong enough dip
buying recovers a crash without the pull (kappa zero) against bounded
adversarial shocks, an order
fills at the price quoted for its step, a restart loses no flow, and the
standing buy of income invested every month does not ratchet the price.

Run it with `make models` (all models) or
`models/scripts/run-model.sh specs/price-feedback`.

Models cardano-continuum at `d55b047`.

## The result in one paragraph

The price leans back only because the population does: dip buyers buy more
the deeper the fall, profit takers sell more the higher the rise, and their
saturating impact beats the walk's shocks. Only the part of the flow that
departs from its baseline moves the price: without the baseline the standing
DCA buy lifts the price every step until it leaves the band
(`PriceFeedbackRawFlowBug`). The baseline is a high-pass filter, and that
costs something the old model did not show: a dip buying that lasts is
absorbed as normal, so the flow recovers a crash only while the baseline is
slow against the recovery (`PriceFeedbackFastBaselineBug`), and it lifts the
price back to the level the baseline knew, not to the fundamental. Against
an adversary that pushes forever the absorbed flow would lose, so the
model's adversary has a budget, `MaxNoise` steps of noise or forced sales,
standing for a walk whose noise has mean zero. A weak pull alone is too
slow (`PriceFeedbackNoFlowBug`), the old exogenous walk never recovers
(`PriceFeedbackExogenousBug`), momentum and forced sales alone feed a fall
out of the band (`PriceFeedbackMomentumBug`). The engine's step order,
quote, then orders at that quote, then the price move from their flow, keeps
fills from seeing a price their own flow made (`PriceFeedbackLookAheadBug`),
and the snapshot must carry the step's pending flow
(`PriceFeedbackLossySnapshotBug`). Every config runs at one wallet and two:
the rules and the depth scale together, so the verdicts hold at both.

## What the engine does instead

The recovery properties hold for the model's flow, not the engine's. The
configs give dip buying `Dip = 3` ticks per tick of gap against a depth of
`WalletDepth = 2` per wallet, enough to beat the shocks. The engine's
population leans far less: fitted from a run's Price records its dip slope
is near zero or negative (momentum, panic selling and abandonment outweigh
the dip buyers, and most buys find no exchange with free ADA). With the
defaults, a 50% crash on seeds 7-9 at 200 wallets closes half its gap in
1.9-2.4 run hours with kappa 0.3 and not at all in 3 hours with kappa 0
(lab/price.ipynb, Measured half-lives). The pull does the recovering; the
flow moves the price but does not lift it back. `QuickRecovery` and
`Recovers` say what the loop can do with a population that buys dips, not
what the default population does.

## What is modelled

- **The price**: log price `lp` in integer ticks, the fundamental at
  `Fund`, the band `Lo..Hi`, a start in `Starts` with the baseline settled at
  its flow.
- **A step** in three phases: `Quote` (the engine has advanced to the
  step), `Orders` (every flow rule fills at the step's price, with or without
  a forced sale), `Move` (noise in `-Shock..Shock`, the pull, the impact of
  the excess over the baseline, the baseline's update), or `Jump` in place
  of a `Move` once (a crash or a pump to any price in `Jumps`).
- **The baseline**: `acc`, `Lag` times the moving average of the net flow
  saturated at `Sat` per wallet, so integer division tracks a slow average
  without stopping short.
- **The population**: `w` active wallets, fixed in a behaviour; every flow
  rule is per wallet times `w`, the depth `WalletDepth * w`.
- **The adversary's budget**: the market is calm until the jump, then
  `MaxNoise` steps may carry a noise tick or a forced sale.
- **The exchanges' float change** in the step (chain state) against the
  engine's pending buy and sell (engine state).
- **A restart**: the engine's state round-tripped through the snapshot and
  the log tail, which reproduces it exactly when the snapshot is whole; the
  chain's float survives it.

## What is not modelled

- Order sizes, venues, currencies and spreads: the flow rules are the
  aggregate the agendas and households produce.
- The moving average of the price the dip buyers read: the fundamental
  stands in for it, which holds while the average is slow against a
  recovery (markets.ada.average hours).
- Exchange floats running dry, refills, births and deaths.
- The fundamental's trend, the regime and jumps other than the one `Jump`
  (the noise bounds a step's exogenous move instead), the tanh's shape
  (saturation only).
- No rule of the Agda formal ledger specification applies: the price is off
  chain, and no ledger rule governs it.

## Code map

| Action | Code | What it stands for |
| --- | --- | --- |
| `Quote` | internal/engine/engine.go:430 `run` calls `Price.Advance`; internal/engine/internal/cohort/price.go:40 `Price.Advance` (the active wallets); internal/market/price.go:192 `Price.Advance` | every event at a step reads the step's price |
| `Orders` | internal/agenda/trade.go:77 `trade` (a holder buys under the average, a trader chases the trend, a holder's dip buying under water), :104 `sell` (profit taking, panic); internal/household/household.go:184 `Tranche`, :209 `Accrue` (Dip from savings, DCA, Momentum); internal/engine/intents.go:140 `money` (forced sale); internal/engine/intents.go:79 `start` calls internal/engine/internal/cohort/price.go:64 `Price.Fill`, internal/market/price.go:248 `Price.Fill` | each submitted trade adds its ADA to the step's flow at the step's price |
| `Move` | internal/market/price.go:207 `Price.next`; internal/market/curve.go:136 `curve.step` (news and noise) | walk + pull + impact of the excess over the baseline makes the next step's price; the baseline averages the flow in |
| `Jump` | internal/market/curve.go:136 `curve.step` (`markets.ada.shocks`) | an exogenous move of the price larger than a step's noise: a crash, which leaves the fundamental where it was |
| `Crash` | internal/engine/engine.go:267 `Snapshot` (`snapshot.Price`), internal/engine/state.go:40 `Restore`; internal/market/price.go:258 `Save`, :265 `Load` | the price state, pending flow and baseline included, survives a restart |
| `Bounded`, `QuickRecovery`, `Recovers` | internal/market/price_test.go `TestPriceStaysBounded`, `TestDipBuyingRecovers`, `TestSurgeMoves`; internal/market/split_test.go `TestCrashHealsAtKappa` | the same properties on the real price, the band on the gap to the fundamental |
| rule 5 (`raw_flow`) | internal/market/price_test.go `TestBiasDoesNotRatchet`, `TestImpactTelescopes` | a standing net buy stops moving the price once the baseline has it |
| `Depth` | internal/market/price_test.go `TestDepthScalesWithWallets` | ten times the wallets trading ten times the flow walk the same price |
| `NoLookAhead` | internal/market/price_test.go `TestFillMovesOnlyTheNextStep` | a fill never moves its own step's price |
| `FlowConserved` | internal/market/price_test.go `TestSaveLoadContinues`; internal/engine/determinism_test.go `replayQuotes` | the snapshot and the log carry every input the price depends on |

## Drift

| Code | Model | Why | Config |
| --- | --- | --- | --- |
| a step's flow, in depths, saturates as `tanh(flow / depth)`, the baseline averages that, and the impact is linear in its excess, at most twice `impact` | the flow clamped at `Sat` per wallet, the excess over `WalletDepth * w` truncated and clamped at `MaxImpact` | saturation is what bounds a step and a whale's echo (internal/market/price_test.go `TestWhaleEchoIsBounded`); the curve's shape is not, and the configs' flows stay under `Sat` | - |
| the baseline is in depths, so a growing population adds no excess (`TestGrowthDoesNotRatchet`) | the baseline is in ADA at a population fixed in a behaviour | at a fixed `w` the two are the same | - |
| the baseline starts at zero, so a run's opening lifts the price once while it catches up | the baseline starts settled at the start's flow | the opening is a one-off the code documents (price.go `Price`); the model checks the settled market a crash lands in | `PriceFeedbackRawFlowBug` |
| dip buyers read the price's moving average over `markets.ada.average` | dip buying per tick under `Fund` | the average is slow against a recovery; a fast one would act like the fast baseline | `PriceFeedbackFastBaselineBug` |
| the pull is `kappa (ln F - ln P) dt` toward a fundamental that news moves, 0.3 an hour by default | `Kappa` ticks toward a fixed `Fund` past `KGap`, 0 in the main configs | the claim checked is that a strong dip buying recovers a crash without the pull (the engine's does not, see above); a tick-a-step pull alone is shown too slow | `PriceFeedbackNoFlowBug` |
| the walk is news, which moves the fundamental and the price together (`news_vol`, jumps, the regime), plus noise, which moves the price alone (`noise_vol`) | adversarial noise in `-Shock..Shock` for `MaxNoise` steps after the jump | mean-zero noise cannot push one way forever; an unbounded adversary outlasts any flow a baseline absorbs | `PriceFeedbackExogenousBug` |
| the fundamental moves with news, so the price is not bounded around a fixed level; the gap `ln P - ln F` is (`TestPriceStaysBounded`) | `Fund` is fixed and `Bounded` is a band around it | news moves price and fundamental by the same amount, so the gap the model's price stands for, and every property of it, is unchanged; the model's band is the gap's | - |
| a trade counts at submission, even if it later gives up | every order fills | a refused order's flow is small and the rule is where it counts, not whether | - |
| reads past the engine's step are forecasts (the walk's moves from today's price) | not modelled | hazards thin against them and they move nothing | - |
| a restart loads the snapshot and replays the log tail | the state round-tripped through save and load | replay is deterministic, so the two agree exactly (specs/engine-recovery) | `PriceFeedbackLossySnapshotBug` |

## Invariants and properties

| Invariant | Says | Broken by |
| --- | --- | --- |
| `TypeOK` | every variable has its shape | - |
| `Bounded` | the price stays in `Lo..Hi`: no absorbing zero, no runaway | `PriceFeedbackMomentumBug`, `PriceFeedbackRawFlowBug` |
| `NoLookAhead` | every fill of a step was at the price quoted for it | `PriceFeedbackLookAheadBug` |
| `FlowConserved` | ADA bought = ADA sold + the exchanges' float change, step by step | `PriceFeedbackLossySnapshotBug` |
| `QuickRecovery` | a crash is back within `Tol` of the price before it in `Within` steps | `PriceFeedbackNoFlowBug`, `PriceFeedbackFastBaselineBug` |
| `Recovers` (liveness, `FairSpec`) | every crash gets back within `Tol` of the price before it | `PriceFeedbackExogenousBug` |

## Configs

Every config: band `0..10`, fundamental 5, start 5, one jump to any price in
`1..9`, `Tol = 1`, shocks of at most a tick in at most 4 steps, `Kappa = 0`,
`KGap = 1`, `Within = 4`, one or two wallets, `WalletDepth = 2`, `Lag = 8`,
`MaxImpact = 2`, `Sat = 32`, `Dca = 12`, `Dip = 3`, `Take = 2`, `Mom = 2`, `Forced = 3`,
one restart.

| Config | Mutation | Expected |
| --- | --- | --- |
| `PriceFeedback` | none | all invariants hold |
| `PriceFeedbackLive` | none | `Recovers` holds |
| `PriceFeedbackExogenousBug` | no impact, no pull: the old walk | fails `Recovers`: the walk sits at a crash |
| `PriceFeedbackNoFlowBug` | the pull (`Kappa = 1`) without the impact | fails `QuickRecovery`: the pull is no faster than a shock |
| `PriceFeedbackMomentumBug` | momentum and forced sales only | fails `Bounded`: a fall feeds itself |
| `PriceFeedbackLookAheadBug` | the price moves before the step's orders fill | fails `NoLookAhead` |
| `PriceFeedbackLossySnapshotBug` | the snapshot drops the pending flow | fails `FlowConserved`: a restart mid-step |
| `PriceFeedbackRawFlowBug` | no baseline: the whole flow moves the price | fails `Bounded`: the standing DCA buy ratchets it out of the band |
| `PriceFeedbackFastBaselineBug` | none, `Lag = 2` | fails `QuickRecovery`: the baseline absorbs the dip buying first |

`verdicts.tsv` has the state counts. Gaps: the aggregate flow rules stand
for the agendas and households, whose real sensitivity to a drawdown
lab/price.ipynb measures from a run's Price records; exchange floats running
dry (a buy then has no venue) are not modelled, and in the default runs they
do bind: most buy decisions find no exchange with free ADA.
