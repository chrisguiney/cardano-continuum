package chain

import (
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/common"
)

// committeeWorld is paramWorld with three committee seats (hot keys 50, 51
// and 52, cold keys 40, 41 and 42): the seats in auth have their hot key
// authorised, and votes holds each seat's vote on the change by hot key.
// It returns whether the change is enacted at the boundary into epoch 2.
func committeeWorld(t *testing.T, minSize int, term uint64, auth []byte, votes map[byte]uint8) bool {
	t.Helper()
	v, blocks := delegated(t, 10)
	v.cfg.GovLifetime = 1
	v.cfg.CommitteeMinSize = minSize
	v.cfg.CommitteeTerm = term
	for i := range 3 {
		v.cfg.Book.AddCommittee(hash224(byte(50+i)), i)
	}

	d := hash224(8)
	var certs []common.Certificate
	for _, h := range auth {
		certs = append(certs, &common.AuthCommitteeHotCertificate{ColdCredential: credOf(h - 10), HotCredential: credOf(h)})
	}

	b2 := nextAt(&blocks[0], 2, 2,
		certTx(70, &common.RegistrationDrepCertificate{DrepCredential: credOf(8)}),
		certTx(71, &common.VoteDelegationCertificate{
			StakeCredential: credOf(2), Drep: common.Drep{Type: common.DrepTypeAddrKeyHash, Credential: d[:]},
		}),
		certTx(73, certs...))
	mustApply(t, v, b2)

	change := GovID{Tx: txid(72)}
	tx := Tx{Hash: txid(72), Proposals: []Proposal{{ID: change, Type: "parameter_change"}},
		Votes: []Vote{{Voter: Voter{Kind: common.VoterTypeDRepKeyHash, Hash: d}, Action: change, Choice: common.GovVoteYes}}}
	for h, c := range votes {
		tx.Votes = append(tx.Votes, Vote{Voter: Voter{Kind: common.VoterTypeConstitutionalCommitteeHotKeyHash, Hash: hash224(h)}, Action: change, Choice: c})
	}

	b3 := nextAt(&b2, 101, 3, tx)
	mustApply(t, v, b3)
	mustApply(t, v, nextAt(&b3, 201, 4))

	ps := v.Proposals("parameter_change")
	if len(ps) != 1 {
		t.Fatalf("proposals %+v", ps)
	}
	return ps[0].Enacted
}

// The view's committee judgement is the ledger's AcceptedByCC
// (formal-ledger-specifications f8059737f1db, src/Ledger/Conway/
// Specification/Ratify.lagda.md): only active seats count, those with an
// authorised hot key whose term has not ended; an active seat that did not
// vote is no, an abstention counts nothing; fewer active seats than
// ccMinSize accept nothing (models/specs/committee CommitteeBookSeatsBug,
// CommitteeBookSeatsFixed).
func TestCommitteeTallyIsAcceptedByCC(t *testing.T) {
	t.Parallel()
	yes, no, abs := common.GovVoteYes, common.GovVoteNo, common.GovVoteAbstain
	all := []byte{50, 51, 52}
	tests := []struct {
		name    string
		minSize int
		term    uint64
		auth    []byte
		votes   map[byte]uint8
		want    bool
	}{
		{"two of three active is below the minimum size", 3, 0, []byte{50, 51}, map[byte]uint8{50: yes, 51: yes}, false},
		{"two yes of three active", 3, 0, all, map[byte]uint8{50: yes, 51: yes}, true},
		{"an unvoted active seat is no", 3, 0, all, map[byte]uint8{50: yes}, false},
		{"an abstention counts nothing", 3, 0, all, map[byte]uint8{50: yes, 51: yes, 52: abs}, true},
		{"abstain and no", 3, 0, all, map[byte]uint8{50: yes, 51: abs, 52: no}, false},
		{"an unauthorised seat counts nothing", 1, 0, []byte{50}, map[byte]uint8{50: yes}, true},
		{"every seat abstaining accepts nothing", 1, 0, all, map[byte]uint8{50: abs, 51: abs, 52: abs}, false},
		{"terms ended at epoch 1", 0, 1, all, map[byte]uint8{50: yes, 51: yes, 52: yes}, false},
		{"terms end with the boundary's epoch", 0, 2, all, map[byte]uint8{50: yes, 51: yes, 52: yes}, true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := committeeWorld(t, tc.minSize, tc.term, tc.auth, tc.votes); got != tc.want {
				t.Fatalf("enacted %t, want %t", got, tc.want)
			}
		})
	}
}

// hotAuth authorises hot key hot for cold key hot - 10 in transaction id:
// a committee vote counts only once its hot key is authorised.
func hotAuth(id uint64, hot byte) Tx {
	return certTx(id, &common.AuthCommitteeHotCertificate{ColdCredential: credOf(hot - 10), HotCredential: credOf(hot)})
}
