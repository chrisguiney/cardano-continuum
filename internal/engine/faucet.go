package engine

import (
	"cmp"
	"context"
	"fmt"

	"github.com/blinklabs-io/gouroboros/ledger/common"

	"github.com/chrisguiney/cardano-continuum/internal/engine/internal/faucet"
	"github.com/chrisguiney/cardano-continuum/internal/engine/internal/intent"
	"github.com/chrisguiney/cardano-continuum/internal/engine/internal/pay"
	"github.com/chrisguiney/cardano-continuum/internal/engine/internal/restock"
	"github.com/chrisguiney/cardano-continuum/internal/engine/internal/wire"
	"github.com/chrisguiney/cardano-continuum/internal/keys"
	"github.com/chrisguiney/cardano-continuum/internal/plan"
	"github.com/chrisguiney/cardano-continuum/internal/population"
	"github.com/chrisguiney/cardano-continuum/internal/sched"
)

// This file routes the faucet component (internal/engine/internal/faucet)
// and its restock of the exchanges (internal/engine/internal/restock) into
// the engine: the planner ledger and the cohort as they read them.

// fakeSupply is the lovelace a fake run's supply source holds at genesis:
// a billion ADA, synthetic, enough for a thousand run hours of the default
// supply stream at a few hundred wallets. A devnet's source is its faucet.
const fakeSupply = 1_000_000_000 * 1_000_000

// sourced reports whether c's run has the faucet's wallet: a devnet's
// faucet, or a market's supply source.
func sourced(c *Config) bool { return c.Faucet > 0 || c.Markets != nil }

// faucetLedger is the planner's ledger and the retry bridge as the faucet
// reaches them.
type faucetLedger struct {
	*pay.Pay
	retry *pay.Retry
}

// Held implements faucet.Book.
func (l faucetLedger) Held(id population.ActorID) uint64 {
	var sum uint64
	for _, u := range l.Reads().Available(id, plan.IntentID(l.Next()), plan.Opts{Chain: true}) {
		sum += u.Lovelace
	}
	return sum
}

// Refusable implements faucet.Book.
func (l faucetLedger) Refusable(r wire.SubmitResult) bool { return pay.Refusable(r.Verdict, r.Resend) }

// Refuse implements faucet.Book.
func (l faucetLedger) Refuse(ctx context.Context, at sched.Time, p *wire.Pending, r wire.SubmitResult) error {
	dead, err := l.Refused(ctx, plan.TxID(p.Tx))
	if err != nil {
		return fmt.Errorf("engine: refuse refill %d: %w", p.ID, err)
	}
	return l.retry.Release(ctx, at, dead, pay.Reason(r))
}

// faucetRoster is the cohort and the ledger's view as the faucet reads the
// wallets it feeds.
type faucetRoster struct{ e *Engine }

// IDs implements faucet.Wallets.
func (r faucetRoster) IDs() []population.ActorID { return r.e.co.IDs() }

// Account implements faucet.Wallets.
func (r faucetRoster) Account(id population.ActorID) (faucet.Account, bool) {
	// An adversary spends its own budget, never the faucet's, and an
	// exchange's float is the restock's.
	if a, _ := r.e.co.Get(id); a.State == population.Abandoned || r.e.adv.Adversary(id) {
		return faucet.Account{}, false
	}
	if _, ok := r.e.co.Market.Exchange(id); ok {
		return faucet.Account{}, false
	}
	st := r.e.co.Rec(id)
	return faucet.Account{Address: st.Wallet.Address(), Budget: uint64(st.Prof.Budget)}, true
}

// Utxos implements faucet.Wallets.
func (r faucetRoster) Utxos(w keys.Wallet, coins []wire.Coin) []common.Utxo {
	return ihooks(r).Utxos(w, coins)
}

// Venues implements restock.Venues: the exchanges' actors and wallets,
// each with its float's target.
func (r faucetRoster) Venues() []restock.Venue {
	m := r.e.co.Market
	supply := m.Path().Params().ADA.Supply
	xs := m.Path().Params().Exchanges
	out := make([]restock.Venue, len(xs))
	for i, x := range xs {
		id := m.Venue(i)
		out[i] = restock.Venue{Party: restock.Party{Actor: id, Wallet: r.e.co.Rec(id).Wallet}, Target: cmp.Or(supply.Target, x.Float)}
	}
	return out
}

// stockWant adds a buy's wanted lovelace to the restock's tally for the
// exchange its order names; an order with no venue names none.
func stockWant(e *Engine, p *wire.Pending, amount uint64) {
	if p.Order == nil {
		return
	}
	for i, x := range e.co.Market.Path().Params().Exchanges {
		if x.Name == p.Order.Exchange {
			e.fc.WantStock(i, amount)
			return
		}
	}
}

// newFaucetFor builds the engine's faucet and its restock and, when the run
// has the faucet's wallet, seats it in the cohort.
func newFaucetFor(e *Engine) (*faucet.Faucet, error) {
	var w keys.Wallet
	if sourced(&e.cfg) {
		var err error
		if w, err = faucetWallet(&e.cfg); err != nil {
			return nil, err
		}
		if err := e.co.BindFaucet(w); err != nil {
			return nil, err
		}
	}
	env := faucet.Env{Clock: evsched{&e.clk}, Journal: &e.jr, Book: faucetLedger{e.pay, e.retry}, Selector: e.sel, Builder: e.builder, Wallets: faucetRoster{e}, TTL: e.in}
	sp := faucet.Spec{Wallet: w, Actor: faucetActor, Slots: e.cfg.Slots, Every: e.cfg.RefillEvery, Headroom: feeHeadroom}
	if m := e.cfg.Markets; m != nil {
		_, _, rho := m.ADA.Supply.Terms()
		sp.Stock = restock.New(
			restock.Spec{Source: restock.Party{Actor: faucetActor, Wallet: w}, Exchanges: len(m.Exchanges), Rho: rho,
				Every: sched.Time(m.ADA.Supply.Every * 1000), Headroom: feeHeadroom, Min: intent.MinTrade},
			restock.Env{Clock: evsched{&e.clk}, Journal: &e.jr, Book: faucetLedger{e.pay, e.retry}, Selector: e.sel, Builder: e.builder,
				Wallets: faucetRoster{e}, TTL: e.in, Supply: e.co.Market.Path().Price(), Venues: faucetRoster{e}})
	}
	return faucet.New(sp, env), nil
}
