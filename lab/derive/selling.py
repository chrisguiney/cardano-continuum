"""selling.ipynb: the disposition curve and the panic's loop gain
(market/selling.py), derived."""

from __future__ import annotations

import sympy as sp

from . import Derivation, pos, real

g_up, width, d_loss, k_min, k_scale, i, z, phi, s, hbar, wd, sig, w, impact, delta, rho_max = pos(
    "g_up w_D d_i k_min k_scale i z phi s hbar wallet_depth sigma_floor w impact delta rho_max")
gain, k = real("gain k")


def disposition() -> Derivation:
    """D is continuous at zero, flat for deep losses, and reaches 95% of its
    fall at three widths of loss; it has a kink at zero."""
    d = Derivation("The disposition curve D(gain)")
    up, down = 1 + g_up * gain, d_loss + (1 - d_loss) * sp.exp(gain / width)
    d.step("On gains $D$ is $1 + g_{up}\\,$gain; on losses it falls from 1 toward $d_i$ as $e^{\\text{gain}/w_D}$.",
           sp.Piecewise((up, gain >= 0), (down, True)))
    d.step("Approached from either side, $D$ at zero is", (sp.limit(up, gain, 0, "+"), sp.limit(down, gain, 0, "-")))
    d.step("so there is no step. A deep loss sells at the floor $d_i$, however deep:", sp.limit(down, gain, -sp.oo))
    slopes = d.step("The slopes at zero from the right and the left differ:",
                    (sp.diff(up, gain).subs(gain, 0), sp.diff(down, gain).subs(gain, 0)))
    d.step("so the curve has a kink at zero unless $g_{up} = (1-d_i)/w_D$; at the defaults ($d_i \\approx 0.6$, "
           "$w_D = 0.05$) it falls at 8 per unit of loss against 0.5 per unit of gain.",
           sp.solve(sp.Eq(*slopes), g_up)[0])
    share = sp.simplify((1 - down) / (1 - d_loss))
    d.step("The share of the fall to $d_i$ done at a loss is", share)
    d.step("At a loss of three widths (15% at $w_D = 0.05$) that is 95%:", share.subs(gain, -3 * width))
    jump = sp.limit(up, gain, 0, "+") - sp.limit(down, gain, 0, "-")
    return d.conclude("So the step at zero, right less left, is", jump, name=sp.Symbol("step"), stated=sp.Integer(0),
                      conditions=["continuous, not smooth: a kink at zero"])


def threshold_density() -> Derivation:
    """Thresholds k = k_min + k_scale E / i: the density is largest at k_min,
    where it is E[i] / k_scale."""
    d = Derivation("The panic thresholds' density")
    E = sp.Symbol("E", positive=True)
    d.step("A wallet's threshold is $k = k_{min} + k_{scale}E/i$, $E$ standard exponential, $i$ its impatience. "
           "Given $i$, $k - k_{min}$ is exponential with mean $k_{scale}/i$:", sp.Eq(k, k_min + k_scale * E / i))
    dens = i / k_scale * sp.exp(-i * (k - k_min) / k_scale)
    d.step("so its density for $k \\ge k_{min}$ is", dens)
    d.step("It falls everywhere ($i > 0$):", sp.diff(dens, k))
    top = d.step("so it is largest at $k_{min}$:", dens.subs(k, k_min))
    d.step("Over the wallets the density is the average over $i$, also falling, so its top is at $k_{min}$ too: "
           "$E[i]/k_{scale}$. The share under $k_{min} + z$ is",
           sp.simplify(sp.integrate(dens, (k, k_min, k_min + z))))
    return d.conclude("So", top, name=sp.Symbol("rho_max|i"), stated=i / k_scale,
                      conditions=["averaged over wallets: $\\rho_{max} = E[i]/k_{scale}$"])


def loop_gain() -> Derivation:
    """L = impact phi s hbar rho_max / (wallet_depth sigma_floor sqrt w), and
    the episode cap A = impact phi s hbar / wallet_depth."""
    d = Derivation("The panic's loop gain L and episode cap A")
    Nw = sp.Symbol("N", positive=True)
    zdrop = d.step("A fall that deepens the window's return by $\\delta$ lowers every armed wallet's $z$ by", delta / (sig * sp.sqrt(w)))
    newly = d.step("so the wallets newly past their thresholds are this many of the $sN$ panic-capable ones "
                   "($\\rho$ the thresholds' density, at most $\\rho_{max}$):", s * Nw * rho_max * zdrop)
    sold = d.step("Each sells $\\phi$ of its holding $\\bar h$:", newly * phi * hbar)
    move = d.step("Against a book $N\\,$wallet_depth deep that moves log price by at most impact times the sale over "
                  "the depth ($\\tanh$ has slope at most 1, the baseline only takes from it):", impact * sold / (Nw * wd))
    L = sp.simplify(move / delta)
    d.step("Divide by $\\delta$: the second round is $L$ times the first.", sp.Eq(sp.Symbol("L"), L))
    A = d.step("If every capable wallet panics once, the most the episode adds is", impact * phi * s * hbar / wd)
    d.step("So $L$ is $A$ in units of the window's floor sd, times the density:", sp.simplify(L / (A / (sig * sp.sqrt(w)))))
    d.step("With thresholds bunched at one value ($k_{scale} \\to 0$) the density, and $L$, have no bound:",
           sp.limit(L.subs(rho_max, sp.Symbol("Ei", positive=True) / k_scale), k_scale, 0, "+"))
    return d.conclude("So", L, name=sp.Symbol("L"),
                      stated=impact * phi * s * hbar * rho_max / (wd * sig * sp.sqrt(w)),
                      conditions=["$\\sigma_{floor}$ is the floored window sd: sigma_floor times the walk's step sd",
                                  "$L < 1$ makes each round smaller than the last"])


def episode_cap() -> sp.Expr:
    """A = impact phi s hbar / wallet_depth (loop_gain's step)."""
    return impact * phi * s * hbar / wd
