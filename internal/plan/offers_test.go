package plan

import (
	"context"
	"slices"
	"testing"

	"github.com/chrisguiney/cardano-continuum/internal/population"
)

// TestAvailableSeesEveryStep reads Available before and after each kind of
// ledger step, so a memoized offer that outlived its state would show. Each
// step changes what is offered, and the scan computes it afresh.
func TestAvailableSeesEveryStep(t *testing.T) {
	for _, inPlace := range []bool{false, true} {
		w := newWorld(t)
		if inPlace {
			cfg := w.cfg()
			cfg.Store = &skipDisk{}
			l, err := New(cfg, w.l.Settled())
			if err != nil {
				t.Fatal(err)
			}
			w.l = l
		}
		a := w.attempt(1, 1, farTTL, g1)
		b := w.attempt(2, 2, farTTL, g3)
		steps := []struct {
			name string
			do   func()
		}{
			{"reserve", func() { w.reserve(1, a) }},
			{"second actor's reserve", func() { w.reserve(2, b) }},
			{"block spending above the settled point", func() { w.block(10, w.txOf(a), foreign(500, g2)) }},
			{"rollback", func() { w.back(1) }},
			{"block again", func() { w.block(10, w.txOf(a), foreign(500, g2)) }},
			{"refused", func() {
				if _, err := w.l.Refused(context.Background(), b.Tx); err != nil {
					t.Fatal(err)
				}
			}},
			{"settle", func() { w.block(20); w.block(30) }},
		}
		for _, s := range steps {
			before := offered(w.l)
			s.do()
			after := offered(w.l)
			if slices.EqualFunc(before, after, slices.Equal) {
				t.Fatalf("inPlace %v, %s: offers unchanged, so the step proves nothing", inPlace, s.name)
			}
			for i, q := range queries {
				if want := refsOf(w.l.st.availableScan(q.a, q.id, q.o)); !slices.Equal(after[i], want) {
					t.Errorf("inPlace %v, after %s: Available(%d, %d, %+v) = %x, want %x", inPlace, s.name, q.a, q.id, q.o, after[i], want)
				}
			}
		}
	}
}

// queries ask with and without chaining: settling a payout changes only
// what an actor that does not chain is offered.
var queries = []struct {
	a  population.ActorID
	id IntentID
	o  Opts
}{{1, 9, Opts{Chain: true}}, {1, 9, Opts{}}, {2, 9, Opts{Chain: true}}}

// offered reads each query twice, so the second read comes from the memo.
func offered(l *Ledger) [][]Ref {
	out := make([][]Ref, len(queries))
	for i, q := range queries {
		l.Available(q.a, q.id, q.o)
		out[i] = refsOf(l.Available(q.a, q.id, q.o))
	}
	return out
}
