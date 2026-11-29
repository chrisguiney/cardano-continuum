package engine

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"fmt"
	"math"
	"slices"
	"testing"

	"github.com/chrisguiney/cardano-continuum/internal/agenda"
	"github.com/chrisguiney/cardano-continuum/internal/eventlog"
	"github.com/chrisguiney/cardano-continuum/internal/market"
	"github.com/chrisguiney/cardano-continuum/internal/population"
	"github.com/chrisguiney/cardano-continuum/internal/profile"
	"github.com/chrisguiney/cardano-continuum/internal/sched"
)

// The determinism tests share the name prefix TestDeterminism so `make
// determinism` can select them.

func countKinds(t testing.TB, r eventlog.Reader) map[string]int {
	t.Helper()
	n := map[string]int{}
	for _, rec := range logRecords(t, r) {
		n[rec.Kind]++
	}
	return n
}

func TestDeterminismSameSeedSameLog(t *testing.T) {
	t.Parallel()
	var logs [][]byte
	for range 2 {
		w := newWorld(t, testConfig(t, 11, 8))
		w.run(180_000, 25, nil)
		logs = append(logs, w.logBytes())
		if k := countKinds(t, w.log); k[KindSubmitted] == 0 || k[KindConfirmed] == 0 || k[KindSpawned] == 0 {
			t.Fatalf("the run does not exercise the engine: %v", k)
		}
	}
	if !bytes.Equal(logs[0], logs[1]) {
		t.Fatal("two runs with one seed wrote different logs")
	}
}

func TestDeterminismSeedSensitivity(t *testing.T) {
	t.Parallel()
	var decisions [2][]eventlog.Record
	for i, seed := range []uint64{1, 2} {
		w := newWorld(t, testConfig(t, seed, 8))
		w.run(150_000, 0, nil)
		for _, r := range logRecords(t, w.log) {
			if r.Class == eventlog.Decision && len(decisions[i]) < 50 {
				decisions[i] = append(decisions[i], r)
			}
		}
	}
	if len(decisions[0]) < 50 || len(decisions[1]) < 50 {
		t.Fatalf("too few decisions: %d, %d", len(decisions[0]), len(decisions[1]))
	}
	for i := range decisions[0] {
		if !sameRecord(decisions[0][i], decisions[1][i]) {
			return
		}
	}
	t.Fatal("seeds 1 and 2 agree on the first 50 decisions")
}

func TestDeterminismReplayReproduces(t *testing.T) {
	t.Parallel()
	w := newWorld(t, testConfig(t, 12, 10))
	w.run(240_000, 0, nil)
	diff, err := (&eventlog.Replayer{New: w.cfg.Factory(), Log: w.log}).Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(diff) > 0 {
		t.Fatalf("replay diverged at %v (%d mismatches)", diff[0], len(diff))
	}
	if n := len(logRecords(t, w.log)); n < 500 {
		t.Fatalf("only %d records", n)
	}
}

// TestDeterminismCrashAtEachStep kills the engine at every crash-hook call of
// a short run, one crash per run, then recovers and finishes. Each run must
// end with the uninterrupted run's log and state, byte for byte.
func TestDeterminismCrashAtEachStep(t *testing.T) {
	t.Parallel()
	const until sched.Time = 70_000
	cfg := testConfig(t, 13, 4)
	ref := newWorld(t, cfg)
	ref.mem = &memStore{log: ref.log}
	hooks := 0
	ref.run(until, 15, func(int) bool { hooks++; return false })
	wantLog, wantState := ref.logBytes(), ref.finalSnapshot()
	t.Logf("%d crash points", hooks)
	if hooks < 50 {
		t.Fatalf("only %d crash points", hooks)
	}
	for at := 1; at <= hooks; at += crashStride {
		t.Run(fmt.Sprintf("hook%d", at), func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, cfg)
			w.mem = &memStore{log: w.log}
			if c := w.run(until, 15, func(n int) bool { return n == at }); c != 1 {
				t.Fatalf("crash at %d: %d crashes", at, c)
			}
			if !bytes.Equal(w.logBytes(), wantLog) {
				t.Fatalf("crash at hook %d of %d: log differs from the uninterrupted run", at, hooks)
			}
			if !bytes.Equal(w.finalSnapshot(), wantState) {
				t.Fatalf("crash at hook %d of %d: state differs from the uninterrupted run", at, hooks)
			}
		})
	}
}

