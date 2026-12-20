#!/usr/bin/env python3
# SPDX-License-Identifier: Apache-2.0
"""Turns the files of one measurement (measure.sh) into the tables of the report, or checks them.

  report.py tables DIR   Markdown tables of M-0 (requests per route and minute), M-1 (bytes of a first
                         load and a reload), the statements per route, and how far load.js agrees
  report.py check DIR    The smoke test: the structure of every file, never a figure. Exit 1 on a
                         problem, with what is wrong.

DIR holds m0-<type>.json (sessions.mjs), m1.json (load-weight.mjs), statements-<type>.json and
probes.json (statements.py, when the database has pg_stat_statements) and k6-<persona>-<model>.json
(load.js, SCENARIO=session). Only the standard library is used.
"""

import json
import os
import sys

SESSION_TYPES = ["reader", "searcher", "writer", "admin"]
K6_PERSONAS = ["reader", "searcher", "writer"]
MODELS = ["web", "legacy"]
# A route agrees when its share of load.js's requests is within this factor of its share of the browser's.
AGREEMENT_FACTOR = 2.0
# A route is main when it takes at least this share of a session's requests.
MAIN_ROUTE_SHARE = 0.05
MS_PER_MINUTE = 60_000
KILOBYTE = 1024
ROUTES_SHOWN = 14

# What each kind of session must have asked for, whatever the figures (the smoke test).
EXPECTED_ROUTES = {
    "reader": ["GET /api/v1/pages/{id}", "GET /api/v1/spaces/{id}/tree/branches"],
    "searcher": ["GET /api/v1/search/quick?q", "GET /api/v1/me/recent"],
    "writer": ["PUT /api/v1/pages/{id}/draft", "POST /api/v1/pages/{id}/publish"],
    "admin": ["GET /api/v1/admin/summary"],
}


def load(directory: str, name: str) -> dict | None:
    path = os.path.join(directory, name)
    if not os.path.exists(path):
        return None
    with open(path, encoding="utf-8") as handle:
        return json.load(handle)


def route_tag(route: str) -> str:
    """The same turn into a k6 tag as routeTag in routes.mjs."""
    return route.replace("{id}", "ID").replace("{key}", "KEY").replace(" ", "_")


LOGIN_TAG = "POST_/api/v1/auth/login"


def tag_to_route(tag: str) -> str:
    """The route a k6 tag stands for, to be read in a report."""
    return "`" + tag.replace("_", " ", 1).replace("/ID", "/{id}") + "`"


def table(header: list[str], rows: list[list[str]]) -> list[str]:
    lines = ["| " + " | ".join(header) + " |", "|" + "|".join("---" for _ in header) + "|"]
    lines += ["| " + " | ".join(row) + " |" for row in rows]
    return lines + [""]


def sessions_of(directory: str) -> dict[str, dict]:
    found = {}
    for kind in SESSION_TYPES:
        data = load(directory, f"m0-{kind}.json")
        if data:
            found[kind] = data["sessions"][0]
    return found


def requests_per_minute(sessions: dict[str, dict]) -> list[str]:
    routes = sorted(
        {r for s in sessions.values() for r in s["routes"]},
        key=lambda r: -sum(s["routes"].get(r, {}).get("perMinute", 0) for s in sessions.values()),
    )
    kinds = list(sessions)
    rows = [
        [f"`{r}`"]
        + [f"{sessions[k]['routes'][r]['perMinute']:.1f}" if r in sessions[k]["routes"] else "" for k in kinds]
        for r in routes[:ROUTES_SHOWN]
    ]
    rest = len(routes) - ROUTES_SHOWN
    totals = [sum(row["perMinute"] for row in sessions[k]["routes"].values()) for k in kinds]
    rows.append(
        [f"other routes ({max(rest, 0)})"]
        + [
            f"{sum(r['perMinute'] for n, r in sessions[k]['routes'].items() if n not in routes[:ROUTES_SHOWN]):.1f}"
            for k in kinds
        ]
    )
    rows.append(["**all API requests a minute**"] + [f"**{t:.1f}**" for t in totals])
    rows.append(["seconds measured"] + [f"{sessions[k]['seconds']:.0f}" for k in kinds])
    rows.append(["problems of the script"] + [str(len(sessions[k]["problems"])) for k in kinds])
    return table(["Route (requests a minute)"] + kinds, rows)


