package build

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"

	"github.com/Salvionied/apollo/v2"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/plutigo/data"

	"github.com/chrisguiney/cardano-continuum/internal/contract"
	"github.com/chrisguiney/cardano-continuum/internal/keys"
)

// The market template (contracts/templates/validators/market.ak): one output
// holding a constant-product market of ADA and the FreeMint token, and
// the pool's identity token. The validator is also the minting policy of
// the identity and share tokens, so Market.Hash() names both the pool
// address and those tokens. A trade spends the pool and pays the next
// pool back with the reserves its datum names; tokens a seller sells or
// a depositor adds are minted under FreeMint in the same transaction, so
// neither needs token outputs of its own.

// Markets builds the market transactions: opening a pool, trading at it,
// and depositing into it and redeeming its shares.
type Markets struct{ b *Builder }

// feeNum/feeDen is what of a trade's input counts towards its output: a
// 0.3% fee that stays in the pool.
const (
	feeNum = 997
	feeDen = 1000
)

// MinimumShares are the shares an opening locks: the validator's
// `minimum`. No one holds them, so a pool's reserves never empty.
const MinimumShares = 1_000

// Errors.
var (
	// ErrMarketDrained reports a trade or deposit the pool's reserves
	// cannot fill: nothing would come out.
	ErrMarketDrained = errors.New("build: the pool cannot fill the trade")
	// ErrNoShares reports a withdrawal of more shares than the inputs hold.
	ErrNoShares = errors.New("build: the inputs hold too few shares")
	// ErrSlippage reports a trade whose fill at the pool's reserves is
	// below its MinOut: the price moved past the trader's tolerance.
	ErrSlippage = errors.New("build: the fill is below the trade's minimum")
	// ErrNoSeed reports an opening whose inputs have no output index the
	// validator can name a pool by (below 256).
	ErrNoSeed = errors.New("build: no input can seed a pool")
)

// Trade swaps against Pool, whose datum is Datum: Buy pays Amount lovelace
// for tokens, which go to the change; a sale mints Amount tokens and
// sells them for lovelace.
type Trade struct {
	Spend
	// Pool is the pool output spent and Datum its datum.
	Pool  common.Utxo
	Datum contract.MarketDatum
	// Buy pays lovelace for tokens; false sells tokens for lovelace.
	Buy bool
	// Amount is the lovelace a buy pays or the tokens a sale sells.
	Amount uint64
	// MinOut is the least the trade may get out (tokens for a buy,
	// lovelace for a sale): a fill below it is ErrSlippage. Zero takes
	// any fill.
	MinOut uint64
}

// Open creates a pool: Ada lovelace and Tokens of the FreeMint token,
// minted in the same transaction, with the pool's identity token and the
// opener's shares.
type Open struct {
	Spend
	// Ada and Tokens are the opening reserves.
	Ada, Tokens uint64
}

// Deposit adds Ada lovelace and the tokens at the pool's ratio (Shares)
// to Pool, whose datum is Datum, for shares.
type Deposit struct {
	Spend
	// Pool and Datum are the pool deposited to.
	Pool  common.Utxo
	Datum contract.MarketDatum
	// Ada is the lovelace added.
	Ada uint64
}

// Withdraw burns Shares of Pool's share token, which the inputs hold, for
// their part of both reserves (Redeem).
type Withdraw struct {
	Spend
	// Pool and Datum are the pool redeemed from.
	Pool  common.Utxo
	Datum contract.MarketDatum
	// Shares is how many shares are burned.
	Shares uint64
}

// Fill is a trade's effect on the pool: the next datum and what the
// trader gets out (tokens for a buy, lovelace for a sale). It is the
// constant-product rule with the fee: out = y*dx*997 / (x*1000 + dx*997),
// rounded down so the reserves' product never falls.
func Fill(d contract.MarketDatum, buy bool, amount uint64) (contract.MarketDatum, uint64, error) {
	x, y := d.Ada, d.Tokens
	if !buy {
		x, y = d.Tokens, d.Ada
	}

	in := int64(amount)
	if in <= 0 || x <= 0 || y <= 0 {
		return contract.MarketDatum{}, 0, ErrMarketDrained
	}

	out := mulDiv(y, in*feeNum, x*feeDen+in*feeNum)
	if out <= 0 || out >= y {
		return contract.MarketDatum{}, 0, ErrMarketDrained
	}

	next := d
	if buy {
		next.Ada, next.Tokens = d.Ada+in, d.Tokens-out
	} else {
		next.Ada, next.Tokens = d.Ada-out, d.Tokens+in
	}
	return next, uint64(out), nil
}

