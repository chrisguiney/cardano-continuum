"""lab/market: the stylized-fact moments, their block-bootstrap errors, the
GARCH(1,1) null model, the OU arithmetic of the price's range, the engine
targets read from run summaries, and the scorecard J = g' W g."""

import json
import math
import os

import numpy as np
import pytest

import guide_lib
import price_lib as pl
from helpers import LAB
from market import data, engine, garch, moments, ou, score

DAILY = os.path.join(LAB, "data", "ada_daily.json")


def gaussian(n, sd=0.03, seed=1):
    return np.random.default_rng(seed).normal(0.0, sd, n)


def known_garch(n=6000, seed=3):
    g = garch.Garch(omega=2e-5, alpha=0.10, beta=0.85)
    return g, garch.simulate(g, n, seed=seed)


# moments

def test_log_returns_invert_a_cumulative_sum():
    r = gaussian(50)
    p = 0.5 * np.exp(np.concatenate([[0.0], np.cumsum(r)]))
    assert np.allclose(moments.log_returns(p), r)


def test_sd_of_iid_gaussian_matches():
    assert moments.sd(gaussian(20000, sd=0.03)) == pytest.approx(0.03, rel=0.02)


def test_tail_ratio_is_gaussian_constant_and_grows_with_fat_tails():
    """For a Gaussian the 99th over the 75th percentile of |r| is
    2.576 / 1.150 = 2.24, whatever the sd; a Student t with 3 degrees of
    freedom has fatter tails, so a larger ratio."""
    assert moments.tail_ratio(gaussian(200000, sd=0.5)) == pytest.approx(2.24, rel=0.02)
    t3 = np.random.default_rng(2).standard_t(3, 200000)
    assert moments.tail_ratio(t3) > 2.8


def test_hill_recovers_a_pareto_index():
    x = np.random.default_rng(4).pareto(3.0, 100000) + 1.0
    assert moments.hill(x, top=0.02) == pytest.approx(3.0, rel=0.08)


def test_acf_is_zero_for_iid_and_phi_for_ar1():
    assert abs(moments.acf(gaussian(20000), 1)) < 0.03
    rng = np.random.default_rng(5)
    x = np.zeros(20000)
    for k in range(1, len(x)):
        x[k] = 0.5 * x[k - 1] + rng.standard_normal()
    assert moments.acf(x, 1) == pytest.approx(0.5, abs=0.03)


def test_abs_acf_of_garch_is_positive_and_of_iid_is_not():
    _, r = known_garch()
    assert moments.acf(np.abs(r), 1) > 0.1 and moments.acf(np.abs(r), 5) > 0.05
    assert abs(moments.acf(np.abs(gaussian(6000)), 1)) < 0.05


def test_vol_corr_sees_volume_rise_with_moves():
    rng = np.random.default_rng(6)
    r = gaussian(5000)
    v = np.exp(20 + 30 * np.abs(r) + 0.2 * rng.standard_normal(5000))
    assert moments.vol_corr(r, v) > 0.5
    assert abs(moments.vol_corr(r, np.exp(rng.standard_normal(5000)))) < 0.05


def test_moments_has_every_name_and_nan_without_volume():
    m = moments.moments(gaussian(1000))
    assert list(m) == list(moments.NAMES)
    assert math.isnan(m["vol_corr"]) and all(math.isfinite(m[k]) for k in moments.NAMES if k != "vol_corr")


def test_bootstrap_se_shrinks_with_n():
    """A standard error falls as one over the square root of the sample:
    eight times the data, about a third of the error."""
    small = moments.bootstrap(gaussian(400), reps=400, seed=1)
    large = moments.bootstrap(gaussian(3200), reps=400, seed=1)
    i = moments.NAMES.index("sd")
    ratio = small.std(axis=0)[i] / large.std(axis=0)[i]
    assert ratio == pytest.approx(math.sqrt(8), rel=0.3)


