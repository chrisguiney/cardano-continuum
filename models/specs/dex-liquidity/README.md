# dex-liquidity

Liquidity providers deposit to and redeem from the one market (the `market`
Aiken template, `contracts/templates/validators/market.ak`) while traders
swap against it, and every call races for the one pool output.
`DexLiquidity.tla` checks the share arithmetic the validator allows and the
engine's rebuild rule against interleaved swaps: no call dilutes the other
holders, the pool never empties, and a call that lost the race never forfeits
collateral.

Run it with `make models` (all models) or
`models/scripts/run-model.sh specs/dex-liquidity`.

Models cardano-continuum at `fb396c1`.

## The result in one paragraph

A share is worth the reserves' product over the shares squared, and no call
lowers that: a deposit mints at most `min(dA*S/A, dT*S/T)` rounded down, a
redemption pays at most `n*A/S` and `n*T/S` rounded down, and a swap keeps the
product. Rounding either the other way lets a caller take value from every
other holder. The opening locks a minimum of shares no one holds, so the last
holder cannot redeem the reserves to zero, after which no call can be priced.
A call refused because a swap or another deposit spent the pool first builds
again from the datum it now spends; reusing the first attempt's amounts fails
the validator and forfeits collateral. Each simpler rule breaks an invariant,
as the [configs](#configs) show.

## What is modelled

- **The pool**: reserves and shares, opened with the integer root of the
  reserves' product, `Minimum` shares locked, the rest held by the opener.
- **Callers**: `Actors`, each making `Ops` calls of a size in `Amounts`
  (deposit lovelace, shares withdrawn, or a buy or sale), each with
  `Patience` attempts.
- **The builder**: what a call moves, computed from the datum the attempt
  reads, and the calls it refuses to build (nothing would come out).
- **The validator**: the spend check of each move against the datum of the
  output it spends.
- **The chain**: one call per block, the pool's states in order; **the
  engine's view** lags it until `Sync`.

## What is not modelled

- The 0.3% trade fee (it only grows the product), transaction fees and
  collateral amounts.
- The identity token, the opening's seed and the minting policy's opening
  check: the Aiken tests (`open_*`, `trade_without_the_identity_token`,
  `deposit_that_also_mints_an_identity_token`) pin them.
- Rollbacks, reservations and the oracle's expected set:
  specs/dex-contention covers the race itself.
- Several pools; prices from outside; slippage limits.

## Code map

| Action | Code | What it stands for |
| --- | --- | --- |
| `Step`, `Buildable` | internal/build/dex.go:132 `Shares`, :144 `Redeem`, :103 `Fill`; :304 `Markets.Deposit`, :333 `Markets.Withdraw` | the move a call builds from a datum, and the build errors (`ErrMarketDrained`, `ErrNoShares`) |
| `Valid` | contracts/templates/validators/market.ak:55 `spend`, :138 `deposits`, :148 `withdraws` | the validator's spend check |
| `Init` | contracts/templates/validators/market.ak:188 `opens`; internal/build/dex.go:253 `Markets.Open` | the root opening and the locked minimum |
| `Choose` | internal/engine/internal/intent/choose.go:325 `Chooser.prepareMarket` | which call, of what size; a withdrawal names at most the shares held |
| `Rebuild` | internal/engine/internal/intent/spec.go:468 `buildMarket`, :425 `buildTrade`, :411 `liveMarket` | every attempt reads the pool output and datum from the view |
| `Include` | internal/fakechain (UTXO rule, then the script) | phase 1, then phase 2 against the spent datum |
| `Reject` | internal/engine/internal/pay/retry.go `Retry.Answer` | a refusal with BadInputs; the call rebuilds |
| `GiveUp` | internal/engine/internal/pay/retry.go `Retry.rebuild` | patience spent, or the rebuild no longer builds |

## Drift

| Code | Model | Why | Config |
| --- | --- | --- | --- |
| a trade's out is `y*dx*997/(x*1000+dx*997)` | `y*dx/(x+dx)` | the fee only grows the product; at the model's sizes it rounds every trade to nothing | - |
| `Minimum` is 1000 shares of an opening of 1e7 | 1 share of 4 | the rule, not its size, keeps the pool from emptying | `DexLiquidityNoLockBug` |
| a withdrawal names a drawn part of the shares held and is capped at build by the shares its inputs hold | it names at most the shares held | the cap is the same bound | - |
| a call that fails to build is skipped (a Skipped record) | it is never chosen, or gives up | same outcome | - |

## Invariants and properties

| Invariant | Says | Broken by |
| --- | --- | --- |
| `TypeOK` | every variable has its shape | - |
| `ShareValueKept` | the reserves' product per share squared never falls | `DexLiquidityMintUpBug`, `DexLiquidityRedeemUpBug` |
| `NeverEmpty` | both reserves stay positive | `DexLiquidityNoLockBug` |
| `CollateralSafe` | no call landed that failed the validator | `DexLiquidityStaleAmountsBug` |
| `Ends` (liveness, `FairSpec`) | every call made ends, landing or giving up | - |

## Configs

| Config | Mutation | Expected |
| --- | --- | --- |
| `DexLiquidity` | none | all invariants hold |
| `DexLiquidityLive` | none | `Ends` holds |
| `DexLiquidityMintUpBug` | a deposit mints its ADA part rounded up | fails `ShareValueKept` |
| `DexLiquidityRedeemUpBug` | a withdrawal takes its part rounded up | fails `ShareValueKept` |
| `DexLiquidityNoLockBug` | an opening locks no shares | fails `NeverEmpty`: the opener redeems every share |
| `DexLiquidityStaleAmountsBug` | a rebuild keeps its first attempt's move | fails `CollateralSafe` |

`verdicts.tsv` has the state counts. Coverage of the liquidity path:
`Shares`, `Redeem` and `Fill` by `Step` and by `build.TestLiquidityArithmetic`;
`deposits` and `withdraws` by `Valid` and the Aiken unit and property tests;
`opens` by the Aiken tests only (a gap here); `buildMarket` by `Rebuild`
(rule 4); `sharesHeld` (which coins a withdrawal spends) is a gap, covered by
`engine.TestMarketContention`.
