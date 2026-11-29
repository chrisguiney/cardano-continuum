package market

import (
	"math"
	"testing"

	"github.com/chrisguiney/cardano-continuum/internal/profile"
	"github.com/chrisguiney/cardano-continuum/internal/sched"
)

const stepMs = sched.Time(10_000)

func near(a, b float64) bool { return math.Abs(a-b) <= 1e-12*max(1, math.Abs(a), math.Abs(b)) }

// wallets is the active wallets the tests' markets have: the book's depth
// is wallets times the wallet depth.
const wallets = 100

// depth is the default market's book depth at wallets.
func depth() float64 { return wallets * profile.DefaultMarkets().ADA.WalletDepth }

// A fill moves the next step's price by impact times its saturated flow's
// excess over the baseline, over the depth, never the price of the step it
// was quoted in: the price that fills an order is the one quoted for its
// step (models/specs/price-feedback NoLookAhead). A buy of one depth
// saturates to tanh(1) depths, and the baseline averages it in at alpha,
// so 1 - alpha of that is excess.
func TestFillMovesOnlyTheNextStep(t *testing.T) {
	a, b := path(1), path(1)
	at := 2*stepMs + 5_000
	a.Price().Advance(at, wallets)
	b.Price().Advance(at, wallets)
	quoted := a.ADA(at)

	a.Price().Fill(at, true, depth())
	if a.ADA(at) != quoted {
		t.Fatalf("a fill moved its own step's price: %v to %v", quoted, a.ADA(at))
	}

	next := 3 * stepMs
	moves := a.Price().Advance(next, wallets)
	b.Price().Advance(next, wallets)
	ada := profile.DefaultMarkets().ADA
	impact, _ := ada.Feedback()
	alpha := -math.Expm1(-profile.DefaultMarkets().Step / ada.Baseline)
	want := impact * (1 - alpha) * math.Tanh(1)
	if got := math.Log(a.ADA(next) / b.ADA(next)); !near(got, want) {
		t.Fatalf("buy of one depth moved log price %v, want %v", got, want)
	}

	if len(moves) != 1 || moves[0].Step != 3 || moves[0].Buy != depth() || !near(moves[0].Base, alpha*depth()*math.Tanh(1)) || moves[0].Depth != depth() || moves[0].Sell != 0 || !near(moves[0].Impact, want) || moves[0].ADA != a.ADA(next) {
		t.Fatalf("moves %+v, want one to step 3 with the buy", moves)
	}
}

// A sale moves the price down, and buys and sales in one step net out.
func TestFlowNets(t *testing.T) {
	a, b, c := path(1), path(1), path(1)
	at := stepMs
	for _, p := range []*Path{a, b, c} {
		p.Price().Advance(at, wallets)
	}
	a.Price().Fill(at, true, 500)
	a.Price().Fill(at, false, 500)
	b.Price().Fill(at, false, 500)
	for _, p := range []*Path{a, b, c} {
		p.Price().Advance(2*stepMs, wallets)
	}
	if a.ADA(2*stepMs) != c.ADA(2*stepMs) {
		t.Fatal("an equal buy and sale moved the price")
	}
	if !(b.ADA(2*stepMs) < c.ADA(2*stepMs)) {
		t.Fatal("a sale did not lower the price")
	}
}

// Reading ahead of the engine's step is a forecast that changes nothing:
// a path read at future times then advanced equals one only advanced, and
// the forecast is today's price moved by the exogenous walk.
func TestReadsAheadAreForecasts(t *testing.T) {
	a, b := path(4), path(4)
	_ = a.ADA(3 * hour)
	_ = a.Trend(0, 2*hour)
	for k := sched.Time(1); k < 400; k++ {
		at := k * stepMs
		a.Price().Advance(at, wallets)
		b.Price().Advance(at, wallets)
		a.Price().Fill(at, k%3 == 0, 300)
		b.Price().Fill(at, k%3 == 0, 300)
	}
	if a.ADA(400*stepMs) != b.ADA(400*stepMs) {
		t.Fatal("reading ahead changed the realised price")
	}

	now := 399 * stepMs
	later := now + hour
	x := a.c
	want := a.ADA(now) * math.Exp(x.at(later).ada-x.at(now).ada)
	if got := a.ADA(later); !near(got, want) {
		t.Fatalf("forecast %v, want %v", got, want)
	}
}

