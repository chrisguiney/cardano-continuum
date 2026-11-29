package pay

import (
	"context"
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/common"

	"github.com/chrisguiney/cardano-continuum/internal/build"
	"github.com/chrisguiney/cardano-continuum/internal/engine/internal/wire"
	"github.com/chrisguiney/cardano-continuum/internal/plan"
	"github.com/chrisguiney/cardano-continuum/internal/population"
	"github.com/chrisguiney/cardano-continuum/internal/sched"
	"github.com/chrisguiney/cardano-continuum/internal/store"
	"github.com/chrisguiney/cardano-continuum/internal/submit"
)

type noOwners struct{}

func (noOwners) Owner(common.Address) (population.ActorID, bool) { return 0, false }

type noDisk struct{}

func (noDisk) Commit(context.Context, store.Blob) error { return nil }

// marketBuilder builds a trade the way intent.buildTrade does: it records
// the market output it read on p before the attempt is reserved.
type marketBuilder struct {
	// market is the output the build reads as the live market.
	market wire.Ref
	// lovelace is that output's lovelace.
	lovelace uint64
	// why is the skip the build reports; empty builds an attempt.
	why string
	// inputs are the coins the built attempt spends.
	inputs []wire.Ref
}

func (b marketBuilder) Attempt(_ context.Context, _ sched.Time, p *wire.Pending) (build.Built, []wire.Ref, uint64, string, error) {
	ref := b.market
	p.Locked, p.Held = &ref, b.lovelace
	if b.why != "" {
		return build.Built{}, nil, 0, b.why, nil
	}
	return build.Built{ID: common.Blake2b256{9}}, b.inputs, 100, "", nil
}

func (marketBuilder) Submitted(sched.Time, *wire.Pending, build.Built, []wire.Ref) {}

// TestRebuildFailedKeepsHeld: a trade's landed attempt spent market output
// A; after a rollback and re-apply the live market is the attempt's own
// output B, and the rebuild reads B before failing. Settling the landed
// attempt then takes Held back out of the foreign count, so Held must still
// be A's lovelace. With B's, value_not_conserved fired on a devnet run at
// exactly B minus A, the trade's amount.
func TestRebuildFailedKeepsHeld(t *testing.T) {
	t.Parallel()
	landed, own := wire.Ref{Tx: wire.TxID{1}}, wire.Ref{Tx: wire.TxID{2}}
	tests := []struct {
		name string
		b    marketBuilder
	}{
		{"builder skips", marketBuilder{market: own, lovelace: 122_206_212, why: "build: inputs spent"}},
		{"reserve refuses", marketBuilder{market: own, lovelace: 122_206_212, inputs: []wire.Ref{{Tx: wire.TxID{7}}}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pa := New(nil)
			if err := pa.Genesis(plan.Config{K: 2, Owners: noOwners{}, Store: noDisk{}}, nil); err != nil {
				t.Fatal(err)
			}
			rt := NewRetry(Spec{}, pa, Env{Builder: tt.b})
			p := &wire.Pending{ID: 1, Actor: 84, Args: wire.Args{Kind: "trade", Locked: &landed, Held: 118_950_353}}

			ev, err := rt.rebuild(context.Background(), 0, p)
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := ev.(submit.BuildFailed); !ok {
				t.Fatalf("rebuild = %T, want BuildFailed", ev)
			}
			if p.Held != 118_950_353 || p.Locked == nil || *p.Locked != landed {
				t.Fatalf("after a failed rebuild Held = %d, Locked = %v; want the landed attempt's 118950353 at %v", p.Held, p.Locked, landed)
			}
		})
	}
}
