"""Market-model measurement for cardano-continuum: is the engine's ADA price
like the real one, and by how much does a change improve it?

    moments  the stylized facts of a return series, and their block-bootstrap
             standard errors
    garch    GARCH(1,1), the null model: clustering with no traders
    ou       the Ornstein-Uhlenbeck arithmetic of how far the price wanders
    split    the walk split into news (the fundamental) and noise (the gap)
    closed   the closed market: wanted flow, a supply stream that restocks
             the floats, the price on excess demand; and today's open rule
    depth    depth that thins when recent volatility runs high, and impact
             that decays on several timescales, on the split walk
    selling  the wallets' selling rule, today's and a proposed one, in an
             agent-based model on the split walk
    hawkes   trades that trigger trades: a Hawkes process over the wallets'
             sales and buys, and attention to price moves, on the selling
             agents and a thinning book
    engine   the same moments and the simulation-only targets from a run's
             records
    score    the scorecard J = g' W g, its table and the held-out split
    data     the committed real and simulated data

market.ipynb walks through all of it; noise.ipynb tests the split;
closed.ipynb tests the closed market; selling.ipynb tests the selling rule;
depth.ipynb tests thinning depth and the multi-timescale kernel;
hawkes.ipynb tests cross-excited order arrival.
"""
