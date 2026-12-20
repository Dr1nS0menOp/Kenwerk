# Stress test 3: the runbook

Written for: the operator who runs the test. It fills `docs/reports/2026-12-14-stress-test-3.md`, which holds the plan, every budget, and after the run the numbers.

The measured window answers, in this order of value:

1. **G2** of spec 068: B3 and B5 on the server, with the events through PostgreSQL, and the drain of NATS.
2. **G3** of spec 068: a hard reset of the database machine under load, after which L1 to L4 of spec 068 hold, every publish the load tool saw acknowledged has its event handled by every consumer, and nothing a rule or the scanner held is lost.
3. **Beta L1** (50 people) and **L2** (200 people), with every landed feature installed and on, rules idle.
4. **The features that landed since the second test**, each at four times its model of 5,000 people (the F series below): automation, signed calls, scheduled rules, a large Confluence import, the virus scanner, tokens and `/mcp`, editing together, and the post-quantum signatures; then all of them at once.
5. The waves of the second test: the feed and quick search (PF, DC1), document control reads, publishing runs, guided template sets.
6. Events counted by type during every series, for the decision on NATS.

Everything that needs no restart comes first; the hard reset comes last. The window is about two hours; the setup before it takes the time it takes and is not measured.

## Machines and who does what

An **app machine** (Kenwerk and PostgreSQL 16 by Compose, `~/Kenwerk`; 8 vCPUs, 32 GB) and a **load machine** (k6, Node, Python; 4 vCPUs, 8 GB), both virtual machines on the test server under Proxmox. The database machine of G3 is the app machine. One operator does everything over SSH, including the reset (`qm reset <VMID>` on the host). No other machine of the host may run anything heavy during the window: the host's CPUs are shared.

### Environment variables

Values never go into a file of the repository.

| Where | Variable | What it holds |
|---|---|---|
| Load machine | `STRESS_BASE_URL` | The app's public address, a host name (passkeys need one) and exactly the `KENWERK_PUBLIC_URL` of the app: the check of the origin compares them |
| Load machine | `STRESS_ADMIN_EMAIL`, `SEED_ADMIN_PASSWORD` | The administrator who seeded the data |
| Load machine | `STRESS_SEED` | The path of `seeded.json`; the seeded people's password is in `seeded.json.password` beside it |
| Load machine | `STRESS_MEMBER_EMAIL` | The member of the feed measurements: `measure.sh preflight` names the seeded person in the most groups |
| Load machine | `STRESS_HOOK_PORT`, `STRESS_HOOK_URL` | The port of `receiver.py`, and the address the app machine reaches it at: `http://<load machine's host name>:<port>/hook` |
| Both | `STRESS_OUT` | The folder for everything the window writes, such as `~/stress3` |
| App machine, `~/Kenwerk/.env` | `KENWERK_OUTWARD_ALLOW_PRIVATE=true` | Lets the witness webhook and the signed calls of rules go over plain http to the load machine. **Test machine only** |
| App machine, `~/Kenwerk/.env` | `KENWERK_COLLAB_URL`, `KENWERK_COLLAB_TOKEN` | The editing service (`docker compose --profile collab`) |
| App machine, `~/Kenwerk/.env` | `KENWERK_VIRUS_SCANNER_URL=clamd://clamd:3310` | The scanner (`docker compose --profile scanner`) |

Each machine resolves the other's host name through its `/etc/hosts`.

### Files

The scripts of this test came onto `main` with wave ST4P, for stress test 4, which uses them as its base (`../fourth/README.md`). Copy `scripts/stress` to `~/stress` on both machines, and `scripts/browser-work/routes.mjs` to `~/browser-work/routes.mjs`, which `load.js` imports. The app is built from `main` at the sha the report names.

Stress test 3 ran with the load model of its day. Since wave BW0 `load.js` asks for what the web app asks for by default; to lay a run beside the numbers of `docs/reports/2026-12-14-stress-test-3.md`, add `-e MODEL=legacy` to `K` below. Stress test 4 chooses its own model (spec 122).

