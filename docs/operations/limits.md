# Known limits

What was tried to break Kenwerk, where it gave way, how it fails, and what to set. Spec 025 holds the plan.

This is a self-test by the people who built the app. It is **not** an independent penetration test. A limit that was not reached is written as "not reached at N", which never means safe.

**What Kenwerk claims:** one node, a few hundred people, measured on your own hardware (ADR-043). The figures for 5,000 people below are targets and measurements on test machines, not a promise; several nodes are not proven. The stress tests on a real server: [10 November](../reports/2026-11-10-stress-test.md) and [12 November](../reports/2026-11-12-stress-test-2.md).

## How it was measured

- One node with `role=all`, in a read-only container without capabilities, and PostgreSQL 16 with its normal crash safety, on 6 November 2026.
- Limits on the containers: the app had 2 CPUs and 1.5 GB, PostgreSQL 1.5 CPUs and 2 GB, the load tool 0.5 CPU and 0.5 GB. The pool had 20 connections.
- One Windows machine with WSL, which also ran other builds. All connections stayed on that machine.
- One space of 50,000 pages, made through the API, 120 words each, 3 levels deep. Every page used the same 19 words, so a common word matches nearly every page. That is the worst case for search, and your text will be kinder.
- One account for all readers, an administrator. People with many groups and restrictions were not measured.

These numbers hold for this machine and these limits, not for yours. Use them to see what gives way first, and test your own.

## Load

| What | Tried | Result | How it fails | What to set |
|---|---|---|---|---|
| Reading a page, with the bell | 50, 200, 800 readers | 758 requests a second at 800 readers, p95 1.03 s, no errors. At 200 readers: 326 a second, p95 19 ms | Slower, no errors | The goal of 130 a second for 5,000 people is met for this kind of request |
| Search on a word in every page | 5, 20 people | **About 3.5 searches a second.** At 20 people each search takes 4.5 s | Slower, no errors. All other database work waits with it | Fixed in spec 028: see below |
| Search on a rare word | 5, 20 people | 16 a second, p95 52 ms. Ceiling not reached | | |
| Mixed readers with search and feed | 50 readers | p95 7.2 s, all from the search above | Slower | As above |
| The page tree of 50,000 pages | 5, 20, 60 people | **19 MB per load**, 4 loads a second, 13 s each at 60 people, 567 MB of memory at 20 | Slower, no errors. Not measured in a browser | Fixed in spec 028 (SPC-031): see below |
| Open page, feed, overview | One person, 50,000 pages | 9 ms, 88 ms, 119 ms | | |
| Publishing | 6 at once | 143 pages a second on an empty space, 70 at 50,000 pages, p95 121 ms | Slower | |
| Connections that say nothing | 500, 2,000, 8,000 held | All dropped after 10 seconds, others not disturbed, 154 MB. Ceiling not reached at 8,000 | | A proxy still comes first |
| Upload | 64 MB, and past the limit | 64 MB in 1.9 s, memory did not grow. Past the limit the connection is closed early | | Set the limit in the console |
| Export of 50,000 pages | Text, HTML | 5 and 6 seconds, 237 MB at most | | |

## Search, reading and saving at once (spec 028)

Measured on 7 November 2026, with the same caps, 50,000 pages, 5,000 people, 52,000 files and 20,000 comments. Reading is the mix of blueprint 04.8. The model is 130 reads, 2 saves, 40 searches while typing and 10 results pages a second: about 5,000 people, 10% active, 40% of the time in search.

| What | Result | How it fails | What to set |
|---|---|---|---|
| The model, PostgreSQL 1.5 CPUs | Reading p95 168 ms, nothing failed. Search p95 1.0 s, 1 to 3% told it is busy | Search waits for its share of the connections, then answers 503 with `Retry-After` | Give PostgreSQL at least 2.5 CPUs for this many people |
| The model, PostgreSQL 2.5 CPUs | Search p95 44 ms, typing p95 32 ms, reading p95 19 ms, nothing failed | | |
| Twice the search, PostgreSQL 2.5 CPUs | Reading p95 87 ms, nothing failed. 5 to 10% of searches busy | Search, not reading | A standby for search (ARC-229) |
| The newest pages hold none of the words | Each search 32 ms in the database. At 1.5 CPUs, 56% of searches busy | As above | As above |
| Opening the tree of 31,000 pages | 26 ms and 0.08 MB, against 275 ms and 13 MB | Show more past 200 rows a level | |
| Comments as the only filter, a common word | 678 ms | Slow, alone | |
| A wildcard inside a word | 219 ms | Slow, alone | |

