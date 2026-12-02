import { useMemo, useRef, useState, type RefObject } from "react";
import { Bar, BarChart, CartesianGrid, Cell, LabelList, Line, LineChart, Pie, PieChart, ReferenceArea, XAxis, YAxis, useYAxisInverseScale, type PieLabelRenderProps } from "recharts";
import { ChartContainer, ChartTooltip, ChartTooltipContent, type ChartConfig } from "@/components/ui/chart";
import { chartRows, dashFor, nearestSeries, type ChartRow, type Series } from "../lib/markets";
import { ada, simTime } from "../lib/format";
import type { Snapshot } from "../lib/types";
import { Note } from "./common";

/** SWATCH are the chart tokens, cycled when there are more lines than tokens. */
export const SWATCH = ["var(--chart-a)", "var(--chart-b)", "var(--chart-c)"];

/** compact shows an axis or tooltip number in at most four significant digits. */
function compact(v: number): string {
  return Math.abs(v) >= 10_000 ? v.toLocaleString("en-US", { notation: "compact", maximumSignificantDigits: 3 }) : String(Number(v.toPrecision(4)));
}

/** precise shows a hovered value with up to six significant digits. */
function precise(v: number): string {
  return Number(v.toPrecision(6)).toLocaleString("en-US", { maximumFractionDigits: 6 });
}

/** Swatch is line i's colour and dash pattern, as a legend or tooltip key. */
function Swatch({ i }: { i: number }) {
  return (
    <svg width="16" height="4" aria-hidden="true">
      <line x1="0" y1="2" x2="16" y2="2" stroke={SWATCH[i % SWATCH.length]} strokeWidth={2} strokeDasharray={dashFor(i, SWATCH.length)} />
    </svg>
  );
}

type InverseY = ((px: number) => unknown) | undefined;

/** YProbe hands the chart's pixel-to-value y mapping out of Recharts' context, which only a child of the chart can read. */
function YProbe({ out }: { out: RefObject<InverseY> }) {
  out.current = useYAxisInverseScale();
  return null;
}

/** HotTip is the tooltip of the hovered line alone: the time, the line's key and its value there. */
function HotTip({ active, payload, hot, series }: { active?: boolean; payload?: readonly { dataKey?: unknown; value?: unknown; payload?: ChartRow }[]; hot: number | null; series: Series[] }) {
  const p = active && hot !== null ? payload?.find((x) => x.dataKey === `s${hot}`) : undefined;
  if (!p || hot === null) return null;
  return (
    <div className="grid gap-1 rounded-lg border bg-background px-2.5 py-1.5 text-xs shadow-xl">
      <div className="font-medium">{simTime(Number(p.payload?.at ?? 0))}</div>
      <div className="flex items-center gap-2">
        <Swatch i={hot} />
        <span className="text-muted-foreground">{series[hot]?.label}</span>
        <span className="ml-auto font-mono font-medium tabular-nums">{precise(Number(p.value))}</span>
      </div>
    </div>
  );
}

/**
 * SeriesChart draws lines over simulated time in one box, with a window shaded
 * when shade is given. Colours repeat every three lines, so each lap of them
 * gets its own dashes and a line never depends on colour alone. Hovering
 * picks the line nearest the cursor, brings it forward and shows its value.
 */
