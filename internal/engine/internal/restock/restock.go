// Package restock is the exchanges' supply of ADA from outside the
// population: every Every each exchange is paid its share of the supply
// stream the price accrued since its last restock (market.Price.Supplied),
// plus Rho's pull of its float toward its target, by a real transaction from
// the source (the faucet's wallet: on a devnet the faucet, in a fake run a
// source funded at genesis). A negative restock, a float swollen past its
// target, is the exchange paying ADA back to the source. The amounts are
// Due's.
//
// The supply follows demand: what accrued over an interval is shared by
// the ADA each exchange's wallets wanted to buy over that same interval,
// filled or not (Want, Shares), so a venue the buyers favour is not
// drained while one they pass over swells. The tally spans the restock
// interval rather than the price's smoothing window because it splits
// exactly the supply that interval accrued, and it resets when shared.
//
// The source pays every exchange owed in one fan-out a round, and each
// exchange owing a return pays it in a transaction of its own. A round
// runs only when no restock is in flight: the source's change is not
// spendable until its fan-out settles, and a float with ADA on its way in
// or out would be pulled toward its target twice. What a skipped round
// owes carries to the next.
//
// The composite orders every call. Restock emits Restocked and Skipped,
// and reserves and starts each transaction through Book; the node's answer
// comes back through the faucet's Result, since a restock is a one-shot
// transfer like a refill. The faucet runs the rounds: its wallet pays them.
package restock

import (
	"context"
	"fmt"
	"iter"
	"math"
	"slices"

	"github.com/blinklabs-io/gouroboros/ledger/common"

	"github.com/chrisguiney/cardano-continuum/internal/build"
	"github.com/chrisguiney/cardano-continuum/internal/check"
	"github.com/chrisguiney/cardano-continuum/internal/engine/internal/wire"
	"github.com/chrisguiney/cardano-continuum/internal/keys"
	"github.com/chrisguiney/cardano-continuum/internal/plan"
	"github.com/chrisguiney/cardano-continuum/internal/population"
	"github.com/chrisguiney/cardano-continuum/internal/sched"
)

const (
	restockKind = "restock"
	lovelace    = 1_000_000
	hourMs      = 3_600_000
)

// Clock queues the next round.
type Clock interface {
	Restock(at sched.Time)
}

// Journal is the decision log of the input being handled.
type Journal interface {
	Emit(at sched.Time, kind string, a population.ActorID, body any)
}

// Book is the engine's unfinished intents and the planner's ledger.
type Book interface {
	// Next is the ID the next intent will take; Claim takes it.
	Next() uint64
	Claim(id uint64)
	// Coins are the outputs the intent may spend for the actor.
	Coins(a population.ActorID, id plan.IntentID) []wire.Coin
	// Reserve holds inputs for an intent's first attempt.
	Reserve(ctx context.Context, id uint64, a population.ActorID, tx wire.TxID, inputs []wire.Ref, outs []common.Utxo, ttl uint64) error
	// Add records a started intent.
	Add(p *wire.Pending)
	// All are the unfinished intents.
	All() iter.Seq[*wire.Pending]
	// Held is what the actor's wallet holds, counting the change of its
	// unfinished payments.
	Held(id population.ActorID) uint64
}

// Selector picks a payer's inputs.
type Selector interface {
	Select(avail []wire.Coin, need uint64) []wire.Coin
}

// Builder builds a payer's transaction to one or more outputs.
type Builder interface {
	FanOut(ctx context.Context, w keys.Wallet, sp build.Spend, outs []build.Output) (build.Built, error)
}

// Wallets turns a payer's coins into the outputs the builder spends.
type Wallets interface {
	Utxos(w keys.Wallet, coins []wire.Coin) []common.Utxo
}

// TTL is the transaction time-to-live an attempt at at takes.
type TTL interface {
	TTL(at sched.Time, guarded, script bool) uint64
}

// Venues are the exchanges the source restocks, in exchange order: bound
// once the genesis actors exist.
type Venues interface {
	Venues() []Venue
}

// Supply is the supply stream the price accrues.
type Supply interface {
	// Supplied is the stream's ADA in all, up to the step the engine has
	// reached.
	Supplied() float64
}

// Party is one end of a restock: an actor and its wallet.
type Party struct {
	Actor  population.ActorID
	Wallet keys.Wallet
}

