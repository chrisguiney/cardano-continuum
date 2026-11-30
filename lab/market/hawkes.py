"""Trades that trigger trades: a Hawkes process over the wallets' order
arrival, layered on the selling-rule agents (selling.py) and on depth.py's
variant (iv), the whole step trading through a book that thins.

Today a wallet's wake-ups are bursty on their own (rates.hawkes) but one
wallet's sale makes no other wallet likelier to sell. A Hawkes process
(Hawkes 1971; Bacry, Mastromatteo and Muzy 2015) couples them: each sale
and each buy raises the population's intensity of sales and buys for a
while,

    lambda_i[k] / mu_i[k] = B_i + sum_j n_ij H_j[k] / mu_j[k]
    H_j[k]                = sum_{l<k} phi(k - l) N_j[l]
    phi(l)                = (1 - e^-b) e^(-b (l - 1)),  l >= 1,  sum_l phi(l) = 1

N the wallets that sold (bought) in step l, b the decay per step, and n
the branching matrix in units of the sides' rates: a type-j trade causes
n_ij mu_i / mu_j type-i trades, on average, over its lifetime, n_ij itself
at equal rates. In trades the branching matrix is D n D^-1, D = diag(mu),
which has n's eigenvalues (derive.hawkes.relative). With the kernel
summing to one the proposal's alpha / b is n itself. The process is
stationary when the spectral radius of n is under 1 (the branching
ratio); side i's mean rate is then mu_i ((I - n)^-1 B)_i. mu[k] is what
the wallets would do anyway: the sum over wallets of their chance to sell
(buy) this step at today's scores. Each wallet's sell and buy scores are
multiplied by lambda / mu, as internal/agenda/trade.go would multiply
them.

With keep_rate the background B_i is 1 - (n_i0 + n_i1), the share of its
rate side i's row leaves, so the excitation redistributes trading in time
without changing either side's long-run rate, which the profile fits from
chain data; without it B is 1 and the rate rises 1 / (1 - n) at equal
row sums. In trades, (I - n) mu, the rarer side's background would go
negative once the other side trades (1 - n_ii) / n_ij times as often.

Attention adds a second driver: price moves excite trading, both sides
alike,

    g[k] = (1 + a_p A_past[k] + a_s A_same[k]) / (1 + a_p + a_s)

with A the size of a move in units of a calm step's mean size, |move| /
(sigma_bar sqrt(2/pi)). A_past is an exponential average of |r| over
earlier steps (the proposal's Sum |r_s| e^(-b (t - s))); A_same is the
move the step itself makes before impact: the news being priced draws
traders as it is priced (the mixture of distributions of Clark 1973 and
Tauchen and Pitts 1983). g averages about 1, so attention moves trading
in time, not its level.

Thinning (depth.py, scope "step"): the walk's whole step, news, jumps and
noise, and the wallets' flow meet a book at d = clamp(sigma_bar / sigma,
dmin, 1) of its depth; sigma the recent step sd over window steps, read
before the step moves. A crash shock is not thinned.

run() is selling.run's loop with those three additions and nothing else:
with no excitation and dmin 1 it is selling.run draw for draw (tested).
Pure but for the seeded generator; vectorised over paths.
"""

from __future__ import annotations

import math
from dataclasses import dataclass, field, replace

import numpy as np

from . import selling as se
from . import split as sp

# A supercritical process grows without bound; past this intensity a bin's
# count is drawn at the cap, so a runaway shows as a plateau, not an error.
CAP = 1e9
MEAN_ABS = math.sqrt(2 / math.pi)


# --- the process ------------------------------------------------------------


