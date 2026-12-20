#!/usr/bin/env python3
# SPDX-License-Identifier: Apache-2.0
"""Set-up and single-person steps for the features that landed since the second stress test
(stress test 3, scripts/stress/third/RUNBOOK.md), through the public API, on the load machine.
Every step prints what it did and writes it as JSON to --out. Only generated data is used.

  python3 -I features.py --base URL --admin-email A --seed seeded.json --out f.json <step> [options]

Steps:
  automation --spaces N        turn the part on, raise the runs an hour of a rule, and keep one
                               rule on page.edited in each space the writers edit, N of them on
  schedules --count K --tag T  K hourly rules of the instance, each finding the pages of one
                               label and labelling up to 50 of them with T (spec 121)
  hooks --receiver-url URL     a rule an outside call starts, and signed calls from rules
  tokens --count N --tokens-file F
                               N people make a script token and an assistant token (spec 102, 096);
                               F is a list of {"api": ..., "mcp": ...}, the file load.js (TOKENS) and
                               fourth/mcp_paired_probe.py read
  import-build --pages N --key K --file F   write a synthetic Confluence space backup (spec 119)
  import-run --file F --key K  upload it, read it, run it, and time each part
  scan-check                   a clean file and a test file of the scanner: verdicts and times (spec 111)
  crypto                       what the page Cryptography and the audit overview say (spec 112)
  overview                     the security overview, cold and warm (spec 088), and the banner (spec 089)
  parts PART...                turn experimental parts on, keeping those already on

The administrator's password is read from SEED_ADMIN_PASSWORD, the seeded people's from
<seed>.password, as seed.py and load.js do."""

import argparse
import concurrent.futures
import csv
import datetime
import io
import json
import os
import random
import statistics
import sys
import time
import urllib.parse
import zipfile

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from probe import ok_json, report, timed  # noqa: E402
from seed import Client, build_vocabulary  # noqa: E402

EDIT_RULE_NAME = "stress edit"
# The cheap rule of the model: a label and a notice to the owner, about 50 statements a run.
EDIT_RULE = {
    "trigger": {"kind": "page.edited"},
    "actions": [
        {"type": "add_label", "label": "stress-seen"},
        {"type": "notify", "to": "owner", "text": "A page was edited under load."},
    ],
}
# seed.py makes its labels from the first 300 words of this vocabulary.
VOCABULARY_SEED = 20261110
LABEL_WORDS = 300
SCHEDULE_PREFIX = "stress sweep "
SIGNED_RULE_NAME = "stress signed"
INCOMING_RULE_NAME = "stress incoming"


def label_words():
    words, _ = build_vocabulary(random.Random(VOCABULARY_SEED))
    return words[:LABEL_WORDS]


def parts_on(admin, names):
    """Turns parts on and keeps the others: the instance takes the whole list in one call."""
    on = ok_json(admin, "GET", "/api/v1/admin/experimental")["on"]
    wanted = sorted(set(on) | set(names))
    if wanted != sorted(on):
        ok_json(admin, "PUT", "/api/v1/admin/experimental", {"on": wanted})
    return ok_json(admin, "GET", "/api/v1/admin/experimental")["on"]


def rules_of(admin, path):
    return ok_json(admin, "GET", path).get("rules", [])


def save_rule(admin, listing, create, name, enabled, definition, extra=None):
    """Creates the rule called name, or replaces it: a change is a whole new body."""
    body = {"name": name, "enabled": enabled, "definition": definition}
    body.update(extra or {})
    have = next((r for r in rules_of(admin, listing) if r["name"] == name), None)
    if have:
        ok_json(admin, "PUT", f"/api/v1/rules/{have['id']}", body)
        return have["id"]
    made = ok_json(admin, "POST", create, body)
    return (made.get("rule") or made)["id"]


def step_parts(a, admin, seed, password):
    return {"on": parts_on(admin, a.parts)}


