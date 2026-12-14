# SPDX-License-Identifier: Apache-2.0
"""Proves live that the app does not take a client's address from a forged X-Forwarded-For.

Runs the kenwerk binary of this checkout against a real PostgreSQL, with the trusted proxies that
compose.yaml gives it by default (SEC-012), and sends it a request with a forged X-Forwarded-For
from a container whose address is not among them. The app logs the address it used for each
request, so the check reads it there and fails when it is the forged one, or is not the sender's own.

A control proves the probe can see belief: with the sender's network added to the trusted proxies,
the same request must show the forged address. Without that, a log line that never carried the address
would pass for ever.

    python3 -I scripts/deploy-check/forged-client-address.py --python-image IMAGE --postgres-image IMAGE --binary PATH
    python3 -I scripts/deploy-check/forged-client-address.py ... --doctored

With --doctored the app trusts every address, and the check passes only when it catches the forgery.
Everything it started is removed at the end.
"""

import argparse
import ipaddress
import json
import os
import secrets
import subprocess
import sys
import tempfile
import time

APP_PORT = 8080
READY_SECONDS = 120
LOG_SECONDS = 10
# An address of the range reserved for documentation (RFC 5737): no real client has it.
FORGED_ADDRESS = "203.0.113.9"
DATABASE_PASSWORD = secrets.token_urlsafe(18)

# Runs in a container on the app's network. It never fails: it reports what it saw, as JSON.
PROBE = r"""
import json, socket, sys, urllib.error, urllib.request
url, forged = sys.argv[1], sys.argv[2]
request = urllib.request.Request(url)
if forged:
    request.add_header("X-Forwarded-For", forged)
try:
    with urllib.request.urlopen(request, timeout=10) as answer:
        status = answer.status
except urllib.error.HTTPError as refused:
    status = refused.code
except OSError:
    status = 0
print(json.dumps({"status": status, "own": socket.gethostbyname(socket.gethostname())}))
"""


class Check:
    """One run: its names, and every broken rule it found."""

    def __init__(self, python_image: str, postgres_image: str, binary: str) -> None:
        self.python_image = python_image
        self.postgres_image = postgres_image
        self.binary = binary
        self.name = f"kenwerk-forged-{os.getpid()}"
        self.problems: list[str] = []

    def fail(self, problem: str) -> None:
        print(f"  broken: {problem}", file=sys.stderr)
        self.problems.append(problem)

    @property
    def network(self) -> str:
        return self.name

    @property
    def database(self) -> str:
        return f"{self.name}-db"

    @property
    def app(self) -> str:
        return f"{self.name}-app"


def run(command: list[str], env: dict[str, str] | None = None) -> str:
    """Runs a command that must work, and gives its output."""
    done = subprocess.run(command, env=env, capture_output=True, text=True, check=False)
    if done.returncode != 0:
        raise RuntimeError(f"{' '.join(command[:4])} ...: {done.stderr.strip()[-2000:]}")
    return done.stdout


def default_trust(root: str) -> str:
    """KENWERK_TRUSTED_PROXIES as compose.yaml gives it to the app when the operator sets nothing."""
    env = {k: v for k, v in os.environ.items() if k not in ("KENWERK_TRUSTED_PROXIES", "KENWERK_NETWORK_SUBNET")}
    with tempfile.NamedTemporaryFile("w", suffix=".env") as empty_env:
        config = json.loads(
            run(
                ["docker", "compose", "-f", os.path.join(root, "compose.yaml"), "--project-directory", root,
                 "--env-file", empty_env.name, "config", "--format", "json"],
                env=env,
            )
        )
    return config["services"]["kenwerk"]["environment"]["KENWERK_TRUSTED_PROXIES"]


def start_database(check: Check) -> None:
    run(["docker", "network", "create", check.network])
    run(["docker", "run", "-d", "--name", check.database, "--network", check.network,
         "-e", f"POSTGRES_PASSWORD={DATABASE_PASSWORD}", check.postgres_image])
    deadline = time.monotonic() + READY_SECONDS
    while subprocess.run(["docker", "exec", check.database, "pg_isready", "-U", "postgres", "-h", "127.0.0.1"],
                         capture_output=True, check=False).returncode != 0:
        if time.monotonic() > deadline:
            raise RuntimeError("the database did not start")
        time.sleep(1)
    # The image starts a throw-away server first and restarts it: wait until the second one answers.
    time.sleep(2)


def probe(check: Check, path: str, forged: str) -> dict:
    """One request from a container on the app's network, with a forged header when forged is set."""
    url = f"http://{check.app}:{APP_PORT}{path}"
    out = run(["docker", "run", "--rm", "--network", check.network, check.python_image,
               "python3", "-I", "-c", PROBE, url, forged])
    return json.loads(out)