// Past prices inside the longest window are the realised ones, so a trend
// or a death factor reads the price the wallets actually saw.
func TestHistoryIsRealised(t *testing.T) {
	p := path(5)
	seen := map[sched.Time]float64{}
	for k := sched.Time(0); k <= 400; k++ {
		at := k * stepMs
		p.Price().Advance(at, wallets)
		seen[at] = p.ADA(at)
		p.Price().Fill(at, k%2 == 0, float64(100+k%7*50))
	}

	now := 400 * stepMs
	m := profile.DefaultMarkets()
	window := sched.Time(m.Deaths.Window * 1000)
	for at := now - window; at <= now; at += stepMs {
		if p.ADA(at) != seen[at] {
			t.Fatalf("ADA(%d) = %v after the fact, %v at the time", at, p.ADA(at), seen[at])
		}
	}
}

// Saving and loading the price state continues the path exactly.
func TestSaveLoadContinues(t *testing.T) {
	a := path(6)
	fill := func(p *Path, k sched.Time) {
		at := k * stepMs
		p.Price().Advance(at, wallets)
		p.Price().Fill(at, k%5 < 2, float64(200+k%11*40))
	}

	for k := sched.Time(0); k < 300; k++ {
		fill(a, k)
	}
	b := path(6)
	if err := b.Price().Load(a.Price().Save()); err != nil {
		t.Fatal(err)
	}

	for k := sched.Time(300); k < 600; k++ {
		fill(a, k)
		fill(b, k)
		if at := k * stepMs; a.ADA(at) != b.ADA(at) || a.Trend(0, at) != b.Trend(0, at) || a.Price().Dip(at) != b.Price().Dip(at) {
			t.Fatalf("step %d: loaded path %v, original %v", k, b.ADA(at), a.ADA(at))
		}
	}
}

// A state from another market's parameters is refused.
func TestLoadRefusesForeignState(t *testing.T) {
	s := path(1).Price().Save()
	s.Recent = append(s.Recent, make([]float64, 1000)...)
	if err := path(1).Price().Load(s); err == nil {
		t.Fatal("loaded a state with more history than the windows keep")
	}
}

// quiet is the default market without the walk's noise, regime or jumps.
func quiet() profile.Markets {
	m := profile.DefaultMarkets()
	m.ADA.NewsVol, m.ADA.NoiseVol, m.ADA.Drift, m.ADA.JumpRate = 0, 0, 0, 0
	return m
}

// Kappa pulls the price back to the fundamental: without noise or flow, a
// shock decays at exp(-kappa t).
func TestKappaPullsToFundamental(t *testing.T) {
	m := quiet()
	m.ADA.Shocks = []profile.Shock{{At: float64(stepMs) / 1000, Log: 0.5}}
	p := New(seed(1), m)
	p.Price().Advance(stepMs, wallets)
	p.Price().Advance(stepMs+hour, wallets)
	_, kappa := m.ADA.Feedback()
	left := math.Log(p.ADA(stepMs+hour) / m.ADA.Start)
	if want := 0.5 * math.Pow(1-kappa*float64(stepMs)/float64(hour), 360); !near(left, want) {
		t.Fatalf("shock 0.5 left %v after an hour, want %v", left, want)
	}
}

