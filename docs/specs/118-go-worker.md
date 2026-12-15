# 118: The worker in Go, and what it reports (wave CS2a)

Status: built (CS2a); CS2b planned below
Phase: 1.0 (`docs/blueprint/08-roadmap/05-waves-to-1-0.md`, wave CS2; ADR-056, answer 3)

## Problem

Spec 075 makes the console control and a worker do the work. Today the worker is a shell loop, `deploy/backup/backup-service.sh`, that runs only in Docker Compose. Its loop, its backup and its handling of a restore are tested only by the restore drill, and the Helm chart, the LXC script and the packages have no worker at all (CSL-006). The console cannot tell which worker runs, of which release, on which platform, with which key and what it can do; it shows one row of `backup_worker` and guesses the rest.

Wave CS2 of spec 075 builds the worker in Go and its tasks. The study below finds that this is too large for one change, and that the two halves have different readers: wave CS6 (the worker on Kubernetes, LXC and the packages, before 1.0) needs only the worker in Go and what it reports, while every kind of task (the restore test, the prune, contract migrations now, the key steps) belongs to waves CS3 to CS5, after 1.0. So CS2 is split (D1):

- **CS2a, this change:** `kenwerk worker run`, the loop in Go; `ops.workers` with platform, version, capabilities, targets, key, log level and the settings the worker started with; the Worker section with the workers; the workers and their platform on the upgrade page; the log level for a while reaching the worker; and the hourly events check.
- **CS2b, next:** `ops.tasks` with its grants and trigger, the tiers in one table and their mails, codes and seals for every third-tier task, `kenwerk task request`, cancel, the cleaner, the `WorkerCode` component, the tasks on the Worker section, and the Configuration page with one tab per process.

## The study

Each line was read against the code of main `eabf712e` before anything was built (blueprint 09, "Every phase starts with a study"). Read: `deploy/backup/backup-service.sh`, `cmd/kenwerk/{worker,backup,restore}.go`, `internal/{backups,restore,keys,app,settings,health,events,httpapi,mcp}`, `compose.yaml`, `Dockerfile`, `scripts/restore-drill.sh`, `scripts/upgrade-test.sh`, the console's `admin-installation.tsx` and `admin-running.tsx`, and blueprint 11 in full.

What exists:

- **The loop** is bash. Each round, at most a minute apart: `kenwerk worker migrate`, `kenwerk worker checkpoint`, then `kenwerk backup next`, which answers one line (`restore`, `code`, `say`, `now`, `wait`). A backup is `pg_dump | gpg`, `tar | gpg` of the data folder without the key files, each key file through `gpg`, `tar | gpg` of the secrets, `sha256sum`, `chown` to the folder's owner, a rename from `.partial-kenwerk-<time>`, `kenwerk backup note`, `kenwerk backup report`, and a prune that never keeps fewer than the held floor of spec 076. When the console cannot answer, the loop backs up on its own interval. A restore is `restore-prepare`, a safety backup without a prune, then `restore-run`, or `restore-abort` when the safety backup failed. The image's entrypoint is the script with `loop` as default; the AWS and Azure templates and Helm's `app-role` step call the same script, and `scripts/deploy-check/app-role-test.sh` runs `app-role` under a plain postgres image without the kenwerk binary.
- **Codes.** `restore.Gate` (spec 070) makes the ten-digit code and the seals from a key derived from the backup key; `keys.Worker.MAC` derives it. The loop writes the code line `To restore <backup>, enter this confirmation code in the console: 12345-67890 (valid 30 minutes)`; the restore drill reads it by those words.
- **What the console knows of the worker** is one row of `backup_worker` (migration 0048): seen, default interval and keep, key fingerprint, held floor. The upgrade page lists `nodes` only, and shows the commands of all three platforms (spec 075, D29).
- **The log level for a while** (wave CS1) reaches every node through `settings.ReadRuntime` every five seconds; the worker does not follow it (D32 of spec 075).
- **`events check`** is a command (spec 068); nothing runs it on a schedule.
- **Console reads** are `SessionOnly(Permission(administrator))` with scope `admin:system` (spec 096), as every area of CS1 is. An assistant that calls them through `call_api` is told the read needs a person in the browser.

### The lines

"Built" means this change makes the line true and proves it; "partly" says what stays open and where. 94 lines: the 93 of the roadmap row and CSL-591, which spec 075 places in CS2 and the row left out (spec 075 wins where the row differs).

