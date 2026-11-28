package govdoc

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"

	"github.com/blinklabs-io/gouroboros/ledger/common"
)

// Vote is what a vote on a poll shows on chain: the voter, the action and
// the option chosen. Its document is the voter's CIP-100 rationale.
type Vote struct {
	// Voter is the voter's type (common.VoterType*).
	Voter uint8
	// Hash is the voter's credential hash.
	Hash [28]byte
	// Action and Index name the action voted on.
	Action [32]byte
	// Index is the action's index in its transaction.
	Index uint32
	// Option is the chosen option's index in Poll.
	Option int
	// Poll is the action's poll.
	Poll Poll
}

// roles name a voter by type, as its rationale's author and subject.
var roles = map[uint8][2]string{
	common.VoterTypeDRepKeyHash:                          {"DRep", "As a DRep"},
	common.VoterTypeDRepScriptHash:                       {"DRep", "As a DRep"},
	common.VoterTypeStakingPoolKeyHash:                   {"Pool", "As a stake pool operator"},
	common.VoterTypeConstitutionalCommitteeHotKeyHash:    {"Committee member", "As a committee member"},
	common.VoterTypeConstitutionalCommitteeHotScriptHash: {"Committee member", "As a committee member"},
}

// Bytes is the vote's rationale document.
func (v Vote) Bytes() []byte {
	o := v.Poll.Options[v.Option]
	role, ok := roles[v.Voter]
	if !ok {
		role = [2]string{"Voter", "As a voter"}
	}

	seed := Hash(binary.BigEndian.AppendUint32(append(v.Action[:], v.Hash[:]...), v.Index))
	reasons := comments[o.Vote]
	comment := fmt.Sprintf("%s I choose %q. %s", role[1], o.Label, reasons[pick(seed, o.Label, len(reasons))])
	return encode(document[voteBody]{
		Context:       []byte(voteContext),
		HashAlgorithm: hashAlgorithm,
		Authors:       []Author{{Name: role[0] + " " + hex.EncodeToString(v.Hash[:4])}},
		Body: voteBody{
			Comment: comment,
			Answer: Answer{
				Question: v.Poll.Question,
				Option:   v.Option,
				Label:    o.Label,
			},
		},
	})
}

// Match finds the option whose rationale hashes to want, with the
// rationale's bytes; v.Option is ignored. A vote names its option only by
// its anchor's hash, and polls are short, so trying each is cheap.
func (v Vote) Match(want [32]byte) (int, []byte, bool) {
	for o := range v.Poll.Options {
		v.Option = o
		if doc := v.Bytes(); Hash(doc) == want {
			return o, doc, true
		}
	}
	return 0, nil, false
}
