"""market.closed: the closed market's mean field. Each test pins one claim
of the proposal that closed.ipynb leans on, or the correction the notebook
makes to it: the start is a fixed point, a lasting change of fiat buying
moves the level by an amount impact does not set, a halved price recovers
at the rate r, the discrete map's stability bound, and a supply stream per
wallet that does not ratchet as the population grows. The last tests pin
the bookkeeping: the open rule is today's baseline rule, its floats only
drain, and every ADA a venue pays out is ADA it took in, held or was
restocked with."""

import math

import numpy as np
import pytest

import guide_lib
from market import closed, split


def calm(kappa=0.0, step=10.0):
    """A walk with no news, no noise and no jumps: only the flow and the
    pull move the price."""
    return split.Split(news=0.0, noise=0.0, kappa=kappa, step=step)


def quiet(fiat, **kw):
    return closed.Flow(fiat=fiat, sd=0.0, **kw)


def test_the_start_is_a_fixed_point():
    """S0 chosen so P* is the start: wanted buying less wanted selling less
    the standing supply is zero there, so with nothing else moving the
    price it stays put, at any eta and with sales and ADA-sized buys in
    the mix. Averaged, it stays put from the first step: the average
    starts where it cancels the start's supply (price.go's n[-1])."""
    for eta, smooth in ((0.0, 0.0), (0.5, 0.0), (2.0, 0.0), (0.5, 60.0), (2.0, 300.0)):
        m = closed.Market(walk=calm(kappa=0.3), flow=quiet(0.4, buy=0.1, sell=0.2, forced=0.05), eta=eta,
                          smooth=smooth)
        assert closed.excess(m, 0.0) == pytest.approx(0.0, abs=1e-15)
        paths = closed.simulate(m, 4.0, seed=1)
        assert np.abs(paths.ln_p).max() < 1e-12


@pytest.mark.parametrize("eta", [0.0, 1.0])
def test_doubling_fiat_moves_the_level_by_ln2_over_one_plus_eta_with_a_frozen_mean(eta):
    """The proposal's algebra: with the reference price P-bar held fixed
    and no pull, doubling the fiat that buys ADA moves log price by
    ln 2 / (1 + eta), whatever the impact. Impact sets only how fast it
    gets there."""
    ends = []
    for impact in (0.005, 0.02, 0.05):
        m = closed.Market(walk=calm(), flow=quiet(0.4), impact=impact, eta=eta, average=math.inf)
        paths = closed.simulate(m, 12.0, seed=1, fiat_step=(0.0, 2.0))
        ends.append(paths.ln_p[0, -1])
        assert closed.level(m, 2.0) == pytest.approx(math.log(2) / (1 + eta), rel=1e-9)
    assert ends == pytest.approx([math.log(2) / (1 + eta)] * 3, abs=1e-3)


def test_with_the_moving_mean_the_shift_is_the_whole_ln2():
    """The correction: P-bar is the price's own moving average, so it
    follows the price and the supply's lift exp(eta (ln P - ln P-bar))
    fades. The level ends at the full ln 2 at any eta; ln 2 / (1 + eta) is
    only where it passes on the way, while P-bar lags."""
    for eta in (0.0, 1.0):
        m = closed.Market(walk=calm(), flow=quiet(0.4), eta=eta, average=1800.0)
        paths = closed.simulate(m, 20.0, seed=1, fiat_step=(0.0, 2.0))
        assert paths.ln_p[0, -1] == pytest.approx(math.log(2), abs=1e-3)
        assert closed.level(m, 2.0) == pytest.approx(math.log(2), rel=1e-9)
    m = closed.Market(walk=calm(), flow=quiet(0.4), eta=1.0, average=1800.0)
    early = closed.simulate(m, 1.0, seed=1, fiat_step=(0.0, 2.0)).ln_p[0]
    assert early.max() < math.log(2) - 0.05


