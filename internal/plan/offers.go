package plan

import (
	"slices"

	"github.com/chrisguiney/cardano-continuum/internal/population"
)

// offers memoizes Available per actor. An exchange venue's availability is
// read on every wallet wake, far more often than the ledger changes, and
// computing it walks the venue's outputs and unfinished payouts.
//
// An entry is valid only for the generation it was computed in. Ledger.next
// is the one way a step reaches the state it changes, and it starts a new
// generation, so no entry outlives the state it describes.
type offers struct {
	gen uint64
	// by holds the last offer per actor and options, which a caller keeps
	// fixed per actor, so it is bounded by the population.
	by map[offerKey]offer
}

type offerKey struct {
	a population.ActorID
	o Opts
}

type offer struct {
	gen uint64
	id  IntentID
	out []Utxo
}

func newOffers() offers { return offers{by: map[offerKey]offer{}} }

// step starts a new generation, invalidating every entry.
func (f *offers) step() { f.gen++ }

// get returns a copy of what compute offers actor a for intent id under o,
// computing it only when this generation has no entry for (a, id, o).
func (f *offers) get(a population.ActorID, id IntentID, o Opts, compute func() []Utxo) []Utxo {
	k := offerKey{a, o}
	e, ok := f.by[k]
	if !ok || e.gen != f.gen || e.id != id {
		e = offer{gen: f.gen, id: id, out: compute()}
		f.by[k] = e
	}
	return slices.Clone(e.out)
}