def test_bootstrap_is_seeded_and_keeps_clustering_in_blocks():
    """Blocks keep neighbours together, so a resample of a clustered series
    still has |r| autocorrelation; resampling single days would erase it."""
    _, r = known_garch(2000)
    a = moments.bootstrap(r, reps=50, seed=7)
    assert np.array_equal(a, moments.bootstrap(r, reps=50, seed=7), equal_nan=True)
    i = moments.NAMES.index("acf_abs1")
    assert np.nanmean(a[:, i]) > 0.5 * moments.acf(np.abs(r), 1)
    singles = moments.bootstrap(r, reps=50, seed=7, block=1)
    assert abs(np.nanmean(singles[:, i])) < 0.05


# GARCH

def test_garch_variance_is_omega_over_one_minus_persistence():
    g, r = known_garch(200000, seed=8)
    assert r.var() == pytest.approx(g.variance, rel=0.06)


def test_garch_mle_recovers_known_parameters():
    g, r = known_garch(8000, seed=9)
    fit = garch.fit(r)
    assert fit.alpha == pytest.approx(g.alpha, abs=0.04)
    assert fit.beta == pytest.approx(g.beta, abs=0.06)
    assert fit.alpha + fit.beta == pytest.approx(g.alpha + g.beta, abs=0.03)
    assert garch.nll(fit, r) <= garch.nll(g, r) + 1e-6


def test_garch_simulation_is_seeded():
    g = garch.Garch(omega=1e-5, alpha=0.05, beta=0.9)
    assert np.array_equal(garch.simulate(g, 100, seed=1), garch.simulate(g, 100, seed=1))


# OU arithmetic of the range

def m1():
    return pl.from_markets(pl.before_split(guide_lib.markets_params()))


def test_noise_rate_and_stationary_sd_at_the_defaults():
    """The old single-vol walk at vol 0.8, with m1's calm jumps (sd
    0.06918, 0.8647 of 0.08: the book thins in turmoil)."""
    p = m1()
    rate = 0.64 + 0.16 / 2 + 3 * 0.06918 ** 2
    assert ou.noise_rate(p) == pytest.approx(rate, rel=1e-9)
    assert ou.stationary_sd(p) == pytest.approx(math.sqrt(rate / 0.6), rel=1e-9)
    assert ou.sd_at(pl.with_(p, kappa=0.0), 4.0) == pytest.approx(math.sqrt(rate * 4), rel=1e-9)
    assert ou.sd_at(p, 1e6) == pytest.approx(ou.stationary_sd(p), rel=1e-9)


def test_monte_carlo_sd_matches_the_formula():
    """price_lib.simulate with no flow is the walk and the pull alone; its
    spread across paths at 4 h is the OU sd at 4 h."""
    p = m1()
    _, x = pl.simulate(p, pl.Flow(), 0.0, 4.0, seed=12, paths=600)
    assert x[:, -1].std() == pytest.approx(ou.sd_at(p, 4.0), rel=0.1)


def test_band_share_counts_paths_that_never_leave():
    x = np.array([[0.0, 0.5, -0.5], [0.0, 2.0, 0.0], [0.0, -1.0, -1.5]])
    assert ou.band_share(x, lo=0.25, hi=4.0) == pytest.approx(1 / 3)
    assert np.allclose(ou.range_ratio(x), np.exp([1.0, 2.0, 1.5]))


def test_wilson_interval_covers_and_tightens():
    lo, hi = ou.wilson(20, 100)
    assert lo < 0.2 < hi
    lo2, hi2 = ou.wilson(200, 1000)
    assert hi2 - lo2 < hi - lo
    assert ou.wilson(0, 50)[0] == 0.0


# engine targets

