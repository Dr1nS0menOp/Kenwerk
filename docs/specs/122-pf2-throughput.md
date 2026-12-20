# 122: PF2, throughput and latency after stress test 3

Status: draft. This is a study and a plan; nothing here is built yet.
Phase: blueprint 04, "Carrying the load" (ARC-233 to ARC-239). This spec follows specs 031, 061 and 068, and comes before stress test 4.

## Problem

Stress test 3 (`docs/reports/2026-12-14-stress-test-3.md`, branch `stress-3`) ran on main `ea8314d`, on the 8-vCPU test server with the seeded data of 5,000 people. Beta L1 holds with room to spare. Eight marks were missed, and this spec covers those eight:

| | Miss | Measured | Mark |
|---|---|---|---|
| M1 | Rules on edits, and the incoming address | At 13.7 runs a second a run took 63 s at p50 and 133 s at p95. Notifications lag p50 rose to 9.6 to 24 s and p95 to 17 to 56 s while rules were busy. The incoming address answered at p95 982 ms | Run ends within 5 s at p95 at 4 runs a second; incoming p95 100 ms |
| M2 | Notifications consumer lag | p95 9.8 s at 19.5 events a second. With a transaction held open (B5) p95 was 207 s. The sequencer was 594 ms in B3, but 62 s in B5 | p95 1 s at four times the model (spec 068, D9) |
| M3 | The "recent" feed | 2.8 s for a member and 4.7 s for a watcher of every page, during B5 | 150 ms |
| M4 | Search at L2 (200 people) | 24% of requests answered 503, mostly search and quick search. Page, draft and publish stayed at 0% | Beta L2 holds, as designed; the miss is capacity at the model |
| M5 | Whole-space release | 13.6 pages a second | 50 pages a second (spec 073) |
| M6 | An import beside the people | Page p95 353 ms, publish p95 803 ms | 300 ms and 500 ms |
| M7 | The pool | 20 of 20 connections acquired in every series at 20 events a second | Background work never takes the connections saving needs (stress test 3, F3) |
| M8 | `/mcp` search | 11 ms more than the API call | 10 ms |

Out of scope, because wave FX19 is fixing them now: webhook delivery, readiness, leases, stuck runs, the stop grace of PostgreSQL and backup consistency. Where this design touches them, it says so (see "Working beside FX19").

The load-budget rule (ARC-238, ADR-036) asks for room for four times the database work of the model of 5,000 people. This spec gives every budget at the model and at four times. It claims nothing for 5,000 people that has not been measured.

## How this study was made

- **Code.** Every cause is read from main `ea8314d`, the build stress test 3 measured, which is also the base of this branch. Citations are `path:line` under `internal/`.
- **The test's own files.** The runbook, `load.js`, `event-lag.sql` and `hold-open.sql` are on branch `stress-3`. They show what each series loaded and how each lag was counted.
- **Plan shapes, not timings.** The dump of the seeded data that spec 061 used is not available to this study. The plans below come from a throw-away PostgreSQL 16 holding the generated data of `scripts/stress/bench-data.sql` (5,000 people, 60,000 pages, 120,000 versions), plus rows added for each question. Generated data is too even to give real timings (spec 061, "Why"), so these runs show only which plan PostgreSQL picks and how much it reads. Every timing that matters goes on the list for stress test 4. They were run with `plan_cache_mode = force_custom_plan` and `jit = off`, as the pool sets them (`db/db.go:54`, `:58`). `bench-data.sql` leaves `pages.current_version` at 0, a column added after the script was written (spec 064), so the study set it to the newest version first.
- **The machine.** PostgreSQL CPU is the limit on the test server: 4.3 cores at L1, 6.2 at 20 events a second, 6.9 at L2, of 8. Any fix that only moves waiting from one queue to another inside the same 8 cores does not count as a fix here.

## What the misses share

Four causes run through most of the eight misses.

1. **One pool for everything, with shares for requests only.** The pool holds 20 connections (`db/db.go:40`). Admission divides those 20 among requests: saving all 20, reading 15, search and reports 5 (`httpapi/admission.go:118`). Background work takes connections from the same pool with no share and no gate. That covers 4 job slots, 16 consumer lanes and 4 retry loops on the event path, the sequencer, the audit sealer, mail and 48 periodic tasks (`app/app.go:610-642`, `:835-908`). Background acquires also wait without a limit (`db/db.go:195-197`). So the reserve that admission keeps for saving can be taken by background work, and `/readyz` says busy whenever all 20 are taken, whoever holds them (`app/app.go:560`). No metric shows how long anyone waits for a connection.
2. **Work done one item at a time, one statement at a time.** Several hot paths run many small statements per item, each on its own acquire, many as separate commits:
   - a notification costs 9 statements per recipient;
   - a release costs 46 to 65 statements per page;
   - a rule run costs about 50.

   Each statement is planned again, because of `force_custom_plan`. Under load the fixed cost per statement (acquire, round trip, planning, commit) is what limits throughput.
3. **Shared FIFO queues without classes.** Rules, page copies and template sets share the same four job slots with imports, exports and releases (`jobs/jobs.go:283-295`). The four lanes of a consumer handle one event at a time, in order (`events/consumer.go:143`).
4. **Stress test 3 mixed causes together in places.** B5 held a transaction open while a 5,253-page release ran (runbook 1:28 to 1:41), so the lags of B5 belong to both. The F1 step meant to make 4 runs a second made 13.7. `event-lag.sql` counts lag from the start of the transaction that wrote the event. For a release that writes its events inside long transactions, that start can be a minute before the commit.

The design below works on all four causes, and stress test 4 separates what test 3 mixed together.

---

## M1: rule runs wait for a job slot, and the incoming address is slow

### Cause

- **Slots.** One worker runs 3 general slots plus 1 slot for short jobs only (`jobs/jobs.go:285`, `:288-295`). This is a constant: no setting changes it. `automation.run` is a short kind. Imports (`markdown_import`, `import_read`), exports, `release.run`, `publishing.start`, `release.verify` and `site_build` are long kinds and may take the 3 general slots. Every slot takes the oldest queued job of the kinds it accepts (`jobs/jobs.go:208-224`). So while two imports and a release run, every rule run of the installation goes through one slot.
- **One job per run.** The consumer starts one `automation.run` job for each matched rule (`automation/match.go:180-215`). The job of a run with a label and a notice costs about 50 statements (the model of spec 121) on separate acquires, outside any transaction (`automation/run.go:87-143`). Its steps save progress after each step (`automation/run.go:417`).
- **Uncached reads at every start.** Each start reads:
  - the experimental switch, the space's feature and the runs cap from `settings` and `space_features`, uncached (`automation/match.go:167-176`, `automation/service.go:1087-1096`);
  - the cap itself, `SELECT count(*) FROM automation_runs WHERE rule_id = $1 AND created_at > now() - interval '1 hour' AND state <> 'skipped'` (`automation/match.go:232-233`). The test set the cap to 10,000 runs an hour, so this count reads up to 10,000 rows per start. On generated data it read 7,200 rows (1 ms quiet, `automation_runs_rule_idx` filtered on the heap).
- **The claim.** On generated data with 2,000 queued runs and 30,000 finished jobs, the claim reads the partial index `jobs_queued_idx` (`db/migrations/0004_attachments_trash_search.sql:80`) as a bitmap of 32,002 entries, fetches 2,002 rows and sorts them all to take one: 517 buffers per claim. Its cost grows with the length of the queue.
- **Two gauges scan the table.** The gauge of `/metrics` counts failed jobs of 7 days with a sequential scan of `jobs` (`app/gauges.go:47`); health facts run the same count. At one run a second, 30 days of finished runs are about 2.6 million rows, and the scan covers all of them.
- **Service rate.** The report's own waits give the best reading:
  - Steady arrivals into a FIFO that drains more slowly than they come give waits that grow evenly from zero. With arrivals λ = 13.7 a second for 180 s and a longest wait of 134 s, the drain is about 13.7 × 180 / (180 + 134) ≈ 7.9 runs a second. The median wait of such a ramp is half the longest, 67 s, against the 63 s measured.
  - So the four slots carried about 8 runs a second, and a run held its slot about 0.5 s.
  - Two other readings disagree with this one. Runs done over the whole of F1 (2,629 plus 299 in about 300 s) give about 9.8 a second, but the "done" counts were read after the backlog drained. The peak queue of 2,144 gives about 1.8 a second, but it fits a peak that fell after the step, when the 30-space step added its runs. Stress test 4 measures job duration and queue length directly.

  At 0.5 s a run, 4 runs a second need 2 of the 4 slots. That holds while no long job runs, and fails as soon as two imports and a release hold the 3 general slots, because one slot then carries 2 a second.
- **The step's rate.** The F1 step set rules on 6 of 30 writable spaces and expected a fifth of the edits. The writer picks from `writable_pages` evenly (`load.js:286`), and the seeded space sizes fall off as 1/rank^0.8. So the 6 spaces chosen likely hold far more than a fifth of the writable pages, which would explain 13.7 a second instead of 4. This is not checked; stress test 4 chooses the spaces by their measured share (see "Stress test 4").
- **The incoming address** (`httpapi/handlers_rules.go:53`, `automation/match.go:302-319`):
  - It is admitted as a save, because it is a POST.
  - It runs 7 to 9 statements: the token lookup, the rule load with two subqueries over `automation_runs` (`automation/service.go:182-190`), three to five uncached settings reads, and the start transaction with the cap count.
  - It waits on nothing of the job queue. Its p95 of 982 ms came beside a queue of 2,000 to 3,000 runs, with the pool at 20 of 20 and page p95 at 2.1 s. So acquire waits and the count, both shared with everything else, are the likely cause. Stress test 4 checks this with the pool's wait metric (PF2a).
- **Notifications lag while rules run.** A label step writes `page.labelled` (7.3 a second in F1) and a notice step delivers a notification through the same path as M2. So the rules add events and recipients to the notifications lanes, which are already the slowest consumer (M2).

### Options