def weight_tables(m1: dict) -> list[str]:
    lines = []
    for profile in dict.fromkeys(entry["profile"] for entry in m1["loads"]):
        rows = []
        for load_ in (entry for entry in m1["loads"] if entry["profile"] == profile):
            first, again = load_["first"], load_["reload"]
            rows.append(
                [
                    load_["screen"],
                    f"{first['requests']}",
                    f"{first['wireBytes'] / KILOBYTE:.0f}",
                    f"{first['bodyBytes'] / KILOBYTE:.0f}",
                    f"{first['readyMs']}",
                    f"{again['requests']}",
                    f"{again['wireBytes'] / KILOBYTE:.0f}",
                    f"{again['bodyBytes'] / KILOBYTE:.0f}",
                    f"{again['readyMs']}",
                ]
            )
        lines += [f"Profile `{profile}`:", ""]
        lines += table(
            [
                "Screen",
                "First: requests",
                "wire kB",
                "body kB",
                "ready ms",
                "Reload: requests",
                "wire kB",
                "body kB",
                "ready ms",
            ],
            rows,
        )
    return lines


def largest_files(m1: dict) -> list[str]:
    start = next((e for e in m1["loads"] if e["screen"] == "start" and e["profile"] == m1["loads"][0]["profile"]), None)
    if not start:
        return []
    rows = [
        [
            f"`{f['file']}`",
            f"{f['bodyBytes'] / KILOBYTE:.0f}",
            f"{f['wireBytes'] / KILOBYTE:.0f}",
            f["encoding"],
            f"`{f['cacheControl']}`",
        ]
        for f in start["first"]["largestFiles"]
    ]
    return table(
        ["Largest files of the first load of the start screen", "body kB", "wire kB", "encoding", "cache-control"], rows
    )


def idle_statements_a_minute(probes: dict | None) -> float | None:
    """What the server does by itself: its own background work, found beside every probe."""
    if not probes:
        return None
    rates = [p["idle_statements_per_second"] for p in probes.values()]
    return 60 * sum(rates) / len(rates)


