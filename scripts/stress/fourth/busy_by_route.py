#!/usr/bin/env python3
# SPDX-License-Identifier: Apache-2.0
"""Busy answers (503) for every route of a k6 run (spec 122, PF2a). The summary of k6 keeps a number
for a route only when the script names it in a threshold, which stress test 3 did for page, draft
and publish only, so the 24% of L2 could not be told by route. The points that k6 writes with
`--out json=<file>` carry the route of every request, so nothing in the load script has to change.

  k6 run ... --out json=$STRESS_OUT/points-level200.json ... ~/stress/load.js
  python3 -I busy_by_route.py $STRESS_OUT/points-level200.json

A file ending in .gz is read as such. Without a file, stdin is read.
"""

import gzip
import json
import sys
from dataclasses import dataclass

BUSY, LIMITED = "503", "429"


@dataclass
class Row:
    route: str
    requests: int = 0
    busy: int = 0
    limited: int = 0

    @property
    def busy_share(self):
        return self.busy / self.requests if self.requests else 0.0


def count(lines):
    """One Row per route, from the lines of a k6 json output."""
    rows = {}
    for number, line in enumerate(lines, 1):
        line = line.strip()
        if not line:
            continue
        try:
            entry = json.loads(line)
        except json.JSONDecodeError as err:
            raise ValueError(f"line {number} is not json: {err}") from err
        if entry.get("type") != "Point" or entry.get("metric") != "http_reqs":
            continue
        tags = entry.get("data", {}).get("tags", {})
        route = tags.get("route") or tags.get("name") or "(no route)"
        row = rows.setdefault(route, Row(route))
        row.requests += 1
        status = str(tags.get("status", ""))
        row.busy += status == BUSY
        row.limited += status == LIMITED
    return sorted(rows.values(), key=lambda r: r.route)


def show(rows):
    print(f"{'route':<14} {'requests':>10} {'busy 503':>9} {'busy %':>7} {'429':>6}")
    for r in rows:
        print(f"{r.route:<14} {r.requests:>10} {r.busy:>9} {r.busy_share * 100:>6.1f}% {r.limited:>6}")
    total = Row("all", sum(r.requests for r in rows), sum(r.busy for r in rows), sum(r.limited for r in rows))
    print(f"{total.route:<14} {total.requests:>10} {total.busy:>9} {total.busy_share * 100:>6.1f}% {total.limited:>6}")


def main():
    if len(sys.argv) > 2 or sys.argv[1:] in (["-h"], ["--help"]):
        print(__doc__)
        sys.exit(2)
    if len(sys.argv) == 1:
        rows = count(sys.stdin)
    else:
        path = sys.argv[1]
        with gzip.open(path, "rt") if path.endswith(".gz") else open(path) as f:
            rows = count(f)
    show(rows)


if __name__ == "__main__":
    main()
