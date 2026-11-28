package mistake

import (
	"bytes"
	"context"
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"

	"github.com/chrisguiney/cardano-continuum/internal/build"
	"github.com/chrisguiney/cardano-continuum/internal/contract"
	"github.com/chrisguiney/cardano-continuum/internal/fakechain"
	"github.com/chrisguiney/cardano-continuum/internal/submit"
)

// contractCase is one correct transaction against a registry contract, and
// the outputs its inputs spend.
type contractCase struct {
	name  string
	built build.Built
	utxos []common.Utxo
}

// sampledOnContracts are the mistakes the engine may make on a contract
// transaction: every applicable one but wrong_datum, which the engine never
// samples because the registry's vesting and free_mint scripts ignore
// their redeemer, and the withheld ones. double_submit sends the same
// bytes, so it changes nothing a script sees.
func sampledOnContracts(tx []byte, c Ctx) KindSet {
	s := Applicable(tx, c).Without(Of(WrongDatum, DoubleSubmit))
	for _, k := range Kinds() {
		if Withheld(k) != "" {
			s = s.Without(Of(k))
		}
	}

	return s
}

// phase2Edit reports a mistake whose own class is a script failure, or
// whose edit leaves the script context unbuildable (stale_input's missing
// input is CollectErrors): every other mistake must leave the script
// passing, or the node adds ValidationTagMismatch to its class.
func phase2Edit(k Kind) bool {
	c, _ := ClassOf(k)
	return c == submit.ValidationTagMismatch || k == StaleInput || k == ExUnitsOverDeclared
}

// TestMistakesOnContracts injects each mistake the engine samples into a
// vesting claim, market trades and a provision, and a free_mint mint (the
// market's opening), and checks the oracle's verdict against the fake
// chain's answer. A mistake that edits outputs, the fee or the validity
// interval must not make the script fail, since a node evaluates phase 2
// beside phase-1 failures: each such mutant's scripts are run to show they
// still pass.
func TestMistakesOnContracts(t *testing.T) {
	t.Parallel()
	wd, c := fakeWorld(t)
	ctx := context.Background()
	// The engine's stale input sorts after every real one, so the
	// redeemers' input indices still point at the script inputs.
	wd.spent = shelley.ShelleyTransactionInput{TxId: common.Blake2b256(bytes.Repeat([]byte{0xff}, 32))}

	open, err := wd.b.Markets().Open(ctx, wd.w, build.Open{Spend: wd.spend(t), Ada: 100_000_000, Tokens: 50_000})
	if err != nil {
		t.Fatal(err)
	}
	cases := []contractCase{{name: "market open", built: open, utxos: wd.funds}}
	wd.check(t, cases[0])
	wd.commit(t, open)

	locked := wd.vestingLock(t, c)
	owner := common.Blake2b224(wd.w.PaymentKeyHash())
	claim, err := wd.b.Plutus().Unlock(ctx, wd.w, build.Unlock{
		Spend: wd.spend(t), Script: build.Contract(1), Locked: locked, Redeemer: unitDatum(),
		Signers: []common.Blake2b224{owner}, From: c.Slot(),
	})
	if err != nil {
		t.Fatal(err)
	}
	wd.check(t, contractCase{name: "vesting claim", built: claim, utxos: append(wd.funds, locked)})

	pool, d := marketOf(t, c)
	buy, err := wd.b.Markets().Trade(ctx, wd.w, build.Trade{Spend: wd.spend(t), Pool: pool, Datum: d, Buy: true, Amount: 10_000_000})
	if err != nil {
		t.Fatal(err)
	}
	wd.check(t, contractCase{name: "market buy", built: buy, utxos: append(wd.funds, pool)})

	deposit, err := wd.b.Markets().Deposit(ctx, wd.w, build.Deposit{Spend: wd.spend(t), Pool: pool, Datum: d, Ada: 20_000_000})
	if err != nil {
		t.Fatal(err)
	}
	wd.check(t, contractCase{name: "market deposit", built: deposit, utxos: append(wd.funds, pool)})

	withdraw, err := wd.b.Markets().Withdraw(ctx, wd.w, build.Withdraw{Spend: wd.spend(t), Pool: pool, Datum: d, Shares: 100_000})
	if err != nil {
		t.Fatal(err)
	}
	wd.check(t, contractCase{name: "market withdraw", built: withdraw, utxos: append(wd.funds, pool)})

	wd.commit(t, buy)
	pool, d = marketOf(t, c)
	sell, err := wd.b.Markets().Trade(ctx, wd.w, build.Trade{Spend: wd.spend(t), Pool: pool, Datum: d, Amount: 2_000})
	if err != nil {
		t.Fatal(err)
	}
	wd.check(t, contractCase{name: "market sell", built: sell, utxos: append(wd.funds, pool)})
}

