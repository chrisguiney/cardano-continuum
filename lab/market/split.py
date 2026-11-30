"""The walk split in two: news moves the fundamental, noise trading moves
the price away from it.

Before the split the engine added its whole random walk to the log price
and pulled the price toward a fundamental that never moved
(price_lib.before_split; `current` here). The pull then fought the walk:
the gap x = ln P - ln F is an Ornstein-Uhlenbeck process whose spread,
sqrt(s2 / (2 kappa)), is about 1.1 log units at the defaults (market.ou).

Heterogeneous-agent models (Lux and Marchesi 1999; Franke and Westerhoff
2012) put news into the fundamental instead: F is a slow random walk, the
price prices each piece of news at once, and trading moves it off F. Per
step of dt hours,

    ln F[k+1] = ln F[k] + trend dt + sF sqrt(dt) z1 + news extras
    ln P[k+1] = ln P[k] + (ln F[k+1] - ln F[k])             news, at once
                + sN sqrt(dt) z2 + noise extras             noise trading
                + kappa (ln F[k] - ln P[k]) dt              the pull

so the gap x[k+1] = (1 - kappa dt) x[k] + sN sqrt(dt) z2 is OU with
spread sN / sqrt(2 kappa), and F carries the long-run wander. The extras
are the engine's regime drift (+-drift flipping at regime_rate) and jumps;
`extras` says which side they act on.

activity, when set, is the shape nu of a step's trading clock (Clark
1973): each step draws a ~ Gamma(nu, 1/nu), mean 1, and both z1 and z2
are scaled by sqrt(a), so a step is a Gaussian whose variance is itself
random. The step sd is unchanged, but quiet steps are quieter and busy
ones wilder: at nu = 1 a step is Laplace, whose 99th over 75th percentile
of |r| is ln 100 / ln 4 = 3.32 against a Gaussian's 2.24, which is real
ADA's daily shape (tail 3.35). Jumps add too little for that: they are
too rare to reach the 99th percentile unless they carry a large share of
the variance. With sF = 0 and the extras on the
noise side this is the engine before the split (`current`). The engine
now walks option B of noise.ipynb, which `from_markets` reads from
profiles/m1.yaml (internal/market/curve.go `step`, price.go `next`).

No impact term: on the committed sweep the wallets' trades make under 1%
of the price's variance, so the agent-free paths are the price to within
that. Pure functions; the only randomness is the seeded generator.
"""

from __future__ import annotations

import math
from dataclasses import dataclass

import numpy as np


@dataclass(frozen=True)
class Split:
    """News and noise volatility per sqrt(hour), the pull per hour, the
    fundamental's log trend per hour, the regime and jump parameters as
    profile.ADAPath names them, the side ("news" or "noise") they act on,
    the market's step in seconds, and the activity's Gamma shape (0: off,
    every step's variance the same)."""
    news: float
    noise: float
    kappa: float
    trend: float = 0.0
    drift: float = 0.0
    regime_rate: float = 2.0
    jump_rate: float = 0.0
    jump_mean: float = 0.0
    jump_sd: float = 0.0
    extras: str = "news"
    step: float = 10.0
    activity: float = 0.0

    @property
    def dt(self) -> float:
        """A step in hours."""
        return self.step / 3600


def from_price(p, news: float, noise: float, kappa: float | None = None, extras: str = "news") -> Split:
    """A split with price_lib.Price p's regime, jumps, trend and step, and
    the given news and noise volatility (and pull, p's by default)."""
    return Split(news=news, noise=noise, kappa=p.kappa if kappa is None else kappa, trend=p.trend,
                 drift=p.drift, regime_rate=p.regime_rate, jump_rate=p.jump_rate, jump_mean=p.jump_mean,
                 jump_sd=p.jump_sd, extras=extras, step=p.step)


def from_markets(m: dict) -> Split:
    """The split a profile's markets section walks: news_vol and noise_vol,
    the pull, trend, regime and jumps, the regime and jumps on the news, as
    internal/market puts them, and the trading clock's shape (0 where the
    section has none)."""
    a = m["ada"]
    return Split(news=a["news_vol"], noise=a["noise_vol"], kappa=a["kappa"], trend=a["trend"], drift=a["drift"],
                 regime_rate=a["regime_rate"], jump_rate=a["jump_rate"], jump_mean=a["jump_mean"],
                 jump_sd=a["jump_sd"], extras="news", step=m["step"], activity=a.get("activity", 0.0))


def current(p) -> Split:
    """The engine before the split as a split: no news, the whole walk,
    regime and jumps on the price, pulled to a fixed fundamental."""
    return from_price(p, news=0.0, noise=p.vol, extras="noise")


def extras_rate(s: Split) -> float:
    """The variance per hour the regime drift and the jumps add (market.ou
    derives each term)."""
    return s.drift ** 2 / s.regime_rate + jumps_var(s)


def news_rate(s: Split) -> float:
    """The variance per hour that moves the fundamental."""
    return s.news ** 2 + (extras_rate(s) if s.extras == "news" else 0.0)


def noise_rate(s: Split) -> float:
    """The variance per hour that opens the gap."""
    return s.noise ** 2 + (extras_rate(s) if s.extras == "noise" else 0.0)


def gap_sd(s: Split) -> float:
    """The gap's stationary spread, sqrt(noise_rate / (2 kappa))."""
    return math.sqrt(noise_rate(s) / (2 * s.kappa))


