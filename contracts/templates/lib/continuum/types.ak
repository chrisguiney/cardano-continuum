//// Datum and redeemer types the templates share with the off-chain
//// builders in internal/contract. The field order is the on-chain
//// encoding: Constr 0 with the fields in declaration order.

use aiken/crypto.{VerificationKeyHash}

/// A vesting position: `owner` may claim from `lock_until` (POSIX ms).
pub type VestingDatum {
  owner: VerificationKeyHash,
  lock_until: Int,
}

/// An escrow between two parties: `depositor` pays `beneficiary` once it
/// approves (Release), or takes the deposit back from `deadline` (POSIX
/// ms) on (Refund).
pub type EscrowDatum {
  depositor: VerificationKeyHash,
  beneficiary: VerificationKeyHash,
  deadline: Int,
}

/// What an escrow spend does: Release is Constr 0, Refund Constr 1.
pub type EscrowAction {
  Release
  Refund
}

/// A treasury award drawn down in milestones: from `next` (POSIX ms) the
/// beneficiary draws `tranche` lovelace with the administrator's
/// signature, and the rest stays locked until `next + period`.
pub type DisbursementDatum {
  beneficiary: VerificationKeyHash,
  administrator: VerificationKeyHash,
  next: Int,
  period: Int,
  tranche: Int,
}

/// A constant-product market (a liquidity pool) of ADA and one token:
/// anyone trades against `ada` lovelace and `tokens` of (`policy`,
/// `name`), which the pool output holds beside its identity token, the
/// market's own token named `pool`. `shares` is the liquidity outstanding
/// in share tokens (the market's token named "lp" ++ `pool`) plus the
/// minimum locked at opening, which no one holds.
pub type MarketDatum {
  pool: ByteArray,
  policy: ByteArray,
  name: ByteArray,
  ada: Int,
  tokens: Int,
  shares: Int,
}

/// What a market spend does: Trade is Constr 0, Deposit 1, Redeem 2.
pub type MarketAction {
  Trade
  Deposit
  Redeem
}

/// The market's minting redeemer. Opening a pool names the output
/// reference (`tx`, `index`) the transaction spends, whose hash names the
/// pool; every other mint under the market follows the market spend in
/// the same transaction and ignores both fields.
pub type MarketMint {
  tx: ByteArray,
  index: Int,
}
