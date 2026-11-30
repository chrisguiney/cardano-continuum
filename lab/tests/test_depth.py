"""market.depth: depth that thins in turmoil and impact that decays on more
than one timescale. Each test pins one claim depth.ipynb leans on: the book's
share never falls below dmin, so thinning multiplies a move by at most
1/dmin; one component of the kernel is today's baseline; the standing-flow
gain is sum impact_j (1 - a_j) / a_j, about sum impact_j tau_j / dt; and the
two properties internal/market/price_test.go holds the baseline to,
TestImpactTelescopes and TestWhaleEchoIsBounded, hold for every component.
The last tests pin the layering: at dmin 1 the model is closed.simulate's
open and closed rules, thinning the agents alone leaves the walk alone and
scales only their impact, settled baselines remove the opening lift, and the
Gatheral caution (a round trip that profits) is real."""

import math
from dataclasses import replace

import numpy as np
import pytest

from market import closed, depth, split

STEP = 10.0
MULTI = depth.power(0.02, taus=(300.0, 1800.0, 10800.0), beta=0.5)


def calm(kappa=0.0, noise=0.0):
    """A walk with no news and no jumps: only the noise, the flow and the
    pull move the price."""
    return split.Split(news=0.0, noise=noise, kappa=kappa, step=STEP)


def market(walk, rule="open", sd=0.0, fiat=0.0, sell=0.0, **kw):
    """Huge floats so the open rule never refuses a buy (closed.simulate's
    open rule then has nothing depth.simulate leaves out)."""
    return closed.Market(walk=walk, flow=closed.Flow(fiat=fiat, sell=sell, sd=sd), rule=rule, floats=1e15, **kw)


def baseline_by_hand(q, impact, alpha):
    """internal/market/price.go `next`: base += a (q - base), then the
    move is impact (q - base)."""
    base, out = 0.0, []
    for x in q:
        base += alpha * (x - base)
        out.append(impact * (x - base))
    return np.array(out), base


def test_one_component_is_todays_baseline():
    rng = np.random.default_rng(1)
    q = np.tanh(rng.standard_normal((3, 500)))
    k = depth.single(0.02, 3600.0)
    total, comps, bases = depth.respond(k, q, STEP)
    alpha = -math.expm1(-STEP / 3600.0)
    for i in range(3):
        want, base = baseline_by_hand(q[i], 0.02, alpha)
        assert np.allclose(total[i], want, atol=1e-15)
        assert bases[i, 0] == pytest.approx(base, abs=1e-15)
    assert np.array_equal(comps[0], total)


def test_power_kernel_keeps_the_short_run_impact():
    """Weights fall with tau (tau^-beta) and sum to the impact asked for,
    so the first step's move of a unit excess stays about impact."""
    assert sum(MULTI.impacts) == pytest.approx(0.02)
    assert MULTI.impacts[0] > MULTI.impacts[1] > MULTI.impacts[2]
    assert depth.short_run(MULTI, STEP) == pytest.approx(sum(i * (1 - a) for i, a in zip(MULTI.impacts, depth.alphas(MULTI, STEP))))
    assert 0.015 < depth.short_run(MULTI, STEP) < 0.02


def test_impact_telescopes_per_component():
    """TestImpactTelescopes for each component: any flow moves log price by
    exactly impact_j (1 - a_j) / a_j times component j's baseline at the
    end, and the total by the sum of those, at any depth share."""
    rng = np.random.default_rng(3)
    k = np.arange(2000)
    flow = np.where(k % 7 < 4, 1.0, -1.0) * (k % 13) / 8
    shares = np.clip(rng.uniform(0.2, 1.5, size=len(k)), 0.3, 1.0)
    q = np.tanh(np.vstack([flow, flow / shares]))
    total, comps, bases = depth.respond(MULTI, q, STEP)
    a = depth.alphas(MULTI, STEP)
    for j, imp in enumerate(MULTI.impacts):
        assert np.allclose(comps[j].sum(axis=1), imp * (1 - a[j]) / a[j] * bases[:, j], atol=1e-12)
    want = (np.array(MULTI.impacts) * (1 - a) / a * bases).sum(axis=1)
    assert np.allclose(total.sum(axis=1), want, atol=1e-12)


def test_whale_echo_is_bounded_per_component():
    """TestWhaleEchoIsBounded: a sale of a hundred depths (through a book
    thinned to dmin, too) moves log price by about -impact, no step moves
    it by more than twice impact, and after twenty of the longest tau of
    silence it is back where it started, in every component."""
    for k in (depth.single(0.02, 3600.0), MULTI):
        n = int(20 * max(k.taus) / STEP)
        for dmin in (1.0, 0.3):
            q = np.zeros((1, n))
            q[0, 0] = math.tanh(-100 / dmin)
            total, comps, _ = depth.respond(k, q, STEP)
            impact = sum(k.impacts)
            assert -1.01 * impact <= total[0, 0] <= -0.5 * impact
            assert np.abs(total).max() <= 2 * impact
            assert abs(total.sum()) < 0.01
            for j in range(len(k.impacts)):
                assert abs(comps[j].sum()) < 0.01 * k.impacts[j] / impact + 1e-12