// TestDeterminismValueConserved runs 100 wallets for two epochs and checks
// that the engine's confirmed view accounts for every lovelace of genesis,
// matches the chain, and that the chain itself conserves value.
func TestDeterminismValueConserved(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("long run")
	}
	cfg := testConfig(t, 14, 100)
	w := newWorld(t, cfg)
	until := cfg.Slots.EpochStart(2)
	w.run(until, 500, nil)
	p, err := w.start(nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer p.stop(t)
	e := p.r.Engine()
	total := genesisTotal(t, cfg)
	if e.Summary().Supply != total {
		t.Fatalf("engine accounts for %d of %d lovelace", e.Summary().Supply, total)
	}
	if got := w.chain.UnspentLovelace() + w.chain.Fees(); got != total {
		t.Fatalf("chain holds %d of %d lovelace", got, total)
	}
	if want := derive(t, cfg, w.chain); !sameBalances(want, e.pay.Balances()) {
		t.Fatal("engine balances differ from Derive(chain)")
	}
	k := countKinds(t, w.log)
	if k[KindConfirmed] < 100 {
		t.Fatalf("only %d payments confirmed: %v", k[KindConfirmed], k)
	}
	t.Logf("2 epochs, 100 wallets: %v", k)
}

// BenchmarkFakeRun1000 runs 1000 wallets on the fake chain for one epoch and
// reports log records per second, startup included.
func BenchmarkFakeRun1000(b *testing.B) {
	cfg := testConfig(b, 15, 1000)
	var recs uint64
	for b.Loop() {
		w := newWorld(b, cfg)
		r, err := Start(context.Background(), cfg, Deps{Clock: w.clock, Log: w.log, Node: w.node, Pacer: w.node})
		if err != nil {
			b.Fatal(err)
		}
		if err := r.Run(context.Background(), cfg.Slots.EpochStart(1)); err != nil {
			b.Fatal(err)
		}
		recs += w.log.LastSeq()
	}
	b.ReportMetric(float64(recs)/b.Elapsed().Seconds(), "events/s")
}

// TestDeterminismSnapshotBytes: two engines built independently from the
// same log encode the same snapshot bytes, and a restored engine encodes
// them again. Map order, float formatting or pointer identity leaking into
// the encoding shows up here as a difference.
func TestDeterminismSnapshotBytes(t *testing.T) {
	t.Parallel()
	cfg := testConfig(t, 14, 6)
	var snaps [][]byte
	for range 2 {
		w := newWorld(t, cfg)
		w.run(90_000, 15, nil)
		snaps = append(snaps, w.finalSnapshot())
	}
	if !bytes.Equal(snaps[0], snaps[1]) {
		t.Fatalf("independent builds encode %d and %d bytes, not the same", len(snaps[0]), len(snaps[1]))
	}

	r, err := Restore(cfg, snaps[0])
	if err != nil {
		t.Fatal(err)
	}
	again, err := r.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(again, snaps[0]) {
		t.Fatal("a restored engine encodes a different snapshot")
	}
}

// TestDeterminismSnapshotSections: the snapshot is one section per
// component, in load order.
func TestDeterminismSnapshotSections(t *testing.T) {
	t.Parallel()
	w := newWorld(t, testConfig(t, 14, 4))
	w.run(30_000, 0, nil)
	dec := jsontext.NewDecoder(bytes.NewReader(w.finalSnapshot()))
	if _, err := dec.ReadToken(); err != nil {
		t.Fatal(err)
	}
	var keys []string
	for dec.PeekKind() != '}' {
		k, err := dec.ReadToken()
		if err != nil {
			t.Fatal(err)
		}
		keys = append(keys, k.String())
		if err := dec.SkipValue(); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"version", "now", "market", "contracts", "steer", "floor", "cohort", "refill_at", "attack", "pay", "lost", "window"}
	if !slices.Equal(slices.DeleteFunc(slices.Clone(want), func(k string) bool { return !slices.Contains(keys, k) }), keys) {
		t.Fatalf("sections %v, want a subsequence of %v", keys, want)
	}
	for _, k := range []string{"version", "now", "cohort", "pay", "window"} {
		if !slices.Contains(keys, k) {
			t.Fatalf("section %q missing from %v", k, keys)
		}
	}
}