def test_with_the_pull_on_the_level_depends_on_impact():
    """The second correction: with kappa > 0 the flow's resting point and
    the fundamental share the price, in proportion to the flow's rate r
    and kappa. r is proportional to impact, so impact does set the level
    then: r / (r + kappa) of a small change ln g (for a doubling a little
    more, since e^-u is not linear over ln 2). At the proposal's q =
    0.0175 and impact 0.02 that is under half of the doubling."""
    levels = []
    for impact in (0.005, 0.02, 0.05):
        m = closed.Market(walk=calm(kappa=0.3), flow=quiet(0.0175), impact=impact, average=1800.0)
        paths = closed.simulate(m, 30.0, seed=1, fiat_step=(0.0, 2.0))
        lv = closed.level(m, 2.0)
        assert paths.ln_p[0, -1] == pytest.approx(lv, abs=1e-3)
        r = closed.rate(m)
        assert closed.level(m, 1.02) == pytest.approx(math.log(1.02) * r / (r + 0.3), rel=0.02)
        levels.append(lv)
    assert levels[0] < levels[1] - 0.05 < levels[2] - 0.1
    assert levels[1] < math.log(2) / 2


def test_a_halved_price_recovers_at_rate_r():
    """With kappa = 0 and eta = 0, buying of B fiat against supply S gives
    d ln P / dt = c (P*/P - 1), c = impact n q, so the price's ratio
    w = P/P* relaxes exponentially at exactly r = c: w(t) = 1 - (1 - w0)
    exp(-r t). In log terms the half-life of a halving is ln(2 - sqrt 2)
    / -r = 0.535 / r, shorter than ln 2 / r. At the proposal's q = 0.0175
    r is 0.126 an hour."""
    m = closed.Market(walk=calm(), flow=quiet(0.0175))
    r = closed.rate(m)
    assert r == pytest.approx(0.02 * 360 * 0.0175)
    paths = closed.simulate(m, 24.0, seed=1, x0=-math.log(2))
    w = np.exp(paths.ln_p[0])
    for h in (1.0, 4.0, 12.0, 24.0):
        k = int(round(h / m.walk.dt))
        assert 1 - w[k] == pytest.approx(0.5 * math.exp(-r * h), rel=0.01)
    k_half = np.nonzero(paths.ln_p[0] >= -math.log(2) / 2)[0][0]
    assert k_half * m.walk.dt == pytest.approx(-math.log(2 - math.sqrt(2)) / r, rel=0.01)


def test_the_discrete_map_is_stable_below_a_gain_of_two():
    """Per step the gap u moves to u (1 - a), a = impact (q_fiat - q_forced
    + eta s0): it shrinks while a < 2 and flips and grows past it, until
    tanh caps each step at impact."""
    for gain, grows in ((1.9, False), (2.1, True)):
        impact = 0.5
        m = closed.Market(walk=calm(), flow=quiet(gain / impact), impact=impact)
        assert closed.gain(m) == pytest.approx(gain)
        assert closed.stable(m) == (not grows)
        paths = closed.simulate(m, 200 * m.walk.dt, seed=1, x0=1e-4)
        assert (abs(paths.ln_p[0, -1]) > 1e-3) == grows


def test_a_negative_gain_is_not_stable():
    """Forced sales sized in fiat past q_fiat + eta s0 make the gain
    negative: each step multiplies the gap by 1 - a > 1, so a small gap
    grows. stable must say so; a + kappa dt < 2 alone does not."""
    m = closed.Market(walk=calm(), flow=quiet(0.1, forced=0.2), impact=0.5)
    assert closed.gain(m) == pytest.approx(-0.05)
    assert not closed.stable(m)
    paths = closed.simulate(m, 200 * m.walk.dt, seed=1, x0=1e-4)
    assert abs(paths.ln_p[0, -1]) > 1e-3


def test_stable_reads_the_averaging_window():
    """With the wanted flow averaged (smooth > 0) the flow's gain a acts
    through a lag of weight gamma a step: the map is stable while gamma a
    < (2 - gamma)(2 - c), c the part that acts at once (supply lean and
    pull), so a lagged gain past two can still shrink a gap. ADA-sized
    sales balance the fiat buying, so the standing supply is zero and the
    average starts at its resting value: the start is a fixed point."""
    flow = quiet(5.0, sell=5.0)
    m = closed.Market(walk=calm(), flow=flow, impact=0.5, smooth=10.0 / math.log(2))
    assert closed.standing(m) == 0.0
    assert closed.gain(m) == pytest.approx(2.5)
    assert closed.stable(m)
    assert abs(closed.simulate(m, 400 * m.walk.dt, seed=1, x0=1e-4).ln_p[0, -1]) < 1e-6
    hot = closed.with_(m, flow=quiet(13.0, sell=13.0))
    assert not closed.stable(hot)
    assert abs(closed.simulate(hot, 400 * m.walk.dt, seed=1, x0=1e-4).ln_p[0, -1]) > 1e-3