// Shares is what a deposit of ada lovelace into the pool d adds: the
// tokens at the pool's ratio, rounded up so the token side never bounds
// the shares below the ADA side, and the shares it mints,
// min(ada*S/A, tokens*S/T) rounded down, as the validator allows.
func Shares(d contract.MarketDatum, ada uint64) (tokens, shares uint64) {
	if d.Ada <= 0 || d.Tokens <= 0 || d.Shares <= 0 {
		return 0, 0
	}

	a := int64(ada)
	t := mulDivUp(a, d.Tokens, d.Ada)
	return uint64(t), uint64(min(mulDiv(a, d.Shares, d.Ada), mulDiv(t, d.Shares, d.Tokens)))
}

// Redeem is what burning shares of the pool d pays: each reserve times
// shares over S, rounded down, as the validator allows.
func Redeem(d contract.MarketDatum, shares uint64) (ada, tokens uint64) {
	if d.Shares <= 0 {
		return 0, 0
	}
	n := int64(shares)
	return uint64(mulDiv(d.Ada, n, d.Shares)), uint64(mulDiv(d.Tokens, n, d.Shares))
}

// Root is the shares a pool opened with ada and tokens has: the integer
// square root of their product, which the validator checks bounds it.
func Root(ada, tokens uint64) uint64 {
	p := new(big.Int).Mul(new(big.Int).SetUint64(ada), new(big.Int).SetUint64(tokens))
	return p.Sqrt(p).Uint64()
}

// mulDiv is a*b/c rounded down, without overflowing the product.
func mulDiv(a, b, c int64) int64 {
	p := new(big.Int).Mul(big.NewInt(a), big.NewInt(b))
	return p.Quo(p, big.NewInt(c)).Int64()
}

// mulDivUp is a*b/c rounded up, for non-negative operands.
func mulDivUp(a, b, c int64) int64 {
	p := new(big.Int).Mul(big.NewInt(a), big.NewInt(b))
	p.Add(p, big.NewInt(c-1))
	return p.Quo(p, big.NewInt(c)).Int64()
}

// PoolID names the pool an opening spending output (tx, index) creates,
// as market.ak's pool_id does: blake2b-224 of the index byte pushed in
// front of the transaction id.
func PoolID(tx []byte, index uint32) []byte {
	h := common.Blake2b224Hash(append([]byte{byte(index)}, tx...))
	return h.Bytes()
}

// ShareName is the asset name of pool's share token: "lp" and the pool.
func ShareName(pool []byte) []byte { return append([]byte("lp"), pool...) }

// MarketDatumOf is the pool datum u carries, if it carries one that its
// value holds beside the pool's identity token: the pool validator
// refuses to spend any other.
func MarketDatumOf(u common.Utxo) (contract.MarketDatum, bool) {
	dt := u.Output.Datum()
	if dt == nil {
		return contract.MarketDatum{}, false
	}

	d, ok := contract.ParseMarketDatum(dt.Data)
	if !ok || u.Output.Amount().Uint64() < uint64(max(d.Ada, 0)) || len(d.Policy) != len(common.Blake2b224{}) {
		return contract.MarketDatum{}, false
	}
	return d, held(u, common.Blake2b224(d.Policy), d.Name) == uint64(max(d.Tokens, 0)) && held(u, Market.Hash(), d.Pool) == 1
}

// SharesIn is the quantity of pool d's share token u holds.
func SharesIn(u common.Utxo, d contract.MarketDatum) uint64 {
	return held(u, Market.Hash(), ShareName(d.Pool))
}

func held(u common.Utxo, policy common.Blake2b224, name []byte) uint64 {
	as := u.Output.Assets()
	if as == nil {
		return 0
	}
	if q := as.Asset(policy, name); q != nil {
		return q.Uint64()
	}
	return 0
}

