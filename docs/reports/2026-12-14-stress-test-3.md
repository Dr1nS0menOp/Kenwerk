# Stress test 3: events through PostgreSQL, a hard reset, beta L1 and L2, and the features of waves AU, CI, AV, PQ, MC and TK

Date: 2026-12-14, about two hours of measuring, on the test server of the [first](2026-11-10-stress-test.md) and [second](2026-11-12-stress-test-2.md) tests. The plan and the commands: `scripts/stress/third/RUNBOOK.md`. This file is the plan first and the report after the run: the budgets are fixed before the numbers are written in.

Written for: the people who build and run Kenwerk, and the product owner, who decides on NATS (spec 068) and on the beta (`docs/beta-criteria.md`).

This is a self-test by the people who built the app. A limit that was not reached is written as "not reached at N", which never means safe.

## What changed since the plan of 2026-11-15

The plan of the third test was prepared on main `950b50f`. Since then about 130 waves landed. The ones that put work on the database per request, per event or per job, and so belong in a test at 5,000 people, are these. The columns say how this test loads each one.

| Wave and spec | What it adds | How this test loads it | Series |
|---|---|---|---|
| AU1 to AU4, AU6 to AU8, AU10 (121) | Rules that fire on page events, scheduled rules, runs and the Runs tab, a run log, *for each*, conditions, values, signed outgoing calls | Rules on edits at 4 and at 20 runs a second; 100 scheduled rules due in the same minute; signed calls | F1, F2, F3 |
| AU9 (121) | The incoming address of the spec, with its own checks and limits | **Not built.** Only the earlier form of the address (`POST /hooks/<token>`) exists, and this test loads that one | F2 |
| AU5, AU11, AU13 (121) | Editor changes, more steps, sweeps over a scope | **Not landed.** Not in this test | none |
| CI1, CI1b (119) | The import of a Confluence space backup, in two rounds | Two generated imports of 6,000 pages at once, beside the people; only generated data | F4 |
| AV1 (111) | Uploads through a virus scanner (clamd), files wait for a verdict | Uploads at one and two a second, a test file and a clean file | F5 |
| PQ1 (112) | SLH-DSA signatures on audit checkpoints, files in two layers, ML-KEM in TLS | Observed across the whole window: the sealing lag, the checkpoints, `audit verify` | PQ1 row |
| MC2 to MC5b, TK1 (096, 102) | Tokens with scopes, `/mcp`, connected apps, approvals | 200 script tokens and 200 assistant tokens calling the API and `/mcp` | F6 |
| SG2 (105) | The stored form of suggest mode | **Suggest mode is not reachable** (SG3 is not built). The draft route of L1 and L2 is measured as it is, with the part off | none |
| the editing service, spec 106 | Shared drafts, stores of the whole document | 100 people typing in 25 shared drafts | F7 |
| HF1 (089) | The header and footer of the installation: one request per open tab a minute | `BANNER=1` in every series | all |
| SO1 (088) | The security overview reads every account and live token | One administrator's cold and warm read on 5,000 accounts | after F8 |
| SR2, SR3 (086, 087) | Tasks and people in search; the text pass | `KIND_TASK=1`: one search in ten looks for tasks. The text pass runs only on an installation restored from an older release, so a fresh install has none | all |
| RL1 (110) | Limits per person: 1,200 requests a minute, 120 heavy ones | The window runs with the real limits; the report counts 429 answers | all |
| IP1 (117) | Sessions last 8 hours; sign-in through the provider only is off by default | Nothing: the people sign in once, with a password | none |
| EV3 | Events counted by type | `measure.sh events` in every series | all |
| CS2a (118) | The worker in Go | Runs in the `backup` service; one upsert a minute | all |

The rename of the product (spec 095) breaks the upgrade the plan of 2026-11-15 began with: an installation from before starts fresh. So this test installs the build and seeds again, and the report names no upgrade time. Migrations are not timed on the seeded data.

## The machines and the build

| | |
|---|---|
| App machine | 8 vCPUs, 32 GB, a disk of 150 GB and a docker disk of 200 GB; PostgreSQL 16 by Compose with `compose.stress.yaml` |
| Load machine | 4 vCPUs, 8 GB; k6 v2.3.0, Node, Python |
| Host | 12 cores, 82 GB; the machines of the test share the host with other virtual machines, which are paused for the window |
| Build | main `ea8314d` and the sha written here after the run |
| Migrations | applied by the `backup` service on a fresh database |
| Data at the start (`measure.sh preflight`) | people, spaces, pages, versions, files, notifications, database size |
| Disk cache of the app machine in Proxmox | Default (no cache): `qm config` shows no cache option |
| `ANALYZE` | seconds |
| Events | NATS until the switch at; drained at |
| Parts switched on | `automation`, `header_footer`, `security_overview`, `virus_scanner` |
| Limits per person | the defaults (1,200 a minute, 120 heavy a minute) |

