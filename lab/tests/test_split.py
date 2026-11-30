"""market.split: the walk split into news, which moves the fundamental, and
noise, which opens a gap the pull closes. The checks are the OU arithmetic
the notebook leans on: the gap's spread, the fundamental's drift and
spread, news priced at once, and a crash's half-life."""

import math
from dataclasses import replace

import numpy as np
import pytest

import guide_lib
import price_lib as pl
from market import moments, ou, split


def defaults():
    return pl.from_markets(pl.before_split(guide_lib.markets_params()))


def test_noise_for_inverts_the_gap_sd():
    """sd(x) = sN / sqrt(2 kappa), so sN = sd(x) sqrt(2 kappa): 0.3 at kappa
    0.3 needs 0.232."""
    assert split.noise_for(0.3, 0.3) == pytest.approx(0.3 * math.sqrt(0.6))
    s = split.Split(news=0.25, noise=split.noise_for(0.3, 0.3), kappa=0.3)
    assert split.gap_sd(s) == pytest.approx(0.3)


def test_extras_count_on_the_side_they_act_on():
    """The regime drift and the jumps add drift^2/regime_rate +
    jump_rate jump_sd^2 an hour to whichever side they are put on, and
    nothing to the other: on the noise side the current engine's rate is
    market.ou's s2."""
    p = defaults()
    cur = split.current(p)
    assert split.noise_rate(cur) == pytest.approx(ou.noise_rate(p))
    assert split.news_rate(cur) == 0
    new = split.from_price(p, news=0.25, noise=0.23)
    assert split.news_rate(new) == pytest.approx(0.25 ** 2 + split.extras_rate(new))
    assert split.noise_rate(new) == pytest.approx(0.23 ** 2)


def test_gap_settles_at_its_ou_spread():
    """Run long enough to forget the start (kappa t = 9): the spread of x
    across paths is sN / sqrt(2 kappa), within Monte Carlo error (the sd of
    an sd from n Gaussian draws is about sd / sqrt(2 n), 1.6% here). Two
    minute steps keep it cheap; kappa dt is then 1%, which widens the
    discrete spread by about kappa dt / 4."""
    s = split.Split(news=0.25, noise=0.23, kappa=0.3, step=120)
    paths = split.simulate(s, 30.0, seed=1, paths=2000)
    assert paths.x[:, -1].std() == pytest.approx(split.gap_sd(s), rel=0.05)


def test_fundamental_carries_the_trend_and_the_news():
    """ln F after T hours is trend T plus a walk of sF sqrt(T): its mean
    within 4 standard errors of trend T, its sd within 4%."""
    s = split.Split(news=0.25, noise=0.23, kappa=0.3, trend=0.1)
    paths = split.simulate(s, 4.0, seed=2, paths=4000)
    end = paths.ln_f[:, -1]
    sd = 0.25 * math.sqrt(4.0)
    assert end.mean() == pytest.approx(0.4, abs=4 * sd / math.sqrt(4000))
    assert end.std() == pytest.approx(sd, rel=0.04)


def test_news_is_priced_at_once():
    """With no noise trading the price follows the fundamental exactly:
    news opens no gap, so nothing for the pull to close."""
    s = split.Split(news=0.8, noise=0.0, kappa=0.3, drift=0.4, jump_rate=3, jump_sd=0.08)
    paths = split.simulate(s, 4.0, seed=3, paths=50)
    assert np.abs(paths.x).max() < 1e-12
    assert paths.ln_f[:, -1].std() > 0.5


def test_news_does_not_feed_the_gap_with_extras_on_the_news_side():
    """Regime and jumps on the news side move F, not x: the gap's spread is
    the noise's alone."""
    s = split.Split(news=0.25, noise=0.23, kappa=0.3, drift=0.4, jump_rate=3, jump_sd=0.08, step=120)
    paths = split.simulate(s, 30.0, seed=4, paths=2000)
    assert paths.x[:, -1].std() == pytest.approx(split.gap_sd(s), rel=0.05)


def test_current_engine_is_the_all_noise_split():
    """sF = 0 with the walk, regime and jumps all on the noise side is the
    engine today: the spread at 4 h matches market.ou's formula, and the
    band-inclusion share price_lib.simulate's agent-free paths give."""
    p = defaults()
    paths = split.simulate(split.current(p), 4.0, seed=5, paths=2000)
    assert paths.ln_p[:, -1].std() == pytest.approx(ou.sd_at(p, 4.0), rel=0.05)
    _, x_old = pl.simulate(p, pl.Flow(), 0.0, 4.0, seed=6, paths=2000)
    a, b = ou.band_share(paths.ln_p), ou.band_share(x_old)
    assert abs(a - b) < 4 * math.sqrt(a * (1 - a) / 1000)


