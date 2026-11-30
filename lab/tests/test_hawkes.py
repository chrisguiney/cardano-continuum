"""market.hawkes: trades that trigger trades. Each test pins one claim
hawkes.ipynb leans on: a Hawkes process is stationary exactly when the
spectral radius of its branching matrix is under 1; its mean rate is
mu / (1 - n) in one dimension and (I - A)^-1 mu in several; the bin-count
estimator recovers the branching ratio it was simulated with; one event's
cascade dies out below 1 with mean size 1 / (1 - n); and the layering: with
no excitation the wallet model is selling.run draw for draw, and the
excitation only ever multiplies the wallets' scores."""

import math
from dataclasses import replace

import numpy as np
import pytest

from market import hawkes, selling, split

WALK = split.Split(news=0.6953, noise=0.2324, kappa=0.3, jump_rate=2.0, jump_sd=0.05, step=10.0)


def world():
    """Two made-up wallet kinds, a trader and a hodler, so the tests need
    no profile file."""
    common = dict(abandon=1e-4, w_idle=1.0, w_send=1.0, w_buy=1.0, w_sell=1.0,
                  patience="lognormal(0, 0.5)", loss_aversion="beta(2, 2)", share=0.5)
    kinds = (selling.Kind(name="trader", hodl=False, budget=500.0, rate=0.05, idle=0.5, send=0.1, **common),
             selling.Kind(name="hodler", hodl=True, budget=2000.0, rate=0.02, idle=1.0, send=0.02, **common))
    return selling.World(kinds=kinds, feedback=selling.Feedback())


def test_spectral_radius_is_the_branching_ratio():
    assert hawkes.spectral_radius([[0.5]]) == pytest.approx(0.5)
    assert hawkes.spectral_radius([[0.4, 0.3], [0.3, 0.4]]) == pytest.approx(0.7)
    # An off-diagonal pair alone: each sale makes 0.9 buys, each buy 0.9 sales.
    assert hawkes.spectral_radius([[0.0, 0.9], [0.9, 0.0]]) == pytest.approx(0.9)
    e = hawkes.symmetric(0.8, cross=0.25)
    assert hawkes.spectral_radius(e.n) == pytest.approx(0.8)


@pytest.mark.parametrize("a, stable", [([[0.9]], True), ([[1.1]], False),
                                       ([[0.55, 0.5], [0.5, 0.55]], False), ([[0.5, 0.4], [0.4, 0.5]], True),
                                       ([[0.95, 0.0], [0.6, 0.2]], True)])
def test_stationary_iff_spectral_radius_below_one(a, stable):
    assert hawkes.stationary(a) is stable
    counts = hawkes.simulate_counts([1.0] * len(a), a, decay=0.5, steps=1500, seed=3, paths=20)
    early, late = counts[:, 200:700].mean(), counts[:, 1000:].mean()
    if stable:
        assert late < 1.5 * early and np.isfinite(late)
    else:
        # A runaway: the counts reach the intensity cap, a million times mu.
        assert late > 1e6


def test_mean_rate_is_mu_over_one_minus_n():
    for n in (0.0, 0.5, 0.8):
        c = hawkes.simulate_counts([2.0], [[n]], decay=0.3, steps=4000, seed=1, paths=40)[:, 500:, 0]
        want = 2.0 / (1 - n)
        assert hawkes.mean_rate([2.0], [[n]])[0] == pytest.approx(want)
        # Path means are independent; their spread sets the MC error.
        means = c.mean(axis=1)
        se = means.std(ddof=1) / math.sqrt(len(means))
        assert abs(means.mean() - want) < 4 * se


