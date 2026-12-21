"""Throwaway proof of wave OF0: print the WOPI and lock calls of out/stub.log, one line each."""
import json
import sys


def main():
    path = sys.argv[1] if len(sys.argv) > 1 else "/srv/work/kenwerk-wave-of0/out/stub.log"
    kinds = set(sys.argv[2].split(",")) if len(sys.argv) > 2 else {"wopi", "wopi-put", "wopi-lock", "eo", "eo-command"}
    with open(path, encoding="utf-8") as f:
        for line in f:
            d = json.loads(line)
            if d.get("kind") not in kinds:
                continue
            hdr = {k.replace("X-Cool-Wopi-", "").replace("X-Wopi-", ""): v for k, v in d.get("hdr", {}).items()
                   if "Proof" not in k and "Serverid" not in k and "Extended" not in k and k != "X-Wopi-Timestamp" and k != "X-Wopi-Lock"}
            extra = {k: v for k, v in d.items() if k not in ("t", "kind", "hdr", "ua", "path", "method", "call")}
            print(d["t"], d["kind"], d.get("call", ""), json.dumps(hdr) if hdr else "", json.dumps(extra)[:240])


if __name__ == "__main__":
    main()
