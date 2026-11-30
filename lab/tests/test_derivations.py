"""derive: every formula a notebook states, derived by SymPy. Each test
asserts two things: the derivation reaches the notebook's formula, and the
numeric code the lab runs (market/, price_lib) computes the same thing as
the lambdified result at many random parameter points. The second is what
catches code drifting from the math."""

import math

import numpy as np
import pytest
import sympy as sp

import guide_lib
import price_lib as pl
from derive import closed as dc, depth as dd, hawkes as dh, market as dmk, noise as dn, price as dpr, selling as ds
from market import closed, depth, hawkes, ou, selling, split

RNG = np.random.default_rng(20261129)
POINTS = 40


def draws(**ranges):
    """POINTS dicts of uniform draws over each named (lo, hi)."""
    cols = {k: RNG.uniform(lo, hi, POINTS) for k, (lo, hi) in ranges.items()}
    return [{k: float(v[i]) for k, v in cols.items()} for i in range(POINTS)]


def test_every_derivation_states_and_reaches_its_formula():
    """Each derivation with a stated formula reaches it; each renders."""
    fns = [dmk.regime_rate, dmk.regime_exact, dmk.noise_rate, dmk.spread,
           dn.gap_spread, dn.noise_for, dn.half_life, dn.step_variance, dn.variance_ratio, dn.news_passthrough,
           dn.trading_clock, dn.laplace_tail,
           dc.standing, dc.rest_price, dc.gain, dc.halving, dc.stability, dc.level_frozen, dc.level_moving,
           dc.level_pull, dc.fund_passthrough, dc.growth, dc.forced_drag, dc.overdamping_window,
           ds.disposition, ds.threshold_density, ds.loop_gain,
           dd.max_gain, dd.telescoping, dd.kernel_vs_single,
           dh.kernel_sum, dh.mean_rate, dh.cascade_size, dh.symmetric, dh.relative, dh.mean_abs,
           dpr.ito_median, dpr.baseline_matrix]
    for f in fns:
        d = f()
        assert d.matches(), d.title
        assert "boxed" in d._repr_markdown_()
    assert "boxed" in dc.smoothed_map()._repr_markdown_()


# --- market.ipynb, market/ou.py ---------------------------------------------


def test_ou_code_is_the_derived_spread():
    """ou.noise_rate, stationary_sd and sd_at are the derived s2 and V(t)."""
    s2_of = dmk.noise_rate().numeric("sigma", "mu", "rho", "lambda_J", "sigma_J", "m_J")
    v_of = dmk.spread().numeric("s_2", "kappa", "t")
    for v in draws(vol=(0.1, 1.5), drift=(0, 0.6), regime_rate=(0.5, 4), jump_rate=(0, 5), jump_mean=(-0.05, 0.05),
                   jump_sd=(0, 0.2), kappa=(0.05, 2), t=(0.1, 10)):
        p = pl.Price(vol=v["vol"], drift=v["drift"], regime_rate=v["regime_rate"], jump_rate=v["jump_rate"],
                     jump_mean=v["jump_mean"], jump_sd=v["jump_sd"], wallet_depth=40, baseline=3600, average=7200,
                     impact=0.02, kappa=v["kappa"], trend=0, step=10)
        s2 = s2_of(p.vol, p.drift, p.regime_rate, p.jump_rate, p.jump_sd, abs(p.jump_mean))
        assert ou.noise_rate(p) == pytest.approx(s2, rel=1e-12)
        assert ou.sd_at(p, v["t"]) == pytest.approx(math.sqrt(v_of(s2, p.kappa, v["t"])), rel=1e-10)
        assert ou.stationary_sd(p) == pytest.approx(math.sqrt(s2 / (2 * p.kappa)), rel=1e-12)


def test_market_notebook_numbers():
    """market.ipynb section 4's numbers at the pre-split defaults."""
    n = dmk.defaults_numbers()
    assert n["s2"] == pytest.approx(0.739, abs=5e-4)
    assert n["sd_inf"] == pytest.approx(1.11, abs=5e-3)
    assert n["sd_4h_no_pull"] == pytest.approx(1.72, abs=5e-3)
    assert n["regime_exact"] == pytest.approx(0.124, abs=5e-4)
    assert n["regime_fast"] == pytest.approx(0.133, abs=5e-4)


