#!/usr/bin/env python3
# SPDX-License-Identifier: Apache-2.0
"""Prints the k6 summary of one run as a table per route: requests, p50, p95, p99, max,
failed share and busy (503) answers, and the busy share of reading and saving that beta
criterion L1 limits.  Usage: python3 -I summarise.py summary-level50.json"""

import json
import re
import sys

# The routes of beta criterion L1: reading a page, and saving (draft and publish).
L1_ROUTES = ("page", "draft", "publish")


def count_of(metrics, name):
    return metrics.get(name, {}).get("values", {}).get("count", 0)


def print_busy_shares(metrics):
    print(f"{'route':<12} {'requests':>9} {'busy':>7} {'busy %':>7}")
    for route in L1_ROUTES:
        requests = count_of(metrics, f"http_reqs{{route:{route}}}")
        busy = count_of(metrics, f"busy_503{{route:{route}}}")
        share = busy / requests * 100 if requests else 0
        print(f"{route:<12} {requests:>9} {busy:>7} {share:>6.2f}%")


def main():
    if len(sys.argv) != 2:
        sys.exit("usage: summarise.py <k6 summary.json>")
    with open(sys.argv[1]) as f:
        data = json.load(f)
    m = data["metrics"]
    rows = []
    for name, metric in m.items():
        hit = re.fullmatch(r"http_req_duration\{route:(\w+)(?:,call:(\w+))?\}", name)
        if hit:
            v = metric["values"]
            rows.append((hit.group(1) + (f"/{hit.group(2)}" if hit.group(2) else ""), v))
    reqs = m.get("http_reqs", {}).get("values", {})
    dur = data.get("state", {}).get("testRunDurationMs", 0) / 1000
    print(
        f"run {dur:.0f}s, requests {reqs.get('count', 0)}, {reqs.get('rate', 0):.1f}/s, "
        f"failed {m.get('http_req_failed', {}).get('values', {}).get('rate', 0) * 100:.2f}%, "
        f"busy 503 {count_of(m, 'busy_503')}, 429 {count_of(m, 'limited_429')}, "
        f"failed logins {count_of(m, 'failed_logins')}, "
        f"max VUs {m.get('vus_max', {}).get('values', {}).get('max', 0)}"
    )
    print(f"{'route':<20} {'p50 ms':>8} {'p95 ms':>8} {'p99 ms':>8} {'max ms':>9}")
    for route, v in sorted(rows):
        print(
            f"{route:<20} {v.get('p(50)', v.get('med', 0)):>8.0f} {v.get('p(95)', 0):>8.0f} "
            f"{v.get('p(99)', 0):>8.0f} {v.get('max', 0):>9.0f}"
        )
    print_busy_shares(m)
    checks = m.get("checks")
    if checks:
        c = checks["values"]
        print(
            f"checks passed {c.get('rate', 0) * 100:.2f}% "
            f"({c.get('fails', 0)} failed of {c.get('passes', 0) + c.get('fails', 0)})"
        )


if __name__ == "__main__":
    main()
