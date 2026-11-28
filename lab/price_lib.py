"""The ADA price as a stochastic differential equation, for price.ipynb. Pure:
numbers in, numbers out; nothing here reads files except load_run, and
nothing draws.

The engine's price (internal/market/price.go) is, per step of dt hours,

    ln P[k+1] = ln P[k] + (drift*regime) dt + vol sqrt(dt) z + jumps
                + kappa (ln F - ln P[k]) dt + impact tanh(flow[k] / depth)

with flow the ADA the wallets bought less sold in step k. Write x = ln(P/F)
for the log gap to the fundamental. Averaged over the regime and the noise,
and with the flow replaced by its expected value given the gap, f(x), the
gap follows the mean-field ODE

    dx/dt = -kappa x + n impact tanh(f(x) / depth),   n = steps per hour.

Its fixed point x* (where dx/dt = 0) is where the price settles; the slope
of dx/dt at x*, the eigenvalue a, says how fast a crash heals: a gap decays
like exp(a t), half of it in ln 2 / -a hours.
"""

from __future__ import annotations

import json
import math
from dataclasses import dataclass, replace

import numpy as np


@dataclass(frozen=True)
class Price:
    """The price's parameters, as profile.ADAPath names them, and the
    market's step in seconds."""
    vol: float
    drift: float
    regime_rate: float
    jump_rate: float
    jump_mean: float
    jump_sd: float
    depth: float
    impact: float
    kappa: float
    trend: float
    step: float

    @property
    def n(self) -> float:
        """Steps per hour."""
        return 3600 / self.step

    @property
    def dt(self) -> float:
        """A step in hours."""
        return self.step / 3600


def from_markets(m: dict) -> Price:
    """The price parameters of a profile's markets section (every default is
    spelled out in profiles/m1.yaml)."""
    a = m["ada"]
    return Price(vol=a["vol"], drift=a["drift"], regime_rate=a["regime_rate"], jump_rate=a["jump_rate"],
                 jump_mean=a["jump_mean"], jump_sd=a["jump_sd"], depth=a["depth"], impact=a["impact"],
                 kappa=a["kappa"], trend=a["trend"], step=m["step"])


@dataclass(frozen=True)
class Flow:
    """The population's expected net flow per step, in ADA, as a function
    of the log gap x: a standing net buy (DCA and the other steady buyers
    less the steady sellers), dip buying of dip ADA per unit of log gap
    under the fundamental, and profit taking of take ADA per unit over it.
    The dip slope is dip_share * dip_full: the share of the population that
    buys dips times what all of it would add."""
    base: float = 0.0
    dip_share: float = 1.0
    dip_full: float = 0.0
    take: float = 0.0

    @property
    def dip(self) -> float:
        return self.dip_share * self.dip_full

    def __call__(self, x):
        x = np.asarray(x, dtype=float)
        return self.base + self.dip * np.maximum(0.0, -x) - self.take * np.maximum(0.0, x)

    def slope(self, x: float) -> float:
        """df/dx at x (one-sided at 0: the side x lies on, below at 0)."""
        return -self.dip if x <= 0 else -self.take


def drift(p: Price, f: Flow, x):
    """The mean-field ODE's right side, dx/dt per hour."""
    x = np.asarray(x, dtype=float)
    return -p.kappa * x + p.n * p.impact * np.tanh(f(x) / p.depth)


def fixed_point(p: Price, f: Flow, lo: float = -10.0, hi: float = 10.0) -> float:
    """The x where dx/dt = 0, by bisection on [lo, hi]. dx/dt falls in x
    whenever kappa > 0 or the flow leans against the gap, so the root is
    unique; with neither, there is none and this raises."""
    a, b = drift(p, f, lo), drift(p, f, hi)
    if not (a > 0 > b):
        raise ValueError(f"no restoring fixed point in [{lo}, {hi}]: dx/dt {a:.3g} .. {b:.3g}")

    for _ in range(200):
        mid = (lo + hi) / 2
        if drift(p, f, mid) > 0:
            lo = mid
        else:
            hi = mid
    return (lo + hi) / 2


def eigenvalue(p: Price, f: Flow, x: float) -> float:
    """d(dx/dt)/dx at x: -kappa plus the flow's term, n impact f'(x) / depth
    times tanh's slope at f(x) / depth. Negative is stable."""
    u = float(f(x)) / p.depth
    return -p.kappa + p.n * p.impact * f.slope(x) / p.depth * (1 - math.tanh(u) ** 2)


def half_life(p: Price, f: Flow) -> float:
    """Hours for half a small gap from the fixed point to close."""
    x = fixed_point(p, f)
    return math.log(2) / -eigenvalue(p, f, x)


