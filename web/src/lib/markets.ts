import type { DexPool } from "./extypes";
import type { MarketFlow, MarketPoint, MarketsView, Position } from "./types";

/** currencies lists the currencies the quotes carry, in code order. */
export function currencies(qs: MarketPoint[]): string[] {
  const out = new Set<string>();
  for (const q of qs) for (const c of Object.keys(q.mids)) out.add(c);
  return [...out].sort();
}

/** exchanges lists the exchanges quoting a currency, in name order. */
export function exchanges(qs: MarketPoint[], currency: string): string[] {
  const out = new Set<string>();
  for (const q of qs) {
    for (const k of Object.keys(q.venues)) {
      const [x, c] = k.split("/");
      if (c === currency && x) out.add(x);
    }
  }
  return [...out].sort();
}

/** Series is one line of a chart: its label and its (time, value) points. */
export interface Series {
  label: string;
  points: [number, number][];
}

/** indexed is each currency's mid rebased to 100 at its first quote, so currencies of any size share one axis. */
export function indexed(qs: MarketPoint[], codes: string[]): Series[] {
  return codes.map((c) => {
    const first = qs.find((q) => q.mids[c] !== undefined)?.mids[c];
    const points: [number, number][] = [];
    for (const q of qs) {
      const m = q.mids[c];
      if (m !== undefined && first) points.push([q.at, (100 * m) / first]);
    }
    return { label: c, points };
  });
}

/** bids is each exchange's bid for ADA in a currency over time. */
export function bids(qs: MarketPoint[], currency: string): Series[] {
  return exchanges(qs, currency).map((x) => ({
    label: x,
    points: qs.flatMap((q): [number, number][] => {
      const v = q.venues[`${x}/${currency}`];
      return v ? [[q.at, v[0]]] : [];
    }),
  }));
}

/** FlowRow is one exchange's settled buys and sells. */
export interface FlowRow {
  exchange: string;
  buys: number;
  sells: number;
  bought: number;
  sold: number;
}

/** flowRows totals the flows by exchange, in name order. */
export function flowRows(fs: MarketFlow[]): FlowRow[] {
  const by = new Map<string, FlowRow>();
  for (const f of fs) {
    const r = by.get(f.exchange) ?? { exchange: f.exchange, buys: 0, sells: 0, bought: 0, sold: 0 };
    if (f.side === "buy") {
      r.buys += f.trades;
      r.bought += f.lovelace;
    } else {
      r.sells += f.trades;
      r.sold += f.lovelace;
    }
    by.set(f.exchange, r);
  }
  return [...by.values()].sort((a, b) => a.exchange.localeCompare(b.exchange));
}

/** ChartRow is one instant of a chart: its time, and each series' value there under the key `s<index>`. */
export type ChartRow = { at: number } & Record<`s${number}`, number>;

/**
 * chartRows merges series into one row per time, in time order. Keys are the
 * series' positions, not their labels: Recharts reads a dotted dataKey as a
 * path, so a label such as "a.b" would read nothing.
 */
export function chartRows(ss: Series[]): ChartRow[] {
  const by = new Map<number, ChartRow>();
  ss.forEach((s, i) => {
    for (const [at, v] of s.points) {
      const r = by.get(at) ?? ({ at } as ChartRow);
      r[`s${i}`] = v;
      by.set(at, r);
    }
  });
  return [...by.values()].sort((x, y) => x.at - y.at);
}

/**
 * nearestSeries is the index of the series whose value in row is closest to
 * y, the data value under the cursor, or null when none has a value there.
 * It names the one line a hover is pointing at among many.
 */
export function nearestSeries(row: Partial<ChartRow> | undefined, n: number, y: number): number | null {
  let best: number | null = null;
  let gap = Infinity;
  for (let i = 0; i < n; i++) {
    const v = row?.[`s${i}`];
    if (v === undefined) continue;
    const d = Math.abs(v - y);
    if (d < gap) [best, gap] = [i, d];
  }
  return best;
}

/** latestMid is the newest mid of a currency, or null. */
export function latestMid(v: MarketsView | null, currency: string): number | null {
  const qs = v?.quotes ?? [];
  for (let i = qs.length - 1; i >= 0; i--) {
    const m = qs[i]!.mids[currency];
    if (m !== undefined) return m;
  }
  return null;
}

/** positionLine says where a decision's market position stood. */
export function positionLine(p: Position): string {
  const sign = (x: number) => `${x >= 0 ? "+" : ""}${(100 * x).toFixed(1)}%`;
  return `In ${p.currency}: ${sign(p.gain)} on cost, ADA ${sign(p.trend)} over the window.`;
}

/** splitShare is the share of the wallets under water in the drawdown that sold, or null when none decided there. */
export function splitShare(hodlers: number, sellers: number): number | null {
  const n = hodlers + sellers;
  return n > 0 ? sellers / n : null;
}

const DASHES = [undefined, "6 3", "2 3", "8 3 2 3", "1 2"];

/** dashFor is the dash pattern of line i: the colours repeat every three lines, so each lap of them gets its own dashes. */
export function dashFor(i: number, colours: number): string | undefined {
  return DASHES[Math.floor(i / colours) % DASHES.length];
}

/** ShareRow is one holder of a pool's shares, or the locked minimum, and what its shares redeem for. */
export interface ShareRow {
  label: string;
  address?: string;
  actor?: number;
  shares: number;
  part: number;
  lovelace: number;
  tokens: number;
}

/** shareRows lists a pool's holders, then the minimum its opening locked, each with its part of both reserves rounded down as a redemption pays it. */
export function shareRows(p: DexPool): ShareRow[] {
  const row = (label: string, shares: number, extra: Partial<ShareRow>): ShareRow => ({
    label, shares, part: shares / p.shares,
    lovelace: Math.floor((shares * p.ada) / p.shares), tokens: Math.floor((shares * p.tokens) / p.shares), ...extra,
  });
  return [
    ...p.holders.map((h) => row(h.actor?.name || h.address, h.shares, { address: h.address, actor: h.actor?.id })),
    row("locked at opening", p.locked, {}),
  ];
}
