"""Market-model measurement for cardano-continuum: is the engine's ADA price
like the real one, and by how much does a change improve it?

    moments  the stylized facts of a return series, and their block-bootstrap
             standard errors
    garch    GARCH(1,1), the null model: clustering with no traders
    ou       the Ornstein-Uhlenbeck arithmetic of how far the price wanders
    split    the walk split into news (the fundamental) and noise (the gap)
    engine   the same moments and the simulation-only targets from a run's
             records
    score    the scorecard J = g' W g, its table and the held-out split
    data     the committed real and simulated data

market.ipynb walks through all of it; noise.ipynb tests the split.
"""
