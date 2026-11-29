package market

import (
	"fmt"
	"math"
	"slices"

	"github.com/chrisguiney/cardano-continuum/internal/check"
	"github.com/chrisguiney/cardano-continuum/internal/sched"
)

// State is the ADA price's engine state, the market's snapshot section:
// what the wallets' trades have made of the exogenous walk so far.
type State struct {
	// Step is the last step the price has reached.
	Step int `json:"step"`
	// Log is ln ADA/USD at Step.
	Log float64 `json:"log"`
	// Buy is the ADA bought during Step, part of the flow that moves the
	// next step.
	Buy float64 `json:"buy"`
	// Sell is the ADA sold during Step.
	Sell float64 `json:"sell"`
	// Base is the baseline: the moving average of the saturated net flow,
	// in depths, over the steps before Step.
	Base float64 `json:"base"`
	// Mean is the moving average of Log, up to Step: the level Dip
	// measures a dip against.
	Mean float64 `json:"mean"`
	// Recent is ln ADA/USD at the steps before Step, oldest first, as far
	// back as the longest window reads.
	Recent []float64 `json:"recent"`
}

// Move is one step of the price: the flow of the step before it and the
// terms that moved log price, beside the exogenous walk's own move.
type Move struct {
	// Step is the step moved to.
	Step int
	// ADA is ADA/USD at Step.
	ADA float64
	// Fund is the fundamental's ADA/USD at Step: ln(ADA/Fund) is the gap
	// the pull closes.
	Fund float64
	// Buy is the ADA bought in the step before.
	Buy float64
	// Sell is the ADA sold in the step before.
	Sell float64
	// Base is the baseline the step before's saturated net flow was
	// measured against, that flow averaged in, in ADA at the step's depth.
	Base float64
	// Depth is the book's depth the step before's excess flow moved.
	Depth float64
	// Impact is the log move the excess flow made.
	Impact float64
	// Pull is the log move the fundamental's pull made.
	Pull float64
}

