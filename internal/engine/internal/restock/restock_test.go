package restock

import (
	"context"
	"iter"
	"maps"
	"math"
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/common"

	"github.com/chrisguiney/cardano-continuum/internal/build"
	"github.com/chrisguiney/cardano-continuum/internal/engine/internal/wire"
	"github.com/chrisguiney/cardano-continuum/internal/keys"
	"github.com/chrisguiney/cardano-continuum/internal/plan"
	"github.com/chrisguiney/cardano-continuum/internal/population"
	"github.com/chrisguiney/cardano-continuum/internal/rng"
	"github.com/chrisguiney/cardano-continuum/internal/sched"
)

const (
	source = population.ActorID(9000)
	ada    = 1_000_000
	// target is each venue's float target: 50,000 ADA.
	target = 50_000 * ada
	// minute is the rounds' interval.
	minute = sched.Time(60_000)
)

type fakeClock struct{ at []sched.Time }

func (c *fakeClock) Restock(at sched.Time) { c.at = append(c.at, at) }

type emitted struct {
	kind  string
	actor population.ActorID
	body  any
}

type fakeJournal struct{ got []emitted }

func (j *fakeJournal) Emit(_ sched.Time, kind string, a population.ActorID, body any) {
	j.got = append(j.got, emitted{kind, a, body})
}

type fakeBook struct {
	pending map[uint64]*wire.Pending
	next    uint64
	held    map[population.ActorID]uint64
}

func (b *fakeBook) Next() uint64    { return b.next + 1 }
func (b *fakeBook) Claim(id uint64) { b.next = id }
func (b *fakeBook) Coins(a population.ActorID, _ plan.IntentID) []wire.Coin {
	return []wire.Coin{{Lovelace: b.held[a]}}
}
func (b *fakeBook) Reserve(context.Context, uint64, population.ActorID, wire.TxID, []wire.Ref, []common.Utxo, uint64) error {
	return nil
}
func (b *fakeBook) Add(p *wire.Pending)               { b.pending[p.ID] = p }
func (b *fakeBook) All() iter.Seq[*wire.Pending]      { return maps.Values(b.pending) }
func (b *fakeBook) Held(id population.ActorID) uint64 { return b.held[id] }

type pickAll struct{}

func (pickAll) Select(avail []wire.Coin, need uint64) []wire.Coin {
	var sum uint64
	for _, c := range avail {
		sum += c.Lovelace
	}
	if sum < need {
		return nil
	}
	return avail
}

type fakeBuilder struct{}

func (fakeBuilder) FanOut(context.Context, keys.Wallet, build.Spend, []build.Output) (build.Built, error) {
	return build.Built{Fee: 170_000}, nil
}

type noUtxos struct{}

func (noUtxos) Utxos(keys.Wallet, []wire.Coin) []common.Utxo { return nil }

type fakeTTL struct{}

func (fakeTTL) TTL(sched.Time, bool, bool) uint64 { return 77 }

// stream is a supply stream of a set total.
type stream struct{ ada float64 }

func (s *stream) Supplied() float64 { return s.ada }

// venues are four exchanges, actors 1 to 4, each with a 50,000 ADA target.
type venues struct{ store *keys.Store }

func (v venues) Venues() []Venue {
	out := make([]Venue, 4)
	for i := range out {
		id := population.ActorID(i + 1)
		out[i] = Venue{Party: Party{Actor: id, Wallet: v.store.Wallet(keys.ActorID(id))}, Target: target}
	}
	return out
}

type rig struct {
	r *Restock
	b *fakeBook
	j *fakeJournal
	s *stream
}

// newRig is a restock of four venues at their targets and a source with a
// million ADA, pulling floats back at 8 an hour every minute.
func newRig(t *testing.T) rig {
	t.Helper()
	store, err := keys.New(rng.Seed{3}, 0)
	if err != nil {
		t.Fatal(err)
	}
	held := map[population.ActorID]uint64{source: 1_000_000 * ada, 1: target, 2: target, 3: target, 4: target}
	g := rig{b: &fakeBook{pending: map[uint64]*wire.Pending{}, held: held}, j: &fakeJournal{}, s: &stream{}}
	g.r = New(Spec{Source: Party{Actor: source, Wallet: store.Faucet()}, Exchanges: 4, Rho: 8, Every: minute, Headroom: 2 * ada, Min: 5 * ada},
		Env{Clock: &fakeClock{}, Journal: g.j, Book: g.b, Selector: pickAll{}, Builder: fakeBuilder{}, Wallets: noUtxos{}, TTL: fakeTTL{}, Supply: g.s, Venues: venues{store}})
	return g
}