Search can never take more than one connection in four, so a flood of searches leaves the rest for reading and saving. It shares the CPU of PostgreSQL, though: under a flood, reading slows. A standby takes that away.

### Word forms (spec 029)

Since spec 029 each word also asks for its common forms, such as `plans` for `plan`. Measured on 7 November 2026 in PostgreSQL alone, at 1.5 CPUs, on 50,000 synthetic documents of 120 words each with a GIN index. This was not the full setup of spec 028: the application and the load model were not part of it.

| Query | As typed | With its forms |
|---|---|---|
| A word in every document, as a prefix | about 10 ms | about 10 ms |
| A rare word | 0.2 to 0.4 ms | 0.1 to 0.2 ms |
| Two words, the newest ten | 0.3 ms | 0.6 ms |

The forms cost the index little. A full run with the setup of spec 028 is still open.

### Part of a word and small typos (spec 047)

Titles and file names are also matched by trigrams (`pg_trgm`), after the words and only when the words leave room: a name that holds the typed text from three letters, a typo from five. Measured on 10 November 2026 in PostgreSQL 16 alone, in the development container, on 50,000 titles and 52,000 file names made of 30 common words, with the two GIN indexes of migration 0043. The application and the load model of spec 028 were not part of it.

| Query | Result |
|---|---|
| Size of the indexes | 2.9 MB for titles, 2.4 MB for file names |
| A title that holds the typed text ("udget"), 5,000 matches | 4 ms, through the index |
| A typo of a word in a tenth of all titles ("handbok"), 5,000 near matches sorted by closeness | 48 ms, through the index |
| A typo that matches nothing | 0.08 ms |
| A file name that holds the text or is near it ("forcast") | 47 ms, through the index |

A typo of a very common word is the costly case, because every near title is ranked. It runs inside the search share of one connection in four and the 3 second statement time. The target of spec 047, the quick box at p95 under 50 ms at the model on 2.5 CPUs, is still to be measured with the full setup and on the stress server.
## An order of work under too much load (spec 031)

Measured on 8 November 2026, 50,000 pages, the same caps: the app 2 CPUs and 1.5 GB, PostgreSQL 1.5 CPUs and 2 GB, the load tool 0.5 CPU and 512 MB, a pool of 20. "Before" is main before spec 031, "after" is with it, on the same data, one after the other. Another build ran on the machine at the same time, the same for both. Each row is one run of 40 seconds, so take differences of a few percent as noise.

| What | Before | After | How it fails now |
|---|---|---|---|
| The model of spec 028 | Reading p95 146 ms, saving p95 278 ms, search p95 1.0 s, nothing failed | Reading p95 31 ms, saving p95 100 ms, search p95 100 ms, 1% of quick searches busy | |
| 600 page views a second, 2 saves | Served 378 a second, the load tool dropped 8,700 it could not send. Reading p95 2.7 s, saving p95 417 ms. `/readyz` ready the whole time | Served 599 a second. 30% of reads answered busy at once, the rest p95 303 ms. Saving p95 186 ms, none failed. `/readyz` busy in 34 of 38 checks | Reading past its share: 503 with `Retry-After: 2` |
| 400 page views, 150 quick searches, 40 results pages a second, 2 saves | Reading p95 3.3 s, 84 to 90% of searches busy after waiting a second, saving p95 500 ms | Reading p95 338 ms with 14% busy, 89% of searches busy at once, saving p95 196 ms, none failed. `/readyz` busy in 28 of 38 checks | Search first, then reading |

Saving never failed in any run, and got faster under every flood. The memo of permission facts (ARC-197) is in the "after" numbers as well, so the model got faster for that reason too.

**What to know when you run behind a load balancer.** A busy node stays ready: `/readyz` answers 200 with the note `busy` while every connection is taken or its queues are long, and `kenwerk_node_busy` is 1. Its requests wait their turn or are told to come back with `Retry-After`, so nothing needs to move. A balancer that can weigh nodes may prefer one without the note; a balancer that only knows up and down keeps every node, which is what you want. `/readyz` answers 503 only when the node cannot serve: draining, no database, a pending migration, no storage, or for a worker no queue.

## Background work beside people (spec 122)