def test_supply_per_wallet_does_not_ratchet_as_the_population_grows():
    """TestGrowthDoesNotRatchet's intent in the closed market: fiat buying
    and the standing supply both scale with the active wallets, so a
    growing population leaves P* where it was. A fixed total supply
    instead makes adoption lift the price: P* rises with the wallets, by
    ln(N1/N0) once the population stops growing."""
    grow = dict(growth=0.5, grow_for=2.0)
    m = closed.Market(walk=calm(), flow=quiet(0.4), **grow)
    assert np.abs(closed.simulate(m, 6.0, seed=1).ln_p).max() < 1e-9
    fixed = closed.Market(walk=calm(), flow=quiet(0.4), supply="fixed", **grow)
    end = closed.simulate(fixed, 8.0, seed=1).ln_p[0, -1]
    assert end == pytest.approx(1.0, abs=1e-3)
    assert closed.level(fixed, 1.0, wallets=fixed.wallets * math.exp(1.0)) == pytest.approx(1.0, rel=1e-9)


def test_averaging_rests_lumpy_flow_at_its_mean():
    """Wanted flow as lumpy as the engine's (a step's net flow sd 1.8
    depths, the port's sweep) saturates step by step: each lump counts for
    less than the quiet steps against the supply, so heard a step at a
    time the price sinks well below where the mean meets the supply.
    Averaged over a minute before tanh (internal/market/price.go smooth),
    it stays near that resting point."""
    walk = calm()
    lumpy = closed.Flow(fiat=0.5, sd=1.8)
    ends = {sm: closed.simulate(closed.Market(walk=walk, flow=lumpy, smooth=sm), 4.0, seed=1, paths=200).ln_p[:, -1].mean()
            for sm in (60.0, 0.0)}
    assert ends[60.0] > -0.1
    assert ends[0.0] < -0.25


def test_the_open_rule_is_todays_baseline():
    """rule="open" is internal/market/price.go: the filled net flow,
    saturated, less its moving average. A standing net buy the floats can
    fill moves the price once and then nothing: the last step's impact is
    gone, and the lift telescopes to impact (1 - a) / a times the
    baseline's end."""
    m = closed.Market(walk=calm(), flow=quiet(0.0, buy=0.1), rule="open", floats=1e12, baseline=600.0)
    paths = closed.simulate(m, 3.0, seed=1)
    a = -math.expm1(-m.walk.step / m.baseline)
    base_end = math.tanh(0.1) * (1 - (1 - a) ** (paths.ln_p.shape[1] - 1))
    assert abs(paths.impact[0, -1]) < 1e-6
    assert paths.ln_p[0, -1] == pytest.approx(m.impact * (1 - a) / a * base_end, rel=1e-6)


def test_open_floats_drain_and_closed_floats_hold():
    """Open: nothing refills a float, so a standing net buy empties the
    four and most of what is wanted afterwards is refused (the median
path; news that lifts the price shrinks fiat-sized buys). Closed: the
    supply stream and the restock toward I* keep the floats near I* and
    refuse next to nothing. The draws are shared, so the noise is the
    same in both."""
    flow = closed.Flow(fiat=0.4, sell=0.05)
    walk = split.from_markets(guide_lib.markets_params())
    op = closed.simulate(closed.Market(walk=walk, flow=flow, rule="open", floats=50_000.0), 2.0, seed=3, paths=20)
    cl = closed.simulate(closed.Market(walk=walk, flow=flow, rho=4.0, floats=50_000.0), 2.0, seed=3, paths=20)
    k = int(round(0.4 / walk.dt))
    assert np.median(op.inv[:, k:]) < 0.02 * 200_000
    assert np.median(closed.dry_share(op, after=0.5)) > 0.8
    assert closed.dry_share(cl).max() < 0.01
    assert cl.inv.min() > 0.25 * 200_000


def test_flow_is_conserved_with_the_restock_term():
    """FlowConserved gains a term: each step the floats change by the ADA
    taken in from sales plus the restock less the ADA paid out to buyers.
    The restock goes both ways (a swollen float returns ADA)."""
    walk = split.from_markets(guide_lib.markets_params())
    for rule in ("open", "closed"):
        p = closed.simulate(closed.Market(walk=walk, flow=closed.Flow(fiat=0.4, sell=0.05), rule=rule, rho=4.0),
                            1.0, seed=2, paths=5)
        assert np.diff(p.inv, axis=1) == pytest.approx((p.sold + p.restock - p.filled)[:, 1:], abs=1e-6)
        assert (p.filled <= p.want_buy + 1e-9).all()
        assert (p.refused == pytest.approx(p.want_buy - p.filled, abs=1e-6))
        if rule == "open":
            assert not p.restock.any()


