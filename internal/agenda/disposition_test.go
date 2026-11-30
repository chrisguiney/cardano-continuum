package agenda

import (
	"math"
	"testing"

	"pgregory.net/rapid"

	"github.com/chrisguiney/cardano-continuum/internal/population"
	"github.com/chrisguiney/cardano-continuum/internal/profile"
)

// The properties here draw a wallet's gain, traits and market position at
// random and check the sale score (sell, disposition) through the
// agendas' Score, as the engine reads it. rapid runs 100 draws a
// property; run more with
// go test ./internal/agenda -run Disposition -rapid.checks=10000.
//
// Gains run from -1, a worthless holding, to 20, a twentyfold rise;
// loss aversion runs past its [0, 1] range to -1 and 2, since the score
// clamps it and the clamp is part of what is checked.

// drawTrader is a wallet with random patience and loss aversion.
func drawTrader(t *rapid.T) population.Actor {
	return trader(rapid.Float64Range(0, 10).Draw(t, "patience"), rapid.Float64Range(-1, 2).Draw(t, "loss aversion"))
}

// saleAt is the sale the agenda named scores for a at pos.
func saleAt(t *rapid.T, name profile.AgendaName, a population.Actor, pos Position) Score {
	p, err := For(name)
	if err != nil {
		t.Fatal(err)
	}
	return score(p.Score(a, market(pos)), profile.IntentSellADA)
}

// lossLevel is the loss level d the score settles at: 1 - lossSpan times
// the clamped loss aversion.
func lossLevel(a population.Actor) float64 {
	return 1 - lossSpan*min(1, max(0, a.Traits.LossAversion))
}

// The sale score is continuous in the gain: between two gains h apart it
// moves by at most sellScore max(gainSlope, (1 - d) / lossWidth) h, the
// steepest slope of D on either side, so no gain, zero included, sees a
// step. It is also never negative.
func dispositionIsContinuous(t *rapid.T) {
	a := drawTrader(t)
	g := rapid.Float64Range(-1, 20).Draw(t, "gain")
	h := rapid.Float64Range(0, 1e-3).Draw(t, "step")
	lo, hi := saleAt(t, "profit", a, Position{Gain: g}).Value, saleAt(t, "profit", a, Position{Gain: g + h}).Value
	slope := sellScore * max(gainSlope, (1-lossLevel(a))/lossWidth)
	if !(lo >= 0) || math.Abs(hi-lo) > slope*h*(1+1e-9)+1e-15 {
		t.Fatalf("sale %v at gain %v, %v at %v: a move past slope %v", lo, g, hi, g+h, slope)
	}
}

func TestDispositionHasNoStep(t *testing.T) { rapid.Check(t, dispositionIsContinuous) }

// Under water the sale score lies between sellScore d and sellScore, the
// score at the basis, at any depth of loss: it never grows as the gain
// falls toward -1, for any agenda that trades.
func dispositionIsCappedInTheLoss(t *rapid.T) {
	a := drawTrader(t)
	name := rapid.SampledFrom(tradeAgendas).Draw(t, "agenda")
	g := rapid.Float64Range(-1, 0).Draw(t, "gain")
	s := saleAt(t, name, a, Position{Gain: g}).Value
	if d := lossLevel(a); s < sellScore*d*(1-1e-12) || s > sellScore*(1+1e-12) {
		t.Fatalf("%s at gain %v with d %v: sale %v outside [%v, %v]", name, g, d, s, sellScore*d, sellScore)
	}
}

func TestDispositionIsCappedInTheLoss(t *testing.T) { rapid.Check(t, dispositionIsCappedInTheLoss) }

// drawPosition is a position with every field random: a NaN or infinite
// gain among them, which the score reads as zero.
func drawPosition(t *rapid.T) Position {
	g := rapid.SampledFrom([]float64{math.NaN(), math.Inf(1), math.Inf(-1), 0}).Draw(t, "odd gain")
	if rapid.Bool().Draw(t, "finite gain") {
		g = rapid.Float64Range(-1, 20).Draw(t, "gain")
	}
	return Position{
		Currency: "EUR", Gain: g,
		Trend: rapid.Float64Range(-2, 2).Draw(t, "trend"), Dip: rapid.Float64Range(-2, 2).Draw(t, "dip"),
		Dry: rapid.Bool().Draw(t, "dry"), Broke: rapid.Bool().Draw(t, "broke"),
		Short: rapid.Float64Range(-2, 0).Draw(t, "short"), Sigma: rapid.Float64Range(0, 0.1).Draw(t, "sigma"),
		Panic: rapid.Bool().Draw(t, "panic"),
	}
}

// A hodl wallet's sale never has a panic part, whatever its position says,
// and scores as it would untriggered. Every other trading agenda's
// triggered and armed sale carries exactly panicScore of panic on top of
// that score.
func onlyTradersPanic(t *rapid.T) {
	a := drawTrader(t)
	name := rapid.SampledFrom(tradeAgendas).Draw(t, "agenda")
	pos := drawPosition(t)
	calm := pos
	calm.Panic = false
	s, base := saleAt(t, name, a, pos), saleAt(t, name, a, calm)
	want := 0.0
	if pos.Panic && name != "hodl" {
		want = panicScore
	}
	if s.Panic != want || s.Value != base.Value+want {
		t.Fatalf("%s at %+v: sale %v with panic %v, want %v with panic %v", name, pos, s.Value, s.Panic, base.Value+want, want)
	}
}

func TestOnlyTradersPanic(t *testing.T) { rapid.Check(t, onlyTradersPanic) }
