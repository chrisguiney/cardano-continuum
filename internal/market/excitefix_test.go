package market

import (
	"encoding/json"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/chrisguiney/cardano-continuum/internal/profile"
)

// exciteFixture is what the default market's excitation does to a
// population that wakes Wakes times a step, Poisson, each wake a sale or
// a buy with the unexcited chances Chance and the boosted scores' shares
// once excited (agenda.Choose), for lab/tests/test_hawkes.py to check
// against the lab's model of the same rule: the walk with the default market's thinning
// and no impact (the trades want no ADA, so the price is the walk's,
// thinned, and the pull), and per configuration and path the moments of
// the counts after Burn steps. Counts holds the first paths' counts per
// step, sales and buys interleaved, for the branching estimate.
type exciteFixture struct {
	ADA     fixtureADA     `json:"ada"`
	Min     float64        `json:"depth_min"`
	Window  float64        `json:"depth_window"`
	Calm    float64        `json:"sigma_bar"`
	Step    float64        `json:"step"`
	Hours   float64        `json:"hours"`
	Burn    int            `json:"burn"`
	Wakes   float64        `json:"wakes"`
	Chance  [2]float64     `json:"chance"`
	Lags    []int          `json:"lags"`
	Configs []exciteConfig `json:"configs"`
}

// exciteConfig is one excitation and its paths.
type exciteConfig struct {
	Name          string          `json:"name"`
	N             [][]float64     `json:"n"`
	Span          float64         `json:"span"`
	Background    float64         `json:"background"`
	GainAverage   float64         `json:"gain_average"`
	AttentionPast float64         `json:"attention_past"`
	AttentionSame float64         `json:"attention_same"`
	AttentionSpan float64         `json:"attention_span"`
	KeepRate      bool            `json:"keep_rate"`
	Paths         []excitePathSum `json:"paths"`
	Counts        []string        `json:"counts"`
}

// excitePathSum is one seed's counts from Burn on: the mean sales and
// buys a step, and the autocorrelation at Lags of the signed flow (buys
// less sales) and of the volume (buys plus sales).
type excitePathSum struct {
	Sell   float64   `json:"sell"`
	Buy    float64   `json:"buy"`
	Flow   []float64 `json:"flow_acf"`
	Volume []float64 `json:"volume_acf"`
}

const (
	excitePaths  = 200
	exciteCounts = 40
)

// summariseCounts is counts' moments from burn on at lags.
func summariseCounts(counts [][2]float64, burn int, lags []int) excitePathSum {
	r6 := func(v float64) float64 { return math.Round(v*1e6) / 1e6 }
	var s excitePathSum
	flow, vol := make([]float64, 0, len(counts)), make([]float64, 0, len(counts))
	for _, c := range counts[burn:] {
		s.Sell, s.Buy = s.Sell+c[0], s.Buy+c[1]
		flow, vol = append(flow, c[1]-c[0]), append(vol, c[1]+c[0])
	}
	s.Sell, s.Buy = r6(s.Sell/float64(len(flow))), r6(s.Buy/float64(len(flow)))
	for _, l := range lags {
		s.Flow, s.Volume = append(s.Flow, r6(acf(flow, l))), append(s.Volume, r6(acf(vol, l)))
	}
	return s
}

// The committed fixture is what the code does: regenerate it deliberately
// with go test ./internal/market -run TestLabExciteFixture -update, then
// run the lab's test_hawkes.py against it.
func TestLabExciteFixture(t *testing.T) {
	m := profile.DefaultMarkets()
	m.ADA.Impact = new(float64)
	a := m.ADA
	_, kappa := a.Feedback()
	e := a.Excite
	f := exciteFixture{
		ADA: fixtureADA{NewsVol: a.NewsVol, NoiseVol: a.NoiseVol, Kappa: kappa, Trend: a.Trend, Drift: a.Drift,
			RegimeRate: a.RegimeRate, JumpRate: a.JumpRate, JumpMean: a.JumpMean, JumpSD: a.JumpSD, Activity: *a.Activity},
		Min: a.Depth.Share(), Window: a.Depth.Window, Calm: walkSD(a, m.Step/3600), Step: m.Step, Hours: 4,
		Burn: stepsPer(1), Wakes: 200, Chance: [2]float64{0.01, 0.025}, Lags: []int{1, 2, 3, 5, 10, 20, 30, 40, 50, 60},
	}
	for _, c := range []struct {
		name       string
		past, same float64
	}{{"trade", 0, 0}, {"both", *e.AttentionPast, *e.AttentionSame}} {
		x := excited(m, e.Matrix(), c.past, c.same, *e.KeepRate)
		xe := x.ADA.Excite
		cfg := exciteConfig{Name: c.name, N: xe.N, Span: xe.Span, Background: xe.Background, GainAverage: xe.GainAverage, AttentionPast: c.past,
			AttentionSame: c.same, AttentionSpan: xe.AttentionSpan, KeepRate: *xe.KeepRate}
		for s := range uint64(excitePaths) {
			p := New(seed(s), x).Price()
			counts, _ := drive(p, wakeTrades(f.Wakes, f.Chance[0], f.Chance[1]), stepsPer(f.Hours), rand.New(rand.NewPCG(s, 11)))
			cfg.Paths = append(cfg.Paths, summariseCounts(counts, f.Burn, f.Lags))
			if s < exciteCounts {
				var b strings.Builder
				for i, n := range counts[f.Burn:] {
					if i > 0 {
						b.WriteByte(' ')
					}
					b.WriteString(strconv.Itoa(int(n[0])) + " " + strconv.Itoa(int(n[1])))
				}
				cfg.Counts = append(cfg.Counts, b.String())
			}
		}
		f.Configs = append(f.Configs, cfg)
	}
	got, err := json.MarshalIndent(f, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	file := filepath.Join("..", "..", "lab", "tests", "fixtures", "price", "excite.json")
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
		t.Fatalf("%s is not what the code does; regenerate it with -update", file)
	}
}
