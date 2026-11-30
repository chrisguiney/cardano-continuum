"""Depth that thins in turmoil, and impact that decays on more than one
timescale: the model depth.ipynb tests, layered on the news/noise walk
(split.py) and the wanted flow of closed.py.

Today (internal/market/price.go `next`) the book is wallet_depth times the
active wallets deep, the same in calm and in a crash, and a step's
saturated net flow q moves log price by impact (q - base), base its moving
average over one time constant (baseline, an hour). The proposal changes
both:

    depth[k]  = wallet_depth N d[k],  d[k] = clamp(sigma_bar / sigma[k], dmin, 1)
    sigma[k]^2 = sigma[k-1]^2 + lam (r[k-1]^2 - sigma[k-1]^2),  lam = 1 - exp(-1 / window)
    impact[k] = sum_j impact_j (q[k] - base_j[k]),
    base_j[k] = base_j[k-1] + a_j (q[k] - base_j[k-1]),  a_j = 1 - exp(-dt / tau_j)

sigma is the recent step sd, an exponential average of squared returns
over window steps, read before the step moves; sigma_bar the calm step sd
(the walk's own by default). When the recent sd runs above the calm one
the book thins to d of its depth, so the same flow moves the price 1/d as
much, never more than 1/dmin (Farmer et al. 2004: big moves come mostly
from thin books, not big orders). The kernel's components (a sum of
exponentials standing in for the power-law propagator of Bouchaud et al.
2004) each telescope as today's baseline does.

What thins (scope) is the question the notebook puts:

    "agents"  only the wallets' flow meets the thinner book (variant i)
    "noise"   the noise term too, read as unmodelled order flow (ii)
    "step"    the news and jumps as well: the whole step trades through
              the book; the fundamental still moves by the news alone, so
              a thin book overshoots it and the pull brings it back

and rule "closed" puts closed.py's excess demand, impact tanh(e / d), in
place of the baseline, e its wanted net flow averaged over the market's
smooth seconds (in depths of the whole book, as internal/market/price.go
keeps it) less the supply (variant iii; the kernel has no baseline to replace
there, so it is not used). The open rule here lets every buy fill: the
floats' running dry is closed.py's business and does not depend on depth.

Pure but for the seeded generator; vectorised over paths. The draws are
closed.simulate's, in its order, so at dmin 1 with one component the model
is closed.simulate's open rule (with floats that never run dry) and its
closed rule, draw for draw, the trading clock (split.Split.activity)
included.
"""

from __future__ import annotations

import math
from dataclasses import dataclass, field

import numpy as np

from . import closed as cm
from . import garch
from . import split as sp

SCOPES = ("agents", "noise", "step")


# --- the kernel -------------------------------------------------------------


@dataclass(frozen=True)
class Kernel:
    """Impact per component (log move per depth of excess) and its time
    constant in seconds."""
    impacts: tuple
    taus: tuple

    def __post_init__(self):
        if len(self.impacts) != len(self.taus) or not self.impacts:
            raise ValueError("a kernel needs one tau per impact")


def single(impact: float = 0.02, baseline: float = 3600.0) -> Kernel:
    """Today's baseline: one component."""
    return Kernel(impacts=(impact,), taus=(baseline,))


def power(impact: float = 0.02, taus=(300.0, 1800.0, 10800.0), beta: float = 0.5) -> Kernel:
    """Components at taus with impacts proportional to tau^-beta, summing to
    impact: a sum of exponentials whose response falls roughly as lag^-beta
    between the shortest and longest tau, with the short-run impact of
    today's single component."""
    w = np.asarray(taus, dtype=float) ** -beta
    w = impact * w / w.sum()
    return Kernel(impacts=tuple(float(x) for x in w), taus=tuple(float(t) for t in taus))


def alphas(k: Kernel, step: float) -> np.ndarray:
    """a_j = 1 - exp(-step / tau_j), each baseline's weight on a step."""
    return -np.expm1(-step / np.asarray(k.taus, dtype=float))


def short_run(k: Kernel, step: float) -> float:
    """The move of one depth of excess in the step it lands: sum impact_j
    (1 - a_j), the baseline taking a_j of it first."""
    return float(np.dot(k.impacts, 1 - alphas(k, step)))


