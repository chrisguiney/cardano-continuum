package submit

import (
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger"
	"github.com/blinklabs-io/gouroboros/protocol/localtxsubmission"
)

// The fixtures below re-encode rejections a cardano-node returned on the
// devnet, from the generic value the event log kept. gouroboros decodes each
// as a GenericError: its Conway UTXOW decoder feeds a constructor's payload to
// a struct that wants the whole [tag, payload] array, and its
// ValueNotConservedUTxO wants a plain coin where the node sends a multi-asset
// value.
var (
	scriptInput = []any{unhex("bf5efe5171923724facc26f4cc438b43c11d3d81a2351ef2f75f2b10f6bc7151"), 0}
	scriptHash  = unhex("2f486ad4b88f35f61f5bb1e7b783b54fcceafdbb13c9b01827323d79")
	policyID    = unhex("def68337867cb4f1f95b6b811fedbfcdd7780d10a95cc072077088ea")
	suppliedSIH = []any{unhex("bc0a03ee9cdf83e66b2913d40de8737b1235e6d54eca9ad270ce966cfcf4fb2c")}
	expectedSIH = []any{unhex("7421abab040bae82c3b79c5a8c62e87bf2d5465850a832716bd819b33f7cc5fb")}
)

func unhex(s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}

	return b
}

// multiAsset is a Mary value: lovelace and n units of the continuum token.
func multiAsset(lovelace, n uint64) []any {
	return []any{lovelace, map[any]any{
		cbor.NewByteString(policyID): map[any]any{cbor.NewByteString([]byte("continuum")): n},
	}}
}

func utxow(payload ...any) []any { return []any{1, payload} }

func utxo(payload ...any) []any { return utxow(0, payload) }

// nodeRejection decodes failures, a Conway LEDGER failure list, as the
// local-tx-submission client does.
func nodeRejection(t *testing.T, failures ...any) error {
	t.Helper()
	raw, err := cbor.Encode([]any{[]any{6, failures}})
	if err != nil {
		t.Fatal(err)
	}

	reason, err := ledger.NewTxSubmitErrorFromCbor(raw)
	if err != nil {
		t.Fatal(err)
	}

	return localtxsubmission.TransactionRejectedError{Reason: reason, ReasonCbor: raw}
}

