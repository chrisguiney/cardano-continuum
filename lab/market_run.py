#!/usr/bin/env python3
"""Summarise fake runs' markets for market.ipynb, then collect a sweep of
them into one small per-seed file.

    continuum run --fake --seed S --epochs 24 --wallets 200 --out RUN
    python market_run.py summarise RUN/events.log --out sweep/seed-S.json
    (the same seed with a profile whose markets.ada has
     shocks: [{at: 3600, log: -0.693}], into sweep/shock-S.json)
    python market_run.py collect sweep --held 8 --out data/engine_sweep.json

summarise keeps price_run.py's quotes and Price records and adds counts of
the run's trading records: every agenda decision that read a market
position and how many of them found every venue dry (IntentChosen, and
each wake of an IdleWakes run), the ADA each exchange paid out less what
it took in (Traded), household tranches made or refused (Invested,
Skipped), and the supply source's restocks (Restocked): how many, the ADA
paid in and returned, and each float a round found, as a share of its
exchange's target; the ADA the agendas' own trades filled and how many,
by the step they were submitted in (chosen_volume, chosen_trades); and
Odean's counts by agenda (realised gains, paper
gains, realised losses, paper losses: count_odean). A log may be gzipped.

collect turns each seed's summary, and its shocked twin's when present,
into the moments and targets of lab/market/engine.py: one row per seed,
marked tuning or held out. The raw logs run to gigabytes; the collected
file is what is committed.
"""

from __future__ import annotations

import argparse
import glob
import gzip
import json
import math
import os
import re
import shutil
import tempfile

from humans_run import records
from price_run import summarise as price_summary

LOVELACE_PER_ADA = 1_000_000
DRY_WHY = "no exchange with free ADA"
SMALL_WHY = "tranche below the minimum trade"
KINDS = {"IntentChosen", "IdleWakes", "Traded", "Invested", "Skipped", "Restocked", "Submitted"}
# The supply source's actor: the faucet's wallet (internal/keys FaucetID).
SOURCE = 0x7FFFFFFF
# The shock the shocked twins carry: ADA halved at the first run hour.
SHOCK_SECONDS = 3600
RUN_HOURS = 4.0
# Five run minutes: a month of the profile, and fine enough to see when venues go dry.
BIN_MS = 300_000
# The default markets step (price_run.STEP_SECONDS) in ms.
STEP_MS = 10_000
# The agenda behind a decision, from its idle score's reason
# (internal/agenda hodl.go, profit.go).
AGENDA_BY_IDLE = {"holder waits": "hodl", "profit seeker waits": "profit"}
# An idle wake's mark flags (internal/engine/internal/wire MarkGain, MarkLoss).
MARK_GAIN, MARK_LOSS = 4, 8
RG, PG, RL, PL = range(4)


def idle_wakes(b: dict):
    """(at, dry) of each wake of an IdleWakes body that read a market
    position: the IntentChosen records the run stands for. A mark is '-'
    for no position, else '0' plus 1 when dry, 2 when under water, 4 above
    its basis and 8 below it."""
    at, marks, gaps = b["from"], b.get("marks", ""), b.get("gaps", [])
    for i, m in enumerate(marks):
        if i:
            at += gaps[i - 1]
        if m != "-":
            yield at, bool((ord(m) - ord("0")) & 1)


def agenda_of(decision: dict) -> str | None:
    """The agenda a decision's scores came from, by its idle score."""
    for sc in decision.get("scores") or ():
        if sc.get("kind") == "idle":
            return AGENDA_BY_IDLE.get(sc.get("why"))
    return None


