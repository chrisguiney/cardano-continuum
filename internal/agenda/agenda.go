// Package agenda turns an actor and a read-only view of the world into one
// intent. A Policy scores the intents an actor could attempt; Choose samples
// one in proportion to score times the profile's weight. The scores travel
// with the decision so a reader can see why the actor acted.
//
// The package is pure: it reads no clock and no chain, only the View it is
// handed, and draws randomness only from the stream it is given.
package agenda

import (
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"sort"

	"github.com/chrisguiney/cardano-continuum/internal/population"
	"github.com/chrisguiney/cardano-continuum/internal/profile"
)

// Intents that are not profile intent kinds: they have no rate, only a
// score. GoDark and GoLive are the operator's pool lifecycle steps, taken by
// the engine rather than by a transaction.
//
// CommitteeVote is a constitutional committee seat's vote, which the
// network proposer casts for the seat; the intent's Target is the seat.
// CommitteeAuth authorises the seat's hot key, which the proposer does in
// a transaction of its own before the seat's first vote: a cardano-node
// mempool refuses a vote whose hot key the chain has not yet authorised,
// even when the same transaction carries the authorisation.
const (
	Idle          profile.IntentKind = "idle"
	GoDark        profile.IntentKind = "go_dark"
	GoLive        profile.IntentKind = "go_live"
	CommitteeVote profile.IntentKind = "committee_vote"
	CommitteeAuth profile.IntentKind = "committee_auth"
)

// Kinds are the intents that are not profile intent kinds, sorted.
func Kinds() []profile.IntentKind {
	return []profile.IntentKind{CommitteeAuth, CommitteeVote, GoDark, GoLive, Idle}
}

// ErrUnknown is returned by For for a name with no agenda.
var ErrUnknown = errors.New("unknown agenda")

// PoolInfo is one row of the pool return table.
type PoolInfo struct {
	ID population.ActorID
	// ROI is the pool's expected return to delegators per epoch, as a fraction.
	ROI float64
	// Stake is the lovelace delegated to the pool now.
	Stake profile.Lovelace
	// Saturation is the stake above which the pool's rewards stop growing;
	// zero means no cap is known.
	Saturation profile.Lovelace
}

// View is the agenda's read-only window onto the chain and world. The engine
// implements it from the chain follower; tests use a fake.
//
// A View may also implement Floor, Pods, Governance and Market. Agendas
// that need one and find it missing fail closed: they offer no step that
// could lower forging stake, and no vote.
type View interface {
	// Balance is the spendable lovelace of the actor.
	Balance(population.ActorID) profile.Lovelace
	// Pools lists registered pools in any order.
	Pools() []PoolInfo
	// Epoch is the current epoch.
	Epoch() uint64
	// StakeRegistered reports whether the actor's stake key is registered.
	StakeRegistered(population.ActorID) bool
	// DelegatedTo is the pool the actor's stake is delegated to.
	DelegatedTo(population.ActorID) (pool population.ActorID, ok bool)
	// PoolRegistered reports whether the pool actor's pool is registered.
	PoolRegistered(population.ActorID) bool
}

// Score is a policy's appetite for one intent. Value is non-negative; zero
// means the intent is off the table and Why says why. Target is the actor the
// intent is aimed at (a pool to delegate to), or zero; Proposal is the
// governance action a vote is on, or empty.
type Score struct {
	Kind     profile.IntentKind `json:"kind"`
	Value    float64            `json:"value"`
	Target   population.ActorID `json:"target,omitempty"`
	Proposal ProposalID         `json:"proposal,omitempty"`
	Why      string             `json:"why"`
	// Weight is the multiplier Choose applied to Value: the profile weight
	// with any override, 1 when unset, clamped like Value. Nil on a score
	// that was not drawn from; a pointer so an explicit zero is recorded.
	// The draw is proportional to Value times Weight.
	Weight *float64 `json:"weight,omitempty"`
	// Panic is the part of Value a panic adds, at most Value: when the
	// draw lands in it the intent is a panic (Intent.Panic).
	Panic float64 `json:"panic,omitzero"`
}

// Intent is the chosen action. Panic marks a sale drawn from its score's
// panic part, which sells a panic's share of the balance.
type Intent struct {
	Kind     profile.IntentKind `json:"kind"`
	Actor    population.ActorID `json:"actor"`
	Target   population.ActorID `json:"target,omitempty"`
	Proposal ProposalID         `json:"proposal,omitempty"`
	Panic    bool               `json:"panic,omitempty"`
}

// Decision is an intent with the scores it was drawn from.
type Decision struct {
	Intent Intent  `json:"intent"`
	Scores []Score `json:"scores"`
	// Clock is the intent kind whose fitted clock fired, for a population
	// actor; empty for an actor that chooses among every intent. The scores
	// are then only that kind's, so a chance is within the clock.
	Clock profile.IntentKind `json:"clock,omitempty"`
	// Position is the actor's market position the scores read; nil
	// without a market.
	Position *Position `json:"position,omitempty"`
	// Owner is the human behind the wallet, in a run with humans: whose
	// motivation scored the intents and what the wallet is for.
	Owner *OwnerNote `json:"owner,omitempty"`
	// unexcited is the chance of a sale and of a buy the scores gave
	// before the market's excitation multiplied them: what the decision
	// adds to the background the excitation is measured against. Not
	// logged: the scores the draw was made from are.
	unexcited [2]float64
}

