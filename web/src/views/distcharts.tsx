import { useMemo, useRef, useState, type RefObject } from "react";
import { Area, CartesianGrid, ComposedChart, Line, ReferenceLine, Scatter, XAxis, YAxis, useXAxisInverseScale } from "recharts";
import { ChartContainer, type ChartConfig } from "@/components/ui/chart";
import { bins, chartDomain, curve, density, formatModel, heavyTailed, histogram, ks, mean, num, sampleMean, scatter, type Bin } from "../lib/dists";
import { FIELD_HELP } from "../lib/help";
import type { Distribution } from "../lib/types";
import { SWATCH } from "./charts";
import { Muted } from "./common";
import { HelpTip } from "./fields";

const CONFIG: ChartConfig = {
  model: { label: "Model density", color: SWATCH[0] },
  hist: { label: "Sample histogram", color: SWATCH[1] },
  samples: { label: "Samples", color: SWATCH[2] },
};

/** tick writes an axis position: the value itself, or 10^u on a log axis. */
function tick(u: number, log: boolean): string {
  return num(log ? 10 ** u : u);
}

/** decades are a log axis's ticks at whole powers of ten, when the range spans at least two; otherwise Recharts picks. */
function decades(lo: number, hi: number, log: boolean): number[] | undefined {
  if (!log) return undefined;
  const out: number[] = [];
  for (let u = Math.ceil(lo); u <= Math.floor(hi); u++) out.push(u);
  return out.length >= 2 ? out : undefined;
}

type InverseX = ((px: number) => unknown) | undefined;

/** XProbe hands the chart's pixel-to-value x mapping out of Recharts' context. */
function XProbe({ out }: { out: RefObject<InverseX> }) {
  out.current = useXAxisInverseScale();
  return null;
}

/** steps are the histogram's bars as a step line: each bin's left edge, then the last bin's right edge. */
function steps(h: Bin[]): { u: number; h: number }[] {
  if (h.length === 0) return [];
  const last = h[h.length - 1]!;
  return [...h.map((b) => ({ u: b.x0, h: b.density })), { u: last.x1, h: last.density }];
}

/** yTop is the y axis's top: the histogram's tallest bar or the curve's 95th percentile, so a density that runs to infinity at an edge does not flatten the rest. */
function yTop(c: { y: number }[], h: Bin[]): number {
  const ys = c.map((p) => p.y).sort((a, b) => a - b);
  const top = Math.max(ys[Math.floor(0.95 * (ys.length - 1))] ?? 0, ...h.map((b) => b.density));
  return top > 0 ? top * 1.1 : 1;
}

/** Fit is the panel's numbers: the model in maths notation, n, the means and the KS distance. */
function Fit({ d }: { d: Distribution }) {
  const m = d.model;
  const s = d.samples;
  const sm = sampleMean(s);
  const unit = d.unit ? ` ${d.unit}` : "";
  const shown = s.length < d.n ? ` (${s.length} shown)` : "";
  const hid = `dist-${d.id.replace(/[^A-Za-z0-9_-]/g, "-")}`;
  return (
    <dl className="grid grid-cols-[auto_1fr] gap-x-3 gap-y-0.5 text-xs">
      <dt className="text-muted-foreground">Model</dt>
      <dd className="font-mono">{m ? formatModel(m) : "unknown: the run's profile set is not one this server ships"}</dd>
      <dt className="text-muted-foreground">Samples</dt>
      <dd className="tabular-nums">n = {d.n}{shown}</dd>
      {s.length > 0 && (
        <>
          <dt className="text-muted-foreground">Mean <HelpTip id={`${hid}-mean`} label="mean" text={FIELD_HELP.dist_mean!.help} /></dt>
          <dd className="tabular-nums">
            {num(sm)}{unit} sampled{m ? ` vs ${num(mean(m))}${unit} model` : ""}
          </dd>
        </>
      )}
      {s.length > 0 && m && (
        <>
          <dt className="text-muted-foreground">KS <HelpTip id={`${hid}-ks`} label="KS distance" text={FIELD_HELP.dist_ks!.help} /></dt>
          <dd className="tabular-nums">
            D = {num(ks(s, m))} <Muted>(5% critical value ≈ {num(1.36 / Math.sqrt(s.length))})</Muted>
          </dd>
        </>
      )}
    </dl>
  );
}

