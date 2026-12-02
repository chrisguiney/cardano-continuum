# web/src/views

React components. One file per route: `Overview`, `Actors`, `Actor`, `Nodes`
(node processes), `StakePools` (on-chain pools),
`Explorer` (with `ExBlock`, `ExTx`, `ExAddress`, `ExEpoch`), `Governance`,
`GovAction`, `Markets`, `Contracts` and `ContractDetail` (a validator's compilation phases), `Decisions`, `Findings`, `Adversaries`, `Distributions`, `Controls`, `Help`.
Shared pieces: `common.tsx` (headings, panels, table frames, facts lists,
banners, links), `startup.tsx` (the engine status provider and the startup banner), `fields.tsx` (inputs and the `HelpTip` tooltip),
`CodeBlock.tsx` (monospace text with a line-number gutter), `charts.tsx` (Recharts line, bar and donut charts; loaded lazily, since Recharts is about half the bundle), `historycharts.tsx` (the population, portfolio and decision-mix panels over `/api/population`, `/api/markets` and `/api/decisions/mix`; loaded lazily too), `distcharts.tsx` (a distribution's density, histogram and samples, for `Distributions`), `filterbars.tsx`, `exparts.tsx`, `govparts.tsx`, `SearchBox.tsx`, `AppSidebar.tsx` (the grouped left menu; Findings carries the count of new findings).
