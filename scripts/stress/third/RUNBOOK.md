# Stress test 3: the runbook for one hour

Written for: the operator who runs the test, and the product owner, who resets the database machine on Proxmox and watches. It fills `docs/reports/2026-11-15-stress-test-3.md`.

The hour answers, in this order of value:

1. **G2** of spec 068: B3 and B5 on the server, with the events through PostgreSQL, and the drain of NATS.
2. **G3** of spec 068: a hard reset of the database machine under load, after which L1 to L4 of spec 068 hold and every publish the load tool saw acknowledged has its event handled by every consumer.
3. **Beta L1**: 50 people active, under 1% busy for reading and saving, page p95 at most 300 ms, publish p95 at most 500 ms, no wrong answer.
4. **Beta L2**: 200 people active, nothing lost or wrong, recovery by itself.
5. The waves since the last test: the feed and quick search (PF), "for you" for a watcher of every page (DC1, 500 ms), document control reads, publishing runs (50 pages a second), guided template sets.
6. Events counted by type during every series, for the decision on NATS.

Everything that needs no restart comes first; the hard reset comes last.

## Machines and who does what

The layout of the earlier tests: an **app machine** (Diffluence and PostgreSQL 16 by Compose, `~/Diffluence`) and a **load machine** (k6), both virtual machines on the test server under Proxmox. In this layout the database machine of G3 is the app machine. If PostgreSQL runs on a machine of its own by then, that machine is the one to reset, and `measure.sh` and `g3-check.sh` run there with `STRESS_PSQL` set to its psql.

| Who | Does |
|---|---|
| The operator | Every command below, over SSH from a workstation |
| The product owner | Before the hour: reads the VM's disk cache setting. At 0:46: the Proxmox reset. Throughout: watches the host and calls out anything odd (the first test saw the host stop by itself four times) |

### Environment variables

Values never go into a file of the repository, and the product owner's Proxmox password is typed by the product owner alone, never passed on.

| Where | Variable | What it holds |
|---|---|---|
| Workstation | `STRESS_APP_SSH`, `STRESS_LOAD_SSH` | The SSH destinations of the two machines, as the operator's SSH configuration names them |
| Load machine | `STRESS_BASE_URL` | The app's public address, a host name (passkeys need one) |
| Load machine | `STRESS_ADMIN_EMAIL`, `SEED_ADMIN_PASSWORD` | The administrator who seeded the data, as `seed.py` used them |
| Load machine | `STRESS_SEED` | The path of `seeded.json`; the seeded people's password is in `seeded.json.password` beside it |
| Load machine | `STRESS_MEMBER_EMAIL` | The member of the feed measurements: `measure.sh preflight` names the seeded person in the most groups |
| Load machine | `STRESS_HOOK_PORT`, `STRESS_HOOK_URL` | The port of `receiver.py`, and the address the app machine reaches it at: `http://<load machine's host name>:<port>/hook` |
| Both | `STRESS_OUT` | The folder for everything the hour writes, such as `~/stress3` |
| App machine, `~/Diffluence/.env` | `DIFFLUENCE_OUTWARD_ALLOW_PRIVATE=true` | Lets the witness webhook post over plain http to the load machine. **Test machine only** |

The app machine must resolve the load machine's host name: put it in its `/etc/hosts`, as the README says for the app's name.

### Files

The scripts of this test are on the branch `stress-3-prep`, not on `main`. Copy `scripts/stress` of that branch to `~/stress` on both machines before the hour (`scp -r scripts/stress "$STRESS_APP_SSH":` and the same for the load machine). The app itself is built from `main` at `950b50f`; the branch changes only these scripts.

| File | Runs on | Does |
|---|---|---|
| `third/measure.sh` | app | Marks moments, counts events by type, lag, queue state, costliest statements, document control, the long transaction |
| `third/g3-check.sh` | app | The checks after the reset: `events check`, `events status`, `ledger.sql`, `audit verify` |
| `third/probe.py` | load | The witness webhook, the experimental parts, and the single-person measurements of the waves |
| `third/receiver.py` | load | Answers the witness webhook and keeps its own ledger of what arrived |
| `third/acks.py` | load | Turns the k6 console output of the G3 run into `acks.csv` |
| `load.js` | load | Now with `EVENTS_RATE` (an event writer beside any scenario), `SCENARIO=events` (the writer alone), `ACKS=1` and `LABEL` |
| `monitor.sh`, `break.sh`, `summarise.py` | as before | `monitor.sh` now also samples the event gauges; `summarise.py` prints the busy share per route of L1 |

