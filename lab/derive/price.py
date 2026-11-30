"""price.ipynb: Ito's drift and the baseline's two rates (price_lib.py),
derived."""

from __future__ import annotations

import sympy as sp

from . import Derivation, pos, real

sigma, t, kappa, c, dip, tau, eps = pos("sigma t kappa c d tau epsilon")
x, u = real("x u")


def ito_median() -> Derivation:
    """A GBM dP = sigma P dW has d ln P = -sigma^2/2 dt + sigma dW: its
    median falls at sigma^2/2 an hour."""
    d = Derivation("Why the old walk crashed: Ito's -sigma^2/2")
    P = sp.Symbol("P", positive=True)
    lnP = sp.log(P)
    d.step("Ito's lemma: for $dP = \\sigma P\\,dW$ the change of $\\ln P$ is $\\ln'(P)\\,dP + \\tfrac12\\ln''(P)\\,(dP)^2$, "
           "with $(dW)^2 = dt$. The second-order term is",
           sp.simplify(sp.Rational(1, 2) * sp.diff(lnP, P, 2) * (sigma * P) ** 2))
    drift = -sigma ** 2 / 2
    d.step("So $\\ln P$ drifts at that per hour and its median follows. At vol 0.8 over four hours the typical path keeps",
           sp.N(sp.exp(drift * 4).subs(sigma, sp.Rational(4, 5)), 3))
    return d.conclude("So", drift, name=sp.Symbol("drift(\\ln P)"), stated=-sigma ** 2 / 2,
                      conditions=["the engine writes the equation for $\\ln P$ directly, without this term"])


def baseline_matrix() -> Derivation:
    """The linearised mean field with a baseline: its matrix, determinant
    kappa/tau, trace, and the residual 1/(1 + c d tau)."""
    d = Derivation("The baseline's two rates")
    J = sp.Matrix([[-kappa, c], [dip * kappa, -c * dip - 1 / tau]])
    d.step("In the gap $x$ and the excess $u = f(x) - B$: $\\dot x = -\\kappa x + c u$, and since $f' = -d$ below the "
           "fundamental and $\\dot B = u/\\tau$, $\\dot u = -d\\dot x - u/\\tau$. As a matrix:", J)
    d.step("Its determinant and trace:", (sp.simplify(J.det()), sp.simplify(J.trace())))
    r, s = sp.symbols("r s")
    poly = d.step("The rates $r$ are minus the eigenvalues: they solve", sp.expand((J + r * sp.eye(2)).det()))
    d.step("With no pull the rates are", sp.solve(poly.subs(kappa, 0), r))
    d.step("so the fast one is about $cd + 1/\\tau$. The slow one starts at zero; write it $r = \\kappa s$ and keep "
           "the terms of first order in $\\kappa$:", sp.expand(poly.subs(r, kappa * s)).coeff(kappa, 1))
    sl = kappa * sp.solve(sp.expand(poly.subs(r, kappa * s)).coeff(kappa, 1), s)[0]
    d.step("so", sp.Eq(sp.Symbol("r_{slow}"), sp.simplify(sl)))
    d.step("With no pull the gap ends where the flow leaves it: the excess decays at $cd + 1/\\tau$ from $-d x_0$, and "
           "$x$ gains $c$ times its integral, so $x_\\infty = x_0 + c(-d x_0)/(cd + 1/\\tau)$:",
           sp.simplify(1 + c * (-dip) / (c * dip + 1 / tau)))
    return d.conclude("So the slow rate, the weakened pull, is", sp.simplify(sl), name=sp.Symbol("kappa_eff"),
                      stated=kappa / (1 + c * dip * tau),
                      conditions=["to first order in $\\kappa$; price_lib.rates takes the exact eigenvalues",
                                  "flows small against the depth, so $\\tanh$ is linear"])


def residual() -> sp.Expr:
    """The share of a crash the flow leaves: 1 / (1 + c d tau)."""
    return sp.simplify(1 + c * (-dip) / (c * dip + 1 / tau))
