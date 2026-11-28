//// Market: a constant-product market of ADA and one token, with
//// liquidity shares anyone may buy into and redeem.
////
//// The pool is one output holding at least the datum's `ada`, exactly
//// its `tokens`, and its identity token: the market's own token named
//// `pool`, minted once when it opened. The validator is the shares'
//// minting policy too, so its hash is both the pool address's payment
//// credential and the policy of the identity and share tokens.
////
//// Spend: exactly one market input; the one output paid back holds the
//// new reserves its datum names, the same pool and token; the share
//// tokens minted (burned: negative) are the change in `shares`, and the
//// market mints nothing else.
////   Trade: no shares move, and the reserves' product does not fall
////   (the trader's 0.3% fee makes it grow).
////   Deposit: both reserves grow, and the shares minted are at most
////   each reserve's growth times the shares over that reserve, rounded
////   down: a depositor never gets a larger part of the pool than it put
////   in.
////   Redeem: the shares burned pay at most their part of each reserve,
////   rounded down, and `minimum` shares always stay.
////
//// Mint with no market input opens a pool: the transaction spends the
//// output reference the redeemer names, whose hash names the pool (so no
//// two pools share a name), pays exactly one output to the market with
//// `shares` the integer square root of the reserves' product, and mints
//// the identity token and `shares - minimum` share tokens; `minimum`
//// stay locked. These are Uniswap v2's rules (UniswapV2Pair.sol mint and
//// burn: MINIMUM_LIQUIDITY, sqrt(x*y) on the first deposit,
//// min(dx*S/x, dy*S/y) after it), with the price of a share kept in each
//// output's datum instead of a contract's storage. `nonce` only separates
//// deployed instances.

use aiken/collection/dict
use aiken/collection/list
use aiken/crypto.{blake2b_224}
use aiken/fuzz
use aiken/primitive/bytearray
use cardano/address.{Address, Script}
use cardano/assets.{Assets, PolicyId}
use cardano/transaction.{
  InlineDatum, Input, Output, OutputReference, Transaction,
}
use continuum/types.{
  Deposit, MarketAction, MarketDatum, MarketMint, Trade, Redeem,
}

/// The shares locked when a pool opens, which no one holds. A pool's
/// shares never fall below them, so its reserves never empty, and the
/// first depositor cannot price a share so high that later deposits
/// round to nothing.
pub const minimum = 1_000

validator market(_nonce: Int) {
  spend(
    datum: Option<MarketDatum>,
    action: MarketAction,
    own_ref: OutputReference,
    self: Transaction,
  ) {
    expect Some(d) = datum
    expect Some(own) = transaction.find_input(self.inputs, own_ref)
    let at = own.output.address
    expect Script(me) = at.payment_credential
    expect [next] = continuing(self.outputs, at, me, d)
    let minted = shares_minted(self.mint, me, d.pool)
    and {
      holds(own.output, me, d),
      list.count(
        self.inputs,
        fn(i) { i.output.address.payment_credential == at.payment_credential },
      ) == 1,
      minted == next.shares - d.shares,
      when action is {
        Trade -> and {
            minted == 0,
            next.ada * next.tokens >= d.ada * d.tokens,
          }
        Deposit -> deposits(d, next, minted)
        Redeem -> withdraws(d, next, -minted)
      },
    }
  }

  mint(redeemer: MarketMint, policy: PolicyId, self: Transaction) {
    let mine = Script(policy)
    // With a market input spent, the spend handler checks everything
    // minted under this policy.
    if list.any(
      self.inputs,
      fn(i) { i.output.address.payment_credential == mine },
    ) {
      True
    } else {
      opens(redeemer, policy, self)
    }
  }

  else(_) {
    fail
  }
}

/// pool_id is the name of the pool opened by spending (tx, index).
pub fn pool_id(tx: ByteArray, index: Int) -> ByteArray {
  blake2b_224(bytearray.push(tx, index))
}