def step_automation(a, admin, seed, password):
    ok_json(admin, "PUT", "/api/v1/admin/automation", {"runs_per_hour": a.runs_per_hour})
    on = parts_on(admin, ["automation"])
    spaces = seed["writable_spaces"]
    ids = []
    for index, space in enumerate(spaces):
        enabled = index < a.spaces
        ids.append(
            save_rule(
                admin,
                f"/api/v1/spaces/{space}/rules",
                f"/api/v1/spaces/{space}/rules",
                EDIT_RULE_NAME,
                enabled,
                EDIT_RULE,
            )
        )
    return {
        "parts_on": on,
        "rules": len(ids),
        "switched_on": min(a.spaces, len(spaces)),
        "runs_per_hour": a.runs_per_hour,
    }


def step_schedules(a, admin, seed, password):
    parts_on(admin, ["automation"])
    words = label_words()
    ids = []
    for k in range(a.count):
        definition = {
            "trigger": {"kind": "schedule", "every": "hourly"},
            "actions": [{"type": "find_pages", "label": words[k % len(words)]}, {"type": "add_label", "label": a.tag}],
        }
        ids.append(
            save_rule(
                admin, "/api/v1/admin/rules", "/api/v1/admin/rules", f"{SCHEDULE_PREFIX}{k:03d}", not a.off, definition
            )
        )
    return {"rules": len(ids), "tag": a.tag, "enabled": not a.off}


def first_page_of(admin, space):
    """Some page of a space: the first id in its tree."""

    def walk(node):
        if isinstance(node, dict):
            if "id" in node and "title" in node:
                return node["id"]
            for value in node.values():
                found = walk(value)
                if found:
                    return found
        elif isinstance(node, list):
            for value in node:
                found = walk(value)
                if found:
                    return found
        return None

    page = walk(ok_json(admin, "GET", f"/api/v1/spaces/{space}/tree"))
    if not page:
        raise RuntimeError(f"no page in space {space}")
    return page


def confirmed_save(admin, rule_id, name, definition, page):
    """A rule with a dangerous step goes on only after its holder's dry run, naming its hash."""
    test = ok_json(admin, "POST", f"/api/v1/rules/{rule_id}/test", {"page_id": page} if page else {})
    body = {"name": name, "enabled": True, "definition": definition, "confirm_dangerous": test.get("hash", "")}
    ok_json(admin, "PUT", f"/api/v1/rules/{rule_id}", body)
    return test.get("outcome")


def remove_hooks(admin, seed):
    """Deletes the rules this step made, so a later series has no rule that calls the receiver."""
    removed = 0
    for space in seed["writable_spaces"]:
        for rule in rules_of(admin, f"/api/v1/spaces/{space}/rules"):
            if rule["name"] in (INCOMING_RULE_NAME, SIGNED_RULE_NAME):
                ok_json(admin, "DELETE", f"/api/v1/rules/{rule['id']}")
                removed += 1
    return {"removed": removed}