@dataclass(frozen=True)
class Excite:
    """The branching matrix n (rows the excited type, columns the
    exciting, in the order sell, buy), the decay b per step of the trade
    kernel, the attention weights on past returns (a_p, decaying at
    attention_decay per step) and on the step's own move (a_s), and
    keep_rate."""
    n: tuple = ((0.0, 0.0), (0.0, 0.0))
    decay: float = 0.2
    attention_past: float = 0.0
    attention_same: float = 0.0
    attention_decay: float = 1.0
    keep_rate: bool = True

    @property
    def branching(self) -> float:
        return spectral_radius(self.n)

    @property
    def active(self) -> bool:
        return bool(np.any(np.asarray(self.n) != 0) or self.attention_past != 0 or self.attention_same != 0)


def multiplier(a, heat, mu, keep_rate: bool) -> np.ndarray:
    """lambda / mu per side, (paths, 2): side j's heat (its kernel-weighted
    past trades) excites side i in units of side j's background mu_j, and
    keep_rate leaves side i the background 1 - sum_j n_ij. A side with no
    background excites nothing and leaves nothing out of the others'
    background; its own multiplier is 1."""
    a = np.asarray(a, dtype=float)
    ok = mu > 1e-12
    x = np.where(ok, heat / np.where(ok, mu, 1.0), 0.0)
    bg = 1 - ok.astype(float) @ a.T if keep_rate else 1.0
    return np.where(ok, np.maximum(0.0, bg + x @ a.T), 1.0)


def settled_heat(a, mu, keep_rate: bool) -> np.ndarray:
    """The heat a background mu keeps up in the long run: mu with
    keep_rate, mu (I - n)^-1 1 without."""
    if keep_rate:
        return mu
    a = np.asarray(a, dtype=float)
    return mu * np.linalg.solve(np.eye(len(a)) - a, np.ones(len(a)))


def symmetric(n: float, cross: float = 0.25, decay: float = 0.2, **kw) -> Excite:
    """A branching matrix with branching ratio n: each trade causes n (1 -
    cross) trades of its own side and n cross of the other (the row sums,
    and so the spectral radius, are n)."""
    m = ((n * (1 - cross), n * cross), (n * cross, n * (1 - cross)))
    return Excite(n=m, decay=decay, **kw)


def spectral_radius(a) -> float:
    """The largest |eigenvalue| of a: the expected number of trades one
    trade causes in the long run, the branching ratio."""
    return float(np.max(np.abs(np.linalg.eigvals(np.atleast_2d(np.asarray(a, dtype=float))))))


def stationary(a) -> bool:
    """Whether a Hawkes process with branching matrix a has a stationary
    regime: spectral radius under 1 (each generation of the cascade
    smaller than the last)."""
    return spectral_radius(a) < 1


def mean_rate(mu, a) -> np.ndarray:
    """(I - a)^-1 mu: the stationary mean of each type's count per step,
    mu / (1 - n) in one dimension."""
    a = np.atleast_2d(np.asarray(a, dtype=float))
    return np.linalg.solve(np.eye(len(a)) - a, np.asarray(mu, dtype=float))


def kernel(decay: float, lags) -> np.ndarray:
    """phi(l) = (1 - e^-b) e^(-b (l - 1)) for lags l >= 1, summing to 1."""
    lags = np.asarray(lags, dtype=float)
    return -math.expm1(-decay) * np.exp(-decay * (lags - 1))


def simulate_counts(mu, a, decay: float, steps: int, seed: int, paths: int = 1) -> np.ndarray:
    """A discrete-time Hawkes process: counts N[k] ~ Poisson(mu + G[k]),
    G[k] = e^-b G[k-1] + (1 - e^-b) a N[k-1], one row per path, shape
    (paths, steps, types). The pure process the wallet model approximates,
    for the tests and for the cascade picture."""
    mu = np.asarray(mu, dtype=float)
    a = np.atleast_2d(np.asarray(a, dtype=float))
    rng = np.random.default_rng(seed)
    keep, give = math.exp(-decay), -math.expm1(-decay)
    g = np.zeros((paths, len(mu)))
    out = np.zeros((paths, steps, len(mu)))
    for k in range(steps):
        lam = np.minimum(mu + g, CAP)
        nk = rng.poisson(lam).astype(float)
        out[:, k] = nk
        g = keep * g + give * nk @ a.T
    return out