// Price is ADA/USD as engine state, a Path's: the engine moves it
// (Advance), adds the wallets' trades to it (Fill) and snapshots it (Save,
// Load). Step k+1 is step k moved by the exogenous walk's step (curve), the
// pull back to the fundamental and the impact of step k's excess flow:
//
//	ln P[k+1] = ln P[k] + (X[k+1] - X[k]) + kappa (ln F[k] - ln P[k]) dt
//	            + impact (q[k] - base[k])
//	q[k]      = tanh((buy[k] - sell[k]) / depth[k])
//	base[k]   = base[k-1] + a (q[k] - base[k-1]),  base[-1] = 0
//	a         = 1 - exp(-dt/baseline)
//	depth[k]  = walletDepth * active wallets
//
// with ln F the curve's fundamental, which news moves, and X[k+1] - X[k]
// its move plus the noise's (and a shock's). Flow and depth are in ADA: an
// order book's USD depth scales with the price, so USD flow over USD depth
// is ADA flow over ADA depth, and a crash does not shrink the impact of the
// dip buying that lifts it. q is the step's net flow as the book takes it,
// in depths: saturated at one, so a whale's order moves the price by at
// most about impact. The baseline averages q, not the raw flow. Measured
// in depths, a population that grows while each wallet trades as before
// adds no excess, where a baseline of ADA would trail the growing flow
// and read it as buying for as long as births go on. And averaging the
// raw flow would remember the whole of a hundred-depth order while the
// step it landed in moved by one depth, and its echo, the price measured
// against a baseline it inflated, would then move the price by the other
// ninety-nine. Against q the echo gives back exactly what the order moved:
// the excess q - base of a lone order sums to zero over the baseline's
// memory, and no step moves the price by more than twice impact.
//
// The baseline is why a standing net buy does not ratchet the price. The
// population buys in more than it sells (income invested every month), so
// against raw flow every step would lift it and only kappa would hold it
// down; against the baseline that steady part moves nothing, and only flow
// that departs from it does: a crash's dip-buying surge, a panic. Over
// baseline seconds the baseline absorbs a departure that lasts, so it is a
// high-pass filter: a step change of flow moves log price by about
// impact/depth times the change times baseline/dt, then stops. In the
// mean-field of lab/price.ipynb, with dip buyers adding D ADA a step per
// unit of log gap, a crash's gap falls at rate c D + 1/baseline per hour
// (c = impact n/depth, n steps an hour) to 1/(1 + c D baseline) of its
// size, and kappa closes that rest, at about kappa/(1 + c D baseline):
// slower than kappa alone, because as the price climbs back the dip buying
// the baseline took as normal fades and reads as selling.
//
// Because the baseline is a moving average, the excess telescopes: over
// any run of steps at one depth the impact sums to impact (1-a)/a times
// the baseline's change, so with no walk and no pull the price ends where
// the baseline ends. A pulse of flow that comes and goes moves the price
// and gives it back; a lasting change of the standing flow moves it once,
// by impact (1-a)/a times the change, and no more. The baseline starts at
// zero, so a run's opening lifts the price once by that much for its
// standing buy: about impact times the standing flow in depths times
// baseline/dt. That product is the price of the gain: a flow that is to
// lift a crash needs impact times baseline/dt large against the dip
// buying's slope, and every lasting change of the standing flow moves the
// price by the same factor (lab/price.ipynb works it through). A running
// mean while the window fills would take the standing buy at once, but
// weighs the opening's surge of new households buying as the whole of the
// normal flow and reads the hours after as selling, by the same factor.
//
// The depth is proportional to the active wallets because the flow is:
// ten times the population trades about ten times the ADA, so the same
// impact per wallet's flow holds at any scale. A fill is quoted at its own
// step's price and moves only the next one, so no order sees a price its
// own flow made. Steps the engine has not reached are forecasts, today's
// price moved by the exogenous walk alone, and reading one changes
// nothing: a birth or death hazard thins against them.
type Price struct {
	// c is the exogenous walk.
	c *curve
	// impact is the log move one depth of excess saturated flow makes.
	impact float64
	// kappa is the pull to the fundamental per hour.
	kappa float64
	// walletDepth is the ADA of flow per active wallet a step saturates at
	// and whose excess moves log price by impact.
	walletDepth float64
	// alpha is the baseline's weight on a step's flow: 1 - exp(-dt/baseline).
	alpha float64
	// beta is the moving average's weight on a step's log price:
	// 1 - exp(-dt/average).
	beta float64
	// keep is how many past steps recent holds at most.
	keep int
	// s is the state.
	s State
}

func newPrice(c *curve) *Price {
	a := c.m.ADA
	impact, kappa := a.Feedback()
	window := max(c.m.Births.Window, c.m.Deaths.Window)
	return &Price{
		c:           c,
		impact:      impact,
		kappa:       kappa,
		walletDepth: a.WalletDepth,
		alpha:       -math.Expm1(-c.m.Step / a.Baseline),
		beta:        -math.Expm1(-c.m.Step / a.Average),
		keep:        int(math.Ceil(window/c.m.Step)) + 1,
		s:           State{Log: math.Log(a.Start), Mean: math.Log(a.Start)},
	}
}

// log is ln ADA/USD at step k: the state's at its step, the realised one
// at a step recent holds, and otherwise the exogenous walk's moves from the
// nearest known step. Only a restore reads further back than recent, for a
// basis it then overwrites.
func (p *Price) log(k int) float64 {
	s := &p.s
	if k == s.Step {
		return s.Log
	}
	if k > s.Step {
		return s.Log + p.c.point(k).ada - p.c.point(s.Step).ada
	}

	first := s.Step - len(s.Recent)
	if k >= first {
		return s.Recent[k-first]
	}
	if len(s.Recent) == 0 {
		return s.Log + p.c.point(k).ada - p.c.point(s.Step).ada
	}
	return s.Recent[0] + p.c.point(k).ada - p.c.point(first).ada
}