// A markets run quotes the market every QuoteEvery seconds from the path
// the run seed fixes, and stays deterministic through replay and a crash.
func TestDeterminismMarkets(t *testing.T) {
	t.Parallel()
	const until sched.Time = 200_000
	cfg := marketsConfig(t, 21, 8)
	ref := newWorld(t, cfg)
	ref.mem = &memStore{log: ref.log}
	hooks := 0
	ref.run(until, 15, func(int) bool { hooks++; return false })
	want := ref.logBytes()

	var quotes []sched.Time
	for _, q := range replayQuotes(t, cfg, logRecords(t, ref.log)) {
		if len(q.Mids) != len(cfg.Markets.Currencies) || len(q.Venues) < len(cfg.Markets.Exchanges) {
			t.Fatalf("quote at %d: %+v", q.at, q)
		}
		quotes = append(quotes, q.at)
	}
	if !slices.Equal(quotes, []sched.Time{60_000, 120_000, 180_000}) {
		t.Fatalf("quotes at %v, want every 60s", quotes)
	}

	w := newWorld(t, cfg)
	w.mem = &memStore{log: w.log}
	if c := w.run(until, 15, func(n int) bool { return n == hooks/2 }); c != 1 {
		t.Fatalf("%d crashes", c)
	}
	if !bytes.Equal(w.logBytes(), want) {
		t.Fatal("a crash mid-run changes a markets run's log")
	}
	if !bytes.Equal(w.finalSnapshot(), ref.finalSnapshot()) {
		t.Fatal("a crash mid-run changes a markets run's state")
	}
}

// TestDeterminismIdleWakes: an idle decision is logged only within its
// actor's IdleWakes run, every run before the actor's next IntentChosen and
// at the run's end, so each actor's wakes keep their order and none is
// held back once the run is finished.
func TestDeterminismIdleWakes(t *testing.T) {
	t.Parallel()
	const until sched.Time = 200_000
	w := newWorld(t, marketsConfig(t, 21, 8))
	w.run(until, 15, nil)
	w.finish(until)
	last := map[eventlog.ActorID]sched.Time{}
	runs, wakes, marked := 0, 0, 0
	for _, r := range logRecords(t, w.log) {
		switch r.Kind {
		case KindIntentChosen:
			var d agenda.Decision
			if err := eventlog.Decode(r.Body, &d); err != nil {
				t.Fatal(err)
			}
			if d.Intent.Kind == agenda.Idle {
				t.Fatalf("seq %d: an idle IntentChosen", r.Seq)
			}
			if r.At < last[r.Actor] {
				t.Fatalf("seq %d: actor %d decided at %d after an idle wake at %d", r.Seq, r.Actor, r.At, last[r.Actor])
			}
			last[r.Actor] = r.At
		case KindIdleWakes:
			var iw IdleWakes
			if err := eventlog.Decode(r.Body, &iw); err != nil {
				t.Fatal(err)
			}
			at := iw.From
			for _, g := range iw.Gaps {
				at += g
			}
			switch {
			case iw.Count < 1 || iw.Count > MaxIdleWakes || len(iw.Gaps) != iw.Count-1 || (iw.Marks != "" && len(iw.Marks) != iw.Count):
				t.Fatalf("seq %d: %d wakes, %d gaps, %d marks", r.Seq, iw.Count, len(iw.Gaps), len(iw.Marks))
			case at != iw.To || iw.To > r.At || iw.From < last[r.Actor]:
				t.Fatalf("seq %d: wakes %d..%d (gaps end at %d) logged at %d after %d", r.Seq, iw.From, iw.To, at, r.At, last[r.Actor])
			case iw.Last.Intent.Kind != agenda.Idle:
				t.Fatalf("seq %d: last decision %+v", r.Seq, iw.Last)
			}
			last[r.Actor] = iw.To
			runs, wakes = runs+1, wakes+iw.Count
			marked += len(iw.Marks)
		}
	}
	if runs == 0 || wakes <= runs || marked == 0 {
		t.Fatalf("%d idle runs of %d wakes, %d marked: the run does not exercise them", runs, wakes, marked)
	}
	if snap := w.finalSnapshot(); bytes.Contains(snap, []byte(`"idle":`)) {
		t.Fatal("a finished run's snapshot still holds idle wakes")
	}
}