def test_multivariate_mean_rate():
    a = [[0.5, 0.2], [0.1, 0.6]]
    mu = [1.0, 0.5]
    want = np.linalg.solve(np.eye(2) - np.array(a), mu)
    assert np.allclose(hawkes.mean_rate(mu, a), want)
    c = hawkes.simulate_counts(mu, a, decay=0.3, steps=4000, seed=2, paths=40)[:, 500:]
    means = c.mean(axis=1)
    se = means.std(axis=0, ddof=1) / math.sqrt(len(means))
    assert np.all(np.abs(means.mean(axis=0) - want) < 4 * se)


@pytest.mark.parametrize("n", [0.3, 0.7, 0.85])
def test_estimator_recovers_the_branching_ratio(n):
    e = hawkes.symmetric(n, cross=0.3, decay=0.2)
    c = hawkes.simulate_counts([3.0, 3.0], e.n, decay=e.decay, steps=3000, seed=5, paths=24)[:, 300:]
    per_path = np.array([hawkes.spectral_radius(hawkes.estimate(c[i:i + 1], lags=40)) for i in range(len(c))])
    se = per_path.std(ddof=1) / math.sqrt(len(per_path))
    pooled = hawkes.spectral_radius(hawkes.estimate(c, lags=40))
    # Pooled over 24 paths, within the Monte Carlo error; one path of 2,700
    # steps alone is biased low by up to 0.02 (80 lag coefficients each).
    assert abs(pooled - n) < 4 * se
    assert abs(per_path.mean() - n) < 4 * se + 0.02


def test_estimator_finds_no_branching_in_poisson_counts():
    c = hawkes.simulate_counts([3.0, 3.0], np.zeros((2, 2)), decay=0.2, steps=3000, seed=6, paths=8)
    assert hawkes.spectral_radius(hawkes.estimate(c, lags=40)) < 0.05


@pytest.mark.parametrize("n", [0.5, 0.8, 0.95])
def test_cascade_dies_out_below_one(n):
    sizes, alive = hawkes.cascade([[n]], decay=0.5, steps=3000, seed=1, paths=4000)
    assert not alive.any()
    se = sizes.std(ddof=1) / math.sqrt(len(sizes))
    assert abs(sizes.mean() - 1 / (1 - n)) < 4 * se


def test_cascade_can_run_away_above_one():
    sizes, alive = hawkes.cascade([[1.3]], decay=0.5, steps=400, seed=1, paths=400)
    # A supercritical branching process survives with positive probability
    # (1 - q, q the root of q = exp(n (q - 1)): about 0.42 at n 1.3).
    assert 0.3 < alive.mean() < 0.55


def test_kernel_sums_to_one():
    phi = hawkes.kernel(0.2, np.arange(1, 400))
    assert phi.sum() == pytest.approx(1.0, abs=1e-12)
    assert np.all(np.diff(phi) < 0)


def test_no_excitation_is_selling_run_draw_for_draw():
    w = world()
    m = hawkes.Model(walk=WALK, world=w, rule="proposed")
    got = hawkes.run(m, hours=0.5, paths=6, n_wallets=40, seed=4)
    want = selling.run(WALK, w, "proposed", hours=0.5, paths=6, n_wallets=40, seed=4)
    for name in ("ln_p", "ln_f", "buy", "sell", "base", "sales", "panics", "impact"):
        assert np.array_equal(getattr(got, name), getattr(want, name)), name
    assert np.all(got.mult_s == 1.0) and np.all(got.mult_b == 1.0) and np.all(got.share == 1.0)


def test_no_excitation_with_thinning_matches_a_zero_branching_matrix():
    w = world()
    base = hawkes.Model(walk=WALK, world=w, rule="proposed", thin=hawkes.Thin(dmin=0.67))
    zero = replace(base, excite=hawkes.symmetric(0.0, decay=0.2))
    a, b = hawkes.run(base, 0.5, paths=6, n_wallets=40, seed=4), hawkes.run(zero, 0.5, paths=6, n_wallets=40, seed=4)
    assert np.array_equal(a.ln_p, b.ln_p) and np.array_equal(a.buy, b.buy) and np.array_equal(a.sell, b.sell)
    assert a.share.min() < 1.0 and a.share.min() >= 0.67 - 1e-12