def test_standing_flow_gain():
    """A lasting step of the standing flow, delta depths, moves log price
    once by gain delta, gain = sum impact_j (1 - a_j) / a_j, which is sum
    impact_j tau_j / dt less half the impact. The tau^-0.5 kernel has the
    same short-run impact as today's and half its gain."""
    delta = 0.05
    for k in (depth.single(0.02, 3600.0), MULTI):
        n = int(30 * max(k.taus) / STEP)
        total, _, _ = depth.respond(k, np.full((1, n), delta), STEP)
        assert total.sum() == pytest.approx(depth.gain(k, STEP) * delta, rel=1e-9)
        approx = sum(i * t / STEP for i, t in zip(k.impacts, k.taus))
        assert depth.gain_approx(k, STEP) == pytest.approx(approx)
        assert abs(depth.gain(k, STEP) - approx) <= 0.5 * sum(k.impacts) + 1e-9
    today = depth.single(0.02, 3600.0)
    assert depth.gain(MULTI, STEP) < 0.6 * depth.gain(today, STEP)
    assert depth.short_run(MULTI, STEP) == pytest.approx(depth.short_run(today, STEP), rel=0.2)


def test_share_never_below_dmin():
    rng = np.random.default_rng(5)
    sig = np.concatenate([[0.0], rng.uniform(0, 100, 10_000)])
    for dmin in (0.1, 0.3, 1.0):
        d = depth.share(sig, 1.0, dmin)
        assert d.min() >= dmin and d.max() <= 1.0
    assert depth.share(np.array([0.5, 1.0, 2.0, 1e9]), 1.0, 0.3).tolist() == [1.0, 1.0, 0.5, 0.3]

    s = calm(noise=0.3)
    m = depth.Model(market(s), thin=depth.Thin(dmin=0.3, window=2.0), scope="noise")
    p = depth.simulate(m, 1.0, seed=2, paths=20, shock=(0.2, -0.7))
    assert p.share.min() >= 0.3 and p.share.min() == pytest.approx(0.3)


def test_gain_is_at_most_one_over_dmin():
    """With only noise moving the price and kappa 0, a thinned run's step
    is its twin's noise over the share: never more than 1/dmin times it,
    and after a crash exactly 1/dmin."""
    s = calm(noise=0.3)
    plain = depth.simulate(depth.Model(market(s)), 1.0, seed=4, paths=50, shock=(0.2, -0.7))
    thin = depth.simulate(depth.Model(market(s), thin=depth.Thin(dmin=0.3, window=2.0), scope="noise"), 1.0, seed=4,
                          paths=50, shock=(0.2, -0.7))
    k0 = int(math.ceil(0.2 / s.dt - 1e-9))
    r0, r1 = np.diff(plain.ln_p, axis=1), np.diff(thin.ln_p, axis=1)
    keep = np.ones(r0.shape[1], dtype=bool)
    keep[k0 - 1] = False
    ratio = np.abs(r1[:, keep]) / np.abs(r0[:, keep])
    assert ratio.max() <= 1 / 0.3 + 1e-9
    assert ratio.max() == pytest.approx(1 / 0.3)
    assert depth.max_gain(depth.Thin(dmin=0.3)) == pytest.approx(1 / 0.3)


def test_unthinned_model_is_closed_simulate():
    """At dmin 1 with one component the model is closed.simulate's open
    rule (every buy filling) and its closed rule, heard a step at a time or
    averaged over smooth seconds as the engine does, draw for draw."""
    walk = split.from_markets(__import__("guide_lib").markets_params())
    for rule, kw in (("open", {}), ("closed", {"eta": 4.0, "anchor": "fund"}),
                     ("closed", {"eta": 4.0, "anchor": "fund", "smooth": 60.0})):
        m = market(walk, rule=rule, sd=0.158, fiat=0.02, sell=0.01, **kw)
        want = closed.simulate(m, 1.0, seed=7, paths=5, shock=(0.5, -0.3))
        got = depth.simulate(depth.Model(m), 1.0, seed=7, paths=5, shock=(0.5, -0.3))
        assert np.allclose(got.ln_p, want.ln_p, atol=1e-12)
        assert np.allclose(got.impact[:, 1:], want.impact[:, 1:], atol=1e-12)
        assert np.allclose(got.volume[:, 1:], want.volume[:, 1:], atol=1e-9)