Python runs with `-I` everywhere. Below, `M` stands for `bash ~/stress/third/measure.sh` on the app machine, `P` for `python3 -I ~/stress/third/probe.py --base "$STRESS_BASE_URL" --admin-email "$STRESS_ADMIN_EMAIL" --seed "$STRESS_SEED"` on the load machine, and `K` for `k6 run --quiet -e BASE_URL="$STRESS_BASE_URL" -e SEED="$STRESS_SEED"` run inside `$STRESS_OUT` on the load machine, ending in `~/stress/load.js`. Every output goes through `| tee "$STRESS_OUT/<name>.txt"`.

## Before the hour (no server time)

- The product owner opens the Proxmox web interface, notes the **VMID** of the app machine, and reads Hardware, Hard Disk, **Cache** (for example "Default (No cache)" or "Write back"). A VM reset loses what the guest held in memory; with a write-back cache on the host, what the guest had synced may still sit in the host's memory, which survives a VM reset. So a VM reset is a guest crash, not a power cut, and the report says which cache was set.
- The operator checks both SSH connections, `k6 version` on the load machine, the free disk on the app machine (at least 10 GB), and that `seeded.json` and its password file are on the load machine.
- On the app machine: `cp ~/stress/compose.stress.yaml ~/Diffluence/compose.override.yaml` and add `DIFFLUENCE_OUTWARD_ALLOW_PRIVATE=true` to `~/Diffluence/.env`.

## The hour

Times are minutes from the start. "Mark x" is `M mark x`; the marks are the windows of every count.