People's requests have a pool of 20 connections a node that background work never takes from. Background work has three pools of its own: `order` (2, `KENWERK_DB_POOL_ORDER`) for the sequencer and the audit sealer, `events` (6, `KENWERK_DB_POOL_EVENTS`) for the consumers of events, and `work` (11, `KENWERK_DB_POOL_WORK`) for jobs, imports, releases, mail and periodic tasks: one connection for each of the eight job slots and three for mail and the periodic tasks. Deliveries of webhooks, at most half of `work` at once, are not counted in that; under full load they wait in the pool of work. A background pool that is full slows its own work only, and does not make the node busy: the background work tested with pools of one connection (releases, the relay, copies, template sets, runs of rules, exports and notifications) never asks for a second connection of its own pool while it holds one, so a full pool does not stop it, and the node's heartbeat runs on a pool of its own, so a node busy with jobs is never taken for gone. In a test with every background pool full, the loops of a node took 499 connections of the pool of requests in seven seconds before spec 122 and none after it.

A node runs 7 jobs at once in three lanes: 4 for runs of rules, 1 for short jobs and 2 for long jobs such as imports, releases and copies of branches, so a rule never waits for an import. An import gives way to people: before each page it waits while a request of that node waits at a gate or for a connection, in steps of 10 ms and at most 100 ms a page, so it slows but never stops. `kenwerk_background_yielded_seconds_total` counts that time. A node with role `worker` serves no requests and does not pace its imports.

## A real server (10 November 2026)

The first run on a real server, with 5,000 seeded people, 300 spaces with their own groups and permissions, and 60,000 pages: [the stress test](../reports/2026-11-10-stress-test.md). It corrects the picture above, which used one space and one account: with a real permission model, **PostgreSQL ran out of CPU from about 50 active people** on 8 cores of a CPU from 2012, and turned the extra work away as busy, searches first. Reading a page stayed at about 30 ms and saving at about 60 ms at every level, and no answer was wrong.

| What gave way | On the server | Cause |
|---|---|---|
| Search on file names | 0.3 to 0.9 s a search | The permission check ran again for every candidate file |
| The feed | 1.1 s at 20 people, 2 s at 200 | It worked out every visible page and its versions before keeping 20 |
| The count on the bell | 80 ms each poll | It worked out every visible page on every poll |
| Saving, all 5,000 at once | 3.7 s (p50) | The audit lock, held until a commit is on a disk that syncs about 160 times a second |

### What spec 050 changed

The three queries now ask the permission rule only about the few pages they could show. Measured on 10 November 2026 in PostgreSQL 16 alone, in the development container, on data of the same size made by `scripts/stress/bench-data.sql` (5,000 people, 300 spaces of which 250 open to all, 60,000 pages in trees seven levels deep, 120,000 versions, 300 restricted branches, 12,000 files, 250,000 notifications), for one member who sees 250 spaces. One run each, warm.

| Query | Before | After |
|---|---|---|
| The feed, recent | 379 ms | 20 ms |
| The count on the bell | 55 ms | 5.8 ms |
| File names, a common word | 268 ms | 41 ms |
| File names, a rare word | 277 ms | 18 ms |
| File names, near a typo | 1,363 ms | 78 ms |

The answers are the same: a test compares the new feed with the former query, row by row, for several people and every tab, and the permission tests stay as they were. **The full load test has not been repeated on the server with these changes.** Until it is, the table of the server above is the last measured state.

The audit lock is not changed. A shorter lock would need another design of the chain (ADR-013, ADR-039), which this wave did not prove safe. On a disk that syncs fast it costs little: see the install guide.

### What spec 052 changed

A save no longer takes the audit lock: it writes its event to `audit_pending`, and a worker seals waiting events into the chain every second (ADR-041). Measured on 11 November 2026 in the development container (16 CPUs, a pool of 20), with `TestMeasureSavesUnderTheChainLock`: 32 writers save 1,280 times at once, each save one transaction with one audit event, three runs.

| Saves | Before (lock held to commit) | After |
|---|---|---|
| Saves a second | 1,940 to 2,060 | 16,100 to 18,200 |
| p50 | 15.1 to 15.8 ms | 1.4 to 1.5 ms |
| p95 | 17.4 to 18.4 ms | 2.7 to 3.0 ms |
| p99 | 27.0 to 29.0 ms | 9.1 to 12.9 ms |

The database of the development container runs with `fsync` and `synchronous_commit` off, so no commit waits for the disk there. That is the step the lock was held across, so on a real disk the old way is slower still and these numbers understate the gain. **The stress test has not been repeated on the server with this change.** Until it is, the 3.7 seconds above is the last measured state for all 5,000 at once.

