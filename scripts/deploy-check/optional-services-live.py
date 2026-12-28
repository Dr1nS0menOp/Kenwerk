# SPDX-License-Identifier: Apache-2.0
"""Proves the rules of spec 115, D1, on the running optional services of compose.yaml.

Starts pdf, office, collab and the virus scanner (clamd, and its updater clamav-update) under a
project name of its own, with a stand-in for the app and one for the database, and proves from
inside each helper (the updater has a way out by design, so it is checked apart, D10):
  - it reaches the app, and not the database, another helper, or any address outside;
  - its root is read-only, and its scratch folder writable;
  - it holds no capability, cannot gain one, and does not run as root;
  - it has limits on memory, processes and CPU, and a size on each scratch folder;
  - its network is internal, and only the app shares it.
And that no network of a helper lies within the addresses the app believes about a client by default
(KENWERK_TRUSTED_PROXIES of compose.yaml, SEC-012), so a helper cannot claim a client's address, and that
the app's port is published on this machine only while that trust holds the app's own network.
And from the app's side, that each half of Gotenberg refuses the other's route (D4). A control
from the app's stand-in, which has a way out, shows the probe can see one. Everything it
started is removed at the end.

    python3 -I scripts/deploy-check/optional-services-live.py --python-image IMAGE
    python3 -I scripts/deploy-check/optional-services-live.py --python-image IMAGE --doctored

With --doctored it runs a copy of compose.yaml that breaks seven rules, and passes only when it
catches each of them.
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

HELPERS = {"pdf": 3000, "office": 3000, "collab": 1234, "clamd": 3310}
# The updater of the virus scanner is not a helper the app calls: it fetches signatures, so it is
# on a network with a way out, shared with nobody (spec 115, D10).
UPDATER = "clamav-update"
UPDATER_NETWORK = "signatures"
# The one volume each of the two may mount, and whether it may write it (spec 115, D10).
SIGNATURES = {"clamd": ("/var/lib/clamav", False), UPDATER: ("/var/lib/clamav", True)}
APP_PORT = 8080
DB_PORT = 5432
OUTSIDE = ("1.1.1.1", 443)
OUTSIDE_NAME = "example.com"
READY_SECONDS = 120
PDF_IMAGE = "kenwerk-pdf:apart-check"
COLLAB_IMAGE = "kenwerk-collab:apart-check"

# Each breaks one rule in one service; --doctored passes only when each is caught.
DOCTORINGS = {
    "pdf: network is not internal": ("  pdf:\n    internal: true\n", "  pdf:\n    internal: false\n"),
    "office: root is writable": (
        "      KENWERK_HELPER_ROLE: office\n"
        "      GOTENBERG_API_BASIC_AUTH_PASSWORD: ${KENWERK_OFFICE_PASSWORD:-}\n"
        "    read_only: true\n",
        "      KENWERK_HELPER_ROLE: office\n"
        "      GOTENBERG_API_BASIC_AUTH_PASSWORD: ${KENWERK_OFFICE_PASSWORD:-}\n",
    ),
    "collab: keeps capabilities": ("    cap_drop: [ALL]\n    mem_limit: 512m\n", "    mem_limit: 512m\n"),
    "clamd: writes the signatures": ("      - clamav:/var/lib/clamav:ro\n", "      - clamav:/var/lib/clamav\n"),
    "clamav-update: root is writable": (
        "      - clamav:/var/lib/clamav\n    healthcheck:\n      disable: true\n    read_only: true\n",
        "      - clamav:/var/lib/clamav\n    healthcheck:\n      disable: true\n",
    ),
    "trusted proxies: a helper network is trusted": (
        "::1/128,${KENWERK_NETWORK_SUBNET:-172.16.239.0/24}}",
        "::1/128,172.16.0.0/12}",
    ),
    "trusted proxies: the port is published beyond this machine": (
        'ports: ["${KENWERK_BIND:-127.0.0.1}:',
        'ports: ["${KENWERK_BIND:-0.0.0.0}:',
    ),
}

# Runs inside a container that shares a helper's network and processes. It never fails: it
# reports what it saw, as JSON.
PROBE = r"""
import base64, json, socket, sys, urllib.error, urllib.request
plan = json.loads(sys.argv[1])
def reach(host, port):
    try:
        with socket.create_connection((host, port), timeout=3):
            return True
    except OSError:
        return False
