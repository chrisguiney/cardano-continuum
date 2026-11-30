package market

import (
	"fmt"
	"math"
	"slices"

	"github.com/chrisguiney/cardano-continuum/internal/check"
	"github.com/chrisguiney/cardano-continuum/internal/sched"
)

// State is the ADA price's engine state, the market's snapshot section:
// what the wallets' orders have made of the exogenous walk so far.
type State struct {
	// Step is the last step the price has reached.
	Step int `json:"step"`
	// Log is ln ADA/USD at Step.
	Log float64 `json:"log"`
	// Buy is the ADA bought during Step: volume, filled.
	Buy float64 `json:"buy"`
	// Sell is the ADA sold during Step.
	Sell float64 `json:"sell"`
	// WantBuy is the ADA the wallets' orders wanted to buy during Step,
	// filled or not: part of the excess demand that moves the next step.
	WantBuy float64 `json:"want_buy"`
	// WantSell is the ADA they wanted to sell during Step, Forced
	// included.
	WantSell float64 `json:"want_sell"`
	// Forced is the part of WantSell that forced sales wanted: households
	// selling to raise a sum of fiat.
	Forced float64 `json:"forced"`
	// Net is the moving average of the wanted net flow, in depths of the
	// full book, over the steps before Step: what the excess demand reads.
	// At step 0 it is not read: the average starts at the start's supply.
	Net float64 `json:"net"`
	// Supplied is the supply stream's ADA over the steps before Step, in
	// all: what the exchanges' restocks have to deliver.
	Supplied float64 `json:"supplied"`
	// Mean is the moving average of Log, up to Step: the level Dip
	// measures a dip against.
	Mean float64 `json:"mean"`
	// Recent is ln ADA/USD at the steps before Step, oldest first, as far
	// back as the longest window reads.
	Recent []float64 `json:"recent"`
	// Var is the moving variance of the step returns up to Step, over the
	// panic's span; the walk's step variance before any move.
	Var float64 `json:"var"`
	// Vars is Var at the steps before Step, oldest first, as far back as
	// the panic's window: the panic reads the variance before its window.
	Vars []float64 `json:"vars,omitempty"`
	// Swing is the moving variance of the step returns up to Step over
	// the depth's window (profile.Depth), apart from Var so the panic's
	// span and the book's memory stay their own; the walk's step variance
	// before any move. The book's share at the next step reads it.
	Swing float64 `json:"swing"`
	// Excite is the cross-excited order arrival's state (profile.Excite);
	// nil without an active one.
	Excite *Excitation `json:"excite,omitempty"`
}

// Side is the kind of an order the price hears: a wanted buy, a wanted
// sale, or a forced sale, a sale sized to raise a sum of fiat, which is
// a wanted sale counted apart so its drag can be measured.
type Side int

// The sides.
const (
	Buy Side = iota
	Sell
	Forced
)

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
	// WantBuy is the ADA the step before's orders wanted to buy.
	WantBuy float64
	// WantSell is the ADA they wanted to sell, Forced included.
	WantSell float64
	// Forced is the part of WantSell forced sales wanted.
	Forced float64
	// Supply is the supply stream's ADA in the step before.
	Supply float64
	// Excess is the step before's excess demand, in depths: the moving
	// average of wanted buys less wanted sales over the depth, less the
	// supply over Depth.
	Excess float64
	// Depth is the book's depth the step before's excess demand moved.
	Depth float64
	// Impact is the log move the excess demand made.
	Impact float64
	// Pull is the log move the fundamental's pull made.
	Pull float64
	// Share is the share of its depth the book kept for the move
	// (profile.Depth): 1 is the whole book.
	Share float64
}