| File | Runs on | Does |
|---|---|---|
| `third/measure.sh` | app | Marks moments, counts events by type, lag, queue state, costliest statements, document control, the long transaction; `features` (runs of rules, jobs, scanner, imports, checkpoints) and `nudge-schedules` |
| `third/g3-check.sh` | app | The checks after the reset: `events check`, `events status`, `ledger.sql`, `features-check.sql`, `audit verify` with its time |
| `third/probe.py` | load | The witness webhook, the experimental parts, and the single-person measurements of the waves |
| `third/features.py` | load | Set-up and single-person steps of the F series: rules, hooks, tokens, the synthetic import, the scanner check, cryptography, overview |
| `third/receiver.py` | load | Answers the witness webhook, and checks the signature of every signed call of a rule |
| `third/collab-load.mjs` | load | Many people typing together in shared drafts (Node, `@hocuspocus/provider`, `yjs`) |
| `third/acks.py` | load | Turns the k6 console output of the G3 run into `acks.csv` |
| `load.js` | load | `EVENTS_RATE`, `ACKS`, `LABEL`; for stress test 3 also `TOKEN_VUS`, `HOOK_RATE`, `UPLOAD_RATE`, `BANNER`, `KIND_TASK`, `LOGIN_SPREAD` (stress test 3 ran with 20 seconds: 50 people signing in at the same second made the app turn some away with 503 in a dry run, and nobody signs in like that. Since wave ST4P the default is 0, so that short runs such as `scripts/browser-work/measure.sh --smoke` sign in at once: give every `K` below that does not name its own `LOGIN_SPREAD` the extra `-e LOGIN_SPREAD=20`) |
| `monitor.sh`, `break.sh`, `summarise.py` | as before | `monitor.sh` also samples the event gauges, the jobs, the scanner's queue and the runs of rules |

Python runs with `-I` everywhere. Below, `M` stands for `bash ~/stress/third/measure.sh` on the app machine, `P` for `python3 -I ~/stress/third/probe.py --base "$STRESS_BASE_URL" --admin-email "$STRESS_ADMIN_EMAIL" --seed "$STRESS_SEED"`, `F` for the same with `features.py`, and `K` for `k6 run --quiet -e BASE_URL="$STRESS_BASE_URL" -e SEED="$STRESS_SEED" -e BANNER=1 -e KIND_TASK=1` run inside `$STRESS_OUT`, ending in `~/stress/load.js`. `F` writes its result to `$STRESS_OUT/features-<step>-<time>.json` unless `--out` names a file (it must not be a file the step itself writes, such as the tokens). Every output goes through `| tee "$STRESS_OUT/<name>.txt"`.

## Setup (before the window, no go needed)

There is no upgrade step: since the rename (spec 095, D3) an installation from before starts fresh, so the instance is installed at the build's sha and seeded again.

1. App machine: `bash app-vm.sh <public url> <sha>` with `compose.stress.yaml` beside it; then the extra `.env` lines above and `docker compose --profile collab --profile scanner up -d`. Create the administrator with `kenwerk user create-admin`.
2. Load machine: `seed.py` with the stress override of the limits per person in place (the override is for seeding and set-up only, see 6).
3. Switch on the parts the features need: `P experimental automation header_footer security_overview virus_scanner`. Seed first, then turn `virus_scanner` on: a file stored before it is on is never scanned. Wait until the signature switch (`audit.signing_switched`) and the re-sealing of files (`storage.cascade_all`) have finished, and the text pass has ended: they are one-time work and must not fall inside the window. `F crypto` shows them.
4. Files: `F --out "$STRESS_OUT/tokens-step.json" tokens --count 200 --tokens-file "$STRESS_OUT/tokens.json"`; `F --out "$STRESS_OUT/build1.json" import-build --pages 6000 --key IMP01 --file "$STRESS_OUT/imp01.zip"` and again for `IMP02` (`--rng-seed 8`) and `IMP03` (`--rng-seed 9`, only `--pages 3000`: it runs inside the 8 minutes of F8); `npm install --no-save --no-audit @hocuspocus/provider@4.9.0 yjs@13.6.33` next to `collab-load.mjs`.
5. Dry runs of every step on a small scale, with fresh keys (`IMPD1`), so each command of the window is known to work. Rules are created disabled; `F automation --spaces 0` leaves them off.
6. Take away the stress override of `KENWERK_SESSION_REQUESTS_PER_MINUTE` and `KENWERK_HEAVY_REQUESTS_PER_MINUTE` from `compose.override.yaml` and restart: the window runs with the limits per person that a real installation has (spec 110), and the report counts the 429 answers.
7. `M preflight`, `M analyze`, then a snapshot of both machines.
8. Wait for the go. The go is given by the person who pauses the other builders on the host.

