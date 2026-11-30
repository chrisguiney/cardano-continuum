"""The wallets' selling rule, today's and a proposed one, in a small
vectorised agent-based model on the news/noise walk.

The engine now runs the proposed rule, with hodl wallets on the same
disposition curve (hodl_holds False) and no hodl panic
(tests/test_selling.py test_go_port_takes_the_proposed_numbers); "today"
below is the rule it replaced, kept as the comparison.

Today (internal/agenda/trade.go `sell`, :104) a non-hodl wallet under water
past LossGain scores a sale

    panicScore * averse * impatience * (-gain / LossGain)

linear in the loss with no cap, and a sale past -panicGain sells 50-100%
of the balance (internal/engine/internal/intent/choose.go, :269), so the
deeper the price falls the harder it sells. The proposal replaces that
with two documented retail behaviours:

    sell score = h0 D(gain) + panic term
    D(gain)    = 1 + g_up gain                          gain >= 0
               = d_i + (1 - d_i) exp(gain / width)      gain < 0
    panic term = p if r_short < -k_i sigma sqrt(w), armed, else 0

D is the disposition effect (Shefrin and Statman 1985; Odean 1998): gains
are realised more readily than losses, and the loss side settles at d_i
however deep the loss. The panic is a threshold model (Granovetter 1978):
wallet i panics when the last w steps fell by more than k_i of their
recent sd, sells a fraction phi, and re-arms only after a refractory time
and once its trigger has cleared, so it panics once per episode.

The model keeps the engine's buy side (trade.go `trade`, :77), sale and buy
sizes, abandonment with its sell-out (internal/market/path.go `Death`,
:105; internal/engine/intents.go `sellOut`, :87) and the price's impact
step (internal/market/price.go `next`, :207), with the exogenous walk of
split.simulate. It leaves out the households (DCA, forced sales), dormancy,
births by trend, exchange floats running dry, the wallets' currencies and
settlement delay; each is named where it would enter. Pure functions but
for from_m1, which reads profiles/m1.yaml; the only randomness is seeded.
"""

from __future__ import annotations

import math
import os
import re
from dataclasses import dataclass, replace

import numpy as np

from . import split as sp

# internal/agenda/trade.go :50-62
BUY_SCORE = 0.02
SELL_SCORE = 0.01
TREND_GAIN = 3.0
TREND_FLOOR = 0.25
TREND_CEIL = 4.0
TAKE_GAIN = 0.15
TAKE_SCORE = 0.02
LOSS_GAIN = 0.1
PANIC_SCORE = 0.2
PATIENCE_SCALE = 3.0
BUY_MAX = BUY_SCORE * TREND_CEIL

# internal/engine/internal/intent/choose.go :222-227 and :706-707: buy
# 2-10% of the budget, at least MinTrade; sell 5-30% of the balance, or
# 50-100% past -panicGain.
MIN_TRADE = 5.0
BUY_SHARE, BUY_SPREAD = 0.02, 0.08
PANIC_GAIN, PANIC_SHARE = 0.1, 0.5
MIN_FRACTION, FRAC_SPREAD = 0.05, 0.25
# A sale needs a payment floor (build.MinPayment, about 1 ADA) and the
# fee headroom: below 2 ADA a wallet has nothing to sell.
MIN_SALE = 2.0

# The idle and send scores each agenda puts beside its trades:
# internal/agenda/hodl.go :12-15, profit.go :16-18.
AGENDA_SCORES = {"hodl": (1.0, 0.02), "profit": (0.5, 0.1)}

# A fall has stopped once the difference never again goes more than
# STOP_TOL below its value: one step's largest impact (0.02) is the scale of
# a single step of order flow, so a new low by less than that is the flow's
# noise, not a fall. STOP_STEPS (ten profile days) is the bound the tests
# and the notebook hold every seed to.
STOP_TOL = 0.02
STOP_STEPS = 10


