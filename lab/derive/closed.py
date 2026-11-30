"""closed.ipynb: the closed market's resting price, rate, stability and
level (market/closed.py), derived.

Names follow closed.py: q_f fiat-sized buys, q_a ADA-sized buys, q_s
ADA-sized sales, q_x fiat-sized forced sales, all per wallet per step in
depths at the start price; S_0 the standing supply; eta its lean on the
price; u = ln P - ln P0; g the factor on fiat buying; n steps an hour.
"""

from __future__ import annotations

import sympy as sp

from . import Derivation, pos, real

q_f, q_a, q_s, q_x, eta, imp, n, kappa, dt, N, N0, B, P, P0, t, w0 = pos(
    "q_f q_a q_s q_x eta impact n kappa dt N N_0 B P P_0 t w_0")
S0, u, ref, ell, f, a, c, lam = real("S_0 u ref ell f a c lambda")
g, gam, r = pos("g gamma r")
w = sp.Function("w")


def excess(u=u, ref=ref, g=g, s0=S0, scale=1):
    """e in depths: wanted buys less wanted sales less the supply, closed.excess."""
    return (q_f * g - q_x) * sp.exp(-u) + q_a - q_s - s0 * scale * sp.exp(eta * (u - ref))


def standing() -> Derivation:
    """S0 = q_f + q_a - q_s - q_x makes the start the resting point."""
    d = Derivation("The standing supply that makes the start the resting price")
    e = d.step("Excess demand at log price $u$ from the start, the supply leaning on its reference $\\bar u$:",
               sp.Eq(sp.Symbol("e"), excess()))
    at = d.step("At the start ($u = \\bar u = 0$, fiat as it was, $g = 1$):", e.rhs.subs({u: 0, ref: 0, g: 1}))
    return d.conclude("It is zero there when", sp.solve(at, S0)[0], name=S0, stated=q_f + q_a - q_s - q_x)


def rest_price() -> Derivation:
    """P* = B / (S0 N) for fiat buying alone and eta = 0."""
    d = Derivation("Where the price rests: P* = B/(S_0 N)")
    d.step("Households spend $B$ dollars a step; at price $P$ that buys $B/P$ ADA.", B / P)
    eq = d.step("The supply is $S_0$ ADA per wallet, $S_0 N$ in all. Excess demand is zero when they are equal:",
                sp.Eq(B / P, S0 * N))
    star = d.step("Solve for the price:", sp.solve(eq, P)[0])
    d.step("Choosing $S_0$ so that $P^* = P_0$ gives $S_0 = B/(P_0 N)$, the ADA the households want per wallet "
           "at the start: in depths, $q_f$.", sp.solve(sp.Eq(star, P0), S0)[0])
    return d.conclude("So", star, name=sp.Symbol("P^*"), stated=B / (S0 * N))


def gain() -> Derivation:
    """Near the start each step moves u to u (1 - a), a = impact (q_f - q_x + eta S0)."""
    d = Derivation("The flow's gain a and rate r")
    e = excess(ref=0, g=1)
    slope = d.step("Linearise $e$ near the start with the reference held: its slope in $u$ is", sp.diff(e, u).subs(u, 0))
    d.step("so $e \\approx$ slope $\\times u$; fiat buys lean against a move with weight $q_f$, the supply with "
           "$\\eta S_0$, forced sales with it. For small $e$, $\\tanh e \\approx e$, and one step moves $u$ by "
           "impact times that: the gain is", -imp * slope)
    d.step("$n$ steps an hour give the rate per hour, $r = n\\,a$:", sp.factor(-n * imp * slope))
    return d.conclude("So", sp.factor(-imp * slope), name=a, stated=imp * (q_f - q_x + eta * S0),
                      conditions=["the averaging window is off (smooth 0): with it the rate is smaller "
                                  "(see smoothed_map)"])


