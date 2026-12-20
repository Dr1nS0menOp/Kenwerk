# 127: The create menu, the slash menu, templates of rules, and Nextcloud

Status: draft (study CR, 2026-12-20), answered by the product owner on 2026-12-20 (see "Answers of the product owner"). Wave CR1 is built (2026-12-20, decisions D29 to D34); nothing else is.
Phase: every wave before 1.0, in the build order of "Waves" (the product owner, 2026-12-20; `docs/blueprint/08-roadmap/05-waves-to-1-0.md`, section 5.11)
Lines: SPC-111, SPC-112, SPC-115, SPC-117, NAV-019, EDT-067, EDT-200, EDT-219 (both left to the roadmap's wave ED1), BLK-068, BLK-076 (left to BK1), ORG-072, OTH-001 to OTH-007, OTH-018, PLT-042, PLT-087, PLT-121 to PLT-124, PLT-153 to PLT-156, and the new lines SPC-163 to SPC-165, EDT-240 to EDT-246, BLK-091, BLK-092, ORG-087, ORG-088, OTH-053 to OTH-055 and PLT-185 to PLT-206 (blueprint 03). The office entries are spec 126's lines OTH-044 to OTH-049.
Decision record: ADR-061 (provisional: spec 126 on the branch `study-office`, written the same day, takes ADR-060; whichever lands second renumbers if needed)

The study is split into four parts, one per request:

1. [The create menu](127-create-slash-templates-nextcloud/01-create-menu.md)
2. [The slash menu](127-create-slash-templates-nextcloud/02-slash-commands.md)
3. [Templates of rules](127-create-slash-templates-nextcloud/03-automation-templates.md)
4. [Nextcloud](127-create-slash-templates-nextcloud/04-nextcloud.md)

This file holds what binds them: the findings, the decisions, the product owner's answers, the waves, the load budget, the acceptance criteria and the sources.

Request B (the slash menu) was withdrawn by the product owner on 2026-12-20. Part 2 stays as the record of what was studied; of it, only what Nextcloud and smart links need is planned (wave SL3, reduced). Its other new lines are marked *later*.

## Problem

On 2026-12-20 the product owner made four requests, with two pictures of another wiki as examples:

- **A.** The plus of the sidebar should offer Write with {AI}, Start from template, Live doc, Page, Whiteboard, Database, Slides, Smart link, Folder and Link. Write with {AI} uses the AI that an administrator connected, and shows its name. Slides opens the office add-on of spec 126.
- **B.** The slash menu of a page should offer what the other wiki's does.
- **C.** Kenwerk's automation should have a gallery of rule templates, grouped and searchable, made from its own triggers, conditions and actions.
- **D.** Kenwerk should connect to an existing Nextcloud: pick and attach files, show link previews, embed, and share, with permissions that deny by default.

This spec is the study that answers them. It reads what exists, says what each request means in Kenwerk, adds the blueprint lines that were missing, and cuts the work into waves. It writes no code. The pictures were looked at for what the screens offer and how they are grouped; they are not in the repository, and no text, icon or layout of them is copied (ADR-045's conditions, `docs/blueprint/02`).

## What the study found

1. **Kenwerk cannot call an AI today.** The Assistants section of the administration manages outside apps that connect *into* Kenwerk over MCP; Kenwerk is their server and has no provider, address, model or key of its own. Write with {AI} needs an AI connection first: PLT-042, which blueprint 03 placed in phase 6. Part 1 designs it (PLT-185 to PLT-189), and question 1 asks the product owner to confirm that this is what was meant.
2. **The create menu's order was already decided** by the screens study (SPC-112). The request adds Write with {AI}, Start from template, Slides and Smart link, and moves Folder and Link. ADR-061 records the new order (SPC-163). The design standard's README describes the old menu, so its sentences change with CR1; the arrangement changes, the look does not.
3. **Four of the ten entries exist** (Start from template, Page, Database, Link), **one exists without a menu** (Folder), and **five do not exist** (Write with {AI}, Live doc, Whiteboard, Slides, Smart link). Live doc and Smart link are defined here; Whiteboard needs a study of its own and a decision on a dependency; Slides waits for spec 126.
4. **The slash menu is not small.** It holds 85 entries, and nearly every built-in element and macro of the other wiki's documentation has one. The felt gap is mostly **findability**: the familiar word (*action*, *expand*, *include page*, *task report*, *recently updated*, *user list*) finds nothing, because matching treats the query as one piece of text. The real gaps are outside content (link cards, embeds, files from Nextcloud), an image gallery, a person's picture, one column, tabs, a new page with a link, and entries for the new kinds; a file shown whole in the page is already planned in the roadmap's wave BK2.
5. **A gallery of rule templates exists** (wave AU3) with 11 templates in two sections. It is hidden behind the experimental parts *automation* and *rule_cards*, which start off. Its catalogue lives in the browser, so the API and MCP cannot use it. Part 3 grows it to 39 templates in six sections, moves it to the server, and makes the test run the first step after saving.
6. **Nextcloud's OAuth has no scopes** and rotates its refresh token on every use. A per-person connection is still the only model that keeps deny by default; the lack of scopes is said plainly, and refreshing is done under a short lease so two nodes never spend one refresh token. Because a Nextcloud token reaches files that Kenwerk's permissions do not govern, no existing API scope opens it: browsing, searching, cards and copying are for a signed-in session only. Cards in pages are fetched with each **reader's** own Nextcloud account, never the writer's, so no card shows anyone a file Nextcloud would not show them.
7. **One piece serves three features:** a safe way to fetch a preview of an outside address (EDT-067), needed by Smart link, link cards and, partly, Nextcloud. It is built once (wave CR2), off by default, with an administrator's list of domains.
8. **A Nextcloud or a local AI model on the organisation's own network** cannot be reached today without opening private addresses for the whole instance. A per-host exception, set by a system administrator for one connection, is designed once for both.

## Decisions

Decided on the product owner's behalf on 2026-12-20, and open to being overruled. ADR-061 records them.

**The create menu (part 1)**

- **D1. The order of the request is kept,** split by two lines into three groups: the two helpers (Write with {name}, Start from template), the kinds (Live document, Page, Whiteboard, Database, Slides, Smart link), and structure (Folder, Link). It replaces the list of SPC-112 (SPC-163).
- **D2. Each entry stays one line of an icon and a name,** as SPC-112 says; an entry the person may not use, or whose part does not exist or is off, is absent (NAV-004), with the one exception of D19. Nothing in the design standard or `tokens.css` changes; new kinds get new icons in `icons.tsx`.
- **D3. One catalogue feeds every create menu.** The arrow of the top bar's Create offers the same list plus Blog post and New space (SPC-164). The plus on a row of the tree still makes a page at once, with no arrow beside it (the product owner, question 14: the look stays the same). The Create row under the tree (SPC-111) and the kinds switches (SPC-115, SPC-117) stay in the roadmap's wave TE1, which uses this catalogue.
- **D4. One AI connection is active at a time,** in a new section AI model of the Security group, after Assistants. It speaks one of three families: any OpenAI-compatible provider (which covers local models), Anthropic's Claude Messages API natively, or Google's Gemini API natively (the product owner, question 1). The server holds one provider interface with three adapters. Its display name, given by the administrator, is the `{name}` of the menu.
- **D5. Write with {name} is reachable through the API but has no MCP tool:** an assistant has a model of its own. `call_api` still reaches the route, under the same limits.
- **D6. MCP's `create_page` gains an optional `kind`** (page, live, folder, link, smart link, and database while that part is on), so every kind of the menu is reachable through MCP.
- **D7. No new permission.** Every entry creates a row of `pages` through `pages.Service.Create`, which checks the kind's permission in the module.
- **D8. A live document publishes itself:** an automatic version two minutes after the last change and at the latest every fifteen minutes while writing goes on. Readers see the latest automatic version; they do not join the collaboration service. It needs that service, and a space under document control has none.
- **D9. A smart link is a link entry that opens as a card inside Kenwerk,** stored as `kind: link` with `link_display: card`, so a link entry and a smart link turn into each other.
- **D14. The whiteboard gets a study of its own,** with Excalidraw (MIT) as its engine, which the product owner allowed on 2026-12-20 (question 4). Until its waves land, its entry is absent. *Superseded on 2026-12-20 by spec 128 D35: the product owner chose draw.io as the only engine.*
- **D15. Slides follows spec 126's contract:** items of kind `office`, shown while the server reports the capability `office_documents`, with spec 126's Document and Spreadsheet entries after Slides. This spec only puts them in the shared catalogue (CR5, after spec 126's wave OF2).
- **D19. With no AI connected, system administrators still see the entry, as "Connect an AI",** which opens the AI model section of the administration; everyone else does not see it (the product owner, question 2).
- **D22. The preview gateway fetches nothing by default.** An administrator allows domains; a fetch is https, without redirects, read up to 512 KiB, kept 24 hours, at most 30 a minute for the instance; pictures are re-encoded and served from Kenwerk.

**The slash menu (part 2), withdrawn except for what SL3 keeps**

- **D10. When a block that closes a gap lands, the Confluence importer maps the matching macro to it** in the same wave (gallery, the widget and frame macros for allowed domains, the office and PDF viewers).
- **D18. Matching is our own word-wise code** (EDT-240, EDT-241): kept as the study's finding, now *later*, since request B was withdrawn.
- **D23. A link card is a new node,** `linkCard`, built because pasted Nextcloud addresses (NC3) need it; the embed node, the image gallery and Write with {name} in the slash menu are *later*. A person's picture (BLK-076, BK1), tabs, one column and a new page with a link (ED1), block templates (BT1) and database entries (DB1) are already in roadmap waves and stay there. A file shown whole in the page is already planned as BLK-066 and BLK-067 in the roadmap's wave BK2, and is not planned again here.

**Templates (part 3)**

- **D16. 39 templates in six sections,** the 11 of today kept unchanged (one moves to Care and safety). The third AI template of PLT-087 waits for a step that offers rather than acts.
- **D17. The catalogue moves to the server** (`internal/automation/templates.go`), listed by `GET /api/v1/rule-templates` and used by `POST …/rules` with `from_template` and `choices`; MCP reaches it through `call_api`, with no tool of its own.
- **D20. After saving a rule from a template, the screen opens on Runs with the test run offered first.** The rule is saved switched off; dangerous steps still need the holder's fresh test (PLT-178).
- **D28. The experimental parts *automation* and *rule_cards* start on** for a new installation, so the gallery is seen (the product owner, question 7). Wave AT1 changes their defaults; an instance where an administrator turned them off keeps its choice.

**Nextcloud (part 4)**

- **D11. OAuth 2.0 with one connection per person.** A technical account for the instance is ruled out; app passwords through Login Flow v2 are a later fallback.
- **D12. Link by default, copy on request.** A link is a `toolFile` node that holds the connection, the file id, the inserted name and a kind; a copy becomes an ordinary attachment through the scanner and the limits.
- **D13. No frame of Nextcloud's own viewer** in a page; a writer who wants a file shown whole copies it in.
- **D21. Share links are off until an administrator allows them,** read-only, with an end date (30 days by default) and an optional or required password; only public links, never Nextcloud people or groups.
- **D24. One Nextcloud connection per instance** in these waves, in a new Connections section of the administration's Instance group; several with one primary stays later (PLT-155).
- **D25. A private address only for one named host,** by a switch a system administrator sets on the connection, still https and without redirects; shared with the AI connection.

**The plan**

- **D26. Every wave of this spec comes before 1.0,** in the build order of "Waves" (the product owner, question 12: all 1.0 work comes first, and the only after-1.0 work is what was already named, OpenTelemetry).
- **D27. Each wave keeps the look.** The product owner said on 2026-12-20 that the current look is right. Every new screen is built from the components of the design standard; each wave adds pictures of its own new states and shows them before landing; no wave changes a token or a rule. Where the UI series of spec 123 (ADR-059) has replaced a component by then, the wave uses the replacement.

**Decided while building CR1** (on the product owner's behalf on 2026-12-20, open to being overruled)

- **D29. Start from template shows with `page.create`,** as the top bar's entry always did; part 1's "and at least one template is offered" is not checked in the browser, because opening the menu costs no request (load budget) and a space with no template shows the gallery's own empty line.
- **D30. The names are the product owner's list:** Start from template, Page, Database, Folder, Link (SPC-163 calls the last one Link entry; it is the same entry). The dialogs keep their titles (New page, New database, Add a link), so no dialog picture moves.
- **D31. No new icon.** The sidebar's menu draws existing line drawings (template: the page with lines, Page, Database: the grid, Folder, Link). The top bar's arrow draws names alone, as before, from the same catalogue (`create-catalogue.ts`), so the two lists stay one list while each keeps its look.
- **D32. MCP's `create_page` takes `kind` page, folder, link or database, and `link` for an address.** The server publishes a folder, a link entry and a database as it creates them, so the tool sends no publish for them; `markdown` is needed for a page only, and an argument that does not go with the kind is refused before anything is sent. A database is refused by the server while its part is off. `live` and `smart_link` join with CR3 and CR2. `use_template` already had `parent_id`, and `list_templates` lists per space, so neither changes.
- **D33. A new folder asks for a name only,** is published at once, shows in the tree and is not opened (it has nothing to write).
- **D34. The top bar's Folder and Link go below the page being read,** as its Page and Database always did; the plus of the Content heading keeps its own place, as today.

## Answers of the product owner (2026-12-20)

1. **The AI connection: three families.** Any OpenAI-compatible provider (address, key, model); Anthropic's Claude Messages API, natively; and Google's Gemini API, natively. The menu shows the name the administrator gives the connection. Built as one provider interface with three adapters, each on a widely used, maintained SDK or on plain HTTP (part 1, "The provider interface"). **Open check for the product owner:** he asked for "the third most popular AI API, an independent one"; this spec reads that as the most used native API that is neither in the OpenAI format nor Anthropic's, which is Google's Gemini API. If another was meant, only the third adapter changes.
2. **With no AI connected, administrators see the entry** with a hint to connect an AI (D19).
3. Readers of a live document see the latest automatic version, as recommended.
4. **Excalidraw is allowed** as the whiteboard's engine; the WB study stays. *Superseded on 2026-12-20: after the study's comparison the product owner chose draw.io only (spec 128 D35).*
5. Spec 126's three office entries are kept, Slides first, with their second line, as recommended.
6. The difference between a Link entry and a smart link stays as recommended.
7. **The experimental parts *automation* and *rule_cards* start on** (D28).
8. The six sections and 39 templates stand.
9. Asking Nextcloud's administrator to register Kenwerk is acceptable.
10. A Nextcloud with the organisation's own authority: the operator adds it to the system's trust store.
11. Share links: off by default, read-only, at most 30 days unless the administrator allows longer.
12. **Every wave before 1.0,** in the build order of "Waves".
13. Nextcloud stays for a signed-in session only; no `tools:nextcloud` scope.
14. **No arrow on the rows of the tree;** the look stays the same.
15. **Request B, the slash menu, is withdrawn.** SL1 is dropped; SL2 is dropped; SL3 keeps only the link card and the choice on paste, which NC3 needs.

The questions as they were put, with the recommendations the answers refer to:

1. **Write with {AI}: which AI is meant?** Kenwerk's Assistants section holds outside apps that use Kenwerk; Kenwerk cannot ask them to write. Recommended: a new AI connection that Kenwerk calls (an OpenAI-compatible or Anthropic address, a model, a key and a display name), PLT-042 brought forward from phase 6. If you meant an assistant app, the only form possible is "open your assistant with this page", which writes nothing in Kenwerk.
2. **When no AI is connected, should administrators see the entry?** Recommended: no, nobody sees it (NAV-004); the administration explains it. The alternative shows administrators an entry that leads to the setup.
3. **Live documents: should readers see the writing as it happens?** Recommended: no, readers see the latest automatic version, at most about two minutes old, so the collaboration service keeps serving writers only. A live view for readers is a later choice.
4. **Whiteboard: may Kenwerk add Excalidraw (MIT) as a dependency?** Recommended: yes, in a study of its own (WB). Without it, the fallback is a free board in the diagram service, which two people cannot edit at once.
5. **Slides: spec 126 offers Slides, Document and Spreadsheet, each with a muted second line; your list names only Slides.** Recommended: keep spec 126's three entries, Slides first, and accept their second line as the one exception to "an icon and a name"; spec 126 decides everything else about them.
6. **Smart link and Link: is the difference right?** Recommended: a Link entry sends the reader to the address; a smart link opens inside Kenwerk as a card with title, description and picture, fetched only for domains an administrator allowed.
7. **Should automation and rules as cards start on?** The gallery is invisible while the experimental parts *automation* and *rule_cards* are off, and both start off (ADR-043). Recommended: keep them off by default until AU12 has landed, and say so on the Organising screen.
8. **Templates: are the six sections and the 39 templates right?** Recommended: yes, with the dangerous ones marked in words on their cards.
9. **Nextcloud: is asking Nextcloud's administrator to register Kenwerk acceptable?** Recommended: yes, it is one form there. If not, app passwords (Login Flow v2) are the fallback, at the cost of credentials without an end date.
10. **Nextcloud on the internal network with the organisation's own certificate authority:** recommended: the operator adds the authority to the system's trust store; Kenwerk adds no per-connection trust.
11. **Nextcloud share links:** recommended: off by default, read-only, ending after at most 30 days unless the administrator allows longer.
12. **Before or after 1.0?** Recommended: CR1, SL1 and AT1 before 1.0, everything else after it. If you want the AI, Nextcloud or live documents in 1.0, say which; each is an experimental part that starts off, so none can hold 1.0 back.
13. **Nextcloud through personal tokens?** Browsing, searching, cards and copying are for a signed-in session only, because a token made for Kenwerk's content was never meant to reach a person's Nextcloud. Recommended: keep it so; if scripts need it, add a scope `tools:nextcloud` that a person must tick on a new token and that assistants are never offered.
14. **A second arrow on every row of the tree?** The plus on a row makes a page at once. An arrow beside it could open the whole create menu for "below this row", but adds a control to every row. Recommended: no arrow; the Content heading's menu and the top bar's Create cover the other kinds, and the item can be moved afterwards.
15. **The slash menu: which words did you type and miss?** The measurement found familiar words that find nothing (*action*, *expand*, *include page*, *task report*, *recently updated*, *user list*). If you missed others, name them, and SL1 adds them as keywords.

## Waves

Sizes as blueprint 08, 5.3: S about 3 to 4 hours, M about 6, L about 9. Each wave checks its lines against the code first, writes its tests first, and ends with `make check` green, its routes in `docs/api/routes.txt` with their scope, its mutation lines, and its pictures seen by the product owner. **Sonnet builds every wave unless it says Opus.** An Opus review covers the named functions, their tests and mutation lines only (the split rule: a mostly Sonnet wave with a small security part is built by Sonnet and that part reviewed by Opus).

The product owner decided on 2026-12-20 that every wave comes before 1.0. The table is the build order. A wave starts when what it depends on has landed; a later wave whose dependencies are met may run beside an earlier one.

| # | Wave | What | Lines | Size | Depends on | Model |
|---|---|---|---|---|---|---|
| 1 | **CR1** | The create menu with today's kinds: one catalogue, the order and lines, the Folder entry, the top bar's same list, "Connect an AI" for administrators once CR4 exists, the design standard's README sentences on the menu; `kind` for MCP's `create_page`. The Create row (SPC-111) and the kinds switches (SPC-115, SPC-117) stay in the roadmap's TE1, which uses this catalogue | SPC-163, SPC-164 | M | none | Sonnet. No Opus review: every kind goes through `pages.Service.Create`, no rule changes |
| 2 | **AT1** | Templates on the server: the catalogue, `GET /rule-templates`, creating from a template with choices, the 21 new templates that need nothing new, six sections, word search, the tool filter, the dangerous mark, the test run first; *automation* and *rule_cards* on by default (D28) | PLT-190 to PLT-194 | L | none | Sonnet. Opus review of building a definition from `from_template` and `choices`: a choice can fill only a field the template marks, never a step, a trigger, an account or a scope |
| 3 | **NC1** | The Nextcloud connection: the Connections section, accounts, OAuth, sealed tokens, refresh under a lease, the callback with its flow cookie, Connected tools, the per-host exception | PLT-153, PLT-154, PLT-156, PLT-196 to PLT-198 | L | none | **Opus, the whole wave**: OAuth, secrets, tokens across nodes, and the outward exception |
| 4 | **CR2** | Smart links and the preview gateway: the domain list, fetching, parsing, pictures re-encoded, the cache, the card view; the Smart link switch once TE1's switches exist | EDT-067 (gateway), ORG-087, ORG-088, SPC-165 | L | CR1 | **Opus, the whole wave**: outside addresses, untrusted HTML and pictures, a new column and table |
| 5 | **CR3** | Live documents: the kind, automatic versions without outbox events, the hourly digest, thinning, the reader's view, the conversion, the hourly notice to watchers | OTH-001 to OTH-005, OTH-053 to OTH-055 | L | CR1 | Sonnet. Opus review of the periodic publish task (claimed once across nodes, run as the last writer with that writer's rights, never in a controlled space), of thinning (never a version a person made or a comment names) and the expand migration |
| 6 | **CR4** | The AI connection with the provider interface and the OpenAI-compatible adapter, Write with {name} in the create menu, "Connect an AI" for administrators; the per-host exception if NC1 has not built it | PLT-042, PLT-185 to PLT-189 | L | CR1 | **Opus, the whole wave**: content leaves the instance, a sealed key, streaming, limits, and the outward exception |
| 7 | **CR4b** | The Anthropic Messages and Gemini adapters behind the same interface, with the same tests | PLT-185 (the other two families) | M | CR4 | Sonnet. Opus review of each adapter's handling of the key, the stream's size cap and its error mapping |
| 8 | **AT2** | What five templates need: triggers `page.review_due` and `attachment.scan_rejected`, the recipient `person`, the value `run.date`, the target space of `space.created` | PLT-195 | M | AT1 | Sonnet. Opus review of the recipient `person` and of `attachment.scan_rejected`: nobody is told about a page or file the rule's account may not see, and no name leaks through a value |
| 9 | **AT3** | The two AI templates and their steps | PLT-087 (two of three) | M | AT1, CR4 | Sonnet. Opus review of the AI steps: they read only what the rule's account may read, and count against the AI limits |
| 10 | **NC2** | Picking, linking and copying; the `toolFile` node; the From Nextcloud entry; cards per reader; failure states; every Nextcloud read session only | PLT-199 to PLT-201, PLT-204, EDT-245 (From Nextcloud) | L | NC1, SG5 | Sonnet. Opus review of the gate for `toolFile`, of the cards route (the reader's own token, the cache per reader, session only), and of the streaming copy with its cap |
| 11 | **SL3** | The link card node and the choice on paste, kept from the withdrawn slash request because NC3 needs them; no embed | EDT-067 (cards), EDT-245 (Link card), EDT-246, BLK-092 | M | CR2, SG5 | **Opus, the whole wave**: a new node in the document format |
| 12 | **NC3** | Pasted Nextcloud addresses as cards, and share links | PLT-202, PLT-203 | M | NC2, SL3 | Sonnet. Opus review of making and ending a share (the writer's token, session only, the address sealed and shown only to signed-in readers of the page, nothing stored of the password) |
| 13 | **CR5** | Spec 126's Slides, Document and Spreadsheet entries in the shared catalogue | SPC-163 (office entries) | S | spec 126's OF2 | Sonnet. No Opus review |
| 14 | **WB** | A study of whiteboards, then its waves, before 1.0 as well. Done on 2026-12-20: spec 128 plans WB0 to WB5, in draw.io | OTH-006, OTH-007, OTH-009, OTH-025 to OTH-027 | study | none | Opus for the study |

13 build waves, about 94 hours: CR5 is S (4), CR1, CR4b, AT2, AT3, SL3 and NC3 are M (36), AT1, NC1, CR2, CR3, CR4 and NC2 are L (54). The whiteboard's waves come from its study.

Dropped with request B: SL1 (word-wise matching, familiar names, the menu announced to screen readers, chart outside a table: EDT-240 to EDT-243) and SL2 (the image gallery, BLK-091). Also *later*: the embed (BLK-068) and Write with {name} at the cursor in the slash menu (EDT-244). Neither CR2 nor the Nextcloud waves need them. NC2 and SL3 add nodes, so like the roadmap's other format waves (ED1, BK1, BK2, DB1) they wait for SG5 and build one at a time. Whichever of CR4 and NC1 comes first builds the outward exception, under Opus.
## Load budget

Each part states its own budget (part 1 to part 4, section "Load budget"). In short:

| Feature | Database work per use | Outward calls | Why it holds at 4x |
|---|---|---|---|
| Create menu | none (state already loaded) | none | nothing grows with use |
| Write with {name} | about 3 statements plus 2 per chosen page, then a page creation | 1, at most 120 s, at most 4 at once per instance | the cap on calls at once and the daily limit per person bound it |
| Live documents | one publish and one search reindex per document at most every 2 minutes; one indexed claim every 30 s; no outbox event per version, one digest per hour; a nightly thinning task | none | 200 documents written at once cost at most 1.7 publishes a second, while rules, webhooks and the feed see at most 200 events an hour; thinning bounds the version table; CR3 proves it stays under a quarter of a node's capacity on the PF dump |
| Smart links and link cards | 1 batched read of at most 2 statements per screen | only after 24 hours per address, at most 30 a minute | readers never cause fetches beyond the cache |
| Templates | none for the gallery; creating as a rule today; one daily query for `page.review_due` | none | no work per page view |
| Nextcloud | 1 statement per browse or card request, 2 more once an hour for a refresh | 1 per folder, 1 per 20 cards on a cache miss | the database barely sees it; a limit per connection protects Nextcloud |

A main screen whose budget changes (the page view with cards) gets its number in `internal/app/query_budget_test.go` in its wave, with the reason.

## Acceptance criteria

- [x] **CR1** (built; Smart link and Connect an AI join with CR2 and CR4): in a space, the plus of the Content heading opens a menu with Start from template, Page, Database (while on), Smart link once CR2 has landed, Folder and Link, in the order of SPC-163, with the lines between the groups; an entry the person may not use is absent; the top bar's arrow shows the same list plus Blog post and New space; MCP's `create_page` makes a folder and a link entry; axe finds nothing with the menu open.
- [ ] **AT1:** `GET /api/v1/rule-templates` lists the 32 templates that need nothing new, without the instance-only ones in a space, and the screen shows the same list; every template's definition passes the server's check once its choices are filled; `POST …/rules` with `from_template` and `choices` saves the rule switched off and refuses a choice for a field the template does not mark; a dangerous template's card says Dangerous; after Save the screen opens on Runs with Test this rule in focus.
- [ ] **AT2:** each new trigger starts a rule only for a page or file the rule's account may see; the recipient `person` reaches the person of a group trigger; `run.date` fills in the day of the run.
- [ ] **CR2:** with no domain allowed, no outside address is ever fetched; with a domain allowed, a smart link shows title, description and a picture served from Kenwerk; a redirect, a private address, a body over 512 KiB, a picture that is not PNG, JPEG or GIF, and a 31st fetch in a minute are each refused without breaking the card.
- [ ] **SL3:** a link card for an allowed domain shows the gateway's card; for a domain that is not allowed it is a plain link; pasting a lone allowed address offers Link and Card, reached with Alt F10, and Undo returns to the link; the content security policy does not change.
- [ ] **CR3:** a live document gets a version two minutes after the last change and never two for the same text; a reader sees it without joining the collaboration service; watchers get at most one notice an hour; an automatic version starts no rule, webhook or feed entry, and the hourly digest does; thinning keeps one automatic version a day past a week and never removes one a person made; turning it into a page and back keeps its history; the entry is absent without the collaboration service and in a controlled space.
- [ ] **CR4 and CR4b:** with no AI connected, only system administrators see the entry, as "Connect an AI", and it opens the AI model section; with one connected, its display name is the entry's name; nothing is sent before the person accepted the notice; a page the person may not read can never be chosen or sent; the result is an unpublished page that passed the document gate; the audit event holds counts and ids, never text; the daily limit and the calls at once hold; each of the three adapters passes the same tests against a recorded answer of its provider, streams, stops on Stop, and maps a refused key, a limit and a timeout to the same words.
- [ ] **NC1:** linking starts only from the person's own session; the callback admits a return only with an unused, unexpired state that matches its Lax flow cookie, and refuses a replayed or foreign one; tokens are sealed and never returned by any route; two nodes refreshing at once spend the refresh token once, and no row lock is held across the call to Nextcloud; unlinking and leaving delete the tokens; a private address is reached only for the one host marked internal.
- [ ] **NC2:** a personal token or an assistant's token gets no Nextcloud read; a reader without a linked account, or without the right in Nextcloud, sees only the inserted name; a card's details are always fetched with the reader's token; copying a file runs the scanner and the limits; a file larger than the limit is refused before download.
- [ ] **NC3:** a share link is read-only with an end date, made with the writer's token from a session only, refused while share links are off; its address is stored sealed, shown to signed-in readers of the page and never on a public site or a shared page; the password is never stored.
- [ ] **CR5:** spec 126's three office entries show in every create menu, in the place of SPC-163, only while the server reports `office_documents`.
- [ ] Every new route is in `docs/api/routes.txt` with its scope, and each wave's mutation lines are in `scripts/mutation-check.sh`.

## How the product owner tests it

**Create menu (after CR1, CR2 and CR3):** open a space, press the plus beside Content. See Start from template, a line, Live document, Page, Database, Smart link, a line, Folder and Link. Make a folder; make a smart link to an allowed site and see its card; make a live document, type, wait two minutes, and open it in another browser as a reader: the text is there without publishing.

**Write with {name} (after CR4 and CR4b):** as an administrator, see *Connect an AI* in the create menu and follow it. In the administration, Security, AI model, choose one of the three kinds, connect a model and call it, for example, *Helper*; switch it on. The plus now starts with *Write with Helper*. Ask for a short project plan based on one page; the result opens as an unpublished page with the note under the byline. Switch the AI off: the entry is gone for everyone but administrators, who see *Connect an AI* again. Repeat with each of the three kinds.

**Templates (after AT1):** on a new installation, Automation and Rules as a chain of cards are already on. Open Automation, Templates: six sections, a search and three filters. Search *archive*: the archive templates show. Open *archive every page labelled archive*: it opens as a draft; Save; the Runs tab offers Test this rule; run it and switch the rule on.

**Nextcloud (after NC1 to NC3):** in Nextcloud, register Kenwerk as an OAuth client with the address the form shows. In Kenwerk's administration, Connections, add it and press Check. Under Your account, Connected tools, link your account. In a page, choose From Nextcloud, pick a file and Link it: the card shows its size and date. Open the page as a colleague without a Nextcloud account: only the name shows. Allow share links, make one from the card, and open the page again as that colleague: Open with the share link works until its end date.

## Provenance

Own design, in our own words, from:

- The product owner's requests of 2026-12-20, and two pictures of another wiki's screens (a create menu and a gallery of automation templates), looked at for what is offered and how it is grouped. They are not in the repository, and nothing of their text, icons or layout is copied (ADR-045). The grouping of the template gallery into sections, and several template ideas, follow what the gallery picture offers, under those conditions; each template is built from Kenwerk's own parts and named in our own words.
- The code on `main` at `eb260173`: `web/src/components/space-block.tsx`, `tree.tsx`, `create.tsx`, `app.tsx`, `create-permission.ts`, `components/editor/` (`insert.tsx`, `insert-catalogue.ts`, `slash-menu.tsx`, `insert-dialog.tsx`, `extensions.ts`, `dynamic/kinds.ts`), `web/src/locales/en.json`, `web/src/views/rule-definition.ts`, `views/automation/templates-model.ts`, `internal/automation` (`definition.go`, `foreach.go`, `dangerous.go`, `actions.go`, `values.go`), `internal/document`, `internal/pages`, `internal/assistants`, `internal/mcp`, `internal/outward`, `internal/keys`, `internal/connections`, `internal/collab`, `internal/exchange` (the Confluence importer), `internal/webui`; specs 019, 067, 074, 078, 082, 087, 092, 096, 101, 105, 106, 111, 115, 116, 119, 121 and 123; blueprint 03 chapters 2, 4, 5, 6, 8, 10, 12 and 13, blueprint 04 (ARC-092), blueprint 08 and the design standard.
- A measurement of the slash menu's matching on `en.json` at `eb260173` with a small script outside the repository, listing which familiar words find which entries.
- Public help pages of the other wiki, read on 2026-12-20 for behaviour only, through a tool that returns a summary: `https://support.atlassian.com/confluence-cloud/docs/what-are-macros/` (the names of the built-in macros; the page names most without describing them, so most rows of the macro table in part 2 rest on the name only), `https://support.atlassian.com/confluence-cloud/docs/insert-elements-into-a-page` (the basic elements and their slash commands), `https://community.developer.atlassian.com/t/rfc-140-updating-categories-in-the-editors-element-browser/101855/1.md` (proposed categories of the insert browser), and search results that summarised the help pages on live documents (`https://support.atlassian.com/confluence-cloud/docs/create-and-collaborate-in-real-time-with-live-docs/`), on smart links in the content tree (`https://support.atlassian.com/confluence-cloud/docs/get-started-with-smart-link-embeds/`), on the widget connector (`https://confluence.atlassian.com/doc/widget-connector-macro-171180449.html`) and on the view-file macros (`https://confluence.atlassian.com/conf80/view-file-macro-1188408084.html`). Two pages could not be read (a 404 for an overview of smart links and one of live documents, and an old version of the gallery macro's page that held another macro).
- Nextcloud's public documentation, read on 2026-12-20 for its interfaces only, through a tool that returns a summary: `https://docs.nextcloud.com/server/latest/admin_manual/configuration_server/oauth2.html`, `https://docs.nextcloud.com/server/latest/developer_manual/client_apis/WebDAV/basic.html`, `https://docs.nextcloud.com/server/latest/developer_manual/digging_deeper/reference.html`, `https://docs.nextcloud.com/server/latest/developer_manual/client_apis/OCS/ocs-share-api.html` and `https://docs.nextcloud.com/server/latest/developer_manual/client_apis/LoginFlow/index.html`, and a web search whose results were community answers about a preview address, which is therefore marked unverified. No Nextcloud source code was read.
- General knowledge of OAuth 2.0 (RFC 6749), Open Graph, WAI-ARIA 1.2 (the combobox pattern) and WCAG 2.2, and the licences of Excalidraw (MIT) and tldraw (its own licence, not on Kenwerk's list).

No other product's source code, automation rules, templates or texts were used.