// A standing net buy, the steady inflow of income bought in, is the
// baseline the flow is measured against, so it does not ratchet the price:
// with no noise and no fundamental, once the baseline has caught up (twelve
// of its time constants) another two of the same net buy every step move
// log price by less than 0.01, where against raw flow they would lift it
// by impact*tanh(net/depth) every step.
func TestBiasDoesNotRatchet(t *testing.T) {
	m := quiet()
	m.ADA.Kappa = new(float64)
	p := New(seed(2), m)
	tau := sched.Time(m.ADA.Baseline * 1000)
	buy := func(from, to sched.Time) {
		for at := from; at < to; at += stepMs {
			p.Price().Advance(at, wallets)
			p.Price().Fill(at, true, depth()/2)
			p.Price().Fill(at, false, depth()/4)
		}
		p.Price().Advance(to, wallets)
	}

	buy(0, 12*tau)
	settled := p.ADA(12 * tau)
	buy(12*tau, 14*tau)
	impact, _ := m.ADA.Feedback()
	if d, raw := math.Log(p.ADA(14*tau)/settled), float64(2*tau/stepMs)*impact*math.Tanh(0.25); math.Abs(d) > 0.01 {
		t.Fatalf("a standing net buy moved log price %+.3f in two baselines once settled; raw flow would move it %+.1f", d, raw)
	}
}

// A surge over the baseline moves the price: after an hour of standing
// net buying, ten minutes of an extra depth of buying a step lift log price
// by at least half of what the same excess would make against a baseline
// that did not adapt at all.
func TestSurgeMoves(t *testing.T) {
	m := quiet()
	m.ADA.Kappa = new(float64)
	p := New(seed(2), m)
	surge := sched.Time(360)
	for k := sched.Time(0); k < surge+60; k++ {
		at := k * stepMs
		p.Price().Advance(at, wallets)
		p.Price().Fill(at, true, depth()/2)
		if k >= surge {
			p.Price().Fill(at, true, depth())
		}
	}
	before := p.ADA(surge * stepMs)
	end := (surge + 60) * stepMs
	p.Price().Advance(end, wallets)
	impact, _ := m.ADA.Feedback()
	if got, full := math.Log(p.ADA(end)/before), 60*impact*math.Tanh(1); got < full/2 {
		t.Fatalf("surge lifted log price %.3f, want at least %.3f", got, full/2)
	}
}

// The book's depth scales with the active wallets, so impact means the
// same at any population: ten times the wallets trading ten times the
// flow walk the same price.
func TestDepthScalesWithWallets(t *testing.T) {
	a, b := path(7), path(7)
	for k := sched.Time(0); k < 600; k++ {
		at := k * stepMs
		a.Price().Advance(at, 200)
		b.Price().Advance(at, 2000)
		ada := float64(100 + k%13*70)
		a.Price().Fill(at, k%3 != 0, ada)
		b.Price().Fill(at, k%3 != 0, 10*ada)
	}
	end := 600 * stepMs
	a.Price().Advance(end, 200)
	b.Price().Advance(end, 2000)
	if !near(math.Log(a.ADA(end)), math.Log(b.ADA(end))) {
		t.Fatalf("200 wallets walk to %v, 2000 wallets trading ten times the flow to %v", a.ADA(end), b.ADA(end))
	}
}

// Dip buying recovers a crash (models/specs/price-feedback Recovers): with
// no fundamental, a population that buys in proportion to the drawdown
// takes the price from a crash below a fifth of its start back above half
// its start within six run hours, on every seed, while the walk's noise
// runs on.
func TestDipBuyingRecovers(t *testing.T) {
	m := profile.DefaultMarkets()
	m.ADA.Kappa = new(float64)
	crash := 360 * stepMs
	m.ADA.Shocks = []profile.Shock{{At: float64(crash) / 1000, Log: -3}}
	for s := range uint64(8) {
		p := New(seed(s), m)
		for k := sched.Time(0); k <= 360; k++ {
			p.Price().Advance(k*stepMs, wallets)
		}
		start := p.ADA(crash)
		if start > m.ADA.Start/5 {
			t.Fatalf("seed %d: crash to %v, want below a fifth", s, start)
		}

		recovered := sched.Time(-1)
		for k := sched.Time(360); k < 360+6*360; k++ {
			at := k * stepMs
			p.Price().Advance(at, wallets)
			if p.ADA(at) > m.ADA.Start/2 {
				recovered = at
				break
			}
			draw := max(0, -math.Log(p.ADA(at)/m.ADA.Start))
			p.Price().Fill(at, true, depth()*draw)
		}
		if recovered < 0 {
			t.Fatalf("seed %d: no recovery from %v within 6h", s, start)
		}
	}
}

