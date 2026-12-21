# 128: Whiteboards in draw.io, one editor at a time

Status: study and plan, 2026-12-20 (study WB). Nothing is built. The product owner decided three things on 2026-12-20: draw.io is the only engine of a whiteboard, chosen for its shapes, so Excalidraw is not used at all (D35); one person edits a whiteboard at a time, and drawing together at once is not needed (D38); and earlier, all 1.0 work comes first (spec 127, answer 12). The other decisions, D1 to D45, are taken on the product owner's behalf on 2026-12-20 and may be overruled. Decisions and questions that belonged to Excalidraw are marked superseded and keep their numbers, because the report and the first commits of this study cite them. Nine questions are open (section 15). Build waves WB0 to WB5 below.
Phase: before 1.0, after the work 1.0 already needs and after the waves of spec 127 it depends on (spec 127 D26).
Lines: OTH-006 to OTH-009, OTH-025 to OTH-027, BLK-064 (reused), the new lines OTH-056 to OTH-066 (blueprint 03.13), SEC-366 to SEC-369 (blueprint 06.4), PLT-061 (left later), EXC-098 (the placeholder of a whiteboard stays).
Decision record: ADR-063 (provisional; the lander may renumber).

## 1. Problem

On 2026-12-20 the product owner asked for a create menu whose entries include **Whiteboard** (spec 127, request A). Spec 127 found that nothing of a whiteboard exists and that it needs a study of its own (spec 127 D14, wave WB). It named Excalidraw as the engine, which the product owner allowed the same day (spec 127, answer 4).

The first version of this study planned the board on Excalidraw. The product owner then asked whether anything better exists, and required shapes as rich as draw.io's. The comparison (4.5) found that no whiteboard engine comes near draw.io's shape libraries. The product owner decided: **"then only draw.io"**. Kenwerk already runs draw.io for drawings in pages (BLK-064). The product owner also decided that a whiteboard does not need drawing together at once in draw.io, and accepted one editor at a time.

Blueprint 03.13 describes the whiteboard as follows:

- an endless canvas with notes, shapes, lines, text, images, sections, a timer and voting stamps (OTH-006);
- an item in the page tree with the same permissions, comments and version history (OTH-007);
- notes that can become pages or tasks (OTH-008, later);
- a picture of it in a page that stays up to date (OTH-009);
- starting a whiteboard from a page (OTH-025);
- four starting layouts (OTH-026);
- a free board in the diagram service (OTH-027).

This study answers what a whiteboard is in Kenwerk and how the draw.io editor Kenwerk already runs serves as its canvas. It covers how one person edits while others watch, and how a board is stored, versioned, permitted, exported, embedded, searched and reached through the API and MCP. It also covers what a board costs, what can come over from Confluence, and the waves that build it. It writes no product code.

## 2. The recommendation in short

| Question | Recommendation | Where |
|---|---|---|
| Which engine | **draw.io**, the editor Kenwerk already runs for drawings in pages, chosen by the product owner for its shapes (D35). No new dependency, no new origin, no change to the app's content policy | 4 |
| What a whiteboard is | A new kind of item, `whiteboard`: a row of `pages` with the tree's permissions, trash, watching, page comments and history. Its body is the document format holding exactly one `board` node, which holds the draw.io diagram (mxfile XML), as a database holds exactly one sheet | 6 |
| The editor | The existing draw.io frame on its own origin (BLK-064, ADR-026), in embed mode with the JSON protocol, in draw.io's **Sketch** theme (`ui=sketch`), the closest it has to a whiteboard UI, since no whiteboard mode exists. Every shape library stays available. `offline`, `stealth` and `plugins=0` stay as they are | 5 |
| Editing | **One editor at a time** (the product owner, 2026-12-20). Edit takes a visible lock with a heartbeat. Another editor may take over, and the editor who loses the lock gets a notice. draw.io's autosave events save the board within seconds, and readers see the latest save, refreshed by polling | 7 |
| Versions | **No publish step.** Saves go to a working copy that readers see. The saves of one editing session become one version: when the editor is done, when someone takes over, when the lock runs out, and at the latest every 30 minutes (as office items do, spec 126 D8). Writes through the API are grouped the same way | 8 |
| Pictures on the board | Kept inside the drawing as draw.io keeps them. The gate checks their type and size. While the virus scanner is on, a save holding a new picture reaches readers and versions only once the picture is clean | 6.5 |
| A picture of the board | The editor's browser has draw.io export a PNG with the saves (at most once a minute, and always at the end of a session). Kenwerk checks it, decodes it and encodes it again. It feeds embeds, the API, MCP, exports, PDF and public sites | 9 |
| In a page | A new node shows the board's latest picture to readers who may see the board (OTH-009). Starting a whiteboard from a page makes a child item and inserts that node (OTH-025) | 10 |
| API and MCP | Every feature is reachable. Reading gives the diagram, its words and its picture. A write through the API waits for nobody: it is refused while someone holds the lock, and otherwise it takes the lock for the call and writes; a series of writes becomes one version | 12 |
| Needs | The experimental part `whiteboards` (off), and the optional draw.io service set up. The editing service is not needed | 6.6 |
| Confluence | Neither the other product's API nor its backup carries the canvas, and its public documentation offers only PDF, PNG and JPG exports. The placeholder page of spec 125 D21 stays. A person can turn an exported picture into a whiteboard that holds that picture as an image in the drawing | 13 |
| Waves | WB0 proof, WB1 the kind and its gate, WB2 the lock, saves and versions (Opus), WB3 the screen and pictures, WB4 the board in a page (Opus), WB5 layouts, imports and the load test: **about 43 hours** | 16 |

## 3. What exists today

Read from `main` at `7e7cc475` on 2026-12-20.

