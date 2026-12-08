# 120: A worker on Kubernetes, LXC and the packages (wave CS6)

Status: built (CS6)
Phase: 1.0 (`docs/blueprint/08-roadmap/05-waves-to-1-0.md`, wave CS6; ADR-056, answer 3)
Lines: CSL-006, CSL-421, CSL-422 of blueprint 11, and the parts of CSL-320 and CSL-321 that spec 075 gives CS6

## Problem

Since spec 070, Docker Compose runs two processes: the server, which holds only the application role, and the backup service, which holds the owner of the tables and the backup key. It migrates, signs the audit checkpoints, makes the backups and carries out a restore. Spec 118 (wave CS2a) rewrote that service in Go as `kenwerk worker run`.

The Helm chart, the LXC script and the packages still run one process that holds both database addresses (CSL-006). That process migrates and signs, and nothing makes a backup. The threat model lists this under "Accepted for now", and the console's Worker section says that Kubernetes and the packages run no worker. Backups must happen by themselves on every platform Kenwerk installs on, not only in Compose.

**Question 3 of the roadmap** ("Which ways to install does 1.0 call supported?") was answered by the product owner on 2026-11-30 (ADR-056, answer 3): CS2 and CS6 come before 1.0, so the packages, LXC and Kubernetes get a worker too. This spec builds that answer; it takes no decision on that question.

## The study

Read against CS2a's head (`56df3c65`) before anything was built: spec 075 (section CS6), spec 118 with what it leaves to CS2b, blueprint 11 chapters 03, 05, 06 and 11, `deploy/` (chart, Terraform module, LXC script, systemd unit, package scripts, backup image), `.goreleaser.yaml`, `scripts/deploy-check.sh`, the CI job that installs the `.deb` and `.rpm`, `cmd/kenwerk/{worker,worker_run,worker_start,restore,backup}.go`, `internal/worker`, `internal/restore/run.go`, `internal/config`, the console's `admin-worker.tsx` and `admin-running.tsx`, and the operations guides.

What the study found, each with what follows from it:

1. **The chart's names are taken.** In `mode: split` the chart already has a Deployment `<release>-worker` with the component label `worker` and the value `worker.replicas`: the pods of the queue role (`KENWERK_ROLE=worker`), which hold no secret beyond the server's. The worker of spec 075 needs another name (D3).
2. **The volume of files is ReadWriteOnce in `mode: single`.** The worker reads the files for a backup and writes them for a restore. A pod of its own would have to run on the node of the app's pod, and Kubernetes does not keep a pod off a node where another holds such a volume: after the app's next `Recreate`, its new pod may land on another node and wait for ever for the volume the worker holds. The clamd pods of spec 111 accept that risk for a cache of signatures; for the wiki itself it would be an outage (D2).
3. **The app's pods mount the whole Secret.** Dropping the variable `KENWERK_MIGRATE_DATABASE_URL_FILE` would leave the file `migrate-database-url` in the app container. Only `items:` keeps it out (D4). The `database-role` init container, which makes the application role, also holds the owner in every pod of the app.
4. **`KENWERK_MIGRATE_ON_START` defaults to true.** A server without the owner's address and without `false` would try to migrate as the application role (`config.LeavesMigrations`). The server of every platform needs it set (D4, D8).
5. **A restore from the console cannot work where `master.key` lies outside the data folder.** The restore runs the database first and the files second (`restore.Runner.restore`). `RestoreFiles` refuses a data folder without `master.key` and writes the backup's key back into it. The chart keeps the key in a read-only Secret, so on Kubernetes the database would be restored and the files step would fail, leaving every node waiting and a way back that fails the same way (D11).
6. **The restored files go to a fixed user**, `65532:65532`, the user of the distroless image. Under systemd the server is the system user `kenwerk`, so a restore would hand the data folder to a user that does not exist there (D12).
7. **A worker that is not root cannot give a backup away.** `handOver` gives each backup to the owner of the backup folder. On Kubernetes the worker runs as 65532 and a fresh volume belongs to root, so every backup would fail at the hand-over (D13).
8. **The shared group of CSL-422 cannot read the data.** The server writes `master.key` with mode 0600 and the folders of stored files with 0700. A worker in the server's group could read neither. The Compose worker reads them as root with only `DAC_OVERRIDE` and `CHOWN` (D6).
9. **The backup packs a folder of secrets**, `/secrets` by default, and the tar step fails when it is missing. That folder must hold what a restore of the whole machine needs, and never the backup key (D5, D7).
10. **The worker's sentence about a missing key** says "run sh scripts/setup-secrets.sh", which exists only beside `compose.yaml`; the console's restore sentences name "the folder with compose.yaml" and Compose's commands (D14).
11. **`helm upgrade --reuse-values`**, which the console's upgrade page shows, keeps the values of the release before and does not take new defaults. A template that reads a new value without a default fails to render on that upgrade (D5).
12. **An installation of the release before** has a Secret without a backup key, and on packages a `kenwerk.env` with the owner's address. Both must go on working after the upgrade: the worker's key is optional, and the package never enables the worker by itself (D5, D9).
13. **The LXC script installs `postgresql` from the distribution.** Debian 12 ships PostgreSQL 15, which Kenwerk refuses (it needs 16). This is older than this wave; the test runs on Debian 13, and `install.md` names the releases that work (D10).
14. **No migration is needed.** `ops.workers` (spec 118) already holds the platform, and every change here is in the deploy files, the worker's wiring and the console's words.

