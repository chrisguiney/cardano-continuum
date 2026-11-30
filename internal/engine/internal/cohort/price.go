package cohort

import (
	"fmt"

	"github.com/chrisguiney/cardano-continuum/internal/engine/internal/wire"
	"github.com/chrisguiney/cardano-continuum/internal/market"
	"github.com/chrisguiney/cardano-continuum/internal/population"
	"github.com/chrisguiney/cardano-continuum/internal/profile"
	"github.com/chrisguiney/cardano-continuum/internal/sched"
)

// Price is ADA/USD as the engine moves it (market.Price): advanced to
// every event, filled with every submitted trade, logged as Price records
// and snapshotted. Without a market every method does nothing.
type Price struct {
	// px is the market's price; nil when off.
	px *market.Price
	// r is the roster whose active wallets set the book's depth.
	r *Roster
	// emit logs the Price records.
	emit Emitter
}

func newPrice(m *Market, emit Emitter) *Price {
	if !m.On() {
		return &Price{emit: emit}
	}
	return &Price{
		px:   m.path.Price(),
		r:    m.r,
		emit: emit,
	}
}

// Advance moves ADA/USD to at's step, logging a Price record for each
// step with flow or supply; the book is as deep as the active wallets make it
// now. The engine calls it before every event, so whatever reads the market
// at at reads the price quoted for at's step.
func (p *Price) Advance(at sched.Time) {
	if p.px == nil {
		return
	}

	wallets := p.r.census.Count(profile.Wallet, population.Active)
	for _, mv := range p.px.Advance(at, wallets) {
		p.emit.Emit(at, wire.KindPrice, 0, wire.Price{
			Step: mv.Step, ADA: mv.ADA, Fund: mv.Fund, Buy: mv.Buy, Sell: mv.Sell,
			WantBuy: mv.WantBuy, WantSell: mv.WantSell, Forced: mv.Forced, Supply: mv.Supply, Excess: mv.Excess,
			Depth: mv.Depth, Impact: mv.Impact, Pull: mv.Pull,
		})
	}
}

// Fill adds a submitted exchange trade to at's volume: a buy's gross ADA
// (what the wallet bought, the withdrawal fee included), or a sale's.
// Other intents add nothing. What moves the price is Want.
func (p *Price) Fill(at sched.Time, pd *wire.Pending) {
	if p.px == nil || pd.Order == nil {
		return
	}
	buy := pd.Kind == string(profile.IntentBuyADA)
	gross := pd.Amount
	if buy {
		gross += pd.Order.Fee
	}
	p.px.Fill(at, buy, float64(gross)/lovelace)
}

// Want adds an order's wanted lovelace to at's excess demand, filled or
// not: a buy, a sale, or a forced sale.
func (p *Price) Want(at sched.Time, side market.Side, amount uint64) {
	if p.px == nil || amount == 0 {
		return
	}
	p.px.Want(at, side, float64(amount)/lovelace)
}

// Boost is what the market's excitation multiplies the wallets' sale and
// buy scores by at at (market Price.Boost): 1 and 1 without a market or
// an excitation.
func (p *Price) Boost(at sched.Time) (sell, buy float64) {
	if p.px == nil {
		return 1, 1
	}
	return p.px.Boost(at)
}

// Count adds an agenda's chosen trade at at, a buy or a sale, to the
// trades that excite the steps after (market Price.Count).
func (p *Price) Count(at sched.Time, buy bool) {
	if p.px == nil {
		return
	}
	p.px.Count(at, buy)
}

// Expect adds a decision's unexcited chances to sell and to buy to at's
// background (market Price.Expect).
func (p *Price) Expect(at sched.Time, sell, buy float64) {
	if p.px == nil {
		return
	}
	p.px.Expect(at, sell, buy)
}

// Save is ADA/USD's state, the price's snapshot section; nil without a
// market.
func (p *Price) Save() *market.State {
	if p.px == nil {
		return nil
	}
	s := p.px.Save()
	return &s
}

// Load sets ADA/USD's state to a snapshot's.
func (p *Price) Load(s *market.State) error {
	switch {
	case p.px == nil && s == nil:
		return nil
	case p.px == nil || s == nil:
		return fmt.Errorf("engine: snapshot has price state %v, run has a market %v", s != nil, p.px != nil)
	}
	return p.px.Load(*s)
}