def moves_of(r, impact, pull, start=0.15, buy=10.0, sell=5.0):
    """Price records [step, ADA, bought, sold, base, depth, impact, pull]
    for a path of step returns r."""
    ada = start * np.exp(np.cumsum(r))
    n = len(r)
    return np.column_stack([np.arange(1, n + 1), ada, np.full(n, buy), np.full(n, sell),
                            np.zeros(n), np.full(n, 4000.0), impact, pull])


def test_step_returns_skip_gaps_between_records():
    m = moves_of(np.full(5, 0.01), np.zeros(5), np.zeros(5))
    m = np.delete(m, 2, axis=0)
    r, v, imp = engine.step_returns(m)
    assert np.allclose(r, 0.01) and len(r) == 2
    assert np.allclose(v, 15.0) and len(imp) == 2


def test_impact_share_is_its_variance_over_the_returns():
    rng = np.random.default_rng(13)
    walk, imp = rng.normal(0, 0.04, 5000), rng.normal(0, 0.004, 5000)
    m = moves_of(walk + imp, imp, np.zeros(5000))
    assert engine.impact_share(m) == pytest.approx(0.01 / (1 + 0.01), rel=0.1)


def test_recovery_half_life_and_flow_share_from_a_paired_run():
    """The shocked run less the unshocked one, both with the same walk: the
    gap opens at the shock and closes by the extra impact and pull. Here
    each step closes 1% of the gap, three quarters of it by flow."""
    n, at = 1440, 360
    base = moves_of(np.zeros(n), np.zeros(n), np.zeros(n))
    gap = np.zeros(n)
    imp, pull = np.zeros(n), np.zeros(n)
    gap[at - 1] = -0.693
    for k in range(at, n):
        close = -0.01 * gap[k - 1]
        imp[k], pull[k] = 0.75 * close, 0.25 * close
        gap[k] = gap[k - 1] + close
    shocked = base.copy()
    shocked[:, 1] *= np.exp(gap)
    shocked[:, 6], shocked[:, 7] = imp, pull
    rec = engine.recovery(base, shocked, shock_step=at, step=10.0)
    assert rec["half_life"] == pytest.approx(math.log(2) / -math.log(0.99) * 10 / 3600, rel=0.05)
    assert rec["flow_share"] == pytest.approx(0.75, rel=1e-6)
    assert rec["gap0"] == pytest.approx(-0.693, rel=1e-6)


def test_recovery_without_closing_has_no_half_life():
    n, at = 720, 360
    base = moves_of(np.zeros(n), np.zeros(n), np.zeros(n))
    shocked = base.copy()
    shocked[at - 1:, 1] *= 0.5
    assert math.isinf(engine.recovery(base, shocked, shock_step=at, step=10.0)["half_life"])


# scorecard

def test_j_is_zero_at_the_target_and_quadratic_off_it():
    target = np.array([0.04, 2.5, 0.0])
    w = np.diag([1 / 0.01 ** 2, 1 / 0.2 ** 2, 1 / 0.05 ** 2])
    assert score.objective(target, target, w) == 0.0
    one = score.objective(target + [0.01, 0, 0], target, w)
    assert one == pytest.approx(1.0) and score.objective(target + [0.02, 0, 0], target, w) == pytest.approx(4.0)


def test_scorecard_rows_and_split():
    names = ["a", "b"]
    sims = np.array([[1.0, 5.0], [1.2, 6.0], [0.8, 7.0], [1.0, 6.0]])
    card = score.scorecard(sims, np.array([1.0, 0.0]), np.array([0.1, 0.1]), names)
    assert [row["moment"] for row in card["rows"]] == names
    assert card["rows"][0]["within"] and not card["rows"][1]["within"]
    assert card["J"] > 1000
    tune, held = score.split([1, 2, 3, 4, 5, 6], held=2)
    assert tune == [1, 2, 3, 4] and held == [5, 6]


