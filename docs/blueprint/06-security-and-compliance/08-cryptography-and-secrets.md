# 06.8: Cryptography, keys and secrets

## 8.1 What is in use

ASVS 11.1.2 asks for an inventory, and ASVS 11.1.4 for one that covers what a quantum computer changes. Primitives come from the Go standard library, `golang.org/x/crypto` and, for SLH-DSA only, `cloudflare/circl` (spec 112). We write none ourselves. Administration, Security, **Cryptography** shows what is in force on an installation, read-only, and so does `GET /api/v1/admin/cryptography` (spec 112, D20).

| Purpose | What | Key or secret | Where it lives | Against a quantum computer | Status |
|---|---|---|---|---|---|
| Passwords | Argon2id, 19 MiB, 2 passes, 1 thread, salt 16 bytes, hash 32 bytes | Salt per password | `local_credentials` | Symmetric: holds | built |
| Session tokens | 256 random bits, SHA-256 stored | None | `sessions` | 128 bits left (Grover): holds | built |
| Challenges for login, OIDC, passkeys | 256 random bits, SHA-256 stored | None | `auth_challenges` | Holds | built |
| TOTP | HMAC-SHA-1, 6 digits, 30 seconds (RFC 6238) | Seed, sealed | `totp_credentials` | Holds; the seed is sealed as below | built |
| Recovery codes | 80 random bits, SHA-256 stored | None | `recovery_codes` | See SEC-124 | built, see SEC-124 |
| Secret fields | From the switch of spec 112 on, a cascade like the keys of files: AES-256-GCM with its own data key per value, wrapped by the KEK, then XChaCha20-Poly1305 under a key derived from the KEK (keyring format 3); purpose bound as extra data in both. Before the switch AES-256-GCM alone, moved by a task afterwards | KEK | `master.key` | Two independent 256-bit ciphers: holds | built (spec 112, D16) |
| Stored files | A cascade: AES-256-GCM inside, XChaCha20-Poly1305 outside, 64 KiB chunks bound to their position; both keys and a key commitment derived from a random file key with HKDF-SHA-256; the file key wrapped in both layers too (keyring format 3) | KEK | The file's own header (`DFE2`) | Two independent 256-bit ciphers: holds | built (spec 112) |
| SCIM tokens | 256 random bits, SHA-256 stored | None | `scim_tokens` | Holds | built |
| Personal and service tokens | 256 random bits, SHA-256 stored | None | `api_tokens` | Holds | built |
| Audit chain | SHA-256 over the previous hash and the event | None | `audit_events` | Preimage 2^128: holds | built |
| Audit checkpoints, prune anchors, key eras | SLH-DSA-SHAKE-256s (FIPS 205, category 5) under a context per purpose; Ed25519 before the switch, kept read-only | Derived from the root of `master.key`, or from the backup key, with HKDF-SHA-256 | `audit_checkpoints`, `audit_anchors`, `audit_signing_keys`, `audit_key_switch` | SLH-DSA rests on SHAKE-256 alone: holds. Ed25519 history is covered by the first SLH-DSA checkpoint through the chain | built (spec 112) |
| Bundles | SHA-256 per file; SLH-DSA-SHAKE-256s over the manifest (version 10); older Ed25519 bundles still import, marked classical | The installation's signing key | With the bundle | Holds; an old bundle says it is classical | built (spec 112) |
| Fingerprints for lookups | HMAC-SHA-256 with a key per purpose | Derived from the root | Several tables | Holds | built |
| Passkeys | What the authenticator offers, through `go-webauthn` | Public keys | `webauthn_credentials` | Classical (ECDSA, EdDSA, RSA): the authenticators decide | built |
| ID tokens | Signature checked through `go-oidc` | The provider's public keys | Memory | Classical: the identity provider decides | built |
| Unsubscribe tokens | Sealed with the keyring | KEK | In the link | Holds | built |
| Webhook signatures | HMAC-SHA-256 | Secret per endpoint, sealed | `webhook_endpoints` | Holds | built |
| Signatures of the calls of a rule | HMAC-SHA-256 (Standard Webhooks), `webhooks.Sign` | Secret per rule, sealed, replaceable with a day of overlap | `automation_secrets` | Holds | built (spec 121, AU10) |
| Analytics in counts mode | HMAC with a salt per day | Salt, deleted daily | Memory or a table | Holds | built |
| Outgoing TLS (mail, identity provider, webhooks, helpers, PostgreSQL) | TLS 1.3 first, 1.2 allowed; key exchange X25519MLKEM768, SecP256r1MLKEM768, SecP384r1MLKEM1024, then X25519, P-256, P-384, named explicitly | The other server's certificate | What was negotiated per server: `tls_observations` | Hybrid ML-KEM: holds where the other side offers it; TLS 1.2 mail is listed | built (spec 112) |
| Incoming TLS | Ends at the reverse proxy; the guide prescribes TLS 1.3 with X25519MLKEM768 | The proxy's certificate | The proxy | Holds when the proxy is set as the guide says | the operator's (SEC-728) |

