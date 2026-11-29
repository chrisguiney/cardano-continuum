"""Runs the notebooks top to bottom so they cannot rot.

By default they read the small fixtures (and the shipped profiles). Point the
guide at real data with GUIDE_REAL=1 and GUIDE_CHAIN / GUIDE_EXPORT, or `pytest
--guide-real` with those set.
"""

import os

import nbclient
import nbformat
import pytest

from helpers import LAB

NOTEBOOKS = ["guide.ipynb", "explore.ipynb", "price.ipynb", "market.ipynb", "noise.ipynb", "closed.ipynb", "selling.ipynb", "depth.ipynb", "hawkes.ipynb"]

# interact() draws inside widget output areas, where an exception never
# reaches the cell. The test swaps it for a direct call at the functions'
# default arguments, so a broken callback fails the run.
DIRECT_INTERACT = """
import ipywidgets
def _interact(f=None, **kw):
    if callable(f):
        f()
        return f
    return lambda g: (g(), g)[1]
ipywidgets.interact = _interact
"""


def load(name):
    return nbformat.read(os.path.join(LAB, name), as_version=4)


def run_notebook(name, env):
    """Execute a notebook with the given environment variables set, and
    restore the environment afterwards."""
    notebook = load(name)
    notebook.cells.insert(0, nbformat.v4.new_code_cell(DIRECT_INTERACT))
    before = {key: os.environ.get(key) for key in env}
    os.environ.update(env)
    try:
        client = nbclient.NotebookClient(notebook, timeout=600, kernel_name="python3",
                                         resources={"metadata": {"path": LAB}})
        client.execute()
    finally:
        for key, value in before.items():
            if value is None:
                os.environ.pop(key, None)
            else:
                os.environ[key] = value
    return notebook


def run_guide(env):
    return run_notebook("guide.ipynb", env)


def text_of(notebook):
    """Everything the notebook printed, one entry per output (an output
    that is not printed text, such as a figure, contributes an empty line)."""
    printed = []
    for cell in notebook.cells:
        for output in cell.get("outputs", []):
            printed.append(output.get("text", "") if output.output_type == "stream" else "")
    return "\n".join(printed)


def images(notebook):
    """How many figures the notebook drew."""
    return sum("image/png" in output.get("data", {}) for cell in notebook.cells for output in cell.get("outputs", []))


@pytest.mark.parametrize("name", NOTEBOOKS)
def test_committed_notebooks_have_no_outputs(name):
    """Outputs make diffs unreadable and can leak local paths; notebooks are
    committed cleared."""
    for cell in load(name).cells:
        if cell.cell_type == "code":
            assert not cell.outputs and cell.execution_count is None, f"{name}: outputs not cleared"


def test_guide_runs_on_fixtures_and_shows_the_mainnet_placeholder():
    """Every cell of the guide executes on the fixtures and draws its
    figures; mainnet shows as not fitted exactly when it has no shipped
    profile."""
    notebook = run_guide({"GUIDE_REAL": "0"})
    printed = text_of(notebook)
    assert "test fixtures" in printed
    assert "preview: " in printed and "preprod: " in printed
    assert images(notebook) >= 18
    mainnet_fitted = os.path.exists(os.path.join(LAB, "..", "profiles", "mainnet.yaml"))
    assert ("mainnet: not fitted yet" in printed) != mainnet_fitted


def test_explore_runs_the_fit_and_grade_loop_on_fixtures():
    """The calibration notebook fits the fixture chain, prints a profile
    and draws its two figures."""
    notebook = run_notebook("explore.ipynb", {"GUIDE_REAL": "0"})
    printed = text_of(notebook)
    assert "test fixtures" in printed
    assert "profiles:" in printed
    assert images(notebook) >= 2


def test_price_runs_on_the_run_fixture():
    """The price notebook derives the mean field, simulates the SDE and
    reads the fixture run's Price records, drawing every figure."""
    notebook = run_notebook("price.ipynb", {})
    printed = text_of(notebook)
    assert "half-life" in printed and "fit over" in printed
    assert images(notebook) >= 6