def test_weights_invert_the_covariance_and_skip_missing():
    cov = np.array([[4.0, 0.0], [0.0, 1.0]])
    assert np.allclose(score.weights(cov), [[0.25, 0], [0, 1]])
    g = np.array([2.0, np.nan])
    assert score.objective(g, np.zeros(2), score.weights(cov)) == pytest.approx(1.0)


# data

def test_committed_daily_series_loads():
    d = data.load_daily(DAILY)
    assert len(d["price"]) >= 300 and (d["price"] > 0).all() and (d["volume"] > 0).all()
    assert len(d["dates"]) == len(d["price"]) == len(d["volume"])
    with open(DAILY) as fh:
        meta = json.load(fh)
    assert "CoinGecko" in meta["source"] and meta["fetched"]


# market_run: counting a run's trading records

def test_market_counts_floats_dry_decisions_and_refused_tranches():
    import market_run

    def rec(kind, at, body):
        return {"kind": kind, "at": at, "body": body}

    recs = [
        rec("IntentChosen", 10, {"intent": {"kind": "idle"}, "position": {"dry": False}}),
        rec("IntentChosen", 3_600_020, {"intent": {"kind": "idle"}, "position": {"dry": True}}),
        rec("IntentChosen", 30, {"intent": {"kind": "buy_ada"}, "position": {}}),
        rec("Traded", 40, {"side": "buy", "exchange": "north", "lovelace": 3_000_000, "fee": 500_000}),
        rec("Traded", 50, {"side": "sell", "exchange": "north", "lovelace": 1_000_000}),
        rec("Invested", 60, {}),
        rec("Skipped", 70, {"kind": "invest", "why": "no exchange with free ADA quotes the wallet's currencies"}),
        rec("Skipped", 80, {"kind": "invest", "why": "tranche below the minimum trade"}),
    ]
    ex = [{"name": "north", "float": 50_000_000_000}, {"name": "harbor", "float": 50_000_000_000}]
    c = market_run.count(recs, ex, wallet_depth=40)
    assert c["decisions"] == 3 and c["decisions_dry"] == 1
    assert c["seen"][:13] == [2] + [0] * 11 + [1] and c["dry_seen"][12] == 1 and len(c["seen"]) == 48
    assert c["drained_by_bin"][0] == 2.5 and c["drained_by_bin"][-1] == 2.5
    assert c["net_out"] == {"north": 2.5, "harbor": 0.0}
    assert c["floats"] == 100_000 and c["float_each"] == 50_000
    assert c["invested"] == 1 and c["invest_dry"] == 1 and c["invest_small"] == 1
    assert c["wallet_depth"] == 40


def test_market_counts_the_agendas_traded_volume_by_step():
    """The ADA the agendas' own trades filled, by the step they were
    submitted in (the step a Price record's buy and sell count them in),
    and how many: a buy gross of its withdrawal fee, as the price's volume
    counts it. A household's tranche into a wallet that decided a buy at
    the same time, a forced sale and a sell-out made no agenda choice and
    are left out."""
    import market_run

    def rec(kind, at, actor, body):
        return {"kind": kind, "at": at, "actor": actor, "body": body}

    recs = [
        rec("IntentChosen", 12_000, 5, {"intent": {"kind": "sell_ada"}}),
        rec("Submitted", 12_000, 5, {"intent": 1}),
        rec("IntentChosen", 25_000, 6, {"intent": {"kind": "buy_ada"}}),
        rec("Submitted", 25_000, 201, {"intent": 2}),
        rec("Submitted", 25_000, 201, {"intent": 3}),
        rec("Invested", 25_000, 6, {"intent": 3}),
        rec("Submitted", 31_000, 8, {"intent": 4}),
        rec("IntentChosen", 32_000, 9, {"intent": {"kind": "buy_ada"}}),
        rec("Submitted", 32_000, 202, {"intent": 5}),
        rec("Traded", 72_000, 5, {"intent": 1, "side": "sell", "exchange": "north", "lovelace": 3_000_000}),
        rec("Traded", 85_000, 6, {"intent": 2, "side": "buy", "exchange": "north", "lovelace": 2_000_000, "fee": 500_000}),
        rec("Traded", 85_000, 6, {"intent": 3, "side": "buy", "exchange": "north", "lovelace": 9_000_000, "fee": 500_000}),
        rec("Traded", 91_000, 8, {"intent": 4, "side": "sell", "exchange": "north", "lovelace": 5_000_000}),
        rec("Traded", 92_000, 9, {"intent": 5, "side": "buy", "exchange": "north", "lovelace": 1_000_000}),
    ]
    c = market_run.count(recs, [{"name": "north", "float": 50_000_000_000}], wallet_depth=40)
    assert c["chosen_volume"][:4] == [0.0, 3.0, 2.5, 1.0]
    assert c["chosen_trades"][:4] == [0, 1, 1, 1]
    assert len(c["chosen_volume"]) == len(c["chosen_trades"]) == int(market_run.RUN_HOURS * 360)


