# 126: Slides, documents and spreadsheets through an office add-on

Status: study and plan, 2026-12-20 (study OF); the product owner answered its seven questions on the same day (section 14). Build waves OF0 to OF9 below. Built so far: the server core (wave OF1, 2026-12-21), and office documents as a kind of item with their routes and MCP tools (wave OF2, 2026-12-27); no screen or setting reaches either yet, and the part cannot be turned on (D58). Their decisions are D31 to D45 and D46 to D59. Wave OF0, the proof, ran on 2026-12-20 against the two real images; its findings are in 4.2a, 5.2 and 5.3 and in decisions D22 to D30 of section 12 (`docs/reports/2026-12-20-wave-of0.md`).
Phase: before 1.0 (the product owner, 2026-12-20, answer 1), after the work 1.0 already needs, by the standing rule that 1.0 work comes first (ADR-055, ADR-056).
Lines: OTH-018, OTH-024, OTH-044 to OTH-052 (new, blueprint 03.13), ARC-091, ARC-092, BLK-067, FIL-027, SEC-501, SEC-502, SEC-532.

## 1. Problem

The product owner asked on 2026-12-20, in their words, paraphrased:

- Kenwerk must support slides, as other wikis do.
- It should use a built-in editor such as Collabora or Euro-Office.
- Both are big programs, so they are **not in the box**. An administrator chooses **Install** for one of them in the administration. After that it works after a restart of Kenwerk, or better, without one.
- A warning says that opening such pages makes Kenwerk slower.
- The Create menu then offers **Slides**, which opens the editor at once.
- The product owner accepts Collabora's licence.

Kenwerk today shows an office file only as a PDF preview (BLK-067, FIL-027, ARC-088 to ARC-094). It decided against editing through WOPI (ARC-092): "If office editing is ever wanted, it is a new study." This is that study. Documents and spreadsheets come with slides, because the engines that edit one edit all three, and the cost is in the engine, not in the kind.

## 2. The recommendation in short

| Question | Recommendation | Where |
|---|---|---|
| Which engine | **Collabora Online** (now named Collabora Office for Web), the free CODE image, pinned by digest. **Euro-Office beside it, marked Experimental** (the product owner, 2026-12-20), contained as far as its image allows; the label goes when it meets gate G, checked again on 2027-06-09. Both behind one interface | 4.2, 4.4 |
| How it connects | WOPI. Kenwerk is the WOPI host, on a listener of its own that only the engine reaches | 5 |
| What a slide deck is | A new kind of item in the page tree, `office`, whose body is one office file kept by the attachments module. An office file already attached to a page can be edited the same way, later | 8 |
| How the browser reaches the engine | Through Kenwerk, which relays a fixed list of the engine's paths on a **second host name** that points at the same proxy and Kenwerk. The same host name does not work for either engine (proved in OF0, D22) | 6.2 |
| What "Install" does | Kenwerk never gets the Docker socket or root (CSL-1000). Install shows the one command for the platform, with the image pinned; on Compose that is `docker compose --profile office-editor up -d office-editor`. The operator also gives the editor a second host name once (D22). Kenwerk finds the engine by itself once it answers. A host helper that runs the command for the administrator comes later, with spec 103's helper | 6 |
| Restart | On Compose and Kubernetes **none**, after the Kenwerk release that carries the add-on is installed: that release already joins the engine's network and opens the WOPI listener, and a change is used within 5 seconds on every node (spec 101). On LXC and packages with the engine in a second container, **one**, because the WOPI listener must move from loopback to the private bridge in `kenwerk.env`; an engine on the same machine needs none | 6.3, 6.4 |
| Cost | Measured in OF0 on small documents (7.1): Collabora 440 MiB at rest, 40 to 50 MiB per open document, 830 MiB with 10 open. Euro-Office about 1 GiB from its start, and almost nothing more for ten small word documents. The Compose service gets 2 GiB and 2 CPUs (Euro-Office 4 GiB). CODE's home mode shows a notice above 10 open documents or 20 connections and refuses nothing | 7 |
| Feature switch | An experimental part, **Office documents** (`office_documents`), off on every installation, held while a node of an older release runs | 6.3 |
| Waves | OF0 proof, OF1 WOPI host (Opus), OF2 the item, OF3 the connection and relay, OF4 screens, OF5 platforms, OF6 attached files, OF7 operations and load, OF8 Euro-Office as an experimental engine (Opus), OF9 Install through spec 103's helper (Opus, after UP6); all before 1.0 | 15 |

## 3. What exists today

Read from `main` at `eb260173` on 2026-12-20.

