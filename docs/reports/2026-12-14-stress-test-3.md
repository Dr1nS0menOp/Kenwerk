# Stress test 3: events through PostgreSQL, a hard reset, beta L1 and L2, and the features of waves AU, CI, AV, PQ, MC and TK

Date: 2026-12-14, about two hours of measuring (10:18 to 11:59 UTC), on the test server of the [first](2026-11-10-stress-test.md) and [second](2026-11-12-stress-test-2.md) tests. The plan and the commands: `scripts/stress/third/RUNBOOK.md`. The budgets in this file were fixed before the numbers were written in.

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
| Host | 12 cores, 82 GB; the machines of the test share the host with other virtual machines, which were paused for the window |
| Build | main `ea8314d`, a fresh install. No newer commit existed on main when the window began, so FX18, AU5 and AU11 are not in this build |
| Scripts | the commit of the branch that holds this report |
| Migrations | applied by the `backup` service on a fresh database |
| Data at the start | 5,001 accounts (5,000 people and one administrator), 301 spaces, about 60,450 pages, 12,145 files, 24,780 notifications. At the end: 191,709 versions, 33,864 comments, 78,316 pages (12,000 of them imported), a database of 2.9 GB |
| Disk cache of the app machine in Proxmox | Default (no cache): `qm config` shows no cache option |
| `ANALYZE` | run before the window; its time was not kept |
| Events | NATS until the switch to PostgreSQL at 10:20:26; NATS drained at 10:25:11 |
| Parts switched on | `automation`, `header_footer`, `security_overview`, `virus_scanner`; `guided_templates` from 11:36 for the template sets |
| Limits per person | the defaults (1,200 a minute, 120 heavy a minute). No 429 answer in any series |
| Backup | the schedule was set to once a day so that no backup ran inside the window; backup and restore are not part of this test |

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

"Holds" means every mark of the row holds. "Missed" names the mark. All numbers come from one node of 8 vCPUs.

| Question | Mark | Result |
|---|---|---|
| G2: B3 on the server | lag p95 under 1 s at four times the model; queue under 2% of database time | **Sequencer holds** (p95 594 ms at 19.5 events a second). **Notifications missed** (p95 9.8 s, max 14.5 s) and **webhooks missed** (p95 1.5 s) at 19.5 a second. At 5.4 a second all three hold (p95 below 620 ms). Queue share 0.53% of database time (both rates together): holds |
| G2: B5, a transaction held open 13 minutes | none written; the lag is the result | Sequencer lag p50 11.6 s, p95 62 s; notifications p95 207 s; webhooks p95 232 s. Everything caught up by the end (all cursors at the head one minute after the transaction ended) |
| G2: the drain | `nats_drained_at` set | Holds: drained 4 min 45 s after the switch |
| G3: unclean PostgreSQL shutdown under load, then a hard reset during its recovery | every row of `g3-check.sh` holds | **Two rows missed** as the script counts them, and a third mark ("no file of the scanner stuck") missed by a wait of 28.5 minutes: the save-event row (215 pages, all of them pages under document control, which that row must not count: 0 once they are left out, as `ledger.sql` now does) and F1 (2 runs of rules still `running`). No acknowledged publish lost, but every one was acknowledged before the PostgreSQL restart, so a reset of a serving machine is not tested. See G3 |
| Beta L1 at 50 people | busy under 1% for reading and saving; page p95 at most 300 ms; publish p95 at most 500 ms; no wrong answer | Holds: busy 0, page p95 97 ms, publish p95 187 ms, checks 100% |
| Beta L2 at 200 people | nothing lost or wrong; no save failed; search turned away before reading; recovery by itself | Holds: 24.1% of requests answered 503 (6,984), mostly search and quick search (their medians are 3 ms, the time of a turned-away request); page, draft and publish 0; checks 100% |
| F1 rules on edits | run ends within 5 s at p95; lag of `automation` under 1 s; the people's budgets hold | **Missed at the rate that ran.** The "4 a second" step made 13.7 runs a second, three times the plan, so the marks at 4 a second were not tested at their rate. At 13.7 a second no run failed, but a run took 63 s at p50 and 133 s at p95 from the event to its end, the lag of `automation` was p95 1.6 s and the people's page p95 was 3.0 s |
| F2 signed calls | 0 refused; incoming p95 under 100 ms | Signatures hold: 320 calls, 0 refused. **Incoming p95 missed** (982 ms), beside a queue of unfinished runs from F1 |
| F3 scheduled rules | every run within 15 minutes; none fails; the people's budgets hold | Holds: 100 of 100 done, last run 141 s after the burst; page p95 271 ms, publish p95 380 ms |
| F4 imports | both `done` with the file's counts; at least 10 pages a second in all; memory under 256 MiB; people's budgets hold | Counts, speed (21.8 a second) and memory (137 MiB) hold. **People's budgets missed**: page p95 353 ms, publish p95 803 ms |
| F5 scanner | oldest file at most 60 s; empty within 5 minutes; upload p95 under 2 s | Holds: oldest 4 s and 5 s, empty at the end, upload p95 262 and 279 ms; test file rejected in 4.2 s, clean file passed in 3.2 s |
| F6 tokens and `/mcp` | no error or 429; at most 10 ms more than a session; at most 10 ms more over `/mcp` | Token calls hold (+4 ms and -16 ms). `/mcp` `get_page` +7 ms holds; **`/mcp` search +11 ms misses by 1 ms**. No 429; 14 answers 503 (0.12%) |
| F7 editing together | every editor joins; a change within 1 s at p95; the people's budgets hold | Holds: 100 of 100 joined, 0 problems, p95 6 ms, max 71 ms. Stores a second were not measured |
| F8 everything at once | nothing lost or wrong; recovery within 3 minutes | No wrong answer (checks 100%), no 429, `/readyz` back at once. Results: page p95 3.5 s, 13.4% of requests answered 503 (page 13.1%). The import of the plan's F8 step did not run (tool fault, see F8) |
| PQ1 | sealing lag under 10 minutes; every checkpoint signed with the new algorithm; `audit verify` holds | Holds: lag at most 39 s (during B5), 19 checkpoints in the window, `audit verify` OK in 12 s over 376,397 events |
| Events by type for EV3 | | See the table. Peak: 35 events a second in B5; people alone about 0.75 a second at 50 and 2.9 at 200 |

