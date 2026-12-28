# 105: Suggest mode: proposals in the text, which a person accepts or rejects

Status: study and plan, 2026-11-29 (wave SG1). Wave SG2 built on 2026-11-30: the format, inert, and gate G1 passed (GO). Wave SG3 built on 2026-12-20: suggesting and deciding in the editor, where the editing service runs; gates G2, G3 and G4 are still open (section 12). Wave SG5 built on 2026-12-22: sharing proposals in turns where the editing service is not installed. Wave SG4 built on 2026-12-24: the panel in full, comments on a proposal, notifications and mail, and the space's setting. Wave SG6 in three parts from 2026-12-27: the editing service (A), then deciding through the API with approval (B), then the MCP tools (C). Build waves SG7 to SG9 below.
Phase: before 1.0, asked for by the product owner on 2026-11-29 as an exception to the feature freeze (ADR-043, recorded in ADR-054).

For the product owner: section 16 holds twelve questions, each with a recommendation, and the answers given on 2026-11-29. Section 15 holds the 51 decisions made on the product owner's behalf, each of which may be overruled. Section 14 says how to try it.

## Problem

Kenwerk keeps every published version of a page, compares any two and restores a whole version (PAG-086 to PAG-092, PAG-127). That shows what changed after the fact, and the only way back is all or nothing. The product owner asked on 2026-11-29: "I miss the way you see history in Word. Can that be done, so that I can approve individual changes or all of them?" Given the choice between a small form (accepting single changes in a comparison of versions) and the full form, the product owner chose the full form, before 1.0:

- a person switches the editor to **suggest mode**;
- every edit made in that mode becomes a **proposal**: it is shown in place, with the name of the person who made it, and it changes nothing for readers;
- a person allowed to decide **accepts** or **rejects** each proposal, or all of them at once.

The roadmap already held this wish since 2026-11-08 ("Tracked changes in the editor", under Wanted, later). Its lines are kept: off until a writer switches it on, a switch in the editor, live for everyone editing, a comment on each change, accepting and rejecting need the right to edit, and a published page shows only accepted text.

This study settles the behaviour in full, who may do what, the technique, the API, the screens, the load, the security and the order of building. It builds nothing.

## Principles

These bind every section below and every build wave.

1. **A version never holds a proposal.** Proposals live only in the text people are still working on. Publishing writes the text without them. So history, comparison, search, exports, public sites, mail and every reader of a page stay exactly as they are, and nothing unapproved can reach a reader through a path somebody forgot.
2. **Deny by default.** The gate of the document format refuses a proposal everywhere except the three places that store working text. A person who may not edit a page never sees another person's proposal, its words, its author or how many there are.
3. **The server decides who made a proposal and who decided it.** Names never sit in a document. A proposal carries ids, and the server checks them against what it saw.
4. **One representation in the text.** A proposal that people see in place is part of the working text, as marks on words and an attribute on blocks. There is no second store of such changes beside the text that could disagree with it: the table that lists them is an index of the text, corrected from it at every save. A proposal that has not reached the text yet (one made outside the editor that waits or fits nowhere, and a proposed title) is a record in that table, shown apart, and never drawn as if it were in the text.
5. **Two releases for a new stored format** (`docs/operations/version-skew.md`). First a release that reads and keeps proposals; only a later release writes them. A browser tab or a node that does not know proposals never gets a text that holds them.
6. **No new dependency.** The rewriting of edits into proposals is our own code on ProseMirror's own transform module, which is already in the build (section 4).
7. **Every act is an API route** with an access rule and a scope (product owner, 2026-11-17), and each state change writes an audit event in the same transaction, as everywhere.
8. **The existing design.** Added and removed text look as they do in the comparison of versions, with the same tokens. No new colour, frame or kind of button.

## What exists today

Read from main at 2015872 on 2026-11-29; pending actions as wave MC5 landed them the same day, at 88d4a86.

| Part | Where | What it means for this spec |
|---|---|---|
| The document format | `internal/document/document.go`, `attrs.go`; DAT-080 to DAT-089 | A JSON tree on the ProseMirror model. `Normalize` is the only way in: it refuses unknown nodes and marks, and rebuilds attributes from an allow-list per node type. There are ten marks, all on text |
| The publish gate | `document.ForPublish` in `template.go` | Publishing already removes or refuses what may only live in a draft (instruction text, template fields, conditional sections). Proposals join that rule |
| Private drafts | `internal/pages/versions.go` (`SaveDraft`, `Publish`), table `drafts` | One draft per person and page, saved through `Normalize`, private (PAG-013). `Publish` checks the base version, answers `version_conflict` when someone else published in between, and deletes the publisher's draft |
| Editing together | `collab/server.mjs`, `collab/document.mjs`, `internal/collab/collab.go`; ARC-113 to ARC-124 | Optional (a Compose profile). With it a page has one shared draft, a Yjs document relayed by a Hocuspocus service that knows no schema. The service turns the shared document into JSON and hands it to the API at every store, where it passes `Normalize`; a refused store closes every connection (SEC-546). Only a session of a person with `page.edit` gets a socket, through a ticket (spec 067). The service records who changed the document since the last store |
| The browser side of the shared draft | `web/src/components/editor/together.tsx`, `shared-clean.ts`, `editor.tsx` | TipTap's Collaboration extension on `@tiptap/y-tiptap` 3.3.1 and `yjs` 13.6.33. Every honest browser removes from the shared document any node, mark or attribute its schema does not know (`shared-clean.ts`). Undo is per person |
| Versions and comparison | `internal/pages/versions.go`, `internal/document/diff.go`, `changes.go`, `DiffDocument` | Immutable versions; a comparison per block with word marks; added on `--color-added`, removed on `--color-removed` with strikethrough, a word beside each changed block |
| Inline comments | `internal/comments/comments.go` | A thread points at text through an anchor kept beside the document. A thread made while editing is for editors only until its words are published |
| Experimental parts | `internal/features/experimental.go` (ADR-043, spec 069) | A switch per part for the installation, off by default. A part can be held off while a previous release still runs (`partsHeldForOlderReleases`) |
| Tokens, scopes and MCP | `internal/httpapi/scopes.go`, `approvals.go`, `pending_ask.go`, `internal/mcp/`, spec 096 | One scope per route; a credential only narrows. Tools are requests of the API. The router's table marks the routes that ask (`approvalRoutes`). What an assistant asks that cannot be undone waits for its person's approval (pending actions, wave MC5) |
| Word import | `internal/office/read.go` | A Word file with tracked changes is taken with every change accepted, and the import says so |
| Exports | spec 014, `internal/exchange` | Our own writers for DOCX and ODT; PDF through the helper; all from a published version |
| The version-skew policy | `docs/operations/version-skew.md` | A stored format the previous release cannot read needs two releases. The editing service is "not tested across releases yet" |

### What this changes in earlier decisions

| Earlier line | What it said | What this spec does |
|---|---|---|
| Roadmap, "Tracked changes in the editor" (2026-11-08) | Wanted, later | Moves before 1.0 by the product owner's request (ADR-054). Every line of that entry is kept (D1) |
| ADR-043 | No new parts before 1.0; optional parts are experimental and off | Suggest mode is built before 1.0 as an experimental part, `suggest_mode` (D2, question 1) |
| EDT-153 | The server accepts only known nodes, marks and attributes | Kept. Three marks and one attribute become known, and only where working text is stored (section 4.4) |
| PAG-013 | A draft is private until the page is published | Kept for drafts. Without the editing service, a person shares proposals by an explicit act (section 2.12, question 2) |
| ARC-113 | The editing service has no business logic | Kept. In wave SG6 it gains two requests that read the shared document as JSON and replace it with a document the API hands over while no browser is connected; it still decides nothing (section 4.9) |
| EDT-165, EDT-168 | What the strip and the row of tools of the editor hold (decided by the product owner, 2026-11-14 and 2026-11-21) | Two tools and one lozenge are added (section 6, question 7) |
| COL-019 | A thread made while editing opens to readers once its words are published | A thread on a proposal stays with the editors for good (D20) |
| Spec 096, the approval class (wave MC5, ADR-053) | 31 routes outside Administration ask for an assistant's credential | The route that accepts and rejects proposals joins them in SG6. Suggesting does not (D32, section 5.2) |

## What others do

Read on 2026-11-29 from public help pages, for behaviour only, through a tool that returns a summary. No product was used and no text or picture was taken. The sources are listed under Provenance.

| Product | How a person starts | What a change looks like | Who decides | What we keep, and where we differ |
|---|---|---|---|---|
| Microsoft Word, tracked changes | A switch on a review tab, for everyone or only for oneself; it can be locked with a password | Insertions underlined and deletions struck through, a colour per reviewer; formatting changes are tracked too; four views, from every mark to none | Whoever has the file: one change, the next and previous, all, or all that are shown; a filter by reviewer | The four views become two previews. The filter by person feeds "accept all shown". No lock by password: the permission is the lock |
| Google Docs, suggesting | A mode chooser beside the document; people with comment rights can suggest | New text in a colour, removed text struck through, a card per suggestion with replies | The owner and editors: one by one, or all after a preview with and without the changes | The card with a comment thread, and the preview. A person who may only comment gets suggesting only by a grant of its own (D29) |
| LibreOffice Writer, recording changes | A switch in the Edit menu | Coloured underline and strikethrough; a hint names author, date and time; some attribute changes are not recorded | A dialog that lists the changes | The honest list of what is not tracked (section 2.2) |
| Notion, suggested edits | An entry in the page menu; people with comment access can suggest | A side panel lists the suggestions; only some kinds of block can be suggested | The page owner; a locked page takes no suggestions | A page can be closed for proposals from people who cannot edit it (D31) |

What Kenwerk does differently from all four: it has published versions and readers who never see a draft. So a proposal is never part of what readers get, publishing does not wait for decisions, and deciding is not publishing.

## 1. Words

| Word | Means |
|---|---|
| **Suggest mode** | A state of the editor, per person, in which that person's edits become proposals. The tool is called **Suggest changes**, and the strip says **Suggesting** while it is on |
| **Proposal** | One change that waits for a decision: who made it, when, and what it adds, removes or changes |
| **Decide** | Accept or reject a proposal |
| **Withdraw** | Take back one's own proposal |
| **Working text** | The text people edit before publishing: the shared draft where the editing service is installed, a person's draft and the page's shared proposals where it is not |
| **Proposals panel** | The list of the proposals of a page, beside the editor |

Suggest mode covers pages and blog posts. Databases, whiteboards and live documents have no suggest mode.

## 2. Behaviour

### 2.1 Turning suggest mode on and off

1. The row of tools of the editor has a tool **Suggest changes**, a toggle. While it is on, the strip shows the lozenge **Suggesting** after the title, so the state reads in words at every width.
2. The switch is **per person and per visit to the editor**. Two people in the same shared draft can be in different modes. Nothing is remembered between visits.
3. A space has a setting **Edits start as proposals** (off by default). With it on, the editor of every page of that space opens with Suggest changes on. It is a starting point, not a lock: a person who may edit can switch it off, because the server cannot tell a direct edit from an accepted proposal for someone who holds `page.edit` (section 10). The real lock is a role without `page.edit` and with `page.suggest` (wave SG8).
4. There is no setting per page in the first release (D5).
5. Leaving the editor, publishing or a reload ends the visit; the next visit starts from the space's setting.
6. A person who may only suggest (wave SG8) has no switch: their editor is always suggesting.
7. Where the part `suggest_mode` is off, none of this is offered and its routes answer 404 `experimental_off`. Where the installation has no editing service, the tool works the same and people take turns (section 2.12).

### 2.2 What each kind of change becomes

While Suggest changes is on, the person's edits are rewritten before they reach the text. **Proposal** means the change shows in place and waits. **Replacement** means the old block stays, marked as removed, and the new block follows it, marked as added, as one proposal. **Not while suggesting** means the control is inactive, with a line that says to turn Suggest changes off first.

| Change | Becomes | How it shows |
|---|---|---|
| Typing, pasting text, Markdown or content from another program (through the same allow-list as always) | Proposal: added | The new words on the added colour, underlined |
| Deleting text with Backspace, Delete or Cut | Proposal: removed | The words stay, on the removed colour, struck through; the cursor moves past them |
| Typing over a selection; Replace and Replace all of Find | Proposal: replaced, one per place | The old words struck through, the new words after them |
| Bold, italic, underline, strikethrough, inline code, subscript, superscript, text colour, highlight, clear formatting | Proposal: formatting | The words as they will be, with a dashed underline; the card says what was added or taken away |
| Adding, changing or removing a link | Proposal: formatting | The same; the card names the old and the new address in words |
| A new paragraph (Enter); joining two paragraphs (Backspace at the start) | Proposal: paragraph break added or removed | A small break mark at the place, on the added or removed colour |
| Paragraph to heading and back, a heading level, alignment, indent, direction | Proposal: changed | The block as it will be, with a quiet frame and the word Changed beside it |
| Adding a block from the slash menu, the insert dialog, a drop or a paste: panel, table, image, file, code block, columns, decision, collapsible section, spotlight, horizontal rule, task, a dynamic block, a chart, a drawing, media, a page card | Proposal: added | The block with the frame of an added block and the word Added |
| Adding an item in a line: mention, status mark, date, emoji, page link, inline image | Proposal: added | The item on the added colour, underlined |
| Deleting a block or an item in a line | Proposal: removed | It stays, with the frame of a removed block and the word Removed, or struck through in a line |
| Changing what a block is set to: the type or colour of a panel, the language of a code block, the size, alignment, border, alternative text, caption or link of an image, another picture in an image, the settings of a dynamic block or a chart, a status mark's word or colour, a date, a ticked task, the header row, numbered column, width or caption of a table, a cell's colour or alignment, column widths | Proposal: changed | The block as it will be, with the word Changed; the card lists which settings differ |
| Adding or deleting a whole table row or column | Proposal: added or removed | The row or column with the added or removed colour in every cell |
| Moving a block (drag, Move up, Move down, Alt with the arrows), or cut and paste | Replacement, named Moved | Removed at the old place, added at the new one; one decision covers both |
| Turn into (text to list, quote, panel, code block, collapsible section, and back); changing a list between bullets, numbers and tasks; indenting or outdenting a list item | Replacement, named Changed | The old block removed, the new block added |
| Text inside a code block | A replacement of the code block: the spike of wave SG2 found that code takes no marks (D55) | As a replacement |
| Merging or splitting table cells, sorting a table, dragging rows or columns, changing the number of columns of a columns block | Not while suggesting | The control is inactive and says why |
| Restoring an earlier version into the draft (EDT-172); importing a Word file into the open draft (EXC-029) | Not while suggesting | The same |
| The title | Not while suggesting until wave SG7, then a proposal of its own (D10) | The title field is read-only with one line; from SG7 the proposed title shows above the title with Accept and Reject |
| Status, labels, emoji, header image, width, density and owner of the page | Applied at once, as today | They are not part of the document |
| Undo and redo | They undo and redo the person's own proposals | An undone proposal is gone, with no trace |
| A comment while editing | As today | |

Rules that hold for every row:

- **Any change the rewriting cannot express as one of the rows above becomes a replacement of the smallest block that holds the whole change.** If that block holds an open proposal of another person, the change is refused with one line that says to decide that proposal first. So nothing a person does in suggest mode is ever applied silently.
- **A change inside one's own open addition is part of that addition.** Correcting a typo in words one just proposed makes no second proposal, and deleting them takes them away.
- **A change inside another person's open proposal is a proposal of one's own on top of it.** Deleting words that another person proposed to add shows them struck through on the added colour; rejecting the addition removes them either way.
- **A formatting change on words that already carry another person's open formatting proposal is refused**, with one line that says to decide that proposal first, because a run of text holds one formatting proposal (section 4.3).
- **One proposal is one place.** Words a person adds or removes next to their own open proposal of the same kind join it. A replacement is one proposal. Replace all makes one proposal per match.
- **Copying takes no proposal along.** Text copied out of the editor is plain; pasted in suggest mode it is the paster's addition.

### 2.3 How a proposal looks in the text

- **Added** text sits on `--color-added` and is underlined. **Removed** text sits on `--color-removed` and is struck through. A **formatting** proposal has a dashed underline. A block has the frame and the word (Added, Removed, Changed, Moved) that the comparison of versions uses. Meaning never rests on colour alone.
- Every proposal has a **card**, shown when the cursor is in it, the pointer rests on it or it has the focus: the author's picture and name (`PersonName`, with the marks for a guest, an example person or someone no longer active), the time, what it does in words ("Added", "Removed", "Replaced … with …", "Formatting: bold added", "Heading 2 instead of text"), and the buttons **Accept** and **Reject** for a person who may decide, **Withdraw** for its author, and **Comment** with the number of comments. A thin bar in the author's own tint, the one their picture uses, runs along the start edge of the card, so a person recognises a colleague at a glance; the name is always there in words.
- On a wide screen a short bar in the author's tint stands in the margin at the end side, level with each proposal, so a long page shows where proposals are.
- The cursor can stand in removed text and select it, but typing there adds after it.
- A screen reader hears added and removed text as an insertion and a deletion, and reaches the author and the buttons through the description of the proposal. Two keys move to the next and the previous proposal; the overview of shortcuts lists them (EDT-197). They are F8 and Shift F8 (D99).

### 2.4 The Proposals panel

- A tool **Proposals** in the row of tools opens a panel at the end side under the bars, in the place of History. One panel is open at a time. The tool carries the number of open proposals, capped at 99+, and says the number in its name.
- The panel has a title row with Close, then two tabs: **Open** and **Decided**.
- **Open** lists every open proposal in the order of the text: the author's picture and name, the time, the kind in words, up to two lines of what was removed (struck through) and added (underlined), the buttons Accept and Reject (or Withdraw for one's own, for a person who may not decide), and Comment. Selecting a row scrolls the text to the proposal and marks it briefly; the proposal with the cursor is marked as the current item (NAV-144).
- Above the list one row of tools: a filter **By** (Everyone, or one of the people who have open proposals here), which shows its value in words; and **Preview**, a menu with **As proposed** (every open proposal accepted) and **Without proposals** (the text readers would get), which opens the preview of the publish step with that text, read-only.
- Under the list, below a line: **Accept all** and **Reject all**. They act on the proposals the list shows, so with the filter on one person they are "accept all by one author". Each asks first, names the number and the person, and Reject all is in the danger style.
- **Decided** lists the proposals closed in the last 90 days: who made it, what it was, who accepted or rejected it and when, or that it was withdrawn or closed while editing. It is read-only.
- Proposals made outside the editor that could not be placed in the text (wave SG7) come first in Open, under their own small heading, with what they would change and the buttons of section 2.13.
- Empty: "No open proposals. With Suggest changes on, your edits become proposals that someone accepts or rejects." and "Nothing was decided in the last 90 days." Loading and failure use the standard states.

### 2.5 Accepting and rejecting

| Kind | Accept | Reject |
|---|---|---|
| Added | The content stays, no longer marked | The content is removed |
| Removed | The content is removed | The content stays, no longer marked |
| Replaced, Moved, Changed into | The new part stays and the old part goes | The old part stays and the new part goes |
| Formatting | The words keep the new formatting | The words get back the formatting they had |
| Changed (settings of a block) | The block keeps the new settings | The block gets back the settings it had |
| Paragraph break added | The break stays | The two paragraphs are one again |
| Paragraph break removed | The two paragraphs become one | The break stays |

