"""Reading the lab's committed market data: the real ADA daily series
(hack/ada-daily.py) and the engine sweep's per-seed summary (market_run.py)."""

from __future__ import annotations

import json

import numpy as np


def load_daily(path: str) -> dict:
    """The daily series: dates (ISO strings), price (ADA/USD at 00:00 UTC,
    the previous day's close) and volume (USD over the 24 h before it), plus
    the file's source and fetch date."""
    with open(path) as fh:
        d = json.load(fh)
    rows = d["rows"]
    return {"dates": [r[0] for r in rows], "price": np.array([r[1] for r in rows], dtype=float),
            "volume": np.array([r[2] for r in rows], dtype=float),
            "source": d["source"], "fetched": d["fetched"]}


def daily_returns(d: dict) -> tuple[np.ndarray, np.ndarray]:
    """Day t's log return, from close t-1 to close t, and the volume traded
    over the same 24 h: row t's volume, since it is the 24 h ending at row
    t's timestamp."""
    return np.diff(np.log(d["price"])), d["volume"][1:]


def load_sweep(path: str) -> dict:
    with open(path) as fh:
        return json.load(fh)
