package mistake

import (
	"fmt"

	"github.com/blinklabs-io/gouroboros/cbor"

	"github.com/chrisguiney/cardano-continuum/internal/build"
)

// Conway CDDL gov_action tags, and the fields guardrail_breach edits:
// parameter_change = [0, gov_action_id / nil, protocol_param_update,
// policy_hash / nil], treasury_withdrawals_action = [2, { reward_account =>
// coin }, policy_hash / nil], and protocol_param_update key 0, minfee_a.
const (
	actionParameterChange = 0
	actionTreasury        = 2
	proposalAction        = 2
	paramMinFeeA          = 0
)

// breach moves the transaction's first proposal outside the guardrail. It
// applies only to a proposal whose guardrail runs: one with a redeemer,
// so the policy is named and its script attached.
func breach(m *mutant) error {
	raw, ok := m.fs.get(keyProposals)
	if !ok {
		return fmt.Errorf("%w: no proposal", ErrNotApplicable)
	}
	if _, ok := m.wits.get(witRedeemers); !ok {
		return fmt.Errorf("%w: the proposal runs no guardrail", ErrNotApplicable)
	}

	props, err := splitSet(raw)
	if err != nil {
		return err
	}
	if len(props.items) == 0 {
		return fmt.Errorf("%w: empty proposals", errShape)
	}

	prop, err := splitArray(props.items[0])
	if err != nil || len(prop) <= proposalAction {
		return fmt.Errorf("%w: proposal procedure", errShape)
	}
	act, err := splitArray(prop[proposalAction])
	if err != nil || len(act) == 0 {
		return fmt.Errorf("%w: governance action", errShape)
	}
	tag, err := getUint(act[0])
	if err != nil {
		return err
	}

	switch {
	case tag == actionParameterChange && len(act) == 4:
		err = overFee(act)
	case tag == actionTreasury && len(act) == 3:
		err = overCap(act)
	default:
		return fmt.Errorf("%w: a %d action has no guardrail", ErrNotApplicable, tag)
	}
	if err != nil {
		return err
	}

	prop[proposalAction] = joinArray(act)
	props.items[0] = joinArray(prop)
	m.fs = m.fs.set(keyProposals, props.join())

	// A parameter the update did not set makes the script read a longer
	// map, past the units the builder measured. Declaring twice as many
	// keeps the bound, not the budget, the reason it fails.
	return m.redeemers(func(r *redeemer) {
		r.mem *= breachBudget
		r.steps *= breachBudget
	})
}

// breachBudget multiplies the declared units of a breached proposal.
const breachBudget = 2

// overFee sets the update's minfee_a one past the guardrail's top.
func overFee(act []cbor.RawMessage) error {
	update, err := splitFields(act[2])
	if err != nil {
		return err
	}
	act[2] = update.set(paramMinFeeA, encUint(build.GuardrailBounds.MinFeeA[1]+1)).join()
	return nil
}

// overCap sets the first withdrawal past the guardrail's cap, which the
// total then is too.
func overCap(act []cbor.RawMessage) error {
	kv, err := container(act[1], majorMap)
	if err != nil {
		return err
	}
	if len(kv) < 2 {
		return fmt.Errorf("%w: no withdrawal", errShape)
	}

	kv[1] = encUint(build.GuardrailMaxWithdrawal + 1)
	out := writeHead(majorMap, uint64(len(kv)/2))
	for _, x := range kv {
		out = append(out, x...)
	}
	act[1] = out
	return nil
}