## The models and the budgets

The model is the one of the blueprint: 5,000 people, 10% active at a time (500), and about 5 events a second (spec 068). The roadmap asks for room for four times the database work (ARC-238), so each series runs at four times its model, or past it where a limit is looked for. A model number marked "assumed" is this plan's own guess of how an organisation uses the feature, because no document states one.

Every series runs beside 50 people reading, searching and saving (the mix of L1), so the people's page p95 (budget 300 ms), draft and publish p95 (publish: 500 ms) and busy share (under 1%) show what the feature costs them. Wrong answers are checks that fail for a reason other than 503: more than 1% stops the series.

| Series | Model at 5,000 people | This test (four times) | Budget | Source of the budget |
|---|---|---|---|---|
| L1, 50 active | | 50 people | busy under 1% for reading and saving; page p95 at most 300 ms; publish p95 at most 500 ms; no wrong answer | `docs/beta-criteria.md` |
| L2, 200 active | | 200 people | nothing lost or wrong; no save failed; search turned away before reading; recovery by itself | `docs/beta-criteria.md` |
| B3, events | 5 events a second | 20 a second | lag p95 under 1 s at four times; the queue under 2% of database time at the model | spec 068, 3.4 |
| F1, rules on edits | 1 run a second (assumed: a fifth of the events start a rule; a run with a label and a notice is about 50 statements) | 4 a second (6 of 30 spaces at 20 events a second), then 20 a second (all 30) | no run fails or is lost; lag p95 of the `automation` consumer under 1 s at 4 a second; a run ends within 5 s at p95; the people's budgets hold at 4 a second. At 20 a second no mark: the point where the lag grows is the result | spec 121, load budget of a run; spec 068 |
| F2, signed calls and the incoming address | 1 incoming call and 1 signed call a second (assumed) | 4 incoming and 2 signed from edits, so 6 signed calls a second | every call signed correctly (the receiver checks the HMAC): 0 refused; incoming answers 202 with p95 under 100 ms; one read of the sealed secret per call; the people's budgets hold | spec 121 AU10 (one read per call), AU9 (unbuilt) |
| F3, scheduled rules | 25 hourly rules due at the top of the hour (assumed) | 100 rules, each finding the pages of a label and labelling up to 50: about 2,400 statements a run, 240,000 in all | every run ends within 15 minutes of the burst; none fails; the people's budgets hold during the burst (background work never takes the connections saving needs) | spec 121, "Load budget of a sweep" and of a run |
| F4, imports | one import of 10,000 pages a month (assumed) | two imports of 6,000 pages, 3 versions a page, 0.5 file a page, at once | both end `done` with the counts of the file; at least 10 pages a second in all (the earlier measure, on another machine, was about 24 alone; on this machine one import alone ran at 14 in a dry run, so two at once share about that); memory of the app under 256 MiB for the job; the people's budgets hold; no event or notice per page | spec 119, "Load and memory budget"; wave report CI1b |
| F5, the scanner | 2,000 files a day, a peak hour ten times the mean: 0.23 a second | 1 a second, then 2 a second | the oldest file waits at most 60 s at 1 a second; the queue is empty within 5 minutes of the end; the test file is rejected and the clean file passes; upload p95 under 2 s; the people's budgets hold | spec 111, load budget; the 60 s is this plan's |
| F6, tokens and `/mcp` | 50 assistants and scripts, a call every 6 s: 8 calls a second (assumed) | 200 of each kind: 33 calls a second | no error or 429; a call by token costs at most 10 ms (median) more than the same read by a session; a tool call over `/mcp` at most 10 ms more than its API call; the people's budgets hold | spec 096 and wave MC4: "about 10 ms at most" |
| F7, editing together | 25 people in 8 shared drafts (assumed: 5% of the active) | 100 people in 25 shared drafts, one paragraph every 3 s | every editor joins (0 refused, 512 sockets a node is the limit); a change reaches another editor of the page within 1 s at p95; at most one store per page per 2 s; the people's budgets hold | specs 067, 106; `docs/operations/limits.md` |
| F8, everything at once | all of the above | all of the above at the same time, one import | nothing lost, nothing wrong, no failed save, recovery by itself within 3 minutes of the end; the busy share and the p95 are results, not marks | spec 031 |
| PQ1, signatures | a checkpoint at most every 5 minutes; 288 a day | the whole window, at 20 events a second | the sealing lag stays under 10 minutes (twice the cadence); every checkpoint is signed with the new algorithm; `audit verify` holds, and its time is written | spec 112, load budget; spec 052 |
| Banner, SO1 | one request a minute for each open tab: 85 a second across 5,000 | 50 to 200 tabs, always on | no statement beyond the session check when warm; the security overview under 20 ms warm | spec 089, spec 088 |
| G3, the reset | | 50 people, 20 events a second, rules, scanner and the incoming address, then a hard reset | every row of `g3-check.sh` holds; no run of a rule or file of the scanner is lost or stuck | spec 068 |
| Waves of the second test | | single-person reads while 20 events a second run and the transaction of B5 is open | the budgets of the table in "The waves since the second test" | specs 064, 073, 074; PF |

