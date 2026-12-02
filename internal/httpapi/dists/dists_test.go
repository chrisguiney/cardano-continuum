package dists

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"math"
	"slices"
	"testing"

	"github.com/chrisguiney/cardano-continuum/internal/adversary"
	"github.com/chrisguiney/cardano-continuum/internal/engine"
	"github.com/chrisguiney/cardano-continuum/internal/eventlog"
	"github.com/chrisguiney/cardano-continuum/internal/profile"
	"github.com/chrisguiney/cardano-continuum/internal/sched"
	"github.com/chrisguiney/cardano-continuum/internal/store"
	shipped "github.com/chrisguiney/cardano-continuum/profiles"
)

func rec(t *testing.T, seq uint64, at int64, actor uint64, kind string, body any) eventlog.Record {
	t.Helper()
	b, err := eventlog.Encode(body)
	if err != nil {
		t.Fatal(err)
	}
	return eventlog.Record{Seq: seq, At: sched.Time(at), Class: eventlog.Decision, Kind: kind, Actor: eventlog.ActorID(actor), Body: b}
}

func file(t *testing.T) *profile.File {
	t.Helper()
	const y = `version: 1
profiles:
  - name: w
    kind: wallet
    agenda: hodl
    traits:
      competence: beta(8, 2)
      patience: lognormal(1, 0.5)
      learning_rate: const(0.05)
      care: beta(2, 2)
    budget: 1000000000
    amount:
      body: lognormal(15, 1)
      tail: pareto(xm=1e8, alpha=1.5)
      tail_share: 0.1
    rates:
      base:
        send: 0.1
      activity_tail: 2
    weights:
      send: 1
    hazards:
      dormancy: lognormal(5, 1)
markets:
  quote_every: 60
  ada: {start: 0.5, news_vol: 0.6, noise_vol: 0.5, jump_rate: 3, jump_mean: 0, jump_sd: 0.08}
  currencies:
    - {code: USD, share: 0.5, usd: 1}
    - {code: EUR, share: 0.5, usd: 1.25}
  exchanges:
    - {name: north, spread: 0.004, fee: 500000, float: 50000000000, currencies: [USD, EUR]}
humans:
  spread: beta(2, 2)
  tiers:
    - {name: low, share: 1, wallets: 0.2, income: "lognormal(7.3, 0.35)", expenses: "beta(19, 1)", fiat: "lognormal(5.5, 1)", layoff: 0.04, hire: 0.25, benefit: 0.3}
  invest: {share: "beta(2, 8)", every: 0.5, buffer: 1}
`
	f, err := profile.ParseFile(bytes.NewReader([]byte(y)))
	if err != nil {
		t.Fatal(err)
	}
	return &f
}

// run folds the records of a short run with one payment, one dormancy,
// two quotes and one human.
func run(t *testing.T, name string, pf *profile.File) *Fold {
	t.Helper()
	var f Fold
	if pf != nil {
		f.Use(name, pf)
	}
	for _, r := range []eventlog.Record{
		rec(t, 1, 0, 1, engine.KindSpawned, engine.Spawned{Profile: "w", Owner: 9}),
		rec(t, 2, 0, 2, engine.KindSpawned, engine.Spawned{Profile: "w", Owner: 8}),
		rec(t, 3, 0, 3, engine.KindSpawned, engine.Spawned{Profile: "exchange-north"}),
		rec(t, 4, 0, 4, engine.KindSpawned, engine.Spawned{Profile: "w", Owner: 9}),
		rec(t, 5, 0, 0, engine.KindQuote, engine.Quote{ADA: 0.5, Mids: []engine.Mid{{Currency: "EUR", Mid: 0.25}}}),
		rec(t, 6, 10, 0, engine.KindHumanBorn, engine.HumanBorn{Human: 9, Tier: "low", Currency: "EUR", Spread: 0.3,
			Money: &engine.Household{Income: 10_000, Fiat: 5_000, Ratio: 0.9, Share: 0.2}}),
		rec(t, 7, 20, 1, engine.KindSubmitted, engine.Submitted{Intent: 10, To: 2, Amount: 5_000_000}),
		// A retry of the same payment is not a new draw.
		rec(t, 8, 30, 1, engine.KindSubmitted, engine.Submitted{Intent: 10, To: 2, Amount: 6_000_000}),
		// A sale to an exchange, a transfer to a sibling wallet, a
		// delegation and an attack are not payment-size draws.
		rec(t, 9, 40, 1, engine.KindSubmitted, engine.Submitted{Intent: 11, To: 3, Amount: 7_000_000}),
		rec(t, 10, 40, 1, engine.KindSubmitted, engine.Submitted{Intent: 12, To: 4, Amount: 8_000_000}),
		rec(t, 11, 40, 1, engine.KindSubmitted, engine.Submitted{Intent: 13, To: 5, Amount: 9_000_000, Kind: "delegate"}),
		rec(t, 12, 40, 2, engine.KindSubmitted, engine.Submitted{Intent: 14, To: 1, Amount: 1_000_000, Attack: "cover"}),
		rec(t, 13, 1_000, 1, engine.KindTransition, engine.Transition{From: "active", To: "dormant"}),
		rec(t, 14, 61_000, 1, engine.KindTransition, engine.Transition{From: "dormant", To: "active"}),
		rec(t, 15, 60_000, 0, engine.KindQuote, engine.Quote{ADA: 0.55, Mids: []engine.Mid{{Currency: "EUR", Mid: 0.25}}}),
	} {
		if err := f.Add(r); err != nil {
			t.Fatal(err)
		}
	}
	return &f
}