| Option | Gain | Cost or risk |
|---|---|---|
| A. More general slots, or a setting for them | Simple | Moves the wait into PostgreSQL at 6+ cores; long jobs can still take every slot |
| B. Job lanes by class: `rules` (automation), `short` (copies, template sets), `long` (imports, exports, releases, site builds), each with its own slots | A rule never waits behind an import; each class can be sized | A change to `jobs.go`, which FX19 changes now |
| C. A run claims and runs several queued runs of rules in one job (up to 20, or 2 s of work) | Amortises claim, acquires and commit; shorter queue | A failing run must not fail its batch; each run keeps its own state |
| D. Run cheap rules inline in the `automation` consumer | No queue | Ties the consumer's lag to run time; the Runs tab and retries depend on the job model |
| E. Cheaper runs: settings and feature reads once per run from a cache keyed by the settings generation; the cap from an index that holds `state` (or a partial index without skipped runs), counted only up to the cap; a lighter rule load for a run | Fewer statements on every start and every hook | One migration (an index), expand-only |
| F. Indexes for the gauges: a partial index on failed jobs, so the count of 7 days reads only those | The scrape costs a few rows | One migration |

### Recommendation

B and E, plus F. C only if stress test 4 shows the `rules` lane short.

- **Lanes** (B): `rules` gets 4 slots, `short` 1 and `long` 2. That is 7 per node in all, set as constants until stress test 4 shows the right sizes depend on the machine (D3). These carry the fix: at about 0.5 s a run, 4 slots that no long job can take carry 8 runs a second, twice four times the model.
- **Cheaper starts** (E): the settings and feature reads come from the cache, and the cap is counted from the index, stopping at the cap (`LIMIT cap`).
- **Gauge indexes** (F).
- **Batched claims** (C) are the riskiest piece of the largest wave. They wait: if stress test 4 shows the `rules` lane falling behind at 4 runs a second, a slot of that lane would claim up to 20 queued runs at once with `FOR UPDATE SKIP LOCKED` and run them in turn, each recorded alone, as today.

D is not chosen, because the Runs tab, the retry of a run and the guard against a long chain all rest on a run being a job of its own.

### Load budget

Model: 1 run a second (spec 121). Four times: 4 a second. The class is background work, in the work pool of M7.

| | Budget | Today |
|---|---|---|
| Statements of a start (per matched rule) | at most 4, one transaction | 7 to 9 |
| Statements of a run with a label and a notice | at most 30 | about 50 |
| Database time of such a run, on the dump in development | at most 15 ms | not measured |
| Job claim | at most 50 buffers with 2,000 queued | 517 |
| Run ends, from the event, p95 | 5 s at 4 a second, with two imports and a release in the long lane | 133 s at 13.7 a second |
| Incoming address p95 | 100 ms at 4 calls a second beside 4 runs a second | 982 ms |
| Database share of rules at four times | 4 × 15 ms = 60 ms a second, under 1% of the cores | |

### Proof in stress test 4

- **F1 at 4 runs a second.** The rule spaces are chosen so the step really makes 4 (see "Stress test 4"). Record:
  - run duration per kind, and queue wait per kind (PF2a);
  - run end p95;
  - the `automation` lag from `sequenced_at`;
  - the people's budgets.
- **F1 at 16 a second, past four times.** No mark; the knee is the result.
- **F1 beside F4 (two imports) and a release.** The mark of 5 s at 4 a second must still hold.
- **F2.** Incoming p95 with the pool's acquire wait beside it.

---

## M2: the notifications consumer falls behind

### Cause

- **The lane loop.** Each of the 4 lanes reads up to 100 events (`events/consumer.go:23`, `:128-129`) and runs the handler on each in turn (`events/consumer.go:143`). Events of one page share a lane (`events/sequencer.go:41-42`). At 19.5 events a second, each lane carries about 5 a second, so an event must be handled in 200 ms or the lane falls behind.
- **The handler of `page.published`.** `onPublished` (`notify/fanout.go:213-255`) runs these steps:
  1. It watches the page for its author: `user_preferences`, then an insert into `watches` (`notify/fanout.go:154-163`).
  2. It reads the watchers (`watches/watches.go:231-235`).
  3. It calls `Deliver` once per recipient (`notify/notify.go:124-170`), which:
     - reads the preferences;
     - checks the page with `CheckPage` (`notify/notify.go:101-120`, `permissions/service.go:227`), which runs 7 queries, because the worker has no permission memo (`httpapi/admission.go:201` sets it for reads only);
     - inserts one notification row;
     - for the mail channel, reads the settings and upserts `mail_queue`.

  Every statement takes its own connection and commits on its own with `synchronous_commit` on. Only the cursor commit is asynchronous (`events/consumer.go:174-202`).

  In all, an event costs about 5 + 9N + 2M statements and about N + 2 synchronous commits, where N is the recipients and M those on mail. Stress test 3 counted 2.2 notifications per event on average and 8 at most, so about 25 statements a mean event, and up to about 90.
- **Under load.** At 19.5 events a second the pool was at 20 of 20, PostgreSQL at 6.2 cores, and page p95 at 1.3 s. Each of the 25 statements waits for a connection and for CPU. At 8 ms each, an event takes the 200 ms a lane has. That matches a lane that keeps up at 5 events a second (p95 619 ms) and falls behind at 20 (p95 9.8 s). The webhooks consumer writes one statement per event (`webhooks/webhooks.go:288-309`) and kept p95 at 1.5 s on the same lanes and pool.
- **Fan-out.** Spec 068 (6.4, 7.6) measured one `page.published` to 1,000 watchers at 5.0 to 5.6 s on one lane: 180 to 200 notifications a second.
- **B5 mixed two things.** During B5 the sequencer itself had p50 11.6 s and p95 62 s. The release of S0000 ran inside B5:
  - It makes every twin of a first release in one transaction (`publishing/runexec.go:291-295`, `makeTwins` at `:410`). Each twin writes `page.created` with the `created_at` of that transaction's start (`outbox.Enqueue` takes the column default `now()`, `db/migrations/0001_init.sql:94`).
  - Events by type in B5 show 6.947 `page.created` a second over 780 s, about 5,400, against 5,253 pages released.
  - The batches of 250 pages after it ran about 18 s each.

  So most of the sequencer's B5 lag, and a part of the 207 s of notifications, is the age of the release's own transactions, not the held snapshot. Stress test 4 separates the two (B5 without a release, and a release alone).

### Options

| Option | Gain | Cost or risk |
|---|---|---|
| A. More lanes | Wider | A migration and every cursor at the head first (spec 068, D5); the cost per event stays |
| B. One transaction per event for all its deliveries | One commit instead of N + 2 | A failure retries the whole event, which is already safe (`ON CONFLICT (user_id, source_event) DO NOTHING`, `notify/notify.go:154-158`) |
| C. One set-based check of all recipients through `perm_page_readers` (`db/migrations/0073_reading_joins.sql:40-70`), which is the rule of `perm_visible_pages` asked for one page and many people, held equal to `permissions.Evaluate` by the matrix test | From 7N queries to 1. On generated data: 2.1 ms for 8 people (215 buffers), 22 ms for 1,000 (16,650 buffers), where the per-person check took 5 s for 1,000 (spec 068) | Covers `page.view`; a delivery that needs edit or review rights keeps `CheckPage` |
| D. Preferences of all recipients in one read; the rows in one multi-row insert; mail queued in one upsert per event | From 2N + M to 3 | |
| E. A permission memo for the worker, per event | Halves the per-person queries | Still N round trips |
| F. Handle events of different pages of one batch at once | Wider without a migration | Order per page must hold; more connections at once |

### Recommendation

B, C and D. An event of any size then costs about 8 statements:

1. preferences;
2. the watchers;
3. the readers among them;
4. the auto-watch;
5. the insert;
6. mail;
7. and 8. begin and commit.

That is one synchronous commit, and the time grows with the number of rows, not with round trips. `CheckPage` stays for the rare deliveries that need edit or review rights.

A, E and F are not needed if the budget below holds. A stays the next step if stress test 4 shows a lane at its limit.

The lag mark of D9 is measured from `sequenced_at` for consumers, as well as from `created_at`, so a long writer transaction no longer counts as consumer lag (D8).

### Load budget

Model: 5 events a second, mean 2.2 recipients, 8 at most. Four times: 20 a second. A fan-out of 1,000 watchers is the worst case of one event. The class is background work, in the events pool of M7.

| | Budget | Today |
|---|---|---|
| Statements per `page.published` | at most 10, whatever the number of recipients | 5 + 9N + 2M |
| Synchronous commits per event | 1 | N + 2 |
| Database time per event of 8 recipients, on the dump | at most 10 ms | not measured |
| Event to 1,000 watchers | at most 0.5 s | 5.0 to 5.6 s |
| Lag p95 from `sequenced_at`, at 20 a second beside 50 people | under 1 s | 9.8 s (from `created_at`) |
| Database share at four times | 20 × 10 ms = 200 ms a second, about 2.5% of the cores | |

### Proof in stress test 4

- B3 at 5 and 20 a second, lag per consumer from `created_at` and from `sequenced_at`.
- B2 on the server: one space with 1,000 watchers.
- B5 without a release.
- A release alone at 20 events a second.
- F1 at 4 runs a second, with the notifications lag beside it.
- `TestEventsOnRealData` again on the dump in development (spec 068 B1 and B2), whose B2 stage must show the 0.5 s.

---

## M3: the "recent" feed under load

### Cause

The query is `changesSQL` with `changesTail` (`feed/feed.go:93-103`, `:165-189`). Spec 061 made it walk the versions newest first through `page_versions_recent_idx` (`db/migrations/0007_collaboration.sql:156`) and stop after 20 pages, with the visible set built once as a hash (`feed/feed.go:78-80`). On the dump it took 43 ms for a member and 35 ms for a watcher.

The study found four likely causes, none yet measured on the server:

1. **The plan can lose its newest-first walk.**
   - What happened on generated data: PostgreSQL did not walk newest first. It read every visible version through `page_versions_page_id_number_key` (92,937 rows), anti-joined them against `release_run_pages_twin` with a merge join, and sorted them for the top 20. That took 1,042,009 buffers and 460 ms on a quiet database.
   - The guard: the same query with its candidate versions bounded to the 2,000 newest (`(SELECT * FROM page_versions ORDER BY created_at DESC LIMIT 2000) v`) read 30,363 buffers and took 35 ms. The real-data test that guards the plan (`feed/realdata_plan_test.go:43-48`) forbids `Seq Scan on page_versions` but would not catch this full index scan.
   - The test also passes seven arguments where both queries now take eight (`feed/realdata_plan_test.go:33`, `:131`; `feed/feed.go:256-258`), so it cannot run as written. It skips without `KENWERK_REALDATA_URL`, so `make check` never showed this.
   - What the server held by the end of the window: 191,709 versions, 12,000 imported pages and a release's 5,253 rows in `release_run_pages`. Any of these can change the estimates that pick between the two shapes. A full walk at 191,709 versions, under the load that made page p95 rise fourteen times at 20 events a second, is of the order of the 2.8 s and 4.7 s measured.
