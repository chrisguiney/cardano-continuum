package wire

// KindAttack is the decision logging one attack step.
const KindAttack = "Attack"

// Attack is the body of an Attack decision: an adversary's step, charged
// Cost against its ceiling, sent as Txs (more than one for a double-spend
// race, all on the same inputs). Spend is the shared output a contention
// or front-run spends and Against the honest intent a front-run outbids;
// Payees are the actors paid, zero for the shared script address. A
// sandwich's front-run and back-run name the honest buy in Against, and
// the back-run's Profit is the lovelace its fill takes beyond the
// front-run's cost and both fees, as built (negative: a loss).
type Attack struct {
	Intent   uint64   `json:"intent"`
	Name     string   `json:"name"`
	Mutation string   `json:"mutation,omitempty"`
	Cost     uint64   `json:"cost"`
	Spend    *Ref     `json:"spend,omitzero"`
	Against  uint64   `json:"against,omitzero"`
	Payees   []uint64 `json:"payees,omitempty"`
	Txs      []TxID   `json:"txs"`
	// Value is the honest lovelace a Spend takes.
	Value uint64 `json:"value,omitzero"`
	// Profit is a sandwich back-run's take.
	Profit int64 `json:"profit,omitzero"`
}

// Sandwich is an open sandwich in the snapshot: Adversary's front-run,
// intent Intent sent as Tx, bought Bought tokens, paid to Tokens, for Paid
// lovelace (its trade and fee) ahead of the honest buy Victim. The
// back-run sells them once Victim has an attempt in a block or has ended;
// Tries counts the back-runs that could not be made.
type Sandwich struct {
	Adversary uint64 `json:"adversary"`
	Intent    uint64 `json:"intent"`
	Tx        TxID   `json:"tx"`
	Tokens    Ref    `json:"tokens"`
	Victim    uint64 `json:"victim"`
	Bought    uint64 `json:"bought"`
	Paid      uint64 `json:"paid"`
	Tries     uint32 `json:"tries,omitzero"`
}

// Rival is a double-spend race's further transaction on the first one's
// inputs, sent right after it.
type Rival struct {
	ID TxID   `json:"id"`
	Tx []byte `json:"tx"`
}