- **One:** from the card or the panel.
- **Those in a selection:** when a selection touches proposals, the floating bar offers Accept and Reject for the proposals it touches, each as a whole.
- **All, or all by one author:** from the panel, after its filter.
- A decision is applied in the decider's own editor, so it is immediate and **Undo** takes it back. With the editing service everyone sees it at once.
- Where deciding leaves a block without what it needs, the block goes with it: a list without items, a row without cells, a table without rows. A columns block left with one column is unwrapped. A page left empty holds one empty paragraph.
- The browser tells the server each decision as it is made, so the record says who decided what (section 4.6). A person **may accept or reject their own proposal** (D26).
- Accepting and rejecting change the working text only. Readers get the result when someone publishes.

### 2.6 Editing with Suggest changes off, around open proposals

- Direct typing is never part of anyone's proposal: words typed inside another person's open addition are plain text between its two halves.
- Deleting words that are an open addition removes them. Deleting words under an open removal removes them too. When nothing of a proposal is left, it is closed, and the record says it was closed while editing and by whom.
- Formatting applied directly to words inside a proposal is applied, and stays whatever is decided.

### 2.7 What a reader sees

Nothing. The published page, its history and comparisons, What changed, search, every export, public sites, shared single pages, mail about changes, feeds and every API read of a page come from versions, and a version never holds a proposal.

A person who may edit the page sees one quiet line under the byline of the published page, where the notes for editors stand: "3 proposals wait for a decision", a link that opens the editor with the panel. Nobody else gets the line or the number.

### 2.8 Drafts, publishing and versions

- **Publishing with open proposals is allowed.** The version is the working text without its open proposals: added content left out, removed content kept, formatting and settings as they were. What was accepted and what was typed directly is in it.
- The publish step says how many proposals are open and that readers get the text without them. A person who may decide chooses there: **Leave them open** (the start), **Accept all, then publish**, or **Reject all, then publish**. `Ctrl Enter` publishes and leaves them open.
- When the working text differs from the published text only by open proposals, there is nothing to publish. With the editing service, Publish says so. Without it, the step reads **Share proposals** (section 2.12, D84).
- After publishing, the open proposals are still in the working text, for the next visit.
- **The version names everyone whose accepted proposal is in it**, beside the people who typed (COL-092), so contributors (PAG-106) count them.
- Scheduled publishing (PAG-026) publishes the working text of that moment in the same way.
- Approval before publishing (PAG-062 to PAG-069) and document control (spec 064) look at versions, so they never see a proposal. Suggest mode is how people agree on words in a draft; approvals and workflows are who must agree before readers get a version. Both can be on.
- Draft and published spaces (spec 073) release versions, so a proposal never crosses to the published space.
- **A version that arrives another way** (a restore from the reading view, a ticked task, a rename, a change through the API, an import, a rule) does not touch the working text or its proposals. **Nobody then publishes over that version without being told.** The working text keeps the number of the version it last agreed with: a draft has it today, and the shared draft notes it when it is first filled and at every publish. Publish compares that number with the newest version; when they differ, the editor says that the page was published since (COL-095) and the person chooses, as PAG-023 says: compare, keep editing, or publish anyway. This holds with and without the editing service, and wave SG3 tests it for the shared draft, where suggest mode makes long-lived working text the normal case.
- Discard draft and Revert to published act on a person's own draft, as today. With the editing service there is no draft of one's own to discard (spec 082).

### 2.9 Comments on a proposal

- **Comment** on the card or in the panel starts a thread that belongs to the proposal. It shows under the proposal in the panel and in the comments panel, with the words of the proposal as its quote.
- The thread is **for people who may edit the page, and for the author of the proposal**, for good. Until wave SG8 an author who lost the right to edit does not see it (D92). It never opens to readers, also when the proposal was accepted and published, because it is a talk about draft text (the lesson of GAP-006).
- When the proposal is decided or withdrawn, the thread is resolved by itself, with a line that says what happened to the proposal. It can be reopened.
- Replies, mentions, reactions, editing and deleting follow the rules of comments. A mention in such a thread warns when the person may not edit the page, as COL-032 does for a page they may not see.

### 2.10 Notifications and mail

| What happened | Who hears of it | Where |
|---|---|---|
| A person made proposals on a page | The owner of the page, and the watchers who may edit it | One notification per page and author: "Mira made 4 proposals on Onboarding". For the owner in the tab For me, for watchers in Watched |
| Proposals were accepted, rejected or closed | Their author | One per page and decider: "Jonas accepted 3 of your proposals on Onboarding and rejected 1", in For me |
| A comment on a proposal | The author of the proposal and the people in the thread | As a reply today |

- A proposal is announced once it has stood for five minutes, so a change that is typed and undone tells nobody. A worker's task collects them (section 7).
- Nobody is told of their own act (COL-071). A notification is checked when it is shown (COL-072): a person who can no longer edit the page gets nothing, and the two-line excerpt is made at that moment.
- Mail follows the preferences (COL-082), with two new kinds: proposals on pages I own or watch, and decisions on my proposals. Both start in the digest. An excerpt appears only where the instance allows content in mail (COL-076).
- Example people receive nothing, as always.

### 2.11 Moving, copying, the trash, exports, imports, templates and the Welcome space

| Feature | What happens to proposals |
|---|---|
| Move, within a space or to another | They stay with the page. People who lose the right to edit by the move no longer see them |
| Copy | They are not copied. A copy starts from the published text, as it leaves comments and versions behind (PAG-048) |
| Archive | They stay and cannot be decided while the page is archived |
| Trash, restore, purge | The trash keeps them and a restore brings them back. A purge removes them with the page |
| Export of a page, a branch or a space; a bundle; a public site; a single shared page | The published text. No proposal ever leaves this way |
| Export of one page **with its open proposals** (wave SG9) | For a person who may edit the page. DOCX and ODT carry them as tracked changes, with the author's name and the time, so a word processor can accept or reject them. PDF and HTML draw them and end with a list. Markdown has no such form. A name is written only where the exporter may see that person (NAV-059) |
| Import of a Word file with tracked changes (wave SG9) | Today every change is accepted and the import says so. The import will ask: accept every change (the start, as today), take the text as it was before them, or keep them as open proposals. Kept proposals are made in the name of the person who imports; the name written in the file is a note on each one, for editors only, and goes when the proposal is decided |
| Templates and block templates | They never hold a proposal. Saving a template from a page takes the published text, and the template editor has no Suggest changes |
| The Welcome space (spec 104) | Once suggest mode is no longer experimental, the space gets a page "Propose a change" with two open proposals by an example person and one that was accepted, so a new owner can try both buttons. While the part is experimental the space is made without it |
| Page tasks, mentions, page facts and the other indexes of a page | They read versions. A task or a mention inside a proposal exists for nobody until it is accepted and published |

### 2.12 Where the editing service is not installed

Without the editing service every person has a private draft, and there is no text that several people share. Tracked changes need such a text. Wave SG5 gives a page one: the **shared proposals** of the page, kept on the server beside its versions.

1. A person turns on Suggest changes and edits. Their draft holds their proposals, and is private as always.
2. The step that **Publish** opens reads **Share proposals** when the draft differs from the published text only by proposals (D84). It says: "5 proposals go to the people who can edit this page. The published page does not change." When the draft also holds direct edits, Publish publishes those and shares the proposals in one step.
3. The next person who opens the editor, and has no draft of their own, starts from the published text with the shared proposals in it. They decide, add proposals of their own, and publish or share in turn.
4. **People take turns, as with all editing without the service.** If someone else published or shared proposals in between, the person is told at their own publish, with the choices of today (PAG-023): compare, keep editing, or publish anyway. Publish anyway replaces the shared proposals with those of this draft; the step names how many proposals of which people would be left out, only a person who may decide can do it, and their authors are told.
5. Accepting and rejecting change the person's own draft. The others see it once that person shares or publishes (D75).
6. When the editing service is installed later, the first person to open a page moves its shared proposals into the shared draft (D81). When it is taken away later, the next person starts from what was last typed together, if that holds proposals or words that were accepted and not published yet (D82). Neither way loses a proposal. Words that were accepted and not published yet stay in the shared text until the shared draft took them in, and the editor offers them meanwhile (D121). When the service goes while both texts hold accepted words, the shared text comes first; once someone published it, the words that only the other text holds stay stored and are not offered.

The product owner answered question 2 with yes.

### 2.13 Proposals made outside the editor

From wave SG7 a proposal can also be made by sending a changed text: through the API, by an assistant, and from wave SG8 by a person who may only suggest.

1. The sender gives the version they read and the whole text as they would have it. The server compares the two, block by block and word by word, and makes one proposal per changed place, in the sender's name.
2. A proposal is **placed** in the working text when the block it touches is still as it was in that version and holds no other open proposal. Then it is a proposal like any other.
3. While people are editing the shared draft, a proposal **waits**. The panel of everyone editing shows it under "Not yet in the text" with **Place in the text**, and a worker places waiting proposals once nobody is editing.
4. A proposal that fits nowhere, because the text there changed, is **not placed**. The panel shows what it would remove and add, with **Copy**, **Mark as handled** and **Reject**; a person applies it by hand if they want it.
5. A proposed title is a proposal of its own, shown above the title.
6. The sender sees their own proposals and what became of them (section 5), and nothing of the working text or of other people's proposals unless they may edit the page.

### 2.14 Limits

- At most **500 open proposals** on a page. The editor says so and makes no more; the API answers `409 too_many_proposals`. The gate itself refuses a text with more than 2,000, so a hostile client cannot make the index grow without end.
- The limits of a document (5 MiB, 100 levels) count the working text with everything it holds, removed content included.
- The panel and the API list at most 500 proposals at a time.
- A decided proposal is listed for 90 days.

## 3. Permissions

No grant means no access. Every check is in the module (`permissions.Require...`), not the handler.

| Act | Who may | Notes |
|---|---|---|
| See the proposals of a page, their words, authors and number | A person who may edit the page | They are draft material. Someone who may view but not edit gets nothing, not even a count |
| Suggest in the editor | A person who may edit the page (`page.edit`) | Only such a person reaches the working text at all |
| Accept or reject | A person who may edit the page | Also their own proposal (D26). An edit restriction that excludes a person stops deciding, as it stops editing |
| Withdraw a proposal | Its author, while they may still view the page | |
| Comment on a proposal | A person who may see the proposal and holds `comment.add` | |
| Share proposals without the editing service (SG5) | A person who may edit the page | "Publish anyway" over other people's proposals needs the same right and names them. Whoever may only view gets `403` and no number or name; whoever may not view gets `404` |
| Suggest without the right to edit (SG8) | A person who holds the new space permission **Suggest changes** (`page.suggest`) and may view the page | They see their own proposals only |
| Set "Edits start as proposals" for a space | `space.administer` | Audited with what changed (spec 090) |
| Turn the part `suggest_mode` on or off | An administrator, in a signed-in session | As every experimental part (spec 069, ADR-052) |

**The new permission `page.suggest` (wave SG8).**

- Nobody holds it until an owner of a space puts it in a role. The built-in roles keep their meaning (PRM-179): Viewer, who may comment, does not get it by itself (D29, question 3).
- Whoever holds `page.edit` in the space may do what `page.suggest` allows.
- A view restriction stops it, as it stops everything. **An edit restriction does not**: "only the owner edits this page, the others suggest" is the use the product owner described, and a restriction still only closes, because a proposal changes nothing a reader sees (D30, question 4).
- A page can be **closed for proposals** by a person who may edit it, as a page can be closed for comments (COL-009); a space can turn proposals from people without edit off altogether (D31).
- The rule changes in its three copies: `permissions.Evaluate`, the `perm_*` SQL and the literal rule of the matrix test.
- A person with `page.suggest` and without `page.edit` **never gets a socket to the shared draft and never reads the working text**. They work on a private copy of the published text, and the server makes their proposals from what they send (section 2.13).

**Guests** hold what they are granted, so a guest suggests or decides only with a grant, and sees the names other editors of that page see. **Example people** cannot act; they appear as authors in the Welcome space. **Service accounts** act through their tokens, with the same rule.

**Assistants** (a token marked for an assistant, or an app connected through `/mcp`; spec 096). An assistant acts as its person and never gets more.

| Act | For an assistant | Why |
|---|---|---|
| Read the proposals of a page | Allowed with `content:read`, when its person may edit the page | Reading |
| Make proposals (suggest) | **Allowed with `content:write`, and it never asks for approval** (D32) | It is the safe way for an assistant to write: nothing changes for readers, nothing leaves the page, and a person decides each proposal in the text. The proposal is itself the request for approval. The tools say so |
| Accept or reject | **Only with the person's approval** (D32). The route joins the approval class of spec 096: the assistant's request becomes a pending action, answered `403 approval_required` with the address of the approval page, and runs only when its person approves it there (wave MC5, ADR-053) | Rejecting destroys unpublished work of other people that no version holds; accepting changes text other people look after; and a page's text can tell an assistant to "accept everything" (prompt injection) |
| Withdraw a proposal | Allowed with `content:write` without asking, **but only a proposal that was made through an assistant's credential** of the same person (D50). One that its person made in the editor is refused with `403 not_an_assistants_proposal` | An assistant must be able to replace its own suggestion; it must not remove what its person wrote by hand, which no version holds |

A script's token that is not marked for an assistant keeps what a token has today: it decides and withdraws directly, as it publishes directly (spec 096, D45).

An administrator can also set **Assistants only propose** (`assistants_propose_only`, off by default, beside read only and off of spec 096): then an assistant's credential cannot publish, restore a version or rename a page, and is answered `403 proposals_only`. It is a refusal and not a pending action, because a pending action holds a body of at most 64 kB and a page does not fit it (spec 096, D47): for a change of words the proposal is the approval, shown in place, at any size, decided piece by piece (D51). This is a guarantee, unlike suggest mode among people who may edit, because an assistant has no other way in than the API (question 6).

## 4. Technique

### 4.1 The candidates

Facts were read at their sources on 2026-11-29: the npm registry, the npm download counts for 22 to 28 November 2026, the GitHub API, the OpenSSF Scorecard API, and the packages' own files. The dependency rule is that of 2026-11-23 (`docs/reports/2026-11-24-dependency-review.md`): (1) a release in the last 12 months and commits in the last 6; (2) advisories fixed fast; (3) an organisation or two active maintainers; (4) widely used, with a Scorecard; (5) an allowed licence; (6) as few modules as possible.

| # | Candidate | What it is | Facts | Verdict |
|---|---|---|---|---|
| 1 | **Marks and an attribute in our own schema, rewritten by our own code on `prosemirror-transform`** | Suggest mode turns each edit into marked content before it is applied. Accepting and rejecting are small transforms | `prosemirror-transform` 1.12.7 (2026-11-19, MIT) is in the build through `@tiptap/pm` 3.35.0. ProseMirror is a recorded exception to rules 3 and 4 already (`docs/dependencies.md`). No module is added | **Chosen** |
| 2 | `prosemirror-changeset` | Turns a series of edits into inserted and deleted spans against a start document, with data per span | 2.4.6 of 2026-11-02, MIT, one maintainer on npm, about 35.6 million downloads a week, already in the build through `@tiptap/pm` | Not what stores a proposal: removed content lives only in the start document, so a proposal would not be in the shared text, survive a reload, or be decided by another person. By default it does not see formatting or attributes. Good for drawing a comparison, which Kenwerk has |
| 3 | `@handlewithcare/prosemirror-suggest-changes` | The nearest in behaviour: marks for insertion, deletion and modification, and commands that apply or revert one, all or a range | 0.1.8 on npm since 2025-11-18, MIT; last push to the repository 2026-08-04, with changes that are not on npm, one of them breaking; 63 stars; about 454,000 downloads a week; no Scorecard at the OpenSSF API; 33 of its commits by one person, two people in the last six months | **Rejected.** Rule 1 fails (no release in 12 months), rules 3 and 4 are weak, and at 0.1 its API is not settled. It marks blocks with marks on nodes, which the Yjs binding Kenwerk uses does not carry (below). Its ids are counting numbers unless replaced. Its README and its issues say nothing of Yjs. A copy under another name, `@blocknote/prosemirror-suggest-changes`, has one release, of 2025-05-13 |
| 4 | `@manuscripts/track-changes-plugin` | Tracks text, nodes and node attributes for a manuscript editor | 2.4.0, published about 2026-06-20, Apache-2.0, one maintainer on npm. It names exact versions of six ProseMirror packages and `debug` as its own dependencies | **Rejected.** The build would hold a second copy of ProseMirror beside TipTap's, and a schema does not work across two copies. Rule 3 fails. Its data model is that of its own editor |
| 5 | `prosemirror-suggestion-mode` | Suggestions with accept and reject | 1.0.79, one maintainer on npm; its licence was not read | **Rejected** on rule 3 |
| 6 | Snapshots in `y-prosemirror` (the same code is in `@tiptap/y-tiptap`) | Draws what was added and removed between two states of the shared document | The stable `y-prosemirror` is 1.3.7 of 2025-07-03; Scorecard 4.3 (2026-11-23). It needs garbage collection off, so every shared document keeps all deleted content; editing is off while it shows; it cannot accept or reject one change. Its author wrote in 2020 and 2021 that it was made for a demonstration and would be rewritten | **Rejected** for proposals |
| 7 | Attributions in Yjs 14, with `@y/prosemirror` 2 | Suggestions and version differences inside the shared document itself, with accept and reject. Shown at FOSDEM on 2026-02-01 as funded work in progress | Not released: `@y/y` is at 14.0.0-rc.30 (tag `beta`; `latest` is rc.7) and `@y/prosemirror` at 2.0.0-15. `@tiptap/y-tiptap` 3.3.1 and `@hocuspocus/server` 4.9.0 ask for `yjs` 13. Its notes say a schema must be relaxed and audited before adopting it | **Not available today.** The direction to watch (D36) |
| 8 | TipTap's tracked-changes extension | Suggestions for TipTap | `@tiptap-pro/extension-tracked-changes` 0.14.4, a paid package | **Out**: there is no budget |
| 9 | The change tracking of ProseMirror's own example | Commits, a map of who wrote what, reverting one commit | Its page says a complicated revert can be unintuitive. It works on steps, which do not exist once Yjs carries the changes | **Rejected** |

Three facts read in the source of `@tiptap/y-tiptap` 3.3.1, which decide the format. They were read, not run; wave SG2 proves each with two browsers.

1. **A block or an item in a line carries no marks through the shared document.** The binding writes a non-text node's attributes and children and nothing else. So a proposal on anything but text must be an attribute.
2. **A mark is stored under its name, unless it may overlap itself; then it is stored under the name with a hash.** The service (`collab/document.mjs`) and the browser's cleaner (`shared-clean.ts`) both take that key as the mark's name. So a proposal mark must not overlap itself, or it would be removed by every browser and refused at every store.
3. **Text with a mark the browser's schema does not know cannot be built, and the binding then deletes that text from the shared document for everyone**, unless it is told to report instead. The editor's configuration (`Collaboration.configure` in `editor.tsx`) names no such option; whether TipTap sets one by itself was not checked, so wave SG2 sets it on purpose and tests it. Kenwerk's own cleaner would remove the unknown mark first. Either way an old browser tab would destroy proposals: every addition would become plain text and every removal would be undone, or the paragraph would go. So an old tab must never get such a text (section 4.8).

### 4.2 The choice

Our own extension of the editor, on ProseMirror's transform module, with the proposals stored in the working text as three marks and one attribute.

- **Why our own code, under the rule "never hand-write an important part when a widely used, maintained module does the job":** no such module exists. The one open-source module that does this job fails the rule and cannot carry blocks through Kenwerk's shared draft; the one that will do it inside Yjs is unreleased. What we write is not cryptography or a protocol: it is editor behaviour, and it can be proven, because suggest mode has one law that a test can check on any document and any edit (section 4.4).
- **Why in the text and not beside it:** a proposal must move with the words it belongs to while several people type. In the shared draft the words are Yjs items, and a mark on them moves with them without any code of ours. A list of changes beside the text, anchored by positions or quotes as comments are, would have to be mapped through every keystroke of every person and would drift.
- **What is hard, and how the plan answers it.** People who tried this report many edge cases in turning an edit into marks that cancel out cleanly when rejected. So: the first build wave is a spike with a gate (SG2); the set of changes that become a proposal in place starts small, and everything else is a replacement of a block or is refused in words (section 2.2); and the law of section 4.4 is tested with generated edits.