def cascade(a, decay: float, steps: int, seed: int, paths: int = 1) -> tuple[np.ndarray, np.ndarray]:
    """One trade at step 0 and no background: the cascade it sets off.
    Returns each path's total trades (the first included) and whether it
    still had trades in the last quarter of the steps. Below a branching
    ratio of 1 every cascade dies, with mean size 1 / (1 - n); above it a
    share survives and grows."""
    a = np.atleast_2d(np.asarray(a, dtype=float))
    d = len(a)
    rng = np.random.default_rng(seed)
    keep, give = math.exp(-decay), -math.expm1(-decay)
    nk = np.zeros((paths, d))
    nk[:, 0] = 1.0
    total = nk.sum(axis=1)
    late = np.zeros(paths)
    g = give * nk @ a.T
    for k in range(1, steps):
        nk = rng.poisson(np.minimum(g, CAP)).astype(float)
        s = nk.sum(axis=1)
        total += s
        if k >= 3 * steps // 4:
            late += s
        g = keep * g + give * nk @ a.T
    return total, late > 0


def cascade_paths(a, decay: float, steps: int, seed: int) -> list[list[tuple[int, int, int]]]:
    """One cascade with its family tree, for the picture: per generation
    a list of (step, type, parent index in the previous generation)."""
    a = np.atleast_2d(np.asarray(a, dtype=float))
    rng = np.random.default_rng(seed)
    gens = [[(0, 0, -1)]]
    while gens[-1] and len(gens) < 60:
        nxt = []
        for i, (t, typ, _) in enumerate(gens[-1]):
            for j in range(len(a)):
                for _ in range(rng.poisson(a[j, typ])):
                    # Delay l >= 1 with P(l) = phi(l): a geometric draw.
                    lag = int(rng.geometric(-math.expm1(-decay)))
                    if t + lag < steps:
                        nxt.append((t + lag, j, i))
        gens.append(nxt)
    return [g for g in gens if g]


def estimate(counts, lags: int = 40, background=None) -> np.ndarray:
    """The branching matrix from binned counts (paths, steps, types), by
    Kirchner's (2016) bin-count regression: regress each type's count on
    the last lags counts of every type, each path demeaned (so paths may
    differ in background rate), and sum each pair's lag coefficients. The
    conditional mean of a linear Hawkes process is linear in its past, so
    the regression is consistent as lags grows; the bins must be short
    against the kernel and lags long against it.

    It assumes a constant background. A background that wanders slowly
    (the wallets' scores follow the price) looks to it like excitation and
    reads as branching. background (the same shape as counts) is the
    model's own mu per step, known in a simulation and never in data: the
    counts less it are then regressed on their own lags, which is the
    keep_rate model's conditional mean, N - mu = sum phi D n D^-1 (N - mu)
    with D = diag(mu): at a constant background, n conjugated by the
    rates, whose spectral radius is n's."""
    c = np.asarray(counts, dtype=float)
    if c.ndim == 2:
        c = c[None]
    known = background is not None
    if known:
        b = np.asarray(background, dtype=float)
        c = c - (b[None] if b.ndim == 2 else b)
    d = c.shape[2]
    width = d * lags
    xtx = np.zeros((width, width))
    xty = np.zeros((width, d))
    for path in c:
        win = np.lib.stride_tricks.sliding_window_view(path, lags, axis=0)[:-1]   # (T - lags, d, lags)
        x = win[:, :, ::-1].reshape(len(win), width)                              # type-major, lag 1 first
        y = path[lags:]
        if not known:
            x = x - x.mean(axis=0)
            y = y - y.mean(axis=0)
        xtx += x.T @ x
        xty += x.T @ y
    beta = np.linalg.lstsq(xtx, xty, rcond=None)[0]                               # (width, d)
    return beta.reshape(d, lags, d).sum(axis=1).T                                 # [excited, exciting]


