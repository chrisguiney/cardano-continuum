package market

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/chrisguiney/cardano-continuum/internal/profile"
	"github.com/chrisguiney/cardano-continuum/internal/rng"
	"github.com/chrisguiney/cardano-continuum/internal/sched"
)

// closedWallets is the active wallets of the closed-market fixture: the
// committed engine sweep's median (lab/closed.py Market.wallets).
const closedWallets = 172

// closedFixture is what the closed market walks for lab/tests/test_closed.py
// to check market.closed against: the default market, its wanted flow
// averaged over Smooth seconds, a population
// wanting fiat-sized buys of Fiat depths a wallet a step at the start price
// (so the start rests), with no flow noise, over Hours, and a twin of each
// path crashed by Shock at ShockAt.
type closedFixture struct {
	ADA     fixtureADA   `json:"ada"`
	Supply  closedSupply `json:"supply"`
	Impact  float64      `json:"impact"`
	Smooth  float64      `json:"smooth"`
	Depth   float64      `json:"wallet_depth"`
	Wallets int          `json:"wallets"`
	Fiat    float64      `json:"fiat"`
	Step    float64      `json:"step"`
	Hours   float64      `json:"hours"`
	ShockAt float64      `json:"shock_at"`
	Shock   float64      `json:"shock"`
	Paths   []closedPath `json:"paths"`
}

// closedSupply is the supply stream's parameters as the profile names them.
type closedSupply struct {
	S0  float64 `json:"s0"`
	Eta float64 `json:"eta"`
}

// closedPath is one seed's summary: ln F and ln P at the end, from the
// start, whether ln P stayed within ln 4 of its start, the crash's
// half-life in hours (-1 if it never half closed) and the flow's share of
// its healing, as lab/market/closed.py recovery measures them.
type closedPath struct {
	F4       float64 `json:"f4"`
	P4       float64 `json:"p4"`
	In4      bool    `json:"in4"`
	HalfLife float64 `json:"half_life"`
	Flow     float64 `json:"flow_share"`
}

// closedRun is one path of the fixture's market: ln P after each step and
// the impact, pull and book's share of each step's move, index k the move
// to step k.
type closedRun struct{ p, f, impact, pull, share []float64 }

func runClosed(m profile.Markets, s rng.Seed, fiat float64, steps int) closedRun {
	px := New(s, m).Price()
	book := m.ADA.WalletDepth * closedWallets
	r := closedRun{p: make([]float64, steps+1), f: make([]float64, steps+1), impact: make([]float64, steps+1), pull: make([]float64, steps+1), share: make([]float64, steps+1)}
	start := math.Log(m.ADA.Start)
	r.p[0], r.f[0] = 0, 0
	for k := range steps {
		at := sched.Time(k) * px.c.stepMs
		px.Advance(at, closedWallets)
		px.Want(at, Buy, fiat*book*math.Exp(start-px.s.Log))
		mv := px.Advance(at+px.c.stepMs, closedWallets)
		r.p[k+1], r.f[k+1] = px.s.Log-start, px.c.point(k+1).fund-start
		r.impact[k+1], r.pull[k+1], r.share[k+1] = mv[0].Impact, mv[0].Pull, mv[0].Share
	}
	return r
}

func summariseClosed(plain, hit closedRun, k0 int, step float64) closedPath {
	r6 := func(v float64) float64 { return math.Round(v*1e6) / 1e6 }
	end := len(plain.p) - 1
	widest := 0.0
	for _, p := range plain.p {
		widest = max(widest, math.Abs(p))
	}
	out := closedPath{F4: r6(plain.f[end]), P4: r6(plain.p[end]), In4: widest <= math.Log(4), HalfLife: -1}
	g0 := hit.p[k0] - plain.p[k0]
	for k := k0 + 1; k <= end; k++ {
		if math.Abs(hit.p[k]-plain.p[k]) <= math.Abs(g0)/2 {
			out.HalfLife = r6(float64(k-k0) * step / 3600)
			break
		}
	}
	var imp, pull float64
	for k := k0 + 1; k <= end; k++ {
		imp += hit.impact[k] - plain.impact[k]
		pull += hit.pull[k] - plain.pull[k]
	}
	out.Flow = r6(imp / (imp + pull))
	return out
}

// The committed fixture is what the code walks: regenerate it deliberately
// with go test ./internal/market -run TestLabClosedFixture -update, then
// run the lab's test_closed.py against it.
func TestLabClosedFixture(t *testing.T) {
	m := whole(profile.DefaultMarkets())
	a := m.ADA
	impact, kappa := a.Feedback()
	s0, eta, _ := a.Supply.Terms()
	f := closedFixture{
		ADA: fixtureADA{NewsVol: a.NewsVol, NoiseVol: a.NoiseVol, Kappa: kappa, Trend: a.Trend, Drift: a.Drift,
			RegimeRate: a.RegimeRate, JumpRate: a.JumpRate, JumpMean: a.JumpMean, JumpSD: a.JumpSD, Activity: *a.Activity},
		Supply: closedSupply{S0: s0, Eta: eta}, Impact: impact, Smooth: *a.Smooth, Depth: a.WalletDepth, Wallets: closedWallets,
		Fiat: s0, Step: m.Step, Hours: 4, ShockAt: 3600, Shock: -0.693,
	}
	hit := m
	hit.ADA.Shocks = []profile.Shock{{At: f.ShockAt, Log: f.Shock}}
	steps, k0 := stepsPer(f.Hours), stepsPer(f.ShockAt/3600)
	for s := range uint64(200) {
		plain := runClosed(m, seed(s), f.Fiat, steps)
		f.Paths = append(f.Paths, summariseClosed(plain, runClosed(hit, seed(s), f.Fiat, steps), k0, m.Step))
	}
	got, err := json.MarshalIndent(f, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	file := filepath.Join("..", "..", "lab", "tests", "fixtures", "price", "closed.json")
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
