"""How far the engine's price wanders: the Ornstein-Uhlenbeck arithmetic.

Leave the wallets out and the log gap x = ln(P / F) of internal/market is
noise pulled back to zero at rate kappa per hour,

    dx = -kappa x dt + (regime drift) dt + vol dW + jumps,

an Ornstein-Uhlenbeck (OU) process. Its spread is set by two numbers: how
much variance the noise adds per hour, s2, and how hard the pull removes it.
Variance grows at s2 and decays at 2 kappa (the pull shrinks x by kappa, so
x^2 by 2 kappa), so it settles where they balance:

    Var x(t) = s2 (1 - exp(-2 kappa t)) / (2 kappa)  ->  s2 / (2 kappa).

The noise has three parts, and each adds variance at its own rate:

    vol^2                     the Brownian walk
    drift^2 / regime_rate     a drift of +-drift whose sign flips at
                              regime_rate: its correlation decays as
                              exp(-2 regime_rate t), which integrates to
                              drift^2 / regime_rate
    jump_rate (jump_sd^2 + jump_mean^2)   Poisson jumps

The drift term is exact only while the drift's correlation time,
1/(2 regime_rate), is short against 1/kappa (here 0.25 h against 3.3 h;
a regime itself lasts 1/regime_rate on average); the exact stationary
variance of that term is drift^2 / (kappa (kappa + 2 regime_rate)), 7%
smaller at the defaults.

Parameters are price_lib.Price values. Pure functions.
"""

from __future__ import annotations

import math

import numpy as np


def noise_rate(p) -> float:
    """s2: the variance per hour the walk, the regimes and the jumps add."""
    return p.vol ** 2 + p.drift ** 2 / p.regime_rate + p.jump_rate * (p.jump_sd ** 2 + p.jump_mean ** 2)


def stationary_sd(p) -> float:
    """sqrt(s2 / (2 kappa)): the spread x settles at, in log units."""
    return math.sqrt(noise_rate(p) / (2 * p.kappa))


def sd_at(p, hours: float) -> float:
    """The spread of x after hours from x = 0: sqrt(s2 t) without a pull,
    rising to the stationary sd with one."""
    s2 = noise_rate(p)
    if p.kappa == 0:
        return math.sqrt(s2 * hours)
    return math.sqrt(s2 * -math.expm1(-2 * p.kappa * hours) / (2 * p.kappa))


def band_share(x, lo: float = 0.25, hi: float = 4.0) -> float:
    """The share of paths (rows of log gaps from the start) whose price stays
    within lo..hi times the start for the whole path."""
    x = np.asarray(x, dtype=float)
    inside = (x.min(axis=1) >= math.log(lo)) & (x.max(axis=1) <= math.log(hi))
    return float(inside.mean())


def range_ratio(x) -> np.ndarray:
    """Each path's highest over lowest price."""
    x = np.asarray(x, dtype=float)
    return np.exp(x.max(axis=1) - x.min(axis=1))


def wilson(k: int, n: int, z: float = 1.96) -> tuple[float, float]:
    """The Wilson 95% interval for a share of k successes in n. Unlike
    share +- 2 se it stays inside 0..1 and is honest at shares near 0 or 1,
    which is where a band-inclusion probability tends to sit."""
    if n == 0:
        return 0.0, 1.0
    s = k / n
    mid = (s + z * z / (2 * n)) / (1 + z * z / n)
    half = z * math.sqrt(s * (1 - s) / n + z * z / (4 * n * n)) / (1 + z * z / n)
    return max(0.0, mid - half), min(1.0, mid + half)
