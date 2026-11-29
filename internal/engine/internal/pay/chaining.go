package pay

import (
	"github.com/blinklabs-io/gouroboros/ledger/common"

	"github.com/chrisguiney/cardano-continuum/internal/chain"
	"github.com/chrisguiney/cardano-continuum/internal/plan"
	"github.com/chrisguiney/cardano-continuum/internal/population"
)

// chainDepth bounds how many unfinished payouts deep a chaining actor
// spends change. A written-off attempt takes everything built on its change
// with it, so a refusal or expiry ends at most chainDepth-1 other payouts.
// At the defaults (K 5, a block every 10 slots) a payout settles about six
// blocks after it is sent; 8 lets a venue pay more than once a block over
// that window, while one bad payout cannot cost a whole window's.
const chainDepth = 8

// chaining decides which actors spend the change of their unfinished
// payments, and which outputs of an attempt are that change.
type chaining struct {
	// chains reports the actors that chain; nil is none.
	chains func(population.ActorID) bool
	// owners names who an output belongs to: the ledger's own Owners.
	owners plan.Owners
}

// opts is what the ledger offers a: the change of its unfinished payments
// too when it chains.
func (c chaining) opts(a population.ActorID) plan.Opts {
	if c.chains != nil && c.chains(a) {
		return plan.Opts{Chain: true, MaxDepth: chainDepth}
	}
	return plan.Opts{}
}

// change is a's lovelace-only outputs among outs. A coin not yet in a
// block reaches the builder as lovelace alone (the composite's Utxos), so
// change carrying a token is left for settlement.
func (c chaining) change(a population.ActorID, outs []common.Utxo) []plan.Utxo {
	var out []plan.Utxo
	for _, o := range outs {
		if owner, ok := c.owners.Owner(o.Output.Address()); !ok || owner != a || o.Output.Assets() != nil {
			continue
		}
		out = append(out, plan.Utxo{Ref: chain.RefOf(o.Id), Owner: a, Lovelace: o.Output.Amount().Uint64()})
	}
	return out
}
