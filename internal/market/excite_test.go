package market

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/chrisguiney/cardano-continuum/internal/profile"
	"github.com/chrisguiney/cardano-continuum/internal/sched"
	"pgregory.net/rapid"
)

// excited is m with the excitation's matrix n, the attention weights past
// and same, and keep_rate keep; the spans are the defaults.
func excited(m profile.Markets, n [2][2]float64, past, same float64, keep bool) profile.Markets {
	e := m.ADA.Excite
	e.N = [][]float64{{n[0][0], n[0][1]}, {n[1][0], n[1][1]}}
	e.AttentionPast, e.AttentionSame, e.KeepRate = ptr(past), ptr(same), &keep
	m.ADA.Excite = e
	return m
}

// still is m without the supply stream, so a price no wallet trades on
// moves by the walk and the pull alone.
func still(m profile.Markets) profile.Markets {
	m.ADA.Supply.S0 = new(float64)
	return m
}

// unexcited is m with no excitation at all.
func unexcited(m profile.Markets) profile.Markets { return excited(m, [2][2]float64{}, 0, 0, true) }

// trades draws a Poisson count of mean lambda by inversion, capped at
// lambda 500 so exp(-lambda) does not underflow.
func trades(r *rand.Rand, lambda float64) int {
	lambda = min(lambda, 500)
	p := math.Exp(-lambda)
	f, u, k := p, r.Float64(), 0
	for u > f && p > 0 {
		k++
		p *= lambda / float64(k)
		f += p
	}
	return k
}

// population is the agenda trades of one step at t, whose boosts are
// sell and buy: it tells p each decision's unexcited chances (Expect),
// counts each trade (Count) and returns the sales and buys.
type population func(p *Price, t sched.Time, sell, buy float64, r *rand.Rand) [2]int

// poissonTrades is a population whose step's sales and buys are Poisson
// of mean mu times the boost, a background it reports exactly: the
// discrete Hawkes process the excitation is.
func poissonTrades(mu [2]float64) population {
	return func(p *Price, t sched.Time, sell, buy float64, r *rand.Rand) [2]int {
		p.Expect(t, mu[0], mu[1])
		return countAll(p, t, [2]int{trades(r, mu[0]*sell), trades(r, mu[1]*buy)})
	}
}

// wakeTrades is a population as the engine's wallets are: a Poisson
// number of wakes of mean wakes a step, each drawing one of a sale, a buy
// and idling with chances sale and purchase at unexcited scores and the
// boosted scores' shares once excited, as agenda.Choose draws.
func wakeTrades(wakes, sale, purchase float64) population {
	return func(p *Price, t sched.Time, sell, buy float64, r *rand.Rand) [2]int {
		var c [2]int
		for range trades(r, wakes) {
			p.Expect(t, sale, purchase)
			s, b := sale*sell, purchase*buy
			u := r.Float64() * (s + b + 1 - sale - purchase)
			switch {
			case u < s:
				c[0]++
			case u < s+b:
				c[1]++
			}
		}
		return countAll(p, t, c)
	}
}

// countAll counts c's sales and buys at t, and returns c.
func countAll(p *Price, t sched.Time, c [2]int) [2]int {
	for side, n := range c {
		for range n {
			p.Count(t, side == 1)
		}
	}
	return c
}

// drive runs p for steps steps from its step on, each step's agenda
// trades pop's at the step's boost, and returns the counts and the boosts
// per step. The trades want no ADA, so the price is the walk's alone.
func drive(p *Price, pop population, steps int, r *rand.Rand) (counts, boosts [][2]float64) {
	for range steps {
		at := sched.Time(p.s.Step) * p.c.stepMs
		p.Advance(at, wallets)
		sell, buy := p.Boost(at)
		c := pop(p, at, sell, buy, r)
		counts = append(counts, [2]float64{float64(c[0]), float64(c[1])})
		boosts = append(boosts, [2]float64{sell, buy})
		p.Advance(at+p.c.stepMs, wallets)
	}
	return counts, boosts
}

