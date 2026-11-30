"""The notebooks' formulas, derived step by step with SymPy.

Each module matches a notebook (noise, closed, selling, depth, hawkes,
price, market) and has one function per formula that notebook states. A
function returns a Derivation: the steps in words and symbols, the result
SymPy reaches, and the formula as the notebook writes it. In a notebook the
last line of a cell, `dc.rest_price()`, renders the steps with the result
boxed; tests/test_derivations.py asserts every result equals what the
notebook states and that the lab's numeric code computes the same thing.

The package is apart from market/ on purpose: market/ is the numeric
mirror of the engine and imports only numpy, while this is teaching
material that needs SymPy and is read rather than run in a loop.
"""

from __future__ import annotations

from dataclasses import dataclass, field

import sympy as sp


@dataclass
class Step:
    """One line of a derivation: what is done, in words, then the result."""
    words: str
    expr: object


@dataclass
class Derivation:
    """A formula derived in steps. result is what SymPy reaches, name the
    symbol it is written for, stated the formula as the notebook states it
    (None when the notebook gives none), and conditions what the result
    needs to hold, in words."""
    title: str
    steps: list = field(default_factory=list)
    result: object = None
    name: object = None
    stated: object = None
    conditions: list = field(default_factory=list)

    def step(self, words: str, expr):
        """Append a step and return its expression, so a derivation reads as
        a sequence of assignments."""
        self.steps.append(Step(words, expr))
        return expr

    def conclude(self, words: str, result, name=None, stated=None, conditions=()):
        """Set the result (boxed when shown) and what the notebook says it is."""
        self.steps.append(Step(words, None))
        self.result, self.name, self.stated = result, name, stated
        self.conditions = list(conditions)
        return self

    def matches(self) -> bool:
        """Whether the result simplifies to the stated formula."""
        if self.stated is None:
            raise ValueError(self.title + ": no stated formula to compare")
        return same(self.result, self.stated)

    def __call__(self, **values) -> float:
        """The result at numeric values of its symbols, by name."""
        expr = _rhs(self.result)
        subs = {s: values[s.name] for s in expr.free_symbols}
        return float(expr.subs(subs).evalf())

    def numeric(self, *names):
        """The result as a numpy function of the symbols named, in order."""
        expr = _rhs(self.result)
        syms = {s.name: s for s in expr.free_symbols}
        return sp.lambdify([syms.get(n, sp.Symbol(n)) for n in names], expr, "numpy")

    def _repr_markdown_(self) -> str:
        lines = ["**" + self.title + "**", ""]
        for i, st in enumerate(self.steps, 1):
            lines.append("%d. %s" % (i, st.words))
            if st.expr is not None:
                lines += ["", "   $$" + _latex(st.expr) + "$$", ""]
        res = _latex(self.result if self.name is None else sp.Eq(self.name, _rhs(self.result), evaluate=False))
        lines += ["", "$$\\boxed{" + res + "}$$", ""]
        if self.stated is not None:
            lines.append("SymPy: the result %s the notebook's formula, $%s$." % (
                "equals" if self.matches() else "**differs from**", _latex(self.stated)))
        for c in self.conditions:
            lines.append("- Holds when: " + c)
        return "\n".join(lines)

    def __repr__(self) -> str:
        out = [self.title]
        for i, st in enumerate(self.steps, 1):
            out.append("%d. %s" % (i, st.words))
            if st.expr is not None:
                out.append("     " + sp.sstr(st.expr))
        out.append("=> " + sp.sstr(self.result))
        for c in self.conditions:
            out.append("   holds when: " + c)
        return "\n".join(out)


def same(a, b) -> bool:
    """Whether two expressions (or equations, by their right-hand sides) are
    equal after simplification."""
    if isinstance(a, sp.logic.boolalg.Boolean) or isinstance(b, sp.logic.boolalg.Boolean):
        return sp.simplify(a) == sp.simplify(b)
    if isinstance(a, sp.MatrixBase) or isinstance(b, sp.MatrixBase):
        return bool(sp.simplify(sp.Matrix(a) - sp.Matrix(b)).is_zero_matrix)
    d = sp.simplify(_rhs(a) - _rhs(b))
    if d == 0 or sp.simplify(sp.radsimp(sp.expand_log(d, force=True))) == 0:
        return True
    # A difference of logs: their ratio of arguments is one.
    return bool(d.has(sp.log)) and sp.simplify(sp.radsimp(sp.expand(sp.exp(d)))) == 1


def _rhs(e):
    return e.rhs if isinstance(e, sp.Equality) else e


def _latex(e) -> str:
    if isinstance(e, str):
        return e
    if isinstance(e, (list, tuple)):
        return ",\\quad ".join(_latex(x) for x in e)
    return sp.latex(e)


def pos(names: str):
    """Positive real symbols."""
    return sp.symbols(names, positive=True)


def real(names: str):
    """Real symbols."""
    return sp.symbols(names, real=True)
