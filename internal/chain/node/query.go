package node

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"time"

	ouroboros "github.com/blinklabs-io/gouroboros"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
	ocommon "github.com/blinklabs-io/gouroboros/protocol/common"
	"github.com/blinklabs-io/gouroboros/protocol/localstatequery"

	"github.com/chrisguiney/cardano-continuum/internal/chain"
)

// Querier asks a node's local-state-query for what the view does not fold
// from blocks: protocol parameters, the epoch, the genesis and, for
// cross-checks, the UTxOs at given addresses. Each call opens its own
// connection: queries come at epoch boundaries, and a connection idle
// between them is shut down by the node side.
type Querier struct {
	node Node
}

// NewQuerier returns a querier for n.
func NewQuerier(n Node) *Querier { return &Querier{node: n} }

// Params returns the protocol parameters in effect.
func (q *Querier) Params(ctx context.Context) (common.ProtocolParameters, error) {
	return query(ctx, q, "protocol parameters", func(c *localstatequery.Client) (common.ProtocolParameters, error) {
		return c.GetCurrentProtocolParams()
	})
}

// Epoch returns the node's current epoch.
func (q *Querier) Epoch(ctx context.Context) (uint64, error) {
	n, err := query(ctx, q, "epoch", func(c *localstatequery.Client) (int, error) { return c.GetEpochNo() })
	return uint64(max(n, 0)), err
}

// Genesis returns the node's genesis identity.
func (q *Querier) Genesis(ctx context.Context) (chain.Genesis, error) {
	g, err := query(ctx, q, "genesis", func(c *localstatequery.Client) (*localstatequery.GenesisConfigResult, error) {
		return c.GetGenesisConfig()
	})
	if err != nil {
		return chain.Genesis{}, err
	}
	return chain.Genesis{
		Magic:         uint32(g.NetworkMagic),
		Start:         systemStart(g.Start),
		EpochLength:   uint64(g.EpochLength),
		SecurityParam: uint64(g.SecurityParam),
		// The ledger encodes slotLength as a fixed-point count of
		// microseconds (NominalDiffTimeMicro).
		SlotLength: time.Duration(g.SlotLength) * time.Microsecond,
	}, nil
}

// UtxosAt returns the node's UTxOs paying addrs, sorted by reference.
func (q *Querier) UtxosAt(ctx context.Context, addrs []common.Address) ([]common.Utxo, error) {
	r, err := query(ctx, q, "utxo by address", func(c *localstatequery.Client) (*localstatequery.UTxOsResult, error) {
		return c.GetUTxOByAddress(addrs)
	})
	if err != nil {
		return nil, err
	}
	return utxosOf(r), nil
}

// UtxosAtPoint is UtxosAt in the ledger state at point at, acquired with
// local-state-query's MsgAcquire, so the answer is comparable with a view
// taken at the same point. A node holds the states of its last k blocks
// only: an older point, or one off its chain, is an acquire failure
// (localstatequery.ErrAcquireFailurePointTooOld, ...PointNotOnChain).
func (q *Querier) UtxosAtPoint(ctx context.Context, at chain.Point, addrs []common.Address) ([]common.Utxo, error) {
	r, err := query(ctx, q, "utxo by address at a point", func(c *localstatequery.Client) (*localstatequery.UTxOsResult, error) {
		p := ocommon.NewPoint(at.Slot, at.Hash[:])
		if err := c.Acquire(&p); err != nil {
			return nil, err
		}
		return c.GetUTxOByAddress(addrs)
	})
	if err != nil {
		return nil, err
	}
	return utxosOf(r), nil
}

func utxosOf(r *localstatequery.UTxOsResult) []common.Utxo {
	var out []common.Utxo
	for id, o := range r.Results {
		out = append(out, common.Utxo{
			Id:     shelley.ShelleyTransactionInput{TxId: id.Hash, OutputIndex: uint32(id.Idx)},
			Output: o,
		})
	}
	slices.SortFunc(out, func(a, b common.Utxo) int { return chain.RefOf(a.Id).Compare(chain.RefOf(b.Id)) })
	return out
}