def test_thinning_scales_the_walk_by_at_most_one_over_dmin():
    w = world()
    calm = hawkes.run(hawkes.Model(walk=WALK, world=w, rule="proposed"), 0.5, paths=4, n_wallets=40, seed=2)
    thin = hawkes.run(hawkes.Model(walk=WALK, world=w, rule="proposed", thin=hawkes.Thin(dmin=0.5)), 0.5,
                      paths=4, n_wallets=40, seed=2)
    walk = np.diff(split.simulate(replace(WALK, kappa=0.0), 0.5, 2, 4).ln_p, axis=1)
    moved = thin.walk_move
    assert np.allclose(moved * thin.share, walk)
    assert np.all(np.abs(moved) <= np.abs(walk) / 0.5 + 1e-15)
    assert np.allclose(calm.walk_move, walk)


def test_excitation_raises_clustering_of_counts_but_keeps_the_rate():
    w = world()
    base = hawkes.Model(walk=WALK, world=w, rule="proposed")
    hot = replace(base, excite=hawkes.symmetric(0.8, cross=0.25, decay=0.2))
    a = hawkes.run(base, 1.5, paths=40, n_wallets=120, seed=9)
    b = hawkes.run(hot, 1.5, paths=40, n_wallets=120, seed=9)
    sa, sb = a.n_sell[:, 90:], b.n_sell[:, 90:]
    # keep_rate: the background is scaled so the mean rate stays the base's.
    assert sb.mean() == pytest.approx(sa.mean(), rel=0.15)
    acf = lambda x: np.mean([np.corrcoef(y[:-1], y[1:])[0, 1] for y in x])
    assert acf(sb) > acf(sa) + 0.1
    assert np.all(b.mult_s >= 0) and b.mult_s.max() > 1.5
    # Each side keeps 1 - its row of n, 0.2, whatever the sides' rates: the
    # heat only adds to it.
    assert b.mult_s.min() >= 0.2 - 1e-12 and b.mult_b.min() >= 0.2 - 1e-12
    assert b.n_buy[:, 90:].mean() > 1.5 * b.n_sell[:, 90:].mean()


def test_same_step_attention_reads_the_step_it_moves():
    w = world()
    base = hawkes.Model(walk=WALK, world=w, rule="proposed")
    same = replace(base, excite=hawkes.Excite(attention_same=3.0))
    past = replace(base, excite=hawkes.Excite(attention_past=3.0, attention_decay=1.0))
    rs = hawkes.run(same, 1.5, paths=40, n_wallets=120, seed=9)
    rp = hawkes.run(past, 1.5, paths=40, n_wallets=120, seed=9)
    walk = np.abs(rs.walk_move[:, 90:])
    corr = lambda m: np.mean([np.corrcoef(walk[i], m[i])[0, 1] for i in range(len(m))])
    assert corr(rs.mult_b[:, 90:]) > 0.9
    assert abs(corr(rp.mult_b[:, 90:])) < 0.2
    # The mean multiplier is about 1: attention moves trading, not its level.
    assert rs.mult_b[:, 90:].mean() == pytest.approx(1.0, abs=0.1)


def _excite_fixture():
    import json
    import os
    with open(os.path.join(os.path.dirname(__file__), "fixtures", "price", "excite.json")) as f:
        return json.load(f)


