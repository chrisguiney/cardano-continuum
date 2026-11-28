package govdoc

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/blinklabs-io/gouroboros/ledger/common"
)

// TestHashVectors pins Hash to blake2b-256 by its published test values.
func TestHashVectors(t *testing.T) {
	t.Parallel()
	tests := []struct{ in, want string }{
		{"", "0e5751c026e543b2e8ab2eb06099daa1d1e5df47778f7787faab45cdf12fe3a8"},
		{"abc", "bddd813c634239723171ef3fee98579b94964e3bb1cb3e427262c8c068d52319"},
	}
	for _, tt := range tests {
		h := Hash([]byte(tt.in))
		if got := hex.EncodeToString(h[:]); got != tt.want {
			t.Errorf("Hash(%q) = %s, want %s", tt.in, got, tt.want)
		}
	}
}

func facts(kind string, n byte) Proposal {
	return Proposal{
		Kind:     kind,
		Proposer: [28]byte{0xaa, n},
		Nonce:    [32]byte{n, 1, 2, 3},
		Payees: []Payee{
			{Stake: [28]byte{0xbb, n}, Lovelace: 2_500_000_000},
			{Stake: [28]byte{0xaa, n}, Lovelace: 1_000_000},
		},
	}
}

// TestProposalPinned pins a known document's hash: the bytes are what the
// chain's anchors commit to, so any change to them is a format change that
// must be deliberate. The pinned values were checked on the written bytes
// with an independent blake2b-256 (Python's hashlib.blake2b, digest_size 32).
func TestProposalPinned(t *testing.T) {
	t.Parallel()
	tests := []struct{ kind, want string }{
		{"info", "ee3e1f6d2dbaf4f4741269a419b6a6fa785dda8f42507af7cc8bb6154462b854"},
		{"treasury_withdrawals", "2ff5034540277b3b931ae15d2eeba7889161e154167fa64517a85049ff2c3bfd"},
	}
	for _, tt := range tests {
		h := Hash(facts(tt.kind, 7).Bytes())
		if got := hex.EncodeToString(h[:]); got != tt.want {
			t.Errorf("%s document hash %s, want %s", tt.kind, got, tt.want)
		}
	}
}

// document108 is the part of a CIP-108 document the tests read.
type document108 struct {
	Context       json.RawMessage `json:"@context"`
	HashAlgorithm string          `json:"hashAlgorithm"`
	Authors       []struct {
		Name string `json:"name"`
	} `json:"authors"`
	Body struct {
		Title      string      `json:"title"`
		Abstract   string      `json:"abstract"`
		Motivation string      `json:"motivation"`
		Rationale  string      `json:"rationale"`
		References []Reference `json:"references"`
		Poll       *Poll       `json:"poll"`
	} `json:"body"`
}

// TestProposalFields checks every kind's document against CIP-108's
// compulsory fields and character limits (Extended Vocabulary), across
// many nonces so every catalogue entry is drawn.
func TestProposalFields(t *testing.T) {
	t.Parallel()
	for _, kind := range kinds {
		for n := range 64 {
			p := facts(kind, byte(n))
			var d document108
			if err := json.Unmarshal(p.Bytes(), &d); err != nil {
				t.Fatalf("%s/%d: %v", kind, n, err)
			}

			b := d.Body
			switch {
			case d.HashAlgorithm != "blake2b-256" || len(d.Context) == 0:
				t.Errorf("%s/%d: hashAlgorithm %q, context %d bytes", kind, n, d.HashAlgorithm, len(d.Context))
			case b.Title == "" || utf8.RuneCountInString(b.Title) > 80:
				t.Errorf("%s/%d: title %q", kind, n, b.Title)
			case b.Abstract == "" || utf8.RuneCountInString(b.Abstract) > 2500:
				t.Errorf("%s/%d: abstract %d characters", kind, n, utf8.RuneCountInString(b.Abstract))
			case b.Motivation == "" || b.Rationale == "" || len(b.References) == 0:
				t.Errorf("%s/%d: motivation, rationale or references empty", kind, n)
			case len(d.Authors) == 0 || d.Authors[0].Name == "":
				t.Errorf("%s/%d: no named author", kind, n)
			case (kind == "info") != (b.Poll != nil):
				t.Errorf("%s/%d: poll %v", kind, n, b.Poll)
			}

			for _, r := range b.References {
				if r.Type != "Other" && r.Type != "GovernanceMetadata" || r.Label == "" || r.URI == "" {
					t.Errorf("%s/%d: reference %+v", kind, n, r)
				}
			}
		}
	}
}

// TestTreasuryAuthors names each recipient beside the proposer, once.
func TestTreasuryAuthors(t *testing.T) {
	t.Parallel()
	var d document108
	if err := json.Unmarshal(facts("treasury_withdrawals", 3).Bytes(), &d); err != nil {
		t.Fatal(err)
	}
	if len(d.Authors) != 2 {
		t.Fatalf("authors %+v, want the proposer and one other recipient", d.Authors)
	}
	if !strings.Contains(d.Body.Motivation, "2,501") {
		t.Errorf("motivation %q does not state the 2,501 ADA asked", d.Body.Motivation)
	}
}

// TestDeterministic: equal facts give equal bytes.
func TestDeterministic(t *testing.T) {
	t.Parallel()
	for _, kind := range kinds {
		a, b := facts(kind, 1).Bytes(), facts(kind, 1).Bytes()
		if !bytes.Equal(a, b) {
			t.Errorf("%s: two encodings differ", kind)
		}
	}
}