### Measured on the real data set (spec 061)

The second stress test (12 November 2026) found the generated data of spec 050 misleading: on the seeded data of the server the feed did not answer within a minute. Every hot read is now also measured on a dump of that data (5,001 people, 384 spaces, 60,385 pages, 115,022 versions, 1.7 GB), restored into PostgreSQL 16 with `scripts/stress/real-data.sh`, with nothing else running. "Member" is an ordinary member in the most groups; "watcher" is the person who watches the most pages, here every page, and who sees everything.

| Query | Before | After |
|---|---|---|
| Feed, recent, member of 201 spaces | 233 ms; over 2 minutes once pgx used a generic plan | 43 ms |
| Feed, recent, watcher | 79 ms | 35 ms |
| Feed, for you, member | over 2 minutes | 73 ms |
| Feed, for you, watcher of 60,384 pages | over 2 minutes | 233 ms |
| Feed, popular, 32,000 comments in the week | about 320 ms | 187 ms (member), 107 ms (watcher) |
| The page tree of the largest space (3,978 pages) | 36 ms | not changed |
| The storage still free in a space | 3 ms | not changed |
| The count on the bell | 0.2 ms | not changed |
| The spaces a person may see | 6.6 ms | not changed |

The feed is the median of five runs through `feed.Service`; the other rows are single runs of `EXPLAIN ANALYZE`. The last four were 38 to 260 ms in the stress test only because the feed held the database's cores: alone they are fast.

What changed, besides the feed itself:

- **Every query is planned with its values** (`plan_cache_mode = force_custom_plan` on the pool). pgx prepares statements, and after five runs PostgreSQL may keep a generic plan, which cannot see that an optional filter is empty. Planning costs about a millisecond a query.
- **No JIT** (`jit = off` on the pool). PostgreSQL compiled any plan whose estimate looked large, which cost half a second or more each time, on queries that take milliseconds.
- **No read holds the database for long.** Each query of a read stops after 15 seconds and the person is told the server is busy, as when no connection is free. Writes are not limited, so a change is never cut off halfway.

Budgets on that data, checked by `TestTheFeedIsFastOnRealData` when it runs against the dump: recent 150 ms, for you 500 ms, popular 250 ms. **The stress test has not been repeated on the server with these changes.**

### Document control on the real data set (spec 064, wave DC1)

Measured on 13 November 2026 on the same dump, with a tenth of the pages put under control (5,962 pages: 80% approved, 15% never approved, 5% withdrawn, so 1,142 hidden from readers), in the development container while another build ran beside it. "Before" is the dump as restored, at migration 0049.

| Query | Before | After |
|---|---|---|
| The pages a person may see, member | 26 ms | 39 ms |
| The pages a person may see, watcher of every page | 24 ms | 31 ms |
| The pages a person may edit, member and watcher | 46 and 65 ms | 56 and 92 ms |
| The facts of one page for the rule | 0.03 ms | 0.06 ms |
| Feed, recent, member and watcher | 37 and 38 ms | 37 and 36 ms |
| Feed, for you, member | 50 ms | 50 ms |
| Feed, for you, watcher of every page | 226 ms | 390 ms |

The two feed rows compare the former queries with the new ones, run in turn at the same moment by `TestTheFeedKeepsItsHashOnRealData`; the first rows are single runs of `EXPLAIN ANALYZE`. The new cost of "for you" for the watcher is the current version of each of 60,384 watched pages, which bounds the walk so that no version under review shows; it stays inside its budget of 500 ms.

Through the whole application, the median of seven requests (`TestDocumentControlOnRealData`):

| Request | Ordinary page | Controlled page |
|---|---|---|
| Open a page, as a reader | 6.4 ms | 8.0 ms |
| Open a page, as an author who sees the working version | 6.7 ms | 7.5 ms |

The tree of the largest space took 17 ms, search on a common word 28 ms, and the recent feed 28 ms. An approval that makes a working version current, with search, links and tasks, took 12.1 ms as the median of seven, 15.8 ms at most. Spec 064 allows a controlled read 5 ms more than an ordinary one, and a step 20 ms. The visible set is still built once per query as a hash, and the hidden pages are looked up by key: as a join, PostgreSQL first read all 60,385 pages for it.

### The recent feed by windows (spec 122, wave PF2e)