def _driven_walk(fx, paths, seed):
    """The fixture's walk, thinned as the engine thins it, with no impact:
    depth.py's closed rule with scope "step"."""
    from market import closed, depth
    a = fx["ada"]
    walk = split.Split(news=a["news_vol"], noise=a["noise_vol"], kappa=a["kappa"], trend=a["trend"], drift=a["drift"],
                       regime_rate=a["regime_rate"], jump_rate=a["jump_rate"], jump_mean=a["jump_mean"],
                       jump_sd=a["jump_sd"], extras="news", step=fx["step"], activity=a["activity"])
    assert split.step_sd(walk) == pytest.approx(fx["sigma_bar"], rel=1e-12)
    m = closed.Market(walk=walk, flow=closed.Flow(fiat=0.0, sd=0.0), rule="closed", impact=0.0, s0=0.0, anchor="fund",
                      floats=1e15)
    model = depth.Model(m, thin=depth.Thin(dmin=fx["depth_min"], window=fx["depth_window"] / fx["step"]), scope="step")
    return depth.simulate(model, fx["hours"], seed=seed, paths=paths)


def _excite_of(fx, cfg):
    step = fx["step"]
    return hawkes.Excite(n=tuple(map(tuple, cfg["n"])), decay=step / cfg["span"], attention_past=cfg["attention_past"],
                         attention_same=cfg["attention_same"], attention_decay=step / cfg["attention_span"],
                         keep_rate=cfg["keep_rate"])


def _driven(fx, cfg, walk, seed):
    step = fx["step"]
    return hawkes.driven(walk, _excite_of(fx, cfg), fx["wakes"], fx["chance"], fx["sigma_bar"], cfg["background"] / step,
                         cfg["gain_average"] / step, seed=seed)


def _count_moments(c, lags):
    """Per path: mean sales and buys, and the acf of signed flow and volume at lags."""
    flow, vol = c[:, :, 1] - c[:, :, 0], c[:, :, 1] + c[:, :, 0]
    return {"sell": c[:, :, 0].mean(axis=1), "buy": c[:, :, 1].mean(axis=1),
            **{"flow_%d" % l: x for l, x in zip(lags, hawkes.acf_paths(flow, lags).T)},
            **{"volume_%d" % l: x for l, x in zip(lags, hawkes.acf_paths(vol, lags).T)}}


def _branching(counts, groups):
    """The blind bin-count estimate of the branching ratio over groups of paths."""
    size = len(counts) // groups
    return np.array([hawkes.spectral_radius(hawkes.estimate(counts[g * size:(g + 1) * size], lags=40))
                     for g in range(groups)])


def test_go_excitation_agrees_with_the_model():
    """internal/market's excitation (profile.Excite, the default market's
    variant (c) and its trade excitation alone) is this module's driven
    rule: on the fixture TestLabExciteFixture writes (200 seeds of Poisson
    agenda trades at backgrounds of 2 sales and 5 buys a step, where (I - n) mu
    would leave the sales a negative background, boosted by the
    market's multiplier, on the default market's thinned walk with no
    impact), the mean sales and buys a step and the autocorrelation of the
    signed flow and of the volume at lags 1 to 60, after the first hour,
    agree with 1,000 model paths within four standard errors of their
    difference, and so does the blind branching estimate over the first 40
    paths, in groups of five. With trade excitation alone keep_rate holds
    the rate at the background's and the estimate reads the branching
    ratio set; attention, its gain divided by its average, lifts the rate
    by about 6% and the estimate to about 0.85."""
    fx = _excite_fixture()
    lags, burn = fx["lags"], fx["burn"]
    mu = fx["wakes"] * fx["chance"][0]  # the sales' background
    walk = _driven_walk(fx, 1000, seed=5)
    for i, cfg in enumerate(fx["configs"]):
        ex = _excite_of(fx, cfg)
        lab_c = _driven(fx, cfg, walk, seed=3 + i)[:, burn:]
        lab = _count_moments(lab_c, lags)
        go = {"sell": np.array([p["sell"] for p in cfg["paths"]]), "buy": np.array([p["buy"] for p in cfg["paths"]])}
        for j, l in enumerate(lags):
            go["flow_%d" % l] = np.array([p["flow_acf"][j] for p in cfg["paths"]])
            go["volume_%d" % l] = np.array([p["volume_acf"][j] for p in cfg["paths"]])
        for k, x in lab.items():
            g = go[k]
            se = math.sqrt(g.var() / len(g) + x.var() / len(x))
            assert abs(g.mean() - x.mean()) <= 4 * se, (cfg["name"], k, g.mean(), x.mean(), se)
        go_c = np.array([np.array(s.split(), dtype=float).reshape(-1, 2) for s in cfg["counts"]])
        bg, bl = _branching(go_c, 8), _branching(lab_c[:len(go_c)], 8)
        se = math.sqrt(bg.var(ddof=1) / len(bg) + bl.var(ddof=1) / len(bl))
        assert abs(bg.mean() - bl.mean()) <= 4 * se, (cfg["name"], "branching", bg.mean(), bl.mean(), se)
        if cfg["name"] == "trade":
            assert go["sell"].mean() == pytest.approx(mu, rel=0.03)
            assert abs(bg.mean() - hawkes.spectral_radius(cfg["n"])) < 0.1
        else:
            # Attention-drawn trades come in the turbulent stretches whose
            # gain stays high, and they excite trades there: about 6% more.
            assert mu < go["sell"].mean() < 1.3 * mu