## Beta L1 and L2

Each level 4 minutes, `SCENARIO=level`, events through PostgreSQL, every landed feature on and the rules off. "Busy" is the share answered 503 by the order of work of spec 031.

| Active people | Requests a second | Busy, page | Busy, draft | Busy, publish | Page p50 / p95 | Publish p50 / p95 | Search busy | 429 answers | Checks passed | PostgreSQL CPU, peak (cores) |
|---|---|---|---|---|---|---|---|---|---|---|
| 50, second test | 12 | 30% (all routes) | | | 484 ms / 3.0 s | 107 ms / 2.0 s | | | | 8.0 |
| 50, this test | 30.7 | 0% (1,206) | 0% (73) | 0% (73) | 25 / 97 ms | 59 / 187 ms | 0 | 0 | 100% (7,528) | 4.3 |
| 200, first test | 115 | 48% (all routes) | | | 35 / 340 ms | 63 / 142 ms | | | | 7.8 |
| 200, this test | 116.6 | 0% (4,559) | 0% (261) | 0% (261) | 40 / 122 ms | 85 / 218 ms | 6,984 answers 503 in all (24.1%), mostly search and quick search; the count by route was kept for page, draft and publish only | 0 | 100% (28,687) | 6.9 |

Other routes at each level (p50 / p95, milliseconds):

| Route | 50 people | 200 people |
|---|---|---|
| Tree | 88 / 191 | 128 / 324 |
| Feed | 173 / 218 | 262 / 408 |
| Bell (poll) | 27 / 41 | 47 / 95 |
| Quick search | 134 / 286 | 3 / 795 (turned away) |
| Search | 131 / 247 | 3 / 738 (turned away) |
| Comment | 33 / 122 | 43 / 128 |
| Draft | 20 / 34 | 27 / 64 |
| Upload | 136 / 204 | 166 / 381 |
| Banner (header and footer) | 5 / 29 | 11 / 45 |
| Sign-in | 87 / 176 | 130 / 259 |

After 200: `/readyz` was 200 in the first sample after the end (one sample of the 31 during L2 answered 503); the consumers were at the head within a second of the end (every cursor 0 behind in `queue-l2.txt`); `events check` holds.

The costliest statements (`statements-l1.txt`, `statements-l2.txt`; the first is the read of files of readable pages):

| Statement | Mean at 50 | Calls at 50 | Mean at 200 | Calls at 200 |
|---|---|---|---|---|
| Files of readable pages (a `WITH picked` read of `attachments`) | 48.8 ms | 1,556 | 66.3 ms | 2,685 |
| Pages of the feed, with space and stage (`SELECT p.id, p.space_id, s.key ...`) | 11.8 ms | 3,251 | 16.6 ms | 5,517 |
| Search over `search_pages` | 89.0 ms | 365 | 113.4 ms | 632 |
| The pages a person watches (`WITH candidates AS ... watches`) | 144.3 ms | 167 | 213.9 ms | 626 |
| The tree of a space (`SELECT p.id, p.parent_id, p.position ...`) | 75.8 ms | 234 | 109.0 ms | 883 |

The events queue is 0.12% of database time at both levels.