| Part | Where | What it gives this study |
|---|---|---|
| Kinds of item | `pages.kind` (migrations 0008, 0019), `internal/pages/pages.go`, `kinds.go` | `page`, `post`, `folder`, `link`, `database`, `template`. One route makes all of them: `POST /api/v1/pages` with `kind`. `permissions.CreatePermission(kind)` decides in the module, and `checkDocumentKind` keeps a sheet in a database only. The same pattern fits a board |
| The document gate | `internal/document` (`Normalize`, `NormalizeWorking`, `MaxBytes` = 5 MiB) | Every stored body passes one allow-list. A board needs a gate of its own for its node (D9) |
| The drawing block | BLK-064, `web/src/components/editor/drawing.tsx`, `drawing.test.ts`, spec 020 J6 | It opens the draw.io service in a frame (`sandbox="allow-scripts allow-same-origin"` on the editor's own origin, `referrerPolicy="no-referrer"`) at `embed=1&proto=json&offline=1&stealth=1&plugins=0` (SEC-525). Every message is checked for its window and origin (`frame-messages.ts`, SEC-523). On `init` it sends `load` with the stored drawing. On `save` it asks for an `export` as `xmlpng` and stores that PNG, with the diagram inside it, as an attachment of the page (`drawing-<time>.png`). Saving again makes a new version of the same file |
| The draw.io service | ADR-026, spec 115 (D8), `internal/config` (`DrawingURL`, `DrawingOrigin()`), `internal/webui` (`contentPolicy` adds the origin to `frame-src`), `deploy/drawing/drawio.env`, the image `jgraph/drawio:32.8.0` pinned by digest in `scripts/e2e` | An optional service on another origin, set by the administrator. Its own origin's policy, which the guide gives the operator, holds back any outside address a stored drawing names. `drawing-service.spec.ts` proves this with the real image and a hostile drawing |
| The editing service | `collab/`, `internal/collab`, ARC-163 | Not used by whiteboards (D8, superseded). ARC-163 stays true: whiteboards add no WebSocket |
| The app's content policy | `internal/webui/webui.go`, `contentPolicy` | Unchanged: whiteboards use the same frame origin as drawings |
| Live documents and office items | Spec 127 (CR3, planned), spec 126 (D8, planned) | A live document makes automatic versions. An office item groups autosaves into one version per session. The whiteboard follows the office rule and does not wait for CR3 (D11) |
| The create menu | Spec 127, wave CR1 (planned), SPC-163 | One catalogue. The Whiteboard entry is shown when "the whiteboard part exists and is on, the space allows it, and `page.create`" |
| Experimental parts | ADR-043, `internal/features` | A part off by default, held while a node of the previous release runs |
| Attachments and the scanner | `internal/attachments`, spec 111 | Files of an item, versions, quarantine until clean, fail closed |
| Periodic tasks | ADR-018 (a lease row per task), `internal/jobs` | Where an expired lock is swept and its session closed (D40) |
| The Confluence importers | Specs 119 and 125 | The backup holds no whiteboards. The REST API gives a whiteboard's title, parent, position and owner, never its canvas (spec 125, finding 8). A whiteboard becomes a page "Not carried over: whiteboard" with a link to the original (spec 125 D21, EXC-098) |
| Suggest mode | Spec 105 | "Databases, whiteboards and live documents have no suggest mode." Kept |

## 4. The engine

### 4.1 Why draw.io (D35)

The product owner chose draw.io on 2026-12-20, after the comparison of 4.5, for one reason above all: its shapes. No whiteboard engine has its libraries for flowcharts, UML, BPMN, networks, entity relations and the icon sets of the three big clouds and many vendors. Kenwerk already runs it, so it brings:

- **No new dependency in the app.** draw.io runs as the optional service it already is, as a separate program on its own origin.
- **No new origin and no change to the app's content policy.** `frame-src` already names the drawing origin.
- **A frame already proven.** It holds no session, calls no outside service (`offline`, `stealth`, `plugins=0`), checks every message, and runs under a policy on its own origin that holds back outside addresses (spec 115 D8, SEC-521, SEC-523, SEC-525).

What it does not bring is drawing together: its README says it "does not support real-time collaborative editing in this version, currently". The product owner accepted that on 2026-12-20 (D38).

The first version of this study measured Excalidraw: its licences, its package tree and its build (commits `a8b2768a` and `20e7c901` on this branch). Those findings are kept only in the comparison of 4.5. Nothing of Excalidraw is planned.

### 4.2 What the embed offers a whiteboard

From draw.io's public documentation of embed mode and of its URL parameters, read on 2026-12-20. WB0 proves every row on the pinned image before WB1 starts. None of them is taken as fact until then.

| Need | What draw.io documents | How the whiteboard uses it |
|---|---|---|
| A whiteboard look | `ui` "Uses the Default (Kennedy), Minimal, Atlas, or Sketch editor theme, and can set Dark mode or the simple mode". `sketch` "Disables or enables the sketch style. The default is `1` for the Sketch theme". `rough` "Controls the rough/hand-drawn drawing style for shapes and connectors, independent of the `sketch` theme". No whiteboard or board mode is documented | `ui=sketch`: draw.io's minimal theme with a large canvas, the closest it has to a whiteboard. Whether shapes start hand-drawn is question 14 (recommended: `sketch=0`, so library shapes look as they do in a diagram, with the hand-drawn style one click away) |
| Every shape library | `libs` "Specifies the current shape libraries to display", by key. The `load` action also takes `libs` | The libraries a whiteboard opens with are the general ones, flowchart and basic shapes, and a library of sticky notes if the pinned version has one (WB0 checks the keys; otherwise notes are general shapes with a note style). Every other library stays one click away in draw.io's own library dialog (D39) |
| Dark mode | `dark=[0\|1\|auto]` in the Sketch, Minimal and Simple themes | Follows the person's theme in Kenwerk |
| Language | `lang` | The person's language, as words inside draw.io are draw.io's own (D20) |
| Saving as one draws | The `load` action's `autosave` makes the editor send `autosave` "when the diagram changes", with `xml` | The editor's screen sends saves to Kenwerk after 2 s of quiet and at least every 10 s (D40) |
| An explicit save and leaving | `save` (with `exit: true` for Save and Exit), `exit` with `modified`; the `load` options `saveAndExit`, `noSaveBtn`, `noExitBtn` | Save stores the working copy at once and shows "Saved"; it makes no version of its own, so a habit of pressing Save never floods watchers. Exit ends the session and releases the lock |
| Showing a board read-only | The `load` option `readOnly` makes the diagram read-only, "a view mode, not access control". `chrome=0` is a chromeless read-only viewer | Readers see the board in `readOnly`. The documentation describes the current release, while Kenwerk pins 32.8.0: if WB0 finds `readOnly` missing there, readers get `chrome=0`, and failing that the picture. Kenwerk checks the right to read on every read and the lock on every save, never trusting the frame's mode (D43) |
| Messages to the editor | `status` (a message in the status bar, with `modified`), `spinner`, `dialog` | Shows "Saved", "Being checked for viruses" and the notice of a takeover |
| A picture | `export` with `png`, `svg`, `xmlpng` and others | A PNG with the saves (9). An SVG only as a download made in the browser |
| Links | `openLink` "when a user clicks a link", with `href` and `target` | The page opens it after the check of the gate, in a new tab with `noopener` (D25) |
| Settings before start | `configure=1` sends `configure` and waits for the `configure` action | Turns off what the whiteboard does not use, and asks for the diagram uncompressed if the pinned version allows it (6.3) |

### 4.3 Maintenance, against the rule for security-relevant dependencies

draw.io is already a dependency of Kenwerk, as an optional service. The whiteboard makes it carry more: every reader of a board now opens the editor, where before only editors of a drawing did.

| Rule | Finding on 2026-12-20 | Verdict |
|---|---|---|
| 1. Maintained | Release v33.0.6 on 2026-12-20; frequent releases | Passes. Kenwerk pins the image by digest, and Renovate proposes each release |
| 2. Patches fast | No advisory found in GitHub's database for the repository | No open advisory |
| 3. Not one person | One company's core team. Its README says: "We do not accept pull requests. The project is developed entirely by the core team." GitHub shows one main contributor | Recorded, as for BLK-064. Accepted because it runs on its own origin with no session, under the policy of spec 115 D8, and reaches nothing of Kenwerk's but the messages the page checks |
| 4. Widely used and reviewed | Very widely used. OpenSSF Scorecard **3.4** | Low Scorecard, recorded |
| 5. Licence | The code is Apache-2.0. The image's Docker scripts (`jgraph/docker-drawio`) are GPL-3.0, but draw.io runs as a separate program, as ClamAV does. The icon sets carry a condition of their own (4.5) | Passes, with the icon note of 4.5 |
| 6. As few as possible | None added | Passes |

### 4.4 The parts of draw.io that stay off

| Part | Why off | How |
|---|---|---|
| Outside storage, sign-in to cloud drives, updates from outside | Outside services | `offline=1` and `stealth=1`, as today |
| Plugins | Code Kenwerk did not choose | `plugins=0`, as today |
| Features that need outside web services (such as PDF export) | Outside services | `stealth=1`; Kenwerk makes its own PDF (9) |
| Outside images a drawing names | They leak the reader's address and time to that host | The editor origin's policy (spec 115 D8) blocks them, and the gate refuses them before they are stored (6.3) |
| Custom libraries from addresses (`clibs`) | Outside addresses | Not passed. Libraries come only from the image itself |
| draw.io's own file menu for opening and saving files from disk | Kenwerk's More menu does import and download (D15, D30) | Hidden through `configure` where draw.io allows. WB0 lists what cannot be hidden |

WB0 checks each row against the running image. A part that cannot be switched off is reported before WB1 starts.

### 4.5 Is there anything better? The comparison of 2026-12-20

**Outcome: the product owner chose draw.io over Excalidraw for its shapes, "then only draw.io" (D35).** The comparison below was made while Excalidraw was still the planned engine, and is kept as the record of why. Its verdicts on Excalidraw, and the combination it first proposed (Excalidraw for the board, draw.io diagrams placed on it), are superseded.

The product owner asked: "Is there nothing better than Excalidraw? I'd like something better, but if there isn't, then Excalidraw." Every figure below was read on 2026-12-20 from public sources:

- the npm registry (versions, dates, publishers, licence fields, weekly downloads);
- GitHub's public API (stars, contributors with ten or more commits, releases, licence);
- the OpenSSF Scorecard API;
- the GitHub advisory database;
- each project's own licence or README.

Package counts were measured by installing each candidate into an empty scratch folder outside the repository, with install scripts off, and counting what `npm ls --omit=dev` lists. The folders were deleted afterwards. The candidates' code was not studied.

**The candidates**

| Candidate | Licence | Latest stable release | npm publishers / active contributors | Use (npm a week) | Scorecard | Advisories | Packages it brings |
|---|---|---|---|---|---|---|---|
| **Excalidraw** 0.18.1 | MIT. Two licences off the list in its tree: `fractional-indexing` (CC0-1.0) and `pako` (MIT and zlib) | 2026-04-20 (gaps of 11 and 13 months before it) | 2 / 31 | 2.2 million | 5.5 | 3 medium, all fixed | 120 with its Mermaid converter replaced by a stub (247 without); Radix and clsx among them |
| **tldraw** 5.7.0 | Its own licence: "source available", "not permissively licensed"; it "will not work in production without a valid license key"; the free hobby licence is non-commercial only and must show "made with tldraw" on the canvas | 2026-12-02 | 5 / 21 | 0.6 million | none | none found | 146 besides React, including Radix |
| **BlockSuite** (AFFiNE's edgeless mode) | MIT for 0.22.4; MPL-2.0 for the older `@blocksuite/blocks`; in the tree also CC0-1.0, BlueOak-1.0.0 and zlib, and one package with no licence | **2025-07-01** on npm (0.22.4). Development now happens inside AFFiNE's own repository and is not published as packages | 2 / 36 | about 9,000 to 24,000 | none | none found | **361**, 322 MB installed, built on Lit web components |
| **draw.io** (already Kenwerk's diagram service) | Apache-2.0; its icon sets carry a condition of their own (below) | 2026-12-20 (v33.0.6) | — / 1 | (runs as a service) | 3.4 | none found | none in the app (a separate service on another origin) |
| **Build our own** on a canvas library: **Konva** 10.14 or **Fabric.js** 7.4, with **perfect-freehand** 1.2.3 | MIT | Konva 2026-12-09; Fabric.js 2026-05-18; perfect-freehand 2026-02-01 | Konva 1 / 11; Fabric.js 2 / 20; perfect-freehand 1 | Konva 3.8 million; Fabric.js 1.5 million; perfect-freehand 5.6 million | Konva 4.3; Fabric.js 8.9 | Konva none; Fabric.js 2 in 2026 (one high: stored cross-site scripting through its SVG export) | Konva with perfect-freehand 2; Fabric.js 0 in a browser |
| **WBO** (whitebophir) | **AGPL-3.0** | — | — / 6 | (an application) | 3.5 | — | — |
| **Plait** with drawnix | MIT | 2026-12-14 (0.94.2) | 3 / 3 | about 4,000 | none | none found | 11 |
| **Leafer** | MIT | 2026-12-08 | 1 / 1 | about 21,000 | none | none found | — |
| **Vexlio** (asked about by the product owner) | **Proprietary**: no source code, no library or SDK. A hosted service at app.vexlio.com with a free tier and paid plans, and, by third-party listings only, a paid self-hosted option | — | — | — | — | — | — |

**Vexlio is dropped.** It is a closed commercial product. Kenwerk could not ship it, change it or run it inside its own frame, and its hosted form would send drawings to an outside service, which Kenwerk never does.

**Against the criteria**

| Criterion | Excalidraw | tldraw | BlockSuite | draw.io | Own on Konva or Fabric.js | Plait |
|---|---|---|---|---|---|---|
| Licence fit, no AGPL | Needed two permissive exceptions | **Fails**: not open source, and every installation would need a production key from the vendor | Needs several exceptions | Fits | Fits | Fits |
| Dependency rule | Passes, on watch for rule 1 | The licence decides | **Fails rule 1**: nothing published for 17 months | Passes rule 1. One core team that takes no outside changes; Scorecard 3.4 | Konva **fails rule 3**; Fabric.js passes, with a high advisory in 2026 | **Fails rule 4** |
| Drawing together | Through a binding of our own over Kenwerk's editing service | Its own protocol | **Native Yjs**, but over its own block model | **None** | Ours to build | Through a binding of ours |
| Shapes | Basic, plus community libraries | About twenty | Five basic | **Dozens of libraries, thousands of shapes** | None | Flowchart and mind maps |
| Size | 120 packages, at least 4.4 MB of code and 14 MB of fonts | 146 packages | 361 packages | **None in the app** | Smallest libraries, most code of our own | 11 packages |
| Fits Kenwerk's frames | In a new sandboxed frame | The licence decides | Hard | **Already runs as a frame on another origin** | Yes | Yes |

**BlockSuite, looked at closely.** Its own repository last changed on 2025-07-07, with commits named "sync affine blocksuite to packages". It now lives in the `blocksuite/` folder of AFFiNE's monorepo as workspace packages. The last packages on npm, 0.22.4, are 17 months old. AFFiNE's `LICENSE` puts everything outside `packages/backend` and `packages/common/native` under MIT. Its store is a Yjs document, its strongest point, but over its own block model, which a gate in Go would have to understand. It is three times Excalidraw's size, and its shapes are basic. It cannot be "built in well" today.

**The richness of shapes, a hard requirement.** The product owner asked for a choice of shapes as rich as draw.io's: flowchart, UML, network, BPMN, and the icon sets of AWS, Azure and Google Cloud, among others.

| Candidate | Shapes it brings | Against draw.io |
|---|---|---|
| **draw.io** | Dozens of libraries with thousands of shapes: general, flowchart, UML, entity relations, BPMN, network, the three big clouds, Kubernetes and many vendors' icon sets (`src/main/webapp/img/lib` lists folders such as `azure2`, `ibm`, `sap`, `dynamics365`, `cumulus`, `allied_telesis`) | **The reference** |
| Excalidraw | Rectangle, diamond, ellipse, arrow, line, freehand, text, image, frame, and a community collection of 193 libraries drawn by hand | Far less |
| tldraw | About twenty geometric shapes, notes, arrows, frames | Far less |
| BlockSuite | Five basic shapes, notes, connectors, mind maps, frames | Far less |
| Plait | Flowchart shapes and mind maps | Less |
| Own on Konva or Fabric.js | None until built | Nothing |
| WBO | A pencil and a few shapes | Nothing like it |

**The licence of draw.io's shapes, which still binds.** The code is Apache-2.0. The icon sets and stencil libraries carry one extra condition (`src/main/webapp/stencils/LICENSE` and the README). They "may not be used as software assets in, distributed for use with, or incorporated into Atlassian products or products distributed through the Atlassian marketplace", and "derivatives thereof (including conversions to other formats …)" are covered too. End-user output such as exported images is exempt.

Kenwerk is not an Atlassian product, so draw.io itself is usable. Some icons "are originally defined by third-party copyright holders", and draw.io checked that their licences "permit use in this project". That permission covers draw.io, not a copy of its icons. **So Kenwerk uses draw.io's shapes only through draw.io itself.** It never copies or converts them into its own repository, its starting layouts (D29) or another engine.

**Decision (D35, changed on 2026-12-20).** The product owner chose draw.io over Excalidraw for its shapes. draw.io is the only engine of a whiteboard, and Excalidraw is not used. The price is drawing together, which draw.io lacks. The product owner accepted one editor at a time (D38). The comparison is not repeated unless draw.io stops being maintained or its licence changes.

## 5. Where the editor runs

### 5.1 The existing frame (D37)

The whiteboard reuses BLK-064's frame:

- the same draw.io service and origin (`DrawingURL`);
- the same frame attributes;
- the same message checks (`frame-messages.ts`);
- the same `offline=1`, `stealth=1` and `plugins=0`.

Nothing in the app's content policy changes. The frame code in `drawing.tsx` gains the whiteboard's parameters:

- `ui=sketch`, `dark` and `lang`;
- the libraries of 4.2;
- `autosave` and `readOnly` in the `load` action;
- the handling of `autosave`, `save`, `exit`, `export` and `openLink`.

WB3 moves the shared parts into one frame module, so the drawing block and the whiteboard keep a single implementation of the checks.

A whiteboard opens in Kenwerk's Focus frame (the page header with breadcrumbs, title, who edits, Edit, Share and More). The draw.io frame fills the area below it.

### 5.2 What crosses the frame

All messages go through `frame-messages.ts`, checked for the frame's window and the drawing origin (SEC-523). The frame never fetches anything of Kenwerk's.

| From the page to the frame | From the frame to the page |
|---|---|
| `configure`: the settings of 4.2 | `configure`, `init` |
| `load`: the diagram XML, `autosave` (for the lock holder) or `readOnly` (for everyone else), `title`, `libs`, `saveAndExit`, `noExitBtn` | `autosave`: the XML after a change |
| `export` with `png` (for the picture) or `svg` (for a download) | `save`, `exit` |
| `status`: "Saved", "Being checked for viruses", the takeover notice | `export`: the picture or the SVG asked for |
| `load` again with new XML, for readers when a newer save exists | `openLink`: a link the person clicked |

Each kind of message has a fixed shape that the page checks. Anything else is dropped. Kenwerk trusts no XML or picture from the frame: the server checks everything it receives (6.3, 9).

### 5.3 Size and the binary

Nothing is added to Kenwerk's binary or web build but the whiteboard's own screens. The draw.io application loads from its own service when a board opens. Readers now load it too, where before only editors of drawings did; WB0 measures the time it takes on a cold cache. A page that shows a board (10) shows its picture and never loads the editor.

## 6. What a whiteboard is

### 6.1 An item of the tree (OTH-007, D1)

A whiteboard is a new value of `pages.kind`: `whiteboard`. It sits in the tree under a page, under a folder or at the top level, with its own icon (a new line drawing in `icons.tsx`). It follows the rule of a page: view and edit rights, restrictions, trash, archive, copy, move, watching, labels, page comments in the side panel, reactions, and history. It cannot be a template, since starting layouts are its own thing (D29). It does not change into another kind: `SetKind` refuses it, as for a database.

### 6.2 Its body (D2)

| Option | For | Against |
|---|---|---|
| A versioned file, as BLK-064 keeps a drawing (a PNG with the diagram inside) | Reuses the drawing block's storage as it is | Kenwerk cannot read the diagram without unpacking a PNG chunk, so search, the API's words, MCP, the gate and comparing versions would all start from a picture file. A page's versions, history and restore would not apply |
| **The document format, with one node holding the diagram** | Versions, history, restore, copy, export and search exist for a page body. `checkDocumentKind` already keeps one sheet in a database and nothing else. The gate can read the XML | The node's content is XML of its own, so it needs a gate of its own |

**Choice: the document format.** A whiteboard's body is a document whose only content is one `board` node. The node holds the mxfile XML as a string, after the gate of 6.3. `checkDocumentKind` gains two rules: a whiteboard holds one board and nothing else, and nothing else holds a board. The whole document stays under `document.MaxBytes` (5 MiB), pictures inside it included (question 15).

The picture of the board (9) is a file of the item beside the body, never inside it.

### 6.3 The gate of a board (D9, SEC-366)

`document.NormalizeBoard`, in Go, is called by every path that stores a board: a save from the screen, the API's write routes, the importers, a restore and a starting layout. It reads the XML with `encoding/xml`, which fetches no external entities and expands none, as `internal/office/read.go` already does. No new dependency is added.

- **The structure.** A document type declaration, processing instructions other than the XML declaration, and entities are refused. Element names come from an allow-list written in WB0 from what the pinned version writes. The list starts from `mxfile`, `diagram`, `mxGraphModel`, `root`, `mxCell`, `mxGeometry`, `mxPoint`, `mxRectangle`, `Array`, `Object` and `UserObject`; any other element is refused.
- **Compressed diagrams.** If a `<diagram>` holds draw.io's compressed form (base64 of raw deflate, then URL-encoded), the gate inflates it with Go's `compress/flate`, stopping at a cap of 5 MiB of output, and stores the diagram uncompressed. Whether the pinned version sends compressed content, and whether `configure` can turn it off, is a WB0 finding.
- **Labels.** draw.io writes a label as plain text or, with `html=1` in the style, as HTML. The gate parses HTML labels with `golang.org/x/net/html` (already a dependency) and keeps only an allow-list of tags and attributes that WB0 writes from what draw.io produces. Scripts, event attributes, frames, forms and `style` values with addresses are dropped. Kenwerk never renders a label itself, so this is defence in depth for the editor's origin, and it gives clean words (below).
- **Links** (`link` on a `UserObject`, links inside labels) follow the rule of links in documents (blueprint 06, 4.2): `https`, `http`, `mailto` or an address inside Kenwerk. draw.io's links to another page of the same diagram (`data:page/id,…`) are allowed. Custom link actions (`data:action/json,…`) and every other scheme are removed.
- **Images** (the `image` key of a style and the other style keys that hold an address): only `data:` pictures of PNG, JPEG, GIF, WebP or SVG are allowed. Each is decoded and checked: its type is read from its bytes, and its size is at most 2 MiB decoded. Relative paths to draw.io's own image libraries (such as `img/lib/…`, no scheme, no `..`, no `//`) are also allowed. Every other address, `http` and `https` included, is refused. An SVG picture is shown only by draw.io on its own origin, as an image, where scripts do not run; Kenwerk never serves it on its own (D15).
- **Custom stencils** (a `stencil` style holding a shape definition) are allowed up to 64 KiB each, as draw.io draws them on its own origin.
- **Limits**, first proposals for WB0 to measure: at most 20,000 cells per diagram; at most 50 pages (`<diagram>`) per board; at most 10,000 characters in one label; nesting of the XML at most 64 deep; the whole board under 5 MiB.

A board that does not pass is refused with a reason, as a page body is. The editor's screen shows the reason in draw.io's status bar and keeps the editor's work (7.5).

The gate also gives the **words of the board**: the names of its pages, then for each page the labels of its cells and their tooltips, as text (HTML labels stripped). Labels are ordered by their containers (draw.io's groups and containers), then from top to bottom and left to right. The words feed search (D27), the list for screen readers (D24), the API's `text` route and the export.

### 6.4 Creating one

The create menu's Whiteboard entry (spec 127, SPC-163) makes an item of kind `whiteboard` at the chosen place and opens it for editing. The board starts empty, with the starting layouts offered (D29). The API makes one with `POST /api/v1/pages` and `kind: whiteboard`, optionally with a diagram that passes the gate. MCP's `create_page` gains the kind (spec 127 D6). The permission is `page.create` in the space, checked in `pages.Service.Create`: no new permission, as in spec 127 D7. Like a link, a folder and a database, a whiteboard is published at once, with version 1 holding the empty board.

### 6.5 Pictures on a board (D13)

A picture dropped or pasted into draw.io stays inside the diagram as a `data:` image, as draw.io keeps it. The draw.io frame is on another origin under its own policy, so it cannot load Kenwerk's attachments. The gate checks every picture (6.3). Pictures count towards the board's 5 MiB. Whether draw.io offers to shrink a large picture when it is dropped is a WB0 finding.

**The virus scanner.** The scanner of spec 111 scans stored files: its worker claims a waiting file and settles its verdict (spec 111 D11). So while the scanner is on, the save path stores every picture it has not seen before on this board as a hidden file of the whiteboard, named by a hash of its bytes. The file never shows under Files or Details, and it waits in quarantine like any upload. The worker scans it as it scans every file, fail closed.

- The hash table of a board's pictures is that list of hidden files: a picture seen before has a file, and its state says whether it is clean.
- A save holding a picture that is still waiting is stored as the working copy's latest save, but readers and versions keep the working copy's **latest clean save** (7.4). The editor sees "Being checked for viruses" in draw.io's status bar.
- A rejected picture keeps every save holding it from ever reaching readers. The editor is told which picture to remove, and the audit records it.
- While the scanner is off, no hidden file is made, pictures are checked only by the gate, and the latest save is the latest clean save.

### 6.6 What it needs (D12, D22)

- **The experimental part `whiteboards`**, off on every installation, turned on under Administration, Organising. It is held while a node of the previous release runs, as suggest mode and the virus scanner are (ADR-043). A node of the previous release does not know the kind and hides its rows, which WB1 tests in the upgrade job.
- **The draw.io service set up** (`DrawingURL`). Without it the entry is absent. An existing whiteboard then shows its latest picture read-only, with a `Notice` that viewing and editing the board need the diagram service (question 4). The editing service is not needed.
- **Not in a space under document control**, as live documents are not. A controlled space publishes through approval, and a board that makes its own versions cannot. The entry is absent there, and moving a whiteboard into such a space is refused with that reason.
- **The space's kinds switch.** Whiteboard joins the "kinds of item" switches of SPC-115 (wave TE1).

## 7. One editor at a time

### 7.1 The product owner's decision (D38)

On 2026-12-20 the product owner decided that a whiteboard does not need drawing together at once in draw.io, and accepted the consequence. One person edits a board at a time, behind a visible lock with a heartbeat. Another editor may take over, and the person who loses the lock gets a notice. draw.io's autosave events save the work within seconds, and readers see the latest save. A second option, syncing draw.io's model through Yjs (for example with the MIT package `y-mxgraph`, which has one contributor), was declined by the product owner and is not planned.

### 7.2 The lock (D40, SEC-369)

- **Taking it.** Edit in the header asks for the lock: `POST /api/v1/whiteboards/{page}/lock`, which needs the right to edit. If nobody holds the lock, or the last holder's lease has run out, the person gets it. The answer carries a lock token, random, returned once, and kept on the server only as a hash. If someone else holds it, the answer is `409` with the holder's name and the time of their last save.
- **The lease.** A lock lasts 90 seconds. The editor's screen renews it every 30 seconds (`PUT …/lock` with the token). A closed tab, a lost network or a crashed browser loses the lock within 90 seconds.
- **Across nodes.** The lock is a row per whiteboard in a new table, `whiteboard_locks`. Every take, renewal, save and release is one conditional statement on that row: it changes the row only if the token matches and the lease has not run out, or, for a take, only if the lease has run out. PostgreSQL decides between two nodes, so two people can never both hold a board, and no advisory lock is held across a request.
- **Losing the right.** A person whose edit right is taken away loses the lock at their next renewal or save, both of which check the right again, so within 30 seconds.
- **Idle.** After 30 minutes without a change, the screen releases the lock itself and switches to view mode, with a notice. A forgotten tab does not block a board.

### 7.3 Takeover (D41)

A person who may edit sees who holds the lock ("Being edited by A. Person since 10:02, last saved 10:14") and **Take over**. They confirm in a dialog that names the holder and the time of the holder's last change (question 13). The takeover is immediate:

1. The new holder gets the lock. The old token stops working, and the old session ends with a version (8).
2. The old holder's next renewal or save answers `409 taken_over`, with the new holder's name, within 30 seconds. Their screen shows a notice in Kenwerk's frame and in draw.io's status bar, and switches draw.io to `readOnly`.
3. **Nothing is lost.** If the old holder's screen holds changes newer than its last stored save (at most the last 10 seconds), it offers them as a `.drawio` download in the notice. The person can import that file later, or send it to the new holder.

Takeovers are audited (`whiteboard.lock_taken_over`, with both people).

### 7.4 Saving as one draws (D40)

- The holder's screen loads draw.io with `autosave` on. On each `autosave` message it keeps the newest XML. It sends a save after 2 s of quiet and at least every 10 s while changes go on, as the editing service stores pages: `PUT /api/v1/whiteboards/{page}/working` with the token and the XML. It also sends one at once on Save, on Done (draw.io's Exit) and when the page is closed, through `fetch` with `keepalive`.
- The server checks the lock and the right, passes the XML through the gate, and stores it in the board's working copy: a row per whiteboard in a new table, `whiteboard_working`. The row holds two bodies, each with its words, saving person and time:
  - the **latest save**, overwritten by every save;
  - the **latest clean save**, the newest save whose pictures are all clean (6.5).

  While the scanner is off, or a save brings no new picture, the two are the same save. When the scanner clears the last waiting picture of the latest save, that save becomes the latest clean save. The row also holds the version the session started from and whether it changed since the last version. A working copy is not a private draft, and it is not a version.
- A save the gate refuses leaves the working copy as it was. The screen shows the reason, and keeps draw.io open with the person's work, so they can fix it.
- A Save in draw.io stores at once and makes no version of its own. Done ends the session: the last save, then the release of the lock (`DELETE …/lock`), which makes the session's version (8).

### 7.5 What a reader sees (D10, D43)

A person who may view, and anyone who has not pressed Edit, sees the board's **latest clean save** (7.4), read-only; with the scanner off, that is the latest save. With the draw.io service set up, the board shows in the draw.io frame with `readOnly`, so the reader can pan, zoom, switch pages and layers, and follow links (after the check of D25). The header says who is editing, if anyone.

- **Polling.** The screen asks every 30 seconds for the time of the latest clean save, one light read. Only when it changed does it fetch the XML and send it to the frame again with `load`, keeping the reader's view where draw.io allows. So a reader is at most about 40 seconds behind the editor: up to 10 s for the save and 30 s for the poll.
- **Rights.** `readOnly` is "a view mode, not access control". Kenwerk decides every read by the right to view, and every save by the lock and the right to edit. A reader who bends the frame can change only their own screen.
- **Without the draw.io service,** the reader sees the latest picture (9) with the board's words.

## 8. Versions (D11)

**No publish step.** A whiteboard is drawn, not written and released, so it makes its own versions. Its saves go to the working copy that readers see. **The saves of one editing session become one version**, as an office item groups its autosaves (spec 126 D8). A version is made:

- when the holder is done (Exit) or releases the lock;
- when someone takes over;
- when the lock runs out (a periodic task sweeps expired locks within a minute, under its lease row);
- at the latest 30 minutes into a session that goes on.

draw.io's Save stores the working copy at once but makes no version of its own. **Writes through the API** (12) form a session of their own: each changes the working copy, and the same periodic task makes one version once the board has had no API write and no lock for 5 minutes, or 30 minutes after the first write of a busy series. So twenty calls of `add_to_whiteboard` make one version. A restore is the one exception: it is an explicit act and makes its version at once.

A version is made only when the working copy changed since the last version. It is made from the latest clean save (7.4), so a picture still being checked waits for the next version. The version's author is the holder, or the token's person for API writes, with everyone else who saved in the session as contributors. It records the session's start and end.

This needs nothing of CR3. A version sets off rules, webhooks, feed entries and notifications to watchers as a published page does, and versions come at most one per session or per 30 minutes. Versions are not thinned.

- **History** lists the versions newest first, with who edited, the time and the version's picture as a small image.
- **A version opens** read-only, in the draw.io frame or as its picture.
- **Restore** needs the right to edit and the lock. If the lock is free, restore takes it, replaces the working copy with the chosen version, makes a new version (recorded as a page version restore) and releases the lock. If someone holds it, restore answers with their name and the offer to take over.
- **Compare.** Versions of a board are compared as two pictures side by side, not shape by shape (D28).

## 9. Pictures and export (D14, D15, D16)

The server cannot draw a board: it has no copy of draw.io's renderer. Yet embeds in pages, the API, MCP, space exports, PDF and public sites all need a picture without a browser. So **the holder's browser has draw.io export one**:

- At the start of a session, if the stored picture is older than the working copy (after an API write, for example).
- At most once a minute while changes go on.
- Always before the session's last save.

The screen asks the frame for `export` with `png`, and sends the PNG with the next save, so it is checked for the same lock and right.

- **Kenwerk trusts nothing in it (SEC-368).** Only from the holder of the lock, or from an API token that may edit while the lock is free (12). Only `image/png`, at most 8 MiB. Its dimensions are read first and refused above 4,096 by 4,096. It is then decoded with Go's `image/png` and encoded again by Kenwerk, so only pixels survive. It is stored as a file of the item and served like any picture, from Kenwerk. The XML that a `xmlpng` export would embed is never needed, because the diagram is stored apart.
- A picture records the save it was made with. A version keeps the newest picture of its session. Until a working copy has a picture of its own, places that show one use the newest earlier picture.
- **Downloads** (D15), from Kenwerk's More menu of the whiteboard:
  - **PNG**: the stored picture.
  - **The drawing file** (`.drawio`, draw.io's own XML): made by the server from the stored diagram, with `Content-Disposition: attachment`.
  - **SVG**: made by draw.io in the frame on demand and saved by the person's browser. An SVG is active content, so Kenwerk never stores or serves one, and the API gives the drawing file and the PNG instead (question 10).
- **Space export** (HTML and Markdown): the whiteboard becomes a short page with its title, its latest picture and the words of the board, and the drawing file goes into the export's files. **PDF export**: the title, the picture and the words. **Markdown import** knows no boards, so a `.drawio` file in an import becomes an attachment. **Backup and restore**: nothing new, since rows and files are already in every backup.
- **Public sites and public links** (D16): the title, the latest picture and the words of the board; never the frame.

## 10. A whiteboard in a page

- **OTH-009 (D17).** A new node of the document format, `boardEmbed`, holds the id of a whiteboard. It shows the board's latest picture at the width of the column, with the board's title under it as a link that opens the board. A reader who may not see the board sees one muted sentence (BLK-007), never its title. The picture follows the board: each view shows the newest picture. Pages are read through one batched query for every embed on them (section 11). In an export or on a public site, the node becomes the picture when the reader of the export may see the board. It works as BLK-077 plans for drawings shown elsewhere: the source decides, and editing happens at the source.
- **OTH-025 (D17).** The slash menu and the insert dialog get **Whiteboard**, with the whiteboard's icon. **New whiteboard** makes a whiteboard as a **child item of the page** in the tree and inserts the node. That answers OTH-025's open question: a whiteboard is always an item of the tree, never part of a page. **Existing whiteboard** chooses one through the page picker. Starting layouts (D29) are offered when the new board opens.
- A new node changes the document format, so this wave waits for SG5 and builds alone, as the roadmap's other format waves do (spec 127, SL3 and NC2). It is an Opus wave.
- The page gate checks that the node's id is a UUID. Whether the reader may see the board is decided when the page is shown, never stored.
- A drawing in a page (BLK-064) stays as it is. It is not a whiteboard, and nothing converts between the two in these waves.

## 11. Load budget

The 4x headroom of blueprint 04.8 (ARC-228 to ARC-241) is about database work. Without drawing together at once, a whiteboard costs about what a page in the editor costs, with larger rows and a lock.

| Action | Class | Queries | Writes | Note |
|---|---|---|---|---|
| Opening a whiteboard | Reading | as opening a page, plus 1 for the lock and the working copy | 0 | |
| A reader's screen left open | Reading | 1 every 30 s (the time of the latest save); the XML only when it changed | 0 | 1,000 open screens cost about 33 light reads a second |
| Taking or releasing the lock | Saving | 2 (right, conditional statement) | 1 | Once per session; the release also makes the version |
| Renewing the lock | Saving | 2 | 1 | One every 30 s per editor: 200 boards edited at once cost about 7 small writes a second |
| A save | Saving | 3 (right and lock, gate, upsert of the working copy) | 1 | At most one per board every 2 to 10 s while drawing. **The row is larger than a page's**: WB0 measures typical boards |
| A picture | Saving | as a save, plus the file | 2 (file row, audit) plus the file | At most one a minute per board being edited |
| A version | Saving | as publishing a page: one insert and one reindex | as publishing | At most one per session or per 30 minutes |
| A page with embeds | Reading | 1 batched query for all embeds of the page | 0 | Added to the page view's budget in `internal/app/query_budget_test.go` in WB4, with this reason |
| Search | Search and reports | as a page: the words of the board are its body | 0 | Reindexed with each version, never with each save |

**What could break the 4x room is bytes, not queries.** Take 200 boards edited at once, a generous 4x of a busy instance, each saving at most every 10 s. The database takes 20 upserts a second. At an assumed 250 KB per board, pictures inside it included, that is about 5 MB a second of rows and their write-ahead log. WB0 measures the real size of the boards of an hour's workshop. If the bytes are too many, the screen saves less often while changes go on, for example every 30 s. WB5 proves the chosen numbers with a load test on the dump of the PF series, staying under a quarter of a node's capacity. No claim about how many boards can be edited at once is made until WB5 has measured it.

The draw.io service serves only static files, so its load grows with the number of people opening boards, not with editing. The guide states that readers now load it too.

## 12. Through the API and MCP

Every feature is reachable through the API (the product owner, 2026-11-17; ADR-059 point 6).

| Route | Rule | Scope | Does |
|---|---|---|---|
| `POST /api/v1/pages` with `kind: whiteboard` | add pages in the space | `content:write` | Makes a whiteboard, empty or with a diagram that passes the gate (existing route) |
| `GET /api/v1/whiteboards/{page}` | `Object(view)` | `content:read` | Title, place, the latest save and version, who holds the lock and since when, whether the picture is current |
| `GET /api/v1/whiteboards/{page}/diagram?version=` | `Object(view)` | `content:read` | The drawing file (draw.io XML) of the latest save or of a chosen version, as a download |
| `PUT /api/v1/whiteboards/{page}/diagram` | `Object(edit)` | `content:write` | Replaces the diagram, through the gate (D44) |
| `POST /api/v1/whiteboards/{page}/elements` | `Object(edit)` | `content:write` | Adds cells in a simple form (D44, below) |
| `GET /api/v1/whiteboards/{page}/text?version=` | `Object(view)` | `content:read` | The words of the board (6.3), for assistants and scripts |
| `GET /api/v1/whiteboards/{page}/picture?version=` | `Object(view)` | `content:read` | The PNG of the latest save or of a version, or the newest earlier one, with the save it shows |
| `PUT /api/v1/whiteboards/{page}/picture` | `Object(edit)` | `content:write` | Sends a picture of the latest save, while the lock is free or with its token (9) |
| `POST`, `PUT`, `DELETE /api/v1/whiteboards/{page}/lock` | `Object(edit)` | `content:write` | Take (with `takeover: true` to take over), renew, release (7.2, 7.3) |
| `PUT /api/v1/whiteboards/{page}/working` | `Object(edit)` and the lock | `content:write` | A save of the holder (7.4) |
| Versions, restore, comments, files, trash, move, copy | as for pages | as for pages | The existing routes, with the kind; restore as in 8 |

**Writes from the API and the lock (D44).** `PUT …/diagram`, `POST …/elements` and restore never wait. While a person holds the lock, they answer `409 whiteboard_in_use`, naming the holder, and the caller tries again later. While the lock is free, they take it for the length of the call, write the working copy through the gate and release it, so the next editor starts from the change. A series of API writes becomes one version (8), and a restore makes its version at once. A script that wants a longer session takes the lock itself through `…/lock` and saves through `…/working` like a screen.

**The simple form** of `elements` is what an assistant can write without knowing draw.io: `{"kind": "note", "text": "…", "x": 0, "y": 0, "colour": "yellow"}`, `{"kind": "connector", "from": "<id>", "to": "<id>"}`, `shape`, `text` and `container`. The server turns them into `mxCell` elements with draw.io's general styles (a yellow note gets a note style that WB0 takes from the pinned version) and ids of its own, on the first page of the diagram, after which the gate runs. This is small code of our own, using only draw.io's general styles, never a vendor's icons.

**MCP** (spec 096):

- `create_page` with `kind: whiteboard` (spec 127 D6);
- `read_whiteboard`: the words, and the drawing file when asked;
- `add_to_whiteboard`: the simple form, in the approval class of a change, refused while someone edits, naming them.

Pictures, locks and replacing a whole board stay with `call_api`.

All routes answer `404` while the part is off. Each route goes into `docs/api/routes.txt` with its scope in its wave.

## 13. Import from Confluence

What the public sources allow, and nothing else:

- **The REST API** gives a whiteboard's title, parent, position, owner and restrictions, but "a whiteboard has no body field or endpoint for its canvas" (spec 125, finding 8, from the published reference).
- **The space backup** holds no whiteboards (spec 119; spec 125, the table of what the backup holds).
- **The product's own help page** on exporting a whiteboard, read on 2026-12-20 for behaviour only: a whiteboard exports as **PDF, PNG or JPG**, the whole board or a selected area. No structured or editable format is offered, and what it imports into a whiteboard is "non-editable".

So no route from the other product to editable shapes exists in public, and Kenwerk invents none: no screen reading, no private interfaces.

**Decision (D26).** Spec 125 D21 stays: the importer makes a page "Not carried over: whiteboard" with its title and a link to the original, so its children keep their place. WB5 adds **Make a whiteboard from a picture**, on such a placeholder and on any page:

1. A person who may edit uploads the PNG or JPG they exported themselves. It goes through the upload, its limits and the scanner, waiting until it is clean.
2. Kenwerk decodes the picture, scales it down to fit the board's limits, and encodes it again.
3. Kenwerk makes a whiteboard in the placeholder's place, whose diagram holds that picture as one image cell on its own locked layer, through the gate.
4. The placeholder becomes a link to the new whiteboard, or the whiteboard replaces it, as the person chooses.

People can draw on top of the picture, with every draw.io shape, while its contents stay a picture, as the other product's own import treats outside boards. Kenwerk does not turn a PDF into a picture; the person exports PNG instead (question 9).

The importer of spec 119 maps no macro to a whiteboard: the other product's whiteboards are items, not macros, and nothing in the backup refers to one.

## 14. Decisions

Taken on the product owner's behalf on 2026-12-20 and open to being overruled, except where a decision says the product owner decided. Decisions that belonged to Excalidraw are marked superseded, with their numbers kept.

**What it is**

- **D1. A whiteboard is an item of kind `whiteboard`** in `pages`, with the rule, tree, trash, watching, page comments and history of a page (6.1). No new permission: `page.create` to make one, edit to draw, view to look.
- **D2. Its body is the document format with exactly one `board` node holding the draw.io diagram** (mxfile XML), kept so by `checkDocumentKind` as a database keeps one sheet (6.2). *Changed on 2026-12-20 from an Excalidraw scene.*

**The engine**

- **D3.** *Superseded on 2026-12-20 by D35: Excalidraw is not used.*
- **D4.** *Superseded on 2026-12-20 by D35.* The product owner's answers to the first questions 1 and 2 (the licences of `fractional-indexing` and `pako`, and Radix and clsx inside the frame's bundle) lapse with Excalidraw. No exception is added to the licence check or to ADR-059.
- **D5.** *Superseded on 2026-12-20 by D37:* no new sandboxed frame. The existing draw.io frame is used.

**Editing**

- **D6.** *Superseded on 2026-12-20 by D38:* no drawing together through the editing service.
- **D7.** *Superseded on 2026-12-20 by D38:* no binding of our own.
- **D8.** *Superseded on 2026-12-20 by D38:* the editing service does not change for whiteboards.
- **D9. A board passes a gate of its own in Go** before it is stored by any path: the structure without entities, a bounded inflate of compressed diagrams, labels reduced to an allow-list, links, images only as checked `data:` pictures or draw.io's own relative library paths, custom stencils, and limits (6.3). *Changed on 2026-12-20 from a gate over Excalidraw elements.*
- **D10. Readers see the latest clean save read-only** (the latest save, unless a new picture is still being checked), refreshed by polling every 30 seconds (7.5). *Changed on 2026-12-20 from the latest automatic version.*

**Versions, pictures, export**

- **D11. No publish step: the saves of one editing session become one version,** made when the holder is done, on takeover, when the lock runs out, and at the latest every 30 minutes, as office items do (spec 126 D8). draw.io's Save makes no version of its own. A series of API writes becomes one version after 5 quiet minutes, or 30 minutes after it began. Needs nothing of CR3 (8). *Changed on 2026-12-20 from CR3's automatic versions.*
- **D12. A whiteboard needs the part `whiteboards` and the draw.io service,** and is not offered in a space under document control (6.6). *Changed on 2026-12-20: the editing service is no longer needed.*
- **D13. Pictures on a board stay inside the drawing,** checked by the gate. While the scanner is on, each new picture is also stored as a hidden file of the whiteboard that the scanner's worker scans, and a save with a new picture reaches readers and versions only once the picture is clean (6.5). *Changed on 2026-12-20 from pictures as files of the item, which the draw.io frame cannot load.*
- **D14. The holder's browser has draw.io export a PNG with the saves,** which Kenwerk checks, decodes and encodes again (9). *Changed on 2026-12-20.*
- **D15. Downloads: the stored PNG, the drawing file (`.drawio`) made by the server, and an SVG made in the browser. An SVG is never stored or served by Kenwerk** (9). *Changed on 2026-12-20 from the `.excalidraw` file.*
- **D16. Public sites and public links show the picture and the words of the board,** never the frame (9).

**In pages, comments, look**

- **D17. The board in a page is a new node that shows the latest picture.** Starting a whiteboard from a page makes a child item and inserts the node (10).
- **D18. Comments are page comments in the side panel.** Comments pinned to a place on the board are later (OTH-064).
- **D19. Kenwerk's own frame and page header surround the editor:** breadcrumbs, title, who edits, Edit or Take over, Share, More (history, downloads, import, Board as text). Inside the frame, draw.io keeps its own look, as a drawing in a page already does (BLK-064). Nothing of the design standard or `tokens.css` changes, and no new exception is added. *Changed on 2026-12-20:* the product owner's answer on the Excalidraw canvas (the first question 3) lapses.
- **D20. Words inside the editor are draw.io's,** in the person's language through `lang`. Kenwerk's own words stay in `en.json` (4.2). *Changed on 2026-12-20.*
- **D21. The editor's code, fonts and shape libraries come from the draw.io service only,** with `offline`, `stealth`, `plugins=0` and the policy of its own origin (spec 115 D8). WB0 proves that the Sketch theme loads no outside font under that policy (4.2, 4.4). *Changed on 2026-12-20 from Excalidraw's asset path.*

**Reach, access, Confluence**

- **D22. An experimental part `whiteboards`, off on every installation,** held while a node of the previous release runs (6.6).
- **D23. Every feature is reachable through the API, and MCP gains `read_whiteboard` and `add_to_whiteboard`** (12). *Changed on 2026-12-20:* writes follow the lock (D44) instead of the editing service.
- **D24. The words of the board are shown as a list beside the editor** ("Board as text"), for screen readers and keyboard users, and are the description of the picture in embeds (section 17).
- **D25. Links on a board open from the page,** on draw.io's `openLink` message, in a new tab with `noopener`, after the gate's check. *Changed on 2026-12-20.*
- **D26. The Confluence placeholder of spec 125 D21 stays, and a person can turn their own exported picture into a whiteboard** that holds it as an image in the drawing (13).

**Search, compare, layouts, the plan**

- **D27. Search finds the words of a board,** reindexed with each version, and `whiteboard` joins the searchable kinds.
- **D28. Versions are compared as two pictures side by side,** not shape by shape (8).
- **D29. Four starting layouts of our own** (OTH-026: a process flow, a look back on a team's work, gathering ideas, the direction of a product). Each is a `.drawio` file in the repository, drawn with draw.io's general shapes only (rectangles, notes, connectors, containers, text) and never with an icon set (4.5). Each is offered once on an empty board and is never a page template. *Changed on 2026-12-20.*
- **D30. A drawing file (`.drawio`, or draw.io's XML) can be imported into a whiteboard** from Kenwerk's More menu and the API, through the gate and the lock. *Changed on 2026-12-20 from `.excalidraw`.*
- **D31. Of OTH-006, notes are draw.io's sticky-note shapes (or general shapes with a note style, if WB0 finds no such library in the pinned version), sections are its containers, and lines, shapes, text and images are its own.** A timer and voting stamps do not exist in draw.io and are later (OTH-065). Notes turned into pages or tasks stay later (OTH-008). *Changed on 2026-12-20.*
- **D32. The draw.io image stays pinned by digest,** with Renovate proposing each release and an advisory handled within the seven days of the rule (4.3). *Changed on 2026-12-20 from the watch on Excalidraw's releases.*
- **D33. Every wave of this spec comes before 1.0,** in the order of section 16, after the waves of spec 127 it depends on (spec 127 D26).
- **D34. Each wave keeps the look** (spec 127 D27): every screen of Kenwerk's around the editor is built from the components of the design standard, and each wave adds pictures of its own new states and shows them before landing.
- **D35. draw.io is the only engine of a whiteboard: the product owner chose it over Excalidraw for its shapes on 2026-12-20** ("then only draw.io"), after the comparison of 4.5 with Excalidraw, tldraw, BlockSuite, our own on Konva or Fabric.js, WBO, Plait, Leafer and Vexlio. *Changed on 2026-12-20:* this decision first kept Excalidraw for the board, with draw.io for rich shapes.
- **D36.** *Superseded on 2026-12-20 by D35 and D39:* no draw.io diagrams placed on another engine's board, and no wave WB7. The board itself is draw.io.

**New on 2026-12-20, for draw.io**

- **D37. The editor is the existing draw.io frame of BLK-064,** on the draw.io service's origin, in embed mode with the JSON protocol, in the Sketch theme (`ui=sketch`), with `offline`, `stealth` and `plugins=0` as today. WB3 makes one frame module for the drawing block and the whiteboard (5).
- **D38. One editor at a time, decided by the product owner on 2026-12-20.** Drawing together at once is not needed in draw.io, and the product owner accepts that. A whiteboard has a visible lock with a heartbeat, takeover with a notice, autosave through draw.io's autosave events, and readers who see the latest save (7). Syncing draw.io's model through Yjs was declined and is not planned.
- **D39. Every draw.io shape library is available on a whiteboard,** used only through draw.io itself. A board opens with the general and flowchart libraries, and a sticky-note library if WB0 finds one in the pinned version; every other library stays one click away in draw.io's own dialog. Nothing of draw.io's icon sets is copied into Kenwerk (4.5).
- **D40. The lock is a row per whiteboard with a 90-second lease, renewed every 30 seconds by conditional statements that PostgreSQL decides between nodes.** Saves carry the lock token. The working copy is a row per whiteboard holding the latest save and the latest clean save, the second of which readers see. The holder's screen saves after 2 s of quiet and at least every 10 s, and releases the lock after 30 idle minutes (7.2, 7.4).
- **D41. Any person who may edit can take over at once, after a confirm naming the holder.** The old holder is told within 30 seconds and keeps their unsaved changes as a download. The takeover is audited (7.3, question 13).
- **D42. A save the gate refuses never loses the editor's work.** draw.io stays open with it, and the reason shows in its status bar (7.4).
- **D43. `readOnly` is a view, not access control.** Kenwerk checks the right to view on every read and the lock and right to edit on every save. Without the draw.io service, readers see the picture (7.5).
- **D44. Writes through the API never wait and never overwrite an editor.** While someone holds the lock they answer `409 whiteboard_in_use`. Otherwise they take the lock for the call, write the working copy through the gate and release it. A series of them becomes one version (8, 12).
- **D45. Whiteboards add no WebSocket and leave the editing service unchanged** (ARC-163 stays as written).

## 15. Questions for the product owner

1. *Superseded on 2026-12-20 (draw.io only; first answered: allow both, D4).* Two licences inside Excalidraw, `fractional-indexing` and `pako`.
2. *Superseded on 2026-12-20 (draw.io only; first answered: only inside the frame's bundle, D4).* Radix and clsx in Excalidraw's toolbar.
3. *Superseded on 2026-12-20 (draw.io only; first answered: the canvas keeps its own look, D19).* The Excalidraw canvas as a design exception.
4. **Whiteboards without the draw.io service?** The service is optional. **Recommended: the entry is absent without it, and an existing board shows its latest picture and its words, read-only.** The alternative, a viewer of our own for the XML, would mean drawing draw.io's shapes in Kenwerk, which the icon licence and the size of the work both rule out.
5. **No publish step?** **Recommended: yes. A whiteboard saves itself, readers see the latest save, and each editing session becomes one version.** The alternative is drafts and Publish as on a page, where readers see only published versions and an editor must remember to publish.
6. *Superseded on 2026-12-20.* Excalidraw's release gaps.
7. **A whiteboard in a page: a picture or a live board?** **Recommended: a picture that follows the board (OTH-009 as written).** A board that can be edited inside a page is later.
8. **Comments pinned to a place on the board?** **Recommended: later (OTH-064).** Page comments in the side panel work from the start.
9. **Confluence whiteboards: is the step "make a whiteboard from a picture" worth building?** Nothing editable can come over. **Recommended: yes, a small step (in WB5).** Otherwise only the placeholder page remains.
10. **SVG through the API?** Kenwerk does not keep SVG files, because an SVG can carry scripts. **Recommended: the API gives the PNG and the drawing file, which any draw.io turns into an SVG.** The person's own browser makes SVG downloads.
11. *Superseded on 2026-12-20.* Excalidraw's handwriting font for Chinese, Japanese and Korean.
12. *Answered on 2026-12-20: only draw.io (D35).* Shapes as rich as draw.io's.
13. **Takeover: at any time, or only after the holder has been idle for a while?** **Recommended: at any time, after a confirm that names the holder and the time of their last change.** The holder is told within 30 seconds and keeps their unsaved changes as a download. The alternative, allowing takeover only after five idle minutes, protects an active editor but lets a forgotten tab block a board for up to the idle release of 30 minutes.
14. **The look: hand-drawn or clean shapes?** The Sketch theme draws shapes hand-drawn by default. **Recommended: the Sketch theme's whiteboard-like UI with clean shapes by default (`sketch=0`),** so library shapes and icons look as they do in a diagram, with the hand-drawn style one click away in draw.io's format panel. The alternative is hand-drawn by default, closer to a paper whiteboard.
15. **Pictures inside a board count towards 5 MiB.** **Recommended: keep the 5 MiB of a page body, with each picture at most 2 MiB, and measure in WB0.** Whether draw.io offers to shrink a large picture when it is dropped is a WB0 finding. The alternative is a larger limit for boards only, for example 20 MiB, at the cost of larger saves (section 11).

## 16. Waves

Sizes follow blueprint 08, 5.3: S about 3 to 4 hours, M about 6, L about 9. Each wave:

- checks its lines against the code first;
- writes its tests first;
- ends with `make check` green;
- adds its routes to `docs/api/routes.txt` with their scope, and its mutation lines;
- has its pictures seen by the product owner.

**Sonnet builds every wave unless it says Opus.** An Opus review covers only the named functions, their tests and their mutation lines (the split rule).

| # | Wave | What | Lines | Size | Depends on | Model |
|---|---|---|---|---|---|---|
| 1 | **WB0** | **Proof, no product code.** On the pinned `jgraph/drawio:32.8.0` image, under `deploy/drawing/drawio.env`'s policy, in `scripts/` and a scratch page: `ui=sketch` with `sketch`, `rough`, `dark`, `lang` and `libs` in embed mode; that no outside font or address is requested under `offline`, `stealth` and `plugins=0`; the payload and timing of `autosave`; whether `<diagram>` content comes compressed and whether `configure` turns that off; `readOnly` and reloading XML while keeping the view; `export` as PNG and SVG; `openLink`; what `configure` can hide (4.4); `data:` pictures under the editor's policy; the element names and the HTML of labels draw.io writes, for the gate's allow-lists; the size of typical boards and of an hour's workshop; the cold load time for a reader; keyboard use against WCAG 2.2 (17). Writes the findings into this spec and a report | — | S | none | Sonnet |
| 2 | **WB1** | The kind and its gate: an expand migration (placeholder numbers after main's newest) adding `whiteboard` to the `CHECK` of `pages.kind`, the branch to every `perm_*` function that names kinds, the searchable kinds, the tables `whiteboard_locks` and `whiteboard_working` (with its latest save and latest clean save), and the hidden kind of file for a board's pictures; the `board` node and `NormalizeBoard` with the words of the board, including the bounded inflate and the label allow-list; `checkDocumentKind`; `pages.Service.Create` for the kind; the part `whiteboards` and its hold; the read routes of 12 (`GET` whiteboard, diagram, text); MCP `create_page` with the kind and `read_whiteboard`; fuzzing of the gate | OTH-007, OTH-056, OTH-061 (search), SEC-366 | L | WB0 | Sonnet. **Opus review of `NormalizeBoard`, the `perm_*` branches and the migration** |
| 3 | **WB2** | The lock, saves and versions: take, renew, take over, release, idle release and the sweep of expired locks; saves to the working copy with the token; versions per session; restore under the lock; the write routes of 12 (`PUT` diagram, `POST` elements, the simple form) with D44's rule, and `add_to_whiteboard`; the hidden files of new pictures inside a board and their path into the scanner's worker, and the move of the latest clean save when a picture is cleared; versions of a series of API writes; the audit lines | OTH-057, OTH-058, OTH-059, OTH-062, SEC-369 | L | WB1 | **Opus, the whole wave**: a lease across nodes, races between a takeover and a save, and a second path into the scanner |
| 4 | **WB3** | The screen and pictures: one frame module for the drawing block and the whiteboard, with the parameters of 4.2; the whiteboard's screen in the Focus frame with Kenwerk's header, the lock holder, Edit and Take over, notices, the reader's polling view, and the download of a displaced editor's changes; the picture (export, send, check, decode, encode); History with pictures and side-by-side compare; downloads (PNG, SVG, `.drawio`); space export, PDF, public sites; the create menu entry (CR1's catalogue) and the tree icon; Board as text; design pictures | OTH-006, OTH-056 (screen), OTH-060, OTH-061 (list), OTH-066, SEC-367, SEC-368 | L | WB2, CR1 | Sonnet. **Opus review of the picture route** (who may send, the checks before decoding, the re-encoding) **and of the message handling between the page and the frame** |
| 5 | **WB4** | The board in a page: the node `boardEmbed`, its picture per reader with one batched query, the slash menu and insert dialog entries (new as a child item, existing), export and public sites, the page view's query budget | OTH-009, OTH-025 | M | WB3, SG5 | **Opus, the whole wave**: a new node in the document format |
| 6 | **WB5** | Four starting layouts drawn with general shapes only, importing a drawing file, making a whiteboard from a picture (the Confluence placeholder), the load test of section 11 with its numbers in `limits.md`, the guide pages (draw.io now serves readers too), and the accessibility statement's lines | OTH-026, OTH-063 | M | WB3 | Sonnet. No Opus review: every path reuses the gate, the lock and the upload |

The order is WB0, WB1, WB2, then WB3 once CR1 has landed, then WB4 once SG5 has landed, with WB5 beside it. That makes six waves with the proof: WB0 is S (about 4 hours), WB4 and WB5 are M (12 hours), and WB1 to WB3 are L (27 hours), **about 43 hours** in all, down from about 60 with Excalidraw. Nothing waits for CR3 any more. The Whiteboard entry stays absent until WB3 has landed and the part is on.

## 17. Accessibility

draw.io's canvas is a drawing, which a screen reader cannot read as a list of things. So:

- **Board as text** (D24): a panel beside the editor, opened from More and by a key, lists the pages of the board as headings and the words of each shape in reading order, with links as links. The server generates it from the board (6.3), so it is the same in the API, the export and the embed. It is read-only in these waves.
- The picture in a page has the board's title as its description, with "Board as text" as a link.
- **The keyboard.** draw.io has shortcuts for its tools, moves selected shapes with the arrow keys and selects with Tab. Kenwerk's header and panels follow the design standard. WB0 checks draw.io in the Sketch theme against WCAG 2.2, especially 2.1.1 Keyboard and 2.5.7 Dragging Movements (whether every drawing action works without dragging), and WB5 records each gap in the accessibility statement.
- **Focus** enters the frame with Tab and leaves it with draw.io's way out. WB3 tests that focus is never trapped.
- **The lock in words.** Who edits, the takeover notice and "Being checked for viruses" are Kenwerk's own words in `en.json`, shown in Kenwerk's own notices, which a screen reader announces.

## 18. Permissions and audit

| Who | Gets |
|---|---|
| May view the whiteboard | The latest save read-only, its versions and pictures, the words, and downloads unless the space forbids downloads |
| May edit the whiteboard | The lock, takeover, saves, restore, import, sending a picture |
| May add pages in the space, with the part on and the draw.io service set up, outside document control | Create offers Whiteboard |
| A guest | As for pages of that space |
| A public link, a public site | The picture and the words only (D16) |
| An API token | Every route of 12 by its scope, under the rule of D44 |
| An assistant (MCP) | `create_page`, `read_whiteboard`, `add_to_whiteboard`, and `call_api` within its scopes |

Every decision is `permissions.Require…` in the module, and lists go through `perm_*` (CLAUDE.md).

Audit and outbox entries are written in the same transaction as the change:

- creating, moving, trashing, restoring and copying, as for a page (`page.*` with the kind);
- a version (`page.published` with the kind and the session);
- a restore;
- a takeover (`whiteboard.lock_taken_over`);
- an import of a drawing file;
- making a whiteboard from a picture;
- a picture the scanner rejected.

Taking, renewing and releasing a lock, and each save, are not audited, as saving a draft is not. The automation trigger "a whiteboard created" of PLT-061 stays later; `page.created` with the kind already reaches the outbox.

## 19. What this changes in earlier lines

| Line | Said | Now |
|---|---|---|
| OTH-006 | An endless canvas for several people at once, with notes, shapes, lines, text, images, sections, a timer and voting stamps | Planned here in draw.io, one editor at a time (the product owner, 2026-12-20). The timer and voting stamps become OTH-065 (later) |
| OTH-007 | Needs its own study | Planned here (WB1 to WB3) |
| OTH-009 | Later | New: planned in WB4 |
| OTH-025 | Later; whether a whiteboard started from a page belongs to the page needs a study | New: always a child item of the page, shown through the node (WB4) |
| OTH-026 | Later | New: four layouts of our own, with general shapes only (WB5) |
| OTH-027 | Later: a free board in the diagram service | New: this is what the whiteboard is, as an item of the tree (spec 128) |
| Spec 127 D14 and answer 4 | Excalidraw as the engine | Superseded by D35: draw.io only |
| Spec 125 D21, EXC-098 | A whiteboard becomes a page with a note and a link | Kept. WB5 adds making a whiteboard from the person's own exported picture |
| Spec 105 | No suggest mode for whiteboards | Kept |
| ARC-163 | The only WebSocket is the editing service's | Kept: whiteboards add none (D45) |

ADR-063 records the decision.

## 20. Acceptance criteria

- [ ] Without the part, or without the draw.io service, the Whiteboard entry is absent everywhere. Every whiteboard route answers `404` while the part is off.
- [ ] A board with a document type declaration, an entity, an element not on the list, an outside image address, a custom link action, a script in a label, a compressed diagram that inflates past the cap, or more than the limits is refused by every path that stores it: a save, the API, an import, a restore and a layout.
- [ ] A page body cannot hold a board, and a whiteboard cannot hold page content.
- [ ] Two people pressing Edit at once on two nodes: exactly one gets the lock, and the other sees who has it.
- [ ] A save without the current token, after the lease ran out or after a takeover, is refused, and the working copy is unchanged.
- [ ] A takeover gives the lock at once. The old holder sees the notice within 30 seconds, their frame turns read-only, and their unsaved changes are offered as a download. The session's version is made.
- [ ] A closed tab loses the lock within 90 seconds, and the sweep makes the session's version within a further minute.
- [ ] A person whose edit right is taken away loses the lock within 30 seconds.
- [ ] A reader sees an editor's change within about 40 seconds, and never a save whose pictures are not yet clean.
- [ ] One editing session makes one version, however often Save is pressed. A session of more than 30 minutes makes one every 30 minutes. Twenty API writes in a row make one version. An unchanged board makes none.
- [ ] An API `POST …/elements` while someone holds the lock answers `409 whiteboard_in_use` with the holder's name. While the lock is free, it changes the working copy, which the next editor starts from.
- [ ] A picture is accepted only from the holder (or an API token while the lock is free), only as PNG within the limits checked before decoding, and what is stored is Kenwerk's own encoding. An SVG is never stored or served.
- [ ] The frame of a whiteboard uses the drawing origin with `offline`, `stealth` and `plugins=0`. The app's own content policy is byte for byte unchanged, and no request leaves Kenwerk and the editor while a hostile board is opened (as `drawing-service.spec.ts` proves for drawings).
- [ ] A message from any window but the frame, or of a shape not listed, is ignored.
- [ ] With the scanner on, a dropped picture is stored as a hidden file that the scanner's worker scans; it keeps that save from readers and versions until it is clean, and a rejected one never reaches them. With the scanner off, no hidden file is made.
- [ ] Search finds a word written on a board, and Board as text lists it in reading order.
- [ ] A page with a board shows its latest picture to a reader who may see the board, and one muted sentence, without the title, to one who may not. The page view's query count rises by at most one.
- [ ] The slash menu's New whiteboard makes a child item of the page and inserts it.
- [ ] Downloads give a PNG, an SVG and a drawing file that draw.io opens again, and importing that file gives the same board.
- [ ] A space export, a PDF and a public site show the picture and the words of a board, never the frame.
- [ ] A Confluence placeholder can become a whiteboard holding the person's exported picture.
- [ ] The starting layouts hold no shape from draw.io's icon sets.
- [ ] The load test of WB5 stays within the numbers of section 11, and its results are in `limits.md`.
- [ ] axe finds nothing on Kenwerk's parts of the screen, and focus never stays trapped in the frame.
- [ ] The design pictures of each wave's new states are shown.

## 21. How the product owner tests it

1. Upgrade to the release with whiteboards, with the draw.io service set up. Turn on **Whiteboards** under Administration, Organising.
2. In a space, press the plus beside Content: **Whiteboard** is there. Choose it: draw.io opens in its Sketch look, with the starting layouts offered. Choose *Gathering ideas*, add a few notes, and then add a shape from the AWS library through draw.io's library dialog.
3. Open the same board as a colleague in another browser: it shows read-only, with "Being edited by" your name. Your new notes appear on their screen within about half a minute.
4. As the colleague, press **Take over** and confirm. Within half a minute your screen says the board was taken over and turns read-only, and the colleague can draw.
5. As the colleague, press Exit. Open **History**: one version for your session and one for theirs, each with a small picture. Restore yours.
6. Search for a word on a note: the board is found. Open **Board as text**: the words are listed.
7. In a page, type `/whiteboard` and choose New whiteboard: it appears in the tree under the page, and the page shows its picture.
8. From More, download PNG, SVG and the drawing file. Make a new whiteboard and import the drawing file: the same board appears.
9. Close the tab while editing: within two minutes the lock is gone and a version exists.
10. Turn off the draw.io service: the Whiteboard entry is gone, and an existing board shows its picture with a notice.
11. On a page the Confluence importer made for a whiteboard, choose **Make a whiteboard from a picture** and upload a PNG exported from the other product: a whiteboard holding that picture takes its place, and you can draw on top of it.

## 22. Provenance

All sources were consulted on 2026-12-20. No source code of Confluence or any other wiki was read. draw.io's code was not studied: its public documentation, README and licence files were read, and Kenwerk's own use of it (BLK-064) was read in the repository.

- **draw.io's public documentation**, read through a tool that returns a summary: embed mode (`https://www.drawio.com/doc/faq/embed-mode`: its events, actions, `autosave`, `readOnly` "a view mode, not access control", and the export formats) and the supported URL parameters (`https://www.drawio.com/doc/faq/supported-url-parameters`: `ui`, `sketch`, `rough`, `dark`, `libs`, `clibs`, `chrome`, `offline`, `stealth`, `local`, `embed`, `proto`, `configure`, `pages`, `lang`, `plugins`; no whiteboard or board mode). draw.io's README (licence, contributions, real-time editing) and `src/main/webapp/stencils/LICENSE`, and the folder lists of its stencils and `img/lib`, through GitHub's API. The licences of `jgraph/docker-drawio` (GPL-3.0), `jgraph/drawio-nextcloud` (AGPL, archived) and `jgraph/mxgraph` (archived). The OpenSSF Scorecard for `jgraph/drawio`.
- **The declined option:** the npm registry and GitHub's API for `y-mxgraph` (MIT, one contributor), only to name it.
- **For the first version and the comparison of 4.5:**
  - The npm registry for `@excalidraw/excalidraw`, `y-excalidraw`, `@excalidraw/mermaid-to-excalidraw`, `tldraw`, `@blocksuite/affine`, `@blocksuite/blocks`, `@blocksuite/store`, `konva`, `fabric`, `perfect-freehand`, `@plait/core`, `@plait/draw`, `@drawnix/drawnix`, `roughjs` and `leafer-ui`.
  - GitHub's public API for `excalidraw/excalidraw` (its security advisories GHSA-v7v8-gjv7-ffmr, GHSA-m64q-4jqh-f72f and GHSA-39h7-pwv7-rc3x), `tldraw/tldraw`, `toeverything/AFFiNE` (its `LICENSE`, `LICENSE-MIT` and `blocksuite/` folder), `toeverything/blocksuite`, `konvajs/konva`, `fabricjs/fabric.js`, `plait-board/drawnix`, `leaferjs/leafer-ui`, `lovasoa/whitebophir` and `excalidraw/excalidraw-libraries`.
  - The OpenSSF Scorecard API and the GitHub advisory database for each.
  - tldraw's licence and pricing pages, read through a tool that returns a summary.
  - Vexlio's site, read through a tool that returns a summary, and third-party listings, used only for "proprietary" and "a self-hosted option is offered".
  - Installs of Excalidraw (twice, once with its Mermaid converter replaced by a stub), tldraw, BlockSuite, Konva, Fabric.js and Plait in scratch folders outside the repository, with install scripts off, deleted afterwards, for package counts, licences and file sizes.
- **Atlassian's help page** on exporting and importing whiteboards, read for behaviour only through a tool that returns a summary: `https://support.atlassian.com/confluence-cloud/docs/export-or-import-your-whiteboard/`.
- **The repository at `7e7cc475`:**
  - code: `web/src/components/editor/drawing.tsx` and `drawing.test.ts`, `web/src/components/frame-messages.ts`, `internal/config`, `internal/webui/webui.go`, `internal/pages` (`pages.go`, `kinds.go`), `internal/document`, `internal/office/read.go`, `internal/collab`, `collab/`, `compose.yaml`, `scripts/e2e`, `deploy/drawing/drawio.env`;
  - specs 019, 020, 105, 115, 119, 125, 126 and 127;
  - blueprints 03.05, 03.13, 04.6, 04.8, 06.4 and 08, the design standard, and the decision log.
- **General knowledge:** WCAG 2.2 (2.1.1, 2.5.7), and PostgreSQL's row locking for conditional updates.

Own design otherwise. No real organisation's material was used.
