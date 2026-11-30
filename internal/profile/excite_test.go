package profile

import (
	"math"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

// A markets section that leaves excite out takes lab/hawkes.ipynb's
// variant (c): a symmetric branching matrix of ratio 0.8, a quarter of a
// trade's offspring on the other side, decaying over five steps, both
// attentions and keep_rate. Explicit zeros are kept: they switch it off.
func TestMarketsExciteDefaults(t *testing.T) {
	f, err := ParseFile(strings.NewReader(marketsHead + "markets: {}\n"))
	if err != nil {
		t.Fatal(err)
	}
	e := f.Markets.ADA.Excite
	n := e.Matrix()
	if n != [2][2]float64{{0.6, 0.2}, {0.2, 0.6}} || e.Span != 50 || e.Background != 50 || e.GainAverage != 3600 || *e.AttentionPast != 1.344 ||
		*e.AttentionSame != 1.68 || e.AttentionSpan != 10 || !*e.KeepRate {
		t.Fatalf("excite %+v, want the lab's variant (c)", e)
	}
	if r := Radius(n); math.Abs(r-0.8) > 1e-12 || !e.Active() {
		t.Fatalf("radius %v active %v, want 0.8 and on", r, e.Active())
	}

	f, err = ParseFile(strings.NewReader(marketsHead + "markets:\n  ada: {excite: {n: [[0, 0], [0, 0]], attention_past: 0, attention_same: 0, keep_rate: false}}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if e := f.Markets.ADA.Excite; e.Active() || *e.KeepRate || e.Span != 50 {
		t.Fatalf("excite %+v: want zeros kept, off, and the spans defaulted", e)
	}
}

// excite is refused unless n is 2x2 with finite entries >= 0 and spectral
// radius under 1, the spans are finite and positive, the background at
// the attention weights finite and >= 0. A matrix
// whose row sums pass 1 but whose radius is under it is accepted: the
// bound is the eigenvalue, not a row or column sum.
func TestMarketsExciteRejects(t *testing.T) {
	for _, c := range []struct {
		excite string
		ok     bool
	}{
		{"{n: [[0.5, 0.4], [0.4, 0.5]]}", true},
		{"{n: [[0.95, 0], [0.6, 0.2]]}", true},
		{"{n: [[0, 0.9], [0.9, 0]]}", true},
		{"{n: [[0.9, 0.5], [0, 0.1]], keep_rate: false}", true},
		{"{n: [[0.9, 0.5], [0, 0.1]]}", false},
		{"{n: [[0.55, 0.5], [0.5, 0.55]]}", false},
		{"{n: [[1, 0], [0, 0]]}", false},
		{"{n: [[0.2, 0.9], [0.9, 0.2]]}", false},
		{"{n: [[0.5, -0.1], [0, 0.5]]}", false},
		{"{n: [[0.5, .nan], [0, 0.5]]}", false},
		{"{n: [[0.5, 0], [0, 0.5], [0, 0]]}", false},
		{"{n: [[0.5], [0, 0.5]]}", false},
		{"{span: -50}", false},
		{"{span: .inf}", false},
		{"{background: -20}", false},
		{"{background: .inf}", false},
		{"{gain_average: -1}", false},
		{"{gain_average: .nan}", false},
		{"{attention_past: -1}", false},
		{"{attention_same: .nan}", false},
		{"{attention_span: -10}", false},
	} {
		_, err := ParseFile(strings.NewReader(marketsHead + "markets:\n  ada: {excite: " + c.excite + "}\n"))
		if c.ok != (err == nil) || err != nil && !strings.Contains(err.Error(), "markets.ada.excite") {
			t.Errorf("excite %s: err %v, want ok %v", c.excite, err, c.ok)
		}
	}
}

// generations is the size of n^k applied to a unit trade of each side
// after steps generations, or +Inf once it passes 1e9: a cascade's k-th
// generation, which shrinks to nothing exactly when the process is
// stationary.
func generations(n [2][2]float64, steps int) float64 {
	x := [2]float64{1, 1}
	for range steps {
		x = [2]float64{n[0][0]*x[0] + n[0][1]*x[1], n[1][0]*x[0] + n[1][1]*x[1]}
		if x[0]+x[1] > 1e9 {
			return math.Inf(1)
		}
	}
	return x[0] + x[1]
}

// Stationary, the profile's guard, agrees with the eigenvalue condition
// (Radius under 1) and with the cascade it decides: on non-negative
// matrices drawn either side of the bound, the generations of a matrix it
// accepts die out within 20,000 and those of one it refuses pass 1e9.
// Draws whose radius is within 1% of one are skipped: a finite run cannot
// tell them apart.
func stationaryAgreesWithTheEigenvalues(t *rapid.T) {
	var n [2][2]float64
	for i := range 2 {
		for j := range 2 {
			n[i][j] = rapid.Float64Range(0, 1.5).Draw(t, "n")
		}
	}
	r := Radius(n)
	if math.Abs(r-1) < 0.01 {
		return
	}
	end := generations(n, 20_000)
	if ok := Stationary(n); ok != (r < 1) || ok != (end < 1e-6) || !ok != math.IsInf(end, 1) {
		t.Fatalf("n %v: Stationary %v, radius %v, generations %v after 20,000", n, ok, r, end)
	}
}

func TestStationaryAgreesWithTheEigenvalues(t *testing.T) {
	rapid.Check(t, stationaryAgreesWithTheEigenvalues)
}

// The radius of a symmetric matrix with branching n and cross share c is
// n, whatever c in [0, 1] (lab/derive/hawkes.py symmetric: eigenvalues n
// and n (1 - 2c)).
func symmetricRadiusIsTheBranching(t *rapid.T) {
	b := rapid.Float64Range(0, 2).Draw(t, "n")
	c := rapid.Float64Range(0, 1).Draw(t, "cross")
	n := [2][2]float64{{b * (1 - c), b * c}, {b * c, b * (1 - c)}}
	if r := Radius(n); math.Abs(r-b) > 1e-12*max(1, b) {
		t.Fatalf("n %v cross %v: radius %v", b, c, r)
	}
}

func TestSymmetricRadiusIsTheBranching(t *testing.T) { rapid.Check(t, symmetricRadiusIsTheBranching) }