def test_regime_variance_matches_a_simulated_telegraph():
    """The regime's mu^2/rho per hour against the stepped regime of
    split.simulate: the drift's integral over many hours."""
    s = split.Split(news=0.0, noise=0.0, kappa=0.0, drift=0.4, regime_rate=2.0, step=36.0)
    hours = 40.0
    ps = split.simulate(s, hours, seed=3, paths=4000)
    rate = float(dmk.regime_rate()(mu=s.drift, rho=s.regime_rate))
    # A path starts in a bull regime, so its mean drifts; the variance
    # across paths still grows at the rate once the start is forgotten.
    v = ps.ln_p[:, -1].var() - ps.ln_p[:, int(10 / s.dt)].var()
    assert v / (hours - 10) == pytest.approx(rate, rel=0.08)


# --- noise.ipynb, market/split.py -------------------------------------------


def test_split_code_is_the_derived_gap_and_step():
    """split.gap_sd, noise_for, step_sd, jumps_var and variance_ratio_model
    against the derivations."""
    gap = dn.gap_spread().numeric("s_N", "kappa")
    inv = dn.noise_for().numeric("s_x", "kappa")
    step = dn.step_variance().numeric("s_F", "s_N", "lambda_J", "sigma_J", "m_J", "dt")
    vr = dn.variance_ratio().numeric("q", "R", "N", "kappa", "dt")
    for v in draws(news=(0, 1), noise=(0.01, 1), kappa=(0.05, 2), jump_rate=(0, 5), jump_mean=(-0.05, 0.05),
                   jump_sd=(0, 0.2), step=(1, 60), q=(1, 500), sd=(0.05, 1)):
        s = split.Split(news=v["news"], noise=v["noise"], kappa=v["kappa"], jump_rate=v["jump_rate"],
                        jump_mean=v["jump_mean"], jump_sd=v["jump_sd"], step=v["step"])
        assert split.gap_sd(s) == pytest.approx(gap(s.noise, s.kappa), rel=1e-12)
        assert split.noise_for(v["sd"], s.kappa) == pytest.approx(inv(v["sd"], s.kappa), rel=1e-12)
        assert split.step_sd(s) == pytest.approx(step(s.news, s.noise, s.jump_rate, s.jump_sd, abs(s.jump_mean), s.dt), rel=1e-12)
        q = int(v["q"])
        assert split.variance_ratio_model(s, q) == pytest.approx(
            vr(q, split.news_rate(s), split.noise_rate(s), s.kappa, s.dt), rel=1e-10)


def test_split_clock_is_the_derived_mixture():
    """split.simulate's trading clock at shape 1.5: a news-only step keeps
    the clock-free step's variance and has the kurtosis 3 (1 + 1/nu) the
    mixture derives, 5, within the spread 4,000 steps on 30 paths leave."""
    k = dn.trading_clock().numeric("nu")
    s = split.Split(news=0.6, noise=0.0, kappa=0.0, activity=1.5)
    r = np.diff(split.simulate(s, 12.0, seed=3, paths=30).ln_f, axis=1).ravel()
    assert r.var() == pytest.approx(s.news ** 2 * s.dt, rel=0.03)
    assert ((r - r.mean()) ** 4).mean() / r.var() ** 2 == pytest.approx(k(1.5), rel=0.1)


def test_the_stepped_gap_is_a_hair_wider_than_the_ou_formula():
    """The exact stationary variance of the stepped gap, s_N^2/(kappa
    (2 - kappa dt)), against a long simulation; the OU formula split.gap_sd
    uses is under it by kappa dt / 2."""
    s = split.Split(news=0.0, noise=0.5, kappa=2.0, step=360.0)
    ps = split.simulate(s, 60.0, seed=5, paths=3000)
    exact = float(dn.gap_exact().subs({dn.s_n: s.noise, dn.kappa: s.kappa, dn.dt: s.dt}))
    assert ps.x[:, -1].var() == pytest.approx(exact, rel=0.06)
    assert exact / split.gap_sd(s) ** 2 == pytest.approx(1 / (1 - s.kappa * s.dt / 2), rel=1e-12)