| Part | Where | What it gives this study |
|---|---|---|
| The rules for optional services | Spec 115 D1 and D2, `internal/app/optional_services_test.go`, `scripts/deploy-check/optional-services-live.py`, the Helm template `kenwerk.optionalService` | A network of its own that only the app shares, no way out, no port, no volume, read-only, no capabilities, limits, not root; a NetworkPolicy without egress. A new service behind a profile is checked without a change to the test |
| Collabora, tried for previews | Spec 115 D7, `TestTheRealCollaboraOpensOfficeFiles` (CI's container job, CODE 26.04.6.2) | Collabora runs read-only, without capabilities, as user 1001, isolating each document with landlock. Its `coolwsd.xml` was read from the image: `home_mode.enable`, `fetch_update_check`, `storage.wopi` in mode `first`, `admin_console.enable`, `lok_allow` empty, macros off |
| Connections set in the administration | Spec 101, `internal/connections` | A helper's address is stored in one row, sealed where secret, guarded by a fresh login and a second factor, and used by every node within 5 seconds without a restart. A typed address goes through `internal/outward`; a private one needs `KENWERK_OUTWARD_ALLOW_PRIVATE` |
| The content policy per answer | Spec 101 behaviour 9, `internal/webui/webui.go` | `frame-src` names the drawing service in force, built per answer. A page loaded after a change frames the new service |
| Capabilities | ARC-071, `GET /system/capabilities`, `web/src/capabilities.ts` | One hook tells every screen what is on. A helper the worker last found not answering counts as off |
| Helper health | ARC-072, task `check-helpers`, table `helper_health` | One row per helper, checked every minute; never blocks `/readyz` |
| Experimental parts | ADR-043, `internal/features/experimental.go` | A part that is off by default, turned on under Administration, Organising. Virus scanner and suggest mode show how a part is held while a node of the previous release runs |
| The relay for editing together | ARC-118 | The binary passes `/collab` to a service on an internal network, WebSocket included, so the installation keeps one address |
| Frames from another origin | ARC-096 to ARC-112, `web/src/components/frame-messages.ts` | One module opens frames, posts to one exact origin and checks every message. The drawing service must be another origin than the public address |
| The PDF viewer in an opaque origin | ARC-097 | A frame `sandbox="allow-scripts"` without `allow-same-origin` on our own host gets no cookies, no session and no API |
| Files and their versions | `internal/attachments`, `internal/storage` | Versions of a file, encrypted at rest, served through one store |
| The virus scanner | Spec 111 (AV1) | A new stored object waits in quarantine until clean, fail closed; no route serves it, to anyone. Per stored object, so older versions still open |
| Office previews | ARC-088 to ARC-094 | `Convert(file) → PDF` through the office helper or Collabora's `convert-to`; one converter per installation (spec 115 D4) |
| Word files | `internal/office` | Writes and reads `.docx` and `.odt` for export and import. The name `office` is taken, so the new module needs another |
| What the console will not do | CSL-1000, spec 054, spec 075 D9 | Never start, stop or restart containers; the server and the worker never hold the Docker socket |
| The update helper | Spec 103, waves UP3 to UP7, not built | An optional program on the host, installed on purpose, that accepts one kind of wish and runs `docker compose` for four named services |
| A second host name | Roadmap 5.10, question 6 (SEC-331) | "It asks every installation for a second host name, which works against installing with one command." The same tension returns here |
| The Confluence importer | Spec 119 | `view-file` becomes a file tile of the imported attachment |
| Cross-origin protection | `internal/httpapi/server.go`, Go's `http.CrossOriginProtection` | A state-changing request whose `Sec-Fetch-Site` is not `same-origin` or `none` is refused, so a page on a sibling host name cannot change anything in Kenwerk |
| Presentation mode | PAG-114, OTH-018 | A page can be shown full screen, one section per heading. "A separate slide format is not needed yet": the product owner now asks for one |

## 4. The engines

Every fact below was read on 2026-12-20 from the vendor's own pages, release notes, licence files and advisories, or from the image itself in spec 115. No source code of either engine was read. Where a fact rests on a forum reply or could not be confirmed, it says so. Collabora's developer documentation (`sdk.collaboraonline.com`) sits behind a check for automated readers and could not be read for this study, as for the study of ARC-089; wave OF0 confirms what depends on it against the real image.

### 4.1 Collabora Online

**What it is.** An office suite in the browser, built on LibreOffice. Since release 26.04 its maker calls it "Collabora Office for Web (formerly Collabora Online)". The maker is Collabora Productivity. The repository counts about 520 contributors, the history of LibreOffice Online included, and the CODE image has about 128 million pulls.

**Editions.**

| Edition | Price | What its maker says |
|---|---|---|
| CODE, the Development Edition | Free | "For testing and home use"; "perfect for testing, home use or small teams, but not recommended for production environments"; the Docker setups are "for testing purposes only". Rolling updates, no SLA, no long-term support |
| Business | About €3.08 per user per month, up to 99 users | Long-term support, an SLA, signed security updates |
| Enterprise | On request, from 100 users | The same, larger |

Neither page forbids CODE in production; both advise against it. A reply on Collabora's own forum (2025-09-23) says "CODE is open source, you're not required to buy support". Kenwerk has no budget (ADR-029), so the free path is CODE, and the guide says plainly what CODE is.

**Limits of CODE.** The forum replies this study first relied on were checked by OF0 on the pinned image (26.04.7.1.1). Two were wrong:

- Home mode (`home_mode.enable=true`) logs a ceiling of 10 open documents and 20 connections but **refuses nothing**: the 11th document and the 22nd connection opened. Above the ceiling the engine shows every connected person a banner that this is an unsupported development edition (7.4).
- Home mode does **not** switch the welcome tour off on this build; the setting `welcome.onboarding.enable=false` does. With both settings no pop-up appeared in 20 seconds. Without home mode the tour appears as well.
- Whether the banner can be avoided without a paid edition was not tested; the replies say it cannot.

Spec 115 D7 already runs Collabora in home mode for previews.

**Licence.** The repository's `COPYING` holds the MPL-2.0 notice; the maker's FAQ says "our code is mostly licensed under the MPLv2". It is a separate program that Kenwerk talks to over HTTP, so its licence does not reach Kenwerk's code (blueprint 02). No separate licence text for the CODE image was found. The product owner accepted Collabora's licence on 2026-12-20.

**Names and marks.** Collabora's trademark policy covers "Collabora", "Collabora Online" and "CODE". Using the names for unmodified binaries, Docker images included, is allowed, and so is describing an integration ("works with Collabora Online") without implying endorsement. A modified build must drop the marks. So Kenwerk names Collabora only in words such as "the office editor Collabora Online", runs the unmodified image, and shows no Collabora logo of its own making.

**Releases and support.** CODE releases about once a month, two or three builds a month in 2026; a major line comes each year (24.04, 25.04, 26.04), and CODE moves to the new line and stops updating the old one. The newest CODE build is 26.04.7.1.1, tagged on Docker Hub on 2026-12-18. The maker supports each major version of the paid editions for three years. `SECURITY.md` lists 26.04, 25.04 and 24.04 as supported, takes reports at a mailing list, and publishes an advisory "within 30 days of the release of the fix". A denial of service alone is fixed as an ordinary bug, without an advisory.

**Security advisories of 2024 to 2026** (GitHub Security Advisories of `CollaboraOnline/online`; dates are when the advisory was published, not when the fix was):

| Published | CVE | Severity | What | Fixed in |
|---|---|---|---|---|
| 2026-11-20 | CVE-2026-130172 | Medium | The content policy could be bypassed through a parameter | 26.04.4.3, 25.04.13.3, 24.04.19.3 |
| 2026-11-19 | CVE-2026-130163 | Medium | Reflected script in the admin console | 26.04.3.3, 25.04.13.3, 24.04.19.3 |
| 2026-10-14 | CVE-2026-110447 | Critical | Command injection in the proxy of the Nextcloud app that bundles CODE, not in Collabora itself | That app, 26.4.303 |
| 2026-09-25 | CVE-2026-55243 | Medium | The author of a comment was not checked | 25.04.11, 24.04.19, CODE 26.04.2 |
| 2026-09-03 | CVE-2026-77276 | High | A conversion without login could run macros | 25.04.12.3, 26.04.2.2 |
| 2026-06-24 | CVE-2026-46499 | Medium | Read-only could be bypassed inside a live session | 25.04.11, 24.04.18 |
| 2026-06-24 | CVE-2026-48164 | Medium | Reflected HTML in `cool.html` | 25.04.11, 24.04.18 |
| 2026-02-05 | CVE-2026-23623 | Medium | Read-only users could download files | CODE 25.04.8.2 and the supported lines |
| 2025-04-15 | CVE-2025-27791 | High | A hostile WOPI host could write any file in the engine | 24.04.13.1 and older lines |
| 2025-03-06 | CVE-2025-24796 | Medium | Code in the jail with macros on | 24.04.12.4 and older lines |
| 2024-08-29 | CVE-2024-45045 | Medium | Script through encoded links | 24.04.6.2 |
| 2024-08-23 | CVE-2024-37311 | High | Certificates of remote hosts not fully checked | 24.04.4.3 and older lines |
| 2024-04-02 | CVE-2024-29182 | High | Stored script through a tooltip | 23.05.10.1 |

Three were left out: two Low ones, and a Medium one of 2025-12-03 in the Nextcloud app that bundles CODE (CVE-2025-66208). What they teach this design:

- Script in the engine's own pages has happened four times in three years. So the engine's pages must never run with Kenwerk's origin (6.2, 9.3).
- Read-only was bypassed twice. So Kenwerk never relies on the engine to keep a reader from writing: every save is checked by Kenwerk against the token's mode and the person's rights at that moment (5.4, D9).
- The conversion route without login ran macros. So the relay never passes `convert-to` (6.2), and macros stay off.
- Some fixed versions, such as 26.04.3.3 and 26.04.4.3, have no CODE tag; they look like builds of the paid editions. A CODE user then waits for the next CODE build. Matching the fixed versions to CODE tags, the advisory came 8 to 86 days after the fixed CODE build. When the report reached the maker is not published, so the time to a fix cannot be measured.

**Sizing, from the maker, not measured here.** The FAQ: "10 users per CPU thread, and 50Mb of RAM per user … with another 1Gb for system, along with around 100kbit of B/W per user". A technical sheet of 2024 says 15 users per thread, which could not be read whole. The official Helm chart asks 4 CPUs and 6 GiB for a production pod. There is no figure per open document. The CODE image for amd64 is 531 MB compressed and 1.94 GB on disk (OF0, 26.04.7.1.1; the Docker Hub page showed about 506 MB).

**Isolation.** Each document runs in its own LibreOfficeKit process in a jail. Older releases needed `SYS_ADMIN` and dropped it after start; since 26.04 landlock jails allow "deployment without extra privileges", and landlock can be made mandatory so that no document runs unsandboxed. Spec 115 ran CODE 26.04.6.2 with `cap_drop: ALL`, a read-only root and landlock.

**Verdict against the security dependency rule** (2026-11-23: maintained with a release under 12 months old, more than one maintainer, widely used, advisories fixed fast):

| Rule | Collabora |
|---|---|
| Release within 12 months | Yes: CODE builds every month, the last on 2026-12-18 |
| More than one maintainer | Yes: a company and hundreds of contributors |
| Widely used | Yes: about 128 million pulls of the CODE image, and the office editor of several large platforms |
| Advisories fixed fast | Fixed in every supported line, with advisories; the time from report to fix is not published, and CODE can trail the paid editions by one build |

**Accepted**, as a separate program, with the update policy of 9.9.

### 4.2 Euro-Office

**What it is.** A fork of ONLYOFFICE Docs. Its README says it is "based on ONLYOFFICE DocumentServer (Ascensio System SIA)" and "not affiliated with or endorsed by Ascensio System". It is "not designed for stand-alone use": it is meant to sit inside another product that stores the files. Its code is at `github.com/Euro-Office`, 37 repositories.

**Who and when.** Nextcloud dates the launch to 2026-03-27; the first stable release came on 2026-06-09 with Nextcloud Hub 26. Nextcloud and IONOS lead it, and the organisation's README lists about a dozen supporting organisations. Its stated aim is a "sovereign office". Its decisions are taken by "who codes, decides" until a steering committee exists. The organisation page shows 12 people; the number of active contributors could not be confirmed.

**Fork point.** Not stated. Its tags run from 9.3.1 (June) to 9.3.10 (19 December; GitHub shows no year, 2026 follows from the series), and ONLYOFFICE released 9.3.0 on 2026-02-24, so it is most likely the 9.3 line. ONLYOFFICE itself has since released 9.4 (May) and 10.0 (October).

**Licence.** AGPL-3.0 with additional terms under its section 7: keep the notices, mark a modified version as based on ONLYOFFICE, no trademark licence, and CC BY-SA 4.0 for content that is not code. It is a separate program, so the AGPL does not reach Kenwerk as long as Kenwerk only talks to it over the network and never ships or loads its code into its own pages (4.5).

**The licence dispute, stated neutrally.** On 2026-03-30 ONLYOFFICE wrote that the project uses its technology "in violation of our licensing terms", because the fork removed a term that asks for its logo to be kept. On 2026-04-17 Nextcloud answered that Euro-Office is "fully compliant with the terms of the AGPLv3", which lets a recipient remove a further restriction. In an update dated 18 August (the page gives no year; 2026 follows from the order of events) Nextcloud wrote that ONLYOFFICE "shared a proposal … accompanied by changes to their license", and that it would update the project's licence headers to match. The licence files of both now hold the same additional terms. No joint statement that the dispute is closed was found.

**Maturity.** Ten releases in six months, two to four weeks apart, each after a release candidate. Images at `ghcr.io/euro-office/documentserver`. The README calls its own builds "community builds for testing and contributing" and offers the signed builds of Nextcloud Office "for production use"; its documentation says its own builds are "not recommended for regulated environments or managed device rollouts". Packages for Ubuntu 24.04, Debian 12 and Fedora 41 come as files of a release, without a package repository. Its security policy (in its `security-advisories` repository) says "Security fixes are applied to the latest released version", aims for an acknowledgement within 5 working days, and shows no published advisory yet. Its release notes list security fixes (TLS checks in 9.3.5, harder conversion and download requests in 9.3.9 and 9.3.10).

**Upstream's security record.** ONLYOFFICE 10.0 fixed 35 to 40 vulnerabilities, among them five that Rapid7 disclosed on 2026-11-16 (a forged session token, code execution through DocBuilder, a path traversal, a command injection from the service user to root, and an export by a view-only user with a blind SSRF). Rapid7 showed them on 9.4. Whether Euro-Office's 9.3 code carries them could not be confirmed either way.

**Protocol.** Its configuration uses ONLYOFFICE's keys: a JWT secret per direction, request filtering of private addresses, and WOPI present but off by default. So an integrator speaks the Document Server API (5.3). The project nowhere states that it keeps that API; that is an inference from its configuration.

**Resources.** "4 GB RAM minimum" and 5 GB of disk for the image. The all-in-one image of the 9.3 line carries nginx, PostgreSQL, RabbitMQ and Redis inside one container (ONLYOFFICE dropped RabbitMQ and the database from its own Community edition in 9.4). Nothing is documented about running it without root, read-only, or without capabilities, and its documentation warns against mounting its configuration folder.

**Verdict against the security dependency rule:**

| Rule | Euro-Office |
|---|---|
| Release within 12 months | Yes |
| More than one maintainer | Yes, an organisation of several companies |
| Widely used | Not yet: six months old, shipped mainly through one product |
| Advisories fixed fast | Unknown: no advisory published, a code base two major lines behind its upstream, which fixed dozens of vulnerabilities since |

And against spec 115 D1: the all-in-one image runs several services in one container and writes to several folders; read-only and non-root are not documented, so rules 3, 4 and 6 cannot be promised. OF0 proved it: they do not hold (4.2a). Its own maker calls the builds "for testing".

**The study recommended waiting. The product owner decided on 2026-12-20 (section 14, answer 5): Euro-Office is installable now, beside Collabora, clearly marked Experimental.** Kenwerk keeps both engines behind one interface (D4), and wave OF8 builds the Euro-Office adapter before 1.0. The four conditions of the study, gate G, now decide when the label **Experimental** goes, not whether the engine may be installed:

- G1. A stable release line of at least 12 months, with releases in the last 3 months.
- G2. At least one published security advisory handled through its policy, or a statement of which upstream fixes it carries.
- G3. An image or package that runs non-root with a read-only root and without capabilities, as spec 115 D1 asks, proved by Kenwerk's live check.
- G4. Its makers no longer call the builds "for testing", or the product owner accepts that, as for CODE.

They are checked again on 2027-06-09, a year after its first stable release, and at every release of Kenwerk that moves the pinned Euro-Office image.

**State on 2026-12-20, after OF0** (9.3.10, `sha256:cf72abbb...`): G1 is not met (first stable release 2026-06-09; tags 9.3.1 to 9.3.10 exist). G2 and G4 were not checked again. G3 is not met: the image starts as root, needs a writable root and five capabilities (4.2a). The label Experimental stays.

### 4.2a Containing Euro-Office until G3 holds

Spec 115 D1 asks six things of an optional service. OF0 ran the pinned image (`ghcr.io/euro-office/documentserver:9.3.10`) through each line, one step at a time. A step passed only when the engine became healthy and two people saved a document in it. What follows is measured.

| Rule of D1 | What Kenwerk does | What remains |
|---|---|---|
| 1. A network of its own, internal, only the app | Kept: the network `office-editor-eo`, internal, which only the app joins; reached by the browser only through Kenwerk's relay (6.2) | Nothing |
| 2. No port, no volume, no secret | No port and no volume | One named exception: the JWT secret, made by `scripts/setup-secrets.sh` (at least 32 characters). The image's start reads it from an environment variable, so it is passed as one; OF8 looks for a way through a file |
| 3. Read-only, tmpfs with sizes | **Not possible.** Its start writes into the application folder itself (the editor's scripts, generated fonts, caches, its data folder) and starts its own PostgreSQL, RabbitMQ, Redis and nginx with folders of their own. A read-only root stopped it after 9 seconds at the first write; tmpfs for `/tmp`, `/run`, `/var/log` and the service homes did not help, and the application folder cannot be a tmpfs because it holds the application | A named exception: a writable root, reset at every start because the container is made again (`docker compose up --force-recreate` in the guide's update step). What was typed since the last save is lost at a restart, as with Collabora |
| 4. No capabilities, no new privileges | `no-new-privileges` kept, `cap_drop: ALL`, and back exactly five: `CHOWN`, `DAC_OVERRIDE`, `FOWNER`, `SETUID`, `SETGID`. Each was left out in turn and the start failed at once (a change of owner, a folder not made, a permission kept, a switch to its own users); `KILL`, which was expected, is not needed. With none added it stops at the first folder. After the start only three root processes (the init, the supervisor and nginx's master) hold the five; every other process holds none | The five capabilities. `no-new-privileges` is required for Euro-Office (D25) |
| 5. Limits | 4 GiB of memory, 512 processes, 2 CPUs: held. It used 1,035 MiB at rest and 1,049 MiB with ten documents and six people (peak 1,238 MiB), far from the limit with blank documents. | Nothing |
| 6. Not root | The image sets no user: its start is root. Its services run as their own users after the start | A named exception: root at start, inside a container with the five capabilities of rule 4, on a network that reaches only Kenwerk |

Beyond D1:

- **The engine's script stays out of Kenwerk's page** (4.5): Kenwerk serves the small host page that loads `api.js` on the second host name (D22). Proved, with the editor working inside it.
- **The callback's address** is fetched only from the engine's own origin (D16, D29).
- **Its request filter** needs no setting: signed downloads and callbacks to Kenwerk's internal address work with the filter at its default. Never `allowPrivateIPAddress` (D30).
- **Its admin panel, its converter route and its DocBuilder route** are not on the relay's list (6.2, D27), as `convert-to` is not for Collabora.
- **Seccomp**: Docker's default profile; no `unconfined`. Proved: it ran with `no-new-privileges` as the only security option.
- **Start time**: healthy after 138 to 147 seconds, so the health check needs a start period of about 150 seconds.

**What remains, said in the administration and the guide:** Euro-Office runs several programs in one container, starts as root with five capabilities and a writable root, has published no security advisory yet, and its makers call its builds "for testing". It reaches nothing but Kenwerk, holds one secret of its own and the tokens of the people in it, and sees the documents open in it.

### 4.3 ONLYOFFICE Docs itself

The product owner named Collabora and Euro-Office, not ONLYOFFICE. Its Community edition is AGPL-3.0 with the same kind of additional terms, dropped its limit of 20 connections in 9.4 (2026-05-19), and its fixes of 10.0.5 reach the Community edition only with 10.1 in 2027. The adapter of OF8 would serve it too, because it speaks the same API; offering it is not part of this plan.

### 4.3a One interface for both engines

`internal/officedocs` holds one interface, `Engine`, and two adapters, `wopi` (Collabora) and `docserver` (Euro-Office). Everything else, the item, versions, tokens, permissions, the scanner, search, the screens and the API, knows only the interface:

| Method | WOPI adapter | Document Server adapter |
|---|---|---|
| `Discover` | Reads `/hosting/discovery`: actions, proof keys, version | Reads its health route and version; no discovery exists |
| `FramePage` | The engine's `urlsrc` for the format and mode, with `WOPISrc` | Kenwerk's host page under the relay, with the signed editor config |
| `OpenToken` | A WOPI access token (5.4) | The same Kenwerk token, carried in the signed config's `document.url` and `callbackUrl`, and a `document.key` from the item and version |
| `Incoming` | The WOPI routes on the WOPI listener | The download route and the callback route on the same listener, checked by the JWT and the token |
| `Save`, not a method (D33): both end in the module's own `Service.Save` | `PutFile` | Callback status 2 or 6: fetch `url` from the engine's origin (D16), then the same save path |
| `Upstream` | Where the relay reaches the engine. The list of what it passes is the relay's own (`internal/officerelay`), Collabora's for now | Euro-Office's list follows with its adapter (OF8) |

Both adapters end in the same `save` of the module, so versions (D8), the scanner (D14), the live right check (D9) and the audit are written once. The tests of the module run against a stand-in for each protocol.

### 4.4 The comparison, and the choice

| | Collabora Online (CODE) | Euro-Office |
|---|---|---|
| Base | LibreOffice | ONLYOFFICE 9.3 |
| Licence | MPL-2.0 | AGPL-3.0 with section 7 terms |
| Age of the line | Since 2015 (as LibreOffice Online), yearly major lines | First stable 2026-06-09 |
| Free for production | CODE: "not recommended", allowed | Its builds: "for testing"; production through a vendor's build |
| Protocol | WOPI, a public standard | ONLYOFFICE's Document Server API |
| Isolation per document | A jail per document, landlock without capabilities | Not documented |
| Fits spec 115 D1 | Proved for editing (OF0), with one named secret, the proof key | No: root at start, a writable root and five capabilities (4.2a) |
| Advisories | Published, with fixed versions in each line | None yet |
| Image | 531 MB compressed, 1.94 GB on disk | 1,036 MB compressed, 4.2 GB on disk; several services inside |
| Formats | Open Document and Microsoft formats | Microsoft formats first, Open Document through conversion |

**Choice (D1): Collabora, through WOPI, as the engine the guide recommends; Euro-Office, through the Document Server API, as a second engine an administrator may install now, marked Experimental until gate G holds** (the product owner, 2026-12-20). One installation runs one engine at a time.

### 4.5 Licences and Kenwerk's code

Both engines are separate programs. Kenwerk talks to them over HTTP and never links, ships or modifies them, so neither the MPL nor the AGPL reaches Kenwerk's code (blueprint 02). Two rules keep it that way, and they are security rules too:

- No engine script ever runs in a Kenwerk page. Collabora is a frame of its own. ONLYOFFICE's API expects the integrator's page to load its `api.js`, which then makes the frame; Kenwerk would serve that small host page on the engine's origin, not its own, so the script never runs with Kenwerk's origin (OF8).
- The Compose file names the vendor's unmodified image by digest. Kenwerk builds no image of an engine.

The guide names the engine's licence and its maker's terms beside the command that installs it, and `docs/dependencies.md` lists the image once it is in `compose.yaml` (OF5).

## 5. The protocols

### 5.1 WOPI, as Microsoft documents it

WOPI is the protocol between an office engine in the browser (the client) and the system that keeps the files (the host). Confirmed from Microsoft's pages:

- **The access token** is opaque to the engine, and "scoped to a single user and resource combination". It must be valid for every right the host grants in `CheckFileInfo`, because the engine may use a view token to edit when `UserCanWrite` is true. Hosts should let tokens expire, and revoke them only when rights change. The token always travels in the address of each call.
- **`access_token_ttl`** is the moment of expiry in milliseconds since 1970, not a duration. Microsoft recommends 10 hours; 0 means unknown and is discouraged.
- **Handing it over.** Tokens never go in the frame's address. The host page posts a form with hidden fields `access_token` and `access_token_ttl` into the frame, which it makes in script, and answers with `Cache-Control: no-cache, no-store`.
- **Locks.** A lock is an opaque string of up to 1024 ASCII characters, not tied to a person, that "expires after 30 minutes unless refreshed". `Lock` on an unlocked file locks it; with the same lock it refreshes; otherwise the host answers `409` with the current lock in `X-WOPI-Lock`. A missing lock header is `400`, a bad token `401`, an operation the host does not offer `501`.
- **Proof keys.** The engine signs each call. The host builds the bytes from the token, the full address in capitals with its query, and `X-WOPI-TimeStamp`, each with a 4-byte length, and checks an RSA PKCS#1 v1.5 SHA-256 signature against the keys in the engine's discovery. A call passes if the proof checks with the current key, or the old proof with the current key, or the proof with the old key, and the time stamp is at most 20 minutes old. Behind a proxy that ends TLS, the signed address is the one the engine called.

### 5.2 What Collabora uses

**Confirmed from Collabora's pages:**

- It needs only three file operations from the host: `CheckFileInfo`, `GetFile` and `PutFile`, and the host must check `X-COOL-WOPI-Timestamp` on `PutFile` (an excerpt of its integration page).
- It calls the host itself, server to server; the browser loads the engine and holds a WebSocket to it. It "requires an uninterrupted network connection" to the documents.
- All people editing one document must reach the same engine, chosen by `WOPISrc`, the address of the file; so one engine serves one document, and the official chart turns autoscaling off because it "breaks the collaborative editing".
- Each document runs in its own jail and LibreOfficeKit process.
- It signs its calls with proof keys: its chart takes an RSA key as `proof_key`, and warns that a key made afresh at each render "breaks WOPI proof".
- Since 26.04: discovery marks view actions `permission=readonly`; a person counts as owner only when the host sends a non-empty `UserId`; `LastModifiedTime` should be ISO 8601; the comparison feature fetches only from the document's own scheme, host and port; it answers `/livez` and `/readyz`; and it has a new endpoint `/cool/mcp`.
- Which hosts it accepts is `storage.wopi` with `alias_groups` (spec 115 read mode `first` as the default: the first host that connects becomes trusted). `net.lok_allow` ships empty, and a document's outside data, media and sounds are held by link-update control with a prompt.

**Proved by wave OF0 against `collabora/code:26.04.7.1.1`** (the full account is in `docs/reports/2026-12-20-wave-of0.md`):

| What | Finding |
|---|---|
| The `CheckFileInfo` fields Collabora reads | The standard ones listed above work; `UserCanWrite` false makes the person read-only, and then no `LOCK` and no `PutFile` reach the host. `DisableExport`, `DisablePrint`, `HideExportOption` and `HidePrintOption` remove the menu entries; `DisableCopy` only changes what the browser's clipboard receives. They are courtesies, not boundaries: what protects a file is what Kenwerk lets the engine fetch and save |
| `PutFile`'s headers | `X-COOL-WOPI-Timestamp`, `X-COOL-WOPI-IsAutosave`, `X-COOL-WOPI-IsExitSave` and `X-COOL-WOPI-IsModifiedByUser`. An autosave carries the token of the person who typed; the save at the end carries the token of the person who left last (D28) |
| The answer for a file that changed outside the session | `409` with `{"COOLStatusCode":1010}`; the engine asks the person to Cancel, Discard or Overwrite |
| `Lock`, `RefreshLock`, `Unlock` | `LOCK` by the first opener, with `X-WOPI-Lock: cool-lock-<16 hex>`; the refresh is a repeated `LOCK` with the same value (every 900 seconds by default), `REFRESH_LOCK` never comes; `UNLOCK` follows the save at the end. Locks are not tied to a person (D28) |
| How often it saves, and when the last person leaves | An autosave about 28 seconds after the last typing (its `idlesave` is 30 seconds); at most one in 300 seconds by default, 5 seconds between uploads; the save at the end about 5 seconds after the last person leaves. Edits since the last save are lost if the engine stops |
| The `postMessage` names | `App_LoadingStatus` (`Initialized`, `Frame_Ready`, `Document_Loaded`), `Doc_Title`, `Doc_LastModifiedTime`, `Action_Load_Resp`, `Doc_PartChanged`, `View_Added`, `Views_List`, `Doc_ModifiedStatus`, `Action_Save_Resp`, `App_TokenExpired`; the host sends `Host_PostmessageReady` after `Frame_Ready`, and `Action_Save`. `Action_Save_Resp` with success does not mean the host stored the file; only a `200` on `PutFile` does. `PostMessageOrigin` is honoured |
| `frame-ancestors` | No engine setting was needed: the relay rewrites the engine's policy and drops its `X-Frame-Options` and `Set-Cookie` (6.2, 9.3) |
| An opaque origin, a path prefix, a WebSocket with another `Origin` | `net.service_root=/office-engine` works for discovery, static files and the WebSocket, and the discovery's addresses carry the prefix. An opaque origin **fails**: the engine's page throws a `SecurityError` while making a hidden frame of its own, which no header repairs. A WebSocket whose `Origin` is the second host name is accepted (D22) |
| The 11th document or the 21st connection in home mode | Both open. The engine shows everyone a banner (7.4, D26) |
| Where the proof key lives | The image ships none and makes none: without a key no call carries a proof. An operator-provided read-only file at `/etc/coolwsd/proof_key` makes every call verifiable, and a new key is found by one refetch of discovery (D23) |
| Memory and processor time per open document, and the image on disk | 40 to 50 MiB and 6 processes per small open document, 440 MiB at rest, 1.94 GB on disk (7.1) |

Findings that change a decision are decisions of their own in section 12 (D22 to D30) and go back to the product owner.

### 5.3 The Document Server API, for Euro-Office (OF8, before 1.0)

Confirmed from ONLYOFFICE's API pages; Euro-Office's configuration uses the same keys:

- The host page loads `api.js` from the engine and calls `new DocsAPI.DocEditor(placeholder, config)`, which replaces the placeholder with a frame. The config names `documentType` (`slide`, `word`, `cell`), `document.url` (the engine downloads the file from there), `document.key` (at most 128 characters of `0-9 a-z A-Z - . _ =`, new after every save, unique on the engine), `editorConfig.callbackUrl`, the person and the rights.
- Everything is signed with HS256 JWT and a secret shared between the host and the engine; the engine signs its download and its callback in `Authorization: Bearer`. Since ONLYOFFICE 10.0 these carry `operation`; Euro-Office 9.3.4 asks for a secret of at least 32 characters.
- The engine posts the callback: status 1 (being edited), 2 (ready to save, with `url`), 3 (save failed), 4 (closed without changes), 6 (force save, with `url`), 7 (force save failed). The host must answer `{"error":0}`. Everyone with the same key shares one session; the file is saved about 10 seconds after the last person leaves.
- **The callback names an address that the host must fetch** (`url`, `changesurl`). Kenwerk would fetch it only from the configured engine's own origin, without redirects, with the size limit of an upload, and refuse every other host (D16). This is the one place where an engine tells Kenwerk where to go.
- The engine has a request filter for private addresses (`allowPrivateIPAddress`, default false). Kenwerk's internal address needs no setting at the default (D30). Rapid7 reported a blind SSRF in this area of ONLYOFFICE; OF8 checks the filter's behaviour.

**Proved by wave OF0 against `ghcr.io/euro-office/documentserver:9.3.10`** (`docs/reports/2026-12-20-wave-of0.md`):

- The engine's download and callback requests carry `Authorization: Bearer <JWT>`. The download token's claims are `payload`, `eo_purpose`, `iat` and `exp`; the callback body arrives wrapped in a `payload` claim.
- Statuses seen: 1 (a person connected or left, with `users`), 2 about 7 to 10 seconds after the last person left (with `url`, saved under the last leaver), 4 (closed without change: nothing to save), 6 after the command `forcesave`. A session that only views downloads the file and sends no callback.
- The command service works with the same JWT: `info` lists the people, `forcesave` gives status 6 and a save, `drop` removes one person.
- The `url` of a callback carries the public host and the relay prefix, `http://<second host>/office-engine/cache/files/data/<key>_<n>/output.docx/output.docx` (D29).
- A document opened in it by two people: both lines were saved. **Spreadsheets and slides did not open** in the pinned image in this harness (the editor's error -85, the converter's exit code 88), not with Kenwerk's blank files and not with the image's own templates. The cause was not found, and a fault of the stand-in is not excluded: the document type, file type, title and key follow the file, and the word document works with the same code. OF8 resolves it first.
- The editor works on the second host name (D22) and fails in an opaque origin: its editor frame, nested in the host page, is refused by `frame-ancestors` there.

### 5.4 What Kenwerk implements

A new module, **`internal/officedocs`**, owns the office items, the tokens, the locks and the adapters of the engines. It reads and writes files only through `internal/attachments`, and asks `internal/permissions` for every decision.

**The WOPI listener.** The WOPI routes answer on a listener of their own, `KENWERK_WOPI_ADDR` (`127.0.0.1:8081` unless set, and never every address: D36). In the Compose service it binds to the address on the engine's network, not to every address: the stand-in of OF0 listened on every address and answered a request from the browser's network too (D27). The public reverse proxy forwards only the main port, so no WOPI route is reachable from the internet. Other helpers on networks the app shares could reach the port, so the network is not the gate: the proof of every call and the token are (5.1, below). A listener that cannot open, or breaks, tries again (D42). It starts with every node of a release that carries OF1, and answers `404` to everything while no engine is set, so turning the add-on on never needs a restart (6.3). The routes are registered through `httpapi.Router` like every other; they carry no session, so each has a comment saying why it is public to that listener, and `Access` is a rule of its own, `wopiToken`, which the module checks.

| Route (WOPI listener only) | Does | Checks |
|---|---|---|
| `GET /wopi/files/{file}` (CheckFileInfo) | Name, size, version, owner, the person and their name, `UserCanWrite`, `PostMessageOrigin` (Kenwerk's public origin), last change in ISO 8601, and export, print and copy off for a token in view mode where the space forbids downloads (BLK-006) | Proof, token, the person's session alive, view right now |
| `GET /wopi/files/{file}/contents` (GetFile) | The bytes of the version the token names: the newest clean one, or a chosen older one for a token made to view that version | As above; a file in quarantine is never served (8.4) |
| `POST /wopi/files/{file}/contents` (PutFile) | A new stored object, under the size limit of uploads | As above, plus edit right now, token in edit mode, the lock if one is held, and `X-COOL-WOPI-Timestamp` against the current version |
| `POST /wopi/files/{file}` with `X-WOPI-Override: LOCK`, `GET_LOCK`, `REFRESH_LOCK`, `UNLOCK`, `UNLOCK_AND_RELOCK` | The lock table, 30 minutes, as 5.1. Collabora refreshes by repeating `LOCK` with the holder's value and never sends `REFRESH_LOCK` (D28) | Proof, token, edit right for every change of a lock |
| `PUT_RELATIVE`, `RENAME_FILE`, `DELETE` | `501`: a new file or a rename goes through Kenwerk's own screens, never the engine | |

**The browser's side**, on the main listener, in a signed-in session:

| Route | Rule | Does |
|---|---|---|
| `POST /api/v1/office/items/{page}/session` | `Object(view)`, session only, never a token (D11) | Makes one access token for this person, this item, this version and a mode (edit when they may edit, else view) and returns the engine's address for the frame, the token and its expiry. The browser posts them into the frame as a form (5.1) |
| `DELETE /api/v1/office/items/{page}/session` | The holder | Ends the person's token when they close the item |

**The token.** 32 random bytes, sent once, kept only as a SHA-256 hash in `office_tokens` with the person, the session that made it, the item, the stored file, the version, the mode and the expiry. It lives at most 8 hours, and never past the absolute end of the session that made it. Every call also asks whether that session is within its idle limit; the engine's calls never count as activity (D41). Every WOPI call looks it up by hash and then:

1. checks the proof (5.1) against the keys of the engine in force, read from its discovery;
2. checks that the session that made it is still alive: logging out, a revoked session or a locked account ends every token at once;
3. asks `permissions.Require…` for the right of the call at that moment, so a right taken away refuses the next call (D9);
4. checks that the file of the address is the file of the token.

A refused call answers `400`, `401` or `404` with no detail, and records `office.call_refused` with the reason code and the name of the file it tried, never the token (D38).

**Locks** live in `office_sessions` (file, its name in the engine, lock, expiry; D31), owned by the module. While an engine holds a lock, an upload of a new version through the API answers `409 office_file_in_use`, so a person never overwrites a live session by accident (built with OF2's upload; until then the time stamp of D35 catches it at the engine's next save). Locks are protocol state that the engine refreshes every few minutes; they are not audited, as presence is not (D12). A lock is not tied to a person (OF0): the engine sends `PutFile` and `UNLOCK` with whichever person's token it picks, so Kenwerk checks a lock by its value, and a `LOCK` with the holder's value is a refresh (D28).

**Saving.** `PutFile` stores the bytes as a new object of the item's file through `internal/attachments`, in one transaction with the audit event `office.file_saved` (who, item, size, whether it opened a new version) and, when it opens a new version, the outbox event `office.version_saved` for watchers and search (8.3). The time stamp guard compares `X-COOL-WOPI-Timestamp` with the current version's time; a mismatch is a conflict, answered `409` with `{"COOLStatusCode":1010}`, and the engine asks the person to Cancel, Discard or Overwrite (OF0). Saving is in the saving class of ARC-233.

**Editing together.** All tokens for one item point at one `WOPISrc`, so the engine puts everyone in one session. Kenwerk records which tokens of the item called `CheckFileInfo`, so it knows who took part in a version. The engine fetches the file once per session, with the first person's token (`GetFile`); a second person causes only `CheckFileInfo`.

**Who saved.** A `PutFile` carries the token of one person in the session. The version records that person as its author and every person with an edit token in that session since the last version as contributors (D10). OF0 confirmed it (D28): an autosave carries the token of the person who typed, and the save at the end the token of the person who left last, so the author is that person and the contributors tell who took part.

**Audit events.** `office.item_created`, `office.session_opened` (who, item, mode), `office.file_saved`, `office.version_restored`, `office.call_refused`; the existing `page.*` events for moving, renaming, trashing and restoring the item; `connection.changed` with the part `office_editor`; and the existing event of the experimental part. Each is in the same transaction as its change.

## 6. Installing from the administration

### 6.1 What "Install" can and cannot be

Starting a container or a service needs the rights of the host. Docker's own guidance says the daemon runs as root and that whoever controls it controls the host. CSL-1000 keeps those rights away from the server and the worker, and spec 103 (principle 2) repeats it for upgrades. So a button in a browser cannot start the engine by itself without a program on the host that holds those rights. The options:

| Option | For | Against | Verdict |
|---|---|---|---|
| A. The Docker socket in the app container | One click | A stolen administrator session, or any flaw in the server, owns the host | **Rejected** (CSL-1000) |
| B. The socket in the backup service or the worker | Not in the process that faces people | Joins the owner of the tables with the host in one process | **Rejected** (spec 103, 4.2) |
| C. A socket proxy container that allows only some Docker calls | Narrower | Creating a container is exactly the call that gives the host away (a container can mount any host folder); the filter would be Kenwerk's own security code over Docker's API | **Rejected** |
| D. A Compose profile that is already in `compose.yaml`, and one command the page shows | No new right anywhere; the image pinned by digest; the operator sees what runs | One command on the host, once | **Chosen for Compose** |
| E. Spec 103's host helper, given a second kind of wish: "start the office engine of this release" | A real button, with the helper's limits | The helper is not built (UP3 to UP7); its allow-list must grow by one named service | **Later**, wave OF9 after UP6 |
| F. Connect an engine the organisation already runs, by its address | Works on every platform, also with the paid editions | The operator runs and secures the engine | **Chosen for every platform** |
| G. Packages and LXC: Collabora's own `.deb` and `.rpm` repositories, and commands the page shows | The maker's packages, a systemd service | Root on the host, once, as for Kenwerk's own package | **Chosen for packages and LXC** |
| H. Helm: a section of Kenwerk's chart, or Collabora's own chart | The cluster's own tools | The cluster's operator applies it | **Chosen for Kubernetes** |

So **Install** is: choose the engine, see the warning (7.3), see the one step for this platform with the image or package pinned, run it, and come back to a page that turns green by itself.

### 6.2 How the browser reaches the engine

The browser loads the engine's pages and holds a WebSocket to it. The engine is an office suite with its own history of script flaws (4.1), so its pages must never run with Kenwerk's origin: a flaw in the engine would then read every page the person may read. The choices:

| Option | How | For | Against |
|---|---|---|---|
| **B. A second host name, relayed by Kenwerk.** **First choice, proved in OF0** | The operator adds a name such as `office.example.com` that points at the same proxy and Kenwerk (the field of 10.1 item 7, or `KENWERK_OFFICE_EDITOR_HOST` to lock it); Kenwerk relays requests for that host, and only the engine's path list, to the engine. Every answer carries `frame-ancestors` naming Kenwerk's public origin (for Euro-Office also the second host) and loses the engine's `Set-Cookie` and `X-Frame-Options` | A real origin of its own, as the drawing service has: the engine's page cannot read Kenwerk's cookie or storage. Works for both engines, with co-editing, saving and download. The engine stays on its internal network: spec 115 D1 holds | A DNS name and a certificate, once; the tension of roadmap question 6. The install is not one command alone |
| C. The same host, an opaque origin | Kenwerk relays the path list under `/office-engine/`, every answer with `Content-Security-Policy: sandbox allow-scripts allow-forms allow-popups allow-downloads` and no `allow-same-origin` | No second host name | **Fails for both engines (OF0).** Collabora's page throws a `SecurityError` while making a hidden `about:blank` frame of its own; Euro-Office's editor frame, nested in the host page, is refused under an opaque ancestor. No header repairs either. **Rejected** |
| B2. A second host name, routed by the operator's proxy straight to the engine | The proxy reaches the engine | Kenwerk carries none of the traffic | The engine needs a network the proxy reaches: an exception to spec 115 D1 rule 1, and the proxy must hold the same path list as Kenwerk's relay. For large installations and Kubernetes ingress only |
| A. The same host and origin, relayed | Plain relay | Simplest | The engine's script would run with Kenwerk's origin. **Rejected** |
| D. The same host on another port | Another origin | No new name | Cookies are not kept apart by port, and many networks block other ports. **Rejected** |

**The relay passes only what the editor needs** (D7): the engine's static files, the page that hosts the editor and the WebSocket of a document. Never `convert-to`, the admin console or its WebSocket, `getMetrics`, `/hosting/*` (discovery stays an internal call of the worker), `/cool/mcp`, or anything not on the list. The list is a constant in the module, pinned to the engine's major line, with a test that a request off the list answers `404`. The relay strips Kenwerk's cookies and `Authorization`, sets `X-Forwarded-*` for the engine, and limits bodies and WebSocket frames. The engine sees every relayed request as coming from Kenwerk, which is on its `post_allow` list: that is why the list matters.

**The measured lists** (D27). One expression per engine, a constant in the module, tested against every path of the editor and against the off-list requests that must answer `404`. Collabora (three formats opened, no editor request denied):

```
^/office-engine/(browser/[0-9a-f]+/[A-Za-z0-9_./-]+|cool/ws|cool/clipboard|cool/.+/download/[^/]+)$
```

Euro-Office:

```
^/office-engine/(web-apps/apps/api/documents/api\.js|[0-9]+\.[0-9]+\.[0-9]+-[0-9a-f]+/[A-Za-z0-9_./-]+|doc/[A-Za-z0-9_.=-]+/c/.*|cache/files/data/[A-Za-z0-9_.=-]+/Editor\.bin/Editor\.bin)$
```

The character classes let `.` and `/` through, so `browser/abcdef/../../hosting/discovery` matches the Collabora expression as text. In the proof it answered `404` only because the stand-in's router redirects an unclean path to its cleaned form, which is off the list; Kenwerk's relay must not rely on that. It refuses, before matching, any path with a `.` or `..` segment, a percent-encoded dot, slash or backslash, or a backslash, and matches the raw path, never a rewritten one. A traversal inside an allowed prefix of the Euro-Office expression was not tried (OF3 tests both).

Off the list, and answered `404` through the relay in the proof: discovery, capabilities, `wopiAccessCheck`, `getMetrics`, `convert-to`, `cool/mcp`, the admin WebSocket and console, `cool/status`, traversals in plain and percent-encoded form, and Kenwerk's own `/api/whoami` and `/wopi/...` asked on the second host name. The second host name answers nothing but the relay's paths.

**Choice (D6, amended by D22): B, the second host name, for both engines.** OF0 proved that C fails, and that a plain relay on the same origin lets the engine's page read Kenwerk's cookie and storage and call its API with the person's session, which is the threat. B2 stays the operator's choice for large installations. The page of 6.4 says it; the product owner allowed the fallback on 2026-12-20 (section 14, answer 3).

### 6.3 Without a restart

A restart is needed only when the definition of the `kenwerk` service itself changes: its environment, its networks or its listeners. So the release that carries the add-on puts everything the add-on needs into that definition, off:

1. `compose.yaml` declares the network `office-editor` (internal) and joins the `kenwerk` service to it, as it already does for `pdf`, `office` and `clamd` whether their profiles run or not.
2. The WOPI listener opens with every node and answers `404` while no engine is set.
3. The relay is a route that answers `404` while no engine is set.
4. The content policy names the engine only while one is set and answers (behaviour 9 of spec 101).

Installing that release is an ordinary upgrade, which restarts as every upgrade does. After it:

1. The administrator turns on the experimental part **Office documents** under Administration, Organising.
2. Under Administration, Instance, **Office editor**, they choose the engine, Collabora Online or Euro-Office (Experimental), and where it runs:
   - **In this Compose project.** The address is fixed in code, `http://office-editor:9980`, and Kenwerk's WOPI address for the engine is `http://kenwerk:8081`. Neither is typed, so neither is an SSRF (D5). The page shows the one command.
   - **A server you run.** The administrator types the engine's address. It goes through `internal/outward` (spec 101 D4): https only, a private address only with `KENWERK_OUTWARD_ALLOW_PRIVATE`. The page shows what to set on the engine (6.4).
3. They type the second host name for the editor (D22, 10.1 item 7), which the operator has already pointed at the same proxy, and save with a code from the authenticator app (spec 101). Every node uses the choice within 5 seconds.
4. The page says **Waiting for the office editor**. The worker asks the engine's discovery at once and then every 30 seconds while it waits (every minute once it answers). When the discovery answers, has the actions Kenwerk needs, and its proof keys read (a Collabora without the key file shows none and never becomes Ready, D23), the state becomes **Ready**, the capability `office_documents` turns on, and the Create menu offers Slides, Document and Spreadsheet on the next load of a page.

The states, shown on the page and in System health:

| State | When | What people see |
|---|---|---|
| Not set | No engine chosen | Nothing; the administrator sees the choice |
| Waiting | Chosen, not yet answering | Nothing; the administrator sees the command again and the last error in words |
| Ready | Discovery answers, keys read | Create offers the three kinds; items open in the editor |
| Not answering | Was ready, missed its last check | Create hides the kinds; existing items show their last version as a download (and as a PDF where a converter is set) with a sentence (8.10) |
| Too old | Its version is older than the one this release pins, or a known advisory names it | Works, with a warning for administrators (9.9) |

**The experimental part is held while a node of an older release runs** (D3), as the virus scanner and suggest mode are: an older node knows neither the item kind nor the tokens.

**Changes to earlier lines this needs:** ARC-069 ("nothing is found by itself") stays: the engine is still chosen by an administrator, Kenwerk only waits for it to answer. Spec 101 D4 stays for typed addresses; the address of the Compose choice is a constant, not a typed value, so D4 does not apply to it (D5).

### 6.4 Per platform

| Platform | Install | Address of the engine | How the browser reaches it | Restart of Kenwerk |
|---|---|---|---|---|
| **Compose** (reference) | `docker compose --profile office-editor up -d office-editor` (or add `office-editor` to `COMPOSE_PROFILES` in `.env` and run `docker compose up -d`). The service is in `compose.yaml` with the CODE image pinned by digest, home mode, the settings of 9.8, the rules of spec 115 D1 (with the proof key file as its one secret, D23) and the limits of 7.2 | Fixed: `http://office-editor:9980` | Kenwerk's relay on the second host name set in the administration (D22) | None |
| **Compose, Euro-Office (Experimental)** | `docker compose --profile office-editor-eo up -d office-editor-eo`, after `sh scripts/setup-secrets.sh` has made its JWT secret (it never overwrites). The service holds the Euro-Office image pinned by digest, the containment of 4.2a (a writable root, five capabilities, root at start) and 4 GiB | Fixed: `http://office-editor-eo` on its own network | Kenwerk's relay on the second host name | None, because the release that carries OF8 already joins the network `office-editor-eo` and reads the secret file when it exists |
| **LXC on Proxmox, bare Linux** | A second container is recommended, so the engine shares nothing with the database. The page shows Collabora's repository and key, `apt install coolwsd code-brand`, and the settings file. Collabora's deb repository is one flat repository; which Debian and Ubuntu releases it supports is not stated, so OF5 tries Debian 13 | Typed, on the private bridge, with `KENWERK_OUTWARD_ALLOW_PRIVATE`, or set in `/etc/kenwerk/kenwerk.env` | Relay; `KENWERK_WOPI_ADDR` bound to the bridge address | None for a typed address; a change of `kenwerk.env` restarts as any change of it does |
| **Packages** | The same as LXC | The same | The same | The same |
| **Kubernetes** | `officeEditor.enabled: true` in Kenwerk's chart renders the CODE image through `kenwerk.optionalService`, with a NetworkPolicy that lets in only the app's pods and lets out only to the app's WOPI port, and a proof key from a Secret (Collabora's chart warns that GitOps tools otherwise make a new key on each render). Or Collabora's own chart (`collaboraonline.github.io/online`), connected as a server you run | Fixed in the chart, or typed | Relay, or the ingress for B2 | None |
| **Azure, AWS, Google Cloud templates** | Not in the templates; connect a server you run | Typed | Relay | None |
| **A server you run, anywhere** | Its own way; the page lists what the engine must allow: Kenwerk's WOPI address in `storage.wopi`, Kenwerk's public origin as the only frame ancestor, macros off, no update checks, `welcome.onboarding.enable=false`, a proof key file | Typed | Relay, or B2 | None |

## 7. Cost, the warning, limits and the load budget

### 7.1 What the engine costs

**Measured by OF0** on the pinned images, 2026-12-20, with blank documents (the real figures depend on content, which OF7's load test measures):

| | Collabora (limit 2 GiB) | Euro-Office (limit 4 GiB) |
|---|---|---|
| Image on disk | 1.94 GB | 4.2 GB |
| At rest | 443 MiB, 9 processes | 1,035 MiB, 94 processes |
| One document open | 480 MiB, 18 processes | 1,029 MiB, 94 processes |
| Three documents | 580 MiB, 30 processes | 1,034 MiB, 94 processes |
| Ten documents | 832 MiB (peak 836), 68 processes, 5.3 CPU seconds | 1,039 MiB, 94 processes, 13.6 CPU seconds |
| Ten documents, five more people in one | 859 MiB, 69 processes | 1,042 MiB |
| Six people typing in one document | 861 MiB (peak 864), 9.1 CPU seconds | 1,049 MiB (96 processes), 8.4 CPU seconds |
| All closed, 40 seconds later | 487 MiB | 1,043 MiB |
| Peak of the cgroup | 878 MiB | 1,238 MiB |

The figures are the cgroup's memory, which counts the file cache; Euro-Office's own accounting (`docker stats`) showed 657 MiB after the run. Collabora's documents were a word document, a spreadsheet and slides in turn; Euro-Office's were all word documents, because its spreadsheets and slides did not open (5.3). All were blank or nearly so.

So Collabora costs about 440 MiB at rest, 40 to 50 MiB and six processes per small open document, and little per extra person; ten documents fit in 2 GiB with room. Euro-Office costs about 1 GiB from the first minute whether or not a document is open, and a small word document adds almost nothing to it; its processes are fixed at about 94. The maker's figures (4.1) were a safe upper bound for Collabora: about 1 GiB for the engine, 50 MiB per person editing, one processor thread per 10 people and about 100 kbit/s per person.

### 7.2 Limits of the Compose service

| | Value | Why |
|---|---|---|
| Memory | 2 GiB | 1 GiB plus 20 people at 50 MiB, the home-mode ceiling |
| Processes | 512 | A process per document and its helpers |
| CPU | 2 | 20 people at 10 per thread |
| tmpfs | `/tmp` 512 MiB, `/opt/cool/child-roots` 1 GiB with `exec`, `/opt/cool/cache` 256 MiB, owned by user 1001 | As spec 115 ran it; scratch folders count against memory |

OF0 ran the service with these values (Euro-Office with 4 GiB, 512 processes and 2 CPUs) and they held; the peak of Collabora's cgroup was 878 MiB. Euro-Office stayed near 1 GiB with ten word documents (peak 1,238 MiB). An operator may raise them, or turn home mode off; home mode stays on by default (section 14, answer 4).

### 7.3 The warning

Truthful, and about the server, because that is what slows: the engine runs on the same machine and takes memory and processor time while documents are open. The words (in `en.json`):

- **On the Office editor section and the Install step** (a warning `Notice` with a title):
  - Title: "Office documents make this server work harder"
  - Text: "The office editor is a separate program that runs beside Kenwerk on this server. Every open slide deck, document or spreadsheet takes memory and processor time, so while people edit them Kenwerk can respond more slowly for everyone. Plan for 2 GiB of memory and 2 processor cores more. Above 10 open documents at once the editor shows everyone a notice that this free edition is for testing."
- **In the Create menu**, under each of the three kinds, a muted second line: "Opens in the office editor, which is slower than a page."
- **In the experimental parts list**: "Slides, documents and spreadsheets, edited in an office editor that runs beside Kenwerk. It needs the office editor installed, and makes the server work harder."

There is no warning when a person opens an item: the product owner chose the warning at install, on the section, and the one line in Create (2026-12-20, section 14, answer 2).

- **When Euro-Office is chosen**, a second warning `Notice` under the first:
  - Title: "Euro-Office is experimental"
  - Text: "Euro-Office is young, and its makers call these builds meant for testing. Kenwerk keeps it on a network that reaches only Kenwerk, but it runs several programs in one container and may need more rights inside it than other helpers get. Collabora Online is the engine we recommend."

### 7.4 Limits

| Limit | Default | Where |
|---|---|---|
| Size of a file opened for editing | The upload limit (100 MiB by default, set in the console), and the engine's own | Kenwerk refuses `PutFile` past it |
| Open documents and connections | 10 and 20 (home mode) | The engine, as a notice only: above the ceiling it still opens the document and shows everyone a banner (OF0, D26). A hard cap needs Kenwerk to count open items itself and offer the download |
| Access token | 8 hours, never past the session | 5.4 |
| Lock | 30 minutes unless refreshed | 5.1 |
| Text taken for search | 1 MiB of text per version, from at most 50 MiB unpacked and 2,000 parts of the archive | 8.5 |
| Sessions per person | 5 open tokens per person; a sixth ends the oldest | Keeps a tab left open from holding many |
| Files the engine reads or saves at once | A quarter of the pool of requests per node, at least one; more wait up to 15 seconds and then get `503` | Slow files never take the places of people who save (D43) |

### 7.5 Load budget

**The database** (ARC-233, ARC-238; the 4x headroom of blueprint 04.8 is about database work):

| Action | Class | Queries | Writes |
|---|---|---|---|
| Opening an item (making a token) | Reading | 31 | 3 (token, session of the file, audit) |
| `CheckFileInfo` | Reading | 13 | 1 at the first call of a token (who took part) |
| `GetFile` | Places of its own (D43) | 11, plus the file from storage | 0 |
| `PutFile` | Places of its own (D43) | 78: every check runs before the body and again in the transaction, and the version goes through the same save as an upload. 73 when it replaces the version before (D50), with the virus scanner on or off | those of an upload, plus the row of the version, the date of the item and 1 audit event |
| Lock calls | Saving | 21 | 1 |
| A refused call | Reading | at most those of `CheckFileInfo` | 1 audit event, at most 10 a minute per node for each person and 10 for all callers without a token, plus one that counts the rest (D38) |
| Worker: engine check | Background | 1 | 1 (`helper_health`) |
| Worker: text for search | Background | 2 | 1 |

The numbers for the engine's calls were measured in OF2, transaction statements included, and `TestTheCallsOfTheEngineKeepToTheirNumberOfQueries` and `TestASaveThatReplacesAVersionKeepsToItsNumberOfQueries` hold them. They do not grow with the people in a session. At the home-mode ceiling (20 people in 10 documents), with an autosave every few minutes per document (OF0: one about 28 seconds after typing stops, and by default at most one in 300 seconds), that is a few queries per second: a rounding error beside the measured capacity, and inside the 4x room. OF7 proves it with a load test and adds the routes to `internal/app/query_budget_test.go`.

**The host** is the real cost (7.1). The engine's limits are a hard cap, so Kenwerk keeps its own share whatever the engine does.

**The relay** on the second host name copies the engine's traffic, about 100 kbit/s per person: at 20 people about 2 Mbit/s and 20 WebSockets, each a goroutine. OF7 measures its processor time.

## 8. The data model

### 8.1 Page kind, attachment, or both

| Option | For | Against |
|---|---|---|
| A. An attachment only: an office file on a page, with "Edit" | Uses the files of today | No "Slides" in Create; a deck has no place of its own in the tree, no title, no permissions of its own |
| B. A kind of item only | Create offers Slides; the item has the tree's permissions, trash, history, watching, search | An office file already attached to a page, or imported, cannot be edited |
| **C. Both, on one store** | Create makes an item; a file on a page opens the same editor; both are files of `internal/attachments` | Two ways in to one editor |

**Choice (D2): C.** The item is built first (OF2); editing an attached file comes after (OF6).

### 8.2 The office item

- A new value of `pages.kind`: `office`. Create offers it as three entries, **Slides**, **Document** and **Spreadsheet**, which differ only in format; the tree shows each with its own icon.
- The module owns `office_items`: the page, the format (`presentation`, `text`, `spreadsheet`), and the attachment that holds the file. The page has no body of its own.
- A new item starts from a blank file in the Microsoft format (`.pptx`, `.docx`, `.xlsx`), which most people exchange (D13). Kenwerk writes the three blank files with its own code, as `internal/office` already writes `.docx`, and tests them against both engines in OF2 (OF0: Collabora opens the hand-made blanks of all three kinds; Euro-Office opened the word one only; a fault of the stand-in is not excluded, see 5.3). An Open Document file uploaded through the API keeps its format.
- The migration (expand, placeholder numbers after `0116`) adds `office` to the `CHECK` of `pages.kind`, the `office` branch to every `perm_*` function that names kinds (an office item follows the rule of a page), `office` to the filter of searchable kinds of migration `0028`, and the table `office_items` (`office_tokens` and `office_sessions` came with OF1, D31). N and N+1 run together: N does not know the kind, so the experimental part is held until no node of N runs (D3), and N hides rows of a kind it does not know, which OF2 tests in the upgrade job.

### 8.3 Versions

Every `PutFile` stores a new object; an engine saves by itself every few minutes, so not every save can be a version. **A save opens a new version (D8) when:**

- it is the save at the end, when the last person leaves; or
- a person pressed Save in the engine; or
- 30 minutes passed since the last version; or
- the item has no version from this session yet.

Any other save replaces the working copy: the object of the previous save of the same session is removed once the new one is stored. So storage holds the versions plus one working copy, and History holds versions people can name. Each version records its author and contributors (5.4).

History (8.9, 10.4) lists the versions newest first: who, when, size. A version opens in the editor in view mode, with a token made for that version, or downloads. **Restore** makes the chosen version the newest, as a new version, recorded as `office.version_restored`; while a session is open it answers `409 office_file_in_use`. Versions of an office file cannot be compared word by word; History says so.

### 8.4 The virus scanner

With the part Virus scanner on (spec 111), every stored object waits in quarantine until clean, and no route serves it, the engine included (spec 111 D5). That raises one case: a session saved version 5, everyone left, and version 5 still waits. A new person opening the item must not get version 4, or their save would silently drop version 5.

**Choice (D14):** opening an item for editing waits while its newest object waits: the page says **Being checked for viruses** and opens by itself when the scan is clean, usually within seconds. While people are in a session, nothing changes for them: the engine holds the document. When the newest object is rejected, the item says **Rejected by the virus scanner**, and opens the last clean version in view mode, with a sentence that an editor may continue from it, which makes a new version. Turning the part off releases waiting objects as spec 111 D8 says.

### 8.5 Search

A worker job reads the text of each new version: the text runs of the slides and their notes, of a document, or the shared strings and cell text of a spreadsheet. It is small code of our own over `archive/zip` and `encoding/xml`, with the limits of 7.4 against archives that unpack to far more than they are, the same kind of guard `internal/office` keeps for Word files. The text becomes the item's body for search, with its title; search shows the item with its icon. No dependency (dependency rule of 2026-11-04: small, not security-critical code is written here). A version that waits for the scanner is read once it is clean.

### 8.6 Export, import, publishing

- **Space export** (HTML, Markdown): the item becomes a short page with its title and a link to its file, and the file of its newest version goes into the files of the export. **PDF export**: the item's newest version through the office converter when one is set (ARC-088), else a page with the title and the name of the file.
- **Markdown import** knows no office items; a `.pptx` in an import becomes an attachment, as today.
- **Confluence import** (spec 119): an imported office file stays a file of its page, under `view-file`, and can be edited from its tile once OF6 lands. No page is turned into an office item (D15).
- **Public sites and public links** never reach the engine (D11): an office item shows its title, the PDF of its newest version where a converter is set, and the download.
- **Templates**: an office item cannot be a template in these waves.

### 8.7 Backup and restore

Nothing new: the rows are in the database and the files in storage, which every backup holds (spec 054). The engine keeps nothing of its own but what is open. A restore ends every token, because their rows are replaced, and work typed since the last save is lost; the restore's warning gains a line that open office documents close.

### 8.8 Trash, archive, copy and move

An office item is trashed, restored, archived, moved and copied as a page. A copy copies the file's newest clean version as the copy's first version; a waiting version is copied as waiting (spec 111 D9). Moving to another space keeps the file. Trashing ends the item's tokens at once.

### 8.9 Permissions

| Who | Gets |
|---|---|
| May view the item | A view token: the engine in read-only mode, History, the download unless the space forbids downloads |
| May edit the item | An edit token |
| May add pages in the space, with the part on and the engine ready | Create offers the three kinds |
| A guest | As for pages of that space |
| A public link, a public site | Never the engine (8.6) |
| An API token | Create, read, list versions, download, upload a version, restore; never a session in the engine (D11) |

Restrictions on the item work as on a page. Every decision is `permissions.Require…` in the module, and lists go through `perm_*` (CLAUDE.md).

### 8.10 When the engine is down

- **Create** hides the three kinds, because the capability is off (ARC-071).
- **An existing item** shows a `Notice`: "The office editor does not answer at the moment. You can download the last version." with Download, and the PDF of the last version where a converter is set. History still works.
- **A session that is open** loses its WebSocket; the engine's page says so in its own words. What was typed since the engine's last save is lost; the guide says how often it saves (OF0). When the engine returns, people open the item again.
- `/readyz` never depends on the engine (ARC-072).

## 9. Security

### 9.1 Threat model

**Attackers and their tools:**

| Who | Can | Aim |
|---|---|---|
| A member who may upload or edit | A crafted office file, opened in the engine by a colleague | Code in the engine; then what the engine reaches |
| A reader who may only view | A view token and the engine's own interface | Write the file anyway (the engine bypassed read-only twice, 4.1), or take it out where downloads are forbidden |
| Someone who took over the engine | Calls to Kenwerk's WOPI listener, answers to the browser | Read or write files beyond the open ones; script in Kenwerk's origin |
| Someone who steals a token | The token, from a log, a proxy or the engine | Read or write that one file |
| A page on a sibling host name | Requests from the browser | Change something in Kenwerk with the person's cookie |

**What the engine holds and reaches, by construction:**

- It reaches Kenwerk's WOPI listener and nothing else: not the database, not the internet, not another helper (its network of 6.4, internal; the Helm NetworkPolicy of 6.4).
- It holds no secret of Kenwerk's: no token of Kenwerk's own, no database address, no key. It holds the tokens of the people in its sessions, each good for one file, for at most 8 hours, and only while that person's session and rights last.
- It sees the documents that are open in it, and what people type.

**What a taken-over engine can still do:** read and write the files open in it, through tokens it was given, within their rights; answer the browser with hostile pages, which run in the engine's separate origin, never in Kenwerk's (9.3); use its CPU and memory up to its limits. Everything it writes is a new version that people can see and restore, goes through the size limit, and waits for the virus scanner when that is on.

### 9.2 Network isolation

The Compose service is meant to keep every rule of spec 115 D1 on the second host name, because the browser reaches the engine through Kenwerk. One rule has its one named exception: the proof key. The image ships none and makes none, so without a read-only secret file at `/etc/coolwsd/proof_key` no call can be verified (D23). The others hold, proved on the pinned image (D24): its own internal network, no port, no volume, read-only with tmpfs, no capabilities with Landlock as the jail, limits, and user 1001. `TestEveryOptionalServiceIsKeptApart` checks it by itself; `optional-services-live.py` gains the proof that it reaches only `kenwerk:8081` and nothing on the internet. One rule must be named, not loosened: the engine calls the app (the WOPI listener), as the service for editing together already does; in Helm that is an egress rule to the app's pods on the WOPI port only. Option B2 needs a named exception to rule 1, which the operator takes on with that choice.

The engine's own settings close what it would reach by itself: no update checks, no remote configuration, `lok_allow` empty, `storage.wopi` naming only Kenwerk's WOPI address (never mode `first`), and the admin console off.

### 9.3 Frames and the content policy

- **Kenwerk's own pages** keep `frame-ancestors 'none'` and `X-Frame-Options: DENY`. Nothing changes there.
- **`frame-src`** names the engine only while an engine is set and ready: the second host name (D22). It is built per answer, as for the drawing service.
- **The frame**: `sandbox="allow-scripts allow-forms allow-popups allow-downloads allow-same-origin"`, which is safe because the origin is a second host name of its own (ARC-105); never `allow-top-navigation` (ARC-109). OF0 proved the editor and a download in a frame so sandboxed; OF3 tests whether printing needs `allow-popups` and drops it if not.
- **Every relayed answer** carries a `frame-ancestors` that names only Kenwerk's public origin, whatever the engine itself sends, and loses the engine's `Set-Cookie` and `X-Frame-Options`. For Euro-Office the list also names the second host name, because its editor is a frame inside the host page, which is itself on the second host, and the browser checks every ancestor (D29).
- **Messages** go through `frame-messages.ts` with the exact origin of the second host name (ARC-111, ARC-112), and the module checks `source` against the frame it opened. Collabora honours `PostMessageOrigin`, so the editor's messages carry the second host as their origin and Kenwerk's public origin is what the host page may post to.

- **The cross-origin guard**: a state-changing request from the engine's origin to Kenwerk is refused by `http.CrossOriginProtection`; the engine never calls Kenwerk's main API from the browser.

### 9.4 Tokens and their lifetime

As 5.4: 32 random bytes, kept hashed, bound to person, session, item, file, version and mode, at most 8 hours and never past the session; every call checks the session and the right live. **The window of a taken right (D9):** a right taken away refuses the next WOPI call of that person. But the engine keeps the document in memory, and what that person typed before may still be saved by another person's token. To cut someone off at once, the owner removes their right and the item ends its session: the file gets a new name in the engine, so Kenwerk refuses every token made before for good and the engine's next save fails, and everyone who still may opens the item again at once, in a new session on the last saved version (D32). This is the part for the Opus review of OF1.

### 9.5 Sizes

`GetFile` and `PutFile` stay within the upload limit set in the console; `PutFile` reads at most that many bytes and refuses the rest with `413`. The text reader of 8.5 has its own limits. The engine's own file limit is set to the same value.

### 9.6 Viruses

8.4. Every saved object is a new stored object, so the scanner sees it as any upload.

### 9.7 SSRF

- The Compose address of the engine and Kenwerk's WOPI address are constants (D5). A typed address goes through `internal/outward`.
- Kenwerk fetches from the engine only its discovery, from the configured address, without redirects.
- Kenwerk never fetches an address the engine names, with one exception in OF8: the Document Server's callback names the saved file's address, which Kenwerk fetches only when its origin is the configured engine's, without redirects, within the size limit (D16).
- `WOPISrc` is Kenwerk's own internal address, made by Kenwerk.

### 9.8 Macros and outside content

Macros stay off (`security.enable_macros_execution=false`). Outside content in a document is not fetched (`lok_allow` empty). The relay never passes `convert-to`, whose conversion without login ran macros once (4.1). Settings of the Compose service, as spec 115 D7 with three changes: `storage.wopi[@allow]=true` with Kenwerk's WOPI address as its only host, home mode on, and the frame ancestor of 9.3.

### 9.9 Updates

- `compose.yaml` and the chart pin the CODE image by digest; Renovate proposes each new CODE build; CI runs the real engine against the change (OF5).
- **The rule of 2026-11-23 applied to an engine Kenwerk does not build:** when an advisory of High or Critical names the pinned version and a fixed CODE build exists, Kenwerk ships a release that pins it within 7 days. When the fix exists only in the paid editions, the release notes and the Office editor section say so, with the advice to update as soon as CODE has it.
- The Office editor section shows the engine's version from its discovery, and the state **Too old** (6.3) when it is older than the version this release pins.
- An operator who connects their own engine keeps it current themselves; the section says so.

### 9.10 What OF1's Opus review reads

The token lookup and its checks, the proof check, `PutFile` with the lock, time stamp and quarantine, the version rule, the session end of 9.4, the relay's path list and headers, and the content policy per answer. The functions are named in OF1's report.

## 10. The screens

Every screen follows `docs/design/README.md` and, once wave UI1 lands, the components of ADR-059. No new frame. Each screen gets its pictures in `web/e2e/0-design.spec.ts`, in light, dark, narrow and right-to-left.

### 10.1 Administration, Instance, Office editor

A new section in the Instance group (`views/admin-sections.ts`, width `column`), for system administrators to change and administrators to read (spec 101).

From top to bottom (`SettingsSection`):

1. **Title** "Office editor", with the introduction: "Edit slides, documents and spreadsheets in Kenwerk, with an office editor that runs as a separate program." and a guide link.
2. **The warning** of 7.3, a warning `Notice` with its title, always shown.
3. **While the experimental part is off**: an information `Notice` that says to turn on Office documents under Administration, Organising, with a link; the rest shows muted (ADM-094).
4. **Engine**: `ChoiceTiles` with two tiles. **Collabora Online**, with the muted line "LibreOffice in the browser. Recommended. Free edition for testing and small teams; supported editions from Collabora." **Euro-Office**, with the status mark **Experimental** in words beside its title (`.lozenge`) and the muted line "Based on ONLYOFFICE. Young; its makers call these builds meant for testing." Choosing it shows the second warning of 7.3. The Euro-Office tile appears with wave OF8; until then it is absent, not disabled. Once gate G holds, a release drops the mark.
5. **Where it runs**: `ChoiceTiles`: **In this Compose project** ("Kenwerk starts nothing itself: you run one command on the server.") and **A server you run** ("Give the address where Kenwerk reaches it."). The Compose tile shows only on an installation whose worker reports the Compose platform (spec 118).
6. **For a server you run**: the field **Address of the office editor**, and below it, as facts, Kenwerk's WOPI address that the engine must allow and Kenwerk's public origin as the only frame ancestor, each with Copy.
7. **The second host name**, shown whenever an engine is chosen: the field **Address people use for the editor**, such as `https://office.example.com`, another origin than Kenwerk's (one check, as for the drawing service).
8. `SaveReset`, with the second factor in the form (`ConfirmFields`).
9. **Install** (after saving, while the state is Not set or Waiting): a heading "Install the office editor", the step for this platform as a code block with **Copy**, the licence in one line ("Collabora Online is free software under the MPL-2.0, from Collabora Productivity. Its free edition is meant for testing and small teams.") and the state line below it.
10. **State**: one line with a status mark in words: **Waiting for the office editor** (with the last error in words, never an address), **Ready**, version 26.04.7.1, **Not answering since 14:02**, or **Too old**. While waiting, the line updates by itself every 10 seconds.

States of the section: Loading (framed placeholder), Failed (`ErrorNote`), read-only for administrators (controls muted), locked by the environment (`KENWERK_OFFICE_EDITOR_URL` set: the notice of spec 101).

### 10.2 The experimental part

A row in the existing list under Administration, Organising: **Office documents**, with the text of 7.3 and a `Switch`; held with its reason while an older node runs.

### 10.3 Create

The Create menu and the add button of the tree (SPC-112) list the kinds of item, a line, then folder. Slides, Document and Spreadsheet join the kinds after Database, each with its own icon (three new line drawings in `components/icons.tsx`) and the muted line of 7.3, only while the capability is on. Choosing one asks for nothing: it makes the item with the title "Untitled slides" (or document, spreadsheet) in the current place, opens it in the editor, and puts the focus in the engine; the title is renamed in the header row or the engine's own file name, which Kenwerk takes as the title on save (OF0 confirms the engine reports a rename; else only Kenwerk's header renames).

### 10.4 The office item

The **Focus** frame (top bar, sidebar, `main.focus` without the reading column), as the editor of pages: top bar and sidebar stay, as Rail keeps the global navigation in view (design standard, The decision).

- **Header row** (PAG-140): breadcrumbs at the start; at the end who else is in the document (`PresencePeople`, from the tokens of the item), Share joined to Copy link, and More (Download, History, Move, Copy, Archive and Delete, Watch). No Edit button: the editor is always there, in the mode the person may use. A status mark "View only" in words for a view token.
- **The engine's frame** fills the rest of the room, without the reading column, and with a title for screen readers ("Slides editor: <title>"). The engine has its own row of tools; Kenwerk adds none.
- **States**: Loading (a framed placeholder in the shape of slides, NAV-177); **Being checked for viruses** (a centred block that opens by itself); **Rejected by the virus scanner** (a warning `Notice`, the last clean version in view mode); **The office editor does not answer** (8.10); **The office editor is full** (only if Kenwerk itself refuses past a ceiling it counts, because the engine refuses nothing, D26: "The office editor has as many documents open as it may. Try again in a few minutes, or download the file."); No permission (`PageRefused`).
- **Comments**: the engine's own comments live inside the file. Kenwerk's page comments are not offered on an office item in these waves (section 14, answer 6).

### 10.5 History of an office item

The panel at the end side (as `EditHistoryPanel`): versions newest first, each with picture and name of the author, contributors as "and 2 others" with `Explain`, the time, and the size; a row opens the version in view mode in the frame; More holds Download and Restore (`ConfirmDialog`, which repeats "Restore this version"). A muted line: "Versions of office files cannot be compared word by word."

### 10.6 A file on a page (OF6)

The file tile's menu of an office file gains **Edit in the office editor** for someone who may edit the page, and **Open in the office editor** in view mode for a reader, while the capability is on. It opens the same frame in a `Dialog` the size of the window, with Close; saving makes a new version of the attachment.

### 10.7 Pictures

`OfficeEditorSection: not set`, `…: Euro-Office chosen` (its mark and second warning), `…: waiting`, `…: ready`, `…: locked`; `CreateMenu: with office kinds`; `OfficeItemView: editor` (with a stand-in frame), `…: view only`, `…: being scanned`, `…: not answering`, `…: full`; `OfficeHistoryPanel`; `FileTile: office edit entry`.

## 11. Through the API and MCP

Every feature is reachable through the API (rule of 2026-11-17, ADR-059 point 6).

| Route | Rule | Scope | Does |
|---|---|---|---|
| `POST /api/v1/spaces/{id}/office-items` | add pages in the space | `page:write` | Make an item. In the address: `title`, `parent_id`, and either `format` (`presentation`, `text` or `spreadsheet`) for a blank one or `filename` for one that starts with the file in the body |
| `GET /api/v1/office/items/{id}` | `Object(view)` | `page:read` | Title, format, place, newest version, state (waiting, rejected) |
| `GET /api/v1/office/items/{id}/file?version=` | `Object(view)` | `page:read` | The bytes of the newest clean or a chosen version, as a download |
| `PUT /api/v1/office/items/{id}/file?filename=` | `Object(edit)` | `page:write` | The body becomes a new version; `409 office_file_in_use` while a session holds a lock |
| `GET /api/v1/office/items/{id}/versions` | `Object(view)` | `page:read` | The versions |
| `POST /api/v1/office/items/{id}/versions/{number}/restore` | `Object(edit)` | `page:write` | As 8.3 |
| `GET /api/v1/office/items/{id}/text` | `Object(view)` | `page:read` | The text read for search, for assistants |
| `POST`/`DELETE /api/v1/office/items/{id}/session` | session only | none | 5.4. Opening sends `tab` and, to view an older one, `version`; closing sends `token` |
| `GET /api/v1/admin/connections` | as spec 101 | `admin:read` | Gains the part `office_editor`: engine, where it runs, address, public address, `source`, `locked` |
| `PUT /api/v1/admin/connections/office-editor` | as spec 101 | `admin:write`, session | `engine`, `placement` (`compose` or `server`), `url`, `public_url`, `code` |
| `GET /api/v1/admin/office-editor/state` | administrator | `admin:read` | The state of 6.3, the engine's version, the last error code |

MCP: tools to make an item, read its text, list its versions, and upload a version (the approval class for a change, spec 096). They are offered while the part is on.

## 12. Decisions, taken on the product owner's behalf on 2026-12-20, open to being overruled

- **D1. Collabora through WOPI, recommended; Euro-Office through the Document Server API, installable now and marked Experimental until gate G holds** (4.4). The study recommended waiting for Euro-Office; the product owner decided otherwise on 2026-12-20 (section 14, answer 5). One engine per installation at a time.
- **D2. An item kind and attached files, on one store** (8.1), the item first.
- **D3. An experimental part, `office_documents`, off on every installation**, held while a node of an older release runs (ADR-043, ADR-056 answer 2).
- **D4. One interface for engines** in `internal/officedocs`: discovery, the address of the frame, tokens, saving. WOPI is the first adapter, the Document Server API the second.
- **D5. The Compose choice uses constant addresses**, so no typed address is involved and spec 101 D4 does not apply; a typed address keeps D4.
- **D6. The browser reaches the engine through Kenwerk's relay, on a second host name** (6.2; amended by D22: the same host in an opaque origin does not work).
- **D7. The relay passes a fixed list of paths** and never `convert-to`, the admin console, metrics, discovery or `/cool/mcp`.
- **D8. Autosaves become one version** per session end, explicit save, or 30 minutes (8.3).
- **D9. Rights are checked on every WOPI call**; a removed right refuses the next call, and the owner can end an item's session at once (9.4).
- **D10. The author of a version is the person of the saving token; contributors are listed** (5.4). With Collabora the saving token is the typist's for an autosave and the last leaver's for the save at the end (D28).
- **D11. No engine session through an API token, a public link or a public site.**
- **D12. Locks are not audited**, as presence is not; every save is.
- **D13. New items in the Microsoft formats**, written by Kenwerk's own code.
- **D14. Opening waits for the scanner** (8.4).
- **D15. The Confluence importer keeps office files as files**; they are editable from their tile once OF6 lands.
- **D16. Kenwerk fetches an address an engine names only for the Document Server adapter** (OF8), only from the engine's own origin.
- **D17. Home mode on by default** in the Compose service, with `welcome.onboarding.enable=false`: no prompts, and a ceiling of 10 documents that is a notice and not a block (the product owner, 2026-12-20, section 14, answer 4; D26).
- **D18. The WOPI routes answer only on a listener of their own**, never through the public proxy.
- **D19. Install never gets the Docker socket or root**; the button shows the step, and spec 103's helper may run it later (OF9).
- **D20. The label Experimental on Euro-Office** shows on its tile, in the state line, in System health and in the guide, and goes only in a release whose notes show gate G met (the product owner, 2026-12-20, section 14, answer 5).
- **D21. Euro-Office is contained, and what remains is said** (4.2a): every exception to spec 115 D1 it needs is named with its reason in `optional_services_test.go` and proved live; nothing else is loosened, and Collabora keeps every rule but the one secret of D23. OF0 measured the list: D25.
- **D22. The browser reaches the engine on a second host name, for both engines** (6.2). Proved in OF0: the same host in an opaque origin fails for both, and a plain relay on the same origin lets the engine's page read Kenwerk's cookie and storage and call its API with the person's session. The relay on a second host name works for both and keeps Kenwerk's cookie out of reach. The product owner allowed this fallback on 2026-12-20 (section 14, answer 3). The install asks the operator once for a DNS name and a certificate; the administration says so. The name is a connection setting (the field of 10.1 item 7), used on every node within 5 seconds without a restart; `KENWERK_OFFICE_EDITOR_HOST` is its form locked by the environment. OF3 checks that Kenwerk's session cookie is not shared with it.
- **D23. Collabora's proof key is one read-only secret file**, `/etc/coolwsd/proof_key` (an RSA key in PEM form), made once by `scripts/setup-secrets.sh` (never overwritten) and mounted read-only. The image ships none and makes none, and without it no call carries a proof. The host refetches discovery once when a signature does not verify, rate-limited, which carries a rotation (proved: one refetch, then every call verified). Collabora is not Ready while its discovery lists no key. This is Collabora's one named exception to D1 rule 2.
- **D24. Collabora keeps every other rule of D1**: read-only root with three tmpfs, `cap_drop: ALL` with nothing added, `no-new-privileges`, user 1001, 2 GiB, 512 processes, 2 CPUs. The jail of each document is Landlock with seccomp; OF5's live check proves that the engine reports Landlock in use, and the guide names the kernel requirement.
- **D25. Euro-Office's measured exceptions** (4.2a): root at start, a writable root, the five capabilities `CHOWN`, `DAC_OVERRIDE`, `FOWNER`, `SETUID` and `SETGID`, and its JWT secret in an environment variable. `no-new-privileges` is required for Euro-Office. Nothing else is loosened: internal network, no port, no volume, default seccomp, 4 GiB, 512 processes, 2 CPUs. Healthy after about 150 seconds.
- **D26. The home-mode ceiling is a notice, not a refusal** (7.4). The 11th document opens and everyone sees a banner; the warning of 7.3 no longer says that at most 10 documents can be open. The welcome tour needs `welcome.onboarding.enable=false` as well. If a hard cap is wanted, Kenwerk counts open items itself.
- **D27. The relay's path lists are measured** (6.2): one expression per engine, a constant in the module; everything else answers `404`, paths with dot segments or encoded slashes are refused before matching, and the second host name answers nothing but the relay's paths. The WOPI listener binds to the address on the engine's network, not to every address.
- **D28. Collabora's lock, save and conflict rules**: a `LOCK` with the holder's value is the refresh, and `REFRESH_LOCK` never arrives; locks are not tied to a person; an autosave carries the token of the person who typed and the save at the end the token of the person who left last, so the author of a version is that person and the contributors (D10) tell who took part; a stale time stamp is answered `409` with `{"COOLStatusCode":1010}`.
- **D29. The Document Server callback's address**: its `url` carries the public host and the relay prefix, so Kenwerk uses only its path, removes the prefix, accepts only a path that starts with `/cache/files/data/` and the document's key, and fetches it from the configured engine origin (D16). The relay's `frame-ancestors` for Euro-Office name the second host name as well as Kenwerk's origin.
- **D30. Euro-Office's request filter needs no setting**: signed downloads and callbacks to Kenwerk's internal address work with the filter at its default, so `allowPrivateIPAddress` stays off and no address list is set (4.2a). OF8 checks the request filter's behaviour.

Taken in wave OF1 (2026-12-21), also on the product owner's behalf:

- **D31. OF1 brings its own two tables**, in one expand migration: `office_sessions`, one row per file that is open in the engine, with the file's name there and its lock, and `office_tokens`. The locks have no table of their own: with one row to hold, taking a lock, saving, opening and ending a session take turns. A token names an attachment, not an item, because items come with OF2 and attached files with OF6; the page and the right are read from the attachment at every call. The column `session_id` of a token has no foreign key, so a call refused after a logout is still recorded with its person and reason.
- **D32. Ending a session gives the file a new name in the engine** (9.4). The engine knows a file only by the name in its address, so nothing it still holds under the old name can be read, saved or joined again, and nobody has to wait two minutes: whoever still has the right opens the file again at once. It takes the right `restriction.manage` on the page, the right that decides who reaches it, and records `office.session_ended`. An older version has a name of its own as well, so its reader never joins the live session.
- **D33. The interface has five methods.** `Save` of 4.3a is the module's own function, which both adapters end in. Discovery's version is not read yet, because nothing uses it before OF3. `FramePage` answers only from what `Discover` read, so no request of a person waits for the engine (ARC-073); only a call of the engine itself, and only one with a valid token, can wait for the one refetch of D23, at most once per 30 seconds on a node.
- **D34. A token goes on for two minutes after its person leaves.** The engine saves some seconds after the last person left, with that person's token (D28), and ending the token at once would lose what they typed. The same holds for a person's oldest token when they open a sixth file. Every check still applies in those two minutes, and logging out ends the token at once.
- **D35. When a save meets a conflict.** A lock that holds must be the engine's. A save with the time stamp of an older version is refused with 1010. A save without a time stamp, which is how the engine says that a person chose Overwrite, counts only under the lock that holds. A lock that merely ran out is no conflict while the time stamp shows that nothing changed, because refusing that save would lose text. The time stamp is the moment the version was stored, to the microsecond, so renaming or moving the file is no conflict. In OF1 every save is a version; joining them is D8, in OF2.
- **D36. The WOPI listener names one address.** `KENWERK_WOPI_ADDR` is `127.0.0.1:8081` unless set, in every form of installation, and a start with an address of every network (`:8081`, `0.0.0.0`, `[::]`) is refused; OF5 sets the address on the engine's network. A zone in the address does not hide such an address, and a host name that resolves to one is refused when the listener opens. A port that is taken is logged as an error and Kenwerk goes on, since most installations never use the add-on (D42).
- **D37. Editing takes two rights**, `page.edit` and `attachment.add`, because a save changes the item and adds a version to a file. Someone who lacks either opens to view.
- **D38. Refused calls are bounded in the audit log**, per person: a node records at most 10 a minute of each person whose token is used, and 10 of all callers without a token together, so a flood with one token hides nobody else's. Each event holds the reason and the name of the file the call tried, escaped and cut to 64 characters. What is over goes to the server's log with the person and the file, for callers without a token only the first each minute, and one event per person and minute (`more_this_minute`) says how many there were. A node that stops writes that count first.
- **D39. Every check of a save runs twice**, before the body and in the transaction that adds the version, where the file, its session and the login are held until the version is in. Without the second, a right, a login, a lock or a version could change while a large body is on its way.
- **D40. Left for the wave that needs it**: the routes for the browser of 5.4 and the event `office.version_saved` (OF2; `attachment.uploaded` announces each version until then), and the flags that turn export, print and copy off. No setting that forbids downloads exists in Kenwerk today, so there is nothing for those flags to follow; the line named in 5.4 is about something else.
- **D41. Only the person's own browser keeps a login alive while they edit.** Typing in the engine reaches Kenwerk only as calls of the engine, and those never count as activity: an engine that was taken over could otherwise keep the login of everyone in it alive. So that nobody loses work at the idle limit, the page that holds the engine's frame does two things, with the person's own session: while the person really edits, it reports activity to Kenwerk, at most once a minute, as any request of a person counts. The engine's message `Doc_ModifiedStatus` is a state and not a keystroke: a document stays modified while nobody types. So the page reports when that message changes or has just come, never for as long as the state is true; and it warns before the limit, so a person who only reads can stay. A frame that is merely open reports nothing. This belongs to OF4, which builds that page, and the add-on cannot be turned on before it is there. Found by the review of OF1.
- **D42. The WOPI listener tries again.** When its port is taken, its address is not there yet, or it stops later, a node tries again after a second, then twice as long each time, up to a minute, until it stops; the log says a trouble once. System health tells the state of the node that answers (`office_listener`: `listening`, `down`, or `off` on a node that serves no people), and `/readyz` adds the note `office_listener_down` while an engine is in force; a node the engine cannot reach still serves everything else. `listening` says only that the listener is open: after the address of the machine changed, it may be open where the engine no longer looks. When a node stops, this listener stops beside the one for people, within the same 30 seconds.
- **D43. The engine's files have places of their own.** Reading and saving a file take a quarter of the places a node has for requests, beside those of people, because a file may take minutes to come in and a place is held all that time. Every other call of the engine is short and takes the places of its class.
- **D44. A save of no bytes is refused** with `400` and recorded as `empty_file`. No office file is empty, so an engine that sends one has lost the document.
- **D45. A lock nobody can release is let go** when the file is opened: the engine releases a lock with a person's token, to edit and with a login that still is, so once no such token is left in the session, the next person would wait up to 30 minutes for it. A person who only reads, or who logged out, does not keep it; one who left keeps it for the two minutes of D34.

Taken in wave OF2 (2026-12-27), also on the product owner's behalf:

- **D46. An office item is a page of the kind `office` whose text is one file tile.** 8.2 said that the page has no body. A tile of the item's own file makes the exports, a copy, a bundle and a public page treat the item as a page with a file, without a rule for each. No route writes that text: a draft and a publish are refused, and the item is published the moment it is made. Pages own `office_items` (page, format, file, the text for search); officedocs owns `office_versions` (D50).
- **D47. The rule of a page decides, and only where a rule is written.** `page.create` makes an item, `page.view` reads it, and `page.edit` with `attachment.add` changes its file (D37). Every `perm_*` function names the kind. Lists that name kinds of their own leave it out unless this document asks for it: document control, publishing to another space, public sites and templates know no office items, and a space under document control holds none, as with whiteboards (spec 128, 6.6). An item that a person may not see, a page of another kind and an id nobody has answer the same `404`; the right is asked before the kind.
- **D48. The file of an item changes only through the item.** The routes for files refuse to upload to, add a version to, rename, move, delete or make current on an office item, with `409 office_item`, and moving or copying a file to one is refused as well. Reading, labels and removing an old version stay. The download is named after the item's title at that moment, so a rename needs no second write.
- **D49. Without an engine, reading goes on** (OTH-049, 8.10). Section 16 said that every office route answers `404` then. Now: without the part, every office route answers `404`; without an engine only making an item is refused (`409 no_office_editor`), because nobody could open it. An item that exists shows, downloads, lists its versions and takes an upload through the API.
- **D50. The saves of one sitting are one version that is replaced in place.** It is finished by a save that a person asked for, by the save at the end, after 30 minutes, when the session is ended (D32), or when someone opens the file and nobody who edited is left. The next save then opens a new one. A save whose headers say nothing counts as asked for, so an engine that names no autosaves gives too many versions and never loses one. While the virus scanner is on, only a version that still waits for it is replaced: what it passed stays, because it may reject the bytes that come next, and what it rejected stays, so the finding is visible. A sitting then makes at most one version for each round of the scanner, and its 30 minutes count from the first of them. The author is the person of the last save; `office_versions` keeps everyone who had the file open to edit while the version was made, and nobody who had left before the version before it or before those who edit now came.
- **D51. A version is announced once, when it opens**, by the `attachment.uploaded` that every upload gives. The saves that replace it are in the audit log (`office.file_saved`) and give no event, or rules and webhooks would run every few minutes. The same holds for a version that exists only because the virus scanner gave its verdict on the one before (D50): it goes on with the same sitting, so it is not announced. The event `office.version_saved` of D40 is dropped: nothing needs it beside this one.
- **D52. A save takes its locks in the order of every other write**: the space, the file, the page, the session of the file, the login. Until wave FX39 a move took the page first, and so did the save. A move now takes the files of its pages first, as a purge does, and the save turned with it. When the item moved to another space while a save waited, the save lets everything go and starts again with the space the item is in now, at most ten times, and only when the file really is in another space than before. After that it ends: an upload and a restore answer `409 page_moved`, and the engine gets `503`, as when there is no place for its save (D43), because it reads `409` as a conflict about its lock. The save also dates the item: `updated_at` and who changed it.
- **D53. A tab has one token.** The browser gives each tab a random id and sends it with every opening. Opening the same file again in that tab, with the same login, lets the token before go (two minutes, D34), and a token that is going does not count towards the five. The sixth file still lets the oldest go, as in D34: no refusal is needed once a reload no longer counts.
- **D54. Opening while the newest version is not clean** (D14): `404 file_being_scanned` while it waits. After a rejection the newest clean version opens to view, and the answer says so (`rejected: true` with the number). Continuing from it is restoring it, which makes a new version.
- **D55. An upload and a restore wait for nobody**: they answer `409 office_file_in_use` while a lock holds, decided in the transaction that writes. A restore takes a clean version only. Both ask that the file is of the item's own format, by its name and its content.
- **D56. Trashing ends the sessions of the item at once**, in the transaction that trashes it, and restoring brings none back. A purge takes the rows and queues the files, as for a page. A copy takes the newest version that is not rejected; a waiting one is copied as waiting. The room a copy needs is that of the version it takes.
- **D57. The text for search is read by a task of the worker**, a batch each minute, from the newest version once it is clean. Until then search keeps the words of the version before. A file that cannot be read gives no words and is not tried again until it changes. A file the scanner rejected and lets out later, after another scan or with the scanner turned off, is read then.
- **D58. The part cannot be turned on yet.** `office_documents` exists and is held for older releases (D3), and until OF4 it is not in the administration's list and the server refuses to turn it on (D41). Only tests turn it on. While it is off, assistants are not offered its tools (D162 of spec 129).
- **D59. No Kenwerk comments on an item.** An item is made with its comments closed, so the rule for closed comments that every page has does the work, and opening them is refused with `409 office_item`.

**Decided by the product owner on 2026-12-20** (section 14): before 1.0; Euro-Office now as Experimental; the warning at install only; a second host name as the fallback; home mode on; documents and spreadsheets with slides; no Kenwerk comments on office items.

## 13. What this changes in earlier lines

| Line | Said | Now |
|---|---|---|
| ARC-092 | No WOPI; editing would be a new study | This is that study; WOPI on a listener of its own, with tokens per file and a frame per editor, each kept narrow (5.4, 9) |
| ARC-091 | Euro-Office joins when its way of connecting is known | Known: ONLYOFFICE's Document Server API. It joins in OF8, before 1.0, marked Experimental until gate G holds (4.2, 4.2a) |
| Spec 115 D1 | Six rules for every optional service | Kept for Collabora, with the proof key as its one named secret (D23). For Euro-Office, the exceptions that OF0 proves needed are named, each with its reason, in `optional_services_test.go` (4.2a) |
| ARC-073 | The server calls helpers only from the worker; requests never wait for a helper | Kept for Kenwerk's own calls. New: the engine calls Kenwerk, and the browser's traffic to the engine passes the relay; neither makes a Kenwerk request wait on the engine |
| ARC-074 | Helpers get what a job sends them, and nothing else | The engine also gets files through WOPI, one per token |
| Spec 115 D7 | Collabora is not added to `compose.yaml`; WOPI off | The office editor is a service of `compose.yaml` behind its profile; WOPI on, naming only Kenwerk. The preview path of D7 is unchanged |
| Spec 115 D4 | One office converter per installation | Unchanged for previews; the editor is a separate part and may run beside the converter |
| OTH-018 | A separate slide format is not needed yet | The product owner asks for one (2026-12-20) |
| OTH-024 | Create offers Page, Blog post, Database and Folder | Plus Slides, Document and Spreadsheet while the part is on and the engine ready |
| CSL-1000 | The console never starts containers | Kept |

ADR-060 records the decision.

## 14. Questions for the product owner, and the answers of 2026-12-20

1. **Before 1.0 or after?** Recommended: after 1.0, except OF0. **Answer: before 1.0.** The standing rule holds that the work 1.0 already needs comes first; the OF waves follow it, and the add-on stays an experimental part.
2. **A warning for people too?** Recommended: the full warning at Install and on the section, one muted line in Create, none on every open. **Answer: as recommended**, the warning only at install: the full text in the administration's section and one short line in Create (7.3).
3. **A second host name, if OF0 shows the same host does not work?** Recommended: yes, as the fallback. **Answer: yes, allowed as the fallback** (6.2). OF0 showed that the same host does not work for either engine, so the second host name is now the way (D22).
4. **Home mode.** Recommended: on. **Answer: as recommended** (D17).
5. **Euro-Office.** Recommended: not now, looked at again on 2027-06-09. **Answer: installable now, beside Collabora, clearly marked Experimental in the administration; OF8 moves into the plan before 1.0; the four conditions of gate G decide when the label goes, checked again on 2027-06-09; both engines behind one interface; the gap in non-root and read-only contained as far as possible and what remains documented** (4.2, 4.2a, 4.3a, D20, D21).
6. **Kenwerk's comments on an office item?** Recommended: not in these waves. **Answer: as recommended.**
7. **Documents and spreadsheets with slides?** Recommended: yes. **Answer: as recommended.**

No question is open.

## 15. Waves

| Wave | Model | Size | Needs | What | Lines |
|---|---|---|---|---|---|
| **OF0** | Sonnet builds; Opus reads its security findings | M | Nothing | **Proof, no product code, of both engines.** The pinned CODE image against a small stand-in WOPI host in `scripts/`: the open items of 5.2, option C of 6.2, the relay's path list, the proof keys and where the key lives, the home-mode limits, the settings of 9.8 with D1's rules, the measures of 7.1. The pinned Euro-Office image against a stand-in Document Server host: the containment of 4.2a line by line (which capabilities, which writable folders, whether it starts read-only or as a user, whether `no-new-privileges` can be set), whether it works under the relay and in an opaque origin, its relay paths, its memory. Writes the findings into this spec and a report. **Done 2026-12-20**, report `docs/reports/2026-12-20-wave-of0.md`; findings in 4.2a, 5.2, 5.3 and D22 to D30. | — |
| **OF1** | **Opus** | L | OF0 | `internal/officedocs`: the interface `Engine` of 4.3a, the WOPI adapter, the WOPI listener, tokens, proof check, `CheckFileInfo`, `GetFile`, `PutFile`, locks, live checks, the session end of 9.4, audit; against a stand-in engine. Mutation lines for every check. With the findings of OF0: the proof check refetches discovery once at a mismatch, rate-limited (D23); a repeated `LOCK` is the refresh and locks are not per person (D28); `409` with `COOLStatusCode` 1010 for a stale time stamp; the WOPI listener binds to the engine network's address (D27). **Done 2026-12-21**, report `docs/reports/2026-12-21-wave-of1.md`; decisions D31 to D45. | ARC-092, SEC new |
| **OF2** | Sonnet; Opus reviews the permission part | L | OF1 | The item kind: migration, `perm_*` branches, blank files, versions (D8), the scanner (D14), trash, copy, move, export, search text, the API and MCP of 11. The limit of five open tokens counts tokens, not files: loading the page again must replace the token of that tab, or the sixth is refused with a message, so that reloading never ends a file the person has open elsewhere. **Done 2026-12-27**, report `docs/reports/2026-12-27-wave-of2.md`; decisions D46 to D59, and D160 to D162 of spec 129. The screens of these lines are OF4's. | OTH-044 to OTH-049 |
| **OF3** | Sonnet; Opus reviews the relay and the policy | M | OF1 | The connection part `office_editor`, the states and checks of 6.3, capabilities, the relay with its path list, `frame-src` per answer, the experimental part and its hold. The relay is on the second host name of 10.1 item 7 (D22) with the measured path lists (D27); `frame-ancestors` names the second host for Euro-Office (D29); the cookie of Kenwerk must not reach that host. The connection never shows **Ready** while the listener of a node that serves people is down (D42), so each node tells the others its state. That state alone is not enough for Ready: it rests on a real call that the engine made to the node and that Kenwerk proved. The part keeps its hold until OF4 reports activity (D41). | OTH-051 |
| **OF4** | Sonnet | M | OF2, OF3 | The screens of 10.1 to 10.5 and their pictures, the words of 7.3. The page with the engine's frame reports real editing as activity of the person, at a limited rate, and warns before the idle limit (D41); the part cannot be turned on before this is there | OTH-044, OTH-051 |
| **OF5** | Sonnet; Opus reviews the deployment | M | OF3 | `compose.yaml` service and network, the Helm section with its NetworkPolicy and proof key, the guide for LXC and packages, `optional-services-live.py`, the CI job with the real engine: create slides, type, save, see a version, a reader cannot save, nothing reaches outside. `docs/dependencies.md` lists the image. The proof key file from `setup-secrets.sh` (D23), the tmpfs sizes of 7.2, the Landlock check (D24), the second host name in the guide and the proxy examples, and a start period of about 150 seconds for the Euro-Office health check. The network between the engine and Kenwerk must stay private to the two, and the guide says so for every platform: the proof of a call covers its token, its address and its time, and not its method, its body or its lock (5.1). The address of the listener on that network must be fixed, because a listener does not notice that its address moved (D42). | OTH-051 |
| **OF6** | Sonnet | S | OF2, OF4 | Edit an office file attached to a page (10.6), and imported files | OTH-050 |
| **OF7** | Sonnet; Opus reviews the update rule | S | OF5 | Load test at the home-mode ceiling, the query budgets, `limits.md`, the engine's version and **Too old**, Renovate, the runbook for an advisory. Measures real documents: OF0 measured blank ones only (7.1); the ceiling is a notice (D26). | OTH-052 |
| **OF8** | **Opus** | L | OF1, OF3, OF5 | **Euro-Office as an experimental engine, before 1.0.** The Document Server adapter behind the same interface, JWT, the download and callback routes on the WOPI listener, the callback with D16, the host page under the relay, its Compose service `office-editor-eo` with the containment of 4.2a and each exception named and proved live, its secret in `setup-secrets.sh`, the tile with its mark and the second warning, the CI job with the real image. Resolve first why spreadsheets and slides do not open in the image (5.3); the exceptions of D25; the callback address rule of D29; the JWT secret in an environment variable. | ARC-091, OTH-051 |
| **OF9** | Opus | S | UP6 of spec 103 | Spec 103's helper may start the engine's service on an administrator's Install | — |

The order: OF0, OF1, then OF2 and OF3 side by side, OF4, OF5, OF8, OF6, OF7, and OF9 when UP6 has landed. All before 1.0, after the waves 1.0 already needs. OF1 to OF5 give a working add-on with Collabora on Compose; OF8 adds Euro-Office; OF6 and OF7 complete it. Ten waves with the proof; by the measures of roadmap 5.8, roughly 55 to 70 hours.

## 16. Acceptance criteria of the series

- [ ] Without the part nothing of the add-on shows, and every office route answers `404`. Without an engine no item can be made, and one that exists can be read (D49).
- [ ] A WOPI call without a valid proof, with an unknown, expired or other file's token, after logout, or after the right was taken away, is refused and audited without the token.
- [ ] A view token can never save, whatever the engine sends.
- [ ] No WOPI route answers on the main listener; no relayed path off the list answers.
- [ ] Every relayed answer carries a frame ancestor of Kenwerk's origin only (for Euro-Office the second host name too), and the second host name answers nothing but the relay's paths.
- [x] An upload through the API while a session holds a lock answers `409 office_file_in_use` (OF2).
- [x] Autosaves of one session become one version, and the save at the end finishes it (OF2, D50).
- [x] (OF2, with the stand-in engine) With the scanner on, an item whose newest object waits does not open for editing until it is clean; a rejected object never reaches the engine.
- [ ] The Collabora service keeps every rule of spec 115 D1 except the one secret file of D23, proved live; the engine reaches nothing but the WOPI listener; a Collabora without the key file is not Ready.
- [ ] The Euro-Office service keeps every rule of spec 115 D1 except the exceptions named in `optional_services_test.go`, each proved live; it reaches nothing but the WOPI listener; it runs with `no-new-privileges`.
- [ ] Both engines pass the same tests of the module through the one interface: tokens, the live right check, a view token that cannot save, versions and the scanner.
- [ ] A callback that names an address outside the engine's origin is refused, and nothing is fetched.
- [ ] Euro-Office shows the mark Experimental on its tile, in the state line and in System health.
- [ ] On Compose, choosing the engine in the administration makes Create offer Slides within the next check, without a restart, on every node.
- [ ] Search finds a word on a slide.
- [ ] A backup restored brings the items and their versions back.
- [ ] The design pictures of 10.7.

## 17. How the product owner tests it

1. Upgrade to the release with the add-on. Turn on **Office documents** under Administration, Organising.
2. Open Administration, Instance, **Office editor**. Read the warning. Choose Collabora Online and "In this Compose project", save with a code.
3. Point the second host name for the editor at the same proxy, copy the command that appears, run it on the server. Watch the line turn from "Waiting for the office editor" to "Ready" without restarting Kenwerk.
4. In a space, press Create: **Slides** is there, with its line. Choose it: the editor opens at once. Make two slides.
5. Open the same deck as a colleague in another browser: both see each other's typing. Close both. History shows one new version.
6. As someone who may only view, open the deck: it shows "View only", and nothing can be saved.
7. Search for a word on a slide: the deck is found.
8. Stop the engine (`docker compose stop office-editor`): Create no longer offers Slides, and the deck offers its download.
9. Back in Office editor, choose **Euro-Office**: it carries the mark Experimental and a second warning. Save, run the command shown, and open the same deck in it: it opens, saves a version, and History shows it beside the Collabora versions.

## 18. Provenance

All consulted on 2026-12-20. No source code of Collabora, LibreOffice, ONLYOFFICE or Euro-Office was read. Wave OF0 ran the two images and read only what they ship: Collabora's `coolwsd.xml` and a few lines of its minified browser script (to see why an opaque origin fails), Euro-Office's start script and its configuration and supervisor files, and the engines' own logs.

- Collabora: <https://www.collaboraoffice.com/code/>, <https://www.collaboraoffice.com/code/docker/>, <https://www.collaboraoffice.com/code/linux-packages/>, <https://www.collaboraoffice.com/code-26-04-release-notes/>, <https://www.collaboraoffice.com/subscriptions/>, <https://www.collaboraoffice.com/faqs/>, <https://www.collaboraoffice.com/trademark-policy/>, <https://www.collaboraoffice.com/blog/3-ways-collabora-online-secures-your-document-containers/>; <https://github.com/CollaboraOnline/online> (`COPYING`, `SECURITY.md`, the security advisories, `kubernetes/helm/collabora-online/README.md` and `values.yaml`); <https://hub.docker.com/r/collabora/code>; replies on <https://forum.collaboraonline.com> (threads 4033, 5023, 3675), marked as such where used; an excerpt of <https://sdk.collaboraonline.com/docs/How_to_integrate.html>. The image's `coolwsd.xml` as read in spec 115.
- Euro-Office: <https://github.com/Euro-Office>, <https://github.com/Euro-Office/DocumentServer> (README, `LICENSE`, releases), <https://github.com/Euro-Office/security-advisories>, <https://euro-office.github.io/documentation/> (installation, releases, configuration); <https://nextcloud.com/blog/euro-office-license-compliance-and-what-open-source-means/>; <https://onlyoffice.com/blog/2026/03/onlyoffice-flags-license-violations-in-euro-office-project-by-nextcloud-and-ionos>; <https://heise.de/-11322160> for dates.
- ONLYOFFICE: <https://api.onlyoffice.com/docs/docs-api/> (configuration, signature, callback handler, co-editing, saving, methods, `doceditor`), <https://github.com/ONLYOFFICE/DocumentServer> (`LICENSE`, `CHANGELOG.md`), <https://www.onlyoffice.com/blog/2026/05/onlyoffice-docs-9-4>, <https://www.onlyoffice.com/blog/2026/10/onlyoffice-docs-10>; Rapid7, <https://www.rapid7.com/blog/post/ve-from-view-only-access-to-container-root-five-vulnerabilities-in-onlyoffice-docs-fixed/>.
- WOPI: <https://learn.microsoft.com/en-us/microsoft-365/cloud-storage-partner-program/rest/concepts>, `…/rest/files/lock`, `…/online/hostpage`, `…/online/scenarios/proofkeys`.
- Content Security Policy Level 3, the `sandbox` directive and `frame-ancestors` (w3.org). RFC 6265 on cookies and ports.
- Own design otherwise, on specs 015, 032, 054, 101, 103, 111, 115, 118 and 119, and blueprints 04, 06 and 11.