/// lp is the name of pool's share token.
pub fn lp(pool: ByteArray) -> ByteArray {
  bytearray.concat("lp", pool)
}

/// holds reports that o holds the reserves d names and pool d's identity
/// token under the market's policy me.
fn holds(o: Output, me: PolicyId, d: MarketDatum) -> Bool {
  and {
    assets.lovelace_of(o.value) >= d.ada,
    assets.quantity_of(o.value, d.policy, d.name) == d.tokens,
    assets.quantity_of(o.value, me, d.pool) == 1,
  }
}

/// shares_minted is the quantity of pool's share token the transaction
/// mints (negative: burns). Anything else minted under me fails: only an
/// opening mints an identity token.
fn shares_minted(mint: Assets, me: PolicyId, pool: ByteArray) -> Int {
  when dict.to_pairs(assets.tokens(mint, me)) is {
    [] -> 0
    [Pair(name, q)] -> {
      expect name == lp(pool)
      q
    }
    _ -> fail
  }
}

fn deposits(d: MarketDatum, next: MarketDatum, minted: Int) -> Bool {
  and {
    minted > 0,
    next.ada >= d.ada,
    next.tokens >= d.tokens,
    minted * d.ada <= ( next.ada - d.ada ) * d.shares,
    minted * d.tokens <= ( next.tokens - d.tokens ) * d.shares,
  }
}

fn withdraws(d: MarketDatum, next: MarketDatum, burned: Int) -> Bool {
  and {
    burned > 0,
    next.shares >= minimum,
    ( d.ada - next.ada ) * d.shares <= burned * d.ada,
    ( d.tokens - next.tokens ) * d.shares <= burned * d.tokens,
  }
}

/// continuing is the datum of each output paid back to `at` that keeps
/// d's pool and token and holds the reserves it names. Any output to `at`
/// that does not is a failure: a spend must leave exactly one pool.
fn continuing(
  outputs: List<Output>,
  at: Address,
  me: PolicyId,
  d: MarketDatum,
) -> List<MarketDatum> {
  list.filter_map(
    outputs,
    fn(o) {
      if o.address == at {
        expect InlineDatum(raw) = o.datum
        expect next: MarketDatum = raw
        expect and {
            next.pool == d.pool,
            next.policy == d.policy,
            next.name == d.name,
            holds(o, me, next),
          }
        Some(next)
      } else {
        None
      }
    },
  )
}

/// opens checks a mint with no market input: the opening of the pool the
/// redeemer's output reference names.
fn opens(r: MarketMint, policy: PolicyId, self: Transaction) -> Bool {
  let seed = OutputReference { transaction_id: r.tx, output_index: r.index }
  let pool = pool_id(r.tx, r.index)
  expect [o] = list.filter(
    self.outputs,
    fn(o) { o.address.payment_credential == Script(policy) },
  )
  expect InlineDatum(raw) = o.datum
  expect d: MarketDatum = raw
  let product = d.ada * d.tokens
  and {
    r.index >= 0,
    r.index < 256,
    list.any(self.inputs, fn(i) { i.output_reference == seed }),
    d.pool == pool,
    d.policy != policy,
    holds(o, policy, d),
    d.shares > minimum,
    d.shares * d.shares <= product,
    ( d.shares + 1 ) * ( d.shares + 1 ) > product,
    assets.tokens(self.mint, policy) == dict.from_pairs(
      [Pair(pool, 1), Pair(lp(pool), d.shares - minimum)],
    ),
  }
}

// Tests. The market's script hash is `me`: the pool address's credential
// and the share policy.

const me = #"aa"

const token = #"cc"

const seed_tx = #"0102"

const script =
  Address { payment_credential: Script(me), stake_credential: None }

fn the_pool() -> ByteArray {
  pool_id(seed_tx, 0)
}