| Time | Who | What | Keep |
|---|---|---|---|
| **0:00** | operator, app | `cd ~/Diffluence && git fetch -q origin && git checkout -q 950b50f && git log --oneline -1` | `upgrade.txt` |
| 0:01 | operator, app | `sudo docker compose build diffluence backup` (about 4 to 5 minutes) | `upgrade.txt` |
| 0:06 | operator, app | `sudo docker compose run --rm --entrypoint diffluence backup migrate --without-backup`: migrations 0049 to 0069. A backup of this data would take longer than the hour allows, and the first upgrade under the backup rule was the second test's; the override is written to the audit log | `upgrade.txt` |
| 0:07 | operator, app | `sudo docker compose up -d --wait postgres diffluence`: the backup service stays off, so no backup weighs on the measurements. **Mark `upgraded`**: the old node stops now, and the switch must wait five minutes for it | `upgrade.txt` |
| 0:07 | operator, app | `M preflight`, then `M analyze` (78 s in the second test); then `nohup bash ~/stress/monitor.sh "$STRESS_OUT/monitor" >/dev/null 2>&1 &` | `preflight.txt` |
| 0:09 | operator, load | `nohup python3 -I ~/stress/third/receiver.py "$STRESS_HOOK_PORT" "$STRESS_OUT/received.csv" > "$STRESS_OUT/receiver.log" 2>&1 &`, then `P --out "$STRESS_OUT/witness.json" witness --hook-url "$STRESS_HOOK_URL"`; write down the witness id it prints | `witness.json` |
| 0:10 | operator | **Mark `nats-smoke`**. `K -e SCENARIO=level -e VUS=20 -e HOLD=1m -e LABEL=smoke`. Meanwhile `M queue`: the witness is enabled and `received.csv` grows. **Mark `nats-end`** | `summary-smoke.json` |
| 0:12 | operator, app | `M diffluence events switch postgres`; `M diffluence events status`. Refused while the old node was seen in the last five minutes: try again every 30 s. **Mark `switched`** | `switch.txt` |
| 0:12 | operator, app | `M statements reset` (discard the output: it holds the upgrade). **Mark `l1-start`** | |
| **0:13** | operator, load | **L1**: `K -e SCENARIO=level -e VUS=50 -e HOLD=4m` | `summary-level50.json` |
| 0:17 | operator, app | **Mark `l1-end`**. `M statements reset`, `M queue` | `statements-l1.txt`, `queue-l1.txt` |
| **0:17** | operator, load | **L2**: `K -e SCENARIO=level -e VUS=200 -e HOLD=4m` | `summary-level200.json` |
| 0:21 | operator, app | **Mark `l2-end`**. Recovery minute: watch `curl -s -o /dev/null -w '%{http_code}\n' http://127.0.0.1:8080/readyz` turn 200 and stay; `M queue` until nothing is behind; `M diffluence events check`; `M statements reset` | `statements-l2.txt`, `queue-l2.txt` |
| 0:22 | operator, app | `M events nats-smoke nats-end`, `M events l1-start l1-end`, `M events l1-end l2-end`, `M lag l1-start l1-end`, `M lag l1-end l2-end`, `M diffluence events status` (the drain) | `events-*.txt`, `lag-*.txt` |
| **0:23** | operator, load | **B3, 5 a second**: mark `b3-5`; `K -e SCENARIO=level -e VUS=50 -e EVENTS_RATE=5 -e HOLD=3m` | `summary-level50-ev5.json` |
| **0:26** | operator, load | **B3, 20 a second**: mark `b3-20`; `K -e SCENARIO=level -e VUS=50 -e EVENTS_RATE=20 -e HOLD=3m`. Mark `b3-end`; `M statements reset` | `summary-level50-ev20.json`, `statements-b3.txt` |
| 0:29 | operator | `M lag b3-5 b3-20`, `M lag b3-20 b3-end`, `M events b3-5 b3-end` | `lag-b3*.txt` |
| **0:29** | operator | **B5 and the waves**, 13 minutes. Mark `b5-start`. App: `nohup bash ~/stress/third/measure.sh hold-open 780 > "$STRESS_OUT/hold-open.txt" 2>&1 &`; `M queue`. Load: `nohup k6 run --quiet -e BASE_URL="$STRESS_BASE_URL" -e SEED="$STRESS_SEED" -e SCENARIO=events -e EVENTS_RATE=20 -e HOLD=13m ~/stress/load.js > "$STRESS_OUT/k6-b5.txt" 2>&1 &`, the four times the model of spec 068 as the background of every probe below | `queue-b5-start.txt` |
| 0:30 | operator | Load: `P --out "$STRESS_OUT/experimental.json" experimental publishing guided_templates`. App: `M control` (a tenth of the pages under document control, as on the dump) | `control.txt` |
| 0:31 | operator, load | `P --out "$STRESS_OUT/feed.json" feed --member-email "$STRESS_MEMBER_EMAIL"`, then `P --out "$STRESS_OUT/control.json" control --member-email "$STRESS_MEMBER_EMAIL"` | `feed.json`, `control.json` |
| 0:33 | operator, load | `P --out "$STRESS_OUT/release.json" release --space-key S0000 --wait 360`: S0000 is the largest space; it is paired with a new published space and released whole | `release.json` |
| 0:39 | operator, load | `P --out "$STRESS_OUT/sets.json" sets --space-key S0010` | `sets.json` |
| 0:42 | operator, app | The open transaction ends by itself at about 0:42. `M queue` just before and one minute after (dead rows of `outbox_events`, and whether autovacuum caught up). **Mark `b5-end`**; `M events b5-start b5-end`, `M lag b5-start b5-end`, `M statements reset` | `queue-b5-*.txt` |
| 0:43 | operator, app | **G3 ready**: `M diffluence events check` must hold (if not: stop, the breach is the finding). `M queue`: the witness is enabled, nothing is behind. **Mark `g3-start`** | `g3-before.txt` |
| **0:43** | operator, load | **G3 load**, 8 minutes: `K -e SCENARIO=level -e VUS=50 -e EVENTS_RATE=20 -e ACKS=1 -e HOLD=8m -e LABEL=g3 --console-output="$STRESS_OUT/g3-console.log"` | `summary-g3.json` |
| 0:44 | operator, app | `bash ~/stress/break.sh pg-restart` (B5: a PostgreSQL restart under load) | `pg-restart.txt` |
| **0:46** | **product owner** | **The reset, on the operator's word.** In Proxmox: the app machine, the arrow beside **Shutdown** at the top right, **Reset**, then **Yes**. Not Reboot (a clean restart) and not Stop. On the host's shell the same is `qm reset <VMID>`. Say the time aloud; the operator writes it down | the time |
| 0:46 to 0:49 | product owner | Watches the VM's Console tab until the login prompt and says so. If it has not started within 3 minutes: **Start**, and say so | |
| 0:49 | operator, app | Back in: `cd ~/Diffluence && sudo docker compose ps`, wait for `/readyz` 200, then `nohup bash ~/stress/monitor.sh "$STRESS_OUT/monitor-after" >/dev/null 2>&1 &` (a new name: a start writes its files anew). `sudo docker compose logs --since 10m postgres | tail -30` shows the crash recovery | `after-reset.txt` |
| 0:51 | operator, load | The G3 run ends. `python3 -I ~/stress/third/acks.py "$STRESS_OUT/g3-console.log" "$STRESS_OUT/acks.csv"`, then copy `acks.csv` to the app machine's `$STRESS_OUT` | `acks.csv` |
| 0:52 | operator, app | **Mark `g3-end`**. `bash ~/stress/third/g3-check.sh "$STRESS_OUT/acks.csv" g3-start <witness id>`: it waits up to 3 minutes for the consumers, then every row must read "holds" | `g3-check.txt` |
| 0:56 | operator | `M events g3-start g3-end`, `M lag g3-start g3-end`, `M statements`, `M diffluence events status`; stop `monitor.sh` and `receiver.py`; `wc -l received.csv`; copy both `$STRESS_OUT` folders to the workstation | everything |
| **1:00** | | End. Leave the machines as they are | |

