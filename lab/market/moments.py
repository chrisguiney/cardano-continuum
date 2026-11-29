"""The stylized facts of a return series, as numbers (Cont 2001).

A price series is judged by a handful of statistics that real markets share
whatever the asset: returns have no linear memory, their size does
(volatility clusters), big moves are commoner than a bell curve allows, and
volume rises with the size of the move. Each function here measures one of
those, on log returns r[t] = ln P[t] - ln P[t-1]. All are pure: arrays in,
numbers out.

The set the scorecard uses is NAMES, computed together by moments(). Their
standard errors come from bootstrap(), which resamples blocks of days, not
single days, because single days would scramble the very clustering being
measured.
"""

from __future__ import annotations

import math

import numpy as np

NAMES = ("sd", "tail", "acf_r1", "acf_abs1", "acf_abs5", "acf_abs20", "vol_corr")

DESCRIPTIONS = {
    "sd": "sd of r: how big a typical day's move is",
    "tail": "99th / 75th percentile of |r|: how much bigger the rare days are (2.24 for a Gaussian)",
    "acf_r1": "autocorrelation of r at lag 1: can today's sign predict tomorrow's (about 0 in real markets)",
    "acf_abs1": "autocorrelation of |r| at lag 1: does a big day follow a big day (positive in real markets)",
    "acf_abs5": "autocorrelation of |r| at lag 5",
    "acf_abs20": "autocorrelation of |r| at lag 20: how long the clustering lasts",
    "vol_corr": "correlation of |r| with ln volume: do big moves come with heavy trading",
}

# About a month of days: long enough to keep a volatility cluster inside one
# block, short enough that a year still has many blocks to shuffle.
BLOCK = 20


def log_returns(prices) -> np.ndarray:
    """ln P[t] - ln P[t-1]. Log returns add up over time and treat a fall
    from 1.0 to 0.5 like one from 0.1 to 0.05, which simple percentage
    returns do not."""
    return np.diff(np.log(np.asarray(prices, dtype=float)))


def sd(r) -> float:
    """The sample standard deviation (n - 1 denominator)."""
    return float(np.std(np.asarray(r, dtype=float), ddof=1))


def tail_ratio(r, hi: float = 99.0, lo: float = 75.0) -> float:
    """The hi-th over the lo-th percentile of |r|. It asks how much bigger
    the rare big days are than ordinary ones, and unlike kurtosis it does
    not swing wildly on one extreme day, because a percentile only moves
    when many points move. It is scale free: doubling every return leaves
    it unchanged."""
    a = np.abs(np.asarray(r, dtype=float))
    return float(np.percentile(a, hi) / np.percentile(a, lo))


def hill(r, top: float = 0.05) -> float:
    """The Hill estimate of the tail index alpha from the largest top share
    of |r|: P(|r| > x) falls like x^-alpha far out. Smaller alpha means a
    fatter tail; a Gaussian has none (its estimate keeps growing with the
    sample), equities and crypto sit around 3-5. With few points in the
    top share it is noisy, which is why the scorecard uses tail_ratio and
    this is reported beside it."""
    a = np.sort(np.abs(np.asarray(r, dtype=float)))[::-1]
    k = max(2, int(round(top * len(a))))
    tail, edge = a[:k], a[k]
    return float(1.0 / np.mean(np.log(tail / edge)))


def kurtosis(r) -> float:
    """The fourth standardised moment (3 for a Gaussian), kept for
    comparison with older write-ups."""
    x = np.asarray(r, dtype=float)
    x = x - x.mean()
    return float(np.mean(x ** 4) / np.mean(x ** 2) ** 2)


def acf(x, lag: int) -> float:
    """The sample autocorrelation of x at lag: the correlation of x[t] with
    x[t + lag], using the whole series' mean and variance (the standard
    estimator, which keeps a long series' estimates consistent)."""
    x = np.asarray(x, dtype=float)
    d = x - x.mean()
    den = np.dot(d, d)
    if lag >= len(x) or den == 0:
        return math.nan
    return float(np.dot(d[:-lag], d[lag:]) / den)


def vol_corr(r, volume) -> float:
    """The correlation of |r| with ln volume. The log because volume is
    skewed: one frantic day would otherwise decide the correlation. Days
    with no volume have no log and are left out."""
    a, v = np.abs(np.asarray(r, dtype=float)), np.asarray(volume, dtype=float)
    keep = v > 0
    return float(np.corrcoef(a[keep], np.log(v[keep]))[0, 1])


def moments(r, volume=None) -> dict[str, float]:
    """Every moment of NAMES for returns r and, when given, the volume
    traded over each return's interval (vol_corr is nan without it)."""
    r = np.asarray(r, dtype=float)
    a = np.abs(r)
    return {
        "sd": sd(r),
        "tail": tail_ratio(r),
        "acf_r1": acf(r, 1),
        "acf_abs1": acf(a, 1),
        "acf_abs5": acf(a, 5),
        "acf_abs20": acf(a, 20),
        "vol_corr": math.nan if volume is None else vol_corr(r, volume),
    }


def vector(m: dict[str, float]) -> np.ndarray:
    """A moments dict as an array in NAMES order."""
    return np.array([m[k] for k in NAMES], dtype=float)


def bootstrap(r, volume=None, reps: int = 500, block: int = BLOCK, seed: int = 0) -> np.ndarray:
    """The moments of reps block-bootstrap resamples of (r, volume), one row
    per resample in NAMES order. A resample glues together randomly chosen
    runs of block consecutive days (wrapping round the end: the circular
    block bootstrap) until it is as long as the data. The spread of a
    column is that moment's standard error; the rows' covariance is the
    moments' covariance, which the scorecard inverts into its weights."""
    r = np.asarray(r, dtype=float)
    v = None if volume is None else np.asarray(volume, dtype=float)
    n = len(r)
    rng = np.random.default_rng(seed)
    starts = rng.integers(0, n, size=(reps, -(-n // block)))
    offsets = np.arange(block)
    out = np.empty((reps, len(NAMES)))
    for i in range(reps):
        idx = ((starts[i][:, None] + offsets[None, :]) % n).ravel()[:n]
        out[i] = vector(moments(r[idx], None if v is None else v[idx]))
    return out


def variance_ratio(r, q: int) -> float:
    """The variance of q-day returns (overlapping sums) over q times the
    variance of one day's (Lo and MacKinlay 1988). A walk's moves add up,
    so 1; a price pulled back toward a level cancels part of its moves over
    q days, so under 1; momentum, over 1. Not in NAMES: it tests mean
    reversion at a horizon, which none of the stylized facts above see,
    and one year of days measures it only roughly."""
    r = np.asarray(r, dtype=float)
    sums = np.convolve(r - r.mean(), np.ones(q), "valid")
    return float(np.mean(sums ** 2) / (q * np.var(r)))