def test_price_targets_score_vol_corr_on_the_agendas_trades():
    """vol_corr reads the agendas' trade count when the summary has it
    (the population the excitation drives, at the size of trade a day of
    real volume averages out), paired as the price's volume is, step k's
    flow with the return into step k + 1; vol_corr_ada keeps the agendas'
    traded ADA and vol_corr_all the whole filled volume."""
    rng = np.random.default_rng(21)
    n = 3000
    r = rng.normal(0, 0.04, n)
    m = moves_of(r, np.zeros(n), np.zeros(n))
    m[:, 2] = np.exp(rng.normal(8, 1, n))
    chosen = np.zeros(n + 1)
    chosen[:n] = np.exp(3 + 20 * np.abs(r))
    trades = np.zeros(n + 1, dtype=int)
    trades[:n] = 1 + np.round(10 * np.abs(r) / 0.04)
    chosen[:n] *= np.exp(rng.normal(0, 3, n))
    out = engine.price_targets(m, 1.0, chosen=(chosen, trades))
    assert out["vol_corr"] > 0.6 and out["vol_corr_ada"] < 0.5 and abs(out["vol_corr_all"]) < 0.06
    assert engine.price_targets(m, 1.0)["vol_corr"] == pytest.approx(out["vol_corr_all"], rel=1e-12)


def test_market_counts_idle_wakes_as_the_decisions_they_replace():
    import market_run

    def rec(kind, at, body):
        return {"kind": kind, "at": at, "body": body}

    idle = {"intent": {"kind": "idle"}}
    each = [
        rec("IntentChosen", 10, {**idle, "position": {"dry": False}}),
        rec("IntentChosen", 299_999, {**idle, "position": {"dry": True}}),
        rec("IntentChosen", 300_000, idle),
        rec("IntentChosen", 3_600_020, {**idle, "position": {"dry": True, "gain": -0.5}}),
        rec("IntentChosen", 3_600_030, {"intent": {"kind": "buy_ada"}, "position": {}}),
    ]
    runs = [
        rec("IdleWakes", 3_600_030, {"count": 4, "from": 10, "to": 3_600_020,
                                     "gaps": [299_989, 1, 3_300_020], "marks": "01-3", "last": idle}),
        rec("IdleWakes", 3_600_030, {"count": 2, "from": 50, "to": 60, "gaps": [10], "last": idle}),
        each[-1],
    ]
    ex = [{"name": "north", "float": 50_000_000_000}]
    want, got = market_run.count(each, ex, wallet_depth=40), market_run.count(runs, ex, wallet_depth=40)
    assert got == want
    assert got["decisions"] == 4 and got["decisions_dry"] == 2 and got["seen"][:2] == [2, 0]


