package history

import (
	"testing"

	"github.com/chrisguiney/cardano-continuum/internal/engine"
	"github.com/chrisguiney/cardano-continuum/internal/eventlog"
	"github.com/chrisguiney/cardano-continuum/internal/sched"
)

func rec(t *testing.T, seq uint64, at int64, actor uint64, kind string, body any) eventlog.Record {
	t.Helper()
	b, err := eventlog.Encode(body)
	if err != nil {
		t.Fatal(err)
	}
	return eventlog.Record{Seq: seq, At: sched.Time(at), Class: eventlog.Decision, Actor: eventlog.ActorID(actor), Kind: kind, Body: b}
}

func apply(t *testing.T, f *Fold, rs ...eventlog.Record) {
	t.Helper()
	for _, r := range rs {
		if err := f.Add(r); err != nil {
			t.Fatal(err)
		}
	}
}

func last(v SeriesView) int64 {
	if len(v.Points) == 0 {
		return 0
	}
	return v.Points[len(v.Points)-1][1]
}

func TestFoldNetsConfirmedPaymentsOnly(t *testing.T) {
	f := NewFold()
	apply(t, f,
		rec(t, 1, 10, 7, engine.KindSubmitted, engine.Submitted{Intent: 1, ID: engine.TxID{1}, To: 8, Amount: 1000, Fee: 50, Kind: "send"}),
		// A retry with its own fee: the confirmed attempt's fee is the one paid.
		rec(t, 2, 20, 7, engine.KindSubmitted, engine.Submitted{Intent: 1, ID: engine.TxID{2}, To: 8, Amount: 1000, Fee: 60, Kind: "send"}),
		rec(t, 3, 30, 7, engine.KindConfirmed, engine.Confirmed{Intent: 1, ID: engine.TxID{2}}),
		// Released: nothing moves.
		rec(t, 4, 40, 7, engine.KindSubmitted, engine.Submitted{Intent: 2, ID: engine.TxID{3}, To: 8, Amount: 5, Fee: 1}),
		rec(t, 5, 50, 7, engine.KindReleased, engine.Released{Intent: 2, Why: "expired"}),
		// A delegation pays only its fee.
		rec(t, 6, 60, 8, engine.KindSubmitted, engine.Submitted{Intent: 3, ID: engine.TxID{4}, To: 99, Amount: 77, Fee: 40, Kind: "delegate"}),
		rec(t, 7, 70, 8, engine.KindConfirmed, engine.Confirmed{Intent: 3, ID: engine.TxID{4}}),
		// Lovelace paid to an address nobody holds never reaches the payee.
		rec(t, 8, 80, 7, engine.KindSubmitted, engine.Submitted{Intent: 4, ID: engine.TxID{5}, To: 8, Amount: 300, Fee: 10, Kind: "transfer"}),
		rec(t, 9, 90, 7, engine.KindConfirmed, engine.Confirmed{Intent: 4, ID: engine.TxID{5}, Lost: 300}),
		rec(t, 10, 100, 1, engine.KindRefill, engine.Refill{Intent: 5, ID: engine.TxID{6}, To: []uint64{7, 8}, Amounts: []uint64{2000, 3000}, Fee: 20}),
		rec(t, 11, 110, 1, engine.KindConfirmed, engine.Confirmed{Intent: 5, ID: engine.TxID{6}}),
	)
	if got, want := last(f.Wallet(7)), int64(-1060-310+2000); got != want {
		t.Fatalf("payer net %d, want %d", got, want)
	}
	if got, want := last(f.Wallet(8)), int64(1000-40+3000); got != want {
		t.Fatalf("payee net %d, want %d", got, want)
	}
	if got, want := last(f.Wallet(1)), int64(-5020); got != want {
		t.Fatalf("faucet net %d, want %d", got, want)
	}
	if n := len(f.Wallet(42).Points); n != 0 {
		t.Fatalf("unknown wallet has %d points", n)
	}
	if n := len(f.pending); n != 0 {
		t.Fatalf("%d intents left pending after each ended", n)
	}
}

func TestFoldCountsBirthsDeathsAndDecisions(t *testing.T) {
	f := NewFold()
	states := map[string]int{}
	for _, r := range []eventlog.Record{
		rec(t, 1, 10, 7, engine.KindSpawned, engine.Spawned{Profile: "holder"}),
		rec(t, 2, 20, 7, engine.KindTransition, engine.Transition{From: "born", To: "active"}),
		rec(t, 3, 30, 7, engine.KindTransition, engine.Transition{From: "active", To: "abandoned"}),
		rec(t, 4, 40, 0, engine.KindQuote, engine.Quote{ADA: 1}),
	} {
		f.Tick(int64(r.At), states)
		apply(t, f, r)
	}
	f.Intent(7, "send", 1)
	f.Intent(7, "send", 1)
	f.Intent(7, "vote", 1)
	f.Intent(7, "idle", 40)
	v := f.Population(states)
	if len(v.Points) != 1 || v.Points[0].Births != 1 || v.Points[0].Deaths != 1 {
		t.Fatalf("population %+v, want one birth and one death", v)
	}
	m := f.Mix(func(uint64) string { return "holder" })
	if len(m.Profiles) != 1 {
		t.Fatalf("mix %+v, want one profile; actor 0's records belong to no actor", m)
	}
	p := m.Profiles[0]
	if p.Profile != "holder" || p.Actors != 1 || p.Kinds[engine.KindTransition] != 2 || p.Kinds[engine.KindSpawned] != 1 {
		t.Fatalf("profile mix %+v", p)
	}
	if p.Intents["send"] != 2 || p.Intents["vote"] != 1 || p.Intents["idle"] != 40 {
		t.Fatalf("intent mix %+v", p.Intents)
	}
}
