package restock

import (
	"math"
	"testing"

	"pgregory.net/rapid"
)

// The properties here draw the restock's inputs at random and check that
// the supply split conserves it and that the pull moves every float toward
// its target. rapid runs 100 draws a property; run more with
// go test ./internal/engine/internal/restock -run 'Conserve|Pull' -rapid.checks=10000.

// drawWanted is the wanted buying 1-16 venues heard in an interval, in
// lovelace: the default runs four exchanges. Half the venues hear nothing,
// so all-zero tallies come up often, and one that heard any heard at
// least a lovelace (Want takes whole lovelace) and up to 1e15, a billion
// ADA, past any interval's buying.
func drawWanted(t *rapid.T) []float64 {
	return rapid.SliceOfN(rapid.Custom(func(t *rapid.T) float64 {
		if rapid.Bool().Draw(t, "quiet") {
			return 0
		}
		return rapid.Float64Range(1, 1e15).Draw(t, "wanted")
	}), 1, 16).Draw(t, "venues")
}

// Shares conserves the supply for any non-negative tally: the parts are
// non-negative and sum to it within rounding, each is the venue's share
// of the wanted buying, and a tally where no venue heard any splits it
// equally. The supply is up to 1e15 lovelace, the same bound.
func sharesConserve(t *rapid.T) {
	supply := rapid.Float64Range(0, 1e15).Draw(t, "supply")
	wanted := drawWanted(t)
	parts := Shares(supply, wanted)
	var heard, sum float64
	for _, w := range wanted {
		heard += w
	}
	for i, p := range parts {
		share := 1 / float64(len(wanted))
		if heard > 0 {
			share = wanted[i] / heard
		}
		if !(p >= 0) || math.Abs(p-supply*share) > 1e-12*supply {
			t.Fatalf("venue %d of %v: part %v, want %v", i, wanted, p, supply*share)
		}
		sum += p
	}
	if len(parts) != len(wanted) || math.Abs(sum-supply) > 1e-12*supply {
		t.Fatalf("parts %v of %v sum to %v, want %v", parts, wanted, sum, supply)
	}
}

func TestSharesConserve(t *testing.T) { rapid.Check(t, sharesConserve) }

func FuzzSharesConserve(f *testing.F) { f.Fuzz(rapid.MakeFuzz(sharesConserve)) }

// drawFloat is a float and its target in lovelace, 0 to 1e14 (100
// million ADA, past the default's 50,000 ADA floats), and the pull rho an
// hour over a round of hours, drawn as their product rho hours in
// [lo, hi]: the default is 8 an hour over a minute, 2/15.
func drawFloat(t *rapid.T, lo, hi float64) (held, target, rho, hours float64) {
	held = rapid.Float64Range(0, 1e14).Draw(t, "held")
	target = rapid.Float64Range(0, 1e14).Draw(t, "target")
	hours = rapid.Float64Range(10.0/3600, 1).Draw(t, "hours")
	return held, target, rapid.Float64Range(lo, hi).Draw(t, "rho hours") / hours, hours
}

// The pull alone (nothing owed) moves every float toward its target and
// never past it while rho hours is at most 1: the float after the restock
// is between where it was and the target, and strictly closer unless it
// was there.
func pullMovesTowardTarget(t *rapid.T) {
	held, target, rho, hours := drawFloat(t, 1e-6, 1)
	after := held + Due(0, held, target, rho, hours)
	slack := 1e-9 * max(held, target, 1)
	crossed := math.Signbit(after-target) != math.Signbit(held-target) && math.Abs(after-target) > slack
	if math.Abs(after-target) > math.Abs(held-target)+slack || crossed {
		t.Fatalf("float %v pulled to %v at rho %v over %v h, target %v", held, after, rho, hours, target)
	}
	if held != target && !(math.Abs(after-target) < math.Abs(held-target)) {
		t.Fatalf("float %v did not move toward %v at rho %v over %v h", held, target, rho, hours)
	}
}

func TestPullMovesTowardTarget(t *testing.T) { rapid.Check(t, pullMovesTowardTarget) }

// Past rho hours of 2 the pull no longer brings a float in: it overshoots
// the target by more than the gap it closed, so the gap grows each round.
// Between 1 and 2 it crosses the target and still shrinks. Nothing in the
// profile's validation bounds rho times every; this is where the bound is.
func pullOvershootsPastTwo(t *rapid.T) {
	held, target, rho, hours := drawFloat(t, 2.001, 10)
	if math.Abs(held-target) < 1 {
		return
	}
	after := held + Due(0, held, target, rho, hours)
	if !(math.Abs(after-target) > math.Abs(held-target)) {
		t.Fatalf("float %v pulled to %v at rho hours %v, target %v: the gap did not grow", held, after, rho*hours, target)
	}
}

func TestPullOvershootsPastTwo(t *testing.T) { rapid.Check(t, pullOvershootsPastTwo) }
