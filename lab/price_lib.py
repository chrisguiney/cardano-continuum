"""The ADA price as a stochastic differential equation, for price.ipynb. Pure:
numbers in, numbers out; nothing here reads files except load_run, and
nothing draws.

The engine's price (internal/market/price.go) is, per step of dt hours,

    ln P[k+1] = ln P[k] + (drift*regime) dt + vol sqrt(dt) z + jumps
                + kappa (ln F - ln P[k]) dt + impact (q[k] - B[k]) / depth
    q[k]      = depth tanh(flow[k] / depth)
    B[k]      = B[k-1] + a (q[k] - B[k-1]),   a = 1 - exp(-dt / baseline)

with flow the ADA the wallets bought less sold in step k, q that flow
saturated at the book's depth = wallet_depth * active wallets, and B the
baseline (q's moving average).
Write x = ln(P/F) for the log gap to the fundamental. Averaged over the
regime and the noise, with the flow replaced by its expected value given
the gap, f(x), the gap and the baseline follow the mean-field ODEs

    dx/dt = -kappa x + n impact (q(x) - B) / depth,   n = steps per hour
    dB/dt = (q(x) - B) / tau,                         tau = baseline in hours

with q(x) = depth tanh(f(x) / depth), which is f(x) for flows small against
the depth.

Without the baseline (B = 0, the raw flow) a standing net buy f(0) > 0
holds the price above the fundamental: the fixed point of the first line
alone. With it, any standing flow is absorbed and the rest is a 2x2
linear system whose eigenvalues say how fast a crash heals.
"""

from __future__ import annotations

import json
import math
from dataclasses import dataclass, replace

import numpy as np


@dataclass(frozen=True)
class Price:
    """The price's parameters, as profile.ADAPath names them, the market's
    step in seconds and the active wallets the book's depth scales with."""
    vol: float
    drift: float
    regime_rate: float
    jump_rate: float
    jump_mean: float
    jump_sd: float
    wallet_depth: float
    baseline: float
    average: float
    impact: float
    kappa: float
    trend: float
    step: float
    wallets: float = 150.0

    @property
    def n(self) -> float:
        """Steps per hour."""
        return 3600 / self.step

    @property
    def dt(self) -> float:
        """A step in hours."""
        return self.step / 3600

    @property
    def depth(self) -> float:
        """The book's depth in ADA: wallet_depth per active wallet."""
        return self.wallet_depth * self.wallets

    @property
    def tau(self) -> float:
        """The baseline's time constant in hours."""
        return self.baseline / 3600

    @property
    def c(self) -> float:
        """The log move per hour one ADA a step of excess flow makes, in the
        linear part of tanh: n impact / depth."""
        return self.n * self.impact / self.depth


# The walk's parameters before the news/noise split (noise.ipynb): one walk
# of vol per sqrt hour on the price, the regime drift on, a fixed
# fundamental. The committed engine sweep (data/engine_sweep.json) and the
# fixture run were made with them, so the notebooks that study those read
# profiles/m1.yaml through before_split.
BEFORE_SPLIT = {"vol": 0.8, "drift": 0.4}


def before_split(m: dict) -> dict:
    """A copy of the markets section m with ADA's walk as it was before the
    split: BEFORE_SPLIT in place of news_vol and noise_vol."""
    a = {k: v for k, v in m["ada"].items() if k not in ("news_vol", "noise_vol")}
    return {**m, "ada": {**a, **BEFORE_SPLIT}}


def from_markets(m: dict, wallets: float = 150.0) -> Price:
    """The price parameters of a profile's markets section (every default is
    spelled out in profiles/m1.yaml), at a population of wallets active."""
    a = m["ada"]
    return Price(vol=a["vol"], drift=a["drift"], regime_rate=a["regime_rate"], jump_rate=a["jump_rate"],
                 jump_mean=a["jump_mean"], jump_sd=a["jump_sd"], wallet_depth=a["wallet_depth"],
                 baseline=a["baseline"], average=a["average"], impact=a["impact"], kappa=a["kappa"],
                 trend=a["trend"], step=m["step"], wallets=wallets)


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


def drift_raw(p: Price, f: Flow, x):
    """dx/dt per hour against the raw flow, with no baseline: what the
    engine did before the baseline, and what it would do without one."""
    x = np.asarray(x, dtype=float)
    return -p.kappa * x + p.n * p.impact * np.tanh(f(x) / p.depth)


def fixed_point_raw(p: Price, f: Flow, lo: float = -100.0, hi: float = 100.0) -> float:
    """The x where drift_raw = 0, by bisection on [lo, hi]: where a standing
    net buy holds the price without a baseline. dx/dt falls in x whenever
    kappa > 0 or the flow leans against the gap, so the root is unique; with
    neither, there is none and this raises."""
    a, b = drift_raw(p, f, lo), drift_raw(p, f, hi)
    if not (a > 0 > b):
        raise ValueError(f"no restoring fixed point in [{lo}, {hi}]: dx/dt {a:.3g} .. {b:.3g}")

    for _ in range(200):
        mid = (lo + hi) / 2
        if drift_raw(p, f, mid) > 0:
            lo = mid
        else:
            hi = mid
    return (lo + hi) / 2


def saturate(p: Price, flow):
    """A step's flow as the book takes it: depth tanh(flow / depth)."""
    return p.depth * np.tanh(np.asarray(flow, dtype=float) / p.depth)


