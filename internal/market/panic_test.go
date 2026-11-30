package market

import (
	"testing"

	"pgregory.net/rapid"

	"github.com/chrisguiney/cardano-continuum/internal/agenda"
	"github.com/chrisguiney/cardano-continuum/internal/profile"
	"github.com/chrisguiney/cardano-continuum/internal/sched"
)

// panicker is one trader as the engine's desk sees it (cohort Desk
// Position and Panicked): its threshold, its alarm, the ADA it holds, and
// how often it has panicked in the episode its trigger is in.
type panicker struct {
	k       float64
	alarm   Alarm
	held    float64
	episode int
}

// crowd is a market of traders who panic and nothing else: the default
// walk, its supply off, and a crash.
type crowd struct {
	m          profile.Markets
	traders    []panicker
	phi        float64
	refractory int
	crash      int
}

// drawCrowd draws the panic's terms over the profile's family
// (profile.Panic): thresholds KMin + KScale E / impatience with KMin 1-4
// and KScale 0-6 about the default 2 and 3, KScale 0 being the point mass
// that brings the avalanche back; patience 0-10, so impatience spans
// (0.23, 1]; a window of 10-120 s and a refractory time of 0-600 s about
// the default 30 and 600; a panic selling phi 0.1-1 of the holding about
// the default 0.5; holdings of 0-10 wallet depths; impact 0.005-0.1 and
// kappa 0-1 about the default 0.02 and 0.3; and a crash of 5% to 78% (log
// 0.05-1.5) after the window has filled. The supply is off: it and the
// pull only take a fall back, and the bound is on what the panics add.
// The book keeps its depth: a thin one (profile.Depth) would also widen
// the walk's own moves after the panics' fall, which the cap does not
// count.
func drawCrowd(t *rapid.T) crowd {
	m := whole(profile.DefaultMarkets())
	m.ADA.Supply.S0 = new(float64)
	m.ADA.Impact = ptr(rapid.Float64Range(0.005, 0.1).Draw(t, "impact"))
	m.ADA.Kappa = ptr(rapid.Float64Range(0, 1).Draw(t, "kappa"))
	m.Panic.KMin = rapid.Float64Range(1, 4).Draw(t, "k_min")
	m.Panic.KScale = rapid.Float64Range(0, 6).Draw(t, "k_scale")
	m.Panic.Window = m.Step * float64(rapid.IntRange(1, 12).Draw(t, "window steps"))
	m.Panic.Refractory = m.Step * float64(rapid.IntRange(0, 60).Draw(t, "refractory steps"))
	w, refractory := m.Panic.Steps(m.Step)
	c := crowd{m: m, phi: rapid.Float64Range(0.1, 1).Draw(t, "phi"), refractory: refractory, crash: rapid.IntRange(w+1, 100).Draw(t, "crash step")}
	m.ADA.Shocks = []profile.Shock{{At: m.Step * float64(c.crash), Log: -rapid.Float64Range(0.05, 1.5).Draw(t, "crash")}}
	c.m = m
	n := rapid.IntRange(1, 200).Draw(t, "traders")
	for range n {
		e := rapid.Float64Range(0, 10).Draw(t, "exponential draw")
		imp := agenda.Impatience(rapid.Float64Range(0, 10).Draw(t, "patience"))
		c.traders = append(c.traders, panicker{k: m.Panic.Threshold(e, imp), held: m.ADA.WalletDepth * rapid.Float64Range(0, 10).Draw(t, "holding")})
	}
	return c
}

// step lets every trader read the fall at at and panic as the desk would:
// re-arm a fired alarm, then sell phi of its holding when triggered and
// armed, and fire. Every triggered and armed trader sells, the worst case
// the engine's chance of a panic sale (agenda panicScore) only thins. It
// fails t if a trader panics twice in one episode, a run of steps its
// trigger holds through, and returns the ADA sold.
func (c *crowd) step(t *rapid.T, px *Price, at sched.Time) float64 {
	f, ok := px.Fall(at)
	if !ok {
		return 0
	}
	var sold float64
	for i := range c.traders {
		tr := &c.traders[i]
		triggered := f.Past(tr.k)
		if !triggered {
			tr.episode = 0
		}
		tr.alarm.Rearm(f.Step, triggered, c.refractory)
		if !triggered || !tr.alarm.Armed() {
			continue
		}
		tr.alarm.Fire(f.Step)
		if tr.episode++; tr.episode > 1 {
			t.Fatalf("trader %d (k %.3f) panicked twice in one episode, at step %d", i, tr.k, f.Step)
		}
		sale := c.phi * tr.held
		tr.held -= sale
		sold += sale
	}
	px.Want(at, Sell, sold)
	return sold
}

// A trader panics at most once an episode, and the panics add at most
// impact times what they sold, in depths, to any fall: tanh's slope is at
// most one and the averaged flow spreads a sale over steps without adding
// to it, so with each trader selling once an episode the extra fall is
// capped at impact phi (sum of holdings) / depth, the lab's episode cap A
// (lab/selling.ipynb section 4), whatever the thresholds' spread. The
// loop gain L < 1 is not needed for this cap: it is what makes the
// cascade converge round by round, and the cap holds at a point mass of
// thresholds too, where L is infinite.
func panicIsBounded(t *rapid.T) {
	c := drawCrowd(t)
	s := seed(uint64(rapid.IntRange(0, 255).Draw(t, "seed")))
	plain, hit := New(s, c.m).Price(), New(s, c.m).Price()
	impact, _ := c.m.ADA.Feedback()
	n := len(c.traders)
	depth := c.m.ADA.WalletDepth * float64(n)
	var sold float64
	for k := range 300 {
		at := sched.Time(k) * plain.c.stepMs
		plain.Advance(at, n)
		hit.Advance(at, n)
		if extra := plain.s.Log - hit.s.Log; extra > impact*sold/depth+fpSlack {
			t.Fatalf("step %d: the panics added %g to the fall, past impact times their %g depths sold", k, extra, sold/depth)
		}
		sold += c.step(t, hit, at)
	}
}

func TestPanicIsBounded(t *testing.T) { rapid.Check(t, panicIsBounded) }

func FuzzPanicIsBounded(f *testing.F) { f.Fuzz(rapid.MakeFuzz(panicIsBounded)) }