def test_pull_half_life_is_the_derived_one():
    """split.recovery's half-life on a quiet walk is ln 2 / -ln(1 - kappa
    dt) steps, within a step of ln 2 / kappa."""
    s = split.Split(news=0.0, noise=0.0, kappa=0.6)
    t, gap = split.recovery(s, -0.7, 1.0, 3.0, seed=1, paths=1)
    steps = dn.half_life().steps[1].expr.rhs.subs({dn.kappa: s.kappa, dn.dt: s.dt})
    assert split.half_life(t, gap) == pytest.approx(math.ceil(float(steps)) * s.dt, abs=1e-12)
    assert split.half_life(t, gap) == pytest.approx(math.log(2) / s.kappa, abs=s.dt)


def test_regime_drift_is_negligible_in_a_step():
    """The regime's drift^2 dt^2 is under 0.1% of the old walk's step
    variance, which is why step_sd leaves it out (0.0426 at vol 0.8 with
    m1's calm jumps, 0.0428 with the vol-first walk's)."""
    p = pl.from_markets(pl.before_split(guide_lib.markets_params()))
    s = split.current(p)
    share = (s.drift * s.dt) ** 2 / split.step_sd(s) ** 2
    assert share < 1e-3
    assert split.step_sd(s) == pytest.approx(0.0426, abs=1e-4)


# --- closed.ipynb, market/closed.py ----------------------------------------


def _flow_points():
    return draws(fiat=(0.01, 1.0), buy=(0, 0.3), sell=(0, 0.3), forced=(0, 0.2), eta=(0, 3), impact=(0.005, 0.1),
                 u=(-1, 1), ref=(-0.5, 0.5), g=(0.5, 2), wallets=(50, 400))


def _market(v, **kw):
    return closed.Market(walk=split.Split(news=0, noise=0, kappa=kw.pop("kappa", 0.0)),
                         flow=closed.Flow(fiat=v["fiat"], buy=v["buy"], sell=v["sell"], forced=v["forced"], sd=0.0),
                         impact=v["impact"], eta=v["eta"], **kw)


def test_closed_excess_standing_and_gain_are_the_derived_ones():
    """closed.standing, excess and gain at random flows."""
    s0 = dc.standing().numeric("q_f", "q_a", "q_s", "q_x")
    e = sp.lambdify([dc.q_f, dc.q_a, dc.q_s, dc.q_x, dc.S0, dc.eta, dc.u, dc.ref, dc.g], dc.excess(), "numpy")
    a = dc.gain().numeric("impact", "q_f", "q_x", "eta", "S_0")
    for v in _flow_points():
        m = _market(v)
        S0 = s0(v["fiat"], v["buy"], v["sell"], v["forced"])
        assert closed.standing(m) == pytest.approx(S0, rel=1e-12, abs=1e-15)
        assert float(closed.excess(m, v["u"], ref=v["ref"], g=v["g"])) == pytest.approx(
            e(v["fiat"], v["buy"], v["sell"], v["forced"], S0, v["eta"], v["u"], v["ref"], v["g"]), rel=1e-10, abs=1e-12)
        assert closed.gain(m) == pytest.approx(a(v["impact"], v["fiat"], v["forced"], v["eta"], S0), rel=1e-12, abs=1e-15)
        assert closed.rate(m) == pytest.approx(m.n * closed.gain(m), rel=1e-12, abs=1e-15)


def test_closed_level_solves_the_derived_equations():
    """closed.level against the exact frozen-mean level (fiat alone), the
    exact moving-mean level (any flow), and the first-order level with the
    pull, whose rate is n impact q_f, not closed.rate, once eta > 0."""
    frozen = dc.level_frozen().numeric("g", "eta")
    moving = dc.level_moving().steps[1].expr.rhs
    moving = sp.lambdify([dc.q_f, dc.q_x, dc.g], moving, "numpy")
    pull = dc.level_pull().steps[0].expr
    pull = sp.lambdify([dc.n, dc.q_f, dc.q_x, dc.eta, dc.imp, dc.kappa, dc.ell], pull, "numpy")
    for v in _flow_points()[:15]:
        pure = closed.Market(walk=split.Split(news=0, noise=0, kappa=0.0), flow=closed.Flow(fiat=v["fiat"], sd=0.0),
                             eta=v["eta"], average=math.inf)
        assert closed.level(pure, v["g"]) == pytest.approx(frozen(v["g"], v["eta"]), abs=1e-9)
        if v["fiat"] * v["g"] > v["forced"] and v["fiat"] > v["forced"]:
            mov = _market(v, average=7200.0)
            assert closed.level(mov, v["g"]) == pytest.approx(moving(v["fiat"], v["forced"], v["g"]), abs=1e-9)
        if v["fiat"] <= v["forced"]:
            continue
        m = _market(v, average=7200.0, kappa=0.3)
        lg = 1e-3
        want = pull(m.n, v["fiat"], v["forced"], v["eta"], v["impact"], 0.3, lg)
        assert closed.level(m, math.exp(lg)) == pytest.approx(want, rel=2e-3)


