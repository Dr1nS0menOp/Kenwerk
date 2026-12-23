# 08.5: The waves to 1.0, and after

On 2026-11-30 the product owner lifted the feature freeze of 2026-11-13 (ADR-055). This chapter is the study that follows from it (study RP1). It sorts every open line of the blueprint into build waves, says which waves a credible 1.0 needs, and gives one order to build them in.

The lift is the product owner's decision. The sorting, the marks for 1.0 and the order were decided on the product owner's behalf on 2026-11-30 and may be overruled. The questions that are really the product owner's are at the end, each with a recommendation.

## 5.1 What was counted

A script read every requirement line of `docs/blueprint/` (the form `- **ABC-123** · status · text`) at commit `e68e9971` of `main`. It found 3,788 requirements: 2,498 built, 265 partly, 670 new, 256 for later, 51 on the roadmap by phase, and 48 that are replaced or decided against. A requirement that stands in two files, as 26 of blueprint 07 do, is counted once. Seven lines of chapter 3 of blueprint 03 had a damaged separator since 2026-11-06, so no count found them until now; they are repaired.

After the check of 5.2 the count is 2,558 built, 302 partly, 571 new and 258 for later. The 873 open lines (571 new, 302 partly) are what this chapter sorts. Blueprint 03 holds 480 of them (355 new, 125 partly). The others are in blueprints 04 to 07 (lines on security and operations), 09 (the three enterprise document features) and 11 (the console, spec 075).

## 5.2 What the check against the code found

Before any line was sorted, 162 lines were checked against the code: the routes, the screens, the texts in `en.json` and the tests.

| What was checked | Lines | Status changed |
|---|---|---|
| Blueprint 03: the lines of the first waves, read against their screens | 28 | 7 |
| Blueprint 11: the lines that wave CS1 of spec 075 built on 2026-11-14 | 35 | 34 |
| Blueprint 09: every line still marked new, against the tests of waves DC1 to DC5, PB1 to PB4 and GT1 to GT5 | 54 | 48 |
| Blueprints 06, 07 and 08, and three lines of blueprint 03, where a later wave or page was known | 45 | 16 |
| Total | 162 | 105 |

The 105 changes: 56 lines went from new to built, 41 from new to partly, 5 from partly to built, 2 from new to later, and 1 from built to partly. That last one is COL-095: asking before a publish replaces a newer version is built (spec 106), a note on opening the editor is not. A line that became partly now says what is still open. The report `docs/reports/2026-11-30-study-rp1.md` names every changed line.

Three things follow.

- **The statuses of blueprints 09 and 11 were written before their waves and never turned.** That is fixed here for the lines that were new. Their lines marked partly do not say what is open; the waves DC6, PB5, PB6 and GT6 start by finding that out.
- **Blueprint 03 is mostly right, but not wholly.** Of 25 lines marked new that were read against their screens, 5 turned out to be built in part or in full. The other new lines of blueprint 03 were not checked one by one, so about one in five may hold less work than it says.
- **So every wave starts by checking its own lines against the code**, as the study that opens each wave already asks (09, "Every phase starts with a study"), and turns a stale status in the same pull request.

## 5.3 How a wave is described

- **Lines** are the open lines the wave closes. A wave stays inside one area or one screen.
- **Size** is the work, not the count: **S** is about half a day of building (3 to 4 hours), **M** about 6 hours, **L** about 9 hours. Waves so far took 3 to 10 hours and turned a median of 17 lines into built.
- **Model.** Sonnet builds a wave that is well bounded and follows a pattern that exists: a screen, a list, an endpoint in the style of its neighbours. Opus builds a wave that touches security, permissions, things that happen at the same time, a migration that is risky while two releases run together, or a choice of design that is still open. **Sonnet, Opus review** (since study AU, spec 121): Sonnet builds the wave, and an Opus review covers only the functions its spec names, with their tests and mutation lines.
- **Editor** says whether the wave touches the editor. *The format* means the document format or the shared draft, which the suggest-mode waves SG2 to SG9 change: only one such wave builds at a time. *Screens of the editor* means its tools or menus only, which can lead to a rebase but not to a clash of formats.
- **Product owner** says whether an answer is needed before the wave can be planned.
- **1.0** means a credible 1.0 needs the wave: daily use by a team, safety, the integrity of data, accessibility, or upgrades. Everything else is **after 1.0**, however useful, because 1.0 must stay within reach.

Four series are already planned in specs of their own and keep their plans: suggest mode (SG2 to SG9, spec 105, ADR-054; the product owner answered on 2026-11-29 that SG2 to SG7 come before 1.0, and SG8 and SG9 if time allows), updates and release channels (UP3 to UP7, spec 103, which the product owner asked for before 1.0), the console (CS2 to CS6, spec 075) and the release without NATS (EV3, spec 068). They have a place in the order of 5.7. Wave MC6 of spec 096, wave SR4 of spec 080 and stage 7 of spec 091 are planned in their specs as well; this study did not weigh them. Stage 7 of spec 091 shares the format machinery with waves AU4 and AU6, built by whichever comes first (spec 121, D21).

## 5.4 Waves that count for 1.0

29 waves, 265 lines, about 192 hours of building. The first 15 (191 lines, about 84 hours) are what study RP1 found; AV1 joined on 2026-11-30, when the product owner chose a scanner for files before 1.0 (ADR-056, answer 7). CI1 (2 lines, about 9 hours) joined on 2026-12-06, when the product owner moved the Confluence importer before 1.0 (ADR-057). The last 13, AU1 to AU13 (72 lines, about 99 hours), joined on 2026-12-07, when the product owner decided that every automation wave comes before 1.0 (ADR-058, answers 1 and 2 of spec 121); AU12 still waits for SG5. They count for 1.0 by that decision, not by the tests above: automation is an experimental part and still starts off on a new installation (ADR-043).

