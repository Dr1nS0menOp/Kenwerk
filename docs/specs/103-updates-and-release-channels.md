# 103: Updates: release channels, a signed feed, and upgrades the administrator chooses

Status: study and plan, 2026-11-28 (wave UP2). Nothing is built. Build waves UP3 to UP7 below.
Phase: before 1.0. The product owner asked for this page on 2026-11-28 and wants it before 1.0 ([promises.md](../promises.md), section 8).

Spec 102 is taken by the tokens plan on branch `wave-tk1`, so this spec is 103.

## Problem

An administrator today learns of a new release only by watching the repository. The console warns when the build is more than 60 days old (spec 051), but it cannot say what is newer, whether a newer release fixes something serious, or what the installation should do. Upgrading takes a command on the host, which is right for safety but leaves a small team unsure whether it should act, and how fast.

The product owner wants, under Administration, Instance:

- an **Updates** page where the administrator chooses a channel:
  - **stable**, with an option to install stable releases automatically;
  - **experimental**, with a clear warning that it can break things;
  - **security**, which installs only security releases;
- how far the installation is behind on each of those channels;
- under security, a list that opens to show the components that lag, with their CVE score where one exists, and an urgency to update when the vulnerabilities are serious.

On the same day the product owner rejected the idea of Compose pulling the newest image by itself on `docker compose up -d`, because "then things can break". This spec keeps that line: **an upgrade only happens because an administrator chose it, either now or by a rule they set; Kenwerk checks every condition before it starts; and nothing breaks silently.** Whatever fails is rolled back and said, in the console, in the log and in the audit log.

## Principles

These bind every section below and every build wave.

1. **Deliberate.** Nothing installs unless an administrator pressed Install now or switched on automatic installs for a channel. Automatic installs are off by default.
2. **The server holds no new rights.** The application container gets no Docker socket, no root, no write access to its own image or configuration, as blueprint 11 (CSL-1000, CSL-1001, CSL-1004) requires. Whatever replaces containers runs outside it and accepts only one kind of wish: "install release X, which the signed feed names".
3. **Signed data can travel through untrusted hands.** The feed and each release's manifest are signed by this repository's workflows. Every party that acts on them (the server for display, the helper for an install) verifies the signature itself, so it does not matter who carried the file: the network, the database, a USB stick.
4. **Nothing calls home by default** (SEC-900, spec 048 D8). Checking the feed over the network is a switch the administrator turns on, with a plain sentence about what it sends. An installation without internet gets the same page from a feed file an administrator uploads.
5. **Fail safe, never silently.** A feed that does not verify, is stale, or goes backwards is refused and shown. An upgrade whose health check fails is rolled back. A rollback that fails stops and asks for a person, with the backup it took first.
6. **The existing machinery stays the only way to upgrade.** Expand migrations at start, contract migrations after the grace, the backup check of ADR-040 and ADR-042, the checks before migrating of spec 054, the backup service as the only owner of the tables (spec 070). The helper only does in order what an operator would type.

## What exists today

Read from main at 3de746e on 2026-11-28.

| Part | Where | What it gives this spec |
|---|---|---|
| Upgrade machinery | `docs/operations/upgrade.md`, `internal/db`, `kenwerk migrate`, `kenwerk worker migrate` | Expand at start, contract after `KENWERK_CONTRACT_GRACE` (a day); a release older than a contract migration refuses to start; checks before migrating (PostgreSQL 16, 512 MiB free, queue, a backup within 24 hours); the marker `system.upgrade_started`; rollback to the previous release while no contract migration has run |
| The upgrade CI job | `scripts/upgrade-test.sh`, `scripts/upgrade-check.sh`, job `upgrade` | Release N and N+1 side by side, writing and reading each other's data, then a rollback. Runs on every change |
| The backup service | `compose.yaml` service `backup`, `deploy/backup/backup-service.sh` | The only process with the owner of the tables; migrates a new release every round; makes and notes backups; carries out a restore only with a code it writes to its own log (specs 054, 059, 070, 076). It asks the server each minute what to do (`kenwerk backup next`) |
| The console's upgrade page | Administration, Overview, Upgrades (`GET /api/v1/admin/upgrades`, `admin:system`) | Nodes, their release, waiting migrations, the marker. It only shows: "the upgrade itself stays the command of your platform" |
| The old-release warning | spec 051, `internal/version.BuildDate` | The console warns when the build date is more than 60 days old, without asking any server |
| Release pipeline | `.github/workflows/release.yml`, `.goreleaser.yaml`, spec 057 | On a tag `vX.Y.Z` on main: archives, `.deb`, `.rpm`, `checksums.txt` signed keylessly with cosign, SBOMs in SPDX and CycloneDX, SLSA provenance, images `kenwerk`, `kenwerk-backup`, `kenwerk-collab` on ghcr.io signed by digest, the Helm chart as an OCI artifact. The tag pattern excludes pre-releases today |
| The PDF helper image | `.github/workflows/pdf-image.yml` | Signed `kenwerk-pdf` image on the same tag |
| Dependency inventory | `docs/dependency-inventory.md`, `scripts/dependency-inventory.mjs` | Every dependency with licence, criticality and Scorecard; lists no advisories: govulncheck and `npm audit` run on every change, Trivy on the images |
| Dependency rule | `docs/reports/2026-11-24-dependency-review.md` | The product owner's rule of 2026-11-23: security dependencies maintained, more than one maintainer, widely used, a Scorecard; reachable high vulnerabilities fixed within 7 days |
| Outbound calls | `internal/outward` | The one way out: public addresses only (checked at connect time), https on 443, no redirects, no proxy |
| Settings and guarded changes | spec 076, spec 101, `internal/settings` | Sections stored by key; a change that lets more through goes through `/confirmed`: a system administrator, a login within 10 minutes, a second factor |
| Session-only administration | spec 085, ADR-052 | Every change below `/api/v1/admin/` refuses a token |
| Scopes and MCP | `internal/httpapi/scopes.go`, spec 096 | One scope per route; changes need `admin:write`, which no token holds; the approval class runs a change only when the person approves it in Kenwerk |
| The security overview | spec 088 (SO1), `internal/hardening` | Steps whose state is worked out from facts, nothing asked outside |
| Promises | `docs/promises.md` | Only the newest line gets fixes; Critical within 7 days, High within 30; a jump of up to six months in one step; "nothing calls home: watch the repository's releases" |
| Cloud and Kubernetes | spec 099 | Azure (Bicep, `kenwerkVersion`), AWS (CloudFormation, `KenwerkVersion`), Terraform module (`chart_version`, `image_tag`), the Helm chart on ghcr.io |

### What this changes in earlier decisions

| Earlier line | What it said | What this spec proposes |
|---|---|---|
| CSL-1001 (blueprint 11.12) | Do not upgrade Kenwerk from the browser: the server would need the rights of the host, and a failed upgrade leaves no console to see it | Kept for the server: it still holds no such right. Revisited for an **optional helper on the host**, which the operator installs on purpose, and which reports to its own log and the audit log, so a failed upgrade is seen without the console (section 4). The limit is revisited by this decision, not quietly |
| CSL-1000 | Do not start, stop or restart containers | Kept for the server and the backup service. The host helper does it, for the Kenwerk services of one Compose project only |
| OPS-106 (blueprint 07.7) | An optional check of the public release feed, off by default; not built | Built by this spec, still off by default |
| Spec 048 D8 | Nothing phones home; the console warns from the build date | Kept as the default. The build-date warning stays for installations that never check |
| Spec 075, "What these waves do not cover" | No start, stop or upgrade of containers or packages | Kept for the console's worker; this spec adds the helper beside it |

## What others do

Read on 2026-11-28 from public documentation, for behaviour only. No code, text or design was taken.