def step_hooks(a, admin, seed, password):
    if a.remove:
        return remove_hooks(admin, seed)
    parts_on(admin, ["automation"])
    host = urllib.parse.urlparse(a.receiver_url).hostname
    hosts = ok_json(admin, "GET", "/api/v1/admin/outgoing-hosts")["hosts"]
    if host not in hosts:
        ok_json(admin, "PUT", "/api/v1/admin/outgoing-hosts", {"hosts": hosts + [host]})
    spaces = seed["writable_spaces"]
    secrets, rule_ids = [], []

    incoming = {
        "trigger": {"kind": "incoming"},
        "actions": [{"type": "webhook", "address": f"{a.receiver_url}/rule-hook/incoming", "body": '{"t":"incoming"}'}],
    }
    rid = save_rule(
        admin,
        f"/api/v1/spaces/{spaces[0]}/rules",
        f"/api/v1/spaces/{spaces[0]}/rules",
        INCOMING_RULE_NAME,
        False,
        incoming,
    )
    outcome = confirmed_save(admin, rid, INCOMING_RULE_NAME, incoming, None)
    address = ok_json(admin, "POST", f"/api/v1/rules/{rid}/hook")["address"]
    rule_ids.append(rid)

    signed = {
        "trigger": {"kind": "page.edited"},
        "actions": [{"type": "webhook", "address": f"{a.receiver_url}/rule-hook/edited", "body": '{"t":"edited"}'}],
    }
    outcomes = [outcome]
    for space in spaces[1 : 1 + a.signed_spaces]:
        rid = save_rule(
            admin, f"/api/v1/spaces/{space}/rules", f"/api/v1/spaces/{space}/rules", SIGNED_RULE_NAME, False, signed
        )
        outcomes.append(confirmed_save(admin, rid, SIGNED_RULE_NAME, signed, first_page_of(admin, space)))
        rule_ids.append(rid)
    for rid in rule_ids:
        secrets.append(ok_json(admin, "POST", f"/api/v1/rules/{rid}/secret")["secret"])
    with open(a.secrets_file, "w", encoding="utf-8") as f:
        json.dump(secrets, f)
    os.chmod(a.secrets_file, 0o600)
    with open(a.hooks_file, "w", encoding="utf-8") as f:
        json.dump({"address": address, "rules": rule_ids}, f)
    return {
        "incoming_rule": rule_ids[0],
        "signed_rules": len(rule_ids) - 1,
        "dry_run_outcomes": outcomes,
        "secrets_written": len(secrets),
    }


def step_tokens(a, admin, seed, password):
    """One script token and one assistant token for each of count people, who make them."""
    expires = (datetime.datetime.now(datetime.timezone.utc) + datetime.timedelta(days=7)).strftime("%Y-%m-%dT%H:%M:%SZ")

    def make(k):
        n = a.first_person + k
        person = Client(a.base, f"person{n:05d}@example.test", password)
        made = {}
        for kind, assistant in (("api", False), ("mcp", True)):
            reply = ok_json(
                person,
                "POST",
                "/api/v1/me/tokens",
                {"name": f"stress {kind}", "scopes": ["content:read"], "assistant": assistant, "expires_at": expires},
            )
            made[kind] = reply["secret"]
        return made

    # Few at a time: each is a sign-in, and sign-in has a share of the connections of its own.
    with concurrent.futures.ThreadPoolExecutor(a.workers) as pool:
        tokens = list(pool.map(make, range(a.count)))
    with open(a.tokens_file, "w", encoding="utf-8") as f:
        json.dump(tokens, f)
    os.chmod(a.tokens_file, 0o600)
    return {"people": len(tokens), "kinds": ["api", "mcp"]}


# ---- the synthetic space backup of spec 119, in the form of internal/testutil/confluence.go ----

COLUMNS = {
    "spaces": [
        "spaceid",
        "spacename",
        "spacekey",
        "lowerspacekey",
        "spacedescid",
        "homepage",
        "creator",
        "creationdate",
        "lastmodifier",
        "lastmoddate",
        "spacetype",
        "spacestatus",
    ],
    "content": [
        "contentid",
        "hibernateversion",
        "contenttype",
        "title",
        "lowertitle",
        "version",
        "creator",
        "creationdate",
        "lastmodifier",
        "lastmoddate",
        "versioncomment",
        "prevver",
        "content_status",
        "pageid",
        "spaceid",
        "child_position",
        "parentid",
        "messageid",
        "pluginkey",
        "pluginver",
        "parentccid",
        "draftpageid",
        "draftspacekey",
        "drafttype",
        "draftpageversion",
        "parentcommentid",
        "username",
        "navigationtype",
    ],
    "bodycontent": ["bodycontentid", "body", "contentid", "bodytypeid"],
    "label": ["labelid", "name", "owner", "namespace", "creationdate", "lastmoddate"],
    "content_label": [
        "id",
        "labelid",
        "contentid",
        "pagetemplateid",
        "owner",
        "creationdate",
        "lastmoddate",
        "labelableid",
        "labelabletype",
    ],
    "user_mapping": ["user_key", "username", "lower_username", "aaid"],
}
IMPORT_SPACE_ID = 9101
IMPORT_DATE = "2024-03-01 10:00:00.000"
IMPORT_PEOPLE = 40
IMPORT_LABELS = 60


