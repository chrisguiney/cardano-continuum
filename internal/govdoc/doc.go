// Package govdoc writes the governance metadata the run's proposers and
// voters publish behind their anchors: a CIP-108 document for each
// proposal and a CIP-100 rationale for each vote on a poll.
//
// A document is a pure function of facts the chain shows: the action, the
// proposer's reward account, the transaction's inputs and, for a vote, the
// voter, the action voted on and the option chosen. So whoever reads the
// chain (the explorer) writes the same bytes again and serves them by
// hash, and the hash on chain is checkable without any store of documents.
//
// The anchor's data hash is the blake2b-256 of the document's raw bytes
// (CIP-100, Specification: "The hash in the anchor MUST be the hash of the
// raw bytes of the content"). Authors carry a generic name and no witness:
// a witness signs the RDF-canonicalised body (CIP-100, Hashing and
// Signatures), which this package does not compute, so readers treat the
// authorship as unverified, as CIP-100 asks of tools.
//
// A poll is this package's extension of the CIP-108 body: an Info action
// asks a question with fixed options, each standing for a Yes, No or
// Abstain vote, and a voter's rationale names the option it chose. CIP-100
// (Augmentations) allows such a context term outside a CIP.
//
// Specifications, CIPs repository at master on 2026-11-28:
// https://github.com/cardano-foundation/CIPs/blob/master/CIP-0100/README.md
// https://github.com/cardano-foundation/CIPs/blob/master/CIP-0108/README.md
package govdoc
