# price-feedback

ADA/USD is engine state, a dealer market: each step's excess demand, the
ADA the wallets wanted to buy (filled or not) less what they wanted to sell
less a supply stream from outside the population, moves the next step's
price against a book as deep as the active wallets make it, beside the
exogenous walk and a weak pull to a fundamental. The supply restocks the
exchanges' floats, which pay the buys out; a buy they cannot pay is
refused on chain but still heard.
`PriceFeedback.tla` checks the loop on a discretised log price: the price
stays in a band with no floor or cap in the rules, the start is the
resting price, a strong enough dip buying recovers a crash without the
pull (kappa zero) against bounded adversarial shocks, an order is quoted
the price of its step, a restart loses no flow, the ADA the floats pay
out is what they took in and were restocked with, the traders' panic
sells once per episode, a book that thins in turmoil keeps the price in
the band only because it has a floor, trades drawing trades
(excitation) keep it there only while the boost they give is mild, and
the trading clock, which bunches the walk's noise into fewer, bigger
steps, leaves it there unless excitation and a thin book meet a busy
step.

Run it with `make models` (all models) or
`models/scripts/run-model.sh specs/price-feedback`.

Models cardano-continuum at `bd82175`.

## The result in one paragraph

The price leans back only because the population and the supply do: dip
buyers buy more the deeper the fall, profit takers sell more the higher the
rise, the supply offers more above the fundamental, and their saturating
impact beats the walk's shocks. The supply is what stops the standing DCA
buy from ratcheting the price: with S0 equal to the standing buy the start
rests (`Rests`), with a supply short of it by more than a depth it does not
(`PriceFeedbackShortSupplyBug`), and with no supply at all the standing buy
lifts the price every step until it leaves the band
(`PriceFeedbackRawFlowBug`). Against an adversary that pushes forever the
flow would lose, so the model's adversary has a budget, `MaxNoise` steps
of noise or forced sales, standing for a walk whose noise has mean zero. A
weak pull alone is too slow (`PriceFeedbackNoFlowBug`), the old exogenous
walk never recovers (`PriceFeedbackExogenousBug`), momentum and forced
sales alone feed a fall out of the band (`PriceFeedbackMomentumBug`). The
engine's step order, quote, then orders at that quote, then the restock,
then the price move from their excess, keeps orders from seeing a price
their own flow made (`PriceFeedbackLookAheadBug`), and the snapshot must
carry the step's pending flow (`PriceFeedbackLossySnapshotBug`). Every
config runs at one wallet and two: the rules, the supply and the depth
scale together, so the verdicts hold at both. The traders' panic, each
threshold class selling once per episode, leaves every verdict as it was;
a class that panics every step its trigger holds sells more than once
(`PriceFeedbackNoRefractoryBug`), and where the dip buying is weak its
sale feeds the fall that keeps it triggered, out of the band
(`PriceFeedbackAvalancheBug`), while the once-per-episode rule stays in
it (`PriceFeedbackWeakDip`). The book that thins after a large move, the
step's noise and excess moving 5/3 as far (1/dmin at the code's 0.6),
leaves every verdict of the main configs as it was; with no floor, the book
thinning again every turbulent step, a crash's aftermath leaves the band
(`PriceFeedbackNoFloorBug`). Where the dip buying is weak, the thin book
right after a crash is where both panic classes and a forced sale land, and
two thirds again of their excess takes the price out of the band even with the
panic once per episode (`PriceFeedbackWeakDipThinBug`): the floor bounds a
step, not a cascade that the flow does not lean against. Excitation, an
agenda side's flow boosted after that side traded and damped after
neither did (keep_rate's background), leaves every verdict of the main
configs as it was at a boost of 5/4 and a damping of 3/4
(`PriceFeedbackExcite`, `PriceFeedbackExciteLive`); at 3/2 and 1/2 a pump's
profit taking and the fall back's momentum heat the sales, the next fall's
panics land hot on dip buying only the sales have warmed, and the price
leaves the band even with strong dip buying
(`PriceFeedbackExciteStrongBug`). Where the dip buying is weak, a boost of
5/4 is enough: the once-per-episode panic that kept `PriceFeedbackWeakDip`
in the band no longer does (`PriceFeedbackWeakDipExciteBug`), and the thin
book's cascade still leaves it (`PriceFeedbackWeakDipThinExciteBug`).
Excitation adds no new way out of the band to a market whose dip buying
swamps the panic; it widens the ones the panic and the thin book open.
The trading clock lets a busy step carry up to `Busy` ticks of noise at the
cost of its square in the noise budget, so it moves the walk's variance
between steps without adding any. With one busy step of two ticks the
main configs and the weak dip buying with a whole book keep their
verdicts (`PriceFeedbackClock`, `PriceFeedbackWeakDipClock`), and the thin
book's exit where the dip buying is weak comes no sooner; but with
excitation at 5/4 the clock bunches the noise into one step on a pump's
fall back, where the thin book moves it 5/3 as far and the heated sales
and the panics follow it out of the band, strong dip buying or not
(`PriceFeedbackExciteClockBug`). At the old floor, 3/2, the same market
stays in the band.

## What the engine does instead

The recovery properties hold for the model's flow, not the engine's. The
configs give dip buying `Dip = 3` ticks per tick of gap against a depth of
`WalletDepth = 2` per wallet, enough to beat the shocks. In the engine the
households' fiat-sized buying is what leans: a sum of money buys more ADA
the cheaper ADA is, so with the wanted flow counted it heals a crash far
faster than kappa (lab/closed.ipynb sections 6 and 9). The engine's wanted
flow is much lumpier than the model's per-step rules: a step's excess
saturates through tanh, so a few large orders count for less than their
ADA, and the resting price is where the steps' saturated excess averages
zero, not where the mean wanted flow meets the supply.

## What is modelled

- **The price**: log price `lp` in integer ticks, the fundamental at
  `Fund`, the band `Lo..Hi`, a start in `Starts`, at rest.
- **A step** in four phases: `Quote` (the engine has advanced to the
  step), `Orders` (every flow rule is heard at the step's price, with or
  without a forced sale, and the floats pay what they can), `Restock` (the
  supply into the floats and a pull of the floats toward `Target`), `Move`
  (noise in `-Shock..Shock`, the pull, the impact of the excess demand), or
  `Jump` in place of a `Move` once (a crash or a pump to any price in
  `Jumps`).
- **The supply**: `S0` per wallet at the fundamental, `Eta` more per tick
  over it, never negative.
- **The floats**: one float for every exchange, `Target` per wallet at the
  start; a buy beyond what it holds and the step's sales bring in is
  refused, and heard.
- **The population**: `w` active wallets, fixed in a behaviour; every flow
  rule and the supply are per wallet times `w`, the depth
  `WalletDepth * w`.
- **The book's thinning**: a move of more than `ThinAt` ticks thins the
  next step's book, whose noise and excess over the depth move
  `ThinNum/ThinDen` as far (the impact still clamped at `MaxImpact`); a
  quiet move refills it, and a jump meets no book.
- **The trading clock**: a busy step's noise may reach `Busy` ticks and
  spends `ceil(n^2 / Shock^2)` of the `MaxNoise` budget, a step of at most
  `Shock` one; `Busy = Shock` is no clock.
- **The excitation**: the agendas' part of each side, dip buying, profit
  taking, momentum and the panic, but not the households' DCA and forced
  sales, is `ExHot/ExDen` as large in a step after that side's agendas
  traded, whole after only the other side's did, and `ExCold/ExDen` after
  neither did; `ExHot = ExCold = ExDen` is none, the heat then constant.
- **The panic**: threshold classes `Thresholds`, ticks of fall over the
  last `Window` moves; a triggered, armed class sells `Panic` a wallet and
  fires, and re-arms once the fall no longer reaches its threshold.
- **The adversary's budget**: the market is calm until the jump, then
  `MaxNoise` steps may carry a noise tick or a forced sale.
- **The floats' level and change in the step** (chain state) against the
  engine's pending wanted buy, wanted sale and paid-out buy (engine state).
- **A restart**: the engine's state round-tripped through the snapshot and
  the log tail, which reproduces it exactly when the snapshot is whole; the
  chain's floats survive it.

## What is not modelled

- Order sizes, venues, currencies and spreads: the flow rules are the
  aggregate the agendas and households produce.
- The exchanges one by one: one float stands for them all, restocked
  every step rather than once a minute each.
- The moving average of the price the dip buyers read: the fundamental
  stands in for it, which holds while the average is slow against a
  recovery (markets.ada.average hours).
- News moving the fundamental, the fundamental's trend, the regime and
  jumps other than the one `Jump` (the noise bounds a step's exogenous move
  instead), the tanh's shape (saturation only), births and deaths.
- The panic's refractory time (a class re-arms as soon as its trigger
  clears; the code also waits `markets.panic.refractory`), its thresholds
  in sds of the recent volatility (ticks here) and their spread over the
  wallets (a few classes stand for the exponential).