def test_shock_heals_at_the_pull_rate():
    """A shock moves ln P alone. Paired with its unshocked twin on the same
    draws, the difference decays by (1 - kappa dt) a step, so a crash to
    -ln 2 is half closed after ln 2 / kappa hours, within a step."""
    s = split.from_price(defaults(), news=0.25, noise=0.23)
    t, gap = split.recovery(s, -0.693, at=0.5, hours=5.0, seed=7, paths=20)
    assert gap[0] == pytest.approx(-0.693)
    assert split.half_life(t, gap) == pytest.approx(math.log(2) / s.kappa, abs=2 * s.dt)


def test_shock_leaves_the_fundamental_alone():
    s = split.from_price(defaults(), news=0.25, noise=0.23)
    plain = split.simulate(s, 2.0, seed=8, paths=10)
    shocked = split.simulate(s, 2.0, seed=8, paths=10, shock=(1.0, -0.693))
    assert np.array_equal(plain.ln_f, shocked.ln_f)
    assert shocked.x[:, -1].mean() < plain.x[:, -1].mean() - 0.3


def test_simulation_is_seeded():
    s = split.from_price(defaults(), news=0.25, noise=0.23)
    a, b = split.simulate(s, 1.0, seed=9, paths=5), split.simulate(s, 1.0, seed=9, paths=5)
    assert np.array_equal(a.ln_p, b.ln_p) and a.ln_p.shape == (5, 361)


def test_variance_ratio_is_one_for_a_walk_and_below_for_mean_reversion():
    """Returns with no memory add up: q days have q times one day's
    variance, ratio 1. A gap pulled back cancels part of the moves, ratio
    under 1, by the amount variance_ratio_model gives."""
    rng = np.random.default_rng(10)
    assert moments.variance_ratio(rng.normal(0, 0.04, 20000), 30) == pytest.approx(1.0, abs=0.08)
    s = split.Split(news=0.25, noise=0.82, kappa=8.0)
    r = np.diff(split.simulate(s, 4.0, seed=11, paths=200).ln_p, axis=1)
    got = np.mean([moments.variance_ratio(row, 30) for row in r])
    assert split.variance_ratio_model(s, 30) < 0.85
    assert got == pytest.approx(split.variance_ratio_model(s, 30), abs=0.04)


def test_step_sd_leaves_the_regime_drift_out():
    """The regime drift moves a step by drift dt, not by a shock of
    sqrt(dt): it widens the spread over hours (extras_rate) but adds next
    to nothing to one step's variance, so step_sd is the walk's and the
    jumps' alone and matches simulated step returns."""
    s = split.current(defaults())
    r = np.diff(split.simulate(s, 4.0, seed=12, paths=200).ln_p, axis=1)
    assert split.step_sd(s) == pytest.approx(r.std(), rel=0.01)
    assert split.step_sd(s) == pytest.approx(math.sqrt((0.8 ** 2 + s.jump_rate * s.jump_sd ** 2) / 360), rel=1e-9)


# The calm walk's scale: depth.calm_scale for the whole step thinning at
# dmin 0.6 with a one-step window and the trading clock at shape 1.5
# (depth.ipynb section 7's method), the factor on news, noise and jumps
# that keeps the thinned, clocked walk's step sd at real ADA's.
CALM = 0.8491
B_JUMP_SD = 0.08


def b_split():
    """noise.ipynb's option B: real ADA's step variance, a gap spread of 0.3
    at the default kappa, the rest news; regime off, jumps on the news, of
    sd B_JUMP_SD."""
    import os
    from market import data
    p = pl.with_(defaults(), jump_sd=B_JUMP_SD)
    d = data.load_daily(os.path.join(os.path.dirname(__file__), "..", "data", "ada_daily.json"))
    r, _ = data.daily_returns(d)
    total = moments.sd(r) ** 2 / p.dt
    sn = split.noise_for(0.3, p.kappa)
    return split.from_price(pl.with_(p, drift=0.0), news=math.sqrt(total - sn ** 2 - split.jumps_var(split.current(p))), noise=sn)


def test_shipped_profile_is_option_b():
    """profiles/m1.yaml walks noise.ipynb's option B scaled by CALM, to the
    four places the profile keeps: the book thins in turmoil (its depth
    section) and steps take a trading clock (activity), and the scaled walk
    keeps real ADA's step sd with them."""
    s, b = split.from_markets(guide_lib.markets_params()), b_split()
    assert (s.news, s.noise, s.jump_sd) == (pytest.approx(CALM * b.news, abs=5e-5), pytest.approx(CALM * b.noise, abs=5e-5),
                                            pytest.approx(CALM * b.jump_sd, abs=5e-6))
    assert (s.kappa, s.trend, s.drift, s.jump_rate, s.jump_mean, s.extras, s.step) == \
        (b.kappa, b.trend, b.drift, b.jump_rate, b.jump_mean, b.extras, b.step)
    assert guide_lib.markets_params()["ada"]["depth"] == {"min": 0.6, "window": 10}
    assert s.activity == 1.5