def recover(p: Price, f: Flow, x0: float, hours: float, dt: float | None = None) -> tuple[np.ndarray, np.ndarray]:
    """The mean-field ODE from x0, by Euler steps of the market's step: the
    recovery curve without noise."""
    dt = dt or p.dt
    n = int(hours / dt) + 1
    x = np.empty(n)
    x[0] = x0
    for k in range(1, n):
        x[k] = x[k - 1] + drift(p, f, x[k - 1]) * dt
    return np.arange(n) * dt, x


def simulate(p: Price, f: Flow, x0: float, hours: float, seed: int, paths: int = 1) -> tuple[np.ndarray, np.ndarray]:
    """Euler-Maruyama paths of the full SDE at the market's step: regime
    drift, Brownian noise, Poisson jumps, the pull and the expected flow's
    impact. Returns times in hours and x, one row per path."""
    rng = np.random.default_rng(seed)
    n = int(hours / p.dt) + 1
    x = np.empty((paths, n))
    x[:, 0] = x0
    bull = np.ones(paths, dtype=bool)
    flip = 1 - math.exp(-p.regime_rate * p.dt)

    for k in range(1, n):
        prev = x[:, k - 1]
        mu = np.where(bull, p.drift, -p.drift) - p.kappa * prev
        step = mu * p.dt + p.vol * math.sqrt(p.dt) * rng.standard_normal(paths)
        jumps = rng.poisson(p.jump_rate * p.dt, paths)
        step += jumps * p.jump_mean + p.jump_sd * np.sqrt(jumps) * rng.standard_normal(paths)
        x[:, k] = prev + step + p.impact * np.tanh(f(prev) / p.depth)
        bull ^= rng.random(paths) < flip
    return np.arange(n) * p.dt, x


def stationary_sd(p: Price, f: Flow) -> float:
    """The Ornstein-Uhlenbeck approximation of the gap's spread: noise of
    variance vol² plus the regime's drift² / regime_rate (a telegraph
    process's integral) per hour, against the linear restoring rate."""
    a = -eigenvalue(p, f, fixed_point(p, f))
    return math.sqrt((p.vol ** 2 + p.drift ** 2 / p.regime_rate) / (2 * a))


@dataclass
class Run:
    """A run's logged price (price_run.py): quote times in hours with
    ADA/USD, and each Price record's step, ADA/USD, ADA bought and sold,
    impact and pull."""
    step: float
    quote_hours: np.ndarray
    quote_ada: np.ndarray
    moves: np.ndarray

    def flow(self) -> tuple[np.ndarray, np.ndarray]:
        """Every step's net flow in ADA, zero where no record: the step of
        each, and the flow of the step before it moved."""
        last = int(max(self.moves[:, 0].max(), self.quote_hours[-1] * 3600 / self.step))
        net = np.zeros(last + 1)
        idx = self.moves[:, 0].astype(int)
        net[idx] = self.moves[:, 2] - self.moves[:, 3]
        return np.arange(last + 1), net

    def log_price(self) -> tuple[np.ndarray, np.ndarray]:
        """ln ADA/USD per step, from the quotes and the moves, carried
        forward between records."""
        steps, _ = self.flow()
        known = {int(round(h * 3600 / self.step)): math.log(a) for h, a in zip(self.quote_hours, self.quote_ada)}
        known.update({int(s): math.log(a) for s, a in self.moves[:, :2]})
        out = np.empty(len(steps))
        cur = math.log(self.quote_ada[0])

        for k in steps:
            cur = known.get(k, cur)
            out[k] = cur
        return steps, out


def load_run(path: str) -> Run:
    with open(path) as fh:
        d = json.load(fh)
    q = np.array(d["quotes"], dtype=float)
    return Run(step=d["step_seconds"], quote_hours=q[:, 0] / 3600, quote_ada=q[:, 1],
               moves=np.array(d["moves"], dtype=float))


def fit_flow(run: Run, start: float, window: int = 360) -> tuple[Flow, dict]:
    """The flow rule a run's records imply: each step's net flow regressed
    on the log gap of the price below and above the run's own trailing
    level (its mean log price over the last window steps, an hour by
    default, standing in for the wallets' cost bases), by least squares.
    Returns the Flow and the fit's numbers."""
    _, net = run.flow()
    _, lp = run.log_price()
    trail = np.convolve(lp, np.ones(window) / window, mode="full")[: len(lp)]
    trail[:window] = np.cumsum(lp[:window]) / np.arange(1, window + 1)
    gap = lp - trail
    # The flow of step k moves step k+1: regress it on step k's gap.
    y, g = net[1:], gap[:-1]
    design = np.column_stack([np.ones_like(g), np.maximum(0, -g), np.maximum(0, g)])
    coef, *_ = np.linalg.lstsq(design, y, rcond=None)
    base, dip, take = coef
    fit = {"base": base, "dip": dip, "take": -take, "steps": len(y), "start": start}
    return Flow(base=base, dip_share=1.0, dip_full=dip, take=-take), fit


def with_(p: Price, **kw) -> Price:
    """p with some parameters replaced, for sweeps."""
    return replace(p, **kw)