// restocks are the Restocked bodies emitted, oldest first.
func (g rig) restocks() []wire.Restocked {
	var out []wire.Restocked
	for _, e := range g.j.got {
		if e.kind == wire.KindRestocked {
			out = append(out, e.body.(wire.Restocked))
		}
	}
	return out
}

// settle finishes every restock in flight.
func (g rig) settle() { clear(g.b.pending) }

// Due is the venue's share of the supply owed plus rho's pull of its float
// toward its target over the interval: 8 an hour for a minute is 2/15 of
// the gap.
func TestDue(t *testing.T) {
	for _, c := range []struct{ owed, held, want float64 }{
		{100, target, 100},
		{0, target - 15_000, 2_000},
		{0, target + 15_000, -2_000},
		{500, target + 15_000, -1_500},
	} {
		if got := Due(c.owed, c.held, target, 8, 1.0/60); math.Abs(got-c.want) > 1e-6 {
			t.Errorf("Due(%v, %v) = %v, want %v", c.owed, c.held, got, c.want)
		}
	}
}

// A round pays each venue at its target its share of the supply accrued
// since its last restock, in one fan-out from the source, and nothing more
// until more accrues.
func TestRoundPaysTheSupplyShare(t *testing.T) {
	g := newRig(t)
	g.s.ada = 400
	if err := g.r.Round(context.Background(), minute); err != nil {
		t.Fatal(err)
	}
	got := g.restocks()
	if len(got) != 1 || got[0].From != uint64(source) || len(got[0].To) != 4 || got[0].Amounts[0] != 100*ada || got[0].Floats[0] != target {
		t.Fatalf("restocks %+v, want one fan-out of 100 ADA to each venue", got)
	}
	g.settle()
	if err := g.r.Round(context.Background(), 2*minute); err != nil {
		t.Fatal(err)
	}
	if n := len(g.restocks()); n != 1 {
		t.Fatalf("%d restocks after a round with nothing accrued, want the one", n)
	}
}

// A float swollen past its target pays the excess's pull back to the
// source in a transaction of its own; a drained one is topped up.
func TestRoundPullsFloatsToTarget(t *testing.T) {
	g := newRig(t)
	g.b.held[1], g.b.held[2] = target+15_000*ada, target-15_000*ada
	if err := g.r.Round(context.Background(), minute); err != nil {
		t.Fatal(err)
	}
	got := g.restocks()
	if len(got) != 2 {
		t.Fatalf("restocks %+v, want a return and a top-up", got)
	}
	back, in := got[0], got[1]
	if back.From != 1 || back.To[0] != uint64(source) || back.Amounts[0] != 2_000*ada {
		t.Fatalf("return %+v, want 2,000 ADA from venue 1 to the source", back)
	}
	if in.From != uint64(source) || len(in.To) != 1 || in.To[0] != 2 || in.Amounts[0] != 2_000*ada {
		t.Fatalf("top-up %+v, want 2,000 ADA from the source to venue 2", in)
	}
}

// A round waits while a restock is in flight, and the next pays what the
// skipped one owed.
func TestRoundWaitsForOneInFlight(t *testing.T) {
	g := newRig(t)
	g.b.pending[99] = &wire.Pending{ID: 99, Actor: uint64(source), Refill: true, Restock: true}
	g.s.ada = 400
	if err := g.r.Round(context.Background(), minute); err != nil {
		t.Fatal(err)
	}
	if n := len(g.restocks()); n != 0 {
		t.Fatalf("%d restocks with one in flight", n)
	}
	g.settle()
	g.s.ada = 800
	if err := g.r.Round(context.Background(), 2*minute); err != nil {
		t.Fatal(err)
	}
	if got := g.restocks(); len(got) != 1 || got[0].Amounts[0] != 200*ada {
		t.Fatalf("restocks %+v, want each venue paid both rounds' 200 ADA", got)
	}
}

// A snapshot round-trips, and one for another number of venues or with an
// amount that is not a number is refused.
func TestSaveLoad(t *testing.T) {
	g := newRig(t)
	g.s.ada = 400
	if err := g.r.Round(context.Background(), minute); err != nil {
		t.Fatal(err)
	}
	h := newRig(t)
	if err := h.r.Load(g.r.Save()); err != nil {
		t.Fatal(err)
	}
	if h.r.Save().At != 2*minute || h.r.Save().Delivered[3] != 100*ada {
		t.Fatalf("loaded %+v", h.r.Save())
	}
	if err := h.r.Load(wire.Stock{Delivered: make([]float64, 3)}); err == nil {
		t.Fatal("loaded three venues into four")
	}
	if err := h.r.Load(wire.Stock{Delivered: []float64{0, 0, math.NaN(), 0}}); err == nil {
		t.Fatal("loaded a delivered amount that is not a number")
	}
}
