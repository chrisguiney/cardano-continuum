import { Bar, BarChart, CartesianGrid, Cell, LabelList, Line, LineChart, ReferenceArea, XAxis, YAxis } from "recharts";
import { ChartContainer, ChartTooltip, ChartTooltipContent, type ChartConfig } from "@/components/ui/chart";
import { chartRows, dashFor, type Series } from "../lib/markets";
import { ada, simTime } from "../lib/format";
import type { Snapshot } from "../lib/types";
import { Note } from "./common";

/** SWATCH are the chart tokens, cycled when there are more lines than tokens. */
export const SWATCH = ["var(--chart-a)", "var(--chart-b)", "var(--chart-c)"];

/** compact shows an axis or tooltip number in at most four significant digits. */
function compact(v: number): string {
  return Math.abs(v) >= 10_000 ? v.toLocaleString("en-US", { notation: "compact", maximumSignificantDigits: 3 }) : String(Number(v.toPrecision(4)));
}

/**
 * SeriesChart draws lines over simulated time in one box, with a window shaded
 * when shade is given. Colours repeat every three lines, so each lap of them
 * gets its own dashes and a line never depends on colour alone.
 */
export function SeriesChart({ series, label, shade, empty = "Nothing to draw yet." }: { series: Series[]; label: string; shade?: [number, number]; empty?: string }) {
  if (series.every((s) => s.points.length === 0)) return <Note>{empty}</Note>;
  const config: ChartConfig = Object.fromEntries(series.map((s, i) => [`s${i}`, { label: s.label, color: SWATCH[i % SWATCH.length] }]));
  return (
    <figure className="my-2" aria-label={label}>
      <ChartContainer config={config} initialDimension={{ width: 720, height: 220 }} className="aspect-auto h-[220px] w-full rounded-md border bg-card p-2">
        <LineChart data={chartRows(series)} margin={{ top: 8, right: 12, bottom: 0, left: 0 }}>
          <CartesianGrid vertical={false} />
          <XAxis dataKey="at" type="number" domain={["dataMin", "dataMax"]} tickFormatter={simTime} tickLine={false} axisLine={false} minTickGap={32} />
          <YAxis domain={["auto", "auto"]} tickFormatter={compact} tickLine={false} axisLine={false} width={48} />
          {shade && shade[1] > shade[0] && <ReferenceArea x1={shade[0]} x2={shade[1]} fill="var(--muted)" fillOpacity={0.6} ifOverflow="hidden" />}
          <ChartTooltip content={<ChartTooltipContent labelFormatter={(_, p) => simTime(Number(p[0]?.payload?.at ?? 0))} />} />
          {series.map((s, i) => (
            <Line key={s.label} dataKey={`s${i}`} name={s.label} type="linear" stroke={`var(--color-s${i})`} strokeWidth={1.5}
              strokeDasharray={dashFor(i, SWATCH.length)} dot={false} connectNulls isAnimationActive={false} />
          ))}
        </LineChart>
      </ChartContainer>
      {/* Drawn here rather than by Recharts so each key shows its line's dashes, not just its colour. */}
      <figcaption className="mt-1 flex flex-wrap gap-3 text-xs text-muted-foreground">
        {series.map((s, i) => (
          <span key={s.label} className="inline-flex items-center gap-1">
            <svg width="16" height="4" aria-hidden="true">
              <line x1="0" y1="2" x2="16" y2="2" stroke={SWATCH[i % SWATCH.length]} strokeWidth={2} strokeDasharray={dashFor(i, SWATCH.length)} />
            </svg>
            {s.label}
          </span>
        ))}
      </figcaption>
    </figure>
  );
}

/** AdaChart compares the lovelace submitted, confirmed and paid in fees, one bar each, labelled in ADA. */
export function AdaChart({ a }: { a: Snapshot["ada"] }) {
  const rows = [
    { key: "submitted", v: a.submitted_lovelace },
    { key: "confirmed", v: a.confirmed_lovelace },
    { key: "fees", v: a.fees_lovelace },
  ];
  return (
    <figure aria-label="ADA accounting: submitted, confirmed and fees" className="max-w-[640px]">
      <ChartContainer config={ADA_CONFIG} initialDimension={{ width: 640, height: 140 }} className="aspect-auto h-[140px] w-full">
        <BarChart data={rows} layout="vertical" margin={{ top: 0, right: 96, bottom: 0, left: 0 }}>
          <XAxis type="number" hide />
          <YAxis type="category" dataKey="key" tickFormatter={(k: string) => String(ADA_CONFIG[k]?.label ?? k)} tickLine={false} axisLine={false} width={84} />
          <ChartTooltip cursor={false} content={<ChartTooltipContent hideIndicator formatter={(v) => ada(Number(v))} />} />
          <Bar dataKey="v" radius={3} minPointSize={2} isAnimationActive={false}>
            {rows.map((r) => <Cell key={r.key} fill={`var(--color-${r.key})`} />)}
            <LabelList dataKey="v" position="right" formatter={(v: unknown) => ada(Number(v))} className="fill-foreground" />
          </Bar>
        </BarChart>
      </ChartContainer>
    </figure>
  );
}

const ADA_CONFIG: ChartConfig = {
  submitted: { label: "Submitted", color: "var(--chart-a)" },
  confirmed: { label: "Confirmed", color: "var(--chart-b)" },
  fees: { label: "Fees", color: "var(--chart-c)" },
};
