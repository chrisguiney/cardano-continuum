package market

import (
	"encoding/json"
	"flag"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/chrisguiney/cardano-continuum/internal/profile"
	"github.com/chrisguiney/cardano-continuum/internal/rng"
	"github.com/chrisguiney/cardano-continuum/internal/sched"
)

var update = flag.Bool("update", false, "rewrite the lab fixtures under lab/tests/fixtures/price")

// walked is an agent-free run of the price: ln P and ln F after each step.
type walked struct{ p, f []float64 }

// walk advances a market with no trades for steps steps.
func walk(m profile.Markets, s rng.Seed, steps int) walked {
	px := New(s, m).Price()
	w := walked{p: make([]float64, steps+1), f: make([]float64, steps+1)}
	for k := range steps + 1 {
		px.Advance(sched.Time(k)*px.c.stepMs, 0)
		w.p[k], w.f[k] = px.s.Log, px.c.point(k).fund
	}
	return w
}

// sd is the standard deviation of xs.
func sd(xs []float64) float64 {
	var sum, sq float64
	for _, x := range xs {
		sum, sq = sum+x, sq+x*x
	}
	n := float64(len(xs))
	return math.Sqrt(sq/n - (sum/n)*(sum/n))
}

// diffs is xs's successive differences.
func diffs(xs []float64) []float64 {
	out := make([]float64, len(xs)-1)
	for i := range out {
		out[i] = xs[i+1] - xs[i]
	}
	return out
}

// stepsPer is the default market's steps in h hours.
func stepsPer(h float64) int { return int(math.Round(h * 3600 / profile.DefaultMarkets().Step)) }

// jumpVar is the variance per hour the jumps add.
func jumpVar(a profile.ADAPath) float64 {
	return a.JumpRate * (a.JumpSD*a.JumpSD + a.JumpMean*a.JumpMean)
}

// The gap x = ln P - ln F is an Ornstein-Uhlenbeck process with only the
// noise in it, so it settles at NoiseVol / sqrt(2 kappa) (lab/market/split.py
// gap_sd), whatever the news does. Samples ten hours apart on each path are
// nearly independent (exp(-3) correlated), so the thousand of them pin the
// spread to about 2%.
func TestGapSettlesAtNoiseOverRootTwoKappa(t *testing.T) {
	m := whole(profile.DefaultMarkets())
	_, kappa := m.ADA.Feedback()
	var xs []float64
	for s := range uint64(100) {
		w := walk(m, seed(s), stepsPer(100))
		for h := 10.0; h <= 100; h += 10 {
			k := stepsPer(h)
			xs = append(xs, w.p[k]-w.f[k])
		}
	}
	want := m.ADA.NoiseVol / math.Sqrt(2*kappa)
	if got := sd(xs); math.Abs(got/want-1) > 0.07 {
		t.Fatalf("gap sd %.4f over %d samples, want NoiseVol/sqrt(2 kappa) = %.4f within 7%%", got, len(xs), want)
	}
}

// News moves the fundamental: it drifts at Trend per hour, and the price,
// which takes every piece of news at once, drifts with it.
func TestFundamentalDriftsAtTrend(t *testing.T) {
	m := profile.DefaultMarkets()
	m.ADA.Trend = 0.5
	const n, hours = 200, 4.0
	var df, dp float64
	for s := range uint64(n) {
		w := walk(m, seed(s), stepsPer(hours))
		df += w.f[len(w.f)-1] - w.f[0]
		dp += w.p[len(w.p)-1] - w.p[0]
	}
	// A path's fundamental moves by sd sqrt((NewsVol² + jumps) hours),
	// about 1.4 here, so the mean of n has a standard error of 0.1.
	se := math.Sqrt((m.ADA.NewsVol*m.ADA.NewsVol + jumpVar(m.ADA)) * hours / n)
	want := m.ADA.Trend * hours
	if got := df / n; math.Abs(got-want) > 4*se {
		t.Fatalf("fundamental moved %.3f on average over %vh, want trend*hours %.3f within %.3f", got, hours, want, 4*se)
	}
	if got := dp / n; math.Abs(got-want) > 4*se {
		t.Fatalf("price moved %.3f on average over %vh, want the fundamental's %.3f within %.3f", got, hours, want, 4*se)
	}
}

// A step's return carries the news, the noise and the jumps, whose
// variances add: by default that is real ADA's daily volatility (one step
// stands for a day), the snapshot's yearly vol over sqrt(365). The news
// alone is the fundamental's step.
func TestStepVolIsRealADAs(t *testing.T) {
	m := profile.DefaultMarkets()
	w := walk(m, seed(7), 100_000)
	dt := m.Step / 3600
	a := m.ADA
	news := math.Sqrt((a.NewsVol*a.NewsVol + jumpVar(a)) * dt)
	if got := sd(diffs(w.f)); math.Abs(got/news-1) > 0.015 {
		t.Fatalf("fundamental step sd %.5f, want sqrt((NewsVol² + jumps) dt) = %.5f", got, news)
	}
	real := profile.LoadSnapshot().ADA.Vol / math.Sqrt(365)
	if got := sd(diffs(w.p)); math.Abs(got/real-1) > 0.015 {
		t.Fatalf("price step sd %.5f, want real ADA's daily sd %.5f within 1.5%%", got, real)
	}
}