def halving() -> Derivation:
    """With eta = kappa = 0 the ratio w = P/P* relaxes at r: w = 1 - (1 - w0) e^{-rt};
    a halving is half healed in log at -ln(2 - sqrt 2)/r = 0.535/r."""
    d = Derivation("How a halved price heals")
    d.step("With fiat buying alone, $\\eta = 0$ and $\\kappa = 0$, the supply is $q_f$ and $e = q_f(e^{-u} - 1) = "
           "q_f(P^*/P - 1)$. Per hour, with $\\tanh e \\approx e$:",
           sp.Eq(sp.Symbol("d\\ln P/dt"), r * (1 / w(t) - 1)))
    ode = d.step("Write $w = P/P^*$; then $dw/dt = w \\cdot d\\ln P/dt$:", sp.Eq(w(t).diff(t), r * (1 - w(t))))
    sol = d.step("Solve from $w(0) = w_0$:", sp.dsolve(ode, w(t), ics={w(0): w0}))
    half = sol.rhs.subs(w0, sp.Rational(1, 2))
    d.step("For a halving, $w_0 = 1/2$:", half)
    th = sp.Symbol("t_h", positive=True)
    root = sp.solve(sp.Eq(half.subs(t, th), 1 / sp.sqrt(2)), th)[0]
    d.step("In log terms it is half healed when $\\ln w = \\tfrac12 \\ln\\tfrac12$, $w = 1/\\sqrt 2$:",
           sp.Eq(th, sp.simplify(root)))
    d.step("Numerically,", sp.Eq(th, sp.N(root * r, 4) / r))
    return d.conclude("So the half-life of a halving is", sp.simplify(root), name=sp.Symbol("t_h"),
                      stated=-sp.log(2 - sp.sqrt(2)) / r,
                      conditions=["$\\tanh e \\approx e$: at a halving $e = q_f$, and $\\tanh$ runs under $e$ by about "
                                  "$q_f^2/3$; at the drain's $q_f = 0.43$ the healing still follows the curve within 1%",
                                  "$\\eta = \\kappa = 0$, no averaging window, fiat buying alone"])


def stability() -> Derivation:
    """With no averaging window, u -> (1 - a - kappa dt) u shrinks iff 0 < a + kappa dt < 2."""
    d = Derivation("When the step map is stable (no averaging window)")
    k = sp.Symbol("k", real=True)
    m = d.step("Per step the flow takes $a\\,u$ and the pull $\\kappa\\,dt\\,u$, so the gap is multiplied by", 1 - k)
    d.step("($k = a + \\kappa dt$.) It shrinks when that factor is under 1 in size:", sp.Abs(m) < 1)
    sol = sp.solve_univariate_inequality(sp.Abs(m) < 1, k, relational=True)
    return d.conclude("which is", sol, name=None, stated=sp.And(0 < k, k < 2),
                      conditions=["the lower bound matters: a forced-sale flow ($q_x > q_f + \\eta S_0$) makes "
                                  "$a < 0$ and the gap grows"])


