# 03.13: Other kinds of content

The study also found content types beyond pages and blog posts. None of these is decided. They are listed so that the design leaves room, and so that the product owner can say which ones matter.

## 13.1 Always-live documents

- **OTH-001** · built · A document with no publish step: edits are visible at once to everyone with access. Planned in spec 127, wave CR3: writers see each other at once, readers see the latest automatic version, at most about two minutes behind (OTH-053).
- **OTH-002** · built · Versions are made automatically after a pause in editing, and can be compared and restored. Planned in spec 127 (OTH-053).
- **OTH-003** · partly · A reader can switch to a read-only view to avoid accidental edits. A live document opens for reading and is edited only after Edit; a remembered switch is not built (spec 127, D84).
- **OTH-004** · built · A live document can become a normal page, and back, with its history kept. Planned in spec 127, wave CR3.
- **OTH-005** · built · It needs editing at the same time (COL-088) first. Editing together is built (COL-088); a live document needs the editing service installed (spec 127).
- **OTH-053** · built · A live document gets an automatic version two minutes after the last change, and at the latest every fifteen minutes while writing goes on, only when its text changed. Readers see the latest automatic version without joining the editing service; its header shows the word Live and its byline when the last version was made. An automatic version sets off no rules, webhooks or feed entries of its own; one hourly digest per live document does. Automatic versions older than a week are thinned to one a day, older than 90 days to one a week, never those made by a person (spec 127).
- **OTH-054** · built · A live document is created from the create menu, the API (`kind: live`) and MCP, and is offered only while the editing service is installed and never in a space under document control (spec 127).
- **OTH-055** · built · Watchers of a live document get at most one notification an hour for it, naming who changed it, never one per automatic version (spec 127).

## 13.2 Whiteboards