| Product | Channels | How it learns of a release | Who installs | Source |
|---|---|---|---|---|
| Nextcloud | Stable, beta, daily, enterprise | The update notification app asks the project's server; can be disabled | A web updater for smaller installations; the command line is advised against web time limits | [Upgrade via built-in updater](https://docs.nextcloud.com/server/latest/admin_manual/maintenance/update.html) |
| GitLab | One line, with patch and security releases | Version check asks `version.gitlab.com` and shows green (current), orange (update available) or red (security fixes: update as soon as possible); can be switched off | The package manager or the chart, on the host | [Usage statistics, version check](https://docs.gitlab.com/administration/settings/usage_statistics/) |
| Gitea | One line | A cron task reads `https://dl.gitea.com/gitea/version.json` every 168 hours, **on by default** | The operator | [app.example.ini](https://github.com/go-gitea/gitea/blob/main/custom/conf/app.example.ini) |
| Discourse | Release channels with security fixes for two cycles | Its upgrade page | Its web upgrader, in its own container setup | [Release channels](https://meta.discourse.org/t/understanding-discourse-release-channels/264400) |
| Podman | None | `podman auto-update` compares the registry's digest with the local one | systemd restarts the unit, and **rolls back to the previous image** when the restart fails | [podman-auto-update](https://docs.podman.io/en/latest/markdown/podman-auto-update.1.html) |

What Kenwerk keeps from this: a coloured status of three levels as GitLab shows (here in words as well as colour), a check that can be switched off, a rollback when the new version does not come up. What it does differently: the check is **off** by default, unlike Gitea and GitLab; the feed is signed and verified, which none of these documents say for their version files; the web process never installs anything itself, unlike Nextcloud's web updater and Discourse.

## 1. Release channels and what a release is

### 1.1 Kinds of release

| Kind | Tag | When | What it may hold |
|---|---|---|---|
| **Feature release** | `vX.Y.0` | About monthly from 1.0 (promises, section 6) | Anything, with an Upgrade impact line per change |
| **Patch release** | `vX.Y.Z`, Z > 0 | When a bug needs it | Fixes only, no new feature, no contract migration |
| **Security release** | `vX.Y.Z`, Z > 0 | Within the aims of promises section 4: Critical in 7 days, High in 30 | **Only security fixes**, and the smallest change each fix needs. No feature, no other fix, no contract migration, no new setting that must be set |
| **Release candidate** | `vX.Y.0-rc.N` | Before a feature release, when the maintainer wants it tried | What the coming feature release will hold |

A **major version** is a change of X (from 1.0). Before 1.0, a change of Y in `v0.Y.Z` counts as major for every rule below, because semantic versioning allows anything to change then.

The kind is not guessed from the number: a patch release that also holds a security fix is a patch release. The kind is written in `CHANGELOG.md`, in the section of the version, on its own line `Release kind: feature | patch | security | candidate`. The release workflow refuses a tag whose section has no such line, a `security` release with an entry outside its `Security` part, and a `security` or `patch` release that adds a contract migration (the migration files carry `-- phase: contract`).

### 1.2 Channels

A channel is what the installation follows. It decides what the page offers and what an automatic install may take.

| Channel | Offers | May install automatically | Warning |
|---|---|---|---|
| **Stable** (default) | Feature, patch and security releases | Yes, when switched on: patch and security releases of the installed line, and feature releases of the same major version, within the rules of section 4.5 | None |
| **Security only** | Security releases of the installed line. Feature and patch releases are shown as available, but only as information | Yes, when switched on: security releases of the installed line | When the installed line is no longer supported (only the newest line gets fixes, promises section 4), the page says so: "This line gets no more security fixes. Install the newest release to keep receiving them." The next feature release is then offered as the way to get fixes, never installed automatically |
| **Experimental** | Release candidates and everything stable offers | **Never.** Only Install now | "Release candidates are for trying what comes next. They can break things, and are not covered by the upgrade promise until their final release. Use them on a test installation, or with a backup you have restored before." The choice asks for confirmation, naming the risk on its button |

**Leaving experimental never goes back.** An installation on `v1.5.0-rc.2` that switches to stable stays there until a stable release newer than it exists (`v1.5.0`), because Kenwerk never installs an older release (section 9, downgrade). The page says so in the switch's confirmation.

**Nightly builds from main are not a channel** (D3). Every push to main is upgrade-tested already, but a nightly channel would need a signed release, images and a feed entry every day, would let any merged change reach a live installation within hours, and the upgrade promise does not cover such builds. Release candidates give the same early look with a person deciding when.

### 1.3 Changes to the release workflow

- The tag pattern gains release candidates: `v[0-9]+.[0-9]+.[0-9]+-rc.[0-9]+`. GoReleaser's `prerelease: auto` already marks them as pre-releases. The images of a candidate are tagged with its version only, never `latest`.
- The release workflow writes **the release manifest** `kenwerk-release.json` (section 2.2), after every image and the chart are pushed, because only then are the digests known. It signs it keylessly with `cosign sign-blob --bundle`, as it signs `checksums.txt`, and attaches both to the draft release.
- The release checklist (`docs/operations/release.md`) gains: run the upgrade test from the last release candidate to the final release; set the Release kind line; for a security release, check that its advisories are drafted with their CVE and score.

## 2. The feed

### 2.1 Two documents, two signers

| Document | Made by | When | Signed as | Holds |
|---|---|---|---|---|
| **Release manifest** `kenwerk-release.json` | `release.yml` | Once, on the tag | `https://github.com/<owner>/Kenwerk/.github/workflows/release.yml@refs/tags/<version>` | What exactly this release is: version, kind, commit, every image and chart digest, package checksums, migrations, the oldest release that may jump to it, whether an operator must act first |
| **Feed** `feed.json` | a new workflow `update-feed.yml` | On every published release, and daily | `https://github.com/<owner>/Kenwerk/.github/workflows/update-feed.yml@refs/heads/main` | Every published release with the digest of its manifest, every known advisory that affects a supported release, and when the feed expires |

Why two: an install acts on digests, and those come only from a manifest signed by the release workflow on a tag. The daily feed adds what was learned after a release (a new CVE in a dependency) without being able to change what a release is. Someone who could change `update-feed.yml` alone could hide or show releases and advisories, but could not make the helper install anything that `release.yml` did not build (TUF calls this the mix-and-match and arbitrary installation attacks; see section 9).

### 2.2 The release manifest

```json
{
  "schema": 1,
  "product": "kenwerk",
  "version": "v1.4.1",
  "kind": "security",
  "commit": "9f1c…",
  "published_at": "2027-03-02T10:00:00Z",
  "line": "1.4",
  "images": {
    "kenwerk": "ghcr.io/dr1ns0menop/kenwerk@sha256:…",
    "kenwerk-backup": "ghcr.io/dr1ns0menop/kenwerk-backup@sha256:…",
    "kenwerk-collab": "ghcr.io/dr1ns0menop/kenwerk-collab@sha256:…",
    "kenwerk-pdf": "ghcr.io/dr1ns0menop/kenwerk-pdf@sha256:…"
  },
  "chart": { "ref": "oci://ghcr.io/dr1ns0menop/charts/kenwerk", "version": "1.4.1", "digest": "sha256:…" },
  "files": { "checksums.txt": "sha256:…" },
  "migrations": { "highest": "0095_example", "contract": [] },
  "min_upgrade_from": "v1.0.0",
  "operator_action": false,
  "security_fixes": ["KENWERK-2027-0002", "GO-2027-0123"],
  "notes_url": "https://github.com/Dr1nS0menOp/Kenwerk/releases/tag/v1.4.1"
}
```

- `min_upgrade_from` is the oldest release that may jump to this one in one step: six months before, as `version-skew.md` and promises section 3 allow.
- `operator_action` is true when the notes have an Upgrade impact line in bold, which `release.md` reserves for what an operator must do before updating.
- `migrations.contract` lists the contract migrations this release brings, by name.
- Packages are covered by `checksums.txt`, whose digest is here, so one hash reaches every archive, `.deb` and `.rpm`.

### 2.3 The feed

```json
{
  "schema": 1,
  "product": "kenwerk",
  "serial": 418,
  "generated_at": "2027-03-04T03:10:00Z",
  "expires_at": "2027-03-12T03:10:00Z",
  "newest_supported_line": "1.4",
  "releases": [
    {
      "version": "v1.4.1", "kind": "security", "line": "1.4",
      "published_at": "2027-03-02T10:00:00Z",
      "manifest": { "url": "https://github.com/Dr1nS0menOp/Kenwerk/releases/download/v1.4.1/kenwerk-release.json", "sha256": "…" },
      "contract_migrations": false, "operator_action": false, "min_upgrade_from": "v1.0.0",
      "withdrawn": null
    }
  ],
  "advisories": [
    {
      "id": "GO-2027-0123",
      "aliases": ["CVE-2027-12345", "GHSA-xxxx-xxxx-xxxx"],
      "summary": "A crafted HTTP/2 stream exhausts memory",
      "component": { "kind": "go-module", "name": "golang.org/x/net", "fixed_version": "v0.64.0" },
      "severity": { "cvss": "3.1", "vector": "CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:N/I:N/A:H", "score": 7.5, "rating": "high", "source": "GHSA" },
      "known_exploited": false,
      "affects": [ { "version": "v1.4.0", "reach": "called" }, { "version": "v1.3.2", "reach": "called" } ],
      "fixed_in": "v1.4.1",
      "workaround": null
    }
  ]
}
```

- `serial` grows by one with every publication. An installation never accepts a feed whose serial is lower than, or equal to with different content, the one it holds.
- `expires_at` is eight days after `generated_at`. The workflow runs daily, so a feed older than its expiry means the feed has stopped, or someone is holding an old one back.
- `withdrawn` is `{"reason": "…", "at": "…"}` for a release that must not be installed any more (a broken release). A withdrawn release is never offered, and an installation that runs it sees why and what to install instead.
- `advisories` holds every advisory that affects a release published in the last six months (the window of a one-step jump), so an installation running any such release finds its own lines. Older releases see "This release is older than the feed covers".
- `reach` is one of `called` (govulncheck found a call path to the vulnerable symbol), `imported` (the package is in the binary, no call path found), `required` (the module is in the build list, its vulnerable package is not compiled in), `unknown` (not analysable: npm packages, operating system packages of an image).
- `kind` of a component: `go-module`, `go-stdlib`, `npm-web` (in the browser bundle), `npm-collab` (in the service for editing together), `image-os` (a package of a base image), `kenwerk` (Kenwerk's own code, from its own security advisories).

Bounds the installation enforces before it parses: at most 2 MiB, at most 500 releases, at most 2,000 advisories, every string at most 2,000 characters. A larger feed is refused as a whole.

### 2.4 How the feed is made

`update-feed.yml` runs on the `release: published` event and once a day. Its job has `permissions: {}` at the top and only `contents: read`, `id-token: write` and `pages: write` (with `pages` deployment) for itself. Every action is pinned by commit SHA, as today.

1. It lists the published releases through the GitHub API, downloads each manifest and its bundle, and verifies them with `cosign verify-blob` against the identity of `release.yml` on that release's own tag. A manifest that does not verify stops the run: the old feed stays until it expires.
2. For each release published in the last six months, it checks out the tag and runs:
   - `govulncheck -format json ./...` in source mode, which reports findings with their call paths, so `reach` is exact for Go code (section 3);
   - an OSV scan of `web/package-lock.json` and `collab/package-lock.json` at the tag, production dependencies only;
   - Grype on the image SBOMs attached to the release, for operating system packages of the images (the dependency review of 2026-11-24 already recommends Anchore's scanner over `trivy-action`).
3. It merges the findings by OSV id and aliases. It takes the CVSS vector and **score as the source published them** (the GitHub advisory, NVD, or the ecosystem's database), never computing one itself. The Go database carries no severity of its own, so a Go finding takes its score from an alias. A finding with no published score gets `score: null` and is shown as "No score published".
4. It adds Kenwerk's own published security advisories of the repository (never a draft).
5. It marks `known_exploited` from CISA's Known Exploited Vulnerabilities catalogue, which is published as JSON.
6. It writes `feed.json`, signs it keylessly (`cosign sign-blob --bundle feed.json.sigstore.json`), and publishes both to GitHub Pages.

The merging is a small Go program in the repository (`cmd/kenwerk-feed`, built only in CI), with tests on recorded scanner output, so the rules of this section are code that is reviewed, not a script that drifts.

### 2.5 Where it lives

| Option | For | Against | Verdict |
|---|---|---|---|
| **GitHub Pages of the repository** | Free for a public repository; answers 200 with no redirect, so `internal/outward` needs no change; a fixed address; 100 GB a month is far beyond a daily fetch of a small file | Pages must be switched on once by the owner; GitHub sees the address of every installation that checks | **Chosen** (D5) for `feed.json` and its bundle |
| GitHub Releases assets | Already there; permanent per release | `releases/latest/download` skips pre-releases and answers with a redirect to another host, which `outward` refuses on purpose | **Chosen** for the manifests, which the server never fetches for display; the helper never fetches at all (section 4.3). The feed names each manifest's address and digest |
| An OCI artifact on ghcr.io | Beside the images | The registry needs a token dance even for public pulls, and blobs redirect | Rejected |
| The repository's own branch, served raw | No Pages | Any commit to that branch changes the served file; a workflow writing to main fights branch protection | Rejected |
| A server of our own | Full control | No budget, and a server to keep safe | Rejected |

The default address is built into the binary at link time: `https://dr1ns0menop.github.io/Kenwerk/updates/v1/feed.json` and `feed.json.sigstore.json`. `KENWERK_UPDATE_FEED_URL` may name a mirror, such as one inside an organisation's own network or an internal proxy cache; the signature still pins the repository's workflow, so a mirror can delay the feed (and the page then says it is stale) but cannot forge it.

### 2.6 How the installation verifies

Verification is one Go package, `internal/updates/verify`, used by the server and by the helper, with **sigstore-go** (the Sigstore project's Go library, Apache-2.0, stable by its own statement, and passing the Sigstore conformance suite). Hand-writing certificate chain, transparency log and timestamp checks is hand-rolling a protocol, which the coding standards and the product owner's dependency rule forbid.

1. **The trust root is embedded.** The build copies Sigstore's trusted root (`trusted_root.json`: the Fulcio certificate authorities, the Rekor and timestamp keys), which CI fetches and checks through Sigstore's TUF repository, into the binary. At run time nothing is fetched to verify: no TUF call, no Rekor call. Releases come monthly, so the embedded root is at most months old. If Sigstore ever rotates its roots past what an old binary knows, verification fails safe: the page says that this release cannot verify the feed, and that a manual upgrade fixes it.
2. **The bundle is verified** offline against that root: the certificate chains to Fulcio, the signature covers the exact bytes of the file, the transparency log entry is inside the bundle and signed by Rekor, and the signing time lies within the certificate's lifetime.
3. **The identity is pinned**, compiled in, never taken from the environment:
   - issuer `https://token.actions.githubusercontent.com`;
   - for the feed, the certificate's identity is exactly `https://github.com/Dr1nS0menOp/Kenwerk/.github/workflows/update-feed.yml@refs/heads/main`;
   - for a manifest, it is `https://github.com/Dr1nS0menOp/Kenwerk/.github/workflows/release.yml@refs/tags/<version>`, and the version in the certificate's Source Repository Ref extension (Fulcio OID 1.3.6.1.4.1.57264.1.14) must equal the manifest's `version`, so a manifest of one release cannot be passed off as another's;
   - the Runner Environment extension (OID .1.11) must be `github-hosted`.
   A fork that publishes its own releases sets its own repository at link time (`-X` in the `Makefile` and `.goreleaser.yaml`), as it sets the version.
4. **Then the content.** Only after the signature holds is the JSON parsed, with the bounds of section 2.3, unknown fields ignored and a `schema` other than 1 refused.
5. **Then the order.** The serial must be newer than the one held; `generated_at` must not be in the future by more than 10 minutes by the server's clock; `expires_at` must not be past. A feed that fails here is kept out and the reason shown.

**Rejected:** a long-lived Ed25519 key in a repository secret, verified with the standard library. It would bring no new module, but spec 048 D7 chose keyless signing so that no key can leak, and a stolen key signs anything, anywhere, forever. Kept as the fallback if the product owner refuses sigstore-go's module set (question 4).

## 3. What lags

### 3.1 What the installation knows about itself

| Source | How | For |
|---|---|---|
| Its version | `internal/version.Version`, set at link time | Looking itself up in the feed |
| Go modules | `debug.ReadBuildInfo()` of the running binary | Shown under "Components of this build"; matched against the feed for a build that is not a release |
| npm packages of the web and collab | A list of production packages and versions, written from the lock files at build time and embedded beside the web assets | The same |
| Images | The digests of the running containers, which the helper reports (section 4) | Showing that the containers are the ones the manifest names |

The installation **does not** match advisories itself. A release is looked up by version: the feed already says, from CI, which advisories affect it and how far they reach. This keeps vulnerability databases, scanners and their updates out of the product, and the result is the same for every installation of a release.

A **build that is not a release** (version `dev`, or a version the feed does not list) shows: "This build is not a published release, so the feed cannot say what affects it. Run `govulncheck` and `npm audit` on the source you built." with the commands, and its own component list.

### 3.2 A live OSV query

An installation could send its component list to `api.osv.dev` and learn of a vulnerability on the day it is published rather than at the next daily feed. **Not built** (D9): the list of components and versions identifies the release exactly to a third party, the daily feed already covers every published release, and the difference is at most a day. Revisit if the product owner wants it for builds from source (question 6).

### 3.3 How a lagging component is shown

Each advisory that affects the running release is one row of the security list:

- the component and its kind in words ("Go module golang.org/x/net", "Package of the web pages", "Package of the backup image");
- the installed version and the version that fixes it;
- the score with its version and rating: "CVSS 3.1: 7.5, High", or "CVSS 4.0: 8.7, High", or "No score published". CVSS 4.0 wins when both are published. Scores are labelled as base scores (CVSS-B), because that is what sources publish; the base score describes the flaw, not this installation's risk, and the reach mark beside it says how close it comes;
- the reach in words: "Kenwerk's code calls the affected function" (`called`), "In the program, but the affected function is not called" (`imported`), "Listed, but the affected part is not built in" (`required`), "Not analysed" (`unknown`);
- "Known to be exploited" when CISA lists it;
- the release that fixes it, or "No fix released yet", with the workaround when the advisory gives one;
- the advisory's ids as links (OSV, CVE, GHSA): links open outside, from the administrator's browser, never fetched by the server.

The row opens (a disclosure button, `aria-expanded`) to show the summary, the aliases, the vector string and, for a Go finding that is called, the first line of the call path govulncheck found.

### 3.4 The urgency rule

The page shows one urgency for the installation, the highest of its rows. The rule is in one function of `internal/updates`, with a table test, so it can be read and changed in one place.

| Urgency | When any affecting advisory is | Words on the page |
|---|---|---|
| **Update now** | rated Critical, unless `required`; or rated High and `called` or `unknown`; or known to be exploited, unless `required`; or Kenwerk's own advisory rated High or Critical | "Install {version} now. It fixes a serious vulnerability that can reach this installation." |
| **Update this week** | rated High and `imported`; or rated Medium and `called`; or with no score and `called` | "Install {version} this week." |
| **Update with the next release** | rated Medium and not `called`; rated Low; rated High or Critical and `required`; no score and not `called` | "Nothing urgent. The next release will bring these fixes." |
| **Up to date** | none affects this release | "No known vulnerability affects this release." |

"Update now" matches the product owner's rule that a reachable High is fixed within 7 days, and the aim of promises section 4 for Critical. When no fixed release exists yet, the words become "A fix is being prepared" with the workaround, and the urgency still shows. An urgency of Update now also appears on the summary's attention list (spec 088's pattern) and in the site note of administrators (`.site-note`, never a dialog).

The urgency never installs anything by itself. An automatic install follows only the rules of section 4.5.

## 4. How an upgrade is performed

### 4.1 Per kind of installation

| Installation | What the page offers | Installs by itself? | Why |
|---|---|---|---|
| **Compose with pulled images and the update helper** | Install now, automatic installs, schedule, history | Yes, through the helper | The only layout where one small program on the host can do every step and roll back |
| Compose with pulled images, no helper | The two commands, with the exact image references of the manifest; a link to install the helper | No | Without the helper nothing outside the containers can act |
| Compose built from source (`git pull && docker compose up -d --build`) | The commands: `git fetch --tags && git checkout v1.4.1 && docker compose up -d --build` | No | The helper installs signed images by digest; a local build is not what the manifest names |
| **Helm and Kubernetes** | The exact command: `helm upgrade kenwerk oci://ghcr.io/dr1ns0menop/charts/kenwerk --version 1.4.1 -f your-values.yaml`, and `cosign verify` for the chart | No (notify only) | Cluster rights belong to the cluster's operator and its own tools (GitOps such as Flux or Argo CD, or Renovate); a pod with rights to upgrade its own release holds the namespace |
| **Packages (`.deb`, `.rpm`) and the LXC script** | Download, verify and install, as `install.md` writes it: `cosign verify-blob …`, `sha256sum -c`, `sudo apt install ./kenwerk_1.4.1_amd64.deb` or `sudo dnf install ./kenwerk-1.4.1.x86_64.rpm` | No (notify only) | There is no package repository yet (spec 048 D6); a service that replaces its own binary needs root on the host |
| **Azure** (Container Apps) | `az deployment group create … --parameters kenwerkVersion=v1.4.1`, against the same template | No (notify only) | The platform's deployment holds the rights |
| **AWS** (ECS) | `aws cloudformation deploy … --parameter-overrides KenwerkVersion=v1.4.1` | No (notify only) | The same |
| **Google Cloud and Terraform** | Set `chart_version` and `image_tag` to the release, then `tofu apply` (or `terraform apply`) | No (notify only) | The state belongs to the operator's workspace |

The page knows the kind from the backup service's report (it reports its platform, as CSL-410 plans for the worker) and from the helper's heartbeat; when it cannot tell, it shows every command, each labelled, as the Upgrades page does today (spec 075 D29).

### 4.2 The update helper for Compose

A separate program on the host, `kenwerk-updater`, which the operator installs on purpose. It is the `kenwerk` binary of a release (`kenwerk updater run`), installed from the signed archive as `/usr/local/bin/kenwerk-updater`, with a systemd unit and its own configuration file. `scripts/install-updater.sh` in the Compose folder installs both after the operator reads what it does.

**Why on the host and not in a container.** Replacing containers needs the Docker engine, and whoever controls the engine controls the host: Docker's own security guidance says the daemon runs as root, that a container it starts can bind any host folder "without any restriction", and that only trusted users should control it. Giving the socket to the app container would give a stolen session the host. Giving it to the backup service would join the owner of the tables with the host in one process. A container of its own with the socket would need the project folder mounted at the same path as on the host for Compose's relative paths, and would still be root on the host in a container's clothes. A unit on the host is plain to see (`systemctl status kenwerk-updater`), installed only by someone with root, and can be confined by systemd.

**What it may do, and nothing else:**

| It may | It may not |
|---|---|
| Read the hand-off folder (`./updates`, below) | Listen on any port, or accept any command over a network |
| Verify feeds and manifests with the embedded root and pinned identity | Take an image name, a tag, a Compose file, a command or a path from the request |
| Run `docker compose pull` and `docker compose up -d` for the services `backup`, `kenwerk`, `collab` and `pdf` of its one configured project, with image references it builds from its own configured registry and the manifest's digests | Touch any other service, project or container; run `docker run`, `exec`, `build` or anything else |
| Write its own override file `compose.updater.yaml` with those image references, and its state folder | Write `compose.yaml`, `.env`, the secrets or the backups |
| Call `http://127.0.0.1:<port>/readyz` and read `docker compose ps` and `docker inspect` of those services | Reach the internet: the unit allows only the loopback address (`IPAddressDeny=any`, `IPAddressAllow=localhost`). The Docker engine pulls the images, not the helper |

**Its configuration** (`/etc/kenwerk-updater/updater.yaml`, owned by root) is the ceiling no console setting can pass:

```yaml
project_dir: /srv/kenwerk          # where compose.yaml is
registry: ghcr.io/dr1ns0menop      # images come from here, by digest only
channels: [security, stable]       # experimental must be added here on purpose
automatic: true                    # false: the console's automatic installs are refused here
health_timeout: 10m
```

**The unit** runs as a user `kenwerk-updater` in the `docker` group (root-equivalent, as above; the documentation says so and recommends rootless Docker where it fits), with `NoNewPrivileges`, `ProtectSystem=strict`, `ReadWritePaths` limited to the hand-off folder, its state folder and the override file, `PrivateTmp`, `ProtectHome`, and the address rules above. It wakes every minute.

**One override file, so a manual command does the same.** At install, the operator adds `COMPOSE_FILE=compose.yaml:compose.updater.yaml` to `.env` (Compose reads `COMPOSE_FILE` from it, separated by colons on Linux). From then on a manual `docker compose up -d` uses the images the helper pinned, so a person and the helper never fight over which release runs.

### 4.3 The hand-off

The server never talks to the helper, and the helper never talks to the database:

```
console  ──(request row)──▶  database  ◀──(next: update)──  backup service  ──(files)──▶  ./updates  ◀──  helper
                                                               (owner role,                (host folder)    (host,
                                                                no Docker)                                   no network)
```

1. **The request.** Install now, or the automatic rule in the worker, writes a row in `update_requests` (section 6) in state `requested`, with the version, the channel, who asked, and the copies of the verified feed and manifest with their bundles.
2. **The backup service** sees it in its round (`kenwerk backup next` answers `update <id>`), checks the rules of section 4.5 that it can see (no restore running, no contract migration waiting, every node on one release), makes a **fresh backup** with the reason `before_update` and notes it, then writes into `/updates` (the host's `./updates`, a new bind mount of the backup service only):
   - `request.json`: the request id, the version, the backup's name;
   - `feed.json`, `feed.json.sigstore.json`, `kenwerk-release.json` and its bundle, as they came.
   It moves the row to `handed_off`. A backup that fails ends the request as `failed` with the reason, and nothing else happens.
3. **The helper** reads the folder, and decides alone:
   - it verifies the feed and the manifest itself (section 2.6), with its own clock and its own last serial;
   - the version must be newer than the release it last installed or saw running (its state file), on a channel its configuration allows, not withdrawn, and the running release must be at least the manifest's `min_upgrade_from`;
   - for an automatic install (the request's one flag besides the version says so), its configuration must allow `automatic`, and the rules of 4.5 that need the manifest hold again here (no major version, no contract migration, no operator action). A request that claims to come from a person gets no more from the helper than an automatic one, since the helper cannot see who asked; the person's guard lives in the server (R14);
   - it writes `status.json` with `accepted` or `refused` and the reasons.
4. **The swap**, in the order the machinery needs:
   1. write the new image references into a candidate override, keep the previous one;
   2. `docker compose pull backup kenwerk collab pdf` for those references; a failed pull ends here with nothing changed;
   3. replace `backup` first: the new backup service runs the expand migrations as it does every round (spec 070), while the old server keeps serving, because expand only adds; the helper waits for its line in `status.json` from the backup service (`migrated <highest>`), at most `health_timeout`;
   4. replace `kenwerk`, then `collab` and `pdf` when they run;
   5. health: `/readyz` answers 200 for two minutes in a row, and `docker inspect` shows the manifest's digests on every replaced container.
5. **Done.** `status.json` says `installed`; the backup service records it, the row becomes `installed`, the audit log gets `update.installed`.
6. **Rollback** when any step after the first pull fails or health does not come within `health_timeout`: the helper puts the previous override back and runs `docker compose up -d` again. The previous release runs on the expanded database, as the upgrade test proves on every change (expand only adds; a contract migration waits a day). Health is checked again the same way. The row becomes `rolled_back` with the step and the reason; the audit log gets `update.rolled_back`; every administrator gets a mail; **automatic installs stop** until an administrator looks and switches them on again.
7. **A rollback that fails** leaves state `failed_needs_operator`: the helper stops acting on any request, logs at error level what it did, the backup it relies on (named in `request.json` and in the marker `system.upgrade_started`), and the commands of `backup-restore.md`. It writes the same into `status.json`, so the console shows it when it is up, and the journal (`journalctl -u kenwerk-updater`) shows it when it is not, which answers the second reason of CSL-1001.

The helper writes a heartbeat (`helper.json`: its version, its configuration's ceiling, the running digests) every minute; the backup service passes it on, and the page offers Install now only while a heartbeat younger than five minutes exists. A helper of an older release than the one it would install is fine: verification and the swap do not change with releases. The helper updates itself only by the operator's hand (`scripts/install-updater.sh` again), because a program that replaces itself needs more rights than its job.

### 4.4 What a person sees while it runs

The Updates page shows the steps as they pass (asked, backup made, handed to the helper, images pulled, backup service migrated, server replaced, healthy), from the request row. While the server itself is replaced the page cannot answer; the browser's existing notice of a newer version (spec 041) appears once the new server answers, and a reload shows the result. With one node, people wait the few seconds they wait today.

### 4.5 The safety rules

Every rule is checked where it can be seen: in the server when the request is made, in the backup service before it hands off, and in the helper before it acts. A request that breaks one is refused with the rule named in words.

| # | Rule | Holds for | Checked by |
|---|---|---|---|
| R1 | The feed and the manifest verify against the pinned identities | every install | server, helper |
| R2 | Never older or equal: the target is newer than the running release, by semantic versioning, and than every release this installation ever ran (the helper's state) | every install | server, helper |
| R3 | The feed is not expired, and its serial is not lower than one seen before | every install | server, helper |
| R4 | A backup made for this request, noted before any image is replaced | every install | backup service; helper refuses a request without a backup name |
| R5 | The running release is at least `min_upgrade_from`; otherwise the page shows the steps ("first v1.2.4, then v1.4.1") | every install | server, helper |
| R6 | Not withdrawn | every install | server, helper |
| R7 | Only from a channel the installation follows and the helper's configuration allows | every install | server, helper |
| R8 | No restore running, no migration waiting, no contract migration waiting in its grace, every node on one release, not in maintenance mode, disk above its refuse threshold | every install | server, backup service |
| R9 | Health within `health_timeout`, else roll back; after a rollback no automatic install until an administrator switches it on again | every install | helper |
| R10 | Automatic only when switched on for the channel, in the console **and** in the helper's configuration | automatic | worker, helper |
| R11 | Never automatic for: a major version (before 1.0, a new `0.Y`), a release with a contract migration, a release with `operator_action`, a release candidate, a jump of more than one feature release | automatic | worker, helper |
| R12 | Automatic only inside the maintenance window, and not while paused or for a skipped version | automatic | worker |
| R13 | Automatic stable releases wait 7 days after publication, so a broken release can be withdrawn first; security releases wait for the next window, no longer | automatic | worker |
| R14 | Install now needs a system administrator, a login within 10 minutes and a second factor | manual | server |
| R15 | Every step writes an audit event in the same transaction as its state change | every install | server, backup service |

The maintenance window is a set of weekdays, a start time and a length of one to eight hours, in the installation's time zone. The default is Monday to Thursday, 02:00 to 05:00: never before a weekend, so someone is at work the next day, for the same reason the contract grace is a day. A pause lasts at most 30 days and ends by itself. A skipped version is never installed automatically; a newer one may be, and the urgency of a skipped security release still shows.

## 5. The screen

### 5.1 Where it lives

A new section **Updates** in the group Instance, directly after General (D6). General gains one line at its end: "Updates: {state}. Open Updates", so the request "under General" is met where people look, while the section holds what does not fit a form among forms. The section is `column` width, starts with `SettingsSection`, and has the doc link `operations/updates.md`, a new guide written in wave UP4. The Overview's **Upgrades** section stays what it is (nodes, migrations, the marker) and links to Updates; the words keep one meaning each: an **update** is a newer release that is available, **upgrading** is installing one.

### 5.2 From top to bottom

1. **Head** (`SettingsSection`): title Updates; introduction "Which releases this installation follows, how far behind it is, and installing a newer one." Notices go here: the feed is stale, a check failed, a rollback happened, the installed line is no longer supported.
2. **Status**, one `Notice` of the kind that fits the urgency, with a bold title and the urgency in words, never by colour alone:
   - "Up to date" (information): "This installation runs v1.4.1, the newest stable release. Last checked today at 03:10."
   - "Update this week" (warning) or "Update now" (error kind, with the warning icon): the sentence of section 3.4, and **Install v1.4.1** as the section's primary action in the title row when the helper is present, or "How to install" which scrolls to the commands when it is not.
3. **How far behind**, a short table in a `TableBox`, one row per channel, so the administrator sees all three whatever they follow:

   | Channel | Newest | This installation |
   |---|---|---|
   | Stable | v1.5.0, 3 days ago | 2 releases behind |
   | Security only | v1.4.1, 12 days ago | 1 security release behind |
   | Experimental | v1.6.0-rc.1, yesterday | 3 releases behind |

   The followed channel's row carries "Followed". "Behind" counts releases of that channel newer than the running one, and says the age of the oldest one missed when it is more than 30 days: "behind since 2 February".
4. **Security**, a heading with the count: "3 known vulnerabilities affect this release". Each advisory is a row as section 3.3 describes, in a table: component, installed and fixed version, score, reach, urgency; the row's first cell is a button that opens the details below the row. Rows are sorted by urgency, then score. When none: the `TableEmpty` sentence "No known vulnerability affects this release."
5. **Channel**, `ChoiceTiles` with three tiles: Stable ("Tested releases. Recommended."), Security only ("Only fixes for security problems are installed. New features wait until you choose them."), Experimental ("Release candidates, to try what comes next. They can break things."). Choosing Experimental opens a `ConfirmDialog` with the warning of section 1.2 and the button **Follow experimental releases**. Saved with `SaveReset`.
6. **Automatic installs** (only when the helper is present; otherwise an `EmptyState` sentence with the link to installing the helper): a `Switch` "Install {channel} releases automatically", the window (weekdays as toggle buttons, start, length), and the rules in one plain list: "Never a new major version, a release that changes the database in a way that cannot be undone after a day, or a release that asks you to do something first. Every install makes a backup first and goes back by itself if Kenwerk does not come up." For Experimental the switch is absent, with the sentence "Release candidates are never installed automatically."
7. **Check for updates**: a `Switch` "Check for new releases every day", with the sentence of what it sends: "Kenwerk downloads one public file from dr1ns0menop.github.io once a day. It sends nothing about this installation; GitHub sees this server's address, as with any download." Beside it **Check now**, and **Upload a feed file** (a `FilePicker`) for an installation without internet, with the address where the two files are. "Last checked" with `RelativeTime`, and the last failure in words.
8. **Pause and skip**: "Pause automatic installs until …" (a date, at most 30 days), and per offered release a ghost **Skip this version** in the history table, with Undo through `useToast`.
9. **History**, a table of the last 20 requests, newest first: when, from and to, who (a person or "automatic"), the result in words (Installed, Went back to v1.4.0, Refused: no backup, Needs the operator), and the backup it made. A link to the full list in the audit log, filtered on `update.*`.
10. **Components of this build**, a collapsed disclosure with the Go modules and npm packages and their versions, for an administrator who wants to check with their own tools.

### 5.3 States

| State | What shows |
|---|---|
| Loading | `Loading` |
| Failed | `ErrorNote` with what failed and what to do |
| Never checked | The status reads "Not checked yet", with the two ways: switch on the daily check, or upload the feed. The old-release warning of spec 051 still shows from the build date |
| Feed refused | A warning notice titled "The update feed could not be trusted", with the reason in words (signature, expired, older than the one held) and "Nothing was changed. The last trusted feed is from {date}." |
| Feed stale | Warning "No new feed since {date}": the urgency still shows from the last trusted feed, Install now stays available until the feed expires, automatic installs stop |
| No helper | Commands for the installation's kind; no Install now, no automatic switch (the control is absent, not disabled, as the design standard asks) |
| Not a system administrator | Everything shows; Install now and the guarded choices are absent, with "A system administrator can install updates." |
| Running | The steps of section 4.4, with a live region that says each step once |

### 5.4 Keyboard, screen readers, design

- Everything is reachable by Tab in reading order; the advisory rows open with Enter or Space on their button, which has `aria-expanded` and `aria-controls`; Escape closes the dialogs, which return focus to what opened them.
- The urgency is said in words in the status title, so a screen reader hears "Update now" before any detail; the score and reach are text, not icons; the state tiles' meaning is never only colour.
- A running install announces each new step once through a polite live region; nothing moves focus.
- Components from the design standard only: `SettingsSection`, `Notice`, `TableBox`, `ChoiceTiles`, `Switch`, `SaveReset`, `ConfirmDialog`, `FilePicker`, `RelativeTime`, `EmptyState`, `TableEmpty`, `useToast`. No new component is needed; if the build finds one, it is added once in `components/` and to the table of the design standard. Pictures in `web/e2e/0-design.spec.ts`: up to date, update now with the list open, no helper, a running install, a rollback, in light, dark, narrow and right-to-left.
- Words through `en.json`, in sentence case, for an administrator who is not technical: "a fix for a security problem", not "patch"; "goes back by itself", not "rollback"; terms such as CVSS appear only beside a plain rating.

## 6. Data, load and storage

### 6.1 Tables (one expand migration, wave UP4)

- **`update_feed`**: one row (`id boolean PRIMARY KEY CHECK (id)`): `serial`, `generated_at`, `expires_at`, `body bytea` (the feed as received, at most 2 MiB), `bundle bytea`, `received_at`, `source` (`fetch` or `upload`), `last_check_at`, `last_error text`. The application role may read and update it. Holding the signed bytes, not only the parsed result, lets the backup service and the helper verify them again.
- **`update_requests`**: `id uuid`, `version`, `channel`, `automatic boolean`, `requested_by` (a person, or null for the rule), `state` (`requested`, `handed_off`, `accepted`, `installed`, `rolled_back`, `refused`, `failed`, `failed_needs_operator`, `cancelled`), `reason`, `backup_name`, `manifest bytea`, `manifest_bundle bytea`, `created_at`, `updated_at`, `steps jsonb` (the times of each step). One open request at most (a partial unique index on the open states). The application role may insert only in state `requested` and move only to `cancelled` before `handed_off`, by a trigger, as CSL-448 plans for `ops.tasks`; the backup service, as the owner, moves the rest. Kept for a year, then pruned by the worker; the audit log keeps every event longer.
- **Settings**: a section `updates` in `settings`: `channel`, `check_daily`, `automatic`, `window`, `paused_until`, `skipped` (versions, at most 20). No migration needed.

If `ops.tasks` of spec 075 CS2 exists when UP6 is built, the request becomes a task kind of that table instead of its own table, with the same states (D13). Until then the table above follows the same pattern, so the move is a rename of rows, not of rules.

### 6.2 Load budget (ARC-238)

- **The daily check** runs in the worker, once a day at a time chosen at random per installation within the night, with one retry after an hour: one HTTPS request of a few hundred kB, one verification (milliseconds), one update of one row. Off by default. Check now is limited to once per five minutes per installation.
- **Reading the page**: three queries by key (the settings section, the feed row, the last 20 requests). The feed is parsed and the view for the running version worked out once per serial and version, and kept in the process; under 5 ms on the real-data dump. Polled every 15 seconds only while a request runs, otherwise not at all. Not a main screen, so no budget in `query_budget_test.go`.
- **The backup service**: `kenwerk backup next` reads one more indexed row per minute.
- **An install**: one backup (as the backup service makes every four hours anyway) and the restart of the containers. With one node, a few seconds of waiting, as today.
- Saving, reading and search are unchanged. Storage: at most 2 MiB for the feed, about 50 kB per request.

## 7. Permissions, audit and the API

### 7.1 Who may do what

| Action | Who | Guard |
|---|---|---|
| Read the page and its API | An administrator; also a token with `admin:read` | none beyond the scope |
| Check now, upload a feed, skip or unskip a version, pause, cancel a request not yet handed off, switch the daily check, choose Stable or Security only, switch automatic installs off, narrow the window | An administrator | Session-only (ADR-052) |
| Choose Experimental, switch automatic installs on, widen the window | A system administrator | Login within 10 minutes and a second factor: the confirmed path of spec 076. The section `updates` joins the sections of the confirmed route |
| Install now | A system administrator | Login within 10 minutes and a second factor (as a restore) |

The principle of spec 076 decides the split: a change that lets more happen is guarded, a change that lets less happen is not.

### 7.2 Audit events

`update.feed_accepted` (serial, source; on change only), `update.feed_refused` (reason), `update.check_failed` (kind of failure, at most once a day), `settings.updated` with section `updates` (and `confirmed: true` when guarded), `update.requested` (version, automatic or the person), `update.cancelled`, `update.skipped`, `update.unskipped`, `update.refused` (rule), `update.handed_off` (backup name), `update.installed` (from, to, digests), `update.rolled_back` (step, reason), `update.failed_needs_operator`. The existing `system.upgrade_started`, `system.backup_noted` and `system.contract_migrated` keep coming from the machinery. No event holds a secret or personal data beyond the actor.

### 7.3 Routes

All below `/api/v1/admin/`, through `httpapi.Router`, each named in `routeScopes`.

| Route | Rule | Scope | MCP |
|---|---|---|---|
| `GET /api/v1/admin/updates` | administrator | `admin:read` | R |
| `GET /api/v1/admin/updates/advisories` | administrator | `admin:read` | R |
| `GET /api/v1/admin/updates/history` | administrator | `admin:read` | R |
| `GET /api/v1/admin/updates/components` | administrator | `admin:read` | R |
| `PUT /api/v1/admin/settings/updates` | session-only, administrator | `admin:write` | A |
| `PUT /api/v1/admin/settings/updates/confirmed` (existing confirmed route, new section) | sensitive, system administrator, second factor in body | `admin:write` | A; the person types the second factor on the approval page |
| `POST /api/v1/admin/updates/check` | session-only, administrator | `admin:write` | A |
| `POST /api/v1/admin/updates/feed` (upload) | session-only, administrator | `admin:write` | A |
| `POST /api/v1/admin/updates/install` (`{"version", "code"}`) | sensitive, system administrator, second factor in body | `admin:write` | A; the person types the second factor on the approval page |
| `DELETE /api/v1/admin/updates/install/{id}` | session-only, administrator | `admin:write` | A |
| `POST /api/v1/admin/updates/skipped` / `DELETE /api/v1/admin/updates/skipped/{version}` | session-only, administrator | `admin:write` | A |

Reading is `admin:read`, as the brief asks and as the mail server and connections are (spec 101 D10). The advisory list tells a reader which known vulnerability this installation has; that is no more than the version tells anyone who reads the public feed, and a reader with `admin:read` already sees the version on the Upgrades data. Question 7 asks whether the product owner wants it under `admin:system` instead.

The install route is in MCP's approval class, never run by an assistant alone: the person sees "Install Kenwerk v1.4.1 (security release; a backup is made first)" on the approval page and types their second factor there.

## 8. The security overview and the attention list

- A new step in the security overview's group of operations (spec 088): **Kept up to date**. Critical sub-step: no advisory of urgency Update now affects the running release. Advisory sub-steps: the feed is checked daily or was uploaded within 8 days; the installed line is the newest supported. Without any feed the step is "not started", never "done", and says how to start.
- The summary's attention list gains one item while the urgency is Update now or a request needs the operator.

## 9. Threat model

| Threat | What an attacker gets | Defence |
|---|---|---|
| **The feed is forged** on the way or on a mirror | Nothing | Signature with a pinned workflow identity, verified before parsing (R1). A mirror may only delay |
| **GitHub Pages or the account is taken** | They can serve any file | It cannot be signed with the workflow's identity without running the workflow; a feed signed by any other identity fails |
| **`update-feed.yml` is changed** by someone who can push to main | They can hide or invent advisories and releases on the page | They cannot make anything installable: an install needs a manifest signed by `release.yml` on that version's tag, with digests (mix-and-match). Branch protection on main and on `v*` tags (beta criterion S7) and review of workflow changes guard both. Known limit: whoever controls main can also change `release.yml` and tag; this is the same trust every user of the images already gives |
| **Downgrade (rollback attack)**: an old genuine release with a known hole is offered | Nothing | R2: never older or equal, also against every release the helper saw run; the serial never goes back (R3) |
| **Freeze**: an old genuine feed is served to hide a security release | At most eight days | `expires_at` (R3); a stale feed is shown as stale, and stops automatic installs |
| **Endless data**: a huge or slow answer | Nothing lasting | 2 MiB limit read before verifying, the bounds of 2.3, the outward client's time limit |
| **Man in the middle** | Nothing | TLS through `internal/outward` (public addresses only, no redirect, no proxy), and the signature above it, so even a broken TLS connection gains nothing but delay |
| **A stolen administrator session** | It can ask for an install of a genuine, newer, signed release on an allowed channel | Install and the guarded choices need a fresh login and a second factor; the helper's ceiling on the host (channels, automatic) cannot be raised from the console; every step is audited and mailed |
| **A compromised server process** (application role) | It can write a request row, or a copy of a feed into the database | The helper verifies everything itself and takes nothing from the request but a version and the automatic flag; the worst outcome is an upgrade to a genuine newer release the host allows, with a backup first and a rollback on failure |
| **A compromised backup service** (owner of the tables) | Already the database. Through the hand-off folder: the same as above | The helper verifies; the backup service has no Docker access |
| **The helper itself** | Holds the Docker engine, so the host | No listening port, no network but loopback, a fixed set of services and commands in code, a configuration only root writes, systemd confinement. Its code is small and has its own mutation tests. Rootless Docker is recommended where it fits |
| **A malicious image** | Code on the host | Images only by digest from the manifest, which only `release.yml` signs; pulling by digest is content-addressed, so the bytes are exactly those built. The images' own cosign signatures and SLSA provenance stay for operators who verify by hand |
| **Supply chain of the build** | Any of the above | Actions pinned by SHA, keyless signing with the repository's workflow identity (Fulcio OIDs for repository, ref, workflow and runner checked), reproducible builds (spec 057), SBOMs, the dependency rule for sigstore-go and its modules |
| **Sigstore's roots rotate, or Rekor is down** | Denial of updates, not of service | The embedded root needs no network; a rotation beyond it fails safe with words, and a manual upgrade fixes it |
| **Privacy** | GitHub learns that an address checks daily | Off by default; nothing about the installation is sent; a fixed User-Agent without the version; an upload path for installations that check nothing |

The threat model (`docs/security/threat-model.md`) and `risks.md` gain these lines in wave UP3.

## 10. Waves

Each wave starts from failing tests, failure paths first, as `CLAUDE.md` and spec 075's rules for every wave say: mutations for every new check, routes through the router with their rule, an audit event per state change, design pictures for every screen, words through `en.json`, the docs beside the code. Each wave ends with `make check`, the end-to-end suite and the upgrade test green.

### UP3: the release manifest, the feed, and verification

**Scope:** the `Release kind` line and its checks in `release.yml`; release candidate tags; `kenwerk-release.json` and its signature; `update-feed.yml` and `cmd/kenwerk-feed`; GitHub Pages; `internal/updates/verify` with sigstore-go and the embedded trusted root; the dependency review of sigstore-go and every module it brings (Scorecard, maintainers, licences, `go list -deps`), recorded in `docs/dependencies.md`.

**Tests:**
- unit, `verify`: a valid bundle passes; a changed byte, another workflow, another repository, another tag in the Source Repository Ref, a self-hosted runner, an expired feed, a lower serial, a future `generated_at`, an oversized body, a schema 2, each refused with its own reason (recorded bundles from a test signing in CI with a throw-away identity, plus a real one from the first tag);
- unit, `cmd/kenwerk-feed`: recorded govulncheck, OSV and Grype output for a known vulnerable module gives the expected `reach`, score source and urgency inputs; a finding without a score gives `null`; a withdrawn release keeps its flag; a draft advisory never appears;
- workflow: a dry run on a branch builds and signs the feed with a test identity, and the verifier accepts it only with that identity;
- mutations: each identity check, the serial, the expiry, the bound on size.

**Acceptance:** a tag `v0.x.y` produces a signed manifest whose digests equal the pushed images; the feed on Pages verifies with `cosign verify-blob` and with `verify`; a release whose kind line is missing or wrong fails before anything is pushed.

**Risks:** the first real signing can only happen on a tag (spec 057 knew this); sigstore-go's module set may fail the dependency rule (question 4); the trusted root format may change between sigstore-go versions.

**How the product owner tests it:** switch on Pages for the repository, push a release candidate tag, open the feed address in a browser, and run the `cosign verify-blob` line from `updates.md` on it.

### UP4: the check, the Updates page, read-only

**Scope:** the migration; the daily check in the worker through `internal/outward`; Check now and upload; the page's status, how far behind, channel choice, the daily check switch, components, history; the route reads; General's line; the security overview step; `operations/updates.md`.

**Tests:**
- unit: semantic version comparison with candidates and `v0` rules; "behind" per channel from table fixtures; the line no longer supported;
- integration (PostgreSQL): a feed accepted, then refused for each reason, the row unchanged after a refusal; check now limited to once per five minutes; the daily check off makes no request at all (a test server that fails if called);
- routes: the walker sees every new route with its rule and scope; a token reads and is refused every change; a member gets 403;
- end-to-end and design pictures for every state of 5.3;
- mutations: the rate limit, the off switch, the channel's guard.

**Acceptance:** with the check off, the installation sends nothing anywhere (proved by a network-less test); with a feed uploaded, the page shows the same as with a fetched one; a forged feed changes nothing and says why.

**Risks:** the instance's time zone and clock skew for expiry; corporate proxies (the outward client uses none: such installations upload, question 8).

**How the product owner tests it:** open Administration, Instance, Updates; switch on the daily check; press Check now; see the status and how far behind; download the feed by hand and upload it on a second installation without internet.

### UP5: the security list and the urgency

**Scope:** the advisory rows, their disclosure, the urgency rule and its words, the attention list and the site note for administrators.

**Tests:**
- unit: the urgency table of 3.4 row by row, including no score, known exploited, no fix yet, Kenwerk's own advisory;
- end-to-end: rows open by keyboard, the screen reader hears the urgency first (axe check and an accessibility snapshot), the list's empty state;
- mutations: each line of the urgency rule.

**Acceptance:** for a recorded feed in which v1.4.0 is affected by a High advisory that is called, the page says Update now and names v1.4.1; for one that is only required, it says Update with the next release.

**Risks:** scores published late or changed by the source; npm and image findings without reach are marked "Not analysed", which may look more alarming than they are.

**How the product owner tests it:** upload the test feed of the wave (it lists a made-up advisory against the running version) and read the list; open a row; check that the words make sense to a non-technical administrator.

### UP6: Install now, the hand-off and the Compose helper

**Scope:** `update_requests` and its trigger (or `ops.tasks`, D13); Install now with fresh login and second factor; cancel; the backup service's `update` answer, the fresh backup and the hand-off folder; `kenwerk updater run`, its configuration, the unit, `scripts/install-updater.sh`, `compose.updater.yaml` and `COMPOSE_FILE`; the steps on the page; rollback; mails; the audit events; `upgrade.md` and `updates.md`.

**Tests:**
- unit, helper: every refusal of R1 to R11 from a prepared hand-off folder; a request naming an image, a path or a service is ignored for everything but its version; the state file after install and rollback;
- integration, in a Compose project in CI (Docker in the runner, two locally built releases tagged and signed with a test identity, a local registry): install N to N+1 with health; a new server that never becomes ready rolls back to N, which serves the data N+1 wrote; a pull that fails changes nothing; a backup that fails ends the request before any pull; a rollback that also fails ends in `failed_needs_operator` and the helper refuses the next request;
- the trigger, as the application role: insert in another state, move to anything but cancelled, change a manifest: each refused;
- the unit file: `systemd-analyze security` score recorded, and the helper refused a connection to anything but loopback;
- mutations: every rule in the helper, the health wait, the rollback, the trigger's states, the second factor.

**Acceptance:** a person presses Install v0.x.(y+1) on a test installation and, without any command, it runs the new release, with a backup made just before and every step in the history and audit log; a broken release goes back by itself and says so.

**Risks:** the helper is the riskiest code of this spec, since it holds the host: it gets an outside reader if one is found (ADR-043), and the beta notes name it as experimental; Docker Compose versions differ in behaviour (pinned minimum: the version `install.md` names); a host with SELinux or AppArmor may need labels on the hand-off folder.

**How the product owner tests it:** on the test server, run `scripts/install-updater.sh`, then in the console press Install now for the next test release; watch the steps; then do the same with the wave's deliberately broken test release and see it go back by itself, with the mail.

### UP7: automatic installs, the window, pause and skip

**Scope:** the automatic switch per channel, the window, the 7-day wait for stable, pause and skip, the worker's rule, R10 to R13, the hold after a rollback.

**Tests:**
- unit, fake clock: a release inside and outside the window, across a change of daylight saving time, on a Friday, paused, skipped, withdrawn after the wait started, a major version, a contract migration, operator action, a candidate;
- integration: the worker writes the request, the backup service hands it off, the helper refuses it when its configuration says `automatic: false`;
- mutations: each rule of R10 to R13.

**Acceptance:** an installation that follows Security only, with automatic installs on, installs the next security release in its next window, and nothing else; after a rollback it installs nothing until an administrator switches automatic installs on again.

**Risks:** an installation whose clock or time zone is wrong installs at the wrong hour (the page shows the next window in the installation's own time, so a person sees it).

**How the product owner tests it:** set a window that starts in ten minutes, follow Security only with automatic installs on, upload the wave's test feed with a security release, and see it install in the window; then pause and see the next one wait.

### Order and size

UP3 and UP4 can be built before UP5 to UP7, and give value alone: a signed feed and a page that tells the truth, with nothing installing. UP6 is the largest and the riskiest; it waits for the answers to questions 1 to 3. All five are before 1.0, as the product owner asked; the helper (UP6, UP7) enters as an **experimental part** (`updates_helper`), off until turned on and outside the freeze of promises section 1, while the page itself (UP4, UP5) is not experimental, since it only shows.

## 11. Acceptance criteria

- [ ] With the daily check off and no upload, the installation makes no outbound request for updates (a test without network).
- [ ] A feed or manifest that fails any check of section 2.6 changes nothing and is shown with its reason.
- [ ] No route lets a token change anything; every change is session-only, and the guarded ones need a fresh login and a second factor; Install is in MCP's approval class.
- [ ] The app container's definition in `compose.yaml`, the chart and the templates gains no socket, capability or writable path (a test reads them).
- [ ] The helper installs only a newer, signed, allowed release by digest; refuses everything else with the rule named; rolls back on failed health; and stops after a failed rollback.
- [ ] Every install has a backup made for it before any image changes.
- [ ] No automatic install of a major version, a contract migration, a release that needs the operator, or a candidate.
- [ ] The urgency follows the table of 3.4 exactly.
- [ ] Every state change has its audit event; the history matches the audit log.
- [ ] Every state of 5.3 has a design picture, in light, dark, narrow and right-to-left, and passes the accessibility check.

## 12. How the product owner tests it

In short, on the test server, once UP7 is built: install the helper; follow Stable; check now; see "Up to date". Publish a test release candidate and switch to Experimental: see the warning, then "1 release behind", and Install now asks for your second factor; watch it install. Switch back to Stable and see why it stays on the candidate. Upload the test feed with a made-up High advisory that is reached: see Update now, open the row, read it. Install a deliberately broken test release and see it go back by itself, with a mail and a line in the history. Switch on automatic installs for Security only with a window in ten minutes and see the next security release install in it. Finally pull the network cable (or block the address) and see the page say the feed is stale after its expiry, without breaking anything.

## 13. Decisions

Each decided on the product owner's behalf on 2026-11-28, and each may be overruled.

| # | Decision |
|---|---|
| D1 | Four kinds of release (feature, patch, security, candidate), written in `CHANGELOG.md` and checked by the release workflow; a security release holds only security fixes and no contract migration |
| D2 | Three channels: Stable (default), Security only, Experimental; Experimental installs only by hand |
| D3 | No nightly channel; experimental means release candidates |
| D4 | Two signed documents: a manifest per release signed by `release.yml` on its tag, and a daily feed signed by `update-feed.yml` on main; installs need the manifest |
| D5 | The feed on the repository's GitHub Pages; manifests on GitHub Releases; a mirror address may be set, the identity may not |
| D6 | A new section Updates in Instance after General, with a line in General; Upgrades in Overview stays for watching nodes |
| D7 | Verification with sigstore-go and a trusted root embedded at build time; no network to verify; identities compiled in |
| D8 | Advisories are matched in CI per release, not on the installation; scores are taken as published, never computed |
| D9 | No live OSV query from the installation |
| D10 | The urgency rule of 3.4, in one tested function |
| D11 | Compose with pulled images is the only layout that installs by itself, through a helper on the host; Helm, packages and cloud templates show commands |
| D12 | The helper is a systemd unit of the `kenwerk` binary, without network but loopback, taking only a version from the request; its configuration on the host is a ceiling the console cannot pass |
| D13 | Requests get their own table with a trigger, unless `ops.tasks` of spec 075 exists by then, which they then join |
| D14 | The backup service makes the fresh backup and carries the hand-off; it gets no Docker access |
| D15 | The safety rules R1 to R15; automatic installs need a window (default Monday to Thursday 02:00 to 05:00), wait 7 days for stable, stop after a rollback |
| D16 | A pause lasts at most 30 days; a skip holds for one version only |
| D17 | Reads are `admin:read`; changes session-only; Experimental, automatic on and Install now need a system administrator, a fresh login and a second factor; Install is MCP class A |
| D18 | The daily check is off by default, also on a new installation; Check now and the upload are explicit acts |
| D19 | The helper is an experimental part (`updates_helper`); the page is not |
| D20 | All five build waves before 1.0, UP3 and UP4 first |

## 14. Questions only the product owner can answer

1. **May automatic installs ever be on by default?** This spec says no (D15, D18): an administrator switches them on per channel, and the helper must be installed first.
2. **Is an outbound check acceptable at all**, given SEC-900 and promises section 4 ("nothing calls home")? This spec keeps it off by default and documents what it sends. Should a new installation's first setup ask the question, with which answer preselected?
3. **Is a helper on the host acceptable**, revisiting CSL-1001? It holds the Docker engine, and so the host. The alternative is notify-only for every kind of installation, which this spec's UP3 to UP5 already give.
4. **sigstore-go and its modules**, a large set for one feature, against a long-lived Ed25519 key in a repository secret, which needs no new module but breaks spec 048 D7. UP3 measures the module set before building.
5. **GitHub Pages** must be switched on for the repository by its owner; is that acceptable, and under the default `github.io` address?
6. **A live OSV query** for builds from source, opt-in: wanted, or never?
7. **Reading the advisory list with `admin:read`**, as asked, or only with `admin:system`, since it tells a reader which holes the installation has?
8. **Proxies:** `internal/outward` uses no proxy on purpose. Should the update check alone honour `HTTPS_PROXY` for organisations whose servers reach the internet only through one, or is the upload enough?
9. **The window's default** (Monday to Thursday, 02:00 to 05:00) and the **7-day wait** for automatic stable releases: right for the teams Kenwerk aims at?
10. **The helper as experimental** before 1.0, so it stays outside the freeze, or part of the stable set from the start?

## 15. Not verified in this study

- That `pkg/root` of sigstore-go loads a trusted root from embedded JSON in the version UP3 takes (its `verify` package's `NewVerifier`, `NewShortCertificateIdentity` and `WithTransparencyLog` were read on pkg.go.dev); and the size of its module set.
- That GitHub Release asset downloads redirect to another host (known behaviour, not measured here); it matters only if the server ever fetches a manifest itself, which this design avoids.
- The exact command lines for Azure, AWS and Terraform upgrades against the templates of spec 099; UP4 checks each against `deploy/`.
- The installation's time zone setting's name in `internal/settings`.
- Docker Compose's handling of `COMPOSE_FILE` in `.env` across the versions `install.md` supports; the Docker documentation lists `COMPOSE_FILE` and the colon separator, and UP6 tests it.

## Provenance

Own design, from the repository's documents named in "What exists today", read on 2026-11-28. Public sources read on 2026-11-28, for facts and behaviour only; no code or text was taken:

- Sigstore: [sigstore-go](https://github.com/sigstore/sigstore-go) (stable, Apache-2.0, conformance suite, custom trusted root, TUF for fetching roots); [its verify package](https://pkg.go.dev/github.com/sigstore/sigstore-go/pkg/verify); [cosign verifying](https://docs.sigstore.dev/cosign/verifying/verify/) (bundles, certificate identity and issuer); [Fulcio certificate extensions](https://github.com/sigstore/fulcio/blob/main/docs/oid-info.md) (OIDs 1.3.6.1.4.1.57264.1.8 to .21).
- The Update Framework: [security, attacks it defends against](https://theupdateframework.io/docs/security/) (rollback, indefinite freeze, mix-and-match, arbitrary installation, endless data, key compromise).
- Docker: [engine security](https://docs.docker.com/engine/security/) (the daemon's attack surface, who may control it); [Compose environment variables](https://docs.docker.com/compose/how-tos/environment-variables/envvars/) (`COMPOSE_FILE`, its separator, `COMPOSE_ENV_FILES`).
- Podman: [podman auto-update](https://docs.podman.io/en/latest/markdown/podman-auto-update.1.html) (digest comparison, rollback to the previous image).
- OSV: [schema](https://ossf.github.io/osv-schema/) (severity types and vector strings, aliases, ranges).
- Go: [vulnerability database](https://go.dev/doc/security/vuln/database) (no severity field; symbols per import path); [govulncheck](https://pkg.go.dev/golang.org/x/vuln/cmd/govulncheck) (source and binary mode, JSON, SARIF and OpenVEX output).
- FIRST: [CVSS v4.0 specification](https://www.first.org/cvss/v4.0/specification-document) (rating bands None 0.0, Low 0.1 to 3.9, Medium 4.0 to 6.9, High 7.0 to 8.9, Critical 9.0 to 10.0; the CVSS-B, BT, BE, BTE labels); [CVSS v3.1 specification](https://www.first.org/cvss/v3.1/specification-document) (the same bands).
- CISA: [Known Exploited Vulnerabilities catalogue](https://www.cisa.gov/known-exploited-vulnerabilities-catalog) (published as JSON).
- GitHub: [Pages limits](https://docs.github.com/en/pages/getting-started-with-github-pages/github-pages-limits) (1 GB, a soft 100 GB a month).
- Other self-hosted products, behaviour only: [Nextcloud's updater](https://docs.nextcloud.com/server/latest/admin_manual/maintenance/update.html), [GitLab's version check](https://docs.gitlab.com/administration/settings/usage_statistics/), [Gitea's update checker](https://github.com/go-gitea/gitea/blob/main/custom/conf/app.example.ini) (`[cron.update_checker]`, on, every 168 hours), [Discourse's release channels](https://meta.discourse.org/t/understanding-discourse-release-channels/264400).

Nothing about this project was sent to any service while reading.
