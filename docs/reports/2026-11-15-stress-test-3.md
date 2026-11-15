# Stress test 3: events through PostgreSQL, a hard reset, and beta L1 and L2

Date: 2026-11-15, one hour, on the test server of the [first](2026-11-10-stress-test.md) and [second](2026-11-12-stress-test-2.md) tests. The plan: `scripts/stress/third/RUNBOOK.md`.

Written for: the people who build and run Diffluence, and the product owner, who decides on NATS (spec 068) and on the beta (`docs/beta-criteria.md`).

This is a self-test by the people who built the app. A limit that was not reached is written as "not reached at N", which never means safe.

## The machines and the build

| | |
|---|---|
| App machine | vCPUs, memory, disk; PostgreSQL 16 by Compose with `compose.stress.yaml` |
| Load machine | vCPUs, memory; k6 version |
| Build | main `950b50f` |
| Migrations | from to, how long; `--without-backup` |
| Data at the start (`measure.sh preflight`) | people, spaces, pages, versions, files, notifications, database size |
| Disk cache of the app machine in Proxmox | |
| `ANALYZE` | seconds |
| Events | NATS until the switch at; drained at |

## Results in short

| Question | Mark | Result |
|---|---|---|
| G2: B3 and B5 on the server | lag p95 under 1 s at four times the model; queue under 2% of database time | |
| G2: the drain | `nats_drained_at` set | |
| G3: hard reset under load | every row of `g3-check.sh` holds | |
| Beta L1 at 50 people | busy under 1% for reading and saving; page p95 at most 300 ms; publish p95 at most 500 ms; no wrong answer | |
| Beta L2 at 200 people | nothing lost or wrong; no save failed; search turned away before reading; recovery by itself | |

## Beta L1 and L2

Each level 4 minutes, `SCENARIO=level`, events through PostgreSQL. "Busy" is the share answered 503 by the order of work of spec 031.

| Active people | Requests a second | Busy, page | Busy, draft | Busy, publish | Page p50 / p95 | Publish p50 / p95 | Search busy | Checks passed | PostgreSQL CPU, peak |
|---|---|---|---|---|---|---|---|---|---|
| 50, second test | 12 | 30% (all routes) | | | 484 ms / 3.0 s | 107 ms / 2.0 s | | | 8.0 |
| 50, this test | | | | | | | | | |
| 200, first test | 115 | 48% (all routes) | | | 35 / 340 ms | 63 / 142 ms | | | 7.8 |
| 200, this test | | | | | | | | | |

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
| PostgreSQL restarted (`break.sh pg-restart`) | 50 people and 20 events a second | back in s; failed checks; events lost (G3 rows) |
| A worker stopped for an hour | | not run: it does not fit in the hour |

### The drain

| | |
|---|---|
| Switched at | |
| `events status` at the switch, after L2, at the end | |
| `nats_drained_at` | |

## G3: the hard reset (spec 068)

| Step | Time | |
|---|---|---|
| G3 load began (`g3-start`) | | 50 people and 20 events a second, `ACKS=1` |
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
| `diffluence events check` | |
| `diffluence audit verify` | |

Acknowledged publishes: of pages. Deliveries received by the receiver on the load machine, a ledger outside the database: in the window, against delivery rows.

## Events by type (spec 068, 1.4 and 5.4)

Counted with `measure.sh events`, from `outbox_events` and `event_log`, so each event once. The model of spec 068 assumed about 5 a second at 5,000 people, 10% active.

| Type | L1 (50) a second | L2 (200) a second | B3 at 20 | G3 | Notifications per event, mean / most |
|---|---|---|---|---|---|
| `page.published` | | | | | |
| `page.working_changed` | | | | | |
| `comment.created` | | | | | |
| `auth.login_succeeded` | | | | | |
| `attachment.uploaded` | | | | | |
| other types | | | | | |
| **All** | | | | | |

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

## What this means

- G2:
- G3:
- L1:
- L2:
- The waves:
- For `limits.md`:

## What this run could not prove

- A power cut: a VM reset is a crash of the guest; what the host had cached survives it.
- A worker stopped for an hour (B5): not in the hour.
- LISTEN across a failover and through HAProxy (B4): one node only.
- The soak of 24 hours (L3), the restore of 10 GB (U5).
- Real browsers.

## Files

The outputs of the hour, kept off the repository: the k6 summaries, `monitor.*`, `marks.csv`, `measure.sh` outputs, `g3-check.txt`, `acks.csv`, `received.csv`, the probes' JSON.
