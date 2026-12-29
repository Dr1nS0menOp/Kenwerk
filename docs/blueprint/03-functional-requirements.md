# 03: Functional requirements

This is the full functional description of Kenwerk: what the product does, screen by screen and rule by rule, written so that the product owner can test it and a build session can implement it without guessing.

It came from a clean-room study on 2026-11-05 (ADR-023). Public help pages of other wikis were read for behaviour only. Everything here is in our own words, and the look stays ours (`docs/design/README.md`). `03-functional/sources.md` lists every source, as the clean-room process demands.

On 2026-11-14 the chapters were checked against 154 pictures of another product's screens and completed, under the exception in `02-clean-room-and-licensing.md` (ADR-045). That study added 762 lines, each with the status **new** or **later**: every function, setting, menu item, column and state the pictures show, and how each screen is arranged. For arrangement the pictures win over the design standard; a line that changes it ends with "(changes the design standard, decided 2026-11-14)", and `docs/design/README.md` lists those changes. Colours, icons and fonts stay ours.

## How to read it

Every requirement has a number that never changes and is never reused, and one status:

| Status | Meaning |
|---|---|
| **built** | It works today, and tests prove it |
| **partly** | Part of it works; the line says which part |
| **phase N** | Already on the roadmap for that phase (08) |
| **new** | Found in this study, not on the roadmap until now |
| **later** | Worth keeping, not planned yet |

A line describes the end result, not the code. A requirement becomes a spec in `docs/specs/` before it is built, with acceptance criteria and permissions. When something is built, its status changes in the same pull request.

## The chapters

| Chapter | Covers | Requirements |
|---|---|---|
| [1. The frame and getting around](03-functional/01-frame-and-navigation.md) | Top bar, the sidebar outside a space, start screen, personal lists, directories, shortcuts, help, shared conventions of every screen, accessibility | 180 |
| [2. Spaces](03-functional/02-spaces.md) | Creating, overview, sidebar, tree, features, permissions, clearing up, archive, personal spaces, the settings and the look of a space | 165 |
| [3. Pages: life cycle and reading](03-functional/03-pages.md) | Drafts, publishing, moving, status, owner, approvals, archive, trash, versions, reading, the page header, classification, proposals and publishing | 169 |
| [4. The editor](03-functional/04-editor.md) | Slash menu, the insert dialog, blocks, text, links, images, tables, code, columns, charts, paste, find, suggest mode | 246 |
| [5. Dynamic blocks](03-functional/05-dynamic-blocks.md) | Blocks that show something by themselves, with every setting, and blocks of document control | 92 |
| [6. Files](03-functional/06-files.md) | Dropping files in, tiles, previews, the list, versions, watermarks | 69 |
| [7. Working together](03-functional/07-collaboration.md) | Comments, reactions, mentions, tasks, sharing, watching, notifications, e-mail, editing together, chat messages, reporting content, proposals in the text | 140 |
| [8. Finding and organising](03-functional/08-finding-and-organising.md) | Search, labels, templates, blog posts, folders | 88 |
| [9. People and access](03-functional/09-people-and-access.md) | Login, your account, profile, groups, guests, service accounts, permissions, restrictions, where people may connect from | 185 |
| [10. Administration](03-functional/10-administration.md) | The arrangement of the administration, users, look, rules, e-mail, spaces, audit, health, data care, security and data protection | 209 |
| [11. Import, export and publishing](03-functional/11-import-export-publishing.md) | Formats, importers, PDF design, public websites, shared pages | 100 |
| [12. Analytics, automation and the platform](03-functional/12-analytics-automation-platform.md) | Insights, rules and their screens, the rule builder, API, apps, connections to other tools, AI, linked instances | 205 |
| [13. Other kinds of content](03-functional/13-other-content-types.md) | Live documents, whiteboards, databases, calendars, the work module, mobile, asset registers, questions and answers, office documents | 66 |