2. **A held snapshot and repeated publishes of the same pages.**
   - On generated data, 3,000 publishes on 100 pages under a held REPEATABLE READ snapshot:
     - raised the full walk to 1,270,603 buffers (529 ms);
     - raised the bounded walk from 30,363 to 152,381 buffers (46 ms). Its newest 2,000 versions were now those of the 100 hot pages, and each page row carried versions that could not be pruned.
   - The same 3,000 publishes on another 100 pages with no snapshot held, after a vacuum, left the full walk at 1,121,298 buffers (479 ms) and the bounded walk at about 29,400 buffers (30 ms), as before them. So on this data the held snapshot, not the publishes alone, made the bounded walk read five times more. Here the updates of `pages` were HOT (2,998 of 3,000) and those of `search_documents` mostly so (5,775 of 6,000). Under the held snapshot the updates of `pages` could not stay HOT for long, because the old versions could not be pruned to make room on their page. The trigger on `pages` (`db/migrations/0028_search_pages.sql:35`) rewrites `search_pages` without HOT on every publish in both cases (0 of 3,000), because `updated_at` is in its index.
   - The writer of stress test 3 picks from about 6,000 writable pages, not 100, so this effect was smaller there than here.
   - The feed probe ran about one minute after the snapshot was taken (runbook 1:29), so little had piled up yet.
3. **Load alone.** At 20 events a second without a held transaction (B3), page p95 was already 1.3 s, against 97 ms at L1. The probe did not run in B3. The feed route of the k6 mix ran in every series (173 / 218 ms at L1, 262 / 408 ms at L2), and its p95 per series is in the summaries kept off the repository. At L1 and L2 the feed route stayed far below 2.8 s, and no statement shaped like "recent" is among the costliest at L1 or L2. So the full-walk plan, if it was the cause, came later in the window, after the imports and the release had changed the data.
4. **Planning.** With `force_custom_plan`, planning the feed took 5.5 to 9 ms per call on generated data. The cost is small, but it is paid on every call.

For the watcher, "for you" builds every watched page as a candidate (`feed/feed.go:129-152`), so its cost grows with the number of watched pages by design (233 ms on the dump, 3.9 s on the server). "Recent" does not depend on watches. The watcher's 4.7 s against the member's 2.8 s fits a larger visible set read by a full walk.

### Options

| Option | Gain | Cost or risk |
|---|---|---|
| A. A bounded window of the newest versions (as search does with its 2,000 newest rows, `search/words.go:142`), widened step by step when it finds fewer than the page asks for | The walk cannot become a full read, whatever the estimates; 35 to 46 ms on generated data | A person who sees few of the newest pages needs a second, wider step; the step must give exactly the rows the unbounded query gives |
| B. Pin the plan with planner settings per statement (`SET LOCAL enable_mergejoin = off` and similar) | Small change | Fragile across PostgreSQL versions; hides the cause |
| C. A table of the newest version per page (one row per page, updated on publish) | The feed reads one row per page | A write on every publish; another place that must follow the rule of spec 064 |
| D. Cache the feed per person for a few seconds | Fewer queries | Stale items, memory per person; does not fix the cost of one call |

### Recommendation

A, with the fallback of search, plus two changes to the real-data test:

- **Arguments.** Repair the argument count.
- **Plan shape.** Assert the shape that matters: a `Limit` above `page_versions_recent_idx`, and no full index scan of `page_versions`.

`TestTheFeedGivesWhatTheFormerQueryGave` already compares the rows of every tab with an earlier form. It gains a case where the window is too small, so the fallback runs, and a case with 3,000 publishes on a few pages under a held snapshot.

As built (PF2e, `internal/feed/recent.go`): the first step is the query with its versions taken from `(SELECT … FROM page_versions WHERE created_at <= cursor ORDER BY created_at DESC LIMIT window) v`; a second small query, in the same read-only REPEATABLE READ transaction (D13), gives the creation time of the oldest version of the window, and the step is accepted by the rule of D11. A window that holds under a tenth of a page is not widened, and a feed of one space is read by the pages of the space when they are few, or last (D14). The tests of `internal/feed` hold the rows of every step equal to the rows of the query that reads every version, for a window that hides every item, a feed of one space, versions of one moment, paging past the window, and 3,100 pages after 3,000 publishes under a held snapshot (D12).

### Load budget

The class is reading. The model is part of the 130 reads a second of `limits.md`. A feed is asked on each visit to the start screen.

| | Budget | Today |
|---|---|---|
| Versions read by "recent" for 20 items | at most 2,000 in the first step, then at most the widening steps | all visible versions on the full-walk plan |
| "Recent", member and watcher, on the dump in development | at most 50 ms (the budget is 150 ms; the rest is room for four times) | 43 / 35 ms |
| "Recent" on the server at 20 events a second, and under a held snapshot of 13 minutes | at most 150 ms (median of seven, as the probe) | 2.8 / 4.7 s |
| "For you", watcher of every page, on the server under the same load | at most 500 ms | 3.9 s |

### Proof in stress test 4

- **Probes with plans.** The feed probe runs at L1 alone, at 20 events a second (B3), and again 10 minutes into B5, so the snapshot has had time to hold rows back.
- **Plans are captured.** `auto_explain` runs on the server with `log_min_duration` 500 ms, `log_analyze` and `log_buffers`, for the window. The plan of every slow feed is then in the log.
- **The dump.** `TestTheFeedIsFastOnRealData` and the repaired plan test run on the dump, restored from the data of stress test 4.

---

## M4: search turned away at L2

### Cause

- **The gates.** Search and quick search are in the heavy class (`httpapi/admission.go:38-44`). At a pool of 20, that class has 5 places, 10 may wait, and the patience is 1 s (`httpapi/admission.go:124`). Search keeps a share of its own, also 5 with 1 s (`search/search.go:37-39`, `:215-217`, `:222-240`).
- **What a quick search costs.** It runs 15 to 25 statements in 6 to 8 acquires, one after another (`httpapi/handlers_reading.go:318-353`):
  - the search transaction, with its settings and tiers;
  - breadcrumbs;
  - files, with the file read `fileRows` (`attachments/attachments.go:181-194`), whose `perm_unpinned_files` part covers every file of the person;
  - spaces;
  - people;
  - one upsert of `search_terms` per search (`analytics/analytics.go:308`).
- **Plan shapes on generated data** (12,000 files, 60,000 titles, for a member who sees 252 spaces):
  - **The file read checks every match before it keeps five.** For a common word (2,000 file names hold `budget`), the first pick took 1 ms (259 buffers, through `attachments_name_words_idx`). The read of `fileRows` over the 2,000 newest files (`attachments/attachments.go:239-240`) then picked the 323 that match, asked `perm_listed_pages` about all their pages, and sorted them for the 5 it shows: 18.8 ms and 7,647 buffers. Its planning took 6.6 ms more, because the pool plans every statement with its values. So its cost grows with the matches in the window, not with the 5 shown.
  - **A rare word can make the title tier read every title.** The title tier for a word no title holds walked `search_pages_recent_idx` newest first through all 60,000 titles (2,777 buffers, 23 ms) instead of asking the index of words. A common word stopped after a few rows. This run passed the person's spaces through a table, not as a parameter as the code does, so the estimate may differ there. The code says the planner may choose here (`search/words.go`, `titles`). It is a candidate for the mean of 89 to 113 ms of the `search_pages` statement on the server, to be checked with `auto_explain`.
- **What the gates can carry.** At L1 a quick search took 134 ms at p50, so 5 places carry at most about 37 a second. The costliest statements at L2 were the search over `search_pages` (mean 113 ms) and the file read (mean 66 ms). So a quick search costs PostgreSQL of the order of 100 ms of a core, and the server was at 6.9 of 8 cores.
- **What the model asks.** 40 searches while typing and 10 result pages a second (`docs/operations/limits.md`), so 50 a second, and 200 at four times. At 100 ms each that is 5 cores at the model and 20 at four times.
- **What follows.** Widening the gate cannot reach that on 8 vCPUs; it would turn reading away instead. The 24% at L2 is the gate doing what spec 031 and beta L2 ask, and the miss is the cost of one search. Beta L2 holds.
- **`/mcp`.** A tool call over `/mcp` is admitted once, as a save, because the outer request is a POST (`httpapi/handlers_mcp.go:36`). Its inner search runs through a chain without admission (`httpapi/server.go:259`), so only search's own share counts it, not the heavy class.

### Options

| Option | Gain | Cost or risk |
|---|---|---|
| A. A larger heavy share | More searches answered | Reading pays at 6.9 cores |
| B. Fewer statements per quick search: the visible spaces and hidden pages of a person kept in the node's memory per permission generation (the memo of ARC-197 already does this for user facts); files, spaces and people in one statement or one round trip | From 15 to 25 statements to about 6, from 6 to 8 acquires to 2 | The generation check must stay as it is (ARC-228) |
| C. A cheaper file read: the picked files taken newest first in small steps (as many as are shown, then more only if some are hidden), and `perm_unpinned_files` asked only of those | The costliest statement of L1; the cost follows the 5 shown, not the 323 matches | The rule stays `perm_listed_pages`; the matrix test holds it |
| C2. The title tier kept on the index of words for a rare word, as the text tier is with `wordHits` | A rare word no longer walks every title | Must keep a common word's newest-first stop |
| D. `search_terms` counted in memory and written once a minute per node | One write fewer per keystroke | Counts of a node that dies are lost for that minute; analytics is optional |
| E. The inner calls of `/mcp` take the class of their route | Search over `/mcp` is counted where it belongs | |
| F. A standby for search (ARC-229) | Search off the primary's cores | Several machines; not beta |

### Recommendation

