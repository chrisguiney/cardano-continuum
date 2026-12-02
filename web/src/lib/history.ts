import type { Series } from "./markets";
import type { CensusView, MarketPoint, MixView } from "./types";

/** STATE_ORDER is the lifecycle from birth to the states an actor does not leave; other states follow by name. */
const STATE_ORDER = ["born", "registered", "deployed", "active", "voting", "used", "dormant", "retiring", "abandoned", "retired", "expired"];

/** stepLabel names a step width: "5m", "2h", "1h30m". */
export function stepLabel(ms: number): string {
  const m = Math.round(ms / 60_000);
  if (m < 60) return `${m}m`;
  return m % 60 ? `${Math.floor(m / 60)}h${m % 60}m` : `${m / 60}h`;
}

/** censusSeries is one line per lifecycle state over time, zero where a step has none in it. */
export function censusSeries(v: CensusView): Series[] {
  const seen = new Set(v.points.flatMap((p) => Object.keys(p.states ?? {})));
  const rank = (s: string) => (STATE_ORDER.includes(s) ? STATE_ORDER.indexOf(s) : STATE_ORDER.length);
  const names = [...seen].sort((a, b) => rank(a) - rank(b) || a.localeCompare(b));
  return names.map((n) => ({ label: n, points: v.points.map((p): [number, number] => [p.at, p.states?.[n] ?? 0]) }));
}

/** vitalSeries is the births and deaths in each step. */
export function vitalSeries(v: CensusView): Series[] {
  const per = stepLabel(v.step_ms);
  return [
    { label: `births per ${per}`, points: v.points.map((p): [number, number] => [p.at, p.births]) },
    { label: `deaths per ${per}`, points: v.points.map((p): [number, number] => [p.at, p.deaths]) },
  ];
}

/** levelAt is a step series' value at t: its last point at or before t, zero before the first. */
export function levelAt(pts: [number, number][], t: number): number {
  let lo = 0;
  let hi = pts.length;
  while (lo < hi) {
    const mid = (lo + hi) >> 1;
    if (pts[mid]![0] <= t) lo = mid + 1;
    else hi = mid;
  }
  return lo === 0 ? 0 : pts[lo - 1]![1];
}

/**
 * valueSeries prices net lovelace at the market: at each change of the net
 * and each quote from the first change on, the net in ADA times rate of the
 * latest quote then. A time with no quote yet, or whose quote rate does not
 * price, has no point.
 */
export function valueSeries(net: [number, number][], quotes: MarketPoint[], rate: (q: MarketPoint) => number | undefined): [number, number][] {
  if (net.length === 0 || quotes.length === 0) return [];
  const from = net[0]![0];
  const times = [...new Set([...net.map((p) => p[0]), ...quotes.map((q) => q.at).filter((t) => t >= from)])].sort((a, b) => a - b);
  const out: [number, number][] = [];
  let qi = -1;
  for (const t of times) {
    while (qi + 1 < quotes.length && quotes[qi + 1]!.at <= t) qi++;
    const r = qi >= 0 ? rate(quotes[qi]!) : undefined;
    if (r === undefined || !Number.isFinite(r)) continue;
    out.push([t, (levelAt(net, t) / 1_000_000) * r]);
  }
  return out;
}

/** Slice is one wedge of a decision-mix donut. */
export interface Slice {
  name: string;
  count: number;
  share: number;
}

/**
 * mixSlices totals the decision counts of one profile, or of every profile
 * when profile is null, largest first. Past top slices the rest fold into
 * one "other" slice, so the colours never run out.
 */
export function mixSlices(m: MixView, profile: string | null, field: "kinds" | "intents", top: number): Slice[] {
  const by = new Map<string, number>();
  for (const p of m.profiles) {
    if (profile !== null && p.profile !== profile) continue;
    for (const [k, n] of Object.entries(p[field] ?? {})) by.set(k, (by.get(k) ?? 0) + n);
  }
  const all = [...by.entries()].filter(([, n]) => n > 0).sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]));
  const total = all.reduce((t, [, n]) => t + n, 0);
  const keep = all.length > top ? all.slice(0, top - 1) : all;
  const rest = all.slice(keep.length);
  const out = keep.map(([name, count]) => ({ name, count, share: count / total }));
  if (rest.length > 0) {
    const count = rest.reduce((t, [, n]) => t + n, 0);
    out.push({ name: `other (${rest.length} more)`, count, share: count / total });
  }
  return out;
}

/** mixProfiles lists the profiles by decisions made, most first. */
export function mixProfiles(m: MixView): { profile: string; total: number }[] {
  return m.profiles
    .map((p) => ({ profile: p.profile, total: Object.values(p.kinds ?? {}).reduce((t, n) => t + n, 0) }))
    .sort((a, b) => b.total - a.total || a.profile.localeCompare(b.profile));
}
