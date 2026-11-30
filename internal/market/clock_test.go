package market

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"math"
	"slices"
	"testing"

	"pgregory.net/rapid"

	"github.com/chrisguiney/cardano-continuum/internal/profile"
	"github.com/chrisguiney/cardano-continuum/internal/rng"
)

// tailRatio is the 99th over the 75th percentile of |r|, numpy's linear
// interpolation between order statistics (lab/market/moments.py
// tail_ratio): 2.24 for a Gaussian, ln 100 / ln 4 = 3.32 for a Laplace.
func tailRatio(r []float64) float64 {
	a := make([]float64, len(r))
	for i, x := range r {
		a[i] = math.Abs(x)
	}
	slices.Sort(a)
	at := func(p float64) float64 {
		h := p / 100 * float64(len(a)-1)
		i := int(h)
		if i+1 >= len(a) {
			return a[len(a)-1]
		}
		return a[i] + (h-float64(i))*(a[i+1]-a[i])
	}
	return at(99) / at(75)
}

// clocked is the default market's walk with the trading clock at shape
// nu.
func clocked(m profile.Markets, nu float64) profile.Markets {
	m.ADA.Activity = ptr(nu)
	return m
}

// beforeClock is the market every default had before the trading clock:
// the walk scaled for a book thinning to 0.67, and no clock.
func beforeClock() profile.Markets {
	m := clocked(profile.DefaultMarkets(), 0)
	m.ADA.NewsVol, m.ADA.NoiseVol, m.ADA.JumpSD = 0.6012, 0.2009, 0.06918
	m.ADA.Depth.Min = ptr(0.67)
	return m
}