B, C, D and E, and measure. C2 if `auto_explain` on the server shows the walk of every title. A is not chosen. F stays where blueprint 04 puts it.

This spec does not claim four times the model of search at 5,000 people on the test server. The budget is per search, and the claim stays that of beta (D9).

### Load budget

The class is search and reports. Model: 50 searches a second. Four times: 200.

| | Budget | Today |
|---|---|---|
| Statements of a quick search | at most 8, in at most 2 acquires | 15 to 25, in 6 to 8 |
| Database time of a quick search, common word, on the dump | at most 15 ms | not measured on the dump; about 100 ms on the server under load |
| Writes per keystroke | 0 | 1 |
| L2 (200 people) on the server | search busy at most 10%; page, draft and publish busy 0% | 24.1%; 0% |
| What four times would need | 200 × 15 ms = 3 cores, beside reading: to be measured, not claimed | |

### Proof in stress test 4

- **L2 again.** Record busy per route (page, draft, publish, search, quick search), which stress test 3 kept for three routes only. Also record the statements of a quick search from `pg_stat_statements` mapped to the route.
- **The dump.** `TestSearchOnRealData`, plus a new measurement of the quick box on the dump.

---

## M5: whole-space release at 13.6 pages a second

### Cause

- **Transactions.**
  - A run of more than 1,000 pages first makes every twin in one transaction (`publishing/runexec.go:269-295`, `:410-465`), about 12 statements a page.
  - It then writes batches of 250 pages, each batch in one transaction, with no pause between batches (`publishing/runexec.go:296-325`; limits at `publishing/limits.go:36-40`).
- **Statements per page.** A changed page costs about 46 statements in its batch, and a page released for the first time about 53, plus its twin (`writeRunPage`, `publishing/runexec.go:678-717`). These are the reads of the plan, `WriteTwin` through `appendVersion` and `makeCurrent` (29 statements, `pages/pages.go:455-605`), the page pair, the files, and three audit records and two outbox events (`publishing/release.go:1127-1155`).
- **The arithmetic.** S0000 was a first release: 5,253 pages from 11:39:11 to 11:45:38. With about 65 statements a page, that is one statement every 1.1 ms on one connection, and 73 ms a page.
- **Measured elsewhere.** Development measured 27 pages a second (PB2), and the default `PerPage` of 30 ms implies about 33. The mark of 50 was not met anywhere, so the fix is fewer round trips per page, not tuning.
- **Side effects of these transactions:**
  - The twin transaction is itself a long transaction. It gives its 5,253 `page.created` events one `created_at`, which is the B5 lag of M2.
  - A batch holds the rows of the run, the pair and the published space for its whole length, about 18 s (`publishing/runexec.go:215-249`, `pages/pages.go:199`).
  - A batch takes a second connection for the trash retention setting while it holds the first (`settings/settings.go:229-231` from `attachments/released.go:181`, `pages/release_bulk.go:32`).
  - A job may run one hour (`jobs/jobs.go:77`), and a release has no hand-over. Its largest allowed size, 50,000 pages, at 13.6 a second takes about 61 minutes.

### Options

| Option | Gain | Cost or risk |
|---|---|---|
| A. Set-based writes per batch: the facts of all pages of a batch in a few reads; versions, pages, search documents, pairs, audit and outbox written with `INSERT ... SELECT FROM unnest(...)` and `UPDATE ... FROM unnest(...)` | From about 50 statements a page to about 15 per batch plus rows | The largest change; `appendVersion` and `makeCurrent` gain a bulk form that must keep every rule of the single form (control, tasks, mentions, links) |
| B. Send each page's statements in one pipeline (`pgx.Batch`) | Fewer round trips, little change to the code paths | Server work per statement stays; reads that decide later writes cannot be pipelined |
| C. The search index of released pages filled after the batch, by the existing indexing path | Smaller batch transactions | Search finds a released page a few seconds later |
| D. Twins in batches too, with the run's state as it is for page batches | No long twin transaction; events age normally | The twin step must be resumable like the page step |
| E. Hand the run over to a fresh job past 40 minutes, as the import does (`exchange/confluence.go:39`) | Largest runs finish | |
| F. Lower the mark | | The mark is the product owner's (spec 073) |

### Recommendation

A first for the "make" and "change" paths, which carry nearly all the pages of a large release, keeping the single form for the rare actions. Then D and E. The second connection taken inside a batch goes away. C is held back unless A alone misses the mark. F only if A, D and E together reach less than 50 a second in development (D5).

### Load budget

Model: a whole-space release is rare: a few a month, the largest 50,000 pages (spec 073). The class is background work, in the work pool. A run uses one connection.

| | Budget | Today |
|---|---|---|
| Round trips per page, amortised over a batch | at most 15 | 46 to 65 |
| Pages a second, development, on the dump | at least 60 | 27 |
| Pages a second, server, beside 50 people | at least 50, with the people's budgets holding | 13.6 (in B5, beside 20 events a second) |
| Longest transaction of a run | at most 5 s | about 18 s a batch; the twin step longer |
| Connections held at once | 1 | up to 2 |

### Proof in stress test 4

- The release probe of S0000, run apart from B5, beside 50 people. The probe now retries on 503, so it measures the release screen and the preview as well.
- The same release inside B5, to compare.
- Development: the measurement of PB2 on the dump.

---

## M6: an import slows the people

### Cause

- **How an import writes.** The Confluence import writes one transaction per page, one page after another, on one connection with no pause (`exchange/confluence.go:673-699`). About 11 pages a second for each of the two imports.
- **What a page costs.** About 18 statements, plus versions, files, labels, restrictions and comments. There is no audit record and no event per page.
- **No shared lock.** Nothing in the code makes a publish wait for a lock the import holds.
- **What it shares with the people:**
  - **Database CPU.** Two imports run about 22 write transactions a second, beside the people.
  - **Index upkeep.** Every page and version goes into `search_documents`, a GIN index over the whole body, and into `search_pages` (two GIN indexes).
  - **Write amplification from labels.** Each label inserted fires `search_labels_sync` (`db/migrations/0028_search_pages.sql:46-55`), which rewrites the page's whole `search_documents` row once per label, after the page was indexed.
  - **The scanner.** It scanned the 6,092 imported files one at a time. Each verdict is its own transaction with audit and outbox (`attachments/scanning.go`), so 6,092 more events through the consumers. clamd runs on the same machine, at 968 MiB.
  - **Commits.** Publish suffered more than reading (803 ms against 353 ms). That points at the commit and WAL path: a publish waits for its own synchronous commit behind the imports' commits on the same disk. The first stress test measured about 160 synced writes a second on that server's disks. Stress test 3 kept no iowait or WAL figures, so this is a candidate, not a finding.

### Options

| Option | Gain | Cost or risk |
|---|---|---|
| A. The import in the work pool of M7, with a size of its own | Never takes a request's connection | The database CPU stays shared |
| B. Pacing: before each page, the import yields while the people's admission gates have waiters or the people's pool waits, which are numbers in memory | The import slows when people are busy and runs at full speed otherwise | Its speed under load is no longer fixed; the CI1b mark of 10 pages a second must hold beside 50 people |
| C. Labels of a page written in one statement, and its search names computed once at the end of the page | Fewer rewrites of the GIN row | A trigger change, or the import bypassing it in a way the matrix of search must cover |
| D. The scanner paced like the import | Fewer events and transactions per second | Files wait longer for a verdict (mark: 60 s at 1 a second) |
| E. Operating-system priority for background backends | | PostgreSQL has no per-session CPU priority; renicing backends is unsafe with locks held |
| F. A CPU limit for clamd in Compose | The scanner cannot take the cores of PostgreSQL | An operator setting; the scanner's mark must hold |

### Recommendation

A and B (in PF2c), and C. D and F wait until stress test 4 shows the scanner's share. E is not done.

### Load budget

Model: one import of 10,000 pages a month (stress test 3, assumed). Four times: two at once, as F4 ran. The class is background work.

| | Budget | Today |
|---|---|---|
| People during two imports, page p95 / publish p95 | 300 ms / 500 ms | 353 / 803 ms |
| Import speed in all, beside 50 people | at least 10 pages a second | 21.8 |
| Import speed alone | at least 20 pages a second | 21.8 (two at once) |
| Rewrites of a page's `search_documents` row per page imported | 1 | 1 + labels |
| Connections of the imports | from the work pool only | from the shared pool |

### Proof in stress test 4

- **F4 again.** Two imports beside 50 people, then the same with the scanner off. Record:
  - CPU per container;
  - iowait;
  - `pg_stat_wal` (WAL bytes, syncs and sync time a second);
  - commits a second;
  - the import's pacing (time yielded).

---

## M7: the pool

### Cause

See "What the misses share", item 1. The 20 of 20 in every series at 20 events a second says the pool was full, not who held it or who waited. Admission assumes requests own all 20. Background loops take them ungated, and the 10 s acquire limit applies to requests only.

On 8 vCPUs, a larger pool adds contention, not capacity. PostgreSQL runs about as many statements at once as it has cores, and the rest wait for CPU instead of for a connection.

### Options

| Option | Gain | Cost or risk |
|---|---|---|
| A. A larger pool | Fewer acquire waits | More backends contending for 8 cores; the reserve of saving is still not protected |
| B. Pools by work class: `requests` (the 20 of today, with admission as it is), `work` (job lanes, imports, releases, periodic tasks), `events` (sequencer, consumer lanes, retries) | Background can never take a request's connection; each pool's wait shows what waits | Three pools to size; `max_connections` must hold their sum |
| C. One pool, with a gate per background class | One pool | The gate must be honoured by every background caller, including periodic tasks, or it is no gate |
| D. PgBouncer | Many nodes | Not one node; transaction mode already supported (spec 062) |

### Recommendation

B, with a fourth, small pool for the two loops that keep order.