## G2: events through PostgreSQL on the server (spec 068, B3 and B5)

### B3: events beside reading, at 50 people

| Extra events a second | Events a second in all | Page p95 | Publish p95 | Lag p50 / p95, sequencer | Notifications | Webhooks | Gauge lag max, automation / collab | Queue share of database time |
|---|---|---|---|---|---|---|---|---|
| 0 (L1) | 0.75 | 97 ms | 187 ms | 258 / 515 ms | 312 / 590 ms | 297 / 571 ms | 0 / 0 s | 0.12% |
| 5 (the model) | 5.4 | 121 ms | 114 ms | 296 / 527 ms | 359 / 619 ms | 327 / 561 ms | 0 / 0 s | 0.53% (both rates together) |
| 20 (four times) | 19.5 | 1,334 ms | 1,515 ms | 325 / 594 ms | 621 / **9,797 ms** (max 14.5 s) | 436 / **1,457 ms** (max 4.4 s) | 3 / 3 s | |

At 20 events a second the k6 summary shows 0.24% of requests answered 503 (30), the event writer's own page route p95 1.6 s, 119 virtual users at the most, PostgreSQL at 6.2 cores at the peak, the gauge of acquired database connections of the app at 20 (the highest value it showed in any series, reached first here), and `/readyz` answering 503 in 8 of the 24 samples. The people's budgets (page p95 300 ms, publish p95 500 ms) are met at 5 events a second and missed at 20.

Pass marks of spec 068 (3.4): lag p95 under 1 s at four times the model; the queue under 2% of database time at the model. Lag here runs from the start of the transaction that wrote an event (`event-lag.sql`). The sequencer holds at four times; the consumers of notifications and webhooks do not.

### B5: the bad cases

| Case | Under | Result |
|---|---|---|
| A transaction held open for 13 minutes (11:36:37 to 11:49:37) | 20 events a second, and the probes of the waves | Dead rows of `outbox_events`: 4,528 at the start, 0 one minute after the end. Lag p50 / p95: sequencer 11.6 s / 62 s (max 63 s); notifications 75 s / 207 s; webhooks 147 s / 232 s. Events waiting in the outbox peaked at 1,296, unsealed audit events at 2,834. All cursors were at the head at the end. `/readyz` answered 503 for about 5 minutes (11:39:53 to 11:45:00) |
| PostgreSQL restarted (`break.sh pg-restart`, 11:52:10) | 50 people, 20 events a second, rules, scanner | The container was back in 13 s, but its shutdown was cut off, so PostgreSQL went into crash recovery and served nothing for at least the 78 s until the reset (see G3). No event lost (G3 rows) |
| A worker stopped for an hour | | not run: it does not fit in the window |

### The drain

| | |
|---|---|
| Switched at | 10:20:26 (`events switch postgres`), after a 1-minute smoke on NATS at 20 people (page p95 90 ms, no failure) |
| `events status` at the switch, after L2, at the end | "NATS not drained yet" at the switch; "drained at 10:25:11, release without NATS may be installed" after L1 and at the end |
| `nats_drained_at` | 2026-12-14 10:25:11 UTC |

## The features at four times their model (F series)

Each series ran beside 50 people (the mix of L1) with the real limits per person. "People" columns are those of the k6 summary of the series; the first row of each table is L1 for comparison. The event writer of F1 and F2 (20 events a second) added virtual users, up to 145 in all.

### F1: rules on edits

The rules label the edited page and notify. The rules were on 6 of 30 spaces for 3 minutes, then on all 30 for 2 minutes. The plan expected about 4 runs a second from the first step and 20 from the second; the steps made 13.7 and 16.1 a second. The reason is not examined here (the events of the load tool may fall on those 6 spaces more than one time in five, and a publish may start more than one run), so the first step is a test at three times the planned rate and the second at about four fifths of it.

| Step | Runs made a second | Runs done / failed / skipped; unfinished when counted | Run took p50 / p95 / max, from the event | Lag of `automation` (run begins), p95 | Lag of notifications p50 / p95 | Page p95 | Publish p95 | Busy, page |
|---|---|---|---|---|---|---|---|---|
| L1, no rules | | | | | 312 / 590 ms | 97 ms | 187 ms | 0% |
| 6 spaces (planned 4 a second) | 13.7 | 2,629 / 0 / 0; 0 | 63 / 133 / 134 s | 1.6 s | 9.6 / 17.4 s | 2,990 ms | 1,599 ms | 2.27% |
| 30 spaces (planned 20 a second) | 16.1 (2,160 runs) | 299 / 0 / 137 (queued runs ended `skipped` when the rules were switched off); 1,724 still queued | 116 / 118 / 118 s (of the 299 that ended) | 8.2 s | 24.3 / 55.7 s | 3,437 ms | 918 ms | 7.40% |

