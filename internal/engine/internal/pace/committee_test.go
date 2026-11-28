package pace

import (
	"testing"

	"github.com/chrisguiney/cardano-continuum/internal/agenda"
	"github.com/chrisguiney/cardano-continuum/internal/population"
	"github.com/chrisguiney/cardano-continuum/internal/profile"
)

// seatView is a committee and one open parameter change, as the network
// proposer sees them.
type seatView struct {
	// seats is the number of committee seats.
	seats int
	// voted holds the seats with a vote on the change.
	voted map[int]bool
	// authorised holds the seats whose hot key the view has seen authorised.
	authorised map[int]bool
	// joint is JointAuth: the protocol version is 11 or later.
	joint bool
}

func (seatView) Balance(population.ActorID) profile.Lovelace               { return 0 }
func (seatView) Pools() []agenda.PoolInfo                                  { return nil }
func (seatView) Epoch() uint64                                             { return 0 }
func (seatView) StakeRegistered(population.ActorID) bool                   { return false }
func (seatView) DelegatedTo(population.ActorID) (population.ActorID, bool) { return 0, false }
func (seatView) PoolRegistered(population.ActorID) bool                    { return false }

func (seatView) OpenProposals() []agenda.ProposalInfo {
	return []agenda.ProposalInfo{{
		ID:      "aa#0",
		Expires: 2,
		Type:    "parameter_change",
	}}
}

func (seatView) Voted(population.ActorID, agenda.ProposalID) bool { return false }
func (seatView) DRepRegistered(population.ActorID) bool           { return false }
func (seatView) DReps() []population.ActorID                      { return nil }
func (seatView) VoteDelegated(population.ActorID) bool            { return false }

func (v seatView) Seats() int                                        { return v.seats }
func (v seatView) CommitteeVoted(seat int, _ agenda.ProposalID) bool { return v.voted[seat] }
func (v seatView) HotAuthorized(seat int) bool                       { return v.authorised[seat] }
func (v seatView) JointAuth() bool                                   { return v.joint }

// seatEnv is the pace's agenda and in-flight sides over one seatView.
type seatEnv struct {
	// view is what the agenda reads.
	view seatView
	// flying holds the intent kinds in flight.
	flying map[string]bool
}

func (e seatEnv) Agenda() agenda.View                             { return e.view }
func (e seatEnv) InFlight(_ population.ActorID, kind string) bool { return e.flying[kind] }

// The proposer's committee decision is models/specs/committee's Decide:
// below protocol version 11 a due seat the view has not seen authorised
// gets a committee_auth of its own first, one in flight at a time, and a
// vote goes only to a seat the view has seen authorised
// (CommitteeBundleFixed; a vote carrying its authorisation there is
// CommitteeBundleBug's ConwayMempoolFailure). From 11 the seat due
// soonest votes at once (CommitteeFork).
func TestCommitteeDecisionFollowsModel(t *testing.T) {
	t.Parallel()
	auth := string(agenda.CommitteeAuth)
	tests := []struct {
		name       string
		voted      map[int]bool
		authorised map[int]bool
		joint      bool
		flying     map[string]bool
		kind       profile.IntentKind
		seat       population.ActorID
	}{
		{
			name: "unauthorised seat is authorised first",
			kind: agenda.CommitteeAuth,
			seat: 0,
		},
		{
			name:       "authorisation before an authorised seat's vote",
			authorised: map[int]bool{0: true},
			kind:       agenda.CommitteeAuth,
			seat:       1,
		},
		{
			name:       "authorised seat votes while an authorisation flies",
			authorised: map[int]bool{1: true},
			flying:     map[string]bool{auth: true},
			kind:       agenda.CommitteeVote,
			seat:       1,
		},
		{
			name:   "nothing authorised and one in flight waits",
			flying: map[string]bool{auth: true},
			kind:   agenda.Idle,
		},
		{
			name:  "from 11 the soonest seat votes unauthorised",
			joint: true,
			kind:  agenda.CommitteeVote,
			seat:  0,
		},
		{
			name:  "every seat voted is idle",
			voted: map[int]bool{0: true, 1: true, 2: true},
			kind:  agenda.Idle,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			env := seatEnv{
				view: seatView{
					seats:      3,
					voted:      tc.voted,
					authorised: tc.authorised,
					joint:      tc.joint,
				},
				flying: tc.flying,
			}
			pp := newPop(Spec{}, Env{
				Agenda: env,
				Flight: env,
			})
			d := pp.committeeVote(7)
			if d.Intent.Kind != tc.kind {
				t.Fatalf("intent %s (%+v), want %s", d.Intent.Kind, d.Scores, tc.kind)
			}

			if tc.kind != agenda.Idle && d.Intent.Target != tc.seat {
				t.Fatalf("seat %d, want %d", d.Intent.Target, tc.seat)
			}
		})
	}
}