// Price is ADA/USD as engine state, a Path's: the engine moves it
// (Advance), adds the wallets' orders to it (Want, Fill) and snapshots it
// (Save, Load). Step k+1 is step k moved by the exogenous walk's step
// (curve), the pull back to the fundamental and the impact of step k's
// excess demand, a dealer market's price rule:
//
//	ln P[k+1] = ln P[k] + (X[k+1] - X[k]) + (1/d[k] - 1) W[k]
//	            + kappa (ln F[k] - ln P[k]) dt + impact tanh(e[k] / d[k])
//	d[k]      = clamp(sigma_bar / sigma[k], dmin, 1)
//	sigma[k]² = sigma[k-1]² + mu (r[k-1]² - sigma[k-1]²),  mu = 1 - exp(-dt/window)
//	e[k]      = n[k] - S[k] / depth[k]
//	n[k]      = n[k-1] + g ((wantBuy[k] - wantSell[k]) / depth[k] - n[k-1])
//	g         = 1 - exp(-dt/smooth),  n[-1] = S[0] / depth[0]
//	S[k]      = s0 walletDepth N[k] exp(eta (ln P[k] - ln F[k]))
//	depth[k]  = walletDepth max(N[k], 1)
//
// with N the active wallets, ln F the curve's fundamental, which news
// moves, X[k+1] - X[k] its move plus the noise's (and a shock's), and
// W[k] that move less the shock: what trades through the book. d is the
// book's share of its depth (profile.Depth): sigma, the step returns r's
// moving sd as of the step before (State.Swing), above the walk's own
// sigma_bar thins it, so the whole step, news, noise and excess demand
// alike, moves 1/d as far, never more than 1/dmin; the fundamental moves
// by the news alone, so a thin book overshoots it and the pull brings the
// price back (lab/depth.ipynb, variant iv). At dmin 1 the rule is the
// one without thinning, bit for bit. The
// price moves on what the wallets wanted, filled or not: a buy an exchange
// cannot pay is refused on chain but still heard, so a dry market raises
// the price instead of silencing its buyers. S is the supply of ADA from
// outside the population that restocks the exchanges; it is what stops a
// standing net buy from ratcheting the price, so there is no baseline.
// n averages the wanted net flow over smooth seconds before tanh saturates
// the excess: the wanted flow comes in lumps (a step's sd several depths),
// and saturated one step at a time a lump counts for less than the quiet
// steps around it, so the price would rest where the saturated steps
// cancel, below where the mean wanted flow meets the supply. Averaged, it
// rests at the mean, the resting price the derivation below assumes. The
// window is short against a recovery, so a crash's buying still reaches
// the price within a few steps; the supply, which leans on the price
// itself, is not averaged, so most of the restoring gain has no lag. The
// average is kept in depths of the whole book, and the thinning divides
// the excess after it, at the step it moves. The
// average spreads a whale's order of D depths over the window: no step
// moves by more than impact, and the whole order by about
// impact (ln(g D) + 1) / g, some twenty impacts for a hundred depths at a
// minute. The average starts where it cancels the start's supply, s0 a
// wallet (none without wallets), as if the flow had met the supply
// before the run: started at 0 it would read the start as a whole
// window's shortfall, and the price would dip while it filled.
// Households buy and are forced to sell sums of fiat, so the cheaper ADA
// is the more of it they want: with s0 the start's wanted net buying per
// wallet, the start is the resting price, from the first step, and a
// displaced price returns to it at r = impact n (q_fiat - q_forced +
// eta s0) per hour, n steps an hour, the q the fiat-sized flows per wallet
// a step in depths. Linearised, the step map is two-state, the gap and
// the averaged flow: a = impact (q_fiat - q_forced) acts through the
// average, c = impact eta s0 + kappa dt at once, and it settles iff
// Jury's conditions hold, |(1 - g)(1 - c)| < 1, g (a + c) > 0 and
// (2 - g)(2 - c) - g a > 0 (profile.Settles), 0 < a + c < 2 with no
// average. Forced sales past fiat buying make a + c negative, and the gap
// then grows; a profile is refused at load when the map does not settle
// at the start's rest, q_fiat = s0, with the book whole or at dmin, where
// a and the supply's part of c are 1/dmin times as large. The map rings at m1's numbers
// (eigenvalues of size 0.87 a step), which is not instability. eta reads
// the fundamental, so the resting price follows a share eta/(1+eta) of
// the news. lab/closed.ipynb derives each of these, and
// lab/market/closed.py is the same rule as a mean field.
//
// Flow and depth are in ADA: an order book's USD depth scales with the
// price, so USD flow over USD depth is ADA flow over ADA depth. tanh
// saturates the excess, so no step moves the price by more than impact.
// The depth and the supply are proportional to the active wallets because
// the flow is: a population that grows while each wallet trades as before
// moves nothing. An order is quoted at its own step's price and
// moves only the next one, so no order sees a price its own flow made.
// Steps the engine has not reached are forecasts, today's price moved by
// the exogenous walk alone, and reading one changes nothing: a birth or
// death hazard thins against them.
type Price struct {
	// c is the exogenous walk.
	c *curve
	// t is the price rule's terms.
	t terms
	// keep is how many past steps recent holds at most.
	keep int
	// s is the state.
	s State
}