- **Pools and sizes** on one node:

  | Pool | Who | Size | Why that size |
  |---|---|---|---|
  | `requests` | every HTTP request, with admission as it is | 20 | today's pool; the shares of spec 031 stay |
  | `order` | the sequencer and the audit sealer | 2 | one each. Both hold an advisory lock in turn, and neither may wait behind a lane or a job |
  | `events` | 16 consumer lanes and 4 retry loops | 6 | after PF2b a lane holds a connection for one event's transaction, about 10 ms. At 20 events a second that is 0.2 connection-seconds a second, so 6 leaves room for a backlog |
  | `work` | 8 job slots, mail, 48 periodic tasks | 11 | one for each job slot, and 3 for mail and the periodic tasks, which each hold a connection for milliseconds every few seconds. Deliveries of webhooks, at most half the pool of work at once (D34), are not counted in the connection of each slot: under full load they wait in the pool of work. (D31, D35) |

  That is 39 in all, plus the listening connection. Each pool can be set in a URL of its own, as `pool_max_conns` is today, with these as defaults. PF2c made them three whole numbers instead (D31).
- **No second connection inside a transaction.** Background acquires wait without a limit (`db/db.go:195-197`). In a pool sized to its holders, a holder that asks for a second connection while it keeps the first can wait for ever once the pool is full. The release does this today for the trash retention setting (M5). PF2g removes it, and PF2c adds a test that fails when a background caller acquires from its pool while it holds a transaction there.
- **Readiness.** It looks at the `requests` pool only. This touches readiness, which FX19 is changing, so PF2c lands after FX19 and uses its readiness.
- **Metrics.** The pool's acquire wait (pgxpool's `AcquireDuration`, `EmptyAcquireCount`) is exported per pool first, in PF2a, so the sizes come from measurement.

### Load budget

| | Budget |
|---|---|
| A request's acquire wait, p95, at L1 with 20 events a second and two imports | at most 2 ms |
| Connections of background work at once | at most `order` + `events` + `work` (19) |
| The sequencer's and the sealer's acquire wait | 0: their pool is theirs alone |
| `max_connections` needed | 38 + listen + operators' sessions; the default of 100 holds |

### Proof in stress test 4

The acquire wait of each pool in every series, beside the series' people p95. `/readyz` busy samples during B3 at 20 events a second, which were 8 of 24 in stress test 3, read with FX19's readiness.

---

## M8: `/mcp` search 11 ms over the API call

### Cause

- **Inside the noise.** In the same table of stress test 3, the token call of search came out 16 ms faster than the session call, so a difference of a few milliseconds between medians cannot be told from noise. The miss by 1 ms is not shown to be real.
- **Cost the code adds** per message (`httpapi/handlers_mcp.go:51-90`):
  - a new MCP server, with every allowed tool and its schema registered (`httpapi/handlers_mcp.go:78`);
  - two to three uncached settings reads (`httpapi/credentials.go:106`, and the mode at `httpapi/handlers_mcp.go:51-77`);
  - the result decoded, walked for secrets, encoded with indentation, and carried twice, as text and as structured content (`mcp/results.go:40-85`, `mcp/server.go:179`).

### Options and recommendation

- **Catalogue once.** Build the tool catalogue and its schemas once per process, and filter them per token.
- **Settings once.** Read each setting once per message.
- **One encoding.** Encode the result once.
- **Admission.** The inner call takes the class of its route (M4, E).

None of these changes behaviour. The proof is a paired measurement, because the mark is small.

### Load budget

| | Budget | Today |
|---|---|---|
| `/mcp` tool call over its API call, median of paired differences | at most 10 ms, aim 5 ms | +11 ms (difference of medians) |
| Settings reads per message | at most 1 | 2 to 3 |

### Proof in stress test 4

F6 with a paired probe: the same search by API and by `/mcp` in turn, from one token, at least 1,000 pairs, with the median and the 95% interval of the differences.

---

## Load budget, all items

Model: 5,000 people, 10% active (500), 5 events a second, 1 run a second, 50 searches a second. Four times is the headroom of ARC-238.

| Item | Class | At the model | At four times | Mark in stress test 4 |
|---|---|---|---|---|
| M1 rule run (label and notice) | work | 1 run/s, ≤ 30 statements, ≤ 15 ms DB | 4 runs/s, 60 ms DB a second | run end p95 ≤ 5 s at 4/s, beside two imports and a release |
| M1 incoming address | saving | 1/s, ≤ 6 statements | 4/s | p95 ≤ 100 ms |
| M2 notifications | events | 5 events/s, ≤ 10 statements, 1 commit each | 20/s, 200 ms DB a second | lag p95 < 1 s from `sequenced_at` |
| M3 recent feed | reading | ≤ 2,000 versions read | the same | ≤ 150 ms on the server at 20 events/s and in B5 |
| M4 quick search | search | 50/s, ≤ 8 statements, ≤ 15 ms DB | 200/s: 3 cores, measured, not claimed | L2 search busy ≤ 10%, reading busy 0% |
| M5 release | work | rare, ≤ 15 round trips a page | | ≥ 50 pages/s beside 50 people |
| M6 import | work | 1 a month | 2 at once | people's L1 budgets hold; ≥ 10 pages/s in all |
| M7 pools | all | requests 20, order 2, events 6, work 10 | | request acquire wait p95 ≤ 2 ms |
| M8 `/mcp` | as its route | ≤ 1 settings read a message | | paired median ≤ 10 ms |

## Behaviour

Nothing changes for a person:

- Notifications reach the same people, by the same rule.
- The feed shows the same items.
- Search finds the same results.
- A release and an import write the same data.
- A rule runs as before, sooner.

These things change when the work is heavy:

- A rule waits only for other rules.
- An import slows down while people are busy, instead of slowing them.
- Notifications arrive within a second instead of minutes.

## Permissions and audit

The rule does not change. The notifications fan-out asks `perm_page_readers`, which the matrix test already holds equal to `permissions.Evaluate` (`permissions/matrix_test.go:953-1020`). PF2b adds the case where a recipient may not see the page and must receive nothing, for every reason the matrix covers.

The quick search memo keeps the permission generation check of ARC-228. The bulk forms of the release write the same audit events and outbox events as the single forms, in the same transaction as their change.

No new route.

## Waves

Sizes:

- **S:** a few days, under about 500 changed lines with tests.
- **M:** about a week.
- **L:** more than a week.

Models follow the project's rule: Sonnet for normal code, Opus for concurrency and transaction boundaries. Where a mostly-Sonnet wave has a part that touches the permission rule, Opus reviews that part only.

| Order | Wave | What | Size | Model | Needs |
|---|---|---|---|---|---|
| 1 | **PF2a** | Measuring first. In the app: the acquire wait per pool; lag per consumer from `sequenced_at` as well as `created_at`; job queue wait and duration per kind. In the scripts of stress test 4: rule spaces chosen by their share of writable pages; `event-lag.sql` from `sequenced_at`; `auto_explain` and `track_planning`; per-container CPU, iowait and `pg_stat_wal` in `monitor.sh`; busy per route for every route; the paired `/mcp` probe; B5 without a release, and a release alone. The real-data plan test repaired (eight arguments, the plan shape of M3) | S | Sonnet | the app half: nothing. The script half: branch `stress-3` landed, since the scripts of stress test 3 live there |
| 2 | **PF2b** | Notifications: one transaction per event, `perm_page_readers` for `page.view`, preferences, rows and mail in one statement each | M | Sonnet builds; Opus reviews the replacement of `mayHear` | PF2a |
| 2 | **PF2e** | The feed's bounded walk with its fallback; tests of rows equal to the former query, the small window and the held snapshot | S | Sonnet | PF2a |
| 2 | **PF2f** | Quick search: the memo of visible spaces and hidden pages, fewer acquires, the cheaper file read, `search_terms` in memory; `/mcp` catalogue once, settings once, one encoding, the inner call in its class | M | Sonnet builds; Opus reviews the memo's generation check | PF2a |
| 2 | **PF2g** | The release: set-based "make" and "change" per batch, twins in batches, hand-over past 40 minutes, no second connection in a batch | L | Opus | PF2a |
| 3 | **PF2c** | Pools by work class; job lanes `rules`, `short`, `long`; batched claims of rule runs (not built, D30); pacing of background work on the people's gates; readiness on the requests pool | L | Opus | FX19 landed (it changes `jobs/jobs.go`, `automation/run.go` and readiness), PF2a |
| 4 | **PF2d** | Cheaper rule runs: cached settings and features; the cap from an index, bounded by the cap; a lighter rule load; the incoming address at ≤ 6 statements; partial indexes for the gauges. Its migrations take placeholder numbers above FX19's migrations | M | Sonnet | PF2c |
| 4 | **PF2h** | The import: labels in one statement and search names once per page; pacing through PF2c's hook | S | Sonnet | PF2c |
| 5 | **Stress test 4** | Every proof above, on the test server, with the runbook updated by PF2a | | | all |

PF2b, PF2e, PF2f and PF2g touch separate packages and can run side by side. PF2c is the one wave whose order is fixed by another: it must land after FX19.

## Working beside FX19

FX19 changes the job leases, adds a heartbeat to running jobs and an index of running jobs (two migrations), and changes `jobs/jobs.go`, `jobs/periodic.go`, `automation/run.go` and readiness. This design:

- builds its job lanes and batched claims (PF2c) on FX19's leases and heartbeat, after it lands. A batched claim renews the heartbeat of every run it holds. PF2c built the lanes only: batched claims wait (D30);
- puts readiness on the `requests` pool by changing what FX19's readiness reads, not how it decides;
- leaves webhook delivery, stuck runs, the stop grace and backups to FX19;
- numbers its migrations above FX19's; the lander renumbers.

## Stress test 4

These are the numbers stress test 3 did not give, and stress test 4 must give them before any mark of this spec is called met:

1. **F1 at its planned rate.** The rule spaces are chosen so their writable pages are a fifth of all writable pages (4 runs a second), and the runs made per second are checked in the first minute.
2. **Lag from `sequenced_at`** per consumer, beside the lag from `created_at`, and per event type.
3. **B5 without a release.** Then a release alone at 20 events a second.
4. **Pools.** The acquire wait per pool, every series.
5. **Jobs.** Queue wait and duration per kind; queue length every 10 s.
6. **Plans.** `auto_explain` plans of every feed or search over 500 ms. `pg_stat_statements` with `track_planning`, so the share of planning is known.
7. **The machine.** CPU per container, iowait, `pg_stat_wal` (with `track_wal_io_timing` on), commits a second, in every series, and in F4 apart.
8. **Busy per route** for every route at L2.
9. **The feed probe** at L1, B3 at 20 events a second, and 10 minutes into B5.
10. **B2 on the server:** 1,000 watchers of one space.
11. **The paired `/mcp` probe.**
12. **The release** of S0000 outside B5, with the screen and preview probes.
13. **F4 twice:** with the scanner on and with it off.
14. **The dump.** A dump of the seeded data after the window, kept off the repository, so the real-data tests (`scripts/stress/real-data.sh`) run on it in development.
15. **The feed of a reader of many pages who sees nothing recent** (D14): a reader who may view more pages than a window (2,000 versions) and whose pages have no version among the newest 2,000. Read the recent tab for that reader, with no space, and keep its time and `auto_explain` plan beside the same read of a reader who sees recent pages. Above the reading budget, the next PF wave fixes it.

