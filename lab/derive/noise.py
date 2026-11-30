"""noise.ipynb: the news/noise split of the walk (market/split.py), derived."""

from __future__ import annotations

import sympy as sp

from . import Derivation, pos, real

kappa, dt, s_n, s_f, s_d, V, R, Nn, q, h = pos("kappa dt s_N s_F s_x V R N q h")
lam_j, sd_j, m_j, drift = pos("lambda_J sigma_J m_J drift")
x, z = real("x z")


def gap_spread() -> Derivation:
    """The gap x = ln P - ln F is an AR(1) step, OU in the limit; its
    stationary sd is s_N / sqrt(2 kappa)."""
    d = Derivation("The gap's spread: sd(x) = s_N / sqrt(2 kappa)")
    d.step("Subtract the fundamental's step from the price's: the news terms cancel and one step of the gap is",
           sp.Eq(sp.Symbol("x_{k+1}"), (1 - kappa * dt) * sp.Symbol("x_k") + s_n * sp.sqrt(dt) * z))
    rec = d.step("$z$ is a fresh standard normal draw, independent of $x_k$, so the variances add: the pull keeps "
                 "$(1-\\kappa dt)^2$ of the gap's variance and the noise adds $s_N^2\\,dt$:",
                 sp.Eq(sp.Symbol("V_{k+1}"), (1 - kappa * dt) ** 2 * V + s_n ** 2 * dt))
    exact = d.step("Settled, the variance is the same after a step as before it. Solve $V = (1-\\kappa dt)^2 V + s_N^2 dt$:",
                   sp.Eq(V, sp.factor(sp.solve(sp.Eq(V, rec.rhs), V)[0])))
    cont = d.step("A step is short ($\\kappa\\,dt = 0.3/360$), so let $dt \\to 0$:", sp.limit(exact.rhs, dt, 0))
    return d.conclude("The sd is the square root:", sp.sqrt(cont), name=sp.Symbol("sd(x)"),
                      stated=s_n / sp.sqrt(2 * kappa),
                      conditions=["$\\kappa\\,dt \\ll 1$; the exact step variance is $s_N^2/(\\kappa(2-\\kappa dt))$, "
                                  "larger by $1/(1-\\kappa dt/2)$, 0.04% at $\\kappa = 0.3$"])


def gap_exact() -> sp.Expr:
    """The exact stationary variance of the stepped gap."""
    return gap_spread().steps[2].expr.rhs


def noise_for() -> Derivation:
    """The noise that gives a gap spread s_x: s_x sqrt(2 kappa)."""
    d = Derivation("The noise for a chosen gap spread")
    eq = d.step("Set the spread to the target $s_x$:", sp.Eq(s_d, gap_spread().result))
    return d.conclude("and solve for the noise:", sp.solve(eq, s_n)[0], name=s_n, stated=s_d * sp.sqrt(2 * kappa))


def half_life() -> Derivation:
    """A gap the pull alone closes halves in ln 2 / kappa hours."""
    d = Derivation("The pull's half-life: ln 2 / kappa")
    k = sp.Symbol("k", positive=True)
    d.step("With the noise left out each step keeps $1-\\kappa dt$ of the gap, so after $k$ steps",
           sp.Eq(sp.Symbol("x_k"), x * (1 - kappa * dt) ** k))
    ks = d.step("Half is left when $(1-\\kappa dt)^k = 1/2$:", sp.Eq(k, sp.log(2) / -sp.log(1 - kappa * dt)))
    hours = d.step("In hours that is $k\\,dt$:", ks.rhs * dt)
    return d.conclude("As the step shrinks:", sp.limit(hours, dt, 0), name=sp.Symbol("t_{1/2}"),
                      stated=sp.log(2) / kappa,
                      conditions=["$\\kappa\\,dt \\ll 1$ (exact in steps: $\\ln 2 / -\\ln(1-\\kappa dt)$)"])