// terms are the numbers of the price rule (Price) a run's markets section
// sets.
type terms struct {
	// impact is the log move one depth of saturated excess demand makes.
	impact float64
	// kappa is the pull to the fundamental per hour.
	kappa float64
	// walletDepth is the ADA of flow per active wallet whose excess moves
	// log price by about impact.
	walletDepth float64
	// s0 is the standing supply per active wallet per step, in depths.
	s0 float64
	// eta is the supply's elasticity to the gap ln P - ln F.
	eta float64
	// gamma is the wanted net flow's average's weight on a step:
	// 1 - exp(-dt/smooth), 1 with no averaging.
	gamma float64
	// beta is the moving average's weight on a step's log price:
	// 1 - exp(-dt/average).
	beta float64
	// window is the panic's window in steps (profile.Panic).
	window int
	// lambda is the moving variance's weight on a step's squared return:
	// 1 - exp(-dt/span).
	lambda float64
	// floor is the least sd a Fall reads.
	floor float64
	// dmin is the least share of its depth the book keeps.
	dmin float64
	// calm is the walk's own step sd, which the share measures the recent
	// sd against.
	calm float64
	// mu is the depth's moving variance's weight on a step's squared
	// return: 1 - exp(-dt/window).
	mu float64
	// ex is the excitation's terms; nil without an active one.
	ex *exciter
}