def jacobian(p: Price, f: Flow) -> np.ndarray:
    """The linearised mean-field system at the fundamental with the baseline
    settled (B = q(0), so the excess is zero), for flows small against the
    depth (q = f), in the gap x and the excess u = f(x) - B, below the
    fundamental (slope -dip):

        dx/dt = -kappa x + c u
        du/dt = -dip dx/dt - u / tau
    """
    d = f.dip
    return np.array([[-p.kappa, p.c], [d * p.kappa, -p.c * d - 1 / p.tau]])


def rates(p: Price, f: Flow) -> tuple[float, float]:
    """The two decay rates per hour, fast then slow: the eigenvalues of the
    jacobian, negated. The fast one is about c dip + 1/tau, the flow closing
    most of a crash; the slow one is about kappa / (1 + c dip tau), the pull
    closing the rest, slower than kappa alone because the baseline has taken
    the dip buying as normal and resists the pull as the buying fades."""
    ev = sorted(-np.linalg.eigvals(jacobian(p, f)).real, reverse=True)
    return float(ev[0]), float(ev[1])


def residual(p: Price, f: Flow) -> float:
    """The share of a crash the flow leaves for the pull to close:
    1 / (1 + c dip tau). With kappa = 0 the price settles that far under its
    level before the crash."""
    return 1 / (1 + p.c * f.dip * p.tau)


def recover(p: Price, f: Flow, x0: float, hours: float, dt: float | None = None) -> tuple[np.ndarray, np.ndarray]:
    """The mean-field ODEs from a crash to x0 with the baseline settled at
    the fundamental's flow, by Euler steps of the market's step: the
    recovery curve without noise."""
    dt = dt or p.dt
    n = int(hours / dt) + 1
    x = np.empty(n)
    x[0], b = x0, float(saturate(p, f(0.0)))
    a = 1 - math.exp(-dt / p.tau)
    for k in range(1, n):
        q = float(saturate(p, f(x[k - 1])))
        b += a * (q - b)
        x[k] = x[k - 1] - p.kappa * x[k - 1] * dt + p.n * dt * p.impact * (q - b) / p.depth
    return np.arange(n) * dt, x


def half_life(p: Price, f: Flow, x0: float = -0.693, hours: float = 48.0) -> float:
    """Hours until a crash to x0 is half closed, by recover; inf if it never
    is within hours."""
    t, x = recover(p, f, x0, hours)
    done = np.nonzero(x >= x0 / 2)[0]
    return float(t[done[0]]) if len(done) else math.inf


def simulate(p: Price, f: Flow, x0: float, hours: float, seed: int, paths: int = 1) -> tuple[np.ndarray, np.ndarray]:
    """Euler-Maruyama paths of the full SDE at the market's step: regime
    drift, Brownian noise, Poisson jumps, the pull and the expected flow's
    excess over its baseline. Returns times in hours and x, one row per
    path; the baseline starts settled at q(0)."""
    rng = np.random.default_rng(seed)
    n = int(hours / p.dt) + 1
    x = np.empty((paths, n))
    x[:, 0] = x0
    b = np.full(paths, float(saturate(p, f(0.0))))
    bull = np.ones(paths, dtype=bool)
    flip = 1 - math.exp(-p.regime_rate * p.dt)
    a = 1 - math.exp(-p.dt / p.tau)

    for k in range(1, n):
        prev = x[:, k - 1]
        mu = np.where(bull, p.drift, -p.drift) - p.kappa * prev
        step = mu * p.dt + p.vol * math.sqrt(p.dt) * rng.standard_normal(paths)
        jumps = rng.poisson(p.jump_rate * p.dt, paths)
        step += jumps * p.jump_mean + p.jump_sd * np.sqrt(jumps) * rng.standard_normal(paths)
        q = saturate(p, f(prev))
        b += a * (q - b)
        x[:, k] = prev + step + p.impact * (q - b) / p.depth
        bull ^= rng.random(paths) < flip
    return np.arange(n) * p.dt, x


@dataclass
class Run:
    """A run's logged price (price_run.py): quote times in hours with
    ADA/USD, and each Price record's step, ADA/USD, ADA bought and sold,
    baseline, depth, impact and pull."""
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


def moving_average(lp: np.ndarray, steps: float) -> np.ndarray:
    """The exponential moving average of lp over steps, as the engine keeps
    it (market Price.State.Mean): the level Price.Dip measures against."""
    a = 1 - math.exp(-1 / steps)
    out = np.empty_like(lp)
    m = lp[0]
    for i, v in enumerate(lp):
        m += a * (v - m)
        out[i] = m
    return out


def fit_flow(run: Run, start: float, average: float) -> tuple[Flow, dict]:
    """The flow rule a run's records imply: each step's excess over the
    logged baseline regressed on the log gap of the price below and above
    its moving average over average seconds (the level the dip buyers
    read), by least squares. Returns the Flow and the fit's numbers."""
    _, net = run.flow()
    _, lp = run.log_price()
    base = np.zeros_like(net)
    base[run.moves[:, 0].astype(int)] = run.moves[:, 4]
    gap = lp - moving_average(lp, average / run.step)
    # The flow of step k moves step k+1: regress its excess on step k's gap.
    y, g = (net - base)[1:], gap[:-1]
    design = np.column_stack([np.ones_like(g), np.maximum(0, -g), np.maximum(0, g)])
    coef, *_ = np.linalg.lstsq(design, y, rcond=None)
    excess, dip, take = coef
    fit = {"excess": excess, "dip": dip, "take": -take, "steps": len(y), "start": start}
    return Flow(base=0.0, dip_share=1.0, dip_full=dip, take=-take), fit


def with_(p: Price, **kw) -> Price:
    """p with some parameters replaced, for sweeps."""
    return replace(p, **kw)