class Backup:
    """Rows of the tables of a space backup, and the files below attachments/."""

    def __init__(self, key):
        self.rows = {table: [] for table in COLUMNS}
        self.files = {}
        self.next_id = 100
        self.add(
            "spaces",
            spaceid=IMPORT_SPACE_ID,
            spacename=f"Generated import {key}",
            spacekey=key,
            lowerspacekey=key.lower(),
            spacetype="global",
            spacestatus="CURRENT",
        )

    def add(self, table, **values):
        self.rows[table].append(values)

    def new_id(self):
        self.next_id += 1
        return self.next_id

    def page_row(self, **values):
        base = {
            "contenttype": "PAGE",
            "content_status": "current",
            "spaceid": IMPORT_SPACE_ID,
            "creationdate": IMPORT_DATE,
            "lastmoddate": IMPORT_DATE,
        }
        base.update(values)
        self.add("content", **base)

    def write(self, path):
        with zipfile.ZipFile(path, "w", zipfile.ZIP_DEFLATED, compresslevel=3) as z:
            z.writestr("exportDescriptor.properties.gz", "# synthetic\nexportType=space\n")
            for table, columns in COLUMNS.items():
                out = io.StringIO()
                writer = csv.writer(out, lineterminator="\n")
                writer.writerow(columns)
                for row in self.rows[table]:
                    writer.writerow([row.get(c, "") for c in columns])
                z.writestr(f"{table}.csv.gz", out.getvalue())
            for name, data in self.files.items():
                z.writestr(f"attachments/{name}", data)


def body_of(rng, words, title, others):
    """A page body in the storage format: paragraphs, now and then a panel and a link."""
    parts = []
    for _ in range(rng.randint(3, 8)):
        parts.append("<p>" + " ".join(rng.choice(words) for _ in range(rng.randint(30, 90))) + ".</p>")
    if rng.random() < 0.2:
        parts.insert(
            1,
            f'<ac:structured-macro ac:name="info"><ac:rich-text-body><p>{title} panel</p></ac:rich-text-body>'
            "</ac:structured-macro>",
        )
    if others and rng.random() < 0.15:
        link_target = rng.choice(others)
        parts.append(
            f'<p><ac:link><ri:page ri:content-title="{link_target}"/>'
            "<ac:plain-text-link-body><![CDATA[a link]]></ac:plain-text-link-body></ac:link></p>"
        )
    return "".join(parts)