// meanSE is xs' mean and its standard error from batches batches, which
// count a correlated series' error right when a batch outlasts its
// memory.
func meanSE(xs []float64, batches int) (mean, se float64) {
	size := len(xs) / batches
	var ms []float64
	for b := range batches {
		var s float64
		for _, x := range xs[b*size : (b+1)*size] {
			s += x
		}
		ms = append(ms, s/float64(size))
		mean += s / float64(size)
	}
	mean /= float64(batches)
	var v float64
	for _, m := range ms {
		v += (m - mean) * (m - mean)
	}
	return mean, math.Sqrt(v / float64(batches-1) / float64(batches))
}

// column is column j of xs.
func column(xs [][2]float64, j int) []float64 {
	out := make([]float64, len(xs))
	for i, x := range xs {
		out[i] = x[j]
	}
	return out
}

// Without an active excitation the boost is exactly 1 for both sides at
// every step, counted trades or not, and the state carries no excitation
// section, so a run without one is today's bit for bit.
func TestBoostIsOneWithoutExcitation(t *testing.T) {
	p := New(seed(2), unexcited(profile.DefaultMarkets())).Price()
	_, boosts := drive(p, poissonTrades([2]float64{3, 3}), 400, rand.New(rand.NewPCG(1, 2)))
	for k, b := range boosts {
		if b != [2]float64{1, 1} {
			t.Fatalf("step %d: boost %v, want exactly 1", k, b)
		}
	}
	if p.Save().Excite != nil {
		t.Fatal("an unexcited price saved an excitation section")
	}
}

// With keep_rate each side's background is scaled to 1 - its row of n,
// so trade excitation leaves the long-run rate of each side at its
// background mu; without it the rate is mu times (I - n)^-1 1
// (lab/derive/hawkes.py relative). Drawn over non-negative matrices of branching ratio up to
// 0.85 and backgrounds of half a trade to six a step, the mean count over
// 6,000 steps after 600 is within six standard errors of the rate, the
// error from 20 batch means. The estimated error has 19 degrees of
// freedom, so four of them would fail about one draw in 1,300, a run of
// 100 draws of two sides in seven; six fail about one in 100,000.
func keepRateSetsTheMeanRate(t *rapid.T) {
	var n [2][2]float64
	for i := range 2 {
		for j := range 2 {
			n[i][j] = rapid.Float64Range(0, 0.6).Draw(t, "n")
		}
	}
	if profile.Radius(n) > 0.85 {
		t.Skip("branching ratio past 0.85")
	}
	mu := [2]float64{rapid.Float64Range(0.5, 6).Draw(t, "mu_sell"), rapid.Float64Range(0.5, 6).Draw(t, "mu_buy")}
	keep := rapid.Bool().Draw(t, "keep_rate")
	p := New(seed(3), excited(profile.DefaultMarkets(), n, 0, 0, keep)).Price()
	r := rand.New(rand.NewPCG(rapid.Uint64().Draw(t, "draws"), 7))
	drive(p, poissonTrades(mu), 600, r)
	counts, _ := drive(p, poissonTrades(mu), 6000, r)
	want := mu
	if !keep {
		// mu times (I - n)^-1 1: n is in units of each side's own rate.
		det := (1-n[0][0])*(1-n[1][1]) - n[0][1]*n[1][0]
		want = [2]float64{mu[0] * (1 - n[1][1] + n[0][1]) / det, mu[1] * (1 - n[0][0] + n[1][0]) / det}
	} else if n[0][0]+n[0][1] >= 0.95 || n[1][0]+n[1][1] >= 0.95 {
		t.Skip("keep_rate needs each row of n under 1")
	}
	for side := range 2 {
		got, se := meanSE(column(counts, side), 20)
		if math.Abs(got-want[side]) > 6*se {
			t.Fatalf("n %v, mu %v, keep_rate %v: side %d mean %v, want %v (se %v)", n, mu, keep, side, got, want[side], se)
		}
	}
}

