#!/usr/bin/env python3
"""Fetch ADA/USD daily closes and daily trading volume into lab/data/ada_daily.json.

    python3 -I hack/ada-daily.py

The lab's market scorecard (lab/market) compares the engine's price with
real ADA, and needs the daily series itself, not the three numbers
internal/profile/fxsnapshot.json keeps. This script is the only thing that
touches the network for it: notebooks and tests read the committed file.

Source: CoinGecko's public market chart (unauthenticated), which returns
one price and one 24 h volume per UTC day. The free API serves at most 365
days of history; the script asks for more first and takes what it is given,
recording the span it got.

The last point CoinGecko returns is the current moment, not a finished day,
so it is dropped, and so is the newest 00:00 point, whose 24 h volume is
still filling in: every row is a completed UTC day. A row's price is the
00:00 UTC price, the previous day's close; its volume is the 24 h USD volume
CoinGecko reports at that timestamp, summed over the venues it tracks.

Environment: OUT (output path, default lab/data/ada_daily.json).
Needs curl and python3 only; every request has a timeout.
"""
import datetime
import json
import os
import subprocess
import sys
import time

COINGECKO = "https://api.coingecko.com/api/v3/coins/cardano/market_chart"
OUT = os.environ.get("OUT", "lab/data/ada_daily.json")
# A generic client name: the request carries nothing about who runs it.
AGENT = "market-data-script/1.0"


def get(url):
    """The JSON at url, or None when the API refuses the request (as it does
    for history beyond the free tier). Transient errors are retried."""
    for attempt in range(4):
        run = subprocess.run(["curl", "-sS", "--max-time", "30", "-A", AGENT, "-w", "\n%{http_code}", url],
                             capture_output=True, text=True)
        body, _, code = run.stdout.rpartition("\n")
        if run.returncode == 0 and code == "200":
            return json.loads(body)
        if code in ("400", "401", "403", "422"):
            return None
        if attempt == 3:
            raise SystemExit(f"fetch {url}: curl exit {run.returncode}, http {code}: {run.stderr.strip()}")
        time.sleep(20 * (attempt + 1))


def days(points):
    """{UTC date: value} of [ms, value] points. CoinGecko's daily points sit
    at 00:00 UTC; any other timestamp is the live, unfinished day."""
    out = {}
    for ms, v in points:
        t = datetime.datetime.fromtimestamp(ms / 1000, datetime.timezone.utc)
        if (t.hour, t.minute) != (0, 0) or v is None:
            continue
        out[t.date().isoformat()] = v
    return out


def main():
    chart, asked = None, None
    for span in ("max", "730", "365"):
        chart = get(f"{COINGECKO}?vs_currency=usd&days={span}&interval=daily")
        if chart and chart.get("prices"):
            asked = span
            break
        time.sleep(15)
    if not chart:
        raise SystemExit("CoinGecko refused every history span")

    price, volume = days(chart["prices"]), days(chart["total_volumes"])
    rows = [[d, float(f"{price[d]:.6g}"), round(volume[d])] for d in sorted(price) if d in volume and price[d] > 0][:-1]
    out = {
        "source": "CoinGecko public API, /coins/cardano/market_chart, https://www.coingecko.com",
        "fetched": datetime.datetime.now(datetime.timezone.utc).date().isoformat(),
        "days_requested": asked,
        "note": "one row per completed UTC day: date, ADA/USD at 00:00 UTC, 24 h USD volume",
        "columns": ["date", "usd", "volume_usd"],
        "rows": rows,
    }
    os.makedirs(os.path.dirname(OUT) or ".", exist_ok=True)
    head = json.dumps({k: v for k, v in out.items() if k != "rows"}, indent=1)[:-2]
    with open(OUT, "w") as f:
        # One row per line keeps a refresh's diff readable.
        f.write(head + ',\n "rows": [\n' + ",\n".join("  " + json.dumps(r) for r in rows) + "\n ]\n}\n")
    print(f"wrote {OUT}: {len(rows)} days, {rows[0][0]} to {rows[-1][0]} (asked for {asked})", file=sys.stderr)


if __name__ == "__main__":
    main()
