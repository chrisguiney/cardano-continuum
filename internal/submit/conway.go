package submit

import (
	"fmt"

	"github.com/blinklabs-io/gouroboros/ledger"
)

// The constructor tags a Conway rejection nests, from cardano-ledger's
// EncCBOR instances (eras/conway/impl/src/Cardano/Ledger/Conway/Rules/
// Ledger.hs, Utxow.hs, Utxo.hs and Utxos.hs): the hard-fork combinator's era
// index, then LEDGER, UTXOW, UTXO and UTXOS failures, each [tag, fields...].
const (
	conwayEraIndex   = 6
	ledgerUtxow      = 1
	utxowUtxoFailure = 0
	utxoUtxosFailure = 0
)

// utxowClasses names Conway UTXOW constructors by tag; tag 0 wraps UTXO.
var utxowClasses = map[uint64]Class{
	1:  InvalidWitnesses,
	2:  MissingVKeyWitnesses,
	3:  MissingScriptWitnesses,
	4:  ScriptWitnessNotValid,
	5:  "MissingTxBodyMetadataHash",
	6:  "MissingTxMetadata",
	7:  "ConflictingMetadataHash",
	8:  "InvalidMetadata",
	9:  ExtraneousScriptWitnesses,
	10: "MissingRedeemers",
	11: "MissingRequiredDatums",
	12: "NotAllowedSupplementalDatums",
	13: PPViewHashesDontMatch,
	14: "UnspendableUTxONoDatumHash",
	15: ExtraRedeemers,
	16: "MalformedScriptWitnesses",
	17: "MalformedReferenceScripts",
	18: ScriptIntegrityHashMismatch,
}

// utxoClasses names Conway UTXO constructors by tag; tag 0 wraps UTXOS.
// Tags 9 and 21 are both OutputTooSmall, as gouroboros' decoded types are.
var utxoClasses = map[uint64]Class{
	1:  BadInputs,
	2:  OutsideValidityInterval,
	3:  MaxTxSize,
	4:  InputSetEmpty,
	5:  FeeTooSmall,
	6:  ValueNotConserved,
	7:  WrongNetwork,
	8:  WrongNetworkWithdrawal,
	9:  OutputTooSmall,
	10: OutputBootAddrAttrs,
	11: OutputTooBig,
	12: InsufficientCollateral,
	13: "ScriptsNotPaidUTxO",
	14: ExUnitsTooBig,
	15: "CollateralContainsNonADA",
	16: WrongNetworkInTxBody,
	17: OutsideForecast,
	18: "TooManyCollateralInputs",
	19: "NoCollateralInputs",
	20: "IncorrectTotalCollateralField",
	21: OutputTooSmall,
	22: NonDisjointRefInputs,
}

// utxosClasses names Conway UTXOS constructors by tag.
var utxosClasses = map[uint64]Class{
	utxosValidationTagMismatch: ValidationTagMismatch,
	utxosCollectErrors:         CollectErrors,
}

// genericRejection classifies a GenericError, which gouroboros returns in
// two places. One is a whole rejection it could not decode: its Conway
// decoder refuses a rejection when one failure does not fit its type (a
// UTXOW constructor's payload decoded as if it were the [tag, payload]
// array, a multi-asset ValueNotConservedUTxO), so a single such failure
// hides every class beside it. The generic value still holds the
// constructor tags, which are read here. The other is the one UTXOW leaf it
// leaves undecoded, ScriptIntegrityHashMismatch, whose Babbage tag (4)
// differs, so only the Conway tag is read. Any other shape is one Unknown
// carrying the text.
func genericRejection(g *ledger.GenericError) []Failure {
	if tag, _, ok := constructor(g.Value); ok && tag == ledger.ConwayUtxowScriptIntegrityHashMismatch {
		return []Failure{{Class: ScriptIntegrityHashMismatch, Detail: g.Error()}}
	}

	failures, ok := conwayFailures(g.Value)
	if !ok {
		return []Failure{{Class: Unknown, Detail: g.Error()}}
	}

	var out []Failure
	for _, f := range failures {
		out = append(out, ledgerFailure(f))
	}

	return out
}

// conwayFailures is the LEDGER failure list of a Conway rejection,
// [[6, [failure...]]], with at least one failure.
func conwayFailures(v any) ([]any, bool) {
	outer, ok := v.([]any)
	if !ok || len(outer) != 1 {
		return nil, false
	}

	tag, fields, ok := constructor(outer[0])
	if !ok || tag != conwayEraIndex || len(fields) != 1 {
		return nil, false
	}

	failures, ok := fields[0].([]any)

	return failures, ok && len(failures) > 0
}

// ledgerFailure classifies one LEDGER failure: UTXOW descends, the mempool's
// text is kept, anything else is Unknown.
func ledgerFailure(v any) Failure {
	tag, fields, ok := constructor(v)
	switch {
	case ok && tag == ledgerUtxow && len(fields) == 1:
		return utxowFailure(fields[0])
	case ok && tag == conwayMempoolFailure:
		return Failure{Class: MempoolFailure, Detail: fmt.Sprint(v)}
	}

	return Failure{Class: Unknown, Detail: fmt.Sprint(v)}
}

func utxowFailure(v any) Failure {
	tag, fields, ok := constructor(v)
	if ok && tag == utxowUtxoFailure && len(fields) == 1 {
		return utxoFailure(fields[0])
	}

	return named(utxowClasses, v)
}

func utxoFailure(v any) Failure {
	tag, fields, ok := constructor(v)
	if ok && tag == utxoUtxosFailure && len(fields) == 1 {
		return named(utxosClasses, fields[0])
	}

	return named(utxoClasses, v)
}

// named is v's class by its constructor tag in classes, or Unknown.
func named(classes map[uint64]Class, v any) Failure {
	d := fmt.Sprint(v)
	tag, _, ok := constructor(v)
	if c, known := classes[tag]; ok && known {
		return Failure{Class: c, Detail: d}
	}

	return Failure{Class: Unknown, Detail: d}
}

// constructor splits a sum-type encoding, [tag, fields...].
func constructor(v any) (uint64, []any, bool) {
	parts, ok := v.([]any)
	if !ok || len(parts) == 0 {
		return 0, nil, false
	}

	tag, ok := parts[0].(uint64)

	return tag, parts[1:], ok
}