// Venue is one exchange the source restocks.
type Venue struct {
	Party
	// Target is the lovelace its float is pulled toward.
	Target uint64
}

// Spec is what a restock is built from.
type Spec struct {
	// Source pays the restocks and takes the returns.
	Source Party
	// Exchanges is how many venues there are.
	Exchanges int
	// Rho is the pull per hour of each float toward its target.
	Rho float64
	// Every is the milliseconds between rounds.
	Every sched.Time
	// Headroom is what a payer holds back for its fee and change.
	Headroom uint64
	// Min is the smallest transfer worth a transaction; a smaller one
	// carries over.
	Min uint64
}

// Env is what the restock shares with the rest of the engine.
type Env struct {
	Clock    Clock
	Journal  Journal
	Book     Book
	Selector Selector
	Builder  Builder
	Wallets  Wallets
	TTL      TTL
	Supply   Supply
	Venues   Venues
}

// Restock owns the rounds and their schedule.
type Restock struct {
	spec Spec
	env  Env
	s    wire.Stock
}

// New returns a restock that does nothing until Start or Load.
func New(sp Spec, env Env) *Restock {
	return &Restock{spec: sp, env: env, s: wire.Stock{Owed: make([]float64, sp.Exchanges), Wanted: make([]float64, sp.Exchanges)}}
}

// Start queues the first round one interval in.
func (r *Restock) Start() {
	r.s.At = r.spec.Every
	r.env.Clock.Restock(r.s.At)
}

// Save is a copy of the state, the restock's snapshot section.
func (r *Restock) Save() wire.Stock {
	s := r.s
	s.Owed, s.Wanted = slices.Clone(s.Owed), slices.Clone(s.Wanted)
	return s
}

// Load queues the round a snapshot saved.
func (r *Restock) Load(s wire.Stock) error {
	if len(s.Owed) != r.spec.Exchanges || len(s.Wanted) != r.spec.Exchanges {
		return fmt.Errorf("restock: snapshot has %d and %d venues, run has %d", len(s.Owed), len(s.Wanted), r.spec.Exchanges)
	}
	if !finite(s.Split) {
		return fmt.Errorf("restock: snapshot split %v, want a finite amount", s.Split)
	}
	for i := range s.Owed {
		if !finite(s.Owed[i]) || !finite(s.Wanted[i]) {
			return fmt.Errorf("restock: snapshot owes %v and heard %v at venue %d, want finite amounts", s.Owed[i], s.Wanted[i], i)
		}
	}
	r.s = wire.Stock{At: s.At, Split: s.Split, Owed: slices.Clone(s.Owed), Wanted: slices.Clone(s.Wanted)}
	r.env.Clock.Restock(r.s.At)
	return nil
}

// Round runs one round at time at, then schedules the next.
func (r *Restock) Round(ctx context.Context, at sched.Time) error {
	defer func() {
		r.s.At = at + r.spec.Every
		r.env.Clock.Restock(r.s.At)
	}()
	if r.inFlight() {
		return nil
	}
	r.share()
	venues := r.env.Venues.Venues()
	hours := float64(r.spec.Every) / hourMs
	var outs []build.Output
	var to []population.ActorID
	var idx []int
	var floats []uint64
	for i, v := range venues {
		held := r.env.Book.Held(v.Actor)
		amount := Due(r.s.Owed[i], float64(held), float64(v.Target), r.spec.Rho, hours)
		switch {
		case amount >= float64(r.spec.Min):
			outs = append(outs, build.Output{To: v.Wallet.Address(), Amount: uint64(amount)})
			to, idx, floats = append(to, v.Actor), append(idx, i), append(floats, held)
		case -amount >= float64(r.spec.Min):
			back := min(uint64(-amount), held-min(held, r.spec.Headroom))
			if back < r.spec.Min {
				continue
			}
			ok, err := r.pay(ctx, at, v.Party, nil, []build.Output{{To: r.spec.Source.Wallet.Address(), Amount: back}}, []uint64{held})
			if err != nil {
				return err
			}
			if ok {
				r.s.Owed[i] = 0
			}
		}
	}
	if len(outs) == 0 {
		return nil
	}
	ok, err := r.pay(ctx, at, r.spec.Source, to, outs, floats)
	if err != nil || !ok {
		return err
	}
	for _, i := range idx {
		r.s.Owed[i] = 0
	}
	return nil
}