// TestCatalogue: every poll offers at least one option for each vote, so
// Pick can give each vote its whole share.
func TestCatalogue(t *testing.T) {
	t.Parallel()
	for i, pt := range polls {
		seen := map[uint8]bool{}
		for _, o := range pt.poll.Options {
			c, ok := o.Choice()
			if !ok {
				t.Errorf("poll %d: option %q votes %q", i, o.Label, o.Vote)
			}
			seen[c] = true
		}
		if len(seen) != 3 {
			t.Errorf("poll %d %q: votes %v, want all three", i, pt.poll.Question, seen)
		}
	}
}

// plainVote is the vote a draw x gives under mix without a poll: yes, then
// no, then abstain, by cumulative share.
func plainVote(x float64, mix [3]float64) uint8 {
	switch {
	case x < mix[0]:
		return common.GovVoteYes
	case x < mix[0]+mix[1]:
		return common.GovVoteNo
	}
	return common.GovVoteAbstain
}

// TestPick: the option a draw picks votes as the draw would without a
// poll, so a poll changes what a vote says, not how the votes split.
func TestPick(t *testing.T) {
	t.Parallel()
	mixes := [][3]float64{{0.9, 0.03, 0.07}, {0.1, 0.8, 0.1}, {1, 0, 0}}
	for _, pt := range polls {
		for _, m := range mixes {
			for i := range 1000 {
				x := float64(i) / 1000
				o := pt.poll.Pick(x, m)
				got, _ := pt.poll.Options[o].Choice()
				if want := plainVote(x, m); got != want {
					t.Fatalf("%q mix %v x %.3f: option %d votes %d, want %d", pt.poll.Question, m, x, o, got, want)
				}
			}
		}
	}
}

// TestPickSpread: within one vote every option is chosen.
func TestPickSpread(t *testing.T) {
	t.Parallel()
	p := polls[0].poll
	seen := map[int]bool{}
	for i := range 1000 {
		seen[p.Pick(float64(i)/1000, [3]float64{0.5, 0.3, 0.2})] = true
	}
	if len(seen) != len(p.Options) {
		t.Errorf("picked %v of %d options", seen, len(p.Options))
	}
}

func vote(option int) Vote {
	p, _ := PollFor("info", [32]byte{9})
	return Vote{
		Voter:  common.VoterTypeDRepKeyHash,
		Hash:   [28]byte{1, 2},
		Action: [32]byte{3, 4},
		Index:  0,
		Option: option,
		Poll:   p,
	}
}

// TestVoteDocument: a rationale is a CIP-100 document whose body comments
// and names the option chosen.
func TestVoteDocument(t *testing.T) {
	t.Parallel()
	v := vote(1)
	var d struct {
		HashAlgorithm string `json:"hashAlgorithm"`
		Authors       []struct {
			Name string `json:"name"`
		} `json:"authors"`
		Body struct {
			Comment string  `json:"comment"`
			Answer  *Answer `json:"answer"`
		} `json:"body"`
	}
	if err := json.Unmarshal(v.Bytes(), &d); err != nil {
		t.Fatal(err)
	}
	if d.HashAlgorithm != "blake2b-256" || len(d.Authors) != 1 || d.Body.Comment == "" {
		t.Fatalf("rationale %+v", d)
	}
	if a := d.Body.Answer; a == nil || a.Option != 1 || a.Label != v.Poll.Options[1].Label || a.Question != v.Poll.Question {
		t.Errorf("answer %+v", d.Body.Answer)
	}
}

// TestMatch recovers the option from the anchor's hash alone, and finds
// none for a hash no option gives.
func TestMatch(t *testing.T) {
	t.Parallel()
	for o := range vote(0).Poll.Options {
		v := vote(o)
		h := Hash(v.Bytes())
		probe := v
		probe.Option = -1
		got, doc, ok := probe.Match(h)
		if !ok || got != o || !bytes.Equal(doc, v.Bytes()) {
			t.Errorf("option %d: matched %d %v", o, got, ok)
		}
	}
	if _, _, ok := vote(0).Match([32]byte{}); ok {
		t.Error("a zero hash matched an option")
	}
}

type input struct {
	id  common.Blake2b256
	idx uint32
}

func (i input) Id() common.Blake2b256 { return i.id }

func (i input) Index() uint32 { return i.idx }

// TestNonce takes the least input, whatever order the inputs come in, and
// tells proposals of one transaction apart.
func TestNonce(t *testing.T) {
	t.Parallel()
	a, b := input{common.Blake2b256{1}, 5}, input{common.Blake2b256{1}, 2}
	c := input{common.Blake2b256{0, 9}, 7}
	x := Nonce([]Input{a, b, c}, 0)
	if y := Nonce([]Input{b, c, a}, 0); x != y {
		t.Error("input order changed the nonce")
	}
	if x == Nonce([]Input{a, b}, 0) {
		t.Error("dropping the least input left the nonce unchanged")
	}
	if x == Nonce([]Input{a, b, c}, 1) {
		t.Error("the proposal index left the nonce unchanged")
	}
}

// TestAnchor names the document by hash in a URL the ledger takes (at
// most 128 bytes, Conway's Url bound).
func TestAnchor(t *testing.T) {
	t.Parallel()
	doc := facts("info", 1).Bytes()
	a := AnchorOf(doc)
	h := Hash(doc)
	if a.DataHash != common.Blake2b256(h) || len(a.Url) > 128 || !strings.HasSuffix(a.Url, hex.EncodeToString(h[:])) {
		t.Errorf("anchor %s %x", a.Url, a.DataHash)
	}
}
