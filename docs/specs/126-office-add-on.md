# 126: Slides, documents and spreadsheets through an office add-on

Status: study and plan, 2026-12-20 (study OF); the product owner answered its seven questions on the same day (section 14). Nothing is built. Build waves OF0 to OF9 below.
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
| How the browser reaches the engine | Through Kenwerk, which relays a fixed list of the engine's paths. First choice: the same host name, with every relayed answer forced into an opaque origin by a `sandbox` policy. Fallback: a second host name. Wave OF0 proves which works | 6.2 |
| What "Install" does | Kenwerk never gets the Docker socket or root (CSL-1000). Install shows the one command for the platform, with the image pinned; on Compose that is `docker compose --profile office-editor up -d office-editor`. Kenwerk finds the engine by itself once it answers. A host helper that runs the command for the administrator comes later, with spec 103's helper | 6 |
| Restart | On Compose and Kubernetes **none**, after the Kenwerk release that carries the add-on is installed: that release already joins the engine's network and opens the WOPI listener, and a change is used within 5 seconds on every node (spec 101). On LXC and packages with the engine in a second container, **one**, because the WOPI listener must move from loopback to the private bridge in `kenwerk.env`; an engine on the same machine needs none | 6.3, 6.4 |
| Cost | Vendor figures, not measured: about 1 GiB for the engine plus 50 MiB per person editing, and one processor thread per 10 people. The Compose service gets 2 GiB and 2 CPUs, CODE's home mode caps it at 10 open documents and 20 connections. OF0 measures | 7 |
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
| Cross-origin protection | `internal/httpapi/server.go`, Go's `http.CrossOriginProtection` | A state-changing request whose `Sec-Fetch-Site` is not `same-origin` or 
one` is refused, so a page on a sibling host name cannot change anything in Kenwerk |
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

**Limits of CODE.** These rest on replies on Collabora's forum, not on documentation, and OF0 confirms them on the pinned image:

- Without home mode: a welcome screen and a feedback prompt, and no limit on documents or connections (reply of 2026-09-10, about 26.04.2.4).
- With home mode (`home_mode.enable=true`): no welcome screen or prompts, and at most 20 connections and 10 open documents at once.
- No prompts and no limits together exist only in the paid editions.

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

**Sizing, from the maker, not measured here.** The FAQ: "10 users per CPU thread, and 50Mb of RAM per user … with another 1Gb for system, along with around 100kbit of B/W per user". A technical sheet of 2024 says 15 users per thread, which could not be read whole. The official Helm chart asks 4 CPUs and 6 GiB for a production pod. There is no figure per open document. The CODE image for amd64 is about 506 MB compressed (Docker Hub, 26.04.7.1.1); its size on disk is measured in OF0.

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

**Upstream's security record.** ONLYOFFICE 10.0 fixed 35 to 40 vulnerabilities, among them five that Rapid7 disclosed on 2026-11-16 (a forged session token, code execution through DocBuilder, a path traversal, a command injection from the service user to root through a `sudo` rule, and an export by a view-only user with a blind SSRF). Rapid7 showed them on 9.4. Whether Euro-Office's 9.3 code carries them could not be confirmed either way.

**Protocol.** Its configuration uses ONLYOFFICE's keys: a JWT secret per direction, request filtering of private addresses, and WOPI present but off by default. So an integrator speaks the Document Server API (5.3). The project nowhere states that it keeps that API; that is an inference from its configuration.

**Resources.** "4 GB RAM minimum" and 5 GB of disk for the image. The all-in-one image of the 9.3 line carries nginx, PostgreSQL, RabbitMQ and Redis inside one container (ONLYOFFICE dropped RabbitMQ and the database from its own Community edition in 9.4). Nothing is documented about running it without root, read-only, or without capabilities, and its documentation warns against mounting its configuration folder.

**Verdict against the security dependency rule:**

| Rule | Euro-Office |
|---|---|
| Release within 12 months | Yes |
| More than one maintainer | Yes, an organisation of several companies |
| Widely used | Not yet: six months old, shipped mainly through one product |
| Advisories fixed fast | Unknown: no advisory published, a code base two major lines behind its upstream, which fixed dozens of vulnerabilities since |

And against spec 115 D1: the all-in-one image runs several services in one container and writes to several folders; read-only and non-root are not documented, so rules 3, 4 and 6 cannot be promised. Its own maker calls the builds "for testing".

**The study recommended waiting. The product owner decided on 2026-12-20 (section 14, answer 5): Euro-Office is installable now, beside Collabora, clearly marked Experimental.** Kenwerk keeps both engines behind one interface (D4), and wave OF8 builds the Euro-Office adapter before 1.0. The four conditions of the study, gate G, now decide when the label **Experimental** goes, not whether the engine may be installed:

- G1. A stable release line of at least 12 months, with releases in the last 3 months.
- G2. At least one published security advisory handled through its policy, or a statement of which upstream fixes it carries.
- G3. An image or package that runs non-root with a read-only root and without capabilities, as spec 115 D1 asks, proved by Kenwerk's live check.
- G4. Its makers no longer call the builds "for testing", or the product owner accepts that, as for CODE.

They are checked again on 2027-06-09, a year after its first stable release, and at every release of Kenwerk that moves the pinned Euro-Office image.

### 4.2a Containing Euro-Office until G3 holds

Spec 115 D1 asks six things of an optional service. What Kenwerk does for Euro-Office, and what remains, so the gap is named and not hidden. OF0 measures each line on the pinned image; where it can do better than written here, it does.

| Rule of D1 | What Kenwerk does | What remains |
|---|---|---|
| 1. A network of its own, internal, only the app | Kept: the network `office-editor-eo`, internal, which only the app joins; reached by the browser only through Kenwerk's relay (6.2) | Nothing |
| 2. No port, no volume, no secret | No port and no volume. Its unsaved edits live in its own PostgreSQL, put on a tmpfs, so a restart loses what was typed since the last save, as with Collabora | One named exception: the JWT secret, made by `scripts/setup-secrets.sh` (at least 32 characters) and mounted read-only as a Compose secret, the only secret the engine holds |
| 3. Read-only, tmpfs with sizes | Every folder it writes that OF0 can find becomes a tmpfs with a size, and the root is read-only if the image starts that way | If it does not start read-only, a named exception: a writable root, reset at every start because the container is made again (`docker compose up --force-recreate` in the guide's update step) |
| 4. No capabilities, no new privileges | `no-new-privileges`, `cap_drop: ALL`, and back only the capabilities OF0 proves its start needs (expected: those to change owners and to switch to its own users), each named with its reason in `optional_services_test.go` | The capabilities it needs; and inside the container, a service user that could become root through a helper of the image, as Rapid7 showed for ONLYOFFICE (fixed in 10.0, unknown for 9.3). `no-new-privileges` stops a `sudo` rule from raising rights, which OF0 proves |
| 5. Limits | 4 GiB of memory (its own minimum), 512 processes, 2 CPUs, tmpfs sizes counted inside | Nothing |
| 6. Not root | Its services run as their own users after start, if the image does that | If its start needs root, a named exception: root at start inside a container without capabilities beyond rule 4's, on a network that reaches only Kenwerk |

Beyond D1:

- **The engine's script stays out of Kenwerk's page** (4.5): Kenwerk serves the small host page that loads `api.js` under the relay, in the engine's opaque or separate origin.
- **The callback's address** is fetched only from the engine's own origin (D16).
- **Its request filter** lists only Kenwerk's WOPI-side address as a private address it may download from; never `allowPrivateIPAddress`.
- **Its admin panel, its converter route and its DocBuilder route** are not on the relay's list, as `convert-to` is not for Collabora.
- **Seccomp**: Docker's default profile; no `unconfined`.

**What remains, said in the administration and the guide:** Euro-Office runs several programs in one container, may need some capabilities and a writable root, has published no security advisory yet, and its makers call its builds "for testing". It reaches nothing but Kenwerk, holds one secret of its own and the tokens of the people in it, and sees the documents open in it.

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
| `Save` | `PutFile` | Callback status 2 or 6: fetch `url` from the engine's origin (D16), then the same save path |
| `RelayPaths` | Collabora's list | Euro-Office's list |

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
| Fits spec 115 D1 | Proved for previews in spec 115 | Not documented |
| Advisories | Published, with fixed versions in each line | None yet |
| Image | About 506 MB compressed | About 1.7 GB compressed for the 9.3 line upstream; several services inside |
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
- Which hosts it accepts is `storage.wopi` with `alias_groups` (spec 115 read mode `first` as the default: the first host that connects becomes trusted). 
et.lok_allow` ships empty, and a document's outside data, media and sounds are held by link-update control with a prompt.