func byID(v View) map[string]Distribution {
	m := map[string]Distribution{}
	for _, d := range v.Distributions {
		m[d.ID] = d
	}
	return m
}

func near(a, b float64) bool { return math.Abs(a-b) <= 1e-9*math.Max(1, math.Abs(b)) }

func TestBuildSamplesFromRecords(t *testing.T) {
	traits := map[uint64]store.Identity{
		1: {Kind: "wallet", Traits: store.Traits{Competence: 0.7, Care: 0.4, Patience: 3}},
		2: {Kind: "wallet", Traits: store.Traits{Competence: 0.9, Care: 0.6, Patience: 2}},
	}
	v := Build(run(t, "custom", file(t)), Actors{Idents: traits})
	if v.ProfileSet != "custom" {
		t.Fatalf("profile set %q", v.ProfileSet)
	}
	d := byID(v)
	want := map[string][]float64{
		"w/amount":              {5_000_000},
		"w/dormancy":            {60},
		"w/competence":          {0.7, 0.9},
		"w/care":                {0.4, 0.6},
		"w/patience":            {3, 2},
		"humans/spread":         {0.3},
		"humans/low/income":     {200},
		"humans/low/fiat":       {100},
		"humans/low/expenses":   {0.9},
		"humans/invest_share":   {0.2},
		"market/ada/log_return": {math.Log(1.1)},
		"w/activity":            {},
	}
	for id, s := range want {
		got, ok := d[id]
		if !ok {
			t.Errorf("%s missing", id)
			continue
		}
		if got.Samples == nil || len(got.Samples) != len(s) || got.N != len(s) {
			t.Errorf("%s samples %v n %d, want %v", id, got.Samples, got.N, s)
			continue
		}
		for i := range s {
			if !near(got.Samples[i], s[i]) {
				t.Errorf("%s sample %d = %v, want %v", id, i, got.Samples[i], s[i])
			}
		}
		if got.Model == nil {
			t.Errorf("%s has no model", id)
		}
	}
	if _, ok := d["w/learning_rate"]; ok {
		t.Error("a constant is not a distribution")
	}
}

