"""market.selling: the wallets' selling rule today (internal/agenda/trade.go
`sell`) against the proposed one (a smooth disposition effect and a
threshold panic that fires once per episode), in a vectorised agent-based
model on the news/noise walk.

The checks pin what the notebook leans on: today's score is linear and
uncapped in the loss, the proposed disposition curve has no step, a wallet
panics at most once per episode, the panic's loop gain stays under one for
the chosen threshold distribution (and a point mass breaks it), and with
no pull a crash stops falling within a bounded number of steps on every
seed."""

import math

import numpy as np
import pytest

import guide_lib
from market import selling, split

TRAITS = {"averse": 0.5, "impatience": selling.impatience(1.0)}


def world():
    return selling.from_m1()


# today's rule


def test_today_sell_is_linear_and_uncapped_in_the_loss():
    """Under water past LossGain a non-hodl wallet's score is panicScore *
    averse * impatience * (-gain / LossGain): twice the loss, twice the
    score, with no cap, so at 50% down it is several times the largest buy
    score (buyScore * trendCeil = 0.08)."""
    s = lambda g: float(selling.today_sell(np.array(g), TRAITS["averse"], TRAITS["impatience"], False))
    assert s(-0.4) == pytest.approx(2 * s(-0.2))
    assert s(-0.8) == pytest.approx(2 * s(-0.4))
    assert s(-0.99) > s(-0.8) > s(-0.5) > s(-0.25)
    assert s(-0.5) == pytest.approx(0.2 * 0.5 * selling.impatience(1.0) * 5)
    assert s(-0.5) > 3 * selling.BUY_MAX
    assert selling.BUY_MAX == pytest.approx(0.02 * 4)


def test_today_hodl_never_sells_past_the_loss_gate():
    """A hodl wallet holds for the recovery: its score is zero past -LossGain."""
    assert float(selling.today_sell(np.array(-0.5), 0.5, 0.5, True)) == 0.0
    assert float(selling.today_sell(np.array(-0.05), 0.5, 0.5, True)) == pytest.approx(0.01)


def test_today_sale_size_jumps_at_the_panic_gain():
    """internal/engine/internal/intent/choose.go: past -panicGain a sale is
    50-100% of the balance, otherwise 5-30%."""
    u = np.array([0.0, 1.0])
    assert selling.today_fraction(np.array([-0.2, -0.2]), u).tolist() == pytest.approx([0.5, 1.0])
    assert selling.today_fraction(np.array([-0.05, -0.05]), u).tolist() == pytest.approx([0.05, 0.30])


# the proposed rule


def test_disposition_is_continuous_with_no_step():
    """D(gain) is 1 at zero from both sides, rises smoothly with a gain and
    falls smoothly to d_loss with a loss: no step anywhere, where today's
    score steps at -LossGain and at takeGain."""
    p = selling.Proposed()
    for d in (0.0, 0.5, 0.7):
        eps = 1e-9
        assert selling.disposition(np.array(-eps), p.g_up, d, p.width) == pytest.approx(1.0, abs=1e-6)
        assert selling.disposition(np.array(eps), p.g_up, d, p.width) == pytest.approx(1.0, abs=1e-6)
        g = np.linspace(-0.95, 2.0, 30001)
        v = selling.disposition(g, p.g_up, d, p.width)
        jump = np.max(np.abs(np.diff(v)))
        slope = max(p.g_up, (1 - d) / p.width)
        assert jump <= slope * (g[1] - g[0]) * 1.0001
        assert selling.disposition(np.array(-0.9), p.g_up, d, p.width) == pytest.approx(d, abs=1e-6)
    today = selling.today_sell(g, 0.5, 0.5, False)
    assert np.max(np.abs(np.diff(today))) > 0.01


def test_proposed_loss_side_is_capped():
    """However deep the loss, the proposed non-panic score is h0 * d_loss:
    selling no longer grows with the depth of the loss."""
    p = selling.Proposed()
    v = selling.disposition(np.array([-0.3, -0.6, -0.95]), p.g_up, 0.6, p.width)
    assert np.allclose(v, 0.6, atol=0.01)