// Trade builds the swap, with execution units from local evaluation.
func (f Markets) Trade(ctx context.Context, w keys.Wallet, t Trade) (Built, error) {
	next, out, err := Fill(t.Datum, t.Buy, t.Amount)
	if err != nil {
		return Built{}, err
	}
	if out < t.MinOut {
		return Built{}, fmt.Errorf("%w: %d out, at least %d", ErrSlippage, out, t.MinOut)
	}

	col, err := collateral(t.Inputs, collateralAmount)
	if err != nil {
		return Built{}, err
	}

	need := uint64(0)
	if t.Buy {
		need = t.Amount
	}
	return f.b.finish(ctx, w, spec{
		sp: t.Spend, need: need, known: []common.Utxo{t.Pool},
		add: func(a *apollo.Apollo) (*apollo.Apollo, error) {
			a = a.AttachScript(Market.Witness()).
				CollectFrom(t.Pool, common.Datum{Data: contract.Trade.Data()}, common.ExUnits{})
			a = f.payMarket(a, next)
			if t.Buy {
				// Paid apart, the tokens bought leave the change pure ADA,
				// which a later script transaction takes collateral from.
				a = a.PayToAddress(w.Address(), 0, reserveUnit(t.Datum, int64(out)))
			}
			if !t.Buy {
				a = a.AttachScript(FreeMint.Witness()).Mint(reserveUnit(t.Datum, int64(t.Amount)), &common.Datum{Data: data.NewConstr(0)}, nil)
			}
			return a.AddCollateral(col).SetCollateralAmount(collateralAmount), nil
		},
	})
}

// Open opens a pool, minting the tokens it holds, its identity token and
// the opener's shares. The first input with an index below 256 seeds the
// pool's name.
func (f Markets) Open(ctx context.Context, w keys.Wallet, o Open) (Built, error) {
	col, err := collateral(o.Inputs, collateralAmount)
	if err != nil {
		return Built{}, err
	}

	seed, ok := seedOf(o.Inputs)
	if !ok {
		return Built{}, ErrNoSeed
	}

	pool := PoolID(seed.Id.Id().Bytes(), seed.Id.Index())
	root := Root(o.Ada, o.Tokens)
	if root <= MinimumShares {
		return Built{}, ErrMarketDrained
	}

	next := contract.MarketDatum{
		Pool:   pool,
		Policy: FreeMint.Hash().Bytes(),
		Name:   MarketToken,
		Ada:    int64(o.Ada),
		Tokens: int64(o.Tokens),
		Shares: int64(root),
	}
	mine := shareUnit(pool, int64(root-MinimumShares))
	redeemer := common.Datum{Data: contract.MarketMint{Tx: seed.Id.Id().Bytes(), Index: int64(seed.Id.Index())}.Data()}
	return f.b.finish(ctx, w, spec{
		sp: o.Spend, need: o.Ada, minted: &mine,
		add: func(a *apollo.Apollo) (*apollo.Apollo, error) {
			a = f.payMarket(a, next)
			a = a.AttachScript(Market.Witness()).
				Mint(identityUnit(pool), &redeemer, nil).
				Mint(mine, &redeemer, nil)
			a = a.AttachScript(FreeMint.Witness()).Mint(reserveUnit(next, int64(o.Tokens)), &common.Datum{Data: data.NewConstr(0)}, nil)
			return a.AddCollateral(col).SetCollateralAmount(collateralAmount), nil
		},
	})
}

// seedOf is the first input whose index the validator can name a pool by.
func seedOf(ins []common.Utxo) (common.Utxo, bool) {
	for _, u := range ins {
		if u.Id.Index() < 256 {
			return u, true
		}
	}
	return common.Utxo{}, false
}

