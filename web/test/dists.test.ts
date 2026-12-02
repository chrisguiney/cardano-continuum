import { describe, expect, it } from "vitest";
import { cdf, chartDomain, curve, formatModel, heavyTailed, histogram, jitter, ks, lgamma, mean, pdf, sampleMean, scatter } from "../src/lib/dists";
import type { DistModel } from "../src/lib/types";

const m = (family: string, params: Record<string, number>, parts?: DistModel[]): DistModel => ({ family, params, ...(parts ? { parts } : {}) });

describe("lgamma", () => {
  it("matches known values", () => {
    expect(lgamma(1)).toBeCloseTo(0, 12);
    expect(lgamma(2)).toBeCloseTo(0, 12);
    expect(lgamma(0.5)).toBeCloseTo(0.5723649429247001, 12);
    expect(lgamma(10)).toBeCloseTo(Math.log(362880), 10);
    expect(lgamma(0.1)).toBeCloseTo(2.252712651734206, 10);
  });
});

describe("pdf and cdf", () => {
  it("beta", () => {
    const b = m("beta", { a: 2, b: 2 });
    expect(pdf(b, 0.5)).toBeCloseTo(1.5, 10);
    expect(cdf(b, 0.5)).toBeCloseTo(0.5, 10);
    expect(cdf(m("beta", { a: 2, b: 5 }), 0.3)).toBeCloseTo(0.579825, 9);
    expect(cdf(m("beta", { a: 8, b: 2 }), 0.8)).toBeCloseTo(0.436207616, 9);
    expect(pdf(b, -0.1)).toBe(0);
    expect(cdf(b, 1.2)).toBe(1);
  });

  it("normal and lognormal", () => {
    expect(cdf(m("normal", { mu: 0, sigma: 1 }), 1.96)).toBeCloseTo(0.9750021048517795, 6);
    expect(pdf(m("normal", { mu: 1, sigma: 2 }), 1)).toBeCloseTo(1 / (2 * Math.sqrt(2 * Math.PI)), 12);
    const ln = m("lognormal", { mu: 0, sigma: 1 });
    expect(pdf(ln, 1)).toBeCloseTo(0.3989422804014327, 12);
    expect(cdf(ln, Math.E)).toBeCloseTo(0.8413447460685429, 6);
    expect(pdf(ln, 0)).toBe(0);
  });

  it("pareto and exp", () => {
    const p = m("pareto", { xm: 1, alpha: 3 });
    expect(pdf(p, 2)).toBeCloseTo(0.1875, 12);
    expect(cdf(p, 2)).toBeCloseTo(0.875, 12);
    expect(pdf(p, 0.5)).toBe(0);
    expect(cdf(p, 0.5)).toBe(0);
    const e = m("exp", { rate: 2 });
    expect(pdf(e, 1)).toBeCloseTo(0.2706705664732254, 12);
    expect(cdf(e, 1)).toBeCloseTo(0.8646647167633873, 12);
  });

  it("amount: a truncated lognormal body below the tail's scale and a pareto tail above it", () => {
    const a = m("amount", { tail_share: 0.1 }, [m("lognormal", { mu: 0, sigma: 1 }), m("pareto", { xm: 3, alpha: 1.5 })]);
    expect(cdf(a, 3)).toBeCloseTo(0.9, 6);
    expect(cdf(a, 1e12)).toBeCloseTo(1, 6);
    // The density integrates to one: trapezoids over log x.
    let area = 0;
    const lo = Math.log(1e-6), hi = Math.log(1e9), n = 200_000;
    for (let i = 0; i < n; i++) {
      const u = lo + ((i + 0.5) * (hi - lo)) / n;
      area += pdf(a, Math.exp(u)) * Math.exp(u) * ((hi - lo) / n);
    }
    expect(area).toBeCloseTo(1, 3);
  });

  it("spike: a point mass beside the rest", () => {
    const s = m("spike", { point: 0, share: 0.4 }, [m("exp", { rate: 1 })]);
    expect(cdf(s, 0)).toBeCloseTo(0.4, 12);
    expect(cdf(s, 1)).toBeCloseTo(0.4 + 0.6 * (1 - Math.exp(-1)), 12);
    expect(pdf(s, 1)).toBeCloseTo(0.6 * Math.exp(-1), 12);
  });
});

describe("mean", () => {
  it("is each family's theoretical mean", () => {
    expect(mean(m("beta", { a: 8, b: 2 }))).toBeCloseTo(0.8, 12);
    expect(mean(m("lognormal", { mu: 1, sigma: 0.5 }))).toBeCloseTo(Math.exp(1.125), 12);
    expect(mean(m("pareto", { xm: 1, alpha: 2 }))).toBeCloseTo(2, 12);
    expect(mean(m("pareto", { xm: 1, alpha: 0.5 }))).toBe(Infinity);
    expect(mean(m("exp", { rate: 4 }))).toBeCloseTo(0.25, 12);
    expect(mean(m("spike", { point: 0, share: 0.5 }, [m("exp", { rate: 1 })]))).toBeCloseTo(0.5, 12);
  });

  it("averages samples", () => {
    expect(sampleMean([1, 2, 3, 6])).toBe(3);
    expect(sampleMean([])).toBeNaN();
  });
});