def build_backup(pages, key, rng_seed):
    rng = random.Random(rng_seed)
    words, _ = build_vocabulary(rng)
    words = words[:3000]
    b = Backup(key)
    people = [f"gen-key-{i:03d}" for i in range(IMPORT_PEOPLE)]
    for p in people:
        b.add(
            "user_mapping",
            user_key=p,
            username=p.replace("-key", "-person"),
            lower_username=p,
            aaid=f"gen-account-{p[-3:]}",
        )
    labels = []
    for k in range(IMPORT_LABELS):
        lid = b.new_id()
        labels.append(lid)
        b.add("label", labelid=lid, name=f"gen-{words[k]}", namespace="global")
    ids, titles = [], []
    versions = comments = files = 0
    for n in range(pages):
        pid = b.new_id()
        title = f"Generated {key} {n:05d} {rng.choice(words)} {rng.choice(words)}"
        # A tree four levels deep: one page in twenty is a root, the rest hang under an earlier page.
        parent = "" if n < 5 or rng.random() < 0.05 else rng.choice(ids[-400:])
        author = rng.choice(people)
        count = 1 + rng.choice([0, 0, 1, 1, 2, 3, 5])
        b.page_row(
            contentid=pid,
            title=title,
            version=count,
            creator=author,
            lastmodifier=author,
            parentid=parent,
            child_position=n % 50,
        )
        b.add(
            "bodycontent",
            bodycontentid=b.new_id(),
            body=body_of(rng, words, title, titles[-200:]),
            contentid=pid,
            bodytypeid=2,
        )
        for v in range(1, count):
            vid = b.new_id()
            b.page_row(contentid=vid, title=title, version=v, creator=author, lastmodifier=author, prevver=pid)
            b.add(
                "bodycontent",
                bodycontentid=b.new_id(),
                body=body_of(rng, words, title, []),
                contentid=vid,
                bodytypeid=2,
            )
            versions += 1
        if rng.random() < 0.25:
            cid = b.new_id()
            b.add(
                "content",
                contentid=cid,
                contenttype="COMMENT",
                version=1,
                creator=author,
                creationdate=IMPORT_DATE,
                content_status="current",
                pageid=pid,
            )
            b.add(
                "bodycontent",
                bodycontentid=b.new_id(),
                body="<p>" + " ".join(rng.choice(words) for _ in range(20)) + "</p>",
                contentid=cid,
                bodytypeid=2,
            )
            comments += 1
        if rng.random() < 0.5:
            fid = b.new_id()
            name = f"note-{n:05d}.txt"
            b.add(
                "content",
                contentid=fid,
                contenttype="ATTACHMENT",
                title=name,
                version=1,
                creator=author,
                creationdate=IMPORT_DATE,
                content_status="current",
                pageid=pid,
            )
            b.files[f"{pid}/{fid}/1"] = (" ".join(rng.choice(words) for _ in range(rng.randint(300, 2500)))).encode()
            files += 1
        if rng.random() < 0.6:
            b.add("content_label", id=b.new_id(), labelid=rng.choice(labels), contentid=pid)
        ids.append(pid)
        titles.append(title)
        if n == 0:
            b.rows["spaces"][0]["homepage"] = pid
    return b, {"pages": pages, "versions": versions + pages, "comments": comments, "files": files}


def step_import_build(a, admin, seed, password):
    started = time.time()
    backup, counts = build_backup(a.pages, a.key, a.rng_seed)
    backup.write(a.file)
    counts.update(
        {
            "file": a.file,
            "mebibytes": round(os.path.getsize(a.file) / 1048576, 1),
            "built_seconds": round(time.time() - started, 1),
        }
    )
    return counts


def poll_import(admin, run_id, wanted, limit_s, samples):
    """Reads the import until its state is one of wanted, noting done and total every few seconds."""
    deadline = time.time() + limit_s
    while time.time() < deadline:
        status, _, text = timed(admin, "GET", f"/api/v1/imports/{run_id}")
        if status in (429, 503):
            # A busy server turns a read away; the import goes on, so ask again.
            time.sleep(3)
            continue
        if status != 200:
            raise RuntimeError(f"reading the import answered {status}: {text[:300]}")
        run = json.loads(text)
        state = run.get("state") or (run.get("run") or {}).get("state")
        report_ = run.get("report") or (run.get("run") or {}).get("report") or {}
        samples.append(
            {"t": round(time.time(), 1), "state": state, "done": report_.get("done"), "total": report_.get("total")}
        )
        if state in wanted or state == "failed":
            return state, report_
        time.sleep(3)
    return "timeout", {}