@dataclass(frozen=True)
class Feedback:
    """The price's impact step (internal/market/price.go `next`) and the
    windows the agendas read, from profiles/m1.yaml markets."""
    impact: float = 0.02
    baseline: float = 3600.0
    average: float = 7200.0
    wallet_depth: float = 40.0
    trend_window: float = 300.0
    death_window: float = 1800.0
    death_beta: float = 3.0
    death_min: float = 0.5
    death_max: float = 4.0
    death_hodl: float = 0.5
    step: float = 10.0


@dataclass(frozen=True)
class Kind:
    """A wallet profile as the model needs it: its agenda (hodl or not),
    budget in ADA (a wallet starts with it, internal/engine/internal/cohort
    market.go :171), wakes per second (the sum of rates.base), abandon
    hazard per second, the idle and send scores of its agenda, its intent
    weights, and its trait distributions as profile strings."""
    name: str
    hodl: bool
    budget: float
    rate: float
    abandon: float
    idle: float
    send: float
    w_idle: float
    w_send: float
    w_buy: float
    w_sell: float
    patience: str
    loss_aversion: str
    share: float


@dataclass(frozen=True)
class World:
    kinds: tuple
    feedback: Feedback


@dataclass(frozen=True)
class Proposed:
    """The proposed rule's numbers. h0 is the base sale score (today's
    `sellScore`); g_up the disposition slope on gains; d_i = 1 - d_span *
    loss aversion the loss level, reached over width of loss; the panic
    threshold k_i = k_min + k_scale * E_i / impatience_i, E_i standard
    exponential, in sd of the w-step return, with the recent sd an
    exponential average over sigma_span steps floored at sigma_floor times
    the walk's step sd; p the panic score, phi the share a panic sells,
    refractory the steps before a wallet can panic again. hodl_panics lets
    hodl wallets panic too. hodl_holds keeps a hodl wallet's "holds for the
    recovery": its loss level is d_i = 0, so it sells less the deeper under
    water it is; without it a hodl wallet takes d_i like any other."""
    h0: float = 0.01
    g_up: float = 0.5
    d_span: float = 0.7
    width: float = 0.05
    k_min: float = 2.0
    k_scale: float = 3.0
    window: int = 3
    sigma_span: float = 30.0
    sigma_floor: float = 0.5
    p: float = 2.0
    phi: float = 0.5
    refractory: int = 60
    hodl_panics: bool = False
    hodl_holds: bool = True


# --- the profile ----------------------------------------------------------


def _profiles_path() -> str:
    here = os.path.dirname(os.path.abspath(__file__))
    root = os.environ.get("CONTINUUM_PROFILES") or os.path.join(here, "..", "..", "profiles")
    return os.path.join(root, "m1.yaml")


def from_m1(path: str | None = None) -> World:
    """The m1 profile's wallet kinds and the market feedback. Profiles with
    no weight split the population evenly (internal/profile/profile.go
    `Weight`)."""
    import yaml

    with open(path or _profiles_path()) as f:
        doc = yaml.safe_load(f)
    kinds = []
    ws = [p for p in doc["profiles"] if p.get("kind") == "wallet"]
    for p in ws:
        idle, send = AGENDA_SCORES[p["agenda"]]
        w = p.get("weights") or {}
        t = p.get("traits") or {}
        kinds.append(Kind(
            name=p["name"], hodl=p["agenda"] == "hodl", budget=p["budget"] / 1e6,
            rate=float(sum(p["rates"]["base"].values())), abandon=float(p["hazards"].get("abandon", 0)),
            idle=idle, send=send, w_idle=float(w.get("idle", 1)), w_send=float(w.get("send", 1)),
            w_buy=float(w.get("buy_ada", 1)), w_sell=float(w.get("sell_ada", 1)),
            patience=t.get("patience", "const(0)"), loss_aversion=t.get("loss_aversion", "const(0.5)"),
            share=float(p.get("weight", 0) or 1)))
    total = sum(k.share for k in kinds)
    kinds = tuple(replace(k, share=k.share / total) for k in kinds)
    m = doc["markets"]
    a, d = m["ada"], m["deaths"]
    # The engine's closed market has no baseline; this model is of the
    # open rule, so it keeps the open rule's when the profile has none.
    fb = Feedback(impact=a["impact"], baseline=a.get("baseline", Feedback.baseline), average=a["average"],
                  wallet_depth=a["wallet_depth"],
                  trend_window=m["births"]["window"], death_window=d["window"], death_beta=d["beta"],
                  death_min=d["min"], death_max=d["max"], death_hodl=d["hodl"], step=m["step"])
    return World(kinds=kinds, feedback=fb)