Found while building, by the LXC check in a container with systemd:

15. **The server writes `master.key` only after the worker has migrated.** A server that does not migrate waits before it makes its key and its folders, so waiting for `master.key` before starting the worker waits in vain. The worker's first backup came in the same round as its migrations, a few seconds before the server made `master.key` and the folder `objects`: a race that could fail the first backup, and that made a restore of it leave `objects` to the worker, so the server could store no file (D8, D12).
16. **Packages turned off by a container image.** Debian's container image forbids starting services while packages install, and installs no D-Bus, which `systemd-run` needs. A real LXC container has neither limit, but the script now starts PostgreSQL and D-Bus itself (D8).

## Decisions

Each decided on the product owner's behalf on 2026-12-06, may be overruled. D2 and D6 differ from what blueprint 11 wrote (CSL-421, CSL-1207; CSL-422, CSL-1208); the reasons are above, in findings 2 and 8.

- **D1. One worker per installation, on every platform**, running `kenwerk worker run` with `KENWERK_WORKER_PLATFORM` set: `kubernetes` in the chart, `systemd` in the units. The server of every platform holds only the application role and `KENWERK_MIGRATE_ON_START=false`; the worker alone holds the owner of the tables and the backup key, as in Compose since spec 070.
- **D2. Kubernetes, `mode: single`: the worker is a second container, `backup`, in the one pod**, not a Deployment of its own. The pod is already one replica with `Recreate`, so there is one worker and it never overlaps itself. The two containers share the pod's volumes of files and nothing else: the owner's address and the backup key are mounted only into `backup`, and containers in a pod do not see each other's mounts or processes. The pod gets the annotation `kubectl.kubernetes.io/default-container: kenwerk`, so `kubectl logs` and `kubectl exec` still reach the server.
- **D3. Kubernetes, `mode: split`: a Deployment `<release>-backup`**, component `backup`, one replica, `Recreate`, from the backup image. Split mode already needs a volume of files every pod can write (ReadWriteMany), so the worker's pod may run on any node. The name follows Compose's service and image (`backup`, `kenwerk-backup`); `worker` stays the queue role's.
- **D4. The app's containers mount only `database-url` and `master-key`** of the Secret, through `items:`, and run with `KENWERK_MIGRATE_ON_START=false`. The `database-role` init container runs only in the pod that holds the worker: in `mode: single` the one pod, in `mode: split` the backup Deployment. In split mode the app's pods restart until the backup pod has made the application role, once, at the first install.
- **D5. The worker's things in the chart.** The backup key is the key `backup-key` of the same Secret, mounted on its own and optional, into `backup` only. Without it the worker still migrates and checks the event log, and its row says how to add the key; the console shows that. Backups go to a volume claim `<release>-backups` (value `backup.persistence`, 20 GiB, ReadWriteOnce, or `existingClaim`), mounted only in `backup`. The folder of secrets packed with each backup is the worker's own mount of `database-url`, `migrate-database-url` and `master-key`, never the backup key. Every new value has a default inside the template, so `helm upgrade --reuse-values` from the release before renders. The Terraform module generates `backup-key` with the other secrets.
- **D6. systemd: a second unit, `kenwerk-worker.service`, as the user `kenwerk-worker`, with the ambient capabilities `CAP_DAC_OVERRIDE` and `CAP_CHOWN` and nothing else**, as the Compose worker has them. It reads `master.key` (mode 0600) and the stored files (0700), writes the data folder during a restore and hands the restored files to the server's user. The sandbox of the server's unit holds for it too, with `ProtectSystem=strict`: it may write only the data folder and its backup folder. The shared group of CSL-422 would need the server to write its key and files group-readable; that weakens the server for every installation to serve the worker.
- **D7. systemd's files.** `/etc/kenwerk/worker.env` (mode 0600, root: systemd reads it before it starts the unit) holds the owner's address, the application's address, the folders and the platform. The backup key is `/etc/kenwerk-backup/backup.key` (0640, `root:kenwerk-worker`), outside `/etc/kenwerk`, because `/etc/kenwerk` is the folder of secrets packed with each backup. Backups go to `/var/lib/kenwerk-backups` (0700, `kenwerk-worker`). `/etc/kenwerk/kenwerk.env` keeps only the application role and gets `KENWERK_MIGRATE_ON_START=false`.
- **D8. The LXC script installs both units and starts them together.** The worker migrates; the server waits on its page until then (spec 070) and then writes `master.key`. Until `master.key` is there the worker starts no backup, neither the console's nor one on its own interval, and records none as failed; it still migrates, signs and reports. So its first backup holds the key and the server's folders (finding 15). The script installs `gnupg` and D-Bus beside PostgreSQL, starts PostgreSQL and D-Bus, makes the backup key, and prints where it is and that a copy belongs in a password safe.
- **D9. The packages ship the worker's unit and make its user and folders, but never enable or start it.** A new installation follows `install.md`'s steps for both units. An upgrade from the release before keeps the old layout: `kenwerk.service` still holds the owner's address and migrates as before, and the worker's unit does not start without `/etc/kenwerk/worker.env` (`ConditionPathExists`). The postinstall message names the move, which `upgrade.md` describes. The packages recommend `gnupg` (`gnupg2` on RPM) and the PostgreSQL client, which hold `gpg` and `pg_dump`.
- **D10. The LXC script stays apt-based**, and `install.md` says it needs a distribution whose PostgreSQL is 16 or newer, such as Debian 13 or Ubuntu 24.04. The test runs on Debian 13.
- **D11. No restore from the console where the master key is not in the data folder.** The worker reports the capability `restore` only when `master.key` is the data folder's own, and the restore's check refuses before any node stops, with a sentence that names the platform's way. On Kubernetes, a restore stays by command for now (`backup-restore.md`). Putting back a key that lives in a Secret is a change to the restore of spec 059, for a later wave.
- **D12. The restored files go to the owner of the data folder's `master.key`**, which is the server's user on every platform, read before the folder is emptied and written into the mark of a restore under way, so the way back after a stop finds it. The restore makes the folder `objects` before it hands the files over, so a backup without it still leaves the server a folder it can write. A mark from an earlier release, which is empty, keeps the user of the image (`65532:65532`).
- **D13. A worker that is not root keeps its backups as its own.** Only root can give files away; on Kubernetes the backup folder belongs to the pod's group already. Compose's worker is root and goes on handing each backup to the folder's owner.
- **D14. The platform's words.** The worker's sentence about a missing key, the Worker section's sentence for no worker, and the restore's commands and sentences name the platform of the newest live worker: `docker compose logs backup`, `kubectl logs deploy/<release> -c backup`, `journalctl -u kenwerk-worker`. Compose, and a platform not known, keep the words of before, because only Compose ran a worker before this release.
- **D15. `restore-way-back` and `restore-request` read the worker's folders from its settings** (`KENWERK_BACKUP_DIR`, `KENWERK_BACKUP_KEY_FILE`) when no flag names them, so on systemd one command runs them with the worker's file: `sudo systemd-run --wait --pipe -p EnvironmentFile=/etc/kenwerk/worker.env kenwerk backup restore-way-back`.
- **D16. Proof as far as one machine allows.** `scripts/deploy-check.sh` gains two parts: `lxc` runs `install-lxc.sh` in a Debian 13 container with systemd as its first process, and `packages` installs the files and scripts of the package the same way and upgrades an installation of the old layout. The Helm part renders both modes and checks what each pod holds. A cluster run waits for the cluster of ADR-040 (spec 075); `limits.md` says so.

