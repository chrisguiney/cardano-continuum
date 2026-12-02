import type { DistModel } from "./types";

// Lanczos approximation, g = 7, n = 9: about 15 significant digits for x > 0.
const LANCZOS = [
  0.99999999999980993, 676.5203681218851, -1259.1392167224028, 771.32342877765313, -176.61502916214059, 12.507343278686905,
  -0.13857109526572012, 9.9843695780195716e-6, 1.5056327351493116e-7,
];

/** lgamma is ln Γ(x) for x > 0. */
export function lgamma(x: number): number {
  // Reflection keeps the series in its accurate range.
  if (x < 0.5) return Math.log(Math.PI / Math.abs(Math.sin(Math.PI * x))) - lgamma(1 - x);
  const z = x - 1;
  let a = LANCZOS[0]!;
  const t = z + 7.5;
  for (let i = 1; i < 9; i++) a += LANCZOS[i]! / (z + i);
  return 0.5 * Math.log(2 * Math.PI) + (z + 0.5) * Math.log(t) - t + Math.log(a);
}

/** erfc is the complementary error function, fractional error below 1.2e-7 (Numerical Recipes' erfcc). */
function erfc(x: number): number {
  const z = Math.abs(x);
  const t = 1 / (1 + 0.5 * z);
  const r =
    t *
    Math.exp(
      -z * z - 1.26551223 +
        t * (1.00002368 + t * (0.37409196 + t * (0.09678418 + t * (-0.18628806 + t * (0.27886807 + t * (-1.13520398 + t * (1.48851587 + t * (-0.82215223 + t * 0.17087277)))))))),
    );
  return x >= 0 ? r : 2 - r;
}

/** phi is the standard normal CDF. */
function phi(z: number): number {
  return 0.5 * erfc(-z / Math.SQRT2);
}

/** betacf is the continued fraction of the regularised incomplete beta function (modified Lentz). */
function betacf(a: number, b: number, x: number): number {
  const tiny = 1e-300;
  let c = 1;
  let d = 1 - ((a + b) * x) / (a + 1);
  if (Math.abs(d) < tiny) d = tiny;
  d = 1 / d;
  let h = d;
  for (let m = 1; m <= 300; m++) {
    const m2 = 2 * m;
    let aa = (m * (b - m) * x) / ((a + m2 - 1) * (a + m2));
    d = 1 + aa * d;
    c = 1 + aa / c;
    d = 1 / (Math.abs(d) < tiny ? tiny : d);
    c = Math.abs(c) < tiny ? tiny : c;
    h *= d * c;
    aa = (-(a + m) * (a + b + m) * x) / ((a + m2) * (a + m2 + 1));
    d = 1 + aa * d;
    c = 1 + aa / c;
    d = 1 / (Math.abs(d) < tiny ? tiny : d);
    c = Math.abs(c) < tiny ? tiny : c;
    const del = d * c;
    h *= del;
    if (Math.abs(del - 1) < 1e-15) break;
  }
  return h;
}

/** betaCdf is the regularised incomplete beta function I_x(a, b). */
function betaCdf(a: number, b: number, x: number): number {
  if (x <= 0) return 0;
  if (x >= 1) return 1;
  const front = Math.exp(lgamma(a + b) - lgamma(a) - lgamma(b) + a * Math.log(x) + b * Math.log(1 - x));
  // The fraction converges fast only below the mean; use the symmetry above it.
  return x < (a + 1) / (a + b + 2) ? (front * betacf(a, b, x)) / a : 1 - (front * betacf(b, a, 1 - x)) / b;
}

const p = (m: DistModel, k: string) => m.params[k] ?? NaN;
const part = (m: DistModel, i: number): DistModel => m.parts?.[i] ?? { family: "", params: {} };

/** pdf is the model's density at x; a spike's point mass is left out (see cdf). */
export function pdf(m: DistModel, x: number): number {
  switch (m.family) {
    case "beta": {
      const a = p(m, "a"), b = p(m, "b");
      if (x < 0 || x > 1) return 0;
      return Math.exp((a - 1) * Math.log(x) + (b - 1) * Math.log(1 - x) - (lgamma(a) + lgamma(b) - lgamma(a + b)));
    }
    case "normal": {
      const z = (x - p(m, "mu")) / p(m, "sigma");
      return Math.exp(-0.5 * z * z) / (p(m, "sigma") * Math.sqrt(2 * Math.PI));
    }
    case "lognormal": {
      if (x <= 0) return 0;
      const s = p(m, "sigma"), z = (Math.log(x) - p(m, "mu")) / s;
      return Math.exp(-0.5 * z * z) / (x * s * Math.sqrt(2 * Math.PI));
    }
    case "pareto": {
      const xm = p(m, "xm"), al = p(m, "alpha");
      return x < xm ? 0 : (al * Math.pow(xm, al)) / Math.pow(x, al + 1);
    }
    case "exp":
      return x < 0 ? 0 : p(m, "rate") * Math.exp(-p(m, "rate") * x);
    case "amount": {
      const share = p(m, "tail_share"), body = part(m, 0), tail = part(m, 1), xm = p(tail, "xm");
      return x < xm ? ((1 - share) * pdf(body, x)) / cdf(body, xm) : share * pdf(tail, x);
    }
    case "spike":
      return (1 - p(m, "share")) * pdf(part(m, 0), x);
  }
  return NaN;
}