func TestKeepRateSetsTheMeanRate(t *testing.T) { rapid.Check(t, keepRateSetsTheMeanRate) }

// Trade excitation clusters the counts: their lag-1 autocorrelation rises
// well above the unexcited process's zero, while keep_rate holds the
// rate, and the boost is never negative.
func TestExcitationClustersTheCounts(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	sym := [2][2]float64{{0.6, 0.2}, {0.2, 0.6}}
	for _, c := range []struct {
		n       [2][2]float64
		clumped bool
	}{{[2][2]float64{}, false}, {sym, true}} {
		m := excited(profile.DefaultMarkets(), c.n, 0, 0, true)
		p := New(seed(4), m).Price()
		drive(p, poissonTrades([2]float64{3, 3}), 600, r)
		counts, boosts := drive(p, poissonTrades([2]float64{3, 3}), 6000, r)
		total := make([]float64, len(counts))
		for i, x := range counts {
			total[i] = x[0] + x[1]
		}
		a := acf(total, 1)
		if (a > 0.15) != c.clumped || !c.clumped && math.Abs(a) > 0.05 {
			t.Errorf("n %v: lag-1 acf of the counts %v", c.n, a)
		}
		mean, _ := meanSE(total, 20)
		if math.Abs(mean-6) > 0.6 {
			t.Errorf("n %v: mean count %v, want 6", c.n, mean)
		}
		for _, b := range boosts {
			if b[0] < 0 || b[1] < 0 {
				t.Fatalf("n %v: negative boost %v", c.n, b)
			}
		}
	}
}

// The excitation starts settled: before any step has been counted the
// boost is 1, and once one has, the heat is what that background would
// keep up in the long run, so with keep_rate the next step's boost is 1
// again, not the 1 - n a cold start would give; without it, the
// stationary (I - n)^-1 1.
func TestExcitationStartsSettled(t *testing.T) {
	n := [2][2]float64{{0.6, 0.2}, {0.2, 0.6}}
	for _, keep := range []bool{true, false} {
		p := New(seed(5), excited(profile.DefaultMarkets(), n, 0, 0, keep)).Price()
		p.Advance(0, wallets)
		if s, b := p.Boost(0); s != 1 || b != 1 {
			t.Fatalf("keep_rate %v: first boost %v %v, want 1", keep, s, b)
		}
		p.Expect(0, 3, 1)
		for range 3 {
			p.Count(0, false)
		}
		p.Count(0, true)
		p.Advance(stepMs, wallets)
		s, b := p.Boost(stepMs)
		want := [2]float64{1, 1}
		if !keep {
			// (I - n)^-1 1, whatever the background.
			want = [2]float64{1 / (1 - 0.8), 1 / (1 - 0.8)}
		}
		if math.Abs(s-want[0]) > 1e-12 || math.Abs(b-want[1]) > 1e-12 {
			t.Fatalf("keep_rate %v: boost after one step %v %v, want %v", keep, s, b, want)
		}
	}
}

// With keep_rate each side's background is the share of its own rate
// its row of n leaves, 1 - (n[i][0] + n[i][1]), whatever the two sides'
// rates: a side-j trade excites side i in units of side j's rate, n D
// n D^-1 with D the rates, which has n's spectral radius. Read in trades,
// as (I - n) mu, the sales' background at m1's two buys a sale would be
// negative. Once the heat of earlier trades has decayed, the boost is
// that background alone.
func TestBackgroundIsEachSidesShare(t *testing.T) {
	n := [2][2]float64{{0.6, 0.2}, {0.2, 0.6}}
	p := New(seed(11), excited(profile.DefaultMarkets(), n, 0, 0, true)).Price()
	at := sched.Time(0)
	for k := range 400 {
		at = sched.Time(k) * stepMs
		p.Advance(at, wallets)
		p.Expect(at, 2, 6)
	}
	p.Advance(at+stepMs, wallets)
	s, b := p.Boost(at + stepMs)
	if math.Abs(s-0.2) > 1e-9 || math.Abs(b-0.2) > 1e-9 {
		t.Fatalf("boost with no trades %v %v, want 0.2 and 0.2", s, b)
	}
}

