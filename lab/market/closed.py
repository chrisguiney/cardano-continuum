"""The closed market: a supply of ADA, unfilled demand counted, floats
restocked. The mean field closed.ipynb tests, beside today's open market
in the same API.

Today (rule "open", internal/market/price.go) the price hears only the
flow that fills, the floats only drain (a fake run has no faucet), a dry
venue refuses a buy before the price sees it, and the price moves on the
saturated filled flow less its moving average, the baseline, which exists
to stop the standing net buy from ratcheting the price up.

The closed market (rule "closed") is a dealer market: the price moves on
excess demand (Beja and Goldman 1980; Day and Huang 1990; Farmer and Joshi
2002) and each venue keeps an inventory it restocks toward a target (Ho and
Stoll 1981; Avellaneda and Stoikov 2008). Per step of dt hours, with N
active wallets, d = wallet_depth N the book's depth and u = ln P - ln P0:

    want_buy  = (fiat P0/P + buy) wallet_depth N           buys, wanted
    want_sell = (sell + forced P0/P) wallet_depth N        sales, wanted
    S         = s0 wallet_depth N exp(eta (ln P - ln ref))  standing supply
    restock_v = S w_v + rho dt (I* - I_v)                  per venue
    n'        = n + g ((want_buy - want_sell) / d - n)       wanted net, averaged
                (n = S / d before the first step)
    e         = n' - S / d                                 excess demand
    ln P'     = ln P + news + noise + kappa (ln F - ln P) dt + impact tanh(e)

fiat and forced are sized in fiat (a household tranche, a forced sale to
raise a sum: household.Lovelace(cents, price)), buy and sell in ADA, all
in depths at the start price P0. ref is the price's own slow moving
average (anchor "mean", price.go's Mean), or the fundamental (anchor
"fund"). s0 defaults to the value that makes the start the resting point.
A buy a venue cannot pay is refused, as on chain, but still counts in e.
The rho term only moves ADA in and out of the floats: it is not in e.
g = 1 - exp(-step / smooth) averages the wanted net flow over smooth
seconds before tanh saturates the excess (internal/market/price.go): with
lumpy flow the price then rests where the mean wanted flow meets the
supply. smooth 0 (the default here) hears each step alone. The average
starts where it cancels the first step's supply, so a start at rest stays
there instead of dipping while the average fills.

w_v is 1/V (split "equal"), or venue v's share of the step's wanted buys
(split "wanted", internal/engine/internal/restock Shares, which tallies a
restock interval rather than a step). buy_shares and sell_shares set each
venue's share of the wanted buys and sales (equal when None), so a market
whose buyers favour some venues can be represented.

Flow noise: each venue's wanted buys and sales are their means times
independent mean-one lognormal draws, scaled so the net flow's sd per step
is Flow.sd depths of the whole book (0.158 on the committed sweep:
impact_sd / impact). The draws do not depend on the price, so a shocked
run and its plain twin share every draw.

Pure but for the seeded generator. Vectorised over paths.
"""

from __future__ import annotations

import math
from dataclasses import dataclass, replace

import numpy as np

from . import split as sp


@dataclass(frozen=True)
class Flow:
    """Wanted flow per active wallet per step, in depths (wallet_depth
    ADA) at the start price: buys sized in fiat, buys sized in ADA, sales
    sized in ADA, forced sales sized in fiat, and the sd of a step's net
    flow in depths of the whole book."""
    fiat: float
    buy: float = 0.0
    sell: float = 0.0
    forced: float = 0.0
    sd: float = 0.158


@dataclass(frozen=True)
class Market:
    """A market: the walk (split.Split), the wanted flow, the rule ("open"
    or "closed"), the price's feedback as profile.ADAPath names it, the
    population, the venues, and the closed market's supply: eta, rho per
    hour, the target float I* per venue (the starting float when None), the
    standing supply s0 per wallet per step in depths (the start's resting
    value when None), whether it scales with the wallets ("wallet") or is
    a fixed total ("fixed"), what the elasticity reads ("mean" or
    "fund"), the seconds the wanted net flow is averaged over before
    tanh (0: each step alone), each venue's share of the wanted buys and
    sales (equal when None), and how the supply is split among the venues
    ("equal", or "wanted": by each venue's wanted buys in the step)."""
    walk: sp.Split
    flow: Flow
    rule: str = "closed"
    impact: float = 0.02
    wallet_depth: float = 40.0
    baseline: float = 3600.0
    average: float = 7200.0
    wallets: float = 172.0
    growth: float = 0.0
    grow_for: float = math.inf
    venues: int = 4
    floats: float = 200_000.0
    eta: float = 0.0
    rho: float = 1.0
    target: float | None = None
    s0: float | None = None
    supply: str = "wallet"
    anchor: str = "mean"
    smooth: float = 0.0
    buy_shares: tuple[float, ...] | None = None
    sell_shares: tuple[float, ...] | None = None
    split: str = "equal"

    @property
    def n(self) -> float:
        """Steps per hour."""
        return 3600 / self.walk.step

    @property
    def i_star(self) -> float:
        """The target float per venue, ADA."""
        return self.floats if self.target is None else self.target