In total 1818 requirements, counted on 2026-11-30: 1117 built, 124 partly, 27 on the roadmap, 346 new, 201 for later and 3 replaced by another line. Since then FIL-021 went from later to new (ADR-056), so 347 new and 200 for later, and wave AV1 built it (spec 111), so 1118 built and 346 new. Study AU added 20 lines to chapter 12 on 2026-12-06 (spec 121): 18 new and 2 for later; PLT-085 went from built to partly and PLT-069 from later to new. That makes 1838 requirements: 1117 built, 125 partly, 27 on the roadmap, 365 new, 201 for later and 3 replaced. Wave HS1 (spec 113) built the address for security reports of ADM-143, which went from later to partly: 126 partly and 200 for later. Wave LV1 (spec 114) built ACC-073 and ADM-010, which were partly: 1119 built and 124 partly. Wave IP1 (spec 117) built ACC-100, ACC-101, ACC-110, ADM-140 and ADM-141: 1124 built, 123 partly and 361 new. Wave CI1 (spec 119, ADR-057) built EXC-031 in part, so 124 partly and 26 on the roadmap. Wave AU4 (spec 121) moved PLT-072 from new to built, and PLT-071 and PLT-073 from new to partly: 1125 built, 126 partly and 358 new. Wave AU1 built PLT-085 and PLT-165 to PLT-168 on 2026-12-07 (spec 121), so 1130 built, 125 partly and 354 new. Wave AU6 (spec 121) moved PLT-026 from partly to built and PLT-064 to PLT-069 from new to built: 1137 built, 124 partly and 348 new. Of these, 762 came from the study of 2026-11-14, and 39 from the study of suggest mode of 2026-11-29 (spec 105). Study RP1 counted the lines again on that day, because this sentence had not followed every wave, and checked a part of them against the code. Study OF (spec 126, ADR-060) added 9 new lines to chapter 13 on 2026-12-20, OTH-044 to OTH-052, so 1847 requirements and 357 new. The waves that build the open lines, and their order, are in [08-roadmap/05-waves-to-1-0.md](08-roadmap/05-waves-to-1-0.md) (ADR-055).

Wave AU7 built PLT-075 and PLT-076 (spec 121): the value picker and the values of every kind. That is one line from partly to built and one from new to built, so of the 1838 lines 1119 are built, 124 partly and 364 new (counted from the sentence above, not again from the code).

Wave AU8 (spec 121) built PLT-027, which was partly, and PLT-176 to PLT-178, which were new: four more built, one less partly and three less new, so of the 1838 lines 1123 are built, 123 partly and 361 new (counted from the sentence above).

Wave AU5 (spec 121) built PLT-077, which was partly, and moved PLT-138 from new to partly; PLT-071, PLT-073, PLT-137 and PLT-146 stay partly. One more built and one less new, so of the 1838 lines 1124 are built, 123 partly and 360 new (counted from the sentence above).

Wave AU9 (spec 121) built PLT-179 to PLT-181, which were new: signed incoming calls, their limits and the values of their body. Three more built and three less new, so of the 1838 lines 1127 are built, 123 partly and 357 new (counted from the sentence above).

Study CR (spec 127, 2026-12-20) added 39 lines: SPC-163 to SPC-165, EDT-240 to EDT-246, BLK-091 and BLK-092, ORG-087 and ORG-088, OTH-053 to OTH-055 and PLT-185 to PLT-206, of which 31 are new and 8 for later (EDT-240 to EDT-244 and BLK-091 became later when the product owner withdrew the request about the slash menu the same day; OTH-044 to OTH-052 are left to spec 126, written at the same time; chapter 13 counts 46 without them). It moved EDT-067, OTH-001 to OTH-007, PLT-153, PLT-154 and PLT-156 from later to new, and PLT-042 from phase 6 to new. So of the 1877 lines 1127 are built, 123 partly, 25 on the roadmap, 400 new and 197 for later (counted from the sentences above).

