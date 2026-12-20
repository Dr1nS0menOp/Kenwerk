#!/usr/bin/env python3
# SPDX-License-Identifier: Apache-2.0
"""The percentiles of the histograms of /metrics over a window (spec 122, PF2a): the wait for a
connection of each pool, the queue wait and run of each kind of job, and how long after its
sequencing and its writing each consumer handled an event. A histogram only grows, so the window
is the difference of two snapshots of /metrics. monitor-extra.sh keeps a snapshot every few seconds
in <prefix>.metrics/<unix time>.txt.

  python3 -I metrics_quantiles.py before.txt after.txt
  python3 -I metrics_quantiles.py --dir out.metrics --from 1766230000 --to 1766230240 [--only job]

A percentile is read from the buckets by interpolation, so it is only as exact as the buckets are
narrow; one marked with ">" is past the last bound and is that bound at the least.
"""

import argparse
import math
import os
import re
import sys
from dataclasses import dataclass, field

QUANTILES = (0.5, 0.95, 0.99)
BUCKET = re.compile(r"^(\w+)_bucket\{(.*)\} (\S+)$")
SERIES = re.compile(r"^(\w+)_(sum|count)(?:\{(.*)\})? (\S+)$")
LE = re.compile(r'(?:^|,)le="([^"]+)"')


@dataclass
class Histogram:
    buckets: dict = field(default_factory=dict)  # upper bound -> cumulative count
    total: float = 0.0  # the sum of the observations
    count: float = 0.0


@dataclass
class Row:
    name: str
    labels: str
    count: float
    mean: float
    quantiles: dict
    beyond: dict


def parse(text):
    """The histograms of a snapshot, by (name, labels without le)."""
    out = {}
    for line in text.splitlines():
        hit = BUCKET.match(line)
        if hit:
            name, labels, value = hit.groups()
            bound = LE.search(labels)
            if not bound:
                continue
            rest = LE.sub("", labels, count=1).strip(",")
            key = (name, rest)
            out.setdefault(key, Histogram()).buckets[float(bound.group(1).replace("+Inf", "inf"))] = float(value)
            continue
        hit = SERIES.match(line)
        if hit:
            name, kind, labels, value = hit.groups()
            h = out.get((name, labels or ""))
            if h is not None:
                if kind == "sum":
                    h.total = float(value)
                else:
                    h.count = float(value)
    return out


def quantile(q, bounds, cumulative):
    """(value, beyond): the q-th quantile of cumulative bucket counts under bounds, which end in
    infinity. beyond is true when it lies past the last finite bound."""
    total = cumulative[-1]
    rank = q * total
    for i, count in enumerate(cumulative):
        if count < rank:
            continue
        if math.isinf(bounds[i]):
            return bounds[i - 1], True
        lower = bounds[i - 1] if i else 0.0
        before = cumulative[i - 1] if i else 0.0
        if count == before:
            return bounds[i], False
        return lower + (bounds[i] - lower) * (rank - before) / (count - before), False
    return bounds[-2], True


def window(before, after):
    """The rows of the histograms over the window from before to after. A histogram that is not in
    before began inside the window and counts from zero. Counts that went down mean the node
    restarted in between, which no percentile can be read across."""
    rows = []
    for key in sorted(after):
        now = after[key]
        was = before.get(key, Histogram())
        bounds = sorted(now.buckets)
        cumulative = [now.buckets[b] - was.buckets.get(b, 0.0) for b in bounds]
        if any(c < 0 for c in cumulative) or now.count < was.count:
            raise ValueError(f"{key[0]}{{{key[1]}}} went down between the snapshots: the node did a restart")
        if not cumulative or cumulative[-1] == 0:
            continue
        count = cumulative[-1]
        picked = {q: quantile(q, bounds, cumulative) for q in QUANTILES}
        rows.append(
            Row(
                key[0],
                key[1],
                count,
                (now.total - was.total) / count,
                {q: v for q, (v, _) in picked.items()},
                {q: b for q, (_, b) in picked.items()},
            )
        )
    return rows


def nearest(folder, moment):
    """The snapshot of folder whose time, the number in its name, is nearest to moment."""
    found = []
    for name in os.listdir(folder):
        stem, ext = os.path.splitext(name)
        if ext == ".txt" and stem.isdigit():
            found.append((abs(int(stem) - moment), int(stem), os.path.join(folder, name)))
    if not found:
        raise ValueError(f"{folder} holds no snapshot named <unix time>.txt")
    return min(found)[2]


def read(path):
    with open(path) as f:
        return parse(f.read())


def show(rows, only):
    print(f"{'histogram':<52} {'labels':<30} {'count':>9} {'mean ms':>9} {'p50 ms':>9} {'p95 ms':>10} {'p99 ms':>10}")
    for r in rows:
        if only and not any(o in r.name for o in only):
            continue
        cells = [f"{'>' if r.beyond[q] else ''}{r.quantiles[q] * 1000:.1f}" for q in QUANTILES]
        print(
            f"{r.name:<52} {r.labels:<30} {r.count:>9.0f} {r.mean * 1000:>9.1f} "
            f"{cells[0]:>9} {cells[1]:>10} {cells[2]:>10}"
        )


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("files", nargs="*", help="two snapshots: before and after")
    ap.add_argument("--dir", help="a folder of snapshots, with --from and --to")
    ap.add_argument("--from", dest="start", type=int, help="the start of the window, unix time")
    ap.add_argument("--to", dest="end", type=int, help="the end of the window, unix time")
    ap.add_argument("--only", action="append", default=[], help="show only histograms whose name has this in it")
    a = ap.parse_args()
    if a.dir and a.start is not None and a.end is not None and not a.files:
        files = [nearest(a.dir, a.start), nearest(a.dir, a.end)]
    elif len(a.files) == 2 and not a.dir:
        files = a.files
    else:
        ap.error("give two snapshots, or --dir with --from and --to")
    if files[0] == files[1]:
        ap.error("the two snapshots are the same: the window is empty")
    try:
        show(window(read(files[0]), read(files[1])), a.only)
    except ValueError as err:
        print(err, file=sys.stderr)
        sys.exit(1)


if __name__ == "__main__":
    main()