def sample(dist: str, rng: np.random.Generator, size) -> np.ndarray:
    """Draws of a profile distribution string: const, lognormal, beta,
    uniform."""
    m = re.fullmatch(r"\s*(\w+)\(([^)]*)\)\s*", dist)
    name, args = m.group(1), [float(x) for x in m.group(2).split(",")]
    if name == "const":
        return np.full(size, args[0])
    if name == "lognormal":
        return rng.lognormal(args[0], args[1], size)
    if name == "beta":
        return rng.beta(args[0], args[1], size)
    if name == "uniform":
        return rng.uniform(args[0], args[1], size)
    raise ValueError("unsupported distribution " + dist)


# --- today's rule -----------------------------------------------------------


def impatience(patience):
    """patienceScale / (patienceScale + patience): 1 for no patience, a
    half at patience 3."""
    return PATIENCE_SCALE / (PATIENCE_SCALE + np.maximum(0, patience))


def today_sell(gain, averse, imp, hodl):
    """trade.go `sell`: profit taking past takeGain, the standing score
    between -LossGain and takeGain, and past -LossGain nothing for a hodl
    wallet and the uncapped panic score for any other."""
    gain = np.asarray(gain, dtype=float)
    averse = np.clip(averse, 0, 1)
    deep = PANIC_SCORE * averse * imp * -gain / LOSS_GAIN
    out = np.where(gain >= TAKE_GAIN, TAKE_SCORE * (1 + gain),
                   np.where(gain > -LOSS_GAIN, SELL_SCORE, np.where(hodl, 0.0, deep)))
    return out


def today_fraction(gain, u):
    """The share of the balance a sale pays (choose.go `prepareTrade`):
    50-100% past -panicGain, else 5-30%."""
    gain = np.asarray(gain, dtype=float)
    return np.where(gain < -PANIC_GAIN, PANIC_SHARE + (1 - PANIC_SHARE) * u, MIN_FRACTION + FRAC_SPREAD * u)


def buy_score(trend, dip, gain, hodl):
    """trade.go `trade`: a trader buys at exp(trendGain trend), a hodl
    wallet at exp(-trendGain dip), or under water at exp(-trendGain gain)
    when that is more, all clamped to trendFloor..trendCeil (the dip
    buying only to the ceiling)."""
    tr = np.clip(np.exp(TREND_GAIN * trend), TREND_FLOOR, TREND_CEIL)
    hd = np.clip(np.exp(-TREND_GAIN * dip), TREND_FLOOR, TREND_CEIL)
    under = np.minimum(TREND_CEIL, np.exp(-TREND_GAIN * gain))
    hd = np.where((gain < 0) & (under > hd), under, hd)
    return BUY_SCORE * np.where(hodl, hd, tr)


# --- the proposed rule ------------------------------------------------------


def disposition(gain, g_up, d_loss, width):
    """D(gain): 1 + g_up gain on gains; on losses it falls from 1 to d_loss
    as exp(gain / width), so it is continuous at zero and flat for a deep
    loss: no step, and no more selling the deeper the loss."""
    gain = np.asarray(gain, dtype=float)
    up = 1 + g_up * np.maximum(gain, 0)
    down = d_loss + (1 - d_loss) * np.exp(np.minimum(gain, 0) / width)
    return np.where(gain >= 0, up, down)


def _kinds_arrays(world: World, n: int):
    counts = [int(round(k.share * n)) for k in world.kinds]
    counts[-1] = n - sum(counts[:-1])
    idx = np.repeat(np.arange(len(world.kinds)), counts)
    return idx, np.cumsum([0] + counts)[:-1]


def mean_impatience(world: World, panic_capable, draws: int = 200_000, seed: int = 0) -> float:
    """E[impatience] over the panic-capable kinds, by share, from a seeded
    sample of their patience."""
    rng = np.random.default_rng(seed)
    num = den = 0.0
    for k in world.kinds:
        if not panic_capable(k):
            continue
        num += k.share * float(np.mean(impatience(sample(k.patience, rng, draws))))
        den += k.share
    return num / den if den else 0.0