func newPrice(c *curve) *Price {
	a := c.m.ADA
	impact, kappa := a.Feedback()
	s0, eta, _ := a.Supply.Terms()
	window := max(c.m.Births.Window, c.m.Deaths.Window)
	panicWindow, _ := c.m.Panic.Steps(c.m.Step)
	sd := walkSD(a, c.dt)
	p := &Price{
		c: c,
		t: terms{
			impact:      impact,
			kappa:       kappa,
			walletDepth: a.WalletDepth,
			s0:          s0,
			eta:         eta,
			gamma:       -math.Expm1(-c.m.Step / *a.Smooth),
			beta:        -math.Expm1(-c.m.Step / a.Average),
			window:      panicWindow,
			lambda:      -math.Expm1(-c.m.Step / c.m.Panic.Span),
			floor:       c.m.Panic.Floor * sd,
			dmin:        a.Depth.Share(),
			calm:        sd,
			mu:          -math.Expm1(-c.m.Step / a.Depth.Window),
			ex:          newExciter(a.Excite, c.m.Step, sd),
		},
		keep: int(math.Ceil(window/c.m.Step)) + 1,
		s:    State{Log: math.Log(a.Start), Mean: math.Log(a.Start), Var: sd * sd, Swing: sd * sd},
	}
	if p.t.ex != nil {
		p.s.Excite = p.t.ex.start()
	}
	return p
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
// excess demand to the next against a book as deep as wallets active
// wallets make it, and returns the moves of every step with flow or
// supply. The engine advances to every event's time before it reads the
// market there.
func (p *Price) Advance(t sched.Time, wallets int) []Move {
	k := p.c.step0(t)
	var out []Move
	for p.s.Step < k {
		if m, moved := p.next(max(wallets, 0)); moved {
			out = append(out, m)
		}
	}
	return out
}

// next moves the price one step with wallets active wallets, and reports
// whether anything but the walk and the pull could have moved it: a step
// with no flow and no supply has no excess.
func (p *Price) next(wallets int) (Move, bool) {
	s := &p.s
	k := s.Step
	depth := p.t.walletDepth * float64(max(wallets, 1))
	gap := s.Log - p.c.point(k).fund
	supply := p.t.s0 * p.t.walletDepth * float64(wallets) * math.Exp(p.t.eta*gap)
	prev := s.Net
	if k == 0 {
		prev = supply / depth
	}
	net := prev + p.t.gamma*((s.WantBuy-s.WantSell)/depth-prev)
	excess := net - supply/depth
	pull := -p.t.kappa * gap * p.c.dt
	d := p.share()
	impact := p.t.impact * math.Tanh(excess/d)
	walk := p.c.point(k+1).ada - p.c.point(k).ada
	next := s.Log + walk + (1/d-1)*(walk-p.c.shocks[k+1]) + pull + impact
	m := Move{
		Step: k + 1, ADA: math.Exp(next), Fund: math.Exp(p.c.point(k + 1).fund),
		Buy: s.Buy, Sell: s.Sell, WantBuy: s.WantBuy, WantSell: s.WantSell, Forced: s.Forced,
		Supply: supply, Excess: excess, Depth: depth, Impact: impact, Pull: pull, Share: d,
	}
	moved := supply != 0 || s.WantBuy != 0 || s.WantSell != 0 || s.Buy != 0 || s.Sell != 0

	s.Recent = append(s.Recent, s.Log)
	if len(s.Recent) > p.keep {
		s.Recent = slices.Delete(s.Recent, 0, len(s.Recent)-p.keep)
	}
	s.Vars = append(s.Vars, s.Var)
	if len(s.Vars) > p.t.window {
		s.Vars = slices.Delete(s.Vars, 0, len(s.Vars)-p.t.window)
	}
	r := next - s.Log
	if x := p.t.ex; x != nil {
		x.advance(s.Excite, x.gain(s.Excite, p.move()), r)
	}
	s.Var += p.t.lambda * (r*r - s.Var)
	s.Swing += p.t.mu * (r*r - s.Swing)
	s.Step, s.Log, s.Net, s.Supplied = k+1, next, net, s.Supplied+supply
	s.Buy, s.Sell, s.WantBuy, s.WantSell, s.Forced = 0, 0, 0, 0, 0
	s.Mean += p.t.beta * (next - s.Mean)
	return m, moved
}

// share is the share of its depth the book keeps for the next move,
// clamp(calm / sigma, dmin, 1) with sigma the recent sd (profile.Depth); a
// recent sd of zero is calm. At dmin 1 it is exactly 1, so the step is
// today's rule bit for bit: x/1 is x and (1/1 - 1) y is 0.
func (p *Price) share() float64 {
	sigma := math.Sqrt(p.s.Swing)
	if sigma == 0 {
		return 1
	}
	return min(max(p.t.calm/sigma, p.t.dmin), 1)
}

// move is the log move the walk makes in the step the price is at,
// through the book's share: news, noise and jumps over the share, and any
// shock as it is, which meets no book (next's move less the pull and the
// impact).
func (p *Price) move() float64 {
	k := p.s.Step
	shock := p.c.shocks[k+1]
	return (p.c.point(k+1).ada-p.c.point(k).ada-shock)/p.share() + shock
}

// Boost is what the market's excitation (profile.Excite) multiplies a
// sale's and a buy's score by at t, which the engine has advanced to: the
// trades and moves before t's step, and the move the walk makes in it. It
// is the same for every wallet and every time in a step, and exactly 1
// and 1 without an active excitation.
func (p *Price) Boost(t sched.Time) (sell, buy float64) {
	if p.t.ex == nil {
		return 1, 1
	}
	check.Pre(p.c.step0(t) == p.s.Step, "market.Price.Boost: the engine advances to a decision's step first")
	m := p.t.ex.boost(p.s.Excite, p.t.ex.gain(p.s.Excite, p.move()))
	return m[0], m[1]
}

// Count adds an agenda's sale, or its buy, at t, which the engine has
// advanced to, to the step's trades: what excites the steps after. A
// household's fiat-sized trade or an abandonment's sell-out is not
// counted: they are not choices the scores made. Without an active
// excitation it does nothing.
func (p *Price) Count(t sched.Time, buy bool) {
	if p.t.ex == nil {
		return
	}
	check.Pre(p.c.step0(t) == p.s.Step, "market.Price.Count: the engine advances to a trade's step first")
	if buy {
		p.s.Excite.Counts[1]++
		return
	}
	p.s.Excite.Counts[0]++
}

// Expect adds a decision at t, which the engine has advanced to, to the
// step's background: sell and buy are its chance to sell and to buy at
// its scores before Boost multiplied them (agenda Decision.Unexcited).
// Without an active excitation it does nothing.
func (p *Price) Expect(t sched.Time, sell, buy float64) {
	if p.t.ex == nil {
		return
	}
	check.Pre(p.c.step0(t) == p.s.Step, "market.Price.Expect: the engine advances to a decision's step first")
	check.Pre(sell >= 0 && buy >= 0, "market.Price.Expect: a chance is not negative")
	p.s.Excite.Expected[0] += sell
	p.s.Excite.Expected[1] += buy
}

// Dip is how far ADA/USD at t is under its moving average over the
// average window, in log units: -0.3 is 26% under. The average is the
// realised price's, as of the step the engine has reached. Dip buyers buy
// more the further under it the price is, so a crash keeps drawing them
// until the average has caught up with it, unlike a trend over a window,
// which forgets the crash once the window has passed.
func (p *Price) Dip(t sched.Time) float64 { return p.log(p.c.step0(t)) - p.s.Mean }

// Fall is ADA/USD's fall over the panic window to the step t falls in,
// against the step returns' sd as of the step before the window, as the
// engine has reached it; ok is false until the price has moved a
// window's steps.
func (p *Price) Fall(t sched.Time) (f Fall, ok bool) {
	k, w := p.c.step0(t), p.t.window
	if k < w || len(p.s.Vars) < w {
		return Fall{}, false
	}
	sd := math.Sqrt(p.s.Vars[len(p.s.Vars)-w])
	return Fall{Step: k, Short: p.log(k) - p.log(k-w), Sigma: max(sd, p.t.floor), Window: w}, true
}

// Want adds an order of ada at t, which the engine has advanced to, to
// the step's wanted flow: what the price hears, whether or not an
// exchange fills it.
func (p *Price) Want(t sched.Time, side Side, ada float64) {
	check.Pre(p.c.step0(t) == p.s.Step, "market.Price.Want: the engine advances to an order's step first")
	check.Pre(ada >= 0, "market.Price.Want: an order wants no negative ADA")
	switch side {
	case Buy:
		p.s.WantBuy += ada
	case Forced:
		p.s.Forced += ada
		p.s.WantSell += ada
	default:
		p.s.WantSell += ada
	}
}

// Fill adds a trade of ada at t, which the engine has advanced to, to the
// step's volume: a buy, or a sale. It does not move the price; Want does.
func (p *Price) Fill(t sched.Time, buy bool, ada float64) {
	check.Pre(p.c.step0(t) == p.s.Step, "market.Price.Fill: the engine advances to a fill's step first")
	if buy {
		p.s.Buy += ada
		return
	}
	p.s.Sell += ada
}

// Supplied is the supply stream's ADA in all, from the start to the step
// the engine has reached: what the restocks deliver.
func (p *Price) Supplied() float64 { return p.s.Supplied }

// Save is a copy of the state, the price's snapshot section.
func (p *Price) Save() State {
	s := p.s
	s.Recent = slices.Clone(s.Recent)
	s.Vars = slices.Clone(s.Vars)
	if s.Excite != nil {
		e := *s.Excite
		s.Excite = &e
	}
	return s
}

// Load sets the state to a snapshot's.
func (p *Price) Load(s State) error {
	if len(s.Recent) > p.keep || len(s.Recent) > s.Step || s.Step < 0 || len(s.Vars) > min(p.t.window, s.Step) {
		return fmt.Errorf("market: price state at step %d holds %d past steps and %d past variances, want at most %d and %d", s.Step, len(s.Recent), len(s.Vars), min(p.keep, max(s.Step, 0)), min(p.t.window, max(s.Step, 0)))
	}
	for _, v := range append([]float64{s.Log, s.Mean, s.Net, s.Buy, s.Sell, s.WantBuy, s.WantSell, s.Forced, s.Supplied, s.Var, s.Swing}, s.Vars...) {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return fmt.Errorf("market: price state at step %d holds %v, want finite numbers", s.Step, v)
		}
	}
	if s.Var < 0 || s.Swing < 0 || slices.ContainsFunc(s.Vars, func(v float64) bool { return v < 0 }) {
		return fmt.Errorf("market: price state at step %d holds a negative variance", s.Step)
	}
	if (s.Excite == nil) != (p.t.ex == nil) {
		return fmt.Errorf("market: price state at step %d has excitation state %v, the market an excitation %v", s.Step, s.Excite != nil, p.t.ex != nil)
	}
	if p.t.ex != nil {
		if err := p.t.ex.check(s.Excite); err != nil {
			return err
		}
		e := *s.Excite
		s.Excite = &e
	}
	s.Recent = slices.Clone(s.Recent)
	s.Vars = slices.Clone(s.Vars)
	p.s = s
	return nil
}