Wave CR1 (spec 127) built SPC-164 and part of SPC-163, the create menu of today's kinds: one line from new to built and one from new to partly, so one more built, one more partly and two fewer new than the sentences above count.

Study CI2 (spec 125, ADR-062) added EXC-093 to EXC-100, all new: the import through Confluence Cloud's REST API. So there are 1846 lines, of which 1127 are built, 123 partly and 365 new (counted from the sentence above).

Study TK (spec 129, ADR-064) added ACC-177 to ACC-185 to chapter 9, all new: scopes for API tokens in two styles, classic and granular. So there are 1855 lines, of which 1127 are built, 123 partly and 374 new (counted from the sentence above, not again from the files).

Study WB (spec 128, ADR-063) added OTH-056 to OTH-066 to chapter 13: 9 new and 2 for later (OTH-064, OTH-065). It moved OTH-009, OTH-025, OTH-026 and OTH-027 from later to new, the last because the whiteboard became the free board in draw.io that OTH-027 describes. So there are 1866 lines, of which 1127 are built, 123 partly and 387 new (counted from the sentence above, not again from the files).

Wave TK2 (spec 129) built ACC-177, ACC-178, ACC-179 and ACC-185, and built ACC-181 and ACC-182 in part (the API; MCP and the screens follow): 1131 built, 125 partly and 381 new.

Wave NC1 (spec 127) built PLT-156, PLT-197 and PLT-198, which were new: the connection's own fenced client, the one host on the internal network, and linking an account with its tokens. It moved PLT-153, PLT-154 and PLT-196 from new to partly: with one Nextcloud per instance (D24) the section is one form rather than a list with a row menu, and who may link, the spaces, copying and share links are stored but not yet in the form. Three more built, three more partly and six less new, so of the 1866 lines 1134 are built, 128 partly and 375 new (counted from the sentence above).

Wave CI2a (spec 125) built EXC-093, EXC-094, SEC-356 and SEC-357, which were new, and moved EXC-095 from new to partly (the read is built, the write and the new token for it come with CI2b): four more built, one more partly and five less new, so of the 1866 lines 1138 are built, 129 partly and 370 new (counted from the sentence above).

Wave SG5 (spec 105) built COL-139, which was new, and EDT-224, which was partly: suggest mode works with and without the editing service. So two more built, one less partly and one less new: of the 1866 lines 1140 are built, 128 partly and 369 new (counted from the sentence above).
Wave CR2 (spec 127) built ORG-088 and parts of EDT-067 and ORG-087: smart links and the preview gateway. One more built, two more partly and three fewer new: of the 1866 lines 1141 are built, 130 partly and 366 new (counted from the sentence above).
Wave SG4 (spec 105) built EDT-232, EDT-235, SPC-162 and COL-136 to COL-138, which were new, and EDT-233, EDT-234 and PAG-168, which were partly, and part of COL-135: the Proposals panel, its keys, the comments and notifications about proposals, and the space's setting. So nine more built, two fewer partly and seven fewer new: of the 1866 lines 1150 are built, 128 partly and 359 new (counted from the sentence above).
Wave CI2b (spec 125) built EXC-096, which was new, and the rest of EXC-095, which was partly: the write of a space read from Confluence Cloud, and the new token it goes on with. So two more built, one less partly and one less new: of the 1866 lines 1152 are built, 127 partly and 358 new (counted from the sentence above).

## Words we use

| Word | Means |
|---|---|
| Space | A collection of pages with its own permissions |
| Page | A document in the tree of a space |
| Blog post | A dated document outside the tree |
| Draft | Unpublished text of one person |
| Version | A published, unchangeable state of a page |
| Block | One unit of a document: a paragraph, table, panel, and so on |
| Dynamic block | A block that shows something by itself |
| Panel | A coloured box that draws attention |
| Collapsible section | A title that opens to show hidden content |
| Status | A short word and colour on a whole page |
| Status mark | The same, inside a line of text |
| Page facts | A table of keys and values that a report collects |
| Tile | How a file shows in a document |
| Favourite | A page or space a person marks for themselves |
| Watch | Ask for notifications about something |
| Restriction | A limit on one page, narrower than the space |
| Member, guest | The two kinds of person. Guests are outsiders with only what is granted |