## Behaviour

1. **Kubernetes.** `helm install` gives a pod `<release>` with the containers `kenwerk` and `backup` (`mode: single`), or the Deployments `<release>-api`, `<release>-worker` and `<release>-backup` (`mode: split`). The worker migrates within a minute; the app waits on its page until then. It signs the audit checkpoints and backs up every 4 hours into `<release>-backups`. Administration, Overview, Worker shows one worker on Kubernetes.
2. **LXC.** `sh deploy/install-lxc.sh https://wiki.example.com` installs PostgreSQL and gnupg, the two roles, `kenwerk.service` and `kenwerk-worker.service`, and the backup key. Backups go to `/var/lib/kenwerk-backups`; codes appear in `journalctl -u kenwerk-worker`.
3. **Packages.** A new installation installs both units, disabled. The guide's steps write `kenwerk.env`, `worker.env` and the key, then enable both. An upgrade of the old layout keeps working; the move is four steps in `upgrade.md`.
4. **The console.** Worker section: with no worker, one line per platform says how to start one. The backup page's sentences about the key and the restore's code, the way back and the command line name the platform's command.

## Threat model

What changes, against the attackers of `docs/security/threat-model.md`:

| Asset | Threat | Control | Proof |
|---|---|---|---|
| The owner of the tables, on Kubernetes | A compromised app container migrates, disables the audit log's trigger, or forges a checkpoint | The app's containers mount only `database-url` and `master-key`; the owner's address and the backup key are mounted only into `backup` (D2, D4). Containers of one pod share no mounts and no process namespace (the chart does not set `shareProcessNamespace`) | `deploy-check helm`: the rendered app containers hold no `migrate-database-url`, no `backup-key` and `KENWERK_MIGRATE_ON_START=false`; a Go test over the template; a mutation |
| The owner of the tables, under systemd | The server's process reads the owner's address or the backup key | `kenwerk.env` has no owner's address; `worker.env` is 0600 root, read by systemd; the key is 0640 `root:kenwerk-worker`; the server runs as `kenwerk` without capabilities | `deploy-check lxc`: as `kenwerk`, reading `worker.env` and the key fails; a Go test over the script and the units; mutations |
| The host, under systemd | The worker, which reads any file through `CAP_DAC_OVERRIDE`, is taken over and reads or writes the host | Its own user; only the two capabilities; `NoNewPrivileges`, `ProtectSystem=strict` (writes only to the data and backup folders), `ProtectHome`, `PrivateTmp`, `PrivateDevices`, no other address families; it parses no input from people, only the database's answers and its own folders | The unit is checked by a Go test; `systemd-analyze security` is listed in the report |
| A restore on Kubernetes | A console restore leaves every node waiting, the database restored and the files not | No `restore` capability and a refusal before any node stops, where the key is not in the data folder (D11) | Unit tests of the capability and of the check; a mutation |
| The restored data folder | Handed to a user that is not the server's, so the server cannot read its key after a restore | The owner of the old `master.key`, kept in the mark (D12) | Unit tests; the restore in `deploy-check lxc`; a mutation |
| Backups on Kubernetes | Read by the app's pods | The backup volume is mounted only into `backup` | `deploy-check helm` |

