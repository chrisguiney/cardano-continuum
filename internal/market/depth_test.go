package market

import (
	"encoding/binary"
	"hash/fnv"
	"math"
	"slices"
	"testing"

	"pgregory.net/rapid"

	"github.com/chrisguiney/cardano-continuum/internal/profile"
	"github.com/chrisguiney/cardano-continuum/internal/sched"
)

// The tests here mirror lab/tests/test_depth.py for the book that thins
// in turmoil (profile.Depth, variant iv: the whole step trades through
// it).

// thinned is the default market with the book's least share dmin and the
// variance window window seconds.
func thinned(dmin, window float64) profile.Markets {
	m := profile.DefaultMarkets()
	m.ADA.Depth = profile.Depth{Min: ptr(dmin), Window: window}
	return m
}

// stepped is an agent-free run: each step's move.
type stepped struct{ r, walk, shock []float64 }

// stepAlone advances a market with no flow for steps steps and returns
// each step's log return, the exogenous walk's move and the shock in it.
func stepAlone(m profile.Markets, n uint64, steps int) stepped {
	px := New(seed(n), m).Price()
	var out stepped
	for k := range steps {
		prev := px.s.Log
		px.Advance(sched.Time(k+1)*px.c.stepMs, 0)
		out.r = append(out.r, px.s.Log-prev)
		out.walk = append(out.walk, px.c.point(k+1).ada-px.c.point(k).ada)
		out.shock = append(out.shock, px.c.shocks[k+1])
	}
	return out
}

// The book's share is clamp(calm / sigma, dmin, 1): never under dmin, never
// over 1, 1 when the recent sd is at or under the walk's own or zero
// (test_share_never_below_dmin).
func TestShareIsClamped(t *testing.T) {
	px := New(seed(1), thinned(0.3, 10)).Price()
	calm := px.t.calm
	for _, c := range []struct{ sigma, want float64 }{
		{0, 1}, {0.5 * calm, 1}, {calm, 1}, {2 * calm, 0.5}, {3 * calm, 1.0 / 3}, {1e9 * calm, 0.3},
	} {
		px.s.Swing = c.sigma * c.sigma
		if got := px.share(); !near(got, c.want) {
			t.Fatalf("recent sd %g calm sds: share %v, want %v", c.sigma/calm, got, c.want)
		}
	}
}

// A crash thins the book to its least share at once, and every move's
// share is within [dmin, 1].
func TestCrashThinsTheBookToItsLeast(t *testing.T) {
	m := thinned(0.3, 20)
	m.ADA.Shocks = []profile.Shock{{At: 720, Log: -0.7}}
	px := New(seed(2), m).Price()
	least := 1.0
	for k := 1; k <= 360; k++ {
		for _, mv := range px.Advance(sched.Time(k)*px.c.stepMs, wallets) {
			if mv.Share < 0.3 || mv.Share > 1 {
				t.Fatalf("step %d: share %v outside [0.3, 1]", mv.Step, mv.Share)
			}
			least = min(least, mv.Share)
		}
		if k == 74 && px.share() != 0.3 {
			t.Fatalf("share %v the step after the crash, want 0.3", px.share())
		}
	}
	if least != 0.3 {
		t.Fatalf("least share %v, want 0.3", least)
	}
}

// With the walk alone moving the price and no pull, a thinned run's step
// is its unthinned twin's walk over the share, plus the shock, which
// meets no book: never more than 1/dmin times the twin's, and after a
// crash exactly 1/dmin (test_gain_is_at_most_one_over_dmin).
func TestThinningMultipliesAMoveByAtMostOneOverMin(t *testing.T) {
	for _, dmin := range []float64{0.3, 0.67} {
		m := thinned(dmin, 20)
		m.ADA.Kappa = ptr(0)
		m.ADA.Shocks = []profile.Shock{{At: 720, Log: -0.7}}
		plain := m
		plain.ADA.Depth.Min = ptr(1)
		a, b := stepAlone(plain, 4, 360), stepAlone(m, 4, 360)
		most := 0.0
		for k := range a.r {
			if a.shock[k] != 0 {
				continue
			}
			ratio := math.Abs(b.r[k]) / math.Abs(a.r[k])
			if ratio > 1/dmin*(1+1e-12) {
				t.Fatalf("dmin %v, step %d: thinned move %g is %g times its twin's %g", dmin, k+1, b.r[k], ratio, a.r[k])
			}
			most = max(most, ratio)
		}
		if math.Abs(most*dmin-1) > 1e-9 {
			t.Fatalf("dmin %v: the largest ratio to the twin is %v, want 1/dmin = %v", dmin, most, 1/dmin)
		}
	}
}