def _capable(p: Proposed):
    return lambda k: p.hodl_panics or not k.hodl


def loop_gain(p: Proposed, world: World, s: sp.Split) -> float:
    """An upper bound on the panic loop's gain. A fall that deepens the
    w-step return by delta lowers every armed wallet's z by delta / (sigma
    sqrt(w)), pushing a share rho(z) delta / (sigma sqrt(w)) of the
    panic-capable wallets past their thresholds; each sells phi of its
    holding, which against the book moves the price by at most impact
    times the sale over the depth (tanh' <= 1, the baseline only takes
    from it). So the second-round fall is at most L delta with

        L = impact phi s hbar rho_max / (wallet_depth sigma_floor sqrt(w))

    s the panic-capable share, hbar their mean budget, rho_max the
    threshold density's largest value (at k_min: the mixture of
    exponentials falls from there, so rho_max = E[impatience] / k_scale)
    and sigma_floor the smallest recent sd the trigger reads. L < 1 means
    each round is smaller than the last, so the cascade converges; a point
    mass of thresholds (k_scale 0) has infinite density and no such bound:
    the Granovetter avalanche."""
    cap = _capable(p)
    share = sum(k.share for k in world.kinds if cap(k))
    if share == 0:
        return 0.0
    if p.k_scale <= 0:
        return math.inf
    hbar = sum(k.share * k.budget for k in world.kinds if cap(k)) / share
    rho = mean_impatience(world, cap) / p.k_scale
    sig = p.sigma_floor * sp.step_sd(s) * math.sqrt(p.window)
    fb = world.feedback
    return fb.impact * p.phi * share * hbar * rho / (fb.wallet_depth * sig)


def cascade_bound(p: Proposed, world: World, s: sp.Split, held=None) -> float:
    """The most the panic can add to a fall over an episode: every
    panic-capable wallet sells phi of what it holds once, which moves log
    price by at most impact phi held / depth, held the ADA they hold per
    wallet of the population (by default their budgets' share)."""
    if held is None:
        cap = _capable(p)
        held = sum(k.share * k.budget for k in world.kinds if cap(k))
    return world.feedback.impact * p.phi * np.asarray(held) / world.feedback.wallet_depth


# --- the model --------------------------------------------------------------


@dataclass
class Run:
    """A run of S paths of N wallets over K steps: log price and
    fundamental (K+1), per step the ADA bought and sold, the baseline in
    depths, the depth, the moving average of log price (K+1), the sales,
    panic sales (proposed) and deep-loss sales (today, past -panicGain), the
    triggered wallets, the ADA the panic-capable wallets hold per wallet of
    the population, the log move each step's flow made (impact), and Odean's counts (S, kinds, 4: realised gains, paper
    gains, realised losses, paper losses). record adds per-wallet trigger,
    panic-sale and abandonment arrays (S, K, N)."""
    dt: float
    ln_p: np.ndarray
    ln_f: np.ndarray
    buy: np.ndarray
    sell: np.ndarray
    base: np.ndarray
    depth: float
    mean: np.ndarray
    sales: np.ndarray
    panics: np.ndarray
    deep: np.ndarray
    triggered: np.ndarray
    capable_held: np.ndarray
    counts: np.ndarray
    shock_step: int | None
    kinds: tuple
    impact: np.ndarray | None = None
    n_wallets: int = 0
    wallet_depth: float = 40.0
    trigger: np.ndarray | None = None
    panic_sale: np.ndarray | None = None
    gone: np.ndarray | None = None

    @property
    def t(self) -> np.ndarray:
        return np.arange(self.ln_p.shape[1]) * self.dt

    def returns(self, burn: int = 0) -> tuple[np.ndarray, np.ndarray]:
        """Step log returns and the ADA traded over each return's interval,
        as market.engine.step_returns aligns them: the flow of step k moves
        step k+1, so return k+1 pairs with step k's flow."""
        r = np.diff(self.ln_p, axis=1)
        return r[:, burn:], (self.buy + self.sell)[:, burn:]

    def reaction(self, burn: int = 0) -> tuple[np.ndarray, np.ndarray]:
        """Return k (the move into step k) paired with step k's flow, the
        trades that react to it."""
        r = np.diff(self.ln_p, axis=1)
        v = self.buy + self.sell
        return r[:, burn:-1], v[:, burn + 1:]


