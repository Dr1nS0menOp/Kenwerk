#!/usr/bin/env python3
# SPDX-License-Identifier: Apache-2.0
"""Single-person measurements of stress test 3, through the public API, on the load machine.
Each step prints a table and writes its numbers as JSON to --out.

  python3 -I probe.py --base URL --admin-email A --seed seeded.json --out f.json <step> [options]

Steps (scripts/stress/third/RUNBOOK.md says when each runs):
  witness --hook-url URL   allow the receiver's host and add an instance webhook on every
                           event it can take, the witness of spec 068 (L4); prints its id
  experimental PART...     turn experimental parts on, keeping those already on
  feed --member-email E    the feed tabs for a member and for the administrator, who
                           watches every page, and quick search (waves PF and DC1)
  control --member-email E opening an ordinary and a controlled page, as reader and author,
                           with the tree, files and search of that space (spec 064)
  release --space-key K    pair space K with a new published space and release all of it
                           (spec 073, at least 50 pages a second)
  sets --space-key K       sets of 10 and 100 pages from one guided template (spec 074)

The administrator's password is read from SEED_ADMIN_PASSWORD, the seeded people's from
<seed>.password, as seed.py and load.js do."""

import argparse
import datetime
import http.client
import json
import os
import re
import statistics
import sys
import time
import urllib.parse

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
from seed import Client  # noqa: E402

# What a webhook can subscribe to: webhooks.Events in internal/webhooks/webhooks.go.
WEBHOOK_EVENTS = [
    "page.created",
    "page.published",
    "page.renamed",
    "page.moved",
    "page.archived",
    "page.trashed",
    "page.restored",
    "page.labelled",
    "page.stage_changed",
    "page.owner_changed",
    "comment.created",
    "attachment.uploaded",
    "attachment.trashed",
    "space.created",
    "space.archived",
    "page.released",
    "release.finished",
    "page.version_approved",
    "page.working_changed",
]
# A run of a release ends in one of these (migration 0064).
RUN_ENDS = {"done", "failed", "cancelled", "expired", "stopped"}
RUNS = 7


def timed(client, method, path, body=None):
    """One request, without the retries of Client.call, so a busy answer shows as one."""
    headers = {"Origin": client.origin, "Cookie": client.cookie}
    data = None
    if body is not None:
        data = json.dumps(body).encode()
        headers["Content-Type"] = "application/json"
    for attempt in (1, 2):
        started = time.monotonic()
        try:
            conn = client.conn()
            conn.request(method, path, body=data, headers=headers)
            r = conn.getresponse()
            text = r.read().decode("utf-8", "replace")
            return r.status, (time.monotonic() - started) * 1000, text
        except (http.client.HTTPException, OSError):
            # A kept connection the server closed meanwhile: once more on a new one.
            vars(client.local).pop("c", None)
            if attempt == 2:
                raise
    raise AssertionError("unreachable")


def ok_json(client, method, path, body=None, want=(200, 201, 202, 204)):
    status, _, text = timed(client, method, path, body)
    if status not in want:
        raise RuntimeError(f"{method} {path} answered {status}: {text[:300]}")
    return json.loads(text) if text.strip().startswith("{") else {}


def series(client, path, runs=RUNS):
    """Times a GET runs times after one warm-up, and gives median, slowest and statuses."""
    timed(client, "GET", path)
    took, statuses = [], set()
    for _ in range(runs):
        status, ms, _ = timed(client, "GET", path)
        took.append(ms)
        statuses.add(status)
    return {"median_ms": round(statistics.median(took), 1), "max_ms": round(max(took), 1), "statuses": sorted(statuses)}


