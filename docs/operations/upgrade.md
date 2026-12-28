# Upgrading Kenwerk

Written for: operators.

```sh
git pull && docker compose up -d --build     # or: docker compose pull && docker compose up -d
```

That is all. There are no manual steps. If you changed a setting or the configuration file, check it first: `docker compose run --rm --no-deps -T kenwerk config check` refuses what a start would refuse, without starting ([install.md](install.md#checking-a-change-before-a-restart)).

**Build the backup service too.** Since spec 070 it runs the migrations, so `docker compose up -d --build` must rebuild it with the server. With pulled images, set `KENWERK_BACKUP_IMAGE` to the backup image of the same release, and with the profile `collab` also `KENWERK_COLLAB_IMAGE`. A server whose database waits for a backup service of an older release shows "The database waits for the backup service to migrate it", with the command that fixes it.

**The PDF and office helpers keep their own pace.** With `--profile pdf` or `--profile office`, their image is built once from `deploy/pdf`, and a cached build keeps the security updates of that day. Build it again without the cache now and then, as [install.md](install.md#helpers-and-what-they-may-reach) says, or point `KENWERK_PDF_IMAGE` at the signed image the project publishes with each release and every Monday.

### Upgrading to the layout of spec 070

`compose.yaml` no longer gives the server the owner of the tables; the backup service holds it alone, and the server waits until it has migrated. What to do depends on how you upgrade:

- **With the `compose.yaml` of the repository** (`git pull`): nothing more. The server loses the secret `migrate_database_url` and gets `KENWERK_MIGRATE_ON_START: "false"`; the backup service migrates, signs the checkpoints and asks for a code before a restore.
- **With a `compose.yaml` of your own**, kept from before: it keeps working. The server still holds both addresses and migrates as before, beside the backup service, and logs at each upgrade that the new layout leaves this to the backup service. To move: remove `KENWERK_MIGRATE_DATABASE_URL_FILE` and `migrate_database_url` from the `kenwerk` service, add `KENWERK_MIGRATE_ON_START: "false"` to it, and add `KENWERK_UPGRADE_BACKUP_MAX_AGE` and `KENWERK_CONTRACT_GRACE` to the `backup` service if you set them.
- **Without the backup service:** keep the server's owner address, as before; it migrates and signs as it did.

Nothing is lost either way: the change of checkpoint key is a position in the chain, and older checkpoints keep verifying with the key they were made with.

### Moving to the worker on packages and Kubernetes

Since spec 120 the worker runs on every platform, not only on Compose. A new installation gets it at once; an existing one moves as follows. Until it moves, it keeps working as before: the server holds the owner of the tables and migrates, and no backup is made.

**Packages (.deb, .rpm) and `deploy/install-lxc.sh`.** The package installs `kenwerk-worker.service` and the user `kenwerk-worker` but never turns the worker on; after the upgrade it prints that this installation has no worker yet. To move, as root:

1. Make the backup key: `head -c 32 /dev/urandom | base64 >/etc/kenwerk-backup/backup.key`, then `chgrp kenwerk-worker` and `chmod 640` it. Copy it to a password safe.
2. Write `/etc/kenwerk/worker.env` with `umask 077`, holding `KENWERK_WORKER_PLATFORM=systemd`, `KENWERK_DATA_DIR=/var/lib/kenwerk`, the server's `KENWERK_DATABASE_URL`, its `KENWERK_MIGRATE_DATABASE_URL`, `KENWERK_BACKUP_DIR=/var/lib/kenwerk-backups`, `KENWERK_BACKUP_KEY_FILE=/etc/kenwerk-backup/backup.key` and `KENWERK_BACKUP_SECRETS_DIR=/etc/kenwerk`.
3. In `/etc/kenwerk/kenwerk.env`, remove `KENWERK_MIGRATE_DATABASE_URL` and add `KENWERK_MIGRATE_ON_START=false`. With a configuration file, remove `migrate_database_url` from it instead.
4. Give the owner of the tables `pg_signal_backend`, as the superuser of PostgreSQL: `su postgres -c "psql -c 'GRANT pg_signal_backend TO kenwerk_owner'"` (with your own name of the owner). A restore from the console ends the server's sessions with it before it makes the tables again; without it the restore stops and the server waits until you restore by hand.
5. `systemctl restart kenwerk && systemctl enable --now kenwerk-worker`. Within a minute the worker makes its first backup and shows on Overview, Worker.

`scripts/deploy-check.sh packages` runs these steps on Debian 13 with systemd.

**Helm.** `helm upgrade` adds the container `backup` (mode `single`) or the Deployment `<release>-backup` (mode `split`), the volume claim `<release>-backups`, and takes the owner of the tables away from the server. Add the key `backup-key` to the chart's Secret first, as [deploy-kubernetes.md](deploy-kubernetes.md#backups-and-upgrades) says: without it the worker migrates and signs, but shows on Overview, Worker that it makes no backup. `helm upgrade --reuse-values` works: the worker's values have defaults. The Terraform module adds the key by itself.

With one node, Compose stops the old container and starts the new one, so people wait a few seconds. Zero downtime needs two or more nodes behind a load balancer, replaced one at a time.

### The network and the stop of Compose (wave FX17)

- **The network of the project is pinned.** `compose.yaml` now gives the default network of the project the range `172.16.239.0/24` (change it with `KENWERK_NETWORK_SUBNET` in `.env`), and `KENWERK_TRUSTED_PROXIES`, when empty, trusts only the loopback and that range, in place of all of `172.16.0.0/12`. Run `docker compose down` before the `up` of the new release (it keeps the volumes, so your data and keys stay): a changed range of an existing network is something only a recent Compose (tried with 2.40) recreates by itself, and an older one stops with an error about the network that is in use. Either way the network and the containers on it are made again once, so everything restarts. **Act if** your proxy is on another Docker network (it then no longer gets its clients' addresses believed, and every login counts as one address until you add that network's range to `KENWERK_TRUSTED_PROXIES`), if the range already exists on the host, or if two Kenwerk installations share a host (give each its own `KENWERK_NETWORK_SUBNET`). A value you set in `KENWERK_TRUSTED_PROXIES` is never changed.
- **A running backup is no longer cut at ten seconds.** The backup service has `stop_grace_period: 30m`: a stop, `down`, or the `up` of a new release waits for a backup or restore that is running, up to 30 minutes, and is quick when none runs. In a `compose.yaml` of your own, add the line to the backup service. Where a platform allows less, the template sets what it allows and its guide says so: 120 seconds on Amazon ECS with Fargate ([deploy-aws.md](deploy-aws.md)), 600 seconds on Azure Container Apps ([deploy-azure.md](deploy-azure.md)). Kubernetes takes the 1800 seconds of the chart.
- **The scanner services run read-only as `clamav`** (profile `scanner`). The first start after the upgrade may take a minute longer while `clamd` loads the signatures; its volume `clamav` is kept.

### The stop of PostgreSQL and busy nodes (wave FX19)

- **PostgreSQL finishes its shutdown checkpoint.** The `postgres` service of `compose.yaml` has `stop_grace_period: 5m`. A stop, `down` or the `up` of a new release used to kill PostgreSQL ten seconds after the signal, in the middle of the checkpoint it writes when it stops, so the next start had to recover. It is still quick when little changed. In a `compose.yaml` of your own, add the line to the `postgres` service. Helm, AWS, Azure and the packages use a PostgreSQL that the chart or template does not run: a managed database, or the distribution's own service, which stops PostgreSQL its own way.
- **A busy node stays ready.** `/readyz` answers 200 with the note `busy` where it answered 503 `busy`; see [limits.md](limits.md). Each node takes up to four more database connections: 2 for `/readyz` and 2 for the renewals of leases and the heartbeats of jobs, so count 24 a node by default.
- **Background work and a database outage.** A periodic task or a job stops when its worker could not renew it for about a minute and a half, so an outage of the database that long ends all of them; each is taken up again once the database answers, and a rule run goes on where it stopped (spec 121, D141, D144). A busy pool of work does not count: renewals have connections of their own.
- **Stopping the host.** Compose now waits up to 5 minutes for PostgreSQL and up to 30 minutes for a running backup. On a host where systemd runs Docker, systemd gives `docker.service` 90 seconds to stop by default, and then kills it with its containers, so a shutdown or reboot of the host still cuts both off. Docker itself waits for the longest stop grace of its containers. Give the service the same time with a drop-in: run `sudo systemctl edit docker.service`, add `[Service]` and `TimeoutStopSec=35min`, and save. It only changes how long systemd waits; a host with nothing running still stops at once.
- **During a rolling upgrade.** A node of the previous release shows no sign of life for the jobs it runs, so those keep the old bound of their time limit and 10 minutes before they count as left, and a node of the previous release fails left jobs by that bound without settling what they were for. A retried automation run of a node of the previous release does not know which steps were under way, and may do such a step again. Finish the upgrade of the nodes that run the worker before relying on either.

## What happens

1. The new version starts and first checks that it may migrate (below). Then it applies **expand** migrations. They only add things, so the running version keeps working. In Compose the backup service does this, within a minute, and the server waits on its page until it is done (spec 070); elsewhere the node itself does.
2. With several nodes, you replace them one at a time. Old and new run side by side on the same database.
3. Every node reports its version and the migrations it knows, every 15 seconds.
4. When every live node knows a pending **contract** migration, and the newest node has been up for a day, the worker runs it automatically: in Compose the backup service, elsewhere a node's worker. It is recorded in the audit log as `system.contract_migrated`. The day leaves room to notice a problem the next working day and still roll back. Set `KENWERK_CONTRACT_GRACE` to change it, such as `72h` for a longer window, or `0s` on a test installation.

`kenwerk migrate --contract` runs them by hand if you ever need to.

Every migration runs with a time limit of a minute (`statement_timeout`), besides the five seconds it may wait for a lock. A migration that runs longer stops, rolls back and names itself in the log, so it cannot hold a busy table; nothing is half done. A migration that needs longer says so in its first lines, with the reason. Indexes on large tables are built alongside the traffic (`CREATE INDEX CONCURRENTLY`), outside a transaction; if such a build fails, it leaves an invalid index behind, and the next start names it and stops until it is dropped:

```
error: db: migration 0050_example failed: index pages_title_idx was left invalid by a failed concurrent build; drop it with DROP INDEX CONCURRENTLY and start again
```

Which releases may run side by side, and for how long, is in [version-skew.md](version-skew.md).

## The checks before migrating

A node only checks when it has something to migrate, so a plain restart never waits for them. If a check fails, nothing is migrated and the node **waits** (spec 054): it stays running, logs every reason at once, and checks again every minute, such as:

```
waiting before the upgrade: upgrade refused before migrating: the data folder has 300 MiB free and needs 512 MiB; the queue (NATS) does not answer
```

While it waits:

- every page in the browser shows "Waiting before an upgrade", with the kind of problem and the commands that fix it, but no figures or dates, since anyone can open it;
- `/readyz` answers 503 with the kinds of problem, so a load balancer sends nobody, and `/livez` answers 200;
- `docker compose ps` shows it running and, after its first three minutes, unhealthy, and `docker inspect` shows the reason in its health log;
- it touches nothing in the database.

Once the cause is fixed it migrates by itself within a minute. `docker compose kill -s HUP kenwerk` makes it check at once; `scripts/backup.sh` does that after a backup, when the node shows as unhealthy. Releases before spec 054 exited instead, and Compose restarted them in a loop.

| Check | Refuses when |
|---|---|
| PostgreSQL | The server is older than PostgreSQL 16. Also for `kenwerk migrate` |
| Free space | The data folder has less than 512 MiB free |
| Queue | NATS does not answer |
| Backup | No backup was noted in the last 24 hours, or within `KENWERK_UPGRADE_BACKUP_MAX_AGE` when that is set, such as `48h` (at least `5m`, or `off`). Also for `kenwerk migrate`. The first upgrade of an installation that never noted a backup goes on once, below (ADR-040, ADR-042) |
| Newer database | A newer release has already run a contract migration. Also for a node with `KENWERK_MIGRATE_ON_START=false`. This one stops the node, as the database is beyond what it can read |
| Migrations elsewhere | A node with `KENWERK_MIGRATE_ON_START=false` finds migrations of its release not run yet. It waits with the kind `migrations` and looks again every 5 seconds, until the backup service or `kenwerk migrate` ran them (spec 070). It names the backup too when that is what the migration waits for |

**An upgrade waits without a backup of the last 24 hours.** The backup service of `compose.yaml` makes one every 4 hours ([backup-restore.md](backup-restore.md)), so an installation that runs it never waits. The reason in the log looks like this:

```
waiting before the upgrade: upgrade refused before migrating: no backup was noted: run scripts/backup.sh or the backup service first (docker compose run --rm backup once), or upgrade once without one (docker compose run --rm --entrypoint kenwerk backup migrate --without-backup; without Compose, kenwerk migrate --without-backup where KENWERK_MIGRATE_DATABASE_URL is set), or set KENWERK_UPGRADE_BACKUP_MAX_AGE=off to upgrade without one
```

Since wave FX18 the worker makes that backup itself: when a migration is refused for want of a recent backup and for nothing else, it backs up the database as it is (the schema of the release before), notes the backup, and migrates in the same round, whatever schedule the console holds. A backup that fails is tried again after the worker's interval (4 hours by default), not every minute, and says why in the worker's log. Before this, an installation whose newest noted backup was more than 24 hours old, with a console schedule that said to wait, stayed in that state until an operator ran `docker compose run --rm backup once`. A node that migrates for itself (`KENWERK_MIGRATE_ON_START=true`, no backup service) cannot make the backup and still waits as below.

The ways on, best first:

1. **Make a backup:** `docker compose run --rm backup once`, or `bash scripts/backup.sh <folder> <key>`. The node migrates within a minute.
2. **Upgrade once without one:** `docker compose run --rm --entrypoint kenwerk backup migrate --without-backup`, in the backup service, which holds the owner of the tables (with an old `compose.yaml`: `docker compose run --rm kenwerk migrate --without-backup`). It writes `system.upgrade_without_backup` with the reason `operator_override` to the audit log. The next upgrade asks for a backup again.
3. **Switch the check off:** `KENWERK_UPGRADE_BACKUP_MAX_AGE=off`. Every later upgrade then goes on without a backup too, with only a warning in the log, so prefer the first two.

**The first upgrade under the rule** (ADR-042): an installation that holds data, never noted a backup, and never upgraded without one, is not stopped by the backup check once. The node logs `UPGRADING WITHOUT A RECENT BACKUP` as a warning, writes `system.upgrade_without_backup` with the reason `first_upgrade_under_the_backup_rule`, and migrates. The health page keeps warning that no backup was ever noted. From the next upgrade on, the rule holds in full. The other checks are never waived.

A new installation is never asked for a backup: it has nothing to back up.

The backup service and `scripts/backup.sh` note each complete backup in the audit log as `system.backup_noted`. A backup made another way can be noted with `docker compose exec kenwerk kenwerk backup note`, or `docker compose run --rm --no-deps kenwerk backup note` when the node is not running, but only once it is complete.

## The marker before an upgrade

Before a node migrates a database that holds data, it writes `system.upgrade_started` to the audit log: the highest migration before, the one it migrates to, its version, and when the last backup was noted. If an upgrade goes wrong in a way a rollback cannot fix, restore the backup that this marker names, as in [backup-restore.md](backup-restore.md), and start the version you had.

## Newest main, on a test installation

Every landing on main is published as images on ghcr.io, some minutes later: `kenwerk`, `kenwerk-backup` and `kenwerk-collab`, tagged `main-<first 8 of the commit>`. The tag `main` follows the newest landing, but stays behind when a build failed or two landings came close together, and it moves image by image, so for a moment, or after a failure, it can name two commits. Use the tag of one commit. **They are untested builds, not releases, and only for test installations.** The database only moves forward: once a build has migrated it, there is no way back to an older release except restoring a backup from before. They exist for amd64 only; on arm64, build from the sources.

1. **Make a backup first**, with the images you run now: `docker compose run --rm backup once`.
2. Take the sources of the same commit, for its `compose.yaml`: `git fetch && git checkout <commit>`.
3. Name the images in `.env`, always of one commit:

   ```
   KENWERK_IMAGE=ghcr.io/dr1ns0menop/kenwerk:main-<first 8 of the commit>
   KENWERK_BACKUP_IMAGE=ghcr.io/dr1ns0menop/kenwerk-backup:main-<first 8 of the commit>
   KENWERK_COLLAB_IMAGE=ghcr.io/dr1ns0menop/kenwerk-collab:main-<first 8 of the commit>
   ```

   The last one only counts with the profile `collab`.
4. `docker compose pull kenwerk backup && docker compose up -d --wait`, without `--build`. With the profile, add `--profile collab` to both and `collab` to the pull. `docker compose exec kenwerk kenwerk version` then prints the tag.

The images are signed as those of a release are, but under the name of their own workflow, so the checks of a release in [install.md](install.md#checking-what-you-downloaded) refuse them. To check one:

```sh
cosign verify ghcr.io/dr1ns0menop/kenwerk:main-<first 8 of the commit> \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  --certificate-identity "https://github.com/Dr1nS0menOp/Kenwerk/.github/workflows/main-images.yml@refs/heads/main"
```

## Experimental parts after an upgrade

Since migration 0054 (ADR-043, spec 069), automation rules, databases, bundles between instances and restore from the console are experimental and off on a new installation. The upgrade keeps on what the installation already used, once, from the traces each part leaves:

| Part | Kept on when |
|---|---|
| Automation rules | a rule exists, at the instance or in a space |
| Databases | a database exists, also one in the trash |
| Bundles between instances | a bundle export is still listed among the jobs, or the audit log holds a bundle import |
| Restore from the console | a restore was ever asked for in the console |

Afterwards, look under Administration, Organising, Experimental parts, and turn on what you use that left no trace: a bundle export whose job was already cleaned up, for example. Turning a part off deletes nothing: a rule stays and stops running, a database stays and can still be edited, only new ones wait. Public sites and analytics keep their own switches, unchanged by the upgrade.

Three experimental parts came later and leave no trace before they exist, so they are off after the upgrade that brings them: draft and published spaces (`publishing`, spec 073), guided templates (`guided_templates`, spec 074) and the header and footer of the installation (`header_footer`, spec 089, [header-and-footer.md](header-and-footer.md)). Guided templates cannot be turned on while a node of the previous release still runs: finish the upgrade of every node first.

The security overview (`security_overview`, spec 088) came later still and starts off in the same way. It stores nothing and may be turned on during an upgrade; saving the experimental parts on a node of the previous release turns it off again, and turning it on once more afterwards is all it takes.

## Draft and published spaces during an upgrade

Draft and published spaces (`publishing`, spec 073) stay off after an upgrade until an administrator turns them on; [published-spaces.md](published-spaces.md) is the operator guide. What an upgrade must take care of once pairs exist:

- **Expand only.** Migrations 0061, 0064 and 0072 add tables, columns with defaults, wider checks and triggers that do nothing outside a pair. No contract migration belongs to this part, so a rollback finds every table the previous release reads.
- **An older node cannot write into a published space.** A trigger in the database refuses every write of page content in a published space that is not a release, so a node of the previous release, which does not know the rule, shows its user an ordinary error and changes nothing. Readers keep reading.
- **Background work needs the newer release.** Runs of more than one page, approval releases, starting a draft space from a space with content, the space-wide verification and the weekly check are work of the worker. A worker of the previous release leaves a job kind it does not know for one that does, so finish upgrading every node that runs the worker before you start such work. A run going during the upgrade shows as stopped once its node stops, and is resumed from the release screen with the versions of its preview.
- **Rolling back** after pairs exist leaves published spaces read-only through the trigger, and the previous release has no screen for them. Roll forward again to change them, or end the pairs first (Space settings, Published space, End the link), which works while the part is off.
- **After the upgrade**, the health page shows the line Published spaces: the consistency check of every pair runs once a week by itself, and once after the part is turned on again. `kenwerk check publishing` runs it from the command line, and `--fix` recomputes what differs.

## Single sign-on after an upgrade

Since spec 071, single sign-on makes no account at a first login unless `KENWERK_OIDC_AUTO_CREATE=true` is set, and then only for an address the provider marks as verified. An installation that relied on accounts being made at the first login sets `KENWERK_OIDC_AUTO_CREATE=true` before upgrading. When its provider does not mark addresses as verified (Authentik by default, Entra ID), it also marks them there, or sets `KENWERK_OIDC_ALLOW_UNVERIFIED_EMAIL=true` when only the organisation can set an address at the provider (`docs/operations/identity-providers.md`). People who already have an account log in as before.

## Erased personal parts after an upgrade

Since migration 0057, the check of the audit log counts the personal parts of events that are gone, and fails when more are gone than recorded erasures removed. Anonymising someone records how many parts it erased. The migration counts the parts erased before, so an installation that anonymised people earlier still checks whole. While nodes of the previous release still run, an anonymisation on such a node records no count; finish the upgrade of every node before anonymising anyone.

## Events from NATS to PostgreSQL

Since migration 0059 (spec 068, wave EV2) the events can go through PostgreSQL instead of NATS. The upgrade does not switch by itself: events keep going through NATS until an operator says otherwise. The release that removes NATS will refuse to upgrade until the switch is made and NATS is drained, and say so.

To switch, once every node runs this release or the one before it (migration 0053 or later):

```
docker compose exec kenwerk kenwerk events switch postgres
docker compose exec kenwerk kenwerk events status
```

The switch waits while a node of an older release has been seen in the last five minutes, and names it. From the next relay batch on, every new event goes to the event log; the workers start its consumers within five seconds. Their NATS consumers keep running and finish what NATS still holds, including retries that wait up to an hour. A worker notes within a minute of NATS being empty that it is drained; `events status` then says `NATS: drained at` with the time, and `release without NATS: may be installed`.

To undo the switch, at any time and without waiting for nodes:

```
docker compose exec kenwerk kenwerk events switch nats
```

New events go through NATS again. What the event log already holds is still handed to every consumer, by every worker of this release, until nothing is left. The drain is forgotten; switching to postgres again starts a new one. If a node of an older release published to NATS after the drain, `events status` says so; stop that node, run `kenwerk events switch postgres` again and wait for the drain.

## Addresses and what a person without access sees (spec 094)

- Page addresses change their form, to `/spaces/<key>/pages/<id>` and `/spaces/<key>` for a home page. Every old address keeps working, including those in sent mail and saved bookmarks: the page opens and the bar shows the new form.
- Spaces that offered requests for access now say "no access" instead of "not found", with the same button. Every other existing space still answers not found. A space made after the upgrade starts at "no access", with a button to ask its owners for access; its administrators can choose otherwise under Space settings, Access, **When someone cannot see this**. One person may have at most 20 open requests to view.
- With two nodes of different releases: a reload of a new address on a node of the previous release says not found until that node is upgraded, and a space made by such a node starts at "no access, and ask for it" on the new nodes while the old nodes still answer not found for it. The previous release reads the feature `access_requests`, which the new release keeps in step with the setting. With one node there is no overlap.
- Migration 0076 also lists every key a space holds, current and old, in `space_key_claims`, which triggers keep in step. Should an existing old key already be another space's current key, the old key keeps its row without a claim: every lookup finds the current key first.

## Search entries after an upgrade (spec 087)

A release can read more words from a document than the one before: since spec 087, search finds the words of a table's caption, a code block's title, a chart's titles, a media block's caption and a spotlight's button. Pages published after the upgrade have them at once. For pages published before, the worker runs a one-time pass, the task `refresh-search-text`. It runs once more after the upgrade that lets search find a word with and without its accents and inside text without spaces (spec 080, wave FX55); until then older pages are found by their words as written:

- It starts only once no node of an older release runs, because such a node would write the old text again. If one comes back while the pass waits, the pass starts again from the first entry once it has stopped.
- It works in batches of 50 entries, one transaction each, rests after each batch 19 times as long as the batch took, so it is busy at most a twentieth of the time, and stops after two minutes a run; the next run, a minute later, goes on where it stopped. It rewrites only the entries whose text changed and never creates one. The entry readers match is rebuilt from the version they see, never from a version that waits for approval.
- The log says `search text pass paused` when a run stops at its budget and `search text pass through` at the end, with the counts. The audit log records the end once, as `search.text_refreshed` (actor `worker`), with the text version and the number of entries read and rewritten, and nothing of any page.
- Until it is through, older pages are found by these words only once they are published again; nothing else about search changes. A new installation has nothing to bring up to date and never runs it.
- Its state is the one row of `search_state`. Restoring a backup from before this release brings the earlier state back, so the pass runs again, which is right. Going back to the previous release leaves the table unused and the entries with their longer text, which it reads as any text.

You need to do nothing.

## Post-quantum signatures and files (spec 112)

Migration 0092 only adds: a column `algorithm` beside keys, checkpoints and anchors, the table of the switch, the progress of the moves of files and secrets, and the notes of outgoing TLS. Then:

- **The switch is one way.** Once no node of an older release has been alive for a minute, the next checkpoint switches signing from Ed25519 to SLH-DSA-SHAKE-256s; where the backup service signs, it switches when it next runs. From then on new files and secrets are written in two layers, and older ones are moved. A node of the previous release started after that cannot sign checkpoints or read the new files and secrets (second factors, webhooks, the mail server and the connections would fail on it), so **after the switch, roll back only by restoring the backup made before the upgrade.** Administration, Security, Cryptography says whether the switch happened.
- **Older files move by themselves**, at most 32 MiB a second for one minute in five, and stay readable meanwhile. The page shows how far it got; the audit log records `storage.cascade_all` once every file is in both layers.
- **Witness lines grow to about 40 KB** (format `audit-checkpoint-2`). Make sure your log pipeline passes lines of at least 64 KB before upgrading ([install.md](install.md#a-copy-of-the-audit-log-outside-the-database)). Older lines are still read.
- **Bundles** made by this release are signed with SLH-DSA and cannot be imported by an older release. Bundles of older releases still import here; the report says their signature is classical (Ed25519).
- **Mail over TLS 1.2** still goes, and is listed at the start of the administration.

## The date someone left (spec 114)

Migration 0094 adds the column `users.disabled_at` and a trigger that keeps it in step with the
status: it is set when an account becomes disabled, kept while it stays disabled, also through
anonymising, and emptied when it is enabled again. Accounts that were already disabled get the time
of their last change as an estimate, because no earlier release kept the date. The previous release
never reads the column, and the trigger fills it for every node, so both run side by side and a
rollback leaves it unused. An account changed after it was disabled therefore reaches the reminder
of accounts disabled 90 days ago or longer later than it should, never sooner.

You need to do nothing.

## Office previews and the helpers apart (spec 115)

**Act if office files opened as a PDF through the PDF helper.** Until this release, an installation with only `KENWERK_PDF_URL` sent office files to the PDF helper too. That helper now makes PDFs of exports only, and Kenwerk no longer sends it office files: an office file a reader opens gets the download, until you start the office helper (SEC-513). In `.env`:

```sh
KENWERK_OFFICE_URL=http://office:3000
KENWERK_OFFICE_PASSWORD=<a long password, another than KENWERK_PDF_PASSWORD>
```

Then `docker compose --profile pdf --profile office up -d --build`. Administration, System health shows the office helper as `office`. With Collabora set, nothing changes for office files.

- **Settings that refuse the start:** `KENWERK_OFFICE_URL` together with `KENWERK_COLLABORA_URL`. Choose one.
- **A `compose.yaml` of your own:** each helper now has a network of its own, `pdf`, `office`, `collab` and `clamd`, in place of `helpers`, and limits on memory, processes and CPU. Copy them from the repository's `compose.yaml`; the old shared network keeps working, but lets one helper reach another.
- **The helper image:** it starts as the export half unless `KENWERK_HELPER_ROLE=office`, so an existing `pdf` service keeps working unchanged.
- **The administration:** migration 0095 adds the program of the office service and its password to the stored connections. An address stored before stays Collabora. With two nodes of different releases, a node of the previous release reads an office helper stored in the administration as Collabora, and its previews fail until it is upgraded. With one node there is no overlap.
- **Helm:** the chart can now run the helpers, with `pdfHelper.enabled` and `officeHelper.enabled`. Their passwords come from the release's secret, under `pdf-password` and `office-password`.

## Rules with a *for each* step or a new condition (spec 121)

- **During the upgrade:** migration 0099 only adds the column `automation_rules.format`, with the default 1, and may run twice. Wave AU6 adds no migration: the conditions *compare values*, *page*, *person* and *search* are of format 2 as well. While a node of the previous release still runs, a rule with a *for each* step or one of those four conditions cannot be made, changed or taken over (`409 older_release_running`), because that release would drop the steps inside when it saved the rule. Finish the upgrade of every node first; a node that stopped counts after a minute. Every other rule saves as before.
- **Before going back** to the previous release, switch off the rules of format 2, or remove their *for each* steps and the four conditions. That release shows such a rule as having a problem ("Choose what this step does." or "That is not a condition.") and never runs it; a person who saves it there loses the steps inside. This query lists them: `SELECT id, name, space_id FROM automation_rules WHERE format >= 2;`

## Signed incoming webhooks (spec 121, wave AU9)

- **During the upgrade:** migration 0114 only adds: columns of `automation_hooks` for a signed address, and the tables `automation_hook_seen` and `automation_hook_callers`. While a node of the previous release still runs, a signed address cannot be made (`409 older_release_running`), because that node answers `404` at it. The addresses handed out before keep working on both releases.
- **Before going back** to the previous release, end the signed addresses. That release knows only unsigned addresses; a holder who makes one there would leave the signed address of the same rule in place beside it. This statement ends them, and with them the ids they kept:

  ```sql
  DELETE FROM automation_hooks WHERE id IS NOT NULL;
  ```

  Their holders make new addresses after the upgrade, and hand them to the senders again. A later release adds a check to the table that a row is signed or unsigned, never both (spec 121, D193).

## Reading a space from a Confluence site (spec 125)

- **During a rolling upgrade.** Do not start a read from a site until every node runs this release: a node of the previous release can end a read older than two hours, or leave one hanging after a crash, and does not wipe its token, which the hourly clean-up of an upgraded node does. Removing a connection can wait for a snapshot write that is under way.

## Rolling back

Expand migrations leave the old structure in place, so the previous version runs on a database the new version has migrated. Roll back by starting the previous version.

What was made with the newer release can hold something the previous one does not know. A page with a button that runs a rule (spec 121, D198) is such a page: the previous release shows it with a note in the place of the button, and refuses to save it until the button is removed. Upgrading again brings the button back where it was kept.

This stops being possible once a contract migration has run, which is why they wait. A release that is older than a contract migration in the database refuses to start, and says which migration it is:

```
error: db: a newer release already removed what this release may need: contract migration 0099_example ran; start that release or a newer one, or restore the backup made before the upgrade
```

## Skipping versions

A jump over several releases is allowed: the binary runs every migration in order. Zero downtime is only promised between consecutive releases. An installation up to six months old may jump straight to the newest release, with a short stop: stop the old nodes first, then start the new ones. Older than that, upgrade in steps of at most six months ([version-skew.md](version-skew.md)).

## Watching an upgrade

Administration, Overview, **Upgrades** shows each node with its release, the newest migration it knows and when it was last seen, the migrations that wait, each cleanup (contract) migration with the nodes it waits for and when its grace ends, and the last upgrade marker with the backup it names. It only shows: the upgrade itself stays the command of your platform. Beside the nodes it lists the workers (spec 118), and warns when a worker runs another release than the newest node, when two workers run, or when a worker of a release from before spec 118 still asks what to do: upgrade the worker with the server (in Compose, `KENWERK_BACKUP_IMAGE` must name the same release). The way to upgrade shown is that of the newest live worker's platform; all three show while no worker's platform is known.


`/metrics` shows how far it is:

| Metric | Means |
|---|---|
| `kenwerk_schema_migration` | The highest migration applied to the database |
| `kenwerk_migrations_pending_expand` | Expand migrations of this node not applied yet. Above zero, the node says `migrations` on `/readyz` |
| `kenwerk_migrations_pending_contract` | Contract migrations of this node that wait for every node to know them. If this stays above zero long after every node runs the new release, look at the node list in the admin console |

## Proof

`scripts/upgrade-check.sh <commit>` builds the release at that commit and the one in the checkout, and runs `scripts/upgrade-test.sh` between them. That test starts the old version with traffic, starts the new one on the same database, runs both, stops the old one, and fails on any failed request. It switches the events to PostgreSQL while both run (or once the old one stops, when it is from before the switch), and fails unless every event of the log reaches every consumer, NATS is noted as drained, and `kenwerk events check` passes before and after the rollback.

It also writes across versions: the old version publishes a page, saves a draft, comments and uploads a file; the new one reads all of it, writes its own, and the old one reads that while both run. Then it stops the new one and starts the old one again on the migrated database, as a rollback, which reads everything both wrote. At the end no job may have failed, no event may be set aside and the outbox must be empty, and the audit chain both wrote must hold. For rules, the new version saves a rule of format 1 that the old one reads, is refused a rule of format 2 while the old one runs (unless the old one knows that format), saves it once the old one stopped, and after the rollback the old version shows that rule with a problem and will not switch it on.

CI runs it on every pull request and every push to main, with the target branch or the previous commit of main as release N.

Run on 2026-11-09 from the main branch of that day to this build: see [the report of wave O7](../reports/2026-11-09-wave-o7.md).

## Live documents (spec 127)

- **The collaboration service goes first:** upgrade `collab` before the nodes. A live document publishes with the rights of the person who wrote last, and only the service of this release lists that person last and names everyone who typed while it was storing.
- **During the upgrade:** migrations 0129 and 0130 only add. A shared draft that a node of the previous release stores names no writer, so its live document gets its next version after the next change.
