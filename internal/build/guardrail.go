package build

import (
	"fmt"
	"math/big"

	"github.com/Salvionied/apollo/v2"
	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	"github.com/blinklabs-io/plutigo/data"
)

// The guardrail (contracts/templates/validators/guardrail.ak) is the devnet
// constitution's proposal policy. GOV-Propose requires a parameter change
// and a treasury withdrawal to name it (actionValid: p ≡ ppolicy;
// formal-ledger-specifications f8059737f1db,
// src/Ledger/Conway/Specification/Gov.lagda.md), and the ledger runs it
// with the Proposing purpose. Apollo v2.2.1 has no proposing redeemer, so
// sign adds it after Apollo completes the transaction (withProposing).

// Bounds are the guardrail's inclusive parameter ranges, as
// guardrail.ak's constants have them; a parameter change that sets one
// outside its range fails the script.
type Bounds struct {
	// MinFeeA is txFeePerByte, MaxTxSize maxTxSize and GovActionDeposit
	// govActionDeposit, each [low, high].
	MinFeeA, MaxTxSize, GovActionDeposit [2]uint64
	// TreasuryCut is tau, [low, high].
	TreasuryCut [2]*big.Rat
}

// GuardrailBounds are the guardrail's ranges.
var GuardrailBounds = Bounds{
	MinFeeA:          [2]uint64{30, 1_000},
	MaxTxSize:        [2]uint64{4_096, 32_768},
	GovActionDeposit: [2]uint64{1_000_000, 10_000_000_000_000},
	TreasuryCut:      [2]*big.Rat{big.NewRat(1, 10), big.NewRat(3, 10)},
}

// GuardrailMaxWithdrawal is the most one treasury withdrawal action may ask
// in total under the guardrail: 50 million ADA.
const GuardrailMaxWithdrawal = 50_000_000_000_000

// proposingRedeemer is the guardrail's redeemer, which it ignores.
var proposingRedeemer = common.Datum{Data: data.NewConstr(0)}

// guarded reports an action GOV-Propose holds to the constitution's
// policy.
func guarded(t ActionType) bool {
	return t == ActionParameterChange || t == ActionTreasuryWithdrawals
}

// withPolicy names the guardrail as act's policy.
func withPolicy(act conway.ConwayGovAction) {
	h := Guardrail.Hash()
	switch a := act.Action.(type) {
	case *conway.ConwayParameterChangeGovAction:
		a.PolicyHash = h.Bytes()
	case *common.TreasuryWithdrawalGovAction:
		a.PolicyHash = h.Bytes()
	}
}

// withProposing gives tx, whose one proposal names the guardrail, the
// proposing redeemer: run once with no budget to measure it, then with
// the measured units and Apollo's margin, recomputing the script data hash
// each time.
func withProposing(b *Builder, tx *conway.ConwayTransaction, s spec) error {
	if err := setProposing(tx, b.params.PlutusV3, common.ExUnits{}); err != nil {
		return err
	}

	raw, err := cbor.Encode(tx)
	if err != nil {
		return fmt.Errorf("build: encode proposal: %w", err)
	}

	used, err := b.evaluate(raw, b.chainContext(s).known)
	if err != nil {
		return err
	}

	u, ok := used[proposingKey]
	if !ok {
		return fmt.Errorf("build: the guardrail did not run")
	}
	return setProposing(tx, b.params.PlutusV3, common.ExUnits{Memory: margin(u.Memory), Steps: margin(u.Steps)})
}

// proposingKey is the redeemer of a transaction's first proposal.
var proposingKey = common.RedeemerKey{Tag: common.RedeemerTagProposing, Index: 0}

// setProposing sets tx's redeemers to the one proposing redeemer with
// units, and the script data hash over them and the PlutusV3 cost model
// v3 to match. Stored CBOR is dropped so the
// edit is what encodes.
func setProposing(tx *conway.ConwayTransaction, v3 []int64, units common.ExUnits) error {
	rs := map[common.RedeemerKey]common.RedeemerValue{proposingKey: {Data: proposingRedeemer, ExUnits: units}}
	h, err := apollo.ComputeScriptDataHash(rs, nil, map[string][]int64{"PlutusV3": v3})
	if err != nil {
		return fmt.Errorf("build: proposal script data hash: %w", err)
	}

	tx.WitnessSet.WsRedeemers = apollo.WitnessRedeemers(rs)
	tx.Body.TxScriptDataHash = h
	tx.WitnessSet.SetCbor(nil)
	tx.Body.SetCbor(nil)
	tx.SetCbor(nil)
	return nil
}

// margin is n with a fifth added, rounded up: the 20% Apollo adds to the
// units it measures (apollo.ExMemoryBuffer, ExStepBuffer).
func margin(n int64) int64 { return (n*6 + 4) / 5 }