def _wakes_cdf(lam: float, nmax: int = 60) -> np.ndarray:
    k = np.arange(nmax + 1)
    logp = -lam + k * math.log(lam) - np.array([math.lgamma(x + 1) for x in k]) if lam > 0 else None
    if logp is None:
        return np.ones(nmax + 1)
    c = np.cumsum(np.exp(logp))
    c[-1] = 1.0
    return c


def run(s: sp.Split, world: World, rule: str, prop: Proposed | None = None, hours: float = 4.0,
        paths: int = 100, n_wallets: int = 240, seed: int = 1, shock: tuple[float, float] | None = None,
        ramp: tuple[float, float, float] | None = None, kappa: float | None = None, panic: bool = True, abandon_sells: bool = True,
        record: bool = False) -> Run:
    """Simulate rule ("today" or "proposed") on paths paths of n_wallets
    wallets. The walk is split.simulate's with the pull taken out and put
    back here, so the impact feeds the gap the pull closes; kappa replaces
    the split's pull. ramp (hour, log, hours) spreads a fall of the price
    over hours instead. A shocked run and its plain twin (same seed) share
    every draw, the walk's and the wallets'. panic=False takes out the
    rule's loss response: the proposed panic term, or today's uncapped loss
    score and its 50-100% sale size (a non-hodl wallet past -LossGain then
    sells as one just under water). Each step every wallet wakes a
    Poisson number of times at its rate; it buys at most once and sells at
    most once a step, each with the chance that one of its wakes chose it
    (internal/agenda/agenda.go `Choose`: score times weight over the sum).
    A buy moves the basis at once (the engine waits K blocks); an
    abandoning wallet sells out and its slot restarts with its budget at
    the current price, as a newborn wallet does (births balance deaths)."""
    prop = prop or Proposed()
    fb = world.feedback
    dt = s.dt
    kap = s.kappa if kappa is None else kappa
    walk = sp.simulate(replace(s, kappa=0.0), hours, seed, paths, shock=shock)
    x, ln_f = walk.ln_p, walk.ln_f
    dx = np.diff(x, axis=1)
    big_k = dx.shape[1]
    shock_step = None if shock is None else int(math.ceil(shock[0] / dt - 1e-9))
    if ramp is not None:
        # A slow fall: log spread evenly over hours, on the price alone.
        at, n_r = int(math.ceil(ramp[0] / dt - 1e-9)), max(1, int(round(ramp[2] / dt)))
        dx[:, at - 1:at - 1 + n_r] += ramp[1] / n_r
        shock_step = at

    rng = np.random.default_rng([seed, 7919])
    kind, starts = _kinds_arrays(world, n_wallets)
    ks = world.kinds
    sh = (paths, n_wallets)

    def per_kind(attr):
        return np.array([getattr(ks[i], attr) for i in kind], dtype=float)[None, :]

    hodl = per_kind("hodl").astype(bool)
    budget, lam = per_kind("budget"), per_kind("rate") * fb.step
    w_buy, w_sell = per_kind("w_buy"), per_kind("w_sell")
    rest = per_kind("idle") * per_kind("w_idle") + per_kind("send") * per_kind("w_send")
    abandon = per_kind("abandon")
    patience = np.empty(sh)
    averse = np.empty(sh)
    for i, k in enumerate(ks):
        cols = kind == i
        patience[:, cols] = sample(k.patience, rng, (paths, int(cols.sum())))
        averse[:, cols] = np.clip(sample(k.loss_aversion, rng, (paths, int(cols.sum()))), 0, 1)
    imp = impatience(patience)
    expo = rng.exponential(1.0, sh)
    k_thr = prop.k_min + prop.k_scale * expo / imp
    d_loss = np.where(hodl & prop.hodl_holds, 0.0, 1 - prop.d_span * averse)
    capable = np.broadcast_to(prop.hodl_panics | ~hodl, sh)
    cdfs = {i: _wakes_cdf(ks[i].rate * fb.step) for i in range(len(ks))}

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

    hold = np.broadcast_to(budget, sh).copy()
    basis = np.ones(sh)
    armed = np.ones(sh, dtype=bool)
    last = np.full(sh, -10 ** 9)
    base = np.zeros(paths)
    out = {name: np.zeros((paths, big_k)) for name in ("buy", "sell", "base", "sales", "panics", "deep", "trig", "held", "impact")}
    counts = np.zeros((paths, len(ks), 4))
    rec_t = np.zeros((paths, big_k, n_wallets), dtype=bool) if record else None
    rec_p = np.zeros((paths, big_k, n_wallets), dtype=bool) if record else None
    rec_g = np.zeros((paths, big_k, n_wallets), dtype=bool) if record else None

    for k in range(big_k):
        u = rng.random((8,) + sh)
        lp = ln_p[:, k][:, None]
        price = np.exp(lp)
        gain = price / basis - 1
        trend = lp - ln_p[:, max(0, k - tw)][:, None]
        dip = lp - mean[:, k][:, None]
        can = hold >= MIN_SALE
        b_score = buy_score(trend, dip, gain, hodl)
        trig = np.zeros(sh, dtype=bool)
        if rule == "today":
            # panic=False takes today's loss term out: past -LossGain a
            # non-hodl wallet sells at the standing score and size.
            s_score = today_sell(gain if panic else np.maximum(gain, -LOSS_GAIN / 2), averse, imp, hodl)
            s_score = np.where(hodl & (gain <= -LOSS_GAIN), 0.0, s_score)
            p_score = np.zeros(sh)
        else:
            base_s = prop.h0 * disposition(gain, prop.g_up, d_loss, prop.width)
            if panic and k >= w:
                r_short = lp - ln_p[:, k - w][:, None]
                sig = np.maximum(np.sqrt(sig2[:, k - w]), floor)[:, None]
                trig = capable & (r_short < -k_thr * sig * math.sqrt(w))
            p_score = np.where(trig & armed, prop.p, 0.0)
            s_score = base_s + p_score
        s_score = np.where(can, s_score, 0.0)
        e_s, e_b = w_sell * s_score, w_buy * b_score
        tot = rest + e_s + e_b
        n = np.empty(sh)
        for i, st in enumerate(starts):
            cols = kind == i
            n[:, cols] = np.searchsorted(cdfs[i], u[0][:, cols], side="right")
        sold = (n >= 1) & (u[1] < 1 - (1 - e_s / tot) ** n)
        bought = (n >= 1) & (u[2] < 1 - (1 - e_b / tot) ** n)

        if rule == "today":
            frac = today_fraction(gain if panic else np.maximum(gain, -LOSS_GAIN / 2), u[3])
            panic_sale = np.zeros(sh, dtype=bool)
        else:
            panic_sale = sold & (p_score > 0) & (u[5] * s_score < p_score)
            frac = np.where(panic_sale, prop.phi, MIN_FRACTION + FRAC_SPREAD * u[3])
        amt = np.where(sold, np.minimum(hold, np.maximum(1.0, hold * frac)), 0.0)
        got = np.where(bought, np.maximum(MIN_TRADE, budget * (BUY_SHARE + BUY_SPREAD * u[4])), 0.0)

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
        sellout = np.where(gone & abandon_sells, hold, 0.0)
        hold = np.where(gone, np.broadcast_to(budget, sh), hold)
        basis = np.where(gone, price, basis)

        if rule != "today":
            armed = np.where(panic_sale, False, armed)
            last = np.where(panic_sale, k, last)
            armed = armed | ((k - last >= prop.refractory) & ~trig) | gone
            last = np.where(gone, -10 ** 9, last)

        buys, sells = got.sum(axis=1), (amt + sellout).sum(axis=1)
        q = np.tanh((buys - sells) / depth)
        base = base + alpha * (q - base)
        impact = fb.impact * (q - base)
        pull = kap * (ln_f[:, k] - ln_p[:, k]) * dt
        ln_p[:, k + 1] = ln_p[:, k] + dx[:, k] + pull + impact
        mean[:, k + 1] = mean[:, k] + beta * (ln_p[:, k + 1] - mean[:, k])
        r = ln_p[:, k + 1] - ln_p[:, k]
        sig2[:, k + 1] = sig2[:, k] + lam_sig * (r ** 2 - sig2[:, k])

        out["buy"][:, k], out["sell"][:, k], out["base"][:, k] = buys, sells, base
        out["impact"][:, k] = impact
        out["sales"][:, k] = sold.sum(axis=1)
        out["panics"][:, k] = panic_sale.sum(axis=1)
        out["deep"][:, k] = (sold & ~hodl & (gain < -PANIC_GAIN)).sum(axis=1)
        out["trig"][:, k] = trig.sum(axis=1)
        out["held"][:, k] = np.where(capable, hold, 0.0).sum(axis=1) / n_wallets
        if record:
            rec_t[:, k], rec_p[:, k], rec_g[:, k] = trig, panic_sale, gone

    return Run(dt=dt, ln_p=ln_p, ln_f=ln_f, buy=out["buy"], sell=out["sell"], base=out["base"], depth=depth,
               mean=mean, sales=out["sales"], panics=out["panics"], deep=out["deep"], triggered=out["trig"],
               capable_held=out["held"], counts=counts, shock_step=shock_step, kinds=ks,
               impact=out["impact"], n_wallets=n_wallets, wallet_depth=fb.wallet_depth, trigger=rec_t, panic_sale=rec_p, gone=rec_g)


