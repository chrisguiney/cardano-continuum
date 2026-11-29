"""price_lib: the mean-field ODEs with the baseline, their rates and
residual, the Euler-Maruyama paths, and the run fixture price_run.py
writes."""

import math
import os

import numpy as np
import pytest

import guide_lib
import price_lib as pl
from helpers import HERE

RUN = os.path.join(HERE, "fixtures", "price", "run.json")


def params(**kw):
    return pl.with_(pl.from_markets(pl.before_split(guide_lib.markets_params())), **kw)


def test_defaults_come_from_m1():
    p = params()
    assert p.wallet_depth > 0 and p.baseline > 0 and p.average > 0 and p.impact > 0 and p.kappa > 0
    assert p.jump_mean == 0 and p.n == 360
    assert p.depth == p.wallet_depth * p.wallets


def test_raw_flow_ratchets_a_standing_buy():
    """Against the raw flow a standing net buy holds the price above the
    fundamental where the pull cancels it, kappa x* = n impact tanh(base /
    depth); the baseline absorbs the same buy, so the recovery curve from
    the fundamental stays there."""
    p = params()
    f = pl.Flow(base=100.0)
    x = pl.fixed_point_raw(p, f)
    assert x == pytest.approx(p.n * p.impact * math.tanh(100 / p.depth) / p.kappa, rel=1e-9)
    _, xs = pl.recover(p, f, 0.0, 4.0)
    assert np.abs(xs).max() < 1e-12


def test_rates_are_the_flow_and_the_weakened_pull():
    """The fast rate is about c dip + 1/tau and the slow one about kappa /
    (1 + c dip tau); their product is kappa / tau exactly (the jacobian's
    determinant). The approximations hold for a pull weak against the
    flow."""
    p = params(kappa=0.05, impact=0.2)
    f = pl.Flow(dip_full=400.0)
    fast, slow = pl.rates(p, f)
    assert fast * slow == pytest.approx(p.kappa / p.tau, rel=1e-9)
    assert fast == pytest.approx(p.c * f.dip + 1 / p.tau + p.kappa, rel=0.05)
    assert slow == pytest.approx(p.kappa / (1 + p.c * f.dip * p.tau), rel=0.05)
    assert slow < p.kappa < fast


def test_without_kappa_the_flow_leaves_the_residual():
    """With no pull a crash recovers to the residual 1 / (1 + c dip tau) of
    its size and stays there."""
    p = params(kappa=0.0, impact=0.001)
    f = pl.Flow(dip_full=300.0)
    _, x = pl.recover(p, f, -0.05, 24.0 * p.tau)
    assert x[-1] == pytest.approx(-0.05 * pl.residual(p, f), rel=0.05)


def test_half_life_falls_with_dip_buying():
    """With no pull the flow alone halves a crash only when its gain is high
    against the dip slope; more dip buying halves it sooner, none never."""
    p = params(kappa=0.0, impact=0.2)
    slow, fast = pl.half_life(p, pl.Flow(dip_full=100.0)), pl.half_life(p, pl.Flow(dip_full=800.0))
    assert fast < slow
    assert pl.half_life(p, pl.Flow()) == math.inf


def test_simulation_is_seeded_and_feedback_tightens_the_spread():
    p = params()
    a = pl.simulate(p, pl.Flow(), 0.0, 1.0, seed=3, paths=4)[1]
    assert np.array_equal(a, pl.simulate(p, pl.Flow(), 0.0, 1.0, seed=3, paths=4)[1])
    loose = pl.simulate(p, pl.Flow(), 0.0, 4.0, seed=5, paths=200)[1][:, -1].std()
    tight = pl.simulate(p, pl.Flow(dip_full=2000.0, take=2000.0), 0.0, 4.0, seed=5, paths=200)[1][:, -1].std()
    assert tight < loose


def test_run_fixture_has_flow_and_quotes():
    run = pl.load_run(RUN)
    assert len(run.quote_hours) > 100 and len(run.moves) > 100
    assert run.moves.shape[1] == 8 and (run.moves[:, 5] > 0).all()
    steps, net = run.flow()
    _, lp = run.log_price()
    assert np.isfinite(lp).all()
    f, fit = pl.fit_flow(run, run.quote_ada[0], params().average)
    assert fit["steps"] == len(steps) - 1 and np.isfinite([fit["excess"], f.dip, f.take]).all()
