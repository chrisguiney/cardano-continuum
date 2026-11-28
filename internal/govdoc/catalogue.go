package govdoc

import (
	"encoding/binary"
	"fmt"
	"strconv"
	"strings"
)

// kinds are the action types the catalogue writes for, as profile files
// name them.
var kinds = []string{
	"info", "treasury_withdrawals", "parameter_change", "hard_fork_initiation",
	"no_confidence", "new_constitution", "update_committee",
}

// References every proposal cites.
var (
	cip1694 = Reference{Type: "Other", Label: "CIP-1694: on-chain decentralized governance", URI: "https://github.com/cardano-foundation/CIPs/blob/master/CIP-1694/README.md"}
	cip108  = Reference{Type: "Other", Label: "CIP-108: governance action metadata", URI: "https://github.com/cardano-foundation/CIPs/blob/master/CIP-0108/README.md"}
)

// pick is a choice among n drawn from seed and label: uniform enough for
// prose, and fixed for the same facts.
func pick(seed [32]byte, label string, n int) int {
	h := Hash(append(seed[:], label...))
	return int(binary.BigEndian.Uint64(h[:8]) % uint64(n))
}

// pollText is an Info action's poll and the prose around it.
type pollText struct {
	// title, abstract, motivation and rationale are the CIP-108 body's.
	title, abstract, motivation, rationale string
	// poll is the question asked.
	poll Poll
}

// options builds a poll's options from label and vote pairs.
func options(pairs ...string) []Option {
	var out []Option
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, Option{Label: pairs[i], Vote: pairs[i+1]})
	}
	return out
}

// polls are the questions Info actions ask. Each offers an option for
// every vote (TestCatalogue).
var polls = []pollText{
	{
		title:      "Community poll: fund a shared block explorer",
		abstract:   "Asks whether the treasury should fund one openly run block explorer that every wallet and dApp can rely on.",
		motivation: "Explorers are run privately today, and each shows the chain differently. Users cannot tell which view to trust.",
		rationale:  "A non-binding poll gauges support before anyone drafts a treasury withdrawal.",
		poll: Poll{Question: "Should the treasury fund a shared, openly run block explorer?", Options: options(
			"Yes, fund it this year", "yes",
			"Yes, with a capped budget", "yes",
			"No, existing explorers are enough", "no",
			"No opinion", "abstain")},
	},
	{
		title:      "Community poll: lower the minimum fee",
		abstract:   "Asks whether the minimum fee constant should come down for small payments.",
		motivation: "Small payments pay a fee out of proportion to their value, which keeps everyday use off the chain.",
		rationale:  "A poll shows whether a parameter change is worth drafting and reviewing.",
		poll: Poll{Question: "Should the minimum fee constant be lowered?", Options: options(
			"Yes, by a quarter", "yes",
			"Yes, by a tenth", "yes",
			"No, fees protect the network", "no",
			"Undecided", "abstain")},
	},
	{
		title:      "Community poll: larger blocks",
		abstract:   "Asks whether the maximum block body size should grow at the next parameter review.",
		motivation: "Blocks fill at busy times, and transactions wait several slots to be included.",
		rationale:  "Growing blocks costs propagation time, so the poll asks before engineers measure.",
		poll: Poll{Question: "Should the maximum block body size grow?", Options: options(
			"Yes, after a benchmark", "yes",
			"No, keep propagation fast", "no",
			"No, not this year", "no",
			"No opinion", "abstain")},
	},
	{
		title:      "Community poll: grants for developer tooling",
		abstract:   "Asks whether a share of each epoch's treasury inflow should go to open developer tooling.",
		motivation: "Libraries, SDKs and test harnesses are maintained by volunteers and fall behind each hard fork.",
		rationale:  "Steady funding keeps tools current; the poll asks whether voters want it before amounts are set.",
		poll: Poll{Question: "Should a share of treasury inflow fund developer tooling?", Options: options(
			"Yes, a fixed share", "yes",
			"Yes, case by case", "yes",
			"No", "no",
			"Abstain", "abstain")},
	},
	{
		title:      "Community poll: DRep activity period",
		abstract:   "Asks whether DReps should stay active for longer before they must vote again.",
		motivation: "DReps who miss a few epochs become inactive, and their delegators' stake stops counting.",
		rationale:  "A longer period trades responsiveness for stability; voters should weigh in first.",
		poll: Poll{Question: "Should the DRep activity period be longer?", Options: options(
			"Yes, double it", "yes",
			"No, keep DReps engaged", "no",
			"Indifferent", "abstain")},
	},
	{
		title:      "Community poll: a yearly hard fork cadence",
		abstract:   "Asks whether hard forks should follow a fixed yearly schedule.",
		motivation: "Unscheduled hard forks leave operators and exchanges little time to upgrade.",
		rationale:  "A schedule makes upgrades predictable; the poll asks whether that outweighs flexibility.",
		poll: Poll{Question: "Should hard forks follow a fixed yearly schedule?", Options: options(
			"Yes, once a year", "yes",
			"No, ship when ready", "no",
			"No strong view", "abstain")},
	},
	{
		title:      "Community poll: stake pool minimum cost",
		abstract:   "Asks whether the minimum fixed cost a stake pool charges should come down.",
		motivation: "Small pools pay the same fixed cost as large ones and struggle to attract delegation.",
		rationale:  "A lower floor may spread stake more widely; the poll asks before a parameter change.",
		poll: Poll{Question: "Should the minimum pool cost be lowered?", Options: options(
			"Yes, halve it", "yes",
			"Yes, slightly", "yes",
			"No, it funds operations", "no",
			"Unsure", "abstain")},
	},
	{
		title:      "Community poll: a governance education programme",
		abstract:   "Asks whether the treasury should fund courses explaining how to vote and delegate.",
		motivation: "Few holders delegate their vote, and many do not know a DRep is needed to withdraw rewards.",
		rationale:  "Education raises turnout, which keeps thresholds meaningful; the poll measures interest.",
		poll: Poll{Question: "Should the treasury fund a governance education programme?", Options: options(
			"Yes", "yes",
			"No, leave it to the community", "no",
			"Abstain", "abstain")},
	},
}

