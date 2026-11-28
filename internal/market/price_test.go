package market

import (
	"math"
	"testing"

	"github.com/chrisguiney/cardano-continuum/internal/profile"
	"github.com/chrisguiney/cardano-continuum/internal/sched"
)

const stepMs = sched.Time(10_000)

func near(a, b float64) bool { return math.Abs(a-b) <= 1e-12*max(1, math.Abs(a), math.Abs(b)) }

// A fill of ada moves the next step's price by impact*tanh(ada/depth), never the
// price of the step it was quoted in: the price that fills an order is the
// one quoted for its step (models/specs/price-feedback NoLookAhead).
func TestFillMovesOnlyTheNextStep(t *testing.T) {
	a, b := path(1), path(1)
	at := 2*stepMs + 5_000
	a.Price().Advance(at)
	b.Price().Advance(at)
	quoted := a.ADA(at)

	a.Price().Fill(at, true, 2_000)
	if a.ADA(at) != quoted {
		t.Fatalf("a fill moved its own step's price: %v to %v", quoted, a.ADA(at))
	}

	next := 3 * stepMs
	moves := a.Price().Advance(next)
	b.Price().Advance(next)
	ada := profile.DefaultMarkets().ADA
	impact, _ := ada.Feedback()
	want := impact * math.Tanh(2_000/ada.Depth)
	if got := math.Log(a.ADA(next) / b.ADA(next)); !near(got, want) {
		t.Fatalf("buy of 2000 ADA moved log price %v, want %v", got, want)
	}

	if len(moves) != 1 || moves[0].Step != 3 || moves[0].Buy != 2_000 || moves[0].Sell != 0 || !near(moves[0].Impact, want) || moves[0].ADA != a.ADA(next) {
		t.Fatalf("moves %+v, want one to step 3 with the buy", moves)
	}
}

// A sale moves the price down, and buys and sales in one step net out.
func TestFlowNets(t *testing.T) {
	a, b, c := path(1), path(1), path(1)
	at := stepMs
	for _, p := range []*Path{a, b, c} {
		p.Price().Advance(at)
	}
	a.Price().Fill(at, true, 500)
	a.Price().Fill(at, false, 500)
	b.Price().Fill(at, false, 500)
	for _, p := range []*Path{a, b, c} {
		p.Price().Advance(2 * stepMs)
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
		a.Price().Advance(at)
		b.Price().Advance(at)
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
		p.Price().Advance(at)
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
		p.Price().Advance(at)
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
		if at := k * stepMs; a.ADA(at) != b.ADA(at) || a.Trend(0, at) != b.Trend(0, at) {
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

// Kappa pulls the price back to the fundamental: without noise, a pump
// decays at exp(-kappa t).
func TestKappaPullsToFundamental(t *testing.T) {
	m := profile.DefaultMarkets()
	m.ADA.Vol, m.ADA.Drift, m.ADA.JumpRate = 0, 0, 0
	p := New(seed(1), m)
	p.Price().Advance(0)
	p.Price().Fill(0, true, 1e9)
	p.Price().Advance(stepMs)
	pump := math.Log(p.ADA(stepMs) / m.ADA.Start)

	p.Price().Advance(stepMs + hour)
	_, kappa := m.ADA.Feedback()
	left := math.Log(p.ADA(stepMs+hour) / m.ADA.Start)
	if want := pump * math.Pow(1-kappa*float64(stepMs)/float64(hour), 360); !near(left, want) {
		t.Fatalf("pump %v left %v after an hour, want %v", pump, left, want)
	}
}

// Dip buying recovers a crash (models/specs/price-feedback Recovers): with
// no fundamental, a population that buys in proportion to the drawdown
// takes the price from a crash below a fifth of its start back above half its start within a few
// run hours, on every seed, while the walk's noise runs on.
func TestDipBuyingRecovers(t *testing.T) {
	m := profile.DefaultMarkets()
	m.ADA.Kappa = new(float64)
	for s := range uint64(8) {
		p := New(seed(s), m)
		for k := sched.Time(0); k < 400; k++ {
			p.Price().Advance(k * stepMs)
			p.Price().Fill(k*stepMs, false, 10*m.ADA.Depth)
		}
		crash := 400 * stepMs
		p.Price().Advance(crash)
		start := p.ADA(crash)
		if start > m.ADA.Start/5 {
			t.Fatalf("seed %d: crash to %v, want below a fifth", s, start)
		}

		recovered := sched.Time(-1)
		for k := sched.Time(400); k < 400+6*360; k++ {
			at := k * stepMs
			p.Price().Advance(at)
			if p.ADA(at) > m.ADA.Start/2 {
				recovered = at
				break
			}
			draw := max(0, -math.Log(p.ADA(at)/m.ADA.Start))
			p.Price().Fill(at, true, m.ADA.Depth*draw)
		}
		if recovered < 0 {
			t.Fatalf("seed %d: no recovery from %v within 6h", s, start)
		}
	}
}

// Under the defaults the pull keeps the walk in a band with no floor or
// cap in the rules (models/specs/price-feedback Bounded): over a hundred
// run hours with no flow, log price stays within 5 of the fundamental on
// every seed, where the old walk lost Vol²/2 an hour.
func TestPriceStaysBounded(t *testing.T) {
	m := profile.DefaultMarkets()
	for s := range uint64(8) {
		p := New(seed(s), m)
		for at := sched.Time(0); at <= 100*hour; at += stepMs {
			p.Price().Advance(at)
			if d := math.Log(p.ADA(at) / m.ADA.Start); math.Abs(d) > 5 {
				t.Fatalf("seed %d: log price %+.2f off the fundamental at %.1fh", s, d, float64(at)/float64(hour))
			}
		}
	}
}

// A shock moves the exogenous walk at its step by its log size, and
// nothing before it: the price at the shock's step is the unshocked one
// times exp(log), the fundamental stays where it was.
func TestShockMovesItsStep(t *testing.T) {
	m := profile.DefaultMarkets()
	at := 30 * stepMs
	m.ADA.Shocks = []profile.Shock{{At: float64(at+4_000) / 1000, Log: -0.693}}
	a, b := New(seed(3), m), path(3)
	for k := sched.Time(0); k <= 30; k++ {
		a.Price().Advance(k * stepMs)
		b.Price().Advance(k * stepMs)
		if k < 30 && a.ADA(k*stepMs) != b.ADA(k*stepMs) {
			t.Fatalf("step %d: shocked %v before its step, unshocked %v", k, a.ADA(k*stepMs), b.ADA(k*stepMs))
		}
	}
	if got := math.Log(a.ADA(at) / b.ADA(at)); !near(got, -0.693) {
		t.Fatalf("shock moved log price %v at its step, want -0.693", got)
	}
}
