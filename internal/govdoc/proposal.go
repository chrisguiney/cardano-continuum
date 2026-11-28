package govdoc

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"encoding/hex"
	"slices"

	"github.com/blinklabs-io/gouroboros/ledger/common"
)

// Proposal is what a proposal shows on chain, which its CIP-108 document
// is written from.
type Proposal struct {
	// Kind is the action type as profile files name it ("info",
	// "treasury_withdrawals", ...).
	Kind string
	// Proposer is the stake credential of the deposit's return address.
	Proposer [28]byte
	// Nonce tells the proposal apart from every other (Nonce).
	Nonce [32]byte
	// Payees are a treasury withdrawal's recipients, sorted.
	Payees []Payee
}

// Payee is one treasury withdrawal recipient.
type Payee struct {
	// Stake is the recipient's stake credential.
	Stake [28]byte
	// Lovelace is what it receives.
	Lovelace uint64
}

// Input is a transaction input; common.TransactionInput is one.
type Input interface {
	Id() common.Blake2b256
	Index() uint32
}

// Nonce is what tells a proposal apart: the transaction's least input
// (no other transaction can spend it) and the proposal's index in it.
// Inputs are a set, so their order does not matter.
func Nonce[I Input](ins []I, index uint32) [32]byte {
	if len(ins) == 0 {
		return Hash(binary.BigEndian.AppendUint32(nil, index))
	}

	least := slices.MinFunc(ins, func(a, b I) int {
		ai, bi := a.Id(), b.Id()
		if c := bytes.Compare(ai[:], bi[:]); c != 0 {
			return c
		}
		return cmp.Compare(a.Index(), b.Index())
	})
	id := least.Id()
	raw := binary.BigEndian.AppendUint32(append([]byte(nil), id[:]...), least.Index())
	return Hash(binary.BigEndian.AppendUint32(raw, index))
}

// FactsOf reads a proposal procedure's facts: kind is its action type,
// ret its return address, act its action and nonce its Nonce.
func FactsOf(kind string, ret common.Address, act common.GovAction, nonce [32]byte) Proposal {
	p := Proposal{Kind: kind, Proposer: ret.StakeKeyHash(), Nonce: nonce}
	if tw, ok := act.(*common.TreasuryWithdrawalGovAction); ok {
		for addr, n := range tw.Withdrawals {
			p.Payees = append(p.Payees, Payee{Stake: addr.StakeKeyHash(), Lovelace: n})
		}
		slices.SortFunc(p.Payees, func(a, b Payee) int {
			if c := bytes.Compare(a.Stake[:], b.Stake[:]); c != 0 {
				return c
			}
			return cmp.Compare(a.Lovelace, b.Lovelace)
		})
	}
	return p
}

// Poll is the proposal's poll, false when it asks none.
func (p Proposal) Poll() (Poll, bool) { return PollFor(p.Kind, p.Nonce) }

// Bytes is the proposal's CIP-108 document.
func (p Proposal) Bytes() []byte {
	body := p.body()
	if poll, ok := p.Poll(); ok {
		body.Poll = &poll
	}
	return encode(document[proposalBody]{
		Context:       []byte(proposalContext),
		HashAlgorithm: hashAlgorithm,
		Authors:       p.authors(),
		Body:          body,
	})
}

// body is the proposal's CIP-108 body, without its poll.
func (p Proposal) body() proposalBody {
	write, ok := texts[p.Kind]
	if !ok {
		write = func(Proposal) proposalBody {
			return proposalBody{
				Title:      "Governance action",
				Abstract:   "A governance action of type " + p.Kind + ".",
				Motivation: "See the action itself.",
				Rationale:  "See the action itself.",
			}
		}
	}

	b := write(p)
	b.References = []Reference{cip1694, cip108}
	return b
}

// Title is the document's title.
func (p Proposal) Title() string { return p.body().Title }

// Abstract is the document's abstract.
func (p Proposal) Abstract() string { return p.body().Abstract }

// authors are the proposer and each treasury recipient besides it.
func (p Proposal) authors() []Author {
	out := []Author{{Name: "Proposer " + hex.EncodeToString(p.Proposer[:4])}}
	seen := map[[28]byte]bool{p.Proposer: true}
	for _, py := range p.Payees {
		if seen[py.Stake] {
			continue
		}
		seen[py.Stake] = true
		out = append(out, Author{Name: "Recipient " + hex.EncodeToString(py.Stake[:4])})
	}
	return out
}

// total is the lovelace the payees receive.
func (p Proposal) total() uint64 {
	var sum uint64
	for _, py := range p.Payees {
		sum += py.Lovelace
	}
	return sum
}