def from_markets(m: dict, flow: Flow, **kw) -> Market:
    """The market a profile's markets section sets: the walk split.from_markets
    builds, the feedback numbers of markets.ada, and the exchanges' count
    and mean float (lovelace in the profile)."""
    a, ex = m["ada"], m["exchanges"]
    base = dict(walk=sp.from_markets(m), flow=flow, impact=a["impact"], wallet_depth=a["wallet_depth"],
                baseline=a["baseline"], average=a["average"], smooth=a.get("smooth", 0.0), venues=len(ex),
                floats=float(np.mean([e["float"] for e in ex])) / 1e6)
    base.update(kw)
    return Market(**base)


def standing(m: Market) -> float:
    """s0, depths per wallet per step: the one given, or the standing supply
    that makes the start the resting point, wanted buys less wanted sales
    there. Negative means the population sells on net and the supply
    stream takes ADA out."""
    if m.s0 is not None:
        return m.s0
    f = m.flow
    return f.fiat + f.buy - f.sell - f.forced


def excess(m: Market, u, ref=None, g: float = 1.0, wallets: float | None = None):
    """Excess demand e in depths at log price u (from the start) with the
    elasticity's reference at ref (u itself, the settled moving average,
    when None), fiat buying scaled by g and wallets active. Flow noise
    left out."""
    u = np.asarray(u, dtype=float)
    ref = u if ref is None else ref
    n = m.wallets if wallets is None else wallets
    f = m.flow
    s = standing(m) * (m.wallets / n if m.supply == "fixed" else 1.0)
    return (f.fiat * g - f.forced) * np.exp(-u) + f.buy - f.sell - s * np.exp(m.eta * (u - ref))


def gain(m: Market) -> float:
    """The per-step gain a: near the start, with no averaging window
    (smooth 0), the flow moves the gap u to u (1 - a), a = impact (fiat -
    forced + eta s0). With a window the fiat part acts through it (stable)."""
    f = m.flow
    return m.impact * (f.fiat - f.forced + m.eta * standing(m))


def rate(m: Market) -> float:
    """r, the flow's recovery rate per hour near the start, with the
    reference held: n a."""
    return m.n * gain(m)


def stable(m: Market) -> bool:
    """Whether the discrete map shrinks a small gap, the reference held.
    The flow's part of the gain, a = impact (fiat - forced), acts through
    the average of weight gamma a step; c = impact eta s0 + kappa dt acts
    at once. The map on (gap, averaged flow) has trace T = 2 - gamma - c -
    gamma a and determinant D = (1 - gamma)(1 - c), and its eigenvalues lie
    inside the unit circle iff |D| < 1, 1 - T + D = gamma (a + c) > 0 and
    1 + T + D = (2 - gamma)(2 - c) - gamma a > 0 (derive.closed.smoothed_map).
    With no average (gamma 1) that is 0 < a + c < 2: a gain at or below
    zero, as forced sales past fiat buying give, does not shrink the gap."""
    f, w = m.flow, m.walk
    gam = -math.expm1(-w.step / m.smooth) if m.smooth > 0 else 1.0
    a = m.impact * (f.fiat - f.forced)
    c = m.impact * m.eta * standing(m) + w.kappa * w.dt
    d = (1 - gam) * (1 - c)
    return abs(d) < 1 and gam * (a + c) > 0 and (2 - gam) * (2 - c) - gam * a > 0


