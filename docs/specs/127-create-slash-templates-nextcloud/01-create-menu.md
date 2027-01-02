# 127.1: The create menu

Part of [spec 127](../127-create-slash-templates-nextcloud.md). Lines: SPC-112, SPC-115, SPC-117, NAV-019, OTH-001 to OTH-007, OTH-018, ORG-072, EDT-067, PLT-042, and the new lines SPC-163 to SPC-165, OTH-053 to OTH-055, ORG-087, ORG-088 and PLT-185 to PLT-189.

## The request

The product owner asked on 2026-12-20 that the plus of the sidebar offer ten things: Write with {AI}, Start from template, Live doc, Page, Whiteboard, Database, Slides, Smart link, Folder and Link. Write with {AI} uses the AI that an administrator connected, and shows its name. Slides opens the office add-on that spec 126 designs.

## What exists today

Read on `main` at `eb260173`.

**The plus of the Content heading** (`web/src/components/space-block.tsx`, `ContentGroup`; button label "Create in this space") offers three entries, with no line and no folder:

| # | Entry | Shown when | What it does |
|---|---|---|---|
| 1 | New page | `page.create` in the space | `NewPageDialog`: a title, "From a template", "Start without a title"; then `POST /api/v1/pages` and the editor |
| 2 | New database | the experimental part `databases` is on and `database.create` | `NewDatabaseDialog`, then `POST /api/v1/pages` with `kind: database` |
| 3 | Add a link | `page.create` | `NewLinkDialog` (title and address), then `POST /api/v1/pages` with `kind: link` |

Spec 078 (D13) built this list as a stopgap until the menu of SPC-112. The plus on a row of the tree opens `NewPageDialog` only. The Create row of SPC-111 under the tree is not built.

**The Create button of the top bar** (`web/src/app.tsx`, `CreateButton`) makes the first allowed of page, database, blog post and space, and its arrow offers New page, New database, From a template, Blog post (when the space has a blog) and New space. `web/src/create-permission.ts` maps each kind to its permission.

**The kinds of item** (`pages.kind`, migrations 0008 and 0019; `internal/pages/pages.go`): `page`, `post`, `folder`, `link`, `database` and the hidden `template`. One route makes all of them, `POST /api/v1/pages` with `kind`. A link, a folder and a database are published at once. Only page, folder and post can change into each other (`internal/pages/kinds.go`).

**The MCP catalogue** (spec 096) has `create_page`, which sends no kind and so makes plain pages, and `use_template`. Every other kind is reachable only through the generic `call_api`.

**What does not exist:** a live document, a whiteboard, slides, a smart link, any AI that Kenwerk itself calls, and outside link previews. Each is a line marked *later* or *phase 6* in blueprint 03 (OTH-001 to OTH-009, OTH-018, EDT-067, PLT-042).

## Three premises that do not hold

These change what can be built, so they come first.

1. **Kenwerk has no AI it can call.** The section Assistants of the administration (`admin-assistants.tsx`, `internal/assistants`) lists outside apps that connect *into* Kenwerk through MCP (spec 096). Kenwerk is their server, never their client: there is no provider, address, model or key it could use, an instance may have many such apps, and none of them can be asked to write. "Write with {AI}" therefore needs the AI connection of PLT-042 first, which blueprint 03 places in phase 6. This study plans it (see "Write with {name}"), and the product owner confirmed that reading on 2026-12-20 (question 1), asking for three families of AI interface.
2. **The order of the menu was already decided.** SPC-112 (from the screens study of ADR-045) fixes the menu as Live document, Page, Whiteboard, Database, Link entry, a line, Folder, with no description, key hint or sub-menu. The new request adds four entries and moves Folder and Link entry. That is a change of a decided line, so it is recorded in ADR-061 and the new line SPC-163. The design standard's README describes the same menu ("kinds of item, a line, then folder") and the top bar's Create menu; wave CR1 updates those sentences in the same change. The arrangement changes, the look does not.
3. **Slides was decided against.** OTH-018 says presentation mode (PAG-114) is enough and that no slide format is needed yet, and ARC-092 decided that Kenwerk shows office files but does not edit them (no WOPI). The office add-on of spec 126 is where that changes; this study only defines the entry and the dependency.

