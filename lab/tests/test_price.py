"""price_lib: the mean-field ODE, its fixed point and eigenvalue, the
Euler-Maruyama paths, and the run fixture price_run.py writes."""

import math
import os

import numpy as np
import pytest

import guide_lib
import price_lib as pl
from helpers import HERE

RUN = os.path.join(HERE, "fixtures", "price", "run.json")


def params(**kw):
    return pl.with_(pl.from_markets(guide_lib.markets_params()), **kw)


def test_defaults_come_from_m1():
    p = params()
    assert p.depth > 0 and p.impact > 0 and p.kappa > 0 and p.jump_mean == 0
    assert p.n == 360


def test_fixed_point_balances_standing_flow_against_the_pull():
    """A standing net buy holds the price above the fundamental where the
    pull cancels it: kappa x* = n impact tanh(base / depth)."""
    p = params()
    f = pl.Flow(base=100.0)
    x = pl.fixed_point(p, f)
    assert x == pytest.approx(p.n * p.impact * math.tanh(100 / p.depth) / p.kappa, rel=1e-9)
    assert abs(pl.drift(p, f, x)) < 1e-9


def test_eigenvalue_and_half_life():
    """With no standing flow the fixed point is the fundamental, and dip
    buying adds n impact dip / depth to kappa's restoring rate."""
    p = params()
    f = pl.Flow(dip_full=400.0, dip_share=0.5)
    a = pl.eigenvalue(p, f, pl.fixed_point(p, f))
    assert a == pytest.approx(-p.kappa - p.n * p.impact * 200 / p.depth)
    assert pl.half_life(p, f) == pytest.approx(math.log(2) / -a)
    assert pl.half_life(p, pl.Flow(dip_full=800.0)) < pl.half_life(p, f) < pl.half_life(p, pl.Flow())


def test_recovery_curve_decays_at_the_eigenvalue():
    p = params()
    f = pl.Flow(dip_full=300.0)
    t, x = pl.recover(p, f, -0.01, 2.0)
    a = pl.eigenvalue(p, f, 0.0)
    assert x[-1] == pytest.approx(-0.01 * math.exp(a * t[-1]), rel=0.02)


def test_no_restoring_force_has_no_fixed_point():
    with pytest.raises(ValueError):
        pl.fixed_point(params(kappa=0.0), pl.Flow(base=10.0))


def test_simulation_is_seeded_and_feedback_tightens_the_spread():
    p = params()
    a = pl.simulate(p, pl.Flow(), 0.0, 1.0, seed=3, paths=4)[1]
    assert np.array_equal(a, pl.simulate(p, pl.Flow(), 0.0, 1.0, seed=3, paths=4)[1])
    loose = pl.simulate(p, pl.Flow(), 0.0, 24.0, seed=5, paths=200)[1][:, -1].std()
    tight = pl.simulate(p, pl.Flow(dip_full=2000.0, take=2000.0), 0.0, 24.0, seed=5, paths=200)[1][:, -1].std()
    assert tight < loose


def test_run_fixture_has_flow_and_quotes():
    run = pl.load_run(RUN)
    assert len(run.quote_hours) > 100 and len(run.moves) > 100
    steps, net = run.flow()
    assert (net != 0).sum() == len(run.moves)
    _, lp = run.log_price()
    assert np.isfinite(lp).all()
    f, fit = pl.fit_flow(run, run.quote_ada[0])
    assert fit["steps"] == len(steps) - 1 and np.isfinite([f.base, f.dip, f.take]).all()
