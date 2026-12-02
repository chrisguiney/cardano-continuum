package dists

import (
	"maps"
	"math"
	"slices"

	"github.com/chrisguiney/cardano-continuum/internal/profile"
	"github.com/chrisguiney/cardano-continuum/internal/store"
)

// Model is a distribution's family and parameters. Families and their
// parameters: beta (a, b), lognormal (mu, sigma: of the log), pareto
// (xm, alpha: type I), exp (rate), normal (mu, sigma). Two are mixtures
// of their Parts: amount (tail_share; Parts are the lognormal body,
// truncated at the tail's xm, and the pareto tail) and spike (point,
// share: a point mass at point with probability share; Parts is the rest).
type Model struct {
	Family string             `json:"family"`
	Params map[string]float64 `json:"params"`
	Parts  []Model            `json:"parts,omitempty"`
}

// Distribution is one distribution the run samples from. ID is stable
// across runs of a profile set; Profile is the profile, "humans", "market"
// or the population it belongs to; Group what part of the simulation it
// drives (traits, payments, lifecycle, activity, humans, market,
// population); Unit the samples' unit, empty for a pure number. Model is
// nil when the run's profile set is unknown. N counts every sample the
// run drew that the log or store holds; Samples are at most MaxSamples of
// them, evenly spaced in log order (traits: in actor order).
type Distribution struct {
	ID      string    `json:"id"`
	Profile string    `json:"profile"`
	Group   string    `json:"group"`
	Label   string    `json:"label"`
	Unit    string    `json:"unit,omitempty"`
	Note    string    `json:"note,omitempty"`
	Model   *Model    `json:"model"`
	N       int       `json:"n"`
	Samples []float64 `json:"samples"`
}

// View is /api/distributions. ProfileSet names the run's profile set, or
// is empty when the server does not know it.
type View struct {
	ProfileSet    string         `json:"profile_set"`
	Distributions []Distribution `json:"distributions"`
}

// meta is what a distribution is, apart from its model and samples.
type meta struct {
	profile, group, label, unit, note string
}

// entry is a distribution being assembled.
type entry struct {
	id    string
	meta  meta
	model *Model
	s     *thinned
}

// Actors is what Build reads of the store: each actor's identity row and
// profile. A genesis actor has no Spawned record, so the store is the only
// place that names its profile.
type Actors struct {
	Idents   map[uint64]store.Identity
	Profiles map[uint64]string
}

