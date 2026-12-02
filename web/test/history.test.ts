import { describe, expect, it } from "vitest";
import { censusSeries, levelAt, mixProfiles, mixSlices, valueSeries, vitalSeries } from "../src/lib/history";
import type { CensusView, MarketPoint, MixView } from "../src/lib/types";

const census: CensusView = {
  step_ms: 60_000,
  points: [
    { at: 0, births: 3, deaths: 0, states: { active: 2, born: 1 } },
    { at: 60_000, births: 0, deaths: 1, states: { active: 1, abandoned: 1, dormant: 1 } },
  ],
};

describe("population series", () => {
  it("draws one line per state, lifecycle order first, zero where a state is absent", () => {
    const s = censusSeries(census);
    expect(s.map((x) => x.label)).toEqual(["born", "active", "dormant", "abandoned"]);
    expect(s[0]!.points).toEqual([[0, 1], [60_000, 0]]);
    expect(s[3]!.points).toEqual([[0, 0], [60_000, 1]]);
  });

  it("draws births and deaths per step", () => {
    const [b, d] = vitalSeries(census);
    expect(b!.label).toBe("births per 1m");
    expect(b!.points).toEqual([[0, 3], [60_000, 0]]);
    expect(d!.points).toEqual([[0, 0], [60_000, 1]]);
  });
});

const quote = (at: number, ada: number, eur?: number): MarketPoint => ({ at, ada, mids: eur === undefined ? {} : { EUR: eur }, venues: {} });

describe("portfolio value", () => {
  it("reads a step series at any time, zero before its first point", () => {
    const pts: [number, number][] = [[10, 5], [20, 7]];
    expect(levelAt(pts, 5)).toBe(0);
    expect(levelAt(pts, 10)).toBe(5);
    expect(levelAt(pts, 19)).toBe(5);
    expect(levelAt(pts, 99)).toBe(7);
  });

  it("values the net lovelace at each change and quote, from the first change on", () => {
    const net: [number, number][] = [[100, 2_000_000], [300, 1_000_000]];
    const qs = [quote(0, 9), quote(200, 0.5), quote(400, 2)];
    expect(valueSeries(net, qs, (q) => q.ada)).toEqual([[100, 18], [200, 1], [300, 0.5], [400, 2]]);
  });

  it("skips times no quote prices, and quotes lacking the currency", () => {
    const net: [number, number][] = [[100, 1_000_000]];
    expect(valueSeries(net, [quote(200, 1)], (q) => q.mids.EUR)).toEqual([]);
    expect(valueSeries(net, [], (q) => q.ada)).toEqual([]);
  });
});

const mix: MixView = {
  profiles: [
    { profile: "holder", actors: 3, kinds: { Submitted: 6, Confirmed: 4, Spawned: 3 }, intents: { send: 5, idle: 1 } },
    { profile: "voter", actors: 1, kinds: { Submitted: 2 }, intents: { vote: 2 } },
  ],
};

describe("decision mix", () => {
  it("totals every profile, largest first, with each slice's share", () => {
    const s = mixSlices(mix, null, "kinds", 6);
    expect(s.map((x) => [x.name, x.count])).toEqual([["Submitted", 8], ["Confirmed", 4], ["Spawned", 3]]);
    expect(s[0]!.share).toBeCloseTo(8 / 15);
  });

  it("keeps one profile's counts when asked", () => {
    expect(mixSlices(mix, "voter", "intents", 6)).toEqual([{ name: "vote", count: 2, share: 1 }]);
    expect(mixSlices(mix, "nobody", "kinds", 6)).toEqual([]);
  });

  it("folds the smallest slices past top into one other slice", () => {
    const s = mixSlices(mix, null, "intents", 2);
    expect(s.map((x) => [x.name, x.count])).toEqual([["send", 5], ["other (2 more)", 3]]);
  });

  it("lists profiles by decisions made, most first", () => {
    expect(mixProfiles(mix)).toEqual([{ profile: "holder", total: 13 }, { profile: "voter", total: 2 }]);
  });
});