- **SEC-700** · built · All random secrets come from `crypto/rand`, with at least 256 bits, except recovery codes (ASVS 11.5.1, SEC-124).
- **SEC-701** · built · Comparisons of codes and hashes are constant time where a guess could be measured (ASVS 11.2.4). Tokens are looked up by their hash, so a timing difference shows nothing useful.
- **SEC-702** · built · A sealed value starts with a format byte, Argon2id hashes carry their parameters, and passkeys carry their algorithm, so each can change later (ASVS 11.2.2).
- **SEC-703** · built · AES-GCM uses a fresh random nonce and a fresh data key for every value, so nonces do not repeat under one key (ASVS 11.3.2 to 11.3.4).
- **SEC-704** · built · SHA-1 appears only inside HMAC for TOTP, which is what RFC 6238 and every authenticator app use. It is not used for anything that needs collision resistance (ASVS 11.4.1).
- **SEC-705** · built · ASVS 11.1.1 asks for a written key management policy, and this table is the start. Name for each key who holds it, how it is rotated, and what happens when it is lost. Belongs here, before 1.0. Built (wave CD1): [`docs/compliance/keys.md`](../../compliance/keys.md), with the rules, every key and secret of an installation, and what is not done yet (SEC-712, SEC-714).

## 8.2 Keys

**What can go wrong:** the key lies next to the data, a key leaks and cannot be replaced, one key does too many jobs.

- **SEC-710** · built · The KEK is a 32-byte file with mode 0600, outside the database. When several nodes run, `KENWERK_MASTER_KEY_FILE` is required, and the same key is shared.
- **SEC-711** · built · By default `master.key` sits in the data directory, next to the stored files. The guide says to back it up apart. See SEC-636. A backup now keeps `master.key` encrypted, with the key apart.
- **SEC-712** · phase 3 · A KMS can hold the KEK: OpenBao or Vault Transit, or an HSM (ADR-011, ASVS 13.3.3).
- **SEC-713** · built · The KEK can be replaced without downtime (spec 034, ASVS 13.3.4). Every sealed value names its key by a one-way id. `kenwerk key add`, `promote`, `reseal`, `check` and `retire` bring a new key in, seal every value and stored file again, prove that everything opens, and only then remove the old key. A crash at any step leaves everything readable. Values from before key ids still open.
- **SEC-714** · partly · The signing key for audit checkpoints and the key behind login fingerprints come from a root that stays when the KEK is replaced (spec 034, D3), so replacing the KEK no longer changes them. Still open: the root sits in the same file as the KEK, so whoever steals that file can forge checkpoints even after the KEK is replaced. Replacing the root needs new signing keys, checkpoints verified against the public key stored with each, and every fingerprint worked out again.
- **SEC-715** · later · An external anchor for the checkpoints: the signed head goes to a system the instance cannot change. See SEC-833.

## 8.3 Secrets of the installation