def acf_paths(x, lags) -> np.ndarray:
    """The autocorrelation of each row of x at each lag (paths, lags)."""
    x = np.asarray(x, dtype=float)
    d = x - x.mean(axis=1, keepdims=True)
    den = np.sum(d * d, axis=1)
    out = np.empty((len(x), len(lags)))
    for j, L in enumerate(lags):
        out[:, j] = np.sum(d[:, :-L] * d[:, L:], axis=1) / np.where(den > 0, den, np.nan)
    return out


# --- the wallet model -------------------------------------------------------


@dataclass(frozen=True)
class Thin:
    """depth.Thin for this model: the book's least share dmin (1 is off),
    the recent sd's window in steps, the calm step sd (the walk's when
    None). The whole step thins (depth.py scope "step")."""
    dmin: float = 1.0
    window: float = 1.0
    sigma_bar: float | None = None


@dataclass(frozen=True)
class Model:
    """The walk, the wallets, the selling rule ("today" or "proposed")
    and its numbers, the excitation and the thinning."""
    walk: sp.Split
    world: se.World
    rule: str = "proposed"
    prop: se.Proposed = field(default_factory=se.Proposed)
    excite: Excite = field(default_factory=Excite)
    thin: Thin = field(default_factory=Thin)

    @property
    def sig_bar(self) -> float:
        return sp.step_sd(self.walk) if self.thin.sigma_bar is None else self.thin.sigma_bar


@dataclass
class Run(se.Run):
    """selling.Run and, per step k (the step that moves the price from k
    to k + 1): the book's share d, the walk's move after thinning (and the
    shock), the multipliers on the sell and buy scores, and the wallets
    that sold and bought."""
    share: np.ndarray | None = None
    walk_move: np.ndarray | None = None
    mult_s: np.ndarray | None = None
    mult_b: np.ndarray | None = None
    n_sell: np.ndarray | None = None
    n_buy: np.ndarray | None = None
    mu_s: np.ndarray | None = None
    mu_b: np.ndarray | None = None

    def flow(self, burn: int = 0) -> np.ndarray:
        """Signed flow, ADA bought less sold, per step from burn on."""
        return (self.buy - self.sell)[:, burn:]