def smoothed_map() -> Derivation:
    """The step map with the wanted flow averaged (weight gamma a step)
    before tanh: its matrix, stability (Jury) and when it rings."""
    d = Derivation("The averaging window: stability and overdamping")
    M = sp.Matrix([[1 - c - gam * a, 1 - gam], [-gam * a, 1 - gam]])
    d.step("Split the gain: $a = $ impact$(q_f - q_x)$ acts through the averaged flow $\\bar n$, which takes "
           "$\\gamma = 1 - e^{-dt/\\text{smooth}}$ of each step's flow; $c = $ impact$\\,\\eta S_0 + \\kappa\\,dt$ "
           "(the supply's lean and the pull) acts at once. With $m$ = impact times $\\bar n$'s departure, "
           "$m_k = (1-\\gamma)m_{k-1} - \\gamma a u_k$ and $u_{k+1} = (1-c)u_k + m_k$. On $(u_k, m_{k-1})$ the step is",
           M)
    T, D = sp.simplify(M.trace()), sp.factor(M.det())
    d.step("Its eigenvalues $\\lambda$ solve $\\lambda^2 - T\\lambda + D = 0$ with", sp.Eq(sp.Symbol("T"), T))
    d.step("and", sp.Eq(sp.Symbol("D"), D))
    j1, j2 = sp.factor(1 - T + D), sp.factor(1 + T + D)
    d.step("A quadratic's roots lie inside the unit circle iff $|D| < 1$, $1 - T + D > 0$ and $1 + T + D > 0$ "
           "(the Jury test). The second is", sp.Eq(sp.Symbol("1-T+D"), j1))
    d.step("so the total gain $a + c$ must be positive; the third is", sp.Eq(sp.Symbol("1+T+D"), j2))
    d.step("so $\\gamma a < (2-\\gamma)(2-c)$. With no window ($\\gamma = 1$) these are $0 < a + c < 2$; a window lets "
           "the lagged gain $a$ run past 2.", sp.simplify(sp.And(j1 > 0, j2 > 0).subs(gam, 1)))
    disc = sp.expand(T ** 2 - 4 * D)
    d.step("The roots are real (no ringing: the gap closes without overshooting) when $\\Delta = T^2 - 4D \\ge 0$:",
           sp.Eq(sp.Symbol("Delta"), sp.factor(disc)))
    ac = (sp.sqrt(1 - c) - sp.sqrt(1 - gam)) ** 2 / gam
    d.step("$\\Delta$ is falling in $a$ while $T > 0$, and is zero at", sp.Eq(sp.Symbol("a_c"), ac))
    W = sp.Symbol("W", positive=True)
    series = sp.series(ac.subs(c, 0).subs(gam, 1 - sp.exp(-1 / W)), W, sp.oo, 3).removeO()
    d.step("With no unlagged gain ($c = 0$) and a window of $W$ = smooth/step steps, $\\gamma = 1 - e^{-1/W}$, and "
           "for long windows", sp.Eq(sp.Symbol("a_c"), sp.simplify(series)))
    d.step("Complex roots still decay: their size is $\\sqrt D$, under one whenever the map is stable, so ringing "
           "is an overshoot, not an instability.", sp.Eq(sp.Abs(lam), sp.sqrt(D)))
    return d.conclude("So the window rings once the lagged gain passes", ac, name=sp.Symbol("a_c"),
                      conditions=["$a W < 1/4$ is the overdamping limit only when nothing acts unlagged ($\\eta = 0$, "
                                  "$\\kappa dt \\approx 0$): it is $a_c$ at $c = 0$ to order $1/W^3$",
                                  "with the supply's lean the limit is $(\\sqrt{1-c} - \\sqrt{1-\\gamma})^2/\\gamma$, "
                                  "zero at $c = \\gamma$"])


def jury(a_, c_, gam_) -> bool:
    """The smoothed map's stability at numbers, from smoothed_map's Jury
    conditions."""
    T = 2 - gam_ - c_ - gam_ * a_
    D = (1 - gam_) * (1 - c_)
    return abs(D) < 1 and 1 - T + D > 0 and 1 + T + D > 0


def smoothed_matrix():
    """The smoothed step map's matrix as a numpy function of (a, c, gamma)."""
    M = sp.Matrix([[1 - c - gam * a, 1 - gam], [-gam * a, 1 - gam]])
    return sp.lambdify([a, c, gam], M, "numpy")


def _linear_level(ref_, pull: bool, fund=0):
    """u solving n impact e = kappa (u - fund) to first order in u, ln g and fund."""
    e = excess(ref=ref_, g=sp.exp(ell)).subs(S0, q_f + q_a - q_s - q_x)
    e_lin = sum(sp.diff(e, v).subs({u: 0, ell: 0, f: 0}) * v for v in (u, ell, f))
    drift = n * imp * e_lin + (kappa * (fund - u) if pull else 0)
    return sp.simplify(sp.solve(sp.Eq(drift, 0), u)[0])