## Where we deliberately differ

Behaviour can be familiar, but these points were decided differently, for good reasons:

1. **No direct public links to the instance.** Public pages are a static site on another host, with no way back in (ADR-010, chapter 11). The same goes for anonymous access.
2. **Administrators do not read content by default.** There is no silent bypass. Recover access always gives a reason and leaves a trace (chapter 9).
3. **Versions are immutable.** A person cannot delete a version, because the audit trail relies on them. Only an administrator can remove one, with a reason, for example for a leaked secret (chapter 3).
4. **Deleting takes the branch along.** Children do not move up, and a restored page returns to its old place with its restrictions (chapter 3). A restriction can never be lost by passing through the trash.
5. **The server does not fetch outside addresses by default.** Link previews, embeds and header images from image libraries would tell third parties who is reading (chapters 3 and 4).
6. **Files are never trusted.** Only safe images show in the browser. Everything else is a download (chapter 6).
7. **Analytics start without names.** Reading is personal. Page views are not in the audit log, and name reports are an explicit choice (chapter 12).
8. **Mentions and notifications never leak.** Nobody learns a title or a sentence from a page they may not see (chapter 7).
9. **Each space chooses what someone without access sees.** "Not found", "no access", or "no access" with a way to ask (SPC-161). A new space says "no access" and offers to ask, as the product owner decided on 2026-11-16; a space that existed before keeps its answer, and whatever a space chose, nothing more than that the page or space exists is revealed (chapter 7, spec 094).
10. **Colours in documents are names, not values,** so every page works in dark mode and passes contrast (chapter 4).
11. **Everything can leave.** Every format that goes in can come out, and a bundle moves a space to another instance with its history (chapter 11).

## The order

The product owner decided on 2026-11-05 (ADR-024). The study shows that most of what makes a wiki feel complete sits in the editor and on the page, so that comes first, in waves, before phase 3. Each wave starts with its own study and plan, and ends with its own commit.

| Wave | Theme | Main content | Needs |
|---|---|---|---|
| A | **Writing feels right** | Slash menu, block handle and menu, all text formatting, panels, collapsible sections, columns, status marks, dates, emoji, table and image powers, code options, links to pages, find and replace | Approval of a few extra TipTap packages from the family we already use |
| B | **Reading and getting around** | Byline, page width, contents beside the page, heading links, details panel, tree row menu, tree filter and views, quick search, recent and favourites menus, spaces directory, keyboard shortcuts, print | Nothing new |
| C | **Working together** | Comments, inline comments, reactions, mentions, tasks with people and dates, sharing, watching, notifications, e-mail | A mail server setting |
| D | **Organising** | Labels, templates, blog posts, owner and status, archive, first dynamic blocks | Nothing new |

After that the roadmap continues with waves E to H, then wave I for databases. Moving to and from Confluence and other large tools comes very late (phase 11, ADR-028).

## Non-functional requirements

Details are in 06 and 07.

- Thousands of users per instance. Page loads under 300 ms (p95) at 5,000 simulated users.
- RPO and RTO at most 4 hours.
- Zero-downtime upgrades between consecutive releases.
- Runs on Docker, Kubernetes and LXC (Proxmox).
- WCAG 2.2 AA.
- All text translatable, and right-to-left ready.
- Runs in Chrome and Edge 123, Firefox 120 and Safari 17.5 or newer, the first versions with the CSS function `light-dark()` that every colour uses (spec 123, D8).

## After 1.0

The order stays: AI, then the platform (API, webhooks, apps, marketplace), then linked instances, then the work module, then mobile apps, and last migration between products.
