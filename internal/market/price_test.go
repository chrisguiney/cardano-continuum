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

// side is a wanted buy or a wanted sale.
func side(buy bool) Side {
	if buy {
		return Buy
	}
	return Sell
}

// A wanted order moves the next step's price by impact times the tanh of
// the excess demand it makes, in depths, never the price of the step it
// was quoted in: the price that fills an order is the one quoted for its
// step (models/specs/price-feedback NoLookAhead). A filled trade alone is
// volume: what moves the price is what was wanted.
func TestWantMovesOnlyTheNextStep(t *testing.T) {
	m := quiet()
	a, b := New(seed(1), m), New(seed(1), m)
	at := 2*stepMs + 5_000
	a.Price().Advance(at, wallets)
	b.Price().Advance(at, wallets)
	quoted := a.ADA(at)

	a.Price().Want(at, Buy, depth())
	b.Price().Fill(at, true, depth())
	if a.ADA(at) != quoted {
		t.Fatalf("a wanted buy moved its own step's price: %v to %v", quoted, a.ADA(at))
	}

	next := 3 * stepMs
	moves := a.Price().Advance(next, wallets)
	filled := b.Price().Advance(next, wallets)
	impact, _ := m.ADA.Feedback()
	want := impact * math.Tanh(1)
	if got := math.Log(a.ADA(next) / b.ADA(next)); !near(got, want) {
		t.Fatalf("a wanted buy of one depth moved log price %v, want %v", got, want)
	}
	if len(moves) != 1 || moves[0].Step != 3 || moves[0].WantBuy != depth() || moves[0].Excess != 1 || moves[0].Supply != 0 || moves[0].Depth != depth() || moves[0].Buy != 0 || !near(moves[0].Impact, want) || moves[0].ADA != a.ADA(next) {
		t.Fatalf("moves %+v, want one to step 3 with the wanted buy", moves)
	}
	if len(filled) != 1 || filled[0].Buy != depth() || filled[0].Impact != 0 {
		t.Fatalf("moves %+v, want the filled buy recorded and nothing moved", filled)
	}
}