### 4.3 The format

Three marks, on text only. Each excludes itself, is not extended by typing at its edge, and is left out of the clipboard.

| Mark | Attributes | Meaning |
|---|---|---|
| `proposedInsertion` | `id`, `by` | This text is proposed to be added |
| `proposedDeletion` | `id`, `by` | This text is proposed to be removed |
| `proposedFormat` | `id`, `by`, `was` | The marks of this text are proposed to change; `was` is the list of marks it had before, at most ten, each one a mark the gate allows |

One attribute, `proposal`, on every node that is not text: blocks, and items in a line such as a mention or a status mark.

| `change` | Other fields | Meaning |
|---|---|---|
| `insert` | `id`, `by` | This node is proposed to be added |
| `delete` | `id`, `by` | This node is proposed to be removed |
| `attrs` | `id`, `by`, `was` | The settings of this node are proposed to change; `was` holds the attributes it had, and for a paragraph or a heading the type it had |
| `split` | `id`, `by` | The break before this block is proposed: rejecting joins it to the block before |
| `join` | `id`, `by` | The break before this block is proposed to go: accepting joins it to the block before |

`id` is a UUID made in the browser, as a task's id is. `by` is the id of a person, never a name. A replacement and a move use one `id` on both halves. A text run holds at most one mark of each of the three kinds; an addition by one person with a removal by another on top is two marks of different kinds and is allowed.

A paragraph in which one word is proposed to be replaced:

```json
{"type": "paragraph", "content": [
  {"type": "text", "text": "The meeting is on "},
  {"type": "text", "text": "Monday", "marks": [{"type": "proposedDeletion", "attrs": {"id": "0193…a1", "by": "0192…7c"}}]},
  {"type": "text", "text": "Tuesday", "marks": [{"type": "proposedInsertion", "attrs": {"id": "0193…a1", "by": "0192…7c"}}]},
  {"type": "text", "text": "."}
]}
```

`SchemaVersion` stays 1: everything that was valid stays valid, as for every addition so far (DAT-080).

### 4.4 The gate and the two resolvers

- **Two gates.** `document.Normalize`, the gate of everything, **refuses** the three marks and the attribute, as it refuses any unknown mark. A second entry, the working gate, accepts them, checks them, and is called from exactly three places: saving a draft, storing the shared draft, and sharing proposals. A new place that stores a document gets the refusing gate unless someone chooses otherwise, and a test lists the callers of the working gate.
- **What the working gate checks.** `id` and `by` are UUIDs. Every mark in a `was` list passes the cleaner of marks, so a link in it passes `SafeHref`; a `was` list may not hold a proposal mark. The attributes in a `was` of a node pass that node type's own cleaner, and a type in it is `paragraph` or `heading`. `change` is one of the five words. `split` and `join` sit only on a block that has a block before it. Not more than 2,000 proposals. Content inside a proposal is ordinary content under the ordinary allow-list: an added image is checked as any image.
- **Before a version is written,** `document.ForPublish` takes the open proposals out (the text without them), and the result passes the refusing gate again. `appendVersion` refuses a document that still holds one, so a caller that forgot cannot store it.
- **Two resolvers, one law.** The browser resolves when a person accepts or rejects; Go resolves at publish and for the API. Both follow the table of section 2.5 and the same repair rules: a container left without the children it needs goes with them; a columns block left with one column is unwrapped; a table cell left empty gets an empty paragraph; an empty document gets one. They share one set of cases in `internal/document/testdata/proposals/`: a text, the decisions, and the result. Go must give the result exactly, and so must the browser; and a browser test loads every result Go gives into the editor's real schema and checks it, because Go's allow-list is looser than the schema about what a block must contain.
- **The law of suggest mode,** tested with generated documents and edits in the browser: for any text T and any edit E made in suggest mode, rejecting everything gives T, and accepting everything gives what E alone would have given. A second law for the gate, as a fuzz target in Go: whatever the working gate accepts, both resolvers' results pass the refusing gate.

### 4.5 Editing together

- A mark on text is a formatting of Yjs items and moves with them. The attribute is an attribute of the shared element. Neither needs a change to the service, which knows no schema.
- **Undo** stays per person (`yUndoPlugin`). A rewritten edit is one step for undo, as a block command is. Undo of one's own proposal removes it; undo of one's own decision brings the proposal back. Nobody undoes another person's act.
- **Two people at once.** The shared document merges by itself, and these are the outcomes a person can meet:

| At the same moment | Result | Said where |
|---|---|---|
| One person proposes to remove words, another types inside them without suggest mode | The typed words are inside the proposed removal, struck through, and the typist sees that at once | The card of the removal |
| One accepts an addition, another rejects it | The words are removed: a removal wins over a change of marking | Both see it; the record holds both decisions, and the proposal counts as rejected. Only within ten minutes of the first: later, a final decision stays |
| One accepts a removal, another rejects it | The words are removed | The same, and the proposal counts as accepted |
| Two people propose different formatting on the same words | The second is refused in their editor, if the first has arrived; if both were sent at the same moment, one mark wins and the other person's change is not there | The loser sees their formatting gone and can propose again |
| A person offline makes proposals and comes back | They merge as their typing does | |

- **Size.** Removed content stays in the working text until decided, so a page near 5 MiB cannot take many removals; the editor says so when the limit is near, as it does today for any text.
- **The shared document keeps garbage collection on**, as today. Nothing in this design needs deleted content to be kept.
- **The binding is told to report content it cannot build instead of deleting it** (wave SG2), and the editor then shows one line and stops typing into that block. This is a second line of defence for every kind of content, not only proposals.

### 4.6 Storage

**`page_proposals`** (wave SG2): the index of the proposals of a page, and their record once decided.

| Column | Holds |
|---|---|
| `id` | The id of the proposal, the same as in the text |
| `origin_instance_id`, `page_id`, `space_id` | As on every content row; the row goes with the page |
| `author_id`, `created_at` | Who made it and when, written by the server |
| `via` | For a proposal made through a credential: its kind, its id and whether it is an assistant's, as the audit log writes `via`. Empty for one made in the editor. It is what lets an assistant withdraw its own suggestions and nothing else (D50) |
| `kind` | `insert`, `delete`, `replace`, `format`, `attrs`, `structure`, `move`, `title` |
| `state` | `open` (in the working text), `waiting` and `unplaced` (made outside the editor, SG7), `accepted`, `rejected`, `withdrawn`, `closed` (gone from the text with no recorded decision), `dropped` (left out when someone published over shared proposals, SG5) |
| `before`, `after` | The first 300 characters of what it removes and adds, for the panel, the API and notifications |
| `payload` | For `waiting` and `unplaced` only: the proposed fragment, a document that passed the refusing gate |
| `note` | For an imported proposal: the name written in the file, at most 100 characters |
| `decision`, `decided_by`, `decided_at`, `closed_by` | The outcome. `closed_by` holds the people who were editing when a proposal vanished without a recorded decision, up to a hundred |
| `announced_at` | When its notification went out |

Indexes: `(page_id)` for the states `open`, `waiting` and `unplaced`; `(author_id, created_at)`; `(announced_at)` where it is null and the state is `open`.

**How the index follows the text.** At every store of working text that the server can see (the shared draft at each store; a draft when its proposals are shared), in the same transaction:

1. An id in the text with no row gets one. Its author is the `by` of the text, **if** that person is the caller (a draft) or one of the people the service saw change the document since the last store (the shared draft) and may edit the page. Otherwise the store is refused, as any document that fails the gate is.
2. An id whose row has another author than the text says is refused. So is the id of another page.
3. A row that is open and whose id is no longer in the text is closed: with the decision the browser reported for it, or as `closed` with the people who were editing.
4. A closed row whose id is in the text again is open again, and that is audited. It comes back through the Undo of the person who closed it, so that person, or the author, must be among the people editing; otherwise the store is refused. There is no limit in time, so an Undo in a tab that stood open for a day works. Once the row was removed after 90 days, the id counts as new, and rule 1 holds.
5. A row that waits (a proposal made outside the editor, section 2.13) whose id is in the text is open from then on. Its author stays the one of the row, and the text must name the same person.
6. `before`, `after` and `kind` are rewritten only when they changed.
7. While the part is off, a store that brings a new id is refused: what is stored is kept, and nothing is added.

**`page_proposal_texts`** (wave SG5, only used without the editing service): `page_id`, `base_version`, `generation`, `title`, `document`, `updated_by`, `updated_at`: the published text with the shared proposals in it. `document` is null when nothing is shared (D74). It can hold accepted words and no proposal, until a version has them (D118, D121). `drafts` gains `proposal_generation`, the generation a draft started from, and `proposal_decisions`, what its writer decided (D75). `page_proposals` gains `shared_generation`, the generation that brought the words a proposal has (D77).

Decided rows are removed after 90 days by a worker's task (D22). Comment threads on them keep their own quote and stay.

### 4.7 Search

Search indexes the current version only (DAT-096), so it never holds a proposal, and that does not change: a proposal is not findable by anyone until it is accepted and published. There is no search inside open proposals in the first release (D23); the panel lists them all.

### 4.8 A rolling upgrade, a rollback, and old browser tabs

- **Nodes.** The release that brings wave SG2 reads and keeps proposals and writes none. The part `suggest_mode` joins `partsHeldForOlderReleases`, so it cannot be turned on while a node of an earlier release runs. Wave SG3, the first that writes a proposal, **must not be in the same release as SG2**; the release checklist gets that line. Then a rollback by one release, which is all the policy promises, always lands on a release that keeps proposals.
- **The editing service** knows no schema, so any release of it carries proposals. The upgrade test gains its first case across releases for the service: a shared draft with proposals stored by release N+1 is loaded and stored by the service of release N unchanged.
- **Browser tabs.** A tab can be older than any node. So every route that hands out or takes working text carries a **format level**: the socket to the service (in the ticket), the reading and saving of a draft, and the loading of the editor. Level 2 means "knows proposals".
  - A browser that does not state level 2 gets no socket and no working text, and cannot save a draft, **for a page whose working text holds a proposal, whatever the switch says, and for every page while the part is on**. It is answered `409 reload_needed`. The first half protects proposals that are kept while the part is off; the second covers the seconds between a first proposal and the store that makes it known.
  - Turning the part on makes the service ask about every open ticket again at once, as a change of permissions does (ARC-115). A ticket without level 2 is refused, and that tab's connection ends before any proposal can exist.
  - A new bundle that is refused offers its reload (spec 041). An old bundle shows what it shows today when a connection ends.
  - An installation that never turns the part on has no page with a proposal, so nothing changes for its old tabs.
- **Turning the part off** while proposals exist keeps them: the working gate keeps accepting what is stored and refuses a new one (section 4.6, rule 7), the editor shows them read-only with one line, publishing leaves them out as always, the routes answer `experimental_off`, and the format level still guards every page that holds one. Turning it on again brings everything back (promises, decision 6).

### 4.9 Changing the working text from the server

A decision that comes through the API has no browser (built in wave SG6; a proposal made through the API follows in SG7). The server applies it in Go, on JSON, with the resolver of section 4.4. All of a request holds or nothing does (D107). Where the text lives decides how:

| Where the working text is | What the server does |
|---|---|
| **1.** No editing service: the page's shared proposals (SG5) | One transaction: lock the page and the shared text, resolve, pass the gate, write, raise the generation, record. When no proposal is left but accepted words are in no version yet, the text stays shared until somebody publishes it (D118, D121). A person whose draft started from an older generation is told at their publish |
| **2.** The shared draft, and **no browser is connected** | The API asks the service for the document as JSON and a mark of its state; resolves; passes the gate; and hands the service the new text, on condition that the state is still the same and still nobody is connected. The service changes the text **inside the existing Yjs document** (D104) and stores it, with the decision that the API sealed. One transaction of the API keeps the text and records the decision, with the rights and the credential of that moment (D106, D123). If the state changed, the API tries once more, then answers as the next row |
| **3.** The shared draft, and **somebody is editing** | `409 being_edited`. A proposal made through the API will be kept as `waiting` instead (section 2.13), so making one never fails for this reason |
| **4.** The editing service is installed and **gives no usable answer** | `503 editing_service_unreachable`. When the answer to a store got lost the decision may have been made, so the refusal says to list the proposals first (D109) |
| **5.** The editing service is installed, but the page still has only the shared proposals of case 1, or a shared draft that only repeats a version | The server decides in the shared proposals and fills the shared draft with the result, as the first browser would (D108) |
| **6.** The shared draft has words of its own, and a named proposal is only in the shared proposals of case 1 | `409 not_in_the_text` (D116) |

**The seal.** The decision travels with the new text through the service, which can neither read nor change it. It holds who decides, through which credential or approval, the spaces of that credential, the ids, a hash of the decided text and an end, 8 seconds later on the clock of the database. It opens for one page only. The transaction that stores it stops any statement that waits past the end, and reads the clock again as its last statement. The service waits 12 seconds, so when it lets people in again nothing can be kept any more.

**Order of locks:** the credential of the request (only in the store of a decision, D123), page, shared draft, live document, shared proposals, rows of `page_proposals` by id and all in one statement, comments, audit chain. No lock is held while the API waits for the service.

Why the service does not apply single changes itself while people type: it knows no schema, and a change that removes a block can leave a list or a table in a shape the editor cannot build, which the binding answers by deleting content for everyone (section 4.1, fact 3). Replacing the text while nobody is connected has no such risk: it comes from the gate, the conformance test of section 4.4 proves the editor can build it, and typing that was not stored yet is stored first. What a tab that was offline typed is kept but in three places (D113). The two requests of the service use the token and the port that `/recheck` uses. The [plan of the wave](105-suggest-mode/01-sg6-plan.md) holds the steps of the service and what was measured.

If assistants turn out to need decisions while people edit, a later wave can let a connected editor apply a waiting decision, as it places a waiting proposal. It is not planned (D35).

## 5. The API and MCP

Every route goes through `httpapi.Router` with its rule and has one scope in `routeScopes`. All are relative to `/api/v1` and answer `404 experimental_off` while the part is off. The column **Asks** says whether the route is in the approval class of spec 096, which `routes.txt` and `openapi.json` print as `ask` (section 5.1).

### 5.1 The routes

| Route | Rule | Scope | Asks | Wave | What |
|---|---|---|---|---|---|
| `GET /pages/{id}/proposals` | object:`page.edit`; from SG8 object:`page.suggest`, and the module then shows every proposal to a person who may edit and only their own to anyone else | `content:read` | no | SG3 | `state` (`open`, `decided`, `outside`, `all`), `author_id`, `limit` (at most 500), `offset`. Answers `{"proposals": [...], "total": n, "open_limit": 500}` |
| `POST /pages/{id}/proposals/decisions` | object:`page.edit` | `content:write` | **`ask`**: an assistant's credential asks; a script's token runs it | SG3 (record), SG6 (applied by the server, and the `ask`) | `{"accept": [ids], "reject": [ids], "withdraw": [ids]}`, or `"all"` in place of one list, with `author_id` to narrow it. `"all"` is every open proposal of the working text that no other list names; for `withdraw`, one's own. With `"applied": true` a signed-in browser reports what it did in the editor, and the server records it; a credential that sends `applied`, and a run that came from a pending action, gets `400 applied_from_a_browser_only` (section 5.2). Without it the server applies the decisions (section 4.9), which counts against the person's limit for heavy work (D117). An approved request decides only about the words it was asked about (`409 proposals_changed`, D122). Answers `{"accepted": n, "rejected": n, "withdrawn": n}` |
| `GET /pages/{id}/proposals/text` | object:`page.edit` | `content:read` | no | SG6 | The working text as it was last stored (D111): `as=marked` (with the proposals; needs `level=2`), `as=proposed` (all accepted) or `as=current` (without them). Answers `as`, `title`, `base_version`, `document` and `stored_at`. A page without a working text gives its newest version |
| `POST /pages/{id}/proposals` | object:`page.edit` in SG7; object:`page.suggest` from SG8 | `content:write` | **no**, also for an assistant | SG7 | `{"base_version": n, "document": {...}, "title": "...", "note": "..."}`: the whole text as the caller would have it. Answers `201` with the proposals made and whether each is placed, waiting or not placed |
| `DELETE /pages/{id}/proposals/{proposal}` | object:`page.edit` until SG8 (D112); the module asks that the caller is its author, and of an assistant, from SG7 on, that the proposal was made through an assistant's credential. Until then an assistant is refused | `content:write` | no | SG6 | Withdraws one's own proposal, through the same cases as a decision (section 4.9). `404` for someone else's |
| `PATCH /pages/{id}/proposals-closed` | object:`page.edit` | `content:write` | no | SG8 | Closes or opens the page for proposals from people who may not edit it |
| `GET /me/proposals` | authenticated | `content:read` | no | SG8 | The caller's own proposals on every page, with what became of them |
| `GET /pages/{id}/proposals/shared` | object:`page.edit` | `content:read` | no | SG5 | The shared text where the editing service is not installed: `generation`, `base_version`, `title`, `document` (null when nothing is shared), `also_typed_together` (D82) and `unpublished_words` (D121; for a text the service left, any words that no version has). Takes `level`, as a draft does |
| `POST /pages/{id}/publish` (exists) | object:`page.edit` | `content:write` | no | SG3, SG5 | Takes a text with proposals and publishes it without them. Without the editing service it also shares them, takes `proposal_generation`, `over_generation`, `only_proposals` and `proposal_decisions` from a signed-in browser only (D80), and answers `"published": false` when only proposals were shared. Refused to an assistant under Assistants only propose |
| `PUT /pages/{id}/draft` (exists) | object:`page.edit`; from SG8 also `page.suggest`, for a private copy | `content:write` | no | SG2 | Takes and keeps a text with proposals, with `level` |
| `POST /pages/{id}/comments` (exists) | object:`comment.add` | `content:write` | no | SG4 | An anchor of kind `proposal` with the proposal's id; the module asks that the caller may see the proposal |
| The settings of a space (exists) | `space.administer` | `spaces:manage` | no | SG4 | `edits_start_as_proposals` |
| `PUT /admin/settings/assistants` (exists) | session-only, administrator | `admin:write` | `ask`, for every credential, as every change of Administration (ADR-053) | SG7 | `assistants_propose_only`. Turning it on lets less through and is an ordinary change. Turning it off lets more through, so it goes through the guarded route `…/assistants/confirmed`: a system administrator, a fresh login and a second factor (specs 076 and 096) |

A proposal in an answer: `id`, `kind`, `state`, `author` (`id`, `display_name`, `active`), `created_at`, `before`, `after`, `comments`, and once decided `decision`, `decided_by`, `decided_at`. A person who may not edit the page gets these for their own proposals only, with `decided_by` as a name they may see or left out (NAV-059).

### 5.2 Assistants and the approval class of spec 096

Wave MC5 of spec 096 (its decisions D44 to D68, ADR-053) built pending actions: a route marked `ask` in the router's table does not run for an assistant's credential; the request is kept for ten minutes as a pending action, the credential gets `403 approval_required` with the address of the approval page, and the request runs once, as the session of the person who approves it there. This spec fits that as follows.