// A book that keeps all its depth (dmin 1) is the price rule without
// thinning: every step is the walk, the pull and
// impact tanh(excess) added to the last, the share exactly 1, whatever
// the flow and the recent sd.
func TestWholeBookIsTheUnthinnedRule(t *testing.T) {
	m := thinned(1, 10)
	m.ADA.Shocks = []profile.Shock{{At: 600, Log: -0.5}}
	impact, _ := m.ADA.Feedback()
	px := New(seed(5), m).Price()
	for k := range 600 {
		at := sched.Time(k) * px.c.stepMs
		px.Advance(at, wallets)
		px.Want(at, side(k%3 == 0), float64(k%17)*depth())
		prev := px.s.Log
		walk := px.c.point(k+1).ada - px.c.point(k).ada
		mv := px.Advance(at+px.c.stepMs, wallets)[0]
		if mv.Share != 1 || !near(mv.Impact, impact*math.Tanh(mv.Excess)) || !near(px.s.Log, prev+walk+mv.Pull+mv.Impact) {
			t.Fatalf("step %d: share %v, impact %v for excess %v, log %v; want the unthinned rule's", k+1, mv.Share, mv.Impact, mv.Excess, px.s.Log)
		}
	}
}

// todaysPath is the FNV-64a hash of ln P's bits over 2000 steps of the
// walk m1 had before the book thinned, with no trading clock, flow and a
// shock, as the price rule before profile.Depth walked it.
const todaysPath = 0x8ca5bf8382303e72

// A whole book reproduces the price rule from before the book could thin:
// the same path, bit for bit.
func TestWholeBookReproducesTodaysPath(t *testing.T) {
	m := thinned(1, 10)
	m.ADA.NewsVol, m.ADA.NoiseVol, m.ADA.JumpSD = 0.6953, 0.2324, 0.08
	m.ADA.Activity = ptr(0)
	m.ADA.Shocks = []profile.Shock{{At: 600, Log: -0.5}}
	px := New(seed(5), m).Price()
	h := fnv.New64a()
	var b [8]byte
	for k := range 2000 {
		at := sched.Time(k) * px.c.stepMs
		px.Advance(at, wallets)
		px.Want(at, side(k%3 == 0), float64(k%17)*depth())
		px.Want(at, Forced, float64(k%5)*depth()/4)
		px.Advance(at+px.c.stepMs, wallets)
		binary.LittleEndian.PutUint64(b[:], math.Float64bits(px.s.Log))
		h.Write(b[:])
	}
	if got := h.Sum64(); got != todaysPath {
		t.Fatalf("path hash %#x, want %#x", got, uint64(todaysPath))
	}
}

// The excess meets the thinned book: its impact is impact tanh(e / d), the
// average still kept in depths of the whole book (Move.Excess), so a thin
// book moves the price further on the same flow, but never past impact.
func TestThinBookMovesFurtherOnTheSameFlow(t *testing.T) {
	m := thinned(0.3, 20)
	m.ADA.Shocks = []profile.Shock{{At: 720, Log: -0.7}}
	impact, _ := m.ADA.Feedback()
	px := New(seed(6), m).Price()
	thin := 0
	for k := range 360 {
		at := sched.Time(k) * px.c.stepMs
		px.Advance(at, wallets)
		px.Want(at, Buy, 3*depth())
		mv := px.Advance(at+px.c.stepMs, wallets)[0]
		if !near(mv.Impact, impact*math.Tanh(mv.Excess/mv.Share)) {
			t.Fatalf("step %d: impact %v, want impact tanh(%v / %v)", mv.Step, mv.Impact, mv.Excess, mv.Share)
		}
		if mv.Share < 1 {
			thin++
		}
	}
	if thin == 0 {
		t.Fatal("the book never thinned")
	}
}

// drawThin is the default market with the book's least share drawn over
// 0.1-1 and its window over half a step to ten.
func drawThin(t *rapid.T) profile.Markets {
	m := drawMarket(t)
	m.ADA.Depth = profile.Depth{
		Min:    ptr(rapid.Float64Range(0.1, 1).Draw(t, "dmin")),
		Window: rapid.Float64Range(5, 100).Draw(t, "window"),
	}
	return m
}

// Whatever the wallets want, a thinned step's walk part, what is left of
// the move once the pull, the impact and the shock are taken off, is the
// walk's own over the share: never more than 1/dmin times the step at
// full depth. The impact stays within impact of zero, and the share
// within [dmin, 1].
func jumpsAreBounded(t *rapid.T) {
	m := drawThin(t)
	impact, _ := m.ADA.Feedback()
	dmin := m.ADA.Depth.Share()
	px := New(seed(uint64(rapid.IntRange(0, 255).Draw(t, "seed"))), m).Price()
	for k, f := range drawFlows(t) {
		at := sched.Time(k) * px.c.stepMs
		px.Advance(at, f.wallets)
		book := m.ADA.WalletDepth * float64(max(f.wallets, 1))
		px.Want(at, Buy, f.buy*book)
		px.Want(at, Sell, f.sell*book)
		prev := px.s.Log
		walk := px.c.point(k+1).ada - px.c.point(k).ada - px.c.shocks[k+1]
		mvs := px.Advance(at+px.c.stepMs, f.wallets)
		if len(mvs) == 0 {
			continue
		}
		mv := mvs[0]
		checkMove(t, mv, impact)
		rest := px.s.Log - prev - mv.Pull - mv.Impact - px.c.shocks[k+1]
		if mv.Share < dmin || mv.Share > 1 || math.Abs(rest) > math.Abs(walk)/dmin+1e-12 {
			t.Fatalf("step %d: share %v, walk part %g against the full-depth walk %g, dmin %v", mv.Step, mv.Share, rest, walk, dmin)
		}
	}
}