def statements_tables(directory: str, sessions: dict[str, dict]) -> list[str]:
    probes = load(directory, "probes.json")
    idle = idle_statements_a_minute(probes)
    lines = []
    if idle is not None:
        lines += [
            f"An idle server runs about {idle:.0f} statements a minute by itself (leases, queues, the outbox): "
            "that is in every session total below, and in none of the figures of a route.",
            "",
        ]
    for kind, session in sessions.items():
        snap = load(directory, f"statements-{kind}.json")
        if not snap:
            continue
        minutes = session["seconds"] / 60
        t = snap["totals"]
        lines.append(
            f"**{kind}**: {t['calls'] / minutes:.0f} statements a minute, "
            f"{t['exec_ms'] / minutes:.0f} ms of execution and {t['plan_ms'] / minutes:.0f} ms of planning a minute "
            f"(over {session['seconds']:.0f} s, one person)."
        )
        lines.append("")
        if probes:
            rows = []
            for route, row in session["routes"].items():
                probe = probes.get(route)
                if probe:
                    per_min = row["perMinute"]
                    rows.append((per_min * probe["statements"], route, per_min, probe))
            rows.sort(reverse=True)
            lines += table(
                ["Route", "requests a minute", "statements a request", "database ms a request", "statements a minute"],
                [
                    [f"`{r}`", f"{m:.1f}", f"{p['statements']:.1f}", f"{p['exec_ms'] + p['plan_ms']:.2f}", f"{s:.0f}"]
                    for s, r, m, p in rows[: ROUTES_SHOWN // 2]
                ],
            )
        lines += table(
            ["Costliest statements of the session", "calls", "total ms", "mean ms"],
            [[f"`{q['query']}`", str(q["calls"]), f"{q['total_ms']}", f"{q['mean_exec_ms']}"] for q in snap["top"][:5]],
        )
    return lines


def k6_rates(summary: dict) -> dict[str, float]:
    """The requests a minute of one simulated person, per route tag, and the total under 'all'."""
    minutes = summary["state"]["testRunDurationMs"] / MS_PER_MINUTE
    people = summary["metrics"]["vus_max"]["values"]["max"]
    rates = {
        name[len("http_reqs{endpoint:") : -1]: m["values"]["count"] / minutes / people
        for name, m in summary["metrics"].items()
        if name.startswith("http_reqs{endpoint:")
    }
    rates["all"] = summary["metrics"]["http_reqs"]["values"]["count"] / minutes / people
    return rates


def shares_of(rates: dict[str, float]) -> dict[str, float]:
    """Each route's share of the requests. The sign-in is left out: both sides make it once."""
    counted = {tag: rate for tag, rate in rates.items() if tag not in ("all", LOGIN_TAG) and rate > 0}
    total = sum(counted.values())
    return {tag: rate / total for tag, rate in counted.items()}


def overlap(left: dict[str, float], right: dict[str, float]) -> float:
    """How much two mixes of requests have in common: 1 when they are the same, 0 when they share no route."""
    return sum(min(left[tag], right[tag]) for tag in left.keys() & right.keys())


def agreement_tables(directory: str, sessions: dict[str, dict]) -> list[str]:
    lines = []
    for persona in K6_PERSONAS:
        session = sessions.get(persona)
        summaries = {m: load(directory, f"k6-{persona}-{m}.json") for m in MODELS}
        if not session or not summaries["web"]:
            continue
        rates = {m: k6_rates(s) for m, s in summaries.items() if s}
        total = sum(r["perMinute"] for r in session["routes"].values())
        browser = {route_tag(route): row["perMinute"] / total for route, row in session["routes"].items()}
        shares = {m: shares_of(r) for m, r in rates.items()}
        rows, agreeing, missing = [], 0.0, []
        for route, row in sorted(session["routes"].items(), key=lambda kv: -kv[1]["perMinute"]):
            tag = route_tag(route)
            web = shares["web"].get(tag, 0.0)
            if web > 0 and browser[tag] / AGREEMENT_FACTOR <= web <= browser[tag] * AGREEMENT_FACTOR:
                agreeing += browser[tag]
            elif web == 0 and browser[tag] >= MAIN_ROUTE_SHARE:
                missing.append(f"`{route}` ({browser[tag]:.0%})")
            if browser[tag] >= MAIN_ROUTE_SHARE / 2 or web >= MAIN_ROUTE_SHARE / 2:
                rows.append(
                    [
                        f"`{route}`",
                        f"{row['perMinute']:.1f}",
                        f"{browser[tag]:.0%}",
                        f"{web:.0%}",
                        f"{shares['legacy'].get(tag, 0.0):.0%}" if "legacy" in shares else "",
                    ]
                )
        # The browser signs in before it is recorded, and k6 signs in once: neither is a route to compare.
        k6_only = [tag_to_route(t) for t in shares["web"] if t not in browser]
        legacy_overlap = f", the legacy model {overlap(browser, shares['legacy']):.0%}" if "legacy" in shares else ""
        lines += [
            f"**{persona}**: the browser asks {total:.1f} requests a minute, load.js (web model) "
            f"{rates['web']['all']:.1f}"
            + (f", the legacy model {rates['legacy']['all']:.1f}" if "legacy" in rates else "")
            + f". The mixes have {overlap(browser, shares['web']):.0%} in common for the web model{legacy_overlap}.",
            "",
        ]
        lines += table(
            ["Route", "browser a minute", "browser share", "load.js web share", "load.js legacy share"], rows
        )
        lines.append(
            f"- Requests of the browser on routes where the share of load.js (web) is within a factor "
            f"{AGREEMENT_FACTOR:g} of the browser's: {agreeing:.0%}."
        )
        lines.append(
            f"- Main routes (at least {MAIN_ROUTE_SHARE:.0%}) that load.js never sends: {', '.join(missing) or 'none'}."
        )
        lines.append(f"- Routes load.js sends that the browser did not: {', '.join(k6_only) or 'none'}.")
        lines.append("")
    return lines


def tables(directory: str) -> list[str]:
    sessions = sessions_of(directory)
    lines = ["### Requests a minute, per route and kind of session", ""]
    lines += requests_per_minute(sessions) if sessions else ["No sessions measured.", ""]
    m1 = load(directory, "m1.json")
    if m1:
        lines += ["### Bytes of a first load and a reload", ""] + weight_tables(m1) + largest_files(m1)
    statements = statements_tables(directory, sessions)
    if statements:
        lines += ["### What the database does for them", ""] + statements
    agreement = agreement_tables(directory, sessions)
    if agreement:
        lines += ["### How far load.js agrees with the browser", ""] + agreement
    return lines


def check_sessions(directory: str) -> list[str]:
    problems = []
    for kind in SESSION_TYPES:
        data = load(directory, f"m0-{kind}.json")
        if not data:
            problems.append(f"m0-{kind}.json is missing")
            continue
        session = data["sessions"][0]
        problems += [f"{kind}: {p}" for p in session["problems"] if p.startswith("script error")]
        problems += [f"{kind}: did not ask for {r}" for r in EXPECTED_ROUTES[kind] if r not in session["routes"]]
        if not session["timeline"]:
            problems.append(f"{kind}: no request on the timeline")
    return problems


def check_weights(directory: str) -> list[str]:
    m1 = load(directory, "m1.json")
    if not m1:
        return ["m1.json is missing"]
    problems = []
    for entry in m1["loads"]:
        first, again = entry["first"], entry["reload"]
        name = f"{entry['screen']} ({entry['profile']})"
        if first["wireBytes"] <= 0 or first["kinds"].get("script", {}).get("requests", 0) < 1:
            problems.append(f"{name}: the first load fetched no script")
        if again["wireBytes"] >= first["wireBytes"]:
            problems.append(f"{name}: the reload fetched as much as the first load; the cache is not at work")
    return problems


def check_k6(directory: str) -> list[str]:
    web = load(directory, "k6-reader-web.json")
    legacy = load(directory, "k6-reader-legacy.json")
    if not (web and legacy):
        return ["the k6 summaries of both models are missing"]
    problems = []
    web_rates, legacy_rates = k6_rates(web), k6_rates(legacy)
    wants = [
        (web_rates, "GET_/api/v1/spaces/ID/tree/branches", True),
        (web_rates, "GET_/api/v1/spaces/ID/tree", False),
        (web_rates, "GET_/api/v1/pages/ID/details", True),
        (web_rates, "PUT_/api/v1/pages/ID/presence", True),
        (legacy_rates, "GET_/api/v1/pages/ID/details", False),
        (legacy_rates, "GET_/api/v1/pages/ID/attachments", True),
    ]
    for rates, tag, present in wants:
        if (rates.get(tag, 0) > 0) != present:
            problems.append(f"load.js: {tag} should {'be' if present else 'not be'} sent")
    counted = sum(v for k, v in web_rates.items() if k != "all")
    if counted < web_rates["all"] * 0.99:
        problems.append("load.js sends routes that countedRoutes does not name")
    return problems


def main() -> int:
    if len(sys.argv) != 3 or sys.argv[1] not in ("tables", "check"):
        print(__doc__, file=sys.stderr)
        return 2
    command, directory = sys.argv[1:]
    if command == "tables":
        print("\n".join(tables(directory)))
        return 0
    problems = check_sessions(directory) + check_weights(directory) + check_k6(directory)
    for problem in problems:
        print(f"browser-work check: {problem}", file=sys.stderr)
    return 1 if problems else 0


if __name__ == "__main__":
    sys.exit(main())