// grantUses are what a treasury withdrawal says it pays for.
var grantUses = []struct{ use, why string }{
	{"node testing", "Independent node implementations need shared conformance tests and the people to run them."},
	{"documentation", "Developer documentation lags each hard fork, and newcomers give up before their first transaction."},
	{"security audits", "Widely used contracts have never been audited, and a single flaw would cost their users dearly."},
	{"developer tooling", "Open libraries and SDKs are maintained part-time and fall behind protocol changes."},
	{"community events", "Regional meet-ups bring in new builders and operators, but have no steady funding."},
	{"education", "Holders do not know how to delegate their vote or check a proposal, so turnout stays low."},
}

// comments are a rationale's closing sentence, by vote.
var comments = map[string][]string{
	"yes": {
		"The benefit to users outweighs the cost.",
		"It matches what my delegators asked for.",
		"The case made is sound and the risk is small.",
	},
	"no": {
		"The cost is not justified by the benefit.",
		"My delegators asked me to oppose it.",
		"The risk to the network is too high for now.",
	},
	"abstain": {
		"I do not have enough information to decide.",
		"My delegators are divided.",
		"It falls outside what I was delegated for.",
	},
}

// texts write the body of each kind other than info, which polls write.
var texts = map[string]func(p Proposal) proposalBody{
	"info": func(p Proposal) proposalBody {
		t := polls[pick(p.Nonce, "poll", len(polls))]
		return proposalBody{Title: t.title, Abstract: t.abstract, Motivation: t.motivation, Rationale: t.rationale}
	},
	"treasury_withdrawals": func(p Proposal) proposalBody {
		g := grantUses[pick(p.Nonce, "grant", len(grantUses))]
		ada := formatADA(p.total())
		return proposalBody{
			Title:      fmt.Sprintf("Treasury withdrawal for %s: %s ADA", g.use, ada),
			Abstract:   fmt.Sprintf("Withdraws %s ADA from the treasury to %d recipient(s) for %s.", ada, len(p.Payees), g.use),
			Motivation: fmt.Sprintf("%s The recipients ask for %s ADA in total.", g.why, ada),
			Rationale:  "The recipients named as authors receive the withdrawal and report on its use each epoch.",
		}
	},
	"parameter_change": func(p Proposal) proposalBody {
		return proposalBody{
			Title:      "Protocol parameter adjustment",
			Abstract:   "Adjusts protocol parameters as the network's maintenance plan schedules.",
			Motivation: "Parameters set at launch no longer match the load the network carries.",
			Rationale:  "The change was measured on a test network first and stays within the guardrails.",
		}
	},
	"hard_fork_initiation": func(p Proposal) proposalBody {
		return proposalBody{
			Title:      "Hard fork to the next protocol version",
			Abstract:   "Initiates the planned upgrade to the next major protocol version.",
			Motivation: "The next version carries ledger rule changes the community has reviewed.",
			Rationale:  "Node releases supporting the version are available, and enough stake has upgraded.",
		}
	},
	"no_confidence": func(p Proposal) proposalBody {
		return proposalBody{
			Title:      "Motion of no confidence in the committee",
			Abstract:   "Asks the chain to remove the current constitutional committee.",
			Motivation: "The proposer believes the committee no longer reflects the community.",
			Rationale:  "A new committee would be elected by a later action.",
		}
	},
	"new_constitution": func(p Proposal) proposalBody {
		return proposalBody{
			Title:      "Amend the constitution",
			Abstract:   "Proposes a revised constitution text.",
			Motivation: "Parts of the constitution are ambiguous in practice.",
			Rationale:  "The revision clarifies wording without changing intent.",
		}
	},
	"update_committee": func(p Proposal) proposalBody {
		return proposalBody{
			Title:      "Re-state the constitutional committee",
			Abstract:   "Keeps every committee member and re-states the committee's quorum.",
			Motivation: "The committee's quorum should be confirmed by the current electorate.",
			Rationale:  "No member changes, so the committee's work continues uninterrupted.",
		}
	},
}

// formatADA writes lovelace as ADA with thousands separators and no
// trailing zeros: 2501000000 is "2,501", 1500000 is "1.5".
func formatADA(lovelace uint64) string {
	whole := strconv.FormatUint(lovelace/1_000_000, 10)
	var b strings.Builder
	for i, r := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}

	if frac := lovelace % 1_000_000; frac != 0 {
		b.WriteString("." + strings.TrimRight(fmt.Sprintf("%06d", frac), "0"))
	}
	return b.String()
}
