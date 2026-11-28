//// Guardrail: the devnet constitution's proposal policy.
////
//// The ledger runs it on every ParameterChange and TreasuryWithdrawals
//// proposal, which must name its hash as their policy (GOV-Propose,
//// actionValid: `p ≡ ppolicy` for ChangePParams and TreasuryWithdrawal;
//// formal-ledger-specifications f8059737f1db,
//// src/Ledger/Conway/Specification/Gov.lagda.md). It holds a few
//// parameters to ranges, in the manner of the mainnet constitution's
//// guardrails, and caps what one withdrawal action may ask. Every other
//// action type names no policy, so the script never sees one; it fails
//// if it does.

use aiken/collection/pairs
use aiken/math/rational.{Rational}
use aiken/primitive/bytearray
use cardano/address.{Credential, VerificationKey}
use cardano/assets.{Lovelace}
use cardano/governance.{
  GovernanceAction, ProposalProcedure, ProtocolParameters, TreasuryWithdrawal,
}
use cardano/transaction.{Transaction}

validator guardrail {
  propose(_redeemer: Data, proposal: ProposalProcedure, _self: Transaction) {
    allowed(proposal.governance_action)
  }

  else(_) {
    fail
  }
}

/// allowed reports that a proposal stays inside the guardrails.
pub fn allowed(action: GovernanceAction) -> Bool {
  when action is {
    ProtocolParameters { new_parameters, .. } -> {
      // ProtocolParametersUpdate is opaque; as Data it is the update's
      // map from parameter index to value (Conway CDDL
      // protocol_param_update), which the bounds read directly.
      let raw: Data = new_parameters
      expect update: Pairs<Int, Data> = raw
      params_ok(update)
    }
    TreasuryWithdrawal { beneficiaries, .. } -> withdrawal_ok(beneficiaries)
    _ -> False
  }
}

/// Parameter indexes (Conway CDDL protocol_param_update) the guardrails
/// bound, each to an inclusive range.
const min_fee_a = 0

const max_tx_size = 3

const treasury_cut = 11

const gov_action_deposit = 30

/// The ranges. They mirror internal/build's GuardrailBounds, which the
/// engine keeps its honest proposals inside.
const min_fee_a_range = (30, 1_000)

const max_tx_size_range = (4_096, 32_768)

const gov_action_deposit_range = (1_000_000, 10_000_000_000_000)

/// treasury_cut_range is [1/10, 3/10], as (numerator, denominator) pairs.
const treasury_cut_range = ((1, 10), (3, 10))

/// max_withdrawal is the most one TreasuryWithdrawals action may ask, in
/// total: 50 million ADA.
pub const max_withdrawal = 50_000_000_000_000

/// params_ok reports that every bounded parameter the update sets lies in
/// its range. Parameters it does not set, and parameters without a
/// guardrail, pass.
pub fn params_ok(update: Pairs<Int, Data>) -> Bool {
  and {
    int_in(update, min_fee_a, min_fee_a_range),
    int_in(update, max_tx_size, max_tx_size_range),
    int_in(update, gov_action_deposit, gov_action_deposit_range),
    rational_in(update, treasury_cut, treasury_cut_range),
  }
}

fn int_in(update: Pairs<Int, Data>, ix: Int, range: (Int, Int)) -> Bool {
  when pairs.get_first(update, ix) is {
    None -> True
    Some(raw) -> {
      expect v: Int = raw
      let (lo, hi) = range
      lo <= v && v <= hi
    }
  }
}

fn rational_in(
  update: Pairs<Int, Data>,
  ix: Int,
  range: ((Int, Int), (Int, Int)),
) -> Bool {
  when pairs.get_first(update, ix) is {
    None -> True
    Some(raw) -> {
      expect [n, d]: List<Int> = raw
      let ((ln, ld), (hn, hd)) = range
      expect Some(v) = rational.new(n, d)
      and {
        rational.compare(v, ratio(ln, ld)) != Less,
        rational.compare(v, ratio(hn, hd)) != Greater,
      }
    }
  }
}

fn ratio(n: Int, d: Int) -> Rational {
  expect Some(r) = rational.new(n, d)
  r
}

/// withdrawal_ok reports that every amount is positive and the total is
/// at most max_withdrawal.
pub fn withdrawal_ok(beneficiaries: Pairs<Credential, Lovelace>) -> Bool {
  let total = pairs.foldl(
    beneficiaries,
    0,
    fn(_, amount, sum) {
      expect amount > 0
      sum + amount
    },
  )
  total <= max_withdrawal
}

fn int(v: Int) -> Data {
  let d: Data = v
  d
}

fn rat(n: Int, d: Int) -> Data {
  let r: Data = [n, d]
  r
}

test honest_pledge_influence() {
  params_ok([Pair(9, rat(1, 4))])
}

test fee_in_range() {
  params_ok([Pair(min_fee_a, int(44)), Pair(max_tx_size, int(16_384))])
}

test fee_too_high() fail {
  expect params_ok([Pair(min_fee_a, int(1_001))])
}

test tx_size_too_small() fail {
  expect params_ok([Pair(max_tx_size, int(4_095))])
}

test deposit_bounds() {
  and {
    params_ok([Pair(gov_action_deposit, int(1_000_000))]),
    !params_ok([Pair(gov_action_deposit, int(999_999))]),
    !params_ok([Pair(gov_action_deposit, int(10_000_000_000_001))]),
  }
}

test treasury_cut_bounds() {
  and {
    params_ok([Pair(treasury_cut, rat(1, 5))]),
    params_ok([Pair(treasury_cut, rat(1, 4))]),
    params_ok([Pair(treasury_cut, rat(3, 10))]),
    params_ok([Pair(treasury_cut, rat(1, 10))]),
    !params_ok([Pair(treasury_cut, rat(31, 100))]),
    !params_ok([Pair(treasury_cut, rat(9, 100))]),
  }
}

fn pay(amounts: List<Int>) -> GovernanceAction {
  let beneficiaries = list_pairs(amounts, 0)
  TreasuryWithdrawal { beneficiaries, guardrails: None }
}

fn list_pairs(amounts: List<Int>, i: Int) -> Pairs<Credential, Lovelace> {
  when amounts is {
    [] -> []
    [a, ..rest] ->
      [
        Pair(VerificationKey(bytearray.push(#"", i)), a),
        ..list_pairs(rest, i + 1)
      ]
  }
}

test withdrawal_at_cap() {
  allowed(pay([max_withdrawal - 1, 1]))
}

test withdrawal_over_cap() {
  !allowed(pay([max_withdrawal, 1]))
}

test withdrawal_of_nothing() fail {
  expect allowed(pay([0]))
}

test other_actions_fail() {
  !allowed(governance.NicePoll)
}