## The menu

### Order and grouping (SPC-163)

One catalogue of kinds feeds every place that creates an item, so that the plus of the Content heading, the Create row of SPC-111, the plus on a row of the tree (as a second step, see below) and the arrow of the top bar's Create never disagree. Its order:

| Group | Entry | Exists today | Shown when |
|---|---|---|---|
| Start with help | **Write with {name}** | no | an AI connection is set up and on (PLT-185), the person is in a group allowed to use it, the space has not turned AI off (PLT-048), and the person holds `page.create`. With no AI connected, a system administrator sees **Connect an AI** in its place (D19) |
| | **Start from template** | yes (`TemplateGallery`) | `page.create`, and at least one template is offered to the person in this space (TPL-501) |
| (line) | | | |
| Kinds of item | **Live document** | no | the collaboration service is installed (`collab.Installed()`), the space allows the kind (SPC-117), and `page.create` |
| | **Page** | yes | `page.create` |
| | **Whiteboard** | no | the whiteboard part exists and is on, the space allows it, and `page.create` |
| | **Database** | yes, experimental | the part `databases` is on, the space allows it, and `database.create` |
| | **Slides** (then spec 126's **Document** and **Spreadsheet**) | no | as spec 126 decides: the office add-on is installed and the server reports the capability `office_documents`, the space allows it, and `page.create` |
| | **Smart link** | no | the space allows it, and `page.create` |
| (line) | | | |
| Structure | **Folder** | yes (API only) | the space allows it, and `page.create` |
| | **Link** | yes | the space allows it, and `page.create` |

Decided on the product owner's behalf (D1 to D3 of spec 127):

- The product owner's list is kept in its order; two lines split it into the three groups above, which keeps the line of SPC-112 before Folder and adds one after the two helpers. A line between a group and nothing is never drawn.
- Each entry is one line of an icon and a name, as SPC-112 says, with no description, key hint or sub-menu. The only text that changes is the AI entry's name.
- An entry the person may not use is absent, never greyed out (NAV-004). If only one entry is left, the plus still opens the menu, so the place of things does not move.
- The arrow of the top bar's Create offers the same list, followed by a line, Blog post (when the space has a blog) and New space (SPC-164). Blog post stays out of the sidebar's menu: it starts from the Blogs group (SPC-103).
- Spec 126 puts its three office entries (Slides, Document, Spreadsheet) after Database, each with a muted second line. That second line is spec 126's choice and an exception to "one line of an icon and a name"; this spec takes spec 126's entries as they are and puts the product owner's Slides first of the three. The product owner accepted this on 2026-12-20 (question 5).
- The plus on a row of the tree keeps creating a page below that row at once (the most used choice stays one press away, NAV-019). The menu of the Content heading creates at the top level (SPC-112). The row's plus gets no arrow of its own (the product owner, question 14): the look of the tree stays as it is.

The look is the existing `Menu` with `MenuItem` and `MenuSeparator` (design standard, Components), with icons from `components/icons.tsx`; new kinds get new line drawings there. The design standard's README sentences on the create menu change with CR1 (see "Three premises"). Nothing in `tokens.css` changes. The product owner said on 2026-12-20 that the current look is right, so no wave of this spec changes a token, a frame or a rule of the design standard; each wave adds design pictures of its own menu states and shows them before landing.

### Keyboard and screen readers

The menu is the existing `Menu`: arrow keys move, Home and End jump, a letter jumps to the next entry starting with it, Enter and Space choose, Escape closes and returns the focus to the plus. The plus has `aria-haspopup="menu"` and `aria-expanded`. The AI entry's accessible name is its visible name. Separators are `role="separator"` and are skipped.

### The kinds switch per space (SPC-165)

SPC-115 plans switches for kinds of item in the Features section of space settings (Database, Folder and Link entry, Live document and Whiteboard once they exist). Smart link joins that group; the switch for the office kinds is spec 126's, and shows only while the add-on is installed. A switch that is off removes the entry from the menu of that space only; existing items stay (SPC-117, spec 087 D5). Write with {name} and Start from template are not kinds and have no switch here; AI has its own switch per space (PLT-048).

## Each entry

### Write with {name} (PLT-185 to PLT-189)

**What it needs first.** A system administrator connects an AI model in a new section **AI model** of the administration's Security group (ADM-072), directly after Assistants. It sits there, beside Assistants and Outgoing calls, because what matters most about it is what leaves the instance (ADM-197 planned the AI server for the screen of outward data for the same reason); every section sits in exactly one group (ADM-077). The section holds:

- **Kind of connection,** one of three (the product owner, 2026-12-20): **OpenAI-compatible** (any provider that speaks that chat protocol, which also covers a local model behind Ollama, vLLM or LM Studio), **Anthropic** (Claude's Messages API, natively) or **Google Gemini** (the Gemini API, natively). The address is filled in for Anthropic and Gemini and can be changed, for a gateway in between; for OpenAI-compatible it is required.
- **Address**, checked by `outward.Target` (https on port 443, host in the outward allow-list, which saving adds to in the same transaction with an audit event; a model on the internal network needs the per-host exception of [127.4](04-nextcloud.md#reaching-a-nextcloud-on-the-internal-network), which both features share).
- **Model** (free text, at most 200 characters).
- **Display name** (required, at most 40 characters, plain text). This is the `{name}` of "Write with {name}". It is the administrator's choice, so a local model can be called by the name the organisation uses for it.
- **Key**, a secret sealed by the keyring (`keys.Seal`, context `ai provider key`), never read back, with `SecretChange` keep, set or remove as every other secret form (`internal/settings/secret.go`). A value from the environment (`KENWERK_AI_KEY` or `KENWERK_AI_KEY_FILE`) wins and shows as locked.
- **Who may use it:** everyone but guests (the default), or chosen groups. Guests never, unless chosen by name.
- **A limit per person:** requests per day, default 50, from 1 to 1,000; and a limit for the instance of requests at once, default 4.
- **Check**, which sends one tiny request and shows the answer's model name and the time it took, or the error in words. A "not found" names both causes: the address may miss its version, such as `/v1`, or the model name is unknown. The address is never changed by itself.
- **Examples** in the form: three addresses with a model that goes with each (Claude, OpenAI, a program on the own network), said to be examples and no recommendation, and under the key that it is a key for programs, not the login of a chat site.
- **Off by default.** Saving does not switch it on; a switch at the top of the section does, with an audit event. AI is an experimental part (`ai`) that starts off (ADR-043, ADR-055).

Only one AI connection is active at a time (D4). The section shows the notice of PLT-187 about what leaves the instance.

**The provider interface.** One small interface in a new module `internal/ai`, defined where it is used, with three adapters behind it. In outline: `Write(ctx, request) (stream, error)`, where the request holds the instructions, the person's text and the chosen pages, and the stream yields plain text pieces and ends with the counts of characters and the provider's model name; and `Check(ctx) (result, error)` for the Check button. Everything above the interface (the dialog, the limits, the notice, the Markdown import and the gate, the audit) is written once and knows no provider.

| Adapter | Protocol it speaks | Notes for the wave |
|---|---|---|
| OpenAI-compatible | the chat completions route with streaming as server-sent events; the key as a bearer token | the widest family, so the first adapter (CR4); local models speak it too |
| Anthropic | the Messages API with streaming as server-sent events; the key and the API version in headers | CR4b |
| Google Gemini | the Gemini API's streaming generate route as server-sent events; the key in a header, never in the address, so it cannot end up in a log | CR4b |

The exact routes, headers and event shapes are checked against each provider's current public documentation in the wave, and each adapter is tested against a recorded answer, so no test reaches a provider.

**Built on what.** The dependency rule asks for a widely used, maintained SDK or plain HTTP. Each provider has an official Go SDK, and each accepts its own HTTP client; but every call must go through `internal/outward` (allowed host, https, public addresses or the one internal host, no redirects, a size cap), and three SDKs would add three dependency trees for what is, per provider, one request and a stream of server-sent events. Recommended, and followed unless the wave finds a reason: **plain HTTP through `outward` for all three**, with one shared reader of server-sent events of a few dozen lines, `encoding/json` for the bodies, and a cap on the size of the answer. If a wave finds that an adapter needs more than that (for example a provider-specific signing step), it uses that provider's official SDK with `outward`'s client passed in, and records why. No community wrapper is used.

**Open check for the product owner.** He asked for "the third most popular AI API, an independent one". This spec reads that as the most used native API that is neither in the OpenAI format nor Anthropic's, which is Google's Gemini API. If another was meant, only the third adapter changes.

**The flow.** Choosing Write with {name} in the create menu opens a `Dialog`:

1. A text field, "What should {name} write?", with the focus, at most 4,000 characters.
2. **Base it on** (optional): up to five pages, chosen with the page picker of the link dialog, which only finds pages the person may read. Each chosen page is sent as Markdown of its published version (`internal/exchange` Markdown export), at most 20,000 characters per page and 60,000 in all; a longer page is cut at a heading boundary, and the dialog says so. Restricted pages the person may read can be chosen; the dialog says that their text will be sent.
3. **Where:** the place the menu was opened for, shown as a breadcrumb, with Change.
4. **Write** (primary) and Cancel. Write stays unavailable while the text is empty, with a line that says so (ADM-094).

Before the person's first request, the dialog shows the notice of PLT-187 once, with the host of the AI's address and the words of the administrator's section, and Write reads "Accept and write" until accepted; the acceptance is stored per person and per connection, and a new address asks again.

While it writes, the dialog shows a framed placeholder in the shape of a page (NAV-177) and a Stop button; the answer streams into the placeholder as plain text, never as HTML. When it ends, Kenwerk:

- converts the Markdown answer through the existing Markdown import into a document and passes it through the gate of the document format (`document.Normalize`), so the AI can produce nothing the editor could not;
- creates a new **unpublished** page (PAG-006) in the chosen place with the title from the first heading of the answer, or the first 80 characters of the request;
- opens it in the editor, with a note under the byline: "Written by {name} from your request. Read it before you publish." The note stays until the first publish and is not part of the document.

Nothing is published by the AI, ever. If the answer is empty, refused by the gate as a whole, or cut by Stop, the dialog keeps the request and says what happened; no page is made.

**In the editor (later).** An entry in the slash menu that writes at the cursor (EDT-244) was designed, but the product owner withdrew the request about the slash menu on 2026-12-20, so it is *later*.

**When no AI is connected.** Everyone except system administrators sees no entry (NAV-004). A system administrator sees, in the place of Write with {name}, the entry **Connect an AI** with the same icon, which opens Administration, Security, AI model (the product owner, question 2). That section's empty state (`EmptyState`) explains what the connection does, with its primary button "Connect an AI". Once a connection is on, the entry becomes Write with {name} for everyone allowed.

**When the AI is connected but not usable now** (the address does not answer, the key is refused, the person's daily limit is used, the instance's requests at once are taken), the entry stays in the menu, because the reason helps the person (NAV-004), and the dialog says why in words when Write is pressed, without losing the request.

**Through the API (PLT-189).** `POST /api/v1/ai/write` with `{space_id, parent_id?, request, pages[]}` streams the answer as server-sent events and ends with the id of the new unpublished page; scope `content:write`; it works for a session and a personal token, under the same limits. `GET /api/v1/ai` tells a client whether AI is usable and its display name (scope `content:read`). The MCP catalogue does not offer Write with {name}: an assistant has its own model, and an assistant asking Kenwerk's model would spend the organisation's limit twice. The routes remain reachable through `call_api` like every route, under the same limits (D5).

**Privacy and audit (PLT-187, PLT-188).** Only the request and the chosen pages leave the instance, through the outward client, to the one address the administrator set. Every request writes `ai.request` to the audit log with the person, the connection, the provider's host, the page ids used, the numbers of characters sent and received, the outcome and the time; never the request, the answer or the page text (CLAUDE.md, secrets and personal data stay out of logs). No outbox event, since no other module acts on it. The new page writes the usual `page.created` audit and outbox events.

### Start from template

Exists: `TemplateGallery` (`web/src/components/template-gallery.tsx`), `GET /api/v1/spaces/{id}/templates`, `POST /api/v1/templates/{id}/use`, with the rules of TPL-501 and TPL-504. The entry opens the same gallery for the place the menu was opened for. Nothing else changes. API: as today; MCP: `list_templates` and `use_template`, which gain an optional `parent_id` if they lack it (checked in wave CR1).

### Live document (OTH-001 to OTH-005, OTH-053 to OTH-055)

**What it means in Kenwerk.** A page whose writing needs no publish step. Everyone who may edit it writes in the one shared draft of the collaboration service (spec 067, spec 106), as on a page today. The difference is publishing: Kenwerk publishes it by itself.

- **Automatic versions (OTH-002, OTH-053).** The worker publishes the shared draft as a new version two minutes after the last change, and at the latest every fifteen minutes while changes continue, but only when the text differs from the last version. Such a version is marked automatic, carries no summary, sends no "published" notification to watchers and writes the audit event `page.published` with `automatic: true` in its details. Versions can be compared and restored as any other (PAG versions).
- **What an automatic version does not set off.** It writes no `page.edited` or `page.published` outbox event, so automation rules, webhooks, the activity feed and notifications do not run once per version. Instead the worker writes one outbox event `page.live_digest` per live document per hour in which it changed, with the people who changed it; rules, webhooks and the feed see that event. Search indexes the document again on each automatic version, as it does for any publish, since that is what readers see.
- **Thinning.** Automatic versions older than 7 days are kept one per day (the last of the day), older than 90 days one per week. Versions published by a person, restored versions and versions named in a comment or a task are never thinned. Thinning is a nightly task of `internal/jobs` and writes one audit event per document thinned.
- **Readers (OTH-053).** Someone who may only read sees the latest automatic version, at most about two minutes behind the writers. Readers do not join the collaboration service, which keeps its rule that only people with `page.edit` connect (spec 067). A live view for readers is a later choice (question 3).
- **A mark.** The page header shows the word "Live" in a `.lozenge` beside the publishing state (PAG-140), and the byline says when the last automatic version was made (`RelativeTime`).
- **Read-only switch (OTH-003).** A writer can switch to reading, so a slip of a key changes nothing; the choice is kept per person and page in the browser.
- **Watchers (OTH-055).** They get at most one notification per live document per hour, from `page.live_digest`, which lists the people who changed it, never one per automatic version.
- **Conversion (OTH-004, OTH-054).** The More menu of a page offers "Turn into live document", and of a live document "Turn into page". History is kept both ways. A live document turned into a page keeps its last automatic version as its published text, and the shared draft goes on as an ordinary shared draft. A page turned into a live document is published once if its draft differs (asking first, since that publishes).
- **What it needs (OTH-005).** The collaboration service. Without it the entry is absent; existing live documents behave as pages with a shared draft that is published by hand, and their header says that automatic versions are paused until the service is back. Databases stay out, as they stay out of the shared draft today.
- **Controlled spaces.** A space under document control (spec 116) has no live documents: the entry is absent there, and turning a page into one is refused, because a controlled document needs a deliberate publish.

**How it is stored.** A new value `live` of `pages.kind`, through an expand migration that widens the check constraint (contiguous placeholder number after main's newest, 0117 at the time of writing). The worker's automatic publish is a periodic task of `internal/jobs`, claimed per page so two nodes never publish the same draft twice, and it calls the same `pages.Publish` as a person, as the page's last writer, so permissions, audit and outbox stay as they are. Kind changes go through `pages.SetKind`, which gains page ↔ live.

**API and MCP.** `POST /api/v1/pages` with `kind: live`; `POST /api/v1/pages/{id}/kind` for the conversion; reading as any page. `create_page` in MCP gains the optional `kind` (page, live, folder, link, smart link; database only while that part is on), so every kind of this menu that is a page row is reachable through MCP (D6).

### Page

Exists. The entry opens `NewPageDialog` as today ("From a template" stays in it, since the gallery is also reachable from the empty page, ORG-045).

### Whiteboard (OTH-006 to OTH-009, OTH-025 to OTH-027)

Nothing exists. A whiteboard is an endless canvas that several people change at once (OTH-006), an item of the tree with the permissions, comments and history of a page (OTH-007). That is a large piece of work of its own: a canvas, a format and its gate, real-time editing of that format, pictures for readers, export, and search over its text. It cannot be designed well as one section of this spec.

This study fixes only the entry and the dependency, and plans a study of its own (series WB, the next free spec number), before 1.0 like every wave of this spec:

- **Entry.** Shown once the part exists and is on. It creates an item of a new kind `whiteboard` at the chosen place and opens it.
- **Engine.** Excalidraw (MIT licence, widely used, maintained) as a lazily loaded part of the web app, its scene stored as JSON behind a gate of its own on the server, edited together through the existing collaboration service with Yjs. tldraw is ruled out by its licence; a canvas of our own would be the largest piece of hand-written code in the product. The product owner allowed the dependency on 2026-12-20 (question 4); the WB study settles how it is used. *Superseded on 2026-12-20: the product owner chose draw.io as the only engine (spec 128 D35), so the fallback below is what is built, as an item of the tree.*
- **The fallback that needed no dependency,** a free board in the optional diagram service (OTH-027), is not needed now that Excalidraw is allowed.

Until the WB study lands, the entry is absent.

### Database

Exists behind the experimental part `databases` (spec 019). The entry opens `NewDatabaseDialog` as today. API: `POST /api/v1/pages` with `kind: database`; MCP: the new `kind` of `create_page` while the part is on.

### Slides (spec 126, OTH-044 to OTH-049)

Kenwerk has no slide format, and OTH-018 kept it so. Spec 126 (branch `study-office`, written at the same time as this spec) designs the office add-on and already defines its create entries. This spec follows that contract and adds nothing to it:

- **The contract (spec 126).** Items of the kind `office`, shown only while the server reports the capability `office_documents`. The create menu offers Slides, Document and Spreadsheet after Database; choosing one creates an untitled item of that type in the chosen place and opens its editor. The kind, its check constraint, the capability and the per-space switch come with spec 126's wave OF2 (OTH-044 to OTH-049).
- **What this spec adds.** Only that the shared catalogue of SPC-163 holds spec 126's three entries in that place, so the plus of the Content heading, the Create row, the top bar's arrow and the tree row show them alike. Wave CR5 does that, after OF2.
- **What stays.** Presentation mode of a page (PAG-114, OTH-018) stays as it is, in the page's More menu.

### Smart link (ORG-087, ORG-088, EDT-067)

**What it means in Kenwerk.** An item of the tree that stands for an address and opens *inside* Kenwerk as a card, where a Link entry (ORG-072) only sends the reader to the address.

- **The card.** Opening a smart link shows a page-like view: its title in the header, then one card with the title, description, picture and site name of the address, and **Open** as the primary button, which opens the address in a new tab. For an address of this instance it is the page card of EDT-066, shown only to readers who may see that page (EDT-059). For an address of the connected Nextcloud it is the Nextcloud card of [127.4](04-nextcloud.md), with the reader's own account. For any other address it is the card of the preview gateway below, for a domain an administrator allowed; otherwise only the address and Open.
- **The preview gateway (EDT-067).** The server never fetches an outside address unless an administrator allowed its domain (Administration, Security, Outgoing calls, a second list "Link previews", default empty). Fetching goes through the outward client: https on 443, no redirects, public addresses only, 10 seconds, at most 512 KiB of HTML read, of which only the `<title>`, the description and the Open Graph title, description, site name and image are kept, as plain text of at most 300 characters each (`golang.org/x/net/html`, which is already a dependency, parses it). The picture is fetched only from the same allowed domain, at most 1 MiB, accepted only as PNG, JPEG or GIF by its first bytes, decoded, scaled to at most 640 pixels and stored again as PNG through the standard library, which drops anything hidden in the file; it is served from Kenwerk's own origin, since `img-src 'self'` stays (`internal/webui`). A result is kept 24 hours in a table of its own and fetched again only after that, at most 30 fetches a minute for the instance. The reader's browser never contacts the other site.
- **Kind and conversion (ORG-088).** Stored as `pages.kind = link` with a new column `link_display` (`open` or `card`), not as a new kind, so a Link entry and a smart link turn into each other in the row's menu and every rule for link entries (published at once, `SafeHref`, restrictions inherited from the parent) holds for both. Creating one asks for the address and an optional title; without a title it takes the preview's title, else the host.
- **Permissions.** As a page: `page.create` to make one, the space's and the parent's restrictions to see one.
- **API and MCP.** `POST /api/v1/pages` with `kind: link` and `display: card`; `GET /api/v1/pages/{id}/preview` gives the card; the gateway's list of domains has `GET/PUT /api/v1/admin/link-preview-domains` (system administrator; changing it needs a session). MCP: `create_page` with `kind: smart_link`, which the server maps to the above.

### Folder

Exists as a kind (`kind: folder`, OTH-024), reachable through the API and through "Turn into folder", but no menu offers it. The entry opens a small `Dialog` with the name and Create, and `POST /api/v1/pages` with `kind: folder`. MCP: the new `kind` of `create_page`.

### Link

Exists: `NewLinkDialog` and `kind: link` (ORG-072). The entry opens it as today, now with `display: open`.

## Permissions and audit

| Entry | Permission | Audit and outbox |
|---|---|---|
| Write with {name} | `page.create`, the AI group rule, the space's AI switch | `ai.request` (audit only); then `page.created` as usual |
| Connect an AI (no AI yet) | system administrator | none; it only opens the administration |
| Start from template | `page.create` and the template's use rule (TPL-501) | as today (`template.used`, `page.created`) |
| Live document | `page.create`; converting needs `page.edit` | `page.created`, `page.kind_changed`; each automatic version the audit event `page.published` with `automatic: true` and no outbox event; one `page.live_digest` outbox event per hour of change |
| Page, Folder, Link, Smart link | `page.create` | `page.created` |
| Database | `database.create` (ADR-038) | `page.created` |
| Whiteboard | `page.create` (decided by its own study) | its study |
| Slides, Document, Spreadsheet | as spec 126 decides | as spec 126 decides |
| AI section | system administrator, session only (ADR-052) | `settings.changed` with what changed (spec 090), never the key |
| Link-preview domains | system administrator, session only | `settings.changed` |

The access rule does not change: every entry creates a row of `pages` through `pages.Service.Create`, which already checks the kind's permission in the module. No new permission is added (D7).

## Load budget

| Part | Budget | Why it holds 4x |
|---|---|---|
| Opening the menu | no request: the kinds, capabilities and permissions are already in the page's state; the AI flag joins `GET /api/v1/me` capabilities, read from cached settings | nothing grows with use |
| Write with {name} | the same for all three adapters: per request at most 3 statements for the limits and the acceptance, 2 per chosen page (at most 10), then the page creation as today; one outward call of at most 120 seconds; at most 4 at once per instance by default | the cap on requests at once protects the API from slow answers; the daily limit bounds the worst day at 50 per person |
| Live document, automatic versions | one publish per live document at most every 2 minutes; the periodic task claims due pages with one indexed query every 30 seconds | 200 live documents edited at once cost at most 1.7 publishes a second, each with one search reindex; rules, webhooks, feed and notifications see at most 200 digest events an hour instead of one per version; thinning keeps the version table bounded (past the first week, at most one automatic version per day and, past 90 days, one per week per document); wave CR3 measures a publish with its reindex on the PF dump and proves the task stays under a quarter of what a node does |
| Smart link card | one batched read of at most 2 statements for any number of cards on a screen; fetching only after 24 hours, at most 30 a minute | readers never cause a fetch beyond the cache; the fetch rate is fixed per instance |