/** cdf is the model's distribution function at x. */
export function cdf(m: DistModel, x: number): number {
  switch (m.family) {
    case "beta":
      return betaCdf(p(m, "a"), p(m, "b"), x);
    case "normal":
      return phi((x - p(m, "mu")) / p(m, "sigma"));
    case "lognormal":
      return x <= 0 ? 0 : phi((Math.log(x) - p(m, "mu")) / p(m, "sigma"));
    case "pareto":
      return x < p(m, "xm") ? 0 : 1 - Math.pow(p(m, "xm") / x, p(m, "alpha"));
    case "exp":
      return x < 0 ? 0 : 1 - Math.exp(-p(m, "rate") * x);
    case "amount": {
      const share = p(m, "tail_share"), body = part(m, 0), tail = part(m, 1), xm = p(tail, "xm");
      return x < xm ? ((1 - share) * cdf(body, x)) / cdf(body, xm) : 1 - share + share * cdf(tail, x);
    }
    case "spike": {
      const s = p(m, "share");
      return (1 - s) * cdf(part(m, 0), x) + (x >= p(m, "point") ? s : 0);
    }
  }
  return NaN;
}

/** mean is the model's theoretical mean, Infinity where it has none. */
export function mean(m: DistModel): number {
  switch (m.family) {
    case "beta":
      return p(m, "a") / (p(m, "a") + p(m, "b"));
    case "normal":
      return p(m, "mu");
    case "lognormal":
      return Math.exp(p(m, "mu") + p(m, "sigma") ** 2 / 2);
    case "pareto":
      return p(m, "alpha") > 1 ? (p(m, "alpha") * p(m, "xm")) / (p(m, "alpha") - 1) : Infinity;
    case "exp":
      return 1 / p(m, "rate");
    case "amount": {
      const share = p(m, "tail_share"), body = part(m, 0), tail = part(m, 1);
      const mu = p(body, "mu"), s = p(body, "sigma"), lx = Math.log(p(tail, "xm"));
      // E[X | X < xm] of a lognormal: its mean times Φ((ln xm − μ − σ²)/σ) / Φ((ln xm − μ)/σ).
      const truncated = (mean(body) * phi((lx - mu - s * s) / s)) / phi((lx - mu) / s);
      return (1 - share) * truncated + share * mean(tail);
    }
    case "spike":
      return p(m, "share") * p(m, "point") + (1 - p(m, "share")) * mean(part(m, 0));
  }
  return NaN;
}

/** sampleMean is the samples' mean, NaN for none. */
export function sampleMean(xs: number[]): number {
  return xs.length === 0 ? NaN : xs.reduce((s, x) => s + x, 0) / xs.length;
}

/** ks is the Kolmogorov-Smirnov distance: the largest gap between the samples' empirical CDF and the model's. */
export function ks(xs: number[], m: DistModel): number {
  if (xs.length === 0) return NaN;
  const s = [...xs].sort((a, b) => a - b);
  const n = s.length;
  let d = 0;
  s.forEach((x, i) => {
    const f = cdf(m, x);
    d = Math.max(d, (i + 1) / n - f, f - i / n);
  });
  return d;
}

/** heavyTailed reports a family whose samples span decades, which a log x axis shows best. */
export function heavyTailed(m: DistModel | null): boolean {
  if (!m) return false;
  if (m.family === "spike") return heavyTailed(part(m, 0));
  return m.family === "lognormal" || m.family === "pareto" || m.family === "amount";
}

/** bulk is where the model puts nearly all its mass, in x. */
function bulk(m: DistModel): [number, number] {
  switch (m.family) {
    case "beta":
      return [0, 1];
    case "normal":
      return [p(m, "mu") - 4 * p(m, "sigma"), p(m, "mu") + 4 * p(m, "sigma")];
    case "lognormal":
      return [Math.exp(p(m, "mu") - 3 * p(m, "sigma")), Math.exp(p(m, "mu") + 3 * p(m, "sigma"))];
    case "pareto":
      // Up to the 0.999 quantile.
      return [p(m, "xm"), p(m, "xm") * Math.pow(1000, 1 / p(m, "alpha"))];
    case "exp":
      return [0, Math.log(1000) / p(m, "rate")];
    case "amount": {
      const [lo] = bulk(part(m, 0)), [, hi] = bulk(part(m, 1));
      return [lo, hi];
    }
    case "spike": {
      const [lo, hi] = bulk(part(m, 0)), pt = p(m, "point");
      return [Math.min(lo, pt), Math.max(hi, pt)];
    }
  }
  return [0, 1];
}

const ax = (x: number, log: boolean) => (log ? Math.log10(x) : x);