def test_closed_rate_is_not_the_level_rate_once_eta_leans():
    """The finding: with the moving mean caught up the level shares out as
    r/(r + kappa) with r = n impact q_f; closed.rate adds eta s0, so the two
    part as soon as eta > 0."""
    m = closed.Market(walk=split.Split(news=0, noise=0, kappa=0.3), flow=closed.Flow(fiat=0.0175, sd=0.0),
                      eta=1.0, average=7200.0)
    lg = 1e-3
    r_level = m.n * m.impact * m.flow.fiat
    assert closed.level(m, math.exp(lg)) == pytest.approx(r_level / (r_level + 0.3) * lg, rel=2e-3)
    r = closed.rate(m)
    assert r == pytest.approx(2 * r_level)
    assert abs(closed.level(m, math.exp(lg)) - r / (r + 0.3) * lg) > 0.1 * lg


def test_supply_on_the_fundamental_keeps_eta_over_one_plus_eta_of_news():
    """closed.excess with the reference on F crosses zero at eta f / (1 + eta)."""
    share = dc.fund_passthrough().numeric("eta")
    for v in _flow_points()[:15]:
        m = closed.Market(walk=split.Split(news=0, noise=0, kappa=0.0), flow=closed.Flow(fiat=v["fiat"], sd=0.0),
                          eta=v["eta"], anchor="fund")
        f = v["ref"]
        lo, hi = -5.0, 5.0
        for _ in range(200):
            mid = (lo + hi) / 2
            lo, hi = (mid, hi) if float(closed.excess(m, mid, ref=f)) > 0 else (lo, mid)
        assert (lo + hi) / 2 == pytest.approx(share(v["eta"]) * f, abs=1e-9)


def test_fixed_supply_level_is_ln_of_the_growth():
    """closed.level with a fixed total supply: ln(N/N0), fiat alone."""
    lv = dc.growth().numeric("N", "N_0")
    for v in _flow_points()[:15]:
        m = closed.Market(walk=split.Split(news=0, noise=0, kappa=0.0), flow=closed.Flow(fiat=v["fiat"], sd=0.0),
                          supply="fixed", average=math.inf)
        assert closed.level(m, 1.0, wallets=v["wallets"]) == pytest.approx(lv(v["wallets"], m.wallets), abs=1e-9)
        per = closed.with_(m, supply="wallet")
        assert closed.level(per, 1.0, wallets=v["wallets"]) == pytest.approx(0.0, abs=1e-9)


def test_forced_sales_at_the_threshold_stop_the_healing():
    """At q_x = q_f + eta (q_a - q_s)/(1 + eta) with the resting S0 the gain
    is zero."""
    at = sp.lambdify([dc.q_f, dc.q_a, dc.q_s, dc.eta], dc.forced_drag().steps[2].expr.rhs, "numpy")
    for v in _flow_points()[:15]:
        qx = at(v["fiat"], v["buy"], v["sell"], v["eta"])
        m = closed.Market(walk=split.Split(news=0, noise=0, kappa=0.0),
                          flow=closed.Flow(fiat=v["fiat"], buy=v["buy"], sell=v["sell"], forced=qx, sd=0.0), eta=v["eta"])
        assert closed.gain(m) == pytest.approx(0.0, abs=1e-12)


