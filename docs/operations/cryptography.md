# Cryptography

Administration, Security, **Cryptography** shows what protects this instance, as it is in force now (spec 112). Nothing on it can be changed. Every administrator may read it, and so may a token with `admin:read`, and an assistant through it: `GET /api/v1/admin/cryptography`.

## What the page shows

| Part | What it says |
|---|---|
| Signatures | The algorithm the audit log, its signing keys and exported bundles are signed with: SLH-DSA-SHAKE-256s (FIPS 205, security category 5), with its sizes. Whether signing has switched to it, from which position of the audit log, or what the switch waits for. Each signing key with its id (the start of the SHA-256 of its public key), its algorithm, from which position it signs, when it was made, and whether it signs now or only checks history |
| Stored files | The two layers, AES-256-GCM inside and XChaCha20-Poly1305 outside, with keys derived by HKDF-SHA-256 and a commitment to the key of the file. How far the move of older files into both layers got |
| Secrets and passwords | How secrets are sealed (AES-256-GCM before the switch, both layers from it on), the id of the key that seals them, and how many older secrets were moved into both layers and when every secret was last looked at; Argon2id and its parameters; the hashes and MACs that stay as they are: session tokens (SHA-256 of 256 random bits), webhook signatures and fingerprints (HMAC-SHA-256), HKDF-SHA-256 and the chain of the audit log (SHA-256) |
| Connections to other servers | Per mail server, web call and database: the TLS version, the key exchange and the cipher suite of the newest connection, and when it was seen. A key exchange that is a hybrid with ML-KEM is marked Post-quantum |
| Connections to this instance | That the proxy in front ends TLS and decides version and key exchange, whether the public address is https, and how many proxy addresses are trusted. See [TLS 1.3 at the proxy](install.md#tls-13-with-post-quantum-key-exchange-at-the-proxy-sec-728) |

## The switch to SLH-DSA

A node of this release switches signing to SLH-DSA at its first checkpoint once no node of an older release runs. Where the backup service signs the checkpoints, it makes the switch when it next runs. The old Ed25519 key endorses the new key once; every signature made before stays as it is and is only checked. From the switch on, new files and secrets are written in both layers. Every five minutes a task first moves the older secrets (second-factor seeds, webhook secrets, the mail password, the secrets of the connections and mail waiting to be sent), then the older files, at most 32 MiB a second for one minute, until a pass finds none left. Secrets are few, so the task looks at all of them on every run. Files and secrets can be used throughout. A secret that does not open stays in one layer and the page counts it: `kenwerk key check` names it.

The switch is one way: a node of an older release cannot read what is signed or sealed after it. See [upgrade.md](upgrade.md).

## A mail server below TLS 1.3

Mail to a server that speaks only TLS 1.2 still goes. The start of the administration then lists "A mail server uses TLS 1.2" for a week after it was seen, the security overview's step Cryptography needs attention, and the page names the server. Ask its provider for TLS 1.3: only then is the key exchange post-quantum.