// Unexcited is the chance the decision's draw had to be a sale and a buy
// at its scores before the market's excitation (Excitation) multiplied
// them; zero without an excitation in the view.
func (d Decision) Unexcited() (sell, buy float64) { return d.unexcited[0], d.unexcited[1] }

// OwnerNote is the human behind a deciding wallet. Fiat and Held are cents
// of Currency: what the owner holds and what its open buys hold of it.
type OwnerNote struct {
	Human      uint64 `json:"human"`
	Motivation string `json:"motivation"`
	Purpose    string `json:"purpose"`
	Tier       string `json:"tier"`
	Currency   string `json:"currency,omitempty"`
	Fiat       int64  `json:"fiat,omitzero"`
	Held       int64  `json:"held,omitzero"`
}

// Policy scores the intents available to an actor. It must be a pure function
// of its arguments and return each kind, target and proposal at most once.
type Policy interface {
	Score(a population.Actor, v View) []Score
}

// descriptor is a Policy built from a function, so each agenda is data rather
// than a branch in shared code.
type descriptor struct {
	score func(a population.Actor, v View) []Score
}

func (d descriptor) Score(a population.Actor, v View) []Score { return d.score(a, v) }

var registry = map[profile.AgendaName]Policy{
	"hodl":        descriptor{hodlScores},
	"dapp":        descriptor{dappScores},
	"yield":       descriptor{yieldScores},
	"profit":      descriptor{profitScores},
	"civic":       descriptor{civicScores},
	"operator":    descriptor{operatorScores},
	"opportunist": descriptor{opportunistScores},
	"grantee":     descriptor{granteeScores},
	"disrupt":     adversary{cover: disruptCover},
	"extract":     adversary{cover: extractCover},
}

// choosable lists, per agenda, every profile intent its policy scores above
// zero in some world (TestIntentsMatchScores holds the two together). The
// engine's own steps (Idle, GoDark, GoLive) are not profile intents and are
// left out. lab/agendas.py keeps a copy to pick a fitted cluster's agenda.
var choosable = map[profile.AgendaName][]profile.IntentKind{
	"hodl":        {profile.IntentBuyADA, profile.IntentSellADA, profile.IntentSend},
	"dapp":        {profile.IntentBuyADA, profile.IntentMint, profile.IntentScriptCall, profile.IntentSellADA, profile.IntentSend},
	"yield":       {profile.IntentBuyADA, profile.IntentDelegate, profile.IntentRegisterStake, profile.IntentSellADA, profile.IntentWithdraw},
	"profit":      {profile.IntentBuyADA, profile.IntentDelegate, profile.IntentRegisterStake, profile.IntentSellADA, profile.IntentSend, profile.IntentWithdraw},
	"civic":       {profile.IntentDelegateDRep, profile.IntentRegisterDRep, profile.IntentRegisterStake, profile.IntentRetireDRep, profile.IntentVote},
	"operator":    {profile.IntentRegisterPool, profile.IntentRetirePool, profile.IntentUpdatePool, profile.IntentVote, profile.IntentWithdraw},
	"opportunist": {profile.IntentBuyADA, profile.IntentDelegate, profile.IntentMint, profile.IntentRegisterStake, profile.IntentScriptCall, profile.IntentSellADA, profile.IntentSend},
	"grantee":     {profile.IntentDelegateDRep, profile.IntentRegisterStake, profile.IntentScriptCall, profile.IntentWithdraw},
	"disrupt":     {profile.IntentSend},
	"extract":     {profile.IntentSend, profile.IntentWithdraw},
}

// Intents returns the profile intents the named agenda can ever choose, in
// sorted order. A profile weight on any other intent is dead: the agenda
// never scores it, so the actor never takes it. An adversary's attack steps
// come from its hook and are not included.
func Intents(name profile.AgendaName) ([]profile.IntentKind, error) {
	ks, ok := choosable[name]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnknown, name)
	}
	return slices.Clone(ks), nil
}

// For returns the policy for an agenda name.
func For(name profile.AgendaName) (Policy, error) {
	if p, ok := registry[name]; ok {
		return p, nil
	}
	return nil, fmt.Errorf("%w: %q", ErrUnknown, name)
}

// Decide scores the actor's intents and samples one using r. A view with
// an excitation (Excitation) multiplies the sale and buy scores by its
// boosts before the draw, and the decision keeps the chances they had
// before (Decision.Unexcited).
func Decide(a population.Actor, r *rand.Rand, v View, p Policy, w map[profile.IntentKind]float64) Decision {
	ss := p.Score(a, v)
	var unexcited [2]float64
	if e, ok := v.(Excitation); ok {
		unexcited[0], unexcited[1] = chances(ss, w)
		sells, buys := e.Boost()
		ss = excite(ss, sells, buys)
	}
	in, ss := Choose(a.ID, r, ss, w)
	d := Decision{Intent: in, Scores: ss, unexcited: unexcited}
	if pos, ok := positionOf(v, a.ID); ok {
		d.Position = &pos
	}
	return d
}