fn reserves(ada: Int, tokens: Int, shares: Int) -> MarketDatum {
  MarketDatum {
    pool: the_pool(),
    policy: token,
    name: #"",
    ada,
    tokens,
    shares,
  }
}

fn own_ref() -> OutputReference {
  OutputReference { transaction_id: #"", output_index: 0 }
}

fn at_pool(d: MarketDatum, ada: Int, tokens: Int) -> Output {
  let raw: Data = d
  Output {
    address: script,
    value: assets.from_lovelace(ada)
      |> assets.add(token, #"", tokens)
      |> assets.add(me, d.pool, 1),
    datum: InlineDatum(raw),
    reference_script: None,
  }
}

fn next(ada: Int, tokens: Int, shares: Int) -> Output {
  at_pool(reserves(ada, tokens, shares), ada, tokens)
}

fn shares(q: Int) -> Assets {
  if q == 0 {
    assets.zero
  } else {
    assets.from_asset(me, lp(the_pool()), q)
  }
}

/// A spend of the pool holding 1000 ADA, 1000 tokens and 1000 * 10
/// shares, paying `outputs` and minting `mint`.
fn spend(action: MarketAction, outputs: List<Output>, mint: Assets) -> Bool {
  let d = reserves(1_000, 1_000, 10_000)
  let tx = Transaction {
    ..transaction.placeholder,
    inputs: [
      Input { output_reference: own_ref(), output: at_pool(d, 1_000, 1_000) },
    ],
    outputs,
    mint,
  }
  market.spend(0, Some(d), action, own_ref(), tx)
}

// The vector internal/build's TestPoolID checks PoolID against.
test pool_id_vector() {
  pool_id(#"0102", 0) == #"495734948024c1ac1cc6dce8d3ab2aad5b8c4194203aaaa460af9437"
}

test trade_ada_for_tokens() {
  // 100 ADA in, 90 tokens out: 1100 * 910 >= 1000 * 1000.
  spend(Trade, [next(1_100, 910, 10_000)], shares(0))
}

test trade_that_drains_the_product() fail {
  spend(Trade, [next(1_100, 900, 10_000)], shares(0))
}

test trade_leaving_two_pools() fail {
  spend(Trade, [next(1_100, 910, 10_000), next(10, 0, 10_000)], shares(0))
}

test trade_with_a_datum_the_value_does_not_hold() fail {
  spend(Trade, [at_pool(reserves(1_100, 910, 10_000), 1_100, 900)], shares(0))
}

test trade_that_mints_shares() fail {
  spend(Trade, [next(1_100, 910, 10_100)], shares(100))
}

test trade_without_the_identity_token() fail {
  let d = reserves(1_100, 910, 10_000)
  let raw: Data = d
  let out = Output {
    address: script,
    value: assets.from_lovelace(1_100) |> assets.add(token, #"", 910),
    datum: InlineDatum(raw),
    reference_script: None,
  }
  spend(Trade, [out], shares(0))
}

test deposit_in_proportion() {
  // A tenth more of each reserve buys a tenth more shares.
  spend(Deposit, [next(1_100, 1_100, 11_000)], shares(1_000))
}

test deposit_minting_more_than_its_part() fail {
  spend(Deposit, [next(1_100, 1_100, 11_001)], shares(1_001))
}

test deposit_of_one_side_only() fail {
  // All ADA, no tokens: the token side bounds the shares at zero.
  spend(Deposit, [next(1_200, 1_000, 10_100)], shares(100))
}

test deposit_whose_datum_misstates_the_shares() fail {
  spend(Deposit, [next(1_100, 1_100, 11_000)], shares(900))
}

test deposit_that_also_mints_an_identity_token() fail {
  spend(
    Deposit,
    [next(1_100, 1_100, 11_000)],
    shares(1_000) |> assets.add(me, #"ee", 1),
  )
}

test withdraw_its_part() {
  // Burning a tenth of the shares takes a tenth of each reserve.
  spend(Redeem, [next(900, 900, 9_000)], shares(-1_000))
}

test withdraw_more_than_its_part() fail {
  spend(Redeem, [next(899, 900, 9_000)], shares(-1_000))
}

test withdraw_below_the_minimum() fail {
  spend(Redeem, [next(100, 100, 999)], shares(-9_001))
}

test withdraw_without_burning() fail {
  spend(Redeem, [next(900, 900, 10_000)], shares(0))
}

/// An opening that spends output `seed` of seed_tx and pays `out`,
/// minting `mint`, with the redeemer naming output 0.
fn open(out: Output, mint: Assets, seed: Int) -> Bool {
  let tx = Transaction {
    ..transaction.placeholder,
    inputs: [
      Input {
        output_reference: OutputReference {
          transaction_id: seed_tx,
          output_index: seed,
        },
        output: Output {
          address: Address {
            payment_credential: address.VerificationKey(#"01"),
            stake_credential: None,
          },
          value: assets.from_lovelace(5_000),
          datum: transaction.NoDatum,
          reference_script: None,
        },
      },
    ],
    outputs: [out],
    mint,
  }
  market.mint(0, MarketMint { tx: seed_tx, index: 0 }, me, tx)
}

fn opening(shares: Int) -> Assets {
  assets.from_asset(me, the_pool(), 1)
    |> assets.add(me, lp(the_pool()), shares - minimum)
}

test open_a_pool() {
  // sqrt(4000 * 1000) = 2000.
  open(next(4_000, 1_000, 2_000), opening(2_000), 0)
}

test open_with_shares_above_the_root() fail {
  open(next(4_000, 1_000, 2_001), opening(2_001), 0)
}

test open_with_shares_below_the_root() fail {
  open(next(4_000, 1_000, 1_999), opening(1_999), 0)
}

test open_minting_the_locked_minimum() fail {
  open(
    next(4_000, 1_000, 2_000),
    opening(2_000) |> assets.add(me, lp(the_pool()), minimum),
    0,
  )
}

test open_without_spending_the_seed() fail {
  open(next(4_000, 1_000, 2_000), opening(2_000), 1)
}

test open_no_larger_than_the_minimum() fail {
  // sqrt(1000 * 1000) = 1000 shares, all of them locked.
  open(next(1_000, 1_000, 1_000), opening(1_000), 0)
}

// Whatever comes in, the best out amount (the floor of y * dx / (x + dx))
// trades, and one token more lowers the product and fails.
test prop_trades_keep_the_product(dx via fuzz.int_between(1, 1_000_000)) {
  let x = 1_000
  let y = 1_000
  let best = y * dx / ( x + dx )
  and {
    spend(Trade, [next(x + dx, y - best, 10_000)], shares(0)),
    !spend(Trade, [next(x + dx, y - best - 1, 10_000)], shares(0)),
  }
}

// A deposit of dx of each reserve mints at most dx * S / x shares, and
// one share more fails.
test prop_deposits_mint_their_part(dx via fuzz.int_between(1, 1_000_000)) {
  let best = dx * 10_000 / 1_000
  and {
    spend(Deposit, [next(1_000 + dx, 1_000 + dx, 10_000 + best)], shares(best)),
    !spend(
      Deposit,
      [next(1_000 + dx, 1_000 + dx, 10_000 + best + 1)],
      shares(best + 1),
    ),
  }
}

// Burning n shares pays at most n * x / S of each reserve, and one
// lovelace more fails.
test prop_withdrawals_pay_their_part(n via fuzz.int_between(1, 9_000)) {
  let out = n * 1_000 / 10_000
  and {
    spend(Redeem, [next(1_000 - out, 1_000 - out, 10_000 - n)], shares(-n)),
    !spend(
      Redeem,
      [next(1_000 - out - 1, 1_000 - out, 10_000 - n)],
      shares(-n),
    ),
  }
}