def report(results, out, title):
    print(title)
    for name, row in results.items():
        if isinstance(row, dict) and "median_ms" in row:
            print(f"  {name:<46} median {row['median_ms']:>8.1f} ms  max {row['max_ms']:>8.1f} ms  {row['statuses']}")
        else:
            print(f"  {name:<46} {row}")
    with open(out, "w", encoding="utf-8") as f:
        json.dump(
            {"step": title, "at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()), "results": results}, f, indent=1
        )


def space_id(admin, key):
    for sp in ok_json(admin, "GET", "/api/v1/admin/spaces")["spaces"]:
        if sp["key"] == key:
            return sp["id"]
    raise RuntimeError(f"no space with the key {key}")


def step_witness(a, admin):
    host = urllib.parse.urlparse(a.hook_url).hostname
    if not host:
        raise RuntimeError("--hook-url needs a host")
    hosts = ok_json(admin, "GET", "/api/v1/admin/outgoing-hosts")["hosts"]
    if host not in hosts:
        ok_json(admin, "PUT", "/api/v1/admin/outgoing-hosts", {"hosts": hosts + [host]})
    made = ok_json(admin, "POST", "/api/v1/admin/webhooks", {"address": a.hook_url, "events": WEBHOOK_EVENTS})
    # The secret is shown once and not needed: the receiver only counts.
    return {"witness_id": made["webhook"]["id"], "events": len(WEBHOOK_EVENTS)}


def step_experimental(a, admin):
    on = ok_json(admin, "GET", "/api/v1/admin/experimental")["on"]
    wanted = sorted(set(on) | set(a.parts))
    ok_json(admin, "PUT", "/api/v1/admin/experimental", {"on": wanted})
    return {"before": on, "now": ok_json(admin, "GET", "/api/v1/admin/experimental")["on"]}


def step_feed(a, admin, seed, password):
    member = Client(a.base, a.member_email, password)
    word, mid = seed["common_words"][0], seed["mid_words"][0]
    out = {}
    for who, client in (("member", member), ("watcher of every page", admin)):
        for tab in ("recent", "for_you", "popular"):
            out[f"feed {tab}, {who}"] = series(client, f"/api/v1/feed?tab={tab}")
    out["quick search, common word, member"] = series(member, f"/api/v1/search/quick?q={word[:4]}")
    out["quick search, mid word, member"] = series(member, f"/api/v1/search/quick?q={mid[:4]}")
    out["search, common word, member"] = series(member, f"/api/v1/search?q={word}")
    return out


def pick_pages(reader, pages):
    """Finds a readable page under control and one without, among the seeded pages."""
    plain = controlled = None
    for page in pages:
        status, _, text = timed(reader, "GET", f"/api/v1/pages/{page}")
        if status != 200:
            continue
        if json.loads(text).get("control"):
            controlled = controlled or page
        else:
            plain = plain or page
        if plain and controlled:
            return plain, controlled
    raise RuntimeError("no controlled page among the first pages: has measure.sh control run?")


def step_control(a, admin, seed, password):
    reader = Client(a.base, a.member_email, password)
    plain, controlled = pick_pages(reader, seed["readable_pages"][:400])
    space = ok_json(reader, "GET", f"/api/v1/pages/{controlled}")["space_id"]
    out = {"ordinary page": plain, "controlled page": controlled}
    for who, client in (("reader", reader), ("author", admin)):
        out[f"open an ordinary page, {who}"] = series(client, f"/api/v1/pages/{plain}")
        out[f"open a controlled page, {who}"] = series(client, f"/api/v1/pages/{controlled}")
    out["tree of that space, reader"] = series(reader, f"/api/v1/spaces/{space}/tree/branches")
    out["files of that space, reader"] = series(reader, f"/api/v1/spaces/{space}/files")
    out["search, common word, reader"] = series(reader, f"/api/v1/search?q={seed['common_words'][0]}")
    return out


def wait_for_run(admin, draft, run, limit_s):
    """Polls a run until it ends or limit_s passes; the run goes on in the worker after that."""
    while True:
        status, _, text = timed(admin, "GET", f"/api/v1/spaces/{draft}/releases/{run}")
        if status not in (200, 429, 503):
            raise RuntimeError(f"reading the run answered {status}: {text[:300]}")
        # A busy server turns a read away; the run goes on, so ask again.
        view = json.loads(text) if status == 200 else {"status": "busy"}
        if view["status"] in RUN_ENDS or limit_s <= 0:
            return view
        time.sleep(2)
        limit_s -= 2


def step_release(a, admin):
    draft = space_id(admin, a.space_key)
    published = {"new_space": {"key": f"PUB{int(time.time()) % 10000:04d}", "name": "Stress release"}}
    status, ms, _ = timed(admin, "POST", f"/api/v1/spaces/{draft}/publishing/link-preview", published)
    out = {"link preview": one(status, ms)}
    ok_json(admin, "POST", f"/api/v1/spaces/{draft}/publishing/link", published)
    out["release screen (100 ms at 5,000 pages)"] = series(admin, f"/api/v1/spaces/{draft}/releases")
    status, ms, text = timed(admin, "POST", f"/api/v1/spaces/{draft}/releases/preview", {"scope": "space"})
    if status != 200:
        raise RuntimeError(f"preview answered {status}: {text[:300]}")
    preview = json.loads(text)
    out["preview of the whole space (2 s per 1,000)"] = one(status, ms)
    out["preview counts"] = preview["counts"]
    out["batches"] = preview["batches"]
    asked = time.monotonic()
    ok_json(admin, "POST", f"/api/v1/spaces/{draft}/releases/{preview['id']}/start", {"note": "Stress test 3"})
    view = wait_for_run(admin, draft, preview["id"], a.wait)
    out["run status"] = view["status"]
    out["pages done"] = view["done"]
    waited = time.monotonic() - asked
    out["seconds from start to the end, as the releaser waits"] = round(waited, 1)
    out["pages a second, as the releaser waits (at least 50)"] = round(view["done"] / waited, 1)
    if view.get("started_at") and view.get("finished_at"):
        # The run's own times leave out the wait for the worker; under a second they say little.
        seconds = parse_time(view["finished_at"]) - parse_time(view["started_at"])
        out["run seconds, as the run recorded them"] = round(seconds, 2)
        if seconds >= 1:
            out["pages a second, as the run recorded them"] = round(view["done"] / seconds, 1)
    status, ms, text = timed(admin, "POST", f"/api/v1/spaces/{draft}/releases/preview", {"scope": "space"})
    out["second preview, nothing to do (2 s)"] = one(status, ms)
    if status != 200:
        out["second preview answered"] = text[:200]
    return out


def parse_time(value):
    """Seconds since 1970 of an RFC 3339 time as Go writes it: Python reads at most six
    digits of a fraction, Go writes up to nine."""
    stamp = re.sub(r"(\.\d{6})\d+", r"\1", value).replace("Z", "+00:00")
    return datetime.datetime.fromisoformat(stamp).timestamp()


def guided_template(admin, space, name, pages):
    field = {
        "type": "doc",
        "content": [
            {
                "type": "paragraph",
                "content": [
                    {"type": "text", "text": "Topic: "},
                    {"type": "templateField", "attrs": {"name": "Topic", "kind": "line", "required": True}},
                ],
            }
        ],
    }
    tpl = ok_json(
        admin,
        "POST",
        f"/api/v1/spaces/{space}/templates",
        {"name": name, "title_pattern": "{Topic}", "labels": ["set"], "document": field},
    )["id"]
    text = {
        "type": "doc",
        "content": [{"type": "paragraph", "content": [{"type": "text", "text": "Part of a set made under load."}]}],
    }
    for i in range(pages - 1):
        entry = {"name": f"Page {i}", "parent": "root", "labels": ["set"], "document": text}
        ok_json(admin, "POST", f"/api/v1/templates/{tpl}/entries", entry)
    return tpl


def wait_for_job(admin, job, limit_s=300):
    started = time.monotonic()
    while time.monotonic() - started < limit_s:
        status = ok_json(admin, "GET", f"/api/v1/jobs/{job}").get("status")
        if status in ("done", "failed"):
            return status, time.monotonic() - started
        time.sleep(0.2)
    return "unfinished", time.monotonic() - started


def one(status, ms):
    """A single timing in the shape series gives."""
    return {"median_ms": round(ms, 1), "max_ms": round(ms, 1), "statuses": [status]}


def time_sets(admin, tpl, space, name, runs):
    """Makes runs sets; a set in the background counts until its job is done."""
    took, statuses = [], set()
    for i in range(runs):
        body = {"space_id": space, "answers": {"Topic": f"{name} {i}"}}
        status, ms, text = timed(admin, "POST", f"/api/v1/templates/{tpl}/sets", body)
        statuses.add(str(status))
        if status == 202:
            job_status, waited = wait_for_job(admin, json.loads(text)["job_id"])
            statuses.add(job_status)
            ms += waited * 1000
        took.append(ms)
    took.sort()
    p95 = took[max(0, (len(took) * 95 + 99) // 100 - 1)]
    return {
        "median_ms": round(statistics.median(took), 1),
        "max_ms": round(took[-1], 1),
        "p95_ms": round(p95, 1),
        "statuses": sorted(statuses),
    }


def step_sets(a, admin):
    space = space_id(admin, a.space_key)
    stamp = int(time.time())
    out = {}
    for size, runs, check_budget, budget in (
        (10, 20, "150 ms", "300 ms p95"),
        (100, 3, "1 s", "3 s in the background"),
    ):
        name = f"Stress set {size} {stamp}"
        tpl = guided_template(admin, space, name, size)
        status, ms, _ = timed(
            admin,
            "POST",
            f"/api/v1/templates/{tpl}/sets/check",
            {"space_id": space, "answers": {"Topic": f"{name} check"}},
        )
        out[f"dry run, {size} pages ({check_budget})"] = one(status, ms)
        out[f"set of {size} pages ({budget})"] = time_sets(admin, tpl, space, name, runs)
    return out


def main() -> None:
    ap = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    ap.add_argument("--base", required=True)
    ap.add_argument("--admin-email", required=True)
    ap.add_argument("--seed", required=True, help="seeded.json of seed.py; its password beside it")
    ap.add_argument("--out", required=True, help="where the numbers go, as JSON")
    steps = ap.add_subparsers(dest="step", required=True)
    steps.add_parser("witness").add_argument("--hook-url", required=True)
    steps.add_parser("experimental").add_argument("parts", nargs="+")
    for name in ("feed", "control"):
        steps.add_parser(name).add_argument("--member-email", required=True)
    release = steps.add_parser("release")
    release.add_argument("--space-key", required=True)
    release.add_argument(
        "--wait", type=int, default=420, help="seconds to wait for the run before reporting where it is"
    )
    steps.add_parser("sets").add_argument("--space-key", required=True)
    a = ap.parse_args()
    with open(a.seed, encoding="utf-8") as f:
        seed = json.load(f)
    with open(a.seed + ".password", encoding="utf-8") as f:
        password = f.read().strip()
    admin = Client(a.base, a.admin_email, os.environ["SEED_ADMIN_PASSWORD"])
    run = {
        "witness": lambda: step_witness(a, admin),
        "experimental": lambda: step_experimental(a, admin),
        "feed": lambda: step_feed(a, admin, seed, password),
        "control": lambda: step_control(a, admin, seed, password),
        "release": lambda: step_release(a, admin),
        "sets": lambda: step_sets(a, admin),
    }[a.step]
    report(run(), a.out, a.step)


if __name__ == "__main__":
    main()
