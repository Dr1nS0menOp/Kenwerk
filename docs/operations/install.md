# Installing Kenwerk

Written for: operators who know Docker or Linux. Tested with PostgreSQL 16.

**Plan for one node and a few hundred people, measured on your own hardware.** Running several nodes is described below, but it is not proven yet. What was measured is in [the known limits](limits.md) and the stress tests of [10 November](../reports/2026-11-10-stress-test.md) and [12 November](../reports/2026-11-12-stress-test-2.md); repeat the load on your own machine before you count on more.

**Experimental parts start off** (ADR-043): automation rules, databases, bundles between instances, restore from the console, draft and published spaces ([published-spaces.md](published-spaces.md)), guided templates and the header and footer of the installation ([header-and-footer.md](header-and-footer.md)) are turned on one by one under Administration, Organising; public sites and analytics have their own switches. An upgrade keeps on what the installation already used; see [upgrade.md](upgrade.md).

**PostgreSQL needs the `pg_trgm` extension** (spec 047), which ships with PostgreSQL in its contrib modules and in the official `postgres` images. The role that migrates creates it, which needs the right to create objects in the database. A managed database must allow `pg_trgm`. Without it, a node refuses to migrate, says why, and changes nothing.

## Docker Compose (the reference installation)

Needs Docker with the Compose plugin.

```sh
git clone https://github.com/Dr1nS0menOp/Kenwerk.git && cd Kenwerk
sh scripts/setup-secrets.sh                 # creates ./secrets, never overwrites
export KENWERK_PUBLIC_URL=https://wiki.example.com
docker compose up -d --build --wait
docker compose logs kenwerk | grep 'first setup'
```

`--wait` returns once Kenwerk answers. The first start makes the database and its tables, which takes seconds on most machines and a few minutes on a slow one; until then the server says that it waits for the backup service.

The build reads the version that `kenwerk version` prints from the git checkout. Where the sources are copied without `.git`, set `KENWERK_VERSION`, and `KENWERK_BUILD_DATE` as `2026-12-24`, before the build; without both, the version is `dev`.

Open the address in that log line, `/setup`, and enter its code. The setup screen makes the first administrator, takes the name of the company or person the instance is for, and sets the default time zone. Then it asks for a passkey.

**The setup screen is guarded.** It works only while no administrator exists, and only with the one-time code in the server's log, which only someone who runs the server can read. A code lasts an hour, works once, and stops after 10 wrong tries; one address gets 10 tries in 15 minutes. Every try is audited, never with the code. `kenwerk setup-code` prints a new code and makes older ones useless. Once an administrator exists, the screen and its routes answer as if they do not exist, also when that administrator is later removed: the way back is the command line. Do not leave a new install reachable from the internet before it is set up.

The command line does the same without the screen:

```sh
printf '%s\n' 'a long password' | docker compose exec -T kenwerk \
  kenwerk user create-admin --email you@example.com --name "You" --organisation "Your team"
```

`KENWERK_PUBLIC_URL` must be the address people type in their browser. It drives secure cookies, cross-site protection, passkeys and the OIDC redirect. It is also what decides whether the session cookie gets the `__Host-` prefix, so **https is required in production**.

**It must use a host name, not an IP address.** Passkeys are bound to a name, and browsers do not accept an address for that, so Kenwerk refuses to start with an address and says so. On the machine itself, use `http://localhost:8080`. A test machine on a network without DNS can use a name from the hosts file of each computer that opens it, such as `http://wiki.test:8080`.

Put a TLS reverse proxy in front (Traefik, nginx). The app speaks plain http, so Compose publishes its port on `127.0.0.1` only, where a proxy on the same machine reaches it. If the proxy sits on another machine or network, set `KENWERK_BIND=0.0.0.0` (or the address of one network card), and set `KENWERK_TRUSTED_PROXIES` to the proxy's CIDR range, or every user appears to come from the proxy, and the login rate limit counts them all as one. When the public address starts with `http` on any host but this machine, the log at start and the admin console say so.

Which proxy is believed about the address of a request is `KENWERK_TRUSTED_PROXIES`. Left empty, Compose trusts `127.0.0.0/8`, `::1/128` and the network of the Compose project itself, which `compose.yaml` pins to `172.16.239.0/24` (set `KENWERK_NETWORK_SUBNET` to change it). That fits the port on `127.0.0.1`: a proxy on the same machine reaches the app through the gateway of that network, and a proxy in the same Compose project from that network. Nothing else can reach that port, so nobody else can claim an address. **That holds only while the port stays on `127.0.0.1`.** The gateway of the network is trusted with the rest of it, and whatever reaches a published port through Docker's own proxy or NAT arrives from that gateway. With `KENWERK_BIND=0.0.0.0` (or any address but the machine's own) and `KENWERK_TRUSTED_PROXIES` empty, every machine that can reach the port is believed about its own address, and the login limits and the audit log with it. So set `KENWERK_TRUSTED_PROXIES` whenever you set `KENWERK_BIND`; `bash scripts/deploy-check.sh compose` fails on a `compose.yaml` that publishes the port beyond the machine with the default trust. Likewise a service you add to the project without `networks:` joins the default network, the trusted one: give it a network of its own, as the helpers have (the steps for Collabora below do). The helper services (editing together, PDF, office, the scanner) are on networks of their own, which are not trusted, so one of them cannot claim an address either. A proxy on another Docker network is not believed until you add that network's range to `KENWERK_TRUSTED_PROXIES`. With `KENWERK_BIND=0.0.0.0`, set the proxy's own address, such as `192.0.2.10/32`: other machines on a network in that range could then reach the port and claim any address. Two Kenwerk installations on one host need a `KENWERK_NETWORK_SUBNET` each, and so does a network that already uses `172.16.239.0/24`. When every login of a day comes from one private address, System health says so: that is the proxy, not yet trusted.

A completely new installation gets the Welcome space within seconds of its first administrator: a short tour, written by four invented example people who never sign in (spec 104). An upgraded installation, or one with content, never gets it by itself. **For a production installation that wants to start empty**, untick the box at first setup, run `kenwerk user create-admin --no-welcome-space`, or set `KENWERK_EXAMPLE_SPACE=false`, which then locks the choice. An administrator adds it, or removes it with its example people, under Administration, Settings, Example space.

