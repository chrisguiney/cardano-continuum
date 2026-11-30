package market

import (
	"math"
	"testing"

	"pgregory.net/rapid"

	"github.com/chrisguiney/cardano-continuum/internal/profile"
	"github.com/chrisguiney/cardano-continuum/internal/sched"
)

// The properties here draw the closed market's terms at random and check
// the price rule's stability and its bounds (Price; lab/closed.ipynb).
// rapid runs 100 draws a property; run more with
// go test ./internal/market -run 'Settle|Finite' -rapid.checks=10000,
// and replay a failure with the -rapid.seed it prints.
//
// The ranges are the profile's plausible ones, widened where the property
// is about a bound: s0 0.05-3 depths a wallet a step (the default 1.34 is
// fitted to the engine's own flow; one seed fitted 3.3), eta 0-8 (default
// 4), kappa 0-1 an hour (default 0.3), smooth 10-300 s (default 60) and
// 1-2000 active wallets. impact is not drawn but solved from the
// linearised gain a = impact (q_fiat + eta s0), the number the stability
// claim is about, so every draw lands on the side of a = 2 it tests.

// closedTerms are one draw of a closed market's terms: wanted fiat-sized
// buying of qf depths a wallet a step at the start price against a supply
// of s0 at elasticity eta, with no other flow, no walk and no noise.
type closedTerms struct {
	s0, qf, eta, impact, kappa, smooth float64
	wallets                            int
}

// drawClosed draws a closed market resting at the start (qf = s0) whose
// linearised gain is in [lo, hi].
func drawClosed(t *rapid.T, lo, hi float64) closedTerms {
	c := closedTerms{
		s0:      rapid.Float64Range(0.05, 3).Draw(t, "s0"),
		eta:     rapid.Float64Range(0, 8).Draw(t, "eta"),
		kappa:   rapid.Float64Range(0, 1).Draw(t, "kappa"),
		wallets: rapid.IntRange(1, 2000).Draw(t, "wallets"),
	}
	c.qf = c.s0
	c.impact = rapid.Float64Range(lo, hi).Draw(t, "gain") / (c.s0 * (1 + c.eta))
	return c
}

// markets is the closed market with the terms, and a shock of u0 at step
// 1 to displace it.
func (c closedTerms) markets(u0 float64) profile.Markets {
	m := closed(c.s0, c.eta)
	m.ADA.Impact, m.ADA.Kappa, m.ADA.Smooth = ptr(c.impact), ptr(c.kappa), ptr(c.smooth)
	if u0 != 0 {
		m.ADA.Shocks = []profile.Shock{{At: m.Step, Log: u0}}
	}
	return m
}

// walkClosed runs the closed market for steps steps from a fresh start and
// returns ln P - ln P0 after each step and the last step's move.
func walkClosed(c closedTerms, u0 float64, steps int) ([]float64, Move) {
	return walkUntil(c, u0, steps, math.Inf(1))
}

// walkUntil is walkClosed stopped after the first step whose gap is past
// bound. An unsettled map grows its gap by up to impact a step, and at the
// gains a refused market is drawn with that leaves float range within a
// few steps: the fiat-sized buying at a price e^-800 under the start is
// infinite, the averaged flow then reads Inf - Inf, and the price NaN.
func walkUntil(c closedTerms, u0 float64, steps int, bound float64) ([]float64, Move) {
	m := c.markets(u0)
	px := New(seed(1), m).Price()
	start := math.Log(m.ADA.Start)
	book := m.ADA.WalletDepth * float64(c.wallets)
	u := make([]float64, steps+1)
	var last Move
	for k := range steps {
		at := sched.Time(k) * px.c.stepMs
		px.Advance(at, c.wallets)
		px.Want(at, Buy, c.qf*book*math.Exp(start-px.s.Log))
		last = px.Advance(at+px.c.stepMs, c.wallets)[0]
		u[k+1] = px.s.Log - start
		if math.Abs(u[k+1]) > bound {
			return u[:k+2], last
		}
	}
	return u, last
}

// drawGap is a small displacement, under 1e-3 either way, so the
// linearised gain holds across it: the gain at a gap u is about
// a exp(eta u), within half a percent of a at eta 8.
func drawGap(t *rapid.T) float64 {
	u := rapid.Float64Range(1e-6, 1e-3).Draw(t, "gap")
	if rapid.Bool().Draw(t, "below") {
		return -u
	}
	return u
}

