# 127.2: The slash menu

Part of [spec 127](../127-create-slash-templates-nextcloud.md). Lines: EDT-015, EDT-018, EDT-067, EDT-184 to EDT-201, EDT-219 to EDT-221, BLK-068, BLK-069, BLK-075, BLK-076, OTH-025, OTH-029, FIL-026, BLK-066, BLK-067, and the new lines EDT-240 to EDT-246, BLK-091 and BLK-092.

**Withdrawn on 2026-12-20.** The product owner withdrew request B ("ignore what I said about /"). This part stays as the record of what was studied. Only the link card and the choice on paste are built, in a reduced wave SL3, because pasted Nextcloud addresses (NC3) need them; the From Nextcloud entry comes with NC2. Everything else here, SL1, SL2, the embed and Write with {name} at the cursor, is *later*, and its lines are marked so in blueprint 03.

## The request

The product owner asked on 2026-12-20 for a careful look at every command of a page's slash menu, because the other wiki offers many more than Kenwerk, and for the gap to be closed.

## The short answer

Kenwerk's slash menu already holds **85 entries** (81 everywhere, 80 when the diagram service is off, and 4 more inside a template), plus each person's saved blocks. Almost every built-in element and macro that the other wiki's public documentation names has a Kenwerk entry. What makes Kenwerk feel poorer is mainly this:

1. **The familiar word finds nothing.** The menu matches what is typed as one piece of text inside an entry's name, description and keywords. Typing the word people know from the other wiki often finds nothing although the block exists: *action* (task list), *expand* (collapsible section), *task report* (Tasks report), *include page* (Show page), *excerpt include* (Show excerpt), *recently updated* (Recent changes), *user list* (People list), *user profile* (Person card), *profile picture*, *livesearch* (Search box) and *contributors summary* (Contribution table) all find nothing. A measurement on `main` at `eb260173` (`web/src/locales/en.json`, the rule of `matchingItems` in `insert.tsx`) confirmed each. Short queries also match inside words: *ai* finds four unrelated entries, because "det**ai**ls" and "cont**ai**ns" hold it.
2. **Outside content is missing.** The category "Outside content" exists in the catalogue and is empty: no link card, no embedded video or document from another site, no file from another store.
3. **The new kinds have no entries yet.** Database, whiteboard and live document cannot be started or shown from the menu (OTH-025, OTH-029, BLK-075), and there is no entry that creates a new page and links it (EDT-200).
4. **A few real blocks are missing:** an image gallery, a person's picture, tabs and a single column; a file shown whole in the page is already planned (BLK-066, BLK-067, the roadmap's wave BK2).