// check injects every sampled mistake into cc, one at a time.
func (wd *world) check(t *testing.T, cc contractCase) {
	t.Helper()
	ks := sampledOnContracts(cc.built.Tx, wd.ctx(t))
	if !ks.Has(OutputTooSmall) || !ks.Has(FeeTooSmall) {
		t.Fatalf("%s: sampled %v lacks the output and fee edits the audit is for", cc.name, ks)
	}

	for _, k := range ks.Kinds() {
		tx, want, err := Inject(cc.built.Tx, Of(k), wd.ctx(t))
		if err != nil {
			t.Fatalf("%s %v: inject: %v", cc.name, k, err)
		}

		// Every sampled mistake here carries a class, so an acceptance is
		// already a mismatch, and it spends what the later cases build on.
		want = WithCollectErrors(want, tx)
		o := wd.c.send(t, tx)
		if o.Verdict == submit.Accepted {
			t.Fatalf("%s %v: accepted, expected %v", cc.name, k, want)
		}

		if !want.Pass(o) {
			t.Errorf("%s %v: expected %v, got %s", cc.name, k, want, outcomeText(o))
		}

		if phase2Edit(k) {
			continue
		}

		wd.scriptsPass(t, cc, k, tx)
	}
}

// scriptsPass fails t unless every script of tx passes.
func (wd *world) scriptsPass(t *testing.T, cc contractCase, k Kind, tx []byte) {
	t.Helper()
	runs, err := wd.b.Runs(tx, cc.utxos)
	if err != nil {
		t.Fatalf("%s %v: runs: %v", cc.name, k, err)
	}

	if len(runs) == 0 {
		t.Fatalf("%s %v: no script ran", cc.name, k)
	}

	for _, r := range runs {
		if !r.OK {
			t.Errorf("%s %v: %s %s fails: %s", cc.name, k, r.Validator, r.Purpose, r.Error)
		}
	}
}

// commit sends tx, lands it and takes the actor's outputs from it.
func (wd *world) commit(t *testing.T, b build.Built) {
	t.Helper()
	if o := wd.c.send(t, b.Tx); o.Verdict != submit.Accepted {
		t.Fatalf("commit: %s", outcomeText(o))
	}

	wd.c.land(t, b.ID)
	wd.funds = ownOutputs(t, b.Tx, wd.w.Address())
}

// vestingLock locks 6 ADA at vesting contract 1 for the actor, claimable
// from the current slot.
func (wd *world) vestingLock(t *testing.T, c *fakechain.Chain) common.Utxo {
	t.Helper()
	owner := wd.w.PaymentKeyHash()
	d := contract.VestingDatum{Owner: owner[:], LockUntil: wd.b.SlotTime(c.Slot())}
	lock, err := wd.b.Plutus().Lock(context.Background(), wd.w, build.Lock{
		Spend: wd.spend(t), Script: build.Contract(1), Amount: 6_000_000, Datum: common.Datum{Data: d.Data()},
	})
	if err != nil {
		t.Fatal(err)
	}

	wd.commit(t, lock)
	for _, u := range c.UtxosAt(build.Contract(1).Address(0)) {
		if u.Id.Id() == lock.ID {
			return u
		}
	}

	t.Fatal("vesting output not found")

	return common.Utxo{}
}

func marketOf(t *testing.T, c *fakechain.Chain) (common.Utxo, contract.MarketDatum) {
	t.Helper()
	us := c.UtxosAt(build.Market.Address(0))
	if len(us) != 1 {
		t.Fatalf("%d outputs at the market", len(us))
	}

	d, ok := build.MarketDatumOf(us[0])
	if !ok {
		t.Fatal("the market output does not hold its datum's reserves")
	}

	return us[0], d
}