// With no flow the pull alone keeps the price in a band around the
// fundamental with no floor or cap in the rules (models/specs/price-feedback
// Bounded): over a hundred run hours, log price stays within 5 of the
// fundamental on every seed, though the fundamental itself wanders.
func TestPriceStaysBounded(t *testing.T) {
	m := profile.DefaultMarkets()
	m.ADA.Kappa = ptr(0.5)
	for s := range uint64(8) {
		p := New(seed(s), m)
		for at := sched.Time(0); at <= 100*hour; at += stepMs {
			p.Price().Advance(at, wallets)
			if d := math.Log(p.ADA(at)) - p.c.at(at).fund; math.Abs(d) > 5 {
				t.Fatalf("seed %d: log price %+.2f off the fundamental at %.1fh", s, d, float64(at)/float64(hour))
			}
		}
	}
}

func ptr(v float64) *float64 { return &v }

// A shock moves the exogenous walk at its step by its log size, and
// nothing before it: the price at the shock's step is the unshocked one
// times exp(log), the fundamental stays where it was.
func TestShockMovesItsStep(t *testing.T) {
	m := profile.DefaultMarkets()
	at := 30 * stepMs
	m.ADA.Shocks = []profile.Shock{{At: float64(at+4_000) / 1000, Log: -0.693}}
	a, b := New(seed(3), m), path(3)
	for k := sched.Time(0); k <= 30; k++ {
		a.Price().Advance(k*stepMs, wallets)
		b.Price().Advance(k*stepMs, wallets)
		if k < 30 && a.ADA(k*stepMs) != b.ADA(k*stepMs) {
			t.Fatalf("step %d: shocked %v before its step, unshocked %v", k, a.ADA(k*stepMs), b.ADA(k*stepMs))
		}
	}
	if got := math.Log(a.ADA(at) / b.ADA(at)); !near(got, -0.693) {
		t.Fatalf("shock moved log price %v at its step, want -0.693", got)
	}
}

// Dip is the price's distance under its moving average: a shock of -0.5
// reads as almost all of it at once, and the average catches up over its
// window, so a third of the window later the dip is still most of it.
func TestDipReadsTheMovingAverage(t *testing.T) {
	m := quiet()
	m.ADA.Kappa = new(float64)
	shock := 10 * stepMs
	m.ADA.Shocks = []profile.Shock{{At: float64(shock) / 1000, Log: -0.5}}
	p := New(seed(4), m)
	p.Price().Advance(shock-stepMs, wallets)
	if d := p.Price().Dip(shock - stepMs); d != 0 {
		t.Fatalf("dip %v before any move, want 0", d)
	}

	p.Price().Advance(shock, wallets)
	beta := -math.Expm1(-m.Step / m.ADA.Average)
	if d := p.Price().Dip(shock); !near(d, -0.5*(1-beta)) {
		t.Fatalf("dip %v right after the shock, want %v", d, -0.5*(1-beta))
	}

	later := shock + sched.Time(m.ADA.Average*1000/3)
	p.Price().Advance(later, wallets)
	if d := p.Price().Dip(later); !(d < -0.3 && d > -0.5) {
		t.Fatalf("dip %v a third of the window later, want most of the shock still", d)
	}
}