// walkHash hashes, for seeds 0-3 and 3,000 steps, the agent-free price,
// the fundamental, the exogenous walk and every currency's rate and
// exchange's basis.
func walkHash(m profile.Markets) string {
	h := sha256.New()
	put := func(v float64) { h.Write(binary.BigEndian.AppendUint64(nil, math.Float64bits(v))) }
	for s := range uint64(4) {
		w := walk(m, seed(s), 3000)
		c := New(seed(s), m).Price().c
		for k := range w.p {
			put(w.p[k])
			put(w.f[k])
			pt := c.point(k)
			put(pt.ada)
			for _, x := range append(slices.Clone(pt.fx), pt.basis...) {
				put(x)
			}
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// With the clock off a market walks what it walked before the clock
// existed, bit for bit: the hash is the one the code before it gave the
// same market (then the defaults).
func TestClockOffKeepsTheWalk(t *testing.T) {
	const before = "dae88a80f78db8466b119cad978bf6c66c4fa370388da50e0246645303afc740"
	if got := walkHash(beforeClock()); got != before {
		t.Fatalf("walk hash %s with the clock off, want the walk before the clock, %s", got, before)
	}
}

// stepMoments are the fundamental's step returns' sd, tail ratio and
// kurtosis over seeds 0-19 of 5,000 steps of m.
func stepMoments(m profile.Markets) (sd0, tail, kurt float64) {
	var r []float64
	for s := range uint64(20) {
		r = append(r, diffs(walk(m, seed(s), 5000).f)...)
	}
	return sd(r), tailRatio(r), kurtosis(r)
}

// A step's variance drawn from Gamma(nu, 1/nu), mean 1, keeps the step's
// sd and fattens its tails: at shape 1 a Gaussian step is Laplace, the
// tail ratio ln 100 / ln 4 = 3.32 against a Gaussian's 2.24 and the
// kurtosis 3 (1 + 1/nu) = 6 against 3 (lab/market/split.py, lab/derive);
// at m1's 1.5 the kurtosis is 5 (no closed form for the tail ratio). The
// fundamental is news alone here: no jumps, which add tails of their own.
// 100,000 steps pin the sd to 0.5% and the tail ratio to about 1%.
func TestClockMakesAStepLaplaceAtShapeOne(t *testing.T) {
	m := whole(profile.DefaultMarkets())
	m.ADA.JumpRate = 0
	want := m.ADA.NewsVol * math.Sqrt(m.Step/3600)
	for _, c := range []struct{ nu, tail, kurt float64 }{{0, 2.24, 3}, {1, math.Log(100) / math.Log(4), 6}, {1.5, math.NaN(), 5}} {
		got, tail, kurt := stepMoments(clocked(m, c.nu))
		if math.Abs(got/want-1) > 0.015 || math.Abs(tail-c.tail) > 0.08 || math.Abs(kurt-c.kurt) > 0.1*c.kurt {
			t.Errorf("shape %v: step sd %.5f, tail %.3f, kurtosis %.2f, want %.5f, %.3f and %.2f", c.nu, got, tail, kurt, want, c.tail, c.kurt)
		}
	}
}

// The clock draws after the step's every other draw, so turning it on
// moves none of them: a walk that only jumps, and every currency, basis
// and regime, follow the same paths at any shape.
func TestClockLeavesTheOtherDrawsAlone(t *testing.T) {
	m := whole(profile.DefaultMarkets())
	m.ADA.NewsVol, m.ADA.NoiseVol, m.ADA.JumpRate, m.ADA.JumpSD, m.ADA.Drift = 0, 0, 30, 0.1, 0.5
	off := New(seed(3), clocked(m, 0)).Price().c
	on := New(seed(3), clocked(m, 1.5)).Price().c
	for k := range 2000 {
		a, b := off.point(k), on.point(k)
		if a.ada != b.ada || a.fund != b.fund || a.bull != b.bull || !slices.Equal(a.fx, b.fx) || !slices.Equal(a.basis, b.basis) {
			t.Fatalf("step %d: the clock moved another draw: %+v against %+v", k, b, a)
		}
	}
}

// The clock is one draw a step that scales the news and the noise alike,
// by the root of a positive variance multiplier: for any shape, seed and
// step, a walk of news alone and one of noise alone move by the same
// multiple of their unclocked moves, while the jumps (none here) and the
// regime stay put.
func clockScalesNewsAndNoise(t *rapid.T) {
	nu := rapid.Float64Range(0.05, 20).Draw(t, "shape")
	s := seed(uint64(rapid.IntRange(0, 255).Draw(t, "seed")))
	k := rapid.IntRange(0, 500).Draw(t, "step")
	m := whole(profile.DefaultMarkets())
	m.ADA.JumpRate = 0
	news, noise := m, m
	news.ADA.NoiseVol, noise.ADA.NewsVol = 0, 0
	// The step from a zero level, so no cancellation hides a tiny move.
	move := func(m profile.Markets, nu float64) float64 {
		c := New(s, clocked(m, nu)).Price().c
		from := c.point(k)
		from.ada, from.fund = 0, 0
		return c.step(k, from).ada
	}
	a, b := move(news, nu)/move(news, 0), move(noise, nu)/move(noise, 0)
	if !(a > 0) || math.Abs(a/b-1) > 1e-9 {
		t.Fatalf("shape %v, step %d: news moved %v and noise %v times their unclocked moves, want one positive multiple", nu, k, a, b)
	}
}

func TestClockScalesNewsAndNoise(t *testing.T) { rapid.Check(t, clockScalesNewsAndNoise) }

// The variance multiplier, Gamma(nu, 1)/nu, has mean 1 at every shape, so
// the clock keeps the step's variance, and variance 1/nu, so a smaller
// shape is a busier clock. 40,000 draws pin the mean to within five
// standard errors, sqrt(1/(nu n)), and the variance to 15%.
func multiplierHasMeanOne(t *rapid.T) {
	nu := rapid.Float64Range(0.2, 20).Draw(t, "shape")
	r := rng.Seed{}.Derive("clock", "multiplier", rapid.StringN(1, 8, -1).Draw(t, "stream")).Rand()
	const n = 40_000
	var sum, sq float64
	for range n {
		v := profile.Gamma(r, nu) / nu
		sum, sq = sum+v, sq+v*v
	}
	mean := sum / n
	vr := sq/n - mean*mean
	if math.Abs(mean-1) > 5*math.Sqrt(1/(nu*n)) || math.Abs(vr*nu-1) > 0.15 {
		t.Fatalf("shape %v: multiplier mean %.4f variance %.4f, want 1 and %.4f", nu, mean, vr, 1/nu)
	}
}

func TestMultiplierHasMeanOne(t *testing.T) { rapid.Check(t, multiplierHasMeanOne) }
