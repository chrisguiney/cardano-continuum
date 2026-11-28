package build

import (
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/common"

	"github.com/chrisguiney/cardano-continuum/internal/contract"
	"github.com/chrisguiney/cardano-continuum/internal/fakechain"
	"github.com/chrisguiney/cardano-continuum/internal/keys"
)

// The builder's scripts come from the Aiken registry: the same bytes and
// hash the blueprint holds.
func TestScriptsComeFromTheRegistry(t *testing.T) {
	t.Parallel()
	for name, s := range map[string]Script{"always_succeeds": AlwaysSucceeds, "free_mint": FreeMint} {
		v, ok := contract.Named(name)
		if !ok {
			t.Fatalf("registry has no %s", name)
		}
		if s.Validator != name || s.Language != 3 || s.Hash() != v.Hash {
			t.Fatalf("%s: validator %q language %d hash %s, registry %s", name, s.Validator, s.Language, s.Hash(), v.Hash)
		}
		if _, ok := s.Witness().(common.PlutusV3Script); !ok {
			t.Fatalf("%s: witness is %T, want a PlutusV3 script", name, s.Witness())
		}
	}
}

func TestContractTemplates(t *testing.T) {
	t.Parallel()
	for i, want := range []string{"always_succeeds", "vesting", "escrow", "vesting", "escrow"} {
		c := Contract(uint64(i))
		if c.Validator != want || Template(uint64(i)) != want {
			t.Fatalf("contract %d is %q (template %q), want %q", i, c.Validator, Template(uint64(i)), want)
		}
		got, ok := Lookup(c.Hash())
		if !ok || got.Name != c.Name {
			t.Fatalf("Lookup(contract %d) = %q, %v", i, got.Name, ok)
		}
	}
	if Contract(3).Name != "vesting#3" {
		t.Fatalf("contract 3 is named %q", Contract(3).Name)
	}
}

// vestingLock locks amount at contract 1 for alice, claimable from until.
func (h *harness) vestingLock(amount uint64, until int64) common.Utxo {
	h.t.Helper()
	c := Contract(1)
	owner := h.alice.PaymentKeyHash()
	d := contract.VestingDatum{Owner: owner[:], LockUntil: until}
	got, err := h.b.Plutus().Lock(ctx, h.alice, Lock{Spend: h.spend(), Script: c, Amount: amount, Datum: common.Datum{Data: d.Data()}})
	if err != nil {
		h.t.Fatal(err)
	}
	h.commit(got)
	for _, u := range h.chain.UtxosAt(c.Address(0)) {
		if u.Id.Id() == got.ID {
			return u
		}
	}
	h.t.Fatal("vesting output not found")
	return common.Utxo{}
}

func TestVestingClaim(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	if err := h.chain.AdvanceTo(10); err != nil {
		t.Fatal(err)
	}
	now := h.chain.Slot()
	locked := h.vestingLock(6_000_000, h.b.SlotTime(now))
	owner := common.Blake2b224(h.alice.PaymentKeyHash())

	early := Unlock{Spend: h.spend(), Script: Contract(1), Locked: locked, Redeemer: unitDatum(), Signers: []common.Blake2b224{owner}, From: now - 1}
	if _, err := h.b.Plutus().Unlock(ctx, h.alice, early); err == nil {
		t.Fatal("built a claim valid from before the deadline")
	}
	unsigned := Unlock{Spend: h.spend(), Script: Contract(1), Locked: locked, Redeemer: unitDatum(), From: now}
	if _, err := h.b.Plutus().Unlock(ctx, h.alice, unsigned); err == nil {
		t.Fatal("built a claim the owner does not sign")
	}

	sp := h.spend()
	claim := Unlock{Spend: sp, Script: Contract(1), Locked: locked, Redeemer: unitDatum(), Signers: []common.Blake2b224{owner}, From: now}
	got, err := h.b.Plutus().Unlock(ctx, h.alice, claim)
	if err != nil {
		t.Fatal(err)
	}
	all := append(append([]common.Utxo(nil), sp.Inputs...), locked)
	h.checkExUnits(got, all)

	runs, err := h.b.Runs(got.Tx, all)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 {
		t.Fatalf("%d runs, want 1", len(runs))
	}
	r := runs[0]
	if r.Validator != "vesting" || r.Instance != "vesting#1" || r.Purpose != contract.Spend || r.Script != Contract(1).Hash().String() {
		t.Fatalf("run %+v", r)
	}
	if !r.OK || r.Error != "" || r.Used.Mem == 0 || r.Used.Mem > r.Declared.Mem || r.Used.Steps > r.Declared.Steps {
		t.Fatalf("run %+v did not pass within its declared units", r)
	}
	if r.Datum == "" || !strings.Contains(r.DatumJSON, "constructor") || r.Redeemer == "" {
		t.Fatalf("run %+v lacks its datum or redeemer", r)
	}
	h.commit(got)
}