def test_driven_trade_excitation_is_the_hawkes_process():
    """With trade excitation alone, the engine's rule (the background from
    the decisions' unexcited chances, a step behind, and the settled
    start) is the discrete Hawkes process with keep_rate's background
    (I - n) mu: over 400 paths each of 2,000 wakes a step at chances of
    0.0015, where a wake's boosted share is its boosted score, the mean
    counts and the volume and flow autocorrelation at lags 1 to 60 agree
    with simulate_counts' within four standard errors. At the fixture's
    chances, a few hundredths, the shares saturate as a boost grows, which
    holds a burst under the process's: the volume's lag-1 autocorrelation
    is 0.29 against 0.32 at 200 wakes of 0.015, 0.20 at 50 of 0.06."""
    fx = _excite_fixture()
    lags, burn = fx["lags"], fx["burn"]
    cfg = next(c for c in fx["configs"] if c["name"] == "trade")
    ex = _excite_of(fx, cfg)
    walk = _driven_walk(fx, 400, seed=8)
    wakes, chance = 2000, (0.0015, 0.0025)
    step = fx["step"]
    got = _count_moments(hawkes.driven(walk, ex, wakes, chance, fx["sigma_bar"], cfg["background"] / step,
                                       cfg["gain_average"] / step, seed=9)[:, burn:], lags)
    a = np.asarray(ex.n)
    bg = (np.eye(2) - a) @ (wakes * np.asarray(chance))
    pure = hawkes.simulate_counts(bg, a, ex.decay, walk.ln_p.shape[1] - 1 + 600, seed=10, paths=400)[:, 600 + burn:]
    want = _count_moments(pure, lags)
    for k in got:
        se = math.sqrt(got[k].var() / len(got[k]) + want[k].var() / len(want[k]))
        assert abs(got[k].mean() - want[k].mean()) <= 4 * se, (k, got[k].mean(), want[k].mean(), se)


def test_keep_rate_holds_each_side_at_unequal_rates():
    """At five buys a sale, where (I - n) mu would leave the sales a
    negative background, the engine's rule with trade excitation alone
    holds each side's mean count at its background, over 200 paths."""
    fx = _excite_fixture()
    cfg = next(c for c in fx["configs"] if c["name"] == "trade")
    walk = _driven_walk(fx, 200, seed=12)
    chance = (0.005, 0.025)
    c = hawkes.driven(walk, _excite_of(fx, cfg), fx["wakes"], chance, fx["sigma_bar"], cfg["background"] / fx["step"],
                      cfg["gain_average"] / fx["step"], seed=13)[:, fx["burn"]:]
    for side in range(2):
        per = c[:, :, side].mean(axis=1)
        mu = fx["wakes"] * chance[side]
        assert abs(per.mean() - mu) <= 4 * per.std(ddof=1) / math.sqrt(len(per)), (side, per.mean(), mu)