def level(m: Market, g: float, wallets: float | None = None) -> float:
    """Where log price settles, from the start, once fiat buying is g times
    as large and wallets are active, with no noise or news: where the
    flow's move n impact tanh(e) and the pull toward the start's
    fundamental, -kappa u, cancel. The reference is the start for a frozen
    mean (average inf), the fundamental for anchor "fund", and the price
    itself for the moving mean."""
    if m.rule != "closed":
        raise ValueError("level: the open rule has no resting point of its own")
    frozen = m.anchor == "fund" or math.isinf(m.average)

    def drift(u):
        e = excess(m, u, ref=0.0 if frozen else None, g=g, wallets=wallets)
        return m.n * m.impact * math.tanh(float(e)) - m.walk.kappa * u

    lo, hi = -30.0, 30.0
    for _ in range(200):
        mid = (lo + hi) / 2
        lo, hi = (mid, hi) if drift(mid) > 0 else (lo, mid)
    return (lo + hi) / 2


@dataclass
class Paths:
    """Times in hours; ln F, ln P and the moving average from the start;
    and per step, at index k the step that moved the price to k (index 0
    is empty): the impact and pull terms, the excess (e, or the open
    rule's q - base), and in ADA summed over venues the wanted buys, the
    sales taken in, the buys paid out, the buys refused and the restock,
    then the floats after the step, their total and the lowest venue's,
    and each venue's (paths, steps, venues)."""
    t: np.ndarray
    ln_f: np.ndarray
    ln_p: np.ndarray
    ln_mean: np.ndarray
    impact: np.ndarray
    pull: np.ndarray
    excess: np.ndarray
    want_buy: np.ndarray
    sold: np.ndarray
    filled: np.ndarray
    refused: np.ndarray
    restock: np.ndarray
    inv: np.ndarray
    inv_min: np.ndarray
    inv_each: np.ndarray

    @property
    def x(self) -> np.ndarray:
        """The gap ln P - ln F."""
        return self.ln_p - self.ln_f

    @property
    def volume(self) -> np.ndarray:
        """ADA traded per step: bought and sold."""
        return self.filled + self.sold


def _lumps(sd: float, mean_b, mean_s, venues: int, depth, z_b, z_s):
    """Mean-one lognormal multipliers on each venue's wanted buys and sales
    that give the net flow an sd of sd depths of the whole book. The
    log-sd follows the means, so a z draw means the same whatever the
    price."""
    spread = venues * (mean_b ** 2 + mean_s ** 2)
    if spread.ndim > 1:
        spread = spread.sum(axis=1) / venues
    cv2 = np.where(spread > 0, (sd * depth) ** 2 / np.maximum(spread, 1e-300), 0.0)
    s = np.sqrt(np.log1p(cv2))
    if s.ndim == 1:
        s = s[:, None]
    return np.exp(s * z_b - s * s / 2), np.exp(s * z_s - s * s / 2)


