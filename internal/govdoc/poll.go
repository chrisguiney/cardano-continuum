package govdoc

import (
	"github.com/blinklabs-io/gouroboros/ledger/common"
)

// Poll is a question an Info action asks, with a fixed set of options.
type Poll struct {
	// Question is what the action asks.
	Question string `json:"question"`
	// Options are the answers a voter may give, in a fixed order a
	// rationale names by index.
	Options []Option `json:"options"`
}

// Option is one answer to a poll and the vote it stands for.
type Option struct {
	// Label is the answer's text.
	Label string `json:"label"`
	// Vote is "yes", "no" or "abstain": what a voter choosing the
	// option votes on chain.
	Vote string `json:"vote"`
}

// Answer is the option a voter chose, as its rationale records it.
type Answer struct {
	// Question is the poll's question.
	Question string `json:"question"`
	// Option is the chosen option's index in the poll.
	Option int `json:"option"`
	// Label is the chosen option's text.
	Label string `json:"label"`
}

// votes are the on-chain votes by Option.Vote, in the order Pick lays the
// shares out.
var votes = []struct {
	name   string
	choice uint8
}{
	{"yes", common.GovVoteYes},
	{"no", common.GovVoteNo},
	{"abstain", common.GovVoteAbstain},
}

// Choice is the vote the option stands for (common.GovVote{No,Yes,Abstain}),
// false for an unknown one.
func (o Option) Choice() (uint8, bool) {
	for _, v := range votes {
		if v.name == o.Vote {
			return v.choice, true
		}
	}
	return 0, false
}

// PollFor is the poll an action of kind with nonce asks, false when the
// kind asks none: only Info actions are polls.
func PollFor(kind string, nonce [32]byte) (Poll, bool) {
	if kind != "info" {
		return Poll{}, false
	}
	return polls[pick(nonce, "poll", len(polls))].poll, true
}

// Pick is the option a draw x in [0, 1) chooses when mix gives the shares
// of yes, no and abstain. The unit interval is laid out as yes, no,
// abstain, as a draw without a poll is, and each vote's share is split
// evenly among its options. So the option's vote is the vote x gives
// without the poll: a poll changes what voters say, not how they split.
func (p Poll) Pick(x float64, mix [3]float64) int {
	var at float64
	for i, v := range votes {
		var opts []int
		for j, o := range p.Options {
			if o.Vote == v.name {
				opts = append(opts, j)
			}
		}

		if len(opts) == 0 || x >= at+mix[i] {
			at += mix[i]
			continue
		}
		k := int((x - at) / mix[i] * float64(len(opts)))
		return opts[min(k, len(opts)-1)]
	}
	return len(p.Options) - 1
}