func TestBuildModels(t *testing.T) {
	d := byID(Build(run(t, "custom", file(t)), Actors{}))
	cases := map[string]Model{
		"w/competence": {Family: "beta", Params: map[string]float64{"a": 8, "b": 2}},
		"w/patience":   {Family: "lognormal", Params: map[string]float64{"mu": 1, "sigma": 0.5}},
		"w/activity":   {Family: "pareto", Params: map[string]float64{"xm": 1, "alpha": 2}},
		"w/amount": {Family: "amount", Params: map[string]float64{"tail_share": 0.1}, Parts: []Model{
			{Family: "lognormal", Params: map[string]float64{"mu": 15, "sigma": 1}},
			{Family: "pareto", Params: map[string]float64{"xm": 1e8, "alpha": 1.5}},
		}},
	}
	for id, want := range cases {
		got := d[id].Model
		a, _ := json.Marshal(got)
		b, _ := json.Marshal(want)
		if !bytes.Equal(a, b) {
			t.Errorf("%s model %s, want %s", id, a, b)
		}
	}
	// One quote step of 60 s: the news and noise diffusions' and the jumps' variance.
	m := d["market/ada/log_return"].Model
	dt := 60.0 / 3600
	sd := math.Sqrt((0.6*0.6+0.5*0.5)*dt + 3*dt*0.08*0.08)
	if m == nil || m.Family != "normal" || !near(m.Params["sigma"], sd) || m.Params["mu"] != 0 {
		t.Fatalf("log return model %+v, want normal(0, %v)", m, sd)
	}
	if got := d["humans/low/income"]; got.Unit != "USD" || got.Label == "" || got.Profile != "humans" {
		t.Fatalf("income %+v", got)
	}
}

// A genesis actor has no Spawned record: its profile comes from the
// store, and a genesis human's household from its wallets' identity rows,
// converted at the currency's starting rate.
func TestBuildGenesisActors(t *testing.T) {
	var f Fold
	f.Use("custom", file(t))
	for _, r := range []eventlog.Record{
		rec(t, 1, 20, 7, engine.KindSubmitted, engine.Submitted{Intent: 1, To: 2, Amount: 3_000_000}),
		rec(t, 2, 30, 7, engine.KindTransition, engine.Transition{From: "active", To: "dormant"}),
		rec(t, 3, 5_030, 7, engine.KindTransition, engine.Transition{From: "dormant", To: "active"}),
		rec(t, 4, 40, 0, engine.KindHumanBorn, engine.HumanBorn{Human: 5, Tier: "low", Currency: "USD", Spread: 0.1, Money: &engine.Household{Income: 100}}),
	} {
		if err := f.Add(r); err != nil {
			t.Fatal(err)
		}
	}
	owner := &store.Owner{Human: 4, Tier: "low", Spread: 0.6, Money: &store.Money{Currency: "EUR", Income: 8_000, Fiat0: 4_000, Ratio: 0.8, Share: 0.3}}
	born := &store.Owner{Human: 5, Tier: "low", Spread: 0.1, Money: &store.Money{Currency: "USD", Income: 100}}
	w := Actors{
		Profiles: map[uint64]string{7: "w", 8: "w", 9: "w"},
		Idents: map[uint64]store.Identity{
			7: {Kind: "wallet", Traits: store.Traits{Competence: 0.5}, Owner: owner},
			8: {Kind: "wallet", Traits: store.Traits{Competence: 0.6}, Owner: owner},
			9: {Kind: "wallet", Traits: store.Traits{Competence: 0.7}, Owner: born},
		},
	}
	// Build twice: it must not fold the store's samples into the log's.
	Build(&f, w)
	d := byID(Build(&f, w))
	want := map[string][]float64{
		"w/amount":            {3_000_000},
		"w/dormancy":          {5},
		"w/competence":        {0.5, 0.6, 0.7},
		"humans/spread":       {0.1, 0.6},
		"humans/low/income":   {1, 100},
		"humans/low/fiat":     {0, 50},
		"humans/invest_share": {0, 0.3},
	}
	for id, s := range want {
		got := d[id]
		if got.N != len(s) || !slices.Equal(got.Samples, s) {
			t.Errorf("%s samples %v n %d, want %v", id, got.Samples, got.N, s)
		}
	}
}

// Without a profile set the samples still show, with no model.
func TestBuildWithoutProfiles(t *testing.T) {
	v := Build(run(t, "", nil), Actors{})
	d := byID(v)
	if got := d["w/amount"]; got.Model != nil || len(got.Samples) != 1 {
		t.Fatalf("amount %+v", got)
	}
	if _, ok := d["w/activity"]; ok {
		t.Fatal("a distribution with neither model nor samples is listed")
	}
}

func TestBuildEmpty(t *testing.T) {
	v := Build(&Fold{}, Actors{})
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != `{"profile_set":"","distributions":[]}` {
		t.Fatalf("empty view %s", b)
	}
}

