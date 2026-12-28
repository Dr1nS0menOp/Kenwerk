# Dependencies

Rule from the product owner (2026-11-04): keep this list as short as possible, to avoid constant security advisories and abandoned code. But never hand-write an important or security-critical part when a widely used, maintained module does the job, unless it lacks a feature we need. Small non-critical code gets written here and adds no dependency.

Rule from the product owner (2026-11-24): every judgement of a dependency includes its OpenSSF Scorecard and a real search for something better (other maintainers, maintained forks, big vendors, the standard library), and all security-critical and architecture-critical dependencies are reviewed together, against the base rule of 2026-11-23: recent releases and commits, advisories fixed fast, an organisation or two active maintainers, widely used with a Scorecard, an allowed licence, and as few modules as possible. Every dependency, direct and transitive, is in [the dependency inventory](dependency-inventory.md); the review and its verdicts are in [the dependency review of 2026-11-24](reports/2026-11-24-dependency-review.md).

Every direct dependency is listed with its licence and the reason it exists. Licences must be MIT, BSD, Apache-2.0 or ISC.

## Backend (Go)

| Module | Licence | Why | Approved |
|---|---|---|---|
| `jackc/pgx/v5` 5.13.0 | MIT | PostgreSQL driver. Brings its pool `jackc/puddle/v2` 2.2.4 (MIT) | Blueprint 04 |
| `nats-io/nats.go` 1.56.0, `nats-server/v2` 2.15.3 | Apache-2.0 | Message queue, embedded for small installs. Brings `nats-io/jwt/v2` 2.8.3, `nats-io/nkeys` 0.4.17 (Apache-2.0) and `klauspost/compress` 1.20.5 (BSD-3, Apache-2.0 and MIT for its parts) | Blueprint 04 |
| `google/uuid` 1.6.0 | BSD-3 | UUIDv7 ids, and the name-based v5 ids of five places. An exception to the base rule: see Exceptions below | Blueprint 05 |
| `golang.org/x/crypto` 0.61.0 | BSD-3 | Argon2id password hashing; XChaCha20-Poly1305, the outer layer of stored files and of the keys that seal them (spec 112, D14) | Blueprint 06; spec 112 |
| `cloudflare/circl` 1.6.5, only `sign/slhdsa` | BSD-3, read from its `LICENSE` | SLH-DSA-SHAKE-256s (FIPS 205) for every signature Kenwerk makes (spec 112, D1, D2). Go has no SLH-DSA, and a hash-based signature scheme must not be hand-written. Judged on 2026-12-05 against the base rule of 2026-11-23: release v1.6.5 of 2026-08-05 (and v1.6.4, v1.6.3 within the year); Cloudflare's research team, two main authors with 389 and 157 commits and ten more contributors; a dependency of `ProtonMail/go-crypto`, which go-git and many others use, while `sign/slhdsa` itself is young; four advisories since 2023, each fixed in a release, none in `sign/slhdsa`; its own test runs the NIST ACVP vectors of every parameter set. Kenwerk adds a known-answer test with an ACVP key-generation vector and a pinned key. Something better: Go's standard library has ML-DSA but no SLH-DSA, and the product owner chose SLH-DSA for resting on a hash function alone. What it requires, `golang.org/x/crypto` and `golang.org/x/sys`, is already here. Verdict: accepted. Built without the race detector's instrumentation in `scripts/test-race.sh` (spec 112, D24) | The product owner, 2026-12-05 (spec 112) |
| `coreos/go-oidc`, `golang.org/x/oauth2` 0.38.0 | Apache-2.0, BSD-3 | OIDC login. Token verification must not be hand-written. Brings `go-jose/go-jose/v4` 4.1.9 (Apache-2.0, with BSD-3 for its JSON package) | Blueprint 04 |
| `go-webauthn/webauthn` | BSD-3 | Passkeys. Far too intricate to write ourselves. Brings `fxamacker/cbor/v2` 2.10.0 (MIT) and `tinylib/msgp` 1.6.5 with `philhofer/fwd` 1.2.1 (MIT) | Blueprint 04 |
| `creachadair/otp` 0.5.6 | BSD-3, read from its `LICENSE` | TOTP codes by RFC 6238 (`internal/identity/totp.go`). Only its root package, which needs nothing but the standard library: its `otpauth` package would bring `creachadair/wirepb`, which has no release, so the `otpauth://` address for the QR code is a few lines of URL building of our own, with no cryptography in it. Replaced `pquerna/otp` (no commit since 2025-08, nobody active) in wave DA3; seeds enrolled before keep working. An exception to the base rule: see Exceptions below | The product owner, 2026-11-24 |
| `boombuler/barcode` 1.1.1 | MIT | The QR code for enrolling an authenticator app. Came with `pquerna/otp` before; direct since wave DA3, as `creachadair/otp` draws no QR codes | The product owner, 2026-11-04 and 2026-11-24 |
| `yuin/goldmark` | MIT | Markdown parser, no dependencies of its own | The product owner, 2026-11-04 |
| `golang.org/x/net/html` 0.65.0 | BSD-3 | HTML import. Parsing hostile HTML must not be hand-written. | The product owner, ADR-026 |
| `go.yaml.in/yaml/v3` 3.0.6 | MIT and Apache-2.0, read from its `LICENSE` and `NOTICE` | The configuration file (spec 056). Parsing YAML must not be hand-written. The maintained successor of the archived `gopkg.in/yaml.v3`; it needs no other module, and was already in the build through a test library | The product owner, ADR-040; spec 048 D4 |
| `go.opentelemetry.io/otel`, `otel/trace`, `otel/sdk`, `otel/exporters/otlp/otlptrace/otlptracehttp` 1.47.0 | Apache-2.0, read from each module's `LICENSE` | Traces over OTLP (spec 060), off by default. The official SDK: the wire format and batching must not be hand-written. No contrib modules (`otelhttp`, `otelpgx`): the middleware, query tracer and NATS headers are our own few lines, so no attribute is added that spec 060 D6 forbids. They bring `go.opentelemetry.io/otel/metric`, `otel/log`, `otel/exporters/otlp/otlptrace`, `go.opentelemetry.io/auto/sdk` 1.2.2 (Apache-2.0), `go.opentelemetry.io/proto/otlp` 1.11.1 (Apache-2.0), `google.golang.org/protobuf` (BSD-3), `google.golang.org/grpc` 1.85.0 and `google.golang.org/genproto/googleapis/api` and `/rpc` of 2026-11-23 (Apache-2.0), `grpc-ecosystem/grpc-gateway/v2` 2.34.0 (BSD-3), `go-logr/logr` and `go-logr/stdr` (Apache-2.0), `cenkalti/backoff/v5` (MIT), `cespare/xxhash/v2` (MIT): the OTLP protocol package links its gRPC stubs even for HTTP. Each licence read from the module's own file | The product owner, ADR-040; spec 048 D5 |
| `modelcontextprotocol/go-sdk` 1.8.0 | MIT for its existing code, Apache-2.0 for new contributions, read from its `LICENSE` | The Model Context Protocol for `kenwerk mcp` (spec 096, wave MC3): the official SDK, which speaks revision 2026-07-28 and the older ones. The protocol's framing, versions and life cycle are not ours to keep up with by hand. It brings `google/jsonschema-go` 0.4.3 (MIT), which also checks the arguments of every tool against its schema, `yosida95/uritemplate/v3` (BSD-3), and `segmentio/encoding` and `segmentio/asm` (MIT); and it links `golang-jwt/jwt/v5` (MIT), which was already in the module graph, for its OAuth helpers. Each licence read from the module's own file | The product owner, 2026-11-22 (spec 096, question 2) |
| `authelia.com/provider/oauth2` 0.4.5 | Apache-2.0, read from its `LICENSE` | The authorization server for the apps of assistants (spec 096, wave MC4b): OAuth 2.1 with PKCE `S256` only, single-use codes, refresh tokens that rotate and end their whole connection on reuse, revocation (RFC 7009), RFC 8707 resource indicators, RFC 9207 `iss` and Client ID Metadata Documents, under its own OAuth 2.1 profile. The maintained fork of `ory/fosite`, which has had no commit since 2025-07. Checked again on 2026-11-28: release 0.4.5 of 2026-11-21, no advisory at OSV for it or any module it brings, OpenSSF Scorecard 6.5 (2026-11-28; Code-Review 0 and Security-Policy 0; its Vulnerabilities 0 comes from the npm packages of the repository's own tooling, not from what Kenwerk compiles). It brings six modules new to Kenwerk: `authelia.com/provider/jose` 0.2.1 (Apache-2.0), `dgraph-io/ristretto/v2` 2.4.2 (Apache-2.0), `dustin/go-humanize` 1.0.1 (MIT), `pkg/errors` 0.9.1 (BSD-2), and `hashicorp/go-retryablehttp` 0.7.8 and `hashicorp/go-cleanhttp` 0.5.2 (MPL-2.0); the last three are exceptions, see below. Kenwerk names `go-retryablehttp` itself only to hand the library the outward client of the instance for fetching published client documents. Each licence read from the module's own file. On **watch** for rule 3 | The product owner, 2026-11-24 (spec 096, question 5) |
| `golang.org/x/text/unicode/norm` 0.45.0 | BSD-3 | Unicode NFC for passwords (SEC-107), and NFC and NFD for the words a search asks for (spec 080, wave FX55). It was already in the build through other modules; only its listing is new. Unicode tables must not be hand-written. | Spec 035 |

## Data

| Data | Licence | Why | Approved |
|---|---|---|---|
| SecLists `xato-net-10-million-passwords.txt` (`internal/identity/leaked/passwords.bloom`) | MIT | The check of new passwords against leaked ones, which must work offline. Kept as a Bloom filter of 10 MB, never as text. `go run ./cmd/password-filter list.txt internal/identity/leaked/passwords.bloom` rebuilds it. Source: `github.com/danielmiessler/SecLists`, `Passwords/Common-Credentials/`, sha256 `c95989fe...72fe`, 5,054,227 unique entries in lower case | The product owner, 2026-11-05 |

## Web builds, not compiled here

Downloaded by `scripts/fetch-craft.py`, which refuses any file but the pinned release. The files are stored in `web/public/vendor/`, each with its LICENSE-MIT, LICENSE-APACHE, NOTICE and ATTRIBUTION.md, and `scripts/craft-checksums.sha256` with a test keeps them unchanged. They are loaded only when someone opens a file in them, in a sandboxed frame without `allow-same-origin`. The ArtCraft name and logos stay unmodified, as part of the product; a fork of these builds must remove them. Spec 019 holds the measurements.

| Build | Licence | Why | Pin | Approved |
|---|---|---|---|---|
| PdfCraft 0.18.2 (`storytold/pdfcraft`, `pdfcraft-web-0.18.2.zip`, 18.7 MiB) | MIT or Apache-2.0 | Viewing and changing a PDF in the browser | sha256 `3f2c11ae...6867` | The product owner, ADR-026 |
| GridCraft 0.16.1 (`storytold/gridcraft`, `gridcraft-web-0.16.1.zip`, 8.9 MiB) | MIT or Apache-2.0 | Opening a spreadsheet file, or a database for heavy work | sha256 `496785cf...8368` | The product owner, 2026-11-06 |

## Pictures

| What | Licence | Why |
|---|---|---|
| Kenney, Animal Pack Remastered: the 30 round PNGs in `web/public/animals/`, 115 KB, with its `LICENSE.txt` | CC0 1.0 | The animals of spaces (ADR-031). No code. Credit is not required, and it is given here with thanks |

## The service for editing together (Node.js, optional)

Only in the `collab` container, and only where an operator installs it. Pinned in `collab/package-lock.json`. Node.js security updates apply from then on.

| Package | Licence | Why | Decided |
|---|---|---|---|
| `@hocuspocus/server` 4.9.0, `@hocuspocus/common` 4.9.0 | MIT, read from each package | The WebSocket server for Yjs | ADR-026 |
| `yjs` 13.6.33, `y-protocols` 1.0.7, `lib0` 0.2.120 | MIT | The shared document | ADR-026 |
| `crossws` 0.4.17, `async-mutex` 0.5.0, `isomorphic.js` 0.2.5, `kleur` 4.1.5 | MIT | Come with Hocuspocus | ADR-026 |
| `tslib` 2.9.1 | 0BSD | Comes with `async-mutex` | ADR-026 |

## Helper images (optional)

Separate programs in their own containers, reached over HTTP, never linked into Kenwerk. An operator runs them only when they want what they give.

| Image | Licence | Why | Approved |
|---|---|---|---|
| `gotenberg/gotenberg` 9.14.0, pinned by digest, as the base of our image `kenwerk-pdf` (`deploy/pdf`) | MIT (Gotenberg; it carries Chromium, BSD-3-Clause, and LibreOffice, MPL-2.0, as separate programs) | PDF export and the PDF preview of office files (ADR-026). Our image adds Debian's security updates since upstream's build, and Kenwerk's settings: no outside fetches, no JavaScript, no macros, and none of the routes for changing PDF files, which Kenwerk never calls. CI builds and scans it on every change and every night; `.github/workflows/pdf-image.yml` publishes it, signed, at every release and every Monday, only when its scan is clean; Renovate moves the base | ADR-026; Gotenberg 9 decided on the product owner's behalf (wave GB1); the weekly published image approved by the product owner on 2026-11-28 |
| `clamav/clamav` 1.5.5, pinned by digest, ClamAV's official image | GPL-2.0, read from its `COPYING`; a separate program that Kenwerk only talks to over a socket, so its licence does not reach Kenwerk | The virus scanner of compose.yaml (profile `scanner`) and of the Helm chart (spec 111). Maintained by Cisco Talos and a team of maintainers, released every few months, and the scanner most self-hosted software offers. An operator may use any other clamd or ICAP scanner instead | The product owner, ADR-056 (`ClamAV, or a hook`); this image chosen in wave AV1 |
| `collabora/code` 26.04.6.2.1, pinned by digest in `.github/workflows/ci.yml` (CI only) | MPL-2.0 (Collabora Online); the image's terms say it is for testing, not production | CI tries Kenwerk's office previews against the real Collabora with the settings `install.md` gives (spec 115, D7). Kenwerk does not ship it, and `compose.yaml` does not run it: an operator who wants Collabora takes Collabora's supported image under its own terms | Spec 115; a test only, decided on the product owner's behalf |
| `jgraph/drawio` 32.8.0, pinned by digest in `scripts/e2e` (tests only) | Apache-2.0 | The e2e test of drawing runs the real editor with the policy of `deploy/drawing/drawio.env` (spec 115, D8). Kenwerk does not ship it; the operator runs it on an address of their own | ADR-026; the test decided on the product owner's behalf |

## Release tools (CI only, never in the product)

They build, list and sign a release in `.github/workflows/release.yml` and the CI job `release-dry-run` (spec 057). Nothing of them ends up in the binary, the packages or the image. Each is pinned by version, and each action by commit SHA.

| Tool | Licence | Why | Approved |
|---|---|---|---|
| GoReleaser 2.20.3 (OSS), with nFPM | MIT, read from its `LICENSE.md` | Archives, `.deb` and `.rpm`, checksums | The product owner, ADR-040 |
| cosign 3.1.4 | Apache-2.0 | Keyless Sigstore signatures of `checksums.txt` and the image | Spec 048 D7 |
| syft 1.57.2 | Apache-2.0 | The SBOMs in SPDX and CycloneDX | Spec 048, OPS-094 |
| `actions/attest-build-provenance` 4.2.2 | MIT | SLSA provenance through GitHub | Spec 048, OPS-094 |

## Deployment checks (CI only, never in the product)

They check the deployment templates in `scripts/deploy-check.sh` and the CI job `deploy` (spec 099), and the release workflow publishes the Helm chart with the same `helm`. Nothing of them ends up in the binary, the packages or the images. Each is pinned by version and sha256 in the script; cfn-lint and its packages by hash in `scripts/deploy-check/cfn-lint.txt`, and PyYAML for the check of the optional services by the same hash in `scripts/deploy-check/pyyaml.txt`. An operator who deploys with a template uses the platform's own tools, which are theirs to choose.

| Tool | Licence | Why | Approved |
|---|---|---|---|
| Helm 4.3.2 | Apache-2.0 | `helm lint`, `helm template`, and packaging and pushing the chart | Spec 099 D15 |
| kubeconform 0.8.0 | Apache-2.0 | The rendered chart against the schemas of Kubernetes 1.33 | Spec 099 D15 |
| Five schemas of `yannh/kubernetes-json-schema`, commit `d1c4696e` | Apache-2.0 | What kubeconform reads, copied into `scripts/deploy-check/schemas`, so that no download decides the check | Wave CI5 |
| Bicep 0.48.1 | MIT | `bicep lint`, and building `azuredeploy.json` | Spec 099 D15 |
| OpenTofu 1.13.8 | MPL-2.0 | `tofu validate` and `fmt` of the module and examples | The coordinator allowed MPL-2.0 for these CLIs; spec 099 D16 |
| Terraform 1.5.7 | MPL-2.0 | The same with Terraform. The last MPL-2.0 release: later ones are BUSL-1.1, which is not allowed | As above |
| `hashicorp/helm`, `kubernetes`, `random`, `google` providers | MPL-2.0 | Downloaded by `init` so `validate` can check the module and examples | Decided on the product owner's behalf, spec 099 D16, may be overruled |
| `python:3.13-slim`, pinned by digest in the script | PSF-2.0 for Python, with the licences of its Debian packages | The image cfn-lint and the check of the Helm chart's helpers run in, so no Python is installed on the runner; the live check of the Compose helpers probes from it | As above |
| cfn-lint 1.60.0, with jsonpatch, jsonpointer, networkx (BSD-3-Clause), mpmath, sympy (BSD), PyYAML (MIT), regex (Apache-2.0 and CNRI-Python), typing_extensions (PSF-2.0) | MIT-0 | The CloudFormation template, with warnings as failures | As above: MIT-0 and PSF-2.0 are permissive, but not on the list |

## Load test (CI only, never in the product)

The CI job `load-smoke` runs k6 against the real binary on every push and pull request (wave LT1), through `scripts/load/smoke.sh`, which pins it by version and by the sha256 of its release archive; `scripts/browser-work/k6.sh` keeps the same pin for the measurements of wave BW0. The manual stress test of `scripts/stress/` uses the same tool. Nothing of it ends up in the binary, the packages or the images.

| Tool | Licence | Why | Approved |
|---|---|---|---|
| k6 2.4.0, the official `linux-amd64` release archive, sha256 `5a5ecf23...abb87` | AGPL-3.0, read from its `LICENSE` | Sends the load of the smoke test and checks its thresholds. Run unmodified as a separate program and never linked or shipped, which blueprint 02 allows, as for golangci-lint. Scorecard 7.7 (2026-11-23), Maintained 10, Code-Review 10, Pinned-Dependencies 9; Signed-Releases 0, so the pin is the sha256 that the release's `k6-v2.4.0-checksums.txt` publishes. Grafana Labs maintains it, with a release a month or more. Compared: Locust (MIT, 6.6) would need Python packages installed on the runner; Gatling (Apache-2.0, 5.4) needs a JVM; vegeta (MIT, 3.6) and hey (Apache-2.0, 3.4) score Maintained 0. The official `grafana/setup-k6-action` has no Scorecard and 22 stars, so the script downloads the release itself | The product owner, 2026-11-24 (load test in CI); the tool decided on their behalf in wave LT1, may be overruled |

## Deliberately not a dependency

| Part | Decision | Why |
|---|---|---|
| Sanitiser (`bluemonday`, in the blueprint) | Not used | We store no HTML. `document.Normalize` rebuilds documents from an allow-list, which is stricter. |
| `sqlc` (in the blueprint) | Not used | Hand-written parameterised SQL has been enough, and it saves a code generation step. |
| SCIM library | Not used | The only Go server library is not widely used. Our part is JSON mapping plus `eq` filters, and the real checks stay in the identity module. Revisit if clients need more of the protocol. |
| Version comparison | Own code | A small longest-common-subsequence routine, not security critical. |
| Encryption | Standard library | AES-GCM, Ed25519 and HKDF all come from Go itself. `internal/keys` only arranges them. |
| Rate limiter, migration runner | Own code | Small, and the blueprint allows our own migration runner. |
| TipTap colour, highlight and alignment packages | Own marks | They store free values, and our documents only allow names from a list (spec 008). Each mark is a few lines. |
| TipTap drag handle | Own code | Ours moves top-level blocks and is small. Yjs is here now, so it could be looked at again. |
| Emoji data | Own list | About 150 common emoji with our own keywords in `emoji.json`. The characters come from the system font, so nothing else ships. |
| Routing (`@tanstack/react-router`, in blueprint 04) | Own code | `web/src/router.tsx`, a small router over the browser's history. About a dozen screens did not justify a dependency. |
| clamd and ICAP client (spec 111) | Own code, standard library only | No Go client of either is maintained by more than one person with a release in the last year, as the rule for security-relevant parts asks. Both protocols are small: `internal/virusscan` speaks clamd's `INSTREAM` and ICAP's `RESPMOD` (RFC 3507), each with tests against a stand-in server and a live test against the real clamd. |
| Message bus for jobs | PostgreSQL | Imports and periodic tasks use a table with `SKIP LOCKED`. One moving part fewer than a second NATS consumer. Events still go through the outbox and NATS. |

## Frontend (npm)

See `web/package.json`. The list and its reasons are below, and `scripts/check-licenses.sh` fails the build on a licence outside the allow-list.

| Package | Licence | Why | Approved |
|---|---|---|---|
| `react`, `react-dom` | MIT | UI | Blueprint 04 |
| `@tanstack/react-query` 5.108.4 | MIT | Server state and caching | Blueprint 04 |
| `@tiptap/*` 3.35.0 | MIT | Editor, on ProseMirror (MIT): `prosemirror-model` 1.25.13, `-transform` 1.12.7 and the rest at their newest, apart from `prosemirror-view`, held at 1.42.9 by `overrides` in `web/package.json`: 1.43.0 (2026-11-19) moved mouse selection from the browser into the library, and with it a click on a file tile no longer selects the tile, so its tools never show (`file-details.spec.ts`). 1.42.9 has no known advisory; move on once a later release passes the end-to-end tests | Blueprint 04 |
| `yjs` 13.6.33 | MIT | The shared document that merges by itself | ADR-026 |
| `@tiptap/extension-collaboration` 3.35.0, `@tiptap/extension-collaboration-caret` 3.35.0, `@tiptap/y-tiptap` 3.3.1 | MIT, read from each package | Connect the editor to Yjs, with cursors and an undo per person. Pinned together with TipTap | ADR-026 |
| `@hocuspocus/provider` 4.9.0 | MIT, read from the package | Talks to the service | ADR-026 |
| `y-protocols` 1.0.7, `lib0` 0.2.120 | MIT | Come with Yjs | ADR-026 |
| `@tiptap/suggestion` | MIT | The menus at the cursor for `/` and `:`. Its helper for placing a popup, `@floating-ui/dom`, was already there through `@tiptap/react`. | The product owner, 2026-11-05 |
| `i18next` 26.7.2, `react-i18next` 17.1.13 | MIT | Translation framework | Blueprint 04 |
| `lowlight` 3.3.0, `highlight.js` 11.12.0 | MIT, BSD-3 | Colours in code blocks. lowlight asks for highlight.js 11.11, so `overrides` in `web/package.json` gives it 11.12.0, the one copy in the tree: 11.12.0 bounds two grammars that could take very long on crafted text, and changes no API that lowlight uses. lowlight is an exception to the base rule: see Exceptions below | The product owner, 2026-11-04 |

Development only: `vite`, `typescript`, `vitest`, `eslint`, `prettier`, `@playwright/test`, `@axe-core/playwright`, all named in blueprint 09.

| Package (development only) | Licence | Why | Approved |
|---|---|---|---|
| `@stryker-mutator/core` 10.1.1, `@stryker-mutator/vitest-runner` 10.1.1 | Apache-2.0, read from each package | Mutation testing of the frontend logic (`make mutation-web`, spec 097): it proves the unit tests catch changed code, which coverage cannot. Writing a mutation tester ourselves would be a large, non-critical project. They bring 157 packages, all development only and never in a build: MIT, Apache-2.0, ISC, BSD and 0BSD, apart from `caniuse-lite` (CC-BY-4.0, browser data, through Babel). Pinned exactly, installed with `npm install --before` a date two weeks back. `overrides` in `web/package.json` give Stryker `minimatch` 11.0.9 in place of 10.2.6 (GHSA-g3hv-75wg-m249) and its `typed-rest-client` `qs` 6.17.1 in place of 6.15.1 (four advisories fixed in 6.16.1), both scoped to Stryker alone; `make mutation-web` was run with them (wave DA3) | The product owner, 2026-11-21 (wave QG1) |

### The UI stack (ADR-059), installed in wave UI1

shadcn/ui on Base UI, with Tailwind CSS v4 held to our tokens (spec 123). Wave UI1 installed these, pinned exactly, in `web/package.json`, and the inventory lists them (`@base-ui/react` and the Tailwind packages as `architecture`); the lock holds exactly the tree below. No shadcn/ui code is copied yet, so its licence text joins the third-party licences with the first copied file (wave UI2). The facts were read on 2026-12-19 from the npm registry (latest version, its date, licence field, number of npm publishers, direct dependencies) and the OpenSSF Scorecard API; "no answer" means the Scorecard API held no result for the repository that day. The tree the spike of wave UI0 installed (branch `wave-ui0-spike`) is the source of the transitive lists.

| Package | Licence | Why | Facts on 2026-12-19 | Approved |
|---|---|---|---|---|
| `@base-ui/react` 1.10.0 | MIT | The primitives under the copied shadcn/ui components: menu, dialog, popover, tabs, toast, drawer, autocomplete and the rest, with focus, keyboard and placement handled in one maintained place. The only runtime package of the UI stack. Not security-relevant (it parses no untrusted input and holds no secrets), but hard to replace once built in, so the inventory marks it `architecture` | Released 2026-12-18 (1.9.0 on 2026-10-09); 8 npm publishers, MUI's organisation (`mui/base-ui`); Scorecard 7.7 (2026-12-19; Maintained 10, Code-Review 8). Five direct dependencies, below | ADR-059, on the product owner's behalf, 2026-12-19. The version, one day old when read, is the product owner's to confirm at UI1 |
| `@base-ui/utils` 0.6.0 | MIT | Comes with `@base-ui/react`; new to Kenwerk | Released 2026-12-18; the same 8 publishers and repository as Base UI | With `@base-ui/react` |
| `@floating-ui/react-dom` 2.1.10 | MIT | Comes with `@base-ui/react`, which places its lists with it; new to Kenwerk. It moves `@floating-ui/dom` and `@floating-ui/core` from 1.8.0 to 1.8.1, which TipTap's popups share | Released 2026-12-18; 2 npm publishers; Scorecard: no answer for `floating-ui/floating-ui` | With `@base-ui/react` |
| `@floating-ui/utils` 0.2.13 | MIT | Comes with `@base-ui/react`; already in the tree through TipTap (0.2.12) | Released 2026-12-18; 2 npm publishers; Scorecard: no answer | With `@base-ui/react` |
| `reselect` 5.3.0 | MIT | Comes with `@base-ui/utils`; new to Kenwerk | Released 2026-08-22; 6 npm publishers, the Redux organisation; Scorecard 6.4 (2026-11-23) | With `@base-ui/react` |
| `@babel/runtime` 7.29.13 in the tree (latest 8.1.8) | MIT | Comes with `@base-ui/react`; already in the tree through react-i18next | Latest released 2026-12-15; 4 npm publishers, the Babel organisation; Scorecard 6.9 (2026-11-30) | With `@base-ui/react` |
| `use-sync-external-store` 1.7.0 | MIT | Comes with `@base-ui/react`; already in the tree | Released 2026-09-09; 1 npm publisher, the React team's release account; Scorecard of `facebook/react` 7.3 (2026-12-14) | With `@base-ui/react` |
| `tailwindcss` 4.3.5 (development only) | MIT | Structure utilities under our tokens: its default theme is off and every entry of its theme names a token, so a utility can only produce a value the design standard allows. Its output is plain CSS; nothing of it ships | Released 2026-11-06; 3 npm publishers, Tailwind Labs' organisation; Scorecard 6.7 (2026-12-14; Maintained 10, Code-Review 3). No dependencies | ADR-059, on the product owner's behalf, 2026-12-19 |
| `@tailwindcss/vite` 4.3.5 (development only) | MIT | Runs Tailwind in the Vite build. Brings `@tailwindcss/node` and `@tailwindcss/oxide` 4.3.5 (MIT, the same publishers; `oxide` installs one native build for the platform), and through them `lightningcss` 1.33.0 (MPL-2.0, allowed for tools only by `scripts/check-licenses.mjs`; released 2026-07-20, 1 npm publisher, Scorecard: no answer for `parcel-bundler/lightningcss`), `jiti` 2.7.0, `enhanced-resolve` 5.27.3, `tapable` 2.3.6 and `@jridgewell/remapping` 2.3.5 (MIT), and `graceful-fs` 4.2.12 (BlueOak-1.0.0, allowed for tools only); `magic-string` and `source-map-js` were there already | Released 2026-11-06; 3 npm publishers; Scorecard 6.7 (the Tailwind repository) | ADR-059, on the product owner's behalf, 2026-12-19 |

shadcn/ui itself is copied code, not a package: each copied file carries `SPDX-License-Identifier: Apache-2.0 AND MIT` and a line naming shadcn/ui, and `THIRD_PARTY_LICENSES` gains its licence text in UI1. Its command line tool is run into a scratch folder, never installed. Not taken, with the reasons and figures of 2026-12-17 in sections 2 and 5 of the study: Radix (Scorecard 4.6), React Aria (the fallback if Base UI stalls), Sonner (writes a `<style>` element the CSP refuses), cmdk (no release since 2025-03-14), Vaul (unmaintained), class-variance-authority, clsx and tailwind-merge (about 35 lines of our own instead), lucide-react (our own icons), motion and tw-animate-css (CSS transitions suffice), NumberFlow, BoardUI, Recharts (only as a measured, lazy fallback for the charts of the administration).

## Quality tools (make check and CI only, never in the product)

Run as separate programs with `go run module@version`, so the Go checksum database verifies every module they are built from, as for staticcheck and govulncheck. Nothing of them is linked into Kenwerk or shipped. Spec 097 says what each catches.

| Tool | Licence | Why | Approved |
|---|---|---|---|
| golangci-lint 2.15.0 | GPL-3.0, read from its `LICENSE` | Runs gocyclo (BSD-3), funlen (MIT), dupl (MIT) and gosec (Apache-2.0) with one configuration, `.golangci.yml`, and one JSON report for the ratchet. A GPL tool called as a separate process is allowed by blueprint 02; it never touches our code's licence | The product owner, 2026-11-21 (wave QG1) |
| gitleaks 8.30.1 | MIT, read from its `LICENSE` | The secret scan of the working tree and of every commit, with `.gitleaks.toml` | The product owner, 2026-11-21 (wave QG1) |
| govulncheck 1.10.0 | BSD-3 | Known vulnerabilities in the Go code and every module it requires (`make vuln`) | Blueprint 09 |
| Semgrep 1.186.0, the `semgrep/semgrep` image pinned by digest | LGPL-2.1, read from its `LICENSE` | The scan with the Go, TypeScript, React and secrets rules in CI. Runs in its own container, never linked into Kenwerk | ADR-038 |

## Image and web scanners (CI only, never in the product)

They scan what CI builds, in the job `container` and in `pdf-image.yml`. A finding they report fails the build. Measured on 2026-11-28 for the product owner's rule for security tools (base rule of 2026-11-23); the counts of authors are from the dependency review of 2026-11-24.

| Tool | Licence | Why | Scorecard and maintenance | Approved |
|---|---|---|---|---|
| `anchore/scan-action` 7.4.3, pinned by commit `11983a512817154c80a9db660c1a184be7513ed6`, running Grype 0.122.1 (pinned by `grype-version`) | MIT (action), Apache-2.0 (Grype) | Known vulnerabilities in every image: the operating system packages, the Go binary and the npm packages inside. It fails on a High or Critical finding that has a fix (`--fail-on high --only-fixed`). Replaced `aquasecurity/trivy-action` in wave DR1: that action had one author in its last 6 months, and the Trivy project's supply chain was compromised in March 2026 (GHSA-69fq-xp46-6x23). The commit was checked against the tag with `git ls-remote` on 2026-11-28 | Action 8.3 (2026-11-23; Maintained 10, Code-Review 10, Pinned-Dependencies 10), release 2026-11-23, 7/3 authors in 12/6 months. Grype 8.2 (2026-05-18; Maintained 10, Code-Review 8, Signed-Releases 8), release 2026-11-18, 47/34 authors. Both are Anchore's, an organisation, which also makes syft and the SBOM action used for releases | The product owner, 2026-11-24 |
| ZAP 2.17.0, the image `ghcr.io/zaproxy/zaproxy:stable` pinned by digest, run with its own `zap-baseline.py` | Apache-2.0 | The baseline scan of the running app image (ADR-038), with the rules of `.zap/rules.tsv`. Replaced `zaproxy/action-baseline` in wave DR1, which had no release since 2025-10-24 (rule 1); the step runs the image the way the action did | 6.8 (2026-11-16; Maintained 10, Code-Review 10, Signed-Releases 0, so the pin is the digest). Release 2.17.0 on 2025-12-15, and the `stable` image rebuilt since (2026-11-03). The ZAP project, an organisation with many authors | The product owner, 2026-11-24 |

## Versions of the security-relevant dependencies

The product owner's rule (2026-11-23): what matters for security is kept maintained and patched quickly. This table holds the version in use, the date that version was released, and the licence, for every security-relevant dependency that wave DU1 moved. Change it with every update. The base images are pinned by digest in the `Dockerfile`, `collab/Dockerfile`, `compose.yaml` and CI; the date is when the digest was refreshed.

| Dependency | Version | Released | Licence |
|---|---|---|---|
| `golang.org/x/crypto` | 0.61.0 | 2026-12-09 | BSD-3 |
| `cloudflare/circl` | 1.6.5 | 2026-08-05 | BSD-3 |
| `golang.org/x/net` | 0.65.0 | 2026-12-09 | BSD-3 |
| `golang.org/x/oauth2` | 0.38.0 | 2026-11-06 | BSD-3 |
| `golang.org/x/text` | 0.45.0 | 2026-12-09 | BSD-3 |
| `golang.org/x/sys` | 0.51.0 | 2026-12-02 | BSD-3 |
| `golang.org/x/sync` | 0.25.0 | 2026-10-15 | BSD-3 |
| `go-jose/go-jose/v4` | 4.1.9 | 2026-11-05 | Apache-2.0, BSD-3 |
| `jackc/pgx/v5` | 5.13.0 | 2026-11-11 | MIT |
| `jackc/puddle/v2` | 2.2.4 | 2026-11-16 | MIT |
| `nats-io/nats-server/v2` | 2.15.3 | 2026-11-11 | Apache-2.0 |
| `nats-io/nats.go` | 1.56.0 | 2026-11-17 | Apache-2.0 |
| `nats-io/jwt/v2` | 2.8.3 | 2026-11-06 | Apache-2.0 |
| `nats-io/nkeys` | 0.4.17 | 2026-11-05 | Apache-2.0 |
| `klauspost/compress` | 1.20.5 | 2026-11-19 | BSD-3, Apache-2.0, MIT |
| `google.golang.org/grpc` | 1.85.0 | 2026-10-27 | Apache-2.0 |
| `grpc-ecosystem/grpc-gateway/v2` | 2.34.0 | 2026-11-16 | BSD-3 |
| `google.golang.org/genproto/googleapis/api`, `/rpc` | commit `1e707ab9fbc2` | 2026-11-23 | Apache-2.0 |
| `go.opentelemetry.io/auto/sdk` | 1.2.2 | 2026-11-20 | Apache-2.0 |
| `go.opentelemetry.io/proto/otlp` | 1.11.1 | 2026-09-30 | Apache-2.0 |
| `fxamacker/cbor/v2` | 2.10.0 | 2026-10-28 | MIT |
| `tinylib/msgp` | 1.6.5 | 2026-09-30 | MIT |
| `philhofer/fwd` | 1.2.1 | 2026-10-16 | MIT |
| `boombuler/barcode` | 1.1.1 | 2026-11-22 | MIT |
| `creachadair/otp` | 0.5.6 | 2026-11-08 | BSD-3 |
| `@tiptap/*` | 3.35.0 | 2026-11-20 | MIT |
| `@tiptap/y-tiptap` | 3.3.1 | 2026-11-20 | MIT |
| `@hocuspocus/provider`, `/server`, `/common` | 4.9.0 | 2026-11-20 | MIT |
| `@tanstack/react-query` | 5.108.4 | 2026-11-23 | MIT |
| `i18next` | 26.7.2 | 2026-11-05 | MIT |
| `react-i18next` | 17.1.13 | 2026-11-05 | MIT |
| `prosemirror-model` | 1.25.13 | 2026-11-08 | MIT |
| `prosemirror-view` (held, see `@tiptap/*` above) | 1.42.9 | 2026-10-31 | MIT |
| `prosemirror-transform` | 1.12.7 | 2026-11-19 | MIT |
| `prosemirror-history`, `-inputrules`, `-schema-list` | 1.5.2, 1.7.0, 1.6.1 | 2026-11-19 | MIT |
| `lib0` | 0.2.120 | 2026-11-09 | MIT |
| `highlight.js` | 11.12.0 | 2026-08-12 | BSD-3 |
| `eslint` (development only) | 10.15.0 | 2026-11-13 | MIT |
| `typescript-eslint` (development only) | 8.74.0 | 2026-11-23 | MIT |
| Go toolchain (`toolchain` in `go.mod`; `go` 1.27.0) | 1.27.5 | 2026-12-04 | BSD-3 (Go) |
| `golang:1.27` (build stage and development toolbox; Go 1.27.5, Debian 13) | digest `69a66737734b` | 2026-12-13 | BSD-3 (Go) |
| `gcr.io/distroless/static-debian13:nonroot` (runtime of `kenwerk`) | digest `8ce6dd87e982` | 2026-11-24 | Apache-2.0 (Debian packages: various) |
| `postgres:16` (database, backup image; PostgreSQL 16.16) | digest `3950ad7c3148` | 2026-11-23 | PostgreSQL |
| `clamav/clamav:1.5.5` (the optional virus scanner of compose.yaml and the Helm chart, spec 111) | digest `cc5dfc094ba3` | 2026-11-30 | GPL-2.0 (a separate program) |
| `node:26-trixie-slim` (web build stage, the stage that installs the packages of `collab`, and the development toolbox; Node 26.15.1, the active LTS, Debian 13) | digest `a74d63785665` | 2026-12-25 | MIT (Node.js) |
| `gcr.io/distroless/nodejs26-debian13:nonroot` (runtime of `collab`; Node 26.15.1 with OpenSSL 3.5.10, Debian 13, no shell and no npm). Replaced `node:22-slim` on Debian 12 in wave DR1, approved by the product owner on 2026-11-24 | digest `1999add58ac3` | 2026-12-22 | MIT (Node.js; Debian packages: various) |
| Grype, through `anchore/scan-action` 7.4.3 | 0.122.1 | 2026-11-18 | Apache-2.0 (Grype), MIT (action) |
| ZAP (`ghcr.io/zaproxy/zaproxy:stable`) | 2.17.0, digest `9624669db72f` | 2025-12-15; image built 2026-11-03 | Apache-2.0 |
| `actions/setup-go` | 7.1.0 | 2026-11-17 | MIT |
| `github/codeql-action` | 4.39.4 | 2026-11-20 | MIT |
| govulncheck | 1.10.0 | 2026-11-17 | BSD-3 |
| GoReleaser | 2.20.3 | 2026-11-20 | MIT |
| syft | 1.57.2 | 2026-11-16 | Apache-2.0 |
| Helm | 4.3.2 | 2026-11-13 | Apache-2.0 |
| Semgrep | 1.186.0 | 2026-11-18 | LGPL-2.1 |

## Exceptions to the base rule

A dependency that fails the base rule of 2026-11-23 stays only by the product owner's decision, recorded here with its reason and when it is looked at again. The verdicts and measurements are in [the dependency review of 2026-11-24](reports/2026-11-24-dependency-review.md).

| Dependency | Rule it fails | Why it stays | Look again | Decided |
|---|---|---|---|---|
| `google/uuid` 1.6.0 | 1: no release since 2024-01-23, no commit in 12 months | It is Google's and has never had an advisory. The standard `uuid` package of Go 1.27 has no name-based v5, which Kenwerk uses at five places and which must not be hand-written. Stays with no change | At every Go release: once the standard library has v5, or Kenwerk no longer needs it, move to the standard package | The product owner, 2026-11-24 |
| `lowlight` 3.3.0 | 1 and 3: last release 2024-12-14, nobody active | It has never had an advisory, it turns code into a syntax tree rather than HTML, and the Tiptap code-block extension needs it; no drop-in replacement exists | Every quarter; drop highlighting or move if it becomes unsafe | The product owner, 2026-11-24 |
| `creachadair/otp` 0.5.6 | 3 and 4: one maintainer, about 20 stars, no Scorecard at the OpenSSF API (6.1 at deps.dev) | Released 2026-11-08, BSD-3, and its root package needs only the standard library, where `pquerna/otp` had nobody active. On **watch** | Every quarter | The product owner, 2026-11-24 |
| ProseMirror (the 12 `prosemirror-*` packages under `@tiptap/pm`) | 3 and 4: mainly one author, and Scorecards of 2.0 to 3.3; its GitHub mirror stops at 2026-04-01 | It is released often (`prosemirror-view` 1.43.1 on 2026-11-23) and fixed its one advisory of 2026 with the disclosure. Tiptap is built on it, so leaving ProseMirror means leaving Tiptap and rewriting the editor, for which Lexical (6.8) is no clear gain | Every quarter | The product owner, 2026-11-24 |
| `y-protocols` 1.0.7 | 1 and 3: no commit in 6 months (last release 2025-12-16), one author; Scorecard 2.0 | Small and stable, and held by Yjs and Hocuspocus, which Kenwerk keeps; it cannot be swapped on its own | At every release of Yjs | The product owner, 2026-11-24 |
| `authelia.com/provider/oauth2` 0.4.5 | 3: an organisation, but 26 of its last 30 commits by one author; Scorecard 6.5 | The best candidate that meets rule 1 and carries the protocol, where `ory/fosite` has stalled; the security-critical flows stay in a widely used library rather than our code. Fallback if it stalls: `luikyv/go-oidc`. On **watch** | Every quarter | The product owner, 2026-11-24 |
| `hashicorp/go-retryablehttp` 0.7.8, `hashicorp/go-cleanhttp` 0.5.2 | 5: MPL-2.0, not on the allow-list of `scripts/check-licenses.mjs` (and 1 for both: releases of 2025-06 and 2021-02) | Brought by the OAuth library, which fetches published client documents through them; used unchanged as libraries, and MPL-2.0 is copyleft per file and asks nothing of code that only links to it. The licence gate names these two and accepts only MPL-2.0 for them. Kenwerk hands them its own outward client, which refuses private and local addresses and redirects | With every release of the OAuth library | The product owner, 2026-11-24 |
| `pkg/errors` 0.9.1 | 1: last release 2020-01-14, archived | Brought by the OAuth library for its error stacks; small, no advisory. Ask upstream to move to the standard `errors` package | With every release of the OAuth library | The product owner, 2026-11-24 |

## Wanted, waiting for the product owner

| What | For | Why it is not here |
|---|---|---|
| An S3 client, such as `minio-go` (Apache-2.0) | ARC-192, ARC-193 | A new module, and the choice for phase 3 is the product owner's |
| A text extractor as a separate program | ORG-025, ARC-126 | A new program to run and to keep up to date |

One component library, Base UI, and no other (ADR-059): no Radix, React Aria, Vaul, Sonner, cmdk or lucide-react without the product owner's approval. Wave UI1 installed it under a provider only; until wave UI2 moves the first component onto it, native HTML elements and our own CSS carry the interface, and accessibility is checked with axe.