def simulate(m: Market, hours: float, seed: int, paths: int = 1, shock: tuple[float, float] | None = None,
             fiat_step: tuple[float, float] | None = None, x0: float = 0.0) -> Paths:
    """Paths of the market from the start (the price x0 off the
    fundamental), stepped as split.simulate steps the walk, its trading
    clock from split.clock's stream. shock (hour,
    log) moves ln P alone at the first step at or after hour; fiat_step
    (hour, g) multiplies fiat buying by g from hour on. Every draw is made
    whatever the rule, the shock or the step, so twins share them."""
    w, f, V = m.walk, m.flow, m.venues
    rng = np.random.default_rng(seed)
    clk = sp.clock(seed)
    n = int(round(hours / w.dt)) + 1
    rec = {k: np.zeros((paths, n)) for k in ("ln_f", "ln_p", "ln_mean", "impact", "pull", "excess", "want_buy",
                                            "sold", "filled", "refused", "restock", "inv", "inv_min")}
    lf = np.zeros(paths)
    lp = np.full(paths, x0)
    lm = lp.copy()
    inv = np.full((paths, V), m.floats)
    base = np.zeros(paths)
    nbar = np.zeros(paths)
    gam = -math.expm1(-w.step / m.smooth) if m.smooth > 0 else 1.0
    rec["ln_p"][:, 0], rec["ln_mean"][:, 0] = lp, lm
    rec["inv"][:, 0], rec["inv_min"][:, 0] = inv.sum(axis=1), inv.min(axis=1)
    each = np.zeros((paths, n, V))
    each[:, 0] = inv
    wb_v, ws_v = _shares(m.buy_shares, V), _shares(m.sell_shares, V)
    bull = np.ones(paths, dtype=bool)
    flip = 1 - math.exp(-w.regime_rate * w.dt)
    root = math.sqrt(w.dt)
    alpha = -math.expm1(-w.step / m.baseline)
    beta = 0.0 if math.isinf(m.average) else -math.expm1(-w.step / m.average)
    at = None if shock is None else int(math.ceil(shock[0] / w.dt - 1e-9))
    s0 = standing(m)
    closed = m.rule == "closed"
    if m.rule not in ("open", "closed"):
        raise ValueError("rule is open or closed")
    if m.split not in ("equal", "wanted"):
        raise ValueError("split is equal or wanted")

    for k in range(1, n):
        t0 = (k - 1) * w.dt
        z1, z2 = rng.standard_normal(paths), rng.standard_normal(paths)
        jumps = rng.poisson(w.jump_rate * w.dt, paths)
        jz = rng.standard_normal(paths)
        zb, zs = rng.standard_normal((paths, V)), rng.standard_normal((paths, V))
        busy = sp.busy(w, clk, paths)
        z1, z2 = z1 * busy, z2 * busy

        wallets = m.wallets * math.exp(m.growth * min(t0, m.grow_for))
        depth = m.wallet_depth * wallets
        g = fiat_step[1] if fiat_step is not None and t0 >= fiat_step[0] else 1.0
        cheap = np.exp(-lp)
        mean_b = (f.fiat * g * cheap + f.buy) * depth / V
        mean_s = (f.sell + f.forced * cheap) * depth / V
        if wb_v is None and ws_v is None:
            lb, ls = _lumps(f.sd, mean_b, mean_s, V, depth, zb, zs)
            buy_v, sell_v = mean_b[:, None] * lb, mean_s[:, None] * ls
        else:
            mb = mean_b[:, None] * (np.full(V, 1.0) if wb_v is None else V * wb_v)
            ms = mean_s[:, None] * (np.full(V, 1.0) if ws_v is None else V * ws_v)
            lb, ls = _lumps(f.sd, mb, ms, V, depth, zb, zs)
            buy_v, sell_v = mb * lb, ms * ls

        if closed:
            ref = lf if m.anchor == "fund" else lm
            total = s0 * m.wallet_depth * (wallets if m.supply == "wallet" else m.wallets)
            supply = total * np.exp(m.eta * (lp - ref))
            restock = supply[:, None] * _split(m.split, buy_v) + m.rho * w.dt * (m.i_star - inv)
            restock = np.maximum(restock, -(inv + sell_v))
        else:
            supply = np.zeros(paths)
            restock = np.zeros((paths, V))
        avail = inv + sell_v + restock
        fill = np.minimum(buy_v, avail)
        spare = avail - fill
        left = (buy_v - fill).sum(axis=1)
        room = spare.sum(axis=1)
        pooled = np.minimum(left, room)
        fill += spare * np.where(room > 0, pooled / np.maximum(room, 1e-300), 0.0)[:, None]
        inv = np.maximum(avail - fill, 0.0)

        wb, ws, fb = buy_v.sum(axis=1), sell_v.sum(axis=1), fill.sum(axis=1)
        if closed:
            if k == 1:
                nbar = supply / depth
            nbar = nbar + gam * ((wb - ws) / depth - nbar)
            e = nbar - supply / depth
            imp = m.impact * np.tanh(e)
        else:
            q = np.tanh((fb - ws) / depth)
            base = base + alpha * (q - base)
            e = q - base
            imp = m.impact * e

        extra = (np.where(bull, w.drift, -w.drift) * w.dt + jumps * w.jump_mean + w.jump_sd * np.sqrt(jumps) * jz)
        bull ^= rng.random(paths) < flip
        on_news = w.extras == "news"
        dn = w.trend * w.dt + w.news * root * z1 + (extra if on_news else 0.0)
        pull = w.kappa * (lf - lp) * w.dt
        lp = lp + dn + w.noise * root * z2 + (0.0 if on_news else extra) + pull + imp
        if k == at:
            lp = lp + shock[1]
        lf = lf + dn
        lm = lm + beta * (lp - lm)

        for key, v in (("ln_f", lf), ("ln_p", lp), ("ln_mean", lm), ("impact", imp), ("pull", pull), ("excess", e),
                       ("want_buy", wb), ("sold", ws), ("filled", fb), ("refused", wb - fb),
                       ("restock", restock.sum(axis=1)), ("inv", inv.sum(axis=1)), ("inv_min", inv.min(axis=1))):
            rec[key][:, k] = v
        each[:, k] = inv
    return Paths(t=np.arange(n) * w.dt, inv_each=each, **rec)


