package history

import (
	"maps"
	"slices"

	"github.com/chrisguiney/cardano-continuum/internal/engine"
	"github.com/chrisguiney/cardano-continuum/internal/eventlog"
	"github.com/chrisguiney/cardano-continuum/internal/profile"
)

// Bounds and resolution of the series a Fold keeps.
const (
	// StepMs is every series' finest step: one simulated minute.
	StepMs = 60_000
	// CensusCap bounds the population's points.
	CensusCap = 240
	// WalletCap bounds each wallet's points.
	WalletCap = 120
)

// deaths are the lifecycle states an actor does not leave.
var deaths = map[string]bool{"abandoned": true, "retired": true, "expired": true}

// payments are the intent kinds whose Amount moves from the payer to To;
// any other kind's To is a pool, DRep or nobody, and only its fee is paid.
var payments = map[string]bool{
	"": true, string(profile.IntentSend): true, string(profile.IntentTransfer): true,
	string(profile.IntentBuyADA): true, string(profile.IntentSellADA): true,
}

// payment is an unfinished intent: who pays whom, and each attempt's fee.
type payment struct {
	payer   uint64
	to      []uint64
	amounts []uint64
	fees    map[engine.TxID]uint64
}

// Fold folds a log's records into the series.
type Fold struct {
	pending map[uint64]*payment
	net     map[uint64]int64
	wallets map[uint64]*Series
	census  *Census
	mix     map[uint64]*counts
}

// NewFold returns an empty fold.
func NewFold() *Fold {
	return &Fold{
		pending: map[uint64]*payment{}, net: map[uint64]int64{}, wallets: map[uint64]*Series{},
		census: NewCensus(StepMs, CensusCap), mix: map[uint64]*counts{},
	}
}

// Tick moves the population to time at; states are the counts by
// lifecycle state before the record at that time is folded.
func (f *Fold) Tick(at int64, states map[string]int) { f.census.Tick(at, states) }

// Add folds one record; inputs and the kinds no series reads are ignored.
func (f *Fold) Add(r eventlog.Record) error {
	if r.Class != eventlog.Decision {
		return nil
	}
	// Actor 0's records are the engine's and the market's, no actor's.
	if r.Actor != 0 {
		f.counts(uint64(r.Actor)).kinds[r.Kind]++
	}
	switch r.Kind {
	case engine.KindSpawned:
		f.census.Born()
	case engine.KindTransition:
		var t engine.Transition
		if err := eventlog.Decode(r.Body, &t); err != nil {
			return err
		}
		if deaths[t.To] {
			f.census.Died()
		}
	case engine.KindSubmitted:
		var s engine.Submitted
		if err := eventlog.Decode(r.Body, &s); err != nil {
			return err
		}
		p := f.pay(s.Intent, uint64(r.Actor))
		if payments[s.Kind] {
			p.to, p.amounts = []uint64{s.To}, []uint64{s.Amount}
		}
		p.fees[s.ID] = s.Fee
	case engine.KindRefill:
		var s engine.Refill
		if err := eventlog.Decode(r.Body, &s); err != nil {
			return err
		}
		p := f.pay(s.Intent, uint64(r.Actor))
		p.to, p.amounts = s.To, s.Amounts
		p.fees[s.ID] = s.Fee
	case engine.KindConfirmed:
		var c engine.Confirmed
		if err := eventlog.Decode(r.Body, &c); err != nil {
			return err
		}
		f.confirmed(int64(r.At), c)
	case engine.KindReleased:
		var v engine.Released
		if err := eventlog.Decode(r.Body, &v); err != nil {
			return err
		}
		delete(f.pending, v.Intent)
	}
	return nil
}

func (f *Fold) pay(intent, payer uint64) *payment {
	p := f.pending[intent]
	if p == nil {
		p = &payment{payer: payer, fees: map[engine.TxID]uint64{}}
		f.pending[intent] = p
	}
	return p
}

// confirmed moves a confirmed intent's lovelace: the payer pays the
// amounts and the confirmed attempt's fee; each payee receives its amount
// less what went to an address nobody holds.
func (f *Fold) confirmed(at int64, c engine.Confirmed) {
	p := f.pending[c.Intent]
	if p == nil {
		return
	}
	delete(f.pending, c.Intent)
	out := int64(p.fees[c.ID])
	lost := c.Lost
	for i, to := range p.to {
		a := p.amounts[i]
		out += int64(a)
		gone := min(lost, a)
		lost -= gone
		f.move(at, to, int64(a-gone))
	}
	f.move(at, p.payer, -out)
}

func (f *Fold) move(at int64, id uint64, by int64) {
	s := f.wallets[id]
	if s == nil {
		s = NewSeries(StepMs, WalletCap)
		f.wallets[id] = s
	}
	f.net[id] += by
	s.Set(at, f.net[id])
}

// Wallet is the net lovelace confirmed payments and refills have moved
// into one actor's wallet, fees deducted, over time; empty when none has.
func (f *Fold) Wallet(id uint64) SeriesView {
	if s := f.wallets[id]; s != nil {
		return s.View()
	}
	return SeriesView{StepMs: StepMs, Points: [][2]int64{}}
}

// Population is the census, its open step showing states.
func (f *Fold) Population(states map[string]int) CensusView { return f.census.View(states) }

func (f *Fold) counts(id uint64) *counts {
	c := f.mix[id]
	if c == nil {
		c = &counts{kinds: map[string]int{}, intents: map[string]int{}}
		f.mix[id] = c
	}
	return c
}

// Intent counts n choices of an intent kind by an actor's agenda; an
// IdleWakes record stands for n wakes that each chose its last kind.
func (f *Fold) Intent(id uint64, kind string, n int) { f.counts(id).intents[kind] += n }

// Mix totals the actors' decisions by profile; profileOf names each
// actor's profile and must not do I/O.
func (f *Fold) Mix(profileOf func(uint64) string) MixView {
	by := map[string]*ProfileMix{}
	for id, c := range f.mix {
		name := profileOf(id)
		p := by[name]
		if p == nil {
			p = &ProfileMix{Profile: name, Kinds: map[string]int{}, Intents: map[string]int{}}
			by[name] = p
		}
		p.Actors++
		for k, n := range c.kinds {
			p.Kinds[k] += n
		}
		for k, n := range c.intents {
			p.Intents[k] += n
		}
	}
	v := MixView{Profiles: []ProfileMix{}}
	for _, name := range slices.Sorted(maps.Keys(by)) {
		v.Profiles = append(v.Profiles, *by[name])
	}
	return v
}
