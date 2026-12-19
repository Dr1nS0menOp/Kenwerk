#!/usr/bin/env python3
# SPDX-License-Identifier: Apache-2.0
"""The paired probe of `/mcp` (spec 122, M8): the same search by the API and by a tool call over
`/mcp`, one after the other, from one token. Stress test 3 compared two medians of different
requests, and the 11 ms it found for search lay inside its own noise. A pair has the same words,
the same token and nearly the same moment, so the difference of a pair is the cost of `/mcp`; the
median of those differences, with its 95% interval, is the number. The order within a pair
alternates, so the second call is not always the one that finds a warm cache.

  python3 -I mcp_paired_probe.py --base "$STRESS_BASE_URL" --seed "$STRESS_SEED" \\
      --tokens "$STRESS_OUT/tokens.json" --pairs 1000 --out "$STRESS_OUT/mcp-paired.json"

The tokens file is the one of `features.py tokens` (a list of {"api": ..., "mcp": ...}). The probe
uses the first pair; an answer that is not 200 (a 503 under load) drops its pair and is counted.
Marks: median at most 10 ms, aim 5 ms.
"""

import argparse
import http.client
import json
import math
import random
import sys
import time
import urllib.parse

PROTOCOL = "2026-07-28"
WARM_UP_PAIRS = 20
# The least number of pairs for which a 95% interval of the median exists by order statistics.
LEAST_PAIRS = 10


def median(values):
    ordered = sorted(values)
    middle = len(ordered) // 2
    return ordered[middle] if len(ordered) % 2 else (ordered[middle - 1] + ordered[middle]) / 2


def median_interval(values):
    """The 95% interval of the median, distribution free: the values at ranks j and n - j + 1 of the
    sorted values, with j = floor((n - 1.96 * sqrt(n)) / 2)."""
    n = len(values)
    j = math.floor((n - 1.96 * math.sqrt(n)) / 2)
    if j < 1:
        raise ValueError(f"{n} pairs are too few for an interval; at least {LEAST_PAIRS + 1} are needed")
    ordered = sorted(values)
    return ordered[j - 1], ordered[n - j]


def mcp_body(tool, arguments):
    meta = {
        "io.modelcontextprotocol/protocolVersion": PROTOCOL,
        "io.modelcontextprotocol/clientInfo": {"name": "paired-probe", "version": "1"},
        "io.modelcontextprotocol/clientCapabilities": {},
    }
    return json.dumps(
        {
            "jsonrpc": "2.0",
            "id": 1,
            "method": "tools/call",
            "params": {"name": tool, "arguments": arguments, "_meta": meta},
        }
    )


def mcp_succeeded(status, body):
    """A tool that fails still answers 200, with an error in the body."""
    return status == 200 and '"error"' not in body and '"isError":true' not in body


def api_first(index):
    return index % 2 == 0


class Probe:
    def __init__(self, base, api_token, mcp_token):
        parts = urllib.parse.urlsplit(base)
        make = http.client.HTTPSConnection if parts.scheme == "https" else http.client.HTTPConnection
        self.connection = make(parts.netloc, timeout=30)
        self.api_token, self.mcp_token = api_token, mcp_token

    def request(self, method, path, headers, body=None):
        started = time.perf_counter()
        self.connection.request(method, path, body=body, headers=headers)
        response = self.connection.getresponse()
        text = response.read().decode("utf-8", "replace")
        return response.status, text, (time.perf_counter() - started) * 1000

    def api_search(self, word):
        status, _, took = self.request(
            "GET", "/api/v1/search?q=" + urllib.parse.quote(word), {"Authorization": f"Bearer {self.api_token}"}
        )
        return status == 200, took

    def mcp_search(self, word):
        status, text, took = self.request(
            "POST",
            "/mcp",
            {
                "Authorization": f"Bearer {self.mcp_token}",
                "Content-Type": "application/json",
                "Accept": "application/json, text/event-stream",
                "Mcp-Protocol-Version": PROTOCOL,
                "Mcp-Method": "tools/call",
                "Mcp-Name": "search",
            },
            mcp_body("search", {"query": word}),
        )
        return mcp_succeeded(status, text), took


def run(probe, words, pairs):
    """The differences (ms, mcp minus api) of the pairs that both answered, and how many were dropped."""
    differences, dropped = [], 0
    for i in range(-WARM_UP_PAIRS, pairs):
        word = random.choice(words)
        if api_first(i):
            ok_api, api_ms = probe.api_search(word)
            ok_mcp, mcp_ms = probe.mcp_search(word)
        else:
            ok_mcp, mcp_ms = probe.mcp_search(word)
            ok_api, api_ms = probe.api_search(word)
        if i < 0:
            continue
        if ok_api and ok_mcp:
            differences.append((mcp_ms, api_ms))
        else:
            dropped += 1
    return differences, dropped


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--base", required=True)
    ap.add_argument("--seed", required=True, help="the seed file, for its common words")
    ap.add_argument("--tokens", required=True)
    ap.add_argument("--pairs", type=int, default=1000)
    ap.add_argument("--out", default="")
    a = ap.parse_args()
    with open(a.seed) as f:
        words = json.load(f)["common_words"]
    with open(a.tokens) as f:
        tokens = json.load(f)[0]
    measured, dropped = run(Probe(a.base, tokens["api"], tokens["mcp"]), words, a.pairs)
    if len(measured) <= LEAST_PAIRS:
        print(f"only {len(measured)} of {a.pairs} pairs answered; no interval", file=sys.stderr)
        sys.exit(1)
    diffs = [m - p for m, p in measured]
    low, high = median_interval(diffs)
    result = {
        "pairs": len(measured),
        "dropped": dropped,
        "median_difference_ms": median(diffs),
        "interval_ms": [low, high],
        "median_api_ms": median([p for _, p in measured]),
        "median_mcp_ms": median([m for m, _ in measured]),
        "mark_ms": 10,
        "holds": median(diffs) <= 10,
    }
    print(json.dumps(result, indent=2))
    if a.out:
        with open(a.out, "w") as f:
            json.dump(result, f, indent=2)


if __name__ == "__main__":
    main()