def run(model: Model, hours: float = 4.0, paths: int = 100, n_wallets: int = 240, seed: int = 1,
        shock: tuple[float, float] | None = None, kappa: float | None = None) -> Run:
    """Simulate model on paths paths of n_wallets wallets for hours, as
    selling.run does, with the excitation multiplying each wallet's scores
    and the thinned book moving the step. shock (hour, log) moves ln P at
    the first step at or after hour, unthinned. Twins (same seed) share
    every draw."""
    s, world, prop, ex, th = model.walk, model.world, model.prop, model.excite, model.thin
    rule = model.rule
    fb = world.feedback
    dt = s.dt
    kap = s.kappa if kappa is None else kappa
    walk = sp.simulate(replace(s, kappa=0.0), hours, seed, paths)
    ln_f = walk.ln_f
    dx = np.diff(walk.ln_p, axis=1)
    big_k = dx.shape[1]
    shock_step = None if shock is None else int(math.ceil(shock[0] / dt - 1e-9))

    rng = np.random.default_rng([seed, 7919])
    kind, starts = se._kinds_arrays(world, n_wallets)
    ks = world.kinds
    sh = (paths, n_wallets)

    def per_kind(attr):
        return np.array([getattr(ks[i], attr) for i in kind], dtype=float)[None, :]

    hodl = per_kind("hodl").astype(bool)
    budget = per_kind("budget")
    w_buy, w_sell = per_kind("w_buy"), per_kind("w_sell")
    rest = per_kind("idle") * per_kind("w_idle") + per_kind("send") * per_kind("w_send")
    abandon = per_kind("abandon")
    patience = np.empty(sh)
    averse = np.empty(sh)
    for i, k in enumerate(ks):
        cols = kind == i
        patience[:, cols] = se.sample(k.patience, rng, (paths, int(cols.sum())))
        averse[:, cols] = np.clip(se.sample(k.loss_aversion, rng, (paths, int(cols.sum()))), 0, 1)
    imp = se.impatience(patience)
    expo = rng.exponential(1.0, sh)
    k_thr = prop.k_min + prop.k_scale * expo / imp
    d_loss = np.where(hodl & prop.hodl_holds, 0.0, 1 - prop.d_span * averse)
    capable = np.broadcast_to(prop.hodl_panics | ~hodl, sh)
    cdfs = {i: se._wakes_cdf(ks[i].rate * fb.step) for i in range(len(ks))}

    ln_p = np.zeros((paths, big_k + 1))
    mean = np.zeros((paths, big_k + 1))
    sig2 = np.zeros((paths, big_k + 1))
    sd0 = sp.step_sd(s)
    sig2[:, 0] = sd0 ** 2
    floor = prop.sigma_floor * sd0
    lam_sig = -math.expm1(-1.0 / prop.sigma_span)
    alpha = -math.expm1(-fb.step / fb.baseline)
    beta = -math.expm1(-fb.step / fb.average)
    depth = fb.wallet_depth * n_wallets
    tw = int(round(fb.trend_window / fb.step))
    dw = int(round(fb.death_window / fb.step))
    w = prop.window

    # The thinning's recent variance and the excitation's state.
    sig_bar = model.sig_bar
    thin_on = th.dmin < 1
    vol2 = np.full(paths, sig_bar ** 2)
    lam_thin = -math.expm1(-1.0 / th.window)
    a_mat = np.asarray(ex.n, dtype=float)
    keep, give = math.exp(-ex.decay), -math.expm1(-ex.decay)
    h = np.zeros((paths, 2))
    att = np.ones(paths)
    keep_r, give_r = math.exp(-ex.attention_decay), -math.expm1(-ex.attention_decay)
    trade_on = bool(np.any(a_mat != 0))
    unit = sig_bar * MEAN_ABS

    hold = np.broadcast_to(budget, sh).copy()
    basis = np.ones(sh)
    armed = np.ones(sh, dtype=bool)
    last = np.full(sh, -10 ** 9)
    base = np.zeros(paths)
    names = ("buy", "sell", "base", "sales", "panics", "deep", "trig", "held", "impact", "share", "walk_move",
             "mult_s", "mult_b", "n_sell", "n_buy", "mu_s", "mu_b")
    out = {name: np.zeros((paths, big_k)) for name in names}
    counts = np.zeros((paths, len(ks), 4))

    for k in range(big_k):
        u = rng.random((8,) + sh)
        lp = ln_p[:, k][:, None]
        price = np.exp(lp)
        gain = price / basis - 1
        trend = lp - ln_p[:, max(0, k - tw)][:, None]
        dip = lp - mean[:, k][:, None]
        can = hold >= se.MIN_SALE
        b_score = se.buy_score(trend, dip, gain, hodl)
        trig = np.zeros(sh, dtype=bool)
        if rule == "today":
            s_score = se.today_sell(gain, averse, imp, hodl)
            s_score = np.where(hodl & (gain <= -se.LOSS_GAIN), 0.0, s_score)
            p_score = np.zeros(sh)
        else:
            base_s = prop.h0 * se.disposition(gain, prop.g_up, d_loss, prop.width)
            if k >= w:
                r_short = lp - ln_p[:, k - w][:, None]
                sig = np.maximum(np.sqrt(sig2[:, k - w]), floor)[:, None]
                trig = capable & (r_short < -k_thr * sig * math.sqrt(w))
            p_score = np.where(trig & armed, prop.p, 0.0)
            s_score = base_s + p_score
        s_score = np.where(can, s_score, 0.0)
        e_s, e_b = w_sell * s_score, w_buy * b_score
        n = np.empty(sh)
        for i, st in enumerate(starts):
            cols = kind == i
            n[:, cols] = np.searchsorted(cdfs[i], u[0][:, cols], side="right")

        if thin_on:
            with np.errstate(divide="ignore"):
                vol = np.sqrt(vol2)
                d = np.clip(np.where(vol > 0, sig_bar / np.where(vol > 0, vol, 1.0), 1.0), th.dmin, 1.0)
        else:
            d = np.ones(paths)
        move = dx[:, k] / d
        if shock_step is not None and k == shock_step - 1:
            move = move + shock[1]

        m_s = m_b = np.ones(paths)
        # mu: the expected sales and buys at today's scores, given the wakes.
        tot0 = rest + e_s + e_b
        mu = np.stack([np.sum(1 - (1 - e_s / tot0) ** n, axis=1),
                       np.sum(1 - (1 - e_b / tot0) ** n, axis=1)], axis=1)
        if ex.active:
            if trade_on:
                lam = multiplier(a_mat, h, mu, ex.keep_rate)
                m_s, m_b = lam[:, 0], lam[:, 1]
            if ex.attention_past or ex.attention_same:
                a_p, a_s = ex.attention_past, ex.attention_same
                g = (1 + a_p * att + a_s * np.abs(move) / unit) / (1 + a_p + a_s)
                m_s, m_b = m_s * g, m_b * g
            e_s, e_b = e_s * m_s[:, None], e_b * m_b[:, None]
        tot = rest + e_s + e_b
        sold = (n >= 1) & (u[1] < 1 - (1 - e_s / tot) ** n)
        bought = (n >= 1) & (u[2] < 1 - (1 - e_b / tot) ** n)

        if rule == "today":
            frac = se.today_fraction(gain, u[3])
            panic_sale = np.zeros(sh, dtype=bool)
        else:
            panic_sale = sold & (p_score > 0) & (u[5] * s_score < p_score)
            frac = np.where(panic_sale, prop.phi, se.MIN_FRACTION + se.FRAC_SPREAD * u[3])
        amt = np.where(sold, np.minimum(hold, np.maximum(1.0, hold * frac)), 0.0)
        got = np.where(bought, np.maximum(se.MIN_TRADE, budget * (se.BUY_SHARE + se.BUY_SPREAD * u[4])), 0.0)

        woke = (n >= 1) & can
        for j, mask in enumerate((woke & (gain > 0) & sold, woke & (gain > 0) & ~sold,
                                  woke & (gain < 0) & sold, woke & (gain < 0) & ~sold)):
            counts[:, :, j] += np.add.reduceat(mask, starts, axis=1)

        hold = hold - amt
        new = hold + got
        basis = np.where(got > 0, (basis * hold + price * got) / np.maximum(new, 1e-12), basis)
        hold = new

        fall = lp - ln_p[:, max(0, k - dw)][:, None]
        f = np.clip(np.exp(-fb.death_beta * fall), fb.death_min, fb.death_max)
        f = np.where(hodl, f ** fb.death_hodl, f)
        gone = u[6] < -np.expm1(-abandon * fb.step * f)
        sellout = np.where(gone, hold, 0.0)
        hold = np.where(gone, np.broadcast_to(budget, sh), hold)
        basis = np.where(gone, price, basis)

        if rule != "today":
            armed = np.where(panic_sale, False, armed)
            last = np.where(panic_sale, k, last)
            armed = armed | ((k - last >= prop.refractory) & ~trig) | gone
            last = np.where(gone, -10 ** 9, last)

        buys, sells = got.sum(axis=1), (amt + sellout).sum(axis=1)
        q = np.tanh((buys - sells) / (depth * d))
        base = base + alpha * (q - base)
        impact = fb.impact * (q - base)
        pull = kap * (ln_f[:, k] - ln_p[:, k]) * dt
        ln_p[:, k + 1] = ln_p[:, k] + move + pull + impact
        mean[:, k + 1] = mean[:, k] + beta * (ln_p[:, k + 1] - mean[:, k])
        r = ln_p[:, k + 1] - ln_p[:, k]
        sig2[:, k + 1] = sig2[:, k] + lam_sig * (r ** 2 - sig2[:, k])
        vol2 = vol2 + lam_thin * (r * r - vol2)

        ns, nb = sold.sum(axis=1).astype(float), bought.sum(axis=1).astype(float)
        if trade_on:
            h = keep * h + give * np.stack([ns, nb], axis=1)
        if ex.attention_past:
            att = keep_r * att + give_r * np.abs(r) / unit

        out["buy"][:, k], out["sell"][:, k], out["base"][:, k] = buys, sells, base
        out["impact"][:, k] = impact
        out["sales"][:, k] = ns
        out["panics"][:, k] = panic_sale.sum(axis=1)
        out["deep"][:, k] = (sold & ~hodl & (gain < -se.PANIC_GAIN)).sum(axis=1)
        out["trig"][:, k] = trig.sum(axis=1)
        out["held"][:, k] = np.where(capable, hold, 0.0).sum(axis=1) / n_wallets
        out["share"][:, k], out["walk_move"][:, k] = d, move
        out["mult_s"][:, k], out["mult_b"][:, k] = m_s, m_b
        out["n_sell"][:, k], out["n_buy"][:, k] = ns, nb
        out["mu_s"][:, k], out["mu_b"][:, k] = mu[:, 0], mu[:, 1]

    return Run(dt=dt, ln_p=ln_p, ln_f=ln_f, buy=out["buy"], sell=out["sell"], base=out["base"], depth=depth,
               mean=mean, sales=out["sales"], panics=out["panics"], deep=out["deep"], triggered=out["trig"],
               capable_held=out["held"], counts=counts, shock_step=shock_step, kinds=ks, impact=out["impact"],
               n_wallets=n_wallets, wallet_depth=fb.wallet_depth, share=out["share"], walk_move=out["walk_move"],
               mult_s=out["mult_s"], mult_b=out["mult_b"], n_sell=out["n_sell"], n_buy=out["n_buy"],
               mu_s=out["mu_s"], mu_b=out["mu_b"])