So the plan is: make every existing block findable by the words people know (wave SL1, small), add outside content (with the preview gateway of [127.1](01-create-menu.md#smart-link-org-087-org-088-edt-067)), add the few missing blocks, and give the new kinds their entries when they exist.

## What exists today

Read on `main` at `eb260173`: `web/src/components/editor/insert.tsx` (`INSERT_ITEMS`, the template entries), `insert-catalogue.ts` (categories, order and shortcuts), `dynamic/kinds.ts` and `internal/document/dynamic.go` (39 dynamic kinds, the same on both sides), `slash-menu.tsx`, `insert-dialog.tsx`, `extensions.ts`, and `internal/document/document.go` (the allow-list of 44 node types).

### How the list is made

The slash menu and the insert dialog are fed by one list (EDT-184): the entries of `INSERT_ITEMS`, minus those whose helper is off (only the drawing, while the diagram service is off), plus the template entries inside a template, plus the person's saved blocks. The five most recently used entries come first (kept in the browser), then the fixed role order. Categories show only in the insert dialog; empty ones are hidden. "Outside content" and "Software work" are empty today.

### Every entry, by category

**Text and structure (38):** Text; Heading 1 to 6; Bullet list; Numbered list; Task list; Quote; Code block; Horizontal rule; Info, Note, Success, Warning and Error panel; Panel with an emoji; Collapsible section; Two, Three, Four and Five columns; Columns with a sidebar; Decision; Spotlight; Table; Status; Date; Emoji; Mention; Link; Anchor; and, inside a template, Field, Instruction text, Section shown when… and Value of the template.

**Content of the wiki (9):** Page facts; Child pages; Excerpt; Show excerpt; Synced block; Show page; Change history; Blog posts; Create from template; and each saved block.

**Media (5):** Image or file; File on this page; Import Word; Files here; Space files.

**Pictures and diagrams (2):** Chart (it follows the table at the cursor); Drawing (while the diagram service is on).

**Finding your way (16):** Contents; Section contents; Back to top; Search box; Link cards; Rotating cards; Page tree; Page index; Spaces; Breadcrumbs; Page list; Labels; Popular labels; Related labels; Recent labels; Help.

**Reports (15):** Recent changes; Activity; Popular pages; My favourites; My drafts; My tasks; Page report; Facts report; Decisions report; Tasks report; Contributors; Contribution table; Person card; People list; Timeline.

Shortcuts typed in the text: `#` to `######`, `-`, `1.`, `[ ]`, `>`, three backticks, `---`, `!!` (info panel), `<>` (decision), `//` (today's date), `:` (emoji), `@` (mention), and Ctrl K (link).

Six dynamic blocks are drawn in the browser (Contents, Section contents, Back to top, Search box, Create from template, Timeline); the other 33 ask `POST /api/v1/blocks/{kind}` once they come within 300 pixels of the screen, through `perm_visible_pages`, at most 500 rows.

### Node types reachable only another way

`inlineImage` (from the image tool), `hardBreak` (Shift Enter), `unknownBlock` (kept for unknown content only), `sheet` (only as the whole document of a database), `pageLink`, `pageCard` and `placeholderLink` (through the link dialog), `mention` (through `@`), and the table nodes (through the size dialog).

## Keyboard and screen readers today

- `/` opens the menu at the start of a line or after a space, never inside a code block; the typed slash shows in the accent colour and is never stored. Arrow keys move and wrap over the entries and the last row ("Find more in the insert dialog"); Enter and Tab choose; Escape closes. With no match the menu closes and the slash stays as text.
- The list is `role="listbox"` with `role="option"` rows and `aria-selected`; the text field points at the active row with `aria-activedescendant` and `aria-controls`.
- The text field does **not** say that a popup is open: it has no `aria-expanded`, `aria-haspopup` or `aria-autocomplete`. A screen reader user hears nothing when the menu opens and nothing about how many entries match.
- The insert dialog is a modal `<dialog>` with a search combobox, categories as vertical `Tabs`, and the entries as a `grid` that is one Tab stop and moves with the four arrows, Home and End (right-to-left aware).

## The gap

The other wiki's public documentation was read for behaviour only (see Provenance). Its basic elements and its built-in macros are listed below in our own words, each matched to Kenwerk. "Name only" means the documentation page that was read named the item without describing it, so the match rests on the name; the wave that builds it reads the item's own help page first.

### Basic elements

| What it is (own words) | Kenwerk | Gap |
|---|---|---|
| A task that can be assigned and dated | Task list (`[ ]`), with mention and date | Findability: *action* finds nothing (EDT-241) |
| Source code with highlighting | Code block | none |
| A date in the line | Date (`//`) | none |
| A marked decision | Decision (`<>`) | none |
| A dividing line | Horizontal rule | none (*divider* finds it) |
| An emoji | Emoji (`:`) | none; the instance's own emoji is EDT-128, later |
| A section a reader opens | Collapsible section | Findability: *expand* finds nothing (EDT-241) |
| Headings | Heading 1 to 6 | none |
| A mention that notifies | Mention (`@`) | none |
| A tinted box of a few kinds, or with an emoji | Five panels and Panel with an emoji | A free background colour is not offered, by choice: a writer picks names, never values (design standard, The blocks of a document) |
| A quotation | Quote | none |
| A coloured label in the line | Status | none |
| A table | Table | none |
| Columns of a layout | Two to five columns, with a sidebar | One column (EDT-219, new) |
| Image, video or file | Image or file; File on this page | none for files kept in Kenwerk |
| Link | Link (Ctrl K), with the page card and tag | A card for an outside address (EDT-067, BLK-092) |
| Block templates | Saved blocks | A gallery and a starter set (EDT-192 to EDT-195, new) |
| An embed of another site's document, design or video | none | Embed (BLK-068, later, now new) |
| Database, child items and work items of another tool | Database is a page kind; Child pages exists | Database entries (OTH-029, new); items of another tool wait for connectors (PLT-183, later) |
| Ask the AI | none | Write with {name} (EDT-244) |
| Create a new page and leave a link | none | EDT-200 (new) |

### Built-in macros

The public help page lists most macros by name without describing them, so most rows below rest on the name and general knowledge of what such a block does, not on a description of its behaviour. Each wave that closes a gap checks the behaviour it builds against Kenwerk's own lines, not against the other product.

| What it is (own words) | Kenwerk | Gap |
|---|---|---|
| Anchor, a link target | Anchor | none |
| List of the files of the page | Files here | none |
| List of blog posts | Blog posts | none |
| History of changes | Change history | none |
| Chart | Chart | It does nothing outside a table (EDT-243) |
| List of child pages | Child pages | none |
| List by label | Page list | none |
| Table report of content | Page report | none |
| Contributors, and a summary of them | Contributors; Contribution table | Findability (EDT-241) |
| Button that creates from a template | Create from template | none |
| Reusable excerpt, and including it | Excerpt; Show excerpt | Findability: *excerpt include* (EDT-241) |
| Gallery of images (name only) | none | Image gallery (BLK-091) |
| Frame of another site (name only) | none | Embed (BLK-068) |
| Include another page | Show page | Findability: *include page* (EDT-241) |
| Office and PDF files shown in the page | File tile; the preview opens on top (FIL-027) | A file shown whole in the page (BLK-066 and BLK-067, partly; planned in the roadmap's wave BK2); the large tile's first-page picture (FIL-026, partly) |
| Issues, charts and roadmap of the vendor's tracker | none | Not a gap of the editor: connectors of PLT-183 (later). The importer turns them into text (spec 119) |
| Labels list, popular and related labels | Labels; Popular labels; Related labels; Recent labels | none |
| Live search box | Search box | Findability: *livesearch* (EDT-241) |
| Files of a cloud store of another vendor (name only) | none | Nextcloud files ([127.4](04-nextcloud.md)); other stores are not planned |
| Network of people (name only) | Activity (following) | Findability (EDT-241) |
| Page index | Page index | none |
| Page properties and their report | Page facts; Facts report | none |
| Page tree, and a search within it (name only) | Page tree; Search box | A search limited to a branch: the wave checks whether the search box's settings already allow a scope below a page, and adds it if not |
| Profile picture (name only) | Person card | Person picture (BLK-076, new) |
| Recently updated, and a dashboard of it | Recent changes; Activity | Findability (EDT-241) |
| Roadmap planner (name only) | Timeline | Findability (EDT-241) |
| Spaces list | Spaces | none |
| Table of contents, and contents of a zone | Contents; Section contents | none |
| Task report | Tasks report | Findability (EDT-241) |
| User list and user profile | People list; Person card | Findability (EDT-241) |
| Embedded videos and documents of known sites, more after an allow-list | none | Embed (BLK-068) with an administrator's list, nothing by default |

### What the Confluence importer already brings

The importer of spec 119 turns these macros into Kenwerk blocks, so pages that come from the other wiki already hold them (`internal/exchange/confluence_macros.go`): info, tip, note, warning and panel into panels; code and noformat into code blocks; status; expand; section and column into columns; toc into Contents; children into Child pages; pagetree into Page tree; include into Show page; excerpt into Excerpt and excerpt-include into Show excerpt; view-file into a file tile; drawio into an image with its file; details into Page facts and detailssummary into Facts report; contentbylabel into Page list; tasks-report-macro into Tasks report. A macro with no Kenwerk block becomes a note panel that names it. When a gap below is closed, the importer should map to it too: the gallery macro to BLK-091, the widget and frame macros to BLK-068 for allowed domains, and the office and PDF viewers to the viewers in the page of BLK-066 and BLK-067. Each such mapping is one line of the converter table, done in the wave that builds the block (D10 of spec 127).

## The plan, by priority

| Priority | What | New editor node? | Lines | Wave |
|---|---|---|---|---|
| 1 | **Find by the words people know**: word-wise matching, ranking, and the familiar names as keywords | no | EDT-240, EDT-241 | later (withdrawn) |
| 1 | **Say that the menu is open** to screen readers, and how many entries match | no | EDT-242 | later (withdrawn) |
| 1 | **Chart outside a table** makes a small table and its chart | no | EDT-243 | later (withdrawn) |
| 1 | **New page and link** from the menu | no (a `pageLink`) | EDT-200 | ED1 of the roadmap, not this spec |
| 1 | **One column** | no (columns with 1 child needs the gate to allow 1) | EDT-219 | ED1 of the roadmap, not this spec |
| 2 | **Link card** for an outside address, and the choice offered on paste | yes, `linkCard` | EDT-067, EDT-245, EDT-246, BLK-092 | SL3, after CR2 and SG5 |
| 2 | **Embed** of an allowed site, sandboxed | yes, `embed` | BLK-068 | later (withdrawn) |
| 2 | **File from Nextcloud** | yes, `toolFile` | PLT-199 to PLT-201 | NC2, after SG5 |
| 2 | **Image gallery** | no (a dynamic kind `gallery`) | BLK-091 | later (withdrawn) |
| 2 | **File shown whole in the page** | already planned | BLK-066, BLK-067 | BK2 of the roadmap, not this spec |
| 2 | **Person picture** | no (a dynamic kind) | BLK-076 | BK1 of the roadmap, not this spec |
| 3 | **Write with {name}** at the cursor | no | EDT-244 | later (withdrawn) |
| 3 | **Database: new, or show one** | yes, a view node (OTH-028 says how) | OTH-012, OTH-028, OTH-029 | DB1 of the roadmap, not this spec |
| 3 | **Whiteboard in a page** | decided by the WB study | OTH-009, OTH-025 | WB |
| 3 | **Live document shown in a page** | no (Show page learns the kind) | BLK-075 | after CR3 |
| 3 | **Block template gallery and starter set** | no | EDT-192 to EDT-195 | BT1 of the roadmap, not this spec |
| 3 | **Tabs** | yes | EDT-220, EDT-221 | ED1 of the roadmap, not this spec |
| later | Calendar block, mathematics, process diagrams, items of other tools | | BLK-069, BLK-063, BLK-080 to BLK-085, PLT-183 | not planned here |

### Priority 1 in detail (wave SL1, withdrawn, kept for later)

**Matching (EDT-240).** The query is split into words. An entry matches when every word starts a word of its name, its description or its keywords, in any order, case and accents ignored. Results are ranked: a match at the start of the name first, then a word of the name, then the description and keywords; ties keep the role order, and the recent entries still lead when the query is empty. A query of one or two letters matches only the start of a word. The same function serves the insert dialog's search. Saved blocks match on their label the same way. This is about 60 lines of pure, tested code in place of `matchingItems`; no library (a fuzzy matcher would also find nonsense, which spec 082 D34 refuses).

**Familiar names (EDT-241).** Each entry's keywords in `en.json` gain the names people know for it from other wikis, as plain words: *action item* for Task list, *expand* for Collapsible section, *divider* already works, *include page* for Show page, *excerpt include* for Show excerpt, *recently updated* for Recent changes, *user list* for People list, *user profile* for Person card, *livesearch* for Search box, *contributors summary* for Contribution table, *roadmap* already works for Timeline, *network* already works for Activity, *page properties* already works for Page facts. These are general words for kinds of block, not text copied from another product, and no product name is added (the clean-room rule on names).

**Saying that the menu is open (EDT-242).** While a menu of `/`, `:` or `@` is open, the text field carries `aria-expanded="true"`, `aria-haspopup="listbox"`, `aria-autocomplete="list"` and `aria-controls`; when it closes they go. A polite live region says the count of matches after typing pauses ("12 entries", "No entries"), once per change of count, so it never chatters. The keys stay as they are. Axe checks it in `insert.spec.ts`.

**Chart outside a table (EDT-243).** Outside a table, Chart inserts a table of two columns and three rows with sample headings, and a chart under it that follows it, and puts the cursor in the first cell. Today it inserts nothing, which looks broken.

The next two lines belong to the roadmap's wave ED1 (Opus, after SG5), which also builds tabs; this spec does not move them. How they should behave, for ED1 to use:

**New page and link (EDT-200).** "New page" asks for a title in a small field at the cursor (Enter creates, Escape cancels), creates an unpublished page below this page (or in the space's top level when this page was never published, as EDT-200 says), and leaves a link to it at the cursor; the writer stays in this editor. Readers who may not see the new page yet see plain words (EDT-059).

**One column (EDT-219).** "One column" wraps the selection in a `columns` with one `column`, so a writer can narrow a part; the gate's rule for `columns` widens from 2–5 to 1–5 children. An entry per count of columns (EDT-219) already exists for two to five.

### Priority 2 in detail

**Link card (EDT-067, EDT-245, BLK-092).** A new node `linkCard` with one attribute, `href` (cleaned by `SafeHref`, https only). It shows the card of the preview gateway of [127.1](01-create-menu.md#smart-link-org-087-org-088-edt-067): title, description, picture, site name, all as text and a picture from Kenwerk's own origin. For a domain that is not allowed, or when fetching fails, it shows the address as a plain link in a quiet frame, so nothing leaks and nothing breaks. In Markdown and HTML export it is a link. Entry: "Link card" in Outside content.

**The choice on paste (EDT-246).** Pasting a lone address of an allowed domain, or of the connected Nextcloud, inserts the link and shows a small floating bar under it with Link, Card and (for allowed embed domains) Embed; it is reached with Alt F10 like the other floating bars, and Escape leaves the link. Undo after a choice returns to the link.

**Embed (BLK-068).** A new node `embed` with `href`, a chosen height (three sizes) and a title for screen readers. An administrator keeps a list of embed domains (Administration, Security, Outgoing calls, beside the link-preview list), default empty; each domain is added with the address form it allows (for example the embed path of a video site), checked by a pattern Kenwerk ships for well-known sites and by an exact host for others. The frame is `sandbox="allow-scripts allow-same-origin allow-popups"` without `allow-top-navigation`, has `referrerpolicy="no-referrer"` and `loading="lazy"`, and the content security policy's `frame-src` lists exactly the allowed domains (today it lists only `/vendor/` and the diagram service, `internal/webui/webui.go`). A reader's browser contacts the other site directly, so the embed list is separate from the preview list, and the administrator's screen says that readers' browsers will reach those sites. In export it is a link. Opus reviews the policy change and the gate (wave SL3).

**Image gallery (BLK-091).** A dynamic block drawn in the browser from the page's own files (the list of FIL-031, which every reader of the page may see): images as a grid of square thumbnails in three sizes, in the order of the files or chosen ones, each opening the existing preview (FIL-027) with next and previous across the gallery. Settings: which images (all, or chosen), the size and a caption. Keyboard: the grid is one Tab stop, arrows move, Enter opens. Its kind joins `dynamicKinds` on both sides.

**File shown whole in the page (BLK-066, BLK-067).** Already planned: the PDF viewer and the office preview inside the page are lines of the roadmap's wave BK2 (Opus, after SG5 and DC6). This spec adds nothing to them, except that the importer maps the other wiki's office and PDF viewer macros to them when BK2 lands (D10).

**Person picture (BLK-076).** Already planned in the roadmap's wave BK1. A dynamic block that shows a person's picture and name, as the Person card does without its other facts, and only what that reader may see of profiles; this spec adds only that it closes the gap of the profile-picture macro.

SL3 and NC2 add nodes, so like the roadmap's other format waves they wait until suggest mode has settled the format (SG5) and build one at a time (blueprint 08, 5.5).

## Keyboard and accessibility of the new entries

- Every new entry is in the catalogue, so it appears in the slash menu and the insert dialog with an icon tile (EDT-191) and a description, and is reached by the keys above.
- New blocks follow the rules of the editor: a grip and a block menu in the margin, everything the grip does also in the menu and on the keyboard (design standard, The editor). A frame (an embed) is one Tab stop with a title; a key moves past it without entering it.
- Every new floating bar (the choice on paste) is reached with Alt F10 and left with Escape, as spec 047 set.
- Each new block has an approved design picture in light, dark, narrow and right-to-left, and axe passes with it in the editor and in reading.

## Load budget

| Part | Budget |
|---|---|
| Matching, the live region | no server work; matching 85 entries plus saved blocks stays under 1 ms per keystroke on a slow phone (a vitest measures 10,000 runs) |
| Link card and embed | link cards: one batched read of the preview table for all cards of a page, at most 2 statements; fetching only by the gateway's rules; embeds: no server work |
| Image gallery | the list of files the page already loads for its tiles; no new request when that list is loaded, else one |

Every new dynamic kind keeps the rules of the others: one request when it nears the screen, through the `perm_*` functions, at most 500 rows, so 4x more readers cost 4x the same small, indexed reads.