Stress test 3 showed the recent feed take 2.8 s for a member and 4.7 s for a watcher of every page, when PostgreSQL left the newest-first walk for a read of every visible version. The feed now reads the newest 2,000 versions first, no newer than the cursor, then the newest 20,000, then every version as before, and takes the first step that gives the first items of the whole feed (D11 of the spec). The load budget is a count that does not depend on the machine:

| | Budget | Measured |
|---|---|---|
| Versions read by the first step | at most 2,000 (the walk of `page_versions_recent_idx` under a Limit) | 2,000 |
| Buffers of the first step | at most 30 for each version of the window, 100 while a snapshot holds rows back | 9 on 6,000 generated versions; 18 to 20 on the generated data of 60,000 pages with a tenth under control; 70 under a held snapshot |
| Time of the first step in development | at most 50 ms on the dump (budget 150 ms) | not measured on the dump; 48 to 60 ms on the generated data, against 250 to 560 ms for the query that reads every version, which on that data had already left its walk. A feed of one space of 200 pages is read by its pages: 14 to 21 ms (D14) |

The two reads of a step see one snapshot (D13). A reader who sees little, or a space that is quiet, does not walk the three steps (D14). A window ten times wider is skipped when the narrower one holds under a tenth of a page. A space of no more pages than a window is read by its pages in one statement; a larger space ends with that read, not with every version; a feed of every space ends with it for a reader of no more pages than a window. On the generated data (20 items, median of nine, the machine shared with other builds, so the figures move by a third from run to run); every space of that data has 200 pages, so a space larger than a window has not been measured on it:

| Reader and feed | Query of before | Now |
|---|---|---|
| A member, a quiet space (200 pages, the newest of its versions 60 days older than all others) | 373 ms | 15 ms |
| A member, a space of 200 pages | 386 ms | 21 ms |
| A guest of the quiet space, that space | 81 ms | 35 ms |
| A guest of the quiet space, every space (sees 191 pages) | 137 ms | 73 ms |
| A member, every space | 590 ms | 51 ms |
| A guest of 15 old spaces (3,000 pages), every space | 161 ms | **227 ms** |

The last row is slower than before by the first window: the set of visible pages is built a second time, about 30 ms, for a reader whose newest 2,000 versions hold nothing of what they see and who sees more pages than a window. The query of before reads every version and grows with the table; this extra does not. Before D14 every fall-through to the last step was slower than before (a quiet space cost the member 852 ms against 475 ms).

`TestTheFirstStepOfRecentStaysInItsWindowOnManyVersions`, `TestTheLastStepOfRecentOfOneSpaceReadsTheVersionsOfItsPagesOnly` and `TestRecentStaysInItsBudgetWhileASnapshotHoldsBackRows` hold the plan in every `make check`; `TestTheFeedKeepsItsHashOnRealData` holds it on the dump. The generated data is `scripts/stress/bench-data.sql`, not the dump of a server: **the stress test has not been repeated on the server with this change.**

### The content around controlled pages on the real data set (spec 064, wave DC3)

Measured on 14 November 2026 on the same dump, with the same tenth of the pages under control, 80% of them approved by a person, and their files pinned. Other builds ran beside it: the load of the machine was 11 to 13. The feed was measured with the queries of main and of this wave in turn, under that same load.

| Request | Main | This wave |
|---|---|---|
| Feed, recent, member and watcher (median of seven) | 72 and 47 ms | 59 and 48 ms |
| Feed, for you, member | 106 ms | 80 ms |
| Feed, for you, watcher of every page | 789 ms | 582 ms |

Both miss the budget of 500 ms for the watcher of every page on this machine, main by more than this wave; wave DC1 measured 390 ms on a quieter one. The change of this wave is not measurable beside the load. Through the whole application (`TestDocumentControlOnRealData`): a controlled page took 10.5 ms against 8.1 ms for an ordinary one, the tree of the largest space 19 ms, the Files screen of that space 81 to 134 ms, quick search with files 42 to 73 ms, and search on a common word 51 ms as an author and 69 ms as a reader. Seven approvals took 15.4 ms as the median, 26 ms at most. The second search entry held only the working versions waiting for review: after the approvals, none.

### Events through PostgreSQL on the real data set (spec 068, wave EV1)

Measured on 13 November 2026 on the same dump in a PostgreSQL 16 of its own with `fsync` on, by `TestEventsOnRealData`: the new event path with the four real consumers, 32 writers, 20 seconds a stage. This path is built but not switched on in this release; the numbers are for the decision to switch.