def _shares(shares, venues: int) -> np.ndarray | None:
    """shares as an array over the venues, or None for equal ones."""
    if shares is None:
        return None
    a = np.asarray(shares, dtype=float)
    if a.shape != (venues,) or (a < 0).any() or not math.isclose(a.sum(), 1.0):
        raise ValueError(f"shares {shares}: want {venues} non-negative shares summing to one")
    return a


def _split(rule: str, buy_v: np.ndarray) -> np.ndarray:
    """Each venue's share of the supply, (paths, venues): equal, or by the
    step's wanted buys, equal where a path wanted none."""
    V = buy_v.shape[1]
    if rule == "equal":
        return np.full(buy_v.shape, 1.0 / V)
    total = buy_v.sum(axis=1, keepdims=True)
    return np.where(total > 0, buy_v / np.maximum(total, 1e-300), 1.0 / V)


def dry_share(p: Paths, after: float = 0.0) -> np.ndarray:
    """Per path, the share of the ADA wanted that venues refused, over the
    steps at or after hour after. ADA-weighted: the engine's dry share
    counts decisions, and its tranche share counts tranches."""
    keep = p.t >= after
    keep[0] = False
    return np.clip(p.refused[:, keep].sum(axis=1) / p.want_buy[:, keep].sum(axis=1), 0.0, 1.0)


def half_lives(t: np.ndarray, gap: np.ndarray) -> np.ndarray:
    """Per row of gap (from the shock on), hours until it is half closed
    from its first value; inf if it never is."""
    g0 = gap[:, :1]
    done = np.abs(gap[:, 1:]) <= np.abs(g0) / 2
    first = np.where(done.any(axis=1), done.argmax(axis=1) + 1, -1)
    return np.where(first > 0, t[np.maximum(first, 0)], np.inf)


def recovery(m: Market, x0: float, at: float, hours: float, seed: int, paths: int = 200) -> dict:
    """A crash of x0 at hour at, measured as the engine sweep measures it
    (market.engine.recovery): per path, the shocked run less its plain twin
    from the shock on, its half-life, and the flow's share of the healing,
    the extra impact over the extra impact plus the extra pull, summed
    after the shock. Also the shocked run's dry share and lowest float."""
    plain = simulate(m, at + hours, seed, paths)
    hit = simulate(m, at + hours, seed, paths, shock=(at, x0))
    k0 = int(math.ceil(at / m.walk.dt - 1e-9))
    gap = (hit.ln_p - plain.ln_p)[:, k0:]
    t = plain.t[k0:] - plain.t[k0]
    imp = (hit.impact - plain.impact)[:, k0 + 1:].sum(axis=1)
    pull = (hit.pull - plain.pull)[:, k0 + 1:].sum(axis=1)
    with np.errstate(invalid="ignore", divide="ignore"):
        share = np.where(imp + pull != 0, imp / (imp + pull), np.nan)
    return {"t": t, "gap": gap, "half_life": half_lives(t, gap), "flow_share": share,
            "dry_plain": dry_share(plain), "dry_hit": dry_share(hit, after=at),
            "inv_min_hit": hit.inv_min[:, k0:].min(axis=1), "plain": plain, "hit": hit}


def predict(m: Market, paths: int = 1000, chunk: int = 250, seed: int = 1, x0: float = -0.693, at: float = 1.0,
            hours: float = 3.0, quantiles=(2.5, 50.0, 97.5)) -> dict:
    """recovery over paths in chunks of chunk (seed, seed + 1, ... per
    chunk), keeping per path its half-life, flow share, dry shares, the
    shocked run's lowest venue float, and the plain run's total float at
    quantiles over its steps after the first hour, as a share of the
    target total V I* (float), and each venue's, pooled, as a share of
    I* (float_each: the engine's float band)."""
    keep = {k: [] for k in ("half_life", "flow_share", "dry_plain", "dry_hit", "inv_min_hit", "float", "float_each")}
    done, i = 0, 0
    while done < paths:
        n = min(chunk, paths - done)
        rc = recovery(m, x0, at, hours, seed + i, n)
        for k in ("half_life", "flow_share", "dry_plain", "dry_hit", "inv_min_hit"):
            keep[k].append(rc[k])
        p = rc["plain"]
        keep["float"].append(np.percentile(p.inv[:, p.t >= 1.0] / (m.venues * m.i_star), quantiles, axis=1).T)
        late = p.inv_each[:, p.t >= 1.0].reshape(n, -1) / m.i_star
        keep["float_each"].append(np.percentile(late, quantiles, axis=1).T)
        done, i = done + n, i + 1
    return {k: np.concatenate(v) for k, v in keep.items()}