- **OTH-006** · new · An endless canvas with notes, shapes, lines, text, images, sections, a timer and voting stamps; first asked for several people at once. Asked for in the create menu on 2026-12-20. Planned in spec 128 with draw.io as the only engine, in its Sketch theme, one editor at a time (the product owner, 2026-12-20; OTH-057): notes are draw.io's sticky notes, sections its containers; the timer and voting stamps are OTH-065.
- **OTH-007** · partly · A whiteboard is an item in the page tree, with the same permissions, comments and version history. Asked for in the create menu on 2026-12-20. Planned in spec 128: kind `whiteboard`, its body one board in the document format holding the draw.io diagram (WB1 to WB3). Wave WB1 built the kind through the API and MCP, without a screen.
- **OTH-008** · later · Notes can be turned into pages or tasks.
- **OTH-009** · new · A whiteboard can be shown in a page, as a picture that stays up to date. Planned in spec 128, wave WB4: a reader who may not see the board sees one muted sentence.
- **OTH-025** · new · Beyond OTH-009, the slash menu and the insert menu start a whiteboard from a page: an empty one, or one from a starting layout. It shows in the page at once and stays up to date, and every whiteboard entry in the menus carries the whiteboard's icon. Such a whiteboard is always a child item of the page in the tree (spec 128 D17, wave WB4).
- **OTH-026** · new · The starting layouts of a whiteboard include a process flow, a look back on a team's work, gathering ideas, and the direction of a product, each offered once. They are called starting layouts, because a template is a page template here. Planned in spec 128, wave WB5, as layouts of our own drawn with draw.io's general shapes only.
- **OTH-027** · new · A drawing (BLK-064) can also start as a free board without the shapes of a diagram, in the same optional diagram service (ADR-026). This is what the whiteboard became: spec 128 makes it an item of the tree in draw.io, started from the create menu or, as a child item, from the slash menu (OTH-025).
- **OTH-056** · partly · Create offers **Whiteboard** only while the part `whiteboards` is on and the draw.io service is set up, never in a space under document control; a whiteboard is also made through the API (`kind: whiteboard`) and MCP. Without the draw.io service an existing whiteboard shows its latest picture and its words, read-only, with a notice (spec 128). Wave WB1 built the API half.
- **OTH-057** · partly · One person edits a whiteboard at a time (the product owner, 2026-12-20). Edit takes a lock that lasts while their screen is open and is lost within 90 seconds when it closes; everyone else sees who edits and since when. A person who may edit can take over after a confirm, and the editor who loses the lock is told within 30 seconds and keeps their unsaved changes as a download. Everyone else sees the latest save read-only, at most about 40 seconds behind (spec 128). Wave WB2 built the lock on the server.
- **OTH-058** · partly · A whiteboard has no publish step: it saves itself while it is edited, and the saves of one editing session become one version, at the latest every 30 minutes, as office items do (OTH-047). Its history shows each version with a small picture; a version opens read-only, can be restored when nobody holds the lock, and two versions are compared as pictures side by side (spec 128). Wave WB2 built the saves, the versions and their restore on the server.
- **OTH-059** · partly · A picture placed on a whiteboard stays inside the drawing and is checked on the server for its type and size; addresses outside the instance are refused. While the virus scanner is on, a save with a new picture reaches readers and versions only once the picture is clean (spec 128), and an import of a bundle with a picture in a whiteboard is refused (spec 111, D21). Still open: scanning the pictures of an import, so that it can come in.
- **OTH-060** · new · A whiteboard downloads as PNG, as SVG and as its draw.io drawing file; every version keeps a picture, which the API, MCP, pages, exports, PDF and public sites show, and public sites and public links never show more than that picture and the words of the board (spec 128).
- **OTH-061** · partly · Search finds the words on a whiteboard, and **Board as text** lists them beside the editor in reading order, for screen readers and keyboard users (spec 128). Wave WB1 built the search half.
- **OTH-062** · built · Through the API and MCP a whiteboard's diagram is read and replaced in draw.io's file format, its words are read, and notes, shapes, connectors, text and containers are added in a simple form. While someone holds the lock such writes are refused, naming the holder; otherwise they change the board at once, and a series of them becomes one version (spec 128).
- **OTH-063** · new · A draw.io drawing file can be imported into a whiteboard, and a picture exported from another product (such as a whiteboard the Confluence importer could not carry, EXC-098) can become a whiteboard that holds that picture; its contents stay a picture, with draw.io's shapes drawn on top (spec 128).
- **OTH-066** · new · Every shape library of draw.io is available on a whiteboard, used only through draw.io itself: a board opens with the general, flowchart and sticky-note libraries, and every other library is one click away. Nothing of draw.io's icon sets is copied into the product (spec 128, wave WB3).
- **OTH-064** · later · A comment can be pinned to a place or a shape on a whiteboard, and moves with the shape.
- **OTH-065** · later · A whiteboard offers a timer that everyone drawing sees, and voting stamps that each person places a limited number of times, with the count shown (the parts of OTH-006 the engine does not have).

## 13.3 Tables as data

The product owner moved this up on 2026-11-05 (ADR-028): a database is literally a simple spreadsheet, and GridCraft may do the job better. Wave I starts with its own study, which also settles how these lines fit that choice.

