package market

import (
	"math"
	"testing"

	"pgregory.net/rapid"

	"github.com/chrisguiney/cardano-continuum/internal/profile"
	"github.com/chrisguiney/cardano-continuum/internal/sched"
)

// drawWalk is the default market's walk with its news, noise and pull
// drawn: news 0-1.5 and noise 0.05-0.5 per root hour about the fitted
// 0.70 and 0.23 (lab/noise.ipynb), kappa 0.5-3 an hour about the default
// 0.3's tenfold range. The book keeps its depth: thinning (profile.Depth)
// moves the price off the split walk on purpose, and depth_test.go has
// its properties. Below 0.5 a run long enough to read the gap's
// spread passes the test budget.
func drawWalk(t *rapid.T) profile.Markets {
	m := whole(profile.DefaultMarkets())
	m.ADA.NewsVol = rapid.Float64Range(0, 1.5).Draw(t, "news")
	m.ADA.NoiseVol = rapid.Float64Range(0.05, 0.5).Draw(t, "noise")
	m.ADA.Kappa = ptr(rapid.Float64Range(0.5, 3).Draw(t, "kappa"))
	return m
}

// With no agents the gap x = ln P - ln F is an Ornstein-Uhlenbeck
// process in the noise alone, mean-reverting for any kappa > 0: over 40
// relaxation times, 1/kappa hours each, its mean is within one stationary
// sd of zero and its spread within 0.6-1.5 times NoiseVol / sqrt(2 kappa),
// whatever the news does. Over 40 relaxation times the spread's estimate
// has a relative sd of about 1/sqrt(40), so the band is over four sds
// wide each way: loose, so a seed never trips it, yet a gap that wandered
// as a walk would leave it.
func gapReverts(t *rapid.T) {
	m := drawWalk(t)
	_, kappa := m.ADA.Feedback()
	px := New(seed(uint64(rapid.IntRange(0, 255).Draw(t, "seed"))), m).Price()
	steps := int(40 / kappa * 3600 / m.Step)
	var sum, sq float64
	for k := 1; k <= steps; k++ {
		px.Advance(sched.Time(k)*px.c.stepMs, 0)
		x := px.s.Log - px.c.point(k).fund
		sum, sq = sum+x, sq+x*x
	}
	n := float64(steps)
	mean, spread := sum/n, math.Sqrt(sq/n-(sum/n)*(sum/n))
	want := m.ADA.NoiseVol / math.Sqrt(2*kappa)
	if math.Abs(mean) > want || spread < 0.6*want || spread > 1.5*want {
		t.Fatalf("gap mean %.4f sd %.4f over %d steps, want mean within %.4f of zero and sd near %.4f", mean, spread, steps, want, want)
	}
}

func TestGapReverts(t *testing.T) { rapid.Check(t, gapReverts) }

// A shock moves the price and never the fundamental: a path with random
// shocks, up to a tenfold move either way anywhere in the first 400
// steps, has the fundamental of its unshocked twin at every step, and its
// price differs from the twin's by the shocks' pulled-back sum.
func shocksSpareTheFundamental(t *rapid.T) {
	m := drawWalk(t)
	s := seed(uint64(rapid.IntRange(0, 255).Draw(t, "seed")))
	hit := m
	hit.ADA.Shocks = rapid.SliceOfN(rapid.Custom(func(t *rapid.T) profile.Shock {
		return profile.Shock{At: m.Step * float64(rapid.IntRange(1, 399).Draw(t, "at")), Log: rapid.Float64Range(-math.Ln10, math.Ln10).Draw(t, "log")}
	}), 1, 8).Draw(t, "shocks")
	a, b := New(s, m).Price(), New(s, hit).Price()
	_, kappa := m.ADA.Feedback()
	gap := 0.0
	for k := 1; k <= 400; k++ {
		a.Advance(sched.Time(k)*a.c.stepMs, 0)
		b.Advance(sched.Time(k)*b.c.stepMs, 0)
		gap = gap*(1-kappa*a.c.dt) + shockAt(hit.ADA.Shocks, k, m.Step)
		if a.c.point(k).fund != b.c.point(k).fund {
			t.Fatalf("step %d: fundamental %v shocked, %v not", k, b.c.point(k).fund, a.c.point(k).fund)
		}
		if d := b.s.Log - a.s.Log; math.Abs(d-gap) > 1e-9 {
			t.Fatalf("step %d: shocked price %+v off its twin, want the pulled-back shocks %+v", k, d, gap)
		}
	}
}

// shockAt is the shocks' log move at step k of step seconds.
func shockAt(shocks []profile.Shock, k int, step float64) float64 {
	var sum float64
	for _, s := range shocks {
		if int(math.Round(s.At/step)) == k {
			sum += s.Log
		}
	}
	return sum
}

func TestShocksSpareTheFundamental(t *testing.T) { rapid.Check(t, shocksSpareTheFundamental) }