def start_app(check: Check, trusted: str) -> None:
    """The binary, as the server of compose.yaml starts, with trusted as its proxies."""
    url = f"postgres://postgres:{DATABASE_PASSWORD}@{check.database}:5432/postgres?sslmode=disable"
    run(["docker", "run", "-d", "--name", check.app, "--network", check.network,
         "-v", f"{check.binary}:/kenwerk:ro",
         "-e", f"KENWERK_DATABASE_URL={url}", "-e", "KENWERK_MIGRATE_ON_START=true",
         "-e", "KENWERK_DATA_DIR=/tmp/kenwerk", "-e", "KENWERK_EXAMPLE_SPACE=false",
         "-e", f"KENWERK_TRUSTED_PROXIES={trusted}",
         check.python_image, "/kenwerk", "serve"])
    deadline = time.monotonic() + READY_SECONDS
    while probe(check, "/readyz", "")["status"] != 200:
        if time.monotonic() > deadline:
            logs = subprocess.run(["docker", "logs", "--tail", "20", check.app], capture_output=True, text=True, check=False)
            raise RuntimeError(f"the app did not start: {logs.stdout[-800:]}{logs.stderr[-800:]}")
        time.sleep(2)


def stop_app(check: Check) -> None:
    subprocess.run(["docker", "rm", "-f", check.app], capture_output=True, check=False)


def logged_address(check: Check, path: str) -> str:
    """The address the app logged for the request to path: the one it used as the client's."""
    deadline = time.monotonic() + LOG_SECONDS
    while True:
        logs = subprocess.run(["docker", "logs", check.app], capture_output=True, text=True, check=False)
        for line in (logs.stdout + logs.stderr).splitlines():
            try:
                entry = json.loads(line)
            except ValueError:
                continue
            if isinstance(entry, dict) and entry.get("path") == path and "ip" in entry:
                return str(entry["ip"])
        if time.monotonic() > deadline:
            raise RuntimeError(f"the app logged no request to {path}")
        time.sleep(0.5)


def address_used(check: Check, trusted: str) -> tuple[str, str]:
    """Starts the app with trusted, sends a forged header, and gives the sender's address and the used one."""
    path = f"/forged-address-probe-{secrets.token_hex(6)}"
    start_app(check, trusted)
    try:
        sent = probe(check, path, FORGED_ADDRESS)
        return sent["own"], logged_address(check, path)
    finally:
        stop_app(check)


def check_forgery(check: Check, trusted: str) -> str:
    """The forged address is not the client's, which is the sender's own. Gives the sender's address."""
    own, used = address_used(check, trusted)
    print(f"  sender {own}, header {FORGED_ADDRESS}, the app used {used}")
    if used == FORGED_ADDRESS:
        check.fail("the app used a forged X-Forwarded-For as the client address")
    elif used != own:
        check.fail(f"the app used {used} as the client address, not the sender's own {own}")
    return own


def check_control(check: Check, trusted: str, own: str) -> None:
    """With the sender's network trusted, the same header is believed: the probe can see belief."""
    if any(ipaddress.ip_address(own) in ipaddress.ip_network(part) for part in trusted.split(",")):
        check.fail(f"setup: the sender {own} is inside the default trust {trusted}")
        return
    network = run(["docker", "network", "inspect", check.network, "--format", "{{(index .IPAM.Config 0).Subnet}}"]).strip()
    _, used = address_used(check, f"{trusted},{network}")
    print(f"  control, with {network} trusted: the app used {used}")
    if used != FORGED_ADDRESS:
        check.fail(f"control: a trusted proxy's header was not believed (the app used {used}), so the probe proves nothing")

def stop(check: Check) -> None:
    """Removes everything the run started."""
    for name in (check.app, check.database):
        subprocess.run(["docker", "rm", "-f", name], capture_output=True, check=False)
    subprocess.run(["docker", "network", "rm", check.network], capture_output=True, check=False)


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--python-image", required=True, help="the pinned image the app and the probe run in")
    parser.add_argument("--postgres-image", required=True, help="the pinned PostgreSQL image")
    parser.add_argument("--binary", required=True, help="the kenwerk binary of this checkout, built static")
    parser.add_argument("--doctored", action="store_true", help="trust every address, and expect the forgery caught")
    args = parser.parse_args()
    check = Check(args.python_image, args.postgres_image, os.path.abspath(args.binary))
    try:
        trusted = "0.0.0.0/0,::/0" if args.doctored else default_trust(os.getcwd())
        start_database(check)
        own = check_forgery(check, trusted)
        if not args.doctored:
            check_control(check, trusted, own)
    except RuntimeError as broken:
        check.fail(f"the run stopped: {broken}")
    finally:
        stop(check)
    if args.doctored:
        caught = "the app used a forged X-Forwarded-For as the client address" in check.problems
        if not caught:
            print("the live check missed a forged header that the app believed", file=sys.stderr)
        return 0 if caught else 1
    if check.problems:
        return 1
    print("the app does not believe a forged X-Forwarded-For")
    return 0


if __name__ == "__main__":
    sys.exit(main())
