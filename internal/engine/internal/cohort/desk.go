package cohort

import (
	"math/rand/v2"

	"github.com/chrisguiney/cardano-continuum/internal/agenda"
	"github.com/chrisguiney/cardano-continuum/internal/engine/internal/wire"
	"github.com/chrisguiney/cardano-continuum/internal/market"
	"github.com/chrisguiney/cardano-continuum/internal/population"
	"github.com/chrisguiney/cardano-continuum/internal/profile"
	"github.com/chrisguiney/cardano-continuum/internal/sched"
	"github.com/chrisguiney/cardano-continuum/internal/store"
)

// Desk is the wallets' side of the market: their positions, the orders
// they strike at their venues, and the fiat side of a trade once its ADA
// settles. It shares the Market's paths and exchanges.
type Desk struct {
	// m is the market the desk trades on.
	m *Market
	// money is the owners' fiat, which a settled trade moves.
	money *Money
}

// Position is the wallet's market position at t. It reads the panic
// trigger, the price's fall past the wallet's threshold, and re-arms a
// fired alarm whose refractory time has passed while the trigger is
// clear; a second read at the same step changes nothing.
func (d *Desk) Position(id population.ActorID, t sched.Time) (agenda.Position, bool) {
	st := d.m.r.Rec(id)
	if !d.m.On() || st == nil || st.Trader == nil {
		return agenda.Position{}, false
	}
	tr := st.Trader
	pos := agenda.Position{
		Currency: d.m.Code(tr.Primary),
		Gain:     d.m.path.Mid(tr.Primary, t)/tr.Basis - 1,
		Trend:    d.m.path.Trend(tr.Primary, t),
		Dip:      d.m.path.Price().Dip(t),
	}
	f, ok := d.m.path.Price().Fall(t)
	if !ok {
		return pos, true
	}
	a, _ := d.m.r.Get(id)
	p := d.m.path.Params()
	_, refractory := p.Panic.Steps(p.Step)
	triggered := f.Past(p.Panic.Threshold(tr.Nerve, agenda.Impatience(a.Traits.Patience)))
	tr.Alarm.Rearm(f.Step, triggered, refractory)
	pos.Short, pos.Sigma, pos.Panic = f.Short, f.Sigma, triggered && tr.Alarm.Armed()
	return pos, true
}

// Panicked fires the wallet's alarm: it decided a panic sale at t, filled
// or not, and does not panic again until the alarm re-arms.
func (d *Desk) Panicked(id population.ActorID, t sched.Time) {
	st := d.m.r.Rec(id)
	if !d.m.On() || st == nil || st.Trader == nil {
		return
	}
	if f, ok := d.m.path.Price().Fall(t); ok {
		st.Trader.Alarm.Fire(f.Step)
	}
}

// Mid is ADA's mid rate at t in the wallet's primary currency: what a
// sum of its owner's fiat buys at, before any venue's spread.
func (d *Desk) Mid(id population.ActorID, t sched.Time) (float64, bool) {
	st := d.m.r.Rec(id)
	if !d.m.On() || st == nil || st.Trader == nil {
		return 0, false
	}
	return d.m.path.Mid(st.Trader.Primary, t), true
}

// Order quotes the wallet's buy or sale at its venue (market.Path.Venue)
// and names the exchange's actor. able, if not nil, says which exchange
// actors can fill it. It draws from r.
func (d *Desk) Order(at sched.Time, id population.ActorID, buy bool, able func(population.ActorID) bool, r *rand.Rand) (wire.Order, population.ActorID, bool) {
	pos, ok := d.Position(id, at)
	if !ok {
		return wire.Order{}, 0, false
	}
	tr := d.m.r.Rec(id).Trader
	v, ok := d.m.path.Venue(r, market.Order{Buy: buy, Primary: tr.Primary, Extra: tr.Extra, At: at, Last: tr.Venue, Able: func(x int) bool { return able == nil || able(d.m.venues[x]) }})
	if !ok {
		return wire.Order{}, 0, false
	}
	x := d.m.path.Params().Exchanges[v.Exchange]
	o := wire.Order{
		Wallet:   uint64(id),
		Exchange: x.Name,
		Currency: d.m.Code(v.Currency),
		Rate:     v.Rate,
		Primary:  v.Primary,
		Gain:     pos.Gain,
	}
	if buy {
		o.Fee = x.Fee
	}
	return o, d.m.venues[v.Exchange], true
}

// Dry reports whether no exchange that quotes one of the wallet's
// currencies has at least need lovelace free, as free reports it: the
// wallet's buy has no venue.
func (d *Desk) Dry(id population.ActorID, at sched.Time, free func(population.ActorID) uint64, need uint64) bool {
	tr := d.m.r.Rec(id).Trader
	held := append([]int{tr.Primary}, tr.Extra...)
	for x, v := range d.m.venues {
		if free(v) < need {
			continue
		}
		for _, c := range held {
			if _, _, ok := d.m.path.Quote(x, c, at); ok {
				return false
			}
		}
	}
	return true
}

// Settled settles the fiat side of a trade whose ADA is K deep: a buy
// moves the wallet's basis, a sale realises its gain, and the wallet keeps
// the exchange for next time. It records the trade as a Traded decision.
func (d *Desk) Settled(at sched.Time, p *wire.Pending) {
	o := p.Order
	st := d.m.r.Rec(population.ActorID(o.Wallet))
	if st == nil || st.Trader == nil {
		return
	}
	tr := st.Trader
	t := wire.Traded{Intent: p.ID, Side: "sell", Exchange: o.Exchange, Currency: o.Currency, Lovelace: p.Amount, Rate: o.Rate}
	if p.Kind == string(profile.IntentBuyADA) {
		gross := p.Amount + o.Fee
		t.Side, t.Fee = "buy", o.Fee
		t.Fiat = float64(gross) / lovelace * o.Rate
		held := float64(tr.Units) / lovelace
		tr.Basis = (tr.Basis*held + float64(gross)/lovelace*o.Primary) / (held + float64(p.Amount)/lovelace)
		tr.Units += p.Amount
	} else {
		t.Fiat = float64(p.Amount) / lovelace * o.Rate
		t.Gain = o.Primary/tr.Basis - 1
		tr.Units -= min(tr.Units, p.Amount)
	}
	t.Basis = tr.Basis
	t.Human, t.Cents = d.money.Settled(p)
	tr.Venue = venueOf(d.m.path.Params(), o.Exchange)
	d.m.r.env.Emit.Emit(at, wire.KindTraded, population.ActorID(o.Wallet), t)
}

// restore sets a wallet's basis, units, venue and alarm to a snapshot's.
func (d *Desk) restore(st *Actor, r wire.ActorRec) {
	if st.Trader == nil {
		return
	}
	st.Trader.Basis, st.Trader.Units, st.Trader.Venue = r.Basis, r.Units, venueOf(d.m.path.Params(), r.Venue)
	st.Trader.Alarm = r.Panic
}

// holding is a market wallet's identity row part, nil for other actors.
func (d *Desk) holding(id population.ActorID) *store.Market {
	st := d.m.r.Rec(id)
	if !d.m.On() || st == nil || st.Trader == nil {
		return nil
	}
	tr := st.Trader
	extra := make([]string, len(tr.Extra))
	for i, c := range tr.Extra {
		extra[i] = d.m.Code(c)
	}
	return &store.Market{
		Primary: d.m.Code(tr.Primary),
		Extra:   extra,
		Basis:   tr.Basis,
		Units:   tr.Units,
		Venue:   venueName(d.m.path.Params(), tr.Venue),
	}
}