func TestThinStepIsBounded(t *testing.T) { rapid.Check(t, jumpsAreBounded) }

// The variance cannot explode: with no agents and the book thinning to
// any least share over any window, the step sd over four run hours stays
// under the walk's own over dmin (with a tenth for four hours' sampling
// error, which a whole book needs), and the recent sd the share reads never
// passes twenty walk sds over dmin (test_thinned_variance_stays_bounded).
func varianceIsBounded(t *rapid.T) {
	m := profile.DefaultMarkets()
	m.ADA.Depth = profile.Depth{
		Min:    ptr(rapid.Float64Range(0.1, 1).Draw(t, "dmin")),
		Window: rapid.Float64Range(5, 100).Draw(t, "window"),
	}
	px := New(seed(uint64(rapid.IntRange(0, 255).Draw(t, "seed"))), m).Price()
	var rs []float64
	widest := 0.0
	for k := 1; k <= stepsPer(4); k++ {
		prev := px.s.Log
		px.Advance(sched.Time(k)*px.c.stepMs, 0)
		rs = append(rs, px.s.Log-prev)
		widest = max(widest, math.Sqrt(px.s.Swing))
	}
	if got := sd(rs); got >= 1.1*px.t.calm/m.ADA.Depth.Share() || widest >= 20*px.t.calm/m.ADA.Depth.Share() {
		t.Fatalf("dmin %v: step sd %g, recent sd up to %g, walk sd %g", m.ADA.Depth.Share(), got, widest, px.t.calm)
	}
}

func TestThinVarianceIsBounded(t *testing.T) { rapid.Check(t, varianceIsBounded) }

// acf is the autocorrelation of xs at lag.
func acf(xs []float64, lag int) float64 {
	var mean float64
	for _, x := range xs {
		mean += x
	}
	mean /= float64(len(xs))
	var num, den float64
	for i, x := range xs {
		den += (x - mean) * (x - mean)
		if i >= lag {
			num += (x - mean) * (xs[i-lag] - mean)
		}
	}
	return num / den
}

// The thinned walk clusters like a stationary GARCH(1,1): its squared
// returns are an ARMA(1,1) whose autoregressive coefficient, the
// persistence alpha + beta, is the ratio of their autocorrelations at
// lags 2 and 1. Over 40 agent-free seeds of four run hours, the book
// thinning to 0.3 or the default 0.67, |r| is autocorrelated at lag 1,
// the persistence is under one, and lag 20 has forgotten. The whole book
// (dmin 1) has no clustering to measure.
func TestThinWalkClustersStationarily(t *testing.T) {
	for _, c := range []struct{ dmin, lag1 float64 }{{1, 0}, {0.67, 0.08}, {0.3, 0.2}} {
		var r2, abs []float64
		for s := range uint64(40) {
			w := stepAlone(thinned(c.dmin, 10), s, stepsPer(4))
			for _, r := range w.r[360:] {
				r2, abs = append(r2, r*r), append(abs, math.Abs(r))
			}
		}
		a1, a2, a20 := acf(abs, 1), acf(r2, 2)/acf(r2, 1), acf(abs, 20)
		if c.dmin == 1 {
			if math.Abs(a1) > 0.02 {
				t.Fatalf("whole book: |r| acf at lag 1 %v, want none", a1)
			}
			continue
		}
		if a1 < c.lag1 || !(a2 < 1) || math.Abs(a20) > 0.02 {
			t.Fatalf("dmin %v: |r| acf lag 1 %.3f (want over %v), persistence %.3f (want under 1), lag 20 %.3f", c.dmin, a1, c.lag1, a2, a20)
		}
	}
}

// A shock meets no book: it moves the price by its own size whatever the
// book's share. With no walk, no flow and no pull, two shocks a step apart,
// the second landing on the book the first thinned to its least, leave log
// price moved by their sum.
func TestShockMeetsNoBook(t *testing.T) {
	m := quiet()
	m.ADA.Kappa = ptr(0)
	m.ADA.Depth.Min = ptr(0.3)
	m.ADA.Shocks = []profile.Shock{{At: 100, Log: -0.5}, {At: 110, Log: -0.2}}
	px := New(seed(1), m).Price()
	var shares []float64
	for k := 1; k <= 20; k++ {
		for _, mv := range px.Advance(sched.Time(k)*px.c.stepMs, wallets) {
			shares = append(shares, mv.Share)
		}
		shares = append(shares, px.share())
	}
	if got := px.s.Log - math.Log(m.ADA.Start); !near(got, -0.7) || slices.Min(shares) != 0.3 {
		t.Fatalf("log price moved %v, want the shocks' -0.7, with the book thinned to 0.3 (least share %v)", got, slices.Min(shares))
	}
}
