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
	// Impact is the log move the net flow made.
	Impact float64
	// Pull is the log move the fundamental's pull made.
	Pull float64
}

// Price is ADA/USD as engine state, a Path's: the engine moves it
// (Advance), adds the wallets' trades to it (Fill) and snapshots it (Save,
// Load). Step k+1 is step k moved by the exogenous walk's step (curve), the
// pull back to the fundamental and the impact of step k's net flow:
//
//	ln P[k+1] = ln P[k] + (X[k+1] - X[k]) + kappa (ln F[k] - ln P[k]) dt
//	            + impact tanh((buy[k] - sell[k]) / depth)
//
// with ln F[k] = ln start + trend k dt. Flow and depth are in ADA: an
// order book's USD depth scales with the price, so USD flow over USD depth
// is ADA flow over ADA depth, and a crash does not shrink the impact of the
// dip buying that lifts it. A fill is quoted at its own step's price and
// moves only the next one, so no order sees a price its own flow made. Steps the engine has not reached are forecasts, today's price moved
// by the exogenous walk alone, and reading one changes nothing: a birth or
// death hazard thins against them.
type Price struct {
	// c is the exogenous walk.
	c *curve
	// impact is the log move one depth of net flow makes, at most.
	impact float64
	// kappa is the pull to the fundamental per hour.
	kappa float64
	// depth is the ADA of net flow that moves log price by impact.
	depth float64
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
		c:      c,
		impact: impact,
		kappa:  kappa,
		depth:  a.Depth,
		fund0:  math.Log(a.Start),
		trend:  a.Trend * c.dt,
		keep:   int(math.Ceil(window/c.m.Step)) + 1,
		s:      State{Log: math.Log(a.Start)},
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
// flow to the next, and returns the moves of the steps that had flow. The
// engine advances to every event's time before it reads the market there.
func (p *Price) Advance(t sched.Time) []Move {
	k := p.c.step0(t)
	var out []Move
	for p.s.Step < k {
		if m, flowed := p.next(); flowed {
			out = append(out, m)
		}
	}
	return out
}

// next moves the price one step.
func (p *Price) next() (Move, bool) {
	s := &p.s
	k := s.Step
	pull := p.kappa * (p.fund0 + p.trend*float64(k) - s.Log) * p.c.dt
	impact := p.impact * math.Tanh((s.Buy-s.Sell)/p.depth)
	walk := p.c.point(k+1).ada - p.c.point(k).ada
	m := Move{
		Step:   k + 1,
		ADA:    math.Exp(s.Log + walk + pull + impact),
		Buy:    s.Buy,
		Sell:   s.Sell,
		Impact: impact,
		Pull:   pull,
	}
	flowed := s.Buy != 0 || s.Sell != 0

	s.Recent = append(s.Recent, s.Log)
	if len(s.Recent) > p.keep {
		s.Recent = slices.Delete(s.Recent, 0, len(s.Recent)-p.keep)
	}
	s.Step, s.Log, s.Buy, s.Sell = k+1, s.Log+walk+pull+impact, 0, 0
	return m, flowed
}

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
	s.Recent = slices.Clone(s.Recent)
	p.s = s
	return nil
}