// Choose samples an intent with probability proportional to score times the
// weight in w (missing means 1). Scores and weights that are negative, NaN or
// infinite count as zero. When nothing is positive the intent is Idle. The
// returned scores are a copy sorted by kind, target and proposal, so the draw does not
// depend on the order the policy produced them in. The intent is a panic
// when the draw lands in the chosen score's panic part, the first
// Panic * weight of its share, so the split takes no draw of its own.
func Choose(actor population.ActorID, r *rand.Rand, scores []Score, w map[profile.IntentKind]float64) (Intent, []Score) {
	out := append([]Score(nil), scores...)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		if out[i].Target != out[j].Target {
			return out[i].Target < out[j].Target
		}
		return out[i].Proposal < out[j].Proposal
	})
	eff := make([]float64, len(out))
	total := 0.0

	for i, s := range out {
		weight := 1.0
		if x, ok := w[s.Kind]; ok {
			weight = finite(x)
		}

		out[i].Weight = &weight
		eff[i] = finite(s.Value) * weight
		total += eff[i]
	}

	if total <= 0 || math.IsInf(total, 0) {
		return Intent{Kind: Idle, Actor: actor}, out
	}
	u := r.Float64() * total
	last := -1
	for i, e := range eff {
		if e <= 0 {
			continue
		}
		last = i
		if u < e {
			break
		}
		u -= e
	}
	chosen := out[last]
	scared := u < min(finite(chosen.Panic), finite(chosen.Value))**chosen.Weight
	return Intent{Kind: chosen.Kind, Actor: actor, Target: chosen.Target, Proposal: chosen.Proposal, Panic: scared}, out
}

func finite(x float64) float64 {
	if math.IsNaN(x) || math.IsInf(x, 0) || x < 0 {
		return 0
	}
	return x
}

// Approximate lovelace cost of attempting each intent beyond its deposit:
// an amount floor plus a fee allowance. An intent whose cost and deposit
// exceed the balance scores zero so the planner never receives one it must
// reject.
var cost = map[profile.IntentKind]profile.Lovelace{
	profile.IntentSend:          2_000_000,
	profile.IntentDelegate:      500_000,
	profile.IntentRegisterStake: 1_000_000,
	profile.IntentWithdraw:      500_000,
	profile.IntentRegisterPool:  5_000_000,
	profile.IntentRetirePool:    500_000,
	profile.IntentUpdatePool:    500_000,
	profile.IntentRetireDRep:    500_000,
	profile.IntentRegisterDRep:  500_000,
	profile.IntentDelegateDRep:  500_000,
	profile.IntentVote:          500_000,
	profile.IntentScriptCall:    2_000_000,
	profile.IntentMint:          2_000_000,
	profile.IntentSellADA:       2_000_000,
}

// mainnetDeposits are the deposits an intent pays when the view does not
// know the chain's (Deposits): mainnet's keyDeposit, poolDeposit and
// dRepDeposit.
var mainnetDeposits = map[profile.IntentKind]profile.Lovelace{
	profile.IntentRegisterStake: 2_000_000,
	profile.IntentRegisterPool:  500_000_000,
	profile.IntentRegisterDRep:  500_000_000,
}

// purse is what an actor can pay with: its balance, and the chain's
// deposits when the view knows them.
type purse struct {
	// balance is the actor's spendable lovelace.
	balance profile.Lovelace
	// deposits is the view's Deposits capability, nil without one.
	deposits Deposits
}

func purseOf(v View, id population.ActorID) purse {
	d, _ := v.(Deposits)
	return purse{
		balance:  v.Balance(id),
		deposits: d,
	}
}

// need is the lovelace attempting kind takes: its cost and its deposit.
func (p purse) need(kind profile.IntentKind) profile.Lovelace {
	if p.deposits != nil {
		if d, ok := p.deposits.Deposit(kind); ok {
			return cost[kind] + d
		}
	}
	return cost[kind] + mainnetDeposits[kind]
}

// pick scores kind at value, or zero with a reason when the actor cannot pay.
func pick(kind profile.IntentKind, value float64, bal purse, why string) Score {
	if c := bal.need(kind); bal.balance < c {
		return Score{Kind: kind, Why: fmt.Sprintf("balance %d below cost %d", bal.balance, c)}
	}
	return Score{Kind: kind, Value: value, Why: why}
}

// withdraw scores collecting rewards. Conway refuses a withdrawal from an
// account with no vote delegation (ConwayWdrlNotDelegatedToDRep), so a view
// that shows none scores it zero.
func withdraw(a population.Actor, v View, value float64, bal purse, why string) Score {
	if g, ok := v.(Governance); ok && !g.VoteDelegated(a.ID) {
		return off(profile.IntentWithdraw, "withdrawal needs a vote delegation")
	}
	return pick(profile.IntentWithdraw, value, bal, why)
}

func off(kind profile.IntentKind, why string) Score { return Score{Kind: kind, Why: why} }