def test_thinning_the_agents_alone_leaves_the_walk_alone():
    """With no flow the agents have nothing to thin: scope "agents" at
    dmin 0.3 is the plain walk, while scope "noise" changes it."""
    walk = split.from_markets(__import__("guide_lib").markets_params())
    m = market(walk)
    plain = depth.simulate(depth.Model(m), 1.0, seed=3, paths=10)
    agents = depth.simulate(depth.Model(m, thin=depth.Thin(dmin=0.3, window=1.0), scope="agents"), 1.0, seed=3, paths=10)
    noise = depth.simulate(depth.Model(m, thin=depth.Thin(dmin=0.3, window=1.0), scope="noise"), 1.0, seed=3, paths=10)
    assert np.array_equal(agents.ln_p, plain.ln_p)
    assert not np.allclose(noise.ln_p, plain.ln_p)


def test_thinned_variance_stays_bounded():
    """Clustering cannot explode: thinning the whole step at dmin 0.3 keeps
    the step sd under the walk's over dmin, and the recent sd it reads
    never runs away."""
    walk = split.from_markets(__import__("guide_lib").markets_params())
    m = depth.Model(market(walk), thin=depth.Thin(dmin=0.3, window=1.0), scope="step")
    p = depth.simulate(m, 6.0, seed=1, paths=40)
    r = np.diff(p.ln_p, axis=1)
    assert r.std() < split.step_sd(walk) / 0.3
    assert r.std() > split.step_sd(walk)
    assert np.isfinite(p.sig).all() and p.sig.max() < 20 * split.step_sd(walk)


def test_pump_and_dump_profits():
    """The Gatheral caution, concretely: buy in small pieces, each moving
    the price linearly, then sell it all in one saturated step, which
    fills at its own step's quote and moves the price by at most impact.
    The round trip ends flat in ADA, ahead in USD and with the price
    above where it started. Passive wallets never trade so."""
    for k in (depth.single(0.02, 3600.0), MULTI):
        trades = np.concatenate([np.full(50, 0.1), [-5.0], np.zeros(5)])
        rt = depth.round_trip(k, trades, STEP)
        assert rt["position"] == pytest.approx(0.0, abs=1e-12)
        assert rt["pnl"] > 0
        assert rt["move"] > 0


def test_settled_baselines_remove_the_opening_lift():
    """The engine's baselines start at zero, so a standing net buy (sized in
    ADA, so the lift does not shrink it) lifts the price once by gain times
    its q; started settled there is no lift."""
    for k in (depth.single(0.02, 3600.0), MULTI):
        m = depth.Model(closed.Market(walk=calm(), flow=closed.Flow(fiat=0.0, buy=0.1, sd=0.0), rule="open", floats=1e15), kernel=k)
        hours = 30 * max(k.taus) / 3600
        cold = depth.simulate(m, hours, seed=1)
        warm = depth.simulate(m, hours, seed=1, settled=True)
        assert cold.ln_p[0, -1] == pytest.approx(depth.gain(k, STEP) * math.tanh(0.1), rel=1e-6)
        assert np.abs(warm.ln_p).max() < 1e-12


def test_thinning_the_agents_scales_their_impact():
    """Scope "agents": once a crash has thinned the book, the same flow
    moves the price about 1/dmin as far as in its unthinned twin; before
    the crash the twins are the same."""
    m = closed.Market(walk=calm(), flow=closed.Flow(fiat=0.0, buy=0.2, sell=0.2, sd=0.1), rule="open", floats=1e15)
    thin = depth.Thin(dmin=0.3, window=2.0, sigma_bar=0.01)
    plain = depth.simulate(depth.Model(m, thin=replace(thin, dmin=1.0)), 0.5, seed=6, paths=30, shock=(0.2, -0.7))
    hit = depth.simulate(depth.Model(m, thin=thin, scope="agents"), 0.5, seed=6, paths=30, shock=(0.2, -0.7))
    k0 = int(math.ceil(0.2 / STEP * 3600 - 1e-9))
    assert np.array_equal(hit.impact[:, :k0 + 1], plain.impact[:, :k0 + 1])
    after = slice(k0 + 1, k0 + 4)
    assert (hit.share[:, after] == 0.3).all()
    ratio = np.abs(hit.impact[:, after]).mean() / np.abs(plain.impact[:, after]).mean()
    assert 2.0 < ratio <= 1 / 0.3 + 1e-9


