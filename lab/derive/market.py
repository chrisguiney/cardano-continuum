"""market.ipynb section 4: the spread of the walk around its fundamental
(market/ou.py), derived."""

from __future__ import annotations

import sympy as sp

from . import Derivation, pos, real

sigma, lam_j, sd_j, m_j, mu, rho, kappa, t, u, s2 = pos("sigma lambda_J sigma_J m_J mu rho kappa t u s_2")
V = sp.Function("V")


def regime_rate() -> Derivation:
    """The variance per hour a drift of +-mu flipping at rate rho adds."""
    d = Derivation("The regime drift acts like noise of mu^2/rho per hour")
    k = sp.Symbol("k", integer=True, nonnegative=True)
    flips = sp.exp(-rho * u) * (rho * u) ** k / sp.factorial(k)
    d.step("The drift is $+\\mu$ or $-\\mu$. Flips come at rate $\\rho$, so the number of flips in a gap of $u$ "
           "hours is Poisson with mean $\\rho u$; an even number keeps the sign ($+\\mu^2$), an odd one flips it "
           "($-\\mu^2$). The correlation of two drifts $u$ apart is", sp.Eq(sp.Symbol("C(u)"), mu ** 2 * sp.Sum((-1) ** k * flips, (k, 0, sp.oo))))
    corr = d.step("The sum is a known series, $e^{-\\rho u}e^{-\\rho u}$:",
                  sp.Eq(sp.Symbol("C(u)"), sp.simplify(mu ** 2 * sp.summation((-1) ** k * flips, (k, 0, sp.oo)))))
    rate = d.step("The variance its integral adds per hour is the correlation summed over every lag, both sides:",
                  2 * sp.integrate(corr.rhs, (u, 0, sp.oo)))
    return d.conclude("So the regime adds", rate, name=sp.Symbol("s_{regime}"), stated=mu ** 2 / rho,
                      conditions=["the regime is short against the pull: its correlation time is $1/(2\\rho)$ "
                                  "(a regime itself lasts $1/\\rho$ on average)"])


def regime_exact() -> Derivation:
    """The exact stationary variance of the gap the regime alone opens
    against a pull kappa: mu^2 / (kappa (kappa + 2 rho))."""
    d = Derivation("The regime's exact share of the gap")
    a, b = pos("s s'")
    d.step("With the pull, the gap is the drift's past, each instant $s$ back shrunk by $e^{-\\kappa s}$: "
           "$x = \\int_0^\\infty e^{-\\kappa s}\\,\\mu\\,r(t-s)\\,ds$. Its variance is the double integral of the "
           "shrinkings times the drift's correlation:",
           sp.Integral(sp.exp(-kappa * (a + b)) * mu ** 2 * sp.exp(-2 * rho * sp.Abs(a - b)), (a, 0, sp.oo), (b, 0, sp.oo)))
    inner = sp.integrate(sp.exp(-kappa * (a + b)) * mu ** 2 * sp.exp(-2 * rho * (a - b)), (a, b, sp.oo))
    d.step("Split it at $s = s'$; the two halves are equal. The inner integral over $s > s'$ is", sp.simplify(inner))
    var = sp.simplify(2 * sp.integrate(inner, (b, 0, sp.oo)))
    d.step("and the outer one, doubled:", var)
    approx = (mu ** 2 / rho) / (2 * kappa)
    d.step("The fast-noise rule (variance rate over $2\\kappa$) gives $\\mu^2/(2\\kappa\\rho)$; the ratio of the "
           "exact to that is", sp.simplify(var / approx))
    return d.conclude("So the exact variance is", var, name=sp.Symbol("V_{regime}"),
                      stated=mu ** 2 / (kappa * (kappa + 2 * rho)))


def noise_rate() -> Derivation:
    """s2: the variance per hour the walk, the jumps and the regime add."""
    d = Derivation("The walk's variance per hour, s2")
    w = d.step("Brownian noise of $\\sigma$ per $\\sqrt{\\text{hour}}$ adds", sigma ** 2)
    j = d.step("Jumps at rate $\\lambda_J$ an hour of mean $m_J$ and sd $\\sigma_J$ add each jump's second "
               "moment times the rate:", lam_j * (sd_j ** 2 + m_j ** 2))
    r = d.step("The regime adds (regime_rate):", regime_rate().result)
    return d.conclude("Independent sources add their variances:", w + j + r, name=s2,
                      stated=sigma ** 2 + mu ** 2 / rho + lam_j * (sd_j ** 2 + m_j ** 2))


def spread() -> Derivation:
    """Var x(t) = s2 (1 - exp(-2 kappa t)) / (2 kappa) from x = 0."""
    d = Derivation("How the gap's variance grows and settles")
    ode = d.step("Over $dt$ the pull shrinks $x$ by $(1-\\kappa\\,dt)$, so its variance by about $1 - 2\\kappa\\,dt$, "
                 "and the noise adds $s_2\\,dt$:", sp.Eq(V(t).diff(t), s2 - 2 * kappa * V(t)))
    sol = d.step("Solve from $V(0) = 0$:", sp.dsolve(ode, V(t), ics={V(0): 0}))
    lim = d.step("Long after the start it settles at", sp.limit(sol.rhs, t, sp.oo))
    d.step("With no pull the variance just grows:", sp.limit(sol.rhs, kappa, 0))
    return d.conclude("So", sol.rhs, name=sp.Symbol("V(t)"),
                      stated=s2 * (1 - sp.exp(-2 * kappa * t)) / (2 * kappa))


DEFAULTS = {"sigma": 0.8, "mu": 0.4, "rho": 2.0, "lambda_J": 3.0, "sigma_J": 0.08, "m_J": 0.0, "kappa": 0.3}


def defaults_numbers() -> dict:
    """The section's numbers at the pre-split defaults: s2, the stationary
    sd, the sd at 4 h with and without the pull, and the regime's two
    variances."""
    v = {sp.Symbol(k, positive=True): x for k, x in DEFAULTS.items()}
    s2v = float(noise_rate().result.subs(v))
    sol = spread().result.subs(v).subs(s2, s2v)
    return {"s2": s2v, "sd_inf": (s2v / (2 * DEFAULTS["kappa"])) ** 0.5, "sd_4h": float(sp.sqrt(sol.subs(t, 4))),
            "sd_4h_no_pull": (s2v * 4) ** 0.5, "regime_fast": float((mu ** 2 / rho / (2 * kappa)).subs(v)),
            "regime_exact": float(regime_exact().result.subs(v))}