// Build is the page: every distribution of the profile set f uses, with
// the samples f folded and those w holds. Without a known set it lists the
// sampled distributions alone, with no model; with one, a sample the set
// has no model for is not one of its draws (a profile without an amount
// sizes payments as a share of the balance) and is left out. It does not
// change f. An --attack run's set resolves here, from the adversaries w
// names, since the header alone cannot say which attacks ran.
func Build(f *Fold, w Actors) View {
	if f.file == nil && !f.chosen {
		if name, rf, ok := ResolveAttacks(f.hash, attacksOf(w.Profiles)); ok {
			// A shallow copy: Build only reads the fold's maps.
			g := *f
			g.set, g.file = name, &rf
			f = &g
		}
	}
	es := models(f.file)
	at := map[string]int{}
	for i, e := range es {
		at[e.id] = i
	}

	extra := map[string]*series{}
	add := func(id string, m meta, v float64) {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return
		}
		s := extra[id]
		if s == nil {
			s = &series{meta: m}
			extra[id] = s
		}
		s.add(v)
	}
	orphanSamples(f, w, add)
	traitSamples(f, w, add)
	ownerSamples(f, w, add)

	ids := slices.Sorted(maps.Keys(f.samples))
	for id := range extra {
		if f.samples[id] == nil {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	for _, id := range ids {
		if _, ok := at[id]; !ok && f.file != nil {
			continue
		}
		s := combine(f.samples[id], extra[id])
		es = merge(es, at, entry{id: id, meta: s.meta, s: &s.thinned})
	}

	out := View{ProfileSet: f.set, Distributions: make([]Distribution, 0, len(es))}
	for _, e := range es {
		d := Distribution{ID: e.id, Profile: e.meta.profile, Group: e.meta.group, Label: e.meta.label,
			Unit: e.meta.unit, Note: e.meta.note, Model: e.model, Samples: []float64{}}
		if e.s != nil {
			d.N, d.Samples = e.s.n, e.s.values()
		}
		out.Distributions = append(out.Distributions, d)
	}
	return out
}

// combine is a then b in one new series; either may be nil, not both.
func combine(a, b *series) *series {
	out := &series{}
	for _, s := range []*series{a, b} {
		if s == nil {
			continue
		}
		out.meta = s.meta
		out.n += s.n
		out.vals = append(out.vals, s.vals...)
	}
	return out
}

// merge gives the entry with e's id e's samples, or appends e.
func merge(es []entry, at map[string]int, e entry) []entry {
	if i, ok := at[e.id]; ok {
		es[i].s = e.s
		return es
	}
	at[e.id] = len(es)
	return append(es, e)
}

// profileOf is actor id's profile: as the log spawned it, else as the
// store names it, else "".
func profileOf(f *Fold, w Actors, id uint64) string {
	if p := f.actors.profile[id]; p != "" {
		return p
	}
	return w.Profiles[id]
}

// orphanSamples adds the samples of actors the log never spawned, under
// the profile the store names; with none they are dropped, having no
// model to stand beside.
func orphanSamples(f *Fold, w Actors, add func(string, meta, float64)) {
	for _, field := range slices.Sorted(maps.Keys(f.later.orphans)) {
		byActor := f.later.orphans[field]
		for _, id := range slices.Sorted(maps.Keys(byActor)) {
			p := profileOf(f, w, id)
			if p == "" {
				continue
			}
			for _, v := range byActor[id].vals {
				add(p+"/"+field, fieldMeta[field](p), v)
			}
		}
	}
}

// ownerSamples adds the households of the humans no HumanBorn recorded,
// the genesis humans, from their wallets' identity rows. They were born
// at time zero, so the currency's starting rate converts their money.
func ownerSamples(f *Fold, w Actors, add func(string, meta, float64)) {
	seen := map[uint64]bool{}
	for _, id := range slices.Sorted(maps.Keys(w.Idents)) {
		o := w.Idents[id].Owner
		if o == nil || seen[o.Human] || f.later.born[o.Human] {
			continue
		}
		seen[o.Human] = true
		var m *money
		usd := 0.0
		if mo := o.Money; mo != nil {
			m = &money{income: mo.Income, fiat: mo.Fiat0, ratio: mo.Ratio, share: mo.Share}
			usd = startUSD(mo.Currency, f)
		}
		household(o.Tier, o.Spread, m, usd, add)
	}
}

// startUSD is the dollars one unit of currency c bought at time zero:
// the profile set's starting rate, else the last quote's.
func startUSD(c string, f *Fold) float64 {
	if c == "USD" {
		return 1
	}
	if f.file != nil && f.file.Markets != nil {
		for _, cur := range f.file.Markets.Currencies {
			if cur.Code == c {
				return cur.USD
			}
		}
	}
	return f.rates.usd(c, nil)
}

// traitNames are the traits in Traits' draw order.
var traitNames = []string{"competence", "patience", "learning_rate", "care", "loss_aversion"}

// traitSamples adds the actors' traits, in actor order. With a profile
// set only the traits it draws are kept; without one, a wallet's
// competence, patience and care, which every wallet draws.
func traitSamples(f *Fold, w Actors, add func(string, meta, float64)) {
	drawn := map[string]bool{}
	for _, e := range models(f.file) {
		if e.meta.group == "traits" {
			drawn[e.id] = true
		}
	}

	for _, id := range slices.Sorted(maps.Keys(w.Idents)) {
		in, p := w.Idents[id], profileOf(f, w, id)
		if p == "" {
			continue
		}
		v := []float64{in.Competence, in.Patience, in.LearningRate, in.Care, in.LossAversion}
		for i, name := range traitNames {
			key := p + "/" + name
			if drawn[key] || (f.file == nil && in.Kind == "wallet" && everyWallet[name]) {
				add(key, traitMeta(p, name), v[i])
			}
		}
	}
}

// everyWallet are the traits every wallet profile draws.
var everyWallet = map[string]bool{"competence": true, "patience": true, "care": true}

func traitDists(t profile.Traits) []profile.Dist {
	return []profile.Dist{t.Competence, t.Patience, t.LearningRate, t.Care, t.LossAversion}
}

// modelOf is d's model; false for a constant, nil or unknown d, which
// has no density to draw.
func modelOf(d profile.Dist) (*Model, bool) {
	switch d := d.(type) {
	case profile.Beta:
		return &Model{Family: "beta", Params: map[string]float64{"a": d.A, "b": d.B}}, true
	case profile.LogNormal:
		return &Model{Family: "lognormal", Params: map[string]float64{"mu": d.Mu, "sigma": d.Sigma}}, true
	case profile.Pareto:
		return &Model{Family: "pareto", Params: map[string]float64{"xm": d.Xm, "alpha": d.Alpha}}, true
	case profile.Exp:
		return &Model{Family: "exp", Params: map[string]float64{"rate": d.Rate}}, true
	case profile.Distr:
		return modelOf(d.Dist)
	}
	return nil, false
}

func amountModel(a profile.Amount) *Model {
	body, _ := modelOf(a.Body)
	if a.Tail == nil {
		return body
	}
	tail, _ := modelOf(*a.Tail)
	return &Model{Family: "amount", Params: map[string]float64{"tail_share": a.TailShare}, Parts: []Model{*body, *tail}}
}

func spikeModel(s profile.Spike) (*Model, bool) {
	rest, ok := modelOf(s.Rest)
	if !ok {
		return nil, false
	}
	if s.Share <= 0 {
		return rest, true
	}
	return &Model{Family: "spike", Params: map[string]float64{"point": s.Point, "share": s.Share}, Parts: []Model{*rest}}, true
}
