#!/usr/bin/env python3
# SPDX-License-Identifier: Apache-2.0
"""The receiver of the witness webhook of stress test 3 (spec 068, L4), on the load machine.
It answers every POST with 204, so the endpoint never fails and is never switched off, and
appends the event id, its type and the moment it arrived to a file: a ledger outside the
database, kept across a reset of the app machine.

  python3 -I receiver.py <port> <received.csv>

It checks no signature: it only counts. Stop it with Ctrl-C or kill."""
import http.server
import json
import sys
import threading
import time


class Ledger:
    """Appends one line per delivery; a lock keeps lines whole between threads."""

    def __init__(self, path):
        self.lock = threading.Lock()
        self.file = open(path, "a", encoding="utf-8", buffering=1)

    def note(self, event_id, event_type):
        with self.lock:
            self.file.write(f"{event_id},{event_type},{time.time():.3f}\n")


def handler_for(ledger):
    class Receiver(http.server.BaseHTTPRequestHandler):
        def do_POST(self):  # noqa: N802 - the name http.server calls
            length = int(self.headers.get("Content-Length") or 0)
            body = self.rfile.read(min(length, 1 << 20))
            try:
                event_type = json.loads(body).get("type", "")
            except (ValueError, AttributeError):
                event_type = "unreadable"
            ledger.note(self.headers.get("webhook-id", ""), event_type)
            self.send_response(204)
            self.end_headers()

        def log_message(self, format, *args):  # noqa: A002 - the signature http.server calls
            pass  # one line per delivery is in the ledger; the access log would double it

    return Receiver


def main() -> None:
    if len(sys.argv) != 3:
        sys.exit("usage: receiver.py <port> <received.csv>")
    port, path = int(sys.argv[1]), sys.argv[2]
    server = http.server.ThreadingHTTPServer(("0.0.0.0", port), handler_for(Ledger(path)))
    print(f"receiving on port {port}, writing to {path}", flush=True)
    try:
        server.serve_forever()
    except KeyboardInterrupt:
        server.server_close()


if __name__ == "__main__":
    main()