// A crash moves the price, not the fundamental, so the pull heals it at
// kappa: against its unshocked twin, which shares every draw, a halving
// closes half its gap in ln 2 / kappa hours, to the step, and the
// fundamental never differs.
func TestCrashHealsAtKappa(t *testing.T) {
	m := whole(profile.DefaultMarkets())
	plain := walk(m, seed(4), stepsPer(8))
	m.ADA.Shocks = []profile.Shock{{At: 3600, Log: -0.693}}
	hit := walk(m, seed(4), stepsPer(8))
	_, kappa := m.ADA.Feedback()

	at := stepsPer(1)
	for k := range plain.f {
		if hit.f[k] != plain.f[k] {
			t.Fatalf("step %d: the crash moved the fundamental from %v to %v", k, plain.f[k], hit.f[k])
		}
	}
	if d := hit.p[at] - plain.p[at]; math.Abs(d+0.693) > 1e-9 {
		t.Fatalf("crash step gap %v, want -0.693", d)
	}
	half := -1
	for k := at; k < len(hit.p); k++ {
		if hit.p[k]-plain.p[k] >= -0.693/2 {
			half = k - at
			break
		}
	}
	dt := m.Step / 3600
	if want := math.Ln2 / kappa; half < 0 || math.Abs(float64(half)*dt-want) > dt {
		t.Fatalf("half-life %d steps (%.3fh), want ln2/kappa = %.3fh", half, float64(half)*dt, want)
	}
}

// fixture is the agent-free price lab/tests/test_split.py checks
// lab/market/split.py against: the default market and, per seed, the
// moments it compares.
type fixture struct {
	ADA   fixtureADA    `json:"ada"`
	Step  float64       `json:"step"`
	Hours float64       `json:"hours"`
	Paths []fixturePath `json:"paths"`
}

// fixtureADA is the walk's parameters under the names profile.ADAPath
// gives them in a profile.
type fixtureADA struct {
	NewsVol    float64 `json:"news_vol"`
	NoiseVol   float64 `json:"noise_vol"`
	Kappa      float64 `json:"kappa"`
	Trend      float64 `json:"trend"`
	Drift      float64 `json:"drift"`
	RegimeRate float64 `json:"regime_rate"`
	JumpRate   float64 `json:"jump_rate"`
	JumpMean   float64 `json:"jump_mean"`
	JumpSD     float64 `json:"jump_sd"`
	Activity   float64 `json:"activity"`
}

// fixturePath is one seed's summary: the step sd of ln P and ln F, the
// tail ratio and kurtosis of ln P's steps, the gap at one and four hours,
// ln F and ln P at four hours, all from the start, and whether ln P stayed
// within ln 4 of its start for one and for four hours.
type fixturePath struct {
	StepSD float64 `json:"step_sd"`
	NewsSD float64 `json:"news_sd"`
	Tail   float64 `json:"tail"`
	Kurt   float64 `json:"kurtosis"`
	X1     float64 `json:"x1"`
	X4     float64 `json:"x4"`
	F4     float64 `json:"f4"`
	P4     float64 `json:"p4"`
	In1    bool    `json:"in1"`
	In4    bool    `json:"in4"`
}

func summarise(w walked, hour int) fixturePath {
	r6 := func(v float64) float64 { return math.Round(v*1e6) / 1e6 }
	end := len(w.p) - 1
	widest := func(k int) float64 {
		out := 0.0
		for _, p := range w.p[:k+1] {
			out = max(out, math.Abs(p-w.p[0]))
		}
		return out
	}
	return fixturePath{
		StepSD: r6(sd(diffs(w.p))), NewsSD: r6(sd(diffs(w.f))), Tail: r6(tailRatio(diffs(w.p))), Kurt: r6(kurtosis(diffs(w.p))),
		X1: r6(w.p[hour] - w.f[hour]), X4: r6(w.p[end] - w.f[end]),
		F4: r6(w.f[end] - w.f[0]), P4: r6(w.p[end] - w.p[0]),
		In1: widest(hour) <= math.Log(4), In4: widest(end) <= math.Log(4),
	}
}

// The committed fixture is what the code walks: regenerate it deliberately
// with go test ./internal/market -run TestLabSplitFixture -update, then run
// the lab's test_split.py against it.
func TestLabSplitFixture(t *testing.T) {
	m := whole(profile.DefaultMarkets())
	a := m.ADA
	_, kappa := a.Feedback()
	f := fixture{Step: m.Step, Hours: 4, ADA: fixtureADA{
		NewsVol: a.NewsVol, NoiseVol: a.NoiseVol, Kappa: kappa, Trend: a.Trend, Drift: a.Drift,
		RegimeRate: a.RegimeRate, JumpRate: a.JumpRate, JumpMean: a.JumpMean, JumpSD: a.JumpSD, Activity: *a.Activity,
	}}
	for s := range uint64(200) {
		f.Paths = append(f.Paths, summarise(walk(m, seed(s), stepsPer(f.Hours)), stepsPer(1)))
	}
	got, err := json.MarshalIndent(f, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	file := filepath.Join("..", "..", "lab", "tests", "fixtures", "price", "split.json")
	if *update {
		if err := os.WriteFile(file, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("read %s (regenerate with -update): %v", file, err)
	}
	if string(got) != string(want) {
		t.Fatalf("%s is not what the code walks; regenerate it with -update", file)
	}
}