Once a run starts it is short: the jobs ran at most 7.2 s (first part) and 0.3 s (second part); the time is the wait for a free job slot (4 slots). No rule was paused by the runs cap. Up to 2,144 runs were queued at once in the first part and 3,227 in F2. The rules were switched off at the end of each series, and the queued runs of switched-off rules ended `skipped` (8,017 in the window). The queue left by F1 made F2 and the start of F3 slower; those two rows are not clean.

The `automation` consumer's own lag was p95 1.6 s at "4 a second" (6 spaces) and 8.2 s at all 30 spaces; the mark of 1 s is missed, as are the marks on the end of a run and on the people.

### F2: signed calls and the incoming address

| What | Calls | Valid signature | Refused | Run took p95 | Note |
|---|---|---|---|---|---|
| Signed call of a rule on edits | 138 | 138 | 0 | 154.6 s | the wait was the queue left by F1 |
| Incoming address, then a signed call | 182 | 182 | 0 | 141.9 s | same |
| Incoming address alone: answer p50 / p95 | route `hook` | | | 68 ms / 982 ms | budget p95 100 ms missed; beside the queue of F1; page p95 2.1 s and publish p95 905 ms in the same series |

The ledger outside the database (`rule-calls.csv`) counts 320 calls, every one with a valid HMAC.

### F3: 100 scheduled rules at once

| What | Result |
|---|---|
| Runs started / done / failed | 100 / 100 / 0 |
| Time from the nudge (10:45:46) to the last run | 141 s (run took p50 60 s, p95 135 s, max 141 s); one run alone ran at most 18.5 s |
| Statements of the burst | not separated: `statements-f.txt` covers F1 to F8 as one file |
| Page p95 and publish p95 in the series | 271 ms and 380 ms (budgets 300 and 500 ms hold); busy 0 |
| Jobs queued, highest (`kenwerk_jobs_queued`) | 1,913 (the sweeps came on top of unfinished runs of F2) |

### F4: two imports of 6,000 pages at once

| | Import 1 | Import 2 |
|---|---|---|
| Upload and read | 15 s | 15 s |
| The run | about 552 s (`done`) | about 552 s (`done`) |
| Pages a second | 10.9 | 10.9 (21.8 in all) |
| Pages, versions, files, comments in the file / in the space | 6,000 / 16,219 / about 3,030 / about 1,510, equal | 6,000 / 16,287 / about 3,030 / about 1,510, equal |
| Memory of the app, highest | 137 MiB over the whole series in the app container, which runs the import jobs (budget 256 MiB); the backup worker 13 MiB, PostgreSQL 3.0 GB, the virus scanner 968 MiB | |
| Events and notifications made | no event or notice per page: `import.started`, `read` and `mapped` 2 each; 6,092 `attachment.scan_passed` (the scanner worked the imported files; at most 1,197 files waiting, oldest 119 s, empty at the end); 1,233 notifications, all from the people's own saves | |
| People: page p95 / publish p95 / busy during | 353 ms / 803 ms / 0% (1 answer of 503) | |

### F5: the scanner

| Rate | Uploads | Oldest file waiting, max | Queue empty after the end | Upload p95 | Test file | Clean file |
|---|---|---|---|---|---|---|
| 1 a second | 4 minutes | 4 s (6 files waiting at the most) | yes | 262 ms (p50 105) | rejected in 4.2 s | passed in 3.2 s |
| 2 a second | 2 minutes | 5 s (11 files waiting at the most) | yes, empty at the end | 279 ms (p50 99) | | |

People: page p95 78 and 86 ms, publish p95 146 and 52 ms, busy 0. The scanner's own capacity was about 6.3 files a second in a dry run.

### F6: tokens and `/mcp`

200 script tokens and 200 assistant tokens, 3 minutes. 977 `token.used` audit events.

| Route | p50 / p95 | Errors | 429 | Same read by session, p50 |
|---|---|---|---|---|
| API with a script token, page | 34 / 93 ms | 0.12% (14 answers 503 over all routes) | 0 | 30 ms |
| API with a script token, search | 147 / 353 ms | | 0 | 163 ms |
| `/mcp` tool call, `get_page` | 41 / 147 ms | | 0 | API call 34 ms |
| `/mcp` tool call, search | 158 / 314 ms | | 0 | API call 147 ms |

People: page p95 70 ms, publish p95 106 ms, busy 0.

### F7: editing together

| Editors | Pages | Joined | Refused | Changes seen | Latency p50 / p95 / max | Stores a second | Problems |
|---|---|---|---|---|---|---|---|
| 100 | 25 | 100 | 0 | 16,827 (5,721 typed) over 180 s | 3 / 6 / 71 ms | not measured | 0 |