class Odean:
    """Odean's (1998) counts per actor, folded into agendas at the end
    because a wallet's agenda shows only on its decisions. A realised gain
    or loss is a settled sale (Traded) above or below its basis; a paper
    one is a wake that read a position and did not sell: an IntentChosen
    of another kind, or an idle wake by its mark's sign. With one asset a
    wallet holds either ADA or nothing, so Odean's "the positions held on a
    day with a sale" becomes every wake at which the wallet could have
    sold, as lab/market/selling.py counts them. decided counts the sell
    decisions as the realised ones, refused or not, as the lab does."""

    def __init__(self):
        self.agenda: dict[int, str] = {}
        self.settled: dict[int, list[int]] = {}
        self.decided: dict[int, list[int]] = {}

    def _add(self, which: dict, actor: int, j: int) -> None:
        which.setdefault(actor, [0, 0, 0, 0])[j] += 1

    def _paper(self, actor: int, gain: float) -> None:
        if gain:
            j = PG if gain > 0 else PL
            self._add(self.settled, actor, j)
            self._add(self.decided, actor, j)

    def decision(self, actor: int, d: dict) -> None:
        if (a := agenda_of(d)) is not None:
            self.agenda[actor] = a
        pos = d.get("position")
        if pos is None:
            return
        gain = pos.get("gain", 0.0)
        if d["intent"]["kind"] != "sell_ada":
            self._paper(actor, gain)
        elif gain:
            self._add(self.decided, actor, RG if gain > 0 else RL)

    def idle(self, actor: int, b: dict) -> None:
        if (a := agenda_of(b.get("last", {}))) is not None:
            self.agenda[actor] = a
        for m in b.get("marks", ""):
            if m != "-":
                f = ord(m) - ord("0")
                self._paper(actor, 1.0 if f & MARK_GAIN else -1.0 if f & MARK_LOSS else 0.0)

    def traded(self, actor: int, b: dict) -> None:
        if b["side"] == "sell" and b.get("gain", 0.0):
            self._add(self.settled, actor, RG if b["gain"] > 0 else RL)

    def by_agenda(self, which: dict) -> dict[str, list[int]]:
        out: dict[str, list[int]] = {}
        for actor, c in which.items():
            a = self.agenda.get(actor)
            if a is None:
                continue
            tot = out.setdefault(a, [0, 0, 0, 0])
            for j in range(4):
                tot[j] += c[j]
        return out