def gain(k: Kernel, step: float) -> float:
    """The standing-flow gain: a lasting change of q by delta moves log
    price once, by gain delta, gain = sum impact_j (1 - a_j) / a_j (each
    component telescopes to that times its baseline's change)."""
    a = alphas(k, step)
    return float(np.dot(k.impacts, (1 - a) / a))


def gain_approx(k: Kernel, step: float) -> float:
    """sum impact_j tau_j / dt, the proposal's form of the gain: (1 - a)/a
    is tau/dt - 1/2 to first order."""
    return float(np.dot(k.impacts, np.asarray(k.taus, dtype=float) / step))


def propagator(k: Kernel, step: float, lags) -> np.ndarray:
    """How far log price still stands, lag steps later, after one step of
    one depth of excess and silence since: sum impact_j (1 - a_j)^(lag + 1).
    One component falls exponentially; several, with weights falling in
    tau, fall about as a power of the lag."""
    a = alphas(k, step)
    lags = np.asarray(lags, dtype=float)
    return np.sum(np.asarray(k.impacts)[:, None] * (1 - a)[:, None] ** (lags[None, :] + 1), axis=0)


def respond(k: Kernel, q, step: float, bases=None):
    """The impact of each step of q (rows paths, columns steps, in depths,
    already saturated) from bases (zero by default): the total per step,
    each component's (components, paths, steps) and the bases at the end
    (paths, components)."""
    q = np.atleast_2d(np.asarray(q, dtype=float))
    a = alphas(k, step)
    imp = np.asarray(k.impacts, dtype=float)
    b = np.zeros((q.shape[0], len(a))) if bases is None else np.array(bases, dtype=float)
    comps = np.zeros((len(a),) + q.shape)
    for t in range(q.shape[1]):
        b = b + a * (q[:, t][:, None] - b)
        comps[:, :, t] = (imp * (q[:, t][:, None] - b)).T
    return comps.sum(axis=0), comps, b


def round_trip(k: Kernel, trades, step: float) -> dict:
    """One trader alone in a quiet book (no walk, no pull): trades[t] depths
    bought (sold if negative) at step t, filled at step t's quote, moving
    step t + 1 through tanh and the kernel. Returns the position left, the
    USD made in depths at the start price, and the log move left at the
    end. A positive pnl from a flat position is a manipulation in
    Gatheral's (2010) sense."""
    trades = np.asarray(trades, dtype=float)
    total, _, _ = respond(k, np.tanh(trades)[None, :], step)
    ln_p = np.concatenate([[0.0], np.cumsum(total[0])])
    return {"position": float(trades.sum()), "pnl": float(-(trades * np.exp(ln_p[:-1])).sum()),
            "move": float(ln_p[-1]), "ln_p": ln_p}


# --- thinning ---------------------------------------------------------------


@dataclass(frozen=True)
class Thin:
    """The thinning: the least share of the book dmin (1 is no thinning),
    the recent variance's window in steps, and the calm step sd sigma_bar
    (the walk's own step sd when None)."""
    dmin: float = 1.0
    window: float = 1.0
    sigma_bar: float | None = None


def share(sig, sig_bar: float, dmin: float) -> np.ndarray:
    """d = clamp(sig_bar / sig, dmin, 1): the book's share left when the
    recent sd is sig. A recent sd of zero is calm, d = 1."""
    sig = np.asarray(sig, dtype=float)
    with np.errstate(divide="ignore"):
        ratio = np.where(sig > 0, sig_bar / np.where(sig > 0, sig, 1.0), 1.0)
    return np.clip(ratio, dmin, 1.0)


def max_gain(t: Thin) -> float:
    """The most thinning multiplies a move by: 1/dmin."""
    return 1.0 / t.dmin


# --- the model --------------------------------------------------------------