| Act through an assistant | In the approval class? | Why |
|---|---|---|
| **Suggesting** (`POST …/proposals`) | **No** | The class holds what reaches outside a space or cannot be undone (spec 096, D7). A proposal changes nothing a reader sees, stays on its page, and is undone by withdrawing or rejecting it. It also could not be in the class: a pending action holds one JSON body of at most 64 kB (spec 096, D47), and a page is larger. And it needs no second approval: every proposal already waits for a person, in the text, in full |
| **Accepting and rejecting** (`POST …/proposals/decisions`) | **Yes**: the route joins `approvalRoutes` | Rejecting removes unpublished work of other people for good; accepting changes the text they look after; a page's own text can tell an assistant to do either |
| **Withdrawing** (`DELETE …/proposals/{proposal}`) | No, with a rule in the module (D50) | The router's table decides per route, not per proposal. An assistant must be able to take back or replace its own suggestion without bothering its person; what its person made by hand it cannot touch |
| **Reading** | No | Reads never ask |
| **Publishing, restoring, renaming** under Assistants only propose | No: refused with `proposals_only` | Asking would not work for a page of more than 64 kB, and the proposal is the better approval for words (D51) |
| **Changing Assistants only propose** | Yes, for every credential | It is a change of Administration (spec 096, D45) |

How a request to decide behaves in the approval class (D49):

1. **Who asks.** The route is not session-only, so only an assistant's credential asks (a token made For an assistant, or an app's connection). A script's token decides directly, as it shares and publishes directly today (spec 096, D45).
2. **Checked before asking** (spec 096, D46): the limits of the credential, the scope `content:write`, its space limit, and the instance's switch for assistants. While the part `suggest_mode` is off, the route answers `experimental_off` and no pending action is made (D110). The right to edit the page is checked when the action runs, by the module, with the person's rights of that moment.
3. **The body names the proposals, and reports nothing.** An assistant's request must list the ids to accept and to reject; `"all"` is refused for it with `400 name_the_proposals`. The person then approves exactly the proposals they were shown, not whatever exists ten minutes later. A body from any credential that holds `applied` is refused with `400 applied_from_a_browser_only`. The route hands the router this check of its body, so it runs **before** the pending action is made: nobody is asked to approve what cannot run (the sense of spec 096, D46), and no `applied` is ever stored in a pending action. 500 ids fit well inside 64 kB, and no field of the body has a name that a pending action refuses as a secret (`code`, `password`, `secret`, `token`).
4. **The approval page** (`/pending/{id}`) shows Kenwerk's words for the route from `en.json` ("Accept and reject proposals on a page"), the name of the page read with the person's own rights, how many proposals would be accepted and how many rejected, and the reason the assistant gave, under its own heading (spec 096, D54, D55). The name of the page leads to its Proposals panel, where the person reads them. The waiting request keeps a fingerprint of their words and of the block around them, so what is approved is what the person could see there (D122). Once the approval page shows previews of modules (planned for MC6), it lists the named proposals with author, kind and excerpt.
5. **The run** is the approving session inside the limits of the credential that asked (spec 096, D50). It is still a credential's request and never a browser's report: the handler tells a run that came from a pending action from a browser's own request, by the mark the approval sets on it, and refuses `applied` on such a run whatever the stored body holds. Without that, an assistant could have a decision recorded that was never applied, because the approved request arrives as a signed-in session. So the server applies the decisions as section 4.9 says. If people are editing the shared draft at that moment, the run answers `409 being_edited`; if a named proposal is no longer open, `409 proposal_closed`; if its words changed since the assistant asked, `409 proposals_changed`. Nothing changes then, the approval page shows why, and the answer is kept as the result for the credential, and nothing is tried again (spec 096, D51, D57). The assistant may ask again.
6. **The record.** `proposal.accepted` and `proposal.rejected` carry the asking credential's `via` with `approved_in_session` and `pending_action_id`, as every approved run does, beside the events of the pending action itself.
7. **Limits.** Asking counts as a change against the limits of an assistant's token, and a person has at most 20 pending actions open (spec 096, D66). Making proposals counts as a change too.

### 5.3 Refusals

| Code | When |
|---|---|
| `404` | The page does not exist for the caller; or the proposal is not theirs to see |
| `403 forbidden` | The caller may view the page and lacks the right the route needs |
| `403 approval_required` | An assistant asks to accept or reject: the request waits as a pending action for its person's approval, and the answer names its address |
| `400 name_the_proposals` | An assistant asks to accept or reject `"all"` |
| `400 applied_from_a_browser_only` | A credential, or a run that came from a pending action, reports decisions as already applied |
| `403 not_an_assistants_proposal` | An assistant asks to withdraw a proposal its person made in the editor |
| `403 proposals_only` | An assistant asks to publish, restore or rename while Assistants only propose is on |
| `409 proposal_closed` | An id in the request is no longer open; nothing is changed |
| `409 proposals_changed` | An approved request names a proposal whose words, or the block around them, changed since it was asked, or a request that kept no fingerprint. Read the proposals again and ask again (D122) |
| `409 version_conflict` | `base_version` is not the current version: read the page again |
| `409 being_edited` | The server would have to change a shared draft that people are editing, or its text changed twice under the request |
| `409 too_much_at_once` | Applying the decisions would keep the editing service from everybody else for too long (D120). Name fewer, or decide in the editor |
| `409 not_in_the_text` | A named proposal is open, but not in the text people work on now (D116) |
| `409 decisions_come_with_the_text` | A browser reports decisions where the editing service is not installed (D80) |
| `429 too_many_requests` | More decisions by the server in a minute than a person may ask of heavy work |
| `503 busy` | More decisions wait for the editing service than the node has places for (D117) |
| `409 too_many_proposals` | The page holds 500 open proposals |
| `409 proposals_closed` | The page or the space takes no proposals from people who may not edit |
| `409 reload_needed` | The browser does not state the format level |
| `422 document_refused` | The text does not pass the gate |
| `503 editing_service_unreachable` | The service is installed and gives no usable answer, or its store failed. List the proposals before trying again |

### 5.4 MCP

The catalogue of spec 096: each tool is requests of the routes above with the credential and nothing more, and the router's table decides what asks, for `kenwerk mcp`, `/mcp` and the API alike (spec 096, D44).

| Tool | Route | For an assistant | Hints |
|---|---|---|---|
| `list_proposals` | `GET …/proposals` | Runs | `readOnlyHint` |
| `get_page_with_proposals` | `GET …/proposals/text` twice, `GET …/proposals` | Runs. It gives the text without the proposals and the text as proposed, both as Markdown and in parts of 200 kB, and the first 100 open proposals. There is no syntax for a proposal inside the Markdown. When the text was stored again between the two reads, it says so and gives neither | `readOnlyHint` |
| `suggest_page_changes` (SG7) | `GET /pages/{id}`, `POST …/proposals` | **Runs without asking.** It takes Markdown and the version that was read, as `update_page` does. Its description says that this, not `update_page`, is the way to change a page that other people look after | none |
| `decide_proposals` | `POST …/proposals/decisions` | **Asks.** The tool sends the request with the ids it names, to accept or to reject, and an optional `reason`; the router makes the pending action. A client that declared URL-mode elicitation is sent to the approval page, any other gets the address as a tool error; the outcome comes through `get_pending_action` (spec 096, D55 to D57) | `destructiveHint` |
| `withdraw_proposal` (SG7, D112) | `DELETE …/proposals/{proposal}` | Runs for a proposal made through an assistant's credential; refused for one made in the editor | `destructiveHint` |

`describe_api` lists the routes as it lists every route, with `ask` read from `openapi.json`, and `call_api` reaches them under the same rules. `update_page` answers `proposals_only` under that setting and names `suggest_page_changes`. Nothing of this needs a tool on the never list: no route here is `scope:none`.

## 6. Screens

Everything is built from the frames, components and tokens of `docs/design/README.md`. Nothing here adds a colour, a font size or a kind of button. Three additions change the arrangement of the editor that the product owner decided (EDT-165, EDT-168): two tools in the row and one lozenge in the strip. They are decided here on the product owner's behalf, shown with before and after pictures in wave SG3, and are question 7.

### 6.1 The editor

- **The row of tools.** After undo, redo and History, in the same group: **Suggest changes**, a toggle (`aria-pressed`; active as every active tool, an accent icon on the accent tint, EDT-171), and **Proposals**, which opens the panel and carries the number of open proposals as the bell carries its number. Both are icons with their name on hover and focus. They are a group of their own, apart from History, and fold into More before History does (D12, decided at gate G3), as the rule of EDT-007 says; in More, Suggest changes is an entry with a tick while it is on, and Proposals an entry with its number in words.
- **The strip.** While Suggest changes is on, the lozenge **Suggesting** follows the title, after Unpublished changes. It is words, so the mode shows without colour and at every width.
- **The title.** While suggesting, the title field is read-only, with one muted line under it (until wave SG7).
- **Tools that do not work while suggesting** (section 2.2) stay in their place, inactive, with the line that says why, as a button whose form is incomplete does (ADM-094).
- **The part is on and the installation has no editing service:** Suggest changes works as with it, and people take turns (section 2.12, D84).

### 6.2 Proposals in the text

| What | Look | From |
|---|---|---|
| Added text | `--color-added`, underlined | The comparison of versions (`.diff-ins`) |
| Removed text | `--color-removed`, struck through | `.diff-del` |
| A formatting proposal | A dashed underline in `--color-muted` | A new class, existing tokens |
| An added, removed, changed or moved block | The frame of a changed block with the word Added, Removed, Changed or Moved beside it | `.diff-block`, `.diff-label` |
| A paragraph break added or removed | A small turned arrow at the place, on the added or removed colour, with its name for screen readers | A new line drawing in `icons.tsx` |
| The author, in the margin | A short bar in the author's tint (`--color-tint-1` to `-4`, as their picture) at the end side, level with the proposal, on screens wide enough for a margin | Existing tokens |
| The proposal with the cursor | Its marks get an outline in the accent, as a match in Find has an outline | Existing |

Text on the added and the removed colour must pass 4.5:1 in both themes; `check-design.mjs` gets the pairs if it does not hold them yet.

### 6.3 The card of a proposal

A small floating card under the proposal (above it when there is no room), in the look of the floating bars of the editor: a bar in the author's tint on its start edge; the author's picture and name and the time on one line; one or two lines that say what it does, with removed words struck through and added words underlined; then the buttons **Accept**, **Reject** (or **Withdraw**) and **Comment**, as normal buttons. None is primary, because Publish is the one primary action of the editor. Alt F10 reaches the card from the text and Escape leaves it, as for the other floating bars. On a touch screen and below 50rem it is a sheet from the bottom, as a comment thread is (COL-021).

### 6.4 The Proposals panel

The panel is built as `EditHistoryPanel` is: at the end side under the bars, over the sheet, with its own scrolling.

- Title row: **Proposals** and Close.
- `Tabs`: Open, Decided.
- A row of two buttons that show their value in words: **By: Everyone** (a `Menu` of the people with open proposals) and **Preview** (a `Menu`: As proposed, Without proposals).
- The list. A row: picture, name and time; the kind in words; up to two lines of text; Accept, Reject or Withdraw as `ghost` buttons; Comment with its number. The row of the proposal with the cursor is the current item (tint, rounded, a short accent bar on its start edge, NAV-144). The list is one Tab stop with the arrow keys, and Enter goes to the proposal in the text.
- A foot under a line: **Accept all** (normal) and **Reject all** (`danger`), each through a `ConfirmDialog` that repeats the action on its button and names the number and the person.
- States: `Loading`; `ErrorNote`; the two empty sentences of section 2.4.

### 6.5 The publish step

When the text holds open proposals, `PublishStep` gains one part above its actions: a line that says how many are open, and for a person who may decide a `ChoiceTiles` of three: **Leave them open**, **Accept all, then publish**, **Reject all, then publish**. Without the editing service, when only proposals differ, the primary button reads **Share proposals** and the summary field is left out.

### 6.6 The published page

Under the byline, where the notes for editors stand: one muted line with the number of open proposals, a link to the editor with the panel open. It is absent for anyone who may not edit the page.

### 6.7 Settings

- **Space settings**, in Statuses and approvals (SPC-140), which holds the rules for pages, under a sub-heading of its own: a `Switch` **Edits start as proposals** with one muted line ("The editor of every page here opens with Suggest changes on. A person who may edit can turn it off."). It applies at once, as everything in that section does (PAG-136).
- **Administration, Organising:** the part in the list of experimental parts (ADM-154), with one line on what turning it on means and that it cannot be turned on while an older release is still running.
- **Administration, Security, Assistants** (SG7): a switch **Assistants only propose**, with one line.

### 6.8 For a person who may only suggest (SG8)

On a page they may view and not edit, **Suggest changes** stands where Edit would stand. It opens the editor on their private copy of the published text, with the lozenge Suggesting and no switch. The one primary button is **Send proposals…**, which opens a step with the number of proposals, an optional note to the editors, and Send. The strip has no Publish. Your account gets a list **My proposals** with the page, the kind, the date and what became of each.

### 6.9 Small screens, right to left, light and dark

- **At 360 pixels:** the row of tools folds into More, and the lozenge keeps the mode in view. There is no margin, so no author bars; the card is a sheet from the bottom; the panel is a sheet over the full width; the marks in the text are the same.
- **Right to left:** only logical properties, so the author bar, the panel and the card mirror by themselves. The break mark is mirrored with the other icons that have a direction (`layout.css`). Removed and added text follow the direction of their block.
- **Light and dark:** every colour is a token with both values.

### 6.10 Pictures

New pictures in `web/e2e/0-design.spec.ts`, each in light, dark, narrow and right to left: `editor-suggesting` (a page with an addition, a removal, a replacement, a formatting proposal, an added block and a removed block, by two authors), `editor-proposal-card`, `editor-proposals-panel`, `editor-proposals-panel-empty`, `editor-proposals-decided`, `publish-step-proposals`, `page-proposals-line`, `space-settings-proposals`, and in later waves `editor-share-proposals`, `editor-proposals-outside`, `suggest-send`, `account-my-proposals`. Every picture is looked at before it is committed.

## 7. Load budget

The house rule (ARC-233, ARC-238): state the budget per class of work, leave room for four times the database work, and claim nothing that was not measured. **Nothing here was measured.** The numbers are statements per request, read from the design; wave SG3 measures them.

| Work | Class | Today | With suggest mode |
|---|---|---|---|
| Reading a page, for a reader | Reading | The budget in `query_budget_test.go` | **Unchanged: no statement more** |
| Reading a page, for a person who may edit it | Reading | The same | The same for the page. The line with the number is one more request, made after the page shows: one count on an index of open proposals by page |
| Autosave of a private draft | Saving | One statement | Unchanged. A draft's proposals are not indexed until they are shared |
| A store of the shared draft (every 2 to 10 seconds per page while people type) | Saving | The gate and one statement | The gate walks the text once, as today, and collects the ids on the way. **One read more** (the open ids of the page, from the index, at most 500 rows), and only when the part is on. Writes only in a store that changes proposals: one statement for the rows, one audit and one outbox insert |
| Publishing | Saving | As today | One pass of the resolver over the text, one read of the index, at most two writes |
| Opening the panel | Reading | | One list of at most 500 rows by page, with the names from `users` in the same statement (a display column of another module, ARC-027; it joins the list of `boundary_list_test.go`) |
| A decision in the editor | Saving | | One request per press, or one for Accept all: one statement that notes the reported decisions |
| A decision or a proposal through the API | Saving | | The resolver over the text, and what section 4.9 lists. Rare |
| Announcing proposals | Worker | | Every five minutes, one read on the index of proposals not yet announced, at most 200 rows a run, then the usual fan-out |
| Removing decided rows after 90 days | Worker | | Once a day, in batches |

- **Storage.** A row of `page_proposals` is about 1 kB; a page holds at most 500 open ones. Without the editing service, a page with shared proposals holds one more copy of its text.
- **At 5,000 people.** The hot path that changes is the store of the shared draft: one indexed read per store. The reading path of readers does not change at all. Before any claim, wave SG3 adds a scenario to the load test of `scripts/load/`: people typing in shared drafts that hold proposals, with the store's 95th percentile compared with and without the part, on the real-data dump. If the read costs more than a tenth of the store, the index is read only when the gate found a proposal or the page had one at the last store (a flag on `collab_documents`).
- **The browser.** Rewriting an edit costs time per keystroke. EDT-150 measured about 10 ms a key on a page of 100,000 words; wave SG3 measures the same page with Suggest changes on and with 500 open proposals, and the budget is that typing stays under 16 ms a key in that test.

## 8. Audit events and events for other modules

Every one is written in the transaction of the change. No event holds a word of a proposal, a name, or the text of a page: ids, counts and kinds only.