Not run, and why:

- **Suggest mode**: not reachable before SG3. Its load budget says "nothing here was measured" and gives SG3 the pass marks (the store of a shared draft within a tenth of its cost without the part). The draft route of every series is measured with the part off.
- **A signed incoming address (AU9)** and **sweeps over a scope (AU13)**: not built.
- **Real browsers**: the load is made of requests.

## Results in short

| Question | Mark | Result |
|---|---|---|
| G2: B3 and B5 on the server | lag p95 under 1 s at four times the model; queue under 2% of database time | |
| G2: the drain | `nats_drained_at` set | |
| G3: hard reset under load | every row of `g3-check.sh` holds | |
| Beta L1 at 50 people | busy under 1% for reading and saving; page p95 at most 300 ms; publish p95 at most 500 ms; no wrong answer | |
| Beta L2 at 200 people | nothing lost or wrong; no save failed; search turned away before reading; recovery by itself | |
| F1 rules on edits | see the budget | |
| F2 signed calls | | |
| F3 scheduled rules | | |
| F4 imports | | |
| F5 scanner | | |
| F6 tokens and `/mcp` | | |
| F7 editing together | | |
| F8 everything at once | | |
| PQ1 | | |
| Events by type for EV3 | | |

## Beta L1 and L2

Each level 4 minutes, `SCENARIO=level`, events through PostgreSQL, every landed feature on and the rules off. "Busy" is the share answered 503 by the order of work of spec 031.

| Active people | Requests a second | Busy, page | Busy, draft | Busy, publish | Page p50 / p95 | Publish p50 / p95 | Search busy | 429 answers | Checks passed | PostgreSQL CPU, peak |
|---|---|---|---|---|---|---|---|---|---|---|
| 50, second test | 12 | 30% (all routes) | | | 484 ms / 3.0 s | 107 ms / 2.0 s | | | | 8.0 |
| 50, this test | | | | | | | | | | |
| 200, first test | 115 | 48% (all routes) | | | 35 / 340 ms | 63 / 142 ms | | | | 7.8 |
| 200, this test | | | | | | | | | | |

Other routes at each level (p50 / p95):

| Route | 50 people | 200 people |
|---|---|---|
| Tree | | |
| Feed | | |
| Bell (poll) | | |
| Quick search | | |
| Search | | |
| Comment | | |
| Draft | | |
| Upload | | |
| Banner (header and footer) | | |

After 200: `/readyz` back to 200 after s; consumers caught up after s; `events check`:

The costliest statements (`statements-l1.txt`, `statements-l2.txt`):

| Statement | Mean at 50 | Calls at 50 | Mean at 200 | Calls at 200 |
|---|---|---|---|---|
| | | | | |

## G2: events through PostgreSQL on the server (spec 068, B3 and B5)

### B3: events beside reading, at 50 people

| Extra events a second | Events a second in all | Page p95 | Publish p95 | Lag p50 / p95, sequencer | Notifications | Webhooks | Gauge lag max, automation / collab | Queue share of database time |
|---|---|---|---|---|---|---|---|---|
| 0 (L1) | | | | | | | | |
| 5 (the model) | | | | | | | | |
| 20 (four times) | | | | | | | | |

Pass marks of spec 068 (3.4): lag p95 under 1 s at four times the model; the queue under 2% of database time at the model. Lag here runs from the start of the transaction that wrote an event (`event-lag.sql`).

### B5: the bad cases