// escrowLock locks amount at contract 2 from alice for beneficiary,
// refundable from deadline.
func (h *harness) escrowLock(amount uint64, beneficiary keys.Wallet, deadline int64) common.Utxo {
	h.t.Helper()
	c := Contract(2)
	dep, ben := h.alice.PaymentKeyHash(), beneficiary.PaymentKeyHash()
	d := contract.EscrowDatum{Depositor: dep[:], Beneficiary: ben[:], Deadline: deadline}
	got, err := h.b.Plutus().Lock(ctx, h.alice, Lock{Spend: h.spend(), Script: c, Amount: amount, Datum: common.Datum{Data: d.Data()}})
	if err != nil {
		h.t.Fatal(err)
	}
	h.commit(got)
	for _, u := range h.chain.UtxosAt(c.Address(0)) {
		if u.Id.Id() == got.ID {
			return u
		}
	}
	h.t.Fatal("escrow output not found")
	return common.Utxo{}
}

// fund pays w amount from alice and returns w's spend.
func (h *harness) fund(w keys.Wallet, amount uint64) Spend {
	h.t.Helper()
	got, err := h.b.Pay(ctx, h.alice, Payment{Inputs: h.spend().Inputs, TTL: h.chain.Slot() + 1000, To: w.Address(), Amount: amount})
	if err != nil {
		h.t.Fatal(err)
	}
	h.commit(got)
	return Spend{Inputs: h.chain.UtxosAt(w.Address()), TTL: h.chain.Slot() + 1000}
}

// Two parties: bob claims a release alice approves by co-signing; alice
// takes back a deposit only from its deadline.
func TestEscrowTwoParties(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	bob := h.store.Wallet(2)
	bobSpend := h.fund(bob, 40_000_000)
	alice := h.alice.PaymentSigner()
	release := common.Datum{Data: contract.Release.Data()}

	locked := h.escrowLock(5_000_000, bob, h.b.SlotTime(h.chain.Slot()+1000))
	alone := Unlock{Spend: bobSpend, Script: Contract(2), Locked: locked, Redeemer: release}
	if _, err := h.b.Plutus().Unlock(ctx, bob, alone); err == nil {
		t.Fatal("built a release the depositor does not sign")
	}

	claim := Unlock{Spend: bobSpend, Script: Contract(2), Locked: locked, Redeemer: release, CoSigners: []keys.Signer{alice}}
	got, err := h.b.Plutus().Unlock(ctx, bob, claim)
	if err != nil {
		t.Fatal(err)
	}
	h.checkExUnits(got, append(append([]common.Utxo(nil), bobSpend.Inputs...), locked))
	if !slices.Contains(got.Signers, alice.KeyHash()) {
		t.Fatalf("release signers %x lack the depositor", got.Signers)
	}
	h.commit(got)

	now := h.chain.Slot()
	locked = h.escrowLock(5_000_000, bob, h.b.SlotTime(now+20))
	refund := common.Datum{Data: contract.Refund.Data()}
	me := []common.Blake2b224{common.Blake2b224(h.alice.PaymentKeyHash())}
	early := Unlock{Spend: h.spend(), Script: Contract(2), Locked: locked, Redeemer: refund, Signers: me, From: now + 19}
	if _, err := h.b.Plutus().Unlock(ctx, h.alice, early); err == nil {
		t.Fatal("built a refund before the deadline")
	}
	if err := h.chain.AdvanceTo(now + 21); err != nil {
		t.Fatal(err)
	}
	back, err := h.b.Plutus().Unlock(ctx, h.alice, Unlock{Spend: h.spend(), Script: Contract(2), Locked: locked, Redeemer: refund, Signers: me, From: now + 20})
	if err != nil {
		t.Fatal(err)
	}
	h.commit(back)
}