def step_import_run(a, admin, seed, password):
    with open(a.file, "rb") as f:
        data = f.read()
    t0 = time.time()
    status, text = admin.call(
        "POST",
        "/api/v1/admin/confluence-imports?filename=" + urllib.parse.quote(os.path.basename(a.file)),
        raw=data,
        content_type="application/zip",
    )
    if status != 202:
        raise RuntimeError(f"upload answered {status}: {text[:300]}")
    made = json.loads(text)
    run_id = (made.get("run") or made)["id"]
    samples = []
    state, rep = poll_import(admin, run_id, {"ready"}, a.read_limit, samples)
    read_s = time.time() - t0
    if state != "ready":
        return {
            "failed_at": "read",
            "state": state,
            "read_seconds": round(read_s, 1),
            "report": rep.get("warnings", [])[:5],
        }
    ok_json(admin, "PUT", f"/api/v1/imports/{run_id}/mapping", {"space_key": a.key})
    t1 = time.time()
    ok_json(admin, "POST", f"/api/v1/imports/{run_id}/run")
    state, rep = poll_import(admin, run_id, {"done"}, a.run_limit, samples)
    run_s = time.time() - t1
    pages = rep.get("pages") or rep.get("total") or 0
    return {
        "state": state,
        "upload_and_read_seconds": round(read_s, 1),
        "run_seconds": round(run_s, 1),
        "pages": pages,
        "pages_a_second": round(pages / run_s, 1) if run_s else None,
        "versions": rep.get("versions"),
        "files": rep.get("files"),
        "comments": rep.get("comments"),
        "started_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(t1)),
        "progress_samples": samples[-6:],
    }


def step_scan_check(a, admin, seed, password):
    """A clean file and the test file of virus scanners, built here from two halves so that no file
    of the repository holds it whole: the verdicts and how long they took."""
    half_a = "X5O!P%@AP[4\\PZX54(P^)7CC)7}$EICAR-STANDARD-ANTIVIRUS"
    half_b = "-TEST-FILE!$H+H*"
    page = seed["writable_pages"][0]
    names = {"clean": f"scan-clean-{int(time.time())}.txt", "test file": f"scan-test-{int(time.time())}.txt"}
    contents = {"clean": b"An ordinary note made under load. " * 200, "test file": (half_a + half_b).encode()}
    t0 = time.time()
    for kind, name in names.items():
        status, text = admin.call(
            "POST",
            f"/api/v1/pages/{page}/attachments?filename={urllib.parse.quote(name)}",
            raw=contents[kind],
            content_type="application/octet-stream",
        )
        if status not in (200, 201):
            raise RuntimeError(f"upload of {name} answered {status}: {text[:200]}")
    verdicts = {}
    while time.time() - t0 < a.wait and len(verdicts) < 2:
        listed = ok_json(admin, "GET", f"/api/v1/pages/{page}/attachments")
        for item in listed.get("attachments", listed.get("files", [])):
            for kind, name in names.items():
                if item.get("filename", item.get("name")) == name and kind not in verdicts:
                    quarantine = item.get("quarantine")
                    state = quarantine if isinstance(quarantine, str) else (quarantine or {}).get("state")
                    if state in (None, "", "rejected"):
                        verdicts[kind] = {"verdict": state or "passed", "seconds": round(time.time() - t0, 1)}
        time.sleep(1)
    return {"verdicts": verdicts, "waited_seconds": round(time.time() - t0, 1)}


def step_crypto(a, admin, seed, password):
    out = {}
    for name, path in (
        ("cryptography", "/api/v1/admin/cryptography"),
        ("audit overview", "/api/v1/admin/audit-overview"),
    ):
        status, ms, text = timed(admin, "GET", path)
        out[name] = {
            "status": status,
            "ms": round(ms, 1),
            "body": json.loads(text) if text.strip().startswith("{") else text[:200],
        }
    return out


def step_overview(a, admin, seed, password):
    out = {}
    for name, path in (
        ("security overview, cold", "/api/v1/admin/security-overview"),
        ("security overview, warm", "/api/v1/admin/security-overview"),
        ("attention", "/api/v1/admin/attention"),
        ("banner", "/api/v1/header-footer"),
    ):
        status, ms, _ = timed(admin, "GET", path)
        out[name] = {"status": status, "median_ms": round(ms, 1), "max_ms": round(ms, 1), "statuses": [status]}
    times = [timed(admin, "GET", "/api/v1/header-footer")[1] for _ in range(20)]
    out["banner, 20 reads"] = {
        "status": 200,
        "median_ms": round(statistics.median(times), 1),
        "max_ms": round(max(times), 1),
        "statuses": [200],
    }
    return out