def test_halving_heals_as_derived():
    """closed.simulate from a halving follows w(t) = 1 - (1 - w0) e^{-rt}:
    within 0.1% at the proposal's q_f, and within 2% at the drain's 0.43,
    where tanh(e) runs under e for the first steps."""
    w = sp.lambdify([dc.r, dc.t, dc.w0], dc.halving().steps[2].expr.rhs, "numpy")
    for q, tol in ((0.0175, 1e-3), (0.43, 0.02)):
        m = closed.Market(walk=split.Split(news=0, noise=0, kappa=0.0), flow=closed.Flow(fiat=q, sd=0.0))
        p = closed.simulate(m, 2.0, seed=1, x0=-math.log(2))
        r = closed.rate(m)
        for h in (0.1, 0.5, 1.0, 2.0):
            k = int(round(h / m.walk.dt))
            assert 1 - math.exp(p.ln_p[0, k]) == pytest.approx(1 - w(r, k * m.walk.dt, 0.5), rel=tol)


def test_stable_is_the_derived_jury_test():
    """closed.stable against derive.closed.jury and the spectral radius of
    the derived matrix, at random gains, windows, leans and pulls."""
    mat = dc.smoothed_matrix()
    pts = draws(fiat=(0, 20), forced=(0, 3), eta=(0, 3), s0=(-0.5, 2), smooth=(0, 120), kappa=(0, 50), impact=(0.01, 1))
    seen = set()
    for v in pts:
        m = closed.Market(walk=split.Split(news=0, noise=0, kappa=v["kappa"]),
                          flow=closed.Flow(fiat=v["fiat"], forced=v["forced"], sd=0.0), impact=v["impact"],
                          eta=v["eta"], s0=v["s0"], smooth=v["smooth"] if v["smooth"] > 5 else 0.0)
        gam = -math.expm1(-m.walk.step / m.smooth) if m.smooth > 0 else 1.0
        a = m.impact * (v["fiat"] - v["forced"])
        c = m.impact * m.eta * v["s0"] + m.walk.kappa * m.walk.dt
        radius = max(abs(np.linalg.eigvals(np.array(mat(a, c, gam), dtype=float))))
        assert closed.stable(m) == dc.jury(a, c, gam) == (radius < 1)
        seen.add(closed.stable(m))
    assert seen == {True, False}


def test_smoothed_map_is_what_closed_simulate_steps():
    """Near the start, closed.simulate with an averaging window follows the
    derived 2x2 map. The ADA-sized sales cancel the standing flow so the
    average starts at rest."""
    mat = dc.smoothed_matrix()
    for smooth, fiat in ((60.0, 2.0), (60.0, 40.0), (20.0, 10.0)):
        m = closed.Market(walk=split.Split(news=0, noise=0, kappa=0.0), flow=closed.Flow(fiat=fiat, sell=fiat, sd=0.0),
                          impact=0.02, smooth=smooth)
        gam = -math.expm1(-m.walk.step / smooth)
        M = np.array(mat(m.impact * fiat, 0.0, gam), dtype=float)
        x0 = 1e-6
        p = closed.simulate(m, 60 * m.walk.dt, seed=1, x0=x0)
        state = np.array([x0, 0.0])
        pred = [x0]
        for _ in range(60):
            state = M @ state
            pred.append(state[0])
        assert p.ln_p[0] == pytest.approx(np.array(pred), abs=x0 * 1e-3)


def test_overdamping_limit_against_closed_simulate():
    """Below a_c the gap closes without crossing zero; well above it the
    gap overshoots. a_c = (sqrt(1 - c) - sqrt(1 - gamma))^2 / gamma is
    1/(4 W) to order W^-3 at c = 0."""
    ac = dc.smoothed_map().numeric("c", "gamma")
    smooth = 60.0
    gam = -math.expm1(-10.0 / smooth)
    limit = ac(0.0, gam)
    assert limit == pytest.approx(1 / (4 * 6) - 1 / (192 * 6 ** 3), rel=1e-6)
    for mult, crosses in ((0.8, False), (3.0, True)):
        fiat = mult * limit / 0.02
        m = closed.Market(walk=split.Split(news=0, noise=0, kappa=0.0), flow=closed.Flow(fiat=fiat, sell=fiat, sd=0.0),
                          impact=0.02, smooth=smooth)
        u = closed.simulate(m, 600 * m.walk.dt, seed=1, x0=-1e-6).ln_p[0]
        assert (u.max() > 1e-12) == crosses