def test_market_counts_odean_from_trades_and_the_wakes_that_held():
    """Odean's counts by agenda: a realised gain or loss is a settled sale
    (Traded) above or below its basis; a paper one is a wake that read a
    position and did not sell, an IntentChosen of any other kind or an
    idle wake, whose mark carries the gain's sign (4 above, 8 below). The
    agenda is read off the decisions' idle score. The decided variant
    counts the agenda's sell decisions as the realised ones instead."""
    import market_run

    def rec(kind, at, actor, body):
        return {"kind": kind, "at": at, "actor": actor, "body": body}

    trader = [{"kind": "idle", "value": 0.5, "why": "profit seeker waits"}]
    holder = [{"kind": "idle", "value": 1, "why": "holder waits"}]
    recs = [
        rec("IntentChosen", 10, 7, {"intent": {"kind": "sell_ada"}, "scores": trader, "position": {"gain": 0.2}}),
        rec("IntentChosen", 11, 7, {"intent": {"kind": "buy_ada"}, "scores": trader, "position": {"gain": -0.1}}),
        rec("IntentChosen", 12, 7, {"intent": {"kind": "sell_ada"}, "scores": trader, "position": {"gain": -0.3}}),
        rec("IdleWakes", 20, 7, {"count": 4, "from": 13, "to": 16, "gaps": [1, 1, 1], "marks": "4:-0",
                                 "last": {"intent": {"kind": "idle"}, "scores": trader}}),
        rec("IntentChosen", 30, 9, {"intent": {"kind": "send"}, "scores": holder, "position": {"gain": 0.1}}),
        rec("Traded", 40, 7, {"side": "sell", "exchange": "north", "lovelace": 1, "gain": 0.19}),
        rec("Traded", 41, 7, {"side": "sell", "exchange": "north", "lovelace": 1, "gain": -0.31}),
        rec("Traded", 42, 9, {"side": "sell", "exchange": "north", "lovelace": 1, "gain": -0.05}),
        rec("Traded", 43, 9, {"side": "buy", "exchange": "north", "lovelace": 1}),
    ]
    ex = [{"name": "north", "float": 50_000_000_000}]
    c = market_run.count(recs, ex, wallet_depth=40)
    # realised gains, paper gains, realised losses, paper losses
    assert c["odean"] == {"profit": [1, 1, 1, 2], "hodl": [0, 1, 1, 0]}
    assert c["odean_decided"] == {"profit": [1, 1, 1, 2], "hodl": [0, 1, 0, 0]}


def test_odean_ratio_and_the_dip_slope_of_the_wanted_flow():
    from market import engine

    assert engine.odean([3, 7, 1, 9]) == pytest.approx((0.3, 0.1, 3.0))
    assert math.isnan(engine.odean([0, 0, 1, 1])[2])
    pooled = engine.odean_of({"profit": [3, 7, 1, 9], "hodl": [1, 1, 1, 1]})
    assert pooled == pytest.approx(engine.odean([4, 8, 2, 10]))
    # The wanted net flow per wallet leans 2 ADA a step per unit of log gap
    # below the moving average and nothing above it: the slope is 2.
    rng = np.random.default_rng(1)
    lp = np.cumsum(rng.normal(0, 0.05, 400))
    beta = -math.expm1(-10 / 7200)
    mean = np.zeros_like(lp)
    for k in range(1, len(lp)):
        mean[k] = mean[k - 1] + beta * (lp[k] - mean[k - 1])
    gap = lp - mean
    wallets = 50
    moves = []
    for k in range(1, len(lp)):
        net = 2 * max(0.0, -gap[k - 1]) * wallets
        moves.append([k, math.exp(lp[k]), 0, 0, 0, 40 * wallets, 0, 0, 5 + net, 5, 0, 1, 0])
    assert engine.dip_slope(moves, start=1.0, average=7200, step=10, wallet_depth=40) == pytest.approx(2.0, abs=1e-6)