**What can go wrong:** a secret in a log, in Git, or in the process list.

- **SEC-720** · built · Secrets stay out of the database on purpose: database addresses, the OIDC client secret and the mail password come from the environment or a file. The blueprint said OIDC secrets would be sealed in the database, and this simpler way replaced it.
- **SEC-721** · built · The access log has no query strings or bodies, and no secret is written to the audit log. Tests and review watch for this.
- **SEC-722** · built · `.gitignore` covers `secrets/` and `.env`, and GitHub secret scanning should be on. A scan in CI would make that a check instead of a setting (ASVS 13.3.1). Low. Built: the CI job `secrets` runs gitleaks over the tree, every commit and the files of every image (spec 097).
- **SEC-723** · built · Write down how each secret is rotated and how often (ASVS 13.1.4, 13.3.4): database roles, OIDC client secret, mail password, service secrets.

## 8.4 Encryption at rest and on the way

**What can go wrong:** a stolen disk or backup, a sniffed connection.

The blueprint names three layers at rest. **Disk:** LUKS or ZFS on the host, which is the operator's job. **Application:** secrets in the database and stored files are sealed in two layers, AES-256-GCM and XChaCha20-Poly1305 (SEC-731, SEC-734). **Backups:** AES-256 before they leave the host, which is not built (SEC-636).

- **SEC-725** · built · Attachments and derived files are encrypted with their own key (ADR-011, spec 032). The key sits in the file's own header, wrapped by `master.key`, so `encryption_key_id` stays empty. A wrong or missing key, a changed file or a file cut short fails clearly and serves nothing. Without `master.key`, no file can be read: back it up apart from the data, as for TOTP seeds.
- **SEC-726** · built · The trade-off stays honest: page text is not encrypted in the database, because full-text search needs it. Disk encryption protects it today, and backup encryption will once SEC-636 is done.
- **SEC-727** · later · An option to encrypt the content of very sensitive spaces, with search limited to titles.
- **SEC-728** · built · TLS is the job of the proxy, so the blueprint's sentence about Go's hybrid post-quantum exchange only holds if that proxy offers it. Go does it where Go is the TLS client: the identity provider and, later, mail and webhooks. The guide should advise TLS 1.3 at the proxy (ASVS 12.1.1, 12.1.2). Built: in `docs/operations/install.md` (spec 042), and since spec 112 with tested settings for nginx and Caddy (TLS 1.3 only, `X25519MLKEM768` first) and how to check them with `openssl s_client -groups X25519MLKEM768`. Where Kenwerk is the client, it names ML-KEM explicitly and records what each server negotiated.
- **SEC-729** · phase 3 · Mutual TLS between nodes (ASVS 12.3.5, Level 3).
- **SEC-730** · built · Post-quantum signatures on checkpoints and bundles (ASVS 11.1.4, Level 3). Built in spec 112: SLH-DSA-SHAKE-256s for every signature Kenwerk makes, a switch in the chain that the old key endorses once, and Ed25519 history kept read-only.
- **SEC-731** · built · Stored files are sealed in two independent layers, AES-256-GCM and XChaCha20-Poly1305, with keys derived by HKDF-SHA-256 and a key commitment, so one broken cipher opens nothing (spec 112, D14). Files of before move by themselves, resumably and throttled; both formats read meanwhile.
- **SEC-732** · built · Mail prefers TLS 1.3. A mail server that speaks only TLS 1.2 still gets mail, and the administration lists it, because its key exchange does not resist a quantum computer (spec 112, D18).
- **SEC-733** · built · The cryptography in force is visible to administrators and through the API: the page Cryptography (spec 112, D20), and a step of the security overview.
- **SEC-734** · built · The short secrets (second-factor seeds, webhook secrets, the mail password, the secrets of the connections, queued mail and unsubscribe tokens) get the same two layers from the switch on; those of before move by themselves and keep working meanwhile (spec 112, D16, decided by the product owner on 2026-12-06).
