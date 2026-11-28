package build

import (
	"context"
	"fmt"
	"math/big"

	"github.com/Salvionied/apollo/v2"
	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/conway"

	"github.com/chrisguiney/cardano-continuum/internal/govdoc"
	"github.com/chrisguiney/cardano-continuum/internal/keys"
	"github.com/chrisguiney/cardano-continuum/internal/protocol"
)

// Gov builds the governance transactions: DRep registration, hot-key authorisation, votes and proposals.
type Gov struct{ b *Builder }

// DRepRegistration registers a key-hash DRep, paying the DRep deposit.
type DRepRegistration struct {
	Spend
	DRep   keys.Signer
	Anchor *common.GovAnchor
}

// Role is the kind of voter a Vote speaks for.
type Role int

// Voter roles.
const (
	RoleDRep Role = iota + 1
	RoleCommittee
	RolePool
)

// Vote casts Choice (common.GovVoteNo, Yes or Abstain) on Action. Voter is
// the DRep key, the committee hot key or the pool cold key, by Role.
type Vote struct {
	Spend
	// Voter signs for the voter.
	Voter keys.Signer
	// Role is the voter class.
	Role Role
	// Action is the governance action voted on.
	Action common.GovActionId
	// Choice is the vote.
	Choice uint8
	// Anchor is the vote's rationale, nil for none. With Poll it is
	// the rationale naming Option instead.
	Anchor *common.GovAnchor
	// Poll is the action's poll, nil when it asks none. Choice must be
	// the vote of its option Option.
	Poll *govdoc.Poll
	// Option is the option of Poll the voter chose.
	Option int
	// Auth is a committee member's cold key, when the vote carries the
	// authorisation of its hot key (Voter); nil for none. Only from
	// protocol version 11 does a node take such a vote (fakechain
	// unelected).
	Auth *keys.Signer
}

// Proposal submits a governance action of type Action (info when
// empty), paying the governance action deposit, which is returned to the
// wallet's reward account. That account must be registered.
type Proposal struct {
	Spend
	// Action is the action type.
	Action ActionType
	// Anchor is the proposal's rationale. When it is zero, the proposal
	// publishes its CIP-108 document (govdoc.Proposal).
	Anchor common.GovAnchor
	// Change is what a parameter change proposes; it is required for one.
	Change *ParamChange
	// Fork is what a hard fork proposes; it is required for one.
	Fork *HardFork
	// Payees are what a treasury withdrawal pays; without any it asks
	// treasuryAsk for the wallet's own reward account.
	Payees []Payee
	// Guardrail reports that the network's constitution names Guardrail
	// as its proposal policy, so a parameter change or treasury
	// withdrawal names it and runs it.
	Guardrail bool
}

// Payee is one reward account a treasury withdrawal pays, and how much.
type Payee struct {
	// To is the reward (stake) address.
	To common.Address
	// Amount is the lovelace.
	Amount uint64
}

// HardFork is a hard fork's move and the hard fork it follows: the last
// enacted one, nil while none was ever enacted (prevGovActionId of the
// hard-fork purpose).
type HardFork struct {
	// From is the protocol version enacted now and To the one proposed;
	// To must be able to follow From (protocol.CanFollow).
	From, To protocol.Version
	// Prev is the predecessor.
	Prev *common.GovActionId
}

// ParamChange is a parameter change's update and the parameter change it
// follows: the last enacted one or a live proposal, nil while none was
// ever enacted.
type ParamChange struct {
	// Update holds the parameters the change sets.
	Update conway.ConwayProtocolParameterUpdate
	// Prev is the predecessor.
	Prev *common.GovActionId
}

// ActionType is a Conway governance action type, by the names profile
// files use (profile.Network.Proposals).
type ActionType string

