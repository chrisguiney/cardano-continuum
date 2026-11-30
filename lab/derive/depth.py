"""depth.ipynb: thinning's bound and the impact kernel's gain
(market/depth.py), derived."""

from __future__ import annotations

import sympy as sp

from . import Derivation, pos, real

a, impact, tau, dt, dmin, sig, sig_bar, h, delta = pos("a impact tau dt d_min sigma sigma_bar h delta")
q, b = real("q b")


def max_gain() -> Derivation:
    """d = clamp(sigma_bar / sigma, dmin, 1), so a move is multiplied by at most 1/dmin."""
    d = Derivation("Thinning multiplies a move by at most 1/d_min")
    share = d.step("The book's share is $\\bar\\sigma/\\sigma$, kept between $d_{min}$ and 1: in pieces of the recent "
                   "sd $\\sigma$,", sp.Piecewise((1, sig <= sig_bar), (sig_bar / sig, sig < sig_bar / dmin), (dmin, True)))
    mult = d.step("A move through the book is multiplied by $1/d$:", sp.piecewise_fold(1 / share))
    d.step("In the middle piece $\\sigma/\\bar\\sigma$ is below $1/d_{min}$ because $\\sigma < \\bar\\sigma/d_{min}$; "
           "past it the multiplier stays at", mult.args[-1][0])
    return d.conclude("So the most is", mult.args[-1][0], name=sp.Symbol("max"), stated=1 / dmin,
                      conditions=["$d_{min} \\le 1$; for the closed rule's $\\tanh(e/d)$ the move is capped at impact anyway"])


def telescoping() -> Derivation:
    """A baseline b += a (q - b): q - b sums to (1 - a)/a times b's change, so
    a lasting change delta of q moves log price once by impact (1 - a)/a delta."""
    d = Derivation("Why a baseline's impact telescopes: the gain (1 - a)/a")
    bk, bk1, qk = sp.symbols("b_k b_{k-1} q_k", real=True)
    upd = d.step("Each step the baseline moves $a$ of the way to the flow:", sp.Eq(bk, bk1 + a * (qk - bk1)))
    ex = d.step("The excess the price hears is $q_k - b_k$; put the update in:", sp.factor(qk - upd.rhs))
    d.step("The baseline's own move is $a(q_k - b_{k-1})$, so the excess is $(1-a)/a$ times it:",
           sp.simplify(ex / (upd.rhs - bk1)))
    d.step("Summed over any run of steps the baseline's moves add up to its total change, so the excess sums to "
           "$(1-a)/a$ times that. A lasting change $\\delta$ of the flow ends with the baseline $\\delta$ higher, and "
           "the price moved by impact times", (1 - a) / a * delta)
    G = impact * (1 - a) / a
    ser = sp.series(G.subs(a, 1 - sp.exp(-h)), h, 0, 2).removeO()
    d.step("With $a = 1 - e^{-h}$, $h = dt/\\tau$, for a short step:", sp.Eq(sp.Symbol("G"), sp.expand(ser)))
    k = sp.Symbol("k", integer=True, nonnegative=True)
    area = sp.summation(impact * (1 - a) ** (k + 1), (k, 0, sp.oo))
    d.step("It is also the propagator's total area: one depth of excess still stands at impact$(1-a)^{\\ell+1}$ "
           "$\\ell$ steps on, and summed over $\\ell$ that is", sp.simplify(sp.piecewise_fold(area).args[0][0]))
    return d.conclude("So", G, name=sp.Symbol("G"), stated=impact * (1 - a) / a,
                      conditions=["the baseline averages the saturated flow, as price.go's does"])


def kernel_vs_single(J: int = 3) -> Derivation:
    """With the component impacts summing to the single baseline's, the
    kernel's gain is lower iff sum impact_j tau_j < impact tau (to order dt/tau)."""
    d = Derivation("When the kernel's gain is below today's")
    imps = sp.symbols("impact_1:%d" % (J + 1), positive=True)
    taus = sp.symbols("tau_1:%d" % (J + 1), positive=True)

    def g_approx(i_, t_):
        return i_ * (t_ / dt - sp.Rational(1, 2) + dt / (12 * t_))

    Gk = sum(g_approx(i_, t_) for i_, t_ in zip(imps, taus))
    d.step("Each component's gain is impact$_j(1-a_j)/a_j \\approx$ impact$_j(\\tau_j/dt - 1/2 + dt/12\\tau_j)$; summed:", Gk)
    G1 = g_approx(sum(imps), tau)
    diff = sp.expand(Gk - G1)
    d.step("Today's single baseline with the same total impact has $\\tau$; the difference is", diff)
    lead = sp.expand(sum(i_ * t_ for i_, t_ in zip(imps, taus)) - sum(imps) * tau) / dt
    d.step("The $-1/2$ terms cancel because the impacts sum to today's. What is left is the leading term", lead)
    corr = dt / 12 * (sum(i_ / t_ for i_, t_ in zip(imps, taus)) - sum(imps) / tau)
    assert sp.simplify(diff - lead - corr) == 0
    d.step("plus a correction of order $dt/\\tau$:", corr)
    return d.conclude("So the kernel's gain is lower when this is negative:", lead, name=sp.Symbol("G_kernel - G_today"),
                      stated=(sum(i_ * t_ for i_, t_ in zip(imps, taus)) - sum(imps) * tau) / dt,
                      conditions=["the components' impacts sum to today's impact (depth.power does this)",
                                  "to order $dt/\\tau$: the next term is $dt/12$ times $\\sum$impact$_j/\\tau_j - $impact$/\\tau$"])