Beside the editors: page p95 53 ms, publish p95 124 ms, busy 0.

### F8: everything at once

8 minutes: 50 people, 20 events a second, rules on 30 spaces, signed calls, scanner uploads, 200 + 200 tokens, 100 editors, the scheduled rules. 408 virtual users at the most.

| Page p95 | Publish p95 | Busy, page / draft / publish | 429 | Checks passed | Recovery | Lag of each consumer, max (gauge) |
|---|---|---|---|---|---|---|
| 3,540 ms (p50 654) | 2,562 ms | 13.1% / 1.4% / 0% | 0 | 100% (42,938) | `/readyz` was 200 at the first sample after the end; it had answered 503 during the whole series | automation 16 s, notifications 360 s, webhooks 6 s, collab 1 s |

The collab editors in F8: 100 joined, 0 problems, latency p50 4 ms, p95 12 ms, max 3,382 ms, 39,800 changes seen. Rule runs unfinished at the end: 7,813. About 5,100 ended `skipped` when the rules were switched off, and about 2,700 went with the removed rules of the signed calls (their jobs failed, below); none was left after about 2.5 minutes. 3,676 jobs of rules failed during the window (995 at the end of F2 and 2,681 at the end of F8): jobs still queued when the rules of the signed calls were removed, which removes their runs with them; the failed jobs show as "the job failed" and count in `kenwerk_jobs_failed_7d`. The step of F8 that maps and runs a third import did not run: the tool fell over on a 503 answer (fixed in the scripts afterwards), so the plan's single import beside F8 is not measured; F4 measured two.

## G3: the hard reset (spec 068)