// The action types Propose builds. A parameter change and a hard fork name
// the predecessor their ParamChange and HardFork give; the rest name none,
// which is right while no action of their purpose was ever enacted: honest
// voters never favour them (intent.neverFavoured), so none is.
const (
	ActionInfo                ActionType = "info"
	ActionParameterChange     ActionType = "parameter_change"
	ActionTreasuryWithdrawals ActionType = "treasury_withdrawals"
	ActionNoConfidence        ActionType = "no_confidence"
	ActionNewConstitution     ActionType = "new_constitution"
	ActionUpdateCommittee     ActionType = "update_committee"
	ActionHardFork            ActionType = "hard_fork_initiation"
)

// treasuryAsk is what a treasury withdrawal proposal without payees asks
// for its proposer: the amount only has to be positive
// (ZeroTreasuryWithdrawals rejects zero).
const treasuryAsk = 1_000_000

// constitutionAnchor is what a new-constitution proposal points at. Nothing
// fetches it.
var constitutionAnchor = common.GovAnchor{Url: "https://example.invalid/constitution", DataHash: common.Blake2b256Hash([]byte("continuum constitution"))}

// DRepRetirement deregisters a key-hash DRep, refunding its deposit.
type DRepRetirement struct {
	Spend
	DRep keys.Signer
}

// HotAuth authorises a hot key for committee member Cold.
type HotAuth struct {
	Spend
	Cold keys.Signer
	Hot  keys.Credential
}

func keyCred(c keys.Credential) common.Credential {
	return common.Credential{CredType: common.CredentialTypeAddrKeyHash, Credential: common.Blake2b224(c)}
}

// RegisterDRep registers the DRep key. The DRep key witnesses it.
func (f Gov) RegisterDRep(ctx context.Context, w keys.Wallet, r DRepRegistration) (Built, error) {
	return f.b.finish(ctx, w, spec{
		sp: r.Spend, need: f.b.params.DRepDeposit, signers: []keys.Signer{r.DRep},
		certs: []common.Certificate{&common.RegistrationDrepCertificate{
			CertType:       uint(common.CertificateTypeRegistrationDrep),
			DrepCredential: keyCred(r.DRep.KeyHash()), Amount: f.b.params.DRepDeposit, Anchor: r.Anchor,
		}},
	})
}

// RetireDRep deregisters the DRep key; the deposit returns in the change.
// The DRep key witnesses it.
func (f Gov) RetireDRep(ctx context.Context, w keys.Wallet, r DRepRetirement) (Built, error) {
	return f.b.finish(ctx, w, spec{
		sp: r.Spend, signers: []keys.Signer{r.DRep},
		certs: []common.Certificate{&common.DeregistrationDrepCertificate{
			CertType:       uint(common.CertificateTypeDeregistrationDrep),
			DrepCredential: keyCred(r.DRep.KeyHash()), Amount: f.b.params.DRepDeposit,
		}},
	})
}

// AuthorizeHot authorises a committee hot key. The cold key witnesses it.
func (f Gov) AuthorizeHot(ctx context.Context, w keys.Wallet, h HotAuth) (Built, error) {
	return f.b.finish(ctx, w, spec{
		sp: h.Spend, signers: []keys.Signer{h.Cold},
		certs: []common.Certificate{&common.AuthCommitteeHotCertificate{
			CertType:       uint(common.CertificateTypeAuthCommitteeHot),
			ColdCredential: keyCred(h.Cold.KeyHash()), HotCredential: keyCred(h.Hot),
		}},
	})
}

var voterTypes = map[Role]uint8{
	RoleDRep:      common.VoterTypeDRepKeyHash,
	RoleCommittee: common.VoterTypeConstitutionalCommitteeHotKeyHash,
	RolePool:      common.VoterTypeStakingPoolKeyHash,
}