Outgoing calls only reach public addresses over https, and only hosts an administrator allowed. If your outside systems live on your own network, set `KENWERK_OUTWARD_ALLOW_PRIVATE=true`: the list of hosts still applies, but private addresses and plain http then work, so only allow hosts you trust. Link-local addresses (`169.254.0.0/16`, `fe80::/10`) and the addresses at which a cloud platform answers its own machines are never reached, with this setting or without it. The calls of rules never reach this machine itself, with this setting or without it: `localhost`, names below it, and loopback and unspecified addresses (`127.0.0.0/8`, `::1`, `0.0.0.0`, `::`) are refused for them. A mail relay on this machine is not affected.

If your network has only IPv6, Kenwerk reaches hosts that have only IPv4 through NAT64: with the prefix `64:ff9b::/96`, or one inside `64:ff9b:1::/48`, an address is allowed when the IPv4 address inside it is public. In the second, where the IPv4 address sits depends on your prefix, so every place it may sit must hold a public address; if your prefix itself reads as a private one, calls through it need the setting above. Of the other IPv6 addresses only those inside `2000::/3` are public.

If your network reaches IPv4 through NAT64 with a prefix from your own public range, block private and link-local targets at the translator: Kenwerk cannot tell such an address from any other public one.

Drawing is optional. Run the jgraph/drawio image on its own address, with `--env-file deploy/drawing/drawio.env` (see [helpers](#helpers-and-what-they-may-reach)), and set KENWERK_DRAWING_URL to it, such as https://draw.example.com. It must be another origin than KENWERK_PUBLIC_URL, and the app refuses to start otherwise. Only that address may be framed. Serve it over HTTPS from the same kind of network as the wiki: a browser can block a public page from framing a private address. Put a proxy before it that compresses and lets browsers keep the files: the editor is over 20 MB the first time, and with whiteboards on everyone who reads one loads it, not only those who draw.

What you get: the container runs as non-root on a read-only filesystem with no capabilities, and the application connects with a database role that does not own the tables, so it cannot change or delete audit events. It holds no other address: the backup service alone holds the owner of the tables, runs the migrations, signs the audit checkpoints and carries out a restore (spec 070). On a new installation the server shows "Waiting before an upgrade" for a few seconds, until the backup service has made the tables.

## LXC on Proxmox, or bare Linux

Copy `deploy/` and a built `kenwerk` binary into the container, then:

```sh
sh deploy/install-lxc.sh https://wiki.example.com
```

The container must run Debian 13 or Ubuntu 24.04 or later: Kenwerk needs PostgreSQL 16 or newer, and Debian 12 ships 15.

It installs PostgreSQL and GnuPG, creates the two database roles and two system users, and starts two sandboxed systemd services (spec 120):

- `kenwerk`, the server, on `127.0.0.1:8080`, as the user `kenwerk`, with `/etc/kenwerk/kenwerk.env`. It holds only the application role and `KENWERK_MIGRATE_ON_START=false`.
- `kenwerk-worker`, the worker, as the user `kenwerk-worker`, with `/etc/kenwerk/worker.env` (0600, root). It alone holds the owner of the tables and the backup key. It migrates, signs the audit checkpoints, and backs up every 4 hours into `/var/lib/kenwerk-backups`, keeping 42, as the Compose backup service does. The console's backup page sets the schedule; its codes are in `journalctl -u kenwerk-worker`.

The backup key is `/etc/kenwerk-backup/backup.key`, apart from `/etc/kenwerk`, which every backup holds. Copy it to a password safe, and copy the backups off the machine: they sit on the same disk. A restore runs from the console as on Compose, or by command: `sudo systemd-run --wait --pipe -p EnvironmentFile=/etc/kenwerk/worker.env kenwerk backup restore-request --name BACKUP --confirm 'Kenwerk'`. `scripts/deploy-check.sh lxc` runs the script in a Debian 13 container with systemd, in CI; it has not yet run on a Proxmox LXC container.

## Packages (.deb and .rpm)

Each release has `.deb` and `.rpm` packages for amd64 and arm64, beside the archives (spec 057). Check them first (see "Checking what you downloaded" below), then:

```sh
sudo apt install ./kenwerk_1.2.3_amd64.deb      # Debian, Ubuntu
sudo dnf install ./kenwerk_1.2.3_amd64.rpm      # Fedora, RHEL, Rocky, Alma
```

The package puts the binary in `/usr/bin/kenwerk` and the sandboxed systemd unit in `/usr/lib/systemd/system/`. The unit sets `KENWERK_DATA_DIR=/var/lib/kenwerk`, the only folder the sandbox lets it write, and `KENWERK_HTTP_ADDR=127.0.0.1:8080` for a reverse proxy on the same machine. Beside it comes the worker's unit, `kenwerk-worker.service` (spec 120). The package creates the system users `kenwerk` and `kenwerk-worker`, `/var/lib/kenwerk` (0700), `/etc/kenwerk` (0750, `root:kenwerk`), `/var/lib/kenwerk-backups` (0700, the worker's) and `/etc/kenwerk-backup` (0750, `root:kenwerk-worker`). It recommends PostgreSQL and GnuPG: the worker runs `pg_dump` and `gpg`, which must be the major version of the server or newer. It does **not** start either service, because it has no database yet:

1. Create the database and its two roles, as `deploy/install-lxc.sh` does, on this machine or elsewhere, and give the owner `pg_signal_backend` (`GRANT pg_signal_backend TO kenwerk_owner;` as the superuser): a restore ends the server's sessions with it before it makes the tables again.
2. Write `/etc/kenwerk/kenwerk.env` for the server with `KENWERK_PUBLIC_URL`, `KENWERK_DATABASE_URL` and `KENWERK_MIGRATE_ON_START=false`, or with only `KENWERK_CONFIG_FILE=/etc/kenwerk/kenwerk.yaml` and the settings in that file (`/usr/share/doc/kenwerk/kenwerk.example.yaml`). Never the owner of the tables. Make it `chmod 640` and `chgrp kenwerk`.
3. Write `/etc/kenwerk/worker.env` for the worker, `chmod 600`, owned by root, as `deploy/install-lxc.sh` writes it: `KENWERK_WORKER_PLATFORM=systemd`, `KENWERK_DATA_DIR=/var/lib/kenwerk`, `KENWERK_DATABASE_URL`, `KENWERK_MIGRATE_DATABASE_URL` (the owner), `KENWERK_BACKUP_DIR=/var/lib/kenwerk-backups`, `KENWERK_BACKUP_KEY_FILE=/etc/kenwerk-backup/backup.key` and `KENWERK_BACKUP_SECRETS_DIR=/etc/kenwerk`.
4. Make the backup key: `head -c 32 /dev/urandom | base64 | sudo tee /etc/kenwerk-backup/backup.key >/dev/null`, then `sudo chgrp kenwerk-worker` and `sudo chmod 640` it. Keep a copy in a password safe.
5. `sudo -u kenwerk sh -c 'set -a; . /etc/kenwerk/kenwerk.env; kenwerk config check'`, then `sudo systemctl enable --now kenwerk kenwerk-worker`. The server waits on its page until the worker has migrated.

An upgrade is the next package: `apt install ./kenwerk_1.2.4_amd64.deb`. It restarts the services that run and never turns on the worker by itself: an installation from before spec 120 keeps its server, which migrates, and the package says how to move ([upgrade.md](upgrade.md#moving-to-the-worker-on-packages-and-kubernetes)). The checks before an upgrade then decide whether it may migrate (spec 054). Removing the package stops both services but keeps `/var/lib/kenwerk`, `/var/lib/kenwerk-backups`, `/etc/kenwerk`, `/etc/kenwerk-backup` and the users: a wiki is never removed with its package. Remove them by hand when you mean to. There is no `apt` or `dnf` repository yet; a package is a file of the release.

## Checking what you downloaded

Every file of a release is listed in `checksums.txt`. That file is signed by the release workflow of this repository with Sigstore, without a key the project could lose (spec 057). With [cosign](https://docs.sigstore.dev/cosign/system_config/installation/):

```sh
cosign verify-blob checksums.txt \
  --bundle checksums.txt.sigstore.json \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  --certificate-identity "https://github.com/Dr1nS0menOp/Kenwerk/.github/workflows/release.yml@refs/tags/v1.2.3"
sha256sum --ignore-missing -c checksums.txt
```

The first command says `Verified OK` only for a signature made by that workflow on that tag. The second then checks each file you downloaded against the list.

GitHub also records where each file was built, as SLSA provenance. With the GitHub CLI: `gh attestation verify kenwerk_1.2.3_amd64.deb --repo Dr1nS0menOp/Kenwerk --signer-workflow Dr1nS0menOp/Kenwerk/.github/workflows/release.yml --source-ref refs/tags/v1.2.3`. The last two options matter: without them it also accepts what another workflow of the repository built, such as the untested images of main. The image is signed and attested the same way:

```sh
cosign verify ghcr.io/dr1ns0menop/kenwerk:v1.2.3 \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  --certificate-identity "https://github.com/Dr1nS0menOp/Kenwerk/.github/workflows/release.yml@refs/tags/v1.2.3"
```

Each release also lists its parts as an SBOM, in SPDX and CycloneDX: one per binary (the Go modules), one for the source (the Go modules and the npm packages of the web app and the editing service), and one per image.

## Settings

Every setting is in `.env.example`. Any variable can come from a file by adding `_FILE`, for Docker and Kubernetes secrets. Runtime options (trash retention, upload limit) are in the admin console.

**Every installation sets** `KENWERK_PUBLIC_URL`, the database addresses, and the mail server if mail should go out. The other settings have defaults that fit most installations; change one only for a reason you can name.

**Set here or in the administration.** The mail server, the identity provider, the helpers, the drawing service, the metrics token and the name can also be set by a system administrator in the administration and through the API (specs 098 and 101). Where a setting is in the environment or this file, it wins, and the administration shows it read-only. The name is Look's name unless `KENWERK_INSTANCE_NAME` is set; four places keep the name a node started with until its next start: the passkey prompt, the `List-Id` header of mail, the restore confirmation, and the name a new installation records.

### A configuration file

Settings can also live in one YAML file. Set `KENWERK_CONFIG_FILE` to its path; `deploy/kenwerk.example.yaml` is a commented example.

- **Keys:** each key is the name of a variable in lower case, without `KENWERK_`. A group may nest them: `smtp: {host: mail.example.com}` is `smtp_host`.
- **Order:** the built-in default, then the file, then the environment. A variable that is set and not empty wins over the file, so a container platform can still override any value.
- **Strict:** an unknown key, a key written twice, and a value of the wrong kind refuse the start and name the line. A true/false setting takes `true` or `false`, never `yes`, `no`, `on` or `off`, and a number is read as written, never as octal.
- **Secrets:** give a path with a `_file` key (`smtp: {password_file: /run/secrets/smtp}`), so the file holds none. A secret written in the file itself is only accepted when the file can be read by its owner alone (`chmod 600`), and that owner must be the user Kenwerk runs as.

With Docker Compose, put the file next to `compose.yaml`, uncomment its line under `volumes:` and set `KENWERK_CONFIG_FILE=/etc/kenwerk/kenwerk.yaml` in `.env`.

### Checking a change before a restart

```
docker compose run --rm --no-deps -T kenwerk config check
```

It reads the environment and the file as a start would, starts nothing, and prints every setting with the value in effect and where it came from (default, the file and its line, or the environment), with each secret shown as `(set)`. It exits 1 when a start would be refused. It then tries the settings that are otherwise only used later: whether the mail server's name resolves and its port answers, whether the identity provider's discovery document loads, and whether the publish folder can be written. Those are warnings, because the other system may be down for its own reasons; `--offline` skips them. A start tries them too and logs a warning, and `kenwerk doctor` prints them.

Identity providers: see `identity-providers.md`.

## The database connection

The reference install reaches PostgreSQL with `sslmode=disable`, on a private Docker network or on the same machine, where nothing passes over a wire. **A database on another machine needs `sslmode=verify-full`** in both database addresses, with the server's CA certificate (`sslrootcert=`), so the connection is encrypted and the server is the one you meant (SEC-625).

## The reverse proxy

TLS ends at your proxy, so its settings decide how strong it is: see the next section for TLS 1.3 with a key exchange that resists quantum computers (SEC-728).

Your proxy keeps access logs, and they hold the address of every person. Keep them as short as you need them: two weeks is plenty to look into a problem. Leave query strings out of them, because SCIM puts e-mail addresses there (SEC-843).

### Compression: leave it to Kenwerk

Kenwerk sends its own scripts and styles already compressed, in Brotli or gzip, whichever the browser accepts, and it sends the plain file to a browser that accepts neither (spec 124, BW1). The files are packed once when Kenwerk is built, so nothing is compressed while it runs. Answers of the API are not compressed, on purpose: a compressed answer that holds a secret next to text an attacker can make the page repeat can be guessed from its length (BREACH, RFC 7457). So at the proxy:

- **Do not turn on compression.** In nginx that means leaving `gzip` and `brotli` off, which is the default of nginx (`gzip off;`). In Caddy it means no `encode` directive. Compression at the proxy would pack the answers of the API, which Kenwerk keeps plain.
- **Do not remove the `Accept-Encoding` header of the request**, as `proxy_set_header Accept-Encoding "";` does in nginx. The browser would then never be offered a compressed file, and a first visit would download about 2.8 MB of scripts instead of about 0.63 MB.
- **If you do compress at the proxy for other reasons,** limit it to what is not Kenwerk: Caddy's `encode` skips an answer that already has a `Content-Encoding`, and so does not pack Kenwerk's files twice, but it packs everything else, the API included.
- **A cache at the proxy must keep the variants apart.** Kenwerk sends `Vary: Accept-Encoding` on its scripts and styles. nginx's `proxy_cache` follows `Vary` unless `proxy_ignore_headers Vary` is set, and Caddy's `encode` itself adds the header to what it packs. Do not ignore it.

To see it work, ask for a script with and without the header:

```sh
curl -sI -H 'Accept-Encoding: br' https://kenwerk.example.org/assets/<a script of the page> | grep -iE 'content-encoding|vary|content-length'
curl -sI https://kenwerk.example.org/assets/<a script of the page> | grep -iE 'content-encoding|vary|content-length'
```

The first answers `content-encoding: br` and a length of about a fifth of the second; both say `vary: Accept-Encoding`. Take the name of a script from the page's source, `/assets/index-<hash>.js`.

## TLS 1.3 with post-quantum key exchange at the proxy (SEC-728)

Kenwerk speaks plain HTTP behind your reverse proxy. The proxy ends the browser's TLS connection, so the proxy decides which TLS version and key exchange a browser gets. Kenwerk cannot see or change that; Administration, Security, Cryptography says so.

Configure the proxy like this:

- Allow TLS 1.3 only.
- Offer the hybrid key exchange `X25519MLKEM768` first, and `X25519` after it.

`X25519MLKEM768` combines ML-KEM-768 (FIPS 203) with X25519. Traffic recorded today then stays secret even if a quantum computer later breaks X25519. A browser without ML-KEM still connects over TLS 1.3 with `X25519`. A client that only knows TLS 1.2 is refused.

You need a proxy built with OpenSSL 3.5 or later, or Caddy 2.10 or later. Current Chrome, Edge and Firefox offer `X25519MLKEM768` by default.

### nginx

Tested with nginx 1.31.10 and OpenSSL 3.5 (`nginx:mainline`, Debian trixie):

```nginx
server {
    listen 443 ssl;
    server_name kenwerk.example.org;

    ssl_certificate     /etc/ssl/kenwerk/fullchain.pem;
    ssl_certificate_key /etc/ssl/kenwerk/privkey.pem;

    # TLS 1.3 only, with the hybrid post-quantum key exchange first.
    ssl_protocols TLSv1.3;
    ssl_ecdh_curve X25519MLKEM768:X25519;

    location / {
        proxy_pass http://127.0.0.1:8080;
        # Keep the headers the reverse proxy section above asks for. No gzip or brotli here, and
        # no proxy_set_header Accept-Encoding: Kenwerk compresses its own files (see Compression).
    }
}
```

Check what nginx was built with: `nginx -V` must say OpenSSL 3.5 or later. With an older OpenSSL, nginx refuses to start with this `ssl_ecdh_curve`.

### Caddy

Tested with Caddy 2.11.9 (`caddy:2`):

```caddyfile
kenwerk.example.org {
	tls {
		protocols tls1.3
		curves x25519mlkem768 x25519
	}
	# No encode directive: Kenwerk compresses its own files and keeps its API answers plain (see Compression).
	reverse_proxy 127.0.0.1:8080
}
```

Run `caddy validate` after a change. It refuses a curve name it does not know.

### Check it

From any machine with OpenSSL 3.5 or later:

```sh
openssl s_client -connect kenwerk.example.org:443 -groups X25519MLKEM768 </dev/null 2>&1 | grep -E 'Negotiated|Protocol'
```

You should see `Negotiated TLS1.3 group: X25519MLKEM768`.

To check that TLS 1.2 is refused:

```sh
openssl s_client -connect kenwerk.example.org:443 -tls1_2 </dev/null
```

This should end with a `protocol version` alert.

In a browser, open the developer tools, Security tab. Chrome and Edge show the key exchange as `X25519MLKEM768`.

### Where Kenwerk is the client

On its own connections, to the mail server, the identity provider, webhooks, helpers and PostgreSQL, Kenwerk offers `X25519MLKEM768`, `SecP256r1MLKEM768` and `SecP384r1MLKEM1024` before the classical groups, and notes per server what was negotiated. Administration, Security, Cryptography lists it. A mail server that speaks only TLS 1.2 still gets the mail, but the administration's start lists it, because that key exchange does not resist a quantum computer.

PostgreSQL decides its key exchange too. We measured:

| PostgreSQL | Setting | Key exchange |
|---|---|---|
| 17 and earlier | `ssl_ecdh_curve` (default `prime256v1`) | P-256. These versions cannot offer ML-KEM. |
| 18 | default `ssl_groups` | X25519 |
| 18 with OpenSSL 3.5 or later | `ssl_groups = 'X25519MLKEM768:X25519:prime256v1'` | X25519MLKEM768 |

If the database is reached over a network you do not control, run PostgreSQL 18 with that `ssl_groups` line.

## What people put in pages

Any page can hold special categories of personal data: health, union membership, religion (GDPR article 9). Kenwerk cannot know. Think about it before you open a space for HR or for people's own matters, and use page restrictions there: they are the tool for this (SEC-905).

What Kenwerk stores about people, for how long, and how to answer their requests is in [the compliance pages](../compliance/README.md), with starting texts for a works council and a DPIA.

## Mail

Kenwerk works without mail: notifications show in the app, and mail waits in the queue. Any SMTP server works, whether your own or one from a provider.

**In the administration.** A system administrator sets the server under Administration, Instance, Mail: host, port, encryption, user name, password, sender address and name, and reply-to address. Each change asks for a code from the authenticator app. The password is stored encrypted with `master.key` and is never shown again; every node uses a change within 5 seconds, without a restart. **Send a test mail** sends one to you at once and shows what the server answered when it fails. A server set here only reaches public addresses; for a relay on your own network, set `KENWERK_OUTWARD_ALLOW_PRIVATE=true` or use the settings below (spec 098). The same is open through the API: `GET` and `PUT /api/v1/admin/mail/server`, `POST /api/v1/admin/mail/test`.

**In the environment.** Set these, and the server is in force as before; the administration then shows it read-only. Remove `KENWERK_SMTP_HOST` and restart to set the server in the administration instead.

| Setting | Means |
|---|---|
| `KENWERK_SMTP_HOST`, `KENWERK_SMTP_PORT` | The server. The port is 587 unless you set another |
| `KENWERK_SMTP_USERNAME`, `KENWERK_SMTP_PASSWORD` | Optional. Use `KENWERK_SMTP_PASSWORD_FILE` to read the password from a file |
| `KENWERK_SMTP_FROM` | The sender, required with a host |
| `KENWERK_SMTP_REPLY_TO` | Optional |
| `KENWERK_SMTP_TLS` | `starttls` (default), `implicit` for port 465, or `none` for a relay on the same machine |

With `starttls`, a server that does not offer encryption gets nothing: there is no quiet fall back to plain text. With `none`, the administration takes no user name or password, because they would cross the network unencrypted.

Mail is not signed by Kenwerk. Let your mail server sign with DKIM, and publish SPF and DMARC records for the sender's domain: providers trust one-click unsubscribe only on mail whose DKIM signature covers those headers (RFC 8058), and unsigned mail tends to land in spam. The link in every mail works either way (SEC-423).

Mailpit is a tool for developers and catches mail without delivering it, so it is not for production. See `docs/development.md`.

A mail provider receives the names and addresses of the people it mails, and the page titles in notifications. A provider outside the European Economic Area is likely an international transfer, which is the organisation's call with its own advice ([data that leaves the instance](../compliance/data-leaving.md), SEC-941). The same holds for an identity provider.

## The encryption key

Kenwerk creates `master.key` in the data directory on first start. It protects every stored file and secret (files in two layers, AES-256-GCM and XChaCha20-Poly1305, spec 112), and derives the installation's checkpoint key, an SLH-DSA key since spec 112, which signs the audit checkpoints until the backup service's key takes over, and endorses that key (spec 070). **Back it up separately from your data.** Without it, no file can be read and users must set up their authenticator app again. To replace it, see [backup and restore](backup-restore.md#replace-it).

**Keep the key apart from the data on a real installation.** The key in the data directory is convenient for a first try, but then every copy of that directory, such as a disk snapshot or a copied volume, carries the key that opens it, and encryption at rest protects nothing in that copy. With the packages, the LXC script or Kubernetes, set `KENWERK_MASTER_KEY_FILE` before the first start to a file on another disk, mount or secret store, readable only by the user Kenwerk runs as; an installation that already started moves the file there with the server stopped, then sets the variable. In Compose the backup service reads the key from the data volume, so leave it there, and leave that volume out of any snapshot or copy that does not also get the care a key needs. A backup service that should read the key elsewhere takes `KENWERK_MASTER_KEY_FILE` too, as the path where that file is mounted in its own container; it takes the keys of a replacement, `.next` and `.previous`, from beside it. The backup service's own backups keep the key apart already: they hold it only encrypted with the backup key, in `master.key.gpg`.

With more than one node (`KENWERK_ROLE=api` or `worker`) set `KENWERK_MASTER_KEY_FILE` to the same key on every node. Kenwerk refuses to start without it. HA itself is phase 3: attachments are on local disk until the S3 store exists. [What high availability protects](what-ha-protects.md) says what more nodes do not protect against, and the [key management policy](../compliance/keys.md) lists every key and who holds it.

## Backups before an upgrade

Backups run from the first day: the backup service of `compose.yaml` makes one every 4 hours into `./backups`, encrypted with `backup-key/backup.key`, which `scripts/setup-secrets.sh` made. **Copy `./backups` off this machine, and keep a copy of the key in a password safe** ([backup and restore](backup-restore.md)). Check once a week that the newest backup restores, with `scripts/restore-check.sh`. **An upgrade waits when no backup was noted in the last 24 hours** (ADR-040), so a forgotten backup never meets a failed migration; the browser then shows why and how to go on. `KENWERK_UPGRADE_BACKUP_MAX_AGE` changes the age, such as `48h`. A new installation is never asked for a backup. See [upgrade.md](upgrade.md).

## Helpers and what they may reach

Every optional service of `compose.yaml` keeps the same rules (SEC-501, SEC-507, spec 115):

- it is on a network of its own, which has no way out and which only the app shares, so it reaches neither the database, nor the internet, nor another helper;
- it publishes no port and mounts no volume;
- it runs read-only, with scratch folders of a fixed size in memory;
- it holds no capability and cannot gain one, and does not run as root;
- it has a limit on memory, on processes and on CPU.

`bash scripts/deploy-check.sh compose` starts them under a project of its own and proves each rule from inside the running containers. The virus scanner of spec 111 keeps all of them but two named exceptions, each proved by the check: `clamav-update` reaches the internet, to fetch the signatures, and is the only one that does; and the two scanner services share the volume `clamav` of the signatures, which `clamav-update` writes and `clamd` reads and cannot write. Both run as the user `clamav` (100:101) with a read-only root. What each one gets:

| Helper | Profile | Reaches | Sees | Limits | Notes |
|---|---|---|---|---|---|
| `pdf` (Gotenberg, export half) | `pdf` | Nothing; only the app reaches it | The HTML of an export | 2 GiB, 512 processes, 2 CPUs | Set `KENWERK_PDF_URL=http://pdf:3000` and a long `KENWERK_PDF_PASSWORD` in `.env`: the helper then answers only the app. It refuses office files |
| `office` (Gotenberg, office half) | `office` | Nothing; only the app reaches it | Office files a reader opens as a preview | 1 GiB, 256 processes, 1 CPU | Set `KENWERK_OFFICE_URL=http://office:3000` and a long `KENWERK_OFFICE_PASSWORD`, another than the PDF helper's. It refuses HTML |
| `collab` | `collab` | The app, to check each connection | The shared draft of a page for people who may edit it | 512 MiB, 128 processes, 1 CPU | Needs `KENWERK_COLLAB_TOKEN` on both sides |
| Collabora, draw.io | none | What you set up | Office files or drawings a person opens | What you set | See below |
| `clamd` (ClamAV) | `scanner` | Nothing; only the app reaches it | Every new file, while the part Virus scanner is on | 4 GiB (its scratch folder `/tmp`, 1 GiB, counts against it), 128 processes, 2 CPUs; `clamav-update` 2 GiB, 64 processes, 1 CPU | Set `KENWERK_VIRUS_SCANNER_URL=clamd://clamd:3310`. Its signatures come from `clamav-update`, which reaches only the internet and the volume they share, never the app. See [virus-scanner.md](virus-scanner.md) |

**Scratch folders count as memory.** What a helper writes there counts against its memory limit, so the limit binds first. The office helper's 1 GiB holds a file of the default upload limit, 100 MiB, with room to spare; if you raise the upload limit far past that, raise `mem_limit` of `office` too, or a very large file stops the helper and stays a download.

**Why two halves.** Office files come from anyone who may upload; exports hold pages of others. The two never share a container, so a file that takes over LibreOffice never sees an export (SEC-513). Both halves are the same image, `deploy/pdf`, started as `KENWERK_HELPER_ROLE=export` or `office`. Each fetches no address, runs no script in pages and no macro in files, and keeps nothing on disk. With neither `KENWERK_OFFICE_URL` nor `KENWERK_COLLABORA_URL` set, office files stay a download. Setting both refuses the start: one installation has one program for office files.

**Collabora instead of the office helper.** Kenwerk sends office files to Collabora's `/cool/convert-to/pdf`, which takes no password: Collabora answers the addresses its own settings allow, so its network is the gate. The free CODE image is meant for testing; for production use Collabora's supported image under its own terms. Run it on a network that only the app shares, as the helpers above (a service without `networks:` would join the default network, which the app trusts to name a client's address), and give it these settings in `extra_params`:

```sh
--o:ssl.enable=false --o:ssl.termination=false --o:admin_console.enable=false
--o:fetch_update_check=0 --o:storage.wopi[@allow]=false --o:security.enable_macros_execution=false
--o:per_document.limit_convert_secs=60 --o:per_document.limit_load_secs=60
--o:home_mode.enable=true --o:mount_jail_tree=false
```

It then runs read-only, with `--cap-drop ALL` and `no-new-privileges`, when `/tmp`, `/opt/cool/child-roots` (with `exec`) and `/opt/cool/cache` are scratch folders owned by its user, 1001. CI tries the CODE image this way on every change.

**draw.io.** The browser loads the editor, not the server, so it is not a helper of `compose.yaml`. A drawing can name an image on any address, and the editor fetches it when someone opens the drawing, which tells that address who looked. Kenwerk asks for no plugins, but only the editor's own policy can stop such a fetch: run `jgraph/drawio` with `--env-file deploy/drawing/drawio.env`, whose policy allows only the editor's own origin. Leave its root writable: the image writes the policy into a file at its start, and silently drops it when it cannot.

**Keeping the helpers current.** The `pdf` and `office` helpers read what people write and upload, so they should carry the newest security updates. `docker compose --profile pdf --profile office up -d` builds their image from `deploy/pdf` once: Gotenberg, pinned by digest, with Debian's security updates of the day it was built. To take newer ones, build it again without the cache, every week or when a release asks for it:

```sh
docker compose --profile pdf --profile office build --pull --no-cache pdf office && docker compose --profile pdf --profile office up -d pdf office
```

Or use the image the project builds the same way at every release and every Monday, scanned and signed (a weekly build is tagged with its date, such as `2026-11-30`, and `current` is the newest): set `KENWERK_PDF_IMAGE` in `.env` to `ghcr.io/dr1ns0menop/kenwerk-pdf:<tag>@sha256:<digest>`, and check it first:

```sh
cosign verify ghcr.io/dr1ns0menop/kenwerk-pdf:<tag> \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  --certificate-identity-regexp '^https://github.com/Dr1nS0menOp/Kenwerk/.github/workflows/pdf-image.yml@refs/(heads/main|tags/v[0-9.]+)$'
```

A release build is tagged with the release, a build between releases with its date, such as `2026-11-30`, and `current` is always the newest.

**Setting a helper in the administration.** A system administrator sets the PDF helper with its password, the office service and the drawing service under Administration, Instance, General, each with a code from the authenticator app; every node uses a change within 5 seconds, without a restart. The office service names its program: Kenwerk's office helper, with its own password, or Collabora, which takes none. Each password is stored encrypted with `master.key` and never shown again. A helper set there is reached only on a public address over https, unless `KENWERK_OUTWARD_ALLOW_PRIVATE=true`; the Compose helpers above live on a private network, so keep `KENWERK_PDF_URL` and `KENWERK_OFFICE_URL` in `.env` for them. A helper whose `KENWERK_PDF_URL`, `KENWERK_OFFICE_URL`, `KENWERK_COLLABORA_URL` or `KENWERK_DRAWING_URL` is set shows read-only there (specs 101 and 115).

**The app itself** needs to reach only PostgreSQL, the mail server, the identity provider, and the addresses an administrator allowed under Outgoing calls, which include the domains of link previews (public addresses over https, on port 443). A firewall rule that allows only those, and nothing else on the way out, stops a mistake from becoming a leak (SEC-433).

## Health

- `/livez`: the process is alive
- `/readyz`: ready for traffic (database, migrations, queue, storage)
- Admin console, System health: nodes, versions, queues, failed jobs

## Passwords

New passwords need 15 characters, and are checked against about 5 million leaked passwords that ship with Kenwerk. To refuse more, set `KENWERK_PASSWORD_BLOCKLIST_FILE` to a text file with one password per line. It works on top of the built-in list, and Kenwerk reads it at startup. Existing passwords stay valid.

Guessing is slowed in three layers:

| Limit | Counts | Kept |
|---|---|---|
| 50 tries per address in 15 minutes | Every login from one address | In memory per node, and the failures in the database, across restarts and nodes |
| 10 tries per account and address in 15 minutes, and 100 per account from all addresses | Logins on one account | In memory per node, and the failures in the database, across restarts and nodes |
| 100 wrong passwords in a row stop password login for the account | Only a wrong password on a live account, at login or where a session asks for the password again | In the database, across restarts and nodes |

The first two end by themselves after 15 minutes. The third does not: the person gets a mail, and password login for that account answers as if the password were wrong, until the person chooses a new password through "Forgot your password?", or an administrator presses **Allow password login again** in Administration, Users. A passkey and single sign-on keep working, so someone who guesses on purpose cannot keep a person out of their account. The right password ends a run of wrong ones. One address can make at most 10 wrong guesses on an account in 15 minutes, so the stop needs many addresses or many hours.

## Audit retention

The console stores how many days audit rows stay: a year by default, and longer only with a stated reason. The application cannot delete them. To remove older rows, an operator runs `kenwerk audit prune` with `KENWERK_MIGRATE_DATABASE_URL` set to the owner of the tables; in Compose that is the backup service, so `docker compose exec backup kenwerk audit prune`. It verifies the chain, leaves an anchor signed with the instance key, and removes the rows. Verification then starts at the anchor.

## A copy of the audit log outside the database

Every five minutes, when something happened, a worker signs the head of the audit chain. It also writes that checkpoint to the application log, as a line with `"msg":"audit checkpoint"` and `"witness":"audit-checkpoint-2"`. The line holds a position, two hashes, the algorithm, the signature and the public key, and no personal data. It is written at every log level. Since spec 112 the signature is SLH-DSA, so a line is about 40 KB: **your log pipeline must pass lines of at least 64 KB.** Docker's `json-file` driver splits lines at 16 KB, and `docker logs` joins them again; a collector that reads the files must join them too. Lines of the older format, `audit-checkpoint-1`, are still read.

Someone who owns the database can remove the newest rows of the audit log together with their checkpoints, and the chain then still checks out on its own. The copies in the log show it. So send the application log to a place the database owner cannot change, such as a SIEM or a log server, and keep it as long as the audit log. To compare:

```sh
kenwerk audit verify --witness /path/to/application.log
```

It reads every witness line, also with a prefix from the container runtime, checks each signature, and names the first checkpoint the chain no longer matches. `-` reads the log from standard input, for example `docker compose logs --no-log-prefix kenwerk | kenwerk audit verify --witness -`. Checkpoints older than the last prune are skipped. A log without any checkpoint is refused, because that is the wrong file or a collector that kept nothing. At most the last five minutes of events have no copy yet.

Add `--report` to record the result for the console (spec 075): Administration, Audit log, Signatures then shows when the chain was last compared and what was found, and System health warns when the comparison did not match, or when none was reported for eight days after the first. Run it where the log is kept, from a timer, for example daily: `kenwerk audit verify --witness /path/to/application.log --report`. The console never reads the log itself. The comparison uses the application role's database address, as the command does; the report is recorded with the address of the owner of the tables, `KENWERK_MIGRATE_DATABASE_URL`, or the one address of an install that has only one (spec 077). In Compose the backup service holds that address, so the timer runs the command there: `docker compose logs --no-log-prefix backup | docker compose run --rm -T --entrypoint kenwerk backup audit verify --witness - --report`, or with the copy your log server kept piped in. The server refuses `--report`, because it has only the application role. The page shows only reports the owner of the tables recorded; the comparison where the log is kept, and its exit code, remain the proof.

**Who signs** (spec 070). In Compose, the backup service signs the checkpoints with a key derived from the backup key, and writes the witness lines to its own log: compare with `docker compose logs --no-log-prefix backup | kenwerk audit verify --witness -`, and send that log to the log server too. The first time it runs, it records `audit.checkpoint_key_changed` at a position of the chain, endorsed by the key derived from `master.key`; checkpoints before that position keep that older key, and the server stops signing by itself. The server needs only public keys to verify. Without the backup service, or without its key, the server signs as before.

What this holds against: the server's process and its database role cannot sign a checkpoint that verifies after that position, nor add a key. Someone with the owner of the tables but neither key cannot either. Whoever holds both `master.key` and the owner of the tables can endorse a key of their own and sign new checkpoints, but cannot change the lines the log server already has.

## After restoring a backup

Anonymising does not reach backups. After a restore, anonymise the same people again.

## New releases

Kenwerk never calls home. Follow the release feed of the project to hear about updates. The console warns when the release that runs is more than 60 days old, from the date of its commit. From 1.0, only the newest release line is supported, and an installation up to six months old upgrades to the newest release in one step ([SECURITY.md](../../SECURITY.md)).

## Editing together

Editing together is optional. Without it, every page keeps private drafts. With it, each page has one shared draft, which everyone who can edit the page sees while it is typed.

1. Choose a long random token, and set it as `KENWERK_COLLAB_TOKEN` for both containers.
2. Set `KENWERK_COLLAB_URL=http://collab:1234` for Kenwerk.
3. Start it with `docker compose --profile collab up -d`.

Kenwerk passes `/collab` on to the service, so your reverse proxy must allow WebSocket upgrades on that path. The service needs Node.js security updates from then on. One service node serves an instance: more than one needs sticky routing by page, which is not built yet.

## Watching it

- `/livez` says the process runs. `/readyz` says this node may get traffic: it checks the database, migrations and storage. A node with role `worker` or `all` also needs the queue. A node with role `api` does not, because events wait in the database, so people can go on working through a queue outage.
- `/metrics` gives numbers for Prometheus: requests by method and class of status, how long they took, the database pool, what waits in the outbox, jobs and mail, and how far the migrations of an upgrade are ([upgrade.md](upgrade.md)). It is off until you set `KENWERK_METRICS_TOKEN` to a long random token, or a system administrator sets one under Administration, Instance, General, where **Make a token** makes one to copy before saving (spec 101). Prometheus sends it as `authorization: { credentials_file: ... }`. Numbers about the queues are for the whole instance, so scrape one node for those. Request numbers are per node.
- Logs are JSON with a `request_id`. A proxy that sends a W3C `traceparent` header also gets its `trace_id` in the log line, so one request can be followed through both. The messages an operator may build on are listed in [monitoring.md](monitoring.md#log-events).
- Traces: set `KENWERK_TRACING=true` and `OTEL_EXPORTER_OTLP_ENDPOINT` to your OpenTelemetry collector (OTLP over HTTP, such as `http://collector:4318`). One new trace in ten is kept (`KENWERK_TRACING_SAMPLE`), and spans hold route patterns, table names and kinds of work, never content. Off by default; see [monitoring.md](monitoring.md#traces).
- The pool of people's requests opens at most 20 database connections per node. Add `pool_max_conns` to the database address to change that, and keep the total of all nodes below `max_connections`. Background work has pools of its own, so it never takes a connection a request needs (spec 122): `kenwerk-order` (2, the sequencer and the audit sealer), `kenwerk-events` (6, the consumers of events) and `kenwerk-work` (11, jobs, imports, releases, mail and periodic tasks). Set their sizes with `KENWERK_DB_POOL_ORDER`, `KENWERK_DB_POOL_EVENTS` and `KENWERK_DB_POOL_WORK`; each must be at least 1. Each node also opens up to 2 connections for `/readyz`, named `kenwerk-readiness`, up to 2 for the renewals of leases, the heartbeats of jobs and the heartbeat of the node, named `kenwerk-renewals`, and up to 2 where copies of pages remember the files they store, named `kenwerk-file-copies`, so count 45 a node with the defaults. A node that runs the worker adds one, `kenwerk-listen`, while events run through PostgreSQL. Not counted: the pool of the owner of the tables, which the worker opens only while it migrates, when `KENWERK_MIGRATE_DATABASE_URL` is set. Every pool but that of requests opens only when needed.

## Kubernetes

`deploy/helm/kenwerk` is a chart for an existing PostgreSQL. It holds no secret values: make a Secret with the keys listed in `values.yaml`, then:

```sh
helm install wiki deploy/helm/kenwerk --set publicUrl=https://wiki.example.com
```

Each release also publishes it as `oci://ghcr.io/dr1ns0menop/charts/kenwerk`, and `deploy/terraform/modules/kenwerk` installs it with OpenTofu or Terraform and generates the Secret. With a managed database, `databaseInit.enabled=true` makes the application role first. See [deploy-kubernetes.md](deploy-kubernetes.md), and for clouds [Azure](deploy-azure.md), [AWS](deploy-aws.md) and [Google Cloud](deploy-google-cloud.md).

Every mode runs the worker of spec 120 in a container `backup`: it alone holds the owner of the tables and the backup key, migrates, signs the audit checkpoints and backs up into a volume of its own ([deploy-kubernetes.md](deploy-kubernetes.md#backups-and-upgrades)). `mode: single` is one pod with the embedded queue and the worker beside the server. `mode: split` gives API and worker pods and a Deployment `<release>-backup`, and needs an external NATS, an odd number of servers with three replicas per stream, and a volume all pods can write to, because files stay on a volume until an S3 store exists.

The chart has been checked with `helm lint` and `helm template`, not yet on a cluster. PostgreSQL scales up, not out, and reads stay on the primary, because a person who was just restricted must not read from a stale copy. If you use PgBouncer in transaction mode, it must be 1.21 or newer, and migrations must use a direct connection to PostgreSQL, or a pooler in session mode, never PgBouncer in transaction mode: they hold a session lock for the whole run, and so does the check for a backup before an upgrade, which runs on that same connection (the URL `KENWERK_MIGRATE_DATABASE_URL` names, or `KENWERK_DATABASE_URL` without it). Put a limit per address in your proxy: the limits inside Kenwerk count per node.

## How large the database must be

For about 5,000 people, give PostgreSQL at least **2.5 CPUs**. With 1.5 CPUs, search had to turn away up to 3 percent of searches as busy at that size, and became slow (ADR-037, `docs/operations/limits.md`). This was measured on one machine with 50,000 pages, not on a real server. Below a few hundred people, 1 CPU is enough. When search starts to slow other work, add a PostgreSQL standby for search before anything else. CPU is what runs out first: on a test server with 8 cores for PostgreSQL, it was CPU, not memory or the disk ([the stress test](../reports/2026-11-10-stress-test.md)).

**Give PostgreSQL memory settings for its machine.** Its defaults suit a very small machine, with 128 MB of shared buffers whatever the machine has. Set them in `postgresql.conf`, or as `command:` flags of the `postgres` service in a `compose.override.yaml` (`scripts/stress/compose.stress.yaml` is an example). Common starting points, from PostgreSQL's own guidance, for a machine that runs PostgreSQL and little else:

| Memory for PostgreSQL | `shared_buffers` | `effective_cache_size` | `work_mem` |
|---|---|---|---|
| 2 GB | 512MB | 1536MB | 8MB |
| 8 GB | 2GB | 6GB | 16MB |
| 32 GB | 8GB | 24GB | 32MB |

`shared_buffers` is about a quarter of the memory and `effective_cache_size` about three quarters. `work_mem` counts for each sort of each query, so keep it modest: the pool holds up to 20 connections a node. Keep `max_connections` above the pools of all nodes together, with room for backups and you.

**To see which queries cost the most**, turn on `pg_stat_statements`: set `shared_preload_libraries = 'pg_stat_statements'`, restart PostgreSQL, and then run `CREATE EXTENSION pg_stat_statements;` once, as the owner of the database. The setting alone loads the module, but the view only exists after `CREATE EXTENSION`. `SELECT calls, mean_exec_time, left(query, 80) FROM pg_stat_statements ORDER BY total_exec_time DESC LIMIT 10;` then lists the heaviest.

**Writes go at the pace of the disk's sync.** Every change that is audited takes the audit chain's lock in turn, and holds it until its commit is on disk (ADR-013). A disk that syncs 160 times a second therefore allows about 160 audited changes a second, however many CPUs there are. Put PostgreSQL on an SSD, or behind a controller with a battery-backed write cache, and leave `synchronous_commit` and `fsync` on.

## Load test

[Known limits](limits.md) says what was measured, and what gives way first.

`scripts/load/reading.js` is a [k6](https://k6.io) script with the pattern of a real reader, including the polling. Its header says how to run it. Run it against a copy, not against your live instance.