| Line | What it asks | What existed | CS2a | Open, and where |
|---|---|---|---|---|
| CSL-300 | Recovery stays a command | `once`, `way-back`, restore commands | built: `kenwerk worker once`, `way-back` and `app-role` stay commands; the loop needs no console | |
| CSL-301 | Security decides the guard | chapter 06 | built: the worker's capabilities and row are written only by the owner of the tables (D3) | the tiers table in CS2b |
| CSL-302 | Platform as a capability | nothing | built: platform and capabilities in `ops.workers` (D5, D6) | |
| CSL-303 | Start-up settings shown, not changed | server only | built: the worker reports its settings, read-only (D13) | the tab per process in CS2b |
| CSL-304 | Secrets stay where they are | `(set)` | built: the report holds `(set)` and the key's fingerprint, never a value | |
| CSL-310 | The counts of the sorting | chapter 03 | built: unchanged by this wave, checked | |
| CSL-320 | What each area needs per platform | Compose only | partly: the worker reports its platform; the Worker section says how Compose adds one, and the upgrade page shows the way of the worker's platform | Kubernetes, LXC and packages in CS6 |
| CSL-321 | No worker: no action, the way to add one | backup line | partly: the Worker section says that no worker has reported, with each platform's way | the platform's commands in every area in CS6 |
| CSL-351 | Restore off until on, and loud | built (spec 069) | built: unchanged | |
| CSL-352 | Ask again before admin rights | fresh login exists | partly: unchanged | the tiers of every task in CS2b |
| CSL-353 | Show migrations, control apart | upgrade page | built: the upgrade page shows the workers with the migration each knows | running contract migrations now in CS4 |
| CSL-356 | The log level for a while | nodes only | built: the worker follows it (D11) | |
| CSL-357 | Ending sessions in the console | built | built: unchanged | |
| CSL-359 | Maintenance keeps its way out open | built | built: unchanged | |
| CSL-361 | A restore checks before it changes | built (spec 059) | partly: unchanged | the restore test in CS3 |
| CSL-362 | The worker pattern is Kenwerk's own | spec 070 | partly: the worker reports what it can do | tasks in CS2b |
| CSL-400 | The worker does what needs a secret | shell loop | built: the Go loop holds the owner and the backup key | |
| CSL-401 | The server changes plain database work | built | built: unchanged | |
| CSL-405 to CSL-409 | `ops.tasks`, one open, claims, limits, validation | nothing | | CS2b |
| CSL-410 | The worker says what it can do | nothing | partly: each round it upserts its row with platform, version, migration, database time, key fingerprint, capabilities and targets | `409 no_worker` on task routes in CS2b |
| CSL-411 | `backup_worker` stays | built | built: still written each round; the console shows an older worker from it (D17) | |
| CSL-412 | The worker's version on the upgrade page | nothing | built, with a warning for another release than the newest node | |
| CSL-413 | The worker reports its settings | nothing | built (D13) | shown per process in CS2b |
| CSL-420 | `kenwerk worker run` | bash | built (D8, D9) | |
| CSL-421, CSL-422 | Kubernetes, LXC | | | CS6 |
| CSL-423 | A task's context ends with its limit | | | CS2b |
| CSL-430 to CSL-434 | Codes and seals for tier 3, `task request` | restore only | | CS2b |
| CSL-440 to CSL-444 | Audit, progress, mails, failures, cleaner of tasks | | | CS2b |
| CSL-447 | Across releases | | partly: an older worker shows through `backup_worker`; a newer worker against a database without `ops.workers` goes on (tests) | ignoring `ops.tasks` and the CI job in both orders in CS2b |
| CSL-448 | Expand only, grants, trigger | | partly: `ops.workers` is a new table; the application role may only read it (D3) | `ops.tasks`, its grants and trigger in CS2b |
| CSL-450 to CSL-455 | The three tiers | | | CS2b |
| CSL-560 | The upgrade page | nodes | partly: the workers with platform, version, migration and last seen | why an expand migration waits, with the kinds of spec 054 |
| CSL-562 | How to upgrade on this platform | all three | built: the newest live worker's platform decides; all three when none is known (D19) | |
| CSL-570 | The log level for a while | nodes | built: the worker follows, and may be named alone (D11) | |
| CSL-574 | Operator lines at every level | witness only | built: the code lines of the worker at level error (D10) | |
| CSL-591 | The hourly events check | command | built (D12) | |
| CSL-595 | System, Worker | nothing | partly: the workers | the tasks in CS2b |
| CSL-596 | Cancel a task | | | CS2b |
| CSL-602, CSL-603, CSL-605, CSL-606 | Configuration per process | server only | | CS2b (the worker's list is reported now) |
| CSL-607 | Each row links to what it means | partly (wave CS1) | | CS2b, with the tabs per process |
| CSL-611 | What the page costs | | | CS2b, with CSL-705 |
| CSL-700 | The worker's round | | partly: one upsert and one read of the log level a round, beside what the shell already ran (load budget below) | the read of the oldest open task in CS2b |
| CSL-703 | Pages while open | | partly: the Worker section reads `ops.workers` and `backup_worker`, two small tables, every 15 seconds | the benchmark on the dump with the tasks list in CS2b |
| CSL-705 | The Configuration page's cost | | | CS2b |
| CSL-709 | The events check's cost | the check | partly: hourly by the worker; its cost on the dump is measured by spec 068's real-data test | a benchmark at 4 million rows |
| CSL-711 | Mail of tier 2 and 3 | | | CS2b |
| CSL-800 | The sections | Upgrades, Events | partly: Worker sits in Overview after System health | Encryption key in CS5 |
| CSL-801 | An experimental section that is off is absent | `sectionsShown` | partly: unchanged; CS2a adds no experimental part | the console parts in CS3 to CS5 |
| CSL-805 to CSL-808, CSL-810 | Actions, the code, re-authentication, progress, waiting changes | restore only | | CS2b |
| CSL-809 | Tables in a `TableBox` | | built for the Worker section | |
| CSL-811 | The standard states, and no worker | | built for the Worker section | |
| CSL-816 | Worker: workers, then tasks | | partly: the workers table | the tasks table in CS2b |
| CSL-818 | Configuration tabs | | | CS2b |
| CSL-830 | One word per concept | | built: "worker", and "In Docker Compose this is the backup service" | |
| CSL-831 | Plain sentences for tier 3 | | | CS2b |
| CSL-835 | Keyboard, focus, no colour alone | | partly: the Worker section has no flow; axe in its pictures | the tier-3 flow in CS2b |
| CSL-836 | Narrow screens | | built: the workers table scrolls in its `TableBox` | |
| CSL-900 | No worker at all | backup line | built: the Worker section says so, the read-only areas work | |
| CSL-901 | A task killed halfway | | | CS2b |
| CSL-902 | Two workers | | partly: both report, the console shows both and warns | the claim test in CS2b |
| CSL-903 | A worker of an older release | | built: no capability in `ops.workers`, shown from `backup_worker`, warned on the upgrade page | |
| CSL-904 | A worker without the backup key | | built: no backup, restore or checkpoint capability; its row says the key is missing | |
| CSL-905 | The worker's clock is off | | partly: `seen_at`, the log level's end and the events check's hour come from the database's clock | claims and code expiry in CS2b |
| CSL-940 | The log level for one node that stops | nodes | built: the worker applies an override for every process or for its id | |
| CSL-941 | Thresholds that cross | built | built: unchanged | |
| CSL-942 | Entering a code during maintenance | | | CS2b |
| CSL-943 | The waiting page of an upgrade | | built: the worker keeps running its rounds while every node waits | |
| CSL-944 | Nodes with different configuration | | | CS2b, with CSL-603 |
| CSL-945, CSL-946 | The requester loses rights or is disabled | | | CS2b |
| CSL-948 | PgBouncer in transaction mode | | partly: the loop keeps no session state between statements | the claims in CS2b |

CS2a turns 31 lines into built and 20 into partly; 43 wait for CS2b. CS6 (CSL-006, CSL-421, CSL-422) follows CS2a directly.

## Decisions

Each decided on the product owner's behalf on 2026-12-06, may be overruled.

- **D1. CS2 is built in two parts**, CS2a and CS2b, with the boundary above. CS6 needs only CS2a; every kind of task arrives after 1.0 (CS3 to CS5), so `ops.tasks` without a kind would be machinery nobody can use yet. CS2b is built before 1.0 all the same, as spec 075 and ADR-056 place CS2.
- **D2. The loop lives in `internal/worker`**, with its duties passed in: migrating, signing checkpoints, asking what to do, backing up, restoring and the events check. `cmd/kenwerk` wires the real duties, which live in packages the worker must not import (`internal/app`). So the order of a round is tested in Go with fakes, and the real steps by the existing tests and the restore drill.
- **D3. Only the worker writes `ops.workers`, as the owner of the tables.** The application role may read it and nothing else (`GrantApp` revokes the rest). A compromised app process could otherwise make the console offer what no worker can do, or hide a worker. Where one role holds both (the Helm chart and the packages until CS6), that role is the owner. `backup_worker` stays written through the application role, as the release before expects.
- **D4. Every time that matters comes from the database's clock.** The row's `seen_at` is the database's `now()`, the beat returns it, and the worker judges the end of a log level and the hour of the events check by it. A worker is live when seen in the last two minutes (CSL-410).
- **D5. The platform** is `KENWERK_WORKER_PLATFORM` when set (`compose`, `kubernetes` or `systemd`; anything else refuses the start); otherwise `kubernetes` when `KUBERNETES_SERVICE_HOST` is set, `systemd` when `INVOCATION_ID` is, `compose` when `/.dockerenv` exists, and `unknown` else. `compose.yaml` sets it. With `unknown` the console shows the commands of every platform, as before.
- **D6. The capabilities of CS2a** are `migrate` (it holds the owner of the tables), `backup`, `restore` and `checkpoint` (it holds a readable backup key, the backup folder is a folder and the key is not in it) and `events_check`. The kinds of tasks join with their waves. A worker of the release before reports none, because it has no row.
- **D7. Targets.** One target, the backup folder, named `local`, of kind `folder`, with its free bytes. S3 waits for wave 9 of spec 048; the list has room for more.
- **D8. The backup in Go keeps the backup of the shell**, file for file: `database.dump.gpg` (`pg_dump -Fc --exclude-table-data='ops.*'`), `files.tar.gz.gpg` (the data folder without the key files and `nats`), `master.key.gpg` and its `.next` and `.previous`, `secrets.tar.gpg`, and `SHA256SUMS` in the format of `sha256sum`, so `scripts/restore.sh` and the restore of spec 059 read it unchanged. `pg_dump`, `tar` and `gpg` stay outside tools, called without a shell, the password of the owner through `PGPASSWORD` and never on a command line (spec 072). The checksums, the folder that only appears whole (`.partial-kenwerk-<time>`, then a rename), the hand-over to the folder's owner and the prune with the held floor of spec 076 are Go.
- **D9. `backup-service.sh` keeps `once`, `way-back` and `app-role`.** `loop`, the default, becomes `exec kenwerk worker run`, so a `compose.yaml` from before with the new image still runs the Go loop; `once` becomes `exec kenwerk worker once`. `app-role` stays shell: the cloud templates and its test run it without the kenwerk binary. The folders are settings of the worker (`KENWERK_BACKUP_DIR`, `KENWERK_BACKUP_KEY_FILE`, `KENWERK_BACKUP_SECRETS_DIR`), with the Compose paths as defaults, so CS6 can place them elsewhere.
- **D10. The lines an operator acts on are written at every level**: the code of a restore, the code of fewer backups (spec 076) and the witness of a checkpoint. They keep their words; the restore drill and operators read them.
- **D11. The worker follows the log level for a while** as a node does: every process, or the one named by its id. The console's dialog lists the workers beside the nodes. The worker reports the level it runs at in its row.
- **D12. The events check runs hourly in the worker**, after the backup step of a round, by the database's clock. Its result (when, and the rule broken with its detail) goes in the worker's row, and the work line of System health shows a breach as a problem with its rule. A breach is also logged at level error.
- **D13. The worker's settings** are reported once at its start, in its row: `config.Inspect` as the Configuration page reads it (secrets as `(set)`), and its own (`BACKUP_INTERVAL`, `BACKUP_KEEP`, `BACKUP_DIR`, `BACKUP_KEY_FILE`, `BACKUP_SECRETS_DIR`, `WORKER_PLATFORM`) with their source. They do not change while it runs; a new start writes them again.
- **D14. A worker row not seen for seven days is removed** by the next beat of any worker, in the same statement. A worker that stops leaves its row at once.
- **D15. Two live workers** are shown both, with a warning on the Worker section and the upgrade page (CSL-902). The backups stay single as before: a requested backup is claimed once (spec 058, D4).
- **D16. Worker** is a tool section of Overview, after System health (CSL-800 as spec 081 arranges it), with the document `operations/backup-restore.md`.
- **D17. A worker of the release before** has no row in `ops.workers`. When none is live and `backup_worker` was seen within 15 minutes, the Worker section shows "a worker of an earlier release" with its key state, and the upgrade page warns.
- **D18. The Worker section is read through `GET /api/v1/admin/workers`**, `SessionOnly(Permission(administrator))` with scope `admin:system`, as every console read of CS1. An assistant reaches the route and is told that it needs a person in the browser.
- **D19. How to upgrade** shows the command of the newest live worker's platform; all three when no worker is live or its platform is unknown.
- **D20. `kenwerk worker run` stops cleanly** on SIGTERM: it finishes the step it is in (a backup is cut short only by the context of the round), leaves its row, and exits 0.
- **D21. The worker packs the stored files itself** (wave FX19, decided on the product owner's behalf on 2026-12-14), with Go's `archive/tar` and `compress/gzip`, into the same `files.tar.gz.gpg` with the names of `tar -C data -czf - .`, so D8 holds and `scripts/restore.sh` with busybox and the restore of spec 059 read it unchanged. GNU tar fails when a folder changes while it reads it, which in a running installation it always does. The packer leaves out the keys, the queue's folder and temporary files (`.upload-` and `.health-` of the store anywhere, `import-`, `export-`, `bundle-` and `scan-` in the data folder), notes in the log and leaves out a file removed after the walk listed it, and fails on any other file it cannot read. A stored file that vanished fails it too, since D22 keeps those for 6 hours; only the files of `objects/` that are removed at once (exports, imports, previews and appearance) may vanish. An upload, a new version, a bundle or a Confluence page that rolls back queues the files it had just stored for removal, as every removal of a stored file is queued, so they wait out the 6 hours of D22 as well. A data folder that is a link is followed and packed whole, and a master key inside it is left out also when it is named by the folder the link points at; one that is no folder fails the backup.
- **D22. A stored file is removed 6 hours after its removal was queued** (same wave and date). The dump comes before the files, so a file removed after the dump may be one the dump points at; with the grace, every such file is still there while a backup takes less than 6 hours.

## Behaviour

1. `kenwerk worker run` does, each round at most a minute apart and at once after a backup or restore: migrate; sign a checkpoint when it holds the key; write its row; ask what to do and do it (a restore, a code line, a backup); then, once an hour, check the event log.
2. In Docker Compose nothing changes for the operator: `docker compose up -d` runs the loop, `docker compose run --rm backup once` makes one backup, `way-back` and `app-role` work as before.
3. Administration, Overview, **Worker** lists every worker that reported: platform, release, migration, last seen, the log level, what it can do in words, its backup folder with its free space, and whether it holds the backup key. With none, it says that no worker has reported and how each platform adds one. Two live workers, or a worker of an older release, are warned about.
4. **Upgrades** lists the workers beside the nodes, warns when a worker runs another release than the newest node, and shows how to upgrade on the worker's platform.
5. A log level for a while reaches the worker within a round, and the worker may be chosen alone.
6. A breach of the event log's rules shows on System health within an hour.

## Permissions and audit

- New route `GET /api/v1/admin/workers`: `SessionOnly(Permission(administrator))`, scope `admin:system`. It only reads.
- No state change of a person: the worker's row is a report, like the node registry, and writes no audit event. The backups, restores, migrations and checkpoints it carries out keep their audit events.
- `ops.workers` belongs to `internal/worker`. It holds no personal data: a worker id, platform, release, capabilities, the backup folder's path and free space, and settings with secrets as `(set)`.

## Data

Migration `0097_worker_reports.sql` (expand): `ops.workers` (id, platform, version, max_migration, started_at, seen_at, log_level, key_fingerprint, capabilities, targets, settings, problem, events_checked_at, events_breach) with checks on every bounded column. In schema `ops`, so a backup holds it without rows and a restore never brings it back (spec 059). The application role keeps `SELECT` only.

## Load budget

The model has room for four times its database work (ADR-036); this wave adds almost nothing to it.

- **The round** (at most once a minute): one upsert of `ops.workers` that also removes rows older than seven days through its primary key and a small table, and one read of two keys of `settings` for the log level. About 1 ms of database time a minute, beside the statements of `backup next`, migrate and checkpoint that the shell already ran each round.
- **The events check**: once an hour, the four statements of `events.Check` (spec 068 measured them on the real-data dump).
- **The health facts** gain one read of the newest events check in `ops.workers`, a table of a handful of rows, inside the reading every node already caches for 30 seconds.
- **The Worker section while open**: two reads of tables with a handful of rows, every 15 seconds. The upgrade page gains the same read of `ops.workers`.
- **Requests, saving, reading and search** do not change. `internal/app/query_budget_test.go` keeps its numbers.

## Rolling upgrades

- **An older worker against this server** (Compose with a new server image and an old `KENWERK_BACKUP_IMAGE`): it writes `backup_worker` and no row of `ops.workers`, so the console shows it as a worker of an earlier release, with no capabilities, and the upgrade page warns. Backups, restores and codes work as before.
- **This worker against an older server**: the worker migrates first (it is the only process with the owner), so `ops.workers` exists before it writes. While a migration waits (for a backup, spec 040), its beat finds no table and goes on without a row; the backup that unblocks the migration still runs.
- **The older server on a database this worker migrated**: `ops.workers` and `nodes.settings` are unknown to it and harmless.
- **A rollback** keeps the new table; an older worker ignores it.

## CS2b, the second part

- `ops.tasks` and its partial unique index, grants and trigger (CSL-405 to CSL-409, CSL-448); a test kind in tests, real kinds with CS3 to CS5.
- The tiers in one table read by route, worker and tests, and their mails (CSL-450 to CSL-455, CSL-711).
- The code and seal for every third-tier task, `kenwerk task request` (CSL-430 to CSL-434); the `WorkerCode` component from the restore's form (CSL-806).
- Reporting back: audit per transition, progress, mails, failures, the cleaner (CSL-440 to CSL-444); cancel (CSL-596); the requester who loses rights or is disabled (CSL-945, CSL-946); codes during maintenance (CSL-942).
- The task read in the round, a task's context and its limit (CSL-423, CSL-700), a task killed halfway (CSL-901), claims by two workers (CSL-902), claims and code expiry by the database's clock (CSL-905, CSL-948).
- The Configuration page with one tab per process, the mark for settings that differ, the worker's own settings and the platform's file (CSL-602, CSL-603, CSL-605, CSL-606, CSL-611, CSL-705, CSL-818, CSL-944). Nodes report their list then; the worker reports it now.
- The tasks on the Worker section (CSL-595, CSL-816) and the screen patterns (CSL-805, CSL-807, CSL-808, CSL-810, CSL-831, CSL-835).
- The CI upgrade job running a worker of each release against the other's server (CSL-447).

## Acceptance criteria

- [x] One round migrates, signs, writes its row, asks and acts, in that order, and a backup goes before the events check (`TestARoundDoesItsDutiesInOrder`); a failed step is logged and the round goes on (`TestAFailedDutyDoesNotStopTheRound`).
- [x] When the console cannot answer, the worker backs up on its own interval (`TestWithoutTheConsoleTheWorkerBacksUpOnItsOwnInterval`).
- [x] The backup refuses without a key and with the key in the backup folder, and leaves no partial folder behind (`TestABackupRefusesWithoutAKeyOrWithTheKeyBesideIt`, `TestAFailedBackupLeavesNoFolder`).
- [x] The backup writes the files of the shell, keeps `ops` without rows and keeps the password off the command line (`TestTheBackupWritesTheFilesOfTheShell`).
- [x] The prune keeps the newest, never fewer than the held floor, and nothing while a restore runs or the floor cannot be read (`TestThePruneKeepsTheHeldFloor`).
- [x] The row: capabilities follow what the worker holds (`TestCapabilitiesFollowWhatTheWorkerHolds`), the application role cannot write it (`TestTheApplicationRoleCannotWriteAWorkerRow`), a row of seven days is removed, and `seen_at` is the database's time (`TestTheBeatUsesTheDatabaseClock`).
- [x] A worker against a database without `ops.workers` goes on (`TestANewerWorkerOnAnOlderDatabaseGoesOn`); an older worker shows from `backup_worker` (`TestAWorkerOfAnEarlierReleaseShowsFromItsOldRow`).
- [x] The log level for a while reaches the worker, alone or with every process, and ends by the database's time (`TestTheWorkerFollowsTheLogLevelForAWhile`); the code line is written at level error (`TestTheCodeLineIsWrittenAtEveryLevel`).
- [x] The events check runs once an hour and a breach shows on System health (`TestTheEventsCheckRunsHourly`, `TestABreachOfTheEventLogShowsOnSystemHealth`).
- [x] The route: administrators read the workers; a member is refused, a token is refused (`TestTheWorkersAreReadByAdministratorsOnly`).
- [x] The upgrade page lists the workers, warns about another release, and picks the platform's command (`TestTheUpgradePageListsTheWorkers`).
- [x] The Worker section's pictures: one worker, two workers, none (`0-design.spec.ts`).
- [x] The restore drill passes against the Go loop.

## Provenance

Our own design, from spec 075 and blueprint 11, chapters 05 and 11. No outside code or text.