export function SeriesChart({ series, label, shade, empty = "Nothing to draw yet." }: { series: Series[]; label: string; shade?: [number, number]; empty?: string }) {
  const rows = useMemo(() => chartRows(series), [series]);
  const fig = useRef<HTMLElement>(null);
  const inverse = useRef<InverseY>(undefined);
  const [hot, setHot] = useState<number | null>(null);
  if (series.every((s) => s.points.length === 0)) return <Note>{empty}</Note>;
  const config: ChartConfig = Object.fromEntries(series.map((s, i) => [`s${i}`, { label: s.label, color: SWATCH[i % SWATCH.length] }]));
  const onMove = (st: { activeTooltipIndex?: unknown }, e: { clientY: number }) => {
    const surface = fig.current?.querySelector("svg.recharts-surface");
    const v = surface ? Number(inverse.current?.(e.clientY - surface.getBoundingClientRect().top)) : NaN;
    const idx = Number(st.activeTooltipIndex);
    setHot(Number.isFinite(v) && Number.isInteger(idx) ? nearestSeries(rows[idx], series.length, v) : null);
  };
  return (
    <figure ref={fig} className="my-2" aria-label={label}>
      <ChartContainer config={config} initialDimension={{ width: 720, height: 220 }} className="aspect-auto h-[220px] w-full rounded-md border bg-card p-2">
        <LineChart data={rows} margin={{ top: 8, right: 12, bottom: 0, left: 0 }} onMouseMove={onMove} onMouseLeave={() => setHot(null)}>
          <YProbe out={inverse} />
          <CartesianGrid vertical={false} />
          <XAxis dataKey="at" type="number" domain={["dataMin", "dataMax"]} tickFormatter={simTime} tickLine={false} axisLine={false} minTickGap={32} />
          <YAxis domain={["auto", "auto"]} tickFormatter={compact} tickLine={false} axisLine={false} width={48} />
          {shade && shade[1] > shade[0] && <ReferenceArea x1={shade[0]} x2={shade[1]} fill="var(--muted)" fillOpacity={0.6} ifOverflow="hidden" />}
          <ChartTooltip cursor={{ stroke: "var(--border)" }} content={(p) => <HotTip active={p.active} payload={p.payload as never} hot={hot} series={series} />} />
          {series.map((s, i) => (
            <Line key={s.label} dataKey={`s${i}`} name={s.label} type="linear" stroke={`var(--color-s${i})`}
              strokeWidth={hot === i ? 2.5 : 1.5} strokeOpacity={hot === null || hot === i ? 1 : 0.3}
              strokeDasharray={dashFor(i, SWATCH.length)} dot={false} activeDot={hot === i ? { r: 4 } : false} connectNulls isAnimationActive={false} />
          ))}
        </LineChart>
      </ChartContainer>
      {/* Drawn here rather than by Recharts so each key shows its line's dashes, not just its colour. */}
      <figcaption className="mt-1 flex flex-wrap gap-3 text-xs text-muted-foreground">
        {series.map((s, i) => (
          <span key={s.label} className={hot === i ? "inline-flex items-center gap-1 font-medium text-foreground" : "inline-flex items-center gap-1"}>
            <Swatch i={i} />
            {s.label}
          </span>
        ))}
      </figcaption>
    </figure>
  );
}

/**
 * StepBars draws counts per time step as grouped bars, one bar per series in
 * each step: a count is a total over its step, so a line between steps would
 * draw values that were never counted.
 */
