// Package market is the ADA market a run's wallets trade in: an ADA/USD
// price, each currency's USD rate, and each exchange's quotes, with the
// draws a wallet makes against them (its currencies, its venue).
//
// The currencies' rates, the exchanges' bases and the exogenous part of
// ADA/USD (a regime-switching walk with jumps) are pure functions of the
// run seed and simulated time: they move once per profile.Markets.Step,
// step k's draws come from seed.Derive("market", k), and a Path memoises
// checkpoints of them. ADA/USD itself is engine state: each step's excess
// demand, the ADA the wallets' orders wanted to buy (Want, filled or not)
// less what they wanted to sell less a supply stream from outside the
// population, moves the next step's price against a book as deep as the
// active wallets make it, as does a weak pull to a fundamental, and the
// book thins when the price has lately moved more than its walk does
// (profile.ADAPath has the equation). The engine advances the price to each
// event's time (Advance), snapshots it (Save, Load) and logs each move;
// models/specs/price-feedback checks the loop and lab/closed.ipynb derives
// its dynamics. A read past the step the engine has reached is a forecast
// that moves nothing. Fall is the price's recent fall a wallet's panic
// reads, and Alarm the wallet's once-per-episode panic state
// (profile.Panic).
//
// A Path is not safe for concurrent use.
//
//	quote (step k) -> orders wanted (step k) -> excess demand -> price (step k+1)
package market
