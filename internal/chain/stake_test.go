package chain

import (
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/conway"
)

// foreignStaked is an address whose payment key (5) the book does not name,
// staked to credential n, which it does.
func foreignStaked(t testing.TB, n byte) common.Address {
	t.Helper()
	p, s := hash224(5), hash224(n)
	a, err := common.NewAddressFromParts(common.AddressTypeKeyKey, common.AddressNetworkTestnet, p[:], s[:])
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func rewardAddr(t testing.TB, n byte) common.Address {
	t.Helper()
	s := hash224(n)
	a, err := common.NewAddressFromParts(common.AddressTypeNoneKey, common.AddressNetworkTestnet, nil, s[:])
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// stakeView: actor 1 (5000) delegates to pool 9, actor 2 (3000) votes for
// DRep 8. Each credential also has an output at a payment key the book does
// not name, a reward balance and the deposit of an open proposal returning
// to it; credential 2 has an enacted proposal's deposit too, which the
// ledger has refunded.
func stakeView(t *testing.T) (*View, Block) {
	t.Helper()
	v, chain := delegated(t, 10)
	v.cfg.GovLifetime = 5
	v.rewards[hash224(1)], v.rewards[hash224(2)] = 10, 40
	d := hash224(8)
	b2 := nextAt(&chain[0], 2, 2,
		certTx(70, &common.RegistrationDrepCertificate{DrepCredential: credOf(8)}),
		certTx(71, &common.VoteDelegationCertificate{
			StakeCredential: credOf(2), Drep: common.Drep{Type: common.DrepTypeAddrKeyHash, Credential: d[:]},
		}),
		mkTx(txid(72), nil, pay{foreignStaked(t, 1), 600}, pay{foreignStaked(t, 2), 700}),
		Tx{Hash: txid(73), Proposals: []Proposal{
			{ID: GovID{Tx: txid(73)}, Type: "info", Pools: true, Deposit: 200, Return: hash224(1)},
			{ID: GovID{Tx: txid(73), Index: 1}, Type: "info", Pools: true, Deposit: 500, Return: hash224(2)},
			{ID: GovID{Tx: txid(73), Index: 2}, Type: "info", Pools: true, Deposit: 900, Return: hash224(2)},
		}},
	)
	mustApply(t, v, b2)
	x := v.props[GovID{Tx: txid(73), Index: 2}]
	x.enacted = true
	v.props[GovID{Tx: txid(73), Index: 2}] = x
	return v, b2
}

// Voting stake follows formal-ledger-specifications f8059737f1db,
// src/Ledger/Conway/Specification/Epoch.lagda.md: a DRep's is
// VDelegDelegatedStake.calculate, the sum over the credentials delegating
// to it of stakePerCredential (every UTxO output staked to the credential,
// whatever its payment part, plus stakeFromGADeposits for the proposals
// returning to it, plus its reward balance); a pool's is
// calculatePoolDelegatedStakeForVoting, its delegated stake plus the
// deposits returning to its delegators. Ratify.lagda.md counts votes with
// these (StakeDistrs). The view once counted only outputs at addresses its
// book names, and no rewards or deposits.
func TestVotingPowerIsStakePerCredential(t *testing.T) {
	t.Parallel()
	v, _ := stakeView(t)
	drep, pool := Voter{Kind: common.VoterTypeDRepKeyHash, Hash: hash224(8)}, Voter{Kind: common.VoterTypeStakingPoolKeyHash, Hash: hash224(9)}
	if got, want := v.VotingPower(drep), uint64(3000+700+40+500); got != want {
		t.Errorf("DRep power %d, want %d: UTxO 3000 + foreign-payment UTxO 700 + rewards 40 + open deposit 500", got, want)
	}
	if got, want := v.VotingPower(pool), uint64(5000+600+10+200); got != want {
		t.Errorf("pool power %d, want %d: UTxO 5000 + foreign-payment UTxO 600 + rewards 10 + open deposit 200", got, want)
	}
}

// The outputs staked to a book credential at a payment key the book does
// not name survive a restart from Snapshot, and a rollback removes them.
func TestStakedOutputsRestartAndRollback(t *testing.T) {
	t.Parallel()
	v, b2 := stakeView(t)
	drep := Voter{Kind: common.VoterTypeDRepKeyHash, Hash: hash224(8)}
	want := v.VotingPower(drep)

	r, err := New(v.cfg, v.Snapshot())
	if err != nil {
		t.Fatal(err)
	}
	if got := r.VotingPower(drep); got != want {
		t.Errorf("restarted DRep power %d, want %d", got, want)
	}
	if got := len(r.UtxosOf(2)); got != 1 {
		t.Errorf("restarted actor 2 owns %d outputs, want 1: a staked output has no owner", got)
	}

	spend := next(&b2, 3, mkTx(txid(74), []Ref{{Tx: txid(72), Index: 1}}))
	mustApply(t, v, spend)
	if got := v.VotingPower(drep); got != want-700 {
		t.Errorf("after spending the staked output DRep power %d, want %d", got, want-700)
	}
	if _, err := v.Rollback(b2.Point); err != nil {
		t.Fatal(err)
	}
	if got := v.VotingPower(drep); got != want {
		t.Errorf("rolled back the spend: DRep power %d, want %d", got, want)
	}
	if _, err := v.Rollback(v.Settled()); err != nil {
		t.Fatal(err)
	}
	if n := len(v.staked); n != 0 {
		t.Errorf("rolled back the outputs' block: %d staked outputs left", n)
	}
}

// proposalOf keeps the stake credential of the return address, which
// stakeFromGADeposits credits the deposit to.
func TestProposalReturn(t *testing.T) {
	t.Parallel()
	p := proposalOf(GovID{}, conway.ConwayProposalProcedure{PPDeposit: 100, PPRewardAccount: rewardAddr(t, 2)}, [32]byte{})
	if p.Return != hash224(2) {
		t.Fatalf("Return %x, want credential 2", p.Return[:4])
	}
}