The line of "Accepted for now" about Helm, the LXC script and the packages goes, and two lines are added to the table of assets: the worker on Kubernetes (a container in the app's pod in single mode) and the worker under systemd (two capabilities).

What it does not cover: an operator who keeps the old layout of a package, where the server keeps the owner's address until the move (D9). That is the operator's choice, as an old `compose.yaml` was in spec 070; the server logs it at each upgrade.

## Load budget

The model has room for four times its database work (ADR-036). This wave adds a process where none ran; it adds nothing to a request.

- **Per installation, steady:** the worker's round of spec 118, at most once a minute: one upsert of `ops.workers`, one read of two settings keys, `backup next`, the migration status and the checkpoint check. About 2 ms of database time a minute, as in Compose. The server no longer migrates or signs, so its own job of signing goes, which was the same work.
- **A backup every 4 hours:** `pg_dump` of the database as Compose makes it, on the same PostgreSQL. On the real-data dump of wave PF it takes the time Compose's takes; this wave changes nothing in it.
- **The events check, hourly:** the four statements of `events.Check` (spec 068).
- **Disk:** the backups, 42 by default, on the volume claim or in `/var/lib/kenwerk-backups`. `backup-restore.md` says how to size it: about 42 times a compressed backup.
- **Requests, saving, reading and search** do not change. `internal/app/query_budget_test.go` keeps its numbers.

## Rolling upgrades

- **Kubernetes, from the chart before:** the new pod has no owner's address in the app container; the worker migrates. Without `backup-key` in the Secret it migrates, but makes no backup and signs no checkpoint, and says why; an upgrade still waits for a backup noted in the last 24 hours, as before (ADR-040). With `--reuse-values` the new values take their defaults.
- **Packages, from the release before:** nothing changes until the operator moves (D9).
- **LXC script:** a new installation only; an installation of the script before upgrades like a package installation and moves the same way.
- **A rollback** to the release before: the old chart gives the app the owner's address again; the old package's unit holds what `kenwerk.env` holds. A backup made by the worker is restored by the scripts as before.

## Acceptance criteria

- [x] The chart, both modes: the app containers hold only `database-url` and `master-key` and `KENWERK_MIGRATE_ON_START=false`; the worker holds the owner, the key (optional) and the backup volume; one worker, never two; the default container is the server (`deploy-check helm`; `TestOnlyTheWorkerHoldsTheOwnerOnKubernetes`).
- [x] The chart renders with `--set backup=null`, as `--reuse-values` from the release before leaves it (`deploy-check helm`).
- [x] The LXC script, in a container with systemd: the server holds no owner's address; the worker migrates, backs up, signs a checkpoint, reports itself as `systemd` with `backup` and `restore`, writes a restore's code to the journal, and restores a backup over the installation with the server serving again (`deploy-check lxc`).
- [x] The package's files and scripts: a new installation leaves the worker disabled; an installation of the old layout keeps serving after the upgrade, and moves by the guide's steps (`deploy-check packages`).
- [x] The server's unit and `kenwerk.env` never hold the owner's address; the worker's unit runs as its own user with only the two capabilities (`TestOnlyTheWorkerHoldsTheOwnerUnderSystemd`, `TestTheServersUnitHoldsNoOwnerUnderSystemd`, `TestTheWorkersUnitHasOnlyTwoCapabilities`).
- [x] No restore capability and a refusal before any node stops where `master.key` is not in the data folder (`TestNoRestoreWhereTheKeyIsNotInTheDataFolder`, `TestTheCheckRefusesARestoreThatCouldNotPutTheKeyBack`).
- [x] Restored files go to the owner of the old key, also after a stop halfway (`TestRestoredFilesGoToTheServersUser`).
- [x] The worker's first backup waits for the server's `master.key` (`TestTheFirstBackupWaitsForTheServersMasterKey`), and after a restore the server serves and owns every file (`deploy-check lxc`).
- [x] A worker that is not root keeps its backup (`TestAWorkerThatIsNotRootKeepsItsBackup`, `TestAWorkerThatIsNotRootLeavesABackupInRootsFolderAlone`).
- [x] The worker's sentence about a missing key names its platform's way (`TestTheMissingKeySentenceNamesThePlatform`).
- [x] The console's commands follow the platform; Compose's words do not change (`worker-platform.test.ts`, the design pictures).

## Provenance

Our own design, from spec 075, spec 118 and blueprint 11. The systemd directives and the Kubernetes objects are used as their own documentation describes them. No outside code or text.