def test_each_wallet_panics_at_most_once_per_episode():
    """An episode is a run of steps in which a wallet's trigger holds. The
    wallet re-arms only after its refractory time and once the trigger has
    cleared, so it panics at most once in each, and two panics are at least
    the refractory time apart."""
    s = split.from_markets(guide_lib.markets_params())
    w = world()
    p = selling.Proposed(k_min=0.5, k_scale=0.5, refractory=2)
    run = selling.run(s, w, "proposed", prop=p, hours=1.5, paths=6, n_wallets=60, seed=3,
                      shock=(0.5, -0.69), record=True)
    trig, panic, gone = run.trigger, run.panic_sale, run.gone
    assert panic.sum() > 20, "the test needs panics to check"
    for i in range(trig.shape[0]):
        for j in range(trig.shape[2]):
            # An abandoned wallet's slot restarts as a new wallet: split there.
            cut = np.flatnonzero(gone[i, :, j]) + 1
            for t, pz in zip(np.split(trig[i, :, j], cut), np.split(panic[i, :, j], cut)):
                starts = np.flatnonzero(np.diff(np.concatenate([[0], t.astype(int)])) == 1)
                ends = np.flatnonzero(np.diff(np.concatenate([t.astype(int), [0]])) == -1)
                for a, b in zip(starts, ends):
                    assert pz[a:b + 1].sum() <= 1
                assert np.all(np.diff(np.flatnonzero(pz)) >= p.refractory)
                assert not np.any(pz & ~t)


def test_loop_gain_bound_holds_for_the_chosen_distribution():
    """The second-round fall a fall of delta causes is at most L delta,
    L = impact phi s hbar rho_max / (wallet_depth sigma_floor sqrt(w)): the
    default thresholds keep L under one, a point mass at one threshold
    (every wallet at 2 sd) does not."""
    s = split.from_markets(guide_lib.markets_params())
    w = world()
    p = selling.Proposed()
    assert selling.loop_gain(p, w, s) < 1
    assert selling.loop_gain(selling.Proposed(k_scale=0.0), w, s) == math.inf


def test_panic_cascade_stays_under_its_once_per_episode_bound():
    """Each wallet panics once, so the panic's whole extra fall is at most
    impact * phi * (ADA the panic-capable wallets hold) / depth, against the
    same draws with the panic off."""
    s = split.from_markets(guide_lib.markets_params())
    w = world()
    p = selling.Proposed()
    kw = dict(hours=1.5, paths=24, n_wallets=90, seed=5, shock=(0.5, -0.69), kappa=0.0)
    on = selling.run(s, w, "proposed", prop=p, **kw)
    off = selling.run(s, w, "proposed", prop=p, panic=False, **kw)
    extra = (on.ln_p - off.ln_p).min(axis=1)
    held = np.maximum(on.capable_held, off.capable_held).max(axis=1)
    assert np.all(extra >= -selling.cascade_bound(p, w, s, held))


def test_kappa0_crash_panic_stops_falling_within_bounded_steps_on_every_seed():
    """With no pull, a 50% crash with momentum and panic on: the fall the
    panic adds (the run less its twin with the panic off, same draws) stops
    within STOP_STEPS of the crash on every seed, and never exceeds the
    once-per-episode bound."""
    s = split.from_markets(guide_lib.markets_params())
    w = world()
    p = selling.Proposed()
    kw = dict(hours=2.0, paths=40, n_wallets=90, seed=11, kappa=0.0, shock=(0.5, -0.69))
    on = selling.run(s, w, "proposed", prop=p, **kw)
    off = selling.run(s, w, "proposed", prop=p, panic=False, **kw)
    k0 = on.shock_step
    d = on.ln_p[:, k0 - 1:] - off.ln_p[:, k0 - 1:]
    d = d - d[:, :1]
    assert selling.stop_steps(d).max() <= selling.STOP_STEPS
    held = np.maximum(on.capable_held, off.capable_held).max(axis=1)
    assert np.all(d.min(axis=1) >= -selling.cascade_bound(p, w, s, held))


