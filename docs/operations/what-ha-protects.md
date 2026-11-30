# What high availability protects, and what it does not

Written for: operators who plan more than one node. It answers OPS-087.

**Several nodes are not proven yet.** The roles `api` and `worker` exist, and the upgrade test runs two releases side by side on one database, but Kenwerk has never run on two machines behind a load balancer, and a NATS cluster, Patroni and S3 storage have not been run with it ([install.md](install.md), [blueprint 07, chapter 3](../blueprint/07-operations/03-high-availability.md)). Plan for one node with good backups.

## What it protects against

High availability keeps the service answering when **one part stops**:

- a node that crashes, is restarted, or is replaced during an upgrade: the others keep serving;
- a database server that dies, once a standby takes over;
- a queue server that dies, while a majority of the cluster lives.

## What it does not protect against

Every copy follows the primary within moments, so whatever happens to the data happens to every copy:

| What happens | Why more nodes do not help | What does |
|---|---|---|
| A space or page is deleted by mistake | The deletion reaches every replica | The trash, for 30 days by default; after that a backup |
| An upgrade or migration goes wrong | Every node runs the same database | The backup the upgrade asked for ([upgrade.md](upgrade.md)) |
| `master.key` is lost or damaged | Every node shares the same key | The copy in the backup ([backup-restore.md](backup-restore.md#if-it-is-lost-or-damaged)) |
| Data is changed or encrypted by an attacker | The change reaches every replica | A backup from before, kept off the machine |
| The storage of attachments is lost | Attachments are on local disk; there is no S3 store yet | The backup |
| The whole site or building is lost | Nodes near each other go together | A backup copy in another place ([backup-restore.md](backup-restore.md#a-standby-is-not-a-backup)) |
| A failover without fencing | An old primary that wakes up can keep writing, and two databases then disagree | A fail-over tool that fences, such as Patroni with its watchdog |

## So

Run backups first, test a restore every week, and copy backups off the machine. Add nodes for availability only after that, and only once the topology is proven.