- The excitation's heat as a number (three levels stand for it), its
  decay over `markets.ada.excite.span`, the branching matrix's entries and
  the background the boost divides by, and attention: a move's size draws
  no trading here.
- No rule of the Agda formal ledger specification applies: the price is off
  chain, and no ledger rule governs it.

## Code map

| Action | Code | What it stands for |
| --- | --- | --- |
| `Quote` | internal/engine/engine.go:440 `run` calls `Price.Advance`; internal/engine/internal/cohort/price.go:40 `Price.Advance` (the active wallets); internal/market/price.go:300 `Price.Advance` | every event at a step reads the step's price |
| `Orders` | internal/agenda/trade.go:111 `trade` (a holder buys under the average, a trader chases the trend, a holder's dip buying under water), :186 `sell` (the disposition curve, a trader's panic); internal/agenda/agenda.go:217 `Decide` and internal/agenda/trade.go:138 `excite` (the excitation's boost on the sale and buy scores), internal/engine/view.go:97 `Boost`, internal/market/price.go:385 `Price.Boost`, internal/market/excite.go:128 `boost`; internal/engine/internal/cohort/desk.go `Position` (the trigger, re-arming) and `Panicked`; internal/market/price.go `Price.Fall`, internal/market/alarm.go `Alarm`; internal/household/household.go:184 `Tranche`, :209 `Accrue` (Dip from savings, DCA, Momentum); internal/engine/intents.go:168 `money`, :195 `trade` (a tranche heard paid or not, a forced sale heard as forced); internal/engine/intents.go:37 `intend` and :69 `want` (an agenda trade heard and counted, internal/market/price.go:399 `Price.Count`); internal/engine/engine.go:498 (a decision's unexcited chances, internal/market/price.go:415 `Price.Expect`); internal/engine/internal/intent/choose.go:238 `prepareTrade` (a buy no venue can pay is refused and returned with what it wanted); internal/engine/internal/cohort/price.go:72 `Price.Want`, internal/market/price.go:449 `Price.Want`; internal/engine/intents.go:83 `start` calls `Price.Fill` (volume) | every order adds what it wanted to the step's excess demand at the step's price, the agendas' scores boosted by the heat earlier trades left, and the floats pay what they can |
| `Restock` | internal/engine/internal/restock/restock.go:191 `Round`, :245 `Due` | the supply the price accrued and a pull of each float toward its target, paid by the source on chain |
| `Move` | internal/market/price.go:314 `Price.next`, `Price.share` (the book's share); internal/market/excite.go:164 `advance` (the step's trades heat the next); internal/market/curve.go:147 `curve.step` (news and noise, on the trading clock) | walk + pull + impact of the excess demand makes the next step's price, the walk and the excess through the thinned book |
| `Jump` | internal/market/curve.go:147 `curve.step` (`markets.ada.shocks`) | an exogenous move of the price larger than a step's noise: a crash, which leaves the fundamental where it was |
| `Crash` | internal/engine/engine.go:271 `Snapshot` (`snapshot.Price`, `snapshot.Stock`), internal/engine/state.go:40 `Restore`; internal/market/price.go:479 `Save`, :491 `Load` (the excitation's state with it) | the price state, pending wanted flow included, survives a restart |
| `PanicOnce` | internal/market/alarm_test.go `TestAlarmFiresOncePerEpisode`; internal/engine/populations_test.go `TestMarketsPanicIsABurstThatEnds`, `TestPanicLoopGainIsUnderOne` | a wallet panics once per run of steps its trigger holds, and the cascade's gain stays under one |
| `Bounded`, `QuickRecovery`, `Recovers` | internal/market/price_test.go `TestPriceStaysBounded`, `TestDipBuyingRecovers`, `TestHalvedPriceRecoversAtRateR`; internal/market/split_test.go `TestCrashHealsAtKappa` | the same properties on the real price, the band on the gap to the fundamental |
| `Rests` | internal/market/price_test.go `TestStartIsAFixedPoint`, `TestSupplyStopsTheRatchet` | the supply that matches the start's wanted net buying leaves the start where it is |
| `Depth` | internal/market/price_test.go `TestDepthScalesWithWallets`, `TestGrowthDoesNotRatchet` | ten times the wallets wanting ten times the flow walk the same price |
| `NoLookAhead` | internal/market/price_test.go `TestWantMovesOnlyTheNextStep` | an order never moves its own step's price |
| `FlowConserved` | internal/engine/populations_test.go `TestMarketsRestockHoldsTheFloats`; internal/market/price_test.go `TestSaveLoadContinues`; internal/engine/determinism_test.go `replayQuotes` | the snapshot and the log carry every input the price depends on, and the chain's floats move by what was sold, restocked and paid out |

## Drift

| Code | Model | Why | Config |
| --- | --- | --- | --- |
| a step's excess demand, in depths, saturates as `tanh(e)` and moves log price by `impact tanh(e)` | the excess clamped at `Sat` per wallet, over `WalletDepth * w`, truncated and clamped at `MaxImpact` | saturation is what bounds a step (internal/market/price_test.go `TestWhaleIsCapped`); the curve's shape is not, and the configs' flows stay under `Sat`. Truncation hides an excess under a depth, so `Rests` catches a supply short by a depth or more | `PriceFeedbackShortSupplyBug` |
| the wanted net flow is averaged over `markets.ada.smooth` seconds (a minute) before it meets the supply and tanh saturates the excess, so lumpy flow rests where its mean meets the supply | each step's flow is heard alone | the model's flow rules are smooth per-step aggregates, with no lumps to average; the average adds a lag of a few steps to the wanted flow, not to the supply, which carries most of the restoring gain | - |
| the supply is `s0 depth exp(eta (ln P - ln F))` | `S0 + Eta` per tick over `Fund`, at least zero | linear near the fundamental, which is where the configs' prices stay | - |
| each of the four exchanges is restocked once every `supply.every` seconds, a round waiting while one is in flight | one float, restocked every step by the step's supply and half its gap to `Target` | the batching moves when ADA reaches a float, not how much; the price hears the supply every step in both | - |
| fiat-sized buying (a tranche, a sum of money) buys more ADA the lower the price | dip buying per tick under `Fund` | both lean against the price; the model's slope is a constant | - |
| dip buyers read the price's moving average over `markets.ada.average` | dip buying per tick under `Fund` | the average is slow against a recovery | - |
| the pull is `kappa (ln F - ln P) dt` toward a fundamental that news moves, 0.3 an hour by default | `Kappa` ticks toward a fixed `Fund` past `KGap`, 0 in the main configs | the claim checked is that a strong dip buying recovers a crash without the pull; a tick-a-step pull alone is shown too slow | `PriceFeedbackNoFlowBug` |
| the walk is news, which moves the fundamental and the price together (`news_vol`, jumps, the regime), plus noise, which moves the price alone (`noise_vol`); the supply reads the fundamental, so the resting price follows a share eta/(1+eta) of the news | adversarial noise in `-Shock..Shock` for `MaxNoise` steps after the jump; `Fund` fixed | mean-zero noise cannot push one way forever; news moves price, fundamental and the supply's reference together, so the gap the model's price stands for is unchanged | `PriceFeedbackExogenousBug` |
| each step's news and noise draws are scaled by the root of a Gamma(activity, 1/activity) variance multiplier, mean 1, so a step is a Gaussian of random variance, unbounded (`markets.ada.activity`, 1.5) | a busy step of at most `Busy` ticks costs `ceil(n^2 / Shock^2)` of the `MaxNoise` budget | the budget stands for the walk's variance, which the clock keeps; one two-tick step is the bunching the configs check, not the clock's whole tail | `PriceFeedbackClock`, `PriceFeedbackExciteClockBug` |
| a trade is heard when it is decided, even if it is later refused or gives up | every order is heard and the floats pay what they can | the rule is where it counts, not whether it fills | - |
| reads past the engine's step are forecasts (the walk's moves from today's price) | not modelled | hazards thin against them and they move nothing | - |
| the book's share is `clamp(sigma_bar / sigma, dmin, 1)`, sigma the step returns' moving sd over `markets.ada.depth.window` (a step), and divides the news, noise and excess | thin (`ThinNum/ThinDen`) the step after a move past `ThinAt` ticks, whole after a quiet one | the share is continuous in the code and two-valued here; the model keeps its floor (1/dmin) and its one-step memory, which are what bound a step | `PriceFeedbackNoFloorBug`, `PriceFeedbackWeakDipThinBug` |
| the excitation multiplies each wallet's sale and buy scores by lambda / mu times an attention gain, a continuous Hawkes intensity over the agendas' counted trades, background from the decisions' chances (profile.Excite) | an agenda side's flow times `ExHot/ExDen` after it traded, whole after only the other side did, `ExCold/ExDen` after neither did | the boost the code gives is continuous and grows with the heat; the model bounds it by a constant either way, so a verdict at a boost holds for heat that stays under it, and the boost past which a config leaves the band is what is measured | `PriceFeedbackExcite`, `PriceFeedbackExciteStrongBug`, `PriceFeedbackWeakDipExciteBug` |
| a restart loads the snapshot and replays the log tail | the state round-tripped through save and load | replay is deterministic, so the two agree exactly (specs/engine-recovery) | `PriceFeedbackLossySnapshotBug` |

## Invariants and properties

| Invariant | Says | Broken by |
| --- | --- | --- |
| `TypeOK` | every variable has its shape | - |
| `Bounded` | the price stays in `Lo..Hi`: no absorbing zero, no runaway | `PriceFeedbackMomentumBug`, `PriceFeedbackRawFlowBug`, `PriceFeedbackAvalancheBug`, `PriceFeedbackNoFloorBug`, `PriceFeedbackWeakDipThinBug`, `PriceFeedbackExciteStrongBug`, `PriceFeedbackWeakDipExciteBug`, `PriceFeedbackWeakDipThinExciteBug` |
| `Rests` | until the first jump the price stays at its start: the supply meets the standing buy | `PriceFeedbackShortSupplyBug` |
| `PanicOnce` | each threshold class panics at most once per episode | `PriceFeedbackNoRefractoryBug` |
| `NoLookAhead` | every order of a step was quoted the price quoted for it | `PriceFeedbackLookAheadBug` |
| `FlowConserved` | ADA paid out = ADA sold + restocked - the floats' change, step by step | `PriceFeedbackLossySnapshotBug` |
| `QuickRecovery` | a crash is back within `Tol` of the price before it in `Within` steps | `PriceFeedbackNoFlowBug` |
| `Recovers` (liveness, `FairSpec`) | every crash gets back within `Tol` of the price before it | `PriceFeedbackExogenousBug` |

## Configs

Every config: band `0..10`, fundamental 5, start 5, one jump to any price in
`1..9`, `Tol = 1`, shocks of at most a tick in at most 4 steps, `Kappa = 0`,
`KGap = 1`, `Within = 4`, one or two wallets, `WalletDepth = 2`,
`MaxImpact = 2`, `Sat = 32`, `Dca = 12`, `Dip = 3`, `Take = 2`, `Mom = 2`,
`Forced = 3`, `S0 = 12`, `Eta = 1`, `Target = 24`, `RhoLag = 2`, one restart,
the panic on: `Thresholds = {1, 2, 3}`, `Window = 3`, `Panic = 2`, and the
book thinning past `ThinAt = 1` by `ThinNum/ThinDen = 5/3`, except where
a row says the book keeps its depth (`ThinNum = ThinDen = 1`), no
excitation (`ExHot = ExCold = ExDen = 1`) except where a row sets one, and
no trading clock (`Busy = Shock = 1`) except where a row sets one.

| Config | Mutation | Expected |
| --- | --- | --- |
| `PriceFeedback` | none | all invariants hold |
| `PriceFeedbackLive` | none | `Recovers` holds |
| `PriceFeedbackExogenousBug` | no impact, no pull: the old walk | fails `Recovers`: the walk sits at a crash |
| `PriceFeedbackNoFlowBug` | the pull (`Kappa = 1`) without the impact | fails `QuickRecovery`: the pull is no faster than a shock |
| `PriceFeedbackMomentumBug` | momentum and forced sales only, no supply | fails `Bounded`: a fall feeds itself |
| `PriceFeedbackLookAheadBug` | the price moves before the step's orders | fails `NoLookAhead` |
| `PriceFeedbackLossySnapshotBug` | the snapshot drops the pending flow | fails `FlowConserved`: a restart mid-step |
| `PriceFeedbackRawFlowBug` | none, no supply stream (`S0 = 0`, `Eta = 0`) | fails `Bounded`: the standing DCA buy ratchets it out of the band |
| `PriceFeedbackShortSupplyBug` | none, `S0 = 9` | fails `Rests`: the standing buy lifts the price off its start |
| `PriceFeedbackNoRefractoryBug` | a triggered class panics every step its trigger holds | fails `PanicOnce` |
| `PriceFeedbackWeakDip` | none, `Dip = 1`, `Thresholds = {1, 2}`, the book keeps its depth | all invariants but `QuickRecovery` hold: the panic once per episode stays in the band |
| `PriceFeedbackAvalancheBug` | `PriceFeedbackWeakDip` with no refractory flag | fails `Bounded`: the cascade feeds itself out of the band |
| `PriceFeedbackNoFloorBug` | the book thins again every turbulent step, no floor (dmin 0) | fails `Bounded`: a crash's aftermath leaves the band |
| `PriceFeedbackWeakDipThinBug` | none, `PriceFeedbackWeakDip` with the book that thins | fails `Bounded`: the thin book after a crash moves the panics' and a forced sale's excess two thirds as far again |
| `PriceFeedbackExcite` | none, excitation 5/4 hot, 3/4 cold (`ExHot = 5`, `ExCold = 3`, `ExDen = 4`) | all invariants hold |
| `PriceFeedbackExciteLive` | none, `PriceFeedbackExcite`'s excitation, fair | `Recovers` holds |
| `PriceFeedbackExciteStrongBug` | none, excitation 3/2 hot, 1/2 cold | fails `Bounded`: hot panics on dip buying only the sales have warmed |
| `PriceFeedbackWeakDipExciteBug` | none, `PriceFeedbackWeakDip` with `PriceFeedbackExcite`'s excitation | fails `Bounded`: the heated panics outrun the weak dip buying |
| `PriceFeedbackWeakDipThinExciteBug` | none, `PriceFeedbackWeakDipThinBug` with `PriceFeedbackExcite`'s excitation | fails `Bounded`, as without it |
| `PriceFeedbackClock` | none, the trading clock (`Busy = 2`) | all invariants hold |
| `PriceFeedbackWeakDipClock` | none, `PriceFeedbackWeakDip` with the trading clock | all invariants but `QuickRecovery` hold |
| `PriceFeedbackExciteClockBug` | none, `PriceFeedbackExcite` with the trading clock | fails `Bounded`: a busy step on a pump's fall back, thinned 5/3, and the heated sales leave the band |

`verdicts.tsv` has the state counts. Gaps: the aggregate flow rules stand
for the agendas and households, whose real sensitivity to a drawdown
and lumpiness lab/closed.ipynb measures from a run's Price records; one
float stands for the four exchanges, so a run where one exchange drains
while another swells is not modelled.
