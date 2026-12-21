"""Throwaway proof of wave OF0: the paths a browser asked the relay for, collapsed to patterns."""
import json
import re
import sys
from collections import Counter


def shape(path):
    path = re.sub(r"/images/[^/]+$", "/images/*", path)
    path = re.sub(r"/l10n/[^/]+$", "/l10n/*", path)
    path = re.sub(r"/dist/[^/]+/.*$", "/dist/*", path)
    return path


def main():
    log = sys.argv[1] if len(sys.argv) > 1 else "/srv/work/kenwerk-wave-of0/out/stub.log"
    seen = Counter()
    with open(log, encoding="utf-8") as f:
        for line in f:
            d = json.loads(line)
            if d.get("kind") in ("relay", "relay-denied"):
                key = (d["kind"], d.get("upgrade") or "", d.get("status", "-"), shape(d["path"]))
                seen[key] += 1
    for (kind, upgrade, status, path), n in sorted(seen.items(), key=lambda kv: kv[0][3]):
        print(f"{n:4} {kind:13} {status} {upgrade:9} {path}")


if __name__ == "__main__":
    main()