def test_m1_supply_lean_makes_the_window_ring():
    """At m1's supply (eta 4, s0 1.34) the unlagged gain is about 0.108 a
    step, and the overdamping limit on the lagged gain falls to about
    0.004: the 1/(4 W) rule assumes no unlagged gain."""
    a = guide_lib.markets_params()["ada"]
    sup = a["supply"]
    c = a["impact"] * sup["eta"] * sup["s0"] + a["kappa"] / 360
    gam = -math.expm1(-10.0 / a["smooth"])
    limit = dc.smoothed_map().numeric("c", "gamma")(c, gam)
    assert c == pytest.approx(0.108, abs=1e-3)
    assert limit == pytest.approx(0.0039, abs=1e-4)
    assert limit < 0.25 / 6 / 10


# --- selling.ipynb, market/selling.py ---------------------------------------


def test_disposition_code_is_the_derived_curve():
    """selling.disposition is the derived piecewise D at random points."""
    D = sp.lambdify([ds.gain, ds.g_up, ds.d_loss, ds.width], ds.disposition().steps[0].expr, "numpy")
    for v in draws(gain=(-1, 1), g_up=(0, 2), d=(0, 1), width=(0.01, 0.3)):
        assert float(selling.disposition(v["gain"], v["g_up"], v["d"], v["width"])) == pytest.approx(
            float(D(v["gain"], v["g_up"], v["d"], v["width"])), rel=1e-12)


def test_loop_gain_and_cap_are_the_derived_ones():
    """selling.loop_gain and cascade_bound against L and A, and the
    notebook's L = 0.26 and A = 0.042 at the defaults. The notebook's L is
    on the vol-first walk; m1's is 0.8491 of it (the book thins in
    turmoil), and the trigger's floor reads that sd, so L is 0.26 / 0.8491."""
    W = selling.from_m1()
    S = split.from_markets(guide_lib.markets_params())
    L = ds.loop_gain().numeric("impact", "phi", "s", "hbar", "rho_max", "wallet_depth", "sigma_floor", "w")
    A = sp.lambdify([ds.impact, ds.phi, ds.s, ds.hbar, ds.wd], ds.episode_cap(), "numpy")
    imp = selling.mean_impatience(W, lambda k: not k.hodl)
    share = sum(k.share for k in W.kinds if not k.hodl)
    held = sum(k.share * k.budget for k in W.kinds if not k.hodl) / share
    fb = W.feedback
    for v in draws(phi=(0.1, 1), k_scale=(0.5, 6), sigma_floor=(0.2, 1), window=(1, 10)):
        p = selling.Proposed(phi=v["phi"], k_scale=v["k_scale"], sigma_floor=v["sigma_floor"], window=int(v["window"]))
        sig = p.sigma_floor * split.step_sd(S)
        assert selling.loop_gain(p, W, S) == pytest.approx(
            L(fb.impact, p.phi, share, held, imp / p.k_scale, fb.wallet_depth, sig, p.window), rel=1e-12)
        assert selling.cascade_bound(p, W, S) == pytest.approx(A(fb.impact, p.phi, share, held, fb.wallet_depth), rel=1e-12)
    prop = selling.Proposed()
    assert selling.loop_gain(prop, W, S) * 0.8491 == pytest.approx(0.26, abs=5e-3)
    assert selling.cascade_bound(prop, W, S) == pytest.approx(0.042, abs=5e-4)
    assert selling.loop_gain(selling.Proposed(k_scale=0.0), W, S) == math.inf


def test_threshold_shares_follow_the_density():
    """The share of traders under k_min + z is E[1 - exp(-i z / k_scale)]:
    selling.notebook's 20% under 3 sd, against a sample of the thresholds."""
    W = selling.from_m1()
    trader = next(k for k in W.kinds if k.name == "trader")
    rng = np.random.default_rng(3)
    i = selling.impatience(selling.sample(trader.patience, rng, 200_000))
    p = selling.Proposed()
    k = p.k_min + p.k_scale * rng.exponential(1.0, i.shape) / i
    under = sp.lambdify([ds.i, ds.z, ds.k_scale], ds.threshold_density().steps[4].expr, "numpy")
    assert (k < 3).mean() == pytest.approx(float(np.mean(under(i, 1.0, p.k_scale))), abs=5e-3)
    assert (k < 3).mean() == pytest.approx(0.20, abs=0.02)


# --- depth.ipynb, market/depth.py -------------------------------------------