// Advance moves the price to the step t falls in, applying each step's
// flow to the next against a book as deep as wallets active wallets make
// it, and returns the moves the flow made: those of every step with flow
// or a baseline, so each step once a trade has set the baseline. The engine
// advances to every event's time before it reads the market there.
func (p *Price) Advance(t sched.Time, wallets int) []Move {
	k := p.c.step0(t)
	depth := p.walletDepth * float64(max(wallets, 1))
	var out []Move
	for p.s.Step < k {
		if m, moved := p.next(depth); moved {
			out = append(out, m)
		}
	}
	return out
}

// next moves the price one step against a book depth ADA deep, and
// reports whether flow could have moved it: a step with neither flow nor a
// baseline has no excess.
func (p *Price) next(depth float64) (Move, bool) {
	s := &p.s
	k := s.Step
	pull := p.kappa * (p.c.point(k).fund - s.Log) * p.c.dt
	q := math.Tanh((s.Buy - s.Sell) / depth)
	base := s.Base + p.alpha*(q-s.Base)
	impact := p.impact * (q - base)
	walk := p.c.point(k+1).ada - p.c.point(k).ada
	m := Move{
		Step:   k + 1,
		ADA:    math.Exp(s.Log + walk + pull + impact),
		Fund:   math.Exp(p.c.point(k + 1).fund),
		Buy:    s.Buy,
		Sell:   s.Sell,
		Base:   base * depth,
		Depth:  depth,
		Impact: impact,
		Pull:   pull,
	}
	moved := q != 0 || s.Base != 0

	s.Recent = append(s.Recent, s.Log)
	if len(s.Recent) > p.keep {
		s.Recent = slices.Delete(s.Recent, 0, len(s.Recent)-p.keep)
	}
	next := s.Log + walk + pull + impact
	s.Step, s.Log, s.Buy, s.Sell, s.Base = k+1, next, 0, 0, base
	s.Mean += p.beta * (next - s.Mean)
	return m, moved
}

// Dip is how far ADA/USD at t is under its moving average over the
// average window, in log units: -0.3 is 26% under. The average is the
// realised price's, as of the step the engine has reached. Dip buyers buy
// more the further under it the price is, so a crash keeps drawing them
// until the average has caught up with it, unlike a trend over a window,
// which forgets the crash once the window has passed.
func (p *Price) Dip(t sched.Time) float64 { return p.log(p.c.step0(t)) - p.s.Mean }

// Fill adds a trade of ada at t, which the engine has advanced to, to the
// step's flow: a buy, or a sale.
func (p *Price) Fill(t sched.Time, buy bool, ada float64) {
	check.Pre(p.c.step0(t) == p.s.Step, "market.Price.Fill: the engine advances to a fill's step first")
	if buy {
		p.s.Buy += ada
		return
	}
	p.s.Sell += ada
}

// Save is a copy of the state, the price's snapshot section.
func (p *Price) Save() State {
	s := p.s
	s.Recent = slices.Clone(s.Recent)
	return s
}

// Load sets the state to a snapshot's.
func (p *Price) Load(s State) error {
	if len(s.Recent) > p.keep || len(s.Recent) > s.Step || s.Step < 0 {
		return fmt.Errorf("market: price state at step %d holds %d past steps, want at most %d", s.Step, len(s.Recent), min(p.keep, max(s.Step, 0)))
	}
	if math.IsNaN(s.Base) || math.IsInf(s.Base, 0) || math.IsNaN(s.Mean) || math.IsInf(s.Mean, 0) {
		return fmt.Errorf("market: price state at step %d has baseline %v and mean %v, want finite numbers", s.Step, s.Base, s.Mean)
	}
	s.Recent = slices.Clone(s.Recent)
	p.s = s
	return nil
}
