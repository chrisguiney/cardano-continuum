package market

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/chrisguiney/cardano-continuum/internal/profile"
)

// depthFixture is what the closed market with a book that thins walks, for
// lab/tests/test_depth.py to check market.depth's closed rule against:
// closedFixture's market and population with the default market's
// thinning (profile.Depth) and the walk's step sd the share measures
// against, and per path its moments after the first run hour.
type depthFixture struct {
	closedFixture
	Min    float64     `json:"depth_min"`
	Window float64     `json:"depth_window"`
	Calm   float64     `json:"sigma_bar"`
	Burn   int         `json:"burn"`
	Thin   []depthPath `json:"thin"`
}

// depthPath is one seed's step returns from Burn on: their sd, the
// autocorrelation of their size at lags 1 and 5, their kurtosis and tail
// ratio, and the book's mean share.
type depthPath struct {
	SD    float64 `json:"sd"`
	Acf1  float64 `json:"acf_abs1"`
	Acf5  float64 `json:"acf_abs5"`
	Kurt  float64 `json:"kurtosis"`
	Tail  float64 `json:"tail"`
	Share float64 `json:"share"`
}

// kurtosis is the fourth standardised moment of xs, 3 for a Gaussian.
func kurtosis(xs []float64) float64 {
	var mean float64
	for _, x := range xs {
		mean += x
	}
	mean /= float64(len(xs))
	var m2, m4 float64
	for _, x := range xs {
		d := (x - mean) * (x - mean)
		m2, m4 = m2+d, m4+d*d
	}
	n := float64(len(xs))
	return (m4 / n) / ((m2 / n) * (m2 / n))
}

// moments summarises a run's step returns from step burn on.
func moments(r closedRun, burn int) depthPath {
	r6 := func(v float64) float64 { return math.Round(v*1e6) / 1e6 }
	rs, abs := diffs(r.p)[burn:], make([]float64, 0, len(r.p))
	var share float64
	for i, x := range rs {
		abs = append(abs, math.Abs(x))
		share += r.share[burn+i+1]
	}
	return depthPath{SD: r6(sd(rs)), Acf1: r6(acf(abs, 1)), Acf5: r6(acf(abs, 5)), Kurt: r6(kurtosis(rs)), Tail: r6(tailRatio(rs)), Share: r6(share / float64(len(rs)))}
}

// The committed fixture is what the code walks: regenerate it deliberately
// with go test ./internal/market -run TestLabDepthFixture -update, then
// run the lab's test_depth.py against it.
func TestLabDepthFixture(t *testing.T) {
	m := profile.DefaultMarkets()
	a := m.ADA
	impact, kappa := a.Feedback()
	s0, eta, _ := a.Supply.Terms()
	f := depthFixture{closedFixture: closedFixture{
		ADA: fixtureADA{NewsVol: a.NewsVol, NoiseVol: a.NoiseVol, Kappa: kappa, Trend: a.Trend, Drift: a.Drift,
			RegimeRate: a.RegimeRate, JumpRate: a.JumpRate, JumpMean: a.JumpMean, JumpSD: a.JumpSD, Activity: *a.Activity},
		Supply: closedSupply{S0: s0, Eta: eta}, Impact: impact, Smooth: *a.Smooth, Depth: a.WalletDepth, Wallets: closedWallets,
		Fiat: s0, Step: m.Step, Hours: 4, ShockAt: 3600, Shock: -0.693,
	}, Min: a.Depth.Share(), Window: a.Depth.Window, Calm: walkSD(a, m.Step/3600), Burn: stepsPer(1)}
	hit := m
	hit.ADA.Shocks = []profile.Shock{{At: f.ShockAt, Log: f.Shock}}
	steps, k0 := stepsPer(f.Hours), stepsPer(f.ShockAt/3600)
	for s := range uint64(200) {
		plain := runClosed(m, seed(s), f.Fiat, steps)
		f.Paths = append(f.Paths, summariseClosed(plain, runClosed(hit, seed(s), f.Fiat, steps), k0, m.Step))
		f.Thin = append(f.Thin, moments(plain, f.Burn))
	}
	got, err := json.MarshalIndent(f, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	file := filepath.Join("..", "..", "lab", "tests", "fixtures", "price", "depth.json")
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