@dataclass(frozen=True)
class Model:
    """A closed.Market (walk, wanted flow, rule, feedback, supply), the
    kernel for the open rule (today's single baseline from the market's
    impact and baseline when None), the thinning and its scope."""
    market: cm.Market
    kernel: Kernel | None = None
    thin: Thin = field(default_factory=Thin)
    scope: str = "agents"

    @property
    def k(self) -> Kernel:
        m = self.market
        return single(m.impact, m.baseline) if self.kernel is None else self.kernel

    @property
    def sig_bar(self) -> float:
        return sp.step_sd(self.market.walk) if self.thin.sigma_bar is None else self.thin.sigma_bar


@dataclass
class Paths:
    """Times in hours; ln F and ln P from the start; and per step, at index
    k the step that moved the price to k (index 0 is empty, the book whole):
    the impact and pull, the book's share d and the recent sd sigma it read, the ADA the
    wallets traded, and the size of the walk's shocks that went through
    the book, before thinning (|noise| or |news + noise|; 0 for "agents")."""
    t: np.ndarray
    ln_f: np.ndarray
    ln_p: np.ndarray
    impact: np.ndarray
    pull: np.ndarray
    share: np.ndarray
    sig: np.ndarray
    volume: np.ndarray
    flow: np.ndarray

    def returns(self, burn: int = 0) -> tuple[np.ndarray, np.ndarray]:
        """Step log returns and the ADA traded in the step that made each,
        from step burn on."""
        return np.diff(self.ln_p, axis=1)[:, burn:], self.volume[:, 1:][:, burn:]


def simulate(model: Model, hours: float, seed: int, paths: int = 1, shock: tuple[float, float] | None = None,
             settled: bool = False) -> Paths:
    """Paths of the model from the start, stepped as closed.simulate steps
    its market. shock (hour, log) moves ln P alone at the first step at or
    after hour. settled starts the open rule's baselines at the standing
    flow's q, as if the market had run for ever: the engine starts them at
    zero, so its opening lifts the price once by gain times that q, a
    drift that would otherwise sit in the first hours' returns. Every draw
    is made whatever the scope, the rule or the shock, so twins share
    them."""
    m, th = model.market, model.thin
    if model.scope not in SCOPES:
        raise ValueError("scope is one of " + ", ".join(SCOPES))
    if m.rule not in ("open", "closed"):
        raise ValueError("rule is open or closed")
    w, f, V = m.walk, m.flow, m.venues
    rng = np.random.default_rng(seed)
    clk = sp.clock(seed)
    n = int(round(hours / w.dt)) + 1
    rec = {key: np.zeros((paths, n)) for key in ("ln_f", "ln_p", "impact", "pull", "share", "sig", "volume", "flow")}
    lf, lp = np.zeros(paths), np.zeros(paths)
    lm = lp.copy()
    bull = np.ones(paths, dtype=bool)
    flip = 1 - math.exp(-w.regime_rate * w.dt)
    root = math.sqrt(w.dt)
    beta = 0.0 if math.isinf(m.average) else -math.expm1(-w.step / m.average)
    at = None if shock is None else int(math.ceil(shock[0] / w.dt - 1e-9))
    s0 = cm.standing(m)
    closed = m.rule == "closed"
    kern = model.k
    a = alphas(kern, w.step)
    imps = np.asarray(kern.impacts, dtype=float)
    bases = np.zeros((paths, len(a)))
    if settled and not closed:
        bases[:] = math.tanh(f.fiat + f.buy - f.sell - f.forced)
    gam = -math.expm1(-w.step / m.smooth) if m.smooth > 0 else 1.0
    nbar = np.zeros(paths)
    sig_bar = model.sig_bar
    sig2 = np.full(paths, sig_bar ** 2)
    lam = -math.expm1(-1.0 / th.window)
    rec["share"][:, 0], rec["sig"][:, 0] = 1.0, sig_bar
    thin_noise = model.scope in ("noise", "step")
    thin_news = model.scope == "step"

    for k in range(1, n):
        t0 = (k - 1) * w.dt
        z1, z2 = rng.standard_normal(paths), rng.standard_normal(paths)
        jumps = rng.poisson(w.jump_rate * w.dt, paths)
        jz = rng.standard_normal(paths)
        zb, zs = rng.standard_normal((paths, V)), rng.standard_normal((paths, V))
        busy = sp.busy(w, clk, paths)
        z1, z2 = z1 * busy, z2 * busy

        sig = np.sqrt(sig2)
        d = share(sig, sig_bar, th.dmin)
        wallets = m.wallets * math.exp(m.growth * min(t0, m.grow_for))
        book = m.wallet_depth * wallets
        cheap = np.exp(-lp)
        mean_b = (f.fiat * cheap + f.buy) * book / V
        mean_s = (f.sell + f.forced * cheap) * book / V
        lb, ls = cm._lumps(f.sd, mean_b, mean_s, V, book, zb, zs)
        wb, ws = (mean_b[:, None] * lb).sum(axis=1), (mean_s[:, None] * ls).sum(axis=1)

        if closed:
            ref = lf if m.anchor == "fund" else lm
            total = s0 * m.wallet_depth * (wallets if m.supply == "wallet" else m.wallets)
            supply = total * np.exp(m.eta * (lp - ref))
            if k == 1:
                nbar = supply / book
            nbar = nbar + gam * ((wb - ws) / book - nbar)
            imp = m.impact * np.tanh((nbar - supply / book) / d)
        else:
            q = np.tanh((wb - ws) / (book * d))
            bases = bases + a * (q[:, None] - bases)
            imp = (imps * (q[:, None] - bases)).sum(axis=1)

        extra = (np.where(bull, w.drift, -w.drift) * w.dt + jumps * w.jump_mean + w.jump_sd * np.sqrt(jumps) * jz)
        bull ^= rng.random(paths) < flip
        on_news = w.extras == "news"
        dn = w.trend * w.dt + w.news * root * z1 + (extra if on_news else 0.0)
        noise = w.noise * root * z2 + (0.0 if on_news else extra)
        pull = w.kappa * (lf - lp) * w.dt
        moved = (dn / d if thin_news else dn) + (noise / d if thin_noise else noise)
        through = np.abs(dn + noise) if thin_news else (np.abs(noise) if thin_noise else np.zeros(paths))
        new = lp + moved + pull + imp
        if k == at:
            new = new + shock[1]
        r = new - lp
        lp = new
        lf = lf + dn
        lm = lm + beta * (lp - lm)
        sig2 = sig2 + lam * (r * r - sig2)

        for key, v in (("ln_f", lf), ("ln_p", lp), ("impact", imp), ("pull", pull), ("share", d), ("sig", sig),
                       ("volume", wb + ws), ("flow", through)):
            rec[key][:, k] = v
    return Paths(t=np.arange(n) * w.dt, **rec)


