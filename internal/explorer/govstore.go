package explorer

import (
	"encoding/hex"

	"github.com/blinklabs-io/gouroboros/ledger/common"

	"github.com/chrisguiney/cardano-continuum/internal/govdoc"
)

// Bounds on what the index keeps beyond the retained blocks: proposals and
// anchored votes are few on any run, but a hostile chain should not grow the
// index without limit.
const (
	maxActions        = 20_000
	maxNotesPerAction = 5_000
)

type govKey struct {
	tx  [32]byte
	idx uint32
}

// VoteAnchor is the anchor a vote carries. The vote feed of the governance
// view names votes but not their anchors; the index reads them off the
// transaction.
type VoteAnchor struct {
	Tx        string `json:"tx"`
	VoterHash string `json:"voter_hash"`
	// Role is the voter's class: drep, spo or committee.
	Role   string `json:"role"`
	Anchor Anchor `json:"anchor"`
	// Option is the poll option the vote's rationale names, nil when the
	// action asks no poll or the anchor is no rationale govdoc writes.
	Option *int `json:"option,omitempty"`
}

type blockGov struct {
	acts  []govKey
	notes []govKey
	// docs are the hashes of the documents the block's anchors added.
	docs [][32]byte
}

// anchorDoc is a document an anchor on chain commits to, with the number
// of anchors naming it: equal facts give equal documents, so two anchors
// can name one.
type anchorDoc struct {
	// raw is the document's bytes.
	raw []byte
	// refs is the number of anchors on chain naming it.
	refs int
}

// roles are the voter classes by common.VoterType*.
var roles = map[uint8]string{
	common.VoterTypeConstitutionalCommitteeHotKeyHash:    "committee",
	common.VoterTypeConstitutionalCommitteeHotScriptHash: "committee",
	common.VoterTypeDRepKeyHash:                          "drep",
	common.VoterTypeDRepScriptHash:                       "drep",
	common.VoterTypeStakingPoolKeyHash:                   "spo",
}

// govBook keeps each proposal decoded, and the anchors of the votes cast on
// it, for as long as the block that carried them is on the chain: unlike a
// block's full contents, they survive eviction. It also keeps each
// document an anchor commits to that govdoc writes from the chain's facts,
// by hash, so the hash on chain is checkable. The index lock covers it.
type govBook struct {
	acts    map[govKey]GovAction
	notes   map[govKey][]VoteAnchor
	docs    map[[32]byte]*anchorDoc
	byBlock map[[32]byte]blockGov
}

func newGovBook() *govBook {
	return &govBook{
		acts:    map[govKey]GovAction{},
		notes:   map[govKey][]VoteAnchor{},
		docs:    map[[32]byte]*anchorDoc{},
		byBlock: map[[32]byte]blockGov{},
	}
}

// add records the proposals and anchored votes of a block's transactions.
func (b *govBook) add(block [32]byte, slot uint64, txs []common.Transaction) {
	var bg blockGov
	for _, tx := range txs {
		b.addActions(&bg, tx, slot)
		b.addNotes(&bg, tx)
	}
	if len(bg.acts) > 0 || len(bg.notes) > 0 || len(bg.docs) > 0 {
		b.byBlock[block] = bg
	}
}

func (b *govBook) addActions(bg *blockGov, tx common.Transaction, slot uint64) {
	id := [32]byte(tx.Hash())
	for i, p := range tx.ProposalProcedures() {
		k := govKey{id, uint32(i)}
		if _, dup := b.acts[k]; dup || len(b.acts) >= maxActions {
			continue
		}
		g := govDecode(p)
		g.Tx, g.Index, g.Slot = hex.EncodeToString(id[:]), uint32(i), slot
		facts := govdoc.FactsOf(g.Kind, p.RewardAccount(), p.GovAction(), govdoc.Nonce(tx.Inputs(), uint32(i)))
		if raw := facts.Bytes(); govdoc.Hash(raw) == p.Anchor().DataHash {
			b.keep(bg, raw)
			g.Title, g.Abstract = facts.Title(), facts.Abstract()
			if poll, ok := facts.Poll(); ok {
				g.Poll = &poll
			}
		}
		b.acts[k] = g
		bg.acts = append(bg.acts, k)
	}
}

// answer is the option of action k's poll that voter's rationale, by hash
// h, names, keeping the rationale; nil when k asks no poll or h names no
// rationale govdoc writes.
func (b *govBook) answer(bg *blockGov, k govKey, voter common.Voter, h [32]byte) *int {
	g, ok := b.acts[k]
	if !ok || g.Poll == nil {
		return nil
	}

	v := govdoc.Vote{Voter: voter.Type, Hash: voter.Hash, Action: k.tx, Index: k.idx, Poll: *g.Poll}
	o, raw, ok := v.Match(h)
	if !ok {
		return nil
	}
	b.keep(bg, raw)
	return &o
}

// keep records the document raw, which an anchor of the block bg names.
func (b *govBook) keep(bg *blockGov, raw []byte) {
	h := govdoc.Hash(raw)
	if d, ok := b.docs[h]; ok {
		d.refs++
	} else {
		b.docs[h] = &anchorDoc{raw: raw, refs: 1}
	}
	bg.docs = append(bg.docs, h)
}

func (b *govBook) addNotes(bg *blockGov, tx common.Transaction) {
	id := hex.EncodeToString(tx.Hash().Bytes())
	for voter, acts := range tx.VotingProcedures() {
		for aid, vp := range acts {
			k := govKey{aid.TransactionId, aid.GovActionIdx}
			if vp.Anchor == nil || len(b.notes[k]) >= maxNotesPerAction {
				continue
			}
			b.notes[k] = append(b.notes[k], VoteAnchor{
				Tx:        id,
				VoterHash: hex.EncodeToString(voter.Hash[:]),
				Role:      roles[voter.Type],
				Anchor:    *anchorOf(*vp.Anchor),
				Option:    b.answer(bg, k, *voter, vp.Anchor.DataHash),
			})
			bg.notes = append(bg.notes, k)
		}
	}
}

// drop takes a block's proposals and anchored votes off, for a rollback.
// Notes are appended in chain order, so the block's are the last ones of
// their action.
func (b *govBook) drop(block [32]byte) {
	bg, ok := b.byBlock[block]
	if !ok {
		return
	}
	delete(b.byBlock, block)
	for _, k := range bg.acts {
		delete(b.acts, k)
		delete(b.notes, k)
	}
	for i := len(bg.notes) - 1; i >= 0; i-- {
		k := bg.notes[i]
		if n := b.notes[k]; len(n) > 0 {
			b.notes[k] = n[:len(n)-1]
		}
	}

	for _, h := range bg.docs {
		if d := b.docs[h]; d != nil {
			if d.refs--; d.refs <= 0 {
				delete(b.docs, h)
			}
		}
	}
}

// Tally counts the current poll answers on action k: each voter's latest
// anchored vote, by option and role. Nil when k asks no poll.
func (b *govBook) tally(k govKey) []map[string]int {
	g, ok := b.acts[k]
	if !ok || g.Poll == nil {
		return nil
	}

	latest := map[string]VoteAnchor{}
	for _, n := range b.notes[k] {
		latest[n.Role+n.VoterHash] = n
	}

	out := make([]map[string]int, len(g.Poll.Options))
	for i := range out {
		out[i] = map[string]int{}
	}
	for _, n := range latest {
		if n.Option != nil && *n.Option < len(out) {
			out[*n.Option][n.Role]++
		}
	}
	return out
}
