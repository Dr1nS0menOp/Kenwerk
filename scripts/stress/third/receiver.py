#!/usr/bin/env python3
# SPDX-License-Identifier: Apache-2.0
"""The receiver of the calls of stress test 3 on the load machine.

  python3 -I receiver.py <port> <received.csv> [<rule-secrets.json> <rule-calls.csv>]

POST /hook is the witness webhook of spec 068 (L4). It answers 204 and appends the event id,
its type and the moment to received.csv: a ledger outside the database, kept across a reset of
the app machine. It checks no signature: it only counts.

POST /rule-hook/<name> is a signed call of a rule (spec 121, wave AU10). With a secrets file it
checks the signature of Standard Webhooks (HMAC-SHA256 over id.timestamp.body, keyed with the
bytes of the secret after "whsec_") against every secret in the file, and a timestamp within
five minutes. It answers 204 for a valid call and 401 for any other, so a wrong signature fails
the step of the rule and shows in the run log. rule-calls.csv gets one line per call: moment,
name, valid, webhook id. Stop it with Ctrl-C or kill."""

import base64
import hashlib
import hmac
import http.server
import json
import os
import sys
import threading
import time

TOLERANCE_SECONDS = 300
SECRET_PREFIX = "whsec_"
RULE_PATH = "/rule-hook/"


class Ledger:
    """Appends one line per delivery; a lock keeps lines whole between threads."""

    def __init__(self, path):
        self.lock = threading.Lock()
        self.file = open(path, "a", encoding="utf-8", buffering=1)

    def line(self, text):
        with self.lock:
            self.file.write(text + "\n")

    def note(self, event_id, event_type):
        self.line(f"{event_id},{event_type},{time.time():.3f}")


class Secrets:
    """The secrets of the rules, read again whenever the file changes."""

    def __init__(self, path):
        self.path = path
        self.stamp = None
        self.keys = []

    def current(self):
        if not self.path or not os.path.exists(self.path):
            return []
        stamp = os.path.getmtime(self.path)
        if stamp != self.stamp:
            with open(self.path, encoding="utf-8") as f:
                self.keys = [base64.b64decode(s.removeprefix(SECRET_PREFIX)) for s in json.load(f)]
            self.stamp = stamp
        return self.keys


def valid_signature(keys, headers, body):
    """Whether any secret signs this call: the header holds one or two space-separated v1 values."""
    msg_id, stamp, header = (
        headers.get("webhook-id", ""),
        headers.get("webhook-timestamp", ""),
        headers.get("webhook-signature", ""),
    )
    try:
        if abs(time.time() - int(stamp)) > TOLERANCE_SECONDS:
            return False
    except ValueError:
        return False
    signed = f"{msg_id}.{stamp}.".encode() + body
    given = [part.split(",", 1)[1] for part in header.split() if part.startswith("v1,")]
    for key in keys:
        want = base64.b64encode(hmac.new(key, signed, hashlib.sha256).digest()).decode()
        if any(hmac.compare_digest(want, g) for g in given):
            return True
    return False


def handler_for(ledger, secrets, calls):
    class Receiver(http.server.BaseHTTPRequestHandler):
        def do_POST(self):  # noqa: N802 - the name http.server calls
            length = int(self.headers.get("Content-Length") or 0)
            body = self.rfile.read(min(length, 1 << 20))
            if self.path.startswith(RULE_PATH):
                self.rule_call(body)
                return
            try:
                event_type = json.loads(body).get("type", "")
            except (ValueError, AttributeError):
                event_type = "unreadable"
            ledger.note(self.headers.get("webhook-id", ""), event_type)
            self.send_response(204)
            self.end_headers()

        def rule_call(self, body):
            keys = secrets.current()
            valid = bool(keys) and valid_signature(keys, self.headers, body)
            calls.line(
                f"{time.time():.3f},{self.path[len(RULE_PATH) :]},{int(valid)},{self.headers.get('webhook-id', '')}"
            )
            self.send_response(204 if valid else 401)
            self.end_headers()

        def log_message(self, format, *args):  # noqa: A002 - the signature http.server calls
            pass  # one line per delivery is in the ledger; the access log would double it

    return Receiver


def main() -> None:
    if len(sys.argv) not in (3, 5):
        sys.exit("usage: receiver.py <port> <received.csv> [<rule-secrets.json> <rule-calls.csv>]")
    port, path = int(sys.argv[1]), sys.argv[2]
    secrets = Secrets(sys.argv[3] if len(sys.argv) == 5 else "")
    calls = Ledger(sys.argv[4] if len(sys.argv) == 5 else os.devnull)
    server = http.server.ThreadingHTTPServer(("0.0.0.0", port), handler_for(Ledger(path), secrets, calls))
    server.daemon_threads = True
    print(f"receiving on port {port}, writing to {path}", flush=True)
    try:
        server.serve_forever()
    except KeyboardInterrupt:
        server.server_close()


if __name__ == "__main__":
    main()
