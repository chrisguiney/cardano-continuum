# Scenario library

Each file is one scenario in abstract form (format version 1): a model
family, where it came from (`trace`, `vector`, `walk` or `table`), its
provenance (model repository, commit, spec, cfg, invariant) and the model
state the adapter in `internal/scenario` turns into transactions. The file's
path below this directory is its id.

Only a small curated set is committed. Regenerate the rest, into
`scenarios/generated` (ignored by git):

    make scenarios TLA_REPO=https://github.com/chrisguiney/gouroboros-tla-models TLA_REF=cb40c04
    make vectors   TLA_REPO=... TLA_REF=...
    go run ./cmd/continuum scenario vectors scenarios/vectors/*.vectors.jsonl

Run them against the in-memory chain:

    go run ./cmd/continuum scenario run scenarios
    go run ./cmd/continuum scenario run -v scenarios/generated
    go run ./cmd/continuum scenario run ledger-utxo/UtxoGoTtlExclusiveBug/0

The harvest needs TLC with `-dumpTrace` (the 1.8.0 jar of `make models-install`).

## Known disagreements

None: the fake chain, which validates with gouroboros v0.224.1, answers
every committed scenario as the model does. A scenario it answers against
the model is listed in `knownDisagreements` (internal/scenario) and here,
and kept as a regression attack until the dependency follows the reference.

`codec/MultiAssetQuantityMainBug` and
`codec/table/MultiAssetQuantity/outputAsset-five-bignumLongTag` (an output
asset quantity written as a CBOR bignum, which the reference refuses because
it reads quantities with `decodeWord64`) disagreed under gouroboros v0.220.1.