def test_common_random_numbers_twins_agree_before_the_shock():
    """A shocked run and its plain twin share every draw, so they agree
    exactly up to the shock."""
    s = split.from_markets(guide_lib.markets_params())
    w = world()
    kw = dict(hours=1.0, paths=4, n_wallets=30, seed=2)
    a = selling.run(s, w, "today", **kw)
    b = selling.run(s, w, "today", shock=(0.5, -0.69), **kw)
    assert np.array_equal(a.ln_p[:, :b.shock_step], b.ln_p[:, :b.shock_step])


# faithfulness to the engine


def test_kinds_read_profiles_m1():
    """The three m1 wallet profiles: hodl holder and spender, profit trader,
    their budgets in ADA, wake rates per second, abandon hazards and the
    trader's sell and buy weights."""
    w = world()
    by = {k.name: k for k in w.kinds}
    assert set(by) == {"holder", "spender", "trader"}
    assert by["holder"].hodl and by["spender"].hodl and not by["trader"].hodl
    assert by["trader"].budget == pytest.approx(500) and by["holder"].budget == pytest.approx(1000)
    assert by["spender"].rate == pytest.approx(0.5) and by["trader"].abandon == pytest.approx(1e-4)
    assert by["trader"].w_sell == pytest.approx(0.3) and by["holder"].w_sell == pytest.approx(1.0)
    assert by["trader"].idle == pytest.approx(0.5) and by["holder"].idle == pytest.approx(1.0)
    assert w.feedback.impact == pytest.approx(0.02) and w.feedback.wallet_depth == pytest.approx(40)


def test_odean_ratio_counts_decisions():
    """PGR = RG / (RG + PG), PLR = RL / (RL + PL) over wake-ups that could
    sell; the ratio of the two."""
    c = np.array([[[3, 7, 1, 9]]])  # RG, PG, RL, PL
    pgr, plr, ratio = selling.odean(c)
    assert pgr == pytest.approx(0.3) and plr == pytest.approx(0.1) and ratio == pytest.approx(3.0)


def test_stop_steps_finds_the_last_new_low():
    d = np.array([[0.0, -0.1, -0.2, -0.3, -0.29, -0.28, -0.3, -0.27, -0.2]])
    assert selling.stop_steps(d, tol=0.05).tolist() == [3]
    assert selling.stop_steps(d, tol=0.0).tolist() == [6]


# the Go port

def _go_consts(path, names):
    import re
    src = open(path).read()
    out = {}
    for n in names:
        m = re.search(r"^\s*" + n + r"\s*=\s*([0-9.]+)\s*$", src, re.M)
        assert m, n + " not found in " + path
        out[n] = float(m.group(1))
    return out


def test_go_port_takes_the_proposed_numbers():
    """internal/agenda/trade.go, internal/engine/internal/intent/choose.go
    and profiles/m1.yaml markets.panic carry Proposed()'s numbers, with
    the hodl wallets on the same disposition curve (hodl_holds False) and
    no panic (hodl_panics False): the engine runs the rule this model
    measures."""
    import os
    import yaml
    from helpers import LAB
    root = os.path.dirname(LAB)
    if not os.path.exists(os.path.join(root, "internal", "agenda", "trade.go")):
        pytest.skip("the Go sources are not beside the lab (the lab image mounts lab/ and profiles/ only)")
    p = selling.Proposed()
    a = _go_consts(os.path.join(root, "internal/agenda/trade.go"),
                   ["sellScore", "gainSlope", "lossSpan", "lossWidth", "panicScore", "patienceScale"])
    assert (a["sellScore"], a["gainSlope"], a["lossSpan"], a["lossWidth"], a["panicScore"]) == (p.h0, p.g_up, p.d_span, p.width, p.p)
    assert a["patienceScale"] == selling.PATIENCE_SCALE
    c = _go_consts(os.path.join(root, "internal/engine/internal/intent/choose.go"), ["PanicShare"])
    assert c["PanicShare"] == p.phi
    with open(os.path.join(root, "profiles", "m1.yaml")) as f:
        m = yaml.safe_load(f)["markets"]
    pan, step = m["panic"], m["step"]
    assert (pan["window"] / step, pan["span"] / step, pan["floor"], pan["refractory"] / step, pan["k_min"], pan["k_scale"]) == \
        (p.window, p.sigma_span, p.sigma_floor, p.refractory, p.k_min, p.k_scale)