def go_fixture():
    import json
    import os
    with open(os.path.join(os.path.dirname(__file__), "fixtures", "price", "split.json")) as f:
        return json.load(f)


def summaries(ps, hour):
    """The Go fixture's per-path summaries of split paths ps."""
    widest = lambda k: np.abs(ps.ln_p[:, :k + 1] - ps.ln_p[:, :1]).max(axis=1)
    r = np.diff(ps.ln_p, axis=1)
    return {"step_sd": r.std(axis=1), "news_sd": np.diff(ps.ln_f, axis=1).std(axis=1),
            "tail": np.array([moments.tail_ratio(x) for x in r]), "kurtosis": np.array([moments.kurtosis(x) for x in r]),
            "x1": ps.x[:, hour], "x4": ps.x[:, -1], "f4": ps.ln_f[:, -1], "p4": ps.ln_p[:, -1],
            "in1": widest(hour) <= math.log(4), "in4": widest(ps.ln_p.shape[1] - 1) <= math.log(4)}


def test_go_walk_agrees_with_the_split():
    """internal/market walks the same process as split.simulate: on the
    fixture TestLabSplitFixture writes (200 seeds of the default market, its
    trading clock on, no trades), every summary's mean, the step's tail
    ratio and kurtosis among them, the gap's and the four-hour moves'
    spread, and the band shares agree with 4,000 split paths within four
    standard errors of their difference."""
    fx = go_fixture()
    a = fx["ada"]
    s = split.Split(news=a["news_vol"], noise=a["noise_vol"], kappa=a["kappa"], trend=a["trend"], drift=a["drift"],
                    regime_rate=a["regime_rate"], jump_rate=a["jump_rate"], jump_mean=a["jump_mean"],
                    jump_sd=a["jump_sd"], extras="news", step=fx["step"], activity=a["activity"])
    assert s == split.from_markets(guide_lib.markets_params())
    hour = int(round(1 / s.dt))
    lab = summaries(split.simulate(s, fx["hours"], seed=11, paths=4000), hour)
    go = {k: np.array([p[k] for p in fx["paths"]], dtype=float) for k in lab}
    for k in lab:
        g, l = go[k], lab[k].astype(float)
        se = math.sqrt(g.var() / len(g) + l.var() / len(l))
        assert abs(g.mean() - l.mean()) <= 4 * se, (k, g.mean(), l.mean(), se)
    for k in ("x1", "x4", "f4", "p4"):
        g, l = go[k], lab[k]
        # The sd of n normal draws has a standard error of about sd / sqrt(2n).
        se = math.sqrt(g.std() ** 2 / (2 * len(g)) + l.std() ** 2 / (2 * len(l)))
        assert abs(g.std() - l.std()) <= 4 * se, (k, g.std(), l.std(), se)
    assert go["step_sd"].mean() == pytest.approx(split.step_sd(s), rel=0.01)
    assert go["x4"].std() == pytest.approx(split.gap_sd(s), rel=0.15)


def test_activity_makes_a_step_laplace_at_shape_one():
    """A Gamma(1) variance per step makes a Gaussian step Laplace: the
    99th over 75th percentile of |r| is ln 100 / ln 4, not the Gaussian's
    2.24, and the step sd is unchanged because the variance's mean is 1."""
    s = split.Split(news=0.6, noise=0.2, kappa=0.0)
    plain = np.diff(split.simulate(s, 40.0, seed=12, paths=20).ln_p, axis=1).ravel()
    busy = np.diff(split.simulate(replace(s, activity=1.0), 40.0, seed=12, paths=20).ln_p, axis=1).ravel()
    assert moments.tail_ratio(plain) == pytest.approx(2.24, abs=0.05)
    assert moments.tail_ratio(busy) == pytest.approx(math.log(100) / math.log(4), abs=0.08)
    assert np.std(busy) == pytest.approx(split.step_sd(s), rel=0.03)


def test_activity_leaves_the_walk_draws_alone():
    """Activity draws from a stream of its own, so turning it on leaves
    the jumps where they were: a fundamental that only jumps follows the
    same path with and without it, and only the scaled noise differs."""
    s = split.Split(news=0.0, noise=0.2, kappa=0.0, jump_rate=30.0, jump_sd=0.1)
    a = split.simulate(s, 2.0, seed=13, paths=4)
    b = split.simulate(replace(s, activity=1.5), 2.0, seed=13, paths=4)
    assert np.array_equal(a.ln_f, b.ln_f)
    assert not np.array_equal(a.ln_p, b.ln_p)