// A redeemer declaring fewer units than its script spends is a failed
// run, with the units it did spend.
func TestRunsReportAnUnderBudget(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	_, locked := h.lock(7_000_000)
	sp := h.spend()
	bs, err := h.b.Plutus().unlockSpec(Unlock{Spend: sp, Script: AlwaysSucceeds, Locked: locked, Redeemer: unitDatum()}, &common.ExUnits{Memory: 1, Steps: 1})
	if err != nil {
		t.Fatal(err)
	}
	bad, err := h.b.finish(ctx, h.alice, bs)
	if err != nil {
		t.Fatal(err)
	}
	runs, err := h.b.Runs(bad.Tx, append(append([]common.Utxo(nil), sp.Inputs...), locked))
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 || runs[0].OK || runs[0].Error == "" || runs[0].Used.Mem <= runs[0].Declared.Mem || runs[0].Validator != "always_succeeds" {
		t.Fatalf("runs %+v", runs)
	}
}

// disbursementLock locks amount at the disbursement contract for alice,
// overseen by admin, drawable from next in tranches.
func disbursementLock(h *harness, amount uint64, admin keys.Wallet, next int64, tranche int64) (common.Utxo, contract.DisbursementDatum) {
	h.t.Helper()
	me, ad := h.alice.PaymentKeyHash(), admin.PaymentKeyHash()
	d := contract.DisbursementDatum{Beneficiary: me[:], Administrator: ad[:], Next: next, Period: 10_000, Tranche: tranche}
	got, err := h.b.Plutus().Lock(ctx, h.alice, Lock{Spend: h.spend(), Script: Disbursement, Amount: amount, Datum: common.Datum{Data: d.Data()}})
	if err != nil {
		h.t.Fatal(err)
	}
	h.commit(got)
	for _, u := range h.chain.UtxosAt(Disbursement.Address(0)) {
		if u.Id.Id() == got.ID {
			return u, d
		}
	}
	h.t.Fatal("disbursement output not found")
	return common.Utxo{}, d
}

// The beneficiary draws a tranche with the administrator's signature,
// paying the rest back with the next milestone, then the last tranche
// with nothing paid back; a draw without moving the milestone, or before
// it, does not build.
func TestDisbursementDraws(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	admin := h.store.Wallet(2)
	co := []keys.Signer{admin.PaymentSigner()}
	me := []common.Blake2b224{common.Blake2b224(h.alice.PaymentKeyHash())}
	// Slot 0 cannot be a validity start (Unlock.From).
	if err := h.chain.AdvanceTo(10); err != nil {
		t.Fatal(err)
	}
	now := h.chain.Slot()
	locked, d := disbursementLock(h, 12_000_000, admin, h.b.SlotTime(now), 6_000_000)

	next := d
	next.Next += d.Period
	early := Unlock{Spend: h.spend(), Script: Disbursement, Locked: locked, Redeemer: unitDatum(), Signers: me, CoSigners: co, From: now - 1,
		Rest: 6_000_000, RestDatum: common.Datum{Data: next.Data()}}
	if _, err := h.b.Plutus().Unlock(ctx, h.alice, early); err == nil {
		t.Fatal("built a draw before its milestone")
	}
	stale := Unlock{Spend: h.spend(), Script: Disbursement, Locked: locked, Redeemer: unitDatum(), Signers: me, CoSigners: co, From: now,
		Rest: 6_000_000, RestDatum: common.Datum{Data: d.Data()}}
	if _, err := h.b.Plutus().Unlock(ctx, h.alice, stale); err == nil {
		t.Fatal("built a draw that leaves the milestone where it was")
	}

	draw := Unlock{Spend: h.spend(), Script: Disbursement, Locked: locked, Redeemer: unitDatum(), Signers: me, CoSigners: co, From: now,
		Rest: 6_000_000, RestDatum: common.Datum{Data: next.Data()}}
	got, err := h.b.Plutus().Unlock(ctx, h.alice, draw)
	if err != nil {
		t.Fatal(err)
	}
	h.commit(got)

	rest := h.chain.UtxosAt(Disbursement.Address(0))
	if len(rest) != 1 || rest[0].Output.Amount().Uint64() != 6_000_000 {
		t.Fatalf("after the first draw %d outputs at the contract", len(rest))
	}
	if err := h.chain.AdvanceTo(h.chain.Slot() + 12); err != nil {
		t.Fatal(err)
	}
	last := Unlock{Spend: h.spend(), Script: Disbursement, Locked: rest[0], Redeemer: unitDatum(), Signers: me, CoSigners: co, From: h.chain.Slot()}
	got, err = h.b.Plutus().Unlock(ctx, h.alice, last)
	if err != nil {
		t.Fatal(err)
	}
	h.commit(got)
	if n := len(h.chain.UtxosAt(Disbursement.Address(0))); n != 0 {
		t.Fatalf("%d outputs left after the last draw", n)
	}
}

