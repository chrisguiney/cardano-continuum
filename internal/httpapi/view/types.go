package view

import (
	"errors"

	"github.com/chrisguiney/cardano-continuum/internal/agenda"
	"github.com/chrisguiney/cardano-continuum/internal/engine"
	"github.com/chrisguiney/cardano-continuum/internal/protocol"
	"github.com/chrisguiney/cardano-continuum/internal/store"
)

// Errors the handlers map to HTTP statuses. Wrap them with the detail.
var (
	// ErrBadRequest marks a client mistake: a malformed or out-of-range
	// parameter or payload (HTTP 400).
	ErrBadRequest = errors.New("bad request")
	// ErrNotFound marks an unknown actor or finding (HTTP 404).
	ErrNotFound = errors.New("not found")
	// ErrTooManyClients is returned by Subscribe at the client cap (HTTP 429).
	ErrTooManyClients = errors.New("too many feed clients")
	// ErrClosed is returned by Subscribe after the hub is closed.
	ErrClosed = errors.New("feed closed")
)

// Paging bounds. They match the store's actor paging.
const (
	DefaultLimit = 100
	MaxLimit     = 500
	MaxOffset    = 1 << 30
)

// Page is a limit and offset into a list.
type Page struct {
	Limit  int
	Offset int
	// Known filters findings by whether they match a known issue: KnownAll
	// (the zero value), KnownHide or KnownOnly.
	Known KnownFilter
	// Kind and Severity, when set, keep only findings of that oracle.Kind
	// and severity name.
	Kind     string
	Severity string
	// ID, when set, keeps only the finding with that id.
	ID string
}

// KnownFilter selects findings by their known-issue tag.
type KnownFilter string

// Known-issue filters.
const (
	KnownAll  KnownFilter = ""
	KnownHide KnownFilter = "hide"
	KnownOnly KnownFilter = "only"
)

// Point is a chain point: a slot and a hex block hash.
type Point struct {
	Slot uint64 `json:"slot"`
	Hash string `json:"hash"`
	// Height is the block number; zero when the source does not know it.
	Height uint64 `json:"height,omitempty"`
}

// Snapshot is the Overview view.
type Snapshot struct {
	LastSeq   uint64 `json:"last_seq"`
	SimTimeMs int64  `json:"sim_time_ms"`
	// WallTimeMs is SimTimeMs as Unix milliseconds: the real time of the
	// newest record. Nil when the server does not know the system start,
	// as for a fake run, whose simulated clock is not the wall clock.
	WallTimeMs *int64 `json:"wall_time_ms,omitempty"`
	// Tip is the last chain point the engine applied; nil before the first block.
	Tip       *Point `json:"tip"`
	Blocks    uint64 `json:"blocks"`
	Rollbacks uint64 `json:"rollbacks"`
	// Epoch is nil when the slot configuration is unknown.
	Epoch *uint64 `json:"epoch"`
	// TxPerSec and SubmitPerSec are confirmations and submissions per second
	// of simulated time.
	TxPerSec     float64     `json:"tx_per_sec"`
	SubmitPerSec float64     `json:"submit_per_sec"`
	Ada          Ada         `json:"ada"`
	Txs          TxCounts    `json:"txs"`
	Population   Population  `json:"population"`
	Invariants   []Invariant `json:"invariants"`
	// Protocol is the protocol version in force at the tip, nil before
	// the engine's first Protocol decision.
	Protocol *protocol.Version `json:"protocol_version,omitempty"`
	// Fork is a ratified hard fork waiting for the boundary that enacts
	// it, and Plan the one the run proposes by itself until its version is
	// in force; both nil when there is none.
	Fork *engine.Fork       `json:"pending_fork,omitempty"`
	Plan *protocol.Schedule `json:"scheduled_fork,omitempty"`
}

// Ada is the lovelace accounting visible in the log.
type Ada struct {
	// FeesLovelace is the fees of transactions seen in applied blocks.
	FeesLovelace uint64 `json:"fees_lovelace"`
	// SubmittedLovelace sums the payment amount of every attempt;
	// ConfirmedLovelace sums confirmed payments once.
	SubmittedLovelace uint64 `json:"submitted_lovelace"`
	ConfirmedLovelace uint64 `json:"confirmed_lovelace"`
}