def test_market_runs_on_the_committed_data():
    """The market notebook measures real ADA, checks the three findings on
    the committed sweep, fits GARCH and prints both scorecards, drawing
    every figure."""
    notebook = run_notebook("market.ipynb", {})
    printed = text_of(notebook)
    assert "ENGINE TODAY" in printed and "GARCH(1,1), tuning seeds" in printed and "J held-out" in printed
    assert "inside 0.25x-4x" in printed and "impact share of variance" in printed
    assert images(notebook) >= 7


def test_noise_runs_on_the_committed_data():
    """The noise notebook checks the split by Monte Carlo, compares band
    inclusion and crash visibility, scores the options and lists them,
    drawing every figure."""
    notebook = run_notebook("noise.ipynb", {})
    printed = text_of(notebook)
    assert "proposed inside 0.25x-4x over 4 h" in printed and "half-life of a 50% crash" in printed
    assert "vol-first (B)" in printed and "C strong pull" in printed and "real ADA variance ratio" in printed
    assert images(notebook) >= 7


def test_closed_runs_on_the_committed_data():
    """The closed-market notebook calibrates the wanted flow from the
    sweep, predicts current against closed over 1,000 twins, tests the
    news anchor, scores the market and draws every figure."""
    notebook = run_notebook("closed.ipynb", {})
    printed = text_of(notebook)
    assert "the floats' cap on filled net buying" in printed and "profile arithmetic" in printed
    assert "half-life h (median)" in printed and "closed (defaults)" in printed and "current (open)" in printed
    assert "news priced" in printed and "J held-out" in printed and "GARCH(1,1)" in printed
    assert images(notebook) >= 10


def test_selling_runs_on_the_committed_data():
    """The selling notebook measures today's rule against the proposed one:
    the Odean ratio, the panic's loop gain, the crash tests, the dip slope,
    volume against |return| and the scorecard, drawing every figure."""
    notebook = run_notebook("selling.ipynb", {})
    printed = text_of(notebook)
    assert "Odean (1998)" in printed and "loop gain bound L" in printed and "stop max" in printed
    assert "dip slope" in printed and "vol_corr (engine alignment)" in printed and "ABM proposed" in printed
    assert images(notebook) >= 8


def test_depth_runs_on_the_committed_data():
    """The depth notebook measures the variants of thinning depth and the
    kernel: the variance budget, clustering against dmin, the Monte Carlo
    moments, GARCH fitted to the paths, the scorecard and the round trip,
    drawing every figure."""
    notebook = run_notebook("depth.ipynb", {})
    printed = text_of(notebook)
    assert "wallets (impact)" in printed and "reaches real ADA lag 1" in printed and "gain G" in printed
    assert "(iv) whole step, dmin 0.3" in printed and "control, scope step" in printed and "alpha + beta" in printed
    assert "GARCH(1,1)" in printed and "J6" in printed and "pump then dump" in printed
    assert images(notebook) >= 9


def test_hawkes_runs_on_the_committed_data():
    """The Hawkes notebook measures the excitation variants: the process
    and its cascade, real ADA's volume lead and lag, the tuning sweeps,
    the Monte Carlo moments, the branching ratio estimated back, the crash
    aftershocks and the scorecard, drawing every figure."""
    notebook = run_notebook("hawkes.ipynb", {})
    printed = text_of(notebook)
    assert "mean cascade" in printed and "leads ln V by a day" in printed and "fitted to real ADA" in printed
    assert "flow acf lag 1" in printed and "estimated, mu known" in printed and "price half-life" in printed
    assert "GARCH(1,1)" in printed and "J7" in printed
    assert images(notebook) >= 6


def test_guide_runs_on_real_data_when_asked(request):
    if not request.config.getoption("--guide-real"):
        pytest.skip("pass --guide-real with GUIDE_CHAIN and GUIDE_EXPORT set")
    notebook = run_guide({"GUIDE_REAL": "1"})
    assert "REAL preprod chain" in text_of(notebook)