def boot_ci(x, stat=np.median, reps: int = 1000, seed: int = 0, level: float = 0.95) -> tuple[float, float, float]:
    """stat of x (nan left out) and its percentile bootstrap interval."""
    x = np.asarray(x, dtype=float)
    x = x[~np.isnan(x)]
    rng = np.random.default_rng(seed)
    b = np.array([stat(x[rng.integers(0, len(x), len(x))]) for _ in range(reps)])
    lo, hi = np.percentile(b, [50 * (1 - level), 50 * (1 + level)])
    return float(stat(x)), float(lo), float(hi)


def calibrate_from_sweep(rows: list[dict], minutes: float = 10.0, step: float = 10.0, wallet_depth: float = 40.0,
                         impact: float = 0.02) -> dict:
    """Wanted flow read off the committed engine sweep, per seed. Sales are
    never refused, so the filled sales are the wanted ones. While the
    floats still hold ADA (the first minutes) the net drain is a floor on
    the wanted net buy; over the whole run it is capped by the floats.
    Everything bought is taken as fiat-sized (household tranches are, and
    a scored buy is bounded by its owner's fiat). The noise is
    impact_sd / impact. Depths use the run's active wallets."""
    out = {k: [] for k in ("net_early", "net_run", "sell", "sd")}
    for r in rows:
        steps_h = 3600 / step
        book = r["active_wallets"] * wallet_depth
        k = int(round(minutes / r["bin_minutes"])) - 1
        out["net_early"].append(r["drained_by_bin"][k] / (minutes / 60 * steps_h) / book)
        hours = r["steps"] / steps_h
        out["net_run"].append((r["bought"] - r["sold"]) / (hours * steps_h) / book)
        out["sell"].append(r["sold"] / (hours * steps_h) / book)
        out["sd"].append(r["impact_sd"] / impact)
    out = {k: np.array(v) for k, v in out.items()}
    med = {k: float(np.median(v)) for k, v in out.items()}
    out["flow"] = Flow(fiat=med["net_early"] + med["sell"], sell=med["sell"], sd=med["sd"])
    return out


def _dist(spec):
    """(name, a, b) of a profile distribution: a string such as
    "lognormal(7.3, 0.35)", or guide_lib's parsed (name, args)."""
    if isinstance(spec, str):
        name, args = spec.split("(", 1)
        spec = (name.strip(), [float(x) for x in args.rstrip(")").split(",")])
    name, args = spec
    return name, float(args[0]), float(args[1])


def household_fiat(humans: dict, price: float, step: float = 10.0, wallet_depth: float = 40.0,
                   draws: int = 200_000, seed: int = 0) -> dict:
    """The profile's own arithmetic for what households want to buy, in
    depths per wallet per step at price (USD per ADA): each tier's
    expected share of disposable income invested a month (household.Draw
    and Month: employed at the chain's stationary rate hire / (hire +
    layoff), the benefit's pay otherwise, bills a share of the full
    income), over the expected wallets per human (one plus the tier's
    extra), at a month of humans.month seconds. Dip and momentum scaling
    left out (both are about one at the average), and so is the buffer of
    bills a human first saves: in the long run every tier saves it."""
    rng = np.random.default_rng(seed)
    inv = humans["invest"]
    _, a, b = _dist(inv["share"])
    share = a / (a + b)
    usd, wallets = 0.0, 1.0
    for t in humans["tiers"]:
        _, mu, sigma = _dist(t["income"])
        _, ea, eb = _dist(t["expenses"])
        income = rng.lognormal(mu, sigma, draws)
        ratio = rng.beta(ea, eb, draws)
        up = t["hire"] / (t["hire"] + t["layoff"])
        disposable = up * np.maximum(1 - ratio, 0) + (1 - up) * np.maximum(t["benefit"] - ratio, 0)
        usd += t["share"] * share * float(np.mean(income * disposable))
        wallets += t["share"] * t["wallets"]
    per_step = usd / wallets / price / (humans["month"] / step)
    return {"usd_per_human_month": usd, "wallets_per_human": wallets, "ada_per_wallet_step": per_step,
            "depths": per_step / wallet_depth}


def with_(m: Market, **kw) -> Market:
    """A copy of m with fields changed; walk= and flow= take dicts of their
    own fields too."""
    for key in ("walk", "flow"):
        if isinstance(kw.get(key), dict):
            kw[key] = replace(getattr(m, key), **kw[key])
    return replace(m, **kw)