| Events a second | Lag p95, every consumer | Database time of the queue |
|---|---|---|
| 5 (the model) | 261 ms | 3.2 ms a second |
| 20 (four times) | 258 ms | 8.1 ms a second, under 1% of a core |
| 85 (the peak) | 258 ms | 13.5 ms a second |
| 170 | 282 ms | 94 ms a second |
| 340 | 7.7 s for notifications, 64 ms for the others | 163 ms a second |
| 20, without LISTEN | 1.19 s | 5.2 ms a second |

The sequencer costs about 0.2 ms of database time per event at four times the model and the cursors as much; at the peak both fall below 0.1 ms. The notifications consumer is the first to fall behind, between 170 and 340 events a second. A backlog of 10,000 events went through all four consumers in 31 seconds. A `page.published` in a space with 1,000 watchers takes the notifications consumer 5 seconds, about 200 notifications a second per lane, as it does through NATS today. Run again with the switch of wave EV2 (spec 068, 7.6) on a busier machine: p95 269 ms at 20 events a second, 7.5 ms of queue database time a second, the backlog in 43 seconds. **Not measured on the server**: the stress series with events (B3), a transaction held open for 15 minutes, and a restart of PostgreSQL under load (B5).

### Sweeps (AU13) on the real data set (spec 121, wave AU13)

Development, on the stress-test dump. Measured on 15 December 2026 by `TestSweepsOnRealData`, in a PostgreSQL 16 of its own with `fsync` on, beside the other builds of the machine. Two rules of the instance each sweep two of the four largest spaces (6,000, 6,000, 5,351 and 5,253 published pages), so each sweep reaches its limit of 10,000 pages. Their condition, a title that holds a text, is never pushed into the listing and never matches: every page is loaded as the account sees it and judged, the costliest way through a page, and no step runs. Three workers run the batches, and the group lets two run at once. Beside them, 16 readers each read a page every 100 ms, as viewers of the spaces, from 1,000 pages they may see.

| What | Reads | p50 | p95 | p99 |
|---|---|---|---|---|
| Page reads alone, 60 s | 9,388 | 14.1 ms | 25.3 ms | 36.2 ms |
| Page reads beside two sweeps, 2 min 3 s | 19,538 | 14.1 ms | 22.8 ms | 29.5 ms |

The numbers are of the second measurement, after the rebase onto wave FX19, with the readers walking the pages in steps of 37 from evenly spread starting points. The first, before it, gave a p95 of 42.7 ms alone and 45.2 ms beside the sweeps.

- **The budget holds.** A page read stays under its budget of 300 ms at p95 (blueprint 01); beside the two sweeps it stayed within the spread of the reads alone (22.8 ms against 25.3 ms; the first measurement saw 2.5 ms more). No pause between batches was needed, and none was added (spec 121, D166).
- **Both sweeps ended at the limit of pages**, `limit_of_pages` after 10,000 pages each, in about 2 minutes together, with no batch resumed.
- **The dry run over the scope** of one rule, 10,000 pages, took 1 minute 37 seconds on its own (1 minute 30 seconds the first time).
- About 1% of the reads answered 404, in both stages alike (74 of 9,462 alone, 158 of 19,696 beside the sweeps). They are left out of the numbers; their share did not change beside the sweeps, and their cause in the sample was not looked into.
- **Not measured:** steps that change pages in a sweep (the steps cost what their module method costs, as in any run, at most 1,000 a run), and two sweeps beside the full stress test at its claim; that is in the plan of stress test 4.

### What traces cost (spec 060)

Measured on 12 November 2026 in the development container (16 CPUs) with `go test ./internal/tracing -bench . -benchmem`, spans going to an exporter that drops them, so the cost of sending to a collector is not in it.

| | Off (the default) | On, one trace in ten kept (default) | On, every trace kept |
|---|---|---|---|
| A request, the tracing part | nothing: not in the chain | about 1.3 µs, 12 allocations | about 2.2 µs, 17 allocations |
| A query in a request whose trace is kept | 0.5 ns, nothing allocated | about 1.6 µs, 14 allocations | about 2.4 µs, 17 allocations |
| A query in a request whose trace is not kept (nine in ten at the default) | 0.5 ns | 33 ns, nothing allocated | |

Off, nothing of tracing runs: the middleware is not in the chain, the pool has no span tracer and events carry no headers, which tests prove. On at the default share, a request of about ten queries costs about 1.3 µs plus 10 times 33 ns in nine requests of ten, and about 17 µs in the tenth: well under a hundredth of a millisecond, against requests of milliseconds. Spans leave in batches in the background; a collector that is down costs a full queue of 2,048 spans and nothing more. **Not measured under load on the server**: wave 7.

