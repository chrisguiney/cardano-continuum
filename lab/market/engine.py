"""What an engine run's records say about its market: the same moments as
real ADA, and the targets only a simulation can measure.

Input is a run's summary as market_run.py writes it: price_run.py's Price
records (moves, one row per step:

    [step, ADA/USD, bought, sold, baseline, depth, impact, pull,
     want_buy, want_sell, forced, supply, excess]

where bought and sold are the ADA traded in the step before, impact and
pull are the log moves the excess demand and the fundamental's pull made,
and the last five the closed market's wanted flow, forced sales, supply
and excess, absent from a summary of a run before it) and counts of the
run's trading decisions and restocks. Pure functions.

Time mapping: one 10 s engine step stands for about one day, because the
profile compresses a year into a run hour (profiles/m1.yaml, "one run hour
a year": 3600 s / 10 s = 360 steps, about 365 days). So a step return is
compared with a daily return, and a 4 h run is about four years of days.
"""

from __future__ import annotations

import math

import numpy as np

from . import moments as mo

STEP, ADA, BUY, SELL, BASE, DEPTH, IMPACT, PULL, WANT_BUY, WANT_SELL, FORCED, SUPPLY, EXCESS = range(13)
# Ten run minutes of 10 s steps: the floats' drain window the lab calibrated
# the wanted flow on (closed.calibrate_from_sweep).
EARLY_STEPS = 60


def step_returns(moves) -> tuple[np.ndarray, np.ndarray, np.ndarray]:
    """The log return, the ADA traded (bought plus sold) and the impact of
    every move whose step follows the previous record's directly. A gap in
    the records (a step with no flow and no baseline) would otherwise fold
    several steps into one return."""
    m = np.asarray(moves, dtype=float)
    ok = np.diff(m[:, STEP]) == 1
    r = np.diff(np.log(m[:, ADA]))[ok]
    later = m[1:][ok]
    return r, later[:, BUY] + later[:, SELL], later[:, IMPACT]


def impact_share(moves) -> float:
    """The share of step-return variance the order flow's impact accounts
    for: var(impact) / var(r). Near 0 means the price is the exogenous walk
    and what the wallets do does not show in it."""
    r, _, imp = step_returns(moves)
    return float(np.var(imp) / np.var(r))


def _by_step(moves) -> dict[int, np.ndarray]:
    return {int(row[STEP]): row for row in np.asarray(moves, dtype=float)}


def recovery(base, shocked, shock_step: int, step: float, hours: float | None = None) -> dict[str, float]:
    """How a crash heals, from two runs of the same seed, one with a shock
    at shock_step and one without. Both share the exogenous walk, so their
    log price difference, the gap, holds only the shock and what the flow
    and the pull did about it.

    half_life   hours until the gap first closes half its opening size
                (inf if it never does)
    flow_share  the extra impact over the extra impact plus extra pull,
                summed after the shock: how much of the healing the
                wallets did rather than the pull to the fundamental
    gap0, gap_end  the gap at the shock and at the end of the window
    """
    b, s = _by_step(base), _by_step(shocked)
    last = max(set(b) & set(s))
    if hours is not None:
        last = min(last, shock_step + int(hours * 3600 / step))
    steps = [k for k in range(shock_step, last + 1) if k in b and k in s]
    gap = np.array([math.log(s[k][ADA] / b[k][ADA]) for k in steps])
    gap0 = gap[0]
    closed = np.nonzero(gap[1:] >= gap0 / 2)[0] if gap0 < 0 else np.nonzero(gap[1:] <= gap0 / 2)[0]
    half = (steps[1 + closed[0]] - shock_step) * step / 3600 if len(closed) else math.inf
    after = steps[1:]
    imp = sum(s[k][IMPACT] - b[k][IMPACT] for k in after)
    pull = sum(s[k][PULL] - b[k][PULL] for k in after)
    share = imp / (imp + pull) if imp + pull != 0 else math.nan
    return {"half_life": half, "flow_share": share, "gap0": float(gap0), "gap_end": float(gap[-1])}