| Case | Under | Result |
|---|---|---|
| A transaction held open for 13 minutes | 20 events a second, and the probes of the waves | dead rows of `outbox_events` at the start, at the end, one minute after; lag p95 |
| PostgreSQL restarted (`break.sh pg-restart`) | 50 people, 20 events a second, rules, scanner | back in s; failed checks; events lost (G3 rows) |
| A worker stopped for an hour | | not run: it does not fit in the window |

### The drain

| | |
|---|---|
| Switched at | |
| `events status` at the switch, after L2, at the end | |
| `nats_drained_at` | |

## The features at four times their model (F series)

Each series ran beside 50 people (the mix of L1) with the real limits per person. "People" columns are those of the k6 summary of the series; the first row of each table is L1 for comparison.

### F1: rules on edits

| Step | Runs a second | Runs done / failed / skipped | Run took p50 / p95 / max | Lag of `automation`, p95 | Notifications made | Page p95 | Publish p95 | Busy |
|---|---|---|---|---|---|---|---|---|
| L1, no rules | | | | | | | | |
| 6 spaces (4 a second) | | | | | | | | |
| 30 spaces (20 a second) | | | | | | | | |

### F2: signed calls and the incoming address

| What | Calls | Valid signature | Refused | Run took p95 | Note |
|---|---|---|---|---|---|
| Signed call of a rule on edits | | | | | |
| Incoming address, then a signed call | | | | | |
| Incoming address alone: answer p95 | | | | | |

### F3: 100 scheduled rules at once

| What | Result |
|---|---|
| Runs started / done / failed | |
| Time from the nudge to the last run | |
| Statements of the burst, from `statements-f3.txt` | |
| Page p95 and publish p95 in the minute before, during and after | |
| Jobs queued, highest (`kenwerk_jobs_queued`) | |

### F4: two imports of 6,000 pages at once

| | Import 1 | Import 2 |
|---|---|---|
| Upload and read (the dry run) | | |
| The run | | |
| Pages a second | | |
| Pages, versions, files, comments in the file / in the space | | |
| Memory of the app, highest | | |
| Events and notifications made | | |
| People: page p95 / publish p95 / busy during | | |

### F5: the scanner

| Rate | Uploads | Oldest file waiting, max | Queue empty after the end | Upload p95 | Test file | Clean file |
|---|---|---|---|---|---|---|
| 1 a second | | | | | | |
| 2 a second | | | | | | |

### F6: tokens and `/mcp`

| Route | Calls | p50 / p95 | Errors | 429 | Same read by session, p50 |
|---|---|---|---|---|---|
| API with a script token | | | | | |
| `/mcp` tool call | | | | | |

### F7: editing together

| Editors | Pages | Joined | Refused | Changes seen | Latency p50 / p95 / max | Stores a second | Problems |
|---|---|---|---|---|---|---|---|
| | | | | | | | |

### F8: everything at once

| Page p95 | Publish p95 | Busy, page / draft / publish | 429 | Checks passed | Recovery | Lag of each consumer, max |
|---|---|---|---|---|---|---|
| | | | | | | |

## G3: the hard reset (spec 068)

| Step | Time | |
|---|---|---|
| G3 load began (`g3-start`) | | 50 people, 20 events a second, rules, the scanner, `ACKS=1` |
| PostgreSQL restarted | | |
| Reset in Proxmox | | |
| Login prompt | | |
| `/readyz` 200 | | |
| Consumers at the head | | |

PostgreSQL's crash recovery, from its log:

`g3-check.sh`:

| Rule | Breaches |
|---|---|
| L1 a gap between positions | |
| L1 head is not the last position | |
| L2 a cursor past the head | |
| L2 a retry without its event below the cursor | |
| L3 an event waiting over a minute | |
| L4 an event without its delivery row | |
| L4 the witness is missing or switched off | |
| G3 a page with fewer new versions than acknowledged publishes | |
| G3 a page with fewer save events than acknowledged publishes | |
| G3 a save event some consumer has not passed | |
| G3 a save event still waiting for a retry | |
| G3 a save event without its delivery row | |
| G3 failures recorded since the window began | |
| F1 a run of a rule still queued or running two minutes after the app was ready | |
| F2 a job of a rule queued over two minutes after the app was ready | |
| F3 a file the scanner holds without its attachment | |
| `kenwerk events check` | |
| `kenwerk audit verify`, and its time | |

Acknowledged publishes: of pages. Deliveries received by the receiver on the load machine, a ledger outside the database: in the window, against delivery rows.

## Post-quantum signatures and the audit chain (PQ1)