- **OTH-010** · partly · A database is an item in the tree: rows are entries, columns are typed fields such as text, number, date, person, tag, link and page. Still open: person, tag and page columns. Tick and choice columns are built as well.
- **OTH-011** · partly · Views show it as a table, cards or a board, each with its own filter, sort and grouping. Still open: cards, board, grouping and saved views. The table sorts and filters.
- **OTH-012** · new · A view can be shown in a page.
- **OTH-013** · new · An entry can open as a page of its own.
- **OTH-014** · built · Data can be imported from and exported to CSV.
- **OTH-022** · built · A database works like a simple spreadsheet, so anyone who knows Excel can use it at once.
- **OTH-023** · partly · The study of wave I weighs GridCraft (its web build, MIT or Apache-2.0, alpha) against our own grid. If it fits, it runs in a sandboxed frame from our own origin, and a database can be opened and saved as an `.xlsx` file. Weighed in spec 019: our own grid is the core, and GridCraft opens a database or a spreadsheet file in a frame. Still open: what is changed there comes back only as a download.
- **OTH-028** · new · Beyond OTH-012, a page can show a whole database, one entry of it, or a single value of one entry, and stays up to date with it. It is always a view of the database item, never a sheet inside the page (spec 019 D6), and a reader sees only what they may see in the database (BLK-006). (How a single value looks in a line of text, and whether cells can be changed from the page, needs its own study.)
- **OTH-029** · new · The slash menu and the insert menu offer two database entries: one creates a new database as an item of its own in the tree and shows it in the page at once, and one shows an existing database, entry or value. (Where the new database lands in the tree needs its own study.)

## 13.3a Four kinds of item

- **OTH-024** · built · Create offers Page, Blog post, Database and Folder, made the same way. A page holds text, a blog post brings news, a database holds data, and a folder structures pages and databases.

## 13.4 Calendars

- **OTH-015** · later · A space can hold team calendars with events, leave and milestones.
- **OTH-016** · later · Calendars can be imported from and subscribed to with iCalendar.
- **OTH-017** · later · A calendar can be shown on a page.

## 13.5 Presentations

- **OTH-018** · built · A page can be presented full screen (PAG-114). A separate slide format is not needed yet. (The product owner asked for one on 2026-12-20: OTH-044 to OTH-052, planned in spec 126.)
- **OTH-044** · new · Create offers **Slides**: a slide deck is an item in the page tree, with the tree's permissions, trash, watching and history, and choosing it opens the office editor at once. Only while the office editor is installed and the part is on (spec 126).
- **OTH-045** · new · Create offers **Document** and **Spreadsheet** the same way, as office files edited in the same editor, each with a line that says how it differs from a page and from a database.
- **OTH-046** · new · Several people edit an office item at the same time and see each other; someone who may only view sees it read-only and can never save.
- **OTH-047** · new · An office item keeps versions: the saves of one sitting become one version, each with its author and the people who took part; a version opens read-only, downloads, and can be restored.
- **OTH-048** · new · Search finds the words in an office item.
- **OTH-049** · new · When the office editor is not there or does not answer, Create does not offer the office kinds, and an existing item offers its last version as a download, and as a PDF where a converter is set.
- **OTH-050** · new · An office file attached to a page, also an imported one, can be edited in the same editor, and saving makes a new version of the file.
- **OTH-051** · new · An administrator installs the office editor from the administration: they choose the program, Collabora Online or Euro-Office (marked Experimental), and where it runs, read a warning that it makes the server work harder, see the one step for their platform, and the editor works once it answers, without a restart of Kenwerk. Kenwerk itself never gets the rights to start programs on the host.
- **OTH-052** · new · The administration shows the office editor's version, and warns when it is older than the version the release names or a known security advisory names it.

## 13.6 Issues and boards