### What is measured where

| Question | Series | Read from |
|---|---|---|
| G2, B3 | L1 (no extra events), B3 at 5 and at 20 a second, all at 50 people | the page p95 of each summary side by side; `lag-*.txt`; the gauges in `monitor.events`; the queue's share in `statements-*.txt` |
| G2, B5 | the open transaction of 0:29 to 0:42 with 20 events a second; the PostgreSQL restart at 0:44 | `queue-b5-*.txt` (dead rows, oldest transaction), `lag-b5*`, the G3 checks |
| G2, the drain | after the switch | `events status` at 0:22 and 0:56 |
| G3 | 0:43 to 0:56 | `g3-check.txt`; `received.csv` as a second ledger outside the database |
| L1, L2 | 0:13 and 0:17 | `python3 -I ~/stress/summarise.py summary-level50.json` and `...200.json`: the busy share of page, draft and publish, p95, checks |
| Waves | 0:31 to 0:42 | `feed.json`, `control.json`, `release.json`, `sets.json` |
| Events by type | every window | `events-*.txt` |

## Stop rules

Stopping a series means: stop k6 (Ctrl-C, or `pkill k6`), keep every file, mark the moment, and write down why. Nothing is rolled back, dropped or restored during the hour or after it until the report is written.

- **A breach.** `diffluence events check` or `g3-check.sh` reports a breach, or `audit verify` fails: stop all load at once. Run nothing more that writes. Mark `stopped`, run `M queue` and `M events <last mark> stopped`, and copy everything. The breach is the result of the hour.
- **Wrong answers.** More than 1% of checks fail in a summary for a reason other than 503 (a 5xx, a 404 on a page readers may see): stop that series, keep the summary, go on with the next series only if `/readyz` is 200. After `M control` at 0:30, about 2% of the seeded pages are hidden from readers (never approved or withdrawn), so the G3 run's "page answered" check fails for about 2% of page reads with 404: that is the rule of spec 064 working, not a wrong answer.
- **The upgrade.** If the app is not ready at 0:12: read `docker compose logs diffluence` and the migration's output; at 0:15 without a ready app, stop the hour: there is nothing to measure.
- **The switch.** Refused after 0:15: run L1 and L2 on NATS, switch after L2, and give B3 the time of the waves.
- **No recovery.** After any series, `/readyz` not 200 within 3 minutes (6 minutes after the reset): stop, keep `docker compose logs` of both services and `monitor.*`.
- **Disk.** Less than 5 GB free on the app machine (`df -h /var/lib/docker`): stop the load.
- **The host.** The product owner sees the host itself stop or hang: note the time. When it is back, run `g3-check.sh` from `g3-start` or the last mark anyway: an unplanned hard stop is also a G3 result.
- **The witness switched off** (`M queue` shows it disabled): the receiver did not answer. Restart `receiver.py`, run the `witness` step again, use its new id from then on, and say in the report from when L4 was witnessed.

### When time runs short

G3 starts no later than 0:46. Cut, in this order: the sets (0:39), the release (0:33), the control and feed probes (0:31), B3 at 5 a second. Never cut L1, B3 at 20 a second or G3. If the release run is still going at its `--wait`, `release.json` records how far it got; the run finishes in the worker, and its view (`GET /api/v1/spaces/<id>/releases/<run>`) gives its times afterwards.

## After the hour

- Copy both `$STRESS_OUT` folders off the machines, and fill the report from them. The marks file names every window.
- `summarise.py` on each summary; `measure.sh` outputs go into the tables as they are.
- The machines stay as they are until the report is written. Rolling back to a snapshot is the product owner's decision, after that.