UNEVEN = (0.28, 0.29, 0.27, 0.16)


def test_the_default_float_is_the_profiles():
    """A market built by hand floats each venue what the shipped profile
    does, 200,000 ADA, which from_markets reads."""
    flow = closed.Flow(fiat=0.4)
    m = closed.from_markets(guide_lib.markets_params(), flow)
    assert m.floats == closed.Market(walk=m.walk, flow=flow).floats == 200_000.0


def test_even_shares_are_the_default():
    """Venue shares that are all equal are the default market, draw for
    draw."""
    m = closed.Market(walk=split.from_markets(guide_lib.markets_params()), flow=closed.Flow(fiat=0.4, sell=0.05), rho=4.0)
    a = closed.simulate(m, 1.0, seed=4, paths=3)
    b = closed.simulate(closed.with_(m, buy_shares=(0.25,) * 4, sell_shares=(0.25,) * 4), 1.0, seed=4, paths=3)
    assert b.ln_p == pytest.approx(a.ln_p) and b.inv_each == pytest.approx(a.inv_each)


def test_wanted_split_holds_uneven_venues_near_target():
    """With buyers favouring some venues, an equal split of the supply
    swells the venue they pass over and drains the rest; sharing it by
    each venue's wanted buying holds every float near I*. Sales split
    as the buys do, so only the supply's split differs. A float small
    against the flow shows the swell plainly."""
    m = closed.Market(walk=split.from_markets(guide_lib.markets_params()), flow=closed.Flow(fiat=0.4, sell=0.05),
                      rho=8.0, buy_shares=UNEVEN, sell_shares=UNEVEN, floats=50_000.0)
    eq = closed.simulate(m, 3.0, seed=5, paths=10)
    wn = closed.simulate(closed.with_(m, split="wanted"), 3.0, seed=5, paths=10)
    late = eq.t >= 1.0
    median = lambda p: np.median(p.inv_each[:, late] / m.i_star, axis=(0, 1))
    assert median(eq)[3] > 1.15 and median(eq)[:2].max() < 0.97
    assert np.abs(median(wn) - 1).max() < 0.05
    assert np.diff(wn.inv, axis=1) == pytest.approx((wn.sold + wn.restock - wn.filled)[:, 1:], abs=1e-6)


def test_split_and_shares_are_checked():
    m = closed.Market(walk=calm(), flow=quiet(0.4))
    with pytest.raises(ValueError):
        closed.simulate(closed.with_(m, split="half"), 0.1, seed=1)
    with pytest.raises(ValueError):
        closed.simulate(closed.with_(m, buy_shares=(0.5, 0.5)), 0.1, seed=1)


def test_predict_is_recovery_in_chunks():
    """predict runs recovery in chunks so 1,000 paths fit in memory, and
    keeps per path what the notebook reports: the same numbers as one
    recovery over the same seed and paths."""
    m = closed.Market(walk=split.from_markets(guide_lib.markets_params()), flow=closed.Flow(fiat=0.4, sell=0.05), rho=4.0)
    one = closed.recovery(m, -0.693, 1.0, 1.0, seed=7, paths=6)
    got = closed.predict(m, paths=6, chunk=6, seed=7, at=1.0, hours=1.0)
    for key in ("half_life", "flow_share", "dry_plain", "dry_hit", "inv_min_hit"):
        assert got[key] == pytest.approx(one[key], nan_ok=True)
    assert got["float"].shape == (6, 3) and got["float_each"].shape == (6, 3)
    assert len(closed.predict(m, paths=5, chunk=2, seed=7, at=1.0, hours=1.0)["half_life"]) == 5


def go_fixture():
    import json
    import os
    with open(os.path.join(os.path.dirname(__file__), "fixtures", "price", "closed.json")) as f:
        return json.load(f)