// A withdrawal can pay the reward straight into a script output: the
// award lands at the disbursement contract with its datum, and the
// change pays only the fee.
func TestWithdrawalIntoAScript(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	me := h.alice.PaymentKeyHash()
	d := contract.DisbursementDatum{Beneficiary: me[:], Administrator: me[:], Next: 1, Period: 1, Tranche: 1}
	sp := h.spend()
	wd := Withdrawal{Spend: sp, Amount: 50_000_000, Into: &Disbursement, Datum: common.Datum{Data: d.Data()}}
	got, err := h.b.Stake().Withdraw(ctx, h.alice, wd)
	if err != nil {
		t.Fatal(err)
	}
	tx := h.check(got, sp.Inputs, want{signers: []keys.Credential{h.alice.PaymentKeyHash(), h.alice.StakeKeyHash()}},
		func() (Built, error) { return h.b.Stake().Withdraw(ctx, h.alice, wd) })

	var at int
	for _, o := range tx.Outputs() {
		if o.Address().String() == Disbursement.Address(0).String() && o.Amount().Uint64() == 50_000_000 && o.Datum() != nil {
			at++
		}
	}
	if at != 1 {
		t.Fatalf("%d award outputs at the disbursement contract", at)
	}
}

// market is the one output at the market address, and its datum.
func market(h *harness) (common.Utxo, contract.MarketDatum) {
	h.t.Helper()
	us := h.chain.UtxosAt(Market.Address(0))
	if len(us) != 1 {
		h.t.Fatalf("%d outputs at the market", len(us))
	}
	d, ok := MarketDatumOf(us[0])
	if !ok {
		h.t.Fatal("the market output does not hold its datum's reserves")
	}
	return us[0], d
}

func TestFillKeepsTheProduct(t *testing.T) {
	t.Parallel()
	d := contract.MarketDatum{Ada: 1_000_000, Tokens: 5_000}
	for _, buy := range []bool{true, false} {
		next, out, err := Fill(d, buy, 1_000)
		if err != nil || out == 0 {
			t.Fatalf("buy %v: %v, out %d", buy, err, out)
		}
		if next.Ada*next.Tokens < d.Ada*d.Tokens {
			t.Fatalf("buy %v: product fell from %d to %d", buy, d.Ada*d.Tokens, next.Ada*next.Tokens)
		}
	}
	if _, _, err := Fill(d, true, 0); err == nil {
		t.Fatal("filled an empty trade")
	}
}