// At m1's two buys a sale, keep_rate holds each side's rate exactly.
func TestKeepRateHoldsUnequalRates(t *testing.T) {
	n := [2][2]float64{{0.6, 0.2}, {0.2, 0.6}}
	mu := [2]float64{1.5, 6}
	p := New(seed(12), excited(profile.DefaultMarkets(), n, 0, 0, true)).Price()
	r := rand.New(rand.NewPCG(12, 5))
	drive(p, poissonTrades(mu), 600, r)
	counts, _ := drive(p, poissonTrades(mu), 12000, r)
	for side := range 2 {
		if got, se := meanSE(column(counts, side), 20); math.Abs(got-mu[side]) > 4*se {
			t.Errorf("side %d: mean %v a step, want %v (se %v)", side, got, mu[side], se)
		}
	}
}

// corr is the correlation of xs and ys.
func corr(xs, ys []float64) float64 {
	var mx, my float64
	for i := range xs {
		mx, my = mx+xs[i], my+ys[i]
	}
	mx, my = mx/float64(len(xs)), my/float64(len(ys))
	var sxy, sxx, syy float64
	for i := range xs {
		sxy += (xs[i] - mx) * (ys[i] - my)
		sxx += (xs[i] - mx) * (xs[i] - mx)
		syy += (ys[i] - my) * (ys[i] - my)
	}
	return sxy / math.Sqrt(sxx*syy)
}

// Same-step attention reads the move the step itself makes: its boost
// follows the size of that step's return, and a shock draws a crowd in
// the step that carries it, not before: three times the busiest calm
// step's, which the trading clock makes about a quarter of a halving's.
// Attention to earlier moves
// follows the step before's instead, and not this one's. Either way the
// mean boost is about 1: attention moves trading in time, not its level.
func TestAttentionReadsItsStep(t *testing.T) {
	const steps = 3000
	base := still(profile.DefaultMarkets())
	for _, c := range []struct {
		name       string
		past, same float64
	}{{"same", 0, 1.68}, {"past", 1.68, 0}} {
		p := New(seed(7), excited(base, [2][2]float64{}, c.past, c.same, true)).Price()
		var boost, size, before []float64
		prev := 0.0
		for k := range steps {
			at := sched.Time(k) * stepMs
			p.Advance(at, wallets)
			_, b := p.Boost(at)
			from := p.s.Log
			p.Advance(at+stepMs, wallets)
			r := math.Abs(p.s.Log - from)
			if k >= 100 {
				boost, size, before = append(boost, b), append(size, r), append(before, prev)
			}
			prev = r
		}
		same, past := corr(boost, size), corr(boost, before)
		mean, _ := meanSE(boost, 10)
		ok := c.name == "same" && same > 0.9 && math.Abs(past) < 0.3 || c.name == "past" && past > 0.5 && math.Abs(same) < 0.3
		if !ok || math.Abs(mean-1) > 0.15 {
			t.Errorf("%s: corr with its step's |r| %v, with the step before's %v, mean boost %v", c.name, same, past, mean)
		}
	}

	hit := excited(base, [2][2]float64{}, 0, 1.68, true)
	hit.ADA.Shocks = []profile.Shock{{At: 600, Log: -0.693}}
	p := New(seed(7), hit).Price()
	shockStep := 60
	var calm float64
	for k := range shockStep {
		at := sched.Time(k) * stepMs
		p.Advance(at, wallets)
		_, b := p.Boost(at)
		if k < shockStep-1 {
			calm = max(calm, b)
			continue
		}
		if b < 3*calm {
			t.Fatalf("the step that carries the shock boosts %v, the calm before it at most %v", b, calm)
		}
	}
}

