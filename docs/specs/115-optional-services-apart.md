# 115: Optional services kept apart (wave OS1)

Status: built
Phase: 1.0 (`docs/blueprint/08-roadmap/05-waves-to-1-0.md`, wave OS1)

## Problem

The helpers that read files are the largest attack surface of an installation (blueprint 06, chapter 6). Four lines on them were still open, and 1.0 needs them:

- **SEC-513** (Medium): PDF export and the preview of office files ran in one Gotenberg. Exports carry pages a person may read; office files come from anyone who may upload. A file that takes over LibreOffice in that container sees the next person's export.
- **SEC-532** (Medium): the security settings of Collabora were never read: who may call `convert-to`, and what limits it.
- **SEC-525**: draw.io's embed mode was only assumed to work on a self-hosted editor, and what the editor loads from elsewhere was never watched.
- **ARC-089**: Collabora had only ever been answered by a stand-in.

The rules that every helper shares (SEC-501, SEC-502) were written as prose, and checked for one service at a time. Wave AV1 adds a scanner for files, another helper that reads hostile files. So this wave also writes the rules down once, for any optional service, and checks them by machine in Compose and in Helm.

## The study

Everything below was tried against the real programs on 2026-12-06, not against stand-ins.

**Compose as it stood.** `pdf` and `collab` shared one internal network, `helpers`, with the app. So a helper could reach the other helper, not only the app. No helper had a limit on memory, processes or CPU, although SEC-502 asks for them. Both ran read-only and without capabilities.

**Helm as it stood.** The chart ran only the app. It had no helper and no NetworkPolicy, so the guide sent a cluster operator to run helpers on their own.

**Gotenberg 9.9.3** (`gotenberg --help` in the pinned image). It has `--chromium-disable-routes` and `--libreoffice-disable-routes`, so one image can start as either half. With LibreOffice's routes off, `/forms/libreoffice/convert` answers 404. With Chromium's routes off, `/forms/chromium/convert/html` answers 404. Neither half starts the other program.

**Collabora Online, CODE 26.04.6.2** (`collabora/code`, digest `sha256:a2f5d4e8…5342b`). Its `coolwsd.xml`, read from the image:

- `convert-to` has no password. Its only gate is `net.post_allow`, a list of client addresses. The default list holds every private range: 10/8, 172.16/12, 192.168/16 and loopback. Anything on a private network may convert. So the network is the gate.
- `net.lok_allow` decides which outside hosts a document may load from. Present and empty, it denies every host. The shipped file has it present and empty.
- `security.enable_macros_execution` is false by default.
- `admin_console.enable` is true by default. Its pages answer 403 when it is set false.
- `fetch_update_check` asks Collabora's servers for news every 10 hours.
- `storage.wopi` is allowed by default, in mode `first`: the first host that connects becomes the trusted one. Kenwerk uses no WOPI (ARC-092).
- `per_document.limit_convert_secs` and `limit_load_secs` are 100 seconds. `limit_virt_mem_mb` is unlimited.
- `ssl.enable` is true by default.
- AI, LanguageTool, Duden, DeepL and LibreTranslate are all off by default.

It started with `cap_drop: ALL`, `no-new-privileges`, a read-only root, 1 GiB of memory and 256 processes. Without capabilities it cannot build its chroot jails or mount namespaces, and it says so. It then isolates each document with landlock, and refuses to start when none of the three ways is possible. Its writable folders must be tmpfs owned by its user, 1001. A client on its network got a PDF from `POST /cool/convert-to/pdf` with the file in the field `data`. `/hosting/discovery` answered 200. Its admin console answered 403, and `/cool/getMetrics` answered 401. Collabora's own page says the CODE image is "for testing purposes only and not meant for production environments", and sells a supported image for that.

**draw.io** (`jgraph/drawio`, digest `sha256:c1f97fa5…efcc0`), framed from another origin with Kenwerk's address (`embed=1&proto=json&offline=1&stealth=1`), and every request of the page and its frame recorded:

- Embed mode works on a self-hosted editor. It sends `init`, takes `load`, and answers `export` with an `xmlpng`. It made 14 requests, all to its own origin.
- **A stored drawing can make the editor reach out.** A drawing whose shape is an image on an outside address makes the editor of whoever opens it fetch that address. That holds with `offline` and `stealth`, and also with `plugins=0`.
- The image's start script writes a content policy into `js/PreConfig.js`. Its default allows Google, GitHub, Microsoft and jQuery, and `img-src *`.
- With `DRAWIO_CSP_HEADER` set to a policy that allows only the editor's own origin, the browser blocked that image ("csp"). Editing, loading and exporting still worked.
- The start script skips every `DRAWIO_*` setting, with a warning, when it cannot write `PreConfig.js`. So a read-only root silently drops the policy.
- A plugin planted in the editor's saved settings did not load in embed mode, with or without `plugins=0`.