| | |
|---|---|
| Algorithm of the checkpoints, before and after (`crypto-start.json`, `crypto-end.json`) | |
| Checkpoints made in the window; expected about one in five minutes | |
| Sealing lag, highest (`monitor.seal`) | |
| Unsealed audit events, highest | |
| Audit events in all at the end; `audit verify` time | |
| Upload p95 against the second test | |

## Events by type (spec 068, 1.4 and 5.4)

Counted with `measure.sh events`, from `outbox_events` and `event_log`, so each event once. The model of spec 068 assumed about 5 a second at 5,000 people, 10% active.

| Type | L1 (50) a second | L2 (200) a second | B3 at 20 | F1 at 20 | F8 | G3 | Notifications per event, mean / most |
|---|---|---|---|---|---|---|---|
| `page.published` | | | | | | | |
| `page.working_changed` | | | | | | | |
| `page.labelled` | | | | | | | |
| `comment.created` | | | | | | | |
| `auth.login_succeeded` | | | | | | | |
| `attachment.uploaded` | | | | | | | |
| `import.*`, `space.imported` | | | | | | | |
| other types | | | | | | | |
| **All** | | | | | | | |

What this says for the decision on NATS:

## The waves since the second test

Single-person measurements by `probe.py`, while the event writer ran at 20 a second and the transaction of B5 was open. Median of seven after one warm-up; the dump's numbers are from `docs/operations/limits.md`.

### The feed and quick search (PF, DC1)

| Request | Budget | On the dump | Member, server | Watcher of every page, server |
|---|---|---|---|---|
| Feed, recent | 150 ms | 43 / 35 ms | | |
| Feed, for you | 500 ms | 73 / 390 ms | | |
| Feed, popular | 250 ms | 187 / 107 ms | | |
| Quick search, common word | | 42 to 73 ms | | |
| Quick search, mid word | | | | |
| Search, common word | | 28 to 69 ms | | |

### Document control reads (spec 064)

A tenth of the pages under control by `measure.sh control`, as on the dump. Budget: a controlled read at most 5 ms over an ordinary one.

| Request | On the dump | Reader, server | Author, server |
|---|---|---|---|
| Open an ordinary page | 6.4 to 8.1 ms | | |
| Open a controlled page | 8.0 to 10.5 ms | | |
| Tree of the space | 17 to 19 ms | | |
| Files of the space | 81 to 134 ms | | |
| Search, common word | 51 to 69 ms | | |

### Publishing runs (spec 073)

S0000, the largest space, paired with a new published space and released whole.

| What | Budget | Development toolbox (PB2) | Server |
|---|---|---|---|
| Release screen | 100 ms at 5,000 pages | 61 to 107 ms | |
| Preview of the whole space | 2 s per 1,000 pages | 150 to 190 ms at 2,001 | |
| Pages and batches | | 2,001 in 9 batches | |
| The run | at least 50 pages a second | 27 a second | |
| Second preview, nothing to do | 2 s | 25 ms | |

### Guided template sets (spec 074)

In S0010.

| What | Budget | Development toolbox (GT1) | Server |
|---|---|---|---|
| Dry run, 10 pages | 150 ms | | |
| Set of 10 pages, p95 of 20 | 300 ms | | |
| Dry run, 100 pages | 1 s | | |
| Set of 100 pages, in the background | 3 s | | |

### The security overview and the banner

| Request | Budget | Server |
|---|---|---|
| Security overview, cold | not measured at 5,000 accounts | |
| Security overview, warm | 20 ms | |
| Header and footer, warm | no statement beyond the session check | |

## What this means

- G2:
- G3:
- L1:
- L2:
- The features (F1 to F8):
- PQ1:
- The waves:
- For `limits.md`:

## What this run could not prove

- A power cut: a VM reset is a crash of the guest; what the host had cached survives it.
- A worker stopped for an hour (B5): not in the window.
- LISTEN across a failover and through HAProxy (B4): one node only.
- The soak of 24 hours (L3), the restore of 10 GB (U5).
- Real browsers; real editors with a real keyboard; a real Confluence export (only generated data was used).
- Suggest mode, the signed incoming address, sweeps over a scope: not built.
- An upgrade from an older release: the rename makes every installation from before start fresh.
- Many addresses: every simulated person comes from one address, so limits per address were not looked for.

## Files

The outputs of the window, kept off the repository: the k6 summaries, `monitor.*`, `marks.csv`, `measure.sh` outputs, `g3-check.txt`, `acks.csv`, `received.csv`, `rule-calls.csv`, the probes' JSON.
