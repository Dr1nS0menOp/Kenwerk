#!/usr/bin/env python3
# SPDX-License-Identifier: Apache-2.0
"""What the database does for the requests of a browser (M-0, M-5 of the study of 2026-12-17).

Three commands, all against a PostgreSQL that preloads pg_stat_statements (compose.measure.yaml):

  statements.py reset --database-url URL
      Empties the statistics.
  statements.py snapshot --database-url URL --out FILE [--top 8]
      The statements since the last reset: totals, and the costliest ones.
  statements.py probe --database-url URL --base URL --m0 FILE... --out FILE [--repeat 50]
      For every GET route that the sessions of sessions.mjs used: the statements and the database
      time of one request of it, found by repeating one request of that route one after the other,
      beside an idle wait of the same length, which is taken off. A concurrent session cannot give
      this, because pg_stat_statements does not say which request a statement served.

Only the standard library is used, and psql for the queries.
"""

import argparse
import http.cookiejar
import json
import subprocess
import sys
import time
import urllib.error
import urllib.request

WARMUP_REQUESTS = 3
SHOWN_QUERY_CHARS = 160
# The statements of the measurement itself are not the server's work.
OWN_STATEMENTS = "query NOT ILIKE '%pg_stat_statements%'"
TOTALS_SQL = f"""SELECT json_build_object(
  'calls', coalesce(sum(calls), 0), 'exec_ms', coalesce(sum(total_exec_time), 0),
  'plan_ms', coalesce(sum(total_plan_time), 0))
FROM pg_stat_statements WHERE dbid = (SELECT oid FROM pg_database WHERE datname = current_database())
  AND {OWN_STATEMENTS}"""
TOP_SQL = f"""SELECT coalesce(json_agg(t), '[]') FROM (
  SELECT calls, round((total_exec_time + total_plan_time)::numeric, 1) AS total_ms,
         round(mean_exec_time::numeric, 2) AS mean_exec_ms,
         left(regexp_replace(query, '\\s+', ' ', 'g'), {SHOWN_QUERY_CHARS}) AS query
  FROM pg_stat_statements WHERE dbid = (SELECT oid FROM pg_database WHERE datname = current_database())
    AND {OWN_STATEMENTS}
  ORDER BY total_exec_time + total_plan_time DESC LIMIT TOP_ROWS) t"""


def psql(database_url: str, sql: str) -> str:
    """Runs one statement and returns its single value as text; a failure ends the run."""
    done = subprocess.run(
        ["psql", database_url, "-X", "-q", "-A", "-t", "-v", "ON_ERROR_STOP=1", "-c", sql],
        capture_output=True,
        text=True,
        check=False,
    )
    if done.returncode != 0:
        raise SystemExit(f"psql failed: {done.stderr.strip()}")
    return done.stdout.strip()


def reset(database_url: str) -> None:
    psql(database_url, "SELECT pg_stat_statements_reset()")


def totals(database_url: str) -> dict[str, float]:
    return json.loads(psql(database_url, TOTALS_SQL))


def snapshot(database_url: str, top: int) -> dict:
    # The row limit is a number made here, not a value from outside the program.
    top_sql = TOP_SQL.replace("TOP_ROWS", str(int(top)))
    return {"totals": totals(database_url), "top": json.loads(psql(database_url, top_sql))}


class Person:
    """One signed-in person, who sends the requests of the probe as the browser did."""

    def __init__(self, base: str, email: str, password: str) -> None:
        self.base = base
        self.opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))
        login = urllib.request.Request(
            f"{base}/api/v1/auth/login",
            data=json.dumps({"email": email, "password": password}).encode(),
            headers={"Content-Type": "application/json", "Origin": base},
            method="POST",
        )
        self.opener.open(login).read()

    def get(self, path: str) -> int:
        """Reads one address to its end and returns the status; an error status is a status too."""
        try:
            with self.opener.open(f"{self.base}{path}") as answer:
                answer.read()
                return answer.status
        except urllib.error.HTTPError as error:
            error.read()
            return error.code


def probe_route(database_url: str, person: Person, path: str, repeat: int) -> dict:
    for _ in range(WARMUP_REQUESTS):
        person.get(path)
    reset(database_url)
    started = time.monotonic()
    statuses = [person.get(path) for _ in range(repeat)]
    elapsed = time.monotonic() - started
    busy = totals(database_url)
    reset(database_url)
    time.sleep(elapsed)
    idle = totals(database_url)
    return {
        "path": path,
        "requests": repeat,
        "statuses": sorted(set(statuses)),
        "wall_ms": 1000 * elapsed / repeat,
        "statements": (busy["calls"] - idle["calls"]) / repeat,
        "exec_ms": (busy["exec_ms"] - idle["exec_ms"]) / repeat,
        "plan_ms": (busy["plan_ms"] - idle["plan_ms"]) / repeat,
        "idle_statements_per_second": idle["calls"] / elapsed,
    }


def routes_to_probe(m0_files: list[str]) -> dict[str, tuple[str, str]]:
    """Maps each GET route to its sample address and the person whose session used it."""
    found: dict[str, tuple[str, str]] = {}
    for name in m0_files:
        with open(name, encoding="utf-8") as handle:
            data = json.load(handle)
        for session in data["sessions"]:
            for route, row in session["routes"].items():
                if route.startswith("GET ") and route not in found:
                    found[route] = (row["sample"], session["person"])
    return found


def probe(args: argparse.Namespace) -> dict:
    with open(args.seed + ".password", encoding="utf-8") as handle:
        password = handle.read().strip()
    with open(args.admin_password_file, encoding="utf-8") as handle:
        admin_password = handle.read().strip()
    people: dict[str, Person] = {}
    result = {}
    for route, (path, email) in sorted(routes_to_probe(args.m0).items()):
        if email not in people:
            people[email] = Person(args.base, email, admin_password if email.startswith("admin@") else password)
        result[route] = probe_route(args.database_url, people[email], path, args.repeat)
    return result


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("command", choices=["reset", "snapshot", "probe"])
    parser.add_argument("--database-url", required=True)
    parser.add_argument("--out")
    parser.add_argument("--top", type=int, default=8)
    parser.add_argument("--base")
    parser.add_argument("--seed")
    parser.add_argument("--admin-password-file")
    parser.add_argument("--m0", nargs="+", default=[])
    parser.add_argument("--repeat", type=int, default=50)
    args = parser.parse_args()
    if args.command == "reset":
        reset(args.database_url)
        return
    if not args.out:
        parser.error(f"{args.command} needs --out")
    if args.command == "snapshot":
        output = snapshot(args.database_url, args.top)
    else:
        if not (args.base and args.seed and args.admin_password_file and args.m0):
            parser.error("probe needs --base, --seed, --admin-password-file and --m0")
        output = probe(args)
    with open(args.out, "w", encoding="utf-8") as handle:
        json.dump(output, handle, indent=1)


if __name__ == "__main__":
    sys.exit(main())