// excitedRun is a default price driven steps steps, every excitation
// field moved off its start, for the snapshot tests.
func excitedRun(n uint64, steps int) *Price {
	p := New(seed(n), still(profile.DefaultMarkets())).Price()
	drive(p, wakeTrades(50, 0.04, 0.06), steps, rand.New(rand.NewPCG(n, 9)))
	return p
}

// Saving and loading carries the excitation exactly, mid-step counts
// included: a loaded price boosts as the original at every step after.
func TestSaveLoadContinuesExcitation(t *testing.T) {
	a := excitedRun(8, 300)
	at := sched.Time(a.s.Step) * stepMs
	a.Count(at, true)
	b := New(seed(8), still(profile.DefaultMarkets())).Price()
	if err := b.Load(a.Save()); err != nil {
		t.Fatal(err)
	}
	ra, rb := rand.New(rand.NewPCG(1, 1)), rand.New(rand.NewPCG(1, 1))
	ca, ba := drive(a, wakeTrades(50, 0.04, 0.06), 300, ra)
	cb, bb := drive(b, wakeTrades(50, 0.04, 0.06), 300, rb)
	for k := range ca {
		if ca[k] != cb[k] || ba[k] != bb[k] {
			t.Fatalf("step %d after the load: counts %v boost %v, original %v %v", k, cb[k], bb[k], ca[k], ba[k])
		}
	}
}

// A snapshot whose excitation does not match the profile's, or holds a
// value the process cannot reach, is refused.
func TestLoadRefusesForeignExcitation(t *testing.T) {
	on := excitedRun(9, 50)
	off := New(seed(9), unexcited(profile.DefaultMarkets())).Price()
	if err := off.Load(on.Save()); err == nil {
		t.Fatal("an unexcited price loaded an excitation section")
	}
	bare := off.Save()
	if err := New(seed(9), profile.DefaultMarkets()).Price().Load(bare); err == nil {
		t.Fatal("an excited price loaded a state without its excitation")
	}
	for name, spoil := range map[string]func(e *Excitation){
		"negative heat":   func(e *Excitation) { e.Heat[1] = -0.5 },
		"NaN heat":        func(e *Excitation) { e.Heat[0] = math.NaN() },
		"infinite mean":   func(e *Excitation) { e.Mean[0] = math.Inf(1) },
		"negative mean":   func(e *Excitation) { e.Mean[1] = -1 },
		"weight past one": func(e *Excitation) { e.Weight = 1.5 },
		"negative weight": func(e *Excitation) { e.GainWeight = -0.1 },
		"negative chance": func(e *Excitation) { e.Expected[1] = -0.5 },
		"negative count":  func(e *Excitation) { e.Counts[0] = -1 },
		"NaN attention":   func(e *Excitation) { e.Attention = math.NaN() },
		"below zero":      func(e *Excitation) { e.Attention = -1 },
	} {
		s := on.Save()
		spoil(s.Excite)
		if err := New(seed(9), profile.DefaultMarkets()).Price().Load(s); err == nil {
			t.Errorf("%s: loaded", name)
		}
	}
}

// With keep_rate the attention's gain is divided by its average, so
// attention re-times trading and does not lift the branching ratio: on
// the default excitation, trade and both attentions, a Poisson population
// trades within a fifth of its background. Undivided, g's average of
// about 1.1 on the thinned walk would multiply the ratio of 0.8 by it and
// nearly triple the rate.
func TestAttentionKeepsTheRate(t *testing.T) {
	p := New(seed(10), still(profile.DefaultMarkets())).Price()
	r := rand.New(rand.NewPCG(10, 3))
	mu := [2]float64{3, 3}
	drive(p, poissonTrades(mu), 600, r)
	counts, _ := drive(p, poissonTrades(mu), 12000, r)
	for side := range 2 {
		if got, _ := meanSE(column(counts, side), 20); got > 1.25*mu[side] || got < mu[side] {
			t.Errorf("side %d: mean %v a step, want within a fifth over its background %v", side, got, mu[side])
		}
	}
}