# --- measures ---------------------------------------------------------------


def odean(counts) -> tuple[float, float, float]:
    """Odean's (1998) proportions over the counts' last axis (realised
    gains, paper gains, realised losses, paper losses): PGR = RG / (RG +
    PG), PLR = RL / (RL + PL), and PGR / PLR."""
    c = np.asarray(counts, dtype=float).reshape(-1, 4).sum(axis=0)
    pgr = c[0] / (c[0] + c[1]) if c[0] + c[1] else math.nan
    plr = c[2] / (c[2] + c[3]) if c[2] + c[3] else math.nan
    return float(pgr), float(plr), float(pgr / plr) if plr else math.inf


def stop_steps(d, tol: float = STOP_TOL) -> np.ndarray:
    """Per row of d (a twin difference from the crash on), the first step
    after which d never again falls more than tol below its value there:
    where the fall stops."""
    d = np.atleast_2d(np.asarray(d, dtype=float))
    after = np.full_like(d, np.inf)
    after[:, :-1] = np.minimum.accumulate(d[:, ::-1], axis=1)[:, ::-1][:, 1:]
    ok = after > d - tol
    return ok.argmax(axis=1)


def dip_slope(rn: Run, burn: int = 0) -> np.ndarray:
    """Per path, the dip slope of price_lib.fit_flow: step k's excess flow
    (net ADA less the baseline's) regressed on step k's log gap below and
    above its moving average; the coefficient on the gap below, in ADA a
    step per unit of log gap per wallet. Positive leans against a fall."""
    n = rn.n_wallets
    out = np.empty(rn.ln_p.shape[0])
    for i in range(len(out)):
        y = ((rn.buy[i] - rn.sell[i]) - rn.base[i] * rn.depth)[burn:]
        gap = (rn.ln_p[i, :-1] - rn.mean[i, :-1])[burn:]
        x = np.column_stack([np.ones_like(gap), np.maximum(0, -gap), np.maximum(0, gap)])
        coef, *_ = np.linalg.lstsq(x, y, rcond=None)
        out[i] = coef[1] / n
    return out


def mean_ci(x, z: float = 1.96) -> tuple[float, float, float]:
    """Mean and its normal 95% interval over seeds."""
    x = np.asarray(x, dtype=float)
    x = x[np.isfinite(x)]
    m, se = float(x.mean()), float(x.std(ddof=1) / math.sqrt(len(x)))
    return m, m - z * se, m + z * se