def price_targets(moves, start: float, lo: float = 0.25, hi: float = 4.0, chosen=None) -> dict[str, float]:
    """The run's moments on step returns and volume, beside the
    finding-1 and finding-2 numbers: impact's variance share, the
    returns' kurtosis and memory at the write-up's lags, the price's range
    and whether it stayed within lo..hi times the start.

    chosen, when given, is the agendas' own traded ADA and trade count per
    step (market_run.Chosen), and vol_corr reads the count. Real ADA's
    daily volume sums millions of trades, so its log follows how many
    trade and their sizes average out; the lab's model trades budget-sized
    amounts. The engine's whole filled volume is two thirds households'
    fiat tranches and a quarter forced sales and sell-outs, a few lumps a
    step that no move draws (m1, 200 wallets), and even the agendas' ADA
    is mostly the step's largest trade: about 20 trades a step, sizes from
    a few ADA to tens of thousands, the log of their mean size varying
    half as much again as the log of their count. The count is the like
    for like measure at that population. vol_corr_ada keeps the agendas'
    ADA and vol_corr_all the whole filled volume."""
    r, vol, imp = step_returns(moves)
    m = np.asarray(moves, dtype=float)
    ada = m[:, ADA]
    out = mo.moments(r, vol)
    out["vol_corr_all"] = out["vol_corr"]
    if chosen is not None:
        k = (m[1:][np.diff(m[:, STEP]) == 1][:, STEP] - 1).astype(int)
        v_c, n_c = (np.asarray(x, dtype=float) for x in chosen)
        inside = k < len(v_c)
        out["vol_corr"] = mo.vol_corr(r[inside], n_c[k[inside]])
        out["vol_corr_ada"] = mo.vol_corr(r[inside], v_c[k[inside]])
    out.update({
        "hill": mo.hill(r),
        "kurtosis": mo.kurtosis(r),
        "impact_share": float(np.var(imp) / np.var(r)),
        "impact_sd": float(np.std(imp)),
        "acf_abs6": mo.acf(np.abs(r), 6),
        "acf_abs30": mo.acf(np.abs(r), 30),
        "acf_abs90": mo.acf(np.abs(r), 90),
        "range": float(ada.max() / ada.min()),
        "in_band": bool(ada.min() >= lo * start and ada.max() <= hi * start),
        "steps": int(len(r)),
    })
    return out


def flow_targets(moves, market: dict, hours: float) -> dict[str, float]:
    """Finding 3's numbers: ADA bought and sold over the run, the exchange
    floats drained (bought less sold, plus withdrawal fees, per exchange,
    against the floats), gross buying per active wallet per hour, and how
    often a buy found every venue dry, both as agenda decisions (a wallet
    deciding whether to trade while its venues are dry) and as household
    tranches refused for want of a venue with free ADA. The dry share and
    the drain are also given per bin of the run, oldest first."""
    m = np.asarray(moves, dtype=float)
    wallets = float(np.median(m[:, DEPTH])) / market["wallet_depth"]
    bought, sold = float(m[:, BUY].sum()), float(m[:, SELL].sum())
    drained = {x: max(0.0, d) for x, d in market["net_out"].items()}
    dec, dry = market["decisions"], market["decisions_dry"]
    tries = market["invested"] + market["invest_dry"]
    return {
        "bought": bought,
        "sold": sold,
        "floats": float(market["floats"]),
        "drained": float(sum(min(d, market["float_each"]) for d in drained.values())),
        "venues_empty": int(sum(d >= 0.98 * market["float_each"] for d in drained.values())),
        "active_wallets": wallets,
        "gross_buy_per_wallet_hour": bought / wallets / hours,
        "dry_decision_share": dry / dec if dec else math.nan,
        "invest_dry_share": market["invest_dry"] / tries if tries else math.nan,
        "dry_share_by_bin": [d / n if n else math.nan for d, n in zip(market["dry_seen"], market["seen"])],
        "drained_by_bin": [float(x) for x in market["drained_by_bin"]],
        "bin_minutes": market["bin_ms"] / 60_000,
    }