// The kept samples span the whole stream evenly, in order, whatever its
// length, and never exceed the cap.
func TestThinning(t *testing.T) {
	for _, n := range []int{0, 1, MaxSamples, MaxSamples + 1, 3*MaxSamples + 7, 10_000} {
		var th thinned
		for i := range n {
			th.add(float64(i))
		}
		got := th.values()
		if th.n != n || len(got) != min(n, MaxSamples) {
			t.Fatalf("n=%d: kept %d, counted %d", n, len(got), th.n)
		}
		if !slices.IsSorted(got) {
			t.Fatalf("n=%d: out of order", n)
		}
		if n > MaxSamples && (got[0] != 0 || got[len(got)-1] < float64(n)*0.9) {
			t.Fatalf("n=%d: kept %v..%v, not the whole stream", n, got[0], got[len(got)-1])
		}
	}
}

// The header names a shipped profile set by its hash.
func TestResolveShipped(t *testing.T) {
	f, err := profile.ParseFile(bytes.NewReader(shipped.M1))
	if err != nil {
		t.Fatal(err)
	}
	h, err := engine.FileHash(f)
	if err != nil {
		t.Fatal(err)
	}
	name, got, ok := Resolve(h[:])
	if !ok || name != "m1" || len(got.Profiles) != len(f.Profiles) {
		t.Fatalf("resolve m1: %q %v", name, ok)
	}
	if _, _, ok := Resolve(make([]byte, 32)); ok {
		t.Fatal("resolved an unknown hash")
	}

	var fold Fold
	body, _ := eventlog.Encode(eventlog.HeaderBody{ProfileHash: h[:]})
	if err := fold.Add(eventlog.Record{Seq: 1, Class: eventlog.Header, Kind: eventlog.KindHeader, Body: body}); err != nil {
		t.Fatal(err)
	}
	if hex.EncodeToString(fold.ProfileHash()) != hex.EncodeToString(h[:]) {
		t.Fatal("header hash not kept")
	}
}

// An --attack run's header hashes the set with the attacks' profiles added,
// so the set resolves once Build sees which adversaries the run has.
func TestBuildResolvesAttackRun(t *testing.T) {
	f, err := profile.ParseFile(bytes.NewReader(shipped.M1))
	if err != nil {
		t.Fatal(err)
	}
	advs, err := adversary.Profiles("front-run", "sandwich")
	if err != nil {
		t.Fatal(err)
	}
	withAdvs := f
	withAdvs.Profiles = append(slices.Clone(f.Profiles), advs...)
	h, err := engine.FileHash(withAdvs)
	if err != nil {
		t.Fatal(err)
	}

	var fold Fold
	body, _ := eventlog.Encode(eventlog.HeaderBody{ProfileHash: h[:]})
	if err := fold.Add(eventlog.Record{Seq: 1, Class: eventlog.Header, Kind: eventlog.KindHeader, Body: body}); err != nil {
		t.Fatal(err)
	}
	if v := Build(&fold, Actors{}); v.ProfileSet != "" {
		t.Fatalf("resolved %q with no adversaries in sight", v.ProfileSet)
	}
	w := Actors{Profiles: map[uint64]string{900: adversary.ProfileName("front-run"), 901: adversary.ProfileName("sandwich"), 1: "holder"}}
	if v := Build(&fold, w); v.ProfileSet != "m1" {
		t.Fatalf("attack run resolved to %q, want m1", v.ProfileSet)
	}
}

// With a profile set, samples it has no model for are not its draws: a
// profile without an amount sizes payments as a share of the balance.
func TestBuildDropsUnmodelled(t *testing.T) {
	var f Fold
	f.Use("custom", file(t))
	for _, r := range []eventlog.Record{
		rec(t, 1, 0, 1, engine.KindSpawned, engine.Spawned{Profile: "x"}),
		rec(t, 2, 20, 1, engine.KindSubmitted, engine.Submitted{Intent: 1, To: 2, Amount: 3_000_000}),
	} {
		if err := f.Add(r); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok := byID(Build(&f, Actors{}))["x/amount"]; ok {
		t.Fatal("x/amount listed without a model")
	}
}
