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
	// Base is the baseline: the moving average of net flow over the steps
	// before Step.
	Base float64 `json:"base"`
	// Mean is the moving average of Log, up to Step: the level Path.Dip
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
	// Buy is the ADA bought in the step before.
	Buy float64
	// Sell is the ADA sold in the step before.
	Sell float64
	// Base is the baseline the step before's net flow was measured against,
	// that flow averaged in.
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
//	            + impact tanh((flow[k] - base[k]) / depth[k])
//	flow[k]   = buy[k] - sell[k]
//	base[k]   = base[k-1] + a (flow[k] - base[k-1]),  base[-1] = 0
//	a         = 1 - exp(-dt/baseline)
//	depth[k]  = walletDepth * active wallets
//
// with ln F[k] = ln start + trend k dt. Flow and depth are in ADA: an
// order book's USD depth scales with the price, so USD flow over USD depth
// is ADA flow over ADA depth, and a crash does not shrink the impact of the
// dip buying that lifts it.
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
// The baseline starts at zero and is a plain moving average from the first
// step. A running mean while it fills would absorb a run's opening, when
// every new household buys at once, as the normal flow, and then read the
// hours after it as selling, which took the default profile's seed 8 to a
// fiftieth of its start in the first hour; from zero the
// opening lifts the price once instead, by about impact/depth times the
// standing flow times baseline/dt, and the price stops moving with it once
// the average has caught up.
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
	// impact is the log move one depth of excess flow makes, at most.
	impact float64
	// kappa is the pull to the fundamental per hour.
	kappa float64
	// walletDepth is the ADA of excess flow per active wallet that moves
	// log price by impact.
	walletDepth float64
	// alpha is the baseline's weight on a step's flow: 1 - exp(-dt/baseline).
	alpha float64
	// beta is the moving average's weight on a step's log price:
	// 1 - exp(-dt/average).
	beta float64
	// fund0 is the fundamental's log level at step zero.
	fund0 float64
	// trend is the fundamental's log drift per step.
	trend float64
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
		fund0:       math.Log(a.Start),
		trend:       a.Trend * c.dt,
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
	pull := p.kappa * (p.fund0 + p.trend*float64(k) - s.Log) * p.c.dt
	flow := s.Buy - s.Sell
	base := s.Base + p.alpha*(flow-s.Base)
	impact := p.impact * math.Tanh((flow-base)/depth)
	walk := p.c.point(k+1).ada - p.c.point(k).ada
	m := Move{
		Step:   k + 1,
		ADA:    math.Exp(s.Log + walk + pull + impact),
		Buy:    s.Buy,
		Sell:   s.Sell,
		Base:   base,
		Depth:  depth,
		Impact: impact,
		Pull:   pull,
	}
	moved := flow != 0 || s.Base != 0

	s.Recent = append(s.Recent, s.Log)
	if len(s.Recent) > p.keep {
		s.Recent = slices.Delete(s.Recent, 0, len(s.Recent)-p.keep)
	}
	next := s.Log + walk + pull + impact
	s.Step, s.Log, s.Buy, s.Sell, s.Base = k+1, next, 0, 0, base
	s.Mean += p.beta * (next - s.Mean)
	return m, moved
}

// dip is ln ADA/USD at step k less its moving average at the engine's
// step: negative under the average.
func (p *Price) dip(k int) float64 { return p.log(k) - p.s.Mean }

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
