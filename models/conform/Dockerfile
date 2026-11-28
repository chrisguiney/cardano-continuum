# The executable formal ledger spec and the trace replay, pinned.
#
# GHC 9.6.7 and cabal-install 3.14.1.1: the official Haskell image, by its
# multi-architecture index digest (arm64 and amd64).
FROM haskell:9.6.7-slim-bullseye@sha256:3abe1175a5466fe760ed90937b32b42be340281b6707dace6d5addea2148d05e

# formal-ledger-specifications master-artifacts at 9d5f0538, the commit
# "Artifacts generated from f8059737f1dbbd8ea608396adf5feacbc28a7feb": the
# Haskell that the spec's own CI extracted from the Agda at the commit the
# models cite (src/Ledger/Conway/Specification at f8059737f1db). The build
# refuses any other generating commit.
ARG FLS_REPO=https://github.com/IntersectMBO/formal-ledger-specifications.git
ARG FLS_ARTIFACTS=9d5f053871ff431c0fc8f552ff67767747c346d1
ARG FLS_SOURCE=f8059737f1dbbd8ea608396adf5feacbc28a7feb

WORKDIR /src
RUN git init -q fls \
 && git -C fls fetch -q --depth 1 "$FLS_REPO" "$FLS_ARTIFACTS" \
 && git -C fls checkout -q FETCH_HEAD \
 && test "$(git -C fls rev-parse HEAD)" = "$FLS_ARTIFACTS" \
 && git -C fls log -1 --format=%s | grep -qx "Artifacts generated from $FLS_SOURCE" \
 && mv fls/hs spec \
 && rm -rf fls

# The spec library first, in its own layer: a change to the replay alone
# rebuilds only the replay.
COPY cabal.project ./
COPY replay/continuum-conform.cabal ./replay/
RUN cabal update -v0 \
 && cabal build -v1 -j lib:cardano-ledger-executable-spec

COPY replay ./replay
RUN cabal build -v1 -j exe:agda-replay \
 && cp "$(cabal list-bin agda-replay)" /usr/local/bin/agda-replay

ENTRYPOINT ["/usr/local/bin/agda-replay"]