describe("ks", () => {
  it("is the largest gap between the empirical and the model CDF", () => {
    const u = m("beta", { a: 1, b: 1 });
    expect(ks([0.5], u)).toBeCloseTo(0.5, 12);
    expect(ks([0.25, 0.75], u)).toBeCloseTo(0.25, 12);
    expect(ks([0.9, 0.95, 0.99], u)).toBeCloseTo(0.9, 12);
    expect(ks([], u)).toBeNaN();
  });
});

describe("histogram", () => {
  it("normalises counts to a density over linear bins", () => {
    const h = histogram([0, 0, 1, 1, 1, 2], { bins: 2, lo: 0, hi: 2, log: false });
    expect(h.map((b) => [b.x0, b.x1])).toEqual([[0, 1], [1, 2]]);
    expect(h.map((b) => b.density)).toEqual([2 / 6, 4 / 6]);
  });

  it("bins in log10 x on a log axis, the density per decade", () => {
    const h = histogram([1, 5, 10, 50, 100], { bins: 2, lo: 0, hi: 2, log: true });
    expect(h.map((b) => b.count)).toEqual([2, 3]);
    expect(h.reduce((s, b) => s + b.density * (b.x1 - b.x0), 0)).toBeCloseTo(1, 12);
  });

  it("is empty without samples", () => {
    expect(histogram([], { bins: 10, lo: 0, hi: 1, log: false })).toEqual([]);
  });
});

describe("jitter", () => {
  it("is deterministic, bounded and varies with the index", () => {
    const a = Array.from({ length: 100 }, (_, i) => jitter(i));
    expect(a).toEqual(Array.from({ length: 100 }, (_, i) => jitter(i)));
    expect(a.every((v) => v >= -0.5 && v < 0.5)).toBe(true);
    expect(new Set(a).size).toBe(100);
  });
});

describe("plotting", () => {
  it("uses a log axis for heavy-tailed families", () => {
    expect(heavyTailed(m("lognormal", { mu: 0, sigma: 1 }))).toBe(true);
    expect(heavyTailed(m("pareto", { xm: 1, alpha: 1 }))).toBe(true);
    expect(heavyTailed(m("beta", { a: 1, b: 1 }))).toBe(false);
    expect(heavyTailed(m("normal", { mu: 0, sigma: 1 }))).toBe(false);
  });

  it("covers the samples and the model's bulk", () => {
    const [lo, hi] = chartDomain(m("beta", { a: 2, b: 2 }), [0.2, 0.4], false);
    expect(lo).toBeLessThanOrEqual(0);
    expect(hi).toBeGreaterThanOrEqual(1);
    const [llo, lhi] = chartDomain(m("lognormal", { mu: 0, sigma: 1 }), [1e-3, 1e4], true);
    expect(llo).toBeLessThanOrEqual(-3);
    expect(lhi).toBeGreaterThanOrEqual(4);
  });

  it("draws the density per decade on a log axis", () => {
    const ln = m("lognormal", { mu: 0, sigma: 1 });
    const c = curve(ln, -2, 2, true, 5);
    expect(c.map((p) => p.u)).toEqual([-2, -1, 0, 1, 2]);
    expect(c[2]!.y).toBeCloseTo(pdf(ln, 1) * Math.LN10, 12);
  });

  it("puts each sample on the curve with a small deterministic jitter", () => {
    const b = m("beta", { a: 2, b: 2 });
    const pts = scatter([0.5, 0.25], b, false);
    expect(pts[0]!.u).toBe(0.5);
    expect(Math.abs(pts[0]!.y / 1.5 - 1)).toBeLessThanOrEqual(0.06);
    expect(scatter([0.5, 0.25], b, false)).toEqual(pts);
  });
});

describe("formatModel", () => {
  it("writes the parameters in maths notation", () => {
    expect(formatModel(m("lognormal", { mu: 15, sigma: 1.25 }))).toBe("LogNormal(μ=15, σ=1.25)");
    expect(formatModel(m("beta", { a: 8, b: 2 }))).toBe("Beta(α=8, β=2)");
    expect(formatModel(m("pareto", { xm: 1, alpha: 1.5 }))).toBe("Pareto(xₘ=1, α=1.5)");
    expect(formatModel(m("exp", { rate: 0.5 }))).toBe("Exp(λ=0.5)");
    expect(formatModel(m("normal", { mu: 0, sigma: 0.1033 }))).toBe("Normal(μ=0, σ=0.1033)");
    expect(formatModel(m("amount", { tail_share: 0.1 }, [m("lognormal", { mu: 15, sigma: 1 }), m("pareto", { xm: 1e8, alpha: 1.5 })]))).toBe(
      "0.9·LogNormal(μ=15, σ=1) below xₘ + 0.1·Pareto(xₘ=1e+8, α=1.5)",
    );
    expect(formatModel(m("spike", { point: 0, share: 0.3 }, [m("exp", { rate: 1 })]))).toBe("0.3·δ(0) + 0.7·Exp(λ=1)");
  });
});
