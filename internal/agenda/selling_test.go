package agenda

import (
	"math"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/chrisguiney/cardano-continuum/internal/population"
	"github.com/chrisguiney/cardano-continuum/internal/profile"
)

// The tests here mirror lab/tests/test_selling.py: the sale a wallet
// scores is sellScore times the disposition curve D of its gain, plus the
// panic score while the position says it is triggered and armed.

func sellOf(t *testing.T, name profile.AgendaName, a population.Actor, pos Position) Score {
	t.Helper()
	return score(mustFor(t, name).Score(a, market(pos)), profile.IntentSellADA)
}

// Today's loss term is gone: however deep the loss, a wallet's sale
// settles at sellScore times its loss level d = 1 - 0.7 loss aversion,
// where the old rule sold linearly harder the deeper the loss, with no cap
// (at -50% several times the largest buy score).
func TestSellIsCappedInTheLoss(t *testing.T) {
	for _, averse := range []float64{0.1, 0.5, 0.9} {
		a := trader(0.5, averse)
		d := 1 - lossSpan*averse
		for _, g := range []float64{-0.3, -0.5, -0.8, -0.95} {
			got := sellOf(t, "profit", a, Position{Gain: g}).Value
			if math.Abs(got-sellScore*d) > 0.01*sellScore {
				t.Fatalf("loss aversion %v at gain %v: sale %v, want sellScore * %v", averse, g, got, d)
			}
			if got > sellScore {
				t.Fatalf("loss aversion %v at gain %v: sale %v above the standing score", averse, g, got)
			}
		}
	}
	if s := sellOf(t, "profit", trader(0.5, 0.9), Position{Gain: -0.5}).Value; s > buyScore*trendCeil/4 {
		t.Fatalf("a -50%% sale scores %v against a largest buy of %v", s, buyScore*trendCeil)
	}
}

// D is continuous: 1 at zero from both sides, rising with a gain and
// falling smoothly to the loss level with a loss, so no gain sees a step,
// where the old rule stepped at -LossGain and at its take-profit line.
func TestDispositionIsContinuous(t *testing.T) {
	for _, averse := range []float64{0, 0.5, 1} {
		a := trader(1, averse)
		at := func(g float64) float64 { return sellOf(t, "profit", a, Position{Gain: g}).Value }
		if l, r := at(-1e-9), at(1e-9); math.Abs(l-sellScore) > 1e-9 || math.Abs(r-sellScore) > 1e-9 {
			t.Fatalf("loss aversion %v: %v and %v either side of zero, want sellScore", averse, l, r)
		}
		const n = 30000
		lo, hi := -0.95, 2.0
		dg := (hi - lo) / n
		d := 1 - lossSpan*averse
		slope := sellScore * max(gainSlope, (1-d)/lossWidth)
		prev := at(lo)
		for i := 1; i <= n; i++ {
			v := at(lo + float64(i)*dg)
			if math.Abs(v-prev) > slope*dg*1.0001 {
				t.Fatalf("loss aversion %v: a step of %v at gain %v", averse, v-prev, lo+float64(i)*dg)
			}
			prev = v
		}
		if !(at(0.4) > at(0.1) && at(0.1) > at(0)) {
			t.Fatalf("loss aversion %v: no smooth profit taking: %v %v %v", averse, at(0), at(0.1), at(0.4))
		}
	}
}

// A hodl wallet takes the disposition curve too: under water it sells at
// sellScore times its loss level, a little, where it used to hold for the
// recovery whatever the loss.
func TestHodlTakesTheDisposition(t *testing.T) {
	a := trader(1, 0.5)
	for _, g := range []float64{-0.2, -0.5} {
		s := sellOf(t, "hodl", a, Position{Gain: g})
		if want := sellScore * (1 - lossSpan*0.5); math.Abs(s.Value-want) > 0.01*sellScore || strings.Contains(s.Why, "holds for the recovery") {
			t.Fatalf("hodl at gain %v: sale %v (%q), want %v", g, s.Value, s.Why, want)
		}
	}
}

// A triggered, armed trader adds the panic score to its sale and the score
// says how much of it is panic; a hodl wallet never panics.
func TestPanicAddsToTheSale(t *testing.T) {
	a := trader(1, 0.5)
	calm := sellOf(t, "profit", a, Position{Gain: -0.2})
	scared := sellOf(t, "profit", a, Position{Gain: -0.2, Panic: true})
	if math.Abs(scared.Value-calm.Value-panicScore) > 1e-12 || scared.Panic != panicScore || calm.Panic != 0 {
		t.Fatalf("panic sale %+v against a calm %+v", scared, calm)
	}
	for _, name := range []profile.AgendaName{"hodl"} {
		h := sellOf(t, name, a, Position{Gain: -0.2, Panic: true})
		if h.Panic != 0 || h.Value != sellOf(t, name, a, Position{Gain: -0.2}).Value {
			t.Fatalf("%s panics: %+v", name, h)
		}
	}
	broke := market(Position{Gain: -0.2, Panic: true})
	broke.balance = 0
	if s := score(mustFor(t, "profit").Score(a, broke), profile.IntentSellADA); s.Value != 0 || s.Panic != 0 {
		t.Fatalf("an empty wallet panics: %+v", s)
	}
}

// Choose marks the intent a panic when its draw lands in the panic part
// of the chosen score: of the sales drawn, the share Panic / Value.
func TestChooseMarksThePanicPart(t *testing.T) {
	scores := []Score{
		{Kind: profile.IntentSellADA, Value: 2.5, Panic: 2, Why: "s"},
		{Kind: Idle, Value: 0.5, Why: "i"},
	}
	w := map[profile.IntentKind]float64{profile.IntentSellADA: 0.3}
	r := rand.New(rand.NewPCG(3, 4))
	sells, panics := 0, 0
	const n = 100_000
	for range n {
		in, _ := Choose(1, r, scores, w)
		if in.Kind == profile.IntentSellADA {
			sells++
			if in.Panic {
				panics++
			}
		} else if in.Panic {
			t.Fatalf("a %s marked a panic", in.Kind)
		}
	}
	if f := float64(panics) / float64(sells); math.Abs(f-0.8) > 0.01 {
		t.Fatalf("%d of %d sales were panics: %.3f, want 0.8", panics, sells, f)
	}
	a, _ := Choose(1, rand.New(rand.NewPCG(5, 6)), []Score{{Kind: profile.IntentSellADA, Value: 1, Why: "s"}}, nil)
	if a.Panic {
		t.Fatal("a sale with no panic part marked a panic")
	}
}