// Want adds a buy's wanted lovelace, filled or not, to the tally of
// exchange x, the order's venue.
func (r *Restock) Want(x int, amount uint64) {
	check.Pre(x >= 0 && x < len(r.s.Wanted), "restock.Restock.Want: the venue is an exchange")
	r.s.Wanted[x] += float64(amount)
}

// share adds to each venue's owed its share of the supply accrued since
// the last, and starts the next interval's tally.
func (r *Restock) share() {
	supplied := r.env.Supply.Supplied()
	for i, part := range Shares((supplied-r.s.Split)*lovelace, r.s.Wanted) {
		r.s.Owed[i] += part
	}
	r.s.Split = supplied
	clear(r.s.Wanted)
}

// Shares splits supply among the venues in proportion to wanted, each
// one's wanted buying, or equally when none wanted any. The parts sum to
// supply.
func Shares(supply float64, wanted []float64) []float64 {
	var sum float64
	for _, w := range wanted {
		sum += w
	}
	out := make([]float64, len(wanted))
	for i, w := range wanted {
		if sum > 0 {
			out[i] = supply * w / sum
		} else {
			out[i] = supply / float64(len(wanted))
		}
	}
	return out
}

// finite reports whether v is a finite, non-negative amount.
func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0 }

// Due is one exchange's restock in lovelace: what its share of the supply
// stream owes it, plus rho's pull of its float held toward target over
// hours. Negative is the exchange paying back. The pull moves ADA between
// the float and the source only, so the price does not hear it.
func Due(owed, held, target, rho, hours float64) float64 {
	return owed + rho*hours*(target-held)
}

// inFlight reports whether a restock is unfinished.
func (r *Restock) inFlight() bool {
	for p := range r.env.Book.All() {
		if p.Restock {
			return true
		}
	}
	return false
}

// pay starts from's transaction of outs: the source's to the venues to,
// or a venue's return to the source (to nil). floats are the
// floats of the venues it moves, before it. It reports whether the
// transaction started.
func (r *Restock) pay(ctx context.Context, at sched.Time, from Party, to []population.ActorID, outs []build.Output, floats []uint64) (bool, error) {
	skip := func(why string) {
		r.env.Journal.Emit(at, wire.KindSkipped, from.Actor, wire.Skipped{Kind: restockKind, Why: why})
	}
	var total uint64
	for _, o := range outs {
		total += o.Amount
	}
	id := r.env.Book.Next()
	coins := r.env.Selector.Select(r.env.Book.Coins(from.Actor, plan.IntentID(id)), total+r.spec.Headroom)
	if coins == nil {
		skip(fmt.Sprintf("actor %d cannot cover %d", from.Actor, total+r.spec.Headroom))
		return false, nil
	}
	inputs := make([]wire.Ref, len(coins))
	for i, c := range coins {
		inputs[i] = c.Ref
	}
	ttl := r.env.TTL.TTL(at, false, false)
	built, err := r.env.Builder.FanOut(ctx, from.Wallet, build.Spend{Inputs: r.env.Wallets.Utxos(from.Wallet, coins), TTL: ttl}, outs)
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		skip("build: " + err.Error())
		return false, nil
	}
	if err := r.env.Book.Reserve(ctx, id, from.Actor, wire.TxID(built.ID), inputs, built.Outputs, ttl); err != nil {
		skip("reserve: " + err.Error())
		return false, nil
	}
	r.env.Book.Claim(id)
	body := wire.Restocked{Intent: id, ID: wire.TxID(built.ID), From: uint64(from.Actor), To: []uint64{uint64(r.spec.Source.Actor)},
		Floats: floats, Fee: built.Fee, TTL: ttl, Inputs: inputs, Tx: built.Tx}
	if to != nil {
		body.To = make([]uint64, len(to))
		for j, id := range to {
			body.To[j] = uint64(id)
		}
	}
	for _, o := range outs {
		body.Amounts = append(body.Amounts, o.Amount)
	}
	r.env.Book.Add(&wire.Pending{ID: id, Actor: uint64(from.Actor), Refill: true, Restock: true,
		Attempt: wire.Attempt{Tx: wire.TxID(built.ID), TTL: ttl, Cbor: built.Tx, Awaiting: true, Txs: []wire.TxID{wire.TxID(built.ID)}}})
	r.env.Journal.Emit(at, wire.KindRestocked, from.Actor, body)
	return true, nil
}