def level_frozen() -> Derivation:
    """Reference held at the start, kappa 0, fiat buying alone:
    a fiat factor g moves u by ln g / (1 + eta), whatever the impact."""
    d = Derivation("Level shift with the reference frozen and no pull")
    e = excess(ref=0).subs({q_a: 0, q_s: 0, q_x: 0, S0: q_f})
    eq = d.step("Fiat buying alone ($S_0 = q_f$), fiat times $g$, the supply's reference held at the start. "
                "Excess demand is zero when", sp.Eq(q_f * g * sp.exp(-u), q_f * sp.exp(eta * u)))
    d.step("Take logs: $\\ln g - u = \\eta u$. Impact is not in it.", sp.Eq(sp.log(g) - u, eta * u))
    sol = sp.solve(eq, u)[0]
    d.step("With ADA-sized sales and forced sales in the flow the level is no longer exact; to first order it is",
           _linear_level(0, False))
    return d.conclude("So", sp.simplify(sol), name=u, stated=sp.log(g) / (1 + eta),
                      conditions=["all of the flow is fiat-sized buying ($q_a = q_s = q_x = 0$); otherwise the "
                                  "first-order line above"])


def level_moving() -> Derivation:
    """Reference the price's own moving average, kappa 0: the level ends at
    the full ln g, at any eta."""
    d = Derivation("Level shift with the moving average caught up, no pull")
    e = excess(ref=u).subs(S0, q_f + q_a - q_s - q_x)
    d.step("Once the moving average $\\bar u$ has caught up with the price, the supply's lean "
           "$e^{\\eta(u - \\bar u)}$ is one and $\\eta$ drops out. Excess demand is", sp.simplify(e))
    sol = sp.solve(sp.Eq(e, 0), u)[0]
    d.step("Zero at", sp.Eq(u, sp.simplify(sol)))
    return d.conclude("With no forced sales ($q_x = 0$) that is", sp.simplify(sol.subs(q_x, 0)), name=u,
                      stated=sp.log(g),
                      conditions=["no forced sales; with them the level is $\\ln\\frac{q_f g - q_x}{q_f - q_x}$, "
                                  "more than $\\ln g$"])


def level_pull() -> Derivation:
    """Moving average, pull kappa: to first order the level is r/(r+kappa)
    ln g, with r = n impact q_f (the supply's lean has washed out)."""
    d = Derivation("Level shift with the pull: the flow and the fundamental share it")
    d.step("Where the flow's push $n\\,$impact$\\,\\tanh e$ and the pull $-\\kappa u$ cancel. To first order in $u$ "
           "and $\\ln g$, with the moving average caught up, the level is", _linear_level(u, True))
    frozen = _linear_level(0, True)
    d.step("With the reference held instead it is", frozen)
    r_mov = n * imp * q_f
    return d.conclude("With no forced sales, write $r = n\\,$impact$\\,q_f$:",
                      sp.simplify(_linear_level(u, True).subs(q_x, 0)), name=u,
                      stated=r_mov / (r_mov + kappa) * ell,
                      conditions=["$\\ln g$ small (here $\\ell = \\ln g$) and no forced sales",
                                  "$r$ is $n\\,$impact$\\,q_f$, not closed.rate's $n\\,$impact$(q_f - q_x + \\eta S_0)$: "
                                  "with the moving average caught up the supply's lean is gone; the two agree at "
                                  "$\\eta = 0$"])


