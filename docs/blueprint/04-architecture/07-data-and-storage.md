# 04.7: Data and storage

Tables and the permission model are in blueprint 05. This chapter is about how they behave as a system.

## 7.1 PostgreSQL

- **ARC-172** · built · One database holds content, permissions, audit, outbox, jobs and sessions. One backup then covers one consistent moment.
- **ARC-173** · built · Migrations are numbered files, expand or contract, with a five-second `lock_timeout` and a retry. A contract migration waits until every live node knows it.
- **ARC-174** · built · All SQL is parameterised, by hand, without an ORM or generator (ADR-016).
- **ARC-175** · built · The connection pool is `pgxpool`, tuned by the URL. Still open: its default is small, the larger of four and the number of CPUs, so a node under load queues in the pool. The install guide must set `pool_max_conns`, and phase 3 measures it. Since spec 050 the default is 20, work that holds a connection never asks the pool for a second one, and a request waits at most 10 seconds for a connection before it is told "busy".
- **ARC-176** · built · **PgBouncer in transaction mode** needs care. pgx uses named prepared statements by default, so PgBouncer must be 1.21 or newer with `max_prepared_statements` above zero, or the URL sets `default_query_exec_mode=exec`. Built as advice in `docs/operations/install.md`.
- **ARC-177** · built · Nothing in the application uses `LISTEN` or session settings, which transaction pooling never supports. `SET LOCAL` and transaction advisory locks are fine. Keep it that way.
- **ARC-178** · built · **Migrations must not go through PgBouncer in transaction mode.** The runner holds a session advisory lock (`pg_advisory_lock`), which that mode never supports. `KENWERK_MIGRATE_DATABASE_URL` points straight at PostgreSQL, and the install guide says so. A preflight check can detect a wrong setup. Built as advice in `docs/operations/install.md`.
- **ARC-179** · built · Reads stay on the primary. A replica lags, and a person who was just restricted must not read from a stale copy. Analytics and exports may use one later, with care. Built as advice in `docs/operations/install.md`.
- **ARC-180** · built · Long work in a transaction blocks others, so there is one rule: a transaction does one thing for one object.

## 7.2 What grows

Rough figures for 5,000 people over five years. They are to plan with, not measurements.

| Table | Grows with | Rows | Kept | Plan |
|---|---|---|---|---|
| `page_versions` | Publishing | Millions, tens to hundreds of GB | For ever | The largest table. Stored compressed by PostgreSQL, and only the current one is read often |
| `audit_events` | Every change | Tens of millions | By policy (spec 013 D11) | Prune with a signed anchor. Partition by month if it passes memory |
| `search_documents` | Pages | One per page | Follows pages | GIN index |
| `notifications` | Fan-out | Millions at any time | 90 days | Partition by month when deleting hurts, and drop a month at once |
| `outbox_events` | Every change | Days of changes | 7 days | Deleted in the hour task |
| `recent_pages` | Reading | 50 per person | Capped | Fine |
| `page_view_*` | Reading | Small per day | By setting | Days are summed, and details are dropped |
| `jobs`, `mail_queue` | Work | Moderate | 90 days | A periodic task must remove old rows. None does yet |
| `sessions` | Logins | Small | Until expiry | Removed by `purge-identity` |

- **ARC-181** · built · Every table that grows without end has a named keeper: a periodic task or a retention setting. A new table without one fails review.
- **ARC-182** · phase 3 · Partitioning waits for a table larger than memory, which is the rule of thumb in the PostgreSQL manual. It pays when old rows go: dropping a partition is far cheaper than a bulk delete with its vacuum.
- **ARC-183** · later · Partitions stay few. PostgreSQL handles a few thousand well when queries prune them, and months give us tens.

## 7.3 Search

- **ARC-184** · built · Search is PostgreSQL full text with a GIN index, the type the manual prefers, and the `simple` configuration, so every language behaves alike.
- **ARC-185** · built · The index is written in the transaction that publishes. A page is never found with old content or old permissions (ORG-013).
- **ARC-186** · built · Search is not pluggable, and is not meant to be. `search.Index` runs in the caller's transaction, and results pass `perm_visible_pages`. That is what gives ORG-013. Spec 028 measured the need and compared two engines and a standby: PostgreSQL reaches the target, and an engine would lag and need its own permission filter. A search is marked as a read that may lag (ARC-228), so moving it to a standby is ARC-229 and needs no change here.
- **ARC-187** · built · `ts_rank` is gone. Reading every match was the cost, so a search walks the newest pages first and goes to the index of words only if that does not fill the page, in two fixed steps (spec 028, D3). Ranking only the newest matches was refused: everything stays findable (ADR-035).

## 7.4 Files

- **ARC-188** · built · `storage.Store` has four methods: `Put`, `Open`, `Delete`, `Healthy`. Disk is the first store.
- **ARC-189** · built · A file on disk is written to a temporary name first, so a failed upload leaves nothing.
- **ARC-190** · built · Removing a file is queued in the same transaction as the delete (`storage_deletions`), and worked off later. A crash can never leave a file behind for good. Since wave FX19 a file is removed 6 hours after it was queued, so a backup that dumped the database before the removal still finds every file the dump points at.
- **ARC-191** · built · `Store` gains `List`, to find files nothing points to.
- **ARC-192** · phase 3 · The S3 store implements the same interface. `Open` needs a reader that seeks, so range reads replace the local file. S3 reads its own writes at once, so an upload can be read straight after.
- **ARC-193** · phase 3 · Files always stream through the API, with no presigned addresses. A presigned address would skip the permission check, the audit of a download, and our locked-down headers. API nodes carry the bytes, and that is the price. See the trade-offs in chapter 9.
- **ARC-194** · built · Stored files are encrypted (ADR-011, SEC-725). Each file has its own data key, wrapped by the key in `master.key` and bound to the file's name, and the body is sealed in chunks of 64 KiB with AES-256-GCM, so memory does not grow with a file and a range read decrypts only what it needs. Files written before this release are encrypted by a job that resumes where it stopped; until it is done they are still read, and after it plain files are refused (spec 032). The job remembers the last file it finished, so a store of millions of files gets through. The key in `master.key` can be replaced while the instance runs: `kenwerk key reseal` seals every file and value again with the new key (spec 034).
- **ARC-195** · built · Derived files have their own prefix: `previews/`, `exports/`, later `collab/`. They can always be made again, so a backup may leave them out.
- **ARC-196** · built · Keys of derived files hold a hash of the source, so one preview serves all copies of the same file (spec 032).
