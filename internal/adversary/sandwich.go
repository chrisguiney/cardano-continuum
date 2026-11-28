package adversary

import (
	"github.com/chrisguiney/cardano-continuum/internal/build"
	"github.com/chrisguiney/cardano-continuum/internal/contract"
)

// Sandwiching. An honest buy at the market reaches a node's mempool before
// a block takes it, carrying the least it will accept (its MinOut, from the
// trader's slippage tolerance). The adversary sees it there and buys first,
// sent ahead of it as a front-run is; the honest buy loses the race for the
// pool output, is rebuilt against the pool the front-run left and pays the
// higher price, as long as its fill stays at or above its minimum; once it
// has landed the adversary sells what it bought into the price the victim
// raised. The adversary keeps the difference, less both fees: value taken
// from the victim, whose tokens cost more than the pool quoted.
//
// The plan is pure: the largest front-run the victim's minimum admits is
// found by bisection (the victim's fill falls as the front-run grows), and
// the most profitable of sandwichSteps sizes up to it is taken.

// sandwichSteps is how many front-run sizes up to the largest the victim
// admits the plan compares.
const sandwichSteps = 32

// Victim is an honest trade seen in a mempool: a buy (Buy) of Amount
// lovelace that accepts at least MinOut tokens, or a sale.
type Victim struct {
	Buy    bool
	Amount uint64
	MinOut uint64
}

// SandwichPlan is a planned sandwich: the front-run pays Front lovelace for
// Bought tokens, and the back-run sells them for Got lovelace; Profit is
// Got less Front less the two transactions' fees.
type SandwichPlan struct {
	Front, Bought, Got uint64
	Profit             int64
}

// PlanSandwich is the most profitable sandwich of v at pool d that spends
// at most budget lovelace on its front-run and leaves v's fill at its
// minimum or above, with fees the two transactions cost. A non-empty why
// says there is none.
func PlanSandwich(d contract.MarketDatum, v Victim, budget, fees uint64) (SandwichPlan, string) {
	if !v.Buy {
		return SandwichPlan{}, "the victim sells; only a buy is sandwiched"
	}

	hi := largestFront(d, v, budget)
	if hi == 0 {
		return SandwichPlan{}, "the victim's minimum leaves no room for a front-run"
	}

	var best SandwichPlan
	for i := uint64(1); i <= sandwichSteps; i++ {
		s, ok := sandwichOf(d, v, max(1, hi*i/sandwichSteps), fees)
		if ok && s.Profit > best.Profit {
			best = s
		}
	}
	if best.Profit <= 0 {
		return SandwichPlan{}, "no front-run the victim admits pays its fees"
	}
	return best, ""
}

// largestFront is the largest front-run up to budget after which v still
// fills at its minimum, zero when none does.
func largestFront(d contract.MarketDatum, v Victim, budget uint64) uint64 {
	lo, hi := uint64(0), budget
	for lo < hi {
		mid := lo + (hi-lo+1)/2
		if admits(d, v, mid) {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return lo
}

// admits reports that v fills at its minimum after a front-run of front.
func admits(d contract.MarketDatum, v Victim, front uint64) bool {
	d1, _, err := build.Fill(d, true, front)
	if err != nil {
		return false
	}
	_, out, err := build.Fill(d1, true, v.Amount)
	return err == nil && out >= v.MinOut
}

// sandwichOf is the sandwich of v with a front-run of front.
func sandwichOf(d contract.MarketDatum, v Victim, front, fees uint64) (SandwichPlan, bool) {
	d1, bought, err := build.Fill(d, true, front)
	if err != nil {
		return SandwichPlan{}, false
	}

	d2, out, err := build.Fill(d1, true, v.Amount)
	if err != nil || out < v.MinOut {
		return SandwichPlan{}, false
	}

	_, got, err := build.Fill(d2, false, bought)
	if err != nil {
		return SandwichPlan{}, false
	}
	return SandwichPlan{Front: front, Bought: bought, Got: got, Profit: int64(got) - int64(front) - int64(fees)}, true
}