// Vote casts a vote. The voter's key witnesses it.
func (f Gov) Vote(ctx context.Context, w keys.Wallet, v Vote) (Built, error) {
	t, ok := voterTypes[v.Role]
	if !ok {
		return Built{}, fmt.Errorf("build: unknown voter role %d", v.Role)
	}
	if v.Choice > common.GovVoteAbstain {
		return Built{}, fmt.Errorf("build: unknown vote %d", v.Choice)
	}
	voter := common.Voter{Type: t, Hash: v.Voter.KeyHash()}
	anchor, err := voteAnchor(voter, v)
	if err != nil {
		return Built{}, err
	}

	signers := []keys.Signer{v.Voter}

	var certs []common.Certificate
	if v.Auth != nil {
		if v.Role != RoleCommittee {
			return Built{}, fmt.Errorf("build: only a committee vote carries an authorisation")
		}
		signers = append(signers, *v.Auth)
		certs = []common.Certificate{&common.AuthCommitteeHotCertificate{
			CertType:       uint(common.CertificateTypeAuthCommitteeHot),
			ColdCredential: keyCred(v.Auth.KeyHash()), HotCredential: keyCred(v.Voter.KeyHash()),
		}}
	}
	return f.b.finish(ctx, w, spec{
		sp: v.Spend, signers: signers, certs: certs,
		add: func(a *apollo.Apollo) (*apollo.Apollo, error) {
			return a.AddVote(voter, v.Action, common.VotingProcedure{Vote: v.Choice, Anchor: anchor}), nil
		},
	})
}

// Propose submits a governance action. A treasury withdrawal pays the
// wallet's own reward account; a committee update keeps every member and
// re-states the genesis quorum. Under a constitution with the guardrail
// (Proposal.Guardrail), a parameter change and a treasury withdrawal name it
// as their policy and run it, with collateral from the inputs; one outside
// its bounds fails to build, as the script fails locally.
func (f Gov) Propose(ctx context.Context, w keys.Wallet, p Proposal) (Built, error) {
	act, err := f.govAction(w, p)
	if err != nil {
		return Built{}, err
	}

	if p.Anchor == (common.GovAnchor{}) {
		p.Anchor = proposalAnchor(w, p, act)
	}
	proc := conway.ConwayProposalProcedure{
		PPDeposit:       f.b.params.GovActionDeposit,
		PPRewardAccount: w.StakeAddress(),
		PPGovAction:     act,
		PPAnchor:        p.Anchor,
	}
	if !p.Guardrail || !guarded(p.Action) {
		return f.b.finish(ctx, w, spec{
			sp: p.Spend, need: f.b.params.GovActionDeposit,
			add: func(a *apollo.Apollo) (*apollo.Apollo, error) { return a.AddProposal(proc), nil },
		})
	}

	withPolicy(act)
	col, err := collateral(p.Inputs, collateralAmount)
	if err != nil {
		return Built{}, err
	}
	return f.b.finish(ctx, w, spec{
		sp: p.Spend, need: f.b.params.GovActionDeposit, proposing: true,
		add: func(a *apollo.Apollo) (*apollo.Apollo, error) {
			a = a.AddProposal(proc).AttachScript(Guardrail.Witness())
			return a.AddCollateral(col).SetCollateralAmount(collateralAmount), nil
		},
	})
}

// proposalAnchor is the anchor of the proposal's CIP-108 document, written
// from what the transaction shows, so a reader of the chain writes the
// same bytes (govdoc.FactsOf).
func proposalAnchor(w keys.Wallet, p Proposal, act conway.ConwayGovAction) common.GovAnchor {
	kind := string(p.Action)
	if kind == "" {
		kind = string(ActionInfo)
	}

	ins := make([]common.TransactionInput, len(p.Inputs))
	for i, u := range p.Inputs {
		ins[i] = u.Id
	}
	facts := govdoc.FactsOf(kind, w.StakeAddress(), act.Action, govdoc.Nonce(ins, 0))
	return govdoc.AnchorOf(facts.Bytes())
}

// voteAnchor is a vote's anchor: v.Anchor, or with a poll the voter's
// rationale naming its option.
func voteAnchor(voter common.Voter, v Vote) (*common.GovAnchor, error) {
	if v.Poll == nil {
		return v.Anchor, nil
	}

	if v.Option < 0 || v.Option >= len(v.Poll.Options) {
		return nil, fmt.Errorf("build: poll option %d of %d", v.Option, len(v.Poll.Options))
	}
	if c, ok := v.Poll.Options[v.Option].Choice(); !ok || c != v.Choice {
		return nil, fmt.Errorf("build: vote %d is not poll option %d's", v.Choice, v.Option)
	}
	doc := govdoc.Vote{Voter: voter.Type, Hash: voter.Hash, Action: v.Action.TransactionId, Index: v.Action.GovActionIdx, Option: v.Option, Poll: *v.Poll}
	a := govdoc.AnchorOf(doc.Bytes())
	return &a, nil
}

