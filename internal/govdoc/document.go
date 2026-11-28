package govdoc

import (
	"bytes"
	"encoding/hex"
	"encoding/json"

	"github.com/blinklabs-io/gouroboros/ledger/common"

	"github.com/chrisguiney/cardano-continuum/internal/ident"
)

// hashAlgorithm is CIP-100's only hashAlgorithm value.
const hashAlgorithm = "blake2b-256"

// URLPrefix is the path an anchor's URL names its document by: the API
// serves each document the chain's anchors commit to at URLPrefix plus the
// hash in hex. The URL is relative, so it resolves against whichever API
// serves the run.
const URLPrefix = "/api/anchors/"

// vocab is the IRI prefix of this package's extension terms (poll, answer).
const vocab = "https://" + ident.Module + "/tree/main/internal/govdoc#"

// proposalContext is the CIP-108 context (cip-0108.common.jsonld) with the
// poll term added to the body.
const proposalContext = `{
"CIP100": "https://github.com/cardano-foundation/CIPs/blob/master/CIP-0100/README.md#",
"CIP108": "https://github.com/cardano-foundation/CIPs/blob/master/CIP-0108/README.md#",
"hashAlgorithm": "CIP100:hashAlgorithm",
"body": {"@id": "CIP108:body", "@context": {
  "references": {"@id": "CIP108:references", "@container": "@set", "@context": {
    "GovernanceMetadata": "CIP100:GovernanceMetadataReference",
    "Other": "CIP100:OtherReference",
    "label": "CIP100:reference-label",
    "uri": "CIP100:reference-uri",
    "referenceHash": {"@id": "CIP108:referenceHash", "@context": {
      "hashDigest": "CIP108:hashDigest", "hashAlgorithm": "CIP100:hashAlgorithm"}}}},
  "title": "CIP108:title",
  "abstract": "CIP108:abstract",
  "motivation": "CIP108:motivation",
  "rationale": "CIP108:rationale",
  "poll": {"@id": "` + vocab + `poll", "@context": {
    "question": "` + vocab + `question",
    "options": {"@id": "` + vocab + `options", "@container": "@list"},
    "label": "` + vocab + `label",
    "vote": "` + vocab + `vote"}}}},
"authors": {"@id": "CIP100:authors", "@container": "@set", "@context": {
  "did": "@id",
  "name": "http://xmlns.com/foaf/0.1/name",
  "witness": {"@id": "CIP100:witness", "@context": {
    "witnessAlgorithm": "CIP100:witnessAlgorithm",
    "publicKey": "CIP100:publicKey",
    "signature": "CIP100:signature"}}}}
}`

// voteContext is the CIP-100 context (cip-0100.common.jsonld), in the
// CIP-108 file's prefixed form, with the answer term added to the body.
const voteContext = `{
"CIP100": "https://github.com/cardano-foundation/CIPs/blob/master/CIP-0100/README.md#",
"hashAlgorithm": "CIP100:hashAlgorithm",
"body": {"@id": "CIP100:body", "@context": {
  "comment": "CIP100:comment",
  "answer": {"@id": "` + vocab + `answer", "@context": {
    "question": "` + vocab + `question",
    "option": "` + vocab + `option",
    "label": "` + vocab + `label"}}}},
"authors": {"@id": "CIP100:authors", "@container": "@set", "@context": {
  "did": "@id",
  "name": "http://xmlns.com/foaf/0.1/name"}}
}`

// Author is a document's author: a generic name, never a real person or
// organisation, and no witness (see the package documentation).
type Author struct {
	// Name is the author's display name.
	Name string `json:"name"`
}

// Reference is a body reference (CIP-100, references; CIP-108, Extended
// Vocabulary).
type Reference struct {
	// Type is "GovernanceMetadata" for another CIP-100 document, else
	// "Other".
	Type string `json:"@type"`
	// Label is the reference's display name.
	Label string `json:"label"`
	// URI is where it is.
	URI string `json:"uri"`
}

// proposalBody is a CIP-108 body (Extended Vocabulary) with the poll.
type proposalBody struct {
	// Title is at most 80 characters.
	Title string `json:"title"`
	// Abstract is at most 2500 characters.
	Abstract string `json:"abstract"`
	// Motivation is the problem the action addresses.
	Motivation string `json:"motivation"`
	// Rationale is how the action addresses it.
	Rationale string `json:"rationale"`
	// References are the documents the body cites.
	References []Reference `json:"references"`
	// Poll is an Info action's question; nil for any other action.
	Poll *Poll `json:"poll,omitempty"`
}

// voteBody is a CIP-100 body with the poll answer.
type voteBody struct {
	// Comment is the voter's rationale.
	Comment string `json:"comment"`
	// Answer is the option the voter chose.
	Answer Answer `json:"answer"`
}

// document is the CIP-100 envelope (Specification, High level
// description) around a body.
type document[B any] struct {
	// Context is the JSON-LD context.
	Context json.RawMessage `json:"@context"`
	// HashAlgorithm is hashAlgorithm.
	HashAlgorithm string `json:"hashAlgorithm"`
	// Authors are the document's authors.
	Authors []Author `json:"authors"`
	// Body is what the authors say.
	Body B `json:"body"`
}

// Hash is the blake2b-256 of a document's raw bytes, the anchor's data
// hash (CIP-100, Hashing and Signatures).
func Hash(doc []byte) [32]byte { return common.Blake2b256Hash(doc) }

// AnchorOf is the anchor naming doc: its hash, and the URL the API serves
// it at.
func AnchorOf(doc []byte) common.GovAnchor {
	h := Hash(doc)
	return common.GovAnchor{Url: URLPrefix + hex.EncodeToString(h[:]), DataHash: h}
}

// encode is a document's canonical bytes: indented JSON in the field order
// of its types, no HTML escaping, a final newline. The bytes are what the
// anchor hashes, so they must not change for the same facts.
func encode[B any](d document[B]) []byte {
	var buf bytes.Buffer
	e := json.NewEncoder(&buf)
	e.SetEscapeHTML(false)
	e.SetIndent("", "  ")
	if err := e.Encode(d); err != nil {
		// Only an invalid context could fail, and the contexts are
		// constants TestProposalFields and TestVoteDocument decode.
		panic("govdoc: encode: " + err.Error())
	}
	return buf.Bytes()
}