## Acceptance criteria

- [x] PF2a: each pool's acquire wait is a metric; consumer lag from `sequenced_at` is a gauge; job wait and duration per kind are metrics; the real-data plan test runs with eight arguments and fails on a full index scan of `page_versions`.
- [ ] PF2b: a `page.published` to N recipients runs at most 10 statements and 1 synchronous commit, whatever N; nobody who may not see the page is notified, for every reason in the matrix; 1,000 watchers in at most 0.5 s on the dump.
- [x] PF2c: no background loop takes a connection of the `requests` pool, which a test proves with every loop running and the `order`, `events` and `work` pools full; no background caller acquires a second connection while it holds a transaction; a rule run never waits for a long job; an import yields while the people's gates have waiters.
- [ ] PF2d: a start costs at most 4 statements, a rule run with a label and a notice at most 30, the incoming address at most 6; the gauges read no finished job.
- [x] PF2e: "recent" reads at most 2,000 versions in its first step, and gives the rows of the former query in every test, also when the window is too small.
- [ ] PF2f: a quick search runs at most 8 statements in at most 2 acquires; the memo is dropped when the permission generation moves; a search over `/mcp` counts in the search class. Built: 1 acquire and 13 statements (D22), the memo and the class are met and tested; the box is left unticked for the 8.
- [ ] PF2g: a release of 2,000 pages in development runs at least 60 pages a second; no transaction of a run lasts over 5 s; a run of 50,000 pages finishes through hand-overs; the audit and outbox events of each page are those of the single form.
- [ ] PF2h: an imported page rewrites its search document once.
- [ ] Stress test 4 shows each mark of "Load budget, all items", or names the one that missed.

## How the product owner tests it

Nothing new is on screen. In the stress test report:

- the run of a rule ends within seconds while imports run;
- notifications arrive within a second at four times the model;
- the start screen opens within its budget while the server is busy;
- search turns away fewer people at 200 active;
- a release of a large space runs at 50 pages a second;
- people do not notice an import.

## Decisions

Each decided on the product owner's behalf on 2026-12-14; each may be overruled.