def wanted_targets(moves, market: dict) -> dict[str, float]:
    """The closed market's numbers: the ADA wanted to buy and to sell over
    the run, the forced part of the sales and the supply; the share of
    wanted buying the exchanges refused (ADA-weighted, as closed.dry_share);
    the wanted net buying in depths per active wallet a step, over the run
    and over its first ten minutes, and the same with every buy taken as
    fiat-sized and brought back to the start price (times P/P0), which is
    the S0 that makes the start the resting point (closed.standing); and
    the restocks: how many, the ADA in and back, and the floats the rounds
    found, as shares of the target, at the 2.5%, 50% and 97.5% quantiles
    over the rounds after the first hour. Empty for a run before the
    closed market."""
    m = np.asarray(moves, dtype=float)
    if m.shape[1] <= EXCESS or not m[:, SUPPLY].any():
        return {}
    wb, ws, d = m[:, WANT_BUY], m[:, WANT_SELL], m[:, DEPTH]
    net = (wb - ws) / d
    at_start = net * m[:, ADA] / m[0, ADA]
    early = m[:, STEP] <= EARLY_STEPS
    out = {
        "want_buy": float(wb.sum()),
        "want_sell": float(ws.sum()),
        "forced": float(m[:, FORCED].sum()),
        "supply": float(m[:, SUPPLY].sum()),
        "refused_share": float(1 - m[:, BUY].sum() / wb.sum()) if wb.sum() else math.nan,
        "wanted_net": float(net.mean()),
        "wanted_net_early": float(net[early].mean()),
        "wanted_net_at_start": float(at_start.mean()),
        "supply_depths": float((m[:, SUPPLY] / d).mean()),
    }
    r = market.get("restocks")
    if r:
        out.update({"restocks": r["count"], "restocked_in": r["in"], "restocked_out": r["out"]})
        late = [f for at, f in r["floats"] if at >= 3_600_000]
        if late:
            out["float_band"] = [float(x) for x in np.percentile(late, [2.5, 50, 97.5])]
    return out


def odean(c) -> tuple[float, float, float]:
    """Odean's (1998) proportions from counts (realised gains, paper gains,
    realised losses, paper losses): PGR = RG / (RG + PG), PLR = RL / (RL +
    PL), and PGR / PLR; nan where a share has nothing to count."""
    rg, pg, rl, pl = (float(x) for x in c)
    pgr = rg / (rg + pg) if rg + pg else math.nan
    plr = rl / (rl + pl) if rl + pl else math.nan
    ratio = pgr / plr if plr and not math.isnan(plr) and not math.isnan(pgr) else math.nan
    return pgr, plr, ratio


def odean_of(by_agenda: dict) -> tuple[float, float, float]:
    """odean over every agenda's counts pooled."""
    tot = [0, 0, 0, 0]
    for c in by_agenda.values():
        tot = [a + b for a, b in zip(tot, c)]
    return odean(tot)


def dip_slope(moves, start: float, average: float, step: float, wallet_depth: float) -> float:
    """The population's dip slope, as lab/market/selling.dip_slope fits it:
    each step's wanted net flow per active wallet (ADA) regressed on the
    step's log gap below and above ADA/USD's moving average over average
    seconds (market Price.Mean, from ln start); the coefficient on the gap
    below. A row's flow is the step before's, so it pairs with the gap the
    row before reached. Positive leans against a fall."""
    m = np.asarray(moves, dtype=float)
    beta = -math.expm1(-step / average)
    lp = np.log(m[:, ADA])
    mean = np.empty_like(lp)
    level = math.log(start)
    for k in range(len(lp)):
        level += beta * (lp[k] - level)
        mean[k] = level
    ok = np.diff(m[:, STEP]) == 1
    gap = (lp - mean)[:-1][ok]
    later = m[1:][ok]
    y = (later[:, WANT_BUY] - later[:, WANT_SELL]) / (later[:, DEPTH] / wallet_depth)
    x = np.column_stack([np.ones_like(gap), np.maximum(0, -gap), np.maximum(0, gap)])
    coef, *_ = np.linalg.lstsq(x, y, rcond=None)
    return float(coef[1])


def selling_targets(moves, market: dict, start: float) -> dict[str, float]:
    """The selling rule's numbers: Odean's PGR / PLR for the traders and
    pooled over every agenda, from settled sales and from sell decisions,
    and the dip slope of the wanted flow. Empty for a summary without
    Odean's counts."""
    if "odean" not in market:
        return {}
    out = {}
    for name, key in (("odean", "odean"), ("odean_decided", "odean_decided")):
        by = market[key]
        out[name + "_trader"] = odean(by.get("profit", [0, 0, 0, 0]))[2]
        out[name + "_pooled"] = odean_of(by)[2]
    out["odean_counts"] = market["odean"]
    m = np.asarray(moves, dtype=float)
    if m.shape[1] > EXCESS:
        out["dip_slope"] = dip_slope(m, start, average=market.get("average", 7200.0), step=10.0,
                                     wallet_depth=market["wallet_depth"])
    return out
