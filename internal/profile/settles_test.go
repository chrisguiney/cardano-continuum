package profile

import (
	"math"
	"math/cmplx"
	"testing"

	"pgregory.net/rapid"
)

// twoState is the closed market's linearised step map on the gap u and
// the averaged flow's impact x of the step before: x' = (1 - gamma) x -
// gamma a u, then u' = (1 - c) u + x'. It returns the size of the state
// after steps steps from a unit gap, or +Inf once it passes 1e9.
func twoState(a, c, gamma float64, steps int) float64 {
	u, x := 1.0, 0.0
	for range steps {
		x = (1-gamma)*x - gamma*a*u
		u = (1-c)*u + x
		if math.Abs(u)+math.Abs(x) > 1e9 {
			return math.Inf(1)
		}
	}
	return math.Abs(u) + math.Abs(x)
}

// radius is the two-state map's spectral radius, which only sorts out the
// draws too close to the boundary for a finite run to tell.
func radius(a, c, gamma float64) float64 {
	tr, det := 2-gamma-c-gamma*a, (1-gamma)*(1-c)
	disc := cmplx.Sqrt(complex(tr*tr-4*det, 0))
	return max(cmplx.Abs((complex(tr, 0)+disc)/2), cmplx.Abs((complex(tr, 0)-disc)/2))
}

// Settles agrees with the map it decides: on gains drawn either side of
// every bound, negative ones included (forced sales past fiat buying),
// and windows from none (gamma 1) to the slowest, a map Settles accepts
// takes a unit gap under 1e-6 within 20,000 steps and one it refuses
// takes it past 1e9. Draws whose spectral radius is within 1% of one are
// skipped: a finite run cannot tell them apart.
func settlesAgreesWithTheMap(t *rapid.T) {
	a := rapid.Float64Range(-1, 30).Draw(t, "a")
	c := rapid.Float64Range(-0.5, 3).Draw(t, "c")
	gamma := 1.0
	if rapid.Bool().Draw(t, "averaged") {
		gamma = rapid.Float64Range(0.01, 1).Draw(t, "gamma")
	}
	if r := radius(a, c, gamma); math.Abs(r-1) < 0.01 {
		return
	}
	end := twoState(a, c, gamma, 20_000)
	if ok := Settles(a, c, gamma); ok != (end < 1e-6) || !ok != math.IsInf(end, 1) {
		t.Fatalf("a %g, c %g, gamma %g: Settles %v, the map's state %g after 20,000 steps (radius %g)", a, c, gamma, ok, end, radius(a, c, gamma))
	}
}

func TestSettlesAgreesWithTheMap(t *testing.T) { rapid.Check(t, settlesAgreesWithTheMap) }

// m1's map rings (complex eigenvalues of size 0.87) and settles: ringing
// is not instability.
func TestSettlesRingingDefault(t *testing.T) {
	m := DefaultMarkets()
	impact, kappa := m.ADA.Feedback()
	s0, eta, _ := m.ADA.Supply.Terms()
	gamma := -math.Expm1(-m.Step / *m.ADA.Smooth)
	a, c := impact*s0, impact*eta*s0+kappa*m.Step/3600
	tr, det := 2-gamma-c-gamma*a, (1-gamma)*(1-c)
	if tr*tr >= 4*det || !Settles(a, c, gamma) {
		t.Fatalf("a %g, c %g, gamma %g: discriminant %g, Settles %v; want complex eigenvalues and settling", a, c, gamma, tr*tr-4*det, Settles(a, c, gamma))
	}
}