// fpSlack is the rounding of a log price near ln P0, where ulps are about
// 1e-16.
const fpSlack = 1e-14

// A fresh closed market whose fiat buying meets the supply starts at rest,
// averaged or not: the average of the wanted net flow starts where it
// cancels the start's supply, so the first minutes hold the start price
// instead of dipping while the average fills.
func startsAtRest(t *rapid.T) {
	c := drawClosed(t, 0.02, 1.9)
	if rapid.Bool().Draw(t, "averaged") {
		c.smooth = rapid.Float64Range(10, 300).Draw(t, "smooth")
	}
	u, _ := walkClosed(c, 0, 60)
	for k, v := range u {
		if math.Abs(v) > 1e-12 {
			t.Fatalf("gap %g at step %d of a run resting at the start", v, k)
		}
	}
}

func TestSettleStartsAtRest(t *testing.T) { rapid.Check(t, startsAtRest) }

// A closed market heard step by step (no averaging) with a linearised
// gain a under 2 takes a small displacement back toward rest every step:
// the gap's size shrinks monotonically, by about |1 - a| a step, and is
// under a hundredth of its start within 400 steps.
func settlesUnaveraged(t *rapid.T) {
	c := drawClosed(t, 0.02, 1.9)
	u0 := drawGap(t)
	u, _ := walkClosed(c, u0, 400)
	for k := 1; k < len(u)-1; k++ {
		if math.Abs(u[k+1]) > math.Abs(u[k])+fpSlack {
			t.Fatalf("gap grew from %g to %g at step %d", u[k], u[k+1], k+1)
		}
	}
	if end := u[len(u)-1]; math.Abs(end) > 0.01*math.Abs(u0)+fpSlack {
		t.Fatalf("gap %g left of %g after 400 steps", end, u0)
	}
}

func TestSettleUnaveraged(t *testing.T) { rapid.Check(t, settlesUnaveraged) }

func FuzzSettleUnaveraged(f *testing.F) { f.Fuzz(rapid.MakeFuzz(settlesUnaveraged)) }

// With the wanted flow averaged over smooth seconds the same displacement
// still dies out, but not monotonically: the average lags the price, so
// the gap overshoots rest and rings. What holds is that it never grows
// past where it started and is under a hundredth of it within 3000 steps.
func settlesAveraged(t *rapid.T) {
	c := drawClosed(t, 0.02, 1.9)
	c.smooth = rapid.Float64Range(10, 300).Draw(t, "smooth")
	u0 := drawGap(t)
	u, _ := walkClosed(c, u0, 3000)
	for k := 1; k < len(u); k++ {
		if math.Abs(u[k]) > math.Abs(u0)+fpSlack {
			t.Fatalf("gap %g at step %d, past its start %g", u[k], k, u0)
		}
	}
	if end := u[len(u)-1]; math.Abs(end) > 0.01*math.Abs(u0)+fpSlack {
		t.Fatalf("gap %g left of %g after 3000 steps", end, u0)
	}
}

func TestSettleAveraged(t *testing.T) { rapid.Check(t, settlesAveraged) }

func FuzzSettleAveraged(f *testing.F) { f.Fuzz(rapid.MakeFuzz(settlesAveraged)) }

