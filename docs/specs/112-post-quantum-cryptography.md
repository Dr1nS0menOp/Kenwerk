# 112: Post-quantum cryptography (wave PQ1)

Status: built (wave PQ1, 2026-12-06)
Phase: 1.0 (the product owner's decision of 2026-12-05: "Everything on post-quantum crypto: fast but strong")

## Problem

Kenwerk signs with Ed25519: the installation's key, the key of the backup service, the audit checkpoints, the anchors a prune leaves, the endorsement of a later checkpoint key, and the export bundles. A large enough quantum computer breaks Ed25519 (Shor), so a signature made today could be forged later, and a forged checkpoint or bundle would look genuine. Stored files are sealed with AES-256-GCM only, and the product owner asked for "something even stronger". The mail sender accepts TLS 1.2 without saying so, the key exchange of outgoing TLS is post-quantum by Go's default but nobody can see it, and a security officer has no single place that says which cryptography is in use.

The product owner decided:

- Every signature Kenwerk makes itself uses the strongest SLH-DSA, SLH-DSA-SHAKE-256 (FIPS 205, category 5). Nothing new is signed with Ed25519. Existing Ed25519 signatures stay verifiable, read-only. The switch is provable in the chain: the old key endorses the new one once.
- Files get a cascade: AES-256-GCM inside, XChaCha20-Poly1305 outside, with independent keys.
- Mail prefers TLS 1.3, and a mail server that can only do 1.2 still works but raises an attention item.
- The ML-KEM key exchange of outgoing TLS is explicit and visible, and the install guide prescribes TLS 1.3 with ML-KEM at the proxy.
- A read-only admin page, **Cryptography**, under Security, also reachable through the API (MCP).

## The study

Everything below was measured on the build machine (Go 1.27.4, linux/amd64, in the dev container; 16 cores) on 2026-12-05.

### SLH-DSA in Go

Go 1.27 has `crypto/mldsa` and `crypto/mlkem`, and no SLH-DSA. ML-DSA is not what the product owner chose: SLH-DSA rests only on the security of a hash function (SHAKE-256 here), which is the most conservative assumption there is, and that is why it was asked for. So an external module is needed, and the algorithm is never written here.

`github.com/cloudflare/circl` (`sign/slhdsa`) against the security dependency rule (decided 2026-11-23):

| Rule | Found |
|---|---|
| A release within the last 12 months | v1.6.5, 2026-08-05; v1.6.4, 2026-06-19; v1.6.3, 2026-01-22 |
| More than one maintainer | Cloudflare's research team; the two main authors have 389 and 157 commits, ten others contributed |
| Widely used | The module is a dependency of `ProtonMail/go-crypto` (OpenPGP for Go, used by go-git and many others); `sign/slhdsa` itself is young, with about 20 importing modules |
| Quick patching | Four advisories since 2023 (random reading, Kyber timing, FourQ validation, a P-384 combined multiplication), each fixed in a release; none touches `sign/slhdsa` |
| Licence | BSD-3-Clause |
| Correctness | Its own `TestACVP` runs the NIST ACVP vectors for key generation, signing and verifying of every parameter set, and passes (30.8 s). Kenwerk adds its own known-answer test with an ACVP key-generation vector of SLH-DSA-SHAKE-256s and a pinned public key for a fixed root |

Verdict: accepted, and recorded in `docs/dependencies.md`.

### The two parameter sets

| SLH-DSA-SHAKE-256 | Public key | Signature | Key generation | Signing | Verifying |
|---|---|---|---|---|---|
| `s` (small) | 64 B | 29,792 B | 181 ms | 2,132 ms | 5.2 ms |
| `f` (fast) | 64 B | 49,856 B | 22 ms | 226 ms | 7.4 ms |

What signs, how often, and how much:

| Signer | How often | Bytes signed |
|---|---|---|
| Audit checkpoint | At most once every 5 minutes, only when events came in: at most 288 a day, 105,120 a year | 40 bytes |
| Prune anchor | When the retention prunes, at most daily | 40 bytes |
| Key era (the backup service's key) | Once per backup key | about 90 bytes |
| The switch | Once per installation | about 140 bytes |
| Export bundle | Per export of a space with history; rare, minutes of work already | the manifest, up to a few MB |

Every signer is rare and runs in the background, so signing time hardly matters; verifying and storage happen far more often. The `s` set is smaller (29.8 against 49.8 KB) and also verifies faster (5.2 against 7.4 ms).

### Files

Throughput of one core, 64 KiB chunks: AES-256-GCM 906 MiB/s, XChaCha20-Poly1305 630 MiB/s, both layers 372 MiB/s. Writing a 100 MB file costs about 0.27 s of one core instead of 0.11 s.

### TLS (measured in throwaway containers)

| Server | Setting | Go 1.27 client | Negotiated |
|---|---|---|---|
| PostgreSQL 16.16, OpenSSL 3.5.7 | default | default or explicit list | TLS 1.3, P-256 |
| PostgreSQL 16.16 | `ssl_ecdh_curve = X25519MLKEM768` | | the server does not start |
| PostgreSQL 18.7, OpenSSL 3.5.9 | default | default or explicit | TLS 1.3, X25519 |
| PostgreSQL 18.7 | `ssl_groups = 'X25519MLKEM768:X25519:prime256v1'` | default or explicit | TLS 1.3, **X25519MLKEM768** |
| nginx 1.31.10, OpenSSL 3.5 | `ssl_protocols TLSv1.3; ssl_ecdh_curve X25519MLKEM768:X25519;` | default | TLS 1.3, **X25519MLKEM768** |
| Caddy 2.11.9 | `protocols tls1.3`, `curves x25519mlkem768 x25519` | default | TLS 1.3, **X25519MLKEM768** |

Both proxies, so configured, refuse a TLS 1.2 client and give X25519 to a client without ML-KEM. pgx leaves the curve list empty, so Go's default goes out. Go 1.27 offers X25519MLKEM768, SecP256r1MLKEM768 and SecP384r1MLKEM1024 by default, ignores the order of `CurvePreferences`, and sends its key share for the first of its own fixed order, X25519MLKEM768.

## Decisions

- **D1. SLH-DSA-SHAKE-256s for every signature Kenwerk makes.** The installation key, the backup service's key, checkpoints, anchors, key eras, the switch and bundles. `s` rather than `f`: every signer is rare and in the background, `s` is 40 percent smaller, and it verifies faster, which is what happens daily. The 2.1 s of a checkpoint is 0.7 percent of one core at the highest rate.
- **D2. The library is `github.com/cloudflare/circl` v1.6.5, `sign/slhdsa`.** See the study. Kenwerk's own test runs an ACVP key-generation vector through the same path that derives the installation key, so a later version that reads its seed differently fails the build.
- **D3. Keys are derived, as before.** The installation key comes from the root of `master.key`; SK.seed, SK.prf and PK.seed (3 × 32 bytes, in that order, as FIPS 205 key generation takes them) are HKDF-SHA-256 of the root with the label `kenwerk installation signing slh-dsa-shake-256s v1`. The backup service derives its key from its backup key with `kenwerk backup service audit checkpoint signing slh-dsa-shake-256s v1`. Generating a key takes 181 ms, so each process derives it once and keeps it. Replacing the KEK keeps the root, so it keeps the signing key (spec 034, D3). A known-answer test pins the public key of a fixed root.
- **D4. Every purpose has its own FIPS 205 context string**: `kenwerk/audit-checkpoint/v2`, `kenwerk/audit-anchor/v2`, `kenwerk/audit-key-era/v2`, `kenwerk/audit-key-switch/v2` and `kenwerk/bundle/v3`. A signature made for one purpose never verifies for another.
- **D5. Signing is hedged** (FIPS 205 randomized signing, with `crypto/rand`), the variant FIPS 205 recommends against fault and side-channel attacks. A test therefore compares verification, never signature bytes.
- **D6. The switch, and how it is proved.** One row in a new table, `audit_key_switch`, holds: the position from which the new key signs; the SLH-DSA installation key; the Ed25519 installation key; the **endorsement**, an Ed25519 signature of the old installation key over `kenwerk installation key switch v1`, the algorithm and the new public key; and the **acceptance**, an SLH-DSA signature of the new key over the position, both public keys and the position of the newest prune anchor at that moment. The endorsement is the one Ed25519 signature this release makes, the same bytes every time (Ed25519 is deterministic), and the bundles carry the same value. A verifier:
  - derives both installation keys from the root and requires the row to name exactly those: a forged endorsement cannot bring in another key;
  - requires the endorsement and the acceptance to verify;
  - from the switch on, accepts only SLH-DSA: later key eras must be SLH-DSA, endorsed by the SLH-DSA installation key; a checkpoint from the switch on with any other key fails; and a prune anchor signed with Ed25519 is accepted only at the position the acceptance names.
  So someone who can forge Ed25519 later can neither move the switch, nor add a key after it, nor plant an old-style anchor.
- **D7. History before the switch stays as it is, and read-only.** Old checkpoints, eras, anchors and witness lines still verify with Ed25519, and nothing new is signed with it. The first SLH-DSA checkpoint signs the head of the hash chain, which covers every event before it, so from the first SLH-DSA checkpoint on, the whole history that is not pruned is protected by SLH-DSA through the SHA-256 chain.
- **D8. The switch waits until every live node runs this release.** A node of the previous release reads a 64-byte key as a damaged chain and reports tampering, and cannot read the new file format. So the new release reads everything at once, but signs and writes new formats only once no live node knows fewer than 92 migrations (the pattern of spec 074). Meanwhile it signs no checkpoint at all, rather than one with Ed25519; a node of the previous release keeps signing as it did, so checkpoints go on during the upgrade. The switch is a one-way step, like a contract migration: going back to the previous release after it means restoring a backup (`docs/operations/upgrade.md`).
- **D9. Who switches.** The backup service, which connects as the owner of the tables, switches when it runs, and then brings its own SLH-DSA key in force in the same round, endorsed by the SLH-DSA installation key. Where no backup service ever signed (no row in `audit_signing_keys`), the server switches with the application role. A trigger lets the application role add the row only then, so a server cannot take checkpoint signing over from a backup service (spec 070). The row can never be changed or removed.
- **D10. The witness line gets a second format.** `audit-checkpoint-2` adds the algorithm, and carries the signature and key in base64: the line is about 40 KB. Lines of format 1 are still read. Log pipelines must pass lines of at least 64 KB; Docker's json-file driver splits lines at 16 KB into parts that `docker logs` joins again, and the guide says so. The reader takes lines up to 1 MiB, as before.
- **D11. Checkpoints stay at most every 5 minutes.** The cadence bounds what an owner of the database can cut from the tail before the witness has it (ADR-039). Its cost at the highest rate is in the load budget. Decided by the product owner on 2026-12-06: five minutes stays.
- **D12. Bundles are version 10.** The bundle format already counted to version 9, so the first SLH-DSA bundle is version 10, and the version alone decides the algorithm: a bundle cannot pass for an older version to be checked with Ed25519. The context string keeps its name `kenwerk/bundle/v3`, the third way bundles were signed. The manifest names `signature_algorithm: slh-dsa-shake-256s`, carries the SLH-DSA public key, the Ed25519 public key and the endorsement. The signature file is the SLH-DSA signature of the manifest under `kenwerk/bundle/v3`. The fingerprint of an instance is the SHA-256 of its SLH-DSA public key, so it changes with this release; an instance that trusted the old fingerprint keeps trusting it when the bundle's endorsement by that old key verifies, and the import report says so. A release before this one cannot read a version 10 bundle.
- **D13. An Ed25519 bundle of an older release still imports.** Its signature is verified as before, read-only. It is a file someone hands over now, so the risk of a forged old bundle is the risk of a forger with a quantum computer today; the import report and the audit event say `signature_algorithm: ed25519` and that the signature is classical. Refusing them would strand every bundle made before this release. Decided by the product owner on 2026-12-06: they import, marked classical, and there is no setting to refuse them.
- **D14. Files: a cascade, format `DFE2`.**
  - A random 256-bit file key per file. HKDF-SHA-256 with a random 16-byte salt per file derives three values with separate labels: the AES-256-GCM key (`kenwerk file layer aes-256-gcm v1`), the XChaCha20-Poly1305 key (`kenwerk file layer xchacha20-poly1305 v1`) and a 32-byte **key commitment** (`kenwerk file key commitment v1`), kept in the header and compared in constant time. Neither AEAD commits to its key, and the commitment costs 32 bytes, so it is in.
  - Each 64 KiB chunk is sealed with AES-256-GCM, and that result again with XChaCha20-Poly1305. Both layers bind the chunk's index and whether it is the last, so chunks cannot be reordered or the file cut short. The nonce of each layer is the chunk index: each file has its own keys.
  - The file key itself is wrapped in a cascade too: keyring format 3 seals it with AES-256-GCM under the KEK, then with XChaCha20-Poly1305 under a key derived from the KEK (`kenwerk kek layer xchacha20-poly1305 v1`). Without that, breaking the AES-GCM wrap would open both layers.
  - The header is: `DFE2`, the length and bytes of the wrapped key, the salt and the commitment. The overhead is 32 bytes per chunk and about 190 bytes per file.
- **D15. Writing the cascade starts at the switch, and a task moves the old files.** Until the switch, files are written as before (`DFE1`), so a node of the previous release can read them. After it, every new file is `DFE2`, and a background task seals each `DFE1` file again as `DFE2`: resumable through a cursor in `storage_state`, one run of at most one minute every five minutes, at most 32 MiB/s, and recording how far it got. Reads accept `DFE1` and `DFE2` throughout; the task records when a whole pass found no `DFE1` file left.
- **D16. Every other sealed secret moves to the cascade too.** Decided by the product owner on 2026-12-06. TOTP seeds, webhook secrets (current and previous), the mail password, the three secrets of the connections, mail waiting in the queue and unsubscribe tokens are sealed by `Keyring.Seal`; they get the same two layers as the keys of files: keyring format 3.
  - **New writes.** From the switch on, `Seal` writes format 3; before it, format 2, which a node of the previous release reads (D8). `Seal` has no database to ask, so each node learns of the switch by itself: the node that makes it at once, every other within a heartbeat (15 s), and the key tools when they start. It is a one-way setting of the keyring, as the switch is a one-way step.
  - **Existing values.** The task of D15 first seals every value of one layer again in both, with a compare-and-swap on the old value, so a value changed meanwhile keeps its change. Unlike the files it looks at every secret on every run and never stops for good: a node that learned of the switch a heartbeat late may have written one layer meanwhile. It leaves a value of another key to `kenwerk key reseal`, so two nodes holding different keys while a key is replaced never seal a value back and forth; `kenwerk key reseal` after the switch also moves values of one layer, and never takes a layer off again.
  - **Reads** accept formats 1, 2 and 3 throughout, so nothing stops working during the move.
  - **Unsubscribe tokens** sit in mails already sent and are never stored, so they cannot be moved: those sent before the switch keep working, those sent after it are about 54 characters longer.
- **D17. Outgoing TLS names its key exchanges.** Every outgoing TLS connection (mail, the identity provider, webhooks, helpers, and PostgreSQL when it uses TLS) offers, explicitly: X25519MLKEM768, SecP256r1MLKEM768, SecP384r1MLKEM1024, then X25519, P-256 and P-384. That is Go's own list, written down so a change of Go's default cannot remove ML-KEM unnoticed. ML-KEM-1024 is offered, not required: Go ignores the order and sends its key share for X25519MLKEM768, and a client that offered only ML-KEM-1024 would fall back to classical X25519 with nearly every server measured, which is weaker in practice. Interoperable and post-quantum beats stronger on paper and classical in practice.
- **D18. Mail: TLS 1.3 first, 1.2 with a warning.** Go negotiates the highest version both sides know, so there is no retry. The minimum stays TLS 1.2, so a mail server that only does 1.2 still gets the mail. When a delivery negotiated less than 1.3, the administration's attention list shows "A mail server uses TLS 1.2" (always on), and the security overview's new step Cryptography needs attention.
- **D19. What each outgoing destination negotiated is recorded.** A process notes, per kind and host, the TLS version, the key exchange group and the cipher suite of its newest handshake, in memory. Once a minute a task writes the notes that changed, or that are older than an hour, to `tls_observations` (kind, host, three values, time). A host is a server name, never a person.
- **D20. The page Cryptography.** A section `cryptography` in the Security group of the administration, width `column`, read-only, for whoever holds Administration. `GET /api/v1/admin/cryptography`, scope `admin:read`, so a token and an assistant (MCP, `call_api`) reach it. It shows: the signature algorithm and parameter set with its sizes and whether the switch happened (or what it waits for); each signing key with its id (the start of the SHA-256 of its public key) and when it was made; the file layers and how far the re-encryption got; the layers of secrets with the key id, and how far the move of older secrets got; Argon2id with its parameters; session tokens, webhook signatures, fingerprints and HKDF; per outgoing destination the last TLS version, key exchange and cipher suite; and the incoming side, as far as Kenwerk knows it: that the proxy terminates TLS and decides version and groups, whether the public address is https, and how many proxies are trusted.
- **D21. The install guide prescribes TLS 1.3 with ML-KEM at the proxy** (SEC-728), with the nginx and Caddy settings measured above, and how to check them with `openssl s_client -groups X25519MLKEM768` (OpenSSL 3.5 or later). PostgreSQL over a network: version 18 with `ssl_groups`, as measured; 16 and 17 cannot.
- **D22. What stays.** The audit chain stays SHA-256: a quantum computer gains at most a square root on preimages (2^128) and less on collisions. Session tokens stay 256 random bits stored as SHA-256. Webhook signatures and fingerprints stay HMAC-SHA-256 with 256-bit keys; HKDF stays HKDF-SHA-256. Argon2id stays as it is. Each of these is symmetric and keeps at least 128 bits against a quantum attacker.

### Decided while building (2026-12-06)

- **D23. A head before the switch is not the new key's to sign.** The switch takes a position past the head; the record of the switch itself is still being sealed. A checkpoint job that ran right after the switch would otherwise sign a head before the key's position, which no verifier accepts. `SignCheckpoint` signs nothing until the head is at or past the position of the key in force.
- **D24. The race detector leaves circl out.** Under `-race`, signing with SLH-DSA took 57 s instead of 2 s, because every SHAKE call is instrumented. `scripts/test-race.sh` builds `github.com/cloudflare/circl/...` without race instrumentation (`-gcflags=github.com/cloudflare/circl/...=-race=false`). circl shares no memory between goroutines in what Kenwerk calls, and Kenwerk's own code stays instrumented.
- **D25. The step Cryptography of the security overview** (in Installation) has three parts: the switch happened and every file is in both layers, both advice, because the installation does them by itself; and every mail server seen this week speaks TLS 1.3, which needs a person (D18).
- **D26. Secrets stay readable in every format.** `Open` reads formats 1, 2 and 3, so values of one layer keep working while the task of D16 moves them, and a value from an older backup still opens.

## Threat model

| Threat | Before | After |
|---|---|---|
| **Harvest now, decrypt later**: someone records traffic today and breaks its key exchange with a quantum computer later | Outgoing TLS used ML-KEM where the other side offered it, unseen; mail could fall back to 1.2 silently | The same exchange, explicit (D17), recorded per destination (D19), and a warning for TLS 1.2 mail (D18); the proxy is prescribed (D21) |
| Stolen files or backups, opened later | AES-256-GCM, key wrapped with AES-256-GCM | Two independent layers and a cascaded wrap (D14): one broken cipher opens nothing |
| A stolen database, its secrets opened later | Seeds, webhook secrets and passwords in AES-256-GCM | The same two layers (D16) |
| **Forging a checkpoint or anchor** to rewrite the audit log | Ed25519; a quantum computer recovers the key from the public key | SLH-DSA from the switch on; the switch can be neither moved nor imitated (D6) |
| Forging a key era to take over signing | Ed25519 endorsement by the installation key | SLH-DSA endorsement after the switch; Ed25519 eras after the switch are refused |
| Forging a bundle | Ed25519 | SLH-DSA (D12); old bundles say they are classical (D13) |
| Using a signature made for one purpose for another | Possible where messages had the same shape | Separate FIPS 205 contexts (D4) |
| A flaw in the SLH-DSA code | | A widely used, maintained module checked against ACVP vectors (D2) |
| Signature data that rests on Ed25519 before the switch | | Covered by the first SLH-DSA checkpoint through the hash chain, except what is pruned (D7) |

## Migration of keys and stored data

1. **Expand (migration 0092).** Adds an `algorithm` column to `audit_signing_keys`, `audit_checkpoints` and `audit_anchors` (default `ed25519`, so the previous release writes what it always wrote), replaces the length checks of `audit_signing_keys` with checks per algorithm, adds `audit_key_switch` with its triggers, teaches the trigger of migration 0055 that the switch is a key in force, adds the cursor and progress of the cascade, and the progress of secrets, to `storage_state`, and adds `tls_observations`. The previous release reads none of the new columns and tables.
2. **Migrate.** Once no live node is older (D8): the backup service or the server switches (D6, D9); from then on checkpoints, anchors and eras are SLH-DSA, new files are `DFE2` and new secrets format 3, and the task of D15 and D16 moves the old files and secrets.
3. **Contract.** Nothing to remove: old signatures stay as history, and `DFE1` must stay readable for files restored from older backups.

## Size of signatures

| Where | Ed25519 | SLH-DSA-SHAKE-256s | At the highest rate |
|---|---|---|---|
| `audit_checkpoints`, per row | 32 + 64 B | 64 + 29,792 B | 288 a day: 8.6 MB a day, 3.1 GB a year |
| Witness line in the log | about 300 B | about 40 KB | 11.5 MB a day of log |
| `audit_anchors`, per prune | 96 B | 29,856 B | at most 30 KB a day |
| `audit_signing_keys`, per key | 96 B | 29,856 B | once |
| `audit_key_switch` | | 29,920 B | once |
| A bundle | 64 B signature | 29,792 B signature and a manifest 200 B larger | per export |

Signatures are random, so PostgreSQL's compression gains nothing. A quiet installation makes far fewer checkpoints: one is made only after new events. The figures are the ceiling.

## Load budget

Room is kept for four times the database work (2026-11-30).

| Work | Cost | Ceiling |
|---|---|---|
| Signing a checkpoint | 2.1 s of one core, no lock held while signing beyond the transaction of the insert | once per 5 minutes: 0.7 % of a core |
| Verifying the whole chain (daily job, Verify in Audit) | 5.2 ms per checkpoint | 105,120 checkpoints per year of history: 9.1 min of one core per year of history. Ed25519 history verifies as before |
| The switch | one key generation (0.2 s), one Ed25519 and one SLH-DSA signature, one insert | once |
| The signing key in memory | 0.2 s once per process | |
| A new file | 0.27 s of one core per 100 MB instead of 0.11 s | per upload |
| Re-encryption task | at most 32 MiB/s, one minute in five: about 12 percent of one core while it runs, reads and writes 2 GB per run | until the pass is done; one UPDATE per run |
| Moving secrets (D16) | every five minutes, a read of each of the eight sealed columns in pages of 500; one UPDATE per value of one layer, once | 5,000 people: about 5,000 TOTP rows and a few hundred others, under 0.1 s a run |
| Learning of the switch | one read of `audit_key_switch` per node per 15 s, until the switch | stops at the switch |
| TLS notes | memory per handshake; at most one upsert per destination per minute when changed, else per hour | about 10 destinations |
| The page Cryptography | 6 small reads | while it is open |
| Attention list | one more count over `tls_observations` | as before |

At four times today's database work, the new database load is the re-encryption cursor (one statement a run), the notes (a few upserts an hour), the larger checkpoint rows (one insert of 30 KB at most every 5 minutes) and the pass over secrets every five minutes. Only the pass over secrets grows with the number of people, by one TOTP row each, read in pages: 20,000 rows at four times 5,000 people is 40 reads of a few dozen kilobytes.

## Rolling upgrade

- **The previous release beside this one.** It never sees an SLH-DSA key, checkpoint or file before the switch, because the switch waits (D8). Its checkpoints keep coming during the upgrade; this release's nodes sign none until the switch. It writes `DFE1` files, which this release reads. It writes `algorithm` by default as `ed25519`, which is true.
- **After the switch.** A node of the previous release that is started again is refused by the trigger when it signs a checkpoint (it logs that another key signs, as in spec 070), and cannot read `DFE2` files or secrets of format 3: second factors, webhooks, the mail server and the connections stop working on it. That is why the switch is a one-way step, said in the upgrade guide.
- **Bundles.** A version 10 bundle made here cannot be imported by the previous release; it says the version is unknown.

## Permissions and audit

- `GET /api/v1/admin/cryptography`: `Permission(administrator)`, scope `admin:read`. It changes nothing and reads no secret: key ids are hashes of public keys.
- New audit events: `audit.signing_switched` (actor: system, the worker or the server; details: from_seq, algorithm, the start of both public keys), in the transaction of the switch. `storage.cascade_all` when the task finds every file moved. `bundle.imported` gains `signature_algorithm` and, when the old fingerprint was followed through the endorsement, `endorsed_by`.
- `audit_key_switch` and `tls_observations` hold no person. `tls_observations` holds host names of servers.

## Acceptance criteria

- [x] A tampered SLH-DSA signature of a checkpoint, anchor, era or bundle fails (`TestATamperedPostQuantumCheckpointFails`, `TestATamperedBundleSignatureIsRefused`, `TestSignaturesOfOnePurposeDoNotVerifyForAnother`).
- [x] A chain of Ed25519 history, then the switch, then SLH-DSA verifies; it fails when the endorsement, the acceptance or the key of the switch is wrong, when an Ed25519 era or checkpoint follows the switch, or when an Ed25519 anchor appears after it (`TestAMixedChainVerifiesOnlyWithTheRightSwitch` and its cases, `TestAKeyWithoutTheInstallationsEndorsementFails`, `TestAnEd25519AnchorHoldsOnlyFromBeforeTheSwitch`, `TestEd25519SignsNothingAfterTheSwitch`).
- [x] Ed25519 is never used for a new signature: the only call that signs with it is the endorsement of the switch, and every signature this release stores is SLH-DSA (`TestEd25519SignsOnlyTheEndorsementOfTheSwitch`, `TestEveryNewSignatureIsSLHDSA`).
- [x] The key derivation matches an ACVP vector and a pinned key (`TestKeyGenerationMatchesTheACVPVector`, `TestTheInstallationKeyOfAFixedRootIsPinned`).
- [x] The switch waits for older nodes, and only the owner switches once a backup service signs (`TestTheSwitchWaitsForOlderNodes`, `TestTheApplicationRoleMaySwitchOnlyWithoutABackupService`); nothing is signed before it, and a head before it is not signed (`TestNothingIsSignedBeforeTheSwitch`, `TestAHeadBeforeTheSwitchIsNotSigned`).
- [x] Cascade decrypt fails on tampering with either layer, on a wrong commitment, a moved chunk or a cut file (`TestTamperingWithEitherLayerOfACascadeFails` and its cases, `TestEachLayerOfACascadedChunkIsCheckedOnItsOwn`).
- [x] Old-format files still read during the move, and the task moves them, resumably (`TestOldFilesStillReadDuringTheMove`, `TestTheCascadeTaskMovesEveryFileAndResumes`).
- [x] Secrets: new ones get both layers only from the switch on, and those of one layer still work (`TestNewSecretsGetBothLayersOnlyFromTheSwitchOn`, `TestSealWritesBothLayersOnlyFromTheSwitchOn`); a node learns of a switch made elsewhere (`TestANodeLearnsTheSwitchMadeElsewhere`); tampering with either layer fails (`TestASecretSealedAfterTheSwitchFailsOnAChangeToEitherLayer`, `TestAChangedSecretInBothLayersIsNamedByTheCheck`); the task moves every sealed column and keeps looking (`TestTheCascadeTaskMovesEverySecretAfterTheSwitch`, `TestASecretWrittenInOneLayerAfterTheMoveIsMovedByTheNextRun`); a new key keeps both layers, and a reseal finishes the move (`TestANewKeyAfterTheSwitchKeepsBothLayers`, `TestResealAfterTheSwitchMovesSecretsOfOneLayer`, `TestSealedAsNowAsksForTheCurrentKeyAndAfterTheSwitchBothLayers`).
- [x] Mail falls back to TLS 1.2 only with the warning, and records what it negotiated (`TestMailOverTLS12IsSentAndWarned`, `TestMailOverTLS13RaisesNoWarning`, `TestOnlyARecentMailServerBelowTLS13Counts`).
- [x] An Ed25519 bundle of an older release imports and says so (`TestAnOldEd25519BundleStillImportsAndSaysSo`, `TestATrustedOldFingerprintIsFollowedThroughTheEndorsement`).
- [x] The crypto page shows the truth: the algorithm in force, keys, layers, progress and destinations as they are (`TestTheCryptographyPageShowsWhatIsInUse`), only to administrators, and an assistant reaches it (`TestTheCryptographyPageIsForAdministratorsAndReachableByAnAssistant`); picture `AdminCryptographyView`; the step of the security overview (`TestCryptographyNeedsAttentionOnlyForOldMailTLS`).
- [x] A mutation line for each new rule (the block "Spec 112" of `scripts/mutation-check.sh`).

## How the product owner tests it

1. Administration, Security, **Cryptography**: the signature algorithm reads SLH-DSA-SHAKE-256s (FIPS 205, category 5). Within five minutes of the first start of this release it says the switch happened, with a position in the audit log.
2. On the same page, Files: two layers, AES-256-GCM and XChaCha20-Poly1305. Under "Moving older files" it says how far the task got; on a fresh installation, all files are already in the cascade.
3. Under Secrets and passwords: secrets are sealed with AES-256-GCM + XChaCha20-Poly1305, and within five minutes of the switch it says how many older secrets were moved and when every secret was last looked at. Log in with a second factor set up before the upgrade: it still works.
4. Set a mail server that only speaks TLS 1.2, and send a test mail: it arrives, and the start of the administration lists "A mail server uses TLS 1.2". The Cryptography page shows TLS 1.2 for that server.
5. With a mail server that speaks TLS 1.3, the page shows TLS 1.3 and X25519MLKEM768 for it, and no warning.
6. Export a space as a bundle and import it into another instance: the report says the signature is SLH-DSA. Import a bundle made before this release: it imports, and the report says its signature is classical (Ed25519).
7. Audit log, Verify: it reports the chain and the checkpoints whole, old and new.

## Answers of the product owner

Decided by the product owner on 2026-12-06:

1. Checkpoints stay at most every 5 minutes (D11).
2. The short secrets move to the cascade too: new writes in both layers, existing ones moved by the task, reads of both during the move (D16).
3. No setting to refuse old Ed25519 bundles: they import, marked classical (D13).
