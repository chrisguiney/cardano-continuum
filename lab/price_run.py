#!/usr/bin/env python3
"""Summarise a fake run's ADA price and order flow for price.ipynb, as one
small JSON file.

    continuum run --fake --seed 7 --epochs 24 --out RUN
    python price_run.py RUN --out tests/fixtures/price/run.json

The log holds a Quote record every quote interval (ADA/USD at that time) and
a Price record for every step whose predecessor had flow or supply: the
step moved to, ADA/USD there, the ADA bought and sold in the step before,
the book's depth, the log moves the excess demand's impact and the
fundamental's pull made, and the ADA wanted to buy and to sell (filled or
not), the part of the sales forced, the supply stream's ADA and the
excess demand in depths (internal/engine/internal/wire/market.go Price).
The summary keeps both:

    step_seconds  the market's step
    quotes        [seconds, ADA/USD] per Quote record
    moves         [step, ADA/USD, bought, sold, base, depth, impact, pull,
                   want_buy, want_sell, forced, supply, excess]
                  per Price record

base is the old open rule's baseline, 0 in a log of the closed market;
the last five are 0 in a log from before it.

Only the standard library is used, so it runs outside the lab image. The
output is byte-identical for the same run: keys sorted, numbers rounded.
"""

from __future__ import annotations

import argparse
import json
import os

from humans_run import records

DIGITS = 6
# The default markets step (profile.DefaultMarkets): a Price record's step
# times this is its time.
STEP_SECONDS = 10


def summarise(log: str) -> dict:
    """The quotes and price moves of the run's log."""
    quotes, moves = [], []
    for r in records(log, {"Quote", "Price"}):
        b = r["body"]
        if r["kind"] == "Quote":
            quotes.append([round(r["at"] / 1000, 3), round(b["ada"], DIGITS)])
            continue
        moves.append([b["step"], round(b["ada"], DIGITS), round(b["buy"], 3), round(b["sell"], 3),
                      round(b.get("base", 0.0), 3), round(b["depth"], 3),
                      round(b["impact"], DIGITS + 2), round(b["pull"], DIGITS + 2)]
                     + [round(b.get(k, 0.0), 3) for k in ("want_buy", "want_sell", "forced", "supply")]
                     + [round(b.get("excess", 0.0), DIGITS)])
    return {"step_seconds": STEP_SECONDS, "quotes": quotes, "moves": moves}


def main() -> None:
    ap = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    ap.add_argument("run", help="run directory holding events.log")
    ap.add_argument("--out", required=True)
    args = ap.parse_args()
    out = summarise(os.path.join(args.run, "events.log"))
    with open(args.out, "w") as f:
        json.dump(out, f, sort_keys=True, separators=(",", ":"))
        f.write("\n")


if __name__ == "__main__":
    main()