// query runs one blocking gouroboros call on a fresh connection, so that
// ctx can end it: on cancellation the connection is closed, which fails
// the call.
func query[T any](ctx context.Context, q *Querier, what string, fn func(*localstatequery.Client) (T, error)) (T, error) {
	var zero T
	conn, err := q.node.connect(ctx, ouroboros.WithLocalStateQueryConfig(localstatequery.NewConfig()))
	if err != nil {
		return zero, fmt.Errorf("chain: query %s: %w", what, err)
	}
	type result struct {
		v   T
		err error
	}
	res := make(chan result, 1)
	go func() {
		v, err := fn(conn.LocalStateQuery().Client)
		res <- result{v, err}
	}()
	select {
	case r := <-res:
		if err := errors.Join(r.err, conn.Close(context.Background())); err != nil {
			return zero, fmt.Errorf("chain: query %s: %w", what, err)
		}
		return r.v, nil
	case <-ctx.Done():
		err := errors.Join(ctx.Err(), conn.Close(context.Background()))
		<-res // the call fails once the connection is closed
		return zero, fmt.Errorf("chain: query %s: %w", what, err)
	}
}

// systemStart converts the ledger's (year, day of year, picoseconds of
// day) encoding of a UTCTime.
func systemStart(s localstatequery.SystemStartResult) time.Time {
	day := time.Date(int(s.Year.Int64()), 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, int(s.Day)-1)
	ns := new(big.Int).Quo(&s.Picoseconds, big.NewInt(1000))
	return day.Add(time.Duration(ns.Int64()))
}

// StakeSnapshots returns the node's per-pool stake snapshots.
func (q *Querier) StakeSnapshots(ctx context.Context) (StakeSnapshots, error) {
	r, err := query(ctx, q, "stake snapshots", func(c *localstatequery.Client) (*localstatequery.StakeSnapshotsResult, error) {
		return c.GetStakeSnapshots(nil)
	})
	if err != nil {
		return StakeSnapshots{}, err
	}
	return stakeSnapshotsFrom(r), nil
}

// PoolRegistrations returns the node's registered and retiring pools.
func (q *Querier) PoolRegistrations(ctx context.Context) (PoolRegs, error) {
	r, err := query(ctx, q, "pool state", func(c *localstatequery.Client) (*localstatequery.PoolStateResult, error) {
		return c.GetPoolState(nil)
	})
	if err != nil {
		return PoolRegs{}, err
	}
	return poolRegsFrom(r), nil
}

// Governance returns the node's proposals, DReps and vote delegations, from
// three queries on one connection.
func (q *Querier) Governance(ctx context.Context) (Gov, error) {
	type raw struct {
		props localstatequery.ProposalsResult
		dreps localstatequery.DRepStateResult
		votes localstatequery.FilteredVoteDelegateesResult
	}
	r, err := query(ctx, q, "governance", func(c *localstatequery.Client) (raw, error) {
		var out raw
		p, err := c.GetProposals()
		if err != nil {
			return out, err
		}
		d, err := c.GetDRepState(nil)
		if err != nil {
			return out, err
		}
		v, err := c.GetFilteredVoteDelegatees(nil)
		if err != nil {
			return out, err
		}
		return raw{*p, *d, *v}, nil
	})
	if err != nil {
		return Gov{}, err
	}
	return govFrom(r.props, r.dreps, r.votes), nil
}

// Guardrail returns the hash of the node's constitution's guardrail script,
// nil when it has none.
func (q *Querier) Guardrail(ctx context.Context) (*common.Blake2b224, error) {
	r, err := query(ctx, q, "constitution", func(c *localstatequery.Client) (*localstatequery.ConstitutionResult, error) {
		return c.GetConstitution()
	})
	if err != nil {
		return nil, err
	}
	return guardrailFrom(r), nil
}

// Committee returns the node's constitutional committee by cold credential.
func (q *Querier) Committee(ctx context.Context) (map[common.Blake2b224]Member, error) {
	r, err := query(ctx, q, "committee", func(c *localstatequery.Client) (*localstatequery.CommitteeMembersStateResult, error) {
		return c.GetCommitteeMembersState(nil, nil, nil)
	})
	if err != nil {
		return nil, err
	}
	return committeeFrom(r), nil
}

// Delegations returns the node's delegation and reward balance for each
// stake credential that has a delegation or a reward account.
func (q *Querier) Delegations(ctx context.Context, creds []common.Blake2b224) (map[common.Blake2b224]Delegation, error) {
	ask := make([]localstatequery.StakeCredential, len(creds))
	for i, c := range creds {
		ask[i] = localstatequery.StakeCredential{Tag: uint64(common.CredentialTypeAddrKeyHash), Bytes: c}
	}
	r, err := query(ctx, q, "delegations", func(c *localstatequery.Client) (*localstatequery.FilteredDelegationsAndRewardAccountsResult, error) {
		return c.GetFilteredDelegationsAndRewardAccounts(ask)
	})
	if err != nil {
		return nil, err
	}
	return delegationsFrom(r), nil
}