export function StepBars({ series, label, empty = "Nothing to draw yet." }: { series: Series[]; label: string; empty?: string }) {
  const rows = useMemo(() => chartRows(series), [series]);
  if (series.every((s) => s.points.every(([, v]) => v === 0))) return <Note>{empty}</Note>;
  const config: ChartConfig = Object.fromEntries(series.map((s, i) => [`s${i}`, { label: s.label, color: SWATCH[i % SWATCH.length] }]));
  return (
    <figure className="my-2" aria-label={label}>
      <ChartContainer config={config} initialDimension={{ width: 720, height: 180 }} className="aspect-auto h-[180px] w-full rounded-md border bg-card p-2">
        <BarChart data={rows} margin={{ top: 8, right: 12, bottom: 0, left: 0 }} barGap={0} barCategoryGap="15%">
          <CartesianGrid vertical={false} />
          <XAxis dataKey="at" tickFormatter={simTime} tickLine={false} axisLine={false} minTickGap={32} />
          <YAxis allowDecimals={false} tickFormatter={compact} tickLine={false} axisLine={false} width={48} />
          <ChartTooltip cursor={{ fill: "var(--muted)" }} content={<ChartTooltipContent labelFormatter={(_, p) => simTime(Number(p[0]?.payload?.at ?? 0))} />} />
          {series.map((s, i) => <Bar key={s.label} dataKey={`s${i}`} name={s.label} fill={`var(--color-s${i})`} isAnimationActive={false} />)}
        </BarChart>
      </ChartContainer>
      <figcaption className="mt-1 flex flex-wrap gap-3 text-xs text-muted-foreground">
        {series.map((s, i) => (
          <span key={s.label} className="inline-flex items-center gap-1">
            <span className="inline-block size-2.5 rounded-sm" style={{ background: SWATCH[i % SWATCH.length] }} aria-hidden="true" />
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

/** PIE_SWATCH are the donut colours: the three line tokens and three more Okabe-Ito hues. */
export const PIE_SWATCH = ["var(--chart-a)", "var(--chart-b)", "var(--chart-c)", "var(--chart-d)", "var(--chart-e)", "var(--chart-f)"];

/** OTHER is the colour of the slice that folds the smallest ones together. */
const OTHER = "var(--muted-foreground)";

function percent(share: number): string {
  return share >= 0.01 ? `${Math.round(share * 100)}%` : "<1%";
}

/** DonutSlice is one wedge: its name, count and share of the whole. */
export interface DonutSlice {
  name: string;
  count: number;
  share: number;
}

/**
 * DonutChart draws counts as a ring of wedges. Wedges of at least a
 * twentieth carry their name, and the caption lists every wedge with its
 * colour, count and share, so colour is never the only cue. Hovering a
 * wedge shows the same.
 */
export function DonutChart({ slices, label, empty = "No decisions yet." }: { slices: DonutSlice[]; label: string; empty?: string }) {
  if (slices.length === 0) return <Note>{empty}</Note>;
  const fill = (s: DonutSlice, i: number) => (s.name.startsWith("other (") ? OTHER : PIE_SWATCH[i % PIE_SWATCH.length]!);
  return (
    <figure className="my-2" aria-label={label}>
      <ChartContainer config={{}} initialDimension={{ width: 360, height: 220 }} className="aspect-auto h-[220px] w-full">
        <PieChart margin={{ top: 12, right: 12, bottom: 12, left: 12 }}>
          <ChartTooltip content={(p) => <SliceTip active={p.active} payload={p.payload as never} />} />
          <Pie data={slices} dataKey="count" nameKey="name" innerRadius="50%" outerRadius="75%" isAnimationActive={false} labelLine={false}
            label={(p: PieLabelRenderProps) => (Number(p.percent) >= 0.05 ? <text x={p.x} y={p.y} textAnchor={p.textAnchor} dominantBaseline="central" className="fill-foreground text-xs">{String(p.name)}</text> : null)}>
            {slices.map((s, i) => <Cell key={s.name} fill={fill(s, i)} stroke="var(--card)" />)}
          </Pie>
        </PieChart>
      </ChartContainer>
      <figcaption>
        <ul className="grid gap-x-4 gap-y-0.5 text-xs sm:grid-cols-2">
          {slices.map((s, i) => (
            <li key={s.name} className="flex items-center gap-1.5">
              <svg width="10" height="10" aria-hidden="true"><rect width="10" height="10" rx="2" fill={fill(s, i)} /></svg>
              <span className="truncate" title={s.name}>{s.name}</span>
              <span className="ml-auto font-mono tabular-nums">{s.count.toLocaleString("en-US")}</span>
              <span className="w-10 text-right font-mono tabular-nums text-muted-foreground">{percent(s.share)}</span>
            </li>
          ))}
        </ul>
      </figcaption>
    </figure>
  );
}

/** SliceTip is the hovered wedge's name, count and share. */
function SliceTip({ active, payload }: { active?: boolean; payload?: readonly { payload?: DonutSlice }[] }) {
  const s = active ? payload?.[0]?.payload : undefined;
  if (!s) return null;
  return (
    <div className="grid gap-1 rounded-lg border bg-background px-2.5 py-1.5 text-xs shadow-xl">
      <div className="font-medium">{s.name}</div>
      <div className="font-mono tabular-nums">{s.count.toLocaleString("en-US")} · {percent(s.share)}</div>
    </div>
  );
}
