# Vulnerable components, risky components and security updates

Written for: operators and customers who judge Kenwerk as a supplier, and for maintainers. It answers SEC-1007, SEC-1008 and SEC-1042, and ASVS 15.1.1, 15.1.4 and 15.1.5. The list of every dependency, with its version and reason, is in [docs/dependencies.md](../dependencies.md) and [the dependency inventory](../dependency-inventory.md).

## How long a release gets security updates

This repeats what [SECURITY.md](../../SECURITY.md), [the 1.0 promises](../promises.md) and [the release guide](../operations/release.md#support-policy) say, and changes nothing in them.

- **Before 1.0, no version is supported.** Every build of `main` upgrades to the next one.
- **From 1.0, only the newest release line gets fixes.** A security fix ships as a patch of that line and is never back-ported: the upgrade is the fix.
- **An installation up to six months old upgrades to the newest release in one step**, so an older line can always reach the fix.
- **Kenwerk comes without guarantee.** The times below are aims of a project without staff, not a contract ([the security risks](../security/risks.md)).

Whether this is enough under the EU Cyber Resilience Act depends on the project's role under it, which has not been checked by a lawyer (SEC-1040, SEC-1042). It must be checked before 1.0.

## Time limits for fixing

### A vulnerability in Kenwerk's own code

As aims, counted from the confirmation of a report ([SECURITY.md](../../SECURITY.md)):

| Severity | Fixed in |
|---|---|
| Critical | A patch release within 7 days |
| High | A patch release within 30 days |
| Medium, Low | The next regular release |

When a fix cannot be ready in time, an advisory with a workaround comes first.

### A known vulnerability in a component

Every push and pull request runs `govulncheck` on the Go code, `npm audit` at level High on the frontend and the editing service, and Grype on the built images, which fails on a High or Critical finding that has a fix. A finding fails the build, so nothing lands on `main` past a known vulnerability of those levels.

| Finding | Fixed, or the component replaced |
|---|---|
| Critical or High, reachable from Kenwerk's code | Within 7 days (the product owner's rule of 2026-11-23) |
| Critical or High, not reachable | With the next update of that component, and within 30 days (the product owner, 2026-11-30, ADR-056) |
| Medium or Low | With the next regular update of dependencies (the product owner, 2026-11-30, ADR-056) |

### Components that are no longer looked after

The product owner's base rule of 2026-11-23 holds for every security-relevant component: a release in the last 12 months and commits in the last 6, past advisories fixed within about 30 days, an organisation or at least two active maintainers, and wide use ([the dependency review](../reports/2026-11-24-dependency-review.md)).

- Each security-relevant component is checked against that rule when it is adopted, and again every quarter.
- A component that fails it gets a plan to replace it within 30 days, and no new code uses it, unless the product owner keeps it on purpose. Such exceptions are listed with their reason and the date to look again in [docs/dependencies.md](../dependencies.md#exceptions-to-the-base-rule).

## Where a finder reports

A weakness in Kenwerk itself goes to the project, as [SECURITY.md](../../SECURITY.md) says: privately, never in a public issue. A weakness of one installation goes to its operator. An operator names a role address for that in Administration, Rules, **Address for security reports**, and the installation then publishes it at `/.well-known/security.txt` (RFC 9116, SEC-1032). The project's own `security.txt` comes with its site.

## Risky components

These parts handle input that may be hostile, or are young software. A bug in them matters more than elsewhere, so each has its guard.

### In the server

| Part | What it reads | Guard |
|---|---|---|
| The document gate (`internal/document`) | Every document that is saved, from any way in | An allow-list of blocks and attributes; unsafe addresses refused; fuzzed |
| Markdown, with `yuin/goldmark` | Typed and imported Markdown, with front matter | Size limits; fuzzed nightly |
| HTML import, with `golang.org/x/net/html` | Imported HTML pages | Goes through the document gate; fuzzed |
| Word and OpenDocument import, with `encoding/xml` and `archive/zip` | Uploaded `.docx` and `.odt` | Limits on depth and size; no `DOCTYPE`; outside links ignored; fuzzed (SEC-349) |
| Archives and bundles, with `archive/zip` | Imported archives and bundles from other instances | Limits on size, count and paths; no links outside; bundles signed; fuzzed (SEC-345, SEC-346) |
| CSV import of people, with `encoding/csv` | A list of people an administrator uploads | Administrators only |
| Image decoding, with Go's `image` packages | Profile pictures; photos on public sites | PNG, JPEG and GIF only; the size is read before the pixels, at most 40 megapixels; the picture is drawn again, which drops its metadata |
| The search language and the SCIM filter | Queries | Own parsers; fuzzed |
| Login and protocols: `coreos/go-oidc`, `go-webauthn/webauthn`, `creachadair/otp`, `authelia.com/provider/oauth2`, `modelcontextprotocol/go-sdk` | Answers of identity providers, passkeys, codes, assistants' requests | Widely used libraries, never our own crypto; `creachadair/otp` and the OAuth library are on watch for having few maintainers ([dependencies.md](../dependencies.md#exceptions-to-the-base-rule)) |
| Embedded NATS server | Events of the instance itself | No network listener when embedded |

### In the browser

| Part | What it reads | Guard |
|---|---|---|
| TipTap and ProseMirror | Pasted HTML and every document | Pasted HTML is parsed in a detached document; the schema drops what it does not know; the server's gate decides again. ProseMirror is an exception to the base rule ([dependencies.md](../dependencies.md#exceptions-to-the-base-rule)) |
| `lowlight` and `highlight.js` | Code in code blocks | Turns code into a tree, not HTML; a version that bounds slow patterns |
| Yjs and Hocuspocus | Changes from other editors | Every browser takes out of the shared document what its rules refuse, and publishing goes through the server's gate (SEC-546) |
| PdfCraft 0.18.2 and GridCraft 0.16.1 | PDF and spreadsheet files a reader opens | Releases before 1.0, pinned by hash; loaded only on demand in a sandboxed frame without an origin of its own; the file stays a download as well |

### Helpers, as separate programs

| Part | What it reads | Guard |
|---|---|---|
| Gotenberg, with Chromium and LibreOffice (`kenwerk-pdf`) | HTML of exports in one container, uploaded office files for previews in another | Two halves of one image, never one container (SEC-513); each on its own network that only the app shares, without a way out, read-only, without capabilities and with limits (spec 115); no fetches, scripts or macros; Debian's security updates added; scanned in CI and rebuilt weekly ([install.md](../operations/install.md#helpers-and-what-they-may-reach)) |
| Collabora, draw.io | Office files and drawings people open | Operator's choice. Collabora with the settings of the guide, on a network that only the app shares; draw.io with the policy of `deploy/drawing/drawio.env`, so a drawing cannot make a reader's browser fetch an outside address (spec 115) |

The fuller reasoning per surface is in [blueprint 06, chapters 4 and 6](../blueprint/06-security-and-compliance/04-content.md).