def step_variance() -> Derivation:
    """A step return's variance: (s_F^2 + s_N^2 + jumps) dt, the regime
    drift adding only drift^2 dt^2."""
    d = Derivation("A step return's sd")
    nj = sp.Symbol("n_J")
    lam = lam_j * dt
    d.step("A step adds the news $s_F\\sqrt{dt}\\,z_1$, the noise $s_N\\sqrt{dt}\\,z_2$, the jumps and the regime's "
           "$\\pm\\text{drift}\\,dt$; they are independent, so their variances add. The two walks give",
           (s_f ** 2 + s_n ** 2) * dt)
    d.step("The jumps: $n_J$ of them arrive, Poisson with mean $\\lambda_J dt$ (so variance $\\lambda_J dt$ too), "
           "and add $n_J m_J + \\sigma_J\\sqrt{n_J}\\,z$. Given $n_J$ the variance is $\\sigma_J^2 n_J$, "
           "and the mean $m_J n_J$ varies with $n_J$:",
           sp.Eq(sp.Symbol("Var_J"), sp.Symbol("E[\\sigma_J^2 n_J]") + sp.Symbol("Var(m_J n_J)")))
    from sympy.stats import E, Poisson, variance

    n = Poisson("n_J", lam)
    jumps = d.step("which is", sp.factor(sd_j ** 2 * E(n) + m_j ** 2 * variance(n)))
    reg = d.step("The regime moves a step by $\\pm\\text{drift}\\cdot dt$ (no $\\sqrt{dt}$), with mean zero over the "
                 "regimes, so it adds", (drift * dt) ** 2)
    d.step("Its share of a step's variance, for small $dt$, goes to zero with $dt$:",
           sp.limit(reg / ((s_f ** 2 + s_n ** 2) * dt + jumps), dt, 0))
    total = (s_f ** 2 + s_n ** 2 + lam_j * (sd_j ** 2 + m_j ** 2)) * dt
    return d.conclude("Leaving the regime out:", sp.sqrt(total), name=sp.Symbol("sd(r)"),
                      stated=sp.sqrt((s_f ** 2 + s_n ** 2 + lam_j * (sd_j ** 2 + m_j ** 2)) * dt),
                      conditions=["the regime's $\\text{drift}^2 dt^2$ is negligible: 0.07% of the step variance "
                                  "at the old walk's drift 0.4; the pull's $\\kappa dt$ is 0.08% a step"])


def variance_ratio() -> Derivation:
    """The variance ratio of q steps: news adds q R dt, the settled gap
    2 V (1 - exp(-kappa q dt)), against q (R + N) dt."""
    d = Derivation("The variance ratio of the split")
    Vx = Nn / (2 * kappa)
    d.step("Over $q$ steps the price moves by the fundamental's move plus the gap's change. The fundamental's "
           "variance grows as $q R\\,dt$ ($R$ the news variance per hour).", q * R * dt)
    d.step("A settled OU gap $q$ steps apart is correlated $e^{-\\kappa q dt}$, so its change has variance "
           "$2V(1 - e^{-\\kappa q dt})$ with $V = N/2\\kappa$ ($N$ the noise variance per hour):",
           2 * Vx * (1 - sp.exp(-kappa * q * dt)))
    vr = (q * R * dt + 2 * Vx * (1 - sp.exp(-kappa * q * dt))) / (q * (R + Nn) * dt)
    d.step("The ratio divides by $q$ times one step's variance, $(R+N)\\,dt$:", vr)
    d.step("Over few steps ($q\\,dt \\to 0$) the gap's change is as big as its noise and the ratio is", sp.limit(vr, q, 0))
    d.step("Over many it is the news share:", sp.limit(vr, q, sp.oo))
    return d.conclude("So", vr, name=sp.Symbol("VR(q)"),
                      stated=(q * R * dt + 2 * (Nn / (2 * kappa)) * (1 - sp.exp(-kappa * q * dt))) / (q * (R + Nn) * dt),
                      conditions=["the gap has settled; in steps the correlation is $(1-\\kappa dt)^q$, "
                                  "which $e^{-\\kappa q dt}$ approximates"])