func TestClassifyConwayGenericRejection(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		err  error
		want []Class
	}{
		{
			name: "missing vkey witness",
			err:  nodeRejection(t, utxow(2, []any{unhex("1efc678d9469c5b99b938990af409713853e83216d33f39467e429a2")})),
			want: []Class{MissingVKeyWitnesses},
		},
		{
			name: "spent script input, PV10",
			err: nodeRejection(t,
				utxo(1, []any{scriptInput}),
				utxo(6, uint64(999999608266), multiAsset(1000097003248, 1027370)),
				utxow(13, suppliedSIH, expectedSIH),
				utxow(15, []any{[]any{0, 1}}),
				utxow(9, []any{scriptHash}),
			),
			want: []Class{BadInputs, ValueNotConserved, PPViewHashesDontMatch, ExtraRedeemers, ExtraneousScriptWitnesses},
		},
		{
			name: "spent script input, script context",
			err: nodeRejection(t,
				utxo(1, []any{scriptInput}),
				utxo(6, multiAsset(39390132886, 24972), multiAsset(39487527868, 1052342)),
				utxo(0, []any{1, []any{[]any{3, []any{8, []any{1, scriptInput}}}}}),
				utxow(15, []any{[]any{0, 0}}),
				utxow(9, []any{scriptHash}),
			),
			want: []Class{BadInputs, ValueNotConserved, CollectErrors, ExtraRedeemers, ExtraneousScriptWitnesses},
		},
		{
			name: "spent script input, PV11",
			err: nodeRejection(t,
				utxo(1, []any{scriptInput}),
				utxo(6, uint64(999990821628), multiAsset(1000153492264, 618267)),
				utxow(18, []any{suppliedSIH, expectedSIH}, unhex("a182000182d87980821a000398501a0529d919a0")),
				utxow(15, []any{[]any{0, 1}}),
				utxow(9, []any{scriptHash}),
			),
			want: []Class{BadInputs, ValueNotConserved, ScriptIntegrityHashMismatch, ExtraRedeemers, ExtraneousScriptWitnesses},
		},
		{
			name: "validity, fee and network beside the cascade",
			err: nodeRejection(t,
				utxo(2, []any{[]any{}, []any{3471}}, 3472),
				utxo(5, 266145, 133072),
				utxo(7, 0, []any{}),
				utxow(15, []any{[]any{0, 1}}),
			),
			want: []Class{OutsideValidityInterval, FeeTooSmall, WrongNetwork, ExtraRedeemers},
		},
		{
			name: "mempool text and an unmapped LEDGER failure",
			err:  nodeRejection(t, utxow(9, []any{scriptHash}), []any{7, "All inputs are spent."}, []any{3, []any{}}),
			want: []Class{ExtraneousScriptWitnesses, MempoolFailure, Unknown},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			o := outcomeOf("n", tt.err)
			got := make([]Class, len(o.Failures))
			for i, f := range o.Failures {
				got[i] = f.Class
			}

			if o.Verdict != Rejected || !slices.Equal(got, tt.want) {
				t.Fatalf("outcome %+v: classes %v, want %v", o, got, tt.want)
			}

			for _, f := range o.Failures {
				if f.Detail == "" {
					t.Fatalf("failure %s has no detail", f.Class)
				}
			}
		})
	}
}

// The mempool's free text must survive the fallback, as it does through
// gouroboros' own decoding.
func TestClassifyConwayGenericKeepsMempoolText(t *testing.T) {
	t.Parallel()
	o := outcomeOf("n", nodeRejection(t, utxow(9, []any{scriptHash}), []any{7, "All inputs are spent."}))
	if len(o.Failures) != 2 || !strings.Contains(o.Failures[1].Detail, "All inputs are spent.") {
		t.Fatalf("outcome = %+v", o)
	}
}

// A generic value of another shape (another era, a bare text) stays one
// Unknown failure carrying its text.
func TestClassifyGenericOtherShapeUnknown(t *testing.T) {
	t.Parallel()
	for _, v := range []any{"oops", []any{[]any{5, []any{}}}, []any{}} {
		o := outcomeOf("n", localtxsubmission.TransactionRejectedError{Reason: &ledger.GenericError{Value: v}})
		if o.Verdict != Rejected || len(o.Failures) != 1 || o.Failures[0].Class != Unknown || o.Failures[0].Detail == "" {
			t.Fatalf("value %v: outcome = %+v", v, o)
		}
	}
}

// gouroboros decodes UTXOW tag 18 as a GenericError leaf inside an otherwise
// decoded rejection; the leaf is still ScriptIntegrityHashMismatch.
func TestClassifyDecodedScriptIntegrityHashMismatch(t *testing.T) {
	t.Parallel()
	err := nodeRejection(t,
		utxo(1, []any{scriptInput}),
		utxow(18, []any{suppliedSIH, expectedSIH}, unhex("a182000182d87980821a000398501a0529d919a0")),
	)

	var rej localtxsubmission.TransactionRejectedError
	if !errors.As(err, &rej) {
		t.Fatal("not a rejection")
	}

	if _, generic := rej.Reason.(*ledger.GenericError); generic {
		t.Fatal("fixture decodes as a GenericError; it must exercise the decoded path")
	}

	o := outcomeOf("n", err)
	if len(o.Failures) != 2 || o.Failures[0].Class != BadInputs || o.Failures[1].Class != ScriptIntegrityHashMismatch {
		t.Fatalf("outcome = %+v", o)
	}
}
