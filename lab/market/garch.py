"""GARCH(1,1): the null model a market model has to beat (Bollerslev 1986).

GARCH says today's variance is a weighted mix of a floor, yesterday's
squared surprise and yesterday's variance:

    r[t] = mu + e[t],   e[t] = sqrt(h[t]) z[t],   z[t] ~ N(0, 1)
    h[t] = omega + alpha e[t-1]^2 + beta h[t-1]

A big move (large e^2) raises tomorrow's variance, and beta keeps it raised
for a while: that is volatility clustering, by assumption and with no
traders in it. alpha + beta is the persistence (how slowly a burst fades,
half-life ln 0.5 / ln(alpha + beta) days); the long-run variance is
omega / (1 - alpha - beta). Mixing variances also fattens the tails, a
little, even with Gaussian z.

It has three numbers and no story, so if an agent-based model with dozens
of parameters scores worse than it on the stylized facts, the agents are
not yet adding realism to the price.
"""

from __future__ import annotations

import math
from dataclasses import dataclass

import numpy as np
from scipy.optimize import minimize
from scipy.signal import lfilter


@dataclass(frozen=True)
class Garch:
    omega: float
    alpha: float
    beta: float
    mu: float = 0.0

    @property
    def persistence(self) -> float:
        return self.alpha + self.beta

    @property
    def variance(self) -> float:
        """The long-run (unconditional) variance of r."""
        return self.omega / (1 - self.persistence)

    @property
    def half_life(self) -> float:
        """Days until a volatility burst has half faded."""
        return math.log(0.5) / math.log(self.persistence)


def variances(g: Garch, r) -> np.ndarray:
    """h[t] for each return, started at the sample variance. The recursion
    is linear in h, so it runs as one filter rather than a Python loop:
    h[t] - beta h[t-1] = omega + alpha e[t-1]^2."""
    e2 = (np.asarray(r, dtype=float) - g.mu) ** 2
    h0 = e2.mean()
    u = g.omega + g.alpha * np.concatenate([[h0], e2[:-1]])
    h, _ = lfilter([1.0], [1.0, -g.beta], u, zi=[g.beta * h0])
    return h


def nll(g: Garch, r) -> float:
    """The Gaussian negative log-likelihood of r under g: how surprised the
    model is by the data. Maximum likelihood picks the g that minimises it."""
    r = np.asarray(r, dtype=float)
    h = variances(g, r)
    if (h <= 0).any():
        return math.inf
    return float(0.5 * np.sum(np.log(2 * math.pi * h) + (r - g.mu) ** 2 / h))


def _unpack(theta, mu: float) -> Garch:
    """theta = (ln omega, logit persistence, logit alpha's share of it):
    any real theta maps to a valid stationary GARCH, so the optimiser needs
    no constraints."""
    p = 1 / (1 + math.exp(-theta[1]))
    s = 1 / (1 + math.exp(-theta[2]))
    return Garch(omega=math.exp(theta[0]), alpha=p * s, beta=p * (1 - s), mu=mu)


def fit(r) -> Garch:
    """The maximum-likelihood GARCH(1,1) of r, with mu fixed at the sample
    mean. Several starting points, because the likelihood is flat along
    the ridge of equal persistence and one start can stall on it."""
    r = np.asarray(r, dtype=float)
    mu, var = float(r.mean()), float(r.var())
    best = None
    for p, s in ((0.95, 0.1), (0.8, 0.3), (0.5, 0.5), (0.99, 0.05)):
        theta0 = [math.log(var * (1 - p)), math.log(p / (1 - p)), math.log(s / (1 - s))]
        res = minimize(lambda t: nll(_unpack(t, mu), r), theta0, method="Nelder-Mead",
                       options={"xatol": 1e-6, "fatol": 1e-8, "maxiter": 4000})
        if best is None or res.fun < best.fun:
            best = res
    return _unpack(best.x, mu)


def simulate(g: Garch, n: int, seed: int, burn: int = 500) -> np.ndarray:
    """n returns of g, after burn steps from the long-run variance so the
    start leaves no trace."""
    rng = np.random.default_rng(seed)
    z = rng.standard_normal(n + burn)
    out = np.empty(n + burn)
    h, e = g.variance, 0.0
    for t in range(n + burn):
        h = g.omega + g.alpha * e * e + g.beta * h
        e = math.sqrt(h) * z[t]
        out[t] = g.mu + e
    return out[burn:]