// TxCounts are payment outcomes.
type TxCounts struct {
	Submitted uint64 `json:"submitted"`
	Confirmed uint64 `json:"confirmed"`
	Retries   uint64 `json:"retries"`
	Refused   uint64 `json:"refused"`
	Released  uint64 `json:"released"`
	GaveUp    uint64 `json:"gave_up"`
	Skipped   uint64 `json:"skipped"`
}

// Population counts actors.
type Population struct {
	Total     int            `json:"total"`
	ByProfile map[string]int `json:"by_profile"`
	ByState   map[string]int `json:"by_state"`
}

// Invariant is one health light.
type Invariant struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
}

// ActorFilter selects actors; an empty field matches all.
type ActorFilter struct {
	Profile string
	State   string
	Role    string
	// Kind is the actor kind (profile.Kind).
	Kind string
	// Delegated, when set, keeps only actors that are (true) or are not
	// (false) delegated to a pool.
	Delegated *bool
}

// ActorQuery pages, sorts and filters the actor table.
type ActorQuery struct {
	Sort   string
	Desc   bool
	Offset int
	Limit  int
	Filter ActorFilter
}

// ActorRow is one row of the Actors table. Name and Role come from the
// store's read model and are empty until a checkpoint holds the actor.
type ActorRow struct {
	ID        uint64 `json:"id"`
	Name      string `json:"name"`
	Role      string `json:"role"`
	Profile   string `json:"profile"`
	State     string `json:"state"`
	Intents   int    `json:"intents"`
	Txs       int    `json:"txs"`
	Retries   int    `json:"retries"`
	Confirmed int    `json:"confirmed"`
	Released  int    `json:"released"`
	// The columns below come from the engine's published identity, as of
	// its last checkpoint, and are zero when the store has none.
	Kind      string `json:"kind"`
	Address   string `json:"address"`
	Balance   uint64 `json:"balance"`
	Pending   uint64 `json:"pending"`
	Tokens    int    `json:"tokens"`
	Delegated bool   `json:"delegated"`
	Pool      string `json:"pool"`
	DRep      string `json:"drep"`
	// Owner is the wallet's human and what the wallet is for, in a run
	// with humans.
	Owner *OwnerRef `json:"owner,omitempty"`
}

// OwnerRef names a wallet's owner and the wallet's purpose.
type OwnerRef struct {
	Human   uint64 `json:"human"`
	Purpose string `json:"purpose"`
}

// ActorPage is one page of actors; Total counts the filtered set.
type ActorPage struct {
	Total  int        `json:"total"`
	Offset int        `json:"offset"`
	Limit  int        `json:"limit"`
	Rows   []ActorRow `json:"rows"`
}

// TimelineEntry is one event in an actor's life.
type TimelineEntry struct {
	Seq    uint64  `json:"seq"`
	At     int64   `json:"at"`
	Kind   string  `json:"kind"`
	Detail string  `json:"detail,omitempty"`
	Intent *uint64 `json:"intent,omitempty"`
}

// Timeline is one actor's profile traits and its intents, transactions,
// retries and outcomes, oldest first. Dropped counts older entries the
// server no longer holds.
type Timeline struct {
	Actor   uint64          `json:"actor"`
	Profile string          `json:"profile"`
	Role    string          `json:"role"`
	State   string          `json:"state"`
	BornMs  int64           `json:"born_ms"`
	Dropped int             `json:"dropped"`
	Entries []TimelineEntry `json:"entries"`
}

// ImplVerdict is one implementation's answer to a finding's transaction.
type ImplVerdict struct {
	Impl    string `json:"impl"`
	Verdict string `json:"verdict"`
	Build   string `json:"build,omitempty"`
	Dirty   bool   `json:"dirty"`
	// Detail is the node's own text for each failure it named.
	Detail string `json:"detail,omitempty"`
}

