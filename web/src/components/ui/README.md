# web/src/components/ui

shadcn/ui components, copied in as source so they can be read and changed
here: `alert`, `alert-dialog`, `badge` (with `ok`, `warn` and `bad` variants),
`button`, `chart` (Recharts wrapped to read colours from the tokens; series colours come from `ChartConfig`), `input`, `native-select`, `sidebar` (a small version: fixed column,
collapsible to icons, and a sheet below `md`), `table` and `tooltip`. Each element
carries a `data-slot` attribute naming its part. To add one, see
[`web/README.md`](../../../README.md#adding-a-shadcnui-component).
