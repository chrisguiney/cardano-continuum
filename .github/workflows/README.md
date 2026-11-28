# .github/workflows

`ci.yml` runs on pushes to `main` and on manual dispatch. `models.yml` checks
the TLA+ models: on a push, the ones the change can affect
(`make models-changed`); nightly and on manual dispatch, all of them
(`make models`).

| Job | Runs on | Does |
|---|---|---|
| `static` | push | `make check-static`: build, vet, gofmt, golangci-lint, the generated-file drift check and the Helm chart lint and render (`make chart-check`) |
| `test` | push | `make test-race SHARD=...`, one job per shard (`engine-a`, `engine-b`, `engine-internal`, `cli`, `rest`); together they run every test once |
| `web-test` | push | `make web-test`: typecheck and Vitest for [`web/`](../../web/README.md) (Node 22) |
| `models` (`models.yml`) | push, nightly, dispatch | `make models-install` (pinned JDK and jars, cached on `install-tla.sh`), then `make models-changed BASE=<commit before the push>` or `make models`, with `TLC_REQUIRE_PINNED_JAVA=1` |
| `models-conform` (`models-conform.yml`) | dispatch only (a nightly schedule is a comment away) | `make models-install`, then `make models-conform`: the governance models' traces replayed against the executable Agda spec in the pinned image of `models/conform/Dockerfile` |

No job runs the end-to-end suite: GitHub's runners have no cluster. It runs
against a cluster you provide, with `make e2e E2E_CONTEXT=<context>
CONTINUUM_REGISTRY=<registry>` (see the [README](../../README.md#end-to-end-tests)).

`static` and `test` together are `make check`, the local entry point. Actions
are pinned by commit SHA; the `static` job reads the golangci-lint version from
the Makefile's `GOLANGCI_LINT_VERSION`. Each Go job restores and saves its own
module and build cache, saving even when the job fails.

`.github/` has no README of its own on purpose: GitHub shows a
`.github/README.md` on the repository's front page in place of the root
[README](../../README.md).