/** Readout is what the hovered x holds: the value, the model's density and the histogram's. */
function Readout({ d, u, log, hist }: { d: Distribution; u: number | null; log: boolean; hist: Bin[] }) {
  if (u === null) return <Muted className="block h-4 text-xs">Hover the chart to read the density at a value.</Muted>;
  const x = log ? 10 ** u : u;
  const b = hist.find((h) => u >= h.x0 && u < h.x1);
  const per = log ? " per decade" : "";
  return (
    <span className="block h-4 text-xs tabular-nums">
      x = {num(x)}{d.unit ? ` ${d.unit}` : ""}
      {d.model && ` · model density ${num(density(d.model, x, log))}${per}`}
      {b && ` · histogram ${num(b.density)}${per}`}
    </span>
  );
}

/**
 * DistPanel draws one distribution: the model's density curve, a
 * density-normalised histogram of the samples, and each sample on the
 * curve (a band along the bottom without a model). A heavy-tailed family
 * is drawn over log10 x, its densities per decade so areas still read as
 * probability.
 */
export function DistPanel({ d }: { d: Distribution }) {
  const m = d.model;
  const log = heavyTailed(m);
  const [lo, hi] = useMemo(() => chartDomain(m, d.samples, log), [m, d.samples, log]);
  const hist = useMemo(() => histogram(d.samples, { bins: bins(d.samples.length), lo, hi, log }), [d.samples, lo, hi, log]);
  const line = useMemo(() => (m ? curve(m, lo, hi, log) : []), [m, lo, hi, log]);
  const top = yTop(line, hist);
  const pts = useMemo(() => scatter(d.samples, m, log, top * 0.08), [d.samples, m, log, top]);
  const point = m?.family === "spike" ? m.params.point : undefined;
  const inverse = useRef<InverseX>(undefined);
  const fig = useRef<HTMLElement>(null);
  const [hot, setHot] = useState<number | null>(null);
  const onMove = (_: unknown, e: { clientX: number }) => {
    const surface = fig.current?.querySelector("svg.recharts-surface");
    const u = surface ? Number(inverse.current?.(e.clientX - surface.getBoundingClientRect().left)) : NaN;
    setHot(Number.isFinite(u) && u >= lo && u <= hi ? u : null);
  };
  const name = `${d.profile} ${d.label}`;
  return (
    <figure ref={fig} aria-label={name} className="grid gap-2 rounded-md border bg-card p-3">
      <figcaption className="grid gap-0.5">
        <span className="font-medium">
          {d.label} <Muted className="text-xs">{d.profile} · {d.group}{d.unit ? ` · ${d.unit}` : ""}{log ? " · log scale" : ""}</Muted>
        </span>
        {d.note && <Muted className="text-xs">{d.note}</Muted>}
      </figcaption>
      <ChartContainer config={CONFIG} initialDimension={{ width: 480, height: 200 }} className="aspect-auto h-[200px] w-full">
        <ComposedChart margin={{ top: 8, right: 12, bottom: 0, left: 0 }} onMouseMove={onMove} onMouseLeave={() => setHot(null)}>
          <XProbe out={inverse} />
          <CartesianGrid vertical={false} />
          <XAxis dataKey="u" type="number" domain={[lo, hi]} allowDataOverflow ticks={decades(lo, hi, log)} tickFormatter={(u: number) => tick(u, log)} tickLine={false} axisLine={false} minTickGap={24} />
          <YAxis type="number" domain={[0, top]} allowDataOverflow tickFormatter={(v: number) => num(v)} tickLine={false} axisLine={false} width={52} />
          {hist.length > 0 && (
            <Area data={steps(hist)} dataKey="h" type="stepAfter" stroke="var(--color-hist)" fill="var(--color-hist)" fillOpacity={0.25} isAnimationActive={false} />
          )}
          {line.length > 0 && <Line data={line} dataKey="y" type="monotone" stroke="var(--color-model)" strokeWidth={2} dot={false} isAnimationActive={false} />}
          {pts.length > 0 && <Scatter data={pts} dataKey="y" fill="var(--color-samples)" fillOpacity={0.7} shape="circle" isAnimationActive={false} />}
          {point !== undefined && (!log || point > 0) && <ReferenceLine x={log ? Math.log10(point) : point} stroke="var(--color-model)" strokeDasharray="4 3" />}
          {hot !== null && <ReferenceLine x={hot} stroke="var(--border)" />}
        </ComposedChart>
      </ChartContainer>
      <Readout d={d} u={hot} log={log} hist={hist} />
      {d.samples.length === 0 && <Muted className="text-xs">No samples: the run has drawn none that the log or the store records.</Muted>}
      <Fit d={d} />
    </figure>
  );
}
