package intent

import (
	"iter"
	"math/rand/v2"
	"testing"

	"github.com/chrisguiney/cardano-continuum/internal/agenda"
	"github.com/chrisguiney/cardano-continuum/internal/build"
	"github.com/chrisguiney/cardano-continuum/internal/chain"
	"github.com/chrisguiney/cardano-continuum/internal/engine/internal/wire"
	"github.com/chrisguiney/cardano-continuum/internal/eventlog"
	"github.com/chrisguiney/cardano-continuum/internal/keys"
	"github.com/chrisguiney/cardano-continuum/internal/plan"
	"github.com/chrisguiney/cardano-continuum/internal/population"
	"github.com/chrisguiney/cardano-continuum/internal/profile"
	"github.com/chrisguiney/cardano-continuum/internal/rng"
	"github.com/chrisguiney/cardano-continuum/internal/sched"
)

// viewChain serves a govChain's view as the intent's Chain.
type viewChain struct {
	// g is the chain whose view is served.
	g *govChain
}

func (c viewChain) View() *chain.View        { return c.g.view }
func (c viewChain) Tip() eventlog.ChainPoint { return eventlog.ChainPoint{} }
func (c viewChain) Book() *chain.Book        { return nil }

// flight holds the unfinished intents.
type flight struct {
	// pending are the unfinished intents.
	pending []*wire.Pending
}

func (f flight) Has(id population.ActorID, kind string) bool {
	for _, p := range f.pending {
		if p.Actor == uint64(id) && p.KindOf() == kind {
			return true
		}
	}
	return false
}

func (f flight) All() iter.Seq[*wire.Pending] {
	return func(yield func(*wire.Pending) bool) {
		for _, p := range f.pending {
			if !yield(p) {
				return
			}
		}
	}
}

func (f flight) Of(wire.TxID) (uint64, bool)                         { return 0, false }
func (f flight) Coins(population.ActorID, plan.IntentID) []wire.Coin { return nil }
func (f flight) Spendable(uint64) uint64                             { return 0 }

// wallets is a roster of keystore wallets with no profiles.
type wallets struct {
	Roster
	// store derives the wallets.
	store *keys.Store
}

func (w wallets) Wallet(id population.ActorID) keys.Wallet    { return w.store.Wallet(keys.ActorID(id)) }
func (w wallets) Profile(population.ActorID) *profile.Profile { return nil }

// The view takes a withdrawal out of the reward balance only once a block
// holds it, so an award withdrawal chosen beside one still in the mempool
// withdraws the same balance and the ledger refuses it
// (WithdrawalsNotInRewards): the chooser holds the second back.
func TestWithdrawalWaitsForOneInFlight(t *testing.T) {
	t.Parallel()
	store, err := keys.New(rng.Seed{9}, 0)
	if err != nil {
		t.Fatal(err)
	}

	g := newGovChain(t, 800, 200)
	withdraw := agenda.Intent{Kind: profile.IntentWithdraw}
	actor := population.Actor{ID: 1}
	for _, tc := range []struct {
		name     string
		inFlight []*wire.Pending
		want     bool
	}{
		{"none in flight", nil, true},
		{"another actor's in flight", []*wire.Pending{{Actor: 2, Args: wire.Args{Kind: string(profile.IntentWithdraw)}}}, true},
		{"its own in flight", []*wire.Pending{{Actor: 1, Args: wire.Args{Kind: string(profile.IntentWithdraw), Amount: 5}}}, false},
	} {
		ch := New(Spec{}, Env{
			Chain:  viewChain{g: g},
			Flight: flight{pending: tc.inFlight},
			Roster: wallets{store: store},
		}).Chooser
		p, why := ch.Prepare(0, actor, withdraw, rand.New(rand.NewPCG(1, 2)))
		if got := p != nil; got != tc.want {
			t.Errorf("%s: prepared %t (%q), want %t", tc.name, got, why, tc.want)
		}
	}
}

// floats is a flight whose exchanges each have free lovelace to pay out.
type floats struct {
	flight
	// free is what every actor can spend.
	free uint64
}

func (f floats) Spendable(uint64) uint64 { return f.free }

// budgeted is a roster whose every wallet has a budget.
type budgeted struct {
	wallets
	// budget is each wallet's profile budget.
	budget profile.Lovelace
}