def fund_passthrough() -> Derivation:
    """Supply leaning on the fundamental: the price keeps eta/(1+eta) of news."""
    d = Derivation("Supply against the fundamental: how much news is priced")
    eq = d.step("Fiat buying alone, the supply leaning on $\\ln F = f$: excess demand is zero when",
                sp.Eq(q_f * sp.exp(-u), q_f * sp.exp(eta * (u - f))))
    sol = d.step("Take logs and solve:", sp.Eq(u, sp.solve(sp.Eq(-u, eta * (u - f)), u)[0]))
    d.step("With the pull on as well (it also draws $u$ toward $f$), to first order, $r = n\\,$impact$\\,q_f$:",
           sp.simplify(_linear_level(f, True, fund=f).subs({q_a: 0, q_s: 0, q_x: 0}).subs(n * imp * q_f, r)))
    return d.conclude("So the share of news priced is", sp.simplify(sol.rhs / f), name=sp.Symbol("share"),
                      stated=eta / (1 + eta), conditions=["$\\kappa = 0$; with the pull, the line above"])


def growth() -> Derivation:
    """Per-wallet supply: P* does not move with N. Fixed supply: u = ln(N/N0)."""
    d = Derivation("A growing population: per-wallet against fixed supply")
    per = excess(ref=0).subs(S0, q_f + q_a - q_s - q_x)
    d.step("Per wallet, every term of $e$ is per wallet, so $N$ is not in it at all:", sp.Eq(sp.Symbol("e"), per))
    fixed = excess(ref=0, scale=N0 / N).subs({S0: q_f, q_a: 0, q_s: 0, q_x: 0, eta: 0, g: 1})
    d.step("A fixed total supply is $N_0/N$ of it per wallet. Fiat buying alone, $\\eta = 0$:",
           sp.Eq(sp.Symbol("e"), fixed))
    sol = sp.solve(sp.Eq(fixed, 0), u)[0]
    return d.conclude("Zero at", sp.simplify(sol), name=u, stated=sp.log(N / N0),
                      conditions=["fiat buying alone and $\\eta = 0$ for the fixed supply's closed form"])


def forced_drag() -> Derivation:
    """The flow stops healing when q_x = q_f + eta S0."""
    d = Derivation("Forced sales: when the flow stops healing")
    a_ = imp * (q_f - q_x + eta * S0)
    d.step("The gain is", sp.Eq(a, a_))
    at = sp.solve(sp.Eq(a_, 0), q_x)[0]
    d.step("It is zero when", sp.Eq(q_x, at))
    rest = sp.solve(sp.Eq(q_x, at.subs(S0, q_f + q_a - q_s - q_x)), q_x)[0]
    d.step("With $S_0$ the resting value (closed.standing), $S_0$ itself holds $q_x$; solving again:",
           sp.Eq(q_x, sp.simplify(rest)))
    return d.conclude("So", at, name=q_x, stated=q_f + eta * S0,
                      conditions=["$S_0$ given; when $S_0$ is the resting value the threshold is "
                                  "$q_f + \\eta(q_a - q_s)/(1+\\eta)$"])


def overdamping_window() -> Derivation:
    """With nothing acting unlagged, a window of W steps rings once the
    lagged gain passes about 1/(4 W): a W < 1/4."""
    d = Derivation("The window's overdamping limit: gain times window under a quarter")
    W = sp.Symbol("W", positive=True)
    ac = smoothed_map().result.subs(c, 0)
    d.step("Take the limit $a_c$ with $c = 0$ (no supply lean, the pull's $\\kappa dt$ left out):", ac)
    sub = d.step("A window of $W$ = smooth/step steps weighs each step by $\\gamma = 1 - e^{-1/W}$:", ac.subs(gam, 1 - sp.exp(-1 / W)))
    ser = sp.series(sub, W, sp.oo, 4).removeO()
    d.step("Expand for long windows: the $1/W^2$ terms cancel, so", sp.Eq(sp.Symbol("a_c"), ser))
    return d.conclude("To leading order", sp.limit(sub * W, W, sp.oo) / W, name=sp.Symbol("a_c"),
                      stated=1 / (4 * W),
                      conditions=["$c = 0$: no supply lean ($\\eta = 0$) and $\\kappa\\,dt$ negligible; "
                                  "at m1's $\\eta = 4$, $s_0 = 1.34$ the unlagged gain is $c = 0.108$ and the limit "
                                  "falls to $a_c = 0.004$"])
