#!/usr/bin/env python3
# SPDX-License-Identifier: Apache-2.0
"""Turns the console output of a k6 run with ACKS=1 into a CSV of the publishes the server
acknowledged (page_id, version, at_ms), for g3-check.sh on the app machine.

  python3 -I acks.py <k6 console output> <acks.csv>

k6 writes each line as text with the message quoted, or as JSON with --log-format json;
both are read. Lines that are not an acknowledgement are skipped."""

import csv
import re
import sys

ACK = re.compile(r"ACK ([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}) (\d+) (\d+)")


def read_acks(lines):
    """Gives (page_id, version, at_ms) for every acknowledgement in the lines."""
    for line in lines:
        hit = ACK.search(line)
        if hit:
            yield hit.group(1), int(hit.group(2)), int(hit.group(3))


def main() -> None:
    if len(sys.argv) != 3:
        sys.exit("usage: acks.py <k6 console output> <acks.csv>")
    source, target = sys.argv[1], sys.argv[2]
    with open(source, encoding="utf-8", errors="replace") as f:
        acks = list(read_acks(f))
    with open(target, "w", newline="", encoding="utf-8") as f:
        # COPY in g3-check.sh ends the data with a line of its own, in LF like the rest.
        out = csv.writer(f, lineterminator="\n")
        out.writerow(["page_id", "version", "at_ms"])
        out.writerows(acks)
    pages = len({page for page, _, _ in acks})
    first = min((at for _, _, at in acks), default=0)
    last = max((at for _, _, at in acks), default=0)
    print(
        f"{len(acks)} acknowledged publishes of {pages} pages over {(last - first) / 1000:.0f} s, written to {target}"
    )


if __name__ == "__main__":
    main()