## The window

Times are minutes from the go. "Mark x" is `M mark x`; the marks are the windows of every count. Between series the operator waits for the previous k6 run to end and for `/readyz` to be 200.

| Time | Who | What | Keep |
|---|---|---|---|
| **0:00** | app | `M mark window-start`; `nohup bash ~/stress/monitor.sh "$STRESS_OUT/monitor" >/dev/null 2>&1 &`; `M kenwerk events status`; `M features window-start window-start >/dev/null`; `M statements reset`. Load: `nohup python3 -I ~/stress/third/receiver.py "$STRESS_HOOK_PORT" "$STRESS_OUT/received.csv" "$STRESS_OUT/rule-secrets.json" "$STRESS_OUT/rule-calls.csv" > "$STRESS_OUT/receiver.log" 2>&1 &`; `P --out "$STRESS_OUT/witness.json" witness --hook-url "$STRESS_HOOK_URL"`; write down the witness id. `F --out "$STRESS_OUT/crypto-start.json" crypto` | `witness.json`, `crypto-start.json` |
| 0:02 | both | **Mark `nats-smoke`**. `K -e SCENARIO=level -e VUS=20 -e LOGIN_SPREAD=5 -e HOLD=1m -e LABEL=smoke`. App: `M queue`. **Mark `nats-end`** | `summary-smoke.json` |
| 0:04 | app | `M kenwerk events switch postgres`; `M kenwerk events status`. **Mark `switched`** | `switch.txt` |
| 0:05 | app | `M statements reset`. **Mark `l1-start`** | |
| **0:05** | load | **L1**: `K -e SCENARIO=level -e VUS=50 -e HOLD=4m` | `summary-level50.json` |
| 0:09 | app | **Mark `l1-end`**; `M statements reset`, `M queue` | `statements-l1.txt`, `queue-l1.txt` |
| **0:09** | load | **L2**: `K -e SCENARIO=level -e VUS=200 -e LOGIN_SPREAD=30 -e HOLD=4m` | `summary-level200.json` |
| 0:13 | app | **Mark `l2-end`**. Recovery minute: `/readyz` turns 200 and stays; `M queue` until nothing is behind; `M kenwerk events check`; `M statements reset` | `statements-l2.txt`, `queue-l2.txt` |
| 0:14 | app | `M events nats-smoke nats-end`, `M events l1-start l1-end`, `M events l1-end l2-end`, `M lag l1-start l1-end`, `M lag l1-end l2-end`, `M kenwerk events status` (the drain) | `events-*.txt`, `lag-*.txt` |
| **0:15** | load | **B3, 5 a second**: mark `b3-5`; `K -e SCENARIO=level -e VUS=50 -e EVENTS_RATE=5 -e HOLD=3m` | `summary-level50-ev5.json` |
| **0:18** | load | **B3, 20 a second**: mark `b3-20`; `K -e SCENARIO=level -e VUS=50 -e EVENTS_RATE=20 -e HOLD=3m`. Mark `b3-end`; `M statements reset` | `summary-level50-ev20.json`, `statements-b3.txt` |
| 0:21 | app | `M lag b3-5 b3-20`, `M lag b3-20 b3-end`, `M events b3-5 b3-end` | `lag-b3*.txt` |
| **0:22** | both | **F1, automation on edits** (4 runs a second, then 20). Mark `f1-start`. `F --out "$STRESS_OUT/f1-rules.json" automation --spaces 6`; `K -e SCENARIO=level -e VUS=50 -e EVENTS_RATE=20 -e HOLD=3m -e LABEL=f1`. Mark `f1-4`. `F --out "$STRESS_OUT/f1b-rules.json" automation --spaces 30`; `K ... -e HOLD=2m -e LABEL=f1b`. Mark `f1-end`. `F automation --spaces 0` (rules off). `M features f1-start f1-4`, `M features f1-4 f1-end`, `M lag f1-start f1-4`, `M lag f1-4 f1-end`, `M events f1-start f1-end` | `summary-f1.json`, `summary-f1b.json`, `features-f1*.txt` |
| **0:29** | both | **F2, signed calls and the incoming address.** Mark `f2-start`. `F --out "$STRESS_OUT/f2-hooks.json" hooks --receiver-url "http://<load host>:<port>" --secrets-file "$STRESS_OUT/rule-secrets.json" --hooks-file "$STRESS_OUT/hooks.json"` (the receiver reads the secrets at once). `F automation --spaces 6`. `K -e SCENARIO=level -e VUS=50 -e EVENTS_RATE=20 -e HOOK_RATE=4 -e HOOKS="$STRESS_OUT/hooks.json" -e HOLD=3m -e LABEL=f2`. Mark `f2-end`; `M features f2-start f2-end` (before the rules are removed: deleting a rule deletes its runs); `F automation --spaces 0`; `F hooks --remove`. Load: `awk -F, '{n[$2","$3]++} END{for(k in n)print k, n[k]}' "$STRESS_OUT/rule-calls.csv"` | `summary-f2.json`, `features-f2.txt`, `rule-calls.csv` |
| **0:34** | both | **F3, the top of the hour: 100 scheduled rules due at once.** Mark `f3-start`. `F --out "$STRESS_OUT/f3-rules.json" schedules --count 100 --tag swept-f3`. `K -e SCENARIO=level -e VUS=50 -e HOLD=9m -e LABEL=f3`. At +1 minute: mark `f3-burst`, `M nudge-schedules`. Every 2 minutes `M features f3-burst now` until no run is queued or running (the monitor's `features` file shows it). Mark `f3-end`; `F schedules --count 100 --off` | `summary-f3.json`, `features-f3.txt` |
| **0:45** | both | **F4, two large imports at once beside the people.** Mark `f4-start`. `K -e SCENARIO=level -e VUS=50 -e HOLD=16m -e LABEL=f4` and, 30 seconds later, `F --out "$STRESS_OUT/import1.json" import-run --file "$STRESS_OUT/imp01.zip" --key IMP01 &` and `F --out "$STRESS_OUT/import2.json" import-run --file "$STRESS_OUT/imp02.zip" --key IMP02 &`. Mark `f4-end` when both ended. `M features f4-start f4-end`; space page counts with `GET /api/v1/spaces/<id>` | `summary-f4.json`, `import*.json`, `features-f4.txt` |
| **0:58** | both | **F5, the scanner.** Mark `f5-start`. `K -e SCENARIO=level -e VUS=50 -e UPLOAD_RATE=1 -e HOLD=4m -e LABEL=f5a`; at +3 minutes `F --out "$STRESS_OUT/scan-check.json" scan-check`. Mark `f5-2`. `K ... -e UPLOAD_RATE=2 -e HOLD=2m -e LABEL=f5b`. Then watch `oldest_file_waiting_s` fall to zero. Mark `f5-end`. `M features f5-start f5-end` | `summary-f5*.json`, `scan-check.json`, `features-f5.txt` |
| **1:08** | load | **F6, tokens and `/mcp`.** Mark `f6-start`. `K -e SCENARIO=level -e VUS=50 -e TOKEN_VUS=200 -e TOKENS="$STRESS_OUT/tokens.json" -e HOLD=3m -e LABEL=f6`. Mark `f6-end`; `M features f6-start f6-end` | `summary-f6.json` |
| **1:12** | load | **F7, editing together.** Mark `f7-start`. `K -e SCENARIO=level -e VUS=50 -e HOLD=3m30s -e LABEL=f7 &` and, after 10 s, `node collab-load.mjs --base "$STRESS_BASE_URL" --seed "$STRESS_SEED" --editors 100 --pages 25 --seconds 180 --out "$STRESS_OUT/collab.json"`. Mark `f7-end` | `summary-f7.json`, `collab.json` |
| **1:17** | both | **F8, everything at once.** Mark `f8-start`. `F automation --spaces 6`; `F hooks ...` as at 0:29; `F schedules --count 100 --tag swept-f8`. `K -e SCENARIO=level -e VUS=50 -e EVENTS_RATE=20 -e HOOK_RATE=4 -e HOOKS="$STRESS_OUT/hooks.json" -e UPLOAD_RATE=1 -e TOKEN_VUS=200 -e TOKENS="$STRESS_OUT/tokens.json" -e HOLD=8m -e LABEL=f8`; at +30 s `node collab-load.mjs ... --seconds 420`; at +60 s `M nudge-schedules` and one import (`F import-run --file "$STRESS_OUT/imp03.zip" --key IMP03`, built in the setup). Mark `f8-end`; `M features f8-start f8-end` first (deleting a rule deletes its runs), `M events f8-start f8-end`, `M lag f8-start f8-end`; then `F automation --spaces 0`; `F schedules --count 100 --off`; `F hooks --remove` | `summary-f8.json`, `features-f8.txt` |
| 1:26 | app | `M statements`; `M queue`; `M kenwerk events check`. `F --out "$STRESS_OUT/overview.json" overview` | `statements-f.txt`, `overview.json` |
| **1:28** | both | **B5 and the waves**, 13 minutes. Mark `b5-start`. App: `nohup bash ~/stress/third/measure.sh hold-open 780 > "$STRESS_OUT/hold-open.txt" 2>&1 &`; `M queue`. Load: `nohup k6 run --quiet -e BASE_URL="$STRESS_BASE_URL" -e SEED="$STRESS_SEED" -e SCENARIO=events -e EVENTS_RATE=20 -e HOLD=13m ~/stress/load.js > "$STRESS_OUT/k6-b5.txt" 2>&1 &` | `queue-b5-start.txt` |
| 1:29 | load | `P --out "$STRESS_OUT/experimental.json" experimental publishing guided_templates`. App: `M control`. Then `P --out "$STRESS_OUT/feed.json" feed --member-email "$STRESS_MEMBER_EMAIL"`, `P ... control --member-email "$STRESS_MEMBER_EMAIL"` | `control.txt`, `feed.json`, `control.json` |
| 1:32 | load | `P --out "$STRESS_OUT/release.json" release --space-key S0000 --wait 360` | `release.json` |
| 1:38 | load | `P --out "$STRESS_OUT/sets.json" sets --space-key S0010` | `sets.json` |
| 1:41 | app | The open transaction ends by itself at about 1:41. `M queue` just before and one minute after. **Mark `b5-end`**; `M events b5-start b5-end`, `M lag b5-start b5-end`, `M statements reset` | `queue-b5-*.txt` |
| 1:42 | app | **G3 ready**: `M kenwerk events check` must hold. `M queue`: the witness is enabled, nothing is behind. `F automation --spaces 6`. **Mark `g3-start`** | `g3-before.txt` |
| **1:42** | load | **G3 load**, 8 minutes: `K -e SCENARIO=level -e VUS=50 -e EVENTS_RATE=20 -e UPLOAD_RATE=1 -e HOOK_RATE=2 -e HOOKS="$STRESS_OUT/hooks.json" -e ACKS=1 -e HOLD=8m -e LABEL=g3 --console-output="$STRESS_OUT/g3-console.log"` (the hooks come from the F8 step: set them up again first) | `summary-g3.json` |
| 1:43 | app | `bash ~/stress/break.sh pg-restart` (B5: a PostgreSQL restart under load) | `pg-restart.txt` |
| **1:45** | host | **The reset.** Say the time aloud and write it down: on the host `qm reset <VMID of the app machine>` (not shutdown, not stop) | the time |
| 1:45 to 1:48 | host | Watch the VM until the login prompt (`qm status`, then SSH). If it has not started within 3 minutes: `qm start`, and write it down | |
| 1:48 | app | Back in: wait for `/readyz` 200 (every service, including the profiles, comes back by itself; a `docker compose up -d` before PostgreSQL has finished its crash recovery only fails), then `nohup bash ~/stress/monitor.sh "$STRESS_OUT/monitor-after" >/dev/null 2>&1 &`. `sudo docker compose logs --since 10m postgres | tail -30` shows the crash recovery | `after-reset.txt` |
| 1:50 | load | The G3 run ends. `python3 -I ~/stress/third/acks.py "$STRESS_OUT/g3-console.log" "$STRESS_OUT/acks.csv"`, then copy `acks.csv` to the app machine | `acks.csv` |
| 1:51 | app | **Mark `g3-end`**. `bash ~/stress/third/g3-check.sh "$STRESS_OUT/acks.csv" g3-start <witness id>`: it waits up to 3 minutes for the consumers, then every row must read "holds" | `g3-check.txt` |
| 1:56 | both | After the reset the tasks that hold a lease of 30 minutes (the scanner, the delivery of webhooks) start again only when it ends, so the deliveries to the witness, and the comparison of `received.csv` with the events, are complete about 30 minutes after the reset: keep the machines until then and write the comparison down. `M events g3-start g3-end`, `M lag g3-start g3-end`, `M features g3-start now`, `M statements`, `M kenwerk events status`; `F crypto`; stop `monitor.sh` and `receiver.py`; copy both `$STRESS_OUT` folders off | everything |
| **2:00** | | End. Stop VMs only after the report is written | |

### What is measured where

| Question | Series | Read from |
|---|---|---|
| G2, B3 | L1, B3 at 5 and at 20 a second, at 50 people | page p95 of each summary side by side; `lag-*.txt`; `monitor.events`; the queue's share in `statements-*.txt` |
| G2, B5 | the open transaction with 20 events a second; the PostgreSQL restart | `queue-b5-*.txt`, `lag-b5*`, the G3 checks |
| G3 | 1:42 to 1:56 | `g3-check.txt`; `received.csv` as a second ledger outside the database |
| L1, L2 | 0:05 and 0:09 | `python3 -I ~/stress/summarise.py summary-level50.json`: busy share of page, draft and publish, p95, checks, 429 answers |
| F1 | 0:22 | `features-f1*.txt` (runs by state, time to finish), `lag-f1*.txt` (consumer `automation`), page and publish p95 of the summaries |
| F2 | 0:29 | `rule-calls.csv` (valid and refused), `summary-f2.json` route `hook`, runs of the incoming rule |
| F3 | 0:34 | `features-f3.txt`, `monitor.features` (runs queued and running over time), page and publish p95 during the burst |
| F4 | 0:45 | `import*.json`, `monitor.containers` (memory), `features-f4.txt`, page and publish p95 |
| F5 | 0:58 | `monitor.features` (`oldest_file_waiting_s`), `scan-check.json`, route `scanupload` |
| F6 | 1:08 | routes `apitoken` and `mcp` against `page` in the summary; 429 and errors |
| F7 | 1:12 | `collab.json` (latency, refused), `monitor.events` (collab lag), store calls |
| F8 | 1:17 | all of the above, together |
| PQ1 | the window | `monitor.seal` (sealing lag), checkpoints in `features-*.txt`, `audit verify` time in `g3-check.txt`, `crypto-*.json` |
| Waves | 1:29 to 1:41 | `feed.json`, `control.json`, `release.json`, `sets.json` |
| Events by type | every window | `events-*.txt` |

## Stop rules

Stopping a series means: stop k6 (Ctrl-C, or `pkill k6`), keep every file, mark the moment, and write down why. Nothing is rolled back, dropped or restored during the window or after it until the report is written.

- **A breach.** `kenwerk events check` or `g3-check.sh` reports a breach, or `audit verify` fails: stop all load at once. Run nothing more that writes. Mark `stopped`, run `M queue` and `M events <last mark> stopped`, and copy everything. The breach is the result of the window.
- **Wrong answers.** More than 1% of checks fail in a summary for a reason other than 503 (a 5xx, a 404 on a page readers may see): stop that series, keep the summary, go on with the next series only if `/readyz` is 200. After `M control` at 1:29, about 2% of the seeded pages are hidden from readers (never approved or withdrawn), so the G3 run's "page answered" check fails for about 2% of page reads with 404: that is the rule of spec 064 working, not a wrong answer.
- **No recovery.** After any series, `/readyz` not 200 within 3 minutes (6 minutes after the reset): stop, keep `docker compose logs` of every service and `monitor.*`.
- **Disk.** Less than 5 GB free on the app machine (`df -h /var/lib/docker`): stop the load.
- **An import** cannot be cancelled. F4 starts only when at least 25 minutes remain before G3; if an import has not ended 20 minutes after its start, the series ends there and G3 waits for it.
- **A scheduled burst** that has not drained 12 minutes after the nudge ends the series; the rules are turned off and the runs left are counted.
- **The scanner** with files waiting more than 10 minutes at the end of F5: write the largest rate that kept the queue empty, turn `UPLOAD_RATE` down for F8 and G3 to that rate, and say so.
- **The same step fails three times**: stop and report.

### When time runs short

G3 starts no later than 1:50. Cut, in this order: the sets (1:38), the release (1:32), the control and feed probes, B3 at 5 a second, F1b, the second step of F5, F7. Never cut L1, B3 at 20 a second, F8 or G3.

## After the window

- Copy both `$STRESS_OUT` folders off the machines, and fill the report from them. The marks file names every window.
- `summarise.py` on each summary; `measure.sh` outputs go into the tables as they are.
- The machines stay as they are until the report is written. Stopping them is the operator's step after it.