**Not confirmed, proved by wave OF0 against the pinned image before any code is written:**

| What | Why it matters |
|---|---|
| The `CheckFileInfo` fields Collabora reads, beyond the WOPI standard ones (`BaseFileName`, `Size`, `Version`, `OwnerId`, `UserId`, `UserFriendlyName`, `UserCanWrite`, `PostMessageOrigin`, `LastModifiedTime`), and the ones that turn off export, print and copy | What a reader may take out of the engine |
| The meaning of `PutFile`'s headers that say whether a person changed the file, whether it is an autosave and whether it is the save at the end | Which saves become a version (8.3) |
| The answer for a file that changed outside the session (a `409` with a status code of Collabora's) | Conflicts with an upload through the API |
| Whether it calls `Lock`, `RefreshLock` and `Unlock`, and when | The lock table (5.4) |
| How often it saves by itself, and when the last person leaves | What is lost when the engine stops (8.10) |
| The `postMessage` names for loading, saving and closing | The frame module (ARC-111) |
| The setting for its `frame-ancestors` (a forum reply says 
et.frame_ancestors` gave way to 
et.content_security_policy`) | Only Kenwerk may frame it (9.3) |
| Whether it works in an opaque origin, under a path prefix (
et.service_root`), with a WebSocket whose `Origin` is 
ull` | Option C of 6.2 |
| What happens at the 11th document or the 21st connection in home mode | The words the person sees (7.4) |
| Where the engine keeps its proof key on a service without volume or secret, and what a new key at each start does to calls in flight | Spec 115 D1 rule 2 (9.2) |
| Memory and processor time per open document, and the image on disk | The budget of 7 |

OF0 writes its findings into this section, as spec 115 did for previews. A finding that changes a decision goes back to the product owner.

### 5.3 The Document Server API, for Euro-Office (OF8, before 1.0)

Confirmed from ONLYOFFICE's API pages; Euro-Office's configuration uses the same keys:

- The host page loads `api.js` from the engine and calls 
ew DocsAPI.DocEditor(placeholder, config)`, which replaces the placeholder with a frame. The config names `documentType` (`slide`, `word`, `cell`), `document.url` (the engine downloads the file from there), `document.key` (at most 128 characters of `0-9 a-z A-Z - . _ =`, new after every save, unique on the engine), `editorConfig.callbackUrl`, the person and the rights.
- Everything is signed with HS256 JWT and a secret shared between the host and the engine; the engine signs its download and its callback in `Authorization: Bearer`. Since ONLYOFFICE 10.0 these carry `operation`; Euro-Office 9.3.4 asks for a secret of at least 32 characters.
- The engine posts the callback: status 1 (being edited), 2 (ready to save, with `url`), 3 (save failed), 4 (closed without changes), 6 (force save, with `url`), 7 (force save failed). The host must answer `{"error":0}`. Everyone with the same key shares one session; the file is saved about 10 seconds after the last person leaves.
- **The callback names an address that the host must fetch** (`url`, `changesurl`). Kenwerk would fetch it only from the configured engine's own origin, without redirects, with the size limit of an upload, and refuse every other host (D16). This is the one place where an engine tells Kenwerk where to go.
- The engine filters private addresses by default (`allowPrivateIPAddress` false), so a host on a private network must be listed, which widens what a stolen token can reach on the engine's side; Rapid7 showed a blind SSRF there.

### 5.4 What Kenwerk implements

A new module, **`internal/officedocs`**, owns the office items, the tokens, the locks and the adapters of the engines. It reads and writes files only through `internal/attachments`, and asks `internal/permissions` for every decision.

**The WOPI listener.** The WOPI routes answer on a listener of their own, `KENWERK_WOPI_ADDR` (`:8081` in the container image; `127.0.0.1:8081` in the packages). The public reverse proxy forwards only the main port, so no WOPI route is reachable from the internet. Other helpers on networks the app shares could reach the port, so the network is not the gate: the proof of every call and the token are (5.1, below). The listener starts with every node of a release that carries OF1, and answers `404` to everything while no engine is set, so turning the add-on on never needs a restart (6.3). The routes are registered through `httpapi.Router` like every other; they carry no session, so each has a comment saying why it is public to that listener, and `Access` is a rule of its own, `wopiToken`, which the module checks.

| Route (WOPI listener only) | Does | Checks |
|---|---|---|
| `GET /wopi/files/{file}` (CheckFileInfo) | Name, size, version, owner, the person and their name, `UserCanWrite`, `PostMessageOrigin` (Kenwerk's public origin), last change in ISO 8601, and export, print and copy off for a token in view mode where the space forbids downloads (BLK-006) | Proof, token, the person's session alive, view right now |
| `GET /wopi/files/{file}/contents` (GetFile) | The bytes of the version the token names: the newest clean one, or a chosen older one for a token made to view that version | As above; a file in quarantine is never served (8.4) |
| `POST /wopi/files/{file}/contents` (PutFile) | A new stored object, under the size limit of uploads | As above, plus edit right now, token in edit mode, the lock if one is held, and `X-COOL-WOPI-Timestamp` against the current version |
| `POST /wopi/files/{file}` with `X-WOPI-Override: LOCK`, `GET_LOCK`, `REFRESH_LOCK`, `UNLOCK`, `UNLOCK_AND_RELOCK` | The lock table, 30 minutes, as 5.1 | Proof, token, edit right for every change of a lock |
| `PUT_RELATIVE`, `RENAME_FILE`, `DELETE` | `501`: a new file or a rename goes through Kenwerk's own screens, never the engine | |

**The browser's side**, on the main listener, in a signed-in session:

| Route | Rule | Does |
|---|---|---|
| `POST /api/v1/office/items/{page}/session` | `Object(view)`, session only, never a token (D11) | Makes one access token for this person, this item, this version and a mode (edit when they may edit, else view) and returns the engine's address for the frame, the token and its expiry. The browser posts them into the frame as a form (5.1) |
| `DELETE /api/v1/office/items/{page}/session` | The holder | Ends the person's token when they close the item |

**The token.** 32 random bytes, sent once, kept only as a SHA-256 hash in `office_tokens` with the person, the session that made it, the item, the stored file, the version, the mode and the expiry. It lives at most 8 hours (Kenwerk's idle limit, ADR-056), and never past the absolute end of the session that made it. Every WOPI call looks it up by hash and then:

1. checks the proof (5.1) against the keys of the engine in force, read from its discovery;
2. checks that the session that made it is still alive: logging out, a revoked session or a locked account ends every token at once;
3. asks `permissions.Require…` for the right of the call at that moment, so a right taken away refuses the next call (D9);
4. checks that the file of the address is the file of the token.

A refused call answers `401` or `404` with no detail, and records `office.call_refused` with the reason code, never the token.

**Locks** live in `office_locks` (file, lock, expiry), owned by the module. While an engine holds a lock, an upload of a new version through the API answers `409 office_file_in_use`, so a person never overwrites a live session by accident. Locks are protocol state that the engine refreshes every few minutes; they are not audited, as presence is not (D12).

**Saving.** `PutFile` stores the bytes as a new object of the item's file through `internal/attachments`, in one transaction with the audit event `office.file_saved` (who, item, size, whether it opened a new version) and, when it opens a new version, the outbox event `office.version_saved` for watchers and search (8.3). The time stamp guard compares `X-COOL-WOPI-Timestamp` with the current version's time; a mismatch is a conflict, and the engine asks the person whether to keep their copy. Saving is in the saving class of ARC-233.

**Editing together.** All tokens for one item point at one `WOPISrc`, so the engine puts everyone in one session. Kenwerk records which tokens of the item called `CheckFileInfo`, so it knows who took part in a version.

**Who saved.** A `PutFile` carries the token of one person in the session. The version records that person as its author and every person with an edit token in that session since the last version as contributors (D10). OF0 confirms whose token the engine uses for an autosave.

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
| **C. The same host, an opaque origin.** First choice | Kenwerk relays a fixed list of the engine's paths under `/office-engine/`. Every relayed answer carries `Content-Security-Policy: sandbox allow-scripts allow-forms allow-popups allow-downloads` without `allow-same-origin`, which puts the document in an opaque origin even when it is opened directly in a tab, not only in a frame. Kenwerk's frame says the same in its `sandbox` attribute | No second host name, no certificate, no change to the reverse proxy: the install stays one command. The engine stays on its internal network: spec 115 D1 holds without an exception. Kenwerk's session cookie is not sent from an opaque origin (it is `SameSite=Strict`, `internal/httpapi/handlers_identity.go`), and the cross-origin guard refuses its requests | Unknown whether the engine works without storage and with a WebSocket whose `Origin` is 
ull`; proved in OF0. Every byte between the browser and the engine passes through Kenwerk (7.5) |
| **B. A second host name, relayed by Kenwerk.** Fallback | The operator adds a name such as `office.example.com` that points at the same proxy and Kenwerk; Kenwerk relays requests for that host to the engine | A real origin of its own, as the drawing service has; the engine works as its maker intends | A DNS name and a certificate, once; the tension of roadmap question 6 |
| B2. A second host name, routed by the operator's proxy straight to the engine | The proxy reaches the engine | Kenwerk carries none of the traffic | The engine needs a network the proxy reaches: an exception to spec 115 D1 rule 1, and the proxy must hold the same path list as Kenwerk's relay. For large installations and Kubernetes ingress only |
| A. The same host and origin, relayed | Plain relay | Simplest | The engine's script would run with Kenwerk's origin. **Rejected** |
| D. The same host on another port | Another origin | No new name | Cookies are not kept apart by port, and many networks block other ports. **Rejected** |

**The relay passes only what the editor needs** (D7): the engine's static files, the page that hosts the editor and the WebSocket of a document. Never `convert-to`, the admin console or its WebSocket, `getMetrics`, `/hosting/*` (discovery stays an internal call of the worker), `/cool/mcp`, or anything not on the list. The list is a constant in the module, pinned to the engine's major line, with a test that a request off the list answers `404`. The relay strips Kenwerk's cookies and `Authorization`, sets `X-Forwarded-*` for the engine, and limits bodies and WebSocket frames. The engine sees every relayed request as coming from Kenwerk, which is on its `post_allow` list: that is why the list matters.

**Choice (D6): C if OF0 proves it; else B, with B2 as the operator's choice for large installations.** Whichever holds, the page of 6.4 says it, and OF3 builds the one that holds; the product owner allowed the fallback on 2026-12-20 (section 14, answer 3).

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
3. They save with a code from the authenticator app (spec 101). Every node uses the choice within 5 seconds.
4. The page says **Waiting for the office editor**. The worker asks the engine's discovery at once and then every 30 seconds while it waits (every minute once it answers). When the discovery answers, has the actions Kenwerk needs, and its proof keys read, the state becomes **Ready**, the capability `office_documents` turns on, and the Create menu offers Slides, Document and Spreadsheet on the next load of a page.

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
| **Compose** (reference) | `docker compose --profile office-editor up -d office-editor` (or add `office-editor` to `COMPOSE_PROFILES` in `.env` and run `docker compose up -d`). The service is in `compose.yaml` with the CODE image pinned by digest, home mode, the settings of 9.8, the rules of spec 115 D1 and the limits of 7.2 | Fixed: `http://office-editor:9980` | Kenwerk's relay (C, or B with `KENWERK_OFFICE_EDITOR_HOST`) | None |
| **Compose, Euro-Office (Experimental)** | `docker compose --profile office-editor-eo up -d office-editor-eo`, after `sh scripts/setup-secrets.sh` has made its JWT secret (it never overwrites). The service holds the Euro-Office image pinned by digest, its PostgreSQL on a tmpfs, the containment of 4.2a and 4 GiB | Fixed: `http://office-editor-eo` on its own network | Kenwerk's relay | None, because the release that carries OF8 already joins the network `office-editor-eo` and reads the secret file when it exists |
| **LXC on Proxmox, bare Linux** | A second container is recommended, so the engine shares nothing with the database. The page shows Collabora's repository and key, `apt install coolwsd code-brand`, and the settings file. Collabora's deb repository is one flat repository; which Debian and Ubuntu releases it supports is not stated, so OF5 tries Debian 13 | Typed, on the private bridge, with `KENWERK_OUTWARD_ALLOW_PRIVATE`, or set in `/etc/kenwerk/kenwerk.env` | Relay; `KENWERK_WOPI_ADDR` bound to the bridge address | None for a typed address; a change of `kenwerk.env` restarts as any change of it does |
| **Packages** | The same as LXC | The same | The same | The same |
| **Kubernetes** | `officeEditor.enabled: true` in Kenwerk's chart renders the CODE image through `kenwerk.optionalService`, with a NetworkPolicy that lets in only the app's pods and lets out only to the app's WOPI port, and a proof key from a Secret (Collabora's chart warns that GitOps tools otherwise make a new key on each render). Or Collabora's own chart (`collaboraonline.github.io/online`), connected as a server you run | Fixed in the chart, or typed | Relay, or the ingress for B2 | None |
| **Azure, AWS, Google Cloud templates** | Not in the templates; connect a server you run | Typed | Relay | None |
| **A server you run, anywhere** | Its own way; the page lists what the engine must allow: Kenwerk's WOPI address in `storage.wopi`, Kenwerk's public origin as the only frame ancestor, macros off, no update checks | Typed | Relay, or B2 | None |

## 7. Cost, the warning, limits and the load budget

### 7.1 What the engine costs

Not measured yet. The maker's figures (4.1): about 1 GiB for the engine, 50 MiB per person editing, one processor thread per 10 people and about 100 kbit/s per person. In home mode CODE allows 10 open documents and 20 connections, so its ceiling by those figures is about 2 GiB. The image is about 506 MB compressed. OF0 measures, on the reference machine of the stress tests: the image on disk, memory at rest, per open document, per extra person in one document, and processor time while typing and while moving slides.

### 7.2 Limits of the Compose service

| | Value | Why |
|---|---|---|
| Memory | 2 GiB | 1 GiB plus 20 people at 50 MiB, the home-mode ceiling |
| Processes | 512 | A process per document and its helpers |
| CPU | 2 | 20 people at 10 per thread |
| tmpfs | `/tmp` 512 MiB, `/opt/cool/child-roots` 1 GiB with `exec`, `/opt/cool/cache` 256 MiB, owned by user 1001 | As spec 115 ran it; scratch folders count against memory |

OF0 corrects them from its measures. An operator may raise them, or turn home mode off; home mode stays on by default (section 14, answer 4).

### 7.3 The warning

Truthful, and about the server, because that is what slows: the engine runs on the same machine and takes memory and processor time while documents are open. The words (in `en.json`):

- **On the Office editor section and the Install step** (a warning `Notice` with a title):
  - Title: "Office documents make this server work harder"
  - Text: "The office editor is a separate program that runs beside Kenwerk on this server. Every open slide deck, document or spreadsheet takes memory and processor time, so while people edit them Kenwerk can respond more slowly for everyone. Plan for 2 GiB of memory and 2 processor cores more. At most 10 documents can be open at the same time."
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
| Open documents and connections | 10 and 20 (home mode) | The engine; the 11th opener sees the engine's message, which OF0 records, and Kenwerk's item page then offers the download |
| Access token | 8 hours, never past the session | 5.4 |
| Lock | 30 minutes unless refreshed | 5.1 |
| Text taken for search | 1 MiB of text per version, from at most 50 MiB unpacked and 2,000 parts of the archive | 8.5 |
| Sessions per person | 5 open tokens per person; a sixth ends the oldest | Keeps a tab left open from holding many |

### 7.5 Load budget

**The database** (ARC-233, ARC-238; the 4x headroom of blueprint 04.8 is about database work):

| Action | Class | Queries | Writes |
|---|---|---|---|
| Opening an item (making a token) | Reading | 4 (item, right, session, count of tokens) | 2 (token, audit) |
| `CheckFileInfo` | Reading | 4 (token by hash, session, right, item and file) | 1 (who took part) |
| `GetFile` | Reading | 4, plus the file from storage | 0 |
| `PutFile` | Saving | 6 (token, session, right, lock, current version, quarantine state) | 3 (object, version or working copy, audit), plus 1 outbox at a new version |
| Lock calls | Saving | 3 | 1 |
| Worker: engine check | Background | 1 | 1 (`helper_health`) |
| Worker: text for search | Background | 2 | 1 |

At the home-mode ceiling (20 people in 10 documents), with an autosave every few minutes per document (OF0 measures), that is well under one query per second: a rounding error beside the measured capacity, and inside the 4x room. OF7 proves it with a load test and adds the routes to `internal/app/query_budget_test.go`.

**The host** is the real cost (7.1). The engine's limits are a hard cap, so Kenwerk keeps its own share whatever the engine does.

**The relay** (option C or B) copies the engine's traffic, about 100 kbit/s per person: at 20 people about 2 Mbit/s and 20 WebSockets, each a goroutine. OF7 measures its processor time.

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
- A new item starts from a blank file in the Microsoft format (`.pptx`, `.docx`, `.xlsx`), which most people exchange (D13). Kenwerk writes the three blank files with its own code, as `internal/office` already writes `.docx`, and tests them against the engine in OF2. An Open Document file uploaded through the API keeps its format.
- The migration (expand, placeholder numbers after `0116`) adds `office` to the `CHECK` of `pages.kind`, the `office` branch to every `perm_*` function that names kinds (an office item follows the rule of a page), `office` to the filter of searchable kinds of migration `0028`, and the tables `office_items`, `office_tokens` and `office_locks`. N and N+1 run together: N does not know the kind, so the experimental part is held until no node of N runs (D3), and N hides rows of a kind it does not know, which OF2 tests in the upgrade job.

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

**What a taken-over engine can still do:** read and write the files open in it, through tokens it was given, within their rights; answer the browser with hostile pages, which run in the engine's opaque or separate origin, never in Kenwerk's (9.3); use its CPU and memory up to its limits. Everything it writes is a new version that people can see and restore, goes through the size limit, and waits for the virus scanner when that is on.

### 9.2 Network isolation

The Compose service is meant to keep every rule of spec 115 D1 with option C or B, because the browser reaches the engine through Kenwerk. One point is open: where the engine keeps its proof key, since D1 allows no volume and no secret. A key made at each start changes at every restart, which matters only for calls in flight; OF0 decides between that and a named exception for one read-only secret. The rules: its own internal network, no port, no volume, read-only with tmpfs, no capabilities with landlock, limits, and user 1001. `TestEveryOptionalServiceIsKeptApart` checks it by itself; `optional-services-live.py` gains the proof that it reaches only `kenwerk:8081` and nothing on the internet. One rule must be named, not loosened: the engine calls the app (the WOPI listener), as the service for editing together already does; in Helm that is an egress rule to the app's pods on the WOPI port only. Option B2 needs a named exception to rule 1, which the operator takes on with that choice.

The engine's own settings close what it would reach by itself: no update checks, no remote configuration, `lok_allow` empty, `storage.wopi` naming only Kenwerk's WOPI address (never mode `first`), and the admin console off.

### 9.3 Frames and the content policy

- **Kenwerk's own pages** keep `frame-ancestors 'none'` and `X-Frame-Options: DENY`. Nothing changes there.
- **`frame-src`** names the engine only while an engine is set and ready: `/office-engine/` of Kenwerk's own origin for option C, or the second host for B. It is built per answer, as for the drawing service.
- **The frame**: `sandbox="allow-scripts allow-forms allow-popups allow-downloads"` for option C, without `allow-same-origin`; for option B, `allow-same-origin` is added, which is safe on an origin of its own (ARC-105). Never `allow-top-navigation` (ARC-109). `allow-popups` and `allow-downloads` only if OF0 shows the engine needs them for printing and download; else they go.
- **Every relayed answer** carries the `sandbox` policy (option C), and a `frame-ancestors` that names only Kenwerk's public origin, whatever the engine itself sends.
- **Messages** go through `frame-messages.ts` with the exact origin (ARC-111, ARC-112); in option C the frame's messages come from origin 
ull`, so the module checks `source` against the frame it opened, as for the PDF viewer.
- **The cross-origin guard**: a state-changing request from the engine's origin to Kenwerk is refused by `http.CrossOriginProtection`; the engine never calls Kenwerk's main API from the browser.

### 9.4 Tokens and their lifetime

As 5.4: 32 random bytes, kept hashed, bound to person, session, item, file, version and mode, at most 8 hours and never past the session; every call checks the session and the right live. **The window of a taken right (D9):** a right taken away refuses the next WOPI call of that person. But the engine keeps the document in memory, and what that person typed before may still be saved by another person's token. To cut someone off at once, the owner removes their right and the item ends its session: Kenwerk refuses every token of the item for 2 minutes and the engine's next save fails, so everyone opens the item again with fresh tokens. Which way the engine accepts this best is proved in OF0 (the WOPI standard has no call from host to engine). This is the part for the Opus review of OF1.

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
7. **For option B**: the field **Address people use for the editor**, such as `https://office.example.com`, another origin than Kenwerk's (one check, as for the drawing service).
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
- **States**: Loading (a framed placeholder in the shape of slides, NAV-177); **Being checked for viruses** (a centred block that opens by itself); **Rejected by the virus scanner** (a warning `Notice`, the last clean version in view mode); **The office editor does not answer** (8.10); **The office editor is full** (the 11th document: "The office editor has as many documents open as it may. Try again in a few minutes, or download the file."); No permission (`PageRefused`).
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
| `POST /api/v1/spaces/{key}/office-items` | add pages in the space | `content:write` | Make an item: `format`, `title`, `parent`; optional file in the body in the same format, which becomes the first version |
| `GET /api/v1/office/items/{page}` | `Object(view)` | `content:read` | Title, format, place, newest version, state (waiting, rejected) |
| `GET /api/v1/office/items/{page}/file?version=` | `Object(view)`, downloads allowed | `content:read` | The bytes of the newest clean or a chosen version |
| `PUT /api/v1/office/items/{page}/file` | `Object(edit)` | `content:write` | Upload a new version; `409 office_file_in_use` while a session holds a lock |
| `GET /api/v1/office/items/{page}/versions` | `Object(view)` | `content:read` | The versions |
| `POST /api/v1/office/items/{page}/versions/{version}/restore` | `Object(edit)` | `content:write` | As 8.3 |
| `GET /api/v1/office/items/{page}/text` | `Object(view)` | `content:read` | The text read for search, for assistants |
| `POST`/`DELETE /api/v1/office/items/{page}/session` | session only | none | 5.4 |
| `GET /api/v1/admin/connections` | as spec 101 | `admin:read` | Gains the part `office_editor`: engine, where it runs, address, public address, `source`, `locked` |
| `PUT /api/v1/admin/connections/office-editor` | as spec 101 | `admin:write`, session | `engine`, `placement` (`compose` or `server`), `url`, `public_url`, `code` |
| `GET /api/v1/admin/office-editor/state` | administrator | `admin:read` | The state of 6.3, the engine's version, the last error code |

MCP: tools to make an item, read its text, list its versions, and upload a version (the approval class for a change, spec 096).

## 12. Decisions, taken on the product owner's behalf on 2026-12-20, open to being overruled

- **D1. Collabora through WOPI, recommended; Euro-Office through the Document Server API, installable now and marked Experimental until gate G holds** (4.4). The study recommended waiting for Euro-Office; the product owner decided otherwise on 2026-12-20 (section 14, answer 5). One engine per installation at a time.
- **D2. An item kind and attached files, on one store** (8.1), the item first.
- **D3. An experimental part, `office_documents`, off on every installation**, held while a node of an older release runs (ADR-043, ADR-056 answer 2).
- **D4. One interface for engines** in `internal/officedocs`: discovery, the address of the frame, tokens, saving. WOPI is the first adapter, the Document Server API the second.
- **D5. The Compose choice uses constant addresses**, so no typed address is involved and spec 101 D4 does not apply; a typed address keeps D4.
- **D6. The browser reaches the engine through Kenwerk's relay**, on the same host in an opaque origin if OF0 proves it, else on a second host name (6.2).
- **D7. The relay passes a fixed list of paths** and never `convert-to`, the admin console, metrics, discovery or `/cool/mcp`.
- **D8. Autosaves become one version** per session end, explicit save, or 30 minutes (8.3).
- **D9. Rights are checked on every WOPI call**; a removed right refuses the next call, and the owner can end an item's session at once (9.4).
- **D10. The author of a version is the person of the saving token; contributors are listed** (5.4).
- **D11. No engine session through an API token, a public link or a public site.**
- **D12. Locks are not audited**, as presence is not; every save is.
- **D13. New items in the Microsoft formats**, written by Kenwerk's own code.
- **D14. Opening waits for the scanner** (8.4).
- **D15. The Confluence importer keeps office files as files**; they are editable from their tile once OF6 lands.
- **D16. Kenwerk fetches an address an engine names only for the Document Server adapter** (OF8), only from the engine's own origin.
- **D17. Home mode on by default** in the Compose service: no prompts, and a ceiling that fits the warning (the product owner, 2026-12-20, section 14, answer 4).
- **D18. The WOPI routes answer only on a listener of their own**, never through the public proxy.
- **D19. Install never gets the Docker socket or root**; the button shows the step, and spec 103's helper may run it later (OF9).
- **D20. The label Experimental on Euro-Office** shows on its tile, in the state line, in System health and in the guide, and goes only in a release whose notes show gate G met (the product owner, 2026-12-20, section 14, answer 5).
- **D21. Euro-Office is contained, and what remains is said** (4.2a): every exception to spec 115 D1 it needs is named with its reason in `optional_services_test.go` and proved live; nothing else is loosened, and Collabora keeps every rule.

**Decided by the product owner on 2026-12-20** (section 14): before 1.0; Euro-Office now as Experimental; the warning at install only; a second host name as the fallback; home mode on; documents and spreadsheets with slides; no Kenwerk comments on office items.

## 13. What this changes in earlier lines

| Line | Said | Now |
|---|---|---|
| ARC-092 | No WOPI; editing would be a new study | This is that study; WOPI on a listener of its own, with tokens per file and a frame per editor, each kept narrow (5.4, 9) |
| ARC-091 | Euro-Office joins when its way of connecting is known | Known: ONLYOFFICE's Document Server API. It joins in OF8, before 1.0, marked Experimental until gate G holds (4.2, 4.2a) |
| Spec 115 D1 | Six rules for every optional service | Kept for Collabora. For Euro-Office, the exceptions that OF0 proves needed are named, each with its reason, in `optional_services_test.go` (4.2a) |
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
3. **A second host name, if OF0 shows the same host does not work?** Recommended: yes, as the fallback. **Answer: yes, allowed as the fallback** (6.2).
4. **Home mode.** Recommended: on. **Answer: as recommended** (D17).
5. **Euro-Office.** Recommended: not now, looked at again on 2027-06-09. **Answer: installable now, beside Collabora, clearly marked Experimental in the administration; OF8 moves into the plan before 1.0; the four conditions of gate G decide when the label goes, checked again on 2027-06-09; both engines behind one interface; the gap in non-root and read-only contained as far as possible and what remains documented** (4.2, 4.2a, 4.3a, D20, D21).
6. **Kenwerk's comments on an office item?** Recommended: not in these waves. **Answer: as recommended.**
7. **Documents and spreadsheets with slides?** Recommended: yes. **Answer: as recommended.**

No question is open.

## 15. Waves

| Wave | Model | Size | Needs | What | Lines |
|---|---|---|---|---|---|
| **OF0** | Sonnet builds; Opus reads its security findings | M | Nothing | **Proof, no product code, of both engines.** The pinned CODE image against a small stand-in WOPI host in `scripts/`: the open items of 5.2, option C of 6.2, the relay's path list, the proof keys and where the key lives, the home-mode limits, the settings of 9.8 with D1's rules, the measures of 7.1. The pinned Euro-Office image against a stand-in Document Server host: the containment of 4.2a line by line (which capabilities, which writable folders, whether it starts read-only or as a user, whether `no-new-privileges` stops its `sudo` rules), whether it works under the relay and in an opaque origin, its relay paths, its memory. Writes the findings into this spec and a report | — |
| **OF1** | **Opus** | L | OF0 | `internal/officedocs`: the interface `Engine` of 4.3a, the WOPI adapter, the WOPI listener, tokens, proof check, `CheckFileInfo`, `GetFile`, `PutFile`, locks, live checks, the session end of 9.4, audit; against a stand-in engine. Mutation lines for every check | ARC-092, SEC new |
| **OF2** | Sonnet; Opus reviews the permission part | L | OF1 | The item kind: migration, `perm_*` branches, blank files, versions (D8), the scanner (D14), trash, copy, move, export, search text, the API and MCP of 11 | OTH-044 to OTH-049 |
| **OF3** | Sonnet; Opus reviews the relay and the policy | M | OF1 | The connection part `office_editor`, the states and checks of 6.3, capabilities, the relay with its path list, `frame-src` per answer, the experimental part and its hold | OTH-051 |
| **OF4** | Sonnet | M | OF2, OF3 | The screens of 10.1 to 10.5 and their pictures, the words of 7.3 | OTH-044, OTH-051 |
| **OF5** | Sonnet; Opus reviews the deployment | M | OF3 | `compose.yaml` service and network, the Helm section with its NetworkPolicy and proof key, the guide for LXC and packages, `optional-services-live.py`, the CI job with the real engine: create slides, type, save, see a version, a reader cannot save, nothing reaches outside. `docs/dependencies.md` lists the image | OTH-051 |
| **OF6** | Sonnet | S | OF2, OF4 | Edit an office file attached to a page (10.6), and imported files | OTH-050 |
| **OF7** | Sonnet; Opus reviews the update rule | S | OF5 | Load test at the home-mode ceiling, the query budgets, `limits.md`, the engine's version and **Too old**, Renovate, the runbook for an advisory | OTH-052 |
| **OF8** | **Opus** | L | OF1, OF3, OF5 | **Euro-Office as an experimental engine, before 1.0.** The Document Server adapter behind the same interface, JWT, the download and callback routes on the WOPI listener, the callback with D16, the host page under the relay, its Compose service `office-editor-eo` with the containment of 4.2a and each exception named and proved live, its secret in `setup-secrets.sh`, the tile with its mark and the second warning, the CI job with the real image | ARC-091, OTH-051 |
| **OF9** | Opus | S | UP6 of spec 103 | Spec 103's helper may start the engine's service on an administrator's Install | — |

The order: OF0, OF1, then OF2 and OF3 side by side, OF4, OF5, OF8, OF6, OF7, and OF9 when UP6 has landed. All before 1.0, after the waves 1.0 already needs. OF1 to OF5 give a working add-on with Collabora on Compose; OF8 adds Euro-Office; OF6 and OF7 complete it. Ten waves with the proof; by the measures of roadmap 5.8, roughly 55 to 70 hours.

## 16. Acceptance criteria of the series

- [ ] Without the part, or without an engine, nothing of the add-on shows, and every office route answers `404`.
- [ ] A WOPI call without a valid proof, with an unknown, expired or other file's token, after logout, or after the right was taken away, is refused and audited without the token.
- [ ] A view token can never save, whatever the engine sends.
- [ ] No WOPI route answers on the main listener; no relayed path off the list answers.
- [ ] Every relayed answer carries the sandbox policy (option C) and a frame ancestor of Kenwerk's origin only.
- [ ] An upload through the API while a session holds a lock answers `409 office_file_in_use`.
- [ ] Autosaves of one session become one version, and the end of the session makes one.
- [ ] With the scanner on, an item whose newest object waits does not open for editing until it is clean; a rejected object never reaches the engine.
- [ ] The Collabora service keeps every rule of spec 115 D1, proved live; the engine reaches nothing but the WOPI listener.
- [ ] The Euro-Office service keeps every rule of spec 115 D1 except the exceptions named in `optional_services_test.go`, each proved live; it reaches nothing but the WOPI listener; a `sudo` rule inside it cannot raise its rights.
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
3. Copy the command that appears, run it on the server. Watch the line turn from "Waiting for the office editor" to "Ready" without restarting Kenwerk.
4. In a space, press Create: **Slides** is there, with its line. Choose it: the editor opens at once. Make two slides.
5. Open the same deck as a colleague in another browser: both see each other's typing. Close both. History shows one new version.
6. As someone who may only view, open the deck: it shows "View only", and nothing can be saved.
7. Search for a word on a slide: the deck is found.
8. Stop the engine (`docker compose stop office-editor`): Create no longer offers Slides, and the deck offers its download.
9. Back in Office editor, choose **Euro-Office**: it carries the mark Experimental and a second warning. Save, run the command shown, and open the same deck in it: it opens, saves a version, and History shows it beside the Collabora versions.

## 18. Provenance

All consulted on 2026-12-20. No source code of Collabora, LibreOffice, ONLYOFFICE or Euro-Office was read.

- Collabora: <https://www.collaboraoffice.com/code/>, <https://www.collaboraoffice.com/code/docker/>, <https://www.collaboraoffice.com/code/linux-packages/>, <https://www.collaboraoffice.com/code-26-04-release-notes/>, <https://www.collaboraoffice.com/subscriptions/>, <https://www.collaboraoffice.com/faqs/>, <https://www.collaboraoffice.com/trademark-policy/>, <https://www.collaboraoffice.com/blog/3-ways-collabora-online-secures-your-document-containers/>; <https://github.com/CollaboraOnline/online> (`COPYING`, `SECURITY.md`, the security advisories, `kubernetes/helm/collabora-online/README.md` and `values.yaml`); <https://hub.docker.com/r/collabora/code>; replies on <https://forum.collaboraonline.com> (threads 4033, 5023, 3675), marked as such where used; an excerpt of <https://sdk.collaboraonline.com/docs/How_to_integrate.html>. The image's `coolwsd.xml` as read in spec 115.
- Euro-Office: <https://github.com/Euro-Office>, <https://github.com/Euro-Office/DocumentServer> (README, `LICENSE`, releases), <https://github.com/Euro-Office/security-advisories>, <https://euro-office.github.io/documentation/> (installation, releases, configuration); <https://nextcloud.com/blog/euro-office-license-compliance-and-what-open-source-means/>; <https://onlyoffice.com/blog/2026/03/onlyoffice-flags-license-violations-in-euro-office-project-by-nextcloud-and-ionos>; <https://heise.de/-11322160> for dates.
- ONLYOFFICE: <https://api.onlyoffice.com/docs/docs-api/> (configuration, signature, callback handler, co-editing, saving, methods, `doceditor`), <https://github.com/ONLYOFFICE/DocumentServer> (`LICENSE`, `CHANGELOG.md`), <https://www.onlyoffice.com/blog/2026/05/onlyoffice-docs-9-4>, <https://www.onlyoffice.com/blog/2026/10/onlyoffice-docs-10>; Rapid7, <https://www.rapid7.com/blog/post/ve-from-view-only-access-to-container-root-five-vulnerabilities-in-onlyoffice-docs-fixed/>.
- WOPI: <https://learn.microsoft.com/en-us/microsoft-365/cloud-storage-partner-program/rest/concepts>, `…/rest/files/lock`, `…/online/hostpage`, `…/online/scenarios/proofkeys`.
- Content Security Policy Level 3, the `sandbox` directive and `frame-ancestors` (w3.org). RFC 6265 on cookies and ports.
- Own design otherwise, on specs 015, 032, 054, 101, 103, 111, 115, 118 and 119, and blueprints 04, 06 and 11.