| | Decision |
|---|---|
| D1 | Background work gets pools of its own (`order`, `events`, `work`) instead of a larger shared pool. On 8 vCPUs a larger pool adds contention, and only separate pools keep the reserve of saving |
| D2 | Notifications check their recipients with `perm_page_readers` and write all of one event in one transaction. The rule is the existing one, held by the matrix test |
| D3 | Job slots become lanes by class (`rules` 4, `short` 1, `long` 2, and `long` 3 since D35), as constants. A setting comes only if stress test 4 shows the sizes depend on the machine |
| D4 | The feed walks a bounded window of the newest versions, widened as search does, instead of relying on the planner to keep a newest-first walk |
| D5 | The release keeps its mark of 50 pages a second. If PF2g reaches less than 60 in development, the mark goes back to the product owner with the measurement |
| D6 | An import is kept apart from people by pacing on the people's admission gates and by the `work` pool, not by priority in the operating system |
| D7 | `/mcp` builds its tool catalogue once per process, and its inner calls take the class of their route |
| D8 | Consumer lag is measured from `sequenced_at` as well as from `created_at`. D9 of spec 068 (1 s at p95) applies to the first; a long writer transaction is the writer's lag, not the consumer's |
| D9 | Four times the model of search at 5,000 people is not claimed on the 8-vCPU test server; the budget is per search, and the claim stays that of beta (ADR-043) |
| D10 | Stress test 4 places the rules by measured share of writes, so F1 tests 4 runs a second; 16 a second runs as a separate step with no mark |
| D11 | PF2e, decided on the product owner's behalf on 2026-12-14. "Recent" has three steps: the newest 2,000 versions, the newest 20,000, then every version, which is the query of before. The cursor is part of the window, so a person who reads on is answered from the first step. A step is accepted when its window holds every version, or when its items fill the page and the last is strictly newer than the oldest version of the window. A tie at that moment widens the window, since the window cuts versions of one moment in no useful order |
| D12 | PF2e, decided on the product owner's behalf on 2026-12-14. The budget of the first step is held by a test of its plan on generated data, which runs in every `make check`, and by the same assertions on the dump, which run only there: the walk of `page_versions_recent_idx` sits directly under a Limit, gives at most the window, no other read of `page_versions` passes the window, and the buffers stay under 30 for each version of the window (100 while a snapshot holds rows back). PF2a keeps its part of the app, the scripts and the metrics; the repair of this plan test is done here |
| D13 | PF2e review fixes, decided on the product owner's behalf on 2026-12-14 (the number follows PF2b's decisions; the lander renumbers). The two reads of a step, the items and the end of the window, run in one read-only REPEATABLE READ transaction. Between two statements a purge lowered the end of the window, and the step settled on items that were not the first; or, on a small installation, no row for the end settled a page outright. A purge now shows in the next step, which reads anew. Asked for no items (a limit under one), the feed reads nothing |
| D14 | PF2e review fixes, decided on the product owner's behalf on 2026-12-14 (the number follows PF2b's decisions). A reader who sees little, or a space that is quiet, fell through all three steps and was slower than the query of before. Measured on the generated data of 60,000 pages (119,836 versions, 6,024 pages under control): before the fix a member reading a quiet space took 852 ms against 475 ms for the query of before, a guest of that space 131 against 64, a guest of no space 224 against 138. Decided: (1) a window ten times wider is not read when the narrower one holds under a tenth of a page (the step that cannot fill a page goes to the last step); (2) a feed of one space whose pages (published or not, in a space the reader may view) are no more than a window is read by its pages in one statement (`pagesChangesSQL`: the newest readable version of each page of the space), which needs no settling; (3) a larger space starts with the window, and its last step is that read by pages, not every version; (4) a feed of every space ends in the same read when the spaces the reader may view hold no more pages than a window, and otherwise in every version as before; (5) that read asks for the visible set of the spaces it reads (one space, if the credential allows it), not of every space the person reads; (6) the name of the author is asked of the rows of the page of the feed, not joined to every candidate, because PostgreSQL planned a scan of all users for each page of a space. **Known cost of a rare reader shape, accepted:** a reader who may view more pages than a window (3,000 on the generated data) and sees nothing of the newest 2,000 versions pays the first window as well, which is one more build of the visible set: 227 ms against 161 ms for the query of before on the generated data, measured once on a busy machine. That query reads every version and grows with the table, and every common case measured 5 to 25 times faster, so the gain outweighs this case (ruled on the product owner's behalf on 2026-12-14). Stress test 4 measures the case on real data (item 15 of "Stress test 4"); if it is above the reading budget there, the next PF wave fixes it |
| D15 | PF2g, decided on the product owner's behalf on 2026-12-14. No transaction of a run is to last over 5 s: `TransactionBudget` goes from 30 s to 5 s. A run is estimated with a cost of its own, `RunPerPage` of 4 ms (a page of a run of 1,000 in one transaction took 1.9 to 2.8 ms in development), and a start keeps `PerPage` of 30 ms. So a run of up to 1,000 pages with few files stays one transaction, as PUB-450 wants, and a run with many files goes in batches sooner (at 100 pages, past about 115 MiB of files instead of 675 MiB). On a machine twice as slow as development a run of 1,000 pages in one transaction takes about 5 s; the view of the published space as it was or as it will be is kept over the 5 s there, and stress test 4 measures it |
| D16 | PF2g, decided on the product owner's behalf on 2026-12-14. The set form is the form of the product. The form that writes one page at a time stays as `Limits.PageByPage`, which nothing but the tests sets, as the rule the equivalence tests compare with. Only a make or change of a twin the run knows goes into the set; every other page (an update, a page back from the archive, and inside `WriteTwins` a move, a controlled page, a template, a change of an exempt label) is written alone, in its place, after the pages before it. Twin batches and the hand-over apply to every run in batches |
| D17 | PF2g, decided on the product owner's behalf on 2026-12-14. A hand-over passes on how far the twin step came and the heartbeat it left. A fresh job carries the run on only when it finds that heartbeat; another heartbeat means the run was resumed while the job waited, and the job of the resume carries it on, so the job that waited does nothing |
| D18 | PF2g, decided on the product owner's behalf on 2026-12-14. A fresh job that finds another run of its pair going, because it waited so long that its own run looked stopped, stops its run as failed. The run can be resumed, as one whose node died can |
| D19 | PF2g, decided on the product owner's behalf on 2026-12-15. A handed-over run counts as going while its fresh job waits in the queue or for a slot of its node, for `HandOverLife` of one hour, the time a job may take: the hand-over leaves a heartbeat that stays fresh that long, so no other release of the pair comes and goes meanwhile, and no migration is needed. A fresh job that begins later also stops its run as failed when a run of the pair began or showed a sign of life after the moment of the hand-over, which the job is told, so it never writes older versions over newer ones. Every path that locks both the pair and a run takes the pair first. A handed-over run whose fresh job has not begun shows as going, but while its heartbeat is still ahead of the clock a cancel or a resume treats it as stopped, since nobody writes it: when its node died its pair would otherwise wait out `HandOverLife`, and the fresh job, should it still come, steps aside |
| D20 | PF2g, decided on the product owner's behalf on 2026-12-15. A page that goes alone is priced at `PerPage`, as a page of a start, and the others at `RunPerPage`: the preview counts the pages with no new version and the makes and changes that move or come back from the archive, the writes that go alone; a controlled draft page, a take-off and an archive go in the set. A batch takes `BatchSize` pages, or as many as fit in `TransactionBudget` at the run's time per page with its files, at least one; the preview works the number out and the run keeps it. A job hands over after `HandOverAfter`, or 10 minutes before the end of the time a job may take, which counts from its claim |
| D21 | PF2f, decided on the product owner's behalf on 2026-12-14 (the numbers follow PF2g's decisions). The memo holds the spaces a person may view (the active ones and all of them) and nothing else, per node, under the permission generation. The search statement sends the generation back and the database says whether it is still current in the snapshot that reads the spaces, which saves the statement that would read it alone. A set also ends after `FactMaxAge` (30 s), because an account that reaches its end date moves no generation, the memo is bounded by what it holds (1,000,000 ids over at most 10,000 sets; a set of more than 10,000 ids is not kept, and the search reads it as before; sets that ended are dropped when something is kept, at least once in 30 s), and the key holds the spaces a credential is limited to (no limit and a limit of no space are different keys). Any generation that differs from the memo's own, higher or lower, empties it, so a restored database does not switch the memo off. The pages hidden by restrictions are not remembered, because a restriction moves no generation: they are read in the same statement every time. Every returned row is still checked by `perm_visible_pages`, so a set that is too old costs a result and never shows one |
| D22 | PF2f, decided on the product owner's behalf on 2026-12-14. A "statement" is a round trip the pool's counter (`db.Queries`) sees, and a quick search is measured on its handler beyond the session and settings statements every request pays. A `pgx.Batch` is not used to lower the number, because the counter does not see it and the work stays. The box runs in one transaction on one connection, and its pages are searched last, because a search that runs out of time leaves the transaction unusable. What is reached is 13 statements in 1 acquire for the handler (from 21 in 8; 15 in 3 with the session and settings), and the full search is 14 (from 20). The 8 statements of M4's first estimate are not reached; the test holds the box at 13 and 1, so a statement added fails it |
| D23 | PF2f, decided on the product owner's behalf on 2026-12-14. Of M4's file read only option C is built: `perm_unpinned_files(u, pages)` looks at the pins of the pages it is asked about, and the file read passes the pages it picked. The old one-argument form stays and calls it with `NULL`. The migration is `0110_unpinned_files_of_pages.sql`; it is expand-only and may run twice. Option D (the stepwise read from the newest) and C2 (the title tier for a rare word) are not built |
| D24 | PF2f, decided on the product owner's behalf on 2026-12-14. `search_terms` are counted in memory on each node (option D of M4), bounded at 5,000 terms, and written once a minute and at shutdown in one multi-row upsert sorted by day and term. A node counts a term only while analytics were on at its last look at the switch: it looks at every flush and at the start, and at once when the switch is changed on that node; switching off drops what the node held, and a flush that finds analytics off drops its terms. A switch made on another node reaches a node within a minute, so at most a minute of searches is missed after a switch on. The list of terms and the daily closing flush the node that serves them first. Deleting all view data stores a new id of the deletion in the settings; a node that counted terms before it saw that id drops them at its next flush (with what it counted after the deletion in the same minute, which errs towards deleting). The flush, the deletion and a change of the switch take one advisory lock of the database, so a flush that took its terms never writes them after a deletion, and on one node they take one mutex too, so terms that a failed flush puts back cannot return after a deletion. A crash loses at most a minute of counts |
| D25 | PF2f, decided on the product owner's behalf on 2026-12-14. `/mcp` builds its tools, their description for the SDK and their resolved input schemas once per process; the SDK server, the session and the inner caller stay per message. The mode of assistants is read once for a message and kept in its context, so a change counts from the next message. A request a tool makes takes the places of its route's class, except a request that saves or signs in, which takes no second place beyond the message's own, so two places for one message cannot deadlock. A result is encoded once |
| D30 | PF2c, decided on the product owner's behalf on 2026-12-15. Batched claims of rule runs (C of M1) are not built. The lanes carry the fix of M1, and a batch would hold up to 20 runs on one heartbeat. They come only if stress test 4 shows the `rules` lane falling behind at 4 runs a second |
| D31 | PF2c, decided on the product owner's behalf on 2026-12-15. The sizes of the background pools are three whole numbers, `KENWERK_DB_POOL_ORDER` (2), `KENWERK_DB_POOL_EVENTS` (6) and `KENWERK_DB_POOL_WORK` (11), not URLs of their own. Every pool reaches the same database with the same credentials, so a second URL would be a second place for the password. A size below one refuses the start. The `requests` pool keeps `pool_max_conns` in `KENWERK_DATABASE_URL`, as before. Note, decided on the product owner's behalf on 2026-12-16: `work` became 11 from 10, one connection for each of the eight job slots once the long lane got its third slot (D35) and three for mail and the periodic tasks. Deliveries of webhooks, at most half the pool of work at once (D34), are not counted in the connection of each slot: under full load they wait in the pool of work. |
| D32 | PF2c, decided on the product owner's behalf on 2026-12-15. The class of work travels on the context (`db.WithClass`), and a context without a class is a request. `Serve` marks each background loop with its class: the sequencer and the sealer `order`; the consumer lanes, retries and the event log `events`; jobs, periodic tasks, mail and the node's other loops `work`, as is the start of the node. The node's heartbeat and its watch for a restore take the renewals pool instead (D39). The modules get one value that routes each call to the pool of its class, so no module chooses a pool itself |
| D33 | PF2c, decided on the product owner's behalf on 2026-12-15. Pacing (B of M6) yields before each page of an import while people wait: an admission gate has a waiter, or every connection of the `requests` pool is taken. It yields in steps of 10 ms and at most 100 ms a page, so an import slows but never stops; whether it keeps the CI1b mark of 10 pages a second beside 50 people is measured in stress test 4. The signal is that of the node's own API, so a node without the API (role `worker`) does not pace; its imports still take only connections of `work`. The time yielded is the counter `kenwerk_background_yielded_seconds_total` |
| D34 | PF2c, decided on the product owner's behalf on 2026-12-15, changed after the review the same day. Webhook deliveries work on at most a quarter of the size of the `requests` pool at once, which stands for the size of the node, as FX19 had it, and at most half the `work` pool, where their connections now come from. With the defaults that is 5 at once, as before; a smaller `work` pool lowers the number, so deliveries never take every connection of `work` |
| D35 | PF2c, decided on the product owner's behalf on 2026-12-15. The lanes are strict: a slot claims only the kinds of its lane, and no lane borrows an idle slot of another. A short job no longer runs in a free long slot, so no lane can be emptied by another lane's queue. The batches of a sweep (spec 121) run in the long lane, beside releases, exports, imports and copies of a branch, and the cap of two batches on the instance stays in their jobs group (spec 121, D156, D157): a slot passes a full group and takes the oldest other job of its lane. The lanes are `rules` 4, `short` 1 and `long` 3: the long lane must hold more slots than the cap of the sweeps, so that a release, an export, an import or a copy of a branch is never stuck behind sweeps. With 2 long slots, two sweeps filled the lane, and a release queued behind ten sweeps waited for 8 batches; with 3, one slot is always free of sweeps and the release starts within one batch (`TestAReleaseQueuedBehindManySweepsStartsWithinOneBatch`). Decided on the product owner's behalf on 2026-12-16 |
| D36 | PF2c, decided on the product owner's behalf on 2026-12-15. Each background pool has two gauges, `kenwerk_db_background_pool_acquired_connections` and `kenwerk_db_background_pool_max_connections`, labelled `pool`. The gauges of the `requests` pool keep their names. Readiness and the busy note look at the `requests` pool only, as FX19 left them, so full background pools never make a node look busy. The waits of each pool come in PF2a |
| D37 | PF2c review fix, decided on the product owner's behalf on 2026-12-15. A copy of a branch in the background (`pages.copy`) runs in the lane of long jobs: it can run for minutes, and the lane of short jobs has one slot, which it would hold from every other short job. A set of a template in the background stays a short job, since its transaction stops after 60 s (TPL-826) |
| D38 | PF2c review fix, decided on the product owner's behalf on 2026-12-15. Background work must not ask for a second connection of its own pool while it holds one: a background acquire waits without a limit, so on a full pool that is a deadlock. Tests with pools of one connection hold the rule for the paths they run: a release, the relay with an event set aside, a copy with a file, a set in the background, a run of a rule, an export and the notifications of a comment. Three of those paths did ask: (1) the relay set an event too large for the queue aside on a second connection of `order` while its transaction held the batch; it now writes the failure inside that transaction. (2) A copy remembered each file it stored on a second connection, which must commit apart from the copy, because the stored file outlives a rollback of the copy (TPL-821). A mark inside the copy's transaction would go with the rollback, and one written after would go with a crash, so the marks go to a side pool of their own, `kenwerk-file-copies` of 2 connections, for the copies people ask for as well; a copy waits at most 10 s for it and then fails rather than hangs. (3) A set in the background held its turns (TPL-827) as session locks on a connection apart; it now takes them as transaction locks inside the set's own transaction, so they end with it. A node so opens at most 45 connections with the defaults: 20 for requests, 2, 6 and 11 for the background, and 2 each for readiness, renewals and the marks of copies. A node that runs the consumers also holds one connection, `kenwerk-listen`, while events run through PostgreSQL, so 46 then. Not counted: the pool of the owner of the tables, which a node opens only while it migrates, and only when `KENWERK_MIGRATE_DATABASE_URL` is set. |
| D39 | PF2c review fix, decided on the product owner's behalf on 2026-12-15. The node's line in `nodes` (its heartbeat, every 15 s), its line in `ops.nodes` and its look for a restore (at the start and every 5 s) go through the renewals pool, as the leases of tasks and the heartbeats of jobs do, and start before any work. A `work` pool that jobs keep full so never makes a running node look gone, to a contract migration or to a restore, and never keeps a node from starting. Each of these calls gives up after 4 s (`livenessTimeout`), below the 5 s and 15 s between them, as the renewals of leases and of jobs give up after a third of theirs: the pool of renewals has two connections, so two calls stuck on a lock or a dead connection would otherwise leave the heartbeats of jobs none, and jobs would be taken over and run twice. Contract migrations that a worker runs without an owner of the tables take the pool of the class of their context, so `work`, and no longer the `requests` pool |
| D40 | PF2a, decided on the product owner's behalf on 2026-12-19, corrected after review on the same day. The acquire time of each pool is a histogram, `kenwerk_db_acquire_seconds{pool}`, observed by the pool's acquire tracer for every acquire, including one that gave up (a cancelled or timed-out acquire is the one that matters most). It is the acquire time and no more: pgx v5.13 counts the making of a new connection (TLS, login) and the health ping of an idle connection as part of Acquire, so a slow connect looks like a wait. The pure wait is therefore a separate set of counters from pgxpool's `Stat`: `kenwerk_db_pool_waited_acquires_total{pool}` (`EmptyAcquireCount`), `kenwerk_db_pool_waited_seconds_total{pool}` (`EmptyAcquireWaitTime`, puddle's count of the wait for a connection to be released or made, which leaves out the ping) and `kenwerk_db_pool_canceled_acquires_total{pool}` (`CanceledAcquireCount`), typed as counters. A pool is called too small from these counters, with the tail of the histogram beside them, never from the tail alone. The buckets run from 0.1 ms to 30 s with a bound at 2 ms, the mark of a wait that is no wait. The histogram is a general labelled type in `internal/metrics`, which had only gauges and the request histogram; its sum is a float of seconds, so a long backlog cannot overflow it.
| D41 | PF2a, decided on the product owner's behalf on 2026-12-19. Job wait is `now() - created_at` on the database clock at the first claim only (`started_at IS NULL`), so a requeue by `ErrNotYet` or a retry is not counted as waiting again, and no clock of a node enters. Job run time is the time of the handler and leaves out an `ErrNotYet` answer, which is no run. Both are histograms by `kind`, `kenwerk_job_wait_seconds` and `kenwerk_job_run_seconds`, labelled by registered kinds only, so the number of series is fixed. A gauge of the queue by kind is not added to the app: it would put a query on `jobs` into every scrape. The sampler of stress test 4 reads the queue by kind and status with SQL.
| D42 | PF2a, decided on the product owner's behalf on 2026-12-19, corrected after review on the same day. Event lag is observed per consumer as two histograms, `kenwerk_event_handled_since_sequenced_seconds` and `kenwerk_event_handled_since_written_seconds` (from `sequenced_at` and from `created_at`). Each is the age of the event on the database clock at the moment it was read plus the monotonic time of the process since then, so no clock of a node enters. It is observed when the event is passed: after the commit of the batch that holds it (a batch that cannot commit, as when the lease was lost, is run again by the next holder and counted there), or when its retry succeeds, so an outage, when only retries run, shows in the lag and not as its best case. A failed try is not observed. The lag of an event includes the handlers before it in its batch, which is what a reader of the event waits. `kenwerk_event_lag_seconds` keeps its meaning (from `sequenced_at`); a gauge `kenwerk_event_age_seconds` gives the age of the oldest event each consumer has not yet passed, for a consumer that has stopped and so observes nothing.
| D43 | PF2a, decided on the product owner's behalf on 2026-12-19. The tooling of stress test 4 is in `scripts/stress/fourth/`, self-contained, because the scripts of stress test 3 are on their own branch and not on `main`; its `README.md` reads as a delta on the runbook of stress test 3. `scripts/stress/load.js` is not changed (wave BW0 rewrites it): the busy answers per route come from the points of `k6 --out json`, which carry the route of every request. The spaces that hold the share of pages that gives 4 runs a second are chosen from the page counts of the database, and the seed file's `writable_spaces` is reordered, so `features.py automation --spaces N` enables exactly those. The paired probe of `/mcp` alternates the order within a pair and reports the median of the differences with a distribution-free 95% interval.
| D44 | PF2a, decided on the product owner's behalf on 2026-12-19, on the open question of wave BW0 about the searcher. The web model of `scripts/stress/load.js` opens a result after 65% of searches, as the browser sessions of BW0 did (quick search was 81% of the requests of its searcher against 31% of the browser's). The opened result is a page read. The roll of the `mix` scenario is scaled by 1 / (1 - 0.4 × 0.65) = 1.351, so the proportions of searches, reads and other actions of the mix stay as they were (0.4, 0.545 and 0.055 of the actions) while the explicit reader weight falls from 0.545 to 0.385. The `search` scenario of people who only search, and the legacy model, do not open results.
| D45 | PF2a, decided on the product owner's behalf on 2026-12-19, on the open question of wave BW0 about the reader's pace. In the web model a person stays on a page for 15 s, as the browser sessions did, where stress tests 1 to 3 read one every 8 s. `-e PACE=<seconds>` sets it; the legacy model keeps 8.
| D46 | PF2a, decided on the product owner's behalf on 2026-12-19, on the open question of wave BW0 about the writer's pace. In the web model a writer saves once in 40 s (1.5 a minute, as the browser sessions did), where stress tests 1 to 3 saved 29 times a minute and every save brought a full page view. The persona `hotwriter` and the scenario `samepage` keep the old pressure of editing, for tests that need it. These three changes lay the load of `load.js` nearer to the browser's than to the load of stress tests 1 to 3, so the levels of stress test 4 are not comparable with theirs without `MODEL=legacy`, `PACE=8` and the `hotwriter` persona. They depend on wave BW0, which rewrote `load.js`.
| D47 | FX20, decided on the product owner's behalf on 2026-12-19. The slots of a search (`internal/search`) are kept per class of work and each class sizes its slots from its own pool, a quarter of its connections and at least 1: 5 for people's requests, 1 for `order`, 1 for `events` and 2 for `work` with the defaults. A search in the background (a rule action that looks for pages, the sweep of a rule) takes the slots of its own class, found by the class in its context, and never those of people, so a burst of searches by rules cannot make a person's search answer busy, and a person's searches cannot starve a rule. A search by a person still waits at most 1 s for a slot and then answers busy. A background search waits up to 30 s: a busy answer fails the run of a rule, where nobody is watching and a retry costs a whole run, and the sweep of a rule treats it as not yet and tries the batch again. A search with no class in its context counts as people's |
| D48 | FX21, decided on the product owner's behalf on 2026-12-19. The failure of `TestALeaseIsRenewedWhileItsTaskWorks` under the race detector was the test's, not a task run twice: the other worker's tick that was under way when the holder released the lease ran the task again, after its first run had ended, and the test counted every run. The test now counts only runs side by side, and asks that the holder's run was not stopped. Its renewals get 333 ms each instead of the 83 ms of the short leases of the other tests, which a loaded runner missed in 6 of 15 runs (a miss is retried; three in a row stop the holder, as they should). `TestALeaseIsRenewedWhileThePoolOfWorkIsFull` asked the same of the same renewals and gets the same room. The leases of production (2 minutes, renewed every 30 s, 10 s a renewal, the holder stops 80 s after its last renewal that went through began) stay as they are; the report of FX21 gives the reasons |
| D49 | FX21, decided on the product owner's behalf on 2026-12-19. The failure of `TestNoBackgroundLoopTakesAConnectionOfThePoolOfRequests/postgres` was the test's: it set the transport with a bare update, so the consumers made their cursors on their first pass, at the head of that moment. When the relay put the event of the comment in the log first, the cursor of automation started past it, and the rule never ran. An operator switches with `kenwerk events switch` (`events.Switch`), which makes the cursors under the lock of events before any event takes the new path, so production does not lose events this way. The test now switches as an operator does, and releases the pool of order first and waits until the relay handed the events on before it releases the others, the order that lost the event, so the test fails at once should the cursors come late again |
| D50 | FX22, decided on the product owner's behalf on 2026-12-20. A job is fenced by its claim. The claim returns the start it wrote (`started_at`), and the job carries it; a retry keeps the job's id but a new claim writes a new start, because a queued job is taken only once its last start is more than a second old. The heartbeat, the stored end, the return to the queue of a job whose handler says it is too early, and the end of a job stopped from outside all match that start as well as the status, so a holder that froze past the heartbeat, whose job was failed as left behind, retried and claimed by another worker, can neither renew the new holder's heartbeat nor write over its end, and stops at its next renewal. No new column: the start is already written by every claim. A module that writes what another job may have taken over checks the claim in the transaction of that write with `Holds` (spec 119, D49), which locks the job's row `FOR SHARE` until that transaction ends, so the job cannot be failed or claimed again before the write commits; it takes the job's row before the module's own rows, in the order in which the settling of a failed job takes them. A write that need not hold the job, such as each page of an import, checks `Claimed` instead, a plain read that takes no lock and so never waits for the settling. Tested by rewriting a claimed job as failed, retried and claimed again, then calling each write of the first holder. |