## Heavy functions and their limits (spec 110)

What costs far more than a page view, and what keeps one person, one script or one node from taking the rest with it (ASVS 15.1.3, SEC-274). Each limit was checked against the code. None of them has been measured under the load of 5,000 people (ARC-240).

| What | Why it is heavy | What protects it |
|---|---|---|
| Password hashing (Argon2id) | Each hash takes about 19 MiB and a core while it runs, on purpose | At most half the cores of a node hash at once (ARC-236). Signing in has its own quarter of the connections. Failed logins: 50 per address, 10 per account at one address and 100 per account in 15 minutes, counted in memory and in the database, so they hold on every node and after a restart. 100 wrong passwords in a row stop password login for the account (ADR-038) |
| Search and quick search | Ranking reads every match | The class "search and reports": a quarter of the connections of a node, and a wait of at most a second before "busy" (ARC-233, ARC-234). A query of a read stops after 15 seconds. At most 120 heavy requests a minute per person |
| Reports, insights, analytics and the audit log | They read large tables | The same class and the same 120 a minute per person |
| Exports | They read a whole space | One running export per person. A size an administrator sets (2,048 MiB by default). Built by a worker as a job, written to a file as it goes (ARC-212). The routes that answer with a file are in the heavy class |
| Imports | They unpack and write many pages | A size an administrator sets (200 MiB by default); an archive unpacks to at most five times that and 10,000 files, a Markdown file to at most 20 MiB. Run by a worker as a job |
| Imports from Confluence (spec 119) | A space backup can hold a gigabyte and thousands of files | The same size limit, up to 10 GiB, refused before the upload is read when the request announces its size; at most 200,000 entries, 2,000,000 rows and 64 MiB per row of a table, 32 MiB per page text and 128 MiB of history per page; what the archive unpacks to is counted while reading. The worker keeps the archive and a spool of page texts in its temporary folder, so that folder needs room for about twice the upload. One page is written per transaction, and a job hands over to a fresh one after 40 minutes. CI1b adds: at most 2,000 accounts listed in the report (50,000 kept while reading, at most 50,000 more counted once each), 500 groups listed (5,000 kept), 5,000 matched accounts and names, 2,000 confirmed groups, 100 characters per display name, 50 Jira sites, 100 different names in each count of the report, 100,000 rows of the directory of people (about 100 MB at the worst), 500,000 rows and 1,000 bytes per value for each of the tables of properties, links and tasks (the rows past a limit are counted and left out, the import goes on), 200 converted includes per page, 2,000 characters per macro parameter, and 8 MiB for the body of the choices of the people step (413 past it). CI1c adds no table and no limit of its own: a list or a report that an import writes is one block with its settings (cleaned by the same rules as every block), counting the report again reads the kept upload once through the same limits as the first reading, and only one count runs at a time for an import |
| Pasted Markdown | Converting a long text takes a core | Two at a time per node |
| The audit chain | Every change is chained in order | No request waits for it: events are written without a hash, and a worker seals them every second (ARC-203, ARC-237) |
| Editing sockets | Each stays open as long as its editor | 512 per node, 8 per login |
| Forgot password and sign-up | Each hashes and sends mail | 16 at once per node, behind an answer of fixed length; 3 mails per recipient in 15 minutes |
| Incoming calls of rules (spec 121, AU9) | Public: anyone can send one, and a signed call starts a run | Every `/hooks/` route together: 300 calls a minute per network address (an IPv6 address by its /64), in memory on the node and then in the database by a keyed fingerprint, so the count holds on every node and no address is kept. Each node also takes at most 3,000 calls a minute on these routes together, and 120 a minute for one signed address, in memory, before it asks the database anything. A signed address: 120 calls received a minute on every node together, counted before the signature is computed, and 60 accepted; a body of at most 64 KiB. Each answers `429` with `Retry-After: 60`; a refusal never pauses the rule and writes no audit event. Measured: a refused call costs 3 statements, an accepted one 16 with the start of its run, where the unsigned address costs 13 |
| Every request | | Sessions: 1,200 a minute per person. Tokens: 600 a minute per token and 1,200 per person, stricter for an assistant's changes (spec 096). Admission keeps the order of work of each node (ARC-233) |

