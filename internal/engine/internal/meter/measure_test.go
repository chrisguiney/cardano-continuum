package meter

import (
	"testing"

	"github.com/chrisguiney/cardano-continuum/internal/engine/internal/wire"
	"github.com/chrisguiney/cardano-continuum/internal/eventlog"
)

// TestRollbackToOriginUndoesSlotZeroBlock: a rollback to the origin takes
// back the UTxO growth of every block, including one at slot 0.
func TestRollbackToOriginUndoesSlotZeroBlock(t *testing.T) {
	enc := func(v any) []byte {
		t.Helper()
		b, err := eventlog.Encode(v)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	content := enc(wire.BlockContent{Txs: []wire.TxDigest{{Outputs: make([]wire.TxOut, 2)}}})
	m := newMeter()
	for _, r := range []eventlog.Record{
		{Class: eventlog.Input, Kind: eventlog.KindBlockApplied, Body: enc(eventlog.BlockApplied{Point: eventlog.ChainPoint{Slot: 0, Hash: make([]byte, 32)}, Content: content})},
		{Class: eventlog.Input, Kind: eventlog.KindRolledBack, Body: enc(eventlog.RolledBack{})},
	} {
		if err := m.add(r); err != nil {
			t.Fatal(err)
		}
	}
	if m.UtxoGrowth != 0 {
		t.Fatalf("utxo growth after rollback to origin = %d", m.UtxoGrowth)
	}
}