// A wanted sale moves the price down, and wanted buys and sales in one
// step net out. A forced sale is a wanted sale of its own kind: it moves
// the price as any sale does and is counted apart.
func TestFlowNets(t *testing.T) {
	m := quiet()
	a, b, c, d := New(seed(1), m), New(seed(1), m), New(seed(1), m), New(seed(1), m)
	at := stepMs
	for _, p := range []*Path{a, b, c, d} {
		p.Price().Advance(at, wallets)
	}
	a.Price().Want(at, Buy, 500)
	a.Price().Want(at, Sell, 500)
	b.Price().Want(at, Sell, 500)
	d.Price().Want(at, Forced, 500)
	var forced []Move
	for _, p := range []*Path{a, b, c, d} {
		forced = p.Price().Advance(2*stepMs, wallets)
	}
	if a.ADA(2*stepMs) != c.ADA(2*stepMs) {
		t.Fatal("an equal wanted buy and sale moved the price")
	}
	if !(b.ADA(2*stepMs) < c.ADA(2*stepMs)) {
		t.Fatal("a wanted sale did not lower the price")
	}
	if d.ADA(2*stepMs) != b.ADA(2*stepMs) || len(forced) != 1 || forced[0].Forced != 500 || forced[0].WantSell != 500 {
		t.Fatalf("a forced sale moved the price to %v against a sale's %v, moves %+v", d.ADA(2*stepMs), b.ADA(2*stepMs), forced)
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
		a.Price().Want(at, side(k%3 == 0), 300)
		b.Price().Want(at, side(k%3 == 0), 300)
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
		p.Price().Want(at, side(k%2 == 0), float64(100+k%7*50))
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

// Saving and loading the price state continues the path exactly, the
// book's thinning (State.Swing) and the excitation (State.Excite)
// included.
func TestSaveLoadContinues(t *testing.T) {
	a := path(6)
	fill := func(p *Path, k sched.Time) {
		at := k * stepMs
		p.Price().Advance(at, wallets)
		p.Price().Count(at, k%5 < 2)
		p.Price().Want(at, side(k%5 < 2), float64(200+k%11*40))
		p.Price().Want(at, Forced, float64(k%3*30))
		p.Price().Fill(at, k%5 < 2, float64(100+k%11*40))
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
		at := k * stepMs
		if a.ADA(at) != b.ADA(at) || a.Trend(0, at) != b.Trend(0, at) || a.Price().Dip(at) != b.Price().Dip(at) {
			t.Fatalf("step %d: loaded path %v, original %v", k, b.ADA(at), a.ADA(at))
		}
		sa, ba := a.Price().Boost(at)
		sb, bb := b.Price().Boost(at)
		if sa != sb || ba != bb || sa == 1 {
			t.Fatalf("step %d: loaded boost %v %v, original %v %v", k, sb, bb, sa, ba)
		}
		fa, oka := a.Price().Fall(at)
		fb, okb := b.Price().Fall(at)
		if fa != fb || oka != okb || !oka {
			t.Fatalf("step %d: loaded fall %+v %v, original %+v %v", k, fb, okb, fa, oka)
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
	s = path(1).Price().Save()
	s.Vars = make([]float64, 10)
	if err := path(1).Price().Load(s); err == nil {
		t.Fatal("loaded a state with more past variances than the panic window reads")
	}
	s = path(1).Price().Save()
	s.Var = -1
	if err := path(1).Price().Load(s); err == nil {
		t.Fatal("loaded a negative variance")
	}
	s = path(1).Price().Save()
	s.Swing = -1
	if err := path(1).Price().Load(s); err == nil {
		t.Fatal("loaded a negative depth variance")
	}
	s = path(1).Price().Save()
	s.Swing = math.Inf(1)
	if err := path(1).Price().Load(s); err == nil {
		t.Fatal("loaded an infinite depth variance")
	}
	s = path(1).Price().Save()
	s.WantBuy = math.NaN()
	if err := path(1).Price().Load(s); err == nil {
		t.Fatal("loaded a state with a wanted buy that is not a number")
	}
}

// whole is m with a book that keeps all its depth: the price rule
// without the thinning (profile.Depth), which the tests of the rest of the
// rule hold apart.
func whole(m profile.Markets) profile.Markets {
	m.ADA.Depth.Min = ptr(1)
	return m
}

// quiet is the default market without the walk's noise, regime or jumps,
// without the supply stream or the thinning, and with each step's wanted flow heard
// alone, unaveraged: only the flow a test makes and the pull move the
// price.
func quiet() profile.Markets {
	m := whole(profile.DefaultMarkets())
	m.ADA.NewsVol, m.ADA.NoiseVol, m.ADA.Drift, m.ADA.JumpRate = 0, 0, 0, 0
	m.ADA.Supply.S0 = new(float64)
	m.ADA.Smooth = new(float64)
	return m
}

// Lumpy wanted flow rests where its mean meets the supply once the price
// averages it before tanh saturates it: a fiat-sized buy of six times the
// supply one step in six, nothing between, leaves the start within 0.02
// over four hours when averaged over a minute, where heard a step at a
// time the saturated lump counts for less than the five quiet steps
// against the supply and the price sinks by more than 0.2.
func TestAveragedExcessRestsAtMeanWanted(t *testing.T) {
	const q = 0.5
	for _, c := range []struct {
		smooth float64
		rests  bool
	}{{60, true}, {0, false}} {
		m := closed(q, 0)
		m.ADA.Smooth = ptr(c.smooth)
		p := New(seed(1), m)
		for k := range 4 * 360 {
			at := sched.Time(k) * stepMs
			p.Price().Advance(at, wallets)
			if k%6 == 0 {
				p.Price().Want(at, Buy, 6*q*depth()*m.ADA.Start/p.ADA(at))
			}
		}
		p.Price().Advance(4*hour, wallets)
		d := math.Log(p.ADA(4*hour) / m.ADA.Start)
		if rests := math.Abs(d) < 0.02; rests != c.rests || (!c.rests && d > -0.2) {
			t.Fatalf("smooth %v s: log price moved %+.3f in four hours, want resting %v", c.smooth, d, c.rests)
		}
	}
}

// closed is quiet with a supply stream of s0 depths per wallet a step,
// elasticity eta, and no pull.
func closed(s0, eta float64) profile.Markets {
	m := quiet()
	m.ADA.Kappa = new(float64)
	m.ADA.Supply.S0, m.ADA.Supply.Eta = ptr(s0), ptr(eta)
	return m
}

// fiat runs p from step from to step to, every step wanting fiat-sized
// buys of qf depths at the start price (more ADA the cheaper ADA is), q
// of ADA-sized buys and qs of sales, all per wallet at w(k) active
// wallets, the way households buy a sum of money and agendas a sum of
// ADA.
func fiat(p *Path, from, to int, qf, qs float64, w func(k int) int) {
	start := p.Params().ADA.Start
	wd := p.Params().ADA.WalletDepth
	for k := from; k < to; k++ {
		at := sched.Time(k) * stepMs
		n := w(k)
		p.Price().Advance(at, n)
		book := wd * float64(n)
		p.Price().Want(at, Buy, qf*book*start/p.ADA(at))
		p.Price().Want(at, Sell, qs*book)
	}
	p.Price().Advance(sched.Time(to)*stepMs, w(to))
}

// fixed is a population of wallets wallets.
func fixed(int) int { return wallets }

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

// S0 is chosen so the start is the resting price: wanted fiat-sized buys
// of qf depths a wallet, less sales of qs and forced sales sized in fiat of
// qx, equal the supply s0 = qf - qs - qx there, so with nothing else
// moving the price it stays put at any eta, with the pull on
// (lab/tests/test_closed.py test_the_start_is_a_fixed_point).
func TestStartIsAFixedPoint(t *testing.T) {
	const qf, qs, qx = 0.4, 0.2, 0.05
	for _, eta := range []float64{0, 0.5, 2} {
		m := quiet()
		m.ADA.Supply.S0, m.ADA.Supply.Eta = ptr(qf-qs-qx), ptr(eta)
		p := New(seed(1), m)
		book := m.ADA.WalletDepth * wallets
		for k := range 4 * 360 {
			at := sched.Time(k) * stepMs
			p.Price().Advance(at, wallets)
			cheap := m.ADA.Start / p.ADA(at)
			p.Price().Want(at, Buy, qf*book*cheap)
			p.Price().Want(at, Sell, qs*book)
			p.Price().Want(at, Forced, qx*book*cheap)
			if d := math.Log(p.ADA(at) / m.ADA.Start); math.Abs(d) > 1e-12 {
				t.Fatalf("eta %v: the start moved %v by step %d", eta, d, k)
			}
		}
	}
}

// A standing net buy matched by the supply does not ratchet the price;
// without the supply (s0 0) the same buy lifts it every step, by about
// impact times its excess in depths, until it has left any band
// (models/specs/price-feedback PriceFeedbackRawFlowBug).
func TestSupplyStopsTheRatchet(t *testing.T) {
	const q = 0.25
	matched := New(seed(2), closed(q, 0))
	fiat(matched, 0, 2*360, q, 0, fixed)
	if d := math.Log(matched.ADA(2*hour) / matched.Params().ADA.Start); math.Abs(d) > 1e-12 {
		t.Fatalf("a standing buy matched by the supply moved log price %+v in two hours", d)
	}
	raw := New(seed(2), closed(0, 0))
	for k := range 2 * 360 {
		at := sched.Time(k) * stepMs
		raw.Price().Advance(at, wallets)
		raw.Price().Want(at, Buy, q*depth())
	}
	raw.Price().Advance(2*hour, wallets)
	impact, _ := raw.Params().ADA.Feedback()
	if d, want := math.Log(raw.ADA(2*hour)/raw.Params().ADA.Start), 720*impact*math.Tanh(q); math.Abs(d-want) > 1e-9 {
		t.Fatalf("with no supply a standing buy lifted log price %+v in two hours, want %+v", d, want)
	}
}

// Doubling the fiat that buys ADA, with the fundamental held and no pull,
// moves log price by ln 2 / (1 + eta) whatever the impact: the supply
// reads the fundamental, so its lean is exp(eta (ln P - ln F)), and impact
// sets only how fast the price gets there (lab/tests/test_closed.py
// test_doubling_fiat_moves_the_level_by_ln2_over_one_plus_eta_with_a_frozen_mean).
func TestDoublingFiatMovesTheLevel(t *testing.T) {
	for _, eta := range []float64{0, 1} {
		for _, impact := range []float64{0.005, 0.02, 0.05} {
			m := closed(0.4, eta)
			m.ADA.Impact = ptr(impact)
			p := New(seed(1), m)
			fiat(p, 0, 12*360, 0.8, 0, fixed)
			if got, want := math.Log(p.ADA(12*hour)/m.ADA.Start), math.Ln2/(1+eta); math.Abs(got-want) > 1e-3 {
				t.Fatalf("eta %v impact %v: doubling fiat moved log price %v, want %v", eta, impact, got, want)
			}
		}
	}
}

// With kappa 0 and eta 0, fiat buying against a supply gives
// d ln P/dt = r (P*/P - 1), r = impact n qf with n steps an hour, so the
// ratio w = P/P* relaxes at exactly r: a halved price has 1 - w(t) =
// exp(-r t) / 2, and log price is half healed after -ln(2 - sqrt 2) / r
// (lab/tests/test_closed.py test_a_halved_price_recovers_at_rate_r).
func TestHalvedPriceRecoversAtRateR(t *testing.T) {
	const qf = 0.0175
	m := closed(qf, 0)
	m.ADA.Shocks = []profile.Shock{{At: float64(stepMs) / 1000, Log: -math.Ln2}}
	p := New(seed(1), m)
	impact, _ := m.ADA.Feedback()
	r := impact * 360 * qf
	half := -1
	w := make([]float64, 24*360+2)
	for k := range len(w) - 1 {
		fiat(p, k, k+1, qf, 0, fixed)
		w[k+1] = p.ADA(sched.Time(k+1)*stepMs) / m.ADA.Start
		if half < 0 && k > 0 && math.Log(w[k+1]) >= -math.Ln2/2 {
			half = k
		}
	}
	for _, h := range []int{1, 4, 12, 24} {
		if got, want := 1-w[1+360*h], 0.5*math.Exp(-r*float64(h)); math.Abs(got/want-1) > 0.01 {
			t.Fatalf("after %d h 1 - P/P* is %v, want %v", h, got, want)
		}
	}
	if got, want := float64(half)/360, -math.Log(2-math.Sqrt2)/r; math.Abs(got/want-1) > 0.01 {
		t.Fatalf("half healed after %v h, want %v", got, want)
	}
}

// Per step a small gap u moves to u (1 - a), a = impact (qf + eta s0): it
// shrinks while a < 2 and flips and grows past it, until tanh caps each
// step at impact (lab/tests/test_closed.py
// test_the_discrete_map_is_stable_below_a_gain_of_two).
func TestStableBelowAGainOfTwo(t *testing.T) {
	for _, c := range []struct {
		gain  float64
		grows bool
	}{{1.9, false}, {2.1, true}} {
		const impact = 0.5
		m := closed(c.gain/impact, 0)
		m.ADA.Impact = ptr(impact)
		m.ADA.Shocks = []profile.Shock{{At: float64(stepMs) / 1000, Log: 1e-4}}
		p := New(seed(1), m)
		fiat(p, 0, 200, c.gain/impact, 0, fixed)
		if d := math.Abs(math.Log(p.ADA(200*stepMs) / m.ADA.Start)); (d > 1e-3) != c.grows {
			t.Fatalf("gain %v: gap %v after 200 steps, want growing %v", c.gain, d, c.grows)
		}
	}
}

// The supply reads the fundamental, so the resting price follows a share
// eta / (1 + eta) of the fundamental's news: with the fundamental trending
// and no pull, log price climbs at eta / (1 + eta) times the trend once the
// lag has settled, and with eta 0 it ignores the news
// (lab/closed.ipynb section 10).
func TestSupplyOnTheFundamentalPassesNews(t *testing.T) {
	const trend = 0.05
	for _, eta := range []float64{0, 1, 4} {
		m := closed(0.4, eta)
		m.ADA.Trend = trend
		p := New(seed(1), m)
		fiat(p, 0, 6*360, 0.4, 0, fixed)
		from := math.Log(p.ADA(6 * hour))
		fiat(p, 6*360, 10*360, 0.4, 0, fixed)
		if got, want := (math.Log(p.ADA(10*hour))-from)/4, eta/(1+eta)*trend; math.Abs(got-want) > 0.02*trend {
			t.Fatalf("eta %v: price climbed %v an hour against the fundamental's %v, want %v", eta, got, trend, want)
		}
	}
}

// A growing population buying the same per wallet does not ratchet the
// price: the supply scales with the active wallets as the buying does, so
// births that add buyers add supply too. Ten times the wallets over ten
// hours, each buying as before, move log price by under 0.001 (a step's
// flow meets the supply and depth of the step after it, a few wallets
// more), where a fixed total supply would lift it by ln 10
// (lab/tests/test_closed.py
// test_supply_per_wallet_does_not_ratchet_as_the_population_grows).
func TestGrowthDoesNotRatchet(t *testing.T) {
	const q = 0.25
	p := New(seed(6), closed(q, 0))
	steps := 10 * 360
	grow := func(k int) int { return wallets + 9*wallets*min(k, steps)/steps }
	fiat(p, 0, steps, q, 0, grow)
	if d := math.Log(p.ADA(10*hour) / p.Params().ADA.Start); math.Abs(d) > 1e-3 {
		t.Fatalf("ten times the wallets buying as before moved log price %+v", d)
	}
}

// A surge of wanted buying over a balanced standing flow moves the price:
// ten minutes of an extra depth of buying a step lift log price by at
// least half of sixty steps of impact tanh(1).
func TestSurgeMoves(t *testing.T) {
	p := New(seed(2), closed(0.5, 0))
	surge := 360
	fiat(p, 0, surge, 0.5, 0, fixed)
	before := p.ADA(sched.Time(surge) * stepMs)
	for k := surge; k < surge+60; k++ {
		at := sched.Time(k) * stepMs
		p.Price().Advance(at, wallets)
		p.Price().Want(at, Buy, depth()/2+depth())
	}
	end := sched.Time(surge+60) * stepMs
	p.Price().Advance(end, wallets)
	impact, _ := p.Params().ADA.Feedback()
	if got, full := math.Log(p.ADA(end)/before), 60*impact*math.Tanh(1); got < full/2 {
		t.Fatalf("surge lifted log price %.3f, want at least %.3f", got, full/2)
	}
}

// The book's depth and the supply scale with the active wallets, so
// impact means the same at any population: ten times the wallets wanting
// ten times the flow walk the same price.
func TestDepthScalesWithWallets(t *testing.T) {
	a, b := path(7), path(7)
	for k := sched.Time(0); k < 600; k++ {
		at := k * stepMs
		a.Price().Advance(at, 200)
		b.Price().Advance(at, 2000)
		ada := float64(100 + k%13*700)
		a.Price().Want(at, side(k%3 != 0), ada)
		b.Price().Want(at, side(k%3 != 0), 10*ada)
	}
	end := 600 * stepMs
	a.Price().Advance(end, 200)
	b.Price().Advance(end, 2000)
	if d := math.Log(a.ADA(end)) - math.Log(b.ADA(end)); math.Abs(d) > 1e-9 {
		t.Fatalf("200 wallets walk to %v, 2000 wallets wanting ten times the flow to %v", a.ADA(end), b.ADA(end))
	}
}

// Dip buying recovers a crash (models/specs/price-feedback Recovers): with
// no fundamental and no supply, a population that buys in proportion to
// the drawdown takes the price from a crash below a fifth of its start
// back above half its start within six run hours, on every seed, while the
// walk's noise runs on.
func TestDipBuyingRecovers(t *testing.T) {
	m := profile.DefaultMarkets()
	m.ADA.Kappa = new(float64)
	m.ADA.Supply.S0 = new(float64)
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
			p.Price().Want(at, Buy, depth()*draw)
		}
		if recovered < 0 {
			t.Fatalf("seed %d: no recovery from %v within 6h", s, start)
		}
	}
}

// With no flow and no supply the pull alone keeps the price in a band
// around the fundamental with no floor or cap in the rules
// (models/specs/price-feedback Bounded): over a hundred run hours, log
// price stays within 5 of the fundamental on every seed, though the
// fundamental itself wanders.
func TestPriceStaysBounded(t *testing.T) {
	m := profile.DefaultMarkets()
	m.ADA.Kappa = ptr(0.5)
	m.ADA.Supply.S0 = new(float64)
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

// A lone whale's order moves the price by at most about impact, since
// tanh saturates the excess, and leaves no echo: a sale of a hundred
// depths, then silence, leaves log price one step's move from its start.
func TestWhaleIsCapped(t *testing.T) {
	m := quiet()
	m.ADA.Kappa = new(float64)
	p := New(seed(5), m)
	p.Price().Advance(stepMs, wallets)
	p.Price().Want(stepMs, Sell, 100*depth())
	p.Price().Advance(2*stepMs, wallets)
	impact, _ := m.ADA.Feedback()
	moved := math.Log(p.ADA(2*stepMs) / m.ADA.Start)
	if moved < -1.0001*impact || moved > -0.9999*impact {
		t.Fatalf("a whale's sale moved log price %+.4f, want -impact %.2f", moved, impact)
	}

	end := 2*stepMs + 10*hour
	p.Price().Advance(end, wallets)
	if d := math.Log(p.ADA(end) / m.ADA.Start); d != moved {
		t.Fatalf("a whale's sale left log price %+.4f ten hours later, %+.4f after its step", d, moved)
	}
}

// The panic reads the log return over its window against the step
// returns' moving sd as of the step before the window, floored: a crash
// is measured against the volatility before it, and a calm spell cannot
// make every wallet hair-trigger (lab/selling.ipynb section 4). Before a
// window's steps have passed there is nothing to read.
func TestFallReadsTheWindowAgainstTheRecentSD(t *testing.T) {
	m := profile.DefaultMarkets()
	at := 40 * stepMs
	m.ADA.Shocks = []profile.Shock{{At: float64(at) / 1000, Log: -0.693}}
	p := New(seed(7), m)
	w, _ := m.Panic.Steps(m.Step)
	dt := m.Step / 3600
	a := m.ADA
	sd0 := math.Sqrt((a.NewsVol*a.NewsVol + a.NoiseVol*a.NoiseVol + a.JumpRate*(a.JumpSD*a.JumpSD+a.JumpMean*a.JumpMean)) * dt)
	lambda := -math.Expm1(-m.Step / m.Panic.Span)
	vars := []float64{sd0 * sd0}
	logs := []float64{math.Log(a.Start)}
	for k := 1; k <= 60; k++ {
		at := sched.Time(k) * stepMs
		p.Price().Advance(at, wallets)
		l := math.Log(p.ADA(at))
		r := l - logs[k-1]
		logs = append(logs, l)
		vars = append(vars, vars[k-1]+lambda*(r*r-vars[k-1]))
	}
	if _, ok := New(seed(7), m).Price().Fall(sched.Time(w-1) * stepMs); ok {
		t.Fatalf("a fall read before %d steps", w)
	}
	f, ok := p.Price().Fall(60 * stepMs)
	want := Fall{Step: 60, Short: logs[60] - logs[60-w], Sigma: max(math.Sqrt(vars[60-w]), m.Panic.Floor*sd0), Window: w}
	if !ok || !near(f.Short, want.Short) || !near(f.Sigma, want.Sigma) || f.Step != 60 || f.Window != w {
		t.Fatalf("fall at step 60 %+v, want %+v", f, want)
	}

	calm := p.Price().Save()
	for i := range calm.Vars {
		calm.Vars[i] = 0
	}
	if err := p.Price().Load(calm); err != nil {
		t.Fatal(err)
	}
	if f, _ := p.Price().Fall(60 * stepMs); !near(f.Sigma, m.Panic.Floor*sd0) {
		t.Fatalf("a calm spell reads sd %v, want the floor %v", f.Sigma, m.Panic.Floor*sd0)
	}

	q := New(seed(7), m)
	q.Price().Advance(at, wallets)
	crash, ok := q.Price().Fall(at)
	if !ok || !(crash.Short < -0.6) || !crash.Past(8) || crash.Past(-crash.Short/(crash.Sigma*math.Sqrt(float64(w)))+0.01) {
		t.Fatalf("the crash's fall %+v does not read past 8 sd", crash)
	}
	q.Price().Advance(at+sched.Time(w)*stepMs, wallets)
	if after, _ := q.Price().Fall(at + sched.Time(w)*stepMs); after.Past(2) {
		t.Fatalf("the window has passed the crash and still reads %+v", after)
	}
}
