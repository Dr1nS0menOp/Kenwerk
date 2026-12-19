#!/usr/bin/env python3
# SPDX-License-Identifier: Apache-2.0
"""Chooses the spaces that get rules in F1 of stress test 4, so that the rules start the runs a second
the series is meant to make (spec 122, D10).

The event writer of the load tool saves pages picked evenly from `writable_pages`, so a rule on a
space sees the share of the events that space holds of those pages. The seeded spaces differ a
lot in size (the first holds about a third of the writable pages), so "the first 6 spaces", which
stress test 3 used for 4 runs a second, made 13.7. This tool counts the writable pages of every
writable space in the database, picks the spaces whose pages add up to the share asked for, and
writes a copy of the seed file whose `writable_spaces` begin with them. Hand that copy to
`features.py automation --spaces N` as `--seed`, with N as printed; the load tool keeps the
original seed file.

On the app machine, beside the Compose project:
  python3 -I pick_rule_spaces.py --seed seeded.json --out seeded-f1.json --events-rate 20 --runs-rate 4 \\
      --psql "sudo docker compose exec -T postgres psql -U kenwerk_owner -d kenwerk"
"""

import argparse
import json
import shlex
import subprocess
import sys

DEFAULT_TOLERANCE = 0.03


def choose(counts, target, tolerance=DEFAULT_TOLERANCE):
    """The spaces, as names, whose pages together are closest to target of all the pages. A subset
    that misses the target by more than tolerance is refused, with the closest share found."""
    if not 0 < target < 1:
        raise ValueError(f"the target share must be between 0 and 1, not {target}")
    total = sum(counts.values())
    if total == 0:
        raise ValueError("no writable page was found in any space")
    names = sorted(counts, key=lambda n: (-counts[n], n))
    # reached[i] holds one bit for each sum of pages that the first i spaces can make.
    reached = [1]
    for name in names:
        reached.append(reached[-1] | reached[-1] << counts[name])
    wanted = round(target * total)
    best = min((s for s in range(1, total + 1) if reached[-1] >> s & 1), key=lambda s: (abs(s - wanted), s), default=0)
    if best == 0 or abs(best / total - target) > tolerance:
        raise ValueError(
            f"no set of spaces holds {target:.0%} of the writable pages within {tolerance:.0%}; "
            f"the closest holds {best / total:.1%}"
        )
    chosen, remaining = [], best
    for i in range(len(names), 0, -1):
        if reached[i - 1] >> remaining & 1:
            continue
        chosen.append(names[i - 1])
        remaining -= counts[names[i - 1]]
    return chosen


def reorder(order, chosen):
    """order with the chosen spaces first, in the order given, and the rest in their own order."""
    return list(chosen) + [s for s in order if s not in chosen]


def count_by_space(spaces, rows):
    """The writable pages of each space of spaces; a space with none counts zero. A space in rows
    that is not in spaces means the seed file and the database are not the same data."""
    strangers = sorted(set(rows) - set(spaces))
    if strangers:
        raise ValueError(f"the database holds writable pages in spaces the seed file does not list: {strangers[:3]}")
    return {s: rows.get(s, 0) for s in spaces}


def parse_rows(text):
    """space,count lines of psql -tA -F, as a dict."""
    rows = {}
    for number, line in enumerate(text.splitlines(), 1):
        if not line.strip():
            continue
        space, _, count = line.partition(",")
        if not count.isdigit():
            raise ValueError(f"line {number} of the answer of psql is not 'space,count': {line!r}")
        rows[space] = int(count)
    return rows


def pages_by_space(psql, pages):
    """Asks the database how many of pages each space holds. The ids go in on stdin, not in the
    command line, which has a limit."""
    ids = ",".join(f"'{p}'" for p in pages)
    sql = f"SELECT space_id, count(*) FROM pages WHERE id = ANY(ARRAY[{ids}]::uuid[]) GROUP BY space_id;\n"
    done = subprocess.run(
        shlex.split(psql) + ["-tA", "-F", ",", "-v", "ON_ERROR_STOP=1"],
        input=sql,
        capture_output=True,
        text=True,
        check=False,
    )
    if done.returncode != 0:
        raise RuntimeError(f"psql failed: {done.stderr.strip()[:300]}")
    return parse_rows(done.stdout)


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--seed", required=True, help="the seed file of seed.py")
    ap.add_argument("--out", required=True, help="the copy to write, with the chosen spaces first")
    ap.add_argument("--events-rate", type=float, default=20, help="events a second of the writer (EVENTS_RATE)")
    ap.add_argument("--runs-rate", type=float, default=4, help="runs a second the series is meant to make")
    ap.add_argument("--psql", required=True, help="the command that runs psql against the database")
    ap.add_argument("--tolerance", type=float, default=DEFAULT_TOLERANCE)
    a = ap.parse_args()
    with open(a.seed) as f:
        seed = json.load(f)
    spaces, pages = seed["writable_spaces"], seed["writable_pages"]
    counts = count_by_space(spaces, pages_by_space(a.psql, pages))
    if sum(counts.values()) != len(pages):
        print(
            f"note: the database holds {sum(counts.values())} of the {len(pages)} writable pages of the "
            "seed file; the rest are gone or not saved yet",
            file=sys.stderr,
        )
    chosen = choose(counts, a.runs_rate / a.events_rate, a.tolerance)
    seed["writable_spaces"] = reorder(spaces, chosen)
    with open(a.out, "w") as f:
        json.dump(seed, f)
    total = sum(counts.values())
    share = sum(counts[s] for s in chosen) / total
    print(f"{'space':<38} {'pages':>7} {'share':>7}")
    for s in chosen:
        print(f"{s:<38} {counts[s]:>7} {counts[s] / total:>7.1%}")
    print(
        f"{len(chosen)} spaces hold {share:.1%} of the {total} writable pages: about {a.events_rate * share:.1f} "
        f"runs a second at {a.events_rate:g} events a second"
    )
    print(f"next: features.py --seed {a.out} automation --spaces {len(chosen)}")


if __name__ == "__main__":
    main()