- **OTH-019** · phase 9 · The work module: issues, boards, sprints and workflows, linked with pages, using the same permission and event model. Its own blueprint comes later.
- **OTH-030** · later · **Tracker list:** a dynamic block shows the work items of a linked tracker that match a saved filter of that tracker, or a query in the tracker's own language, as a table with chosen columns or as a count. It works with every tracker connector an administrator set up (roadmap, "Connectors for work and code tools"), also for a tracker on the organisation's own servers, and never with an address a writer types (deliberate difference 5).
- **OTH-031** · later · A tracker block shows only what the reader's own account on the tracker, or the connector's account, may see, as the administrator chose for the connector; a reader without such an account sees one muted sentence (BLK-007). Results are limited and paged (BLK-010). (Refresh, caching and what an export shows, BLK-011, need their own study.)
- **OTH-032** · later · **My tracker items:** dynamic blocks show the reader's own work in a linked tracker: unresolved items assigned to them, items they watch, items they voted for, items in progress, and their favourite filters. Each reader sees their own.
- **OTH-033** · later · **Tracker charts:** a dynamic block draws a chart or a table of figures from a filter of a linked tracker, of a chosen kind: shares by a field as a pie, also by workload; created against resolved over time; recently created; the average age of open items; the time to resolve; the average time in each state; how often items enter each state; the time to a first response; the time since a chosen date; a heat map; figures by one field or by two fields; the labels in use; and a general chart. Charts follow EDT-133 and EDT-136, with colours by name (deliberate difference 10). (Whether one block with a choice of kind replaces fifteen menu entries needs its own study.)
- **OTH-034** · later · **Tracker planning views:** dynamic blocks show a board of a linked tracker as a wall display, the work left in a sprint, the days left in a sprint, how a sprint is doing, the coming versions of chosen projects with their dates, the expected release date of one version, a calendar of work items by date, and links to common tasks in the tracker. (Whether these wait for the work module, OTH-019, or come with the connectors needs its own study.)
- **OTH-035** · later · From the slash menu and the insert menu a person creates a work item in a linked tracker without leaving the page, and a card of the new item is left at the cursor. It acts with the person's own account on the tracker, never with more rights, and the creation is audited. (The fields of the short form, and what happens when the tracker cannot be reached, need their own study.)
- **OTH-036** · later · The work module brings its own triggers for automation rules, such as a work item created and a project created, and a rule step that runs once for each work item linked to the page of the trigger. A connector to an outside tracker can offer the same through that tool's events, called only through the one outward client to allowed hosts (spec 015 D15).

## 13.7 Mobile

- **OTH-020** · built · The web app works on phones.
- **OTH-021** · phase 10 · Apps for iOS and Android, with notifications and offline reading.
- **OTH-037** · later · When the apps exist, the Security group of the administration (ADM-072) has an **App rules** section: one default rule for everyone, and further rules for chosen groups. A rule decides how long a session in an app may last, at most the absolute limit of SEC-176 (ADR-029, ADR-056) and never without an end, whether pages may be kept for reading offline, and whether files may be opened in other apps on the device. (What else a rule holds needs its own study.)
- **OTH-038** · later · Pages kept for reading offline are removed from the device at logout, and when a rule stops allowing them (SEC-265).
- **OTH-039** · later · The **App rules** section shows from top to bottom: a title row with the one primary action, add a rule, and a More button at its end; three tiles with counts, everyone who uses an app (each person counted once) and the people on each platform, each tile with a mark that explains how it counts; then a table of rules with the platforms covered, the rule's name as a link, who it applies to, and a row menu. The default rule is always in the table, and the table has no sort, filter or paging.
- **OTH-040** · later · The figures about apps are counts without names (PLT-002), and insights (chapter 12) gain a topic for the use of the apps.
- **OTH-041** · later · The security overview of the administration (ADM-125) gains a step for app rules, and login policies carry the longest session in an app.

## 13.8 Linked asset registers

Some teams keep their devices, licences and systems in a register in another tool, and want pages to show it.

- **OTH-042** · later · **Asset list:** a dynamic block shows the objects of a linked asset register that match a filter, such as devices, licences or systems, with chosen fields. It works only through a connector an administrator set up, and shows only what the reader may see there (OTH-031). (Which open-source registers to connect, and what an object card shows, needs its own study.)

## 13.9 Questions and answers

A team can collect questions and their answers in a space, so people find an answer before they ask again.

- **OTH-043** · later · A space can hold questions that people answer, and a dynamic block lists the questions of chosen spaces or labels in a page; answers use comments, mentions and notifications as they are. (Everything else needs its own study: whether a question is a kind of item beside the four of OTH-024, how an answer is accepted, and whether this belongs in the product at all.)