An operator sets the two limits of a person with `KENWERK_SESSION_REQUESTS_PER_MINUTE` (1,200 by default) and `KENWERK_HEAVY_REQUESTS_PER_MINUTE` (120 by default), or the same keys in lower case in the configuration file (`deploy/kenwerk.example.yaml`); a value below 1 stops the start. A request past a limit of a person gets `429` with `Retry-After: 60`, and the audit log notes it once a minute (`session.rate_limited` or `token.rate_limited`). The limits on requests count per node, in memory: a shared count would cost a write for every request (spec 110, D3). With several nodes a person gets each of them once per node; failed logins are the exception, as they count in the database.

## What stops everything

| What | Result | What to do |
|---|---|---|
| Something holds the audit lock | Since spec 052 no save takes it: only the sealer, the upgrade marker, a backup note, a prune and a release from before ADR-041 do. While it is held, events wait unsealed, and saves go on | Nothing for saves. If events wait more than a minute, System health says so: check that a worker runs |
| Many changes at once that each need a second connection | Since spec 050, work that holds a connection reads through it instead of asking the pool for another, so creating many spaces at once finishes, and any wait that is left ends as busy within 10 seconds | Nothing to set |
| The disk of the data folder is full | Uploads answer 500 "Something went wrong", no half file stays, text still saves, and `/readyz` still says ready | Watch the disk yourself |
| An account that gets 100 wrong passwords from many addresses in 15 minutes | That person cannot log in until the window ends | This limit stops a botnet from guessing. Passkeys and an identity provider do not depend on it |
| The address of the proxy is not in `KENWERK_TRUSTED_PROXIES` | Everyone counts as one address, so 50 failed logins in 15 minutes stop all logins | Set it |

## Failures under load

Six people reading and writing the whole time.

| What was killed | What people saw | Recovery |
|---|---|---|
| The app, restarted after 2 s | Failed requests for 3 seconds, as nothing else was there | At once. Nothing lost |
| The app, stopped normally | Failed requests for 1 second, as there was one node | At once |
| PostgreSQL, restarted after 5 s | "Please try again shortly" for 7.6 seconds | By itself. No event stayed unsent |
| The app during a job | The job stays "running" for up to 70 minutes, and blocks the next export of that person | `fail-stale-jobs`, or Retry in the console |
| PostgreSQL out of memory, during attacks | Errors, then back by itself | By itself |

## Attacks that held

- Every route, as a stranger, a guest, a person of another space and a reader, also on a hidden page: nothing passed and nothing leaked. Lists, blocks and search gave nothing of a hidden page.
- Cross-site writes, forged origins, method override, request smuggling, addresses and headers of 2 MB.
- JSON nested 200,000 deep, a document nested 3,000 deep, links with `javascript:` in many spellings, null bytes, broken UTF-8.
- Path traversal in addresses, file names and archives.
- HTML, SVG and script in uploads, also disguised as images. CRLF and quotes in file names.
- Archive bombs, archives with false sizes, 200,000 entries, and Word files with entities or deep nesting.
- SQL in every search and sort field.
- 19 inside addresses for webhooks, in decimal, hex, IPv6 and with credentials.
- Forged sessions, sessions after logout, after being disabled, and files after a restriction.
- Formulas in CSV exports.
- Changing or removing a row in the audit log, as database owner, is detected.
- A wrong shape of an installation: each mistake is named at start, and passwords stay out of errors.
- A hostile client against the service for editing together: other origins, no session, broken messages.
- Office files that ask for outside images, through the real Gotenberg 8.40: it asked for nothing.

## Not run

- The large shape: several nodes, a NATS cluster, PgBouncer, S3, Helm on a cluster.
- The worker of spec 120 on Kubernetes: the chart is checked by `helm template` and kubeconform only, not on a cluster, so its volume of backups, its first backup and an upgrade from the chart before have not run there. Under systemd it ran in a Debian 13 container (`scripts/deploy-check.sh lxc` and `packages`), not on a Proxmox LXC container or from a built `.deb`.
- 30 people editing one page, and 5,000 simulated people.
- Two versions side by side and a restore: CI and the weekly restore test cover those. They were not repeated here.
- Collabora and draw.io in production use. Since spec 115, CI tries the real Collabora CODE image and the real draw.io under the settings of the guide; an installation's own copies were not tried.
- A real browser against the frames. The sandbox and its policy were read and tested as headers.
- A backlog of events while the worker is down for days.
- DNS rebinding, which needs a name server of our own. The check on every resolved address was read, not attacked.
