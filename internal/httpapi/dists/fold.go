package dists

import (
	"math"
	"strings"

	"github.com/chrisguiney/cardano-continuum/internal/engine"
	"github.com/chrisguiney/cardano-continuum/internal/eventlog"
	"github.com/chrisguiney/cardano-continuum/internal/market"
	"github.com/chrisguiney/cardano-continuum/internal/profile"
)

// seenIntents bounds the payment intents remembered to skip their
// retries. A retry follows its first attempt within a few TTLs, so a
// window of recent intents is enough.
const seenIntents = 4096

// Fold folds a log's records into samples. The zero value is ready.
type Fold struct {
	hash    []byte
	set     string
	file    *profile.File
	chosen  bool
	actors  roster
	intents intents
	dormant map[uint64]int64
	rates   rates
	samples map[string]*series
	later   later
}

// later is what Build finishes with the store: the samples of actors the
// log never spawned (genesis actors, whose profile only the store names),
// by field then actor, and the humans HumanBorn recorded, so a genesis
// human's household is taken from its identity rows instead.
type later struct {
	orphans map[string]map[uint64]*thinned
	born    map[uint64]bool
}

func (l *later) orphan(field string, id uint64, v float64) {
	if l.orphans == nil {
		l.orphans = map[string]map[uint64]*thinned{}
	}
	if l.orphans[field] == nil {
		l.orphans[field] = map[uint64]*thinned{}
	}
	t := l.orphans[field][id]
	if t == nil {
		t = &thinned{}
		l.orphans[field][id] = t
	}
	t.add(v)
}

// roster is each actor's profile and owner.
type roster struct {
	profile map[uint64]string
	owner   map[uint64]uint64
}

// intents are the recent payment intents, to skip their retries.
type intents struct {
	seen  map[uint64]bool
	order []uint64
}

// rates are ADA/USD and each currency's mid at the last quote.
type rates struct {
	ada  float64
	mids map[string]float64
}

// series is one distribution's samples and what they are.
type series struct {
	meta
	thinned
}

// ProfileHash is the profile hash the log's header carries, nil before it.
func (f *Fold) ProfileHash() []byte { return f.hash }

// Use sets the profile set the run used, named name, in place of the one
// Resolve finds for the header. Call it before Add.
func (f *Fold) Use(name string, file *profile.File) {
	f.set, f.file, f.chosen = name, file, true
}

// Add folds one record; records of other kinds are ignored.
func (f *Fold) Add(r eventlog.Record) error {
	if r.Class == eventlog.Header && r.Kind == eventlog.KindHeader {
		return f.header(r)
	}

	if r.Class != eventlog.Decision {
		return nil
	}

	switch r.Kind {
	case engine.KindSpawned:
		var b engine.Spawned
		if err := eventlog.Decode(r.Body, &b); err != nil {
			return err
		}
		f.actors.spawned(uint64(r.Actor), b)
	case engine.KindSubmitted:
		var b engine.Submitted
		if err := eventlog.Decode(r.Body, &b); err != nil {
			return err
		}
		f.submitted(uint64(r.Actor), b)
	case engine.KindTransition:
		var b engine.Transition
		if err := eventlog.Decode(r.Body, &b); err != nil {
			return err
		}
		f.transition(uint64(r.Actor), int64(r.At), b)
	case engine.KindQuote:
		var b engine.Quote
		if err := eventlog.Decode(r.Body, &b); err != nil {
			return err
		}
		f.quote(b)
	case engine.KindHumanBorn:
		var b engine.HumanBorn
		if err := eventlog.Decode(r.Body, &b); err != nil {
			return err
		}
		f.born(b)
	}
	return nil
}

func (f *Fold) header(r eventlog.Record) error {
	var h eventlog.HeaderBody
	if err := eventlog.Decode(r.Body, &h); err != nil {
		return err
	}

	f.hash = h.ProfileHash
	if f.chosen {
		return nil
	}

	if name, file, ok := Resolve(h.ProfileHash); ok {
		f.set, f.file = name, &file
	}
	return nil
}

func (f *Fold) sample(id string, m meta, v float64) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return
	}

	if f.samples == nil {
		f.samples = map[string]*series{}
	}
	s := f.samples[id]
	if s == nil {
		s = &series{meta: m}
		f.samples[id] = s
	}
	s.add(v)
}

func (ro *roster) spawned(id uint64, b engine.Spawned) {
	if ro.profile == nil {
		ro.profile, ro.owner = map[uint64]string{}, map[uint64]uint64{}
	}
	ro.profile[id] = b.Profile
	if b.Owner != 0 {
		ro.owner[id] = b.Owner
	}
}