| Audit action | When | Details |
|---|---|---|
| `proposal.made` | The server first sees proposals of a person: one event per store and author | `count`, up to 50 `ids`, `source` (`editor`, `api`, `import`) |
| `proposal.accepted`, `proposal.rejected` | A decision is recorded | `count`, up to 50 `ids`, `own` (how many were the decider's own), `applied_by` (`editor` or `server`). When an assistant asked and its person approved, the event carries the credential's `via` with `approved_in_session` and `pending_action_id`, as every approved run does (spec 096) |
| `proposal.withdrawn` | The author took one back | `count`, `ids` |
| `proposal.closed` | Proposals vanished from the text with no recorded decision | `count`, `ids`, the people who were editing |
| `proposal.reopened` | An Undo brought a closed proposal back | `count`, `ids` |
| `proposal.dropped` | Someone published over shared proposals (SG5) | `count`, `ids`, the authors |
| `proposal.put_back` | Someone published older words of shared proposals of others, which stay open (SG5) | `count`, `ids`, the authors |
| `proposal.not_placed` | A proposal made outside the editor fitted nowhere (SG7) | `count`, `ids` |
| `proposal.purged` | Decided proposals went after 90 days | `count` |
| `comment.resolved_with_proposal`, `comment.reopened_with_proposal` | Proposals with threads ended, or came back | `threads` |
| `space.updated`, `space.features_changed`, `settings.updated` | The space's setting; Assistants only propose; the part turned on or off | What changed, as spec 090 records it |

Every event made through a token names it in `via`, as today. A refusal because of a scope or an assistant is `token.refused`, as today.

Outbox events, for notifications and webhooks: `proposal.made` (page, space, author, count), `proposal.decided` (page, space, author of the proposals, decider, counts), `proposal.dropped`; and `proposal.announced` and `proposal.told`, which reach nothing but the notifications (D95, D96). A webhook gets ids, a type and a time, as for every event.

## 9. Migrations

All expand, each in its wave, numbered when it is built. None rewrites a table (OPS-072), and there is no contract migration.

| Wave | Migration |
|---|---|
| SG2 | `page_proposals` with its indexes and the grants of the application role |
| SG5 | `page_proposal_texts`; `drafts.proposal_generation` and `drafts.proposal_decisions`, nullable columns without a default |
| SG4 | `comments.proposal_id` with its index and its constraint; `page_proposals.outcome_told_at`, both nullable (0131); the index is made without a lock in a migration of its own (0132) |
| SG6 | `pending_actions.words`, a nullable column without a default (0146) |
| SG8 | The `perm_*` functions with `page.suggest`; `pages.proposals_closed`, a boolean with a constant default |

`collab_documents` does not change, unless the measurement of section 7 asks for its flag. No document is rewritten: a text without proposals is the same bytes as before.

## 10. Security

| Threat | What an attacker gets | Defence |
|---|---|---|
| **Content smuggled past the gate inside a proposal** | Nothing | A proposal is ordinary content under the ordinary allow-list, with three marks and one attribute that hold only UUIDs, one of five words, and "before" values that pass the same cleaners as live values (a link in a `was` passes `SafeHref`). The fuzz target of section 4.4 holds it |
| **Unapproved text reaches readers** | Nothing | A version cannot hold a proposal: `ForPublish` takes them out, the refusing gate runs again, and `appendVersion` refuses one that slipped through. Search, exports, public sites, bundles, mail and the indexes of tasks and mentions read versions only. A test publishes a text with every kind of proposal and searches every reader's output for its words |
| **A proposal's words reach someone who may not edit** | Nothing | The routes need `page.edit`; a person with `page.suggest` gets their own rows only; a notification makes its excerpt when it is shown, for the person it is shown to (COL-072); a comment thread on a proposal never opens to readers; audit events and logs hold no words |
| **Counting or probing** | Nothing | A person who may not edit gets `403` or `404` as for the page itself, never a number |
| **Script in a name, an excerpt or an export** | Nothing | No HTML is stored (PAG-122). Names and excerpts are text. The DOCX and ODT writers escape the author's name as they escape every string |
| **A forged author** | See below | The server binds the author when it first sees an id (section 4.6): the caller for a draft, one of the people the service saw typing for the shared draft. An id whose author changes is refused |
| **An editor who goes around suggest mode** | What `page.edit` already gives | Suggest mode among people who may edit is a rule of the editor, not of the server: a person with `page.edit` who writes into the shared draft directly is editing, which they may. The version names everyone who took part, and Compare shows what changed. A team that needs a guarantee takes `page.edit` away and grants `page.suggest`, or uses approvals or document control, which the server enforces |
| **An old browser tab destroys proposals** | It could turn every proposal into plain text for everyone | The format level of section 4.8: no socket, no working text and no save without it, also for a socket that was open before the part was turned on. The binding reports what it cannot build instead of deleting it |
| **An editor records a decision the editor never applied** | What `page.edit` already gives | The report of decisions is for a person who may edit the page, and the decider is always the caller. An editor can set a decision on an open proposal, as their own editor could; the text stays the truth, so a decision whose words are still in the text is undone at the store. A final decision is taken over only within ten minutes of it (two people who decided at once), the person who decided may change their mind, and a report that changes no row records nothing (decided on the product owner's behalf on 2026-12-20, after review) |
| **A flood of proposals** | Load | 500 open proposals per page in the editor and the API, 2,000 at the gate, the size limit of a document, and the limits of tokens |
| **A proposal as a way around an edit restriction, an approval or a workflow** | Nothing | Accepting changes the working text only. Readers get it through Publish, which keeps every check it has |
| **A person who may only suggest writes into the draft** | Nothing | They get no ticket (`collab.Authorize` keeps asking for `page.edit`) and no working text. What they send passes the refusing gate as a plain document, and the server makes the marks |
| **An assistant told by a page's text to accept everything** (prompt injection) | Nothing | Deciding is in the approval class for an assistant. Proposing changes nothing a reader sees |
| **A secret in a proposal** | It stays in the working text and in `before` and `after`, as a secret typed into a draft stays today | Removing a version (PAG-096) also blanks `before` and `after` of that page's decided proposals; the administrator is told that drafts and open proposals are not searched |
| **A file added in a proposal is seen before it is accepted** | What a file added in a draft shows today | An image in a proposal is an attachment of the page from the moment it is uploaded, as in any draft. Wave SG2 checks what a reader can list of such a file; a proposal must not show a file sooner than a draft does |
| **The service's two new requests** | Whoever holds the service token already holds every shared document | They use the token and the port of `/recheck`. The document handed over passed the gate, and passes it again at the store |

**What a person who may edit could still forge**, said plainly: they can change or remove the words inside another person's open proposal, as they can change any text of the draft, and the record then says "closed while editing" with the people who were editing, not a decision. When two people type within the same few seconds, one could put the other's id on a new proposal. Nobody can name a person who was not editing, change the author of a known proposal, or bring back a closed one unless the person who closed it, or its author, is editing.

## 11. Data protection

- **What is stored about a person:** that they made a proposal and when, and that they decided one and when: ids in the working text and in `page_proposals`. The first 300 characters of what a proposal adds and removes are stored with it; they are that person's words.
- **Names** are never stored in a document or with a proposal. They are read from the account when shown. A person who is renamed shows under the new name. A person who is no longer active shows with that mark. A person who was removed is anonymised, and `author_id`, `decided_by` and `closed_by` then resolve to the neutral name, as every authorship by id does (DAT-004); the ids have no foreign key and are never erased.
- **A removed person's open proposals stay** and can be decided. Their words are page content in the making, as words in a version are page content.
- **Retention.** A decided proposal and its excerpts are removed after 90 days, and the retention table of blueprint 05 (chapter 1.3) gets that line; the audit log keeps who decided what, without words, for as long as it keeps anything. A name read from an imported Word file is kept only while its proposal is open.
- **A person's own data** (the export of Your account, Privacy) gains the proposals they made: page, kind, time and outcome, with excerpts while they may edit the page (D100).
- **No analytics.** There is no report of who proposes or rejects how much (deliberate difference 7).
- **Who sees whom.** Only people who may edit a page see who proposed what on it, as they see who typed in the shared draft. An export with proposals writes a name only where the exporter may see that person.

## 12. Waves

Every wave starts from failing tests, failure paths first, and ends with `make check`, the end-to-end suite and the upgrade test green, as `CLAUDE.md` says: every route through the router with its rule, an audit event per state change, a mutation line per new rule, a design picture per screen, words through `en.json`, the blueprint lines set to built, a handoff note. Sizes are estimates in build sessions: **S** is one, **M** two or three, **L** four to six.

| Wave | Size | Delivers | Needs | Migration |
|---|---|---|---|---|
| **SG2** | M | The format, proven with two browsers and inert: nothing to see | The product owner's answers to questions 1 and 10 | `page_proposals` |
| **SG3** | L | Suggesting and deciding in the editor, where the editing service runs. **What the product owner asked for** | SG2, in an earlier release | none |
| **SG4** | M | The panel in full, comments on a proposal, notifications and mail, the space's setting | SG3 | none |
| **SG5** | M | The same where the editing service is not installed | SG3; question 2 | `page_proposal_texts`, a column on `drafts` |
| **SG6** | L | Listing and deciding through the API and MCP, applied by the server | SG3 (and SG5 for installations without the service) | none |
| **SG7** | L | Proposals made outside the editor: scripts and assistants; Assistants only propose | SG6; question 6 | none |
| **SG8** | M | People who may only suggest | SG7; questions 3 and 4 | the `perm_*` functions, a column on `pages` |
| **SG9** | M | Exports and import with proposals, the Welcome page, the measurements, the decision to turn it on for everyone | SG3; SG5 for the Welcome page | none |

After SG3 and SG4 the product owner has what was asked, on an installation with the editing service; after SG5 on every installation. SG6 honours the rule that every feature is reachable through the API. SG7 to SG9 widen who can propose and what leaves the instance; question 12 asks whether they must come before 1.0. Each wave leaves the product whole if work pauses after it (RMP-004).

### SG2: the format, proven and inert

**Scope.**
- **The spike, first.** Two real browsers through the real service, with throw-away code: (a) the three marks on text survive typing by both; (b) the attribute survives on a paragraph, a list item, a table row, a table cell, an image and a mention; (c) one person's Undo takes back their rewritten edit and nothing else; (d) a paragraph break added and removed can be accepted and rejected; (e) the marks inside a code block, with highlighting on; (f) the binding reports content it cannot build, through TipTap's Collaboration extension, instead of deleting it.
- `internal/document`: the working gate and its cleaners, `HasProposals`, the two resolvers and `Decide`, the repair rules, `ForPublish`, the refusal in `appendVersion`, the shared cases, the fuzz target.
- The browser: the schema knows the marks and the attribute and draws them as section 6.2 says; `shared-clean.ts` keeps them; the resolver in TypeScript; the conformance test. There is no way to make a proposal yet.
- `page_proposals`, the index that follows the text at each store, and the binding of authors.
- The format level: in the ticket, at the socket, at the reading and saving of a draft, at the loading of the editor; the recheck when the part changes.
- The part `suggest_mode`, off, held while an older release runs. It has nothing to offer yet.
- Every reader of a document, checked one by one: the text for search, Markdown, HTML, PDF, DOCX, ODT, the comparison, the changes in a mail, public sites, bundles, a copy of a page, templates, block templates, comment bodies, the header and footer, the indexes of tasks, mentions and page facts, and `get_page` of MCP. Each is proven to read versions only, or to refuse a proposal.
- `docs/operations/version-skew.md` gets its row for the editing service across releases, and the release checklist the line that SG2 and SG3 are not one release.

**Gate G1, go or no-go, with the product owner.** Go when (a) to (d) hold with two browsers, the law of section 4.4 holds for the small set (text added, removed and replaced; formatting; a paragraph break; a block added and removed; settings changed), and the conformance test is green. (e) only decides the row of code blocks in section 2.2. If (f) cannot be done, the format level stands alone, and the spec says so. On no-go the wave stops with a report, and question 10 names what is built instead.

**Tests first.** The working gate refuses each malformed proposal (an id that is no UUID, an unknown word, a `was` that holds a proposal mark, a `was` with a `javascript:` link, a `split` on the first block, more than 2,000). The refusing gate refuses each mark and the attribute. A text with every kind of proposal is published, and the version holds none; a document that still holds one is refused by `appendVersion`. The shared cases, in Go and in the browser. The index: an author who was not editing is refused; an author that changes is refused; a closed id that comes back while neither its closer nor its author is editing is refused; a vanished id is closed; an Undo by the closer opens it again, also a day later; a new id while the part is off is refused. The level: a socket without it is refused while the part is on; a socket opened before is closed when the part is turned on; a draft that holds proposals cannot be saved over without it; and with the part turned off again, a browser without the level still gets no socket and no text for a page that holds a proposal. The words of a proposal are in no reader's output. The switch refuses while a node of the previous release runs.

**Mutations.** The refusing gate lets a proposal through; `ForPublish` leaves one in; `appendVersion` does not look; each of the three author checks; the level at the socket, at the recheck and at the save; the hold for older releases.

**Risks.** The three facts of section 4.1 were read, not run. TipTap may not pass the binding's report through. Marks in code blocks may clash with highlighting.

**How the product owner tests it.** Nothing shows. Read the report of the spike: a short recording of two browsers, and the list of what held.

#### Gate G1: the result of the spike (2026-11-30)

**Verdict: GO.** The format works with two real browsers through the real editing service, and the plan goes on with SG3 in a later release. The evidence, each point a test that runs in CI (`E2E_COLLAB=1 scripts/e2e collab.spec.ts`, and the unit tests named):

| Point | What was shown | Where |
|---|---|---|
| (a) Three marks on text survive typing by both | One browser proposes "Start" to become "Begin" and the full stop bold; the other sees the removal, the addition and the dashed formatting at once. Both type, also right at the edge of the addition, which stays "Begin" (marks are not extended by typing). After everyone left, the service stored the shared draft through the working gate and the API, and the editor opened again shows all three. The published page holds none of it | `collab.spec.ts`, spike a; `proposals.test.ts`, "stored under their own names" (fact 2 of section 4.1: each mark excludes itself, so its key in the shared document is its name) |
| (b) The attribute survives on a paragraph, a list item, a table row, a table cell, an image and a mention | Put in by one browser, the other's editor holds the same JSON, and after a store and a fresh load all six proposals are still there | `collab.spec.ts`, spike b; `proposals.test.ts`, "travel to another browser unchanged" (fact 1: a node carries its proposal as an attribute) |
| (c) One person's Undo takes back their rewritten edit and nothing else | A proposal made in one step is taken back by its author's Undo; the other person's typing stays | `collab.spec.ts`, spike c |
| (d) A paragraph break added and removed can be accepted and rejected | Decided in one browser, the result shows in the other: accepted break stays and rejected removal keeps the break; then the other way, both blocks join | `collab.spec.ts`, spike d; the shared cases `break-*` |
| (e) Marks inside a code block | **No.** The editor's code block takes no marks at all, and the gate drops marks in code; the working gate now refuses a proposal inside code. Text in code is a replacement of the code block (D55) | `proposals.test.ts`, "keeps proposals out of code blocks"; `TestTheWorkingGateRefusesEachMalformedProposal` |
| (f) The binding reports what it cannot build, instead of deleting it | **It can, and it stays off.** Turned on through TipTap's `enableContentCheck`, a list item that does not start with a paragraph (which the gate takes and the editor cannot build) stayed in the shared document while the person read that editing waits, and the hostile client of SEC-546 was still cleaned (run on 2026-11-30). But the binding then pauses the whole shared draft until the content fits, and since the gate is looser than the editor's schema about what a block must contain, one person could leave a shared draft stuck for everyone; `enableContentCheck` also makes every insert of content in the editor throw on what it cannot build. So the format level stands alone (D59). The test now runs fact 3: the binding takes such content out for everyone | `collab.spec.ts`, spike f |
| The law of section 4.4, for the small set | For 600 generated texts and edits (text added, removed and replaced; formatting; a break added and removed; a block added and removed; a paragraph turned into a heading and back): rejecting everything gives the text, accepting everything gives what the edit alone gives. The rewriting of SG3 does not exist yet, so a small rewriter in the test stands in for it | `proposals.test.ts`, "the law of suggest mode" |
| The conformance test | 22 shared cases in `internal/document/testdata/proposals/cases.json`: Go's `Decide` gives each result exactly, the editor's resolver gives the same, and the editor's real schema builds every result Go gives | `TestDecideGivesEverySharedCase`; `proposals-cases.test.ts` |
| The gate | Whatever the working gate takes, both outcomes of deciding everything pass the refusing gate (a fuzz target) | `FuzzWhatTheWorkingGateTakesDecidesIntoWhatTheRefusingGateTakes` |

The three facts of section 4.1 that were read and not run are now run: fact 1 and fact 2 hold (points a and b), and fact 3 holds as written: the binding deletes what it cannot build, and the editor's cleaner removes an unknown mark first, so an old tab would destroy proposals. The format level guards against that (section 4.8); the second line of defence of D48 waits until the working gate checks what the editor's schema needs of a block, so that nothing the gate takes can stop a shared draft (D59).

What the spike did not settle, and the plan keeps for SG3: a proposal's id is checked for collisions across pages (a store that names another page's proposal is refused, rule 2), so the rewriting of SG3 must make a fresh UUID for every proposal, as `crypto.randomUUID` does; and the spike put proposals in by whole transactions, not through typing in suggest mode, which is SG3's rewriting.

### SG3: suggesting and deciding in the editor

**Scope.** The extension that rewrites edits (the rows of section 2.2 marked Proposal, the replacement rule, the refusals in words); Suggest changes and the lozenge; the look in the text; the card; accept, reject and withdraw one, those in a selection, and Undo; `GET …/proposals` and the recording of decisions; the audit events; publishing without the open proposals, with the line and the choice in the step; the version naming the authors of accepted proposals; the shared draft noting the version it last agreed with, and Publish asking when a newer one arrived another way (section 2.8); the line for editors on the published page; the limit of 500; the pictures; the measurement of typing and the scenario for the load test (section 7). The tool is offered only where the editing service runs.

**It must ship in a later release than SG2.**

**Tests first.** A person who may only view gets `403` from the list and from deciding, and no line on the page. A reader's page, history, search and API read hold no word of a proposal while it is open and after it was rejected. The law of section 4.4 with generated edits. Each row of section 2.2 in the browser: it becomes what its column says, and nothing is applied silently. Two browsers: one suggests, the other sees it at once, accepts one and rejects one; Undo brings one back. The first three rows of the table of section 4.5. Publishing with two open proposals: the version is the text without them, they are still there afterwards, and the version names the author of the accepted one. Accepting one's own proposal is recorded as one's own. A version that arrived through the API while a shared draft with proposals was open is not published over without the choice of PAG-023, and the proposals are still there after either choice. Typing with an input method that composes characters gives one proposal, not one per stroke. axe on the editor with proposals and on the card; the whole path by keyboard.

**Mutations.** Deciding without the edit check; the list for someone who may not edit; an edit in suggest mode applied directly (in the browser's own mutation run); publishing with a proposal left in; the line shown to a reader; the decision recorded for another person than the caller.

**Gate G3.** The product owner sees the before and after pictures of the row of tools and the strip, and answers question 7, before the wave lands.

**Risks.** The rewriting is the hard part: composing input, spell-check replacements, drag and drop, pasted tables. Whatever the rewriting does not know falls to the replacement rule or a refusal in words, never to a silent edit, and the test of the law is what proves it.

**How the product owner tests it.** On the test server, with the editing service on and the part turned on: open a page in two browsers as two people. In one, turn on Suggest changes and change a sentence, delete a paragraph, make a word bold and add a table. In the other, see each with the first person's name; accept one, reject one, press Undo. Open the page as a third person who can only read: nothing of it shows. Publish, and read the history: the version holds only what was accepted.

### SG4: the panel in full, comments, notifications, the space's setting

**Scope.** The Proposals panel as section 2.4 describes it (the two tabs, the filter By, the previews, Accept all and Reject all of what is shown); the keys to the next and previous proposal and a key for Suggest changes, after a check of which are free; a comment on a proposal; the two notifications, the task that announces, the two kinds of mail and their preferences; the space's setting; the task that removes decided proposals after 90 days; proposals in a person's own data export.

**Tests first.** A thread on a proposal is not shown to a reader, also after the proposal was accepted and published. A person who lost the right to edit gets no notification and no excerpt. Nobody is told of their own act. Reject all with the filter on one person leaves the others. A proposal undone within five minutes tells nobody.

**Mutations.** The thread opens to readers; a notification for someone who may not edit; announcing at once; Reject all without the filter.

**How the product owner tests it.** Let three people make proposals on one page. Open the panel, choose one person under By, press Accept all, and see the others stay. Comment on a proposal and answer as its author. Look at the bell of the page's owner. Turn on "Edits start as proposals" for a space and open one of its pages.

### SG5: where the editing service is not installed

**Scope.** `page_proposal_texts`; a draft saved through the working gate; Publish that shares proposals, with its words; the editor that starts from the shared proposals; the generation and the conflict of today, with the number and the names of what Publish anyway would leave out; `proposal.dropped` and its notification; the move into the shared draft when the service is installed later.

**Tests first.** Two people in turn: the second sees the first one's proposals and decides them. Two people at once: the second to publish is told, and nothing is lost unless they choose Publish anyway, which names what goes. A person who may not edit cannot drop anything. A browser without the format level cannot save over shared proposals.

**Mutations.** The generation check; the names in the warning; the check on who may publish anyway.

**How the product owner tests it.** On an installation without the editing service: as one person, suggest two changes and press Share proposals. As another, open the editor, accept one, reject one and publish.

### SG6: through the API and MCP

**Scope.** Decisions applied by the server, in the four cases of section 4.9; `GET …/proposals/text`; withdrawing; the service's two requests, with the writer from JSON to the shared document and the mark of its state; the route of decisions in the router's `approvalRoutes`, with its words for the approval page in `en.json` (section 5.2); the MCP tools `list_proposals`, `get_page_with_proposals`, `decide_proposals` and `withdraw_proposal`; `docs/api/README.md`, `routes.txt` and `openapi.json`; ARC-113 reworded.

**Tests first.** Each of the four cases. A browser that connects between the read and the write loses nothing and the API answers `being_edited`. The service refuses to replace a document while a browser is connected. A document the server replaced opens in a browser and is what Go made. An assistant's request to decide becomes a pending action and changes nothing until its person approves it; approved, it runs once and its events name the credential and the session; with `"all"` it is refused and no pending action is made; while the part is off no pending action is made. A script's token decides directly. A token that sends `applied` is refused, and so is an assistant's request with `applied`, before any pending action is made; a pending action whose stored body holds `applied` (written into the table by the test) is approved and still records nothing as applied. A token limited to other spaces gets `404`. A token without the scope is refused.

**Mutations.** Replacing without the condition; the route of decisions taken out of the approval class; `"all"` let through for an assistant; `applied` taken from a token; `applied` not refused before asking; `applied` taken from a run that came from a pending action; each scope.

**Risks.** How a direct connection of Hocuspocus behaves when the store at its end fails must be measured; the request waits for the store and reports its failure.

**How the product owner tests it.** With a token, list the proposals of a page with `curl`, accept one, and see it gone in the editor. Try while a colleague has the editor open, and read the answer.

### SG7: proposals made outside the editor

**Scope.** `POST …/proposals` for people who may edit: the comparison in Go by block and by word that keeps formatting, the placing, waiting and not placed; their part of the panel and Place in the text; the task that places waiting proposals; a proposed title; `suggest_page_changes`; Assistants only propose.

**Tests first.** The law for this path: when every proposal was placed, accepting all gives exactly the text that was sent, and rejecting all gives the version it started from. A block that changed in the working text gives "not placed", and nothing in the text changes. While someone edits, the proposal waits and the answer says so. An older `base_version` is refused. An assistant's suggestion runs without a pending action, also for a page larger than 64 kB, and its proposals keep the credential's `via`. An assistant withdraws a proposal that an assistant's credential made, and is refused one its person made in the editor. With Assistants only propose on, an assistant's token cannot publish, restore or rename, and a person's token still can. Turning the setting off through the ordinary route is refused; it takes the guarded route.

**Mutations.** Placing over a changed block; placing over another person's proposal; an assistant withdrawing a proposal made in the editor; each refusal of Assistants only propose.

**How the product owner tests it.** Ask an assistant connected to the test server to improve a page. See its proposals in the editor under its person's name, accept some and reject the rest.

### SG8: people who may only suggest

**Scope.** The permission `page.suggest` in the rule's three copies and on the roles screen; Suggest changes on the published page; the private copy and Send proposals; My proposals; the page's and the space's switch to close; the words in the restrictions dialog; the widened routes.

**Tests first.** The matrix with the new action. Such a person never gets a ticket for the shared draft and never the working text. They get their own proposals and nobody else's. An edit restriction does not stop them and a view restriction does. A closed page answers `proposals_closed`.

**Mutations.** One per line above.

**How the product owner tests it.** Make a role with Suggest changes and without edit, give it to a test person, and as that person suggest a change on a page that only its owner may edit.

### SG9: exchange and finishing

**Scope.** The export of one page with its open proposals, in DOCX, ODT, PDF and HTML; the choice at a Word import; the Welcome space's page; a mark on the Content screen for pages with open proposals; the guides for operators and for people; the measurements of section 7 written into `docs/operations/limits.md`; the product owner's decision whether the part stops being experimental.

**Tests first.** An export without the choice holds no proposal. Our importer reads our own DOCX with proposals back to the same proposals. A name the exporter may not see is not written. A Word file with tracked changes gives the three results.

**How the product owner tests it.** Export a page with proposals to Word, open it in a word processor, and see the changes with their authors under its own review tools. Import a Word file with tracked changes three times, once with each choice.

### Gates

| Gate | When | What must hold |
|---|---|---|
| G1 | End of the spike of SG2 | The format works with two browsers, or the plan changes (question 10) |
| G2 | Before SG3 ships | SG2 is in an earlier release; the test with an old browser tab is green |
| G3 | In SG3 | The product owner has seen the pictures of the changed editor |
| G4 | In SG3, again in SG9 | The store and typing were measured; nothing is claimed without the number |
| G5 | After SG5 | The product owner tried it and decides whether the part is on for everyone (question 1) |

## 13. Acceptance criteria

- [x] **AC-1** A version never holds a proposal: publishing a text with every kind of proposal stores none, and a document that holds one cannot be written as a version by any caller.
- [ ] **AC-2** A person who may not edit a page gets no word, author or number of its proposals: not from any route, not in search, an export, a public site, a bundle, a mail, a notification or a feed. The author of a proposal gets their own.
- [ ] **AC-3** For generated texts and edits: rejecting everything gives the text as it was, accepting everything gives what the edits alone would have given.
- [x] **AC-4** The resolvers in Go and in the browser give the same result on every shared case, and the editor's schema accepts every result Go gives.
- [x] **AC-5** The gate refuses a proposal everywhere except in the three callers that store working text; a test names them.
- [x] **AC-6** The author of a proposal is the one the server bound: a store that names someone who was not editing, or changes an author, is refused.
- [ ] **AC-7** A browser that does not state the format level gets no socket, no working text and no save for a page that holds a proposal, whether the part is on or off, and for any page while the part is on; a socket open before the part was turned on is closed then. Proven with the bundle of the previous release.
- [ ] **AC-8** The part cannot be turned on while a node of an older release runs, and SG2 and SG3 are not in one release.
- [ ] **AC-9** Every row of section 2.2 behaves as its column says, and no edit made in suggest mode is applied without a proposal or a refusal in words.
- [x] **AC-10** A person accepts and rejects one proposal, those in a selection, all, and all by one author, and Undo takes each back.
- [ ] **AC-11** Publishing with open proposals publishes the text without them, leaves them open, and names the authors of accepted proposals on the version. A version that arrived another way is never published over without the person being told and choosing.
- [ ] **AC-12** Two people at once get the outcomes of the table of section 4.5, and each sees what happened.
- [ ] **AC-13** Every decision is in the audit log with who made it; every state change writes its event in the same transaction; no event or log line holds a word of a proposal.
- [x] **AC-14** A comment thread on a proposal is never shown to a person who may not edit the page and is not its author, also after publishing. (Until SG8 only to those who may edit, D92.)
- [x] **AC-15** A notification about proposals goes only to people who may edit the page, or to the author, and is checked again when shown.
- [ ] **AC-16** Without the editing service, people share proposals and decide them in turn; a conflict is told as today; Publish anyway names every proposal it would leave out.
- [ ] **AC-17** Every route has its rule, its scope and whether it asks in the route table. Through an assistant, suggesting runs without a pending action; a request to accept or reject becomes a pending action (`approval_required`), names its proposals, and changes nothing until its person approves it; an assistant withdraws only what an assistant's credential made.
- [ ] **AC-18** A decision through the API is applied in each of the four cases of section 4.9, and nothing a person typed is lost.
- [ ] **AC-19** A proposal made outside the editor is placed, waits, or is not placed, as section 2.13 says; with everything placed, accepting all gives exactly the text that was sent.
- [ ] **AC-20** `page.suggest` holds in the rule, the SQL and the matrix; its holder never gets a ticket or the working text.
- [ ] **AC-21** An export holds no proposal unless a person who may edit asked for them; our own DOCX with proposals reads back to the same proposals.
- [ ] **AC-22** Every screen of section 6 has its picture in light, dark, narrow and right to left, passes the accessibility check, and can be used with the keyboard alone, from making a proposal to deciding it.
- [ ] **AC-23** Reading a page costs no statement more; a store of the shared draft costs one read more; typing on the page of 100,000 words stays inside its budget; the measured numbers are written down.
- [ ] **AC-24** With the part off, its routes answer `experimental_off`, nothing is offered, existing proposals are kept and no new one is accepted, a browser without the format level still cannot open a page that holds one, and publishing still leaves them out.
- [ ] **AC-25** A page takes at most 500 open proposals from the editor and the API, and the gate refuses more than 2,000.
- [ ] **AC-26** A decided proposal is gone after 90 days; an anonymised author shows under the neutral name; a person's export of their own data holds their proposals.

## 14. How the product owner tests it

In short, on the test server, once SG4 is built (each wave above has its own steps):

1. As an administrator, turn on the part Suggest mode under Administration, Organising.
2. Open a page in two browsers as two people who may edit it. In the first, press Suggest changes: the strip says Suggesting.
3. Change a few words, delete a sentence, make a word bold, add a paragraph and a table. Each shows in place, coloured and underlined or struck through.
4. In the second browser the same proposals appear as they are typed, with the first person's name on their card.
5. Accept one from its card and reject another. Press Undo: it is back.
6. Open the Proposals panel. Choose the first person under By and press Accept all.
7. Comment on one proposal, and answer as the other person.
8. Open the same page in a private window as someone who may only read: the page is as it was, with no trace of any of this.
9. Publish while one proposal is still open: the step says so. Read the page and its history: only accepted text is there, and the version names both people.
10. Open the editor again: the open proposal is still waiting.

## 15. Decisions

Each was decided on the product owner's behalf on 2026-11-29, and each may be overruled. The questions in section 16 are those the product owner should look at.

| # | Decision | Options considered | Why this one |
|---|---|---|---|
| D1 | Every line of the roadmap entry of 2026-11-08 is kept | Follow it; overrule parts | They fit the request, and "off by default" is read as: off until a writer turns it on, or the space starts it on |
| D2 | Suggest mode is an experimental part, `suggest_mode`, off on every installation until an administrator turns it on | Stable and on from the start; experimental | The freeze of ADR-043 as it was read for guided templates. A new stored format deserves a switch, and the switch is also what holds the part off while an older release runs |
| D3 | A proposal lives in the working text only | (a) In every stored document, versions included, with a view for readers; (b) beside the text as records anchored like comments; (c) in the working text only | (a) makes every reader of a document responsible for hiding proposals, and one forgotten reader leaks unapproved text. (b) must be mapped through every keystroke of several people and can disagree with the text. (c) moves with the words by itself and leaves versions untouched |
| D4 | The switch is per person and per visit | For everyone in the document; remembered per person | Two people must be able to work differently in one draft; a remembered switch surprises a person who comes back to direct editing |
| D5 | A space can start the editor in suggest mode; there is no setting per page and no lock | A page setting; a setting that forces | The server cannot hold a person with `page.edit` to suggest mode, so a "forced" setting would promise what it cannot keep. The lock is a permission (D29) |
| D6 | Marks on text, one attribute on every other node | Marks on blocks too; a wrapper node around proposed content; attributes only | The binding of the shared draft does not carry marks on blocks. A wrapper node changes the tree and every content rule. Marks on text are how the shared document carries formatting anyway |
| D7 | A proposal carries an id and a person's id, never a name; the server binds the author | A name in the text, as a word processor's file has; an id that the server hands out before the edit | A name in a text cannot be anonymised or renamed (GAP-004). A round trip to the server before the first keystroke makes typing wait |
| D8 | A proposal mark excludes itself; a run of text holds one formatting proposal | Overlapping marks | An overlapping mark is stored under a changed key that the service and the cleaner do not know (section 4.1) |
| D9 | Three outcomes for an edit: a proposal in place, a replacement of a block, or a refusal in words | Track every operation exactly; text only | Exact tracking of every operation is where others report endless edge cases; text only would refuse too much. The replacement rule catches everything else honestly |
| D10 | The title is not suggested until SG7, then as a proposal of its own | Change it directly while suggesting; track it from the start | The title is not part of the document, so it needs the path of proposals made outside the text |
| D11 | Added and removed text use the colours of the comparison; the author shows as a bar in their tint and always by name | Colour the text per author, as word processors do | In the design standard a colour has one meaning, and there are four tints for people, so a colour per author could not tell five people apart (question 8) |
| D12 | Suggest changes and Proposals stand after History; a lozenge says Suggesting. **Decided by the product owner at gate G3 (2026-12-20): History stays a group of its own.** Where the row is narrow History stays in it, as before suggest mode; only Suggest changes (and Proposals with it) folds into More, right after the last group, before History does | A mode chooser in the strip; the switch inside the panel; Suggest changes and History folding together | The neighbours are what happened to the text. The strip holds the page's fate, and its content was decided (question 7). The pictures of gate G3 showed History leaving the row at the width of the tests once Suggest changes joined its group; a new part must not move a tool everyone already uses |
| D13 | One panel with Open and Decided, and two previews instead of four views | A view chooser as in word processors | Two previews answer "what would it be" and "what do readers get"; the rest is the editor itself |
| D14 | Accept all and Reject all act on what the list shows | A separate command per author | One filter and one pair of buttons, and the dialog names the number and the person |
| D15 | Deciding in a selection takes whole proposals | Split a proposal at the edges of the selection | A split proposal needs new ids and a rule for who made the halves |
| D16 | A decision is applied in the decider's browser and reported to the server; the index follows the text | The server applies every decision; the browser tells nobody | Applied in the browser it is immediate, Undo works, and it merges while others type. The report gives the record its name. The text stays the truth |
| D17 | Direct typing never joins another person's proposal | Let it join | Words would appear under the wrong name |
| D18 | Publishing with open proposals is allowed; the version is the text without them | Refuse to publish until all are decided; publish them as accepted | Deciding is not publishing. A page must be publishable while a discussion goes on, and unapproved text must never go out |
| D19 | The version names the authors of accepted proposals | Only the people who typed directly | They wrote the words |
| D20 | A thread on a proposal stays with the editors and its author for good | Open it to readers at publishing, as other threads made while editing | It is a talk about draft words, some of which were never published |
| D21 | Proposals are announced to the owner and the watchers who may edit, after five minutes; decisions to the author | Tell every watcher; tell at once | A person who may not edit cannot see the proposal. Typing and undoing should tell nobody |
| D22 | A decided proposal is kept 90 days | Until the page is purged; 30 days | Long enough to look back, short for words that were never published (question 9) |
| D23 | Search does not find proposals | An index for editors | Search holds published text only, and the panel lists every proposal of a page |
| D24 | A move keeps proposals, a copy leaves them, an archive freezes them, a purge removes them | Copy them along | A copy is a new page from published text, as for comments and versions |
| D25 | A version that arrives another way does not touch the working text, and nobody publishes over it without being told | Rebase the proposals onto the new version; close them | Rebasing marks onto another text in Go is a second implementation of the editor, and closing them throws work away. The working text keeps the number of the version it last agreed with, and the choice of PAG-023 keeps both texts safe |
| D26 | A person may accept their own proposal | Forbid it; a setting | For someone with `page.edit` it cannot be enforced, and a rule that cannot be enforced misleads. Four eyes come from approvals and document control (question 5) |
| D27 | Deciding needs `page.edit`; there is no permission of its own | A permission "decide proposals" split from edit | A person with edit can write the result directly, so the split would guard nothing |
| D28 | Seeing proposals needs `page.edit` | Everyone who may view | They are draft material, as the shared draft is |
| D29 | A new permission `page.suggest`, held by nobody until granted | Everyone who may comment gets it; suggesting needs edit for good | A new way to put text before editors should be granted, not appear. Built-in roles keep their meaning (question 3) |
| D30 | An edit restriction does not stop suggesting | It stops both | "Only the owner edits, the others suggest" is the use that was asked for (question 4) |
| D31 | A page, and a space, can be closed for proposals from people who may not edit | No switch | The keeper of a page needs a way to be left alone, as with comments |
| D32 | **Through an assistant, suggesting is not in the approval class of spec 096, and accepting and rejecting are.** `POST …/proposals` runs for an assistant's credential without asking; `POST …/proposals/decisions` joins the router's `approvalRoutes`, so an assistant's request becomes a pending action that its person approves in Kenwerk. A script's token decides directly (spec 096, D45) | Both ask; neither asks; suggesting asks and deciding is refused outright | A proposal changes nothing a reader sees, stays on its page and can be withdrawn, so it is outside what the class is for; it could not be in it either, because a pending action holds 64 kB and a page does not fit. Every proposal already waits for a person. Rejecting destroys other people's unpublished work, and a page's text can tell an assistant to decide (section 5.2) |
| D33 | Our own code on ProseMirror's transform module; no new dependency | The eight other candidates of section 4.1 | None passes the dependency rule and fits the shared draft |
| D34 | Two gates, refusing by default; proposals are taken out before a version is written, and writing a version refuses one | One gate that strips at publish | A caller that forgets gets a refusal, not a leak |
| D35 | The server changes a shared draft only while nobody is editing it, by replacing the document; otherwise it answers `being_edited`, and a proposal waits | The service applies single changes; a connected browser applies waiting decisions | The service knows no schema, and a single change can leave a shape the editor cannot build. Replacing while idle is simple and loses nothing |
| D36 | Look again at suggestions inside Yjs 14 when it is released and TipTap and Hocuspocus support it, at each quarterly review of dependencies | Wait for it; ignore it | It may one day replace our rewriting. Ids, the index and the routes are made so that a move changes the editor and not the product |
| D37 | Two releases, a held switch, and a format level for browsers that guards every page that holds a proposal, also while the part is off | The held switch alone; a level tied to the switch only; a marker migration that makes older nodes refuse to start | The policy asks for two releases. A browser tab is older than any node and needs its own gate, and proposals are kept when the part is turned off. A marker migration would bend what contract migrations are for |
| D38 | Without the editing service, proposals are shared at publish and people take turns | Suggest mode only with the service; a lock that lets one person edit at a time | A default installation has no editing service, and the feature was asked for by name. Turns with today's conflict rule add no new idea (question 2) |
| D39 | A proposal made outside the editor is sent as a whole text; the server makes the marks | The sender sends marks; records that are never placed in the text | The server trusts nothing it did not make. A proposal that is not in the text cannot be seen in place |
| D40 | 500 open proposals per page, 2,000 at the gate, 300 characters of excerpt | Other numbers | 500 is the limit of inline threads; the panel must stay a list a person can read |
| D41 | Exports hold published text; one page can be exported with its proposals by a person who may edit; Markdown has no form for them | A proposal syntax in Markdown | Tracked changes are a real part of the DOCX and ODT formats, so a word processor can decide them. Markdown has no standard for it |
| D42 | A Word import asks what to do with tracked changes, and starts on "accept every change" | Always accept, as today; always keep | Today's behaviour stays the start, and nothing is decided for the person silently |
| D43 | Templates never hold proposals; the Welcome space shows them once the part is no longer experimental | A template with proposals | A template is finished text |
| D44 | One audit event per store and author for making, decisions with up to 50 ids, never words | An event per proposal; no event for making | State changes are audited; an event per keystroke-sized change would flood the log |
| D45 | The order SG2 to SG9, with SG2 and SG3 in different releases | The editor first | The format must be readable before it is written |
| D46 | If the spike fails, the small form is built instead: accepting single changes in a comparison of two versions | Stop altogether | It gives "approve individual changes" on published history without a new format (question 10) |
| D47 | Suggest mode is for pages and blog posts | Databases and later kinds too | They are the kinds that are a document |
| D48 | The binding of the shared draft reports content it cannot build instead of deleting it | Leave it | A second line of defence for every kind of content |
| D49 | An assistant's request to decide names the proposals by id; `"all"` is refused for it. Only a signed-in browser's own request may report a decision as already applied: `applied` is refused from every credential before a pending action is made, and from every run that came from one | Let an assistant ask for "all"; let any credential report; check only whether the request is a token's | The pending action waits up to ten minutes and runs exactly as asked, so the person must approve the proposals they were shown, not those that exist later. A credential has no editor in which it could have applied anything, and an approved request runs as a session, so a check for a token alone would let `applied` through |
| D50 | An assistant withdraws without asking, and only a proposal that was made through an assistant's credential of its person | Withdrawing joins the approval class; an assistant withdraws anything of its person's | The router's table decides per route, so it cannot tell an assistant's own suggestion from its person's handwork; the module can, from the `via` kept with the proposal. An assistant can then replace its suggestion, and cannot remove what its person wrote |
| D51 | Assistants only propose is a setting, off by default, that refuses an assistant publishing, restoring and renaming with `proposals_only`; it does not make them pending actions | Put publishing in the approval class for assistants; no setting | A pending action cannot hold a page, and a proposal is the better approval for words: shown in place, in full, decided piece by piece (question 6) |

### Decisions made while building wave SG2 (2026-11-30)

| # | Decision | Options considered | Why this one |
|---|---|---|---|
| D52 | **Publish takes working text.** Its input passes the working gate; `ForPublish` takes the open proposals out, and what is left passes the refusing gate again before `appendVersion`, which refuses a proposal itself. The three callers of the working gate are saving a draft, storing the shared draft, and publishing (where SG5 shares proposals); a test names them | Keep the refusing gate at Publish until SG3 | Section 2.8 lets a person publish with open proposals, and the scheduled publish of spec 106 publishes the shared draft of its moment, which may hold proposals. Refusing would make such a schedule fail; stripping makes the version the text without them, as promised, and still never over a version made since |
| D53 | **Drafts are guarded draft by draft.** A browser below format level 2 cannot read or save over a private draft that holds a proposal, nor bring one. The rule "for every page while the part is on" (section 4.8) holds for the shared draft only: the socket and the loading of the editor | The rule for every page, also for drafts | The server reads the stored draft at every save, so there is no moment in which a draft holds a proposal the server has not seen; for the shared draft there is (the seconds before a store). Applying it to drafts too would refuse every script that saves a draft while the part is on, for nothing |
| D54 | **The level travels in the ticket**, in a second layout (`v2`) that ends with the level. A ticket of a browser that states no level keeps the first layout, which the previous release reads. A node of the previous release refuses a `v2` ticket, so during a rolling upgrade such a socket may reconnect once | A header beside the ticket; the service remembering the level | The ticket is the one thing the service hands back when it asks again, and it is signed, so the level cannot be added on the way |
| D55 | **No proposal inside code** (the spike's point e). The editor's code block takes no marks at all, and the gate drops marks in code, so the working gate refuses a proposal mark inside code rather than drop it: a dropped mark would decide that proposal in silence. The row "Text inside a code block" of section 2.2 becomes a replacement of the code block | Let the code block take the three marks | It would change the schema of code in the editor and both gates for one row, and syntax highlighting draws its colours over the same words. A replacement is the rule of section 2.2 for anything the rewriting cannot express |
| D56 | **A paragraph break is proposed only between two paragraphs or headings.** The working gate refuses `split` and `join` on any other block and on the first block of its parent; deciding a join where the block before is no longer a paragraph or heading only ends the proposal | Breaks between any blocks | A break is a property of text blocks; the editor's join of two other blocks means something else (lists, cells) and would need rules of its own |
| D57 | **The index is a module of its own,** `internal/proposals`, which owns `page_proposals`. The editing service's store calls it inside its own transaction | The index inside `internal/collab` or `internal/pages` | The routes of SG3 to SG8 hang on it, and both the shared draft (collab) and the shared proposals of SG5 (pages) feed it |
| D58 | **Both resolvers decide in four passes, in one order:** the marks on text, the settings of nodes, what goes, then the breaks that go. The repair rules are an explicit list of container types in both languages, not the editor's content expressions | Let the editor's transform and its schema repair by themselves | The same result by construction, held to the shared cases; the conformance test proves the editor's schema builds every result Go gives |
| D59 | **The binding's report stays off for now** (point f of the spike; D48 waits). It works, but the binding then pauses the whole shared draft, not one block, until the content fits; the gate takes some content the editor's schema refuses (a list item that does not start with a paragraph), and such content is stored, so one person could stop a shared draft for everyone, for good. TipTap's switch also makes every insert of content throw on what it cannot build. The format level of section 4.8 is the guard; a later wave turns the report on (through the binding's own option, `ySyncOptions.onInvalidContent`, not the editor-wide switch) once the working gate checks what the schema needs of each block | Turn it on as the spec planned; turn it on only while the part is on | A second line of defence must not open a way to stop everyone's editing; with the report off, the binding heals the shared draft by itself, as it does today |
| D60 | **The marks exclude themselves only** (section 4.3), so an addition by one person can carry a removal by another. A proposal that leaves the text without a recorded decision is `closed` with the moment in `decided_at`, so the retention of 90 days counts it like a decided one | Marks that exclude each other | An addition with another person's removal on top is a case of section 2.2; the moment makes the record of D22 complete |

### Decisions made while building wave SG3 (decided on the product owner's behalf on 2026-12-20)

| # | Decision | Options considered | Why this one |
|---|---|---|---|
| D61 | **Suggest changes shows only where the editing service runs.** With the part on and no service, nothing shows, not the inactive tool of section 6.1 | The inactive tool with its line | Wave SG3 offers the tool only with the service (section 12), and SG5 brings the way to share proposals without it; an inactive tool would change the row of every editor without the service, which shows a promise nobody can use yet. SG5 decides the look then |
| D62 | **Enter at the end of a paragraph proposes a new block**, not a break: the empty block carries `insert`, and what is typed in it is part of that addition. Enter in the middle proposes a break (`split`) | A break for every Enter | A break at the end would leave an empty paragraph that only a decision on the break could take away, and typing after it would be a second proposal |
| D63 | **The rewriting runs as the editor's own dispatch hook,** on every transaction that changes the text, except those the shared document brings, Undo and Redo, deciding, what leaves the text as it was (such as colouring code again), and the filling of a new shared draft | A plugin's `filterTransaction` and `appendTransaction` | A filter can only drop an edit and an appended transaction comes after the edit is in the text, so for a moment the shared document would hold it unmarked. The hook sees the edit before anything does |
| D64 | **A change inside a replacement to one's own break or setting is refused** with "Decide the proposal here first" | Fold it into the replacement | Folding would decide that proposal without the person's say; the refusal names what to do |
| D65 | **A change to a table that is not a whole row** (a column, merged cells) replaces the whole table | A proposal per cell | Rows are the only unit the format holds for a table (section 4.3); a column has no node of its own |
| D66 | **The Proposals tool and Comment on the card wait for SG4,** with the panel they open | Both in SG3 | Section 12 puts the panel and comments in SG4; a tool that opens nothing, or a Comment without threads, would be a promise the wave does not keep |
| D67 | **Withdrawing is reported by the browser,** in the same report as accepting and rejecting, and only for the caller's own proposals; rejecting one's own proposal ends as `withdrawn` | A separate route | One report keeps one transaction and one audit trail per decision step |
| D68 | **The server keeps a decision until the text agrees.** On an open proposal the decision waits for the store that sees the words leave; a proposal already closed takes it only from a person who was editing then, within ten minutes; a second decision of another person replaces the first only when it removes words (for an addition a rejection wins, for a removal an acceptance), as the editor's merge does, while the person who decided may always change their mind. A final decision changes only within ten minutes of it, and a report that changes no row is neither counted nor audited. A reported decision older than five seconds whose proposal is still in the text was undone, and is cleared and audited as reopened | Trust the first report; trust the last report | Reports and stores arrive in either order, and Undo can take a decision back; this keeps the record what the text shows |
| D69 | **No decision through a credential yet.** Every token and every approved pending action gets `applied_from_a_browser_only` or `server_decisions_not_yet`; the pending action of D32 comes with deciding by the server in SG6 | Pending actions now | Deciding by the server is SG6's (section 12); a pending action that applies nothing would be approved for nothing |
| D70 | **The filling of a new shared draft is kept out of Undo,** so an Undo straight after it cannot empty the draft for everyone, and it is never a proposal | Leave it in the history | It is nobody's edit; it was the gap SG2 left |
| D71 | **Restoring a version waits while suggesting,** with a line that says so; the title is read-only with a muted line under it (section 6.1). Importing a Word file and merging, splitting or sorting cells are not made inactive in SG3: what they change falls to a replacement or to a refusal | A whole version as one replacement; the other tools inactive | One proposal the size of the page would bury every other one and could only be taken or left whole. The other tools change one block or one table, which a replacement shows well; whatever the rewriting cannot express becomes a replacement or a refusal, never a silent edit |
| D72 | **The line on the published page counts what the index knows,** which follows the shared draft at each store (within a few seconds) | Count in the shared document | The page view has no shared document; the index is the server's record |
| D73 | **One's own new block stays one addition whatever it is turned into** (a markdown shortcut, a table put in it), and **what the editor itself adds after one's own edit** (the empty paragraph it keeps after a closing table) **becomes one's own addition** too | Leave the editor's own additions plain | Both were found in the browser: rejecting everything left empty paragraphs behind, so the text did not come back as it was |
| D74 | **The shared text keeps its row and its generation for ever,** also when nothing is shared any more: then `document` is null. The generation only rises | Delete the row when the last proposal is decided | A draft that started at generation 3 must not meet a new row at generation 3 that holds something else |
| D75 | **Decisions travel with the text.** Without the editing service, accepting and rejecting change the person's own draft; `drafts.proposal_decisions` keeps them, and the publish or share that carries the text records them. A report on its own is answered `409 decisions_come_with_the_text` | Record each decision at once, as with the service | The shared text would still show the proposal as open, and a draft thrown away would leave decisions nobody applied |
| D76 | **Publish anyway names the generation the person was shown** (`over_generation`). When someone shares again while the dialog stands open, they are told again. Overwriting a version (`overwrite`) says nothing of proposals | One flag for both | A choice made about one text is not a choice about the next |
| D77 | **The warning comes only when something is at stake, and then always:** a proposal of someone else would go without a decision, at any generation; a proposal whose words changed since the person started would go, be decided or go back to its older words; or a proposal this text holds or decides was decided since. The whole wording is compared, not the excerpt of the index, and the index notes in `shared_generation` when a proposal got the words it has. A decision about words that changed is not recorded: published anyway, that proposal is dropped. What a person changes in words they saw, what they take back of their own, and their own decision sent again are no conflict. When a person rewords a proposal of someone else that they saw, the stored wording then changes under its original author without an audit entry of its own | A conflict at every newer generation; or no question at an equal one | A colleague who only added a proposal that this text also holds took nothing away. A version with one wording and a record with another would name an acceptance nobody gave |
| D78 | **Publishing anyway keeps what was decided since.** A proposal of someone else that was accepted is accepted in this text too, and one that was rejected, withdrawn or closed goes. The person's own may come back, as their author may propose again | Bring them back open | The index would refuse the text, or a decision would be undone in silence |
| D79 | **Only proposals** means: the title and the text without its proposals are those of the version the draft started from. The browser that said "The published page does not change" sends `only_proposals`, and the server refuses (`409 not_only_proposals`) when its own comparison finds a difference | Trust the browser, or make a version anyway | The promise is made in words before the person presses the button |
| D80 | **A publish that says nothing of proposals leaves the shared ones as they are** (as D25), and keeps a draft of that person that holds proposals, with the editing service too: when the published text holds them all, the draft goes on from it on the new version, and else it stays as it is. This is what the API, a credential, an older browser and an installation with the part off send. Only a signed-in browser's own request shares or decides (`400 proposals_from_a_browser_only`) | Take the proposals of any publish | A script would share or drop proposals in the name of a person who never saw them |
| D81 | **When the editing service comes later,** the first browser fills the shared draft from the shared proposals. A shared draft from before that only repeats a version makes way for them, unless that version is newer than theirs; one with words of its own is never put aside, and the editor offers to bring the shared proposals in, which takes their title and their version along. It reads them again at that moment, and does nothing when the draft lacks none of them any more. Until the shared draft holds them or someone decided them, no store closes them. A private draft with proposals is brought in by hand, as every private draft, without what was decided since | Write the shared draft on the server at once | The server cannot make a shared document before SG6, and two texts that both hold words cannot be merged without a person |
| D82 | **When the editing service goes later,** the text it last stored is what the next person starts from, if it holds open proposals or the words of accepted ones that nobody published, and the first share takes it over. The warning says that it also holds words typed together that were never published. When a shared text exists beside it, that text comes first, without what was decided since, and the editor says that the other holds proposals too | Leave it behind | Its proposals are open in the index and would be shown nowhere |
| D83 | **A proposed paragraph break with nothing before it any more is left out** by the working gate, instead of refusing the text. The editor takes it out of the shared document as well, in one step with the edit that caused it, so it does not come back when a block is written above it. A text is passed through the gate again after what others decided is settled in it | Refuse the text | Deleting the block before it, or accepting that it goes, is an ordinary act and must not stop anyone's text from being stored |
| D84 | **The step says Share proposals, not the button in the strip.** Suggest changes shows without the editing service as with it. The strip keeps Publish, and the step it opens has the title and the button Share proposals, and no summary, status or date, while only proposals or decisions would be shared. This settles what D61 left open | The word on the strip's button, or the inactive tool of section 6.1 | The text would be compared with the published page at every key; the step compares once, when it opens |
| D85 | **Someone who published over shared proposals is told whose, and the authors are told by a notification of its own kind,** `proposals_dropped`, in the app and without a choice, as `schedule_failed` (spec 106, D10). That holds as well for a proposal that stays open and goes back to its older words, which the audit log records as `proposal.put_back`. An author who may no longer edit the page hears nothing. The mail and the other kinds stay with SG4 | Wait for SG4 | Words of a person that go without a word to them are what this wave must prevent |
| D86 | **A tick goes into the shared proposals too,** when they lack nothing else of the version it makes. When the shared proposals are in the text of an older version for another reason, the editor says so when it opens | Leave them on the version before | A tick would make the next person choose between the proposals and the tick |
| D87 | **Approval is compared with the text as it was before its new tasks got their ids,** as the approver saw it | Compare with the text that is stored | A text with a new task would never be the approved one |
| D88 | **Where people take turns, a draft takes no new proposal while a node of the previous release runs** (`409 older_release_running`), and the editor says why. The text stays in the browser | Take it | That node would publish or save the draft without what it knows of the shared proposals |

### Decisions made while building wave SG4 (decided on the product owner's behalf on 2026-12-24)

Section 12 planned SG4 before SG5; SG5 (section 2.12) and live documents (spec 127) came first. D89 to D91 settle how SG4 behaves in each of the three places.

| # | Decision | Options considered | Why this one |
|---|---|---|---|
| D89 | **The tab Open lists what the text in this editor holds, in the order of the text;** the server's list adds when each was made and how many comments it has. The tab Decided is the server's list. With the editing service the text is everyone's, so the panel follows other people's typing | The server's list for both | The index follows the text some seconds later and knows no order. What the panel lists must be what Accept all acts on |
| D90 | **Where people take turns the panel shows this person's text:** the shared proposals they started from, and their own. One that was not shared yet has no time and no Comment, and the panel says so. The tab Decided shows a decision once the text with it was shared (D75) | Comments on proposals nobody else can see | A thread on a proposal that only one draft holds would be about words its readers cannot open |
| D91 | **A live document has the same panel.** It has no publish step, so Preview opens from the panel. Without proposals is what the next automatic version holds; an accepted change goes out with it, a proposal never does, and no automatic version opens a thread on a proposal | No suggest mode in live documents | People who write together without publishing need a way to propose at least as much |
| D92 | **A thread on a proposal is shown to people who may edit the page, and to nobody else.** This narrows section 2.9: an author who lost the right to edit no longer sees the thread on their own proposal. Wave SG8, which lets people suggest without that right, opens it to them again | The author sees it for good | Until SG8 every author could edit when they proposed, so an author without the right is one from whom it was taken |
| D93 | **The server takes the words a thread is about from its index** and keeps them with the thread; a thread starts only on an open proposal. The thread is marked in a column of its own (`comments.proposal_id`), which stays when its first comment is removed, and a constraint keeps such a thread for editors. Exports and bundles leave these threads out | The browser sends the words, as for a comment on text; a mark in the anchor only | A quote from the browser could say anything. The anchor goes when a comment is removed, and a bundle carries no anchor, so the next publish would have opened such a thread |
| D94 | **The end of a proposal resolves its open threads in the same transaction,** with one audit event for the page, and the thread says what became of it. An Undo that brings the proposal back opens the threads that its end resolved, and leaves alone one that a person resolved | A worker resolves them; the state read from the proposal | The record of a proposal goes after 90 days and the thread stays |
| D95 | **A worker announces proposals** once they stood for five minutes, one notification per page and author, to the owner and to the watchers who may edit. One older than a day is not announced any more, such as those from before this wave. Unread notifications about the same page and author show as one line with their numbers added up | The event of the store tells people | The store sees a proposal seconds after the first letter |
| D96 | **An author hears of an outcome when it can no longer change,** ten minutes after it (D68), counted per page and decider. A proposal that was closed while editing is told without a name, and not at all when its author was among the people editing | From the report of the decision | The report comes before Undo, holds no numbers per author, and there is none for a closed proposal. Who of several editors closed a proposal is not known, and nobody is told of their own act |
| D97 | **A comment on a proposal reaches the author of the proposal, the people in the thread and whom it mentions,** as a reply does. Watchers hear nothing of it | Watchers too, as for other comments | Section 2.10 names only these, and the watchers were told of the proposals |
| D98 | **Edits start as proposals is a feature of a space, off until its owner turns it on,** beside the features a space has. It needs no route or column, and it is audited as every feature. The editor obeys it on a page that was published and holds text; an empty page opens for direct writing | A column of the space with a route of its own | There is nothing to propose a change to on an empty page, and its title could not be typed while suggesting. Live documents are published empty at once, so the text counts and not the version |
| D99 | **F8 goes to the next proposal, Shift F8 to the previous one and Ctrl F8 (on a Mac ⌘ F8) turns Suggest changes on or off** | Ctrl Alt with a letter; Ctrl Shift with a letter | Ctrl with Alt types a letter on many keyboards, and the letters with Ctrl Shift are taken by the editor or the browser. The editor used no function key but F10 |
| D100 | **A person's own data holds their proposals** with page, kind, time and outcome. The words and the title only while they may still edit the page | Every excerpt; the words they added whatever they may do now | The words of a proposal follow the draft, where others type too (AC-2) |
| D101 | **Decided proposals go after 90 days in batches,** once a day, with an audit event that counts them. Removing a version of a page takes the words out of its decided proposals and of the threads on them, as section 10 promises | | |
| D102 | **The two kinds of notification have a choice of channel and start in the digest.** An excerpt holds the first two proposals, a line each, read when it is shown or mailed, and for an announcement only those that are still open | | Words that were taken back are not shown again |

### Wave SG6: decided 2026-12-27

The [plan of wave SG6](105-suggest-mode/01-sg6-plan.md) holds the design and the measurements. Sections 4.9 and 5 describe what was built.

| # | Decision | Options considered | Why this one |
|---|---|---|---|
| D103 | **The service gets two requests, read and replace, tied by a mark of the state:** the hash of the document's Yjs snapshot, taken from the document itself. The replace is refused when the mark differs | One request in which the service decides on its own; a counter | The service knows no schema. The snapshot already says exactly which changes a document holds, and a counter is lost at a restart |
| D104 | **The text is replaced inside the existing Yjs document, and blocks that did not change stay the same items.** The meta map and the title are kept | A new document in place of the old one | Measured: a new document doubles the text when an offline tab returns, and no longer holds the snapshot of spec 106, D15 |
| D105 | **While the server loads or replaces a document, the service lets no browser into it.** A browser is authorised, waits, and is authorised again after a wait. One that was let through but is not connected yet counts as somebody editing. After the store of a decision, also a failed one, the document leaves memory; in every other case only when all typing in it is stored | Answer the browser with an error; no waiting | Measured: with the waiting before the authorisation, a failed replace was stored after all in 38 of 40 tries; after it, in none. Rights can end during the wait. A browser that joined a load of the server would not be named to fill an empty page |
| D106 | **The decision travels with the store, sealed by the API, and is recorded in the transaction that stores the text.** It is valid for 8 seconds on the clock of the database, the transaction commits nothing after that, and the service waits longer. Rights, the switch of the part and whether each proposal is open are checked there again | Record it before or after the store; a table of decisions under way | A crash between two steps would close proposals without a decision, or record one that was never applied. A table needs a migration and cleaning up |
| D107 | **All or nothing:** one named proposal that is not open refuses the request. `"all"` becomes a list of ids when the text is first read, also for a second try, so a proposal made after that is not decided. A proposal whose decision a browser reported, but which is still in the text, is open: the server's decision is recorded over it, and the audit event says that it was | Decide what is still open and report the rest | The caller, or the person who approved, saw exactly these proposals |
| D108 | **Where the text still is the shared text of SG5 and the service is installed, the server fills the shared draft with the decided text,** as the first browser would. A stored shared draft that only repeats a version is not thrown away for it: the text is replaced inside it, and marked as replaced as in spec 106, D17 | Refuse until somebody opened the page; decide in the SG5 text | Refusing would leave a page undecidable for no reason a caller can see. Writing the SG5 text could cross a browser that is just filling the draft from it |
| D109 | **Anything but a well-formed answer of the new requests is `503 editing_service_unreachable`,** and a store that failed is that too, with the advice to list the proposals first. Nothing is repeated by itself, except once when the text changed in between | `500`; repeat until it works | An older service answers `200` with a greeting. When an answer is lost, the decision may have been made |
| D110 | **A route in the approval class may name a check that runs before asking.** The decisions route checks the switch, `applied` and `"all"` there. The entry in `approvalRoutes` and deciding by the server come in one pull request | Check only when the approved request runs | A person would be asked to approve what cannot run |
| D111 | **`GET …/proposals/text` reads the stored text and says from when it is** | Ask the service for the text of this second | It works while the service is away, costs the service nothing, and is at most some seconds behind |
| D112 | **Withdrawing through the API needs the right to edit the page until wave SG8,** and the MCP tool `withdraw_proposal` moves to SG7. Until then an assistant is refused | Only the right to view the page, and the tool now, as section 5 has it | Until SG8 the working text is for people who may edit (D92). Before SG7 no proposal is made through an assistant, so the tool could only refuse |
| D113 | **What an offline tab typed is lost in three places:** an added block that was rejected, a block whose type a decision set back, and a block that a decision joined to the one before it. Everywhere else it is kept | Keep such typing as a new block | Yjs cannot rename or join elements, so the block is a new one. Measured: the editor's own binding loses the same three when it makes the same change, so a decision by the server costs nothing more than one in the editor. Text put back beside its block would look like doubled text |
| D114 | **A replace notes the ids it ended in the shared document,** at most the newest 500 but always all of its own, which the API names in the clear beside the sealed decision. The editors remove marks with those ids and keep the words | Refuse the returned text; let the server take the marks out at the store | The index refuses a decided id that comes back (section 4.6, rule 4). The server never changes a text it stores |
| D115 | **Three pull requests:** the service, then deciding with approval, scopes and documentation, then the MCP tools | One, or two with the service and deciding together | The first changes nothing by itself and is the part to read most closely. No state of main lets a credential decide without asking |
| D116 | **A proposal that is only in the SG5 text, beside a shared draft with words of its own, is refused with `409 not_in_the_text`** until somebody brings it in with the editor | Decide it in the SG5 text in the same transaction; record it without applying it | It needs a service that was taken away and came back, so it is rare. Two texts changed by one request would be a path of its own, and a decision that is applied nowhere would be untrue |
| D117 | **Decisions by the server count against a person's limit for heavy work (120 a minute), without the reports of the editor; and a node runs at most a quarter as many at once as it has places for saving, answering `503 busy` beyond that.** Those that queue for such a place count too, so together they never take the last place for saving. With a pool of one connection there is no place: such a decision gets `503 busy` | Put the route in the class of heavy work; no limit of its own | The class goes by address, and the editor reports to the same one with every click. A waiting decision holds a place for saving that its own store needs, so without a limit many at once would block each other and everyone who saves. Held against every pool from one connection up |
| D118 | **Words that the server accepted stay in the shared text of a page without the editing service, also when no proposal is left, until somebody publishes.** Whoever then publishes a text that started from an older generation is asked first | Drop the text when its last proposal is decided, as after a publish in the browser; publish by itself | In the browser the publish that carries the decision makes the version. Here no version holds the words, so dropping the text would lose them. Publishing is an act of its own, which nobody asked for |
| D119 | **The API always reads the stored shared draft,** also one that only repeats a version, and works out after that which text counts | Ask for it only in case 5, as the plan had it | A browser can store between the two steps. Looked at in this order, whatever it stored is seen |
| D120 | **The editing service refuses a replace that would hold it up for too long,** before or while it writes. The old and the new page may have 50,000 parts together. The work may be 110 million: the letters, marks and settings of both at every level of blocks, the pieces and letters looked at, and for each change every part Yjs keeps, also of what was deleted long ago. Nothing is stored then, and the API answers `409 too_much_at_once`. Measured on a busy server, in work of the processor: the largest replaces that are allowed take 0.6 to 1.5 s, 2.2 s on a page with 200,000 edits behind it, and up to about 5 s in a single run on a page whose pieces carry many marks, because Yjs keeps two items for every mark and the count of parts sees a piece once; one that is refused took 1.8 s at most | A limit in seconds; a thread of its own for the work; writing in steps | The check of the text and its replacing must be one step, and nobody can type meanwhile. A count gives the same answer on every computer |
| D121 | **Words that the server accepted are kept by what the text says, not by when a version was made.** The shared text holds unpublished words when it differs, without its proposals, from the version it is on. Whoever publishes a text that started from an older generation is then asked first (`unpublished` in `proposals_conflict`), whatever made a version in between: a new title, a ticked task, a restored version, a schedule, a script. Where the editing service comes later, the shared text also stays until the shared draft took it in: the draft notes the generation it took in its meta map, the service sends that with every store, and the editor offers the text until then | Count what was accepted after the newest version, as built first; look for the ids of proposals only | Every one of those versions is made without looking at the shared text, so its time says nothing of the words. Accepted words carry no id. A browser of the release before notes nothing: then the text is offered once more, and nothing is lost |
| D122 | **An approval holds for the words the person could see.** A request to decide that waits for approval keeps a fingerprint of the words of the proposals it names and of the block around them, taken from the stored working text when it was asked. For a block that itself comes, goes or changes, that is the block and the one before it. It also keeps their place: the heading above, in a table the start of the row and of the column, and the last words before a block that holds nothing else or that itself comes, goes or changes; in a cell those are the words before it in that cell. It does not notice a whole line, with other words than the proposed ones, that moves under other words of the page, a nested list item that moves under another item, or a line that moves under an equal heading elsewhere: what the line itself says is then the same. Of all this the request keeps one sum, and the limit of twenty waiting requests is checked before the text is read. The run compares it with the text it decides in, under the locks of the shared text or before the text is handed to the service, and answers `409 proposals_changed` when they differ. So the same words in another sentence or another place, or in a sentence that changed, are asked about again, also when another proposal in that block was decided meanwhile. The other blocks of the page may change, with two exceptions that ask again although nothing near the proposal changed: another line with the same words that comes, goes or is decided on, and, for a row whose first cell is empty, a table with such a row that comes or goes above it. The approval page shows how many proposals are accepted and rejected, and the name of the page leads to its Proposals panel | Show the words on the approval page; let the ids alone decide | An author can change the words of a proposal in the ten minutes a request waits, or move them to another sentence, and its id stays. A hash holds no words, so the request keeps no text of the page. Asking tells nobody whether the page or a proposal exists: without the right to edit, the fingerprint is that of an empty page |
| D123 | **The transaction that stores a decision checks the credential again,** and holds it until it ends, as an approval does. It costs one read, and a browser's own request pays nothing | Leave it to the start of the request | The service may take seconds, and a token can be revoked in them. Without the editing service there is no such check: the request is one transaction, and what remains is the time it waits for the lock on the page |
| D124 | **A version names the authors of the accepted words it holds,** and a version that names nobody does not end the count. A new title, a ticked task, a restored version and a script make a version without looking at the text people work on, so the next version that comes from that text names everyone accepted since a version last named its people. A text put over the shared one names its publisher and those whose accepted proposals it held; the others' words are gone, so no later version names them | Count from the version before, as built first | The naming followed the time of versions, so a new title in between left the authors out. The editing service counts who typed the same way |

## 16. Questions only the product owner can answer

Twelve questions. Each has a recommendation, which is what the plan assumes until the product owner answers, and says what another answer would change and which wave waits for it. Questions 1, 2 and 10 are needed before building starts.

| # | Question | Recommendation | What another answer changes | Needed before |
|---|---|---|---|---|
| 1 | **Experimental and off, or on from the start?** The freeze says every new part is experimental and off until an administrator turns it on | **Experimental** until SG5 is built and the product owner has tried it. Then the product owner decides, at gate G5, whether it joins the stable set and is on for everyone | On from the start: the part still needs its hold while an older release runs, and its format could no longer change freely before 1.0 | SG2 |
| 2 | **Must it work where the editing service is not installed?** A default Compose installation has none | **Yes**, wave SG5 (size M): people share proposals at publishing and take turns, with the conflict rule of today | No: SG5 is dropped, and on such an installation the tool says that it needs editing together | SG5; it also decides on which installation the product owner first tries SG3 |
| 3 | **May everyone who can comment also suggest, without a new grant?** | **No.** A separate permission, Suggest changes, that an owner of a space puts in a role (wave SG8). The built-in Viewer stays as it is | Yes: every person who may comment can put proposals before the editors of every page they can see, from the day the part is on | SG8 |
| 4 | **On a page that only some people may edit, may the others still suggest?** | **Yes**, if they hold Suggest changes; the page can be closed for it. It is the case "I approve what others propose" | No: an edit restriction also stops suggesting, and that case needs a role per page instead | SG8 |
| 5 | **May a person accept their own proposal?** | **Yes.** It cannot be prevented for someone who may edit, and a rule that cannot be kept misleads. Approvals and document control are the way to require a second person | No: the editor would refuse it, but a person who may edit could still type the change directly, so nothing would be guaranteed | SG3 |
| 6 | **Assistants.** An assistant suggests without asking, and its request to accept or reject waits for its person's approval in Kenwerk (D32, section 5.2). Is that right? And should the setting **Assistants only propose** exist, and be on for a new installation? | **Yes** to both rules. Build the setting in SG7, **off** by default now, and look at its default again before 1.0 | Assistants may not suggest: SG7 serves scripts only. Assistants decide freely: the route leaves the approval class. The setting on by default: an assistant on a new installation can never publish a page by itself | SG6 for the rules, SG7 for the setting |
| 7 | **The editor's arrangement:** two tools after History in the row of tools, and a lozenge Suggesting in the strip. This adds to what ADR-049 arranged | **As section 6.1.** The before and after pictures are shown in SG3, at gate G3, before the wave lands. **Answered at gate G3 (2026-12-20):** as section 6.1, with History kept in the row at narrow widths (D12) | Another place for the switch, such as a mode chooser in the strip | SG3 |
| 8 | **Colours.** Green for added and red for removed, as in the comparison of versions, with the author as a small coloured bar and always by name; or the text itself in a colour per author, as in Word? | **The first.** A colour keeps one meaning, and it works for more than four people | A colour per author needs new colour tokens for text in both themes, each with its contrast pair, and a rule for the fifth person | SG3 |
| 9 | **Ninety days for decided proposals,** then only the audit log remembers that they existed, without their words | **Yes** | Longer: unpublished words of people are kept longer. Shorter: the Decided tab is of less use | SG4 |
| 10 | **If the spike of SG2 shows that this cannot be made reliable,** is the small form the fallback: accepting single changes in a comparison of two versions? | **Yes**, and the product owner hears it at gate G1, before more is built | Stop instead, or wait for suggestions inside Yjs 14 (D36) | SG2 |
| 11 | **A Word file with tracked changes:** keep "accept every change" as the start of the import, with the two other choices beside it? | **Yes** | Another start, such as keeping them as proposals | SG9 |
| 12 | **Must SG7 to SG9 come before 1.0?** SG2 to SG6 give what was asked and the API. SG7 (scripts and assistants suggest), SG8 (people who may only suggest) and SG9 (exports, import) widen it | **SG7 before 1.0**, because suggesting is the safest way for an assistant to write. **SG8 and SG9 before 1.0 if time allows**, otherwise right after | All before 1.0: three more waves before the release. None: 1.0 has suggest mode for people who may edit only | After SG6 |

### The product owner's answers (decided 2026-11-29)

| # | Answer |
|---|---|
| 1 | **Experimental first.** The part `suggest_mode` is off by default and an administrator turns it on. Whether it goes further is decided at gate G5, after SG5 |
| 2 | **Yes**, also without the editing service: wave SG5 is built |
| 3 | **A permission of its own,** `page.suggest`, that an owner of a space puts in a role (wave SG8). Viewer stays as it is |
| 4 | The recommendation stands: yes, with Suggest changes, and a page can be closed for it |
| 5 | **Yes,** a person may accept their own proposal |
| 6 | The recommendation stands: an assistant suggests without asking, its decisions wait for its person's approval, and Assistants only propose is built in SG7, off by default |
| 7 | The recommendation stands: as section 6.1, with the pictures at gate G3 |
| 8 | The recommendation stands: the colours of the comparison, the author as a bar and by name |
| 9 | The recommendation stands: ninety days |
| 10 | The recommendation stands: **the small form is the fallback** if the spike of SG2 fails (accepting single changes in a comparison of two versions) |
| 11 | The recommendation stands: "accept every change" stays the start of a Word import |
| 12 | The recommendation stands: **SG7 comes before 1.0**; SG8 and SG9 before 1.0 if time allows |

## 17. Not verified in this study

- **Nothing was run.** No spike was made; every statement about the editor, the binding and the service is from reading.
- The three facts about `@tiptap/y-tiptap` 3.3.1 (section 4.1) were read in its published source through a tool that returns a summary, not executed. Whether TipTap's Collaboration extension passes on the binding's way to report invalid content was not checked.
- Whether proposal marks can live inside a code block next to syntax highlighting.
- How a direct connection of Hocuspocus 4.9 loads, stores and reports a failed store: read from its documentation through a search summary, not from its source.
- What the editor of a shared draft does today when a version arrives another way (COL-095) was not established: only `internal/collab` and the publish call of `web/src/views/edit.tsx` were read. Section 2.8 says what the plan requires, and wave SG3 tests it.
- What a reader can list of a file that was uploaded in a draft and not yet published.
- The licence of `prosemirror-suggestion-mode`, and the release dates of `@manuscripts/track-changes-plugin` beyond the time hint of its newest version. The repository of `@handlewithcare/prosemirror-suggest-changes` has no Scorecard at the OpenSSF API (the request answered 404).
- The behaviour of the four products of "What others do": read from one help page each, through summaries. The body of section 5.5 of OpenDocument 1.3 was not read, only its headings.
- Every number of section 7. None was measured.
- Which keys are free for Suggest changes and for the next and previous proposal.
- That the pairs of text on the added and removed colours are already in `check-design.mjs`.

## Provenance

Own design, from the repository's documents and code named in "What exists today", read at 2015872 on 2026-11-29, and for pending actions the plan of wave MC5 in spec 096 with `internal/httpapi/approvals.go` and `pending_ask.go`, read at 88d4a86. Public sources read on 2026-11-29, for facts and behaviour only, through tools that return a summary; no code, text or picture was taken, and no product was used.

**Behaviour of other products.**
- Microsoft: [Track changes in Word](https://support.microsoft.com/en-us/office/track-changes-in-word-197ba630-0f5f-4a8e-9a77-3712475e806a).
- Google: [Suggest edits in Google Docs](https://support.google.com/docs/answer/6033474).
- LibreOffice: [Recording changes](https://help.libreoffice.org/latest/en-US/text/shared/guide/redlining_enter.html).
- Notion: [Suggested edits](https://www.notion.com/help/suggested-edits).

**File formats.**
- ISO/IEC 29500-1 (Office Open XML), 17.13.5.18 `ins`, 17.13.5.14 `del`, 17.13.5.22 `moveFrom` and 17.13.5.25 `moveTo`, as given on [Microsoft Learn, InsertedRun](https://learn.microsoft.com/en-us/dotnet/api/documentformat.openxml.wordprocessing.insertedrun).
- OASIS [OpenDocument 1.3, part 3](https://docs.oasis-open.org/office/OpenDocument/v1.3/os/part3-schema/OpenDocument-v1.3-os-part3-schema.html), section 5.5, change tracking (headings only).

**Libraries, at their registries and repositories.**
- npm registry: [`prosemirror-changeset`](https://registry.npmjs.org/prosemirror-changeset), [`@handlewithcare/prosemirror-suggest-changes`](https://registry.npmjs.org/@handlewithcare/prosemirror-suggest-changes), [`@manuscripts/track-changes-plugin`](https://registry.npmjs.org/@manuscripts/track-changes-plugin/latest), [`prosemirror-suggestion-mode`](https://registry.npmjs.org/prosemirror-suggestion-mode), [`@blocknote/prosemirror-suggest-changes`](https://registry.npmjs.org/@blocknote/prosemirror-suggest-changes), [`y-prosemirror`](https://registry.npmjs.org/y-prosemirror), [`@tiptap/y-tiptap`](https://registry.npmjs.org/@tiptap/y-tiptap/latest), [`@hocuspocus/server`](https://registry.npmjs.org/@hocuspocus/server/latest), and the tags of [`yjs`](https://registry.npmjs.org/-/package/yjs/dist-tags), [`@y/y`](https://registry.npmjs.org/-/package/@y/y/dist-tags) and [`@y/prosemirror`](https://registry.npmjs.org/-/package/@y/prosemirror/dist-tags).
- npm download counts for 22 to 28 November 2026: `https://api.npmjs.org/downloads/point/last-week/` followed by the package name.
- GitHub API: [handlewithcarecollective/prosemirror-suggest-changes](https://api.github.com/repos/handlewithcarecollective/prosemirror-suggest-changes), with its contributors, commits and issues; [yjs/y-prosemirror](https://api.github.com/repos/yjs/y-prosemirror).
- OpenSSF Scorecard API: [yjs/y-prosemirror](https://api.securityscorecards.dev/projects/github.com/yjs/y-prosemirror).
- READMEs: [prosemirror-suggest-changes 0.1.8](https://cdn.jsdelivr.net/npm/@handlewithcare/prosemirror-suggest-changes@0.1.8/README.md), [prosemirror-changeset 2.4.6](https://unpkg.com/prosemirror-changeset@2.4.6/README.md), and of y-prosemirror its [README](https://raw.githubusercontent.com/yjs/y-prosemirror/master/README.md) and [notes on attribution](https://raw.githubusercontent.com/yjs/y-prosemirror/master/ATTRIBUTION.md).
- The source of `@tiptap/y-tiptap` 3.3.1 (MIT), under `https://unpkg.com/@tiptap/y-tiptap@3.3.1/src/lib/utils/conversion/`: `createNodeFromYElement.ts`, `createTypeFromTextOrElementNode.ts`, `marksToAttributes.ts`, `attributesToMarks.ts`, `createTextNodesFromYText.ts`.
- Yjs forum: [Live tracking / Track changes](https://discuss.yjs.dev/t/live-tracking-track-changes/293) (2020 to 2023).
- FOSDEM 2026: [BlockNote, Prosemirror and Yjs 14: Versioning and Track Changes](https://archive.fosdem.org/2026/schedule/event/8VKQXR-blocknote-yjs-prosemirror/) (2026-02-01).
- TipTap: [changelog of the tracked-changes extension](https://tiptap.dev/docs/resources/changelog/pro-extension-tracked-changes); Hocuspocus, [server usage](https://tiptap.dev/docs/hocuspocus/server/usage).
- ProseMirror: [the change tracking example](https://prosemirror.net/examples/track/).
