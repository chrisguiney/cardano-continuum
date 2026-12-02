# web/src/lib

Non-visual code.

- API: `api.ts` (`getJSON`), `hooks.ts` (`usePoll`), `meta.ts` (the server's
  enum sets), `feed.ts` (the decision event stream), `query.ts`,
  `paging.ts`, `search.ts`, `controls.ts`.
- Types: `types.ts` mirrors the JSON of `internal/httpapi`; `extypes.ts` the
  explorer's responses.
- Routing: `router.ts` (`parseRoute` validates each route's argument), `nav.ts` (the
  sidebar's groups), `sidebar.ts` (remembered collapsed state).
- Per-view logic: `actorcols.ts`, `actordetail.ts`, `adversaries.ts`,
  `chance.ts`, `explorer.ts`, `findings.ts`, `forks.ts`, `governance.ts`,
  `govdetail.ts`, `markets.ts`, `history.ts` (the population, portfolio
  value and decision-mix series), `dists.ts` (the families' densities, CDFs and means, the KS distance, histogram binning and the samples' deterministic jitter).
- Help text: `help.ts`, `advhelp.ts`, `govhelp.ts` (field help and glossaries).
- Utilities: `format.ts`, `colors.ts`, `layout.ts`, `clipboard.ts`, `utils.ts`
  (`cn`, which shadcn/ui components import from `@/lib/utils`).

Unit tests are in [`../../test/`](../../test/README.md).
