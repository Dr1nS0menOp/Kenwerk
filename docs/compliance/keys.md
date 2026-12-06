# Key management policy

Written for: operators and auditors. It answers SEC-705 and ASVS 11.1.1 and 13.1.4. The algorithms are listed in [blueprint 06, chapter 8](../blueprint/06-security-and-compliance/08-cryptography-and-secrets.md#81-what-is-in-use); this page says, for each key and secret, who holds it, how it is made, how it is replaced, and what happens when it is lost.

## The rules

1. **Primitives come from Go's standard library, `golang.org/x/crypto`, and for SLH-DSA `cloudflare/circl`.** Kenwerk writes no cryptography of its own. Every random secret comes from `crypto/rand`. Signatures are SLH-DSA-SHAKE-256s (FIPS 205) and stored files are sealed in two layers, so neither rests on what a quantum computer breaks (spec 112); Administration, Security, Cryptography shows what is in force.
2. **Keys are derived apart per job.** Each derived key has its own label (HKDF-SHA-256), with one exception: the installation's signing key signs both audit checkpoints and bundles. A sealed value is bound to its row or purpose, so it cannot be moved to another.
3. **The keys that open or sign everything live outside the database.** `master.key` and the backup key are files; the database holds what they sealed, hashes of credentials, and public keys.
4. **A key is replaced on a schedule, and at once when it may be known.** At least once a year, when someone who knew it leaves, and after an incident. [The incident guide](../operations/incidents.md#2-replace-what-may-be-known) has the steps per secret. The [security overview](../operations/security-overview.md) marks `master.key` as needing attention once it is more than a year old.
5. **A key is backed up apart from what it opens.** A copy of the data together with its key protects nothing.
6. **Changing a key leaves a trace.** Every step of replacing `master.key` is in the audit log, naming the key by its id only.

## The keys of an installation

| Key or secret | Made by | Held by | Replaced by | When lost |
|---|---|---|---|---|
| **`master.key`** (the key that encrypts keys, and the root below) | Kenwerk, on first start: 32 random bytes, mode 0600 | The server and every node, in the data directory or at `KENWERK_MASTER_KEY_FILE`; the backup, encrypted with the backup key | `kenwerk key add`, `promote`, `reseal`, `check`, `retire`, while people work ([backup-restore.md](../operations/backup-restore.md#replace-it)) | Restore it from a backup. Without any copy, stored files, authenticator seeds, webhook secrets and stored service secrets cannot be opened; pages and their history stay readable ([backup-restore.md](../operations/backup-restore.md#if-it-is-lost-or-damaged)) |
| **The root** in `master.key` | Kenwerk: the first key becomes the root, and stays when the key is replaced | As `master.key` | Not yet: see below (SEC-714) | As `master.key`. Keys derived from it change: the checkpoint and bundle signing key, login fingerprints, and the key of assistant tokens, so assistants must be connected again |
| A data key per sealed value | Kenwerk, for every value it seals | The database, wrapped by `master.key`; since the switch of spec 112 the whole value is sealed again with XChaCha20-Poly1305 under a key derived from `master.key` | `kenwerk key reseal` | Goes with `master.key` |
| A key per stored file | Kenwerk, for every file; HKDF-SHA-256 derives from it the keys of both layers (AES-256-GCM, XChaCha20-Poly1305) and a commitment | The file's own header, wrapped by `master.key` in both layers too | `kenwerk key reseal` | Goes with `master.key` |
| The installation's signing keys | Derived from the root: an SLH-DSA-SHAKE-256s key that signs, and the Ed25519 key of before spec 112, which endorsed it once and now only checks history | Every node, in memory; the database holds the public keys | With the root (SEC-714) | As the root |
| **The backup key** | `scripts/setup-secrets.sh`, 32 random bytes, or the operator | The backup service only, read-only; the server never reads it. A second copy in a password safe | Replace the file. The backup service records the change of its checkpoint key in the audit chain; keep the old key as long as backups made with it are kept | No backup made with it can be restored ([backup-restore.md](../operations/backup-restore.md#the-backup-key)) |
| The backup service's checkpoint key (SLH-DSA-SHAKE-256s since spec 112) and confirmation codes | Derived from the backup key | The backup service | With the backup key | With the backup key |
| Database roles and passwords | `scripts/setup-secrets.sh`, 24 random bytes, or the operator | `secrets/`, or the operator's secret store. The application role owns no table; only the backup service holds the owner of the tables | Change the password in PostgreSQL, update the file, restart | Set a new password in PostgreSQL |
| Identity provider client secret | The identity provider | The environment (`KENWERK_OIDC_CLIENT_SECRET`), or sealed in the database when set in the administration | Make a new one at the provider, set it, then remove the old one there | Make a new one |
| Mail server password | The mail server | The environment (`KENWERK_SMTP_PASSWORD`), or sealed in the database | Change it at the server, then here | Set a new one |
| PDF helper password, metrics token | The operator | The environment, or sealed in the database | Set a new value on both sides | Set a new one |
| Editing service token | The operator | The environment of Kenwerk and of the editing service (`KENWERK_COLLAB_TOKEN`) | Set a new value on both sides, restart both | Set a new one |
| Webhook secrets | Kenwerk, random, one per endpoint | Sealed in the database, and the receiver | Rotate per endpoint: both signatures go out for a day | Make a new one |
| SCIM tokens, personal tokens, sessions, recovery codes, reset and setup codes | Kenwerk, random | Only a SHA-256 hash in the database; the holder has the value | Revoke and make a new one; tokens and SCIM tokens always have an end date | Nothing to restore: make a new one |
| Assistant codes and tokens | Kenwerk, signed with a key derived from the root | Only digests in the database | Revoke the connection | Connect again |
| Passwords | People | Argon2id hashes in the database | The person, or a reset | A reset |
| Authenticator seeds | Kenwerk, at enrolment | Sealed in the database; the person's app | Enrol again | The person enrols again |
| TLS certificates | The operator | The reverse proxy | The operator's renewal | The operator's renewal |
| Release signatures | GitHub Actions through Sigstore, keyless | No long-lived key exists | Not needed | Not needed |

## What is not done yet

- **The root cannot be replaced.** It sits in the same file as the key that encrypts keys, and replacing that key keeps it, so a stolen key file still lets someone forge audit checkpoints. Where the backup service runs, it signs the checkpoints with its own key, which the server never holds ([install.md](../operations/install.md#a-copy-of-the-audit-log-outside-the-database)). SEC-714.
- **No key store or HSM yet.** `master.key` is a file; a KMS such as OpenBao or Vault Transit is planned for phase 3 (SEC-712).
- **No command replaces the backup key or the database passwords.** The steps are by hand, as in the table.