def test_kernel_code_is_the_derived_gain():
    """depth.gain, gain_approx, short_run and propagator against the
    telescoping derivation, and a standing step through depth.respond."""
    G = dd.telescoping().numeric("impact", "a")
    for v in draws(i1=(0.001, 0.02), i2=(0.001, 0.02), t1=(60, 600), t2=(600, 20000), step=(1, 30), q=(-0.5, 0.5)):
        k = depth.Kernel(impacts=(v["i1"], v["i2"]), taus=(v["t1"], v["t2"]))
        a = depth.alphas(k, v["step"])
        want = sum(G(i_, a_) for i_, a_ in zip(k.impacts, a))
        assert depth.gain(k, v["step"]) == pytest.approx(want, rel=1e-12)
        # gain_approx drops the series' -1/2 per component; what is left is
        # the dt / (12 tau) term.
        rest = depth.gain_approx(k, v["step"]) - sum(k.impacts) / 2 - want
        assert rest == pytest.approx(-sum(i_ * v["step"] / (12 * t_) for i_, t_ in zip(k.impacts, k.taus)), rel=0.05, abs=1e-9)
        assert depth.short_run(k, v["step"]) == pytest.approx(sum(i_ * (1 - a_) for i_, a_ in zip(k.impacts, a)), rel=1e-12)
        lags = np.arange(int(50 * v["t2"] / v["step"]))
        assert depth.propagator(k, v["step"], lags).sum() == pytest.approx(want, rel=1e-6)
    k = depth.power()
    n = int(40 * 10800 / 10)
    total, _, _ = depth.respond(k, np.full((1, n), 0.3), 10.0)
    assert total.sum() == pytest.approx(depth.gain(k, 10.0) * 0.3, rel=1e-6)


def test_kernel_gain_is_lower_iff_sum_impact_tau_is():
    """With the impacts summing to today's, the kernel's gain falls below
    the single baseline's when sum impact_j tau_j < impact tau, up to the
    order dt/tau correction."""
    lead = dd.kernel_vs_single(2).result
    for v in draws(i1=(0.001, 0.02), t1=(60, 3600), t2=(600, 20000)):
        imp = 0.02
        i1 = min(v["i1"], imp - 1e-4)
        k = depth.Kernel(impacts=(i1, imp - i1), taus=(v["t1"], v["t2"]))
        diff = depth.gain(k, 10.0) - depth.gain(depth.single(imp, 3600.0), 10.0)
        sym = {sp.Symbol("impact_1", positive=True): i1, sp.Symbol("impact_2", positive=True): imp - i1,
               sp.Symbol("tau_1", positive=True): v["t1"], sp.Symbol("tau_2", positive=True): v["t2"],
               dd.tau: 3600.0, dd.dt: 10.0}
        assert diff == pytest.approx(float(lead.subs(sym)), abs=0.01 * imp)
    today, kern = depth.gain(depth.single(), 10.0), depth.gain(depth.power(), 10.0)
    assert today == pytest.approx(7.2, abs=0.05) and kern == pytest.approx(3.6, abs=0.05)


def test_thinning_never_multiplies_past_one_over_dmin():
    """depth.share against the derived piecewise multiplier."""
    mult = sp.lambdify([dd.sig, dd.sig_bar, dd.dmin], dd.max_gain().steps[1].expr, "numpy")
    for v in draws(sig=(0.001, 1), dmin=(0.1, 1)):
        d = float(depth.share(v["sig"], 0.04, v["dmin"]))
        assert 1 / d == pytest.approx(float(mult(v["sig"], 0.04, v["dmin"])), rel=1e-12)
        assert 1 / d <= depth.max_gain(depth.Thin(dmin=v["dmin"])) + 1e-12


# --- hawkes.ipynb, market/hawkes.py -----------------------------------------