class Chosen:
    """The agendas' own trades' filled ADA and count per step, by the step
    each was submitted in: a Traded whose wallet decided that side
    (IntentChosen) at the time its intent was submitted. A household's
    tranche (Invested), a forced sale and a sell-out made no agenda choice.
    A buy counts gross of its withdrawal fee, as the price's volume does
    (internal/engine/internal/cohort Price.Fill)."""

    def __init__(self, steps: int):
        self.decided: set[tuple[int, int, str]] = set()
        self.at: dict[int, int] = {}
        self.household: set[int] = set()
        self.volume, self.trades = [0.0] * steps, [0] * steps

    def decision(self, actor: int, at: int, d: dict) -> None:
        kind = d["intent"]["kind"]
        if kind in ("buy_ada", "sell_ada"):
            self.decided.add((actor, at, kind[:-4]))

    def submitted(self, at: int, b: dict) -> None:
        if "intent" in b:
            self.at.setdefault(b["intent"], at)

    def invested(self, b: dict) -> None:
        if "intent" in b:
            self.household.add(b["intent"])

    def traded(self, actor: int, b: dict) -> None:
        intent = b.get("intent")
        at = self.at.get(intent)
        if at is None or intent in self.household or (actor, at, b["side"]) not in self.decided:
            return
        k = min(at // STEP_MS, len(self.volume) - 1)
        ada = b["lovelace"] + (b.get("fee", 0) if b["side"] == "buy" else 0)
        self.volume[k] += ada / LOVELACE_PER_ADA
        self.trades[k] += 1


def count(recs, exchanges: list[dict], wallet_depth: float) -> dict:
    """Counts of a run's trading records (pure: records in, counts out).

    net_out is ADA per exchange, paid out on buys with their withdrawal fee
    less taken in on sales: how far each float has drained. Decisions and
    the drain are also kept per BIN_MS bin, because when a venue goes dry
    tells drain (late, as floats empty) from coins tied up in payouts not
    yet on chain (from the first minutes)."""
    net = {x["name"]: 0.0 for x in exchanges}
    each = {x["name"]: x["float"] / LOVELACE_PER_ADA for x in exchanges}
    c = {"decisions": 0, "decisions_dry": 0, "invested": 0, "invest_dry": 0, "invest_small": 0}
    bins = int(RUN_HOURS * 3_600_000 // BIN_MS)
    seen, dry_seen, drained = [0] * bins, [0] * bins, [None] * bins
    target = max(each.values()) * LOVELACE_PER_ADA
    stock = {"count": 0, "in": 0.0, "out": 0.0, "floats": [], "target": target}
    od = Odean()
    chosen = Chosen(int(RUN_HOURS * 3_600_000 // STEP_MS))

    def decided(at, dry):
        i = min(int(at // BIN_MS), bins - 1)
        c["decisions"] += 1
        c["decisions_dry"] += dry
        seen[i] += 1
        dry_seen[i] += dry

    for r in recs:
        kind, b, i = r["kind"], r["body"], min(int(r["at"] // BIN_MS), bins - 1)
        if kind == "IntentChosen":
            od.decision(r.get("actor", 0), b)
            chosen.decision(r.get("actor", 0), r["at"], b)
        elif kind == "IdleWakes":
            od.idle(r.get("actor", 0), b)
        elif kind == "Traded":
            od.traded(r.get("actor", 0), b)
            chosen.traded(r.get("actor", 0), b)
        elif kind == "Submitted":
            chosen.submitted(r["at"], b)
        if kind == "IntentChosen" and "position" in b:
            decided(r["at"], bool(b["position"].get("dry")))
        elif kind == "IdleWakes":
            for at, dry in idle_wakes(b):
                decided(at, dry)
        elif kind == "Traded":
            ada = b["lovelace"] / LOVELACE_PER_ADA
            net[b["exchange"]] += ada + b.get("fee", 0) / LOVELACE_PER_ADA if b["side"] == "buy" else -ada
            drained[i] = sum(min(max(0.0, d), each[x]) for x, d in net.items())
        elif kind == "Invested":
            c["invested"] += 1
            chosen.invested(b)
        elif kind == "Skipped" and b.get("kind") == "invest":
            c["invest_dry"] += DRY_WHY in b.get("why", "")
            c["invest_small"] += SMALL_WHY in b.get("why", "")
        elif kind == "Restocked":
            restocked(stock, r["at"], b)
    for i in range(bins):
        drained[i] = drained[i] if drained[i] is not None else (drained[i - 1] if i else 0.0)
    c["odean"], c["odean_decided"] = od.by_agenda(od.settled), od.by_agenda(od.decided)
    c["chosen_volume"], c["chosen_trades"] = [round(v, 6) for v in chosen.volume], chosen.trades
    c.update({"bin_ms": BIN_MS, "seen": seen, "dry_seen": dry_seen, "drained_by_bin": drained, "net_out": net,
              "floats": sum(each.values()), "float_each": max(each.values()), "wallet_depth": wallet_depth})
    if stock["count"]:
        stock.pop("target")
        c["restocks"] = stock
    return c


def restocked(stock: dict, at: int, b: dict) -> None:
    """Fold one Restocked body into stock: the source's fan-out to the
    exchanges, or an exchange's return to it, and the floats it found.
    Every exchange's target is the profile's float (supply.target 0)."""
    ada = sum(b["amounts"]) / LOVELACE_PER_ADA
    stock["count"] += 1
    stock["in" if b["from"] == SOURCE else "out"] += ada
    stock["floats"] += [[at, f / stock["target"]] for f in b["floats"]]


def plain(path: str, tmp: str) -> str:
    """path itself, or a decompressed copy in tmp when it is gzipped:
    humans_run.records reads frames from an ordinary file."""
    if not path.endswith(".gz"):
        return path
    out = os.path.join(tmp, "events.log")
    with gzip.open(path, "rb") as src, open(out, "wb") as dst:
        shutil.copyfileobj(src, dst)
    return out


def summarise(log: str, markets: dict) -> dict:
    with tempfile.TemporaryDirectory() as tmp:
        p = plain(log, tmp)
        return {"price": price_summary(p),
                "market": count(records(p, KINDS), markets["exchanges"], markets["ada"]["wallet_depth"])}


def row(seed: int, base: dict, shocked: dict | None) -> dict:
    """One seed's collected moments and targets."""
    from market import engine

    moves = base["price"]["moves"]
    start = base["price"]["quotes"][0][1]
    out = {"seed": seed}
    m = base["market"]
    chosen = (m["chosen_volume"], m["chosen_trades"]) if "chosen_volume" in m else None
    out.update(engine.price_targets(moves, start, chosen=chosen))
    out.update(engine.flow_targets(moves, base["market"], RUN_HOURS))
    out.update(engine.wanted_targets(moves, base["market"]))
    out.update(engine.selling_targets(moves, base["market"], start))
    if shocked is not None:
        rec = engine.recovery(moves, shocked["price"]["moves"], SHOCK_SECONDS // base["price"]["step_seconds"],
                              base["price"]["step_seconds"])
        out.update(rec)
    return {k: clean(v) for k, v in out.items()}


def clean(v):
    """v for JSON: floats rounded, and nan or inf (a half-life never
    reached) as null, which strict JSON readers accept."""
    if isinstance(v, list):
        return [clean(x) for x in v]
    if isinstance(v, float):
        return round(v, 6) if math.isfinite(v) else None
    return v


def collect(folder: str, held: int) -> dict:
    seeds = sorted(int(re.search(r"seed-(\d+)\.json$", p).group(1)) for p in glob.glob(os.path.join(folder, "seed-*.json")))
    rows = []
    for s in seeds:
        with open(os.path.join(folder, f"seed-{s}.json")) as fh:
            base = json.load(fh)
        twin = os.path.join(folder, f"shock-{s}.json")
        shocked = None
        if os.path.exists(twin):
            with open(twin) as fh:
                shocked = json.load(fh)
        rows.append(row(s, base, shocked))
    tune = seeds[:-held]
    for r in rows:
        r["set"] = "tuning" if r["seed"] in tune else "held_out"
    return {"note": "per-seed moments and targets of fake runs of profiles/m1.yaml, 200 wallets, 24 epochs "
                    "(4 run hours); shocked twins halve ADA at 3600 s; see market_run.py",
            "run_hours": RUN_HOURS, "shock_seconds": SHOCK_SECONDS, "rows": rows}


def main() -> None:
    ap = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    sub = ap.add_subparsers(dest="cmd", required=True)
    s = sub.add_parser("summarise")
    s.add_argument("log", help="a run's events.log, optionally gzipped")
    s.add_argument("--out", required=True)
    c = sub.add_parser("collect")
    c.add_argument("folder", help="folder of seed-S.json and shock-S.json summaries")
    c.add_argument("--held", type=int, required=True, help="the last seeds, kept out of tuning")
    c.add_argument("--out", required=True)
    args = ap.parse_args()

    if args.cmd == "summarise":
        import guide_lib
        out = summarise(args.log, guide_lib.markets_params())
        with open(args.out, "w") as f:
            json.dump(out, f, sort_keys=True, separators=(",", ":"))
        return
    out = collect(args.folder, args.held)
    with open(args.out, "w") as f:
        f.write(json.dumps({k: v for k, v in out.items() if k != "rows"}, sort_keys=True)[:-1])
        # One seed per line keeps the committed file's diffs readable.
        f.write(', "rows": [\n' + ",\n".join(json.dumps(r, sort_keys=True) for r in out["rows"]) + "\n]}\n")


if __name__ == "__main__":
    main()