// TestDeterminismMarketsTrades runs 40 market wallets for an epoch: they
// buy ADA through the exchanges' on-chain payouts and sell it back, every
// trade's fiat side settles in a Traded record once its ADA is K deep, and
// the engine still accounts for every lovelace of genesis: fiat never
// touches the chain.
func TestDeterminismMarketsTrades(t *testing.T) {
	t.Parallel()
	cfg := marketsConfig(t, 22, 40)
	w := newWorld(t, cfg)
	until := cfg.Slots.EpochStart(1)
	w.run(until, 200, nil)
	p, err := w.start(nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer p.stop(t)
	e := p.r.Engine()
	if total := genesisTotal(t, cfg); e.Summary().Supply != total {
		t.Fatalf("engine accounts for %d of %d lovelace", e.Summary().Supply, total)
	}
	if got, total := w.chain.UnspentLovelace()+w.chain.Fees(), genesisTotal(t, cfg); got != total {
		t.Fatalf("chain holds %d of %d lovelace", got, total)
	}

	orders := map[uint64]Submitted{}
	sides := map[string]int{}
	for _, rec := range logRecords(t, w.log) {
		switch rec.Kind {
		case KindSubmitted:
			var s Submitted
			if err := eventlog.Decode(rec.Body, &s); err != nil {
				t.Fatal(err)
			}
			if s.Kind == "buy_ada" || s.Kind == "sell_ada" {
				orders[s.Intent] = s
			}
		case KindTraded:
			var tr Traded
			if err := eventlog.Decode(rec.Body, &tr); err != nil {
				t.Fatal(err)
			}
			s, ok := orders[tr.Intent]
			if !ok || tr.Lovelace != s.Amount || !(tr.Fiat > 0) || !(tr.Basis > 0) {
				t.Fatalf("trade %+v of order %+v", tr, s)
			}
			// A buy is the exchange's payment to the wallet, a sale the
			// wallet's to the exchange.
			if wallet := uint64(rec.Actor); (tr.Side == "buy") != (s.To == wallet) {
				t.Fatalf("%s by %d pays %d", tr.Side, wallet, s.To)
			}
			sides[tr.Side]++
		}
	}
	if sides["buy"] == 0 || sides["sell"] == 0 {
		t.Fatalf("trades settled %v, want buys and sells", sides)
	}

	var buy, sell float64
	for _, rec := range logRecords(t, w.log) {
		if rec.Kind != KindPrice {
			continue
		}
		var pr Price
		if err := eventlog.Decode(rec.Body, &pr); err != nil {
			t.Fatal(err)
		}
		buy, sell = buy+pr.Buy, sell+pr.Sell
	}
	if !(buy > 0 && sell > 0) {
		t.Fatalf("price records carry $%.2f bought, $%.2f sold: want the trades' flow", buy, sell)
	}
	replayQuotes(t, cfg, logRecords(t, w.log))
	if n := countKinds(t, w.log)["Finding"]; n > 0 {
		t.Fatalf("the oracle raised %d findings in a markets run", n)
	}
	t.Logf("trades %v of %d orders", sides, len(orders))
}

// A humans run gives every personal wallet an owner, some owners several
// wallets, records the humans born after genesis, and stays deterministic
// through a crash and a snapshot restore, owners included.
func TestDeterminismHumans(t *testing.T) {
	t.Parallel()
	const until sched.Time = 200_000
	cfg := humansConfig(t, 23, 30)
	ref := newWorld(t, cfg)
	ref.mem = &memStore{log: ref.log}
	hooks := 0
	ref.run(until, 15, func(int) bool { hooks++; return false })
	want := ref.logBytes()

	w := newWorld(t, cfg)
	w.mem = &memStore{log: w.log}
	if c := w.run(until, 15, func(n int) bool { return n == hooks/2 }); c != 1 {
		t.Fatalf("%d crashes", c)
	}

	if !bytes.Equal(w.logBytes(), want) {
		t.Fatal("a crash mid-run changes a humans run's log")
	}

	snap := ref.finalSnapshot()
	if !bytes.Equal(w.finalSnapshot(), snap) {
		t.Fatal("a crash mid-run changes a humans run's state")
	}

	r, err := Restore(cfg, snap)
	if err != nil {
		t.Fatal(err)
	}

	again, err := r.Snapshot()
	if err != nil || !bytes.Equal(again, snap) {
		t.Fatalf("a restored humans engine encodes a different snapshot (%v)", err)
	}

	owners := map[population.HumanID]int{}
	for _, id := range r.co.IDs() {
		a, _ := r.co.Get(id)
		if a.Kind == profile.Wallet && a.Owner != 0 && r.co.People.Get(a.Owner) == nil {
			t.Fatalf("wallet %d names owner %d, which does not exist", id, a.Owner)
		}

		if a.Owner != 0 {
			owners[a.Owner]++
		}

		if h := r.co.People.Of(id); h != nil && r.co.Rec(id).Trader != h.Trader {
			t.Fatalf("wallet %d does not trade as its owner %d", id, h.ID)
		}
	}

	multi := 0
	for _, n := range owners {
		if n > 1 {
			multi++
		}
	}

	if len(owners) == 0 || multi == 0 {
		t.Fatalf("owners %v: want humans, some with several wallets", owners)
	}

	// Fiat is conserved: what the humans hold is what they started with,
	// plus pay and sales, less bills and purchases.
	var flow int64
	kinds := map[string]int{}
	for _, rec := range logRecords(t, ref.log) {
		kinds[rec.Kind]++
		switch rec.Kind {
		case KindIncome:
			var b Income
			if err := eventlog.Decode(rec.Body, &b); err != nil {
				t.Fatal(err)
			}
			flow += b.Cents
		case KindExpense:
			var b Expense
			if err := eventlog.Decode(rec.Body, &b); err != nil {
				t.Fatal(err)
			}
			flow -= b.Paid
		case KindTraded:
			var b Traded
			if err := eventlog.Decode(rec.Body, &b); err != nil {
				t.Fatal(err)
			}
			if b.Side == "buy" {
				flow -= b.Cents
			} else {
				flow += b.Cents
			}
		}
	}

	if s := r.Summary(); s.Fiat != s.Fiat0+flow || kinds[KindIncome] == 0 || kinds[KindInvested] == 0 {
		t.Fatalf("fiat %d, want start %d + flows %d; records %v", s.Fiat, s.Fiat0, flow, kinds)
	}
}

// quoteAt is a Quote record's body and time.
type quoteAt struct {
	Quote
	// at is the record's time.
	at sched.Time
}

// replayQuotes rebuilds ADA/USD from the log alone, the seed's walk moved
// by each Price record's flow against its depth, and requires every Quote
// record to quote it: the log carries every input the endogenous price
// depends on. A step without a record had neither flow nor a baseline, so
// no depth moves it.
func replayQuotes(t *testing.T, cfg Config, recs []eventlog.Record) []quoteAt {
	t.Helper()
	path := market.New(cfg.Seed, *cfg.Markets)
	px := path.Price()
	step := sched.Time(cfg.Markets.Step * 1000)
	var out []quoteAt

	for _, rec := range recs {
		switch rec.Kind {
		case KindPrice:
			var pr Price
			if err := eventlog.Decode(rec.Body, &pr); err != nil {
				t.Fatal(err)
			}
			at := sched.Time(pr.Step-1) * step
			wallets := int(math.Round(pr.Depth / cfg.Markets.ADA.WalletDepth))
			if pr.Supply == 0 {
				wallets = 0
			}
			// A step with no record had no flow and no supply: no wallets.
			px.Advance(at, 0)
			px.Want(at, market.Buy, pr.WantBuy)
			px.Want(at, market.Sell, pr.WantSell-pr.Forced)
			px.Want(at, market.Forced, pr.Forced)
			if px.Advance(at+step, wallets); path.ADA(at+step) != pr.ADA {
				t.Fatalf("price record %+v, replayed %v", pr, path.ADA(at+step))
			}
		case KindQuote:
			var q Quote
			if err := eventlog.Decode(rec.Body, &q); err != nil {
				t.Fatal(err)
			}
			if px.Advance(rec.At, 0); q.ADA != path.ADA(rec.At) {
				t.Fatalf("quote at %d: ADA %v, replayed %v", rec.At, q.ADA, path.ADA(rec.At))
			}
			out = append(out, quoteAt{Quote: q, at: rec.At})
		}
	}
	return out
}