def test_hawkes_code_is_the_derived_arithmetic():
    """hawkes.kernel, spectral_radius, mean_rate and symmetric against the
    derivations, and keep_rate's background giving back mu."""
    A = sp.lambdify([dh.nb, dh.cross], dh.symmetric().steps[0].expr, "numpy")
    for v in draws(n=(0, 0.95), c=(0, 1), b=(0.05, 2), mu_s=(0.1, 5), mu_b=(0.1, 5)):
        assert hawkes.kernel(v["b"], np.arange(1, 4000)).sum() == pytest.approx(1.0, rel=1e-9)
        ex = hawkes.symmetric(v["n"], cross=v["c"])
        a = np.array(ex.n)
        assert a == pytest.approx(np.array(A(v["n"], v["c"]), dtype=float), rel=1e-12)
        assert hawkes.spectral_radius(a) == pytest.approx(v["n"], rel=1e-9)
        mu = np.array([v["mu_s"], v["mu_b"]])
        m = hawkes.mean_rate(mu, a)
        assert m.sum() == pytest.approx(float(dh.cascade_size()(n=v["n"])) * mu.sum(), rel=1e-9)
        assert hawkes.mean_rate((np.eye(2) - a) @ mu, a) == pytest.approx(mu, rel=1e-9)
        assert hawkes.mean_rate([v["mu_s"]], [[v["n"]]])[0] == pytest.approx(dh.mean_rate()(mu=v["mu_s"], n=v["n"]), rel=1e-12)
    assert hawkes.MEAN_ABS == pytest.approx(float(dh.mean_abs().result), rel=1e-15)


def test_relative_multiplier_is_the_derived_rule():
    """hawkes.multiplier against derive.hawkes.relative: n in units of the
    sides' rates is D n D^-1 in trades, with n's spectral radius; with
    keep_rate a side with no heat keeps 1 - its row of n, and at the
    settled heat every side's multiplier is 1, whatever the two rates;
    without it the settled multiplier is (I - n)^-1 1."""
    d = dh.relative()
    trades = sp.lambdify(dh.REL_SYMBOLS, d.steps[1].expr, "numpy")
    for v in draws(n00=(0, 0.6), n01=(0, 0.35), n10=(0, 0.35), n11=(0, 0.6), mu_s=(0.1, 5), mu_b=(0.1, 20)):
        a = np.array([[v["n00"], v["n01"]], [v["n10"], v["n11"]]])
        mu = np.array([[v["mu_s"], v["mu_b"]]])
        t = np.array(trades(*(v[k] for k in ("n00", "n01", "n10", "n11", "mu_s", "mu_b"))), dtype=float)
        assert hawkes.spectral_radius(t) == pytest.approx(hawkes.spectral_radius(a), rel=1e-9)
        assert hawkes.multiplier(a, np.zeros((1, 2)), mu, True) == pytest.approx(1 - a.sum(axis=1)[None], rel=1e-12)
        for keep in (True, False):
            m = hawkes.multiplier(a, hawkes.settled_heat(a, mu, keep), mu, keep)
            want = np.ones(2) if keep else np.linalg.solve(np.eye(2) - a, np.ones(2))
            assert m[0] == pytest.approx(want, rel=1e-12)
        assert hawkes.mean_rate((1 - a.sum(axis=1)) * mu[0], t) == pytest.approx(mu[0], rel=1e-9)


# --- price.ipynb, price_lib.py ----------------------------------------------


def test_price_rates_are_the_derived_ones():
    """price_lib.jacobian is the derived matrix, residual the derived
    share, and the slow rate the weakened pull to first order in kappa."""
    slow = dpr.baseline_matrix().numeric("kappa", "c", "d", "tau")
    res = sp.lambdify([dpr.c, dpr.dip, dpr.tau], dpr.residual(), "numpy")
    J = sp.lambdify([dpr.kappa, dpr.c, dpr.dip, dpr.tau], dpr.baseline_matrix().steps[0].expr, "numpy")
    for v in draws(kappa=(0.001, 0.01), baseline=(600, 7200), impact=(0.005, 0.05), dip=(0, 2000), wallets=(50, 400)):
        p = pl.Price(vol=0.8, drift=0, regime_rate=2, jump_rate=0, jump_mean=0, jump_sd=0, wallet_depth=40,
                     baseline=v["baseline"], average=7200, impact=v["impact"], kappa=v["kappa"], trend=0, step=10,
                     wallets=v["wallets"])
        f = pl.Flow(dip_full=v["dip"])
        assert pl.jacobian(p, f) == pytest.approx(np.array(J(p.kappa, p.c, f.dip, p.tau), dtype=float), rel=1e-12)
        assert pl.residual(p, f) == pytest.approx(res(p.c, f.dip, p.tau), rel=1e-12)
        assert pl.rates(p, f)[1] == pytest.approx(slow(p.kappa, p.c, f.dip, p.tau), rel=0.05)
