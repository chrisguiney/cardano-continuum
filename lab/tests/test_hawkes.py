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
