package pay

import (
	"bytes"
	"context"
	"math/rand/v2"
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/babbage"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/mary"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"

	"github.com/chrisguiney/cardano-continuum/internal/build"
	"github.com/chrisguiney/cardano-continuum/internal/chain"
	"github.com/chrisguiney/cardano-continuum/internal/engine/internal/wire"
	"github.com/chrisguiney/cardano-continuum/internal/eventlog"
	"github.com/chrisguiney/cardano-continuum/internal/plan"
	"github.com/chrisguiney/cardano-continuum/internal/population"
	"github.com/chrisguiney/cardano-continuum/internal/sched"
)

const (
	venue  population.ActorID = 1
	buyer  population.ActorID = 2
	wallet population.ActorID = 3
	float                     = 50_000_000_000
	paid                      = 10_000_000
)

// addrOwners names the owner of each test address.
type addrOwners map[string]population.ActorID

func (o addrOwners) Owner(a common.Address) (population.ActorID, bool) {
	id, ok := o[a.String()]
	return id, ok
}

func testAddr(t *testing.T, b byte) common.Address {
	t.Helper()
	a, err := common.NewAddressFromBytes(append([]byte{0x60}, bytes.Repeat([]byte{b}, 28)...))
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func output(tx wire.TxID, i uint32, to common.Address, lovelace uint64) common.Utxo {
	o := babbage.BabbageTransactionOutput{OutputAddress: to, OutputAmount: mary.MaryTransactionOutputValue{Amount: lovelace}}
	return common.Utxo{Id: shelley.ShelleyTransactionInput{TxId: common.Blake2b256(tx), OutputIndex: i}, Output: &o}
}

// chainRig is a ledger where venue and wallet each hold one coin of float
// lovelace, and only venue chains.
type chainRig struct {
	pa    *Pay
	addrs map[population.ActorID]common.Address
}

func newChainRig(t *testing.T) chainRig {
	t.Helper()
	r := chainRig{pa: New(func(a population.ActorID) bool { return a == venue }), addrs: map[population.ActorID]common.Address{}}
	owners := addrOwners{}
	for i, a := range []population.ActorID{venue, buyer, wallet} {
		r.addrs[a] = testAddr(t, byte(i+1))
		owners[r.addrs[a].String()] = a
	}
	genesis := []plan.Utxo{
		{Ref: plan.Ref{Tx: plan.TxID{0xA0}}, Owner: venue, Lovelace: float},
		{Ref: plan.Ref{Tx: plan.TxID{0xA1}}, Owner: wallet, Lovelace: float},
	}
	if err := r.pa.Genesis(plan.Config{K: 2, Owners: owners, Store: noDisk{}}, genesis); err != nil {
		t.Fatal(err)
	}
	return r
}

// pay reserves a's payment to buyer of everything a is offered, tx tag,
// with the rest back to a as change, and returns its intent.
func (r chainRig) pay(t *testing.T, a population.ActorID, tag byte) uint64 {
	return r.payTTL(t, a, tag, 1_000)
}

// payTTL is pay with the attempt valid below slot ttl.
func (r chainRig) payTTL(t *testing.T, a population.ActorID, tag byte, ttl uint64) uint64 {
	t.Helper()
	id := r.pa.Next()
	coins := r.pa.Coins(a, plan.IntentID(id))
	if len(coins) == 0 {
		t.Fatalf("actor %d has nothing to pay intent %d with", a, id)
	}
	tx := wire.TxID{tag}
	refs := make([]wire.Ref, len(coins))
	for i, c := range coins {
		refs[i] = c.Ref
	}
	outs := []common.Utxo{output(tx, 0, r.addrs[buyer], paid), output(tx, 1, r.addrs[a], SumCoins(coins)-paid)}
	if err := r.pa.Reserve(context.Background(), id, a, tx, refs, outs, ttl); err != nil {
		t.Fatal(err)
	}
	r.pa.Claim(id)
	return id
}

// TestVenueSpendsUnconfirmedChange: an exchange's float is one coin, and a
// payout reserves all of it. Before its change was offered the venue read
// as dry until the payout was K deep, a minute of a fake run, while it
// held almost its whole float. Other wallets still wait for settlement.
func TestVenueSpendsUnconfirmedChange(t *testing.T) {
	t.Parallel()
	r := newChainRig(t)
	r.pay(t, venue, 0xB1)
	if got, want := r.pa.Spendable(uint64(venue)), uint64(float-paid); got != want {
		t.Fatalf("venue Spendable with one payout in flight = %d, want its change %d", got, want)
	}
	r.pay(t, venue, 0xB2)
	if got, want := r.pa.Spendable(uint64(venue)), uint64(float-2*paid); got != want {
		t.Fatalf("venue Spendable with two chained payouts = %d, want %d", got, want)
	}

	r.pay(t, wallet, 0xC1)
	if got := r.pa.Spendable(uint64(wallet)); got != 0 {
		t.Fatalf("wallet Spendable with a payment in flight = %d, want 0: only venues chain", got)
	}
}

// TestVenueChainDepth: a venue chains at most chainDepth payouts deep, so
// one written-off payout takes at most chainDepth-1 others with it.
func TestVenueChainDepth(t *testing.T) {
	t.Parallel()
	r := newChainRig(t)
	for i := range chainDepth {
		r.pay(t, venue, byte(0xB0+i))
	}
	if got := r.pa.Spendable(uint64(venue)); got != 0 {
		t.Fatalf("venue Spendable at depth %d = %d, want 0", chainDepth, got)
	}
}

type testActors struct{}

func (testActors) Get(id population.ActorID) (population.Actor, bool) {
	return population.Actor{ID: id, Competence: 1}, true
}
func (testActors) Draw(population.Actor, string) *rand.Rand       { return rand.New(rand.NewPCG(1, 2)) }
func (testActors) Known(population.ActorID) bool                  { return true }
func (testActors) Learn(population.ActorID) error                 { return nil }
func (testActors) Frustrate(sched.Time, population.ActorID) error { return nil }

type testJournal struct{ kinds map[uint64][]string }

func (j *testJournal) Emit(_ sched.Time, kind string, _ population.ActorID, body any) {
	if r, ok := body.(wire.Released); ok {
		j.kinds[r.Intent] = append(j.kinds[r.Intent], kind)
	}
}
func (j *testJournal) End(uint64, wire.TxID, bool) {}

type testSched struct{}

func (testSched) Retry(sched.Time, uint64) {}

type testChain struct{}

func (testChain) Confirmed() eventlog.ChainPoint { return eventlog.ChainPoint{} }

// rebuilder builds a venue payout again from whatever the ledger offers.
type rebuilder struct{ r chainRig }

func (b rebuilder) Attempt(_ context.Context, _ sched.Time, p *wire.Pending) (build.Built, []wire.Ref, uint64, string, error) {
	coins := b.r.pa.Coins(population.ActorID(p.Actor), plan.IntentID(p.ID))
	if len(coins) == 0 {
		return build.Built{}, nil, 0, "nothing to spend", nil
	}
	tx := wire.TxID{0xD0, byte(p.ID)}
	refs := make([]wire.Ref, len(coins))
	for i, c := range coins {
		refs[i] = c.Ref
	}
	outs := []common.Utxo{output(tx, 0, b.r.addrs[buyer], paid), output(tx, 1, b.r.addrs[population.ActorID(p.Actor)], SumCoins(coins)-paid)}
	return build.Built{ID: common.Blake2b256(tx), Outputs: outs}, refs, 1_000, "", nil
}

func (rebuilder) Submitted(sched.Time, *wire.Pending, build.Built, []wire.Ref) {}

// TestRefusedParentEndsChainedChild: a refused payout takes the payouts
// built on its change with it (plan.Ledger.Refused). Each child's machine
// must hear its attempt is dead and build again or be released; forgetting
// the attempt alone left the intent unfinished with no attempt, for ever.
func TestRefusedParentEndsChainedChild(t *testing.T) {
	t.Parallel()
	r := newChainRig(t)
	jr := &testJournal{kinds: map[uint64][]string{}}
	rt := NewRetry(Spec{}, r.pa, Env{Actors: testActors{}, Builder: rebuilder{r}, Journal: jr, Sched: testSched{}, Chain: testChain{}})
	parent, child := r.begin(t, rt, 0xB1, 1_000), r.begin(t, rt, 0xB2, 1_000)

	if err := rt.refuse(context.Background(), 0, parent, plan.TxID(parent.Tx), reason{}); err != nil {
		t.Fatal(err)
	}
	checkEnded(t, r, jr, child, wire.TxID{0xB2})
}

// TestExpiredParentEndsChainedChild guards the planner's half: an expired
// payout dooms the payouts built on its change in the same reap, and
// Release hands each to its machine. It passed before venues chained.
func TestExpiredParentEndsChainedChild(t *testing.T) {
	t.Parallel()
	r := newChainRig(t)
	jr := &testJournal{kinds: map[uint64][]string{}}
	rt := NewRetry(Spec{}, r.pa, Env{Actors: testActors{}, Builder: rebuilder{r}, Journal: jr, Sched: testSched{}, Chain: testChain{}})
	r.begin(t, rt, 0xB1, 5)
	child := r.begin(t, rt, 0xB2, 1_000)

	ctx := context.Background()
	var prev common.Blake2b256
	var dead []plan.TxID
	for n := uint64(1); n <= 3; n++ {
		b := chain.Block{Point: chain.Point{Slot: 10 * n, Hash: common.Blake2b256{0xE0, byte(n)}}, Prev: prev, Number: n}
		res, err := r.pa.Advance(ctx, chain.Event{Kind: chain.Forward, Block: b})
		if err != nil {
			t.Fatal(err)
		}
		dead = append(dead, res.Dead...)
		prev = b.Point.Hash
	}
	if len(dead) != 2 {
		t.Fatalf("dead %x, want the expired parent and its child", dead)
	}
	if err := rt.Release(ctx, 30, dead, ""); err != nil {
		t.Fatal(err)
	}
	checkEnded(t, r, jr, child, wire.TxID{0xB2})
}

// begin reserves a venue payout and starts its machine.
func (r chainRig) begin(t *testing.T, rt *Retry, tag byte, ttl uint64) *wire.Pending {
	t.Helper()
	id := r.payTTL(t, venue, tag, ttl)
	p := &wire.Pending{ID: id, Actor: uint64(venue), Args: wire.Args{To: uint64(buyer)}, Attempt: wire.Attempt{Tx: wire.TxID{tag}, TTL: ttl, Txs: []wire.TxID{{tag}}}}
	r.pa.Add(p)
	if err := rt.Begin(p); err != nil {
		t.Fatal(err)
	}
	return p
}

// checkEnded fails unless child's dead attempt old was followed by a new
// attempt in the book or by a Released decision.
func checkEnded(t *testing.T, r chainRig, jr *testJournal, child *wire.Pending, old wire.TxID) {
	t.Helper()
	got := r.pa.Get(child.ID)
	if got == nil {
		if len(jr.kinds[child.ID]) == 0 {
			t.Fatalf("child intent %d dropped without a Released decision", child.ID)
		}
		return
	}
	if len(got.Txs) == 0 || got.Tx == old {
		t.Fatalf("child intent %d after its parent was refused: attempts %x, current %x; want a new attempt or a release", child.ID, got.Txs, got.Tx)
	}
	if _, ok := r.pa.Of(got.Tx); !ok {
		t.Fatalf("child's new attempt %x is not in the book", got.Tx)
	}
}