// Finding is an oracle disagreement. No source produces them yet; the shape
// is fixed so the SPA can build against it.
type Finding struct {
	ID            string        `json:"id"`
	Seq           uint64        `json:"seq"`
	Kind          string        `json:"kind"`
	Severity      string        `json:"severity"`
	Summary       string        `json:"summary"`
	TxCBORHex     string        `json:"tx_cbor_hex"`
	Verdicts      []ImplVerdict `json:"verdicts"`
	Reproducible  bool          `json:"reproducible"`
	Provenance    string        `json:"provenance,omitempty"`
	ReplayCommand string        `json:"replay_command,omitempty"`
	// Known is the upstream issue (repo#number) whose defect explains the
	// finding; empty for a finding nothing explains.
	Known string `json:"known,omitempty"`
}

// FindingPage is one page of findings.
type FindingPage struct {
	Total  int       `json:"total"`
	Offset int       `json:"offset"`
	Limit  int       `json:"limit"`
	Rows   []Finding `json:"rows"`
	// KnownTotal and KnownCounts cover every finding, whatever the filter.
	KnownTotal  int            `json:"known_total,omitempty"`
	KnownCounts map[string]int `json:"known_counts,omitempty"`
}

// Decision is one engine decision on the live feed. ID is the log seq, so
// it orders the feed and is the SSE event id. Intent and Scores are set for
// an IntentChosen decision, and for an IdleWakes one from its last wake;
// Body is the record body, the log's JSON.
type Decision struct {
	ID      uint64         `json:"id"`
	At      int64          `json:"at"`
	Kind    string         `json:"kind"`
	Actor   uint64         `json:"actor"`
	Profile string         `json:"profile,omitempty"`
	Intent  string         `json:"intent,omitempty"`
	Scores  []agenda.Score `json:"scores,omitempty"`
	// Clock is the intent kind whose fitted clock fired, for a population
	// actor's decision; the scores are that kind's alone.
	Clock string `json:"clock,omitempty"`
	// Position is the market position a market wallet's scores read.
	Position *agenda.Position `json:"position,omitempty"`
	// Owner is the human behind a wallet's decision, in a run with humans.
	Owner *agenda.OwnerNote `json:"owner,omitempty"`
	// Wakes is the number of idle wakes an IdleWakes decision stands for,
	// and From and To the first and the last one's times; At is when the
	// run was logged.
	Wakes int   `json:"wakes,omitempty"`
	From  int64 `json:"from,omitempty"`
	To    int64 `json:"to,omitempty"`
	Body  any   `json:"body,omitempty"`
}

// Filter selects decisions on the feed. Every set field must match.
type Filter struct {
	Actor   *uint64
	Profile string
	Kinds   []string
	// Intent keeps decisions that chose this intent kind.
	Intent string
	// Vote keeps only the decisions about votes: the vote intents chosen
	// and the votes submitted.
	Vote bool
}

// Match reports whether d passes the filter.
func (f Filter) Match(d Decision) bool {
	if f.Actor != nil && *f.Actor != d.Actor {
		return false
	}
	if f.Profile != "" && f.Profile != d.Profile {
		return false
	}
	if f.Intent != "" && f.Intent != d.Intent {
		return false
	}
	if f.Vote && d.Intent != "vote" {
		return false
	}
	if len(f.Kinds) == 0 {
		return true
	}
	for _, k := range f.Kinds {
		if k == d.Kind {
			return true
		}
	}
	return false
}

// Subscription is one feed client. Replay is what the ring still held after
// the client's Last-Event-ID; Gap reports that the ring had already dropped
// events after it. C delivers live decisions and is closed when the client
// is dropped for falling behind or the feed shuts down. Close releases the
// subscription and is safe to call more than once.
type Subscription struct {
	Replay []Decision
	Gap    bool
	C      <-chan Decision
	Close  func()
}

// withIdentity fills the row's identity columns.
func (r *ActorRow) withIdentity(in store.Identity) {
	r.Kind, r.Address, r.Balance, r.Pending = in.Kind, shortAddr(in.PaymentAddr), in.Settled, in.Unconfirmed
	r.Tokens, r.Delegated, r.Pool, r.DRep = len(in.Tokens), in.DelegatedPool != "", shortAddr(in.DelegatedPool), in.DelegatedDRep
	if o := in.Owner; o != nil {
		r.Owner = &OwnerRef{Human: o.Human, Purpose: o.Purpose}
	}
}