// Two traders race for the market: both build against the same output,
// the first lands, the second is refused with BadInputs (phase 1, so no
// collateral is taken) and, rebuilt against the market the first left,
// lands too. A sale mints the tokens it sells.
func TestMarketRace(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	bob, carol := h.store.Wallet(2), h.store.Wallet(3)
	h.fund(bob, 60_000_000)
	h.fund(carol, 60_000_000)
	openMarket(h, 100_000_000, 50_000)
	m, d := market(h)

	first, err := h.b.Markets().Trade(ctx, bob, Trade{Spend: spendOf(h, bob), Pool: m, Datum: d, Buy: true, Amount: 10_000_000})
	if err != nil {
		t.Fatal(err)
	}
	second, err := h.b.Markets().Trade(ctx, carol, Trade{Spend: spendOf(h, carol), Pool: m, Datum: d, Buy: true, Amount: 5_000_000})
	if err != nil {
		t.Fatal(err)
	}
	h.commit(first)
	h.rejects(second.Tx, fakechain.BadInputs)
	if left := h.chain.UtxosAt(carol.Address()); len(left) != 1 || left[0].Output.Amount().Uint64() != 60_000_000 {
		t.Fatalf("the loser's outputs changed: %d", len(left))
	}

	m, d = market(h)
	again, err := h.b.Markets().Trade(ctx, carol, Trade{Spend: spendOf(h, carol), Pool: m, Datum: d, Buy: true, Amount: 5_000_000})
	if err != nil {
		t.Fatal(err)
	}
	h.commit(again)

	m, d = market(h)
	sale, err := h.b.Markets().Trade(ctx, bob, Trade{Spend: spendOf(h, bob), Pool: m, Datum: d, Amount: 2_000})
	if err != nil {
		t.Fatal(err)
	}
	h.commit(sale)
	if _, after := market(h); after.Shares != d.Shares {
		t.Fatalf("a trade moved the shares from %d to %d", d.Shares, after.Shares)
	}
}

// The opener holds the pool's shares less the locked minimum; anyone may
// deposit at the pool's ratio for shares in proportion and redeem them
// for their part of both reserves.
func TestMarketLiquidity(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	bob := h.store.Wallet(2)
	h.fund(bob, 200_000_000)
	openMarket(h, 100_000_000, 1_000_000)
	m, d := market(h)

	// sqrt(1e8 * 1e6) = 1e7.
	if d.Shares != 10_000_000 {
		t.Fatalf("opened with %d shares, want 10000000", d.Shares)
	}
	if got := sharesOf(h, h.alice, d); got != uint64(d.Shares)-MinimumShares {
		t.Fatalf("opener holds %d shares, want %d", got, uint64(d.Shares)-MinimumShares)
	}

	dep, err := h.b.Markets().Deposit(ctx, bob, Deposit{Spend: spendOf(h, bob), Pool: m, Datum: d, Ada: 50_000_000})
	if err != nil {
		t.Fatal(err)
	}
	h.commit(dep)
	m, after := market(h)
	if after.Ada != d.Ada+50_000_000 || after.Tokens != d.Tokens+500_000 || after.Shares != d.Shares+5_000_000 {
		t.Fatalf("after a half deposit %+v, before %+v", after, d)
	}
	if got := sharesOf(h, bob, after); got != 5_000_000 {
		t.Fatalf("depositor holds %d shares, want 5000000", got)
	}

	wd, err := h.b.Markets().Withdraw(ctx, bob, Withdraw{Spend: spendOf(h, bob), Pool: m, Datum: after, Shares: 2_000_000})
	if err != nil {
		t.Fatal(err)
	}
	h.commit(wd)
	_, last := market(h)
	if last.Ada != after.Ada-20_000_000 || last.Tokens != after.Tokens-200_000 || last.Shares != after.Shares-2_000_000 {
		t.Fatalf("after a withdrawal %+v, before %+v", last, after)
	}
	if got := sharesOf(h, bob, last); got != 3_000_000 {
		t.Fatalf("after burning, depositor holds %d shares, want 3000000", got)
	}
}

// A withdrawal of more shares than the wallet's inputs hold cannot be
// built, and a deposit too small for one share is refused.
func TestMarketLiquidityBounds(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	bob := h.store.Wallet(2)
	h.fund(bob, 60_000_000)
	openMarket(h, 100_000_000, 1_000_000)
	m, d := market(h)

	if _, err := h.b.Markets().Withdraw(ctx, bob, Withdraw{Spend: spendOf(h, bob), Pool: m, Datum: d, Shares: 1}); !errors.Is(err, ErrNoShares) {
		t.Fatalf("withdrew shares bob does not hold: %v", err)
	}
	if _, err := h.b.Markets().Deposit(ctx, bob, Deposit{Spend: spendOf(h, bob), Pool: m, Datum: d, Ada: 1}); !errors.Is(err, ErrMarketDrained) {
		t.Fatalf("deposited for no share: %v", err)
	}
}