def test_market_counts_restocks_and_the_floats_they_found():
    """A Restocked body is the source's fan-out to exchanges (from the
    faucet's actor) or an exchange's return to it; its floats are shares of
    the exchanges' target."""
    import market_run

    recs = [
        {"kind": "Restocked", "at": 60_000, "body": {"from": market_run.SOURCE, "to": [1, 2], "amounts": [3_000_000, 1_000_000],
                                                     "floats": [25_000_000_000, 50_000_000_000]}},
        {"kind": "Restocked", "at": 120_000, "body": {"from": 2, "to": [market_run.SOURCE], "amounts": [2_000_000],
                                                      "floats": [75_000_000_000]}},
    ]
    ex = [{"name": "north", "float": 50_000_000_000}, {"name": "harbor", "float": 50_000_000_000}]
    r = market_run.count(recs, ex, wallet_depth=40)["restocks"]
    assert r == {"count": 2, "in": 4.0, "out": 2.0, "floats": [[60_000, 0.5], [60_000, 1.0], [120_000, 1.5]]}
    assert "restocks" not in market_run.count([], ex, wallet_depth=40)


def test_wanted_targets_measure_the_wanted_flow_and_the_float_band():
    """The wanted net buying is (want_buy - want_sell) / depth per step;
    brought back to the start price it is the S0 that rests the start; the
    refused share is the wanted buying the exchanges did not pay."""
    from market import engine

    #        step ada  buy sell base depth imp pull wb   ws  forced supply excess
    moves = [[1, 1.0, 30, 10, 0, 100, 0, 0, 60, 10, 5, 50, 0.0],
             [2, 2.0, 50, 10, 0, 100, 0, 0, 40, 20, 0, 50, -0.3]]
    floats = [[3_600_000 + i, f] for i, f in enumerate((0.5, 1.0, 1.5))] + [[0, 9.0]]
    t = engine.wanted_targets(moves, {"restocks": {"count": 3, "in": 4.0, "out": 1.0, "floats": floats}})
    assert t["want_buy"] == 100 and t["want_sell"] == 30 and t["forced"] == 5 and t["supply"] == 100
    assert t["refused_share"] == pytest.approx(0.2)
    assert t["wanted_net"] == pytest.approx(0.35) and t["wanted_net_early"] == pytest.approx(0.35)
    assert t["wanted_net_at_start"] == pytest.approx((0.5 + 0.2 * 2) / 2)
    assert t["supply_depths"] == pytest.approx(0.5)
    assert t["restocks"] == 3 and t["float_band"] == pytest.approx([0.525, 1.0, 1.475])
    assert engine.wanted_targets([m[:8] for m in moves], {}) == {}


# chain_depth_run: a run's printed report and the spread over seeds

REPORT = """epochs 24, actors 395 (genesis 204), blocks 1440, records 3289164
payments: submitted 37289, confirmed 34970, released 545, skipped 4516, pending 33
mistakes true: rejections BabbageOutputTooSmallUTxO=402 BadInputsUTxO=724 WrongNetwork=417; findings 0 (fatal 0); lost 1 lovelace
markets: buys bazaar=978 harbor=2180 north=2275 summit=1403; sells bazaar=1201 harbor=2849; births ARS=8
"""


def test_chain_depth_reads_payments_rejections_and_buys_from_the_report():
    import chain_depth_run

    r = chain_depth_run.report(REPORT)
    assert r == {"submitted": 37289, "confirmed": 34970, "released": 545,
                 "rejections": 402 + 724 + 417, "bad_inputs": 724, "buys": 978 + 2180 + 2275 + 1403}


def test_chain_depth_spread_skips_a_half_life_never_reached():
    import chain_depth_run

    rows = [{k: float(i) for k in chain_depth_run.FIELDS} for i in range(11)]
    rows[0]["half_life"] = None
    s = chain_depth_run.spread(rows)
    assert s["buys"] == {"median": 5.0, "p10": 1.0, "p90": 9.0, "n": 11}
    assert s["half_life"]["n"] == 10 and s["half_life"]["median"] == 5.5