// A lone whale's order moves the price by at most about impact, and its
// echo in the baseline gives back no more than it moved: a sale of a
// hundred depths, then silence for many baselines, leaves log price where
// it started. Were the baseline to average the raw flow while the step
// saturates, the echo of the hundred depths would lift the price by about
// a hundred impacts.
func TestWhaleEchoIsBounded(t *testing.T) {
	m := quiet()
	m.ADA.Kappa = new(float64)
	p := New(seed(5), m)
	p.Price().Advance(stepMs, wallets)
	p.Price().Fill(stepMs, false, 100*depth())
	p.Price().Advance(2*stepMs, wallets)
	impact, _ := m.ADA.Feedback()
	if d := math.Log(p.ADA(2*stepMs) / m.ADA.Start); d < -1.01*impact || d > -0.5*impact {
		t.Fatalf("a whale's sale moved log price %+.3f, want about -impact %.2f", d, impact)
	}

	end := 2*stepMs + 20*sched.Time(m.ADA.Baseline*1000)
	p.Price().Advance(end, wallets)
	if d := math.Log(p.ADA(end) / m.ADA.Start); math.Abs(d) > 0.01 {
		t.Fatalf("a whale's sale and its echo left log price %+.3f, want 0", d)
	}
}

// A growing population buying the same per wallet does not ratchet the
// price: the baseline averages the flow over the depth, which grows with
// the wallets, so births that add buyers add no excess. Once the baseline
// has the standing buy, ten times the wallets over ten hours, each buying
// as before, move log price by less than 0.02 (a step's flow meets the
// depth of the step after it, a few wallets more), where a baseline of ADA
// would trail the growing flow by a baseline's worth of growth all along.
func TestGrowthDoesNotRatchet(t *testing.T) {
	m := quiet()
	m.ADA.Kappa = new(float64)
	p := New(seed(6), m)
	tau := sched.Time(m.ADA.Baseline * 1000)
	per := m.ADA.WalletDepth / 4
	step := func(at sched.Time, w int) {
		p.Price().Advance(at, w)
		p.Price().Fill(at, true, per*float64(w))
	}

	for at := sched.Time(0); at < 12*tau; at += stepMs {
		step(at, wallets)
	}
	settled := p.ADA(12*tau - stepMs)
	grow := 10 * hour
	for at := sched.Time(0); at < grow; at += stepMs {
		step(12*tau+at, wallets+int(9*wallets*at/grow))
	}
	end := 12*tau + grow
	p.Price().Advance(end, 10*wallets)
	if d := math.Log(p.ADA(end) / settled); math.Abs(d) > 0.02 {
		t.Fatalf("ten times the wallets buying as before moved log price %+.3f", d)
	}
}

// The excess telescopes: with no walk and no pull, any sequence of flows
// at one depth moves log price by exactly impact (1-a)/a times the
// baseline's change, so the price ends where the baseline ends: a pulse
// gives back what it moved, a lasting change of the standing flow moves
// the price once (models/specs/price-feedback RawFlowBug for the raw flow,
// which keeps moving it).
func TestImpactTelescopes(t *testing.T) {
	m := quiet()
	m.ADA.Kappa = new(float64)
	p := New(seed(3), m)
	for k := sched.Time(0); k < 2000; k++ {
		at := k * stepMs
		p.Price().Advance(at, wallets)
		p.Price().Fill(at, k%7 < 4, float64(k%13)*depth()/8)
	}
	end := 2000 * stepMs
	p.Price().Advance(end, wallets)
	impact, _ := m.ADA.Feedback()
	alpha := -math.Expm1(-m.Step / m.ADA.Baseline)
	base := p.Price().Save().Base
	if got, want := math.Log(p.ADA(end)/m.ADA.Start), impact*(1-alpha)/alpha*base; math.Abs(got-want) > 1e-9 {
		t.Fatalf("log price moved %v, want impact (1-a)/a base = %v", got, want)
	}
}