/** chartDomain is the x range to draw, in axis units (log10 x on a log axis): the model's bulk and every sample. */
export function chartDomain(m: DistModel | null, xs: number[], log: boolean): [number, number] {
  const vals = (log ? xs.filter((x) => x > 0) : xs).map((x) => ax(x, log));
  if (m) {
    const [lo, hi] = bulk(m);
    if (!log || lo > 0) vals.push(ax(lo, log));
    if (!log || hi > 0) vals.push(ax(hi, log));
  }
  if (vals.length === 0) return [0, 1];
  let lo = Math.min(...vals), hi = Math.max(...vals);
  if (hi === lo) [lo, hi] = [lo - 0.5, hi + 0.5];
  return [lo, hi];
}

/** density is the model's density at x per axis unit: per decade on a log axis, so areas still read as probability. */
export function density(m: DistModel, x: number, log: boolean): number {
  return log ? pdf(m, x) * x * Math.LN10 : pdf(m, x);
}

/** CurvePoint is a point of a density curve: u in axis units, y the density there. */
export interface CurvePoint {
  u: number;
  y: number;
}

/** curve samples the model's density at n evenly spaced axis positions from lo to hi. */
export function curve(m: DistModel, lo: number, hi: number, log: boolean, n = 200): CurvePoint[] {
  const out: CurvePoint[] = [];
  for (let i = 0; i < n; i++) {
    const u = lo + (i * (hi - lo)) / (n - 1);
    const y = density(m, log ? 10 ** u : u, log);
    if (Number.isFinite(y)) out.push({ u, y });
  }
  return out;
}

/** Bin is one histogram bar, from x0 to x1 in axis units. */
export interface Bin {
  x0: number;
  x1: number;
  count: number;
  density: number;
}

/** histogram bins the samples evenly in axis units and normalises the counts so the bars' area is one. */
export function histogram(xs: number[], o: { bins: number; lo: number; hi: number; log: boolean }): Bin[] {
  const us = (o.log ? xs.filter((x) => x > 0) : xs).map((x) => ax(x, o.log)).filter((u) => u >= o.lo && u <= o.hi);
  if (us.length === 0 || o.bins < 1 || !(o.hi > o.lo)) return [];
  const w = (o.hi - o.lo) / o.bins;
  const counts = new Array<number>(o.bins).fill(0);
  for (const u of us) counts[Math.min(o.bins - 1, Math.floor((u - o.lo) / w))]!++;
  return counts.map((c, i) => ({ x0: o.lo + i * w, x1: o.lo + (i + 1) * w, count: c, density: c / (us.length * w) }));
}

/** bins is how many histogram bars n samples get: the square-root rule, between 5 and 40. */
export function bins(n: number): number {
  return Math.max(5, Math.min(40, Math.ceil(Math.sqrt(n))));
}

/** jitter is sample i's vertical offset in [-0.5, 0.5): a golden-ratio sequence, so it is deterministic and evenly spread. */
export function jitter(i: number): number {
  const g = 0.6180339887498949;
  return ((i * g) % 1) - 0.5;
}

/** ScatterPoint is one sample placed on the chart: u in axis units, x its value. */
export interface ScatterPoint {
  u: number;
  x: number;
  y: number;
}

/**
 * scatter places each sample on the model's curve, nudged up or down by at
 * most 5% so coincident samples separate. Without a model the samples form
 * a band of height rug instead. A log axis drops samples at or below zero.
 */
export function scatter(xs: number[], m: DistModel | null, log: boolean, rug = 1): ScatterPoint[] {
  const out: ScatterPoint[] = [];
  xs.forEach((x, i) => {
    if (log && !(x > 0)) return;
    const y = m ? density(m, x, log) * (1 + 0.1 * jitter(i)) : rug * (0.5 + jitter(i));
    if (Number.isFinite(y)) out.push({ u: ax(x, log), x, y });
  });
  return out;
}

/** num writes a parameter compactly: four significant digits, exponent form for very large or small values. */
export function num(v: number): string {
  const r = Number(v.toPrecision(4));
  return Math.abs(r) >= 1e5 || (r !== 0 && Math.abs(r) < 1e-3) ? r.toExponential() : String(r);
}

/** formatModel writes the model in maths notation, such as LogNormal(μ=15, σ=1). */
export function formatModel(m: DistModel): string {
  switch (m.family) {
    case "beta":
      return `Beta(α=${num(p(m, "a"))}, β=${num(p(m, "b"))})`;
    case "normal":
      return `Normal(μ=${num(p(m, "mu"))}, σ=${num(p(m, "sigma"))})`;
    case "lognormal":
      return `LogNormal(μ=${num(p(m, "mu"))}, σ=${num(p(m, "sigma"))})`;
    case "pareto":
      return `Pareto(xₘ=${num(p(m, "xm"))}, α=${num(p(m, "alpha"))})`;
    case "exp":
      return `Exp(λ=${num(p(m, "rate"))})`;
    case "amount": {
      const s = p(m, "tail_share");
      return `${num(1 - s)}·${formatModel(part(m, 0))} below xₘ + ${num(s)}·${formatModel(part(m, 1))}`;
    }
    case "spike": {
      const s = p(m, "share");
      return `${num(s)}·δ(${num(p(m, "point"))}) + ${num(1 - s)}·${formatModel(part(m, 0))}`;
    }
  }
  return m.family;
}