def counts_of(rn: Run, burn: int = 0) -> np.ndarray:
    """The run's sales and buys per step as (paths, steps, 2) for
    estimate()."""
    return np.stack([rn.n_sell[:, burn:], rn.n_buy[:, burn:]], axis=2)


def background_of(rn: Run, burn: int = 0) -> np.ndarray:
    """The run's mu per step, the same shape as counts_of."""
    return np.stack([rn.mu_s[:, burn:], rn.mu_b[:, burn:]], axis=2)


# --- the engine's rule ------------------------------------------------------


def driven(walk, ex: Excite, wakes: float, chance, sig_bar: float, background: float, gain_average: float,
           seed: int) -> np.ndarray:
    """The engine's excitation (internal/market/excite.go) driving a
    population that wakes a Poisson number of times a step, wakes on
    average, each wake a sale or a buy with the unexcited chances chance
    (sell, buy) and, excited, with the boosted scores' shares of the draw,
    as agenda.Choose draws: the counts, shape (paths, steps, 2), sales then
    buys, for walk, a depth.Paths whose trades move no price (impact 0).
    It is run()'s excitation with the changes a port must make, as the
    engine makes them:

    - mu is not summed before the wallets choose: the engine's wallets
      choose one at a time as they wake. Each decision reports its chance
      to sell and to buy at unexcited scores, and mu is the moving average
      of the steps' sums over background steps, a step behind, normalised
      by the weight it has gathered. An average of the counts instead would
      lag the background the scores carry, and the multiplier would then
      scale the excitation by the background over its average: a quarter
      over, and a branching ratio of 0.8 is supercritical.
    - the start: before any step the multiplier is 1, and the first step
      sets the heat to what its background keeps up in the long run
      (settled_heat), as if the process had run before the run.
    - with keep_rate the attention's g is divided by its moving average
      over gain_average steps. run() multiplies the excitation by g as
      well as the background, so an average g above 1 (a thinning book
      makes moves larger than the calm unit) multiplies the branching
      ratio: at 0.8 the average 1.1 of this walk makes it 0.88 and nearly
      triples the rate, where run()'s wallets, which trade at most once a
      step, saturate and hold it to a third more.

    The step's own move is the walk's thinned move (ln P's step less the
    pull and the impact), its return ln P's step."""
    lp = np.asarray(walk.ln_p)
    r = np.diff(lp, axis=1)
    move = r - walk.pull[:, 1:] - walk.impact[:, 1:]
    paths, steps = r.shape
    rng = np.random.default_rng([seed, 4241])
    a = np.asarray(ex.n, dtype=float)
    trade = bool(np.any(a != 0))
    keep, give = math.exp(-ex.decay), -math.expm1(-ex.decay)
    keep_a, give_a = math.exp(-ex.attention_decay), -math.expm1(-ex.attention_decay)
    avg, gain_avg = -math.expm1(-1.0 / background), -math.expm1(-1.0 / gain_average)
    unit = sig_bar * MEAN_ABS
    p_s, p_b = chance
    heat, mean = np.zeros((paths, 2)), np.zeros((paths, 2))
    weight = 0.0
    att, gain, gain_w = np.ones(paths), np.zeros(paths), 0.0
    out = np.zeros((paths, steps, 2))
    for k in range(steps):
        m = np.ones((paths, 2))
        seen = weight > 0
        if trade and seen:
            m = multiplier(a, heat, mean / weight, ex.keep_rate)
        g = np.ones(paths)
        if (ex.attention_past or ex.attention_same) and unit > 0:
            ap, a_s = ex.attention_past, ex.attention_same
            g = (1 + ap * att + a_s * np.abs(move[:, k]) / unit) / (1 + ap + a_s)
        norm = gain / gain_w if ex.keep_rate and gain_w > 0 else 1.0
        m = m * (g / norm)[:, None]
        woke = rng.poisson(wakes, paths)
        s, b = p_s * m[:, 0], p_b * m[:, 1]
        total = s + b + 1 - p_s - p_b
        sold = rng.binomial(woke, s / total)
        bought = rng.binomial(woke - sold, np.where(total > s, b / np.maximum(total - s, 1e-300), 0.0))
        c = np.stack([sold, bought], axis=1).astype(float)
        out[:, k] = c
        if ex.attention_past and unit > 0:
            att = keep_a * att + give_a * np.abs(r[:, k]) / unit
        gain, gain_w = gain + gain_avg * (g - gain), gain_w + gain_avg * (1 - gain_w)
        if trade:
            mean = mean + avg * (woke[:, None] * np.array([p_s, p_b]) - mean)
            weight = weight + avg * (1 - weight)
            if not seen:
                heat = settled_heat(a, mean / weight, ex.keep_rate)
            else:
                heat = keep * heat + give * c
    return out


# --- calibration ------------------------------------------------------------


def scaled(model: Model, c: float) -> Model:
    """model with the walk's news, noise, jumps and regime drift times c
    (and a given sigma_bar too), as depth.scaled does."""
    w = model.walk
    walk = replace(w, news=w.news * c, noise=w.noise * c, jump_sd=w.jump_sd * c, jump_mean=w.jump_mean * c,
                   drift=w.drift * c)
    th = model.thin if model.thin.sigma_bar is None else replace(model.thin, sigma_bar=model.thin.sigma_bar * c)
    return replace(model, walk=walk, thin=th)


def calm_scale(model: Model, target_sd: float, hours: float = 3.0, paths: int = 100, n_wallets: int = 240,
               seed: int = 99, burn: int = 360, rounds: int = 2) -> float:
    """The factor c on the walk that gives the model's step returns the sd
    target_sd, by rounds of seeded Monte Carlo (depth.calm_scale for this
    model)."""
    c = 1.0
    for _ in range(rounds):
        r, _ = run(scaled(model, c), hours, paths, n_wallets, seed).returns(burn)
        c *= target_sd / float(np.std(r))
    return c
