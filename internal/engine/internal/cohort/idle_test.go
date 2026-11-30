package cohort

import (
	"reflect"
	"testing"

	"github.com/chrisguiney/cardano-continuum/internal/agenda"
	"github.com/chrisguiney/cardano-continuum/internal/engine/internal/wire"
	"github.com/chrisguiney/cardano-continuum/internal/sched"
)

func idleAt(why string, pos *agenda.Position) agenda.Decision {
	return agenda.Decision{Intent: agenda.Intent{Kind: agenda.Idle, Actor: 3}, Scores: []agenda.Score{{Kind: agenda.Idle, Value: 1, Why: why}}, Position: pos}
}

// A run keeps every wake's time and market mark, and the last decision
// whole: the record is enough to recount every wake.
func TestIdleRunRecordsEachWake(t *testing.T) {
	t.Parallel()
	under := -agenda.LossGain
	wakes := []struct {
		at  sched.Time
		pos *agenda.Position
	}{
		{100, nil},
		{250, &agenda.Position{}},
		{260, &agenda.Position{Dry: true}},
		{1000, &agenda.Position{Gain: under}},
		{1001, &agenda.Position{Gain: under - 0.5, Dry: true}},
		{1001, &agenda.Position{Gain: under + 0.01}},
	}
	var r IdleRun
	for i, w := range wakes {
		r.Add(w.at, idleAt(string(rune('a'+i)), w.pos))
	}
	want := wire.IdleWakes{
		Count: 6, From: 100, To: 1001,
		Gaps:  []sched.Time{150, 10, 740, 1, 0},
		Marks: "-01:;8",
		Last:  idleAt("f", wakes[5].pos),
	}
	if got := r.Wakes(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Wakes() =\n%+v\nwant\n%+v", got, want)
	}
	if r.Len() != 6 {
		t.Fatalf("Len() = %d, want 6", r.Len())
	}
	back := ResumeIdle(want)
	back.Add(1500, idleAt("g", nil))
	got := back.Wakes()
	if got.Count != 7 || got.Marks != "-01:;8-" || got.Gaps[5] != 499 || got.To != 1500 || got.From != 100 {
		t.Fatalf("resumed run grew to %+v", got)
	}
}

// A run in which no wake read a market position has no marks: a run
// without a market carries none.
func TestIdleRunWithoutPositionsHasNoMarks(t *testing.T) {
	t.Parallel()
	var r IdleRun
	r.Add(5, idleAt("a", nil))
	w := r.Wakes()
	if w.Marks != "" || w.Gaps != nil || w.Count != 1 || w.From != 5 || w.To != 5 {
		t.Fatalf("Wakes() = %+v", w)
	}
	r.Add(9, idleAt("b", nil))
	if w := r.Wakes(); w.Marks != "" || len(w.Gaps) != 1 || w.Gaps[0] != 4 {
		t.Fatalf("Wakes() = %+v", w)
	}
}

// Each wake's mark decodes to the flags it was made from.
func TestMarkFlags(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		m                                  wire.Mark
		positioned, dry, under, gain, loss bool
	}{
		{wire.MarkNone, false, false, false, false, false},
		{'0', true, false, false, false, false},
		{'1', true, true, false, false, false},
		{'2', true, false, true, false, false},
		{'3', true, true, true, false, false},
		{'4', true, false, false, true, false},
		{'5', true, true, false, true, false},
		{':', true, false, true, false, true},
		{';', true, true, true, false, true},
	} {
		if c.m.Positioned() != c.positioned || c.m.Dry() != c.dry || c.m.Under() != c.under || c.m.Gain() != c.gain || c.m.Loss() != c.loss {
			t.Errorf("mark %q: positioned %v dry %v under %v gain %v loss %v", c.m, c.m.Positioned(), c.m.Dry(), c.m.Under(), c.m.Gain(), c.m.Loss())
		}
	}
}

// A wake's mark carries the sign of the wallet's gain on its basis, so a
// reader can count paper gains and losses (Odean's PGR and PLR) over the
// idle wakes as it does over the logged decisions; a gain of exactly zero
// is neither.
func TestMarkOfGainSign(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		g          float64
		gain, loss bool
	}{
		{0.2, true, false}, {0, false, false}, {-0.05, false, true}, {-0.3, false, true},
	} {
		m := wire.MarkOf(&agenda.Position{Gain: c.g})
		if m.Gain() != c.gain || m.Loss() != c.loss {
			t.Errorf("gain %v: mark %q gain %v loss %v", c.g, m, m.Gain(), m.Loss())
		}
	}
}
