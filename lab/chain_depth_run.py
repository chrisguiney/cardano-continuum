#!/usr/bin/env python3
"""Collect a chain-depth comparison for market.ipynb: the same seeds run by
engine binaries that differ only in `chainDepth`
(internal/engine/internal/pay/pay.go), reduced to one small file.

    # per depth D, a binary built with chainDepth = D, then per seed S:
    continuum run --fake --seed S --epochs 24 --wallets 200 --out RUN > RUN.out
    python market_run.py summarise RUN/events.log --out sum/dD/seed-S.json
    (and the shocked twin, as for market_run.py, into sum/dD/shock-S.json)
    python chain_depth_run.py sum --logs LOGS --out data/chain_depth_sweep.json

LOGS holds each run's printed end-of-run report as dD-seed-S.out: the
payment, rejection and venue counts come from there, because the event-log
summary does not keep them. Per depth the file holds each seed's numbers
and, per number, the median and the 10% and 90% quantiles over seeds.
"""

from __future__ import annotations

import argparse
import glob
import json
import os
import re

import numpy as np

import market_run

PAYMENTS = re.compile(r"^payments: submitted (\d+), confirmed (\d+), released (\d+), skipped (\d+)", re.M)
REJECTIONS = re.compile(r"rejections ((?:\w+=\d+ ?)+)")
BUYS = re.compile(r"^markets: buys ([^;]+);", re.M)

# What each kept number means; the notebook prints these with the table.
FIELDS = {
    "dry_first5": "share of decisions finding every venue dry, first 5 run minutes",
    "dry_decision_share": "share of decisions finding every venue dry, whole run",
    "invest_dry": "household tranches refused for want of a venue with free ADA",
    "invest_dry_share": "share of household tranches refused as dry",
    "drained_share": "share of the 200,000 ADA of floats paid out (net) by the end",
    "buys": "exchange payouts (buys) made, all venues",
    "bought": "ADA bought over the run",
    "released": "payments written off (refused or expired) and released",
    "rejections": "transactions the ledger rejected, all reasons",
    "bad_inputs": "rejections for spending an input that is not on chain (BadInputsUTxO)",
    "impact_share": "share of step-return variance the order flow made",
    "half_life": "run hours for a 50% crash to half close",
}


def report(text: str) -> dict:
    """The counts of one run's printed end-of-run report (pure)."""
    p = PAYMENTS.search(text)
    rej = dict((k, int(v)) for k, v in (kv.split("=") for kv in REJECTIONS.search(text).group(1).split()))
    buys = sum(int(kv.split("=")[1]) for kv in BUYS.search(text).group(1).split())
    return {"submitted": int(p.group(1)), "confirmed": int(p.group(2)), "released": int(p.group(3)),
            "rejections": sum(rej.values()), "bad_inputs": rej.get("BadInputsUTxO", 0), "buys": buys}


def seed_numbers(seed: int, base: dict, shocked: dict | None, text: str) -> dict:
    r = market_run.row(seed, base, shocked)
    out = {"seed": seed, "dry_first5": r["dry_share_by_bin"][0], "drained_share": r["drained"] / r["floats"],
           "invest_dry": base["market"]["invest_dry"]}
    out.update({k: r.get(k) for k in ("dry_decision_share", "invest_dry_share", "bought", "impact_share", "half_life")})
    out.update(report(text))
    return out


def spread(rows: list[dict]) -> dict:
    """Per field: median, 10% and 90% over seeds (a never-reached half-life,
    null, is left out)."""
    out = {}
    for k in FIELDS:
        x = np.array([r[k] for r in rows if r.get(k) is not None], dtype=float)
        lo, med, hi = np.percentile(x, [10, 50, 90]) if len(x) else (np.nan,) * 3
        out[k] = {"median": market_run.clean(float(med)), "p10": market_run.clean(float(lo)),
                  "p90": market_run.clean(float(hi)), "n": int(len(x))}
    return out


def collect(folder: str, logs: str) -> dict:
    depths = {}
    for d_dir in sorted(glob.glob(os.path.join(folder, "d*")), key=lambda p: int(os.path.basename(p)[1:])):
        d = int(os.path.basename(d_dir)[1:])
        rows = []
        for p in sorted(glob.glob(os.path.join(d_dir, "seed-*.json")), key=lambda p: int(re.search(r"(\d+)\.json$", p).group(1))):
            s = int(re.search(r"seed-(\d+)\.json$", p).group(1))
            with open(p) as fh:
                base = json.load(fh)
            twin = os.path.join(d_dir, f"shock-{s}.json")
            shocked = json.load(open(twin)) if os.path.exists(twin) else None
            with open(os.path.join(logs, f"d{d}-seed-{s}.out")) as fh:
                rows.append(seed_numbers(s, base, shocked, fh.read()))
        depths[str(d)] = {"seeds": [r["seed"] for r in rows], "spread": spread(rows),
                          "rows": [{k: market_run.clean(v) for k, v in r.items()} for r in rows]}
    return {"note": "chainDepth comparison: fake runs of profiles/m1.yaml, 200 wallets, 24 epochs (4 run hours), "
                    "one binary per depth, same seeds; shocked twins halve ADA at 3600 s; see chain_depth_run.py",
            "fields": FIELDS, "depths": depths}


def main() -> None:
    ap = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    ap.add_argument("folder", help="folder of dD/seed-S.json and dD/shock-S.json summaries")
    ap.add_argument("--logs", required=True, help="folder of dD-seed-S.out end-of-run reports")
    ap.add_argument("--out", required=True)
    args = ap.parse_args()
    with open(args.out, "w") as f:
        json.dump(collect(args.folder, args.logs), f, sort_keys=True, indent=1)
        f.write("\n")


if __name__ == "__main__":
    main()