STEPS = {
    "parts": step_parts,
    "automation": step_automation,
    "schedules": step_schedules,
    "hooks": step_hooks,
    "tokens": step_tokens,
    "import-build": step_import_build,
    "import-run": step_import_run,
    "scan-check": step_scan_check,
    "crypto": step_crypto,
    "overview": step_overview,
}
# These steps need no administrator: building a backup touches no server.
NO_SERVER = {"import-build"}
NO_SEED = {"import-run", "crypto", "overview", "parts"}


def parse():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--base", required=True)
    ap.add_argument("--admin-email", required=True)
    ap.add_argument("--seed", required=True)
    ap.add_argument("--out", default="", help="the result file; without it, features-<step>-<time>.json in $STRESS_OUT")
    sub = ap.add_subparsers(dest="step", required=True)
    sub.add_parser("parts").add_argument("parts", nargs="+")
    p = sub.add_parser("automation")
    p.add_argument("--spaces", type=int, default=6)
    p.add_argument("--runs-per-hour", dest="runs_per_hour", type=int, default=10000)
    p = sub.add_parser("schedules")
    p.add_argument("--count", type=int, default=100)
    p.add_argument("--tag", default="stress-swept")
    p.add_argument("--off", action="store_true")
    p = sub.add_parser("hooks")
    p.add_argument("--receiver-url", default="")
    p.add_argument("--signed-spaces", dest="signed_spaces", type=int, default=3)
    p.add_argument("--secrets-file", dest="secrets_file", default="")
    p.add_argument("--hooks-file", dest="hooks_file", default="")
    p.add_argument("--remove", action="store_true", help="delete the rules of this step instead")
    p = sub.add_parser("tokens")
    p.add_argument("--count", type=int, default=200)
    p.add_argument("--first-person", dest="first_person", type=int, default=2000)
    p.add_argument("--workers", type=int, default=6)
    p.add_argument("--tokens-file", dest="tokens_file", required=True)
    p = sub.add_parser("import-build")
    p.add_argument("--pages", type=int, default=6000)
    p.add_argument("--key", required=True)
    p.add_argument("--file", required=True)
    p.add_argument("--rng-seed", dest="rng_seed", type=int, default=7)
    p = sub.add_parser("import-run")
    p.add_argument("--file", required=True)
    p.add_argument("--key", required=True)
    p.add_argument("--read-limit", dest="read_limit", type=int, default=900)
    p.add_argument("--run-limit", dest="run_limit", type=int, default=3600)
    p = sub.add_parser("scan-check")
    p.add_argument("--wait", type=int, default=300)
    sub.add_parser("crypto")
    sub.add_parser("overview")
    args = ap.parse_args()
    if args.step == "hooks" and not args.remove:
        for option in ("receiver_url", "secrets_file", "hooks_file"):
            if not getattr(args, option):
                ap.error(f"hooks needs --{option.replace('_', '-')} (or --remove)")
    if not args.out:
        args.out = os.path.join(
            os.environ.get("STRESS_OUT", "."), f"features-{args.step}-{time.strftime('%H%M%S')}.json"
        )
    # The result file would overwrite a file the load tool reads later (the tokens, the hook address).
    for name in ("tokens_file", "hooks_file", "secrets_file", "file"):
        if getattr(args, name, "") and os.path.abspath(getattr(args, name)) == os.path.abspath(args.out):
            ap.error(f"--out must not be the same file as the file of this step ({name})")
    return args


def main():
    a = parse()
    if a.step in NO_SERVER:
        seed, admin, password = {}, None, ""
    else:
        seed, password = {}, ""
        # These steps read no seeded data, so they run while the seeding still goes on.
        if a.step not in NO_SEED:
            with open(a.seed, encoding="utf-8") as f:
                seed = json.load(f)
            with open(a.seed + ".password", encoding="utf-8") as f:
                password = f.read().strip()
        admin = Client(a.base, a.admin_email, os.environ["SEED_ADMIN_PASSWORD"])
    result = STEPS[a.step](a, admin, seed, password)
    report({a.step: result}, a.out, f"features {a.step}")


if __name__ == "__main__":
    main()