func (b budgeted) Profile(population.ActorID) *profile.Profile {
	return &profile.Profile{Budget: b.budget}
}

// venue is a market with one exchange, actor 7, that quotes every wallet.
type venue struct{}

func (venue) Order(_ sched.Time, w population.ActorID, buy bool, able func(population.ActorID) bool, _ *rand.Rand) (wire.Order, population.ActorID, bool) {
	if able != nil && !able(7) {
		return wire.Order{}, 0, false
	}
	return wire.Order{Wallet: uint64(w), Primary: 1, Fee: 500_000}, 7, true
}

// A buy no exchange can pay is refused, but it is returned with what it
// wanted, so the price hears it; a buy an exchange can pay only in part
// wants the whole of what it drew and is paid what the venue has free.
func TestBuyWantsWhatItDrew(t *testing.T) {
	t.Parallel()
	store, err := keys.New(rng.Seed{9}, 0)
	if err != nil {
		t.Fatal(err)
	}
	buy := agenda.Intent{Kind: profile.IntentBuyADA, Actor: 1}
	const budget = 1_000_000_000
	for _, tc := range []struct {
		name string
		free uint64
		why  bool
	}{{"dry", 0, true}, {"short", MinTrade + FeeHeadroom + 1_000_000, false}, {"wet", 1 << 40, false}} {
		ch := New(Spec{}, Env{
			Flight: floats{free: tc.free},
			Roster: budgeted{wallets: wallets{store: store}, budget: budget},
			Market: venue{},
		}).Chooser
		p, why := ch.Prepare(0, population.Actor{ID: 1}, buy, rand.New(rand.NewPCG(1, 2)))
		if p == nil || (why != "") != tc.why {
			t.Fatalf("%s: prepared %v (%q)", tc.name, p, why)
		}
		if p.Wanted < budget*buyShare || p.Wanted > budget*(buyShare+buySpread) {
			t.Fatalf("%s: wants %d, want a draw of the budget", tc.name, p.Wanted)
		}
		if tc.why {
			continue
		}
		if paid := p.Amount + p.Order.Fee; paid != min(p.Wanted, tc.free-FeeHeadroom) {
			t.Fatalf("%s: pays %d of %d wanted with %d free", tc.name, paid, p.Wanted, tc.free)
		}
	}
}

// A sale sells 5-30% of the spendable balance whatever its gain: the old
// switch to 50-100% under water is gone. A panic sale sells PanicShare of
// what is spendable above the fee headroom.
func TestSaleSizeIgnoresTheGainAndPanicSellsHalf(t *testing.T) {
	t.Parallel()
	store, err := keys.New(rng.Seed{9}, 0)
	if err != nil {
		t.Fatal(err)
	}
	const bal = 1_000_000_000
	for _, gain := range []float64{0.3, -0.05, -0.5} {
		ch := New(Spec{Builder: build.New(build.Params{CoinsPerUtxoByte: 4310})}, Env{
			Flight: floats{free: bal},
			Roster: budgeted{wallets: wallets{store: store}, budget: bal},
			Market: sale{gain: gain},
		}).Chooser
		for i := range uint64(200) {
			in := agenda.Intent{Kind: profile.IntentSellADA, Actor: 1}
			p, why := ch.Prepare(0, population.Actor{ID: 1}, in, rand.New(rand.NewPCG(i, 3)))
			if why != "" || p.Amount < bal*minFraction || p.Amount > bal*(minFraction+fracSpread) {
				t.Fatalf("gain %v: sells %d of %d (%q), want 5-30%%", gain, p.Amount, bal, why)
			}
			in.Panic = true
			p, why = ch.Prepare(0, population.Actor{ID: 1}, in, rand.New(rand.NewPCG(i, 3)))
			if want := uint64(float64(bal-FeeHeadroom) * PanicShare); why != "" || p.Amount != want {
				t.Fatalf("gain %v: a panic sells %d (%q), want %d", gain, p.Amount, why, want)
			}
		}
	}
}

// sale is venue quoting every order at a wallet gain.
type sale struct{ gain float64 }

func (s sale) Order(at sched.Time, w population.ActorID, buy bool, able func(population.ActorID) bool, r *rand.Rand) (wire.Order, population.ActorID, bool) {
	o, x, ok := venue{}.Order(at, w, buy, able, r)
	o.Gain = s.gain
	return o, x, ok
}