func (f Gov) govAction(w keys.Wallet, p Proposal) (conway.ConwayGovAction, error) {
	t, c := p.Action, p.Change
	switch t {
	case "", ActionInfo:
		info, err := common.NewInfoGovAction()
		if err != nil {
			return conway.ConwayGovAction{}, fmt.Errorf("build: info action: %w", err)
		}
		return conway.ConwayGovAction{Type: uint(common.GovActionTypeInfo), Action: info}, nil
	case ActionParameterChange:
		if c == nil {
			return conway.ConwayGovAction{}, fmt.Errorf("build: a parameter change needs its update")
		}
		return conway.ConwayGovAction{Type: uint(common.GovActionTypeParameterChange), Action: &conway.ConwayParameterChangeGovAction{
			Type: uint(common.GovActionTypeParameterChange), ActionId: c.Prev, ParamUpdate: c.Update,
		}}, nil
	case ActionUpdateCommittee:
		return conway.ConwayGovAction{Type: uint(common.GovActionTypeUpdateCommittee), Action: &common.UpdateCommitteeGovAction{
			Type: uint(common.GovActionTypeUpdateCommittee), CredEpochs: map[*common.Credential]uint64{}, Quorum: cbor.Rat{Rat: big.NewRat(2, 3)},
		}}, nil
	case ActionTreasuryWithdrawals:
		pays := map[*common.Address]uint64{}
		for _, py := range p.Payees {
			to := py.To
			pays[&to] += py.Amount
		}
		if len(pays) == 0 {
			to := w.StakeAddress()
			pays[&to] = treasuryAsk
		}
		return conway.ConwayGovAction{Type: uint(common.GovActionTypeTreasuryWithdrawal), Action: &common.TreasuryWithdrawalGovAction{
			Type: uint(common.GovActionTypeTreasuryWithdrawal), Withdrawals: pays,
		}}, nil
	case ActionNoConfidence:
		return conway.ConwayGovAction{Type: uint(common.GovActionTypeNoConfidence), Action: &common.NoConfidenceGovAction{
			Type: uint(common.GovActionTypeNoConfidence),
		}}, nil
	case ActionNewConstitution:
		c := &common.NewConstitutionGovAction{Type: uint(common.GovActionTypeNewConstitution)}
		c.Constitution.Anchor = constitutionAnchor
		return conway.ConwayGovAction{Type: uint(common.GovActionTypeNewConstitution), Action: c}, nil
	case ActionHardFork:
		return hardFork(p.Fork)
	}
	return conway.ConwayGovAction{}, fmt.Errorf("build: unsupported governance action type %q", t)
}

// hardFork is the HardForkInitiation action h proposes. A version that
// cannot follow the enacted one is refused here, as GOV-Propose would
// refuse it (validHFAction, formal-ledger-specifications f8059737f1db,
// src/Ledger/Conway/Specification/Gov.lagda.md).
func hardFork(h *HardFork) (conway.ConwayGovAction, error) {
	if h == nil {
		return conway.ConwayGovAction{}, fmt.Errorf("build: a hard fork needs its version")
	}

	if !protocol.CanFollow(h.To, h.From) {
		return conway.ConwayGovAction{}, fmt.Errorf("build: protocol version %s cannot follow %s", h.To, h.From)
	}

	a := &common.HardForkInitiationGovAction{Type: uint(common.GovActionTypeHardForkInitiation), ActionId: h.Prev}
	a.ProtocolVersion.Major, a.ProtocolVersion.Minor = h.To.Major, h.To.Minor
	return conway.ConwayGovAction{Type: uint(common.GovActionTypeHardForkInitiation), Action: a}, nil
}