## Threat model

**The attacker** may upload a file or edit a page. That is any member of a space, and a guest where guests may upload. They need nothing else. Their tools:

- an office file built to exploit LibreOffice or Collabora, opened as a preview by a colleague;
- a drawing that a colleague opens in draw.io;
- a page whose export they cause.

The worst case assumed here: the file runs code in the helper as the helper's user.

**What the helper then holds and reaches, before this wave and after it:**

| Helper | Before | After |
|---|---|---|
| PDF export (Gotenberg, Chromium) | The app; the collab service over the shared network; every office file and every export, because they ran in one process tree | The app only. Office files never reach it (D4) |
| Office preview (Gotenberg, LibreOffice) | Ran inside the PDF helper, see above | Its own container on its own network: the app only. It sees office files, never an export. A takeover sees the files that later readers open as previews, until the container restarts (D4) |
| Collabora | What the operator set up. Defaults: an admin console, update checks to the internet, WOPI trusting the first host | On a network of its own when the guide is followed. Admin console off, no update checks, no WOPI, no macros, landlock jail, limits (D7) |
| Editing together (collab) | The app; the PDF helper over the shared network | The app only (D3) |
| draw.io, in the browser | Whatever the drawing named: an outside image leaks the reader's address and the time to that host | With the policy of D8, only its own origin |

**What the helper can never reach, by construction:**

- the database, on the default network, which no helper joins;
- the master key, the data volume and the secrets, because no helper mounts a volume or a secret;
- the internet, because every helper network is `internal: true` in Compose and egress is denied in Helm;
- the cluster API, because no service-account token is mounted;
- the other helpers.

**What remains.** A taken-over helper can still:

- call the app's port as any anonymous client could;
- answer the app with a wrong or hostile PDF, which goes through the checks of an upload (ARC-078);
- use its own CPU and memory up to its limit (D11).

A taken-over office helper sees the office files opened after the takeover, until it restarts. Gotenberg restarts LibreOffice after every conversion, which narrows this to the Gotenberg process itself.

## Decisions

- **D1. One table of rules for every optional service.** An optional service is any service in `compose.yaml` behind a profile, and any workload of the chart labelled `kenwerk.io/optional-service`. Each one:
  1. is on one network of its own, which is internal and which only the app shares;
  2. publishes no port, mounts no volume and no secret, and has no `network_mode`;
  3. runs read-only, with tmpfs for what it writes, each with a size;
  4. drops every capability, adds none, and runs with `no-new-privileges`;
  5. has a limit on memory, on processes and on CPU;
  6. runs as a user other than root.

  `internal/app/optional_services_test.go` checks rules 1 to 6 for every such service of `compose.yaml`, as far as the file states them (rule 6 by its `user`; the images set their own). A new service behind a profile is checked without any change to the test. `scripts/deploy-check/optional-services-live.py` proves rules 1, 3, 4, 5 and 6 on the running containers.

- **D2. The same table in Helm.** The chart gains a template, `kenwerk.optionalService`, which renders a Deployment, a Service and a NetworkPolicy for one helper. The NetworkPolicy:
  - takes in only the app's pods, on the helper's port;
  - has no egress rule, so it denies all egress, DNS included.

  The pod mounts no service-account token, gets no service links and runs under `RuntimeDefault` seccomp. Its tmpfs volumes have a `sizeLimit`, and its container has limits. `scripts/deploy-check/optional-services-helm.py` checks every workload with the label in the rendered chart. A NetworkPolicy only works on a network plugin that enforces it, so the guide says so.

- **D3. A network per helper.** The shared `helpers` network becomes `pdf`, `office` and `collab`, each `internal: true`. The app joins all three. A helper on one of them meets the app and nobody else. The cost is two more bridges on the host.