def test_go_thinned_market_agrees_with_the_model():
    """internal/market's book that thins (profile.Depth, the whole step
    through the book) is this model's closed rule with scope "step": on
    the fixture TestLabDepthFixture writes (200 seeds of the default
    market, its wanted flow averaged over smooth seconds, a population
    wanting fiat-sized buys of s0 depths a wallet at the start price, no
    flow noise, each seed's twin crashed by half at the first hour), the
    step returns' sd, |r| autocorrelation at lags 1 and 5, kurtosis, tail
    ratio and the book's mean share after the first hour, the four-hour moves, the
    crash's half-life and the flow's share of its healing agree with 1,000
    model paths within four standard errors of their difference. The calm
    sd the share reads is the walk's own in both."""
    import json
    import os
    with open(os.path.join(os.path.dirname(__file__), "fixtures", "price", "depth.json")) as f:
        fx = json.load(f)
    a, s = fx["ada"], fx["supply"]
    walk = split.Split(news=a["news_vol"], noise=a["noise_vol"], kappa=a["kappa"], trend=a["trend"], drift=a["drift"],
                       regime_rate=a["regime_rate"], jump_rate=a["jump_rate"], jump_mean=a["jump_mean"],
                       jump_sd=a["jump_sd"], extras="news", step=fx["step"], activity=a["activity"])
    assert split.step_sd(walk) == pytest.approx(fx["sigma_bar"], rel=1e-12)
    m = closed.Market(walk=walk, flow=closed.Flow(fiat=fx["fiat"], sd=0.0), rule="closed", impact=fx["impact"],
                      wallet_depth=fx["wallet_depth"], wallets=float(fx["wallets"]), eta=s["eta"], s0=s["s0"],
                      anchor="fund", smooth=fx["smooth"], floats=1e15)
    model = depth.Model(m, thin=depth.Thin(dmin=fx["depth_min"], window=fx["depth_window"] / fx["step"]), scope="step")
    hours, at, burn = fx["hours"], fx["shock_at"] / 3600, fx["burn"]
    plain = depth.simulate(model, hours, seed=5, paths=1000)
    hit = depth.simulate(model, hours, seed=5, paths=1000, shock=(at, fx["shock"]))
    from market import moments as mo
    r = np.diff(plain.ln_p, axis=1)[:, burn:]
    k0 = int(round(at / walk.dt))
    gap = (hit.ln_p - plain.ln_p)[:, k0:]
    hl = closed.half_lives(plain.t[k0:] - plain.t[k0], gap)
    imp = (hit.impact - plain.impact)[:, k0 + 1:].sum(axis=1)
    pull = (hit.pull - plain.pull)[:, k0 + 1:].sum(axis=1)
    lab = {"sd": r.std(axis=1), "acf_abs1": np.array([mo.acf(np.abs(x), 1) for x in r]),
           "acf_abs5": np.array([mo.acf(np.abs(x), 5) for x in r]), "kurtosis": np.array([mo.kurtosis(x) for x in r]),
           "tail": np.array([mo.tail_ratio(x) for x in r]),
           "share": plain.share[:, burn + 1:].mean(axis=1), "p4": plain.ln_p[:, -1], "f4": plain.ln_f[:, -1],
           "half_life": np.where(np.isinf(hl), -1.0, hl), "flow_share": imp / (imp + pull)}
    go = {k: np.array([q[k] for q in fx["thin"]], dtype=float) for k in ("sd", "acf_abs1", "acf_abs5", "kurtosis", "tail", "share")}
    go.update({k: np.array([q[k] for q in fx["paths"]], dtype=float) for k in ("p4", "f4", "half_life", "flow_share")})
    for k, l in lab.items():
        g = go[k]
        se = math.sqrt(g.var() / len(g) + l.var() / len(l))
        assert abs(g.mean() - l.mean()) <= 4 * se, (k, g.mean(), l.mean(), se)
    assert 0.12 < go["acf_abs1"].mean() < 0.21


def test_thinned_fundamental_takes_closed_simulates_clock():
    """depth.simulate draws closed.simulate's trading clock from the same
    stream: the book that thins moves the price, not the fundamental, so
    at dmin 0.6 with the clock on the fundamental is closed.simulate's
    draw for draw, and the clock moved it."""
    walk = replace(split.from_markets(__import__("guide_lib").markets_params()), activity=1.5)
    m = market(walk, rule="closed", eta=4.0, anchor="fund", smooth=60.0)
    want = closed.simulate(m, 1.0, seed=8, paths=5)
    got = depth.simulate(depth.Model(m, thin=depth.Thin(dmin=0.6, window=1.0), scope="step"), 1.0, seed=8, paths=5)
    assert np.allclose(got.ln_f, want.ln_f, atol=1e-12)
    off = closed.simulate(replace(m, walk=replace(walk, activity=0.0)), 1.0, seed=8, paths=5)
    assert not np.allclose(off.ln_f, want.ln_f)
