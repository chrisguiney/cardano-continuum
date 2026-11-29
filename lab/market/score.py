"""The scorecard: one number, J, for how far a model's moments are from a
target's, and a table that says which moments miss.

Method of simulated moments (Franke and Westerhoff 2012). Run the model on S
seeds, take each moment's mean over the seeds, and measure the miss

    g = mean simulated moment - target moment
    J = g' W g,   W = inverse of the target moments' covariance.

W weighs each miss by how precisely the target is known: a miss of 0.01 in
a moment whose standard error is 0.005 counts 4, in one whose error is 0.05
counts 0.04. With a diagonal covariance J is the sum of squared misses in
standard errors; the full covariance also discounts moments that move
together (the three |r| autocorrelations), so they are not counted thrice.

Every model is run on the same seeds (common random numbers), so a change of
J between two parameter sets is the parameters' doing, not luck's. And a
model tuned on some seeds is checked on others it never saw (split), so a
good J cannot come from fitting the noise of particular seeds.
"""

from __future__ import annotations

import math

import numpy as np


def weights(cov) -> np.ndarray:
    """W: the inverse covariance (pseudo-inverse, so a moment that never
    varies does not divide by zero)."""
    return np.linalg.pinv(np.asarray(cov, dtype=float))


def objective(sim, target, w) -> float:
    """J = g' W g for g = sim - target, over the moments where g is
    finite. W must already be the inverse of the covariance of the moments
    J keeps; scorecard builds it that way."""
    g = np.asarray(sim, dtype=float) - np.asarray(target, dtype=float)
    keep = np.isfinite(g)
    w = np.asarray(w, dtype=float)[np.ix_(keep, keep)]
    g = g[keep]
    return float(g @ w @ g)


def scorecard(sims, target, err, names, z: float = 2.0) -> dict:
    """Score per-seed moments sims (one row per seed, one column per name)
    against target, whose uncertainty err is either standard errors (a
    vector) or a covariance (a matrix).

    Each row of the table holds the target, the seeds' mean and spread, and
    whether the mean is within z combined standard errors of the target:
    the target's own and the seed mean's (spread / sqrt(S)). J uses only
    the moments with a finite mean and target, with W inverted from their
    covariance alone."""
    sims, target = np.asarray(sims, dtype=float), np.asarray(target, dtype=float)
    err = np.asarray(err, dtype=float)
    cov = np.diag(err ** 2) if err.ndim == 1 else err
    se = np.sqrt(np.diag(cov))
    mean, spread = np.nanmean(sims, axis=0), np.nanstd(sims, axis=0, ddof=1)
    n = np.sum(np.isfinite(sims), axis=0)
    rows = []
    for i, name in enumerate(names):
        tol = z * math.sqrt(se[i] ** 2 + spread[i] ** 2 / max(n[i], 1))
        miss = mean[i] - target[i]
        rows.append({"moment": name, "target": target[i], "mean": mean[i], "spread": spread[i],
                     "se": se[i], "tolerance": tol, "miss_se": miss / se[i] if se[i] else math.nan,
                     "within": bool(abs(miss) <= tol)})
    keep = np.isfinite(mean) & np.isfinite(target)
    j = objective(mean[keep], target[keep], weights(cov[np.ix_(keep, keep)]))
    return {"rows": rows, "J": j, "moments": [n for n, k in zip(names, keep) if k], "seeds": int(len(sims))}


def j_spread(sims, target, err, names, reps: int = 1000, seed: int = 0) -> np.ndarray:
    """J over reps resamples of the seeds (with replacement): how much J
    would move with a different draw of S seeds."""
    sims = np.asarray(sims, dtype=float)
    rng = np.random.default_rng(seed)
    out = np.empty(reps)
    for i in range(reps):
        out[i] = scorecard(sims[rng.integers(0, len(sims), len(sims))], target, err, names)["J"]
    return out


def split(seeds, held: int) -> tuple[list, list]:
    """The seeds to tune on and the last held seeds, set aside. A fixed rule
    (the last ones) rather than a random draw, so nobody can choose the
    held-out set after seeing how it scores."""
    seeds = list(seeds)
    return seeds[:-held], seeds[-held:]