| Step | Time (UTC) | |
|---|---|---|
| G3 load began (`g3-start`) | 11:51:09 | 50 people, 20 events a second, rules, the scanner, `ACKS=1` |
| PostgreSQL restarted (`docker compose restart`) | 11:52:10 | fast shutdown at 11:52:11, the container started again at 11:52:23. The shutdown did not finish ("database system was interrupted; last known up at 11:51:46"), so PostgreSQL began crash recovery and answered "the database system is starting up" for as long as the log shows, until the reset |
| Last publish acknowledged | 11:52:20 | 200 acknowledged in the 10 s before 11:52:00, 119 before 11:52:10, 16 before 11:52:20, none after |
| Reset in Proxmox | 11:53:38 (the machine's own journal ends at 11:53:31) | `qm reset` of the app machine, 78 s after the PostgreSQL restart, while PostgreSQL was still in crash recovery: the app logged 4,226 failed session lookups and 15 "database unreachable" readiness checks in that time |
| Login prompt | 11:54:07 | the machine answered ssh 27 s after the reset |
| `/readyz` 200 | 11:56:44 | 3 min 6 s after the reset, 4 min 20 s after the PostgreSQL restart; crash recovery came first |
| Consumers at the head | at or before 11:59:21 | zero events behind at the first check of `g3-check.sh` |

So the test did two faults in a row: PostgreSQL was shut down uncleanly under load, and the machine was reset while PostgreSQL was recovering from that. It did not reset a machine that was serving: every publish acknowledged (2,581, on 2,282 pages) was acknowledged before 11:52:20, and PostgreSQL was down or recovering for the 78 s before the reset. The first fault is a test of PostgreSQL's own recovery; the second adds a reset in the middle of it. A reset of a serving machine, with acknowledged work still in cache, was not tested. The load tool saw 26,438 requests in 488 s, 60.4% of them failed (5,001 answered 503 and the rest were refused connections while the machine was down), and 70 sign-ins failed.

`g3-check.sh`:

| Rule | Breaches |
|---|---|
| L1 a gap between positions | 0 |
| L1 head is not the last position | 0 |
| L2 a cursor past the head | 0 |
| L2 a retry without its event below the cursor | 0 |
| L3 an event waiting over a minute | 0 |
| L4 an event without its delivery row | 0 |
| L4 the witness is missing or switched off | 0 |
| G3 a page with fewer new versions than acknowledged publishes | 0 |
| G3 a page with fewer save events than acknowledged publishes | **215** as the script counts; **0** on the pages not under document control (see below) |
| G3 a save event some consumer has not passed | 0 |
| G3 a save event still waiting for a retry | 0 |
| G3 a save event without its delivery row | 0 |
| G3 failures recorded since the window began | 0 |
| F1 a run of a rule still queued or running two minutes after the app was ready | **2** (both still `running` at 12:22) |
| F2 a job of a rule queued over two minutes after the app was ready | 0 |
| F3 a file the scanner holds without its attachment | 0 |
| `kenwerk events check` | holds: no gap, no cursor past a lost event, nothing waiting long |
| `kenwerk audit verify`, and its time | OK, 12 s, 376,397 events and 40 signed checkpoints |

Row 9 is a fault of the test, not a lost event. Before G3 the test put a tenth of the pages under document control (`measure.sh control`, 7,260 pages); a save of a controlled page creates a version and makes no `page.published` event. The 246 acknowledged publishes without an event are all on controlled pages (272 acknowledged publishes were on controlled pages). On the pages not under control, the 2,309 acknowledged publishes have exactly 2,309 `page.published` events. `ledger.sql` now leaves controlled pages out of that row; the same check re-run on the data of the window at 12:14 reads 0 for the row, with every other row unchanged (F1 still 2).

Acknowledged publishes: 2,581 on 2,282 pages; all 2,581 have their version.

The second ledger, outside the database, did not check G3. The receiver on the load machine holds one line for each delivery it got (4,868 at 12:06, 5,618 at 12:22), and the same number is `delivered` in `webhook_deliveries`. But deliveries to the endpoint go at a flat 250 every 5 minutes (50 a minute) through the whole window, and 64,020 rows were still `waiting` at the end, so the deliveries of the G3 events had not been sent when the check ran. The events of G3 are checked through the database ledger only.

At the end of G3: 52 files waiting for the scanner and 1 rejected; 4 jobs of rules `running`; 2,570 runs of rules since the window began, 0 failed.

Watched afterwards, on the idle machine:

- The scanner did not scan between 11:52:11 (its last verdict) and 12:22:09, 30 minutes later, 28 min 31 s after the reset. At 12:22:09 it scanned the 52 waiting files in one go (52 `attachment.scan_passed`); none was lost. The mark "no file of the scanner is stuck" is missed by that wait. Its periodic task had taken its turn at 11:52:06, four seconds before the PostgreSQL restart.
- Delivery of webhooks resumed as soon as the app was ready (deliveries to the receiver went on in the 11:55 to 12:00 minutes).
- The 4 jobs that were `running` had started between 11:52:08 and 11:52:10, in the second before PostgreSQL's shutdown. Two runs of rules and the four jobs were still `running` at 12:22, 30 minutes after the PostgreSQL restart, with no sign of progress; the two runs are the 2 breaches of the F1 row. No run was queued behind them. Whether the reset or the PostgreSQL restart left them there was not separated: the test did the two faults in a row.

## Post-quantum signatures and the audit chain (PQ1)

| | |
|---|---|
| Algorithm of the checkpoints, before and after (`crypto-start.json`) | `slh-dsa-shake-256s` (FIPS 205, category 5, signature 29,792 bytes) from sequence 2 on; the installation's first key is `ed25519` for sequence 1. The checkpoints of the window were signed with `slh-dsa-shake-256s` |
| Checkpoints made in the window; expected about one in five minutes | 19 between 10:21 and 11:56 (one about every 5.1 minutes) |
| Sealing lag, highest (`monitor.seal`) | 39 s in B5 (the open transaction); 3 s or less elsewhere |
| Unsealed audit events, highest | 2,834 (B5); 73 (F6); 47 (F8) |
| Audit events in all at the end; `audit verify` time | 376,401 at 12:07; 376,397 verified in 12 s |
| Upload p95 against the second test | 204 ms in L1 and 183 ms beside the scanner; the second test is not compared: another build and machine |

The budget holds: lag far under 10 minutes, every checkpoint signed with the new algorithm, `audit verify` OK.

## Events by type (spec 068, 1.4 and 5.4)

Counted with `measure.sh events`, from `outbox_events` and `event_log`, so each event once. The model of spec 068 assumed about 5 a second at 5,000 people, 10% active. Events a second; B3 counts the 5 and the 20 a second runs together; F1 counts F1 and its 30-space part together.

| Type | L1 (50) | L2 (200) | B3 (5 and 20) | F1 | F8 | G3 (11:51 to 11:59) | B5 | Notifications per event, mean / most (B3) |
|---|---|---|---|---|---|---|---|---|
| `page.published` | 0.291 | 1.032 | 11.872 | 17.313 | 15.719 | 4.746 | 20.948 | 2.19 / 8 |
| `page.working_changed` | 0 | 0 | 0 | 0 | 0 | 0 | 0 | |
| `page.labelled` | 0 | 0 | 0 | 7.301 | 6.273 | 1.561 | 0.592 | 0 |
| `comment.created` | 0.207 | 0.719 | 0.133 | 0.117 | 0.108 | 0.063 | | 2.06 / 6 |
| `auth.login_succeeded` | 0.199 | 0.791 | 0.471 | 0.856 | 0.550 | 0.220 | 0.132 | 0 |
| `attachment.uploaded` | 0.028 | 0.186 | 0.021 | 0.028 | 0.916 | 0.224 | | 0 |
| `import.*`, `space.imported` | | | | | 0.004 (2) | | | |
| other types | `attachment.scan_passed` 0.028 | `attachment.scan_passed` 0.186 | `attachment.scan_passed` 0.021 | `rule.*` 0.19, `attachment.scan_passed` 0.028 | `token.used` 4.776, `rule.*` 0.29, `attachment.scan_passed` 0.916 | `attachment.scan_passed` 0.118, `rule.secret_replaced` | `page.created` 6.947, `page.released` 6.224, `template.*` 0.16 | |
| **All** | 0.753 | 2.913 | 12.518 | 25.831 | 29.552 | 6.9 | 35.007 | 2.10 / 8 |

What the people alone make fits the model: 50 active people made 0.75 events a second and 200 made 2.9. Take away the sign-ins, which happen once at the start of a series (50 and 200), and it is 0.55 and 2.1 a second, about 0.011 events a second per active person, so 500 active people would make about 5.5 a second on this mix. That is the model's 5, and the 20 a second of B3 is about four times it. The G3 column is short of the 20 a second the writer was meant to make because the machine was down for most of the series.

What this says for the decision on NATS: through PostgreSQL the sequencer kept its lag p95 under 600 ms at 19.5 events a second on one 8-vCPU node, with the queue at 0.53% of database time at 5 a second. The consumers of notifications and webhooks are the ones that lag at four times the model (p95 9.8 s and 1.5 s), and an open transaction of 13 minutes pushes every consumer's lag to minutes without losing an event. The sequencer alone does not decide against PostgreSQL; the consumers' budgets are what to look at. The decision is the product owner's.

## The waves since the second test

Single-person measurements by `probe.py`, while the event writer ran at 20 a second and the transaction of B5 was open (11:36 to 11:50). Median of seven after one warm-up; the dump's numbers are from `docs/operations/limits.md`. The server answered `/readyz` 503 during part of this time, so these are numbers under load, not of a quiet server.

### The feed and quick search (PF, DC1)

| Request | Budget | On the dump | Member, server | Watcher of every page, server |
|---|---|---|---|---|
| Feed, recent | 150 ms | 43 / 35 ms | 2,772 ms | 4,722 ms |
| Feed, for you | 500 ms | 73 / 390 ms | 232 ms | 3,876 ms |
| Feed, popular | 250 ms | 187 / 107 ms | 366 ms | 433 ms |
| Quick search, common word | | 42 to 73 ms | 337 ms (max 1,099) | |
| Quick search, mid word | | | 324 ms (max 1,357) | |
| Search, common word | | 28 to 69 ms | 143 ms (max 163) | |

### Document control reads (spec 064)

A tenth of the pages under control by `measure.sh control` (5,811 approved, 1,099 draft, 350 obsolete), as on the dump. Budget: a controlled read at most 5 ms over an ordinary one.

| Request | On the dump | Reader, server | Author, server |
|---|---|---|---|
| Open an ordinary page | 6.4 to 8.1 ms | 57.6 ms | 46.0 ms |
| Open a controlled page | 8.0 to 10.5 ms | 36.4 ms | 46.0 ms |
| Tree of the space | 17 to 19 ms | 59.1 ms | |
| Files of the space | 81 to 134 ms | 341 ms (max 1,285) | |
| Search, common word | 51 to 69 ms | 175.8 ms | |

The controlled read costs no more than the ordinary one (the budget holds); the absolute numbers are those of a loaded server.

### Publishing runs (spec 073)

S0000, the largest space, paired with a new published space and released whole.

| What | Budget | Development toolbox (PB2) | Server |
|---|---|---|---|
| Release screen | 100 ms at 5,000 pages | 61 to 107 ms | not measured (the probe fell over on a 503) |
| Preview of the whole space | 2 s per 1,000 pages | 150 to 190 ms at 2,001 | not measured |
| Pages and batches | | 2,001 in 9 batches | 5,253 pages |
| The run | at least 50 pages a second | 27 a second | 13.6 a second (5,253 pages from 11:39:11 to 11:45:38 by the job table, under 20 events a second and the open transaction); the mark is missed |
| Second preview, nothing to do | 2 s | 25 ms | not measured |

### Guided template sets (spec 074)

In S0010.

| What | Budget | Development toolbox (GT1) | Server |
|---|---|---|---|
| Dry run, 10 pages | 150 ms | | 2,343 ms (the first call) |
| Set of 10 pages, p95 of 20 | 300 ms | | 2,507 ms (median 1,382) |
| Dry run, 100 pages | 1 s | | 34 ms |
| Set of 100 pages, in the background | 3 s | | 5.3 s (state `done`) |

### The security overview and the banner

| Request | Budget | Server |
|---|---|---|
| Security overview, cold | not measured at 5,000 accounts | 99 ms |
| Security overview, warm | 20 ms | 4.7 ms (holds) |
| Attention list | | 43.6 ms |
| Header and footer, warm | no statement beyond the session check | 3.8 ms; 2.7 ms median of 20 reads. The count of statements per request was not taken |

## What this means

- G2: through PostgreSQL the events keep up at the model (5.4 a second) and the queue takes 0.53% of database time. At four times, the sequencer holds (p95 594 ms) and the notifications and webhooks consumers do not (p95 9.8 s and 1.5 s). The people feel it: page p95 1.3 s and publish p95 1.5 s at 20 events a second, against 121 ms and 114 ms at 5. A transaction held for 13 minutes delays every consumer by up to four minutes and loses nothing.
- G3: an unclean PostgreSQL shutdown and a reset during its recovery lost no acknowledged publish (all were acknowledged before the shutdown, so a reset of a serving machine remains untested). The two rows that read BREACH are a ledger that counted controlled pages (fixed in `ledger.sql`; 0 on a re-run) and 2 runs of rules still `running` after the reset. Around the faults the scanner started 28.5 minutes after the reset and 2 runs of rules stayed `running` (see the end of the G3 section).
- L1: holds on every mark with room: page p95 97 ms against 300, publish p95 187 ms against 500.
- L2: holds; the app turns away mostly search and quick search (24% of requests) and keeps reading, drafting and publishing at 0% busy, and recovers by itself.
- The features (F1 to F8): F3, F5, F7, the signatures of F2, the token calls of F6 and the data of F4 hold their marks. F1 does not: at 13.7 runs a second (three times the plan) a run waits a minute to two minutes for one of the 4 job slots, the people's page p95 rises to 3 s, and the backlog spills into the series after it; the plan's 4 a second was not tested at its rate. The incoming address answers p95 982 ms beside that backlog. F4 holds the import marks and misses the people's (page p95 353 ms, publish p95 803 ms). F8 is a load past the point where the app answers 13% of the reads with 503; it holds nothing wrong and recovers at once.
- `/readyz`: it answered 503 for 153 samples of 8 s (about 20 minutes of the 94) from B3 at 20 events a second on, all of F8 and 5 minutes of B5; each time it was 200 again at the next sample after the load ended.
- PQ1: holds.
- The waves: the document-control read costs nothing extra; the feed's "recent" and the watcher's feed are far over their budgets on this server under load (2.8 s and 4.7 s against 150 ms); the whole-space release ran at 13.6 pages a second against a mark of 50; the template-set probes are over their marks; the security overview is far under its mark.
- For `limits.md`: 50 people on one node of 8 vCPUs: 30.7 requests a second, page p95 97 ms. 200 people: 116.6 requests a second, 24% of them turned away (search), PostgreSQL at 6.9 cores. 20 events a second: the gauge of acquired database connections reaches 20, and it did in every series that ran with 20 events a second. Imports: 6,000 pages in about 9 minutes each, two at once, memory 137 MiB. Scanner: about 6 files a second. Webhook delivery, for the installation as a whole and not per endpoint: 50 a minute, so with one endpoint that takes every type, 64,000 deliveries were waiting at the end of the window. Memory at the peak of the window: PostgreSQL 3.6 GB, the virus scanner 969 MiB, the app 240 MiB, the editing service 163 MiB.

## What this run could not prove

- A power cut: a VM reset is a crash of the guest; what the host had cached survives it. And this reset came 78 s after PostgreSQL had been shut down uncleanly, so no reset of a serving machine with acknowledged work in cache was tested.
- The second ledger of G3 (what the receiver got against the events): deliveries are 64,000 rows behind, so the receiver could not be compared with the events of G3.
- A worker stopped for an hour (B5): not in the window.
- LISTEN across a failover and through HAProxy (B4): one node only.
- The soak of 24 hours (L3), the restore of 10 GB (U5), backups under load.
- Real browsers; real editors with a real keyboard; a real Confluence export (only generated data was used).
- Suggest mode, the signed incoming address, sweeps over a scope: not built.
- An upgrade from an older release: the rename makes every installation from before start fresh.
- Many addresses: every simulated person comes from one address, so limits per address were not looked for.
- The release run, the import beside F8 and the release screen on the server: the probes fell over on a 503 answer; the scripts retry now, and the release run is measured only by the job table.
- F2 and the start of F3 on a clean queue: the queue left by F1 made them slower.
- The reset test beyond 30 minutes: the 2 runs of rules still `running` at 29 minutes were not watched to their end.

## Files

The outputs of the window, kept off the repository: the k6 summaries, `monitor.*`, `marks.csv`, `measure.sh` outputs, `g3-check.txt`, `acks.csv`, `received.csv`, `rule-calls.csv`, the probes' JSON.