def test_go_closed_market_agrees_with_the_mean_field():
    """internal/market's closed market is this one: on the fixture
    TestLabClosedFixture writes (200 seeds of the default market, its
    wanted flow averaged over smooth seconds, a population wanting
    fiat-sized buys of s0 depths a wallet at the start price, no flow
    noise, and each seed's twin crashed by half at the
    first hour), the four-hour moves' means and spreads, the news priced
    (the four-hour slope of ln P on ln F), the band share, the crash's
    half-life and the flow's share of its healing agree with 1,000 mean
    field paths within four standard errors of their difference."""
    fx = go_fixture()
    a, s = fx["ada"], fx["supply"]
    walk = split.Split(news=a["news_vol"], noise=a["noise_vol"], kappa=a["kappa"], trend=a["trend"], drift=a["drift"],
                       regime_rate=a["regime_rate"], jump_rate=a["jump_rate"], jump_mean=a["jump_mean"],
                       jump_sd=a["jump_sd"], extras="news", step=fx["step"], activity=a["activity"])
    assert walk == split.from_markets(guide_lib.markets_params())
    m = closed.Market(walk=walk, flow=closed.Flow(fiat=fx["fiat"], sd=0.0), impact=fx["impact"],
                      wallet_depth=fx["wallet_depth"], wallets=float(fx["wallets"]), eta=s["eta"], s0=s["s0"],
                      anchor="fund", smooth=fx["smooth"])
    rc = closed.recovery(m, fx["shock"], fx["shock_at"] / 3600, fx["hours"] - fx["shock_at"] / 3600, seed=5, paths=1000)
    p = rc["plain"]
    widest = np.abs(p.ln_p).max(axis=1)
    lab = {"f4": p.ln_f[:, -1], "p4": p.ln_p[:, -1], "in4": (widest <= math.log(4)).astype(float),
           "half_life": np.where(np.isinf(rc["half_life"]), -1.0, rc["half_life"]), "flow_share": rc["flow_share"]}
    go = {k: np.array([q[k] for q in fx["paths"]], dtype=float) for k in lab}
    assert (go["half_life"] > 0).all() and (lab["half_life"] > 0).all()
    for k in lab:
        g, l = go[k], lab[k]
        se = math.sqrt(g.var() / len(g) + l.var() / len(l))
        assert abs(g.mean() - l.mean()) <= 4 * se, (k, g.mean(), l.mean(), se)
    for k in ("f4", "p4"):
        g, l = go[k], lab[k]
        se = math.sqrt(g.std() ** 2 / (2 * len(g)) + l.std() ** 2 / (2 * len(l)))
        assert abs(g.std() - l.std()) <= 4 * se, (k, g.std(), l.std(), se)

    def slope(f, p):
        b = np.cov(f, p)[0, 1] / f.var()
        resid = p - p.mean() - b * (f - f.mean())
        return b, math.sqrt(resid.var() / (len(f) * f.var()))

    (bg, sg), (bl, sl) = slope(go["f4"], go["p4"]), slope(lab["f4"], lab["p4"])
    assert abs(bg - bl) <= 4 * math.sqrt(sg ** 2 + sl ** 2), (bg, bl)
    assert 0.6 < bl < 0.95


def test_activity_makes_the_news_laplace_at_shape_one():
    """closed.simulate walks split.simulate's trading clock: at shape 1 a
    step of the fundamental is Laplace, its 99th over 75th percentile of
    |r| ln 100 / ln 4, with its sd unchanged, and with activity off it is
    the Gaussian walk, every draw where it was."""
    from dataclasses import replace
    from market import moments
    s = split.Split(news=0.6, noise=0.2, kappa=0.0)
    m = closed.Market(walk=s, flow=quiet(0.0), rule="open", floats=1e15)
    plain = closed.simulate(m, 10.0, seed=12, paths=80)
    busy = closed.simulate(replace(m, walk=replace(s, activity=1.0)), 10.0, seed=12, paths=80)
    df = np.diff(busy.ln_f, axis=1).ravel()
    assert moments.tail_ratio(np.diff(plain.ln_f, axis=1).ravel()) == pytest.approx(2.24, abs=0.05)
    assert moments.tail_ratio(df) == pytest.approx(math.log(100) / math.log(4), abs=0.08)
    assert np.std(df) == pytest.approx(0.6 * math.sqrt(s.dt), rel=0.03)
    off = closed.simulate(replace(m, walk=replace(s, activity=0.0)), 10.0, seed=12, paths=80)
    assert np.array_equal(off.ln_p, plain.ln_p)