def news_passthrough() -> Derivation:
    """The split prices its news one for one: the slope of the price's move
    on the fundamental's is 1."""
    d = Derivation("The split prices all of its news")
    df, dx = sp.Symbol("\\Delta\\ln F"), sp.Symbol("\\Delta x")
    d.step("The price is the fundamental plus the gap, so its move is", sp.Eq(sp.Symbol("\\Delta \\ln P"), df + dx))
    d.step("The slope of a regression of the price's move on the fundamental's is their covariance over the "
           "fundamental's variance; the gap's noise is independent of the news, $\\text{Cov}(\\Delta\\ln F, \\Delta x) = 0$:",
           sp.Eq(sp.Symbol("slope"), (sp.Symbol("Var(\\Delta\\ln F)") + 0) / sp.Symbol("Var(\\Delta\\ln F)")))
    return d.conclude("So", sp.Integer(1), name=sp.Symbol("slope"), stated=sp.Integer(1),
                      conditions=["no impact term and no supply leaning on the price (closed.ipynb's anchor changes it)"])


def trading_clock() -> Derivation:
    """A step of variance s^2 v, v ~ Gamma(nu, 1/nu) (split.Split.activity):
    its variance stays s^2, and its kurtosis is 3 (1 + 1/nu)."""
    nu, v, s = pos("nu v s")
    d = Derivation("The trading clock keeps a step's variance: kurtosis 3 (1 + 1/nu)")
    pdf = d.step("The clock's variance multiplier $v$ is Gamma of shape $\\nu$ and scale $1/\\nu$:",
                 sp.Eq(sp.Symbol("f(v)"), nu ** nu * v ** (nu - 1) * sp.exp(-nu * v) / sp.gamma(nu))).rhs
    m1 = d.step("Its mean is one:", sp.Eq(sp.Symbol("E[v]"), sp.simplify(sp.integrate(v * pdf, (v, 0, sp.oo), conds="none")))).rhs
    m2 = d.step("and its second moment", sp.Eq(sp.Symbol("E[v^2]"),
                                               sp.simplify(sp.integrate(v ** 2 * pdf, (v, 0, sp.oo), conds="none")))).rhs
    var = d.step("Given $v$ the step is Gaussian of variance $s^2 v$, so its variance is $s^2 E[v]$, the clock-free "
                 "step's:", sp.Eq(sp.Symbol("E[r^2]"), s ** 2 * m1)).rhs
    fourth = d.step("and its fourth moment a Gaussian's $3\\sigma^4$ averaged over $v$:",
                    sp.Eq(sp.Symbol("E[r^4]"), 3 * s ** 4 * m2)).rhs
    return d.conclude("The kurtosis is the fourth moment over the variance squared:", sp.simplify(fourth / var ** 2),
                      name=sp.Symbol("K"), stated=3 * (1 + 1 / nu),
                      conditions=["the jumps are not on the clock; they add tails of their own"])


def laplace_tail() -> Derivation:
    """At shape 1 the clocked step is Laplace, so the 99th over the 75th
    percentile of |r| is ln 100 / ln 4."""
    v, s, t, b, p = pos("v s t b p")
    d = Derivation("At shape 1 a clocked step is Laplace: tail ratio ln 100 / ln 4")
    cf = d.step("At $\\nu = 1$ the multiplier is a standard exponential. A Gaussian of variance $s^2 v$ has "
                "characteristic function $e^{-s^2 v t^2/2}$; averaged over $v$:",
                sp.Eq(sp.Symbol("phi(t)"), sp.simplify(sp.integrate(sp.exp(-s ** 2 * v * t ** 2 / 2 - v), (v, 0, sp.oo),
                                                                  conds="none")))).rhs
    lap = (1 / (1 + b ** 2 * t ** 2)).subs(b, s / sp.sqrt(2))
    assert sp.simplify(cf - lap) == 0
    d.step("That is a Laplace's, $1/(1 + b^2 t^2)$, of scale $b = s/\\sqrt{2}$:",
           sp.Eq(sp.Symbol("phi(t)"), lap, evaluate=False))
    q = d.step("$|r|$ is then exponential of mean $b$, $P(|r| > x) = e^{-x/b}$, so its $p$-th quantile is",
               sp.Eq(sp.Symbol("q(p)"), -b * sp.log(1 - p))).rhs
    return d.conclude("The 99th over the 75th:", sp.simplify(q.subs(p, sp.Rational(99, 100)) / q.subs(p, sp.Rational(3, 4))),
                      name=sp.Symbol("tail"), stated=sp.log(100) / sp.log(4),
                      conditions=["a Gaussian step's is 2.24; jumps and the thinning book move it"])