def resolves(name):
    try:
        socket.getaddrinfo(name, None)
        return True
    except OSError:
        return False
def status(url, password):
    request = urllib.request.Request(url, data=b"", method="POST")
    if password:
        token = base64.b64encode(("kenwerk:" + password).encode()).decode()
        request.add_header("Authorization", "Basic " + token)
    try:
        with urllib.request.urlopen(request, timeout=10) as answer:
            return answer.status
    except urllib.error.HTTPError as refused:
        return refused.code
    except OSError:
        return 0
out = {
    "reach": {h + ":" + str(p): reach(h, p) for h, p in plan.get("reach", [])},
    "resolves": {n: resolves(n) for n in plan.get("resolve", [])},
    "http": {u: status(u, pw) for u, pw in plan.get("http", [])},
}
if plan.get("status"):
    lines = open("/proc/1/status").read().splitlines()
    out["status"] = dict(l.split(":", 1) for l in lines if ":" in l)
print(json.dumps(out))
"""


class Check:
    """One run: its names, its passwords, and every broken rule it found."""

    def __init__(self, python_image: str, compose_file: str) -> None:
        self.python_image = python_image
        self.compose_file = compose_file
        self.project = f"kenwerk-apart-{os.getpid()}"
        self.passwords = {"pdf": secrets.token_urlsafe(24), "office": secrets.token_urlsafe(24)}
        self.problems: list[str] = []
        self.env_file = tempfile.NamedTemporaryFile("w", suffix=".env", delete=False)
        self.env_file.close()

    def fail(self, problem: str) -> None:
        print(f"  broken: {problem}", file=sys.stderr)
        self.problems.append(problem)

    def compose(self, *args: str) -> str:
        env = dict(os.environ)
        # The defaults of compose.yaml are what the check is about, so a value of the host cannot hide them.
        for name in ("KENWERK_TRUSTED_PROXIES", "KENWERK_NETWORK_SUBNET"):
            env.pop(name, None)
        env.update(
            KENWERK_PDF_IMAGE=env.get("KENWERK_PDF_IMAGE", PDF_IMAGE),
            KENWERK_COLLAB_IMAGE=env.get("KENWERK_COLLAB_IMAGE", COLLAB_IMAGE),
            KENWERK_PDF_PASSWORD=self.passwords["pdf"],
            KENWERK_OFFICE_PASSWORD=self.passwords["office"],
            KENWERK_COLLAB_TOKEN=secrets.token_urlsafe(24),
        )
        command = ["docker", "compose", "-p", self.project, "-f", self.compose_file]
        command += ["--project-directory", os.getcwd(), "--env-file", self.env_file.name]
        command += ["--profile", "pdf", "--profile", "office", "--profile", "collab", "--profile", "scanner", *args]
        return run(command, env=env)

    def network(self, service: str) -> str:
        return f"{self.project}_{UPDATER_NETWORK if service == UPDATER else service}"

    def standin(self, name: str) -> str:
        return f"{self.project}-{name}-standin"


def run(command: list[str], env: dict[str, str] | None = None) -> str:
    """Runs a command that must work, and gives its output."""
    done = subprocess.run(command, env=env, capture_output=True, text=True, check=False)
    if done.returncode != 0:
        raise RuntimeError(f"{' '.join(command[:4])} ...: {done.stderr.strip()[-2000:]}")
    return done.stdout


def inspect(kind: str, name: str) -> dict:
    return json.loads(run(["docker", kind, "inspect", name]))[0]


def probe(check: Check, container: str, plan: dict) -> dict:
    """What a helper sees, from a container in its network and its processes."""
    command = ["docker", "run", "--rm", "--network", f"container:{container}"]
    if plan.get("status"):
        command += ["--pid", f"container:{container}"]
    command += [check.python_image, "python3", "-I", "-c", PROBE, json.dumps(plan)]
    return json.loads(run(command))


def start(check: Check) -> None:
    """The helpers, and the stand-ins for the app and the database."""
    # pdf and office are two halves of one image: built once, as two builds of the same name
    # at the same time can collide.
    check.compose("build", "pdf", "collab")
    check.compose("up", "-d", "--quiet-pull", *HELPERS, UPDATER)
    outside = check.network("outside")
    run(["docker", "network", "create", outside])
    serve = ["python3", "-I", "-m", "http.server"]
    run(["docker", "run", "-d", "--name", check.standin("db"), "--network", outside,
         "--network-alias", "postgres", check.python_image, *serve, str(DB_PORT)])
    run(["docker", "run", "-d", "--name", check.standin("app"), "--network", outside,
         check.python_image, *serve, str(APP_PORT)])
    for service in HELPERS:
        run(["docker", "network", "connect", "--alias", "kenwerk", check.network(service), check.standin("app")])


def wait_until_ready(check: Check) -> None:
    deadline = time.monotonic() + READY_SECONDS
    plan = {"reach": [[service, port] for service, port in HELPERS.items()]}
    while True:
        seen = probe(check, check.standin("app"), plan)["reach"]
        if all(seen.values()):
            return
        if time.monotonic() > deadline:
            raise RuntimeError(f"the helpers did not start: {seen}")
        time.sleep(2)


def stop(check: Check) -> None:
    """Removes everything the run started; reports what it could not remove."""
    for name in (check.standin("app"), check.standin("db")):
        subprocess.run(["docker", "rm", "-f", name], capture_output=True, check=False)
    try:
        check.compose("down", "-v", "--remove-orphans", "--rmi", "local")
    except RuntimeError as left:
        print(f"could not remove the project {check.project}: {left}", file=sys.stderr)
    subprocess.run(["docker", "network", "rm", check.network("outside")], capture_output=True, check=False)
    for name, image in (("KENWERK_PDF_IMAGE", PDF_IMAGE), ("KENWERK_COLLAB_IMAGE", COLLAB_IMAGE)):
        if name not in os.environ:  # --rmi local keeps an image with a name of its own
            subprocess.run(["docker", "image", "rm", image], capture_output=True, check=False)
    os.unlink(check.env_file.name)


def check_settings(check: Check, service: str, container: dict) -> None:
    """The rules as Docker holds them for the running container."""
    host = container["HostConfig"]
    if not host.get("ReadonlyRootfs"):
        check.fail(f"{service}: root is writable")
    if "ALL" not in (host.get("CapDrop") or []) or host.get("CapAdd"):
        check.fail(f"{service}: keeps capabilities")
    if "no-new-privileges:true" not in (host.get("SecurityOpt") or []):
        check.fail(f"{service}: may gain privileges")
    for limit in ("Memory", "PidsLimit", "NanoCpus"):
        if not host.get(limit) or host[limit] <= 0:
            check.fail(f"{service}: no limit {limit}")
    tmpfs = host.get("Tmpfs") or {}
    if not tmpfs or any("size=" not in options for options in tmpfs.values()):
        check.fail(f"{service}: a scratch folder has no size")
    check_mounts(check, service, container.get("Mounts") or [])
    if any(host.get("PortBindings") or {}):
        check.fail(f"{service}: publishes a port")
    networks = set(container["NetworkSettings"]["Networks"])
    if networks != {check.network(service)}:
        check.fail(f"{service}: is on networks {sorted(networks)}")


def check_mounts(check: Check, service: str, mounts: list[dict]) -> None:
    """No volume, but the signatures of the virus scanner: written by its updater only (D10)."""
    allowed = SIGNATURES.get(service)
    if allowed is None:
        if mounts:
            check.fail(f"{service}: mounts a volume")
        return
    if len(mounts) != 1 or mounts[0]["Destination"] != allowed[0]:
        check.fail(f"{service}: mounts something else than the signatures")
    elif mounts[0]["RW"] and not allowed[1]:
        check.fail(f"{service}: writes the signatures")
    elif not mounts[0]["RW"] and allowed[1]:
        check.fail(f"{service}: cannot write the signatures")


def check_updater(check: Check) -> None:
    """The updater is on a network of its own with nobody else on it, as the clamav user."""
    container_id = check.compose("ps", "-q", UPDATER).strip()
    container = inspect("container", container_id)
    check_settings(check, UPDATER, container)
    network = inspect("network", check.network(UPDATER))
    if set(network.get("Containers") or {}) != {container_id}:
        check.fail(f"{UPDATER}: its network has other members")
    seen = probe(check, container_id, {"reach": [["kenwerk", APP_PORT], ["postgres", DB_PORT]], "status": True})
    for target, reached in seen["reach"].items():
        if reached:
            check.fail(f"{UPDATER}: reaches {target}")
    status = seen["status"]
    if int(status["CapEff"].strip(), 16) != 0 or status["Uid"].split()[0] == "0":
        check.fail(f"{UPDATER}: holds capabilities or runs as root")
    check_writes(check, UPDATER, container_id)


def check_network(check: Check, service: str, container_id: str) -> None:
    network = inspect("network", check.network(service))
    if not network.get("Internal"):
        check.fail(f"{service}: network is not internal")
    members = set(network.get("Containers") or {})
    app_id = inspect("container", check.standin("app"))["Id"]
    if members != {container_id, app_id}:
        check.fail(f"{service}: its network has other members")


def check_reach(check: Check, service: str, container: str, others: dict[str, str]) -> None:
    """What the helper reaches: the app, and nothing else."""
    db_ip = inspect("container", check.standin("db"))["NetworkSettings"]["Networks"][check.network("outside")]["IPAddress"]
    reach = [["kenwerk", APP_PORT], ["postgres", DB_PORT], [db_ip, DB_PORT], list(OUTSIDE)]
    for other, ip in others.items():
        reach += [[other, HELPERS[other]], [ip, HELPERS[other]]]
    seen = probe(check, container, {"reach": reach, "resolve": [OUTSIDE_NAME], "status": True})
    for target, reached in seen["reach"].items():
        if reached != target.startswith("kenwerk:"):
            check.fail(f"{service}: {'reaches' if reached else 'does not reach'} {target}")
    if seen["resolves"][OUTSIDE_NAME]:
        check.fail(f"{service}: resolves names outside")
    status = seen["status"]
    if int(status["CapEff"].strip(), 16) != 0:
        check.fail(f"{service}: holds capabilities")
    if status["Uid"].split()[0] == "0":
        check.fail(f"{service}: runs as root")
    if status.get("NoNewPrivs", "").strip() != "1":
        check.fail(f"{service}: may gain privileges")


def check_writes(check: Check, service: str, container: str) -> None:
    """The root refuses a write, and the scratch folder takes one."""
    if service == "collab":  # distroless: node, off the PATH, and no shell
        write = ["/nodejs/bin/node", "-e", "require('fs').writeFileSync(process.argv[1], 'x')"]
    else:
        write = ["sh", "-c", 'echo x > "$1"', "sh"]
    for path, allowed in (("/apart-check", False), ("/tmp/apart-check", True)):
        done = subprocess.run(["docker", "exec", container, *write, path], capture_output=True, check=False)
        if (done.returncode == 0) != allowed:
            check.fail(f"{service}: {'refuses' if allowed else 'takes'} a write to {path}")


def check_halves(check: Check) -> None:
    """Each half of Gotenberg refuses the other's route, and asks for its password (D4).

    The probe posts an empty body: a route that is off answers 404, and one that is on wants a
    form, so it answers 415.
    """
    pdf, office = check.passwords["pdf"], check.passwords["office"]
    want = {
        "http://pdf:3000/forms/libreoffice/convert": (pdf, 404),
        "http://office:3000/forms/chromium/convert/html": (office, 404),
        "http://pdf:3000/forms/chromium/convert/html": (pdf, 415),
        "http://office:3000/forms/libreoffice/convert": (office, 415),
    }
    seen = probe(check, check.standin("app"), {"http": [[url, password] for url, (password, _) in want.items()]})
    for url, (_, status) in want.items():
        if seen["http"][url] != status:
            check.fail(f"{url} answers {seen['http'][url]}, not {status}")
    # A separate probe, because the answers are keyed by address.
    office_route = "http://office:3000/forms/libreoffice/convert"
    wrong = probe(check, check.standin("app"), {"http": [[office_route, pdf]]})
    if wrong["http"][office_route] != 401:
        check.fail("the office helper takes the PDF helper's password")


def default_trust(check: Check) -> list:
    """The ranges the app believes a client address from, with KENWERK_TRUSTED_PROXIES left empty."""
    config = json.loads(check.compose("config", "--format", "json"))
    value = config["services"]["kenwerk"]["environment"]["KENWERK_TRUSTED_PROXIES"]
    return [ipaddress.ip_network(part) for part in value.split(",")]


def check_trust(check: Check) -> None:
    """No network of a helper is inside what the app believes about a client's address (SEC-012).

    The networks are the ones Docker really made, so this fails when a helper could land in a range
    the app trusts, as it could when the default was all of 172.16.0.0/12.
    """
    trusted = default_trust(check)
    for service in (*HELPERS, UPDATER):
        config = inspect("network", check.network(service))["IPAM"]["Config"]
        for entry in config:
            subnet = ipaddress.ip_network(entry["Subnet"])
            for net in trusted:
                if subnet.version == net.version and subnet.overlaps(net):
                    print(f"  {service}: its network {subnet} lies within the trusted {net}", file=sys.stderr)
                    check.fail("trusted proxies: a helper network is trusted")


def check_bind(check: Check) -> None:
    """The port of the app is published on this machine only while the app's network is trusted.

    Whatever reaches a published port through Docker's proxy or NAT arrives from the gateway of
    the app's network, which that trust includes, so a port open to other machines would let any
    of them name its own address. An operator who opens it sets the trusted proxies too (install.md).
    """
    config = json.loads(check.compose("config", "--format", "json"))
    beyond = [
        port
        for port in config["services"]["kenwerk"].get("ports", [])
        if not ipaddress.ip_address(port.get("host_ip") or "0.0.0.0").is_loopback
    ]
    wide = [net for net in default_trust(check) if not net.is_loopback]
    if beyond and wide:
        print(f"  kenwerk: published on {beyond} while {[str(n) for n in wide]} is trusted", file=sys.stderr)
        check.fail("trusted proxies: the port is published beyond this machine")


def check_control(check: Check) -> None:
    """The app's stand-in has a way out: if the probe cannot see it, it proves nothing."""
    db_ip = inspect("container", check.standin("db"))["NetworkSettings"]["Networks"][check.network("outside")]["IPAddress"]
    seen = probe(check, check.standin("app"), {"reach": [[db_ip, DB_PORT], list(OUTSIDE)]})["reach"]
    if not all(seen.values()):
        check.fail(f"control: the app's stand-in reaches {seen}, so the probe cannot see a way out")