func TestLiquidityArithmetic(t *testing.T) {
	t.Parallel()
	d := contract.MarketDatum{Ada: 1_000, Tokens: 4_000, Shares: 2_000}
	cases := []struct {
		ada            uint64
		tokens, shares uint64
	}{
		{ada: 100, tokens: 400, shares: 200},
		// 33 * 4000 / 1000 = 132 tokens, rounded up so the token side
		// never bounds the shares below the ADA side's 66.
		{ada: 33, tokens: 132, shares: 66},
		{ada: 1, tokens: 4, shares: 2},
	}
	for _, c := range cases {
		tok, sh := Shares(d, c.ada)
		if tok != c.tokens || sh != c.shares {
			t.Errorf("Shares(%d) = %d tokens, %d shares; want %d, %d", c.ada, tok, sh, c.tokens, c.shares)
		}
	}

	if ada, tok := Redeem(d, 500); ada != 250 || tok != 1_000 {
		t.Errorf("Redeem(500) = %d, %d; want 250, 1000", ada, tok)
	}
	if ada, tok := Redeem(d, 3); ada != 1 || tok != 6 {
		t.Errorf("Redeem(3) = %d, %d; want 1, 6 (rounded down)", ada, tok)
	}
	for _, c := range []struct{ ada, tokens, root uint64 }{{4_000, 1_000, 2_000}, {10, 10, 10}, {2, 1, 1}, {100_000_000, 1_000_000, 10_000_000}} {
		if got := Root(c.ada, c.tokens); got != c.root {
			t.Errorf("Root(%d, %d) = %d, want %d", c.ada, c.tokens, got, c.root)
		}
	}
}

// PoolID must name a pool as the validator does (market.ak pool_id):
// blake2b-224 of the index byte pushed in front of the transaction id. The
// vector is pool_id(#"0102", 0), checked in market.ak's test_pool_id.
func TestPoolID(t *testing.T) {
	t.Parallel()
	got := hex.EncodeToString(PoolID([]byte{1, 2}, 0))
	if got != poolVector {
		t.Fatalf("PoolID = %s, want %s", got, poolVector)
	}
}

// poolVector is market.ak's pool_id(#"0102", 0).
const poolVector = "495734948024c1ac1cc6dce8d3ab2aad5b8c4194203aaaa460af9437"

// openMarket opens the market from alice with ada and tokens.
func openMarket(h *harness, ada, tokens uint64) {
	h.t.Helper()
	got, err := h.b.Markets().Open(ctx, h.alice, Open{Spend: h.spend(), Ada: ada, Tokens: tokens})
	if err != nil {
		h.t.Fatal(err)
	}
	h.commit(got)
}

// spendOf offers every UTxO w holds on h's confirmed chain.
func spendOf(h *harness, w keys.Wallet) Spend {
	return Spend{Inputs: h.chain.UtxosAt(w.Address()), TTL: h.chain.Slot() + 1000}
}

// sharesOf is the quantity of d's share token w holds on h's chain.
func sharesOf(h *harness, w keys.Wallet, d contract.MarketDatum) uint64 {
	var n uint64
	for _, u := range h.chain.UtxosAt(w.Address()) {
		n += SharesIn(u, d)
	}
	return n
}

// A trade whose fill at the pool's reserves is below its MinOut is not
// built: the price moved past the trader's tolerance. At exactly its
// MinOut it is.
func TestTradeMinOut(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	bob := h.store.Wallet(2)
	h.fund(bob, 60_000_000)
	openMarket(h, 100_000_000, 1_000_000)
	m, d := market(h)

	_, out, err := Fill(d, true, 10_000_000)
	if err != nil {
		t.Fatal(err)
	}
	tr := Trade{Spend: spendOf(h, bob), Pool: m, Datum: d, Buy: true, Amount: 10_000_000, MinOut: out + 1}
	if _, err := h.b.Markets().Trade(ctx, bob, tr); !errors.Is(err, ErrSlippage) {
		t.Fatalf("built a fill of %d below its minimum %d: %v", out, out+1, err)
	}
	tr.MinOut = out
	got, err := h.b.Markets().Trade(ctx, bob, tr)
	if err != nil {
		t.Fatal(err)
	}
	h.commit(got)
}
