"""hawkes.ipynb: the branching arithmetic of a Hawkes process
(market/hawkes.py), derived."""

from __future__ import annotations

import sympy as sp

from . import Derivation, pos, real

b, mu, nb, cross, m = pos("b mu n c m")
l, k = sp.symbols("ell k", integer=True, positive=True)


def kernel_sum() -> Derivation:
    """phi(l) = (1 - e^-b) e^(-b (l - 1)) sums to one over l >= 1."""
    d = Derivation("The trade kernel sums to one")
    phi = d.step("The share of a trade's influence that lands $\\ell$ steps later:", (1 - sp.exp(-b)) * sp.exp(-b * (l - 1)))
    d.step("Summed over every later step, a geometric series:", sp.Sum(phi, (l, 1, sp.oo)))
    total = sp.simplify(sp.summation(phi, (l, 1, sp.oo)))
    return d.conclude("So", total, name=sp.Symbol("\\sum\\varphi"), stated=sp.Integer(1),
                      conditions=["$b > 0$; so the proposal's $\\alpha/b$ is the branching ratio $n$ itself"])


def mean_rate() -> Derivation:
    """The stationary mean is mu / (1 - n): m = mu + n m."""
    d = Derivation("The mean rate of a Hawkes process: mu/(1 - n)")
    eq = d.step("Settled, the mean count $m$ is the background plus what past trades cause; each causes $n$ over "
                "its lifetime, and the kernel sums to one, so", sp.Eq(m, mu + nb * m))
    return d.conclude("Solve for $m$:", sp.solve(eq, m)[0], name=m, stated=mu / (1 - nb),
                      conditions=["$n < 1$: otherwise there is no finite settled mean"])


def cascade_size() -> Derivation:
    """One trade's family is 1 + n + n^2 + ... = 1/(1 - n) on average."""
    d = Derivation("A cascade's mean size: 1/(1 - n)")
    d.step("One outside trade causes $n$ children on average, they cause $n^2$, and so on. The family's mean size is",
           sp.Sum(nb ** k, (k, 0, sp.oo)))
    s = sp.summation(nb ** (k - 1), (k, 1, sp.oo))
    d.step("SymPy sums it, and says when it converges:", s)
    return d.conclude("So, for $n < 1$,", sp.piecewise_fold(s).args[0][0], name=sp.Symbol("size"), stated=1 / (1 - nb),
                      conditions=["$n < 1$; for several types, $\\mathbf 1^T(I - A)^{-1}e_j$, which is $1/(1-n)$ "
                                  "when every column of $A$ sums to $n$ (as hawkes.symmetric's do)"])


def symmetric() -> Derivation:
    """hawkes.symmetric's matrix: eigenvalues n and n (1 - 2c), spectral radius
    n; mean rate (I - A)^-1 mu; keep_rate's background (I - A) mu keeps mu."""
    d = Derivation("Two types: the symmetric branching matrix")
    A = d.step("Each trade causes $n(1-c)$ of its own side and $nc$ of the other:",
               sp.Matrix([[nb * (1 - cross), nb * cross], [nb * cross, nb * (1 - cross)]]))
    ev = d.step("Its eigenvalues:", sorted(A.eigenvals().keys(), key=sp.default_sort_key))
    d.step("For $0 \\le c \\le 1$, $|n(1-2c)| \\le n$, so the spectral radius is $n$: the process is stationary iff "
           "$n < 1$, since the generations $A^k$ shrink exactly when every eigenvalue is under one in size.", ev)
    mus = sp.Matrix(sp.symbols("mu_s mu_b", positive=True))
    I = sp.eye(2)
    d.step("The settled mean of the two counts solves $m = \\mu + A m$:", sp.simplify((I - A).inv() * mus))
    d.step("A family started by one trade of either side has mean size $\\mathbf 1^T (I - A)^{-1} e_j$:",
           sp.simplify(sp.ones(1, 2) * (I - A).inv()))
    keep = sp.simplify((I - A).inv() * ((I - A) * mus))
    d.step("keep_rate scales the background to $(I - A)\\mu$; the settled mean is then", keep)
    return d.conclude("So with keep_rate the long-run rate is the background's own:", keep, name=sp.Symbol("m"),
                      stated=mus, conditions=["$n < 1$ and a constant background"])


def mean_abs() -> Derivation:
    """A calm step's mean size: E|Z| sigma = sigma sqrt(2/pi)."""
    from sympy.stats import E, Normal

    d = Derivation("A calm step's mean size, the attention unit")
    Z = Normal("Z", 0, 1)
    d.step("A calm step is $\\bar\\sigma Z$, $Z$ standard normal. Its mean size is $\\bar\\sigma E|Z|$, with", sp.Symbol("E|Z|"))
    return d.conclude("SymPy integrates it:", sp.simplify(E(sp.Abs(Z))), name=sp.Symbol("E|Z|"),
                      stated=sp.sqrt(2 / sp.pi))