# --- measures ---------------------------------------------------------------


def calm_scale(model: Model, target_sd: float, hours: float = 4.0, paths: int = 200, seed: int = 99,
               burn: int = 360, rounds: int = 3) -> float:
    """The factor c on news, noise and jump sd that gives the model's
    step returns the sd target_sd, by a few rounds of seeded Monte Carlo
    (thinning raises the sd above the walk's, so a model that thins needs
    a quieter walk to keep real ADA's size of move). The calm sd the
    thinning reads scales with it. Returns c."""
    c = 1.0
    for _ in range(rounds):
        r, _ = simulate(scaled(model, c), hours, seed, paths).returns(burn)
        c *= target_sd / float(np.std(r))
    return c


def scaled(model: Model, c: float) -> Model:
    """model with the walk's news, noise and jump sd times c (and a given
    sigma_bar too)."""
    from dataclasses import replace

    w = model.market.walk
    walk = replace(w, news=w.news * c, noise=w.noise * c, jump_sd=w.jump_sd * c, jump_mean=w.jump_mean * c,
                   drift=w.drift * c)
    th = model.thin if model.thin.sigma_bar is None else replace(model.thin, sigma_bar=model.thin.sigma_bar * c)
    return replace(model, market=replace(model.market, walk=walk), thin=th)


def fit_persistence(r) -> float:
    """alpha + beta of the GARCH(1,1) fitted to r, or nan where the fit
    fails (garch.fit's optimiser can overflow on a flat likelihood)."""
    try:
        return garch.fit(r).persistence
    except (OverflowError, ValueError, FloatingPointError):
        return math.nan