| Wave | Name | Lines | Size | Model | Depends on | Editor | Product owner | Why 1.0 needs it |
|---|---|---|---|---|---|---|---|---|
| **EM1** | Changing your own e-mail address | 5 | M | Opus | none | no | no | A person must be able to correct their own address, which is also what they log in with |
| **CD1** | Compliance and key documents, no code | 12 | S | Opus | none | no | no | The lines say themselves that they belong before 1.0, and an operator needs them to answer for the installation |
| **HD1** | Small hardening lines of blueprint 06 | 6 | S | Opus | none | no | no | Safety: open lines of blueprint 06 in the stable set |
| **RL1** | Limits on requests | 4 | M | Opus | none | no | no | Safety: the load of one person or one script has a bound, as the level of SEC-001 asks |
| **IP1** | Signing in only through the identity provider | 9 | M | Opus | EM1 (same account screens) | no | question 5, on SEC-176; the recommendation changes nothing | Safety: an administrator can make the identity provider the only way in for its accounts |
| **LV1** | When someone leaves | 4 | S | Opus | none | no | no | Data care for a team in daily use: pages keep an owner and a way in when a person leaves |
| **PT1** | Marks that never rest on colour | 16 | M | Sonnet | HP1 (it changes the same section heads) | no | no | Accessibility: required fields, links, states and locked controls are told in words, as WCAG 2.2 AA asks |
| **HS1** | What needs a person reaches a person, and where a finder reports | 4 | S | Opus | none | no | no | Safety: the result of the daily checks is told to the people who can act on it |
| **OS1** | Optional services kept apart | 4 | S | Opus | none | no | no | Safety: the Medium lines of blueprint 06 on the helpers that read files |
| **FV1** | Formats that cross versions, and a space made whole | 2 | M | Opus | SG2 (so the proposal format is in the test) | no | no | Upgrades and data integrity: OPS-070 is an open High line (beta criterion F4) |
| **MU1** | A mutation for every security rule | 2 | M | Opus | PM1 (same scripts) | no | no | The checks stand in for a reviewer, so every rule of blueprint 06 needs a check that fails without it |
| **DC6** | Document control: what is still open | 25 | L | Opus | none | screens of the editor | no | Document control is in the stable set, and its open lines are about who sees which version and about its proofs |
| **CS2** | The worker in Go and its tasks (spec 075) | 93 | L | Opus | none | no | yes: question 3 | Data integrity: the base for a worker on every platform (CS6); question 3 |
| **CS6** | A worker on Kubernetes, LXC and the packages (spec 075) | 3 | M | Opus | CS2 | no | yes: question 3 | Data integrity: backups that happen by themselves on every platform Kenwerk installs on; question 3 |
| **AV1** | A scanner for files: ClamAV, or a hook for the operator's own | 2 | M | Opus | none | no | answered (ADR-056) | Safety: the level of SEC-001 asks for files through a scanner (ASVS 5.4.3), and the product owner chose it before 1.0 |
| **CI1** | Importing a space backup from Confluence in CSV form (spec 119) | 2 | L | Opus | none | no | answered (ADR-057) | Daily use by a team: a team that moves to Kenwerk brings its spaces along; the product owner chose it before 1.0 |
| **AU1** | Editing the chain: remove, drag, zoom, undo | 5 | M | Sonnet | none | no | no (the product owner's test settled it) | The product owner decided on 2026-12-07 that every automation wave comes before 1.0; the part still starts experimental and off (ADR-043, spec 121 D20) |
| **AU2** | The rule's own screen: Rule, Runs and Settings | 3 | M | Sonnet, Opus review | AU1 | no | no | The product owner decided on 2026-12-07 that every automation wave comes before 1.0; the part still starts experimental and off (ADR-043, spec 121 D20) |
| **AU3** | The Automation screen | 23 | L | Sonnet, Opus review | none (the first of AU2 and AU3 builds the run table) | no | no | The product owner decided on 2026-12-07 that every automation wave comes before 1.0; the part still starts experimental and off (ADR-043, spec 121 D20) |
| **AU4** | For each and its sets, and the format machinery | 4 | L | Opus | none | no | yes: PLT-071 asks for a study of its own | The product owner decided on 2026-12-07 that every automation wave comes before 1.0; the part still starts experimental and off (ADR-043, spec 121 D20) |
| **AU5** | For each on the screen | 2 | M | Sonnet | AU1, AU4 | no | no | The product owner decided on 2026-12-07 that every automation wave comes before 1.0; the part still starts experimental and off (ADR-043, spec 121 D20) |
| **AU13** | Sweeps over a scope: one rule over a space | 3 | L | Opus | AU4, AU5 | no | no | The product owner decided on 2026-12-07 that every automation wave comes before 1.0; the part still starts experimental and off (ADR-043, spec 121 D20) |
| **AU6** | Rules: conditions, with a query in the search syntax | 8 | L | Sonnet, Opus review | none (the first of AU4, AU6 and stage 7 of spec 091 builds the format machinery) | no | yes: PLT-065 and PLT-067 ask for a study of their own | The product owner decided on 2026-12-07 that every automation wave comes before 1.0; the part still starts experimental and off (ADR-043, spec 121 D20) |
| **AU7** | Rules: values | 2 | M | Sonnet, Opus review | none | no | no | The product owner decided on 2026-12-07 that every automation wave comes before 1.0; the part still starts experimental and off (ADR-043, spec 121 D20) |
| **AU8** | Rules: actions, and the guard for dangerous steps | 4 | L | Sonnet, Opus review | none | no | no | The product owner decided on 2026-12-07 that every automation wave comes before 1.0; the part still starts experimental and off (ADR-043, spec 121 D20) |
| **AU9** | Signed incoming webhooks | 3 | L | Opus | AU2, AU7 | no | no | The product owner decided on 2026-12-07 that every automation wave comes before 1.0; the part still starts experimental and off (ADR-043, spec 121 D20) |
| **AU10** | Signed outgoing calls, and automation through the API and MCP | 3 | M | Sonnet, Opus review | none | no | no | The product owner decided on 2026-12-07 that every automation wave comes before 1.0; the part still starts experimental and off (ADR-043, spec 121 D20) |
| **AU11** | Rules: details, owner, labels, templates and new triggers | 10 | L | Sonnet, Opus review | none | no | no | The product owner decided on 2026-12-07 that every automation wave comes before 1.0; the part still starts experimental and off (ADR-043, spec 121 D20) |
| **AU12** | A rule button in the text | 2 | M | Opus | SG5 | yes, the format | no | The product owner decided on 2026-12-07 that every automation wave comes before 1.0; the part still starts experimental and off (ADR-043, spec 121 D20) |

Their lines:

| Wave | Lines |
|---|---|
| **EM1** | ACC-086, ACC-087, ACC-113, SEC-192, SEC-921 |
| **CD1** | OPS-087, SEC-008, SEC-705, SEC-901, SEC-916, SEC-927, SEC-932, SEC-933, SEC-941, SEC-1007, SEC-1008, SEC-1042 |
| **HD1** | SEC-136, SEC-255, SEC-319, SEC-334, SEC-355, SEC-384; it also built answers 10 and 11 of ADR-056 (SEC-931, SEC-934) |
| **RL1** | SEC-109, SEC-231, SEC-232, SEC-274 |
| **IP1** | ACC-100, ACC-101, ACC-110, ADM-140, ADM-141, SEC-106, SEC-148, SEC-151, SEC-176 |
| **LV1** | ACC-073, ADM-010, SEC-913, SEC-919 |
| **PT1** | ADM-088, ADM-089, ADM-093, ADM-101, ADM-102, ADM-124, NAV-112, NAV-146, NAV-151 to NAV-153, NAV-155, NAV-156, NAV-158, NAV-165, NAV-170 |
| **HS1** | OPS-101, SEC-655, SEC-656, SEC-1032 |
| **OS1** | ARC-089, SEC-513, SEC-525, SEC-532 |
| **FV1** | OPS-070, TPL-008 |
| **MU1** | SEC-005, SEC-243 |
| **DC6** | DOC-007, DOC-010, DOC-011, DOC-100, DOC-104, DOC-120, DOC-140, DOC-300, DOC-302, DOC-303, DOC-331, DOC-332, DOC-401, DOC-532, DOC-608, DOC-772, DOC-801, DOC-821, DOC-823, DOC-1000, DOC-1020, DOC-1105, DOC-1211, DOC-1252, DOC-1305 |
| **CS2** | CSL-300 to CSL-304, CSL-310, CSL-320, CSL-321, CSL-351 to CSL-353, CSL-356, CSL-357, CSL-359, CSL-361, CSL-362, CSL-400, CSL-401, CSL-405 to CSL-413, CSL-420, CSL-423, CSL-430 to CSL-434, CSL-440 to CSL-444, CSL-447, CSL-448, CSL-450 to CSL-455, CSL-560, CSL-562, CSL-570, CSL-574, CSL-595, CSL-596, CSL-602, CSL-603, CSL-605 to CSL-607, CSL-611, CSL-700, CSL-703, CSL-705, CSL-709, CSL-711, CSL-800, CSL-801, CSL-805 to CSL-811, CSL-816, CSL-818, CSL-830, CSL-831, CSL-835, CSL-836, CSL-900 to CSL-905, CSL-940 to CSL-946, CSL-948 |
| **CS6** | CSL-006, CSL-421, CSL-422 |
| **AV1** | SEC-333, FIL-021 |
| **CI1** | EXC-031 (the CSV form; the XML and HTML exports follow in CI4 and CI3, after 1.0 unless the product owner moves them; the XML export was called CI2 until 2026-12-20, when that name went to the import through the REST API, spec 125), SEC-354 |
| **AU1** | PLT-085, PLT-165 to PLT-168 |
| **AU2** | PLT-169 to PLT-171 |
| **AU3** | PLT-105 to PLT-116, PLT-118 to PLT-128 |
| **AU4** | PLT-071 to PLT-073, PLT-077 |
| **AU5** | PLT-137, PLT-138 |
| **AU13** | PLT-172 to PLT-174 |
| **AU6** | PLT-026, PLT-064 to PLT-069, PLT-146 |
| **AU7** | PLT-075, PLT-076 |
| **AU8** | PLT-027, PLT-176 to PLT-178 |
| **AU9** | PLT-179 to PLT-181 |
| **AU10** | PLT-145, PLT-182, PLT-184 |
| **AU11** | PLT-059, PLT-060, PLT-079, PLT-080, PLT-082 to PLT-084, PLT-086, PLT-088, PLT-144 |
| **AU12** | PLT-062, PLT-063 |

Notes:

- **CS2** carries the rules of the whole console series: the criteria of chapter 11.3, the worker pattern, the three tiers of guard, and the edge cases of the worker. Spec 075 says which of them each of the waves CS2 to CS6 builds, and it wins where this table differs. Its study (spec 118) split it in two: CS2a, the worker in Go and what it reports, which CS6 needs; and CS2b, the tasks. CSL-591, the hourly events check, which spec 075 places in CS2 and this row left out, was built in CS2a.
- **CD1** has no lawyer to ask (ADR-029). A line that asks for one gets a starting text that says no lawyer read it (question 8).
- **DC6** holds lines marked partly that do not say what is open. Its study finds that out first; what turns out to be built is turned, and the wave may then be an M.
- **PT1** changes marks that every screen shares, so many design pictures change with it. It builds alone among the waves that change the look (PT2, PT3, PT4).

## 5.5 Waves after 1.0

42 waves, 460 lines, about 270 hours of building. Most of the lines come from the screens study of 2026-11-14 (ADR-045): they rearrange or extend something that works today. The 13 automation waves AU1 to AU13 (72 lines, about 99 hours) were here until 2026-12-07 (study AU, spec 121, ADR-058, had re-cut AU1 to AU3 into them); the product owner then decided that they come before 1.0, so they moved to 5.4 with all their lines. Before the move this section held 55 waves, 532 lines and about 369 hours.

| Wave | Name | Lines | Size | Model | Depends on | Editor | Product owner | Why it can wait |
|---|---|---|---|---|---|---|---|---|
| **AL1** | The audit log as pictured | 5 | M | Sonnet | none | no | no | The log works and exports today; this is arrangement and more filters |
| **FL1** | Files of a space | 4 | S | Sonnet | none | no | no | The list works today; this adds sorting, a filter and labels in the row |
| **GP1** | Groups in the administration | 5 | M | Sonnet | none | no | no | Groups work today; this is the list as pictured and one line under a group's name |
| **SA1** | Statuses and approvals of a space | 6 | S | Sonnet | none; not beside SG4, which adds a setting to the same section | no | no | The section works today; this is its arrangement |
| **TS1** | The trash of a space and of the instance | 6 | M | Sonnet | none | no | no | Restore and purge work today; emptying in one step and progress are comfort |
| **PT2** | Messages, menus, notes and help links | 11 | M | Sonnet | HP1, PT1 | no | no | Look: the pieces exist and work |
| **PT3** | Forms and settings screens | 21 | L | Sonnet | PT1 | no | no | Look: every form works today |
| **PT4** | Lists, tables, empty and loading states | 19 | L | Sonnet | PT1 | no | no | Look: every list works today |
| **NT1** | The feed as cards and the notification panel | 10 | M | Sonnet | none | no | no | The feed and the panel work today |
| **TE1** | The tree, its Create row and the order of pages | 12 | M | Sonnet | none | no | no | The tree works today; this is its arrangement and a second place to order pages |
| **SP1** | People of a space and the access of new spaces | 7 | M | Opus | GP1 (the line under a group's name) | no | yes: how the list and the starting sets combine (SPC-088) | Access works today through the Access screen; this adds a second arrangement and a default |
| **DS1** | Details of a space and the personal space | 6 | S | Sonnet | none | no | no | Arrangement, and a picture for a personal space |
| **LY1** | Layout of a space: header, footer, width and density | 10 | L | Opus | SG4 (the same strip of the editor) | screens of the editor | yes: whether header and footer go into exports and versions (SPC-159) | New choices for the look of a page; nothing depends on them |
| **PG1** | The page: its tools, More and Convert | 6 | M | Sonnet | none | no | no | Every function exists; this is where it sits |
| **BT1** | Block templates: the gallery and the starter set | 5 | M | Sonnet | SG4 | screens of the editor | no | A new aid for writers |
| **ED1** | New blocks: tabs, a single column, a page made from the text | 9 | L | Opus | SG5 (the format of proposals is settled and proven) | yes, the format | no | New kinds of block, which change the document format |
| **ED2** | Loose ends of the editor and of reading | 10 | M | Opus | SG5 | yes, the format | no | Each is small and none blocks daily use |
| **BK1** | Dynamic blocks: a time limit, fact values, the person picture | 5 | M | Opus | SG5 | yes, the format | no | New blocks; a read is already cut off after 15 seconds |
| **BK2** | Blocks of document control, drawings shown elsewhere, viewers in the page | 8 | M | Opus | SG5, DC6 | yes, the format | yes: whether another page's state may show at all (BLK-090) | New blocks |
| **MA1** | Mail and formats of the instance: per kind, defaults, language | 7 | M | Sonnet | none | no | no | Only one language ships until translations open at 1.0; it must land before the first translation |
| **SH1** | Share: give access in the dialog, inspect | 5 | S | Opus | none | no | yes: whether to suggest people at all (COL-104) | Sharing works today; the lock is one step away |
| **TM1** | Templates: the screen, starter sets and a space's own choice | 14 | M | Sonnet | none | no | no | Templates work today from the gallery |
| **AC1** | Your account: profile fields, preferences and link preferences | 7 | M | Sonnet | IP1 (same screens) | screens of the editor | no | New optional fields and choices |
| **PA1** | People in the administration: users, guests, service accounts, the provider | 14 | M | Sonnet | PT4 (tiles and the count line) | no | no | The lists work today; this is their arrangement and three sections of their own |
| **PR1** | Instance permissions and roles as tables | 7 | M | Opus | GP1 | no | no | Permissions and roles can be given today; this is their arrangement |
| **PX1** | Permission export, access overview, access check and the report of restrictions | 14 | M | Opus | none | no | no | Tools for an audit of access; the rule itself is built and tested |
| **SU1** | The summary of the administration | 9 | M | Sonnet | PT4 | no | no | The summary works today with its list of what needs attention |
| **LO1** | Look of the instance and where people land | 9 | M | Sonnet | PT3 (the drop zone and the preview) | no | no | Look |
| **WN1** | What is new, the Experimental mark and announcements | 11 | M | Sonnet | PT1 | screens of the editor | no | Comfort for administrators |
| **SL1** | Spaces in the administration: the list and space reports | 5 | S | Sonnet | PT4 (pills and paging) | no | no | The list works today |
| **SE1** | Security and system screens | 14 | M | Sonnet | none | no | no | Read-only screens over what the commands already show |
| **PD1** | PDF design | 14 | M | Sonnet | PT3 | no | yes: fonts for every script need a licence the dependency rule allows (EXC-068) | PDF export works today with one design |
| **XI1** | The Export section of a space and Import a space | 10 | M | Sonnet | PT3 | no | no | Export and import work today; this is their arrangement |
| **SS1** | Single shared pages: who allows them, and their lists | 10 | M | Opus | none | no | yes: whether switching off withdraws or only stops new ones (EXC-088) | Shared pages exist and can be withdrawn one by one today |
| **IN1** | Insights by topic | 10 | M | Sonnet | none | no | no | Analytics is an optional part that starts off |
| **DB1** | Databases: more columns, views, and a database shown in a page | 7 | L | Opus | SG5 | yes, the format | no | Databases are an experimental part |
| **PB5** | Draft and published spaces: rights, leaks, audit and upgrades still open | 32 | L | Opus | none | no | no | Publishing is an experimental part |
| **PB6** | Draft and published spaces: search, notifications and screens still open | 16 | M | Sonnet | PB5 | no | no | Publishing is an experimental part |
| **GT6** | Guided templates: what is still open | 20 | L | Opus | none | no | no | Guided templates are an experimental part |
| **CS3** | The restore test and the backup target from the console (spec 075) | 21 | L | Opus | CS2 | no | no | The restore drill and the script already test restores |
| **CS4** | Prune, contract migrations and the events switch from the console (spec 075) | 21 | L | Opus | CS2 | no | no | Each stays a command until then |
| **CS5** | Replacing the key from the console (spec 075) | 18 | L | Opus | CS2 | no | no | The commands stay and are documented |

Their lines:

| Wave | Lines |
|---|---|
| **AL1** | ADM-178, ADM-179, ADM-181 to ADM-183 |
| **FL1** | FIL-055 to FIL-058 |
| **GP1** | ACC-123 to ACC-126, NAV-154 |
| **SA1** | ADM-036, PAG-132 to PAG-136 |
| **TS1** | ADM-174, ADM-175, PAG-137 to PAG-139, SPC-075 |
| **PT2** | NAV-114, NAV-145, NAV-147 to NAV-150, NAV-159, PAG-129, PAG-130, PLT-160, SPC-123 |
| **PT3** | ADM-079, ADM-083, ADM-092, ADM-094, ADM-096 to ADM-100, NAV-160 to NAV-164, NAV-167 to NAV-169, NAV-171, SPC-151, SPC-154, SPC-155 |
| **PT4** | ADM-066, ADM-104 to ADM-106, ADM-108 to ADM-113, ADM-115, ADM-166, NAV-122, NAV-123, NAV-173 to NAV-177 |
| **NT1** | COL-064, COL-117, COL-119, COL-120, NAV-016, NAV-058, NAV-107 to NAV-109, ORG-068 |
| **TE1** | PAG-073, SPC-025, SPC-060, SPC-109 to SPC-115, SPC-117, SPC-125 |
| **SP1** | SPC-088 to SPC-090, SPC-118, SPC-119, SPC-121, SPC-122 |
| **DS1** | SPC-079, SPC-091, SPC-093, SPC-095, SPC-132, SPC-133 |
| **LY1** | ADM-148, PAG-152 to PAG-158, SPC-158, SPC-159 |
| **PG1** | PAG-005, PAG-024, PAG-131, PAG-145, PAG-147, PAG-150 |
| **BT1** | EDT-189, EDT-192 to EDT-195 |
| **ED1** | EDT-058, EDT-074, EDT-198 to EDT-200, EDT-219 to EDT-222 |
| **ED2** | COL-095, COL-098, COL-100, COL-101, EDT-138, EDT-143, EDT-149, PAG-092, SEC-320, SEC-548 |
| **BK1** | BLK-070, BLK-072 to BLK-074, BLK-076 |
| **BK2** | BLK-066, BLK-067, BLK-077, BLK-086 to BLK-090 |
| **MA1** | ADM-022, ADM-152, ADM-153, COL-078, COL-080, COL-121, COL-122 |
| **SH1** | ACC-072, COL-043, COL-104, COL-108, PAG-035 |
| **TM1** | ADM-035, ADM-176, ADM-177, ORG-059, ORG-075 to ORG-084 |
| **AC1** | ACC-025, ACC-109, ACC-117 to ACC-119, EDT-201, EDT-203 |
| **PA1** | ACC-133 to ACC-135, ACC-139 to ACC-144, ACC-146, ADM-129 to ADM-132 |
| **PR1** | ACC-148 to ACC-154 |
| **PX1** | ACC-156 to ACC-160, ACC-163 to ACC-168, ADM-164, ADM-165, SEC-926 |
| **SU1** | ADM-116 to ADM-123, ADM-127 |
| **LO1** | ADM-133 to ADM-139, ADM-142, ORG-085 |
| **WN1** | ADM-067, ADM-144 to ADM-146, ADM-154 to ADM-157, EDT-188, NAV-178, PLT-101 |
| **SL1** | ADM-162, ADM-163, ADM-171 to ADM-173 |
| **SE1** | ADM-125, ADM-126, ADM-186 to ADM-189, ADM-192, ADM-193, ADM-195, ADM-196, ADM-203 to ADM-206 |
| **PD1** | EXC-012, EXC-056 to EXC-068 |
| **XI1** | EXC-049 to EXC-053, EXC-072 to EXC-076 |
| **SS1** | EXC-080 to EXC-089 |
| **IN1** | PLT-016, PLT-019, PLT-051 to PLT-058 |
| **DB1** | OTH-010 to OTH-013, OTH-023, OTH-028, OTH-029 |
| **PB5** | PUB-011, PUB-102, PUB-107, PUB-109, PUB-201, PUB-240, PUB-241, PUB-302, PUB-330, PUB-332, PUB-344, PUB-452, PUB-520, PUB-531, PUB-601, PUB-631, PUB-632, PUB-634, PUB-833, PUB-900, PUB-904, PUB-913, PUB-1002, PUB-1003, PUB-1005, PUB-1034, PUB-1040, PUB-1041, PUB-1063, PUB-1306, PUB-1307, PUB-1309 |
| **PB6** | PUB-803, PUB-804, PUB-811, PUB-812, PUB-814, PUB-815, PUB-822, PUB-830 to PUB-832, PUB-1066, PUB-1216, PUB-1222, PUB-1232, PUB-1241, PUB-1242 |
| **GT6** | TPL-005, TPL-022, TPL-063, TPL-112, TPL-121, TPL-141, TPL-143, TPL-150, TPL-210, TPL-512, TPL-522, TPL-603, TPL-840, TPL-843, TPL-1010, TPL-1011, TPL-1013, TPL-1025, TPL-1030, TPL-1043 |
| **CS3** | CSL-503 to CSL-505, CSL-510 to CSL-516, CSL-706, CSL-802, CSL-815, CSL-910 to CSL-916, CSL-947 |
| **CS4** | CSL-531, CSL-535 to CSL-538, CSL-561, CSL-563, CSL-564, CSL-591 to CSL-593, CSL-704, CSL-708, CSL-817, CSL-820, CSL-821, CSL-920 to CSL-923, OPS-119 |
| **CS5** | CSL-550 to CSL-559, CSL-701, CSL-707, CSL-710, CSL-819, CSL-930 to CSL-933 |

Notes:

- **PT2, PT3 and PT4** build the shared pieces (messages and notes, forms, lists and their empty states) before the screens that use them. A screen wave that names one of them under "Depends on" waits for it, so nothing is built twice.
- **ED1, ED2, BK1, BK2, AU12 and DB1** add or change kinds of block, so they wait until suggest mode has settled the format (SG5) and then build one at a time.
- **DB1, PB5, PB6, GT6 and IN1** belong to parts that start off on a new installation (ADR-043). They can never hold 1.0 back.
- **AU1 to AU13** are in 5.4 since 2026-12-07 (the product owner's answers 1 and 2 of spec 121). Their part still starts off on a new installation. Spec 121, whose table "Every planned line, and where it lands" proves that each line of the former AU1 to AU3 is still in a wave, holds their plan. Stage 7 of spec 091 keeps its place; the format machinery is built by whichever of AU4, AU6 and stage 7 comes first.

## 5.6 Lines that are no wave of this plan

172 open lines are not in a wave above, each for a stated reason.

| Where they go | Lines | Which |
|---|---|---|
| Taken by wave HP1, which runs now | 6 | NAV-113, NAV-115, NAV-116, NAV-118 to NAV-120 |
| Suggest mode, waves SG2 to SG9 of spec 105 | 39 | ACC-172 to ACC-176, COL-135 to COL-140, EDT-224 to EDT-239, EXC-090 to EXC-092, PAG-166 to PAG-170, PLT-162 to PLT-164, SPC-162 |
| Measured on the test server at the end: the stress test, the soak and the restore time | 28 | COL-096, CSL-712, DOC-1306, EDT-150, OPS-015, OPS-050, OPS-055, OPS-078, OPS-108 to OPS-113, PUB-1101, PUB-1104, PUB-1105, PUB-1107, PUB-1108, SEC-639, SEC-816, TPL-023, TPL-900 to TPL-904, TPL-907 |
| Updates and release channels, waves UP3 to UP7 of spec 103 | 1 | SEC-648 |
| Decided by wave EV3 of spec 068 | 1 | OPS-083 |
| Proven by the first tagged releases, or a setting of the repository | 15 | DOC-1106, OPS-032, OPS-042, OPS-094, OPS-096, PRM-197, SEC-1003, SEC-1006, SEC-1015, SEC-1017, SEC-1018, SEC-1031, SEC-1033, SEC-1041, TPL-1108 |
| Guides and statements written with the 1.0 test report (CD2) | 7 | SEC-001, SEC-007, SEC-210, SEC-331, SEC-714, SEC-815, SEC-918 |
| More than one node, or a platform never run on a real host: after 1.0, with any larger claim | 18 | ARC-007, ARC-218, ARC-228, ARC-231, OPS-002, OPS-004, OPS-011, OPS-023, OPS-031, OPS-033, OPS-051, OPS-052, OPS-079, OPS-084 to OPS-086, OPS-091, OPS-114 |
| A line that lists sections; it is built when the waves of its sections are | 13 | ACC-105, ADM-068, ADM-069, ADM-071 to ADM-075, NAV-125, SPC-139, SPC-141 to SPC-143 |
| The open part waits for something of a later phase: apps, calendars, chat, a file renderer, linked instances | 13 | BLK-069, COL-106, DAT-002, DAT-099, FIL-026, NAV-089, PAG-148, PLT-037, PLT-041, SPC-026, SPC-097, SPC-144, SPC-160 |
| Decided otherwise, or not a thing to build; the line needs rewording, not a wave | 31 | DOC-1251, EDT-006, EDT-165, OPS-039, OPS-053, OPS-097, OPS-102, PUB-1044, RMP-003 to RMP-005, RMP-010 to RMP-015, RMP-020 to RMP-025, RMP-030 to RMP-033, SEC-006, SEC-014, SEC-533, SEC-1024 |

## 5.7 One order

The rules for building side by side:

- A free builder takes the first wave of the order that can start and that does not clash with a wave that is building. A builder on Sonnet takes the first Sonnet wave.
- **One wave at a time on the format of the editor**: the suggest-mode waves, and after SG5 the waves marked "the format".
- **One wave at a time on the shared look**: PT1 to PT4.
- **One wave at a time on the account screens**: EM1, IP1, AC1.
- Two waves in the administration can build together; the second rebases. A wave with a migration takes its number when it rebases.
- The waves that run now keep their areas: HP1 (help, the sentences that open a settings section, contacting the administrators) and PM1 (the speed of the tests). Wave DV2 (scheduled publishing and the shared draft) landed while this study was written and changed no status.

The waves that count for 1.0 come first. The build machine has had room for three builders since 2026-11-30; the order works for two as well.

| # | Wave | Model | Size | Can start | Remark |
|---|---|---|---|---|---|
| 1 | **EM1** | Opus | M | landed | Landed 2026-12-04: spec 108, changing your own address, without a migration |
| 2 | **CD1** | Opus | S | landed | Documents only. Landed 2026-11-30: `docs/compliance/` and `docs/operations/what-ha-protects.md` |
| 3 | **HD1** | Opus | S | landed | Landed 2026-12-04 (spec 109), with SEC-931 and SEC-934 of ADR-056 |
| 4 | **RL1** | Opus | M | landed | Landed 2026-12-05: spec 110, limits on requests per person, and failed logins counted in the database (migration 0090) |
| 5 | **SG2** | Opus | M | now | The suggest-mode waves follow each other, one at a time |
| 6 | **HS1** | Opus | S | landed | Landed 2026-12-07 (spec 113), with migration 0093; the project's own `security.txt` waits for its site (SEC-1032 partly) |
| 7 | **LV1** | Opus | S | landed | Landed 2026-12-07: spec 114, pages nobody can open told to the people who run the space, the hand-over of pages, and the reminder of accounts disabled long ago (migration 0094) |
| 8 | **OS1** | Opus | S | landed | Landed 2026-12-07: spec 115, every optional service apart, the helper in two halves, the real Collabora and draw.io tried (migration 0095) |
| 9 | **DC6** | Opus | L | built | Built 2026-12-06 (spec 116): 15 lines built, the other 10 partly with what is open, without a migration. Lands when its pull request is merged |
| 10 | **IP1** | Opus | M | landed | Landed 2026-12-07: spec 117, signing in only through the identity provider, and back-channel logout (migration 0096) |
| 11 | **PT1** | Sonnet | M | when HP1 has landed | The first wave for a builder on Sonnet; changes many pictures |
| 12 | **CS2** | Opus | L | CS2a landed; CS2b built 2026-12-15, waits to land | Built in two parts (spec 118, D1). CS2a landed 2026-12-07: the worker in Go, what it reports, the Worker section and the hourly events check (migration 0097; 31 lines built, 20 partly). CS2b holds the tasks: `ops.tasks`, the tiers, codes for every third-tier task, cancel, the cleaner and the Configuration page per process (43 lines, listed in spec 118). CS2b is built (migrations 0115 and 0116): no kind of task exists before 1.0, so the production list is empty and the machinery is proven with kinds the tests register; console reads are open to a token with `admin:system` (D23, the product owner's decision of 2026-12-06) |
| 13 | **UP3** | Opus | M | when question 4 of spec 103 is answered | Spec 103 orders UP3 to UP7 |
| 14 | **SG3** | Opus | L | when SG2 has landed and a release holds it (question 4) |  |
| 15 | **FV1** | Opus | M | when SG2 has landed |  |
| 16 | **MU1** | Opus | M | when PM1 has landed |  |
| 17 | **AV1** | Opus | M | built | Built 2026-12-05 (spec 111): both, ClamAV through clamd and the operator's own scanner through clamd or ICAP, as the experimental part Virus scanner. Lands when its pull request is merged |
| 17a | **CI1** | Opus | L | landed | Landed 2026-12-07 (spec 119), with migration 0098: the space backup in CSV form, before 1.0 by the product owner's decision of 2026-12-06 (ADR-057); the XML and HTML exports follow as CI4 and CI3 (the XML export was called CI2 until 2026-12-20) |
| 17b | **CI1b** | Sonnet, with Opus for the permissions part | M | landed | Landed 2026-12-08 (spec 119), built 2026-12-07: after the product owner ran CI1 on a real space, the people step, the macros that have an equal, Jira links, real folders, the three tables with a home here, and counts per macro and per app; groups only when an administrator confirms them; no migration |
| 17c | **CI1c** | Sonnet, with Opus for the lists that reach across what a reader may see | S | built | Built 2026-12-15 (spec 119, D40 to D45): the four macros that CI1b left as notes (`contentbylabel` and `tasks-report-macro` as lists of this space only, `multiexcerpt` as an excerpt, `document-state` as one line) and the report counted again after the choices; no migration. Lands when its pull request is merged |
| 17d | **CI2a to CI2f** | Sonnet, with Opus reviews of the credential, the outward read, the people and restrictions, and the catch-up | L, then five of M | studied | Studied 2026-12-20 (spec 125, ADR-062): the import through Confluence Cloud's REST API, reusing spec 119; before 1.0 by the product owner's decision of 2026-12-20; not yet counted in the figures of this chapter |
| 18 | **UP4** | Opus | M | when UP3 has landed |  |
| 19 | **SG4** | Opus | M | when SG3 has landed | Not beside SA1: the same section of space settings |
| 20 | **CS6** | Opus | M | landed | Landed 2026-12-08 (spec 120), built 2026-12-06 on CS2a: the worker on Helm, LXC and the packages; CSL-006, CSL-421 and CSL-422 built; no migration. A k3s run and a run on a Proxmox LXC container are still to do |
| 21 | **UP5** | Opus | M | when UP4 has landed |  |
| 22 | **SG5** | Opus | M | when SG4 has landed | From here the format of proposals is settled |
| 23 | **UP6** | Opus | L | when questions 1 to 3 of spec 103 are answered |  |
| 24 | **SG6** | Opus | L | when SG5 has landed |  |
| 25 | **UP7** | Opus | M | when UP6 has landed |  |
| 26 | **SG7** | Opus | L | when SG6 has landed |  |
| 27 | **SG8** | Opus | M | when SG7 has landed | Before 1.0 if time allows (spec 105, answer 12) |
| 28 | **SG9** | Opus | M | when SG8 has landed | Before 1.0 if time allows (spec 105, answer 12) |
| 29 | **AU1** | Sonnet | M | landed | Landed 2026-12-08 (spec 121): remove, drag, zoom and undo; no migration |
| 30 | **AU2** | Sonnet, Opus review | M | when AU1 has landed |  |
| 31 | **AU3** | Sonnet, Opus review | L | now |  |
| 32 | **AU4** | Opus | L | landed | Landed 2026-12-08 (spec 121), with migration 0099; it built the format machinery, which AU6 and stage 7 of spec 091 now use (D21) |
| 33 | **AU5** | Sonnet | M | landed | Landed 2026-12-14 (spec 121): the arm of a *for each* step, the kind in the add menu and dragging into and out of an arm, on the screen only; no migration. PLT-137 stays partly until stage 7 of spec 091 lands, PLT-138 is partly until the if / else block (PLT-070) exists |
| 34 | **AU13** | Opus | L | landed | Landed 2026-12-15 (spec 121): sweeps over a scope in batches across jobs, their limits, one sweep a rule and two batches on the instance, the dry run over a scope and the fix in one step; migrations 0111 to 0113. Measured on the stress-test dump in development (limits.md) |
| 35 | **AU6** | Sonnet, Opus review | L | landed | Landed 2026-12-08 (spec 121): the conditions compare, page, person and query, of format 2; no migration |
| 36 | **AU7** | Sonnet, Opus review | M | landed | Landed 2026-12-08 (spec 121): the values of a rule, with a picker, also in conditions; no migration |
| 37 | **AU8** | Sonnet, Opus review | L | now |  |
| 38 | **AU9** | Opus | L | built | Built 2026-12-15 (spec 121, "Signed incoming calls (wave AU9)"): the signed address and its secret, the counts and the replay store shared by every node, and the values of a body; one migration, the signed addresses |
| 39 | **AU10** | Sonnet, Opus review | M | now |  |
| 40 | **AU11** | Sonnet, Opus review | L | now |  |
| 41 | **AU12** | Opus | M | when SG5 has landed | Waits for SG5, as before |

The 13 automation waves AU1 to AU13 (rows 29 to 41) joined the waves above on 2026-12-07, when the product owner decided that all of them come before 1.0 and that AU12 still waits for SG5. Where they sit in this order, behind SG9 and in the order that spec 121 gives them, was decided on the product owner's behalf and may be overruled; they can start at once, except where the table says what they wait for.

The waves after 1.0 follow in this order. Since the product owner's answer of 2026-11-30 (ADR-056, answer 1), none of them starts before every wave above has landed: a builder without a 1.0 wave to take waits, instead of taking one of these. None of them moves 1.0.

| # | Wave | Model | Size | Can start |
|---|---|---|---|---|
| 42 | **AL1** | Sonnet | M | now |
| 43 | **FL1** | Sonnet | S | now |
| 44 | **GP1** | Sonnet | M | now |
| 45 | **SA1** | Sonnet | S | now |
| 46 | **TS1** | Sonnet | M | now |
| 47 | **NT1** | Sonnet | M | now |
| 48 | **TE1** | Sonnet | M | now |
| 49 | **DS1** | Sonnet | S | now |
| 50 | **MA1** | Sonnet | M | now |
| 51 | **TM1** | Sonnet | M | now |
| 52 | **SE1** | Sonnet | M | now |
| 53 | **PX1** | Opus | M | now |
| 54 | **SS1** | Opus | M | when its question is answered |
| 55 | **IN1** | Sonnet | M | now |
| 56 | **SH1** | Opus | S | when its question is answered |
| 57 | **PT4** | Sonnet | L | when PT1 has landed |
| 58 | **PT3** | Sonnet | L | when PT1 has landed |
| 59 | **PT2** | Sonnet | M | when PT1 has landed |
| 60 | **PG1** | Sonnet | M | now |
| 61 | **PR1** | Opus | M | when GP1 has landed |
| 62 | **SP1** | Opus | M | when GP1 has landed |
| 63 | **PA1** | Sonnet | M | when PT4 has landed |
| 64 | **SL1** | Sonnet | S | when PT4 has landed |
| 65 | **SU1** | Sonnet | M | when PT4 has landed |
| 66 | **LO1** | Sonnet | M | when PT3 has landed |
| 67 | **WN1** | Sonnet | M | when PT1 has landed |
| 68 | **XI1** | Sonnet | M | when PT3 has landed |
| 69 | **PD1** | Sonnet | M | when PT3 has landed |
| 70 | **AC1** | Sonnet | M | when IP1 has landed |
| 71 | **PB5** | Opus | L | now |
| 72 | **PB6** | Sonnet | M | when PB5 has landed |
| 73 | **GT6** | Opus | L | now |
| 74 | **CS3** | Opus | L | when CS2 has landed |
| 75 | **CS4** | Opus | L | when CS2 has landed |
| 76 | **CS5** | Opus | L | when CS2 has landed |
| 77 | **LY1** | Opus | L | when SG4 has landed |
| 78 | **BT1** | Sonnet | M | when SG4 has landed |
| 79 | **ED1** | Opus | L | when SG5 has landed |
| 80 | **ED2** | Opus | M | when SG5 has landed |
| 81 | **BK1** | Opus | M | when SG5 has landed |
| 82 | **BK2** | Opus | M | when SG5 and DC6 have landed |
| 83 | **DB1** | Opus | L | when SG5 has landed |

**Able to start right away** (33 waves): EM1, CD1, HD1, RL1, SG2, HS1, LV1, OS1, DC6, AL1, FL1, GP1, SA1, TS1, NT1, TE1, DS1, MA1, TM1, SE1, PX1, IN1, PG1, AU1, AU3, AU4, AU6, AU7, AU8, AU10, AU11, PB5, GT6 (the AU waves as re-cut by study AU, spec 121, which count for 1.0 since 2026-12-07). Of these, EM1, CD1, HD1, RL1, AL1, FL1 and GP1 had their lines checked against the code on 2026-11-30. Not read line by line among them: SEC-232, SEC-274 and SEC-927, whose open part is a text, and ACC-126 and NAV-154, for which a search by name found nothing built. Since ADR-056 only the waves that count for 1.0 start now, with AV1 among them; CD1, EM1, HD1, RL1, HS1, LV1, OS1, IP1, AU4, AU1 and AU6 have landed.

At every point the order holds one suggest-mode wave and at least two waves that touch neither the editor nor each other, so two builders never wait for one another.

**The end, after the last build wave.** These are not waves for a builder; they need the test server, tags or other people.

1. The measurement of spec 068 and, if it allows, wave **EV3**.
2. **The stress test** at the claim of ADR-043 and at four times that, the soak of 24 hours, and the time to restore 10 GB and 100 GB (beta criteria L1 to L3 and U5), with the lines that 5.6 lists as measured at the end.
3. **CD2**, the guides and statements that 5.6 lists, with what the beta criteria D2, D3 and S4 ask.
4. **The 1.0 test report**: every beta criterion with its evidence, the self-test of the known limits on the candidate, what the outside reader of ADR-043 read, and plainly what nobody checked.

## 5.8 How long

- **Before 1.0:** 41 build waves: the 29 of 5.4 (192 hours, with AV1 since ADR-056, CI1 since ADR-057 and the 13 automation waves since 2026-12-07), SG2 to SG7 (45 hours), UP3 to UP7 and EV3. Together about 279 hours of building. With SG8 and SG9, which come before 1.0 if time allows, it is 43 waves and about 291 hours. The sizes of UP3 to UP7 and EV3 are assumed here, because their specs give none. Before the automation waves joined, the figures were 28 waves and about 180 hours, and 30 waves and about 192 hours with SG8 and SG9.
- **Two builders:** about 140 hours of clock time. That is five to six days if neither builder ever waits. Since 13 November work landed on 12 of 18 days, so two to three weeks is the honest figure, scaled from the earlier estimate of one to two weeks for 86 hours.
- **Three builders:** about 93 hours, and not much less, because the suggest-mode waves follow each other and SG2 to SG7 take 45 hours by themselves. SG3 also waits for a release that holds SG2 (question 4).
- **Then the proofs, which set the date more than the building does:** the stress test and the soak, two tagged pre-releases, 14 days of green CI (beta criterion C1), and a person who installs with the guides alone (U6, which may take 30 days). 1.0 follows the beta and the outside reader of ADR-043, so it is at least a month after the last build wave lands, and more likely two.
- **The waves after 1.0** add nothing to this count: since ADR-056 none of them starts before 1.0's waves have landed. All 42 together are about 270 hours, or about 135 hours of clock time for two builders (42 waves and 270 hours since the automation waves moved before 1.0 on 2026-12-07; they were 55 waves and 369 hours with them).

## 5.9 Lines marked later that look needed for 1.0

The 258 lines marked later were read for anything that a credible 1.0 needs. Three stand out; none was moved.

| Line | What | Why it matters for 1.0 |
|---|---|---|
| SEC-333, with FIL-021 | Files through a scanner before they can be opened | The level Kenwerk aims for (SEC-001) asks for it, and the line itself leaves the decision to the product owner. 1.0 either has it or records the deviation from that level (question 7). The product owner chose to have it: wave AV1 (ADR-056), so both lines are new now |
| OPS-076 | CI also upgrades from the oldest release that may still jump to this one | The jump of six months is a 1.0 promise (`docs/promises.md`). It can only be tested once releases exist, so it belongs in the first release after 1.0 at the latest |
| SEC-832 | Sending audit events to a log system of the organisation | The line says itself that it should move up. For one node the witness lines in the application log (ADR-039) do the job, so the recommendation is to leave it after 1.0 |

Since this check, study AU (spec 121) moved PLT-069, a search query as a condition of a rule, from later to new, for wave AU6. Since 2026-12-07 AU6 is a wave before 1.0 like the other automation waves (5.4), so this line is part of 1.0's building, though not of its tests.

OTLP metrics, OTLP logs and tracing from the browser stay after 1.0, as the product owner decided. No open line of the blueprint asks for them, so none is in a wave above.

## 5.10 Questions for the product owner

**Answered on 2026-11-30 (ADR-056).** (1) No: every 1.0 wave comes before any wave after 1.0. (2) Yes, as recommended. (3) CS2 and CS6 before 1.0, CS3 to CS5 after, as recommended. (4) Yes, as recommended. (5) Sessions end after 8 hours; the details are IP1's. (6) Not before 1.0, as recommended. (7) **Before 1.0**, as wave AV1: ClamAV, or a hook for the operator's own scanner. (8) Starting texts, and a volunteer asked for at the beta, as recommended. The questions below keep their first wording.

**Answered on 2026-12-07 (ADR-058).** The product owner answered questions 1 and 2 of spec 121 about the automation waves: all of AU1 to AU13 come before 1.0, none is left for after, and AU12 still waits for SG5. The part stays experimental and off on a new installation (ADR-043). The other eight questions of spec 121 are open.

**Answered on 2026-12-20 (spec 126, ADR-060).** The office add-on of study OF, waves OF0 to OF9, comes **before 1.0**, after the work 1.0 already needs, with Euro-Office (OF8) as an experimental engine beside Collabora. The waves and their order are in spec 126, section 15; they are not yet in the tables of this chapter, which the next re-cut of the waves places.

**Answered on 2026-12-23 (ADR-065).** A bug report from inside Kenwerk becomes a public issue on GitHub without an administrator's approval; the person who reports first sees everything that will be sent. It starts with a study and has no wave yet.

1. **Do waves marked "after 1.0" get built while 1.0 waves are still open?** Recommended: yes, but only by a builder that would otherwise stand idle or that runs on Sonnet, as 5.7 says. 1.0 is tagged when the waves of 5.4 and the planned series are done and proven, however many other waves landed.
2. **Does a new optional part still start experimental and off?** Recommended: yes. ADR-055 lifts "no new parts before 1.0" and keeps the rule of ADR-043 that an optional part is experimental and off on a new installation. A wave that only completes or rearranges something that is on today changes nothing in that.
3. **Which ways to install does 1.0 call supported?** The worker of spec 075 runs under Docker Compose only (CSL-006). Recommended: build CS2 and CS6 before 1.0, so the packages, LXC and Kubernetes get a worker too, and leave CS3 to CS5 for after. The other choice is a 1.0 that says Compose is the one supported way, which saves two waves.
4. **May a pre-release be tagged after SG2?** Spec 105 wants the release that reads proposals out before the release that writes them. Recommended: yes, tag a 0.x pre-release when SG2 has landed. It is also the first of the two pre-releases that the beta criteria ask for (U2).
5. **Session limits (SEC-176).** Recommended: keep 8 hours unused and 7 days at most, which an operator can already tighten, and have wave IP1 write down the deviation and its reason, as the line asks.
6. **Files from an origin of their own (SEC-331).** Recommended: not before 1.0. It asks every installation for a second host name, which works against installing with one command. 1.0 states the choice and what stands in its place; it is weighed again with the first claim beyond one node.
7. **A scanner for files (SEC-333, FIL-021).** Recommended: not before 1.0. The release notes of 1.0 record the deviation that SEC-333 describes, and the hook for a scanner that runs as a separate program is the first wave after 1.0.
8. **The lines that ask for a lawyer** (SEC-916, SEC-918, SEC-927, SEC-932, SEC-933, SEC-941, SEC-1042). There is no budget for one (ADR-029). Recommended: wave CD1 writes starting texts that say no lawyer read them, and the call for volunteers at the beta asks for one.

## 5.11 The waves of spec 127 (study CR, 2026-12-20)

Study CR planned the create menu of ten entries, more rule templates, an AI connection, live documents, smart links and Nextcloud (spec 127, ADR-061). The product owner answered its questions on 2026-12-20: **every wave comes before 1.0**, since all 1.0 work comes first and the only after-1.0 work is what was already named (OpenTelemetry). The request about the slash menu was withdrawn, so SL1 and SL2 are dropped and SL3 keeps only the link card that Nextcloud needs. The waves, with their lines, sizes and models, are in spec 127, section "Waves": 13 build waves, about 94 hours, plus a study of whiteboards (WB) and the waves it plans. They join the waves before 1.0 in this build order, behind the waves already ordered above unless the product owner moves them.

The waves of this chapter keep their lines: SPC-111, SPC-112, SPC-115 and SPC-117 stay in TE1 (which uses the catalogue of CR1, SPC-163), EDT-200 and EDT-219 to EDT-221 in ED1, EDT-192 to EDT-195 in BT1, BLK-076 in BK1 and the database entries in DB1. NC2 and SL3 change the format, so they wait for SG5 like ED1, BK1, BK2 and DB1. Spec 126 (branch `study-office`) adds its own section; whichever lands second numbers its section after the other.

| # | Wave | Size | Model | Starts when |
|---|---|---|---|---|
| 1 | CR1 | M | Sonnet | now |
| 2 | AT1 | L | Sonnet, Opus review of building a definition from a template | now |
| 3 | NC1 | L | Opus, whole wave | now |
| 4 | CR2 | L | Opus, whole wave | CR1 has landed |
| 5 | CR3 | L | Sonnet, Opus review of the publish task and thinning | CR1 has landed |
| 6 | CR4 | L | Opus, whole wave | CR1 has landed |
| 7 | CR4b | M | Sonnet, Opus review of the two adapters | CR4 has landed |
| 8 | AT2 | M | Sonnet, Opus review of the new recipient and trigger | AT1 has landed |
| 9 | AT3 | M | Sonnet, Opus review of the AI steps | AT1 and CR4 have landed |
| 10 | NC2 | L | Sonnet, Opus review of the node, the cards and the copy | NC1 and SG5 have landed |
| 11 | SL3 | M | Opus, whole wave | CR2 and SG5 have landed |
| 12 | NC3 | M | Sonnet, Opus review of share links | NC2 and SL3 have landed |
| 13 | CR5 | S | Sonnet | spec 126's OF2 has landed |
| 14 | WB | study | Opus | done 2026-12-20: spec 128, its waves in 5.13 |

## 5.12 The waves of spec 129 (study TK, 2026-12-20)

Study TK planned scopes for API tokens in two styles: the thirteen scopes of spec 096 as the classic style, and 74 granular scopes per resource and action (spec 129, ADR-064, provisional number). The product owner decided on 2026-12-20 that both styles come **before 1.0**. The waves build the new lines ACC-177 to ACC-185 and extend ACC-019, ACC-079, ACC-083, ADM-194, ADM-195, PLT-037 and PLT-047. They join the waves before 1.0 in this build order, behind the waves already ordered above unless the product owner moves them. If a study that lands earlier takes the number 5.12, this section renumbers after it.

| # | Wave | Size | Model | Starts when |
|---|---|---|---|---|
| 1 | TK2 | L | Opus, whole wave (the authorization core) | now |
| 2 | TK3 | M | Sonnet, Opus review of the consent rules and the challenge | TK2 has landed |
| 3 | TK4 | L | Sonnet | TK2 has landed; the consent screen after TK3 |

## 5.13 The waves of spec 128 (study WB, 2026-12-20)

Study WB planned whiteboards in draw.io, the editor Kenwerk already runs for drawings in pages, which the product owner chose on 2026-12-20 as the only engine, for its shapes (spec 128 D35, ADR-063). A whiteboard is a new kind of item whose body holds the draw.io diagram behind a gate of its own. One person edits it at a time, behind a lock with a heartbeat and takeover, which the product owner decided the same day (D38); draw.io's autosave saves the board, readers see the latest save, and each editing session becomes one version. A picture of the board feeds pages, the API and exports, and the board can be shown in a page. The other decisions are taken on the product owner's behalf; ten questions wait for an answer (spec 128, section 15). By spec 127 D26 every wave comes before 1.0, behind the waves already ordered above. WB3 needs the catalogue of CR1; WB4 adds a node to the format, so it waits for SG5 and builds alone, like ED1, BK1, BK2, DB1, NC2 and SL3. Nothing waits for CR3. Six waves with the proof, about 43 hours.

| # | Wave | Size | Model | Starts when |
|---|---|---|---|---|
| 1 | WB0 | S | Sonnet | done on 2026-12-21; no product code (`docs/reports/2026-12-21-wave-wb0.md`) |
| 2 | WB1 | L | Sonnet, Opus review of the board's gate, the `perm_*` branches and the migration | WB0 has landed (its findings change the gate's lists: spec 128 D47 and D52) |
| 3 | WB2 | L | Opus, whole wave | WB1 has landed |
| 4 | WB3 | L | Sonnet, Opus review of the picture route and the frame's messages | WB2 and CR1 have landed |
| 5 | WB4 | M | Opus, whole wave | WB3 and SG5 have landed |
| 6 | WB5 | M | Sonnet | WB3 has landed |

## Sources

This chapter rests on the repository alone, at commit `e68e9971`: the blueprint, the specs 068, 075, 103, 105 and 106, `docs/beta-criteria.md`, `docs/promises.md`, the code and its tests. Nothing outside the repository was read for it. The figures for how long a wave takes and how many lines it closes were measured on the history of `main`.