## Not proven

- **Every cause above that rests on the server's plans** (M3), the server's commits (M6), or the split of B5 (M2) is a candidate until stress test 4 measures it.
- **The plan shapes here come from generated data.** They show what PostgreSQL may choose and how much each shape reads, not what it chose on the server.
- **Whether pools of 20, 2, 6 and 11 are the right sizes.** PF2a's metrics decide.
- **That no other background path asks for a second connection of its own pool** (D38). Imports, mail, webhook deliveries, the virus scanner, the tasks of the worker (`internal/worktask`, spec 118) and most periodic tasks are not run with pools of one connection. A path that does ask stops once its pool is full; the waits of each pool in PF2a show it.
- **Whether four lanes per consumer are enough at four times the model** once a notification is cheap. The B2 measurement of stress test 4 decides.
- **Search at four times the model**, on any machine.

## Provenance

Own design, from the measurements of stress test 3 and the code of main `ea8314d`. Public sources consulted on 2026-12-14:

- https://www.postgresql.org/docs/16/storage-hot.html : an update is HOT only when it changes no indexed column and the old row's page has room for the new version;
- https://www.postgresql.org/docs/16/routine-vacuuming.html : a row version is not removed while it may still be visible to another transaction;
- https://www.postgresql.org/docs/16/auto-explain.html : `auto_explain.log_min_duration`, `log_analyze` and `log_buffers`, loaded through `session_preload_libraries` or `shared_preload_libraries`;
- https://www.postgresql.org/docs/16/pgstatstatements.html : `pg_stat_statements.track_planning` (off by default) and its planning columns;
- https://pkg.go.dev/github.com/jackc/pgx/v5@v5.13.0/pgxpool#Stat : `AcquireDuration`, `EmptyAcquireCount` and `EmptyAcquireWaitTime` of the pool's statistics, in the version of pgx that `go.mod` names.

`pg_stat_wal` (with `wal_sync` and `wal_sync_time`, which needs `track_wal_io_timing`) is named from the PostgreSQL 16 monitoring chapter. PF2a checks it against the server before relying on it.