// actorSample samples field of actor id's profile, or keeps it for Build
// when the log has not named the profile.
func (f *Fold) actorSample(id uint64, field string, v float64) {
	if p := f.actors.profile[id]; p != "" {
		f.sample(p+"/"+field, fieldMeta[field](p), v)
		return
	}
	f.later.orphan(field, id, v)
}

// submitted samples a payment's first attempt. Only a payment between two
// people draws its size from the profile's amount: a sale pays an
// exchange, a transfer a sibling wallet, and an adversary's traffic and
// every other intent kind size themselves.
func (f *Fold) submitted(id uint64, b engine.Submitted) {
	if b.Kind != "" || b.Attack != "" || f.intents.retry(b.Intent) {
		return
	}

	ro := f.actors
	if strings.HasPrefix(ro.profile[b.To], market.ProfilePrefix) || strings.HasPrefix(ro.profile[id], market.ProfilePrefix) {
		return
	}

	if o := ro.owner[id]; o != 0 && ro.owner[b.To] == o {
		return
	}
	f.actorSample(id, "amount", float64(b.Amount))
}

// retry reports whether intent was seen before, remembering it if not.
func (in *intents) retry(intent uint64) bool {
	if in.seen[intent] {
		return true
	}

	if in.seen == nil {
		in.seen = map[uint64]bool{}
	}
	in.seen[intent] = true
	in.order = append(in.order, intent)
	if len(in.order) > seenIntents {
		delete(in.seen, in.order[0])
		in.order = in.order[1:]
	}
	return false
}

// transition samples a completed dormancy: the seconds from going dormant
// to waking.
func (f *Fold) transition(id uint64, at int64, b engine.Transition) {
	if b.To == "dormant" {
		if f.dormant == nil {
			f.dormant = map[uint64]int64{}
		}
		f.dormant[id] = at
		return
	}

	from, ok := f.dormant[id]
	delete(f.dormant, id)
	if ok && b.From == "dormant" && b.To == "active" {
		f.actorSample(id, "dormancy", float64(at-from)/1000)
	}
}

func (f *Fold) quote(q engine.Quote) {
	if f.rates.ada > 0 && q.ADA > 0 {
		f.sample(logReturnID, logReturnMeta, math.Log(q.ADA/f.rates.ada))
	}
	f.rates.set(q)
}

func (ra *rates) set(q engine.Quote) {
	ra.ada = q.ADA
	if ra.mids == nil {
		ra.mids = map[string]float64{}
	}
	for _, m := range q.Mids {
		ra.mids[m.Currency] = m.Mid
	}
}

// usd is the US dollars one unit of currency c buys: from the last quote's
// mids (currency per ADA) against ADA/USD, else file's starting rate, else
// 0 for unknown.
func (ra *rates) usd(c string, file *profile.File) float64 {
	if c == "USD" {
		return 1
	}

	if m := ra.mids[c]; m > 0 && ra.ada > 0 {
		return ra.ada / m
	}
	if file != nil && file.Markets != nil {
		for _, cur := range file.Markets.Currencies {
			if cur.Code == c {
				return cur.USD
			}
		}
	}
	return 0
}

func (f *Fold) born(b engine.HumanBorn) {
	if f.later.born == nil {
		f.later.born = map[uint64]bool{}
	}
	f.later.born[b.Human] = true
	var m *money
	if h := b.Money; h != nil {
		m = &money{income: h.Income, fiat: h.Fiat, ratio: h.Ratio, share: h.Share}
	}
	household(b.Tier, b.Spread, m, f.rates.usd(b.Currency, f.file), f.sample)
}

// money is a human's drawn household: pay and starting fiat in cents of
// its currency, bills over pay and the share invested.
type money struct {
	income, fiat int64
	ratio, share float64
}

// household samples a human's draws through add; m is nil without a
// market, and usd converts its currency to dollars, 0 when unknown.
func household(tier string, spread float64, m *money, usd float64, add func(string, meta, float64)) {
	add(spreadID, spreadMeta, spread)
	if m == nil {
		return
	}

	add(tierID(tier, "expenses"), expensesMeta(tier), m.ratio)
	add(investID, investMeta, m.share)
	if usd > 0 {
		add(tierID(tier, "income"), incomeMeta(tier), float64(m.income)/100*usd)
		add(tierID(tier, "fiat"), fiatMeta(tier), float64(m.fiat)/100*usd)
	}
}