- **D4. Two instances: one makes PDFs of exports, one opens office files (SEC-513).**
  - The image `deploy/pdf` starts as one of two roles, set by `KENWERK_HELPER_ROLE`:
    - `export`, the default, turns LibreOffice's routes off;
    - `office` turns Chromium's routes off.

    Any other value refuses the start. The default keeps the existing service and the published image working as a PDF helper.
  - Compose gains the service `office`, profile `office`, with its own password, `KENWERK_OFFICE_PASSWORD`.
  - Kenwerk sends office files only to Collabora (`KENWERK_COLLABORA_URL`) or to the office helper (`KENWERK_OFFICE_URL`, with `KENWERK_OFFICE_PASSWORD`). It never sends them to the PDF helper. With neither set there is no office preview, and `/system/capabilities` says so.
  - Setting both addresses refuses the start: one installation has one converter.
  - The worker checks the office helper by its own `/health`, with its own password.

- **D5. An upgrade loses office previews until the office helper runs** (decided on the product owner's behalf). An installation that set only `KENWERK_PDF_URL` had office previews through the PDF helper. After this release:
  - the PDF helper refuses office files;
  - Kenwerk no longer sends them there;
  - office files stay a download until the operator starts the `office` profile, or sets Collabora.

  Keeping the old path as a fallback would keep the hole SEC-513 describes. The release notes, `upgrade.md` and the administration's text say what to do. Before 1.0 a change of setup is allowed (ADR-056).

- **D6. The office service in the administration names its program.** Migration 0095 adds `office_converter` (`collabora` or `libreoffice`, default `collabora`) and `office_password_sealed` to `connections`. The address stays in `collabora_url`, which now means "the address of the office service".
  - The administration shows a choice of program, the address, and, for the LibreOffice helper only, a password. The password is sealed like the PDF helper's and never shown again.
  - Choosing Collabora clears a stored password, because Collabora takes none.
  - `KENWERK_COLLABORA_URL` or `KENWERK_OFFICE_URL` in the environment locks the part.
  - While N and N+1 run together, N reads a stored LibreOffice helper as Collabora and fails its previews. That ends when the last node is upgraded, and changes no data.

- **D7. Collabora's settings (SEC-532, ARC-089).** The guide gives Collabora these settings, which the try above used:
  - `ssl.enable=false` and `ssl.termination=false`, on the closed network;
  - `admin_console.enable=false`;
  - `fetch_update_check=0`;
  - `storage.wopi[@allow]=false`;
  - `security.enable_macros_execution=false`;
  - `per_document.limit_convert_secs=60` and `limit_load_secs=60`, under the app's own limit of five minutes;
  - `mount_jail_tree=false`;
  - `home_mode.enable=true`, which also limits it to 20 connections and 10 documents.

  It runs without capabilities, read-only, with tmpfs owned by its user, and with the limits of D1. Its `post_allow` keeps the private ranges, because the network of D3 is the gate: only the app shares it. Collabora is **not** added to `compose.yaml`: the free image is for testing, and the supported one comes from Collabora under its own terms. The reference installation recommends Kenwerk's own office helper, and the guide gives Collabora's settings to those who have it. `TestTheRealCollaboraOpensOfficeFiles` tries the real CODE image in CI's container job with exactly these settings.

- **D8. draw.io talks to nobody else (SEC-525).**
  - The frame's address gains `plugins=0`.
  - The guide prescribes `DRAWIO_CSP_HEADER` with a policy that allows only the editor's own origin, and `data:` and `blob:` for images.
  - The guide says the root of draw.io must stay writable, or the image silently drops the policy (see the study).
  - `drawing-service.spec.ts` runs the real image with that policy, as the guide gives it. Kenwerk opens a new drawing in it, saves it, and opens it again as a drawing that names an outside image. The test proves that every request the page and the frame make goes to Kenwerk or to the editor, or is blocked by the policy. It runs with `E2E_DRAWING=1`, which makes `scripts/e2e` start the pinned image with `deploy/drawing/drawio.env`, as the tests of editing together run with `E2E_COLLAB`. CI runs it in the e2e job.
  - Kenwerk cannot set the headers of an editor the operator runs. So the policy is the operator's step, as the address is.
  - draw.io is not a helper of `compose.yaml`: browsers reach it, the server never does (ARC-101).

- **D9. Where the checks run.**
  - The Compose rules run as Go tests in `make check`, with a mutation for each rule.
  - The Helm rules run in `scripts/deploy-check.sh helm`.
  - The live checks run in the new part `scripts/deploy-check.sh compose`, which CI's `deploy` job runs with every part. It starts `pdf`, `office` and `collab` under a project name of its own, with a stand-in for the app and one for the database. From inside each helper it proves:
    - what the helper reaches, and what it does not;
    - the read-only root, the capabilities, the user and the limits;
    - that each half of Gotenberg refuses the other's route.

    It removes everything it started.

- **D10. How AV1's scanner fits.** The scanner is an optional service like any other. In Compose it sits behind its `scanner` profile, on its own internal network `scanner`, read-only, without capabilities, with limits, and D1's test checks it without a change. In Helm its `virusScanner` section renders through `kenwerk.optionalService`, and D2's check finds it by its label.

  The scanner needs new signatures, and rule 1 forbids a way out. The exception must be named, not a hole in the rule:
  - The updater (ClamAV's `freshclam`) runs as a service of its own. It is the only one with a network that reaches out, and it shares a volume of signatures with the scanner.
  - The scanner mounts that volume read-only. The scanner itself keeps no way out.
  - So two exceptions are named, each with its reason, in the same change, and nothing else is let through:
    - rule 1 for the updater, which reaches the signature mirror and nothing of Kenwerk;
    - rule 2 for the scanner's one read-only mount of the signatures, in D1's test (`exposure`) and in D2's check (a volume other than a scratch folder).

  AV1 decides the details. Whichever lands second fits the other.

  **Landed in wave FX17 (decided on the product owner's behalf on 2026-12-13).** Both scanner services run read-only as the user `clamav` (100:101) with no capabilities and with limits (`clamd` 4 GiB, 128 processes, 2 CPUs, `/tmp` of 1 GiB; `clamav-update` 2 GiB, 64 processes, 1 CPU, tmpfs for `/tmp` and `/var/log/clamav`). The updater starts through the image's `/init-unprivileged`, and `clamd` through a command of its own that writes its configuration to `/tmp`, because the image's `/init` needs root. The exceptions that stay are named, each with its reason, in `internal/app/optional_services_test.go`: rule 1 for `clamav-update` and the volume `clamav` (`volumeExceptions`), writable in the updater and read-only in the scanner. `scripts/deploy-check/optional-services-live.py` proves from inside the running containers that the scanner cannot write the signatures, that the updater has no write access outside its volume and tmpfs, and that both run as `clamav`.

- **D11. Limits.**

  | Service | Memory | Processes | CPU | tmpfs |
  |---|---|---|---|---|
  | `pdf` | 2 GiB | 512 | 2 | `/tmp` 1 GiB, `/home/gotenberg` 256 MiB |
  | `office` | 1 GiB | 256 | 1 | the same |
  | `collab` | 512 MiB | 128 | 1 | `/tmp` 64 MiB |

  They are the same in the chart's defaults. Chromium of a long space export is the largest user measured, at under 1 GiB. The rest is headroom. An operator may raise them.

  What a helper writes to its tmpfs counts against its memory limit, in Docker as for a memory-backed `emptyDir` in Kubernetes. So the size of a scratch folder is a ceiling, not room of its own: the memory limit binds first. The office helper holds the file, the PDF it makes and LibreOffice's work in its 1 GiB. That fits a file of the default upload limit, 100 MiB, with room to spare. An installation that raises the upload limit far past that should raise the office helper's memory too. Otherwise a very large file stops the helper: its preview fails, the file stays a download, and Compose starts the helper again.

## Behaviour

1. With `--profile pdf` only, a PDF export works, and an office file stays a download. The PDF helper answers 404 to an office file sent to it directly.
2. With `--profile office` and `KENWERK_OFFICE_URL=http://office:3000`, an office file opens as a PDF through the office helper. That helper answers 404 to HTML.
3. Kenwerk refuses to start with both `KENWERK_COLLABORA_URL` and `KENWERK_OFFICE_URL`.
4. Under Administration, Instance, General, the office service has a choice of program, an address and, for the office helper, a password. A change is audited as `connection.changed`, with the program and the address, and the password only as changed.
5. The worker's check names the office helper `office`, and checks it by its own address, never through the PDF helper.
6. A helper of `compose.yaml` reaches the app and nothing else, runs read-only, without capabilities, not as root, and within its limits.
7. The chart, with `pdfHelper.enabled` or `officeHelper.enabled`, runs that helper on the same rules, and points the app at it with its password from the release's secret.
8. A drawing opened for editing makes no request outside Kenwerk and the editor.

## Permissions and audit

- No new route. `PUT /api/v1/admin/connections/office` takes `converter`, `url` and `password`, as the PDF part takes its password. It is behind the same rule: a system administrator with a fresh login and a code from the authenticator app (spec 101).
- The audit of `connection.changed` for the office part names `converter` and `url`. It records `password` only as changed.

## Load budget

- **Requests:** none change. `/system/capabilities` reads the helpers in force from memory, as before.
- **Worker:** the check of the helpers makes one more call a minute (the office helper's `/health`) when the office helper is set. It replaces the copy of the PDF helper's result that stood for office files.
- **Reload of the connections:** two more columns in the same one-row read, every few seconds per node.
- **Host:** the office helper is a second Gotenberg. At rest it holds about 100 MiB, because it starts neither Chromium nor LibreOffice before the first file. The limits of D11 cap what the helpers together may take: 3.5 GiB and 4 CPUs with all three profiles on.

## Acceptance criteria

- [x] Every optional service of `compose.yaml` follows rules 1 to 5 of D1, and a new one is checked by itself (`TestEveryOptionalServiceIsKeptApart`, `TestEveryOptionalServiceHasANetworkOfItsOwn`).
- [x] The image starts as one half or the other, and refuses an unknown role (`TestTheHelperImageStartsAsOneHalfOnly`).
- [x] An office file never goes to the PDF helper, and goes to the office helper with its password (`TestAnOfficeFileNeverGoesToThePDFHelper`, `TestAnOfficeFileGoesToTheOfficeHelperWithItsPassword`, `TestTheOfficeHelperIsCheckedByItsOwnAddress`).
- [x] Both converters together refuse the start (`TestOneInstallationHasOneOfficeConverter`).
- [x] The administration stores the program and a sealed password, and Collabora clears the password (`TestTheOfficeServiceNamesItsProgram`, `TestCollaboraTakesNoPassword`).
- [x] The real CODE image converts with the settings of D7 (`TestTheRealCollaboraOpensOfficeFiles`, CI's container job).
- [x] The real helpers, each in its own half, make an export and open office files (`TestTheRealPDFHelperMakesAnExportAndOpensOfficeFiles`, against two instances).
- [x] The frame asks for no plugins (`drawing.test.ts`). The real draw.io makes no request outside, also for a hostile drawing (`drawing-service.spec.ts`).
- [x] The live Compose check and the Helm check pass, and each fails on a doctored copy (`scripts/deploy-check.sh compose`, `scripts/deploy-check.sh helm`).
- [x] A stored office helper goes through the guard of outgoing calls, as Collabora does (`TestAStoredOfficeHelperReachesOnlyAllowedAddresses`), and the environment locks it (`TestTheOfficeHelperInTheEnvironmentLocksTheOfficeService`).
- [x] A mutation line for each new rule.

## How the product owner tests it

1. Start the reference installation with `--profile pdf`. Export a space as PDF: it works. Open the preview of a Word file: it offers the download, and the administration says the office service is not set.
2. Add `--profile office`, set `KENWERK_OFFICE_URL=http://office:3000` and a long `KENWERK_OFFICE_PASSWORD` in `.env`, and restart. The Word file now opens as a PDF.
3. Administration, Instance, General, Office service: it says it is set by `KENWERK_OFFICE_URL`. Without that setting, choose the program "Kenwerk's office helper", fill in the address and a password, and save with a code. Choose Collabora: the password field goes away.
4. Run `bash scripts/deploy-check.sh compose`: it ends with "deploy check passed".

## Provenance

- Gotenberg 9.9.3: `gotenberg --help` in the pinned image, 2026-12-06.
- Collabora Online CODE 26.04.6.2: `/etc/coolwsd/coolwsd.xml` in the image `collabora/code:26.04.6.2.1@sha256:a2f5d4e88addd46033d8440f7a13b82f7e6fe444bf8c6b5a3eadc789f0b5342b`, and the running service, 2026-12-06. <https://www.collaboraonline.com/code/> on the terms of the image, 2026-12-06.
- draw.io: `/docker-entrypoint.sh` in `jgraph/drawio:32.8.0@sha256:c1f97fa58e3340b4ef6be808b64cbd112aa1e433fcf8e6c66f32606fbb4efcc0`, the running editor, and <https://www.drawio.com/doc/faq/supported-url-parameters>, 2026-12-06.
- Docker: `internal` networks, `--tmpfs` options, `--pids-limit` and `--memory`, as the Docker CLI documents them. Kubernetes: NetworkPolicy and the pod's `automountServiceAccountToken`, from the Kubernetes documentation.
- Own design otherwise.
