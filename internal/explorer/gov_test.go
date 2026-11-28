package explorer

import (
	"math/big"
	"slices"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"

	"github.com/chrisguiney/cardano-continuum/internal/govdoc"
)

func govAddr(t *testing.T, b byte) common.Address {
	t.Helper()
	a, err := common.NewAddressFromBytes(append([]byte{0xe0}, fill(b, 28)...))
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func govProc(t *testing.T, act common.GovAction) common.ProposalProcedure {
	t.Helper()
	p, err := conway.NewConwayProposalProcedure(100_000_000_000, govAddr(t, 0x51), act, common.GovAnchor{Url: "https://example.test/a", DataHash: [32]byte(fill(0x12, 32))})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func ptr[T any](v T) *T { return &v }

func rat(n, d int64) *cbor.Rat { return &cbor.Rat{Rat: big.NewRat(n, d)} }

func curParams() *conway.ConwayProtocolParameters {
	return &conway.ConwayProtocolParameters{
		MaxTxSize: 16384, MaxTxExUnits: common.ExUnits{Memory: 16_500_000, Steps: 10_000_000_000},
		DRepDeposit: 500_000_000, A0: rat(3, 10),
	}
}

func TestGovParameterChange(t *testing.T) {
	prev := common.GovActionId{TransactionId: [32]byte(fill(0x77, 32)), GovActionIdx: 2}
	upd := conway.ConwayProtocolParameterUpdate{
		MaxTxSize: ptr(uint(20_000)), MaxTxExUnits: &common.ExUnits{Memory: 20_000_000, Steps: 10_000_000_000},
		DRepDeposit: ptr(uint64(600_000_000)), A0: ptr(*rat(1, 4)),
	}
	act := &conway.ConwayParameterChangeGovAction{Type: uint(common.GovActionTypeParameterChange), ActionId: &prev, ParamUpdate: upd, PolicyHash: fill(0x31, 28)}
	g := WithCurrent(govDecode(govProc(t, act)), curParams())
	if g.Kind != "parameter_change" || g.Deposit != 100_000_000_000 || g.Anchor == nil || g.Anchor.URL != "https://example.test/a" ||
		g.Anchor.Hash != "12121212121212121212121212121212121212121212121212121212121212"+"12" {
		t.Fatalf("header %+v", g)
	}
	if g.Prev == nil || g.Prev.Index != 2 || g.Prev.Tx != "77777777777777777777777777777777777777777777777777777777777777"+"77" {
		t.Errorf("prev %+v", g.Prev)
	}
	if g.PolicyHash != "31313131313131313131313131313131313131313131313131313131" {
		t.Errorf("policy %q", g.PolicyHash)
	}
	want := map[string]ParamChange{
		"MaxTxSize":    {Name: "maxTxSize", Group: "network", Security: true, Unit: "bytes", New: "20,000", Current: "16,384"},
		"MaxTxExUnits": {Name: "maxTxExUnits", Group: "network", Unit: "memory units and CPU steps", New: "20,000,000 mem, 10,000,000,000 steps", Current: "16,500,000 mem, 10,000,000,000 steps"},
		"DRepDeposit":  {Name: "dRepDeposit", Group: "governance", Unit: "lovelace", New: "600,000,000", Current: "500,000,000"},
		"A0":           {Name: "a0", Group: "technical", Unit: "ratio", New: "0.25", Current: "0.3"},
	}
	if len(g.Params) != len(want) {
		t.Fatalf("params %+v", g.Params)
	}
	for _, p := range g.Params {
		w := want[p.Field]
		if p.Name != w.Name || p.Group != w.Group || p.Security != w.Security || p.Unit != w.Unit || p.New != w.New || p.Current != w.Current || p.Desc == "" {
			t.Errorf("%s: got %+v want %+v", p.Field, p, w)
		}
	}
	if got, want := Summary(g), "Change maxTxSize 16,384→20,000; 3 other params"; got != want {
		t.Errorf("summary %q want %q", got, want)
	}
}

func TestGovUnknownCurrent(t *testing.T) {
	act := &conway.ConwayParameterChangeGovAction{Type: uint(common.GovActionTypeParameterChange), ParamUpdate: conway.ConwayProtocolParameterUpdate{MaxTxExUnits: &common.ExUnits{Memory: 20_000_000, Steps: 1_000}}}
	g := govDecode(govProc(t, act))
	if len(g.Params) != 1 || g.Params[0].Current != "" || g.Params[0].Security {
		t.Fatalf("params %+v", g.Params)
	}
	if got, want := Summary(g), "Change maxTxExUnits to 20M mem"; got != want {
		t.Errorf("summary %q want %q", got, want)
	}
	// With the current value the summary shows the move, the example in the brief.
	g = WithCurrent(g, curParams())
	if got, want := Summary(g), "Change maxTxExUnits 16.5M→20M mem"; got != want {
		t.Errorf("summary %q want %q", got, want)
	}
}

func TestGovTreasury(t *testing.T) {
	a, b := govAddr(t, 0x61), govAddr(t, 0x62)
	act := &common.TreasuryWithdrawalGovAction{Type: uint(common.GovActionTypeTreasuryWithdrawal), Withdrawals: map[*common.Address]uint64{&a: 1_000_000_000, &b: 200_000_000}, PolicyHash: fill(0x32, 28)}
	g := govDecode(govProc(t, act))
	if g.Kind != "treasury_withdrawals" || len(g.Withdrawals) != 2 || g.Total != 1_200_000_000 || g.PolicyHash == "" {
		t.Fatalf("treasury %+v", g)
	}
	if !slices.IsSortedFunc(g.Withdrawals, func(x, y Withdrawal) int { return compareStr(x.Address, y.Address) }) {
		t.Errorf("withdrawals not sorted: %+v", g.Withdrawals)
	}
	if got, want := Summary(g), "Withdraw 1,200 ADA to 2 recipients"; got != want {
		t.Errorf("summary %q want %q", got, want)
	}
}

func TestGovCommittee(t *testing.T) {
	rm := common.Credential{CredType: common.CredentialTypeAddrKeyHash, Credential: common.CredentialHash(common.NewBlake2b224(fill(0x41, 28)))}
	add := common.Credential{CredType: common.CredentialTypeAddrKeyHash, Credential: common.CredentialHash(common.NewBlake2b224(fill(0x42, 28)))}
	act := &common.UpdateCommitteeGovAction{Type: uint(common.GovActionTypeUpdateCommittee), Credentials: []common.Credential{rm},
		CredEpochs: map[*common.Credential]uint64{&add: 250}, Quorum: cbor.Rat{Rat: big.NewRat(2, 3)}}
	g := govDecode(govProc(t, act))
	if g.Kind != "update_committee" || len(g.Removed) != 1 || len(g.Added) != 1 || g.Added[0].Epoch != 250 || g.Quorum != "2/3" {
		t.Fatalf("committee %+v", g)
	}
	if got, want := Summary(g), "Update committee: add 1, remove 1, quorum 2/3"; got != want {
		t.Errorf("summary %q want %q", got, want)
	}
}

func TestGovOtherKinds(t *testing.T) {
	c := &common.NewConstitutionGovAction{Type: uint(common.GovActionTypeNewConstitution)}
	c.Constitution.Anchor = common.GovAnchor{Url: "https://example.test/constitution", DataHash: [32]byte(fill(0x13, 32))}
	c.Constitution.ScriptHash = fill(0x33, 28)
	g := govDecode(govProc(t, c))
	if g.Constitution == nil || g.Constitution.Anchor.URL != "https://example.test/constitution" || g.Constitution.ScriptHash == "" {
		t.Errorf("constitution %+v", g.Constitution)
	}
	if got, want := Summary(g), "New constitution (https://example.test/constitution)"; got != want {
		t.Errorf("summary %q want %q", got, want)
	}

	h := &common.HardForkInitiationGovAction{Type: uint(common.GovActionTypeHardForkInitiation)}
	h.ProtocolVersion.Major, h.ProtocolVersion.Minor = 11, 0
	g = govDecode(govProc(t, h))
	if g.Version == nil || g.Version.Major != 11 || Summary(g) != "Hard fork to protocol version 11.0" {
		t.Errorf("hard fork %+v %q", g.Version, Summary(g))
	}

	n := &common.NoConfidenceGovAction{Type: uint(common.GovActionTypeNoConfidence)}
	if g = govDecode(govProc(t, n)); g.Kind != "no_confidence" || g.Prev != nil || Summary(g) != "No confidence in the committee" {
		t.Errorf("no confidence %+v %q", g, Summary(g))
	}
	i, _ := common.NewInfoGovAction()
	if g = govDecode(govProc(t, i)); g.Kind != "info" || Summary(g) != "Info action: a poll with no effect" {
		t.Errorf("info %+v %q", g, Summary(g))
	}
}

// The index keeps each proposal's decoded content after its block is
// evicted and drops it on rollback.
func TestIndexGovAction(t *testing.T) {
	x, _, _, rtx := fixtureChain(t, 100)
	g, err := x.GovAction(rtx, 0)
	if err != nil || g.Kind != "info" || g.Deposit != 100_000_000_000 || g.Tx != rtx {
		t.Fatalf("gov action %+v, %v", g, err)
	}
	if _, err := x.GovAction(rtx, 1); err == nil {
		t.Error("index 1 found")
	}

	x2, _, _, rtx2 := fixtureChain(t, 1)
	if g, err := x2.GovAction(rtx2, 0); err != nil || g.Kind != "info" {
		t.Errorf("after eviction %+v, %v", g, err)
	}
}

func compareStr(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// A proposal that crossed the wire decodes to the types govDecode reads.
func TestGovFromWire(t *testing.T) {
	a := govAddr(t, 0x61)
	upd := conway.ConwayProtocolParameterUpdate{MaxTxSize: ptr(uint(20_000))}
	pc := &conway.ConwayParameterChangeGovAction{Type: uint(common.GovActionTypeParameterChange), ParamUpdate: upd}
	tw := &common.TreasuryWithdrawalGovAction{Type: uint(common.GovActionTypeTreasuryWithdrawal), Withdrawals: map[*common.Address]uint64{&a: 5_000_000}}
	g := newGen(t, 7)
	x := newIndex(t, 100)
	var props []any
	for _, act := range []common.GovAction{pc, tw} {
		p := govProc(t, act)
		props = append(props, cbor.RawMessage(enc(t, p)))
	}
	raw := txSpec{body: map[uint]any{
		0: []any{[]any{fill(0x01, 32), uint32(0)}},
		1: []any{map[uint]any{0: shelleyAddr(0xB1), 1: uint64(3_000_000)}},
		2: uint64(300_000), 3: uint64(10_000), 20: props,
	}}.cbor(t)
	tx, err := conway.NewConwayTransactionFromCbor(raw)
	if err != nil {
		t.Fatal(err)
	}
	mustAdd(t, x, g.next())
	mustAdd(t, x, g.next(raw))
	hash := tx.Hash().String()
	p0, err := x.GovAction(hash, 0)
	if err != nil || p0.Kind != "parameter_change" || len(p0.Params) != 1 || p0.Params[0].New != "20,000" || !p0.Params[0].Security {
		t.Errorf("param change %+v, %v", p0, err)
	}
	p1, err := x.GovAction(hash, 1)
	if err != nil || p1.Kind != "treasury_withdrawals" || p1.Total != 5_000_000 || p1.Slot == 0 {
		t.Errorf("treasury %+v, %v", p1, err)
	}
	if err := x.Rollback(g.slotOf(0), g.hash(0)); err != nil {
		t.Fatal(err)
	}
	if _, err := x.GovAction(hash, 0); err == nil {
		t.Error("proposal outlived its block's rollback")
	}
}

// govTx encodes body as a valid transaction and decodes it.
func govTx(t *testing.T, body conway.ConwayTransactionBody) common.Transaction {
	t.Helper()
	bb, err := cbor.Encode(&body)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := cbor.Encode([]any{cbor.RawMessage(bb), map[uint]any{}, true, nil})
	if err != nil {
		t.Fatal(err)
	}
	tx, err := conway.NewConwayTransactionFromCbor(raw)
	if err != nil {
		t.Fatal(err)
	}
	return tx
}

// TestGovDocuments: the book writes again the CIP-108 document a proposal's
// anchor names and the rationale a poll vote's anchor names, keeps them by
// hash while their blocks are on the chain, reads the option off the
// vote's hash and tallies the latest answer of each voter by role. An
// anchor naming any other document gets none.
func TestGovDocuments(t *testing.T) {
	ins := []shelley.ShelleyTransactionInput{{TxId: [32]byte(fill(9, 32)), OutputIndex: 1}, {TxId: [32]byte(fill(9, 32)), OutputIndex: 0}}
	ret := govAddr(t, 0x51)
	facts := govdoc.FactsOf("info", ret, &common.InfoGovAction{}, govdoc.Nonce(ins, 0))
	poll, _ := facts.Poll()
	prop, err := conway.NewConwayProposalProcedure(100, ret, &common.InfoGovAction{Type: uint(common.GovActionTypeInfo)}, govdoc.AnchorOf(facts.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	ptx := govTx(t, conway.ConwayTransactionBody{TxInputs: conway.NewConwayTransactionInputSet(ins), TxFee: 1, TxProposalProcedures: []conway.ConwayProposalProcedure{*prop}})

	action := common.GovActionId{TransactionId: ptx.Hash(), GovActionIdx: 0}
	drep := common.Voter{Type: common.VoterTypeDRepKeyHash, Hash: [28]byte(fill(1, 28))}
	pool := common.Voter{Type: common.VoterTypeStakingPoolKeyHash, Hash: [28]byte(fill(2, 28))}
	answer := func(v common.Voter, o int) *common.GovAnchor {
		a := govdoc.AnchorOf(govdoc.Vote{Voter: v.Type, Hash: v.Hash, Action: action.TransactionId, Option: o, Poll: poll}.Bytes())
		return &a
	}
	voteTx := func(n byte, vps common.VotingProcedures) common.Transaction {
		in := []shelley.ShelleyTransactionInput{{TxId: [32]byte(fill(n, 32))}}
		return govTx(t, conway.ConwayTransactionBody{TxInputs: conway.NewConwayTransactionInputSet(in), TxFee: 1, TxVotingProcedures: vps})
	}
	first := voteTx(20, common.VotingProcedures{
		&drep: {&action: {Vote: common.GovVoteYes, Anchor: answer(drep, 0)}},
		&pool: {&action: {Vote: common.GovVoteNo, Anchor: &common.GovAnchor{Url: "x", DataHash: [32]byte{1}}}},
	})
	last := len(poll.Options) - 1
	revote := voteTx(21, common.VotingProcedures{&drep: {&action: {Vote: common.GovVoteAbstain, Anchor: answer(drep, last)}}})

	b := newGovBook()
	b.add([32]byte{1}, 10, []common.Transaction{ptx})
	b.add([32]byte{2}, 11, []common.Transaction{first})
	b.add([32]byte{3}, 12, []common.Transaction{revote})

	k := govKey{action.TransactionId, 0}
	if g := b.acts[k]; g.Title != facts.Title() || g.Abstract == "" || g.Poll == nil {
		t.Fatalf("action %+v", g)
	}
	if d := b.docs[govdoc.Hash(facts.Bytes())]; d == nil || string(d.raw) != string(facts.Bytes()) {
		t.Fatal("proposal document not kept")
	}

	notes := b.notes[k]
	if len(notes) != 3 {
		t.Fatalf("notes %+v", notes)
	}
	for _, n := range notes {
		if n.Role == "spo" && n.Option != nil || n.Role == "drep" && n.Option == nil {
			t.Errorf("note %+v", n)
		}
	}
	tally := b.tally(k)
	if tally[last]["drep"] != 1 || tally[0]["drep"] != 0 {
		t.Errorf("tally %v: want the DRep's latest answer, option %d", tally, last)
	}
	if len(b.docs) != 3 {
		t.Errorf("%d documents kept, want the proposal's and two rationales", len(b.docs))
	}

	b.drop([32]byte{3})
	b.drop([32]byte{2})
	if len(b.docs) != 1 {
		t.Errorf("%d documents after dropping the votes, want the proposal's", len(b.docs))
	}
	b.drop([32]byte{1})
	if len(b.docs) != 0 {
		t.Errorf("%d documents after dropping every block", len(b.docs))
	}
}