def check_all(check: Check) -> None:
    start(check)
    wait_until_ready(check)
    check_control(check)
    ids = {service: check.compose("ps", "-q", service).strip() for service in HELPERS}
    ips = {
        service: inspect("container", ids[service])["NetworkSettings"]["Networks"][check.network(service)]["IPAddress"]
        for service in HELPERS
    }
    for service, container_id in ids.items():
        print(f"-- {service}")
        check_settings(check, service, inspect("container", container_id))
        check_network(check, service, container_id)
        others = {other: ip for other, ip in ips.items() if other != service}
        check_reach(check, service, container_id, others)
        check_writes(check, service, container_id)
    check_updater(check)
    check_trust(check)
    check_bind(check)
    check_halves(check)


def doctored_copy(root: str) -> str:
    """A copy of compose.yaml that breaks each rule of DOCTORINGS."""
    with open(os.path.join(root, "compose.yaml"), encoding="utf-8") as source:
        text = source.read()
    for name, (before, after) in DOCTORINGS.items():
        if text.count(before) != 1:
            raise RuntimeError(f"compose.yaml changed: cannot doctor {name}")
        text = text.replace(before, after)
    copy = tempfile.NamedTemporaryFile("w", suffix=".yaml", delete=False, encoding="utf-8")
    with copy:
        copy.write(text)
    return copy.name


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--python-image", required=True, help="the pinned image the probes run in")
    parser.add_argument("--doctored", action="store_true", help="run a copy that breaks rules, and expect each caught")
    args = parser.parse_args()
    root = os.getcwd()
    compose_file = doctored_copy(root) if args.doctored else os.path.join(root, "compose.yaml")
    check = Check(args.python_image, compose_file)
    try:
        check_all(check)
    except RuntimeError as broken:
        check.fail(f"the run stopped: {broken}")
    finally:
        stop(check)
        if args.doctored:
            os.unlink(compose_file)
    if args.doctored:
        missed = [name for name in DOCTORINGS if name not in check.problems]
        for name in missed:
            print(f"the live check missed: {name}", file=sys.stderr)
        return 1 if missed else 0
    if check.problems:
        return 1
    print("every optional service is kept apart")
    return 0


if __name__ == "__main__":
    sys.exit(main())