def noise_for(sd_x: float, kappa: float) -> float:
    """The noise volatility that gives a gap spread sd_x at pull kappa:
    sd_x sqrt(2 kappa)."""
    return sd_x * math.sqrt(2 * kappa)


def jumps_var(s: Split) -> float:
    """The variance per hour the jumps add."""
    return s.jump_rate * (s.jump_sd ** 2 + s.jump_mean ** 2)


def step_sd(s: Split) -> float:
    """A step return's sd: the two walks' and the jumps' variance over dt,
    which add because they are independent. The regime drift is left out:
    it moves a step by drift dt, not by a shock of sqrt(dt), so it widens
    the spread over hours (extras_rate) but adds next to nothing to one
    step. So is the pull (kappa dt is under 0.1% a step)."""
    return math.sqrt((s.news ** 2 + s.noise ** 2 + jumps_var(s)) * s.dt)


def variance_ratio_model(s: Split, q: int) -> float:
    """The variance ratio of q steps the split implies once the gap has
    settled: q steps of news add q R dt, the gap's change over q steps adds
    2 sd(x)^2 (1 - exp(-kappa q dt)), against q steps of both, q (R + N) dt.
    The gap's share falls as q grows, so the ratio falls from 1 toward the
    news share R / (R + N)."""
    r, n = news_rate(s), noise_rate(s)
    gap = 2 * gap_sd(s) ** 2 * -math.expm1(-s.kappa * q * s.dt)
    return (q * r * s.dt + gap) / (q * (r + n) * s.dt)


def clock(seed: int) -> np.random.Generator:
    """The trading clock's stream: its own, so the walk's draws are the same
    with activity or without."""
    return np.random.default_rng([seed, 1973])


def busy(s: Split, clk: np.random.Generator, paths: int):
    """sqrt(a), a ~ Gamma(activity, 1/activity) per path, the factor a step's
    news and noise draws are scaled by; 1.0, and no draw, with activity
    off."""
    if s.activity > 0:
        return np.sqrt(clk.gamma(s.activity, 1 / s.activity, paths))
    return 1.0


@dataclass
class Paths:
    """Times in hours, and ln F and ln P relative to the start, one row per
    path."""
    t: np.ndarray
    ln_f: np.ndarray
    ln_p: np.ndarray

    @property
    def x(self) -> np.ndarray:
        """The gap ln P - ln F."""
        return self.ln_p - self.ln_f


def simulate(s: Split, hours: float, seed: int, paths: int = 1, shock: tuple[float, float] | None = None) -> Paths:
    """Paths of the split from P = F, stepped as the engine steps its walk.
    shock (hour, log) moves ln P alone by log at the first step at or after
    hour: a crash of the price, not news. The draws do not depend on the
    shock, so a shocked run and its plain twin share every draw."""
    rng = np.random.default_rng(seed)
    clk = clock(seed)
    n = int(round(hours / s.dt)) + 1
    f = np.zeros((paths, n))
    p = np.zeros((paths, n))
    bull = np.ones(paths, dtype=bool)
    flip = 1 - math.exp(-s.regime_rate * s.dt)
    root = math.sqrt(s.dt)
    at = None if shock is None else int(math.ceil(shock[0] / s.dt - 1e-9))

    for k in range(1, n):
        z1, z2 = rng.standard_normal(paths), rng.standard_normal(paths)
        jumps = rng.poisson(s.jump_rate * s.dt, paths)
        extra = (np.where(bull, s.drift, -s.drift) * s.dt
                 + jumps * s.jump_mean + s.jump_sd * np.sqrt(jumps) * rng.standard_normal(paths))
        bull ^= rng.random(paths) < flip
        a = busy(s, clk, paths)
        z1, z2 = z1 * a, z2 * a
        on_news = s.extras == "news"
        dn = s.trend * s.dt + s.news * root * z1 + (extra if on_news else 0.0)
        f[:, k] = f[:, k - 1] + dn
        pull = s.kappa * (f[:, k - 1] - p[:, k - 1]) * s.dt
        p[:, k] = p[:, k - 1] + dn + s.noise * root * z2 + (0.0 if on_news else extra) + pull
        if k == at:
            p[:, k] += shock[1]
    return Paths(t=np.arange(n) * s.dt, ln_f=f, ln_p=p)


def recovery(s: Split, x0: float, at: float, hours: float, seed: int, paths: int = 200) -> tuple[np.ndarray, np.ndarray]:
    """A crash of x0 at hour at, measured as in the engine sweep: the mean
    over paths of the shocked run less its plain twin, from the shock on.
    Times are hours since the shock."""
    plain = simulate(s, at + hours, seed, paths)
    shocked = simulate(s, at + hours, seed, paths, shock=(at, x0))
    k0 = int(math.ceil(at / s.dt - 1e-9))
    gap = (shocked.ln_p - plain.ln_p)[:, k0:].mean(axis=0)
    return plain.t[k0:] - plain.t[k0], gap


def half_life(t: np.ndarray, gap: np.ndarray) -> float:
    """Hours until gap is half closed from gap[0]; inf if it never is."""
    done = np.nonzero(np.abs(gap) <= abs(gap[0]) / 2)[0]
    return float(t[done[0]]) if len(done) else math.inf
