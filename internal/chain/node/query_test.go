package node

import (
	"context"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	ocommon "github.com/blinklabs-io/gouroboros/protocol/common"
	"github.com/blinklabs-io/gouroboros/protocol/localstatequery"
	mock "github.com/blinklabs-io/ouroboros-mock"

	"github.com/chrisguiney/cardano-continuum/internal/chain"
)

// serveMock accepts one connection on a loopback port and joins it to a
// mock node playing conv. It returns the address to dial.
func serveMock(t *testing.T, conv []mock.ConversationEntry) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	t.Cleanup(func() { _ = ln.Close(); <-done })
	go func() {
		defer close(done)
		c, err := ln.Accept()
		if err != nil {
			return
		}
		m := mock.NewConnection(mock.ProtocolRoleClient, conv)
		go func() { _, _ = io.Copy(m, c); _ = m.Close() }()
		_, _ = io.Copy(c, m)
		_ = c.Close()
	}()
	return ln.Addr().String()
}

// A point the node no longer holds (it keeps the last k ledger states) is
// an acquire failure, reported rather than answered from the tip.
func TestUtxosAtPointRefusesAPointTooOld(t *testing.T) {
	t.Parallel()
	at := chain.Point{Slot: 7, Hash: common.Blake2b256{1}}
	addr := serveMock(t, []mock.ConversationEntry{
		mock.ConversationEntryHandshakeRequestGeneric,
		mock.ConversationEntryHandshakeNtCResponse,
		mock.LocalStateQueryAcquire(ocommon.NewPoint(at.Slot, at.Hash[:])),
		mock.LocalStateQueryFailure(localstatequery.AcquireFailurePointTooOld),
	})
	q := NewQuerier(Node{Network: "tcp", Address: addr, Magic: mock.MockNetworkMagic})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := q.UtxosAtPoint(ctx, at, nil)
	if !errors.Is(err, localstatequery.ErrAcquireFailurePointTooOld) {
		t.Fatalf("UtxosAtPoint = %v, want point too old", err)
	}
}

// constitutionReply is cardano-node 11.1.3's answer to the constitution
// query on a Conway devnet, captured off the wire: the era-match wrapper
// [ result ] around the ledger's Constitution [anchor, guardrail hash].
const constitutionReply = "818282605820" +
	"0000000000000000000000000000000000000000000000000000000000000000" +
	"581cb1740c38863852fd33e0d56b40d4e56aaf706c7ffcb2bfec698c9cf2"

// The guardrail is read through the era-match wrapper the node puts around
// every era query result. A decoder that expects the bare Constitution
// fails on every node reply, which stopped every live run at start.
func TestGuardrailDecodesTheNodeReply(t *testing.T) {
	t.Parallel()
	const era = 6 // Conway
	withGuardrail, err := hex.DecodeString(constitutionReply)
	if err != nil {
		t.Fatal(err)
	}
	// The same reply with the guardrail script hash as CBOR null, which the
	// ledger writes for a constitution that names none.
	noGuardrail := append(withGuardrail[:len(withGuardrail)-30:len(withGuardrail)-30], 0xf6)
	var want common.Blake2b224
	copy(want[:], withGuardrail[len(withGuardrail)-28:])
	for _, tc := range []struct {
		name  string
		reply []byte
		want  *common.Blake2b224
	}{
		{"guardrail", withGuardrail, &want},
		{"no guardrail", noGuardrail, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			eraQ, err := mock.LocalStateQueryQuery([]any{localstatequery.QueryTypeBlock, []any{localstatequery.QueryTypeHardFork, []any{localstatequery.QueryTypeHardForkCurrentEra}}})
			if err != nil {
				t.Fatal(err)
			}
			eraR, err := mock.LocalStateQueryResult(era)
			if err != nil {
				t.Fatal(err)
			}
			constQ, err := mock.LocalStateQueryQuery([]any{localstatequery.QueryTypeBlock, []any{localstatequery.QueryTypeShelley, []any{era, []any{localstatequery.QueryTypeShelleyConstitution}}}})
			if err != nil {
				t.Fatal(err)
			}
			constR, err := mock.LocalStateQueryResult(cbor.RawMessage(tc.reply))
			if err != nil {
				t.Fatal(err)
			}
			addr := serveMock(t, []mock.ConversationEntry{
				mock.ConversationEntryHandshakeRequestGeneric,
				mock.ConversationEntryHandshakeNtCResponse,
				mock.LocalStateQueryAcquireVolatileTip(),
				mock.LocalStateQueryAcquired(),
				eraQ, eraR,
				constQ, constR,
			})
			q := NewQuerier(Node{Network: "tcp", Address: addr, Magic: mock.MockNetworkMagic})
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			got, err := q.Guardrail(ctx)
			if err != nil {
				t.Fatalf("Guardrail: %v", err)
			}
			if (got == nil) != (tc.want == nil) || (got != nil && *got != *tc.want) {
				t.Fatalf("Guardrail = %v, want %v", got, tc.want)
			}
		})
	}
}