// Deposit adds to a pool for shares, minting the tokens it adds.
func (f Markets) Deposit(ctx context.Context, w keys.Wallet, dp Deposit) (Built, error) {
	tokens, shares := Shares(dp.Datum, dp.Ada)
	if shares == 0 {
		return Built{}, ErrMarketDrained
	}

	col, err := collateral(dp.Inputs, collateralAmount)
	if err != nil {
		return Built{}, err
	}

	next := dp.Datum
	next.Ada, next.Tokens, next.Shares = next.Ada+int64(dp.Ada), next.Tokens+int64(tokens), next.Shares+int64(shares)
	mine := shareUnit(dp.Datum.Pool, int64(shares))
	return f.b.finish(ctx, w, spec{
		sp: dp.Spend, need: dp.Ada, known: []common.Utxo{dp.Pool}, minted: &mine,
		add: func(a *apollo.Apollo) (*apollo.Apollo, error) {
			a = a.AttachScript(Market.Witness()).
				CollectFrom(dp.Pool, common.Datum{Data: contract.Deposit.Data()}, common.ExUnits{}).
				Mint(mine, &common.Datum{Data: contract.MarketMint{}.Data()}, nil)
			a = f.payMarket(a, next)
			a = a.AttachScript(FreeMint.Witness()).Mint(reserveUnit(next, int64(tokens)), &common.Datum{Data: data.NewConstr(0)}, nil)
			return a.AddCollateral(col).SetCollateralAmount(collateralAmount), nil
		},
	})
}

// Withdraw burns shares the inputs hold for their part of the pool, paid
// to the wallet in one output.
func (f Markets) Withdraw(ctx context.Context, w keys.Wallet, wd Withdraw) (Built, error) {
	var have uint64
	for _, u := range wd.Inputs {
		have += SharesIn(u, wd.Datum)
	}
	if wd.Shares == 0 || wd.Shares > have {
		return Built{}, fmt.Errorf("%w: %d of %d", ErrNoShares, wd.Shares, have)
	}

	ada, tokens := Redeem(wd.Datum, wd.Shares)
	if wd.Datum.Shares-int64(wd.Shares) < MinimumShares || ada == 0 {
		return Built{}, ErrMarketDrained
	}

	col, err := collateral(wd.Inputs, collateralAmount)
	if err != nil {
		return Built{}, err
	}

	next := wd.Datum
	next.Ada, next.Tokens, next.Shares = next.Ada-int64(ada), next.Tokens-int64(tokens), next.Shares-int64(wd.Shares)
	burn := shareUnit(wd.Datum.Pool, -int64(wd.Shares))
	return f.b.finish(ctx, w, spec{
		sp: wd.Spend, known: []common.Utxo{wd.Pool}, minted: &burn,
		add: func(a *apollo.Apollo) (*apollo.Apollo, error) {
			a = a.AttachScript(Market.Witness()).
				CollectFrom(wd.Pool, common.Datum{Data: contract.Redeem.Data()}, common.ExUnits{}).
				Mint(burn, &common.Datum{Data: contract.MarketMint{}.Data()}, nil)
			a = f.payMarket(a, next)
			var units []apollo.Unit
			if tokens > 0 {
				units = append(units, reserveUnit(wd.Datum, int64(tokens)))
			}
			a = a.PayToAddress(w.Address(), int64(ada), units...)
			return a.AddCollateral(col).SetCollateralAmount(collateralAmount), nil
		},
	})
}

// payMarket pays the pool the reserves d names and its identity token,
// with d inline.
func (f Markets) payMarket(a *apollo.Apollo, d contract.MarketDatum) *apollo.Apollo {
	dt := common.Datum{Data: d.Data()}
	return a.PayToContract(Market.Address(f.b.params.NetworkID), &dt, d.Ada, reserveUnit(d, d.Tokens), identityUnit(d.Pool))
}

// MarketToken is the name of the token every pool trades: the FreeMint
// token the engine's mints make.
var MarketToken = []byte("continuum")

// reserveUnit is quantity of the token pool d trades.
func reserveUnit(d contract.MarketDatum, quantity int64) apollo.Unit {
	return apollo.Unit{PolicyId: hex.EncodeToString(d.Policy), Name: hex.EncodeToString(d.Name), Quantity: quantity}
}

// identityUnit is pool's identity token.
func identityUnit(pool []byte) apollo.Unit {
	return apollo.Unit{PolicyId: Market.Hash().String(), Name: hex.EncodeToString(pool), Quantity: 1}
}

// shareUnit is quantity of pool's share token.
func shareUnit(pool []byte, quantity int64) apollo.Unit {
	return apollo.Unit{PolicyId: Market.Hash().String(), Name: hex.EncodeToString(ShareName(pool)), Quantity: quantity}
}
