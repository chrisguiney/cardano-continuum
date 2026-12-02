package history

import "testing"

func TestSeriesKeepsLastValuePerStep(t *testing.T) {
	s := NewSeries(10, 4)
	s.Set(1, 5)
	s.Set(7, 6)
	s.Set(12, 8)
	got := s.View()
	want := [][2]int64{{7, 6}, {12, 8}}
	if got.StepMs != 10 || len(got.Points) != 2 || got.Points[0] != want[0] || got.Points[1] != want[1] {
		t.Fatalf("got %+v, want step 10 points %v", got, want)
	}
}

func TestSeriesThinsPastItsCap(t *testing.T) {
	s := NewSeries(10, 4)
	for i := range int64(9) {
		s.Set(i*10, i)
	}
	v := s.View()
	if len(v.Points) > 4 {
		t.Fatalf("kept %d points, cap 4", len(v.Points))
	}
	if v.StepMs <= 10 {
		t.Fatalf("step %d did not grow", v.StepMs)
	}
	if last := v.Points[len(v.Points)-1]; last != [2]int64{80, 8} {
		t.Fatalf("last point %v, want the newest value [80 8]", last)
	}
	// Thinning keeps each wider step's last point, so it is deterministic.
	again := NewSeries(10, 4)
	for i := range int64(9) {
		again.Set(i*10, i)
	}
	if a, b := again.View(), v; len(a.Points) != len(b.Points) || a.Points[0] != b.Points[0] {
		t.Fatalf("thinning differs: %v vs %v", a, b)
	}
}

func TestSumAddsStepSeries(t *testing.T) {
	a := SeriesView{StepMs: 10, Points: [][2]int64{{0, 5}, {20, 7}}}
	b := SeriesView{StepMs: 20, Points: [][2]int64{{10, 100}}}
	got := Sum(4, a, b)
	want := [][2]int64{{0, 5}, {10, 105}, {20, 107}}
	if len(got.Points) != len(want) {
		t.Fatalf("got %v, want %v", got.Points, want)
	}
	for i := range want {
		if got.Points[i] != want[i] {
			t.Fatalf("got %v, want %v", got.Points, want)
		}
	}
	if got.StepMs != 20 {
		t.Fatalf("step %d, want the widest, 20", got.StepMs)
	}
	if n := len(Sum(2, a, b).Points); n > 2 {
		t.Fatalf("sum kept %d points past cap 2", n)
	}
}