// A closed market whose fiat buying qf differs from the supply's s0 rests
// where the averaged wanted demand meets the supply, qf P0/P = s0
// (P/F)^eta, that is at ln P* - ln P0 = ln(qf/s0) / (1 + eta), with no
// pull (kappa 0): the excess there is zero. With the pull on, the rest is
// not that point but where the flow's impact holds the pull off,
// impact tanh(e) = kappa dt (ln P - ln F). qf/s0 is drawn in 0.5-2 (a
// halving or doubling of the fiat), and the gain a* = impact D (1 + eta)
// at the rest, D the flow there, in 0.02-1, so the walk from the start,
// which crosses up to ln 2 of nonlinear map, cannot overshoot into a
// region whose gain passes 2.
func restsWhereDemandMeetsSupply(t *rapid.T) {
	c := drawClosed(t, 1, 1)
	c.qf = c.s0 * math.Exp(rapid.Float64Range(-math.Ln2, math.Ln2).Draw(t, "ln qf/s0"))
	if rapid.Bool().Draw(t, "averaged") {
		c.smooth = rapid.Float64Range(10, 300).Draw(t, "smooth")
	}
	if !rapid.Bool().Draw(t, "pull") {
		c.kappa = 0
	}
	want := math.Log(c.qf/c.s0) / (1 + c.eta)
	flow := c.s0 * math.Exp(c.eta*want)
	c.impact = rapid.Float64Range(0.02, 1).Draw(t, "gain at rest") / (flow * (1 + c.eta))
	u, last := walkClosed(c, 0, 3000)
	end := u[len(u)-1]
	if math.Abs(last.Impact+last.Pull) > 1e-9 {
		t.Fatalf("not at rest after 3000 steps: impact %g against pull %g at gap %g", last.Impact, last.Pull, end)
	}
	if c.kappa == 0 && (math.Abs(end-want) > 1e-6 || math.Abs(last.Excess) > 1e-6) {
		t.Fatalf("rests at %g with excess %g, want %g where demand meets supply", end, last.Excess, want)
	}
}

func TestSettleWhereDemandMeetsSupply(t *testing.T) { rapid.Check(t, restsWhereDemandMeetsSupply) }

// Past a gain of 2 the closed market does not settle: heard step by step,
// a displacement of under 1e-4 flips sign and grows each step, by about
// |1 - a|, until it is a hundred times its start within 300 steps: the
// bound the profile's validation refuses such terms at is tight.
func unsettledPastGainTwo(t *rapid.T) {
	c := drawClosed(t, 2.1, 4)
	u0 := drawGap(t) / 10
	u, _ := walkClosed(c, u0, 300)
	widest := 0.0
	for _, v := range u {
		widest = max(widest, math.Abs(v))
	}
	if widest < 100*math.Abs(u0) {
		t.Fatalf("gain past 2 left a gap of %g within %g in 300 steps", u0, widest)
	}
}

func TestSettleFailsPastGainTwo(t *testing.T) { rapid.Check(t, unsettledPastGainTwo) }

// The profile's guard (profile.Settles) decides what the price rule does:
// a closed market whose flow and supply gains, a = impact s0 and c =
// impact eta s0 + kappa dt, are drawn from a hundredth to four times the
// window's bound, heard alone or averaged over 10-300 s, takes a small
// displacement under a hundredth of itself within 5000 steps when the
// guard accepts it, and past a hundred times itself when the guard
// refuses it. Draws within 10% of a bound (the verdict changes between
// the gains scaled by 1.1 and by 1/1.1) are skipped: a finite run settles
// or grows too slowly there to tell. The walk stops once the gap is past
// a hundred times its start, which decides both verdicts: a settled one
// fails there and a refused one passes.
func guardDecides(t *rapid.T) {
	c := drawClosed(t, 1, 1)
	gamma := 1.0
	if rapid.Bool().Draw(t, "averaged") {
		c.smooth = rapid.Float64Range(10, 300).Draw(t, "smooth")
		gamma = -math.Expm1(-profile.DefaultMarkets().Step / c.smooth)
	}
	a := math.Exp(rapid.Float64Range(math.Log(0.01), math.Log(4*(4/gamma-2))).Draw(t, "ln a"))
	c.impact = a / c.s0
	kdt := c.kappa * profile.DefaultMarkets().Step / 3600
	settles := func(scale float64) bool {
		return profile.Settles(scale*a, scale*c.impact*c.eta*c.s0+kdt, gamma)
	}
	if settles(1.1) != settles(1/1.1) {
		return
	}
	u0 := drawGap(t) / 10
	u, _ := walkUntil(c, u0, 5000, 100*math.Abs(u0))
	widest := 0.0
	for _, v := range u {
		widest = max(widest, math.Abs(v))
	}
	end := math.Abs(u[len(u)-1])
	if ok := settles(1); ok && end > 0.01*math.Abs(u0)+fpSlack || !ok && widest < 100*math.Abs(u0) {
		t.Fatalf("a %g, c %g, gamma %g: guard settles %v, gap %g ended at %g, widest %g", a, c.impact*c.eta*c.s0+kdt, gamma, ok, u0, end, widest)
	}
}

func TestSettleAsTheGuardDecides(t *testing.T) { rapid.Check(t, guardDecides) }
