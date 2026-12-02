import { describe, expect, it } from "vitest";
import { bids, chartRows, nearestSeries, dashFor, currencies, flowRows, indexed, latestMid, positionLine, shareRows, splitShare } from "../src/lib/markets";
import type { DexPool } from "../src/lib/extypes";
import { navGroups } from "../src/lib/nav";
import { parseRoute } from "../src/lib/router";
import type { MarketPoint, MarketsView } from "../src/lib/types";

const q = (at: number, usd: number, eur: number): MarketPoint => ({
  at, ada: usd, mids: { USD: usd, EUR: eur }, venues: { "north/USD": [usd * 0.99, usd * 1.01], "summit/EUR": [eur * 0.98, eur * 1.02] },
});

describe("markets view", () => {
  it("routes /markets and lists it in the menu", () => {
    expect(parseRoute("/markets")).toEqual({ name: "markets" });
    expect(navGroups({ controls: false, explorer: false }).flatMap((g) => g.items.map((n) => n.path))).toContain("/markets");
  });

  it("rebases each currency to 100 at its first quote", () => {
    const qs = [q(1, 0.5, 0.45), q(2, 1, 0.9)];
    expect(currencies(qs)).toEqual(["EUR", "USD"]);
    const s = indexed(qs, ["USD"]);
    expect(s[0]!.points).toEqual([[1, 100], [2, 200]]);
  });

  it("tells lines apart by dashes once the colours repeat", () => {
    const seen = new Set(Array.from({ length: 15 }, (_, i) => `${i % 3}/${dashFor(i, 3)}`));
    expect(seen.size).toBe(15);
  });

  it("lists each exchange's bid in a currency", () => {
    const s = bids([q(1, 1, 1)], "USD");
    expect(s.map((x) => x.label)).toEqual(["north"]);
    expect(s[0]!.points[0]![1]).toBeCloseTo(0.99);
  });

  it("totals flows by exchange", () => {
    const rows = flowRows([
      { exchange: "north", currency: "USD", side: "buy", trades: 2, lovelace: 10, fiat: 5 },
      { exchange: "north", currency: "EUR", side: "sell", trades: 1, lovelace: 4, fiat: 2 },
      { exchange: "harbor", currency: "JPY", side: "buy", trades: 1, lovelace: 3, fiat: 1 },
    ]);
    expect(rows).toEqual([
      { exchange: "harbor", buys: 1, sells: 0, bought: 3, sold: 0 },
      { exchange: "north", buys: 2, sells: 1, bought: 10, sold: 4 },
    ]);
  });

  it("merges series into one row per time, keyed by position so labels need no escaping", () => {
    const rows = chartRows([
      { label: "a.b", points: [[2, 20], [1, 10]] },
      { label: "c", points: [[2, 5], [3, 6]] },
    ]);
    expect(rows).toEqual([
      { at: 1, s0: 10 },
      { at: 2, s0: 20, s1: 5 },
      { at: 3, s1: 6 },
    ]);
    expect(chartRows([])).toEqual([]);
  });

  it("picks the line nearest the cursor at the hovered time, skipping lines with no value there", () => {
    const row = { at: 5, s0: 10, s2: 30 };
    expect(nearestSeries(row, 3, 12)).toBe(0);
    expect(nearestSeries(row, 3, 21)).toBe(2);
    expect(nearestSeries(row, 3, 1e9)).toBe(2);
    expect(nearestSeries({ at: 5 }, 3, 1)).toBeNull();
    expect(nearestSeries(undefined, 3, 1)).toBeNull();
  });

  it("reads the latest mid, the position and the sell share", () => {
    const v: MarketsView = { quotes: [q(1, 0.5, 0.4), q(2, 0.6, 0.5)], flows: [], births: {}, drawdown: { peak_at: 0, trough_at: 0, high: 0, low: 0, depth: 0, hodlers: 3, sellers: 1 } };
    expect(latestMid(v, "EUR")).toBe(0.5);
    expect(latestMid(v, "JPY")).toBeNull();
    expect(positionLine({ currency: "EUR", gain: -0.2, trend: 0.015 })).toBe("In EUR: -20.0% on cost, ADA +1.5% over the window.");
    expect(splitShare(3, 1)).toBe(0.25);
    expect(splitShare(0, 0)).toBeNull();
  });
});

describe("dex pool", () => {
  const pool: DexPool = {
    tx: "aa", index: 0, pool: "5a", ada: 100_000_000, tokens: 1_000_000, shares: 10_000_000, locked: 1_000, price: 100,
    holders: [
      { address: "addr_a", actor: { id: 7, name: "alice", role: "wallet" }, shares: 6_000_000, part: 0.6 },
      { address: "addr_b", shares: 3_999_000, part: 0.3999 },
    ],
  };

  it("lists the holders, then the locked minimum, with each one's part of both reserves", () => {
    const rows = shareRows(pool);
    expect(rows.map((r) => r.label)).toEqual(["alice", "addr_b", "locked at opening"]);
    expect(rows[0]).toMatchObject({ shares: 6_000_000, lovelace: 60_000_000, tokens: 600_000, actor: 7 });
    expect(rows[2]).toMatchObject({ shares: 1_000, lovelace: 10_000, tokens: 100 });
  });
});
