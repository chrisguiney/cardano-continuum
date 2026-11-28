package explorer

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/babbage"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
)

// outRec is an unspent output: its CBOR and the address it pays, as raw
// address bytes.
type outRec struct {
	cbor []byte
	addr string
}

// utxoSet is every output the index has seen created and not seen spent,
// with the unspent ones of each address. It grows with the chain's unspent
// set, which the engine's own ledger view also holds.
type utxoSet struct {
	m      map[ref]outRec
	byAddr map[string]map[ref]struct{}
}

func newUtxoSet() *utxoSet {
	return &utxoSet{m: map[ref]outRec{}, byAddr: map[string]map[ref]struct{}{}}
}

func (u *utxoSet) put(r ref, o outRec) {
	u.m[r] = o
	set := u.byAddr[o.addr]
	if set == nil {
		set = map[ref]struct{}{}
		u.byAddr[o.addr] = set
	}
	set[r] = struct{}{}
}

func (u *utxoSet) take(r ref) (outRec, bool) {
	o, ok := u.m[r]
	if !ok {
		return outRec{}, false
	}
	delete(u.m, r)
	if set := u.byAddr[o.addr]; set != nil {
		delete(set, r)
		if len(set) == 0 {
			delete(u.byAddr, o.addr)
		}
	}
	return o, true
}

// at lists the unspent refs at an address in a stable order.
func (u *utxoSet) at(addr string) []ref {
	set := u.byAddr[addr]
	out := make([]ref, 0, len(set))
	for r := range set {
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b ref) int {
		if c := compareHash(a.tx, b.tx); c != 0 {
			return c
		}
		return int(a.idx) - int(b.idx)
	})
	return out
}

// Holding is one address's unspent quantity of an asset.
type Holding struct {
	// Address is the holder, in bech32.
	Address string `json:"address"`
	// Quantity is what its unspent outputs hold of the asset.
	Quantity uint64 `json:"quantity"`
}

// holders sums asset (policy, name) over the first maxScan outputs by
// reference, by address.
func (u *utxoSet) holders(policy common.Blake2b224, name []byte) []Holding {
	refs := make([]ref, 0, len(u.m))
	for r := range u.m {
		refs = append(refs, r)
	}
	slices.SortFunc(refs, cmpRef)

	sum := map[string]uint64{}
	for _, r := range refs[:min(len(refs), maxScan)] {
		o, err := decodeOut(u.m[r].cbor)
		if err != nil || o.Assets() == nil {
			continue
		}
		if q := o.Assets().Asset(policy, name); q != nil && q.Sign() > 0 {
			sum[o.Address().String()] += q.Uint64()
		}
	}

	out := make([]Holding, 0, len(sum))
	for a, q := range sum {
		out = append(out, Holding{Address: a, Quantity: q})
	}
	slices.SortFunc(out, func(a, b Holding) int {
		return cmp.Or(cmp.Compare(b.Quantity, a.Quantity), strings.Compare(a.Address, b.Address))
	})
	return out
}

// paying lists the outputs whose address's payment credential is pay, by
// reference.
func (u *utxoSet) paying(pay common.Blake2b224) []common.Utxo {
	var refs []ref
	for raw, set := range u.byAddr {
		a, err := common.NewAddressFromBytes([]byte(raw))
		if err != nil || a.PaymentKeyHash() != pay {
			continue
		}
		for r := range set {
			refs = append(refs, r)
		}
	}
	slices.SortFunc(refs, cmpRef)

	out := make([]common.Utxo, 0, len(refs))
	for _, r := range refs {
		o, err := decodeOut(u.m[r].cbor)
		if err != nil {
			continue
		}
		out = append(out, common.Utxo{Id: shelley.ShelleyTransactionInput{TxId: r.tx, OutputIndex: r.idx}, Output: o})
	}
	return out
}

func cmpRef(a, b ref) int {
	return cmp.Or(compareHash(a.tx, b.tx), cmp.Compare(a.idx, b.idx))
}

func compareHash(a, b [32]byte) int {
	for i := range a {
		if a[i] != b[i] {
			return int(a[i]) - int(b[i])
		}
	}
	return 0
}

// decodeOut reads an output from CBOR; Babbage's output type reads the
// legacy forms too.
func decodeOut(raw []byte) (common.TransactionOutput, error) {
	var o babbage.BabbageTransactionOutput
	if _, err := cbor.Decode(raw, &o); err != nil {
		return nil, fmt.Errorf("explorer: decode output: %w", err)
	}
	return &o, nil
}
