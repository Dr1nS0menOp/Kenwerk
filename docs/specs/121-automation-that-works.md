# 121: Automation that works

Status: draft (study AU, 2026-12-06). Waves AU4, AU1 and AU6 are built (2026-12-07; see "Wave AU4" and "Wave AU6"), and so is wave AU3, the Automation screen (PLT-105 to PLT-116 and PLT-118 to PLT-128), and wave AU2, the rule's own screen with its tabs (PLT-169 to PLT-171; see "Wave AU2"); wave AU10, signed outgoing calls and the refusal of the instance's own origin (PLT-145, PLT-182, PLT-184), is built (2026-12-13; see "Outgoing calls (wave AU10)"); wave AU5, *for each* on the screen (the arm, the kind in the add menu, dragging into and out of an arm; PLT-138, and PLT-137 in part), is built (2026-12-14; see "Wave AU5"), and so is wave AU11, the rule's details, who may change it, the take-over with a reason, labels, new triggers and templates (PLT-059, PLT-060, PLT-079, PLT-080, PLT-082 to PLT-084, PLT-086, PLT-088, PLT-144; 2026-12-14; see "Details and triggers (wave AU11)"); wave AU13, sweeps over a scope in batches across jobs, their limits, the dry run over a scope and the fix in one step (PLT-172 to PLT-174), is built (2026-12-15; see "Sweeps (wave AU13)"); wave AU9, signed incoming calls with their limits and the values of a body (PLT-179 to PLT-181), is built (2026-12-15; see "Signed incoming calls (wave AU9)"); the other waves are not
Phase: before 1.0, decided by the product owner on 2026-12-07 for every wave AU1 to AU13 (blueprint 08, `05-waves-to-1-0.md`, section 5.4; answers to Q1 and Q2; AU12 still waits for SG5); automation stays an experimental part that starts off (ADR-043, ADR-055)
Lines: PLT-026, PLT-027, PLT-059, PLT-060, PLT-062 to PLT-069, PLT-071 to PLT-073, PLT-075 to PLT-077, PLT-079, PLT-080, PLT-082 to PLT-086, PLT-088, PLT-105 to PLT-116, PLT-118 to PLT-128, PLT-137, PLT-138, PLT-144 to PLT-146, and the new lines PLT-165 to PLT-184 (blueprint 03, chapter 12)
Decision record: ADR-058

## Problem

The product owner tried the screen of a rule (specs 091 to 093, the experimental part `rule_cards`) and wrote: "Over all, this is not nearly good enough yet." The test was one rule: on a schedule, in the space *Welcome to Kenwerk*, if the page has the label *archive*, archive the page. Every card of that rule showed a warning, and the rule could not be switched on. Seven points came out of the test:

1. Cards cannot be deleted, and the steps cannot be dragged.
2. Zooming with the mouse wheel does not work.
3. One archive-by-label rule over a whole space does nothing useful: a schedule gives no page, so the page conditions have nothing to judge.
4. The conditions lack many possibilities, among them a query in the search syntax, and later in DQL, the Kenwerk Query Language of the roadmap (08).
5. Many actions are missing.
6. The run log is not pleasant to use. It should be a tab in the rule's own screen.
7. Later, automation must take webhooks and integrations with other systems, both incoming and outgoing.

This spec is the study that answers them. It reads what exists, maps the seven points to the blueprint, adds lines where nothing covered a point, designs the screen, the scope over a space, the catalogues of conditions and actions, webhooks in and out, and a threat model, and cuts the work into waves. It writes no code.

**It extends and drops nothing.** Every line that was planned for the waves AU1, AU2 and AU3 of the roadmap, and every other planned line of automation, stays and lands in one of the waves below (see "Every planned line, and where it lands"). Everything that works today keeps working: the rule format, Find pages, the incoming addresses already handed out, the form while `rule_cards` is off, and the holder rules of specs 092 and 093.

## Current state

Read on `main` at `724fae0c`: `internal/automation` (`definition.go`, `run.go`, `actions.go`, `match.go`, `service.go`), `internal/outward`, `internal/webhooks`, `internal/httpapi/handlers_rules.go`, `web/src/views/rule-chain/` and `web/src/views/rules.tsx`, and specs 015, 091, 092 and 093.

### What exists

- **The rule format** (`Definition`): one trigger; one optional tree of conditions (`all`, `any`, `not` and nine leaf kinds: in a space, below a page, has a label, has a status, title contains, text contains, created by, older than, member of a group), at most five deep and 50 in all; up to 50 actions of 19 types; for a rule of the instance, its spaces. `Problems` judges a definition, and a rule with a problem can be saved but not switched on (PLT-078).
- **Triggers:** 22 events, a schedule (hourly, daily, weekly, monthly, in UTC), by hand from a page, and an incoming webhook. `bringsPage` says which of them start a run with a page: the page events and by hand. A schedule, an incoming webhook, a group event and a space event bring none.
- **Actions:** Find pages (by label, part of the title, and not changed for a number of days, in the rule's space or chosen spaces, as the account sees them); new page from a template; copy; move; archive; delete; restrict; add and remove a label; set the status; set the owner; add a comment; add and remove a watcher; notify; e-mail; assign a task; call a webhook; post to chat.
- **Running:** a run is a job. It acts as the rule's account through the module methods a person would use, so it can never do more than that account (PLT-023, spec 015 D10). Conditions are judged once, before the first step, against the page the run started with. After Find pages, every page step acts on each page found. Limits: 100 pages per lookup (`maxLookupPages`), 50 actions per run (`maxActions`), a chain of at most 5 rules starting each other, never a rule starting itself, and a number of runs per hour per rule (100 by default, at most 10,000) past which the rule pauses and its owner is told.
- **Holder rules:** only the holder changes a rule, switches it on, makes its incoming address or starts it by hand outside a manual trigger; anyone else who manages it can switch it off, delete it or take it over (specs 092, 093). A test run reads as the caller unless the caller holds the rule.
- **Incoming webhook:** `POST /hooks/{token}`, a public route; the 256-bit token in the path is the only permission, stored hashed, and the body is not read. The log of requests leaves the token out of the path.
- **Outgoing calls:** one outward client (`internal/outward`): an allowed host chosen by an administrator, https on port 443, no user in the address, the address checked at the moment of connecting against private, loopback, link-local, shared and reserved ranges (IPv4-mapped addresses unmapped first), no redirects, no proxy, a time limit, and only the status and the start of the answer kept. The rule's webhook action sends a JSON body with values filled in and escaped, unsigned.
- **Event webhooks** (PLT-038, `internal/webhooks`): subscriptions to events, signed as the Standard Webhooks specification says (`webhook-id`, `webhook-timestamp`, `webhook-signature` with `v1,` and HMAC-SHA256), secrets `whsec_` of 32 bytes sealed by the keyring, rotation with a day of overlap, five attempts over a day, and a delivery log. This is a separate feature from rules, and the first thing this spec reuses.
- **The screen of a rule** (spec 091, behind `rule_cards`): the header strip with the split save button and More; the canvas with the chain of cards, the add buttons, and a zoom control of five steps (50 to 150 percent) by buttons; the panel with the summary and details, the lists of types and a step's settings with Move up, Move down, Copy and Remove in its heading row; Alt with an arrow key moves a focused card; Remove has Undo in a toast; the server is the one judge of problems, through a check route that stores nothing. Test this rule and Run log open as dialogs from More.
- **The run log:** `GET /rules/{id}/runs`, the last 100 runs, kept 30 days; each run has a state, a report and its steps. The dialog shows one line per run: when, the state, the report and the page's title; the steps are not shown.

### What is broken, and what is missing

Point by point.

1. **Deleting and dragging.**
   - A card has no way to remove it on the card itself. Remove sits only in the heading row of a step's settings, so it is found only after opening the step.
   - **A placeholder cannot be removed as it is.** A placeholder opens on its list of types (`StepPanel` shows `TypeList` while the card has no type), and that list has no Remove. Only after choosing some type does the step's settings show Remove. The add button under a placeholder is unavailable by design, so a person who added a condition by mistake must first give it a type they do not want, then remove it. That contradicts PLT-085 ("A placeholder … offer[s] only Remove"), which is marked built. This is a bug. In the screenshot the card *New condition* is such a placeholder.
   - Dragging was left out on purpose (spec 091, D11, and PLT-135: "no handle"). WCAG 2.2 success criterion 2.5.7 asks that dragging is never the only way, not that it is absent. The product owner asks for it.
2. **Zoom** works by two buttons only, in five steps. The wheel and a pinch do nothing, and there is no way to fit the whole chain. Every zoom step is a class, because the design check forbids inline styles.
3. **One rule over a space.** This is **a gap in the design, not a bug in the runner.** Spec 092 D5 decided on purpose that a condition that cannot be judged does not hold, so a rule with conditions under a trigger without a page is a problem (`conditions_need_page`) and cannot be switched on. The archive step under a schedule has the problem `needs_page` ("Add a Find pages step before it"). That is why every card of the tested rule warned: the two conditions for the missing page, the placeholder for its missing type, and the archive step for its missing page.
   - Today's model can express the rule another way: on a schedule, Find pages with the label *archive*, archive. But the screen never leads there. The condition cards' warning says only "choose another trigger, or remove the conditions".
   - Find pages takes only a label, part of a title and an age; it cannot use the condition tree.
   - It finds at most 100 pages, and a run takes at most 50 actions, so a space with 400 such pages is archived over eight runs, without anything saying so.
   - PLT-071 to PLT-073 (*for each* and sets of pages, planned for AU2) are the planned answer, but they keep the same caps (PLT-072).
4. **Conditions:** the nine leaf kinds and the three groups exist, but the screen offers the leaves as single cards only. Nothing compares values (PLT-064 to PLT-066), there is no page condition with criteria (PLT-067), no person condition (PLT-068), and no query (PLT-069, marked later).
5. **Actions:** 19 types exist. Missing among those a person can do by hand: rename a page, bring back an archived page, set or clear the review date, ask for approval, close or open comments, and a dry run over many pages before something drastic happens. Nothing marks which steps are drastic.
6. **The run log** is a dialog of plain lines, without the steps, without filters, without durations, and away from the rule it belongs to. PLT-118 to PLT-120 plan a Run log tab of the whole Automation screen (AU1), but not one in the screen of a rule.
7. **Webhooks and integrations:**
   - The incoming address is a secret path. It carries no signature, nothing guards against a repeat, and the body is ignored, so an outside system can say *when* but never *what*.
   - The outgoing action is unsigned, although the signing code exists for event webhooks.
   - Connections to other tools (PLT-153 to PLT-158) and apps that add steps (PLT-098) are later lines; nothing yet says how a connector's triggers and steps would sit in a rule.

## Requirements

### The seven points and the blueprint

| Point | Lines that cover it already | New lines (this study) | Notes |
|---|---|---|---|
| 1. Delete, drag | PLT-085 (Remove; marked built, but a placeholder lacks it), PLT-139 (Move up and down, kept) | PLT-165 (remove from the card), PLT-166 (drag) | PLT-085 goes from built to partly until wave AU1 fixes the placeholder |
| 2. Zoom | PLT-140 (zoom control) | PLT-167 (wheel, pinch, fit, 20 to 200 percent) | |
| — Undo (asked in the brief) | none | PLT-168 | |
| 3. One rule over a space | PLT-071 to PLT-073 (*for each*, sets, criteria), PLT-077 (what a trigger gives) | PLT-172 (for each page of a scope), PLT-173 (batches and limits of a sweep), PLT-174 (the one-step fix) | PLT-173 lifts the caps of PLT-072 for a scope only |
| 4. Conditions, query | PLT-026, PLT-064 to PLT-069, PLT-146 | PLT-175 (DQL in a query field, later) | PLT-069 goes from later to new: a query in the search syntax, before DQL |
| 5. Actions | PLT-027 | PLT-176 (more actions), PLT-177 (safe or dangerous), PLT-178 (a dry run before switching on) | |
| 6. Run log as a tab | PLT-031 (run log), PLT-118 to PLT-120 (the Automation screen's Run log) | PLT-169 (tabs), PLT-170 (Runs tab), PLT-171 (Settings tab) | |
| 7. Webhooks, integrations | PLT-029 (calls out), PLT-038 (event webhooks), PLT-098 and PLT-153 to PLT-158 (apps and connections, later) | PLT-179 to PLT-181 (signed incoming), PLT-182 (signed outgoing), PLT-183 (connectors, later), PLT-184 (all through the API and MCP) | |

### New lines in blueprint 03

Written as the chapter writes them, numbered on from PLT-164, the highest number on any branch. PLT-165 to PLT-171 sit in section 12.9 (the screen of a rule), the others in section 12.4 (automation). Each is **new** unless it says later.

- **PLT-165** · new · A step can be removed from the chain without opening its settings: Delete or Backspace on a focused card removes it, and so does Remove in the card's context menu (the menu key, Shift F10 or a right click), with the same Undo as Remove (PLT-085). The trigger is never removed. A placeholder's list of types has Remove in its heading row, so a placeholder can always be taken away.
- **PLT-166** · new · With a mouse, a pen or a finger, a card can be dragged to another place in the chain. While it moves, a line between two cards shows where it will land; a place where it may not go shows no line and says why, and Escape puts it back. The trigger is not dragged. The whole card is what is dragged, so the card keeps no handle (PLT-135), and Move up, Move down and the keys of PLT-139 do the same as dragging (WCAG 2.5.7) (changes the design standard, decided 2026-12-06).
- **PLT-167** · new · Over the canvas, the mouse wheel and a pinch on a touch screen or touchpad zoom around the pointer, between 20 and 200 percent in steps of 10. The canvas is moved by its scroll bars, by dragging its empty part, and by the arrow keys while it has the focus. The zoom control (PLT-140) gains Fit, which shows the whole chain.
- **PLT-168** · new · Undo and Redo on the screen of a rule reverse and repeat each change to the chain and the details since the screen opened, up to 100 changes. They are two icon buttons in the header strip before the primary button, and Ctrl Z, Ctrl Shift Z and Ctrl Y while the focus is not in a text field. Each Undo and Redo is announced in words, saving keeps the history, and a change undone after a save shows as not saved.
- **PLT-169** · new · The screen of a saved rule has three text tabs under its header strip: Rule (the chain and its panel), Runs and Settings, each with its own address, and the header strip stays on all three. A rule not saved yet shows only Rule (changes the design standard, decided 2026-12-06).
- **PLT-170** · new · The Runs tab lists the runs of this rule as the Run log of PLT-118 does, with the same columns, the same opened row that shows each step, what it did or skipped and why, and the same statuses, and with filters for the status and the period. A run of a *for each* over a scope also says how many pages it looked at and acted on, and where it stopped. While the rule has changes not saved, the tab says that it shows the runs of the saved rule.
- **PLT-171** · new · The Settings tab holds the rule's settings: where it acts (spec 033), the account it acts as (PLT-023), the incoming address and its secret, the failure notices (PLT-080), and the details of PLT-079. The trigger's settings then hold only the trigger. Changes on this tab are saved by the header strip, as on the Rule tab.
- **PLT-172** · new · A *for each page* step (PLT-071) can take as its set a scope: every page of the rule's space, or of the chosen spaces of a rule of the instance; the pages below a chosen page; the pages found by criteria (PLT-073); or the pages a query finds (PLT-069). Conditions inside it are judged for each page in turn, as the account sees that page, so "every night, archive each page of the space that has the label *archive*" is one rule with a schedule.
- **PLT-173** · new · A *for each page* over a scope works in the background in batches of 100 pages, and goes on where it stopped after a restart. One run looks at no more than 10,000 pages and takes no more than 1,000 actions; a run that reaches either limit stops at a page boundary, says so in its log, and the next run starts where it stopped, so a large space is done over several runs. These limits replace those of PLT-072 for a scope only; a set that is not a scope keeps them. A sweep counts as one run against the runs per hour of PLT-032.
- **PLT-174** · new · When a condition or a step needs a page and the trigger gives none, its warning (PLT-143) offers a fix in one step: put the conditions and the steps that need a page inside a *for each page of this space* step. Undo reverses the fix.
- **PLT-175** · later · When DQL exists (08), a query field takes either the search syntax or DQL, chosen beside the field. A stored query keeps the language it was written in, so a query in the search syntax goes on meaning the same, and nothing is converted by itself.
- **PLT-176** · new · Beyond PLT-027, a rule can rename a page (the new title may hold values), bring back an archived page, set or clear the date of a page's next review, ask for the approval of a page, and close or open the comments of a page. Each goes through the same function a person uses, as the rule's account.
- **PLT-177** · new · Every action is either safe or dangerous, said in words in the list of actions and on its card. Dangerous are: delete, archive, move, copy into another space, restrict, change the owner, call a webhook, post to chat, send an e-mail, and every page step inside a *for each* over a scope. All others are safe.
- **PLT-178** · new · A rule with a dangerous step is switched on only by its holder, after a test run of the same steps by that holder in the last 24 hours, and after a confirmation that names the dangerous steps and how many pages the test run would have touched. A change to the steps asks for both again. The server refuses anything else.
- **PLT-179** · new · An incoming webhook has its own address and a signing secret, shown once and changed by the holder alone. A call must be signed as the Standard Webhooks specification says, with HMAC-SHA256 over its id, its time and its body; a call without a valid signature is refused and starts nothing. Addresses made before signing existed keep working, are shown as unsigned, and their holder can replace them by a signed one.
- **PLT-180** · new · An incoming call is refused when its time is more than 5 minutes off, when its id was already accepted for that address in the last 15 minutes, when its body is larger than 64 KiB or not JSON, when the address received more than 120 calls in the last minute, signed or not, or when it accepted more than 60. A refused call never starts a run and never pauses the rule.
- **PLT-181** · new · A rule can use fields of an incoming body as values: the holder names each field by its path, at most 20, and each becomes a text value of at most 1,000 characters for later steps (PLT-076). A value from a body never chooses which page, space, person or group a step acts on, and the body itself is not kept.
- **PLT-182** · new · The webhook and chat actions sign each call as the Standard Webhooks specification says, with a secret of the rule that is shown once and can be replaced with a day of overlap. A call's id is the same when a run is tried again, so the receiver can drop a repeat. A call goes only to an allowed host through the one outward client, never to this instance's own address, and the log keeps only the answer's status.
- **PLT-183** · later · Triggers, conditions and actions of another tool come as a connector: a group of its own in the lists of triggers, conditions and actions, named after the tool (PLT-145), using a connection of PLT-153 to PLT-156 for its address and credentials. A rule that uses a connector still does only what its account may do (PLT-023), and the server reaches only what the connection allows.
- **PLT-184** · new · Everything a person does with rules on the screen can also be done through the API, and so through MCP: rules, checks, test runs and dry runs, runs and their steps, incoming addresses and webhook secrets. Each route has its access rule and one scope. Making a secret is the exception: it happens in a session only, because a secret is shown once to a person. When an assistant switches on a rule with a dangerous step, the request waits until its person approves it (ADR-053).

### Lines whose status changes

- **PLT-085** from built to partly: the placeholder lacks Remove. Wave AU1 makes it built again.
- **PLT-069** from later to new: a query in the search syntax is built before DQL (D11). It keeps its words, and gains the sentence "The search syntax comes first, before DQL (spec 121, D11); how DQL joins is PLT-175."
- **PLT-085** gains the sentence "Open (study AU, spec 121): a placeholder opens on its list of types, which has no Remove, so it can be removed only after a type is chosen; wave AU1."

### Counts

Blueprint 03 held 1,818 lines (counted again for this study, the same as the sentence in `03-functional-requirements.md`). It now holds 1,838: 20 new lines in chapter 12 (18 new, 2 later), PLT-085 from built to partly, and PLT-069 from later to new. That gives 1,117 built, 125 partly, 365 new, 201 later, 27 by phase and 3 replaced. Chapter 12 goes from 163 to 183 lines.

## Every planned line, and where it lands

The product owner's rule for this study: it extends and drops nothing. This table names each line that the roadmap planned for AU1, AU2 and AU3 on `main`, and the wave of this spec that now holds it. None is dropped, deferred past its slot, or decided against. All of them were after 1.0; on 2026-12-07 the product owner decided that all of them come before 1.0 (D20).

| Line | Status now | Was in | Lands in | Notes |
|---|---|---|---|---|
| PLT-105 | new | AU1 | AU3 | The Automation screen keeps its plan whole |
| PLT-106 | new | AU1 | AU3 | |
| PLT-107 | new | AU1 | AU3 | |
| PLT-108 | new | AU1 | AU3 | |
| PLT-109 | new | AU1 | AU3 | |
| PLT-110 | new | AU1 | AU3 | The labels column fills once AU11 gives rules labels (PLT-084) |
| PLT-111 | new | AU1 | AU3 | |
| PLT-112 | new | AU1 | AU3 | The description shows once AU11 gives rules one (PLT-079) |
| PLT-113 | new | AU1 | AU3 | |
| PLT-114 | new | AU1 | AU3 | |
| PLT-115 | new | AU1 | AU3 | |
| PLT-116 | new | AU1 | AU3 | |
| PLT-118 | new | AU1 | AU3 | Shares its table of runs with the Runs tab of AU2 |
| PLT-119 | new | AU1 | AU3 | |
| PLT-120 | new | AU1 | AU3 | |
| PLT-121 | new | AU1 | AU3 | |
| PLT-122 | new | AU1 | AU3 | |
| PLT-123 | new | AU1 | AU3 | |
| PLT-124 | new | AU1 | AU3 | |
| PLT-125 | new | AU1 | AU3 | |
| PLT-126 | new | AU1 | AU3 | |
| PLT-127 | new | AU1 | AU3 | |
| PLT-128 | new | AU1 | AU3 | |
| PLT-026 | partly | AU2 | AU6 | |
| PLT-027 | partly | AU2 | AU8 | |
| PLT-059 | new | AU2 | AU11 | New triggers sit with the rule's other details |
| PLT-060 | new | AU2 | AU11 | |
| PLT-064 | new | AU2 | AU6 | |
| PLT-065 | new | AU2 | AU6 | Its own study of numbers and dates is done: "Wave AU6" |
| PLT-066 | new | AU2 | AU6 | |
| PLT-067 | new | AU2 | AU6 | Its own study of the other fields is done: "Wave AU6" |
| PLT-068 | new | AU2 | AU6 | |
| PLT-071 | new | AU2 | AU4 | Its own study of related items happens in AU4 |
| PLT-072 | new | AU2 | AU4 | Kept for sets that are not a scope; PLT-173 adds the limits of a scope |
| PLT-073 | new | AU2 | AU4 | |
| PLT-075 | partly | AU2 | AU7 | |
| PLT-076 | new | AU2 | AU7 | |
| PLT-077 | partly | AU2 | AU4 | |
| PLT-137 | partly | AU2 | AU5 | Built once AU5 and stage 7 of spec 091 (E1) have both landed. AU5 landed on 2026-12-14 with Condition, *For each* and Action in the add menu; E1 has not, so the line stays partly (a condition after an action) |
| PLT-138 | new | AU2 | AU5 | AU5 built the arm of a *for each* step; the if / else block (PLT-070) is later, so the line is partly |
| PLT-144 | partly | AU2 | AU11 | Its open part is the template mark and the details (PLT-079 to PLT-082) |
| PLT-145 | partly | AU2 | AU10 | Connector groups arrive in AU10; the groups of apps stay open until apps exist (PLT-098), as today |
| PLT-146 | partly | AU2 | AU6 | The *for each* types arrived in AU5, the condition types in AU6; the if / else block (PLT-070) and the AI condition (PLT-104) are not built, so the line stays partly |
| PLT-062 | new | AU3 | AU12 | Still waits for SG5: it adds a kind of block |
| PLT-063 | new | AU3 | AU12 | |
| PLT-079 | partly | AU3 | AU11 | |
| PLT-080 | new | AU3 | AU11 | |
| PLT-082 | new | AU3 | AU11 | |
| PLT-083 | new | AU3 | AU11 | |
| PLT-084 | new | AU3 | AU11 | |
| PLT-086 | new | AU3 | AU11 | |
| PLT-088 | new | AU3 | AU11 | |

52 lines, as in the roadmap's lines table: 23 of AU1, 20 of AU2 and 9 of AU3.

**Other planned automation lines and plans,** which this spec does not move:

| Line or plan | Where it is planned | What this spec does |
|---|---|---|
| PLT-160 (help pointer and help panel) | wave PT2 | Nothing; it stays there |
| Stage 7 of spec 091, a condition after an action (wave E1) | spec 091 | Keeps its plan and its place; the format rules are built by whichever of AU4, AU6 and stage 7 comes first (D21, D22) |
| PLT-061, PLT-070, PLT-074, PLT-087, PLT-089, PLT-098, PLT-104, PLT-117, PLT-150, PLT-159 (later) | not planned yet | Stay later, untouched |
| PLT-153 to PLT-158 (connections, later) | not planned yet | Stay later; PLT-183 says how a connector will sit in a rule |
| PUB-832 (rules may release) | wave PB6 | Nothing |
| ADM-179, ADM-182 (the audit log names a rule as actor) | wave AL1 | Nothing |
| OTH-036 (triggers of the work module, later) | not planned yet | Stays later |
| PLT-021 to PLT-025, PLT-028 to PLT-035, PLT-078, PLT-081, PLT-129 to PLT-136, PLT-139 to PLT-143, PLT-147 to PLT-149, PLT-151, PLT-152, PLT-161 (built) | built | Keep working; AU1, AU2 and AU5 extend PLT-139, PLT-140 and PLT-081 without taking anything away |

## The screen of a rule

The design standard (`docs/design/README.md`) binds: the look of Stil, the Settings frame, tokens only, logical properties, no inline styles, no `svg` outside `components/icons.tsx`, words from the translation files, a picture for every screen. Nothing here adds a colour. The changes of look are the product owner's own (points 1, 2 and 6) and are listed in the design standard by the waves that build them.

### The frame

```
+--------------------------------------------------------------------------------+
| [<]  (bolt)  Archive old pages   On, Saved   Experimental   [undo][redo] [Save and switch on|v] [More] |
| Rule    Runs    Settings                                                        |
| -------                                                                         |
| . . . . . . . . . . . . . . . . . . . . . +-----------------------------------+ |
| . +---------------------------+ . . . . . | panel: summary and details,       | |
| . | (When) On a schedule      | . . . . . | a list of types, or a step's      | |
| . |   Every day at 02:00 UTC. | . . . . . | settings with Back and Next       | |
| . +-------------+-------------+ . . . . . |                                   | |
| .               |   [+]                   |                                   | |
| . +---------------------------+ . . . . . |                                   | |
| . | (For each) Each page of   | . . . . . |                                   | |
| . |   this space              | . . . . . |                                   | |
| . +-+-------------------------+ . . . . . |                                   | |
| .   |  FOR EACH                           |                                   | |
| .   +-- +---------------------------+     |                                   | |
| .   |   | (If) Has the label        |     |                                   | |
| .   |   |   If the page has the     |     |                                   | |
| .   |   |   label archive           |     |                                   | |
| .   |   +-------------+-------------+     |                                   | |
| .   |                 |                   |                                   | |
| .   |   +---------------------------+     |                                   | |
| .   |   | (Then) Archive the page   |     |                                   | |
| .   |   |   Dangerous. Archives     |     |                                   | |
| .   |   |   each page.              |     |                                   | |
| .   |   +-------------+-------------+     |                                   | |
| .   |                [+]                  +-----------------------------------+ |
| .                 [+]                                                           |
| . . . . . . . . . . . [ - ]  100 %  [ + ]  [Fit] . . . . . . . . . . . . . . . |
+--------------------------------------------------------------------------------+
```

- **The header strip** stays as spec 091 built it, with two icon buttons added before the primary button: Undo and Redo (PLT-168). Each is unavailable, keeps its place, and says why in its description when there is nothing to undo or redo, as the editor's row of tools does.
- **The tabs** (PLT-169) are the `Tabs` component, text tabs under the strip with a hairline, each its own address: `/rules/:id` (Rule), `/rules/:id/runs` and `/rules/:id/settings`. Arrow keys move between them. A new rule, not saved yet, shows no tab row.
- **Leaving with changes** asks first, as today. The draft belongs to the screen, not to a tab, so moving between the three tabs keeps the changes and asks nothing; only leaving the screen asks.

### The Rule tab: editing the chain

1. **Remove** (PLT-165). On a focused card, Delete or Backspace removes it, unless it is the trigger, and the live region says "Archive the page removed. Undo with Ctrl Z." A context menu on the card (the menu key, Shift F10, a right click, or a long press on a touch screen) holds Move up, Move down, Copy and Remove, the same as the step's heading row; the trigger's menu holds only Change. A placeholder's list of types has a Remove icon button in its heading row, beside the heading. No button is added to the face of a card, so PLT-135 holds.
2. **Drag** (PLT-166). Pointer events, so a mouse, a pen and a finger all work, written in our own code like the drag of `customise-sidebar.tsx`, with no new dependency (D6).
   - A press that moves more than a few pixels lifts the card. The card follows the pointer as a translucent copy, which is a class, and a line between two cards shows where it will land.
   - Where it may not go (above the trigger, or a condition below an action before stage 7 of spec 091), no line shows, and the live region says why once.
   - Escape, or letting go outside the chain, puts it back. Letting go moves it, and the live region says "Archive the page moved to place 3 of 5", as Move does.
   - Near the top or bottom edge of the canvas, it scrolls.
   - A card can be dragged into and out of a *for each* arm (AU5) where the model allows it.
3. **Zoom** (PLT-167). The wheel over the canvas zooms around the pointer, and so does a pinch, which browsers send as a wheel with Ctrl (D5).
   - The zoom runs from 20 to 200 percent in steps of 10, each a class in `chain.css`, so no inline style is needed. The point under the pointer stays under the pointer, by scrolling the canvas after the class changes.
   - Fit picks the largest step at which the whole chain fits, at most 100.
   - Moving around: the scroll bars, dragging the empty canvas, and the arrow keys and Page Up and Page Down while the canvas has the focus. Ctrl with plus, minus and 0 zoom while the focus is on the canvas.
   - The zoom is still not kept (spec 091, D12).
4. **Undo and Redo** (PLT-168). The screen keeps a list of states of the draft (the chain, the name, the details), at most 100. Each change pushes a state, and typing in one field is one change until the focus leaves it. Undo after Remove brings the card back where it was, and the toast's Undo of spec 091 now uses the same history. Ctrl Z inside a text field stays the field's own undo.
5. **The one-step fix** (PLT-174). The warning notice of a condition or step that needs a page gains a button, "Run this for each page of the space". It wraps every condition and every step that needs a page, in their order, into a new *for each page* step whose scope is the rule's space (for a rule of the instance: its chosen spaces, or every space), selects the new step, and announces it. The server then judges the result as it judges any change, and Undo reverses it. For the tested rule, this one press turns five warnings into none.

### The Runs tab

```
 Runs of this rule                                    [Status v] [Last 30 days v]
 Showing 3 of 41 runs
 ---------------------------------------------------------------------------------
      When                Run      Status            Pages        Took
 [>]  6 Dec, 02:00        #1041    Done              212 of 212   38 s
 [v]  5 Dec, 02:00        #1012    Stopped at limit  1,000 acted  2 min 10 s
        1  On a schedule                 started
        2  For each page of the space    looked at 10,000, stopped at a limit
        3    Has the label archive       held for 1,000 pages
        4    Archive the page            done 998, skipped 2: you may not
 [>]  4 Dec, 02:00        #0987    Failed            40 of 212    4 s
 ---------------------------------------------------------------------------------
 > What each status means
```

- It is the run table of PLT-118, fixed to this rule, so it is built once (AU2) and the Automation screen's Run log tab (AU3) adds the column of the rule and the filters for it.
- Columns: when, the run's number, its status in words, pages (only for a sweep), how long it took. The first column is the button that opens a row; an open row lists each step with what it did, skipped and why, with counts per step for a sweep rather than a line per page. A link "Show each page" opens the pages of one step, in pages of 50, each named as the viewer may see it, or "a page you cannot see".
- Filters: status and period (30 days by default, the time runs are kept). A line says how many rows show, out of how many.
- More holds Test this rule (moved from the header's More, D10).
- While the draft has changes, a notice says the tab shows the runs of the saved rule.

### The Settings tab

```
 Settings
   Name (required) *        [Archive old pages               ]
   Description              [                                ]  (AU11)
   Owner                    (pic) A. Person   The owner is told when the rule fails.
   Failure notices          (o) when it starts failing ( ) every failure ( ) never  (AU11)
   Where it acts            This space            | for an instance rule: chips
   Acts as                  A. Person (read-only)
   Incoming address         https://…/hooks/…   Signed   [Make a new secret]  (AU9)
   Signing secret (out)     whsec_…  shown once   [Replace]                    (AU10)
```

- The settings form of the design standard: one column, small bold labels above fields. Saved by the header strip, like everything else.
- What spec 091 put in the trigger's settings (D10: where it acts, the account, the incoming address) moves here, so the trigger's settings hold only the trigger (PLT-171, supersedes spec 091 D10). The summary's note (PLT-081) points here, with a link.
- Fields that later waves bring show only once their wave has landed.

### Keyboard and screen readers (WCAG 2.2 AA)

- Every action of this section has a way without a pointer: Delete, the context menu, Alt with an arrow key, Move up and Move down, Ctrl Z and Ctrl Y, Ctrl with plus, minus and 0, Fit, and the arrow keys on the canvas (2.1.1, and 2.5.7 for dragging).
- Every change is said in the live region in a whole translated sentence, with named placeholders (4.1.3).
- The wheel never captures the page's own scrolling: it zooms only while the pointer is over the canvas. The canvas is a named region and one Tab stop in front of its cards.
- Targets are at least 24 by 24 CSS pixels (2.5.8). Focus is never hidden under the panel or the sheet (2.4.11): a focused card scrolls into view beside the panel.
- The drag's landing line and the lifted card do not rest on colour. The line is drawn, and its place is said in words.
- axe on every new state, at 360 pixels wide, right to left, and at 20 and 200 percent.

## One rule over a space

### The model

A *for each page* step (PLT-071) holds inner steps: conditions and actions, judged and done for each page of its set in turn. Its set is either one of the ready-made sets of PLT-071, or **a scope** (PLT-172):

| Scope | Means | As whom |
|---|---|---|
| This space | Every published page of the rule's space; for a rule of the instance, of its chosen spaces, or of every space | The account sees it (`perm_visible_pages`) |
| Below a page | Every page under a chosen page | The same |
| Found by criteria | Rows of criteria that must all match (PLT-073), the filters of the Content screen | The same |
| A query | A query in the search syntax (PLT-069), later DQL (PLT-175) | The search as the account |

Conditions inside the arm are the same kinds as at the top. They are judged against the page of the round, loaded as the account sees it (spec 015 D11), so a scheduled rule needs no page from its trigger. A rule with conditions at the top under a trigger without a page stays a problem, as spec 092 D5 decided (D1).

The tested rule becomes:

```
When  On a schedule, every day at 02:00 UTC. Gives no page.
For each page of this space
   If   the page has the label archive
   Then archive the page            (dangerous)
```

### Running a sweep

- **A run of a rule with a scope is a sweep.** It runs in batches: one job takes the next 100 pages of the set, in a stable order (the page id, so a page changed during the sweep is neither skipped nor met twice), judges the inner conditions, does the inner actions, stores its place in the run (the last page id) and its counts, and puts the next batch on the queue in the same transaction as it stores its place. After a crash the batch that was running starts again from the stored place. Steps already done keep their keys (`stepKey` with the page), so nothing is done twice.
- **What can be pushed into the set's query is pushed.** Conditions on labels, the space, the place in the tree, the author, the age, and a group of the author become part of the one query that lists the batch, so a page that cannot match is never loaded. As built, only the leaves of `all` groups are pushed, and the status is judged on the page (D153); text contains, a value comparison and a query condition load the page one by one (D3).
- **Limits** (PLT-173): 100 pages per batch, 10,000 pages looked at per run, 1,000 actions per run. Reaching a limit ends the run as "stopped at a limit" before the next page (D154), and stores where it stopped. The next run of the rule starts from that place and wraps to the start of the set when it reaches the end. A sweep is one run for the runs per hour of PLT-032.
- **One sweep per rule at a time.** A run of a rule whose previous sweep is still going is recorded as skipped, with the report `sweep_running`.
- **At most two sweeps at once on the whole instance.** Batches of more go back on the queue. Sweep batches run as long jobs (`RegisterLong`), so they never hold up a short job such as a notification.
- **Switching a rule off stops its sweep at the next batch boundary.** So does a take-over or a delete. Every batch reads `enabled` again, as every run does today.
- **A test run of a sweep** (Test this rule, "on the whole scope") lists, without changing anything, how many pages each step would act on, with the first 20 named as the tester may see them. It looks at no more than 10,000 pages, in the same batches, as one dry job.

### Who the rule runs as, and permission per page

Nothing changes in who a rule acts as. A run acts as the rule's account (PLT-023). Only the holder changes the rule or switches it on (spec 092), and a test run reads as the caller unless the caller holds the rule (spec 092 D4).

- **Per page:** the set lists only pages the account may see. Each action on a page goes through the module method with the account as caller, so a page the account may see but not archive gives "skipped: account may not", counted in the run, and the run goes on. A failure of another kind fails the step for that page and the run goes on, up to 20 failures in a row, after which the run stops as failed and the owner is told (D3).
- **Instance rules** sweep only their chosen spaces (`Definition.reaches`) and a token's limited spaces (`CredentialSpaces`), as Find pages does today.

### Load budget of a sweep

Class: background work. The plan gave its listing query the share of "search and reports" (ARC-233); as built, the bound is the two batches at once on the instance, and no share of its own was added (D165). Nothing is claimed for 5,000 people until it is measured; wave AU13 measures it on the dump of wave PF and writes the numbers into `docs/operations/limits.md`.

| What | Statements | Notes |
|---|---|---|
| Listing one batch | 1 | One query on `pages` joined with `perm_visible_pages` for the account, with the pushed-down conditions, `WHERE id > $last ORDER BY id LIMIT 100` |
| A condition that is not pushed down | 3 per page | The page as the account sees it, its ancestors, the groups of its author, as `factsFor` does today |
| One action | that of the module method | An archive is about 10 statements, with its audit and outbox events |
| Storing the place | 1 per batch | With the enqueue of the next batch, in one transaction; as built, each step done on a page also stores its line, 1 statement a step (D162) |

- **Ceiling of one batch:** 1 + 100 × 3 + 100 × 10 + 1 = about 1,300 statements, and far fewer when the conditions are pushed down, as for the tested rule (1 + about 10 per page archived + 1).
- **Ceiling of one run:** 100 batches of listing, 10,000 pages loaded one by one when no condition can be pushed down (30,000 statements), and 1,000 actions (about 10,000), so about 40,000 statements spread over the run. With every condition pushed down, as for the tested rule, it is about 10,000.
- **Ceiling of the instance:** two sweeps at once.

The roadmap asks for room for four times today's database work (ARC-238 and the headroom rule). AU13 must show on the PF dump that a sweep of 10,000 pages, with two sweeps at once, keeps the p95 of reading a page under its budget, while the stress test runs at its claim. If it does not, the batch gets a pause between batches before AU13 lands, rather than higher limits.

## Conditions

### The catalogue

| Condition | Kind in the format | Exists | Pushed into a sweep's query | Wave |
|---|---|---|---|---|
| In a space | `in_space` | yes | yes | — |
| Below a page | `below_page` | yes | yes | — |
| Has a label | `has_label` | yes | yes | — |
| Has a status | `has_status` | yes | yes | — |
| Title contains | `title_contains` | yes | yes | — |
| Text contains | `text_contains` | yes | no | — |
| Made by | `created_by` | yes | yes | — |
| Older than | `older_than` | yes | yes | — |
| Made by a member of | `member_of` | yes | yes | — |
| All, any, not | `all`, `any`, `not` | yes | when every item is | — |
| Compare two values (PLT-064 to PLT-066) | `compare` | new | no | AU6 |
| Page condition with criteria (PLT-067) | `page` | new | yes, field by field | AU6 |
| Person condition (PLT-068) | `person` | new | no | AU6 |
| Search query (PLT-069) | `query` | new | yes, as the set's query | AU6 |
| A DQL query (PLT-175) | `query`, language `dql` | later | yes | with DQL |
| AI condition (PLT-104) | `ai` | later | no | with AI |

Every new condition is a new kind, never a new field on an old kind, so a node of the previous release reads it as unknown, treats it as a problem and runs nothing (spec 091, "The format of a rule"). The format machinery is built once, by whichever of AU4, AU6 and stage 7 comes first (D21): the format column, the hold while an older release runs, the frozen previous release in `testdata`.

### The query condition, before DQL

```json
{ "kind": "query", "language": "search", "value": "label:archive AND space:WEL NOT title:keep" }
```

- **The language** is the search box's (ORG-028 to ORG-031): phrases, `AND`, `OR`, `NOT`, brackets, wildcards, and the fields `title:`, `label:`, `space:`, `author:`.
- **It is parsed when the rule is checked and saved,** in a strict mode of `search.Parse`. A query that cannot be understood is a problem beside its field (`query_not_understood`), with the place it went wrong. There is no fallback to plain words, unlike the box (ORG-032, PLT-069).
- **It is judged as the account.** It holds when the page is among the results of the query for the rule's account, narrowed to that one page id. As the set of a *for each*, the same query lists the pages, in batches, by id.
- **`author:` matches names only when the account may view profiles,** as in the box (`MayNamePeople`).
- **Searches use the slots of the search service,** so many rules cannot crowd out people searching. A rule waits for a slot like a person does.

**Once DQL exists** (PLT-175): the field gets a choice of language beside it; `"language": "dql"` is a new value the previous release refuses as a problem; a stored query in `search` is never converted. DQL itself is planned on its own (08); this spec only fixes that a query is stored with its language, so DQL can join without touching a stored rule.

### Values and patterns

- A comparison fills in the placeholders first (PLT-064), as the account sees them; a value of something the account may not see is never filled in (PLT-076).
- A pattern (PLT-065) runs on Go's `regexp`, which guarantees time linear in its input. It is at most 200 characters after its placeholders are filled in, its compiled program has at most 1,000 instructions (a counted repeat such as {0,1000} is written out once for each count), and it is compiled when the rule is checked, so a bad pattern is a problem beside its field.
- The comparisons for numbers and dates, and whether case counts, are the study that PLT-065 asks for, and are written down under "Wave AU6" (D37 to D41).

## Actions

### The catalogue

| Action | Type | Exists | Safe or dangerous | Why |
|---|---|---|---|---|
| Find pages | `find_pages` | yes | safe | Changes nothing |
| For each page (of a set or a scope) | `for_each` | AU4 | safe itself; its page steps are dangerous when the set is a scope | Many pages at once |
| New page from a template | `new_from_template` | yes | safe | Adds a page |
| Copy a page | `copy` | yes | safe in its own space, dangerous into another space | Content may reach other readers |
| Move a page | `move` | yes | dangerous | Can change who reads it |
| Archive a page | `archive` | yes | dangerous | Readers lose it from lists |
| Delete a page | `delete` | yes | dangerous | Into the trash with its branch |
| Restrict a page | `restrict` | yes | dangerous | Changes who reads it |
| Add or remove a label | `add_label`, `remove_label` | yes | safe | |
| Set the status | `set_status` | yes | safe | |
| Change the owner | `set_owner` | yes | dangerous | Changes who answers for it |
| Add a comment | `add_comment` | yes | safe | Warns when it writes into a page others read (GAP-016) |
| Add or remove a watcher | `add_watcher`, `remove_watcher` | yes | safe | |
| Notify | `notify` | yes | safe | Goes only to people who may see the page |
| Send an e-mail | `email` | yes | dangerous | It goes only to people of the instance who may see the page, but its words land in mailboxes outside Kenwerk |
| Assign a task | `assign_task` | yes | safe | |
| Call a webhook | `webhook` | yes | dangerous | Data leaves the instance |
| Post to chat | `chat` | yes | dangerous | Data leaves the instance |
| Rename a page | `rename` | AU8 | safe | |
| Bring back an archived page | `unarchive` | AU8 | safe | |
| Set or clear the next review | `set_review` | AU8 | safe | |
| Ask for approval | `ask_approval` | AU8 | safe | Through the approval rule of the space |
| Close or open comments | `comments_closed` | AU8 | safe | |
| Set a property | — | later | — | Pages have no properties yet (DOC-120 waits for them too). Page facts (a block of keys and values in the text) are not properties: a rule that rewrote them would edit the document. Q9 asks whether that is wanted |

- **Copy:** whether a copy is dangerous depends on its target, so the check marks the step from its settings.
- **Every action runs as the account,** through the method a person uses (`r.caller`), as today. The new ones are thin calls of existing page methods (`Rename`, `Unarchive`, `SetReview`, `AskApproval`, `SetCommentsClosed`), so they add no rule of their own.

### The guard for dangerous steps (PLT-177, PLT-178)

- **`dangerous(Definition)`** is one pure function with a table test that lists every action type, so a new type cannot be added without a choice. Its answer is part of the check, so the screen shows the word on the card and in the list, and the summary says "2 dangerous steps".
- **Switching on a rule with a dangerous step needs three things:**
  1. A dry run by the holder of this definition (its hash), made by a person and not by an assistant or a script (D82), in the last 24 hours, stored on the rule as `dry_run_at`, `dry_run_hash` and `dry_run_by`.
  2. In the request, `confirm_dangerous` with that hash.
  3. The holder as caller.
  Without them the answer is `409 rule_needs_dry_run` or `409 rule_needs_confirmation`, and the rule stays off. A change to the steps changes the hash, so it asks again. Switching off never asks.
- **On the screen:** Save and switch on opens a `ConfirmDialog` that names the dangerous steps and the dry run's counts ("Archive the page: 212 pages"). If there is no fresh dry run, it runs one first and shows its result in the same dialog.
- **Through MCP:** an assistant's request to switch on a rule with a dangerous step is in the approval class (ADR-053). It waits as a pending action until its person approves it in Kenwerk.
- **Rules that are already on** keep running after the upgrade. The guard asks only when a rule is next switched on (D12).
- **What the dry run is, per kind of trigger:**
  - For a trigger that gives a page (an event on a page, by hand), it is the test of today on a page the holder picks.
  - For a trigger that gives none (a schedule, an incoming webhook, a group or space event), it is a run of the steps without a page, and for a sweep the dry run over the whole scope (AU13).
  - In every case it is made by the holder, so it reads as the rule's account (spec 092 D4), and its counts are what the confirmation shows.

## Webhooks and integrations

### Incoming (PLT-179 to PLT-181)

```
POST /hooks/in/{address-id}
webhook-id:        msg_2KWPBgLlAfxdpx2AI54pPJ85f4W
webhook-timestamp: 1765000000
webhook-signature: v1,<base64 HMAC-SHA256 of "id.timestamp.body">
Content-Type:      application/json
{ ... at most 64 KiB ... }
```

- **The address** names an `automation_hooks` row by an id that is not secret. The secret is a `whsec_` key of 32 random bytes, sealed by the keyring under its own context (as `internal/webhooks` seals event secrets), shown once to the holder, and replaced by the holder alone (spec 093 D1). The old key keeps verifying for 24 hours after a replacement.
- **Verifying** follows Standard Webhooks: the signed content is `webhook-id.webhook-timestamp.body` on the raw bytes, compared in constant time against every `v1` signature in the header. The code is the inverse of `webhooks.Sign`, in one function with its own tests.
- **The order of checks** is the cheapest first, and every refusal is the same `401` with no detail, so a caller learns nothing about which check failed:
  1. The network address: at most 300 calls a minute from one network address to every `/hooks/` route together, counted before anything is read, like the limits of spec 110. Past it, `429` with `Retry-After`.
  2. Size: at most 64 KiB, read through a limited reader.
  3. The address exists and its rule is on.
  4. Received calls: at most 120 a minute per address, signed or not, counted before the signature is checked. The address id is not a secret, so this bounds the cost of an unsigned flood on one address. Past it, `429`. A flood can then delay the real calls of that one address for a minute; the sender retries, and the holder can make a new address.
  5. The time is within 5 minutes.
  6. The signature.
  7. The id has not been seen: a row in `automation_hook_seen (hook_id, message_id, seen_at)` with a unique key, inserted in the transaction that starts the run, and purged after 15 minutes. The insert's conflict is the refusal.
  8. Accepted calls: at most 60 a minute per address. Past it, `429`.

  The counters live in PostgreSQL, as those of spec 110 do, so every node counts the same. Each node also counts in memory, before it asks the database anything: the calls of a network address, all the calls it takes on the `/hooks/` routes, and the calls of each signed address (D190).
- **The event id of the run** is derived from the address and the `webhook-id`, so `UNIQUE (rule_id, event_id)` of `automation_runs` is a second guard against a repeat.
- **A refused call starts nothing and pauses nothing.** Only an accepted call counts toward the rule's runs per hour, and a rule paused at that limit still answers `202` without starting, so a caller cannot tell a paused rule apart.
- **Values from the body** (PLT-181): the holder lists up to 20 fields by JSON Pointer (RFC 6901), each with a name, and each becomes `{hook.<name>}`: text of at most 1,000 characters. A number or a true or false becomes its text, and anything else is empty. These values fill text only (a comment, a title, a message, a label). They are never the id of what a step acts on: the fields that choose a page, space, person, group or template take no placeholder, and the check refuses one (D14). The body is not stored. The run keeps only that it came by webhook, and the message id.
- **The addresses handed out before this** (`/hooks/{token}`) keep working exactly as today, so nothing an outside system relies on breaks. The Settings tab marks them "Unsigned address" with a notice that explains the difference and a button that makes a signed address, which ends the unsigned one, as making a new address does today. An unsigned address never takes body values (D13).

### Outgoing (PLT-182)

- **The webhook and chat actions** send through `outward.Service.Post`, as today: allowed hosts only, https on port 443, the address checked at connect time against every non-public range, no redirects, no proxy, a time limit. These are the measures of the OWASP SSRF cheat sheet for addresses that people choose, and the rule's actions keep them. Two things are added:
  - **Never this instance itself.** An address whose host is the instance's own public origin is refused when it is checked and when it is called. A rule calling its own `/hooks/` would make a loop that leaves the chain of PLT-032 behind (D17).
  - **A signature.** Each rule with an outward step has a `whsec_` secret of its own, sealed like the others, shown once and replaceable with a day of overlap. Each call carries `webhook-id` (from the run and the step key, so a retry of the run sends the same id), `webhook-timestamp` and `webhook-signature`, made by `webhooks.Sign`.
- **The log keeps the status code only,** as today. Neither the request body nor the answer's body goes into the run log, the audit log or an error.
- **No retries of its own** (D16). A call that fails fails its step, and the run follows the rules of today. Event deliveries with retries are what PLT-038's webhooks are for.

### Connectors (PLT-183, later)

- A connector is a source of triggers, conditions and actions for one other tool. In the lists of the panel it is a group named after the tool (PLT-145). It reaches the tool only through a connection of PLT-153 to PLT-156, an address an administrator added, with its token sealed. Its steps act as the rule's account inside Kenwerk, and as the connection outside.
- The generic incoming and outgoing webhooks are the first two entries of the group "Webhooks", which is how AU10 shows them, so the lists already group by source.
- No Go interface for connectors is written until a second connector exists (D18). The catalogue entries carry their `source`, which is all the screen needs.
- An app's event reaches the instance through the API (PLT-098), and a connector's polling, if a tool needs it, is a job with its own load budget in its own spec.

### Through the API and MCP (PLT-184)

Paths are relative to `/api/v1`. Every route goes through `httpapi.Router` with its access rule, gets one scope in `internal/httpapi/scopes.go`, is in the API description, and is reached by MCP through `describe_api` and `call_api` (spec 096). Routes that exist keep their rule and scope.

| What | Route | Rule | Scope | Wave |
|---|---|---|---|---|
| Runs of a rule, with filters and paging | `GET /rules/{id}/runs?status=&since=&until=&cursor=` | `object:space.automation` | `content:read` | AU2 |
| One run with every step | `GET /rules/{id}/runs/{run}` | `object:space.automation` | `content:read` | AU2 |
| The pages of one step of a run | `GET /rules/{id}/runs/{run}/steps/{key}/pages` | `object:space.automation` | `content:read` | AU2 |
| Runs of every rule the caller may manage | `GET /spaces/{id}/runs`, `GET /admin/runs` | `object:space.automation`, `permission:administrator` | `content:read`, `admin:read` | AU3 |
| A dry run over the scope | `POST /rules/{id}/test` with `{"scope": true}` | `object:space.automation` | `spaces:manage` | AU13 |
| Switch on with a confirmation | `PUT /rules/{id}` with `confirm_dangerous` | `object:space.automation` | `spaces:manage` | AU8 |
| Make a signed incoming address and its secret | `POST /rules/{id}/hook` with `{"signed": true}` | `session-only object:space.automation` | `spaces:manage` | AU9 |
| Receive a signed call | `POST /hooks/in/{address-id}` | public, justified in a comment | none | AU9 |
| Replace the outgoing secret | `POST /rules/{id}/secret` | `session-only object:space.automation` | `spaces:manage` | AU10 |

The two session-only routes are the one exception to "everything through the API": a secret is shown once, to a person (D19, Q6). Everything else (rules, checks, runs, dry runs, switching on with a confirmation) is reachable by a token and by MCP. An assistant's switch-on of a dangerous rule waits for approval (ADR-053).

## Threat model

| Threat | Where | Measure | Test or check |
|---|---|---|---|
| **SSRF** through an outgoing step | AU10 | The one outward client: allowed hosts, https and 443, the address checked at connect against every non-public range after unmapping, no redirects, no proxy, a time limit; never the instance's own origin; the answer's body not shown or logged | `internal/outward` tests stay; new: `TestARuleCannotCallItsOwnInstance`, a mutation that drops the check |
| **SSRF** through an incoming body | AU9 | The body only fills text; no step takes an address or an id from it; the webhook's own address is not a value | `TestABodyValueNeverChoosesWhatAStepActsOn`, `TestAnAddressFieldTakesNoPlaceholder` |
| **Forged incoming calls** | AU9 | HMAC-SHA256 over id, time and raw body, constant-time compare, the same `401` for every failure | `TestAnUnsignedCallStartsNothing`, `TestAWrongSignatureStartsNothing`, `TestEveryRefusalLooksTheSame` |
| **Replayed incoming calls** | AU9 | 5 minutes of tolerance, ids remembered for 15 minutes on every node, and the unique event id of the run | `TestARepeatedIdStartsNothing`, on two services over one database |
| **A flood of calls** | AU9 | 300 a minute per network address and 120 received a minute per address before the signature is checked, 60 accepted after it, 64 KiB, cheapest checks first; refused calls neither run, nor pause, nor write an audit event each | `TestAFloodIsRefusedWithoutPausingTheRule`, `TestAnUnsignedFloodIsBoundedBeforeTheSignature` |
| **Loops and runaway rules** | AU13, AU10 | The chain of 5 and no self-start stay; runs per hour stay; a sweep is one run with 10,000 pages and 1,000 actions at most; one sweep per rule and two per instance; no call to the own instance; switching off stops at the next batch | `TestASweepStopsAtItsLimitAndGoesOnNextRun`, `TestOnlyOneSweepOfARuleRunsAtOnce`, `TestSwitchingOffStopsASweep` |
| **Privilege escalation through run-as** | AU4, AU8, AU9, AU11 | The holder rules stay, and a sweep lists only what the account may see. A dangerous rule goes on only after the holder's own dry run and confirmation. Body values never choose targets. An unsigned address takes no values. Who may change a rule (PLT-082) never lets a non-holder switch it on as the holder | `TestASweepSeesOnlyWhatItsAccountSees`, `TestOnlyTheHolderSwitchesOnADangerousRule`, `TestADryRunByAnotherDoesNotCount`, `TestAChangeAfterTheDryRunAsksAgain` |
| **Spec 093's premise** | AU9 | Spec 093 held that an outside caller chooses *when*, never *what*. With body values, a caller with the secret also chooses *words*: titles, comments and messages. Not targets, not addresses, not types. The holder chooses which fields count and where they go, so the decision about the account's rights stays the holder's. This spec records that refinement (ADR-058) | the tests above |
| **Secrets in logs** | AU9, AU10 | Secrets sealed, shown once, never in an answer after that, never in the audit log (only "secret replaced"), errors or run logs; request logs drop the path of `/hooks/`; bodies are not stored | `TestNoSecretInAuditRunOrError`, `TestNoHookSecretOrBodyInAuditRunOrError`; the log test of `loggedPath` extended to `/hooks/in/` |
| **A pattern that stalls the queue** | AU6 | RE2 in linear time, 200 characters, at most 1,000 instructions, compiled at check | `TestAPatternIsLinearAndBounded`, `TestAPatternThatCompilesToAHugeProgramIsRefused` |
| **A query that reads too much** | AU6 | The search as the account, through the search slots, strict parsing | `TestAQueryConditionSeesOnlyWhatItsAccountSees` |
| **A dangerous step slipped in** | AU8 | One `dangerous` function with a table that must name every type | `TestEveryActionTypeIsSafeOrDangerous` |

Every security rule above gets a mutation line in `scripts/mutation-check.sh`, written by its wave.

## Permissions and audit

- **Deny by default, decided in the module.** Every route goes through `httpapi.Router` with its access rule, and `automation.Service` decides with `mayManage` and, for what lends the account's rights, `requireHolder`. No new permission is added. The public route `/hooks/in/{address-id}` is justified in a comment, as `/hooks/{token}` is, and its only permission is the signature.
- **Audit and outbox events, in the transaction of the change:**

| Wave | Event | When | Details (never a secret, a body or a title) |
|---|---|---|---|
| AU2, AU3 | none | Reading runs | Reads write nothing |
| AU4 | `rule.created`, `rule.changed` | As today, now also for a rule of format 2 | `format` |
| AU13 | `rule.sweep_stopped` | A sweep reaches a limit, or 20 failures in a row | `reason`, `pages_looked_at`, `actions` |
| AU8 | `rule.changed` with `confirmed_dangerous` | A dangerous rule is switched on | the definition's hash and the dry run's time |
| AU8 | `rule.dry_run` | The holder makes the dry run that the guard will accept | the definition's hash, the counts |
| AU9 | `rule.hook_made`, `rule.hook_secret_replaced`, `rule.hook_unsigned_ended` | An address or its secret changes | the address id |
| AU10 | `rule.secret_replaced` | The outgoing secret changes | none |
| AU11 | `rule.taken_over` (with `reason`), `rule.labels_changed`, and `rule.changed` with what changed | As PLT-082 to PLT-084 say | the reason in words, the labels |

  Each goes to the outbox as `rule.*` events do today. Every action a run takes is audited through the module it calls, with the rule's name (PLT-035), as today.
- **Refused incoming calls are not audited one by one.** They are bounded by the counters of D15, and each address keeps a count of refused calls per hour, shown on its Settings tab, so a flood is visible without growing the audit log (SEC-232).
- **Runs** stay in the run log (30 days), not in the audit log, as today.

## Old and new nodes side by side

During a rolling upgrade a node of the previous release serves requests beside a new one.

- **New kinds in the format** (*for each*, the new conditions, the new actions): the rules of spec 091 hold. The previous release reads an unknown kind as a problem and runs nothing. Saving or importing a format-2 rule is refused with `409 older_release_running` while such a node was seen in the last minute, so it can never drop the inner steps of a *for each* by saving.
- **Signed addresses:** a node of the previous release does not know `/hooks/in/` and answers `404`. A sender following Standard Webhooks tries again later. Making a signed address is held while an older node runs, so a new address is never handed out before every node can take it. Unsigned addresses work on both.
- **The guard for dangerous steps:** a node of the previous release does not know it, so until every node is upgraded, a holder who saves through such a node can switch on a dangerous rule without a dry run, as today. The guard is a protection of the holder against their own mistake, not a boundary of rights (the holder's rights are the same either way), so this window is accepted, as specs 092 and 093 accepted theirs.
- **Sweeps:** a node of the previous release does not know the job kind of a batch. A node claims only the job kinds it registers (`jobs.Service.kinds`), so an old node never picks one up; AU13 proves this with a test before it relies on it.
- **Migrations** are expand only: the format column, `dry_run_at` and `dry_run_hash`, the columns of a signed address, `automation_hook_seen`, and the counters. The previous release ignores them.

## Load budget, all waves

- **The editor (AU1, AU5):** nothing on the server beyond spec 091's check, at most one call per 400 milliseconds of typing. Undo, drag and zoom are in the browser.
- **The Runs tab (AU2):** one indexed query on `automation_runs` by rule and time (the index exists), 50 rows a page, plus `titleFor` for each run's page, at most 50 permission checks. Built: the three routes are held in `query_budget_test.go` at 8 statements for a page of runs, 6 for one run and 7 for a page of a step's pages, with fifty distinct pages in the log: the pages of an answer are named in one query (D91).
- **The Automation screen's Run log (AU3):** one query joined with the rules the caller may manage, 50 rows a page. Its budget is written by AU3.
- **Sweeps (AU13):** see "Load budget of a sweep".
- **Conditions (AU6):** a query condition costs one search as the account, through the search slots; a comparison costs nothing on the database beyond its values.
- **Incoming calls (AU9):** measured at 16 statements for an accepted call, the start of its run included, where a call of the unsigned address on the same rule costs 13; AU9 adds the network address count, the lock of the rule (D189) and the seen id with the accepted count, and finds the address with its received count in the statement that found the token. The 6 statements planned here did not count the start of a run (D187). A refused call costs at most 3, one refused by the network address count costs 1, and one refused by a count of the node costs none (D190).
- **Outgoing calls (AU10):** one read of the sealed secret per call, beside the existing check of the allowed host.

## Wave AU4: *for each* and its sets (built 2026-12-07)

Wave AU4 builds the server side of PLT-071 to PLT-073 and PLT-077, and the format machinery of D21. The screen side, the arm on the canvas and *for each* in the add menu, is AU5. Sweeps over a scope (PLT-172 to PLT-174) are AU13. The decisions D25 to D35 below were taken in this wave.

### The study of sets and related items (PLT-071)

PLT-071 lists five ready-made sets and says that which items are related to a page needs its own study. Read on `main` at `73e5efed`:

- **Every step of today's catalogue acts on a page,** on a person (notify, e-mail, watchers, task) through a page, or on the outside (webhook, chat). No step acts on a comment, a file, a task or a watcher by itself. An item of such a kind would have nothing to do in a round until a step that acts on it exists.
- **What hangs together with a page, as pages:**
  - its children (`pages.parent_id`);
  - every page below it (`page_tree`);
  - the pages it links to and the pages that link to it (`page_links`, which the Content screen already reads for broken links and orphans).
  - Its parent and its siblings are one page and the children of that one, so they add nothing a person cannot reach with *below* from the right page.
- **Tasks** (`page_tasks`) have a page, a person, a due date and a text. A round over a task would need the task's text and its person as values and as a recipient. Those are PLT-076 (wave AU7).
- **The Content screen** (SPC-061) filters on:
  - owner, including disabled people;
  - status, label and contributor (someone who wrote a version);
  - last changed and created;
  - "not active for 1, 3, 6 or 12 months", which leaves out pages with children unless asked.

  It lists through `perm_listed_pages`, so archived pages, drafts of others and templates never show. The query is `contentSQL` in `internal/pages/content.go`.

So the sets of AU4 are pages only (D27 to D29).

### The format

A *for each* step is a new action type, `for_each`, with three fields that only this type reads:

```json
{ "type": "for_each",
  "set":   { "kind": "inactive", "months": 6 },
  "when":  { "kind": "all", "items": [ { "kind": "has_label", "value": "archive" } ] },
  "steps": [ { "type": "archive" } ] }
```

- **`set`**, which items the step goes through:

  | `kind` | Its fields | The pages |
  |---|---|---|
  | `inactive` | `months` (1, 3, 6 or 12), `with_parents` | not changed for that long; pages with children left out unless `with_parents` (SPC-061) |
  | `owner_disabled` | none | whose owner's account is not active |
  | `related` | `related`: `children`, `below`, `links_to` or `linked_from` | related to the page the trigger gives; needs a trigger that gives one |
  | `pages_with_tasks` | `overdue` | that hold an open task, or an open task past its date |
  | `criteria` | `criteria`: one row per kind, so at most 8 | that match every row |

- **Each criteria row** has a `kind` and its value:

  | `kind` | Its fields |
  |---|---|
  | `authors` | `people` (1 to 20): wrote a version |
  | `owners` | `people` (1 to 20) |
  | `owner_disabled` | none |
  | `status` | `value` |
  | `label` | `value` |
  | `inactive` | `months`, `with_parents` |
  | `changed` | `from` and/or `until`, as `2026-12-07` |
  | `created` | `from` and/or `until`, as `2026-12-07` |

- **`when`** is a tree of conditions, the same kinds and limits as the rule's own. It is judged on each item, as the rule's account sees that page. Stage 7 of spec 091 planned `when` for its `check` step, so both use one shape.
- **`steps`** are the actions done on each item that meets `when`, in order.

**Where a problem is.** `step/<i>/set`, `step/<i>/conditions` or `step/<i>/condition/<n>`, `step/<i>/steps` or `step/<i>/step/<j>`, with `step` the number of the *for each* step. The screen of cards reads the first two parts, so before AU5 a problem inside an arm showed on the card of its *for each* step. AU5 places it on the inner card without a change on the server (`placeProblems`); a place in an arm that holds no such card, such as `step/<i>/steps` of an empty arm, still shows on the *for each* card.

**Limits** (D30, PLT-072):

- a *for each* holds no *for each* and no Find pages;
- every step counts toward the 50 steps of a rule, inside an arm or not;
- a set holds at most 100 pages;
- the 50 actions a run may take count across every round.

### Running

- **The set** is listed once, when the run reaches the step:
  - as the account of the run: the rule's account, or the caller in a test by someone who does not hold the rule (spec 092 D4);
  - through `perm_listed_pages` with the token limits (`CredentialSpaces`);
  - in the rule's space, or in an instance rule's chosen spaces;
  - published pages of the tree kinds, the oldest change first, at most 100.
  - The listing lives with the module that owns the tables: `pages.Service.PagesForRule` and `tasks.Service.PagesWithOpenTasks`. Both keep published pages of the tree kinds only, so a blog post with a task is not in the set of pages with tasks.
- **Each item:**
  - `when` is judged on the page loaded as the account sees it. A page the account no longer sees, or that is gone since the listing, is passed over.
  - The inner steps then run with that page, through the module method a person uses, as the account.
  - Each step is stored under the key `<i>.<j>:<page>` before the next one, so a run tried again after a crash repeats nothing.
- **A refusal on one item** is that item's alone. The account may not do the step, or no longer sees the page: the step is recorded as skipped (`account_may_not`, `not_visible`), and the run goes on with the next item. Any other failure fails the run, as a step outside an arm does (D31).
- **At 50 actions** the *for each* stops, records `limit_of_actions` once, and the run goes on after it. Each step after it is then skipped at the limit, as today.
- **A *for each* gives no page to the steps after it.** A page step after it still needs a trigger that gives a page, or a Find pages step.
- **A test run** lists the set and judges `when` the same way. Each inner step says what it would do on each page, under the same permission rule.

### What a trigger gives (PLT-077)

- The check answers `gives`: `page`, `post`, `space`, `person` or `none`.
- A step inside a *for each* has the item's page, so a page step there fits any trigger. Conditions inside an arm do not need a page from the trigger, and the rule's own conditions still do (D1).
- The English advice of `needs_page` and `conditions_need_page` now names *For each*.
- The screen's own words for it came with AU5, which lets a person add the step (D32): the advice now says "put the conditions inside a For each step" and "put it inside a For each step", and a set that starts from the page of the trigger has its own advice.

### The format machinery (D21, D33)

- **`Definition.Format()`** works the format out from what a definition uses, through one table per sort of kind: actions and conditions. A kind not in a table is of format 1, and `for_each` is of format 2. AU6 and stage 7 each add one line to it.
- **Format 1 whenever possible:** a rule without a *for each* stays format 1, byte for byte as before.
- **`format`** is in the answer of a rule and of the check, and in the audit details of `rule.created`, `rule.changed` and `rule.taken_over`. It is worked out from the definition and never taken from a client.
- **A save that states a newer format than this release knows** (`format` in the body) is refused whole: `400 format_too_new`. A client of a newer release then never has a rule read here without what this release does not know.
- **The column `automation_rules.format`** (migration 0099) lets the upgrade guide and support count format-2 rules with one query. Its check is `format >= 1`, so a later format needs no migration of the check.
- **The hold:** making, changing or taking over a rule with a definition of format 2 is refused with `409 older_release_running` while a node of an older release was seen in the last minute. The test is the one spec 074 uses: a live node with a lower highest migration. The hold rests on the format, not on a part, so it holds with `rule_cards` off too (`features.RefuseFormatWhileOlderReleaseRuns`). Format-1 saves are never held.
- **The previous release, frozen:** `internal/automation/testdata/previous-release.json` lists every trigger, condition kind, action type and field of `main` at `73e5efed`. The tests in `format_test.go` read the kinds of this release from the source and fail in three cases:
  - a kind that the previous release lacks is not of a format above 1 (`TestEveryNewKindHasAFormatAboveOne`);
  - a field that the previous release lacks is not listed with its reason (`TestEveryNewFieldIsListedWithItsReason`);
  - the previous release would read a ready fixture of a format above 1 without a problem (`TestThePreviousReleaseNeverRunsWhatItCannotRead`).

### Old and new nodes

- **The previous release** decodes `for_each` into its own types, drops `set`, `when` and `steps`, and finds `not_an_action`. It never runs such a rule (`rule_has_problems`). Saving one there would lose the inner steps, which is why no format-2 rule may be saved while such a node runs.
- **After a step back** to the previous release, a format-2 rule shows "Choose what this step does." and does not run. `docs/operations/upgrade.md` says to switch such rules off, or remove their *for each* steps, before going back.
- **The migration** only adds the column and its check, and may run twice. The previous release does not read the column, and its inserts get the default 1, which is right for every rule it can make.

### Load budget of a run with a *for each*

Class: background work, as every run.

| What | Statements |
|---|---|
| Listing the set | 1 |
| `when` on one item | the page as the account sees it, its ancestors and the groups of its author, as `factsFor` does today |
| One inner step | that of the step outside an arm: its values (the page as the account sees it) and its module method |
| Storing a step | 1, as today |

- **Ceiling of one run:** one listing, at most 100 items judged, and at most 50 actions. No query runs per item for `when` when the arm has none.
- **Measured** on 12 pages with one label step each: the job of the run sent 565 statements with a *for each*, and 564 with the same step after Find pages. About 47 statements a page come from the label step itself (its permission checks, the change, the audit entry, the event and the stored step), not from the set.
- **So a run with a *for each* costs what the Find pages rule it replaces costs,** plus the note of how many it found. Its ceiling is that of today's run: 50 actions.
- **Conditions inside the step are what a *for each* adds.** Judging them loads the page as the account sees it, with its ancestors, labels and the groups of its author: measured at 30 statements a page (925 against 565 over the same 12 pages). They run for every page of the set, up to 100, whether or not a step follows, so the conditions of one run cost at most about 3,000 statements. With 50 actions of about 47 statements each, the worst run is about 5,400 statements, spread over one job. A rule on an event can run that often per event, within the runs an hour of the installation (100 by default, spec 015), the same ceiling a Find pages rule has today; the conditions add up to 100 page loads a run to it. Pushing the conditions into the listing query, as AU13 plans for sweeps, would bring that down.
- **Pinned in a test** (`TestAForEachStaysWithinItsQueryBudget`, `internal/app/rule_foreach_test.go`): a run with a *for each* may send at most 5 statements more than the same steps after Find pages over the same pages, and its conditions at most 35 statements a page.
- **The Find pages limits stay:** 100 pages a set, 50 actions a run, 50 steps a rule. Nothing here sweeps a space in batches; that is AU13.

### Tests and mutation lines

- **Unit tests** (`internal/automation/foreach_test.go`, `format_test.go`):
  - problems of every set and criterion;
  - the nesting limit, and the count of 50 steps;
  - the places of inner problems;
  - a page step that fits inside an arm;
  - no page given after an arm;
  - the walker over inner steps;
  - the format of every kind;
  - the frozen previous release.
- **Integration tests** (`internal/app/rule_foreach_test.go`):
  - a set holds only what the account may see, also in a test by someone else;
  - an instance rule's set stays in its spaces;
  - the arm judges each page;
  - a refusal on one item skips only that item;
  - the 50 actions across rounds, and at most 100 pages in a set;
  - the inactive set without and with pages that have children, and the two link sets each their own way;
  - a retry repeats nothing;
  - related sets;
  - pages with tasks;
  - criteria find what the Content screen finds;
  - the hold for the older release, for making, changing and taking over a rule, and no hold on switching a rule off;
  - the format is worked out, not taken;
  - a save that states a newer format is refused whole;
  - the migration may run twice;
  - the audit detail `format`;
  - the check's `gives` and `format`;
  - the load budget.
- **Mutation lines** in `scripts/mutation-check.sh`, one for each rule above that guards access or the format.
- **The upgrade test** (`scripts/upgrade-test.sh`) gains a step:
  - while both releases run, a format-2 save on the new node is held, unless the old node knows the format;
  - after the step back, the old node does not run a format-2 rule that the new node saved.

## Wave AU6: the conditions (built 2026-12-07)

Wave AU6 builds PLT-026, PLT-064 to PLT-069 and the condition types of PLT-146. It uses the format machinery that AU4 built (D21, D33) and adds four kinds to it. The screen of each kind is the form of the chain of cards, under `rule_cards`. The decisions D36 to D47 below were taken in this wave.

### The study of numbers and dates (PLT-065)

PLT-065 says that the comparisons for numbers and dates, and whether case counts, were not known and needed a study. Read on the code of this branch:

- **Every other condition ignores case:** `title_contains`, `text_contains`, `has_status` and `has_label` compare in lower case. So the text comparisons ignore case too, with a setting `match_case` to say otherwise (D37).
- **Values the engine fills in are text.** A value is a title, an address or a name, or something a person typed. It has no type. A number is therefore a text that is written as one, and the reading must be strict: a number read by luck from `12 apples` would make a rule act on a page it was never meant for.
- **No locale reaches a rule.** Rules run in the background with no language, so `1,5` is not read as a decimal and `1.000` as one thousand. A number is a sign, digits and one decimal point (D40).
- **Dates in the engine are UTC.** Schedules run in UTC (`rules2.atHelp`), the criteria of a set are days written `2026-12-07` (D29), and a page's dates are instants. A day is read as one calendar day in UTC (D40).

What follows:

| Question | Answer |
|---|---|
| What is a number? | `[+-]?digits` with at most one `.digits`, at most 15 digits on each side. No thousands separator, no exponent, no `NaN`, no `Inf`. |
| What is a day? | `2026-12-07`, or an instant as `2026-12-07T09:30:00Z` (RFC 3339), which counts as its day in UTC. At most 40 characters. |
| Which comparisons put values in order? | *is less than*, *is less than or equal to*, *is more than*, *is more than or equal to*: two numbers, or two days. A number and a day, or a value that is neither, cannot be put in order. |
| Is `1.0` equal to `1`? | In *equals* of a comparison, no: it is text equality, with case ignored unless `match_case`. Order comparisons read both as numbers. On a date field of a page condition, *equals* is the same day. |
| What if a value cannot be read? | The condition cannot be judged (D41). It is never a no. |
| Do spaces count? | Both values are trimmed. A pattern is not, because a space in a pattern means a space. |
| How much of the first value is read? | The first 10,000 characters, so no value costs more than a fixed amount. |

### The study of the other fields of a page (PLT-067)

PLT-067 says a page condition picks a field with its comparison. The fields of a page that a rule can read as the account sees it are in `pages.Detail`: the title, the text, the status, the labels, three dates (made, changed, review), three people (author, owner, last editor) and three flags (archived, restricted, comments closed). Every one is already read by the run for another condition or a value, so a page condition costs no statement of its own. Not offered, and why:

- **The space, the parent and the labels' colours:** the conditions *in a space* and *below a page* already say so, and they push down into a sweep (AU13).
- **The version, the word count and the view count:** the page's text and views are not in a run's facts, and a count read from a page that is being edited changes under a run.
- **The tasks and the comments of a page:** a rule has no step that acts on them yet (D27), and counting them is a query per page.

Fields and their comparisons (D43):

| Field | Kind | Comparisons | Value |
|---|---|---|---|
| `title`, `text`, `status` | text | the eight for text | text with placeholders; empty only for *equals* and *does not equal* |
| `label` | labels | the eight for text, on each label | as text; *equals* holds when some label does, *does not equal* when none does; an empty value with equals asks whether the page has no label |
| `created`, `changed`, `review` | date | equals, does not equal (the same day) and the four that put days in order | a day, or empty with equals to ask whether there is no date; a value with a placeholder is read when the rule runs |
| `author`, `owner`, `editor` | people | *is one of*, *is none of* (`equals`, `not_equals`) | `people`, 1 to 20 |
| `archived`, `restricted`, `comments_closed` | flag | `equals`, `not_equals` | `yes` or `no` |

### The format

The four kinds are new, never a new field on an old kind (rule 1 of spec 091), and all four are format 2 (D36):

```json
{ "kind": "compare", "first": "{page.title}", "compare": "matches_pattern", "second": "Plan [0-9]+", "match_case": true }
{ "kind": "page", "match_case": false, "criteria": [
    { "field": "label", "compare": "not_equals", "value": "archive" },
    { "field": "owner", "people": ["0190…"] },
    { "field": "changed", "compare": "less", "value": "2026-01-01" } ] }
{ "kind": "person", "who": "actor", "people": ["0190…"], "groups": ["0190…"] }
{ "kind": "query", "language": "search", "value": "label:review AND NOT draft" }
```

- **`compare`:** `first` (required), `compare` (one of the twelve; empty means `equals`), `second`, `match_case`. The twelve are `equals`, `not_equals`, `starts_with`, `contains`, `not_contains`, `has_pattern`, `matches_pattern`, `not_matches_pattern`, `less`, `less_or_equal`, `greater`, `greater_or_equal`.
- **`page`:** `criteria`, 1 to 10 rows of `field`, `compare`, `value`, `people`, which must all hold; `match_case` is one setting for the text rows.
- **`person`:** `who` (`actor`, `author`, `owner` or `editor`), and `people` and `groups`, at most 20 of each and at least one in all. It holds when the person is one of the people or in one of the groups. There is no field to deny it: *not* does that (D44).
- **`query`:** `language` (`search`, the only one) and `value`, at most 1,000 characters (D45).
- **Where a problem is:** `conditions`, or `condition/<n>` for an item of an *all* group, and for a row of a page condition `…/criterion/<k>`; the screen of cards reads the first two parts, so a problem inside a row shows on the card of its condition.
- **Codes of problems:** `needs_first`, `choose_comparison`, `needs_second`, `pattern_too_long`, `pattern_not_valid`, `needs_criteria`, `too_many_criteria`, `choose_field`, `choose_people`, `choose_flag`, `give_date`, `needs_value`, `text_too_long`, `choose_who`, `choose_subjects`, `choose_language`, `query_too_long`, `query_not_understood` (with `at`, counted from 1, and `reason`), `too_many_queries` (more than 3 query conditions in a rule) and, for a *for each* arm only, `person_needs_actor`. A pattern is compiled when the rule is checked, with its values still unfilled, which a pattern reads as plain letters.

### Judging

- **Three answers, not two.** A condition holds, does not hold, or cannot be judged. The reasons it cannot are `not_comparable`, `value_missing`, `pattern_too_long`, `pattern_not_valid`, `no_person`, `query_not_understood` and `author_not_allowed`. One condition that cannot be judged makes the whole tree unjudged, whatever *all*, *any* and *not* do around it, so *not* never turns a failure into a yes (D41; spec 092 D5).
- **A run** with an unjudged tree is skipped, and its report is the reason. A test says the same as its outcome.
- **In a *for each* arm** the page is passed over like one that is not seen, and the run notes it once, under the step `<i>.unjudged`, with the first reason.
- **Placeholders** are the ones a step has (`{page.title}`, `{page.url}`, `{page.author}`, `{page.owner}`, `{rule.name}`), read from the page as the account sees it (PLT-076 is AU7). A value filled into a pattern is escaped (`regexp.QuoteMeta`) before it is, so a title is matched as the letters it is made of (D42).
- **A pattern** runs on Go's `regexp`, which has no backtracking. It is at most 200 characters after filling and compiles to at most 1,000 instructions, must be valid on its own before it is wrapped to match the whole text, and is compiled again when the rule runs, and the first value is read up to 10,000 characters. The same rule holds in `compilePattern`, for the check, for a page condition's text rows and for a comparison.
- **The person:** the person who caused the run is the actor of the event. When one rule starts another it is the first rule's account (ARC-055), because the event of a step carries the account that did it. A manual run's actor is the person who started it. A schedule and an incoming call have none: *person* with `actor` is then unjudged, and inside an arm of such a rule it is a problem of fit (`person_needs_actor`). A test stands in the person who tests as the actor of an event, and warns (`actor_is_tester`).

### Reading a query strictly

The search box reads a query as kindly as it can: a field without a term becomes a word, a third wildcard is dropped, a filter after OR widens the search. A rule that acts on pages must not do that, so `search.ParseStrict` reads the same text with the same parser and refuses what the box would change, with a reason and the place (counted from 1):

| Reason | What the box does with it |
|---|---|
| `empty` | searches for nothing |
| `unclosed_quote`, `unclosed_bracket`, `unexpected_bracket`, `empty_group` | closes it, or leaves the bracket out |
| `missing_term` | an operator with nothing after it is left out |
| `empty_field`, `unknown_field` | turns `label:` and `word:x` into plain words |
| `filter_in_choice`, `filter_negated`, `filter_twice` | `label:`, `space:` and `author:` inside OR or after NOT narrow the whole search anyway; the second of two is dropped |
| `leading_wildcard` | drops the star |
| `word_without_letters` | drops a word or a phrase that has no letter or digit, such as `!!!` or `""` |
| `wildcard_in_quotes` | reads a star or a question mark inside quotes, or in a `title:` field, as no wildcard |
| `too_many_words`, `too_many_wildcards` | leaves the rest out |
| `field_not_allowed` | `template:` is not a field of a rule |

A text that the strict reading accepts means to the box exactly what it means to a rule: `FuzzStrictQueryIsEitherRefusedOrReadAsTheBoxReadsIt` pins it.

### How a query is judged

- **`Matches`** in the search service asks whether one page is among the results of a query for one person. It enters and leaves the search slots as a person searching does, uses `perm_visible_pages` for that page only, as `pickedRows` does, and shares its conditions with the box (`searchConditions`). It does not filter a page of results, because a result list has limits and a page past them would read as not found.
- **`queryHolds` in the automation service** calls it with the account of the run, or with the caller of a test by someone who does not hold the rule (spec 092 D4). It never calls it as the system, and never for another person. A query the strict reading refuses, or one that names an author while the person may not look at profiles, is unjudged. Any other failure, such as a search that is too busy or too slow, fails the run, as any step's failure does.
- **Once for each page and query:** a query that stands twice in a tree is asked once.

### Old and new nodes

A node of the previous release reads a rule with one of the four kinds as `not_a_condition`: a problem, never a run. So a rule of the four kinds is of format 2 and is held like a *for each* while an older release runs. `internal/automation/testdata/previous-release.json` is not changed: the tests of the format read the four kinds in the source and the nine new fields (`first`, `compare`, `second`, `match_case`, `criteria`, `who`, `people`, `groups`, `language`) in the type. No migration is needed: the column of AU4 already holds the format. The upgrade guide says what to do after a step back, as it does for a *for each*.

### Load budget

| What | Statements |
|---|---|
| A comparison, a page condition and a person condition about an author, owner, last editor or actor | 0 beyond the page the run already read |
| A person condition with groups | 1, the groups of the people it can test, for a page |
| A query condition | one search for each page and query: begin, set the time limit, the query, commit; and once in a run the right to look at profiles |

- **Pinned** in `TestTheConditionsOfAU6StayWithinTheirQueryBudget` (`internal/app/rule_conditions_test.go`), on 12 pages: a *for each* with the first three kinds costs what one with a label condition costs, up to a fixed 100 statements to check the people and groups once; a group condition adds at most one statement a page; and a query adds 4 statements a page and a few once in the run, and the same query twice costs no more than once.
- **The ceiling of a run** is the one of AU4: at most 100 pages judged and 50 actions. A rule holds at most 3 query conditions, so a run does at most 300 searches, each one inside the search service's own slots and time limit, and none runs for a page the account cannot see.
- **The search statement** touches the one page: `search_documents` and `pages` by page id, `perm_visible_pages` for that id.

### Tests and mutation lines

- **Unit tests** (`internal/automation/compare_test.go`, `condition_kinds_test.go`, `format_test.go`; `internal/search/strict_test.go`):
  - numbers, days, case, empty values and patterns, including `TestAPatternIsLinearAndBounded`;
  - every problem of the four kinds;
  - the three answers, and `not` never turning an unjudged condition into a yes;
  - the families of a page condition;
  - the strict parse, with its places and a fuzz test;
  - the format of the four kinds, the nine new fields, and the previous release.
- **Integration tests** (`internal/app/rule_conditions_test.go`):
  - `TestAQueryConditionSeesOnlyWhatItsAccountSees`, and `Matches` for archived pages, authors and refused queries;
  - a test run by someone else reads as them;
  - the person and the groups;
  - an actor with no person;
  - a *for each* that passes an unjudged page over, once;
  - the hold while an older release runs;
  - the load budget.
- **Mutation lines** in `scripts/mutation-check.sh`, one for each rule that guards access, the format or a limit.

## Wave AU2: the rule's own screen (built 2026-12-13)

Built by wave AU2 for PLT-169 to PLT-171. The decisions, D87 to D97, are under Decisions. They were **decided on the product owner's behalf on 2026-12-13, and may be overruled**.

- **The tabs.** A saved rule at `/rules/{id}` has the tabs Rule, Runs (`/rules/{id}/runs`) and Settings (`/rules/{id}/settings`); a rule that is not saved yet has no tab row. The draft, its Undo history and the header strip belong to the screen, so moving between the tabs asks nothing and loses nothing; leaving the screen still asks. An address under a rule that names no tab is not found. With `rule_cards` off the form shows at every rule address, as before.
- **The Runs tab.** The run table of the Automation screen (AU3), fixed to this rule: no column for the rule, the filters for the status and the period, a line with how many runs show, and More for 50 more. Test this rule moved here from the header's More (D10), and the run log left the header's More, as the tab replaces it. An open row lists the steps by place with a count for each outcome, and Show each page opens the pages of a place, 50 at a time, each named as the viewer may see it or marked as a page they may not see.
- **The Settings tab.** Name, owner, where the rule acts, the account it acts as, and the incoming address of a rule with that trigger (PLT-171). The trigger's settings now hold the trigger only. Fields of later waves show once those waves have landed.
- **The routes** are in the table of routes, with the scope `content:read`. Only someone who manages the rule reads its runs. The tests are in `internal/app/rule_runs_test.go`, `internal/automation/ruleruns_test.go` and `web/e2e/rule-tabs.spec.ts`, and the mutation lines in `scripts/mutation-check.sh` are under "The Runs tab of a rule".

## Wave AU5: *for each* on the screen (built 2026-12-14)

Built by wave AU5 for PLT-138, and for PLT-137 in part. It changes the browser only: the server of AU4 judges every result through its check, so no route, migration or format changed. The decisions, D125 to D133, are under Decisions. They were **decided on the product owner's behalf on 2026-12-14, and may be overruled**.

- **The add menu** offers Condition, *For each* and Action where a step of that kind may stand. A *for each* step may stand where an action may, on the main line only; inside an arm the menu offers Condition and Action, and after a placeholder nothing, as before. The new card is a placeholder until a set is chosen.
- **The sets are the types** (PLT-146). The list in the panel for a *for each* step holds its five sets, in alphabetical order. The settings of a set have the fields its kind needs: months and with-parents for inactive pages; how the pages relate to the trigger's page; only overdue tasks; and for criteria, one row for each kind of the Content screen (at most eight rows, people from the people field, at most 20 for a row). What is missing is said beside its field, from the server's check.
- **The arm** is drawn as PLT-138 asks: an indented part off the main line, a rail along its start with a rounded corner, a tag in fixed-width capitals ("For each") and an add button at its head. Its conditions come first, then its steps. The arm does not rejoin; below its last step the main line goes on with its own add button. An empty arm says so beside its tag.
- **Dragging** puts a card into an arm or out of one. Most gaps allow one place; at the end of an arm, and in an empty arm, both the arm and the main line fit, and the pointer decides: over the arm's indent it joins the arm. The line that shows where the card lands is indented for an arm. A *for each* step is lifted with its arm and cannot go into an arm; Find pages cannot go into one (D30); both say why in words.
- **Move up and Move down** (and Alt with an arrow key) cross the border of an arm one place at a time, so dragging is never the only way (WCAG 2.5.7). The live region says that a step moved into or out of a *for each* step.
- **Remove, Copy and Undo** treat a *for each* step with its arm as one: removing takes both, Undo of the toast puts both back, and a copy has its own arm. A step of an arm is removed and copied alone. Undo puts nothing back into an arm whose *for each* step has gone since.
- **Problems** inside an arm show on the inner card. The values a step or a condition in an arm may use are those the check lists under its place (`step/2/step/0`, `step/2/conditions`), and the picker heads the page of each item "Each page of step 2".
- **What is not here.** PLT-137 stays partly: stage 7 of spec 091 (E1) has not landed, so a condition still cannot follow an action on the main line. PLT-138 is partly: an if / else block (PLT-070) is later and has no arm yet. PLT-071 stays partly (the set of the tasks themselves), PLT-073 stays partly (criteria in a Find pages lookup), and PLT-146 stays partly (if / else, the AI condition).
- **Tests.** `chain-model.test.ts`, `chain-moves.test.ts`, `chain-types.test.ts` and `sentences.test.ts` hold the logic; `web/e2e/rule-for-each.spec.ts` the screen; the mutation lines are under "Spec 121, wave AU5: the arm of a For each step on the screen" in `scripts/mutation-check.sh`.
## Values (wave AU7)

Built by wave AU7 for PLT-075 and PLT-076. The decisions of the wave, D48 to D68, are under Decisions. They were **decided on the product owner's behalf on 2026-12-07, and may be overruled**.

**What a value is.** A value is a placeholder, `{kind.property}`: letters, digits and underscores, with at least one dot, so a word in braces without a dot, and a webhook body that is JSON, are the person's own text. The text is filled in by one pass, so a value that holds braces is never filled in a second time (spec 015 D13). The kinds are the rule, the person who started it, the space, the page (a blog post is a page of kind post), the comment, the task, the attachment, the label and a person; each has the properties listed in `docs/guide/space-settings.md` and in `values.go`, which is the one place that says what exists (D5 of spec 091: the screen keeps no list).

**Which a step may use.** The trigger decides what a run is about (`triggerSubjects`), and a test fails for a trigger that does not say it. A step may use a value when its run is about the thing the value needs. A Find pages step before a step gives it the names `found.*`, and the names `page.*` go on meaning the page each step acts on, as they did before values had a catalogue. The check answers, for each step that takes words and for the conditions, the values they are offered (`values`, by the place, `step/0` or `conditions`), so the picker lists exactly what the server will accept (D67, D68).

**Two refusals, kept apart.** A placeholder that does not exist (`unknown_value`), or that exists but that nothing gives at that step (`value_not_given`), is a problem of the check, placed beside the field it is in (`field`, `value`), so the rule cannot be switched on and a rule saved off shows it. A value that exists, and that the account of the rule may not see, is never filled in: the step is skipped with the note `value_not_available`, which holds no words of the thing. A rule that was on before values were judged, with a placeholder that does not exist, stops with `rule_has_problems` at its next run rather than send the placeholder as it was typed.

**As the account sees it.** Every thing is read through the module that owns it, as the caller of the run (spec 092 D4): the page as `Pages.Get`, a comment as `comments.ForRule` (a thread for editors stays hidden from an account that may not edit, and a removed comment is not found), a task as `tasks.ForRule` (through `perm_visible_pages`), a file as `attachments.ForRule` (the content is never read), a space as `spaces.ForRule`. The name and profile of a person, the starter included, are given only to an account that may see that person by the rule of the directory of people (`Permissions.CheckPerson`, which `people.Get` answers by too): the permission to view profiles, or a space in common. The event carries ids only, in the context of the run; the words are read when a step needs them, and only for the values it writes.


**Old and new nodes side by side.** There is no migration. The context of a run gains five optional keys, which an older node ignores, and the check gains `values` and the problems `field` and `value`, which an older screen ignores. A run made by a new node and run by an older one fills in the page's values as before and leaves the others as typed; this lasts only during a rolling upgrade.

**Load budget.** The check does no query for values: they are computed from the definition. `GET /api/v1/rule-values` does none. At run time a step that writes no value reads nothing, which is cheaper than before, when every step with a page read it. A step reads each thing it writes a value of once: a page one (`Pages.Get`, as before), a space two, a comment two (three with its address), a task one, a file two, a person one for the permission and one for the person. The values of a step are bounded by the 12 properties of one kind at most, so a step costs at most about 10 statements, and a run of 50 steps at most 500, in the worst case where every step writes every kind, which no trigger allows.

## Outgoing calls (wave AU10)

Built by wave AU10 for PLT-145, PLT-182 and PLT-184. The decisions of the wave, D98 to D110, are under Decisions. They were **decided on the product owner's behalf on 2026-12-13, and may be overruled**, and the numbers may change when the wave lands.

**The own origin.** `outward.Service` knows the host of the instance's public address (`Options.PublicURL`, taken from the configuration) in its canonical form: lower case, without the dot at the end, an address of a mapped kind unmapped, a name with other letters than ASCII turned into its ASCII form. `parseTarget` refuses an address with that host, and it is the one place `Target`, `Post` and `Refusals` all go through, so the check of a rule, the switch-on and the call hold the same rule. Only the host is compared, not the scheme or the port: another port of the same host is the same installation. A service that does not know its own host, or an address whose host cannot be put in the canonical form, refuses every address (D98, D99). The machine itself, `localhost` and the loopback and unspecified addresses, is refused for the calls of rules too, whatever the private setting says (D110).

**The signature.** A rule's secret is `whsec_` and 32 random bytes in base64, made at the rule's first call and sealed by the key ring with the rule's id as its context (`automation_secrets`, table owned by `internal/automation`). `callOut` reads the secrets that still sign (the new one and, for a day after a replacement, the old one), signs the body with `webhooks.Sign` and sends `webhook-id`, `webhook-timestamp` and `webhook-signature` (the signatures of the secrets that sign, separated by a space). A call is never sent unsigned: when the secret cannot be read, the step fails. The id is `msg_` and a name-based UUID of the run and the step key, so a run tried again sends the same id (D100 to D102).

**Replacing the secret.** `POST /rules/{id}/secret`, session-only, asks when an assistant calls it, scope `spaces:manage`, for the holder of the rule alone. It answers the new secret once. The old secret signs beside the new one for 24 hours, then a daily task forgets it. A take-over of the rule ends the secret (D103, D104). The audit entry is `rule.secret_replaced`, with no details.

**What never leaves.** The error of the outward client holds the address, which can be a secret in itself, so it is never kept: a refusal becomes `call_refused`, any other failure `call_failed`, and the end of the run's context stays the context's own. The answer of the other server is used for its status only (D105).

**The group "Webhooks".** The client groups entries by a `source`: the trigger `incoming` and the actions `webhook` and `chat` go into the group "Webhooks" of the lists of the panel. AU9 adds its own entry to the group. There is no Go interface for it (D18) (D106).

**Through the API and MCP.** Every route of automation is tested to have a scope, to be reachable by a token or MCP, or to be session-only only where it asks, and to be in the API description. The one route that is neither is `POST /admin/rules/check`, which is read-only by design and session-only like everything under `/admin/` (D107).

**Load budget.** One read of the sealed secret per call (one statement; one more only for the very first call of a rule, which makes the secret), and one open of the key ring. The daily task is one statement.

**Old and new nodes side by side.** The migration only adds a table. An older node sends the calls of a rule unsigned and does not know the secret, until the upgrade is done (spec 034's reseal covers the new columns on the new node).

## Details and triggers (wave AU11)

Built by wave AU11 for PLT-059, PLT-060, PLT-079, PLT-080, PLT-082, PLT-083, PLT-084, PLT-086, PLT-088 and PLT-144. The decisions of the wave, D111 to D140, are under Decisions. They were **decided on the product owner's behalf on 2026-12-14, and may be overruled**, and the numbers may change when other waves land their own.

**The details.** A rule has a description (at most 1,000 characters), labels (at most 20, each cleaned the way `labels.Clean` writes one, once each, sorted), who may change it (`owner` or `managers`) and what a failed run tells its owner (`first`, `every` or `never`). The fields are in the Settings tab of the saved rule and in the details card of a new one, they are fields of `Input` and of `Rule` in the API (`description`, `labels`, `who_may_change`, `failure_notice`, `from_template`, `you_may_change`), and the migration `0105_rule_details.sql` only adds columns. A request that does not name a field keeps it, so an older client never wipes a description.

**Who may change a rule (PLT-082, D24).** `Service.Update` sends a request to one of four ways: the holder's `change`, the `take_over` of PLT-083 (`takeOver`), a change by someone who manages automation where the holder chose `managers` (`changeAsManager`), and otherwise `switchOff`, the change that only switches a rule off. `changeAsManager` always writes the rule off, never touches the account or the holder's own choices (who may change, the failure notice), refuses to switch a rule on, keeps a pause, marks the rule with `changed_by_other_at`, and tells the holder and the account. A request that changes nothing writes nothing. While the mark is set, the holder switches the rule on only with a confirmation that names the `definition_hash` of all its steps (D134); the confirmed switch-on clears the mark.

**Take-over with a reason (PLT-083).** `take_over_reason` is required with `take_over`, trimmed, 1 to 500 characters (`cleanReason`). It is kept in the audit entry `rule.taken_over` and nowhere else: not in the outbox event, not in the notices. The rule starts off, as spec 092 D3 decided, and the new holder starts from the defaults of the two choices that are the holder's: who may change it is `owner` and the failure notice is `first`, unless the request names them (D135). The reason is one line of plain text, as the reason of an assistant is (D137).

**Audit.** `rule.changed` holds the names of the fields that changed (`name`, `definition`, `description`, `labels`, `enabled` and so on), never their text, and `by_other_than_holder` when a manager made the change. `rule.labels_changed` holds the labels and what was `added` and `removed`; it is also written when a rule is made with labels.

**Failure notices (PLT-080).** `never` tells nothing. `every` tells at most once an hour, kept by a conditional update, so two nodes tell once. `first` tells when the failed run is the first after a run that went well (done or failed, the earlier one counts). Only the notice that a run failed is governed; the notices of a pause, a stop, a take-over and a change by someone else are always told. Only `every` is held to once an hour; the first failure after a run that went well is told at once (D138). A notice of a rule of the instance, or of a space without a home page, hangs on no page and points at the rule (D136).

**The daily notice of D66.** The periodic task `tell-owners-of-skipped-values` runs every hour. A rule qualifies when it had a run that finished in the last 24 hours and every such run skipped a step for `value_not_available`. The owner is told once, kept by a conditional update of `skip_told_at`, at most 500 rules a pass; `never` silences it. The notice says only that a step was skipped, never what the value was.

**New triggers (PLT-059, PLT-060).** `database.created`, `folder.created`, `task.changed`, `task.reopened`, `attachment.added_page`, `attachment.added_post`, `attachment.removed_page` and `attachment.removed_post`. A rule that uses one is format 2, so an older node, which would not know it, runs nothing (spec 121 D21). The older `attachment.added`, `attachment.removed` and `task.ticked` stay valid and are not offered. A task trigger is chosen as one entry, "A task", with the choice ticked, reopened or either.

**Labels in the list (PLT-084).** The list of rules filters by a label with an exact match, and the labels column shows them.

**Templates (PLT-086, PLT-088, PLT-144).** Six templates join the library: `newOwner`, `archiveInactive`, `replaceLabel`, `ownerOnMove`, `restrictOnMove` and `labelByPeople`. Each says in one line which steps wait for a choice. `newOwner` uses the *for each* card, and so it needs the card of wave AU5 on the canvas to be edited as cards. A rule started from a template carries `from_template`, and the details show the mark "From a template" for as long as it is set.

**Load budget.** The columns are read with the row, so a rule costs no more statements than before. The label filter is one array test on the row. The daily notice is one query over the runs of the last 24 hours and at most 500 conditional updates an hour. The attachment trigger reads one page's kind for each attachment event.

**Old and new nodes side by side.** The migration is expand only. An older node does not read the new columns, ignores them on write, and runs no rule with a format 2 trigger.

## Sweeps (wave AU13)

Built by wave AU13 for PLT-172 to PLT-174. The decisions of the wave, D149 to D169, are under Decisions. They were **decided on the product owner's behalf on 2026-12-15, and may be overruled**, except D166, the ruling of the coordinator of the waves on the measurement.

**The scope.** A *for each* step whose set has the kind `scope` is a sweep (D150). `of` says what it goes through: `space` (the rule's space, or the chosen spaces of an instance rule), `below` with `page_id`, `criteria` with the rows of PLT-073, or `query` with `query` and `language` (`search`, the syntax of PLT-069). A rule holds at most one sweep (D151) and no Find pages beside it (D152). A page step inside a sweep is dangerous, so a rule with one is switched on only after the holder's own dry run over the scope (D161).

**Running.** A run of a rule with a sweep keeps its state in `automation_runs.sweep`: the phase (`before`, `sweep`, `after`), the job that owns it, the place (the last page id), the page it began after, whether it went round, and the counts. The steps before the sweep run in the first job; each batch is a job of the kind `automation.sweep`, registered as long; the steps after it run in the job that finds the end. Every write of the state checks that the job still owns it, so a late copy of a batch, or a job that never owned it, does nothing. Each step done on a page stores its line at once (D162), so a batch that starts again after a crash passes over what it already did. The rule's `sweep_after` keeps where the last run stopped; the next run starts there and goes round to the first page.

**What is pushed into the listing** (D153). Only the leaves of `all` groups, at any depth of `all` groups, of these kinds: in a space and by an author as written, below a page and a member of a group as the condition reads them, a label in lower case, and older than. Everything else, title and status among them, is judged on the page as the account sees it. When every condition is pushed, no page is loaded to judge them. The search that lists a `query` scope takes no filter, so there every condition is judged on each page.

**Limits.** 100 pages a batch, 10,000 pages and 1,000 actions a run, 20 pages in a row on which a step failed (D3). The actions are counted before a page: a page whose steps would take the run past 1,000 is not started. A run that reaches the pages or the actions ends as `stopped_at_limit`; one that reaches the failures ends as failed; one whose rule was switched off, paused, taken over or changed ends as `stopped`, with `rule_off` or `rule_changed` (D158). One sweep per rule: a run whose rule still has one is skipped with `sweep_running`, decided under a lock of the rule's row. Two batches at once on the instance: the jobs group `automation.sweep` is counted under a transaction advisory lock, and a node passes a full group to take other jobs (D156, D157).

**Resume.** The periodic task `resume-sweeps` runs every minute. A sweep whose job is no longer queued or running (a worker that crashed leaves it failed once the jobs queue finds it stale) is given a new job that goes on from the place stored, at most three times in a row without a part handed on; then it ends as failed with `sweep_stopped_working` (D160). The new job changes only the owner and the counts of the state, so a line the stopped job stored meanwhile stays. A step stored as failed stays failed when its page is gone through again, so the steps after it stay off the page, and a page counts as looked at once it is done. A batch that finds the machine busy, or whose worker shuts down, goes back to the queue as the same job, and rests longer each time, up to five minutes (D168). A run started again after it was handed on queues nothing more. A sweep whose state cannot be read is reported and passed over; the others go on. A query the account may not run, or one that cannot be understood, ends the sweep as failed with `author_not_allowed` or `query_not_understood` (D163).

**The dry run over the scope.** `POST /rules/{id}/test` with `{"scope": true}` answers 202 with `{"job_id"}`; `GET /jobs/{id}` gives the result, a test result with `scope` (`looked_at`, `stopped`) and, per step, how many pages it would act on, with the first 20 named as the tester may see them. It runs as one job of the kind `automation.sweep_test`, in the same group of two. Asking again while the person's dry run of the rule as it is now waits or goes on answers with that job; one person may ask for 20 an hour, and the 21st answers 429 `too_many_scope_tests` (D167). A dry run that stopped at a limit warns `scope_cut_off`, and the switch-on dialog says the pages after it were not tried (D169). A condition that cannot be judged is noted once in the log of a run (D149). A test of one page of a rule with a sweep answers `test_the_scope` (D159).

**The fix in one step (PLT-174).** Where the screen says a rule's conditions or page steps need a page that its trigger does not give, a button "Do this for every page of the space" moves the conditions and every step that needs a page into a new *for each* step over the space, where the first of those steps stood. It is not offered beside a Find pages or a *for each* step (D164), and it can be undone.

**The screen.** The *for each* card offers "Pages of a scope" with its four choices; the Test tab and the switch-on dialog run the dry run over the scope and show how many pages were looked at; the run table shows a Pages column and the statuses "Stopped at a limit" and "Stopped".

**Load budget.** Listing a batch is one statement. A condition that is not pushed costs the page as the account sees it, 3 statements. Each step done on a page stores one line, 1 statement besides the module method; storing the place and the next job is 1 transaction a batch. The ceiling of a run stays at about 40,000 statements, plus 1,000 for the lines. The instance runs at most two batches at once. The numbers measured on the stress-test dump are in `docs/operations/limits.md`, under "Sweeps (AU13)".

**Old and new nodes side by side.** The migrations only add two columns and an index built concurrently. A node of the previous release reads a scope as an unknown set, finds a problem and runs nothing, and never claims a batch, because it claims only the kinds it registers.

## Signed incoming calls (wave AU9)

Built by wave AU9 for PLT-179, PLT-180 and PLT-181. The decisions of the wave, D170 to D188, are under Decisions. They were **decided on the product owner's behalf on 2026-12-15, and may be overruled**, and the numbers may change when other waves land their own.

**The study.** Read on `main` at `4f1a6d30`: `Incoming` and `NewHook` (`match.go`, `service.go`), the table `automation_hooks` (migration 0018: one row per rule, the hash of the token), `webhooks.Sign`, the outgoing secret of AU10 (`outgoing.go`, D100 to D110), the values of AU7 (`values.go`, `values_load.go`), the format table (`format.go`), the limits of spec 110 (`limiter.go`, `login_limits.go`, `login_failures`), `loggedPath`, the reseal of key rotation, and the Settings tab of AU2 (`rule-acting.tsx`, `HookAddress`). What it found:

- The unsigned address is one row per rule; making a new one replaces the hash. The body is never read, and the route counts nothing, so a flood on it costs a query each.
- `webhooks.Sign` is the one signer; nothing verifies yet.
- The limits of requests count in memory per node (spec 110 D3), failed logins also in PostgreSQL by keyed fingerprints (D4, D5). The counts here must hold on every node, so they follow D4.
- A value that `byName` does not know falls through as a value of the rule at run time, so the values of a body need the check, the lists, the catalogue lookup and the reader changed together.
- `loggedPath` already writes every path under `/hooks/` as `/hooks/{token}`.

**The address.** A signed address is the row of `automation_hooks` of its rule, with an id that is not secret and a secret sealed by the key ring for that id (`HookSecretContext`), so a sealed secret copied to another address does not open (D186). The address is `/hooks/in/<id>`. Making one ends the unsigned token of the rule in the same row, so a rule has one address. The holder alone makes it, through `POST /rules/{id}/hook` with `{"signed": true}`, session-only like every route that shows a secret (D19): the answer holds the address and the secret, this once. The same request on a rule with a signed address makes a new secret and keeps the address; the replaced secret verifies beside it for 24 hours. `{"signed": true, "new_address": true}` makes a new address and a new secret and ends the old address at once, for an address that is flooded (D171). A request without `signed` makes an unsigned address as before, so an older screen keeps working (D170). Making a signed address waits while a node of an older release runs (D182). A take-over ends the address, as it ended the token (D183).

**Receiving a call.** `POST /hooks/in/{address}`, public: its only permission is the signature. The checks run cheapest first, and the answer of every refusal is the same `401` with the same body, so a caller learns nothing about which check failed; the three counts answer `429` with `Retry-After: 60` (D172):

1. The network address: 300 calls a minute to every `/hooks/` route together, the unsigned one included, counted in memory on the node first and then in PostgreSQL by a keyed fingerprint (`automation_hook_callers`), so every node counts the same and no address is stored (D173).
2. The body, read through a reader limited to 64 KiB; one byte more is a refusal.
3. and 4. The address is an id as `uuid` writes it, and this node has taken at most 120 calls for it this minute, in memory (D190). Then the address exists, its rule is on, and the call is counted as received, in one statement: 120 a minute for the address on every node together, signed or not.
5. The `webhook-timestamp` is a whole number of seconds written as `webhooks.Sign` writes it, within 5 minutes of now.
6. `webhooks.Verify`: the inverse of `webhooks.Sign`, HMAC-SHA256 of `id.timestamp.body` on the raw bytes, computed once for each secret that verifies and compared with `hmac.Equal` against at most 8 `v1,` signatures of the header. The `webhook-id` is 1 to 256 printable characters (D181).
7. The body is JSON (D172).
8. In the transaction that starts the run: the rule is taken and read as it is now, and must still be on and started by a call (D189, D191); the call is counted as accepted at its address, which must still be the rule's (60 a minute; past it, the transaction is rolled back and nothing is kept); the id is new for the address (`automation_hook_seen`, D179); and the run starts with the event id that the address and the `webhook-id` name (D180), so `UNIQUE (rule_id, event_id)` is a second guard.

A rule that is paused at its runs per hour answers `202` after these checks, keeps the id, and starts nothing (D178). A refused call starts no run, pauses nothing and writes no audit event.

**Values from the body (PLT-181).** The holder lists the fields in the trigger: `"fields": [{"name": "title", "path": "/issue/title"}]`, at most 20, each name 1 to 40 small letters, digits and underscores, once each, each path a JSON Pointer (RFC 6901) of at most 200 characters that starts with `/`. Only the trigger `incoming` takes them, and a rule that has them is format 2, because the previous release would drop them when it saves the rule (D175). Each becomes `{hook.<name>}` for the text fields of later steps: a title, a comment, a message, a label, a status, a body. The fields that choose a page, a space, a person, a group, a template or an address take no placeholder at all (`valueFields` lists only texts), so a body never chooses what a step acts on. A text stays as it is, a number keeps the digits it was sent with, `true` and `false` become those words, and anything else, a missing field included, is empty; each is trimmed and cut at 1,000 characters (D176). The values travel in the context of the run while it runs, and are removed from it when the run ends (D174); the run keeps only that it came by a call and the call's id. A run started by an unsigned address, and a test, have no body, so the values are empty. Conditions do not judge values of a body (D177).

**What the Settings tab shows.** For the holder of a rule with the trigger `incoming`: whether its address is signed, the address, the number of calls refused in this hour (the calls received less the calls accepted, so a refusal costs no write of its own, D184), and the buttons Make a new secret and Make a new address. An unsigned address shows the notice "Unsigned address", what the difference is, and Make a signed address. The secret and the address show once in a dialog, with the three headers a sender must send. The fields of the body are in the trigger's settings on the Rule tab, with their problems beside them.

**Audit.** `rule.hook_made` (a signed address made, with `address`), `rule.hook_secret_replaced` (with `address`), `rule.hook_unsigned_ended` (with the `address` that replaced it), in the transaction of the change; never the secret. The unsigned route keeps `rule.hook_changed`.

**Load budget (measured, `TestACallStaysWithinItsQueryBudget`).** An accepted call costs 16 statements, three more than a call of the unsigned address on a rule of the same steps (13) (D187): the network count, the address with its count, and the transaction of the lock and the read of the rule, the accepted count, the seen id and the run, which is the `start` of every run (the switch of the space, the runs per hour, the run and its job). A call refused at the signature costs 3; one refused by the network count in PostgreSQL costs 1, and one refused by a count of the node, in memory, none (D190). A node therefore lets at most 3,000 calls a minute on the `/hooks/` routes reach the database, and at most 120 a minute for one address, whatever the flood; a call that passes costs the 1 to 3 statements of its refusal, or 16 when it is accepted. Neither grows with the rules, the calls or the ids kept, because every statement reads one row by its key. The periodic task `forget-incoming-calls` runs every 10 minutes: three deletes or updates.

**Old and new nodes side by side.** The migration only adds columns and tables, and lets the token of `automation_hooks` be empty. An older node does not know `/hooks/in/` and answers `404`, which a sender following Standard Webhooks tries again; it never sees a signed row, because making one waits for it. A run of a rule with fields started by a new node and run by an older one leaves the values out, which only happens if the rule was saved while no older node ran.

**Tests.** `internal/app/rule_incoming_test.go` (the threat model's names), `internal/webhooks/verify_test.go`, `internal/automation/incoming_test.go`, `web/src/views/rule-chain/hook-fields.test.ts` and the Settings tab in `web/e2e/rule-tabs.spec.ts`, with the design pictures `rule-hook-secret` and `rule-settings-incoming-signed`; the guide for senders is `docs/guide/incoming-webhooks.md`; the mutation lines are under "Spec 121, wave AU9" in `scripts/mutation-check.sh`.
## Waves

Sizes as blueprint 08, 5.3: S about 3 to 4 hours, M about 6, L about 9. Each wave starts by checking its lines against the code, writes its tests first, and ends with `make check` green and its pictures seen by the product owner. **Sonnet** builds every wave unless it says Opus. Where an Opus review is asked, it covers the named functions and their tests and mutation lines only, not the whole wave.

| Wave | What | Lines | Size | Depends on | Model |
|---|---|---|---|---|---|
| **AU1** | Editing the chain: remove from the card and the placeholder, drag, wheel and pinch zoom with Fit, Undo and Redo | PLT-085, PLT-165 to PLT-168 | M | none | Sonnet. No Opus review: the browser only, no route, permission or format changes; the moves stay in the pure, tested `chain-model.ts` |
| **AU2** | The rule's own screen: tabs Rule, Runs and Settings; the run table; the Runs routes | PLT-169 to PLT-171 | M | AU1 (same screen) | Sonnet. Opus review of `automation.Service.Runs`, `Run` and `RunPages`: a page is named only through `titleFor` as the viewer may see it, only a manager of the rule reads its runs, paging cannot reach another rule's runs; their tests and mutation lines |
| **AU3** | The Automation screen: tabs Rules, Run log, Templates, Usage | PLT-105 to PLT-116, PLT-118 to PLT-128 | L | none; the first of AU2 and AU3 to build builds the shared run table | Sonnet. Opus review of the query behind `GET /spaces/{id}/runs` and `GET /admin/runs`: runs of a rule the viewer may not manage stay out, and the space's list of instance rules stays read-only (PLT-116) |
| **AU4** | *For each* and its sets: the step that holds steps, the ready-made sets of PLT-071, criteria, what a trigger gives, and the format machinery | PLT-071 to PLT-073, PLT-077 | L | none | **Opus, the whole wave**: a new step that holds steps changes the rule format during a rolling upgrade (a migration, the hold for the older release), and every item of a set needs the account's permission. None of that can be bounded to one function |
| **AU13** | Sweeps over a scope: batches across jobs, resume, limits, one sweep per rule and two per instance, the dry run over a scope, the one-step fix, the measurement on the PF dump | PLT-172 to PLT-174 | L | AU4, AU5 | **Opus, the whole wave**: batches run across jobs and must resume after a crash without doing anything twice, under limits shared by every node, and the load budget must be proven. The button of PLT-174 is a small part of the wave |
| **AU5** | *For each* on the screen: the arm, the kind in the add menu, dragging into and out of an arm | PLT-137, PLT-138 | M | AU1, AU4 | Sonnet. No Opus review: the server judges every result through the check of AU4 |
| **AU6** | Conditions: compare values, page criteria, person, query in the search syntax, the condition list | PLT-026, PLT-064 to PLT-069, PLT-146 | L | none; the first of AU4 and AU6 to build builds the format machinery (D21) | Sonnet. Opus review of `queryHolds` and the strict parse (the search runs as the account, never as the system, and cannot fall back to plain words), and of `compilePattern` (RE2, the length after filling in) |
| **AU7** | Values: the picker with its search and filter, the values of every kind | PLT-075, PLT-076 | M | none | Sonnet. Opus review of `values`: a value of something the account may not see is never filled in, and a placeholder that does not exist is a problem |
| **AU8** | Actions: the five new ones, safe and dangerous, the dry run and confirmation before switching on | PLT-027, PLT-176 to PLT-178 | L | none; page steps in a sweep count as dangerous once AU13 has landed | Sonnet. Opus review of `dangerous`, `mayEnable` with `dry_run_hash`, and the pending action for an assistant: only the holder's own fresh dry run counts, and a changed definition asks again; plus the expand migration (two columns) |
| **AU9** | Signed incoming webhooks: addresses, secrets, replay, limits, body values | PLT-179 to PLT-181 | L | AU2 (the Settings tab), AU7 (values) | **Opus, the whole wave**: a public route, signature checking, a replay store shared by every node, secrets sealed by the keyring, and a change of the premise of spec 093 |
| **AU10** | Signed outgoing calls, the own-origin refusal, the "Webhooks" group, the API and MCP pass over all of automation | PLT-145, PLT-182, PLT-184 | M | none; the incoming webhook joins the "Webhooks" group when AU9 lands | Sonnet. Opus review of `callOut` and `outward.Target` (the own origin refused at check and at call), the sealing and replacement of the outgoing secret, and the absence of secrets and bodies in logs, errors and audit details |
| **AU11** | The rule's details: description, owner, failure notices, who may change, take-over with a reason, labels, more templates, the template mark, new triggers | PLT-059, PLT-060, PLT-079, PLT-080, PLT-082 to PLT-084, PLT-086, PLT-088, PLT-144 | L | none; its fields go to the Settings tab if AU2 has landed, else to the details card of the summary (PLT-144) | Sonnet. Opus review of the choice of PLT-082 in `Service.Update` (a non-holder's change to a rule that is on switches it off, and only the holder switches it on again, so the holder's rights never run steps the holder did not choose; the account stays the holder's unless taken over) and of the take-over's reason and audit (PLT-083), plus the expand migration |
| **AU12** | A rule button in the text | PLT-062, PLT-063 | M | SG5 | **Opus, the whole wave**, as before: it adds a kind of block to the document format, and shows a button only to people who may run the rule |

13 waves, 72 lines, about 99 hours of building: AU1, AU2, AU5, AU7, AU10 and AU12 are M (36 hours), AU3, AU4, AU6, AU8, AU9, AU11 and AU13 are L (63 hours). AU13 keeps its number so the others need not move; it follows AU5. They replace AU1 (23 lines, L), AU2 (20, L) and AU3 (9, M) of the roadmap, about 24 hours: every line of those three is still here, and 20 lines are added.

**No planned line waits longer than before.** The former AU1 (now AU3) could start at once and still can: the run table it shares with AU2 is built by whichever comes first. The former AU2's lines waited for the former AU1; each of their new waves (AU4, AU6, AU7, AU8, AU10, AU11) can start at once, and AU5 waits only for AU1 and AU4. The former AU3's lines waited for the former AU2 and SG5; AU11 can start at once and AU12 waits only for SG5. Stage 7 of spec 091 waits for nothing new: the format machinery is built by whichever of AU4, AU6 and stage 7 comes first.

Order: AU1, AU3, AU4, AU6, AU7, AU8, AU10 and AU11 can all start at once, as builders become free. AU2 follows AU1, AU5 follows AU1 and AU4, AU13 follows AU5, and AU9 follows AU2 and AU7. A builder on Sonnet takes the Sonnet waves; Opus takes AU4, AU13, AU9 and AU12, and the named reviews. Whichever wave builds the format machinery (D21) builds that part under Opus, or has it reviewed by Opus whole. AU12 waits for SG5, as AU3 of the roadmap did.

## Decisions

Points 1, 2, 3, 6 and 7 of the feedback settle what is asked: deleting cards, dragging, zooming with the wheel, one rule over a space, the run log as a tab of the rule's screen, and webhooks in and out. They overrule spec 091 D9 (the run log in a dialog), D10 (settings in the trigger) and D11 (no dragging), and the "no handle" of PLT-135 only in that dragging needs none. These are the product owner's decisions, recorded in ADR-058. The rest was **decided on the product owner's behalf on 2026-12-06, and may be overruled.**

- **D1. Point 3 is a gap in the design, and *for each page* closes it.** The runner does what spec 092 D5 decided. A schedule does not start to "give" pages. Pages come from a *for each page* step whose set is a scope (PLT-172). One idea serves every trigger, nests, and was already planned (PLT-071). Conditions at the top under a trigger without a page stay a problem, and the screen offers the fix in one step (PLT-174).
- **D2. Find pages stays as it is,** offered and working, with its limits of 100 pages and 50 actions, because rules use it today. Its warning advice now names *for each page* as well. Nothing converts a stored rule.
- **D3. A sweep's numbers:** batches of 100, 10,000 pages and 1,000 actions per run, one sweep per rule, two per instance, 20 failures in a row end a run. They keep one run within about 40,000 statements spread over its batches at worst, and about 10,000 when every condition is pushed into the listing query. These are estimates, not measurements: AU13 must prove them on the PF dump before they ship, and lower them, or pause between batches, if they do not hold.
- **D4. The order of a sweep is the page id,** so a page renamed or changed during a sweep is neither skipped nor met twice, and a stopped run resumes by one number.
- **D5. The plain wheel zooms over the canvas,** as point 2 asks, and a pinch too. The page outside the canvas scrolls as always, and the canvas moves by its scroll bars, by dragging its empty part and by keys. Holding Ctrl is not needed. (Q4 asks whether Ctrl should be needed after all.)
- **D6. Dragging is our own code on pointer events,** about the size of the sidebar's drag, with no new dependency. It works for a mouse, a pen and a finger, which native HTML drag does not do on touch screens.
- **D7. No button on the face of a card.** Delete, a context menu and Remove on a placeholder's list make removing reachable without breaking PLT-135. (Q3 asks whether a visible remove button is wanted after all.)
- **D8. Undo keeps 100 states of the draft, in the browser only,** and the toast's Undo uses it. Typing in one field is one change.
- **D9. The tabs are Rule, Runs and Settings,** and the draft belongs to the screen, so moving between tabs loses nothing and asks nothing.
- **D10. Test this rule moves to the Runs tab's More,** and the header's More keeps turn off, copy, export and delete.
- **D11. The query condition ships in the search syntax before DQL,** stored with `"language": "search"`, parsed strictly, judged as the account. PLT-069 goes from later to new, and PLT-175 (later) says how DQL joins.
- **D12. Dangerous steps need the holder's own dry run of the same definition in the last 24 hours and a confirmation,** enforced by the server. Rules already on keep running after the upgrade; the guard asks only when one is next switched on.
- **D13. Incoming calls are signed by Standard Webhooks.** Addresses handed out before stay valid and unsigned, take no body values, and can be replaced by their holder. A 5-minute tolerance and ids remembered for 15 minutes (D179).
- **D14. Body values fill words, never targets.** Up to 20 fields of 1,000 characters each. A body is never stored.
- **D15. 64 KiB, 300 calls a minute per network address, 120 received and 60 accepted a minute per address,** counted in PostgreSQL. The received count comes before the signature, because the address id is not a secret. A refused call never pauses the rule.
- **D16. Outgoing calls are signed and not retried by the step;** event webhooks (PLT-038) remain the way to deliver with retries.
- **D17. A rule never calls its own instance** through an outgoing step, so no loop runs through the outside.
- **D18. No connector interface in code until a second connector exists.** The lists group by source now, and the generic webhooks are the first group.
- **D19. Making a secret stays session-only,** like the incoming address and the rotation of event webhook secrets today. Everything else is open to tokens and MCP.
- **D20. All AU waves, AU1 to AU13, come before 1.0.** Decided by the product owner on 2026-12-07, answering Q1 and Q2; it replaces the first wording of D20, which kept them after 1.0 until those answers. AU12 still waits for SG5. The part still starts experimental and off on a new installation (ADR-043); that is not changed by this decision. Where the waves sit in the order of 5.7 of the roadmap was decided on the product owner's behalf.
- **D21. The format machinery is built once,** by whichever of AU4, AU6 and stage 7 of spec 091 comes first, under Opus: the format column, the hold while an older release runs, and the frozen previous release in `testdata`, as spec 091 planned for stage 7. The others use it.
- **D22. Stage 7 of spec 091 (E1) keeps its plan and its place,** and shares the format machinery of D21. PLT-137 turns built only when AU5 and E1 have both landed.
- **D23. Nothing changes in who a rule runs as.** The holder rules of specs 092 and 093 stay. A sweep, a dry run and a query all read as the account (or as the caller for a test by someone else, spec 092 D4).
- **D24. When PLT-082 lets others change a rule, a change by a non-holder switches a rule that is on off,** and only the holder switches it on again (AU11). So the holder's rights never run steps that the holder did not choose, which is what spec 092 closed.

Wave AU4 added these, **decided on the product owner's behalf on 2026-12-07, and may be overruled:**

- **D25. *For each* is a new action type, `for_each`, with `set`, `when` and `steps`.**
  - Only that type reads the three fields, so the previous release sees an unknown type and runs nothing (spec 091, rule 1).
  - `when` is the shape stage 7 planned for its `check` step, so one condition step and the arm share it.
- **D26. Every set lists pages the account may see, through `perm_listed_pages`.**
  - The sets look in the rule's space, or in an instance rule's chosen spaces, within a token's limits.
  - They hold published pages of the tree kinds, the oldest change first, at most 100.
  - Archived pages are left out, as on the Content screen.
- **D27. Related items are pages:** the children, every page below, the pages it links to, and the pages that link to it.
  - Comments, files, tasks and watchers wait until a step acts on them. No step does yet, so a round over them would do nothing.
  - A related set needs a trigger that gives a page. It stays in the rule's space, or in an instance rule's chosen spaces.
- **D28. The ready-made set of tasks is `pages_with_tasks`:** the pages that hold an open task, optionally only one past its date.
  - A round over the tasks themselves needs a task's text and person as values and as a recipient, which are PLT-076 (AU7).
  - That set will be a new kind then, never a new meaning of this one. So PLT-071 stays partly until AU7.
- **D29. Criteria are the filters of SPC-061, as rows that must all match.**
  - The rows: authors, owners, owner disabled, status, label, not active for some months, changed between, created between.
  - One row per kind, as each filter of the Content screen has one field, so a set is always one query; at most 20 people a row.
  - They are a set of *for each* only. Find pages keeps its three fields (D2): a new field on `find_pages` would be dropped by the previous release, which would then find every page. So PLT-073 stays partly: criteria in a Find pages lookup would need a new type, which is not planned yet.
- **D30. A *for each* holds no *for each* and no Find pages, in this release.**
  - A *for each* inside a *for each* turns a run's 100 items into 10,000, beyond the load budget of a run.
  - A later release may allow it: this release would then see the inner step as a problem and run nothing, so allowing it later is safe.
  - Every step, inside an arm or not, counts toward the 50 steps of a rule.
- **D31. A refusal on one item skips that item; any other failure fails the run.**
  - A step that the account may not do on one item, or a page it no longer sees, is recorded as skipped. The run goes on with the next item, so one page among 100 does not stop the other 99.
  - Any other failure fails the run, as a step outside an arm does.
  - A step outside an arm keeps today's behaviour.
- **D32. What a trigger gives is answered by the server (`gives`), and its English advice names *For each*.**
  - The screen's translated advice kept its words until AU5, because advice to add a step that the screen cannot add yet would mislead. Wave AU5 changed them on 2026-12-14: `needs_page`, `conditions_need_page`, `too_many_steps` and the advice under a card that may not fit now name *For each*.
  - PLT-077 is built since AU5.
- **D33. The format machinery:**
  - one format table per sort of kind;
  - `format` worked out, answered and stored in a column whose check is `format >= 1`;
  - `format_too_new` for a save that states a format newer than this release knows;
  - the frozen previous release in `testdata`;
  - and the hold on the format, not on a part. While a node of an older release runs, no new or changed definition of format 2 or above is saved by anyone, also with `rule_cards` off (`features.RefuseFormatWhileOlderReleaseRuns`). A save that keeps the stored definition as it is, such as switching a rule off, writes nothing new and is never held, so a holder can always switch a rule off. The hold asks whether any older node runs, not whether that node knows format 2. That holds a little longer than needed in an upgrade between two releases that both know format 2, which is safe.
- **D34. *For each* needs no experimental part of its own.**
  - Automation is one already, and every feature is reachable through the API (PLT-184).
  - `rule_cards` does not join `partsHeldForOlderReleases`, because the hold is on the format.
- **D35. The number of a format is given when its wave lands, as a migration's is.**
  - AU4 brings format 2.
  - A wave that adds kinds in a later release than the one that brought format 2 takes the next number. Waves that land in the same release share one.
Wave AU6 added these, **decided on the product owner's behalf on 2026-12-07, and may be overruled:**

- **D36. The four kinds are format 2, the number AU4 brought (D35).**
  - They land in the same release as AU4, so they share its number and its hold.
  - If they land in a later release than the one that brought format 2, they take the next number: a line in `conditionFormats` changes, nothing else.
- **D37. Text comparisons ignore case, as every other condition does, unless `match_case` is set.**
  - Both values are trimmed. A pattern is not, and ignores case too (`(?i)`) unless `match_case` is set.
  - On a page condition, `match_case` is one setting for all its text rows.
- **D38. An empty second value tests for emptiness, for *equals* and *does not equal* only** (PLT-064).
  - Every other comparison needs a second value: a problem when the rule is checked, `value_missing` if it is empty when it runs.
- **D39. *Does not match the pattern* is the denial of *matches as a whole*.** *Has a part that matches* is the only one of the three that reads a pattern as a part of the text; the other two read it against all of it.
- **D40. Numbers and days are read strictly** (the study of PLT-065, above).
  - A number is a sign, digits and one decimal point; a day is `2026-12-07` or an instant, taken as its day in UTC.
  - The four order comparisons put two numbers, or two days, in order, and nothing else.
  - *Equals* of a comparison is text equality; on a date field it is the same day.
- **D41. A condition that cannot be judged makes the whole tree unjudged,** and *not* never turns it into a yes.
  - The run is skipped with the reason as its report. A test says it as its outcome. An item of a *for each* arm is passed over, with one note for the step.
  - It follows spec 092 D5: a rule that cannot tell does not act.
- **D42. A value filled into a pattern is read as plain letters,** its length is counted after filling, and the first value is read up to 10,000 characters. A pattern longer than 200 characters after filling, or one that compiles to more than 1,000 instructions, is `pattern_too_long`.
- **D43. A page condition offers 13 fields in five sorts** (the study of PLT-067), at most 10 rows, people from 1 to 20 a row, and flags as `yes` or `no`.
  - Not offered: the space and parent (they have conditions), counts, tasks and comments (no step acts on them).
- **D44. A person condition has one person and a list of people and groups, and no flag to deny it.**
  - *Not* denies it, as it denies any condition, so there is one way to say it.
  - The actor of a run started by a rule is that rule's account (ARC-055). A schedule and an incoming call have no actor.
  - A test stands in the person who tests, and warns (`actor_is_tester`).
- **D45. A query is stored with its language, `search`,** and nothing else is accepted yet.
  - At most 1,000 characters, and at most 3 query conditions in a rule, because each costs one search for each page.
  - Archived pages count; a condition on *Archived* narrows them.
  - A query the strict reading refuses, or that names an author for an account that may not look at profiles, is not judged; it is never read as plain words, and never read as if the author were absent.
- **D46. The conditions of the rule itself still need a page from the trigger** (D1). Nothing here pushes a condition into a sweep's query; that is AU13.
- **D47. A group of conditions on the screen may hold any leaf kind,** so a search or a comparison can sit inside *any* and *not* as it can beside them.


### Values (wave AU7)

- **D48. The catalogue and the grammar are on the server,** and `GET /api/v1/rule-values` lists the catalogue for the help and for the API and MCP (PLT-184). It names no content, so it is open to anyone signed in, with the scope `content:read`.
- **D49. The person of an event is the first one it names:** the first person mentioned, the first given a task, the new owner. A group event names none and gives no person; this can change when the events carry the people.
- **D50. A free text is cut at 1,000 characters,** ending in an ellipsis, so one long comment cannot fill a message. The text of a page, which only a step that asks for it receives, is not cut.
- **D51. A test run fills nothing in:** it reads and changes nothing, and its steps say what they would do. The problems of the check judge the values in the same way.
- **D52. A name of a page, a label or a person is not a secret on its own,** but where it was put is: the label put on the page last is read through the page, as the account sees it, and a person is named only to an account that may see that person (D58).
- **D53. The address of a comment** is the address of its page and `#comment-<id>`; of a file, its content address; of a person, `/people/<id>`; of a space, `/spaces/<key>`.
- **D54. The size of a file** is written as 5 B, 1.5 KB, 12.0 MB, in the units of 1,024.
- **D55. The events carry what the values need:** `attachment.uploaded` and `attachment.trashed` gain `actor_id`, `attachment.trashed` gains `space_id` (without it a rule of a space never heard `attachment.removed`). Both are additions to a payload, which an older node ignores. The label of `page.labelled` is not in the event, because an event holds ids and never words (the purge walk would find it after a purge): `{label.name}` is the label put on the page last, read by `pages.NewestLabel` when a step needs it, so a second label put on the page before the run is the one named.
- **D56. The set of tasks** that wave AU4 left waiting for values is a value of a kind of its own, and stays with AU4's format table and its round code.
- **D57. The picker is a card beside the field, not a floating menu:** a search, the kinds as pressed buttons, the values in groups headed by what gives them ("When: Comment added", "Step 1: Find pages", "This rule"), the name of the field it puts the value into, Escape to close and give the focus back, and the placeholder put at the cursor. While the check has not answered for a step it says so.
- **D58. A person is named by the rule of the directory,** not by one permission: an account that may not view profiles still sees the people it shares a space with, as the directory does, so `people.Get` and a rule answer alike.
- **D59. A removed file gives no values of the file,** because the file is in the trash and the readers do not find it; the trigger still gives the page and the space.
- **D60. A step that acts on no page** (a call out, a post to chat, a page from a template) runs once and is not offered the pages a Find pages step found; it is offered the page of its trigger, if the trigger has one.
- **D61. A word is told only to those who may read it.** The account of the rule reads the values, but a message goes to other people. A word taken from a comment kept for editors goes only to recipients who may edit the page, and only in a message (notify or mail): any other step that would write it (a comment, a label, a status, a call out, a task, a page from a template) is skipped with `value_not_available`. The name of a person goes in a message only to recipients who may see that person by the rule of the directory (D11), or who are that person. A comment on the page is for everyone who may read the page, so there a name stays as the account of the rule may see it.
- **D62. All the names of a rule come through one gate.** The author and the owner of a page, the author of a comment, the person of a task, the starter and a person of an event are named by the rule of the directory (D11), never straight from a name column. A person the account may not see leaves the value out, and the step is skipped.
- **D63. `{label.name}` is the label put on the page that was labelled,** not the page a Find pages step found before it, and it is the label put on that page last. The newest label was accepted for 1.0 by the product owner on 2026-12-07.
- **D64. A rule reads a page lean and leaves no trace.** `pages.ForRule`, `pages.DocumentForRule` and `pages.NewestLabel` check only that the account may view the page and read only what a value needs; none puts the page in the recent list of the account, which reading with `Pages.Get` does.
- **D65. A value in the body of a call stands inside a text.** A value is escaped as the text of a JSON string, so a body with one outside quotes (`{"a": {page.title}}`) is a problem beside the field (`value_outside_text`), at the check and when the rule is saved.
- **D66. Answers of the product owner to the open questions of the wave,** given on 2026-12-07: `{page.text}` is not cut; the newest label is acceptable for 1.0; the owner of a rule is told once a day, and only when a step was skipped for a value on every run of that day (to build in a later wave, with the failure notices of AU11).
- **D67. Conditions have the same picker and the same list as steps.** The check answers the values of the conditions of the rule under conditions, and those of a *for each* step under step/<n>/conditions: the values a condition reads from the page and the rule, which are the page's title, address, author and owner and the name of the rule, marked inCondition in the catalogue, and a test keeps that mark equal to what the condition reads. The screen keeps no list for them either (D5 of spec 091). A condition judges no placeholder: one that stays as typed is compared as typed, as wave AU6 built it.
- **D68. A step inside a *for each* step is judged at its place inside it,** with the page of each item whatever the trigger gives, and no pages found by a lookup. The check walks the steps of a rule through walkSteps, as everything that looks at its steps does, so a value in an arm is a problem beside its field with the place step/<n>/step/<m>, and the picker lists, for that place, the page of the item under the heading of the *for each* step.
Decisions of wave AU8. They were taken on the product owner's behalf on 2026-12-07 where the spec left the question open, and they may be renumbered when other waves land their own.

- **D69. A dry run counts only when it is the holder's own test of this rule, ends in `would_run`, and the rule has a dangerous step.** A test that ends in `skipped` or `failed` shows nothing of what the steps would do, so it is no basis for a confirmation. The record, its audit entry `rule.dry_run` and its outbox event are written in one transaction.
- **D70. The hash covers the definition, the holder and the account.** Changing who holds the rule or which account it runs as changes what the steps do, so it asks again. A take-over clears the stored dry run.
- **D71. A dry run counts for strictly less than 24 hours.** A time in the future does not count.
- **D72. The guard asks when a rule ends up on and was off, or its hash changed.** A rule that is on and unchanged (a rename, a new description) is not asked, which keeps D12. A rule made switched on with a dangerous step is refused with `rule_needs_dry_run`, because it cannot have been tried yet.
- **D73. A copy is dangerous only into another space.** In its own space it is safe. A rule of the instance has no space, so any space it names counts as another.
- **D74. An action type that is not in the one table is dangerous and a problem (`not_an_action`).** No entry means no trust. The table is the only list of types.
- **D75. The five page steps take their settings in two new fields, `mode` and `days`.** `set_review` has `mode` set or clear and `days` from 1 to 3650, and sets the date to today (UTC) plus `days`. `comments_closed` has `mode` close or open. A node that does not know the fields drops them when it saves the rule, and the rule then fails its check instead of doing something else.
- **D76. A step that has nothing to do is skipped, not failed.** `unarchive` skips a page that is not archived (`not_archived`) or that has an archived page above it (`parent_archived`: it is not brought back while a page above it is archived). `ask_approval` skips in a space without fixed approvers (`no_approvers`), on a page that follows a workflow (`controlled`) and on a page that was never published (`nothing_to_approve`).
- **D77. `ask_approval` asks about the published text and uses the fixed approvers of the space.** A draft of the account is not shown to anyone by a rule.
- **D78. For an assistant the guard answers first.** A request that the guard would refuse gets its `409` and is never kept. Only a request that would pass it becomes a pending action, and the replay after approval runs the guard again as the person, so a dry run that ended meanwhile refuses the approval. A script token is held to the guard and needs no approval.
- **D79. The client keeps a list of the always-dangerous types for the word on the card and in the list, and two tests tie it to the table of the server.** A copy into another space is marked only by the check of the server.
- **D80. A dry run needs a saved rule, so the screen saves the rule switched off and then opens the dialog.** A rule that was not saved before stays off, with a message, until its holder switches it on again.
- **D81. The hook for AU13 is `Definition.inSweep`.** It says no for every step now. When AU13 lands, it says yes for a step inside a *for each* over a scope, and `dangerousSteps` then counts a page step there as dangerous.

Changes after the review of wave AU8, decided on the product owner's behalf on 2026-12-08, and open to renumbering like the ones above.

- **D82. Only a person may make the try that counts.** A test made with an assistant's token, through a connection of an app (a grant), by a request replayed after an approval, or as a service account is shown but never counts and stores nothing. The check is in `recordDryRun`, so no caller can skip it, and the rule keeps who made the try (`dry_run_by`), which must be its holder. The answer to a switch-on after such a test is `rule_needs_dry_run`, and never a pending action. A person's own script token counts, because it is the person.
- **D83. An assistant's request is judged in the order of the save.** The name and the trigger are checked first, then who holds the rule, then the guard. A holder who sends `take_over` is still the holder, so the request waits for approval like any other switch-on.
- **D84. Ending a pause on a dangerous rule counts as switching it on.** A rule that stopped itself is not "already on": saving it needs a fresh try by a person and a confirmation, and an assistant's request waits for approval.
- **D85. A body that cannot be read or parsed is answered, never passed on:** too large gives 413 and one that does not parse gives 400, as the save does.
- **D86. The dialog always asks for a new try,** even when the rule has a fresh one, because the counts of an earlier try are not kept (accepted by the product owner; spec line "the dialog shows the counts of a fresh try" is read this way).

Decisions of wave AU2, decided on the product owner's behalf on 2026-12-13, and open to renumbering like the ones above.

- **D87. The filter of the Runs route is `status`, as in the Automation screen's run log,** not `state` as the first table of routes had it. One word for one concept; the values are the same.
- **D88. A run tells its steps by place, with counts, and never holds the id of a page.** The place of a step is the part of its stored key before the colon: `2`, or `3.1` for step 1 inside step 3. `GET /rules/{id}/runs` and `GET /rules/{id}/runs/{run}` give one line for each place, state and note, with `count` (lines) and `pages` (lines that named a page) and the time taken added up. A step that ran for a thousand pages is one line. The pages of a place come only from the third route, in the order they were done.
- **D89. The `{key}` of the pages route is the place,** written as one or two numbers of at most three digits each. Another text is a 400; a place the run has no step of is a 404, so the route cannot be used to find what a run did not do.
- **D90. The cursor of the pages of a step is a count of lines to skip,** a whole number, because the pages of a step are a list inside one stored run and not rows of a table. A cursor that is not a whole number from 0 up is a 400.
- **D91. The pages of an answer are named in one query, the way the Automation screen's run log names them (`nameThePages`).** The first build asked `titleFor` for each page, about three statements a page and 156 for a page of 50 pages; after the review of the wave all three routes use the batch way, through `perm_visible_pages` with the credential's space limit, so the cost is flat: 8, 6 and 7 statements for the runs of a rule, one run and the pages of a step, with fifty distinct pages in the log (`query_budget_test.go`). At 50 to a page the cap of 500 titles is never reached. A failed query is returned as an error and is never read as a page the reader may not see. `titleFor` is gone, as nothing else used it.
- **D92. Only a manager of the rule reads its runs,** as for the rule itself: a manager of its space, or an administrator for a rule of the instance. Everyone else is refused. Every query holds the rule's id, so a cursor or a run id of another rule reaches nothing.
- **D93. The answer of the runs route is the run log's:** `runs`, `total`, `total_capped` and `next`, with `total` counted on the first page only. The old plain list is gone; the old form of the screen reads the same fields it did before (`state`, `report`, `page_title`, `steps`).
- **D94. The Rule tab's details keep what a rule that is not saved has no Settings tab for.** A new rule shows where it acts and the account in its details; a saved rule shows a link to the Settings tab there instead.
- **D95. The step number of a step inside an arm is that of the step that holds it.** AU3 gave steps with a key such as `3.1:<page>` or `3.limit` the number 0; they now count under their outer step, in the run log and in the Runs tab.

Changes after the review of wave AU2, decided on the product owner's behalf on 2026-12-13, and open to renumbering like the ones above.

- **D96. A credential limited to some spaces never manages a rule of the instance.** A rule of the instance belongs to no space, so such a credential has none to show for it, and `mayManage` refuses it when the rule has no space, even when the person behind it is an administrator. This closes a gap that the runs routes shared with reading, changing and deleting a rule of the instance (`GET`, `PUT` and `DELETE /rules/{id}`), and also making one. The three lists of the administration (rules, run log and usage) keep their door open to such a credential, as wave AU3 built them: their queries narrow what they read to the credential's spaces (`mayManageNarrowed`). The list of rules does so too: in the administration it keeps a rule of the instance only for a credential that is not limited. The scope `content:read` of the runs routes stays, because the rule of the instance is now refused first.
- **D97. A cursor past the end of the pages of a step is a 400.** The end itself is an empty page. A cursor larger than the number of pages no longer gives a negative `next`; the next cursor is computed from what is left, so it cannot overflow.
Decisions of wave AU10. They were decided on the product owner's behalf on 2026-12-13 where the spec left the question open, and they may be renumbered when other waves land their own.

- **D98. The own origin is a host, compared alone.** The scheme and the port are ignored, because another port of the same host is the same installation. The host is compared in its canonical form (lower case, no dot at the end, a mapped address unmapped, a name in other letters than ASCII in its ASCII form), so no other way of writing it passes. A name that only points to the same machine (an alias) cannot be known by a name check; the address check at connect and the allowed hosts of the administrator are what hold that.
- **D99. An unclear origin refuses everything.** A service that does not know its own host, and an address whose host cannot be put in the canonical form, are refused. The check sits in `parseTarget`, so `Target`, `Post` and `Refusals` hold it for rules and for the event webhooks of PLT-038 alike.
- **D100. The secret is made at the rule's first call, not at its creation.** So a rule that is already on keeps working, and every call is signed. A call is never sent unsigned: a secret that cannot be read or opened fails the step.
- **D101. The id of a call is `msg_` and the name-based UUID of the run and the step key.** A step inside a *for each* has a key of its own for each page (`armKey`), so two pages never share an id, and a run tried again sends the same one.
- **D102. The secret is sealed with the rule's id as context,** so a sealed value copied to another rule does not open. Key rotation reseals both columns. Only the standard library signs (`webhooks.Sign`); AU10 verifies nothing, and AU9 compares signatures in constant time when it receives them.
- **D103. The holder alone replaces the secret.** The route is session-only and asks when an assistant calls it, like the other routes that show a secret (D19), with the scope `spaces:manage`. A take-over ends the secret, because the earlier holder knew it.
- **D104. The old secret signs beside the new one for 24 hours,** and a daily task then forgets it. The audit entry `rule.secret_replaced` holds no details.
- **D105. The error of a call is never kept as it came.** It holds the address, which can be a secret; a refusal becomes `call_refused`, any other failure `call_failed`, and the end of the run's context stays the context's own. The answer's body is not read, and a status outside 200 to 299 is `call_refused`.
- **D106. The group "Webhooks" holds the trigger `incoming` and the actions `webhook` and `chat`.** Both actions are calls of the same code, with the same signing and host rule. The group is a `source` on the entries of the lists, and AU9 joins it by giving its entry the same source.
- **D107. `POST /admin/rules/check` is not reachable by a token or MCP.** It is read-only, but it stays under `/admin/` and so session-only (spec 085 D1, D64). A token or an assistant gets the same list of problems from the answer of a save, which holds them, and from `GET /rules/{id}`. The test of the routes names it as the one exception.
- **D108. The signing secret is changed in the Settings tab of the rule,** and only the holder of a saved rule that makes calls sees the row. The Rule tab's details card only points to Settings.
- **D109. A replacement of the secret takes the lock of the rule's row and checks the holder again inside its transaction.** The holder is checked before the transaction, so a take-over that lands in between would otherwise let the replacement write a new secret after the take-over deleted the old one, and hand it to the previous holder. A take-over takes the same row lock, so the two cannot interleave, and the replacement that lost answers `409 rule_changed`.
- **D110. A rule never calls the machine itself, whatever `KENWERK_OUTWARD_ALLOW_PRIVATE` says.** The calls of rules are made by a service of their own, whose options have `RefuseLoopback` (`App.ruleCallOptions`): loopback and unspecified addresses (`127.0.0.0/8`, `::1`, `0.0.0.0`, `::`, also written as mapped addresses), all of `0.0.0.0/8` and `::/96`, and every address of the network interfaces that the server process sees (read when first needed and again every minute; when they cannot be read at all, nothing is called and the log says why) are refused at connect time, and `localhost`, names below it and such literals are refused before a call by the own-origin check, since a name like `localhost` could otherwise pass for a host an administrator allowed. The refusal is asked for, so it fails closed for rules by default and nothing else changes: the mail relay and the connections keep their way (a relay on `127.0.0.1` works with the private setting on). Only a test, through `Config.OutwardAllowLoopbackInTests`, which no setting or variable names, lets a rule call a receiver on this machine. Revised on 2026-12-13 after the first form, which refused the loopback for every outgoing call, would have broken local mail relays. The event webhooks of the administration use the same options since wave FX18 (decided on the product owner's behalf on 2026-12-14): an event webhook is a call out like a rule's, and it too could reach a service on this machine that only the machine's own processes are meant to reach. The two ranges and the interface addresses were added in wave FX18 (decided on the product owner's behalf on 2026-12-14).

- **D125. The chain keeps a flat list of cards, and the cards of an arm carry the key of their *for each* card.** Selection, Undo, the check's places and the order of the page all stay by index, and the saved rule is built from the list (`toDefinition`) as AU4 defined it, so no server change is needed. Where a card may stand is one rule (`orderRefusal`): the trigger, the conditions, then the actions; the cards of an arm follow their *for each* card, conditions before steps. Adding, dragging and Move up and Move down all ask it, so they cannot disagree.
- **D126. PLT-137 stays partly after AU5, because stage 7 of spec 091 (E1) has not landed.** There is no `check` step and no `rule-chain-check` in the code. AU5 builds the kind *for each* in the add menu and leaves the condition after an action to E1. The line turns built when E1 has landed.
- **D127. PLT-138 is partly, PLT-077 is built.** The arm of a *for each* step is built; an if / else block (PLT-070) is later and nothing holds steps in it yet. PLT-077 had only the screen's words open (D32), and they are done. PLT-071, PLT-073 and PLT-146 keep their status, each with its open part named.
- **D128. A *for each* step with no set chosen is a placeholder.** The sets are its types, as PLT-146 says, so it is saved only once a set is chosen, like any other placeholder; a placeholder *for each* has no arm and nothing follows it. Choosing a set later keeps the steps of its arm.
- **D129. The pointer decides the depth only where two fit.** At the end of an arm, or in an empty arm, both the arm and the main line are allowed; the pointer's side of the arm's indent decides (the mirror image from right to left). Everywhere else the place allows one depth. Move up and Move down step through every place a drag reaches, arm before line, so a keyboard reaches what a pointer does.
- **D130. An arm holds no *for each* and no Find pages, and the screen says why.** It follows D30. The add menu leaves *for each* out inside an arm, the list of actions leaves Find pages out, and a drop that would break either is refused with its own sentence (`drop_for_each_in_arm`, `drop_find_in_arm`).
- **D131. A problem that no inner card holds shows on the *for each* card.** `step/<i>/steps` of an empty arm, and a place with a number past the cards, name no card, so the card of the arm's owner takes them. A problem of a set shows beside the field of that set in the settings.
- **D132. A *for each* step is removed, copied and moved with its arm; a step of an arm alone.** Undo of a removal puts the whole block back, and puts nothing back when the arm it came from has been removed since, so the chain never holds an order a rule cannot have.
- **D133. The tag and the empty arm are words.** The tag of the arm is the kind's name in capitals by style only, an empty arm says "Nothing inside yet. Add a step to its arm.", and a screen reader hears "Inside the For each step" before the title of every inner card. No colour carries the meaning.

Decisions of wave AU11. They were decided on the product owner's behalf on 2026-12-14 where the spec left the question open, and they may be renumbered when other waves land their own.

- **D111. The description and the labels are cleaned on the server.** The description is trimmed and at most 1,000 characters; the labels go through `labels.Clean`, once each, sorted, at most 20, and are stored as `text[]`. A field that is not named in a request keeps its value (a pointer in `Input`), so an old client never wipes the details.
- **D112. Who may change is `owner` or `managers`, the failure notice `first`, `every` or `never`;** the defaults are `owner` and `first`. The two are the holder's: someone else who changes them is refused with 409. `from_template` is a key of at most 40 letters and digits, set when the rule is made and never changed.
- **D113. Any manager may take over a rule, as before, and gives a reason.** PLT-083 asks only for the reason: 1 to 500 characters, trimmed, kept in the audit entry `rule.taken_over` (key `reason`, as other reasons in the audit are kept), and not in the outbox event or the notices.
- **D114. A change by a manager is always a change to off.** `changeAsManager` writes `enabled = false` whatever the request says, refuses to switch a rule on, refuses another account or another holder's choice, keeps a pause, and writes only name, definition, description and labels, under a guard that the rule is still the same owner, account and `managers`; a rule that moved under it gives 409 `rule_changed`.
- **D115. The audit holds names of fields, never their text.** `rule.changed` has `changed`, and `by_other_than_holder` for a manager's change; `rule.labels_changed` has `labels`, `added` and `removed`, because a label is a name an administrator may want to see, and is also written when a rule is made with labels.
- **D116. The failure notice governs only the notice that a run failed.** `first` is the first failure after a finished run that did not fail; `every` is at most once an hour, kept by a conditional update with its rows checked; the other notices are always told.
- **D117. The daily notice of D66 is a periodic task that runs every hour.** A rule qualifies when every run that finished in the last 24 hours skipped a step with `value_not_available`; it is told once a day by a conditional update, at most 500 rules a pass, and `never` silences it.
- **D118. The new task triggers are `task.changed` (either) and `task.reopened`;** `task.done` also gives `task.changed`. The old `task.ticked` stays, and the old `attachment.added` and `attachment.removed` stay valid and are not offered.
- **D119. An attachment trigger knows if the page is a page or a blog post** by reading its kind once when the event is handled, and `folder.created` and `database.created` come from the kind in the payload of `page.created`.
- **D120. A rule with a trigger of a new kind is format 2.** The table of formats covers triggers as well as steps, so a node that does not know the trigger never runs the rule (D21).
- **D121. The list filters by label with an exact match** on the cleaned label; a label that cannot be written matches nothing.
- **D122. The template mark shows whenever the rule has a `from_template`,** not only until the first save; this replaces spec 091 D13.
- **D123. The template `newOwner` uses the *for each* card of wave AU5,** and works as JSON on the API before the card lands.
- **D124. A person who may change but does not hold a rule sees the holder's choices, and cannot change them.** `you_may_change` is true for the holder and for everyone who manages automation where the holder chose `managers`.
- **D134. A rule that someone else changed is looked at by its holder before it runs again.** `changeAsManager` stores `changed_by_other_at`, in the same migration `0105`. While it is set, a switch-on needs `confirm_dangerous` to name the `definition_hash`, which covers every step, dangerous or not, and the account and holder; the refusal is 409 `rule_needs_review` and names every step. The request must come from a person: their own session or token, or a request of an assistant or an app that a person approved in Kenwerk (`seenByAPerson`); `NeedsApproval` answers true for an assistant's request that would pass, so it waits for the holder to approve it, and refuses one the save would refuse. A dangerous step still needs the holder's fresh dry run as before. The confirmed switch-on clears the mark and is audited with `confirmed_review`; saving the rule off keeps the mark, and so does a take-over. The list toggle and the save open a dialog that lists the steps. *Why:* a safe step such as renaming, a label, a status or a message with `{page.text}` runs with the holder's rights, and the holder switched the rule on from the list without seeing what another manager had written.
- **D135. A take-over resets what only the holder chooses.** The new holder starts with who may change `owner` and the failure notice `first`, and keeps what the request names. The previous holder's choices do not carry over to someone who did not make them.
- **D136. A notice that has no page hangs on none.** `notifications.page_id` and `space_id` are nullable already; a row without a page is the person's own, is in the list and the count, groups by itself, points at the rule (`data.rule_id`), and stays in the app: it is never mailed or digested, because there is no page to open from a mail. The holder of a rule of the instance is told by it.
- **D137. A text that is shown in a log or on a screen is plain text.** The reason of a take-over is one line, of the same rules as the reason of an assistant (`pending.CleanReason`), with no control character and no character that turns text around (`plaintext`). A description may have lines and tabs, and no other control character, no invalid UTF-8 and no such character; the answer is 400.
- **D138. The hour of the failure notice belongs to `every` only.** A failure after a run that went well is told at once, whatever was told within the hour, because `first` means the first after a good run.
- **D139. A rule that cannot be told of skipped values does not stop the others.** The task logs the error for that rule, goes on, and returns the errors it met together; the rule keeps its day unclaimed and is tried again in the next pass.
- **D140. A save of the holder is not checked against the time of the last change.** The write checks that the rule still has the owner and the account that were read, which is what decides whose rights it runs with; the holder's own version of the rule is what the holder confirmed, and a switch-on still needs the confirmation of D134. A check on `updated_at` would only help a screen that was open for a long time, and needs a field in every client; it is recorded as not built.

Decisions of wave FX19 on runs that a stopped worker left, decided on the product owner's behalf on 2026-12-14, and open to renumbering when other waves land their own.

- **D141. A run that a stopped worker left is run once more, then ends as failed with the report `interrupted`.** A running job shows every 30 seconds that its worker is alive; one that has not for 2 minutes is failed by the task that looks once a minute, and in the same transaction its kind settles what it was for. A job that its own worker stops, at a graceful stop of the process, at its time limit of an hour, or when its worker could no longer show it is alive, is settled the same way at once, with the reason that the worker stopped or that it ran past its time limit; when that cannot be written, as with the database gone, the job stays running and the next look settles it. A job that fails by itself, as with a panic, is settled by its kind in the same way, in the transaction that stores its failure, with its own error; when its kind cannot, the job stays running for the next look. A run tries again once; a second stop ends it, and the holder is told as for any failure. Jobs of an older release, which show no sign of life, keep the old bound of their time limit and 10 minutes.
- **D142. A job whose run is gone ends as done, with the result `cancelled`.** It is no failure: the run went with its rule. It is logged at Info and does not count in `kenwerk_jobs_failed_7d`. No new status of jobs is needed for it.
- **D143. Deleting a rule does not cancel its queued jobs at once.** Each ends quietly by D142 when its turn comes, which costs one read, and the delete stays one statement.
- **D144. The lease of a periodic task lasts 2 minutes and is renewed every 30 seconds.** A holder that stops frees the task within 2 minutes, where the lease used to last as long as the task's time limit of 30 minutes. A renewal may take 10 seconds, a third of the time between renewals. The holder counts from the moment its last renewal that went through began, and stops its task when the next renewal, 30 seconds on and 10 seconds long, could end after the lease lapses: in practice after about a minute and a half without an answer from the database. A claim that took so long that the first renewal would come too late is renewed at once, and the holder stops when that fails. The lease is fenced by the time of its claim, so a late holder never frees the lease of the next. The heartbeats of jobs follow the same arithmetic against the 2 minutes after which a job counts as left. Renewals and heartbeats go over a small pool of their own, of 2 connections (`kenwerk-renewals`), so a pool of work whose every connection is taken does not end work that is alive. An outage of the database longer than about a minute and a half does end all work of tasks and jobs; each is taken up again once the database answers.
- **D145. A retried run does not repeat a step that may have been done.** Each finished step is stored, so a retry skips it (spec 015, H6). A step that would leave a second result when done twice, a copy, a page from a template, a comment, a task, a request for approval or a chat message, is stored as under way (`started`) before it is done; every type of step says whether it does, and a test holds each new type to say so. A retry finds such a step under way and does not do it again: the step may have been done just before the stop. It is logged as `interrupted`, and the steps after it run. How a step ended is stored also when the worker is stopping, for up to 10 seconds, so a step that a graceful stop cut off is logged as failed and done again by the retry, and the worker does no step after a stop. Other steps, such as a label or a status, give the same result when done twice, and are done again. Every write of a run asks that it has not ended, so a worker that comes back late, after its run was settled without it, changes nothing and stops at its next write, and a job never runs a run that has ended.
- **D146. A kind that cannot settle a left job gets three tries.** Its job then waits until it shows no sign of life again, two minutes, so the next looks take the other left jobs first; this holds also for a job that started before the bound of the previous release. After the third try the job is failed without its kind and the log says so; what the job was for stays as it was. During a rolling upgrade a node of the previous release fails left jobs by its own bound, without telling their kind, and claims no job of this release's heartbeat as left: its bound is the time limit and 10 minutes.

### Sweeps (wave AU13)

D149 to D165 and D167 to D169 were **decided on the product owner's behalf on 2026-12-15, and may be overruled**. D166 is the ruling of the coordinator of the waves. D149 stands first because it took a number left free below the wave's own.

- **D149. A condition that cannot be judged is noted once in the log of a run**, not once a batch, so a sweep of 10,000 pages does not write 100 of the same note.
- **D150. A scope is a set kind of its own, `scope`.** It is never a new meaning of an old kind: a node of the previous release reads it as an unknown set, finds a problem and runs nothing, and a stored criteria set keeps its 100 pages and 50 actions.
- **D151. A rule holds at most one sweep.** A run keeps the place of one sweep; two would need two places and two sets of limits for one run. A second is the problem `second_sweep`.
- **D152. No Find pages step beside a sweep.** The pages a Find pages step found are not kept from one batch to the next, so the steps after it could not use them. It is the problem `find_beside_sweep`.
- **D153. Only exact leaves of `all` groups are pushed into the listing.** In a space and by an author as written, below a page and a member of a group as the condition parses them, a label in lower case, and older than. An `any` or `none` group, the title and the status are judged on the page. A pushed condition must find exactly what judging the page finds; a test compares the two for each kind.
- **D154. The actions are counted before a page.** A page whose steps would take the run past 1,000 actions is not started, so a run never stops halfway through the steps of one page.
- **D155. A dry run over the scope is one of the two sweeps of the instance.** It lists the same batches, so it costs the database what a sweep costs.
- **D156. The group of two counts running jobs of its kinds, under a transaction advisory lock.** Two nodes that claim at once count one after the other. A transaction lock works through a connection pooler, which a session lock does not.
- **D157. A node passes a full group and takes another job.** A sweep never holds up a notification or an import. A node claims only the kinds it registers, so an older node never claims a batch. Since PF2c the batches run in the long lane (spec 122, D35): the group check sits inside the claim of a lane, so a slot of the long lane that finds the group full takes the oldest other job of that lane, and the cap of two stays on the whole instance.
- **D158. Two new statuses of a run: `stopped_at_limit` and `stopped`.** A limit of pages or actions is a normal end and says where the next run starts; a rule switched off, paused, taken over or changed stops the sweep at the next batch, and says so. 20 failures in a row stay `failed`, and tell the owner.
- **D159. A test of one page of a rule with a sweep answers `test_the_scope`.** One page tells nothing of what a sweep would do; the dry run over the scope does.
- **D160. A sweep whose job stopped is resumed by a periodic task, at most three times in a row.** `resume-sweeps` runs every minute. After three resumes with no part handed on between them the sweep ends as failed with `sweep_stopped_working`, so a batch that brings its worker down every time cannot go round for ever.
- **D161. Every page step inside a sweep is dangerous, notify among them.** A step that acts on a page acts on up to 10,000 of them; a notification to every author of a space is as hard to take back as an archive. Steps that need no page (a webhook, a chat message, a new page from a template, Find pages) keep their own weight.
- **D162. Each step done on a page stores its line at once.** The plan said one statement a batch. One statement a step is about 1,000 more a run, and in return a batch that starts again after a crash passes over every step already done, rather than doing a batch's steps again. A crash between a step and its line repeats that one step, as an ordinary run does.
- **D163. A query that the account may not run, or that cannot be understood, ends the sweep as failed.** Its reason is `author_not_allowed` or `query_not_understood`, and the dry run gives the same reason as its outcome. Going on would judge no page, so it would look like a sweep that found nothing.
- **D164. The fix in one step moves every condition and every step that needs a page.** It is offered only where no Find pages and no *for each* step stands, since D151 and D152 would make the result a problem. It goes through the chain model, so it can be undone.
- **D165. A sweep takes no share of its own of the database connections (ARC-233).** The bound is the group of two batches at once; the measurement of D166 shows it is enough. A share can be added later without a change of format.
- **D166. AU13 lands when a measurement on the stress-test dump, in development, shows two sweeps of 10,000 pages running together beside a steady load of page reads, with the p95 of a page read under its budget.** If it is not, a pause between batches comes first; the limits are never raised. Ruled by the coordinator of the waves on 2026-12-15. The numbers are in `docs/operations/limits.md`: beside the sweeps the p95 stayed within 3 ms of the reads alone in both measurements, far under the 300 ms budget, so no pause was added.
- **D167. One dry run over the scope per person and rule at a time, and 20 an hour per person.** Each goes through up to 10,000 pages and holds one of the two places of sweeps, so asking again follows the one under way, and a person who asked for 20 in an hour waits. The check counts the person's jobs of the kind `automation.sweep_test` through a partial index (migration 0113).
- **D168. A busy machine and a worker that shuts down put the batch back in the queue.** Neither is a failure of the rule; the same job goes on from the place stored, so the run keeps its owner and ResumeSweeps has nothing to do. It rests as long as it has waited since it was queued, at least a second and at most five minutes, so the waits double while the machine stays busy. The jobs queue had no way to run a job later, so `jobs.NotYetFor` gives ErrNotYet a rest: the job's `started_at` moves on by it, and the claim, which takes a job a second after it last tried, takes it that much later. No column was added.
- **D169. A dry run that stopped at a limit still counts for the guard, and says so.** A run stops at the same limit, so the try is as far as a run goes; whoever switches the rule on is told the pages after it were not tried.

### Signed incoming calls (wave AU9)

Decisions of wave AU9. They were decided on the product owner's behalf on 2026-12-15 where the spec left the question open, and they may be renumbered when other waves land their own.

- **D170. A rule has one address, in its row of `automation_hooks`.** A signed address is the same row with an id and a sealed secret, and no token; making it ends the token. A request to `POST /rules/{id}/hook` without `"signed": true` still makes an unsigned address, because the form of the screen of an older release sends none, and nothing that works today stops working; the screen of this release offers only signed addresses.
- **D171. Make a new secret keeps the address; Make a new address ends it at once.** A new secret leaves the old one verifying for 24 hours, as the outgoing secret and the event webhooks do, so a sender has a day to change over. A new address (`"new_address": true`) has no overlap: it is the way out of a flood on an address id, which is not a secret (point 4 of the order of checks).
- **D172. Every refusal answers `401` with one body; the three counts answer `429` with `Retry-After: 60`.** An address that does not exist, a rule that is off, a body too large, a time too far off, a missing or wrong signature, an id that is not right or was seen, and a body that is not JSON all look the same. The body is read as JSON only after the signature holds, so an unsigned caller makes the server parse nothing. A rule or an address that goes while a call is under way refuses it the same way. A `429` says a count was reached: the count of a network address, of a node or of an address on a node says nothing of whether the address exists, and the count in the address's row, which every node shares, says that it exists and its rule is on. That much is given away on purpose: the address id is not a secret, and the count is what keeps a flood on it from costing more.
- **D173. The network address is counted on the node first, then in PostgreSQL.** The node's own count (300 a minute) keeps a flood from one address away from the database, as for failed logins (spec 110 D4); the shared count (300 a minute, `automation_hook_callers`) holds on every node. The key is a keyed fingerprint of the address, an IPv6 address by its /64 (spec 110 D5). Both `/hooks/` routes count, the unsigned one too.
- **D174. The values of a body travel in the run's context while it runs, and are removed when it ends.** A job reads its run again after a crash, so the values need a place that survives one; the context is that place. `finish` and `fail` remove them, and so do the end of a run left twice (`failInterrupted`, D141) and the end of a sweep (`endSweep`), so every way a run ends removes them, while a run queued once more keeps them; a run recorded as skipped never holds them, and no route answers the context. The daily clean-up removes them from runs that ended a day ago and still hold them, which a node of the previous release leaves when it ends a run; a run that has not ended keeps them, however long it waits, so it never runs on values that went.
- **D175. The fields are part of the trigger, and a rule that has them is format 2.** The check is worked out from the definition, so the list belongs there. A previous release would drop the list when it saves the rule, so the rule waits for the hold of D33, as every format 2 rule does.
- **D176. A value of a body is text.** A string as it is, a number with the digits it was sent with (read with `UseNumber`), `true` and `false` as those words, and anything else empty: an object or a list never becomes text that a step would send on. Each is trimmed and cut at 1,000 characters, ending in an ellipsis (D50).
- **D177. Conditions do not judge values of a body, and a run without a body gives them empty.** PLT-181 asks for values "for later steps"; a condition on words sent from outside is left for a later line. A run of an unsigned address and a test have no body.
- **D178. A paused rule answers `202` only after every check.** An unsigned call to a paused rule still gets the `401`. The id is kept, so a repeat is still refused when the pause ends.
- **D179. An id is refused for 15 minutes after it was accepted, whenever the clean-up runs.** The insert of the id replaces a row older than 15 minutes and is refused on a younger one, so the answer never depends on when the periodic task last ran. The 15 minutes are the 5 minutes of tolerance on both sides, so a call can never be repeated after its id was forgotten, and 5 more: a node checks the time of a call by its own clock, and the database keeps the id by its own.
- **D180. The event id of the run is the name-based UUID of the address and the `webhook-id`,** so a call accepted twice through a gap in the seen ids still starts one run.
- **D181. A `webhook-id` is 1 to 256 printable ASCII characters, without a space or a dot,** because a dot separates the id from the time in what is signed, and a timestamp is digits as `webhooks.Sign` writes them, with no sign and no leading zero. Anything else is refused before the signature is computed.
- **D182. Making a signed address waits while a node of an older release runs** (`RefuseFormatWhileOlderReleaseRuns`), because that node answers `404` at the new address; the unsigned address works on both.
- **D183. Making or replacing a signed address takes the lock of the rule's row and checks the holder again,** as D109 does for the outgoing secret, so a take-over in between never hands a new secret to the previous holder (`409 rule_changed`). A take-over ends the address, signed or not.
- **D184. The calls refused in an hour are those received less those accepted,** counted in the row of the address, so a refusal writes nothing of its own. A call refused before its address is known is not counted for any address.
- **D185. `GET /rule-values` lists no values of a body.** They are named by the holder of each rule, so the check lists them for each step, from `hook`, and the API description of the trigger says how they are written.
- **D186. The secret of an address is sealed for that address,** with `automation-hook-secret:<address id>` as its purpose, and key rotation seals both columns again.
- **D187. The budget of an incoming call is what was measured: 16 statements for an accepted call,** three more than the unsigned address of before costs on the same rule (13), and 3 for a refused one. The 6 statements of "Load budget, all waves" did not count the start of a run, which every trigger pays. The lock of the rule (D189) is one of the 16; reading the rule in the statement that takes the lock would save one, and was left, because the rule is read as every other trigger reads it.
- **D188. A signed call to a rule whose trigger is no longer `incoming` is refused,** like every other refusal, and starts nothing; its address stays until the holder makes a new one or the rule is taken over. The unsigned address does not check the trigger, as before.
- **D189. A call and a change take the rule before its address.** The transaction that starts the run of a call takes the rule's row first (`FOR NO KEY UPDATE`), then its address; making or replacing an address takes the rule's row with the same lock, then the address's row (`FOR UPDATE`) before it forgets the ids kept there; deleting a rule and taking it over take the rule first as well. One order means a call and a change wait for each other and never in a circle, and the lock of the rule is no stronger than the change needs, so the runs of other events are not held up by it. Tested on two connections, with a transaction of the test holding a lock to stop each at a known point.
- **D190. A node counts incoming calls in memory before it asks the database anything:** per network address (300 a minute, D173), all calls on the `/hooks/` routes together (3,000 a minute, as the reports of the Content Security Policy have a count of the instance), and per signed address (120 a minute, the count of point 4 of the order of checks, on one node), whether the address exists or not. A flood from many network addresses, or on one address, then lets at most that many calls a minute from a node reach the database, each costing the few statements of its refusal; the counts in PostgreSQL still hold every node together. What is not an address id as `uuid` writes it is refused after the counts of its network address and of the node, and before the count of an address or anything in PostgreSQL. Callers that share a /48 are not counted together: a /64 is what spec 110 counts, and a flood from many /64s meets the count of the node.
- **D191. A call is judged by its rule as it is when its run starts.** A rule switched off, given another trigger, deleted or paused between the moment a call was received and the start of its run starts nothing: the transaction that starts the run reads the rule again under its lock. A switched-off or changed rule refuses the call, a paused one accepts it and starts nothing (D178).
- **D192. The address of a rule shows to its holder alone.** Other people who manage automation see that the rule takes calls, not its address or how many calls it refused, as with the outgoing secret; the address is the holder's to hand out.
- **D193. A row of `automation_hooks` is signed or unsigned, by the code, not yet by the schema.** The previous release knows only the token, so a check that a row has a token or an id, never both, waits for a contract migration after the next release, when no node of this one runs; it is planned as `CHECK ((token_hash IS NULL) <> (id IS NULL))`. Until then, going back to the previous release ends the signed addresses first ([upgrade.md](../operations/upgrade.md)).
- **D194. Whatever removes the ids of accepted calls takes their locks in the order of their keys.** (Decided on the product owner's behalf on 2026-12-19, wave FX20.) The clean-up of old ids, the end of an address (a new address, a take-over) and the deletion of a rule lock the rows of `automation_hook_seen` they remove in the order `(hook_id, message_id)` (`SELECT … ORDER BY hook_id, message_id FOR UPDATE`, then the delete of exactly those rows), so two of them that meet on the same rows wait for each other and never in a circle. D189 still holds above it: the rule first, then its address, then the ids. A rule's deletion and the end of an address now forget the ids themselves, in that order, instead of leaving it to the cascade of the foreign key, whose order is not the order of the keys. Tested on two connections: a transaction holds the middle id, and the removal must already hold the first.
- **D195. The purge of a space forgets the ids of its rules' calls itself, in the order of their keys.** (Decided on the product owner's behalf on 2026-12-20, wave FX22.) The purge of a space removes its rules, their addresses and the ids of their accepted calls by the foreign keys, which take the ids rule by rule in an order of the database's own. In the transaction of the purge, before the space goes, automation now locks the rules of the space by id, then their addresses, then the ids of all their addresses in the order `(hook_id, message_id)` across every address of the space, and deletes those ids (D189, D194). A loop over the rules with the removal of one address at a time would not do: the order of the addresses is not that of their rules. The foreign keys then remove the rules and addresses, already locked, and find no id left. Holding the rules first also keeps a call from keeping a new id before they go. The spaces module calls automation through a function set at the start, because automation already uses spaces. Tested on two connections with two rules whose addresses are in the reverse order of the rules: a transaction holds the middle id, and the purge must already hold the first.

### A rule button in the text (wave AU12)

Decided on the product owner's behalf on 2026-12-27, after reading the code as it is on `main` at `52d9d7c8`.

- **D196. The button is a kind of `dynamic` block, `rule_button`, and not a new type of node.** Its settings are the id of the rule and the words on the button. The spec called it "a kind of block in the document format"; the format already has a node for a block whose answer differs per reader, and `create_from_template` is such a button. Every place that carries a document therefore carries it: the editing service, which knows no schema, proposals, versions, copies, templates, imports and the API. The rule is a setting of its own kind, an id, and never a page: the rewriting of released and copied documents follows the settings that hold pages.
- **D197. The format level of browsers is not raised.** It guards against a browser that would destroy what it does not know (spec 105, 4.8). A tab of an earlier release knows the node, keeps its kind and settings, and shows "This block is not known here". A test holds that.
- **D198. A new button waits until every node runs this release.** A node of the previous release refuses a text with a kind it does not know, so a page with a button could not be saved through it. While such a node was seen in the last minute the editor does not offer the block, and publishing a page that had no button and now has one is refused with `409 older_release_running`; the draft is kept. The same holds for every other way a page gets a version: restoring one, a copy, a page made from a template, a page of a bundle, and the versions a live document makes by itself. A bundle is judged by the version each page shows, and not by its history, because bringing an old version back is judged when it happens. A node of this release does not pause a live document for it: the document stays due and is tried again every five minutes. A node of the previous release that takes it first refuses the text and pauses the document, and the button then goes out with the next change after the upgrade. No text is lost either way. The older node does not know the hold: it can still restore or copy a version that holds a button, and such a page stays readable and can be saved again after the upgrade. A page that has a button already can be published. The hold is that of D33, which tells releases apart by the newest migration each node knows. That is enough for this release: v0.2.2, the last one before it, ends at 0130, and this one goes to 0134 at least. It would not be enough between two builds with the same migrations, such as two builds of main around this wave: there the hold does not see the older node, which then refuses to save such a page and loses nothing of it. A later release that adds a kind of block and no migration needs a hold that compares something else.
- **D199. Whoever may start the rule by hand may press the button, and no right is added.** That is everyone who can see the page, for a rule that starts by hand, is on, is not paused and reaches the space of the page (specs 015 and 093). The button is drawn only when the rule is in the answer of `GET /pages/{id}/rules`, so the list and the press are one rule. A rule with another trigger has no button, not even for its holder: the holder of a rule that starts by hand chose to offer it on pages. The list now also leaves everything out while automation is off for the space, where a press did nothing.
- **D200. The run acts as the rule's account; the person who pressed is only who started it.** So a press never does more than the holder of the rule allowed, whatever the writer of the page put around the button. The writer chooses the words, not what happens. To keep the words from misleading, the name of the rule stands beside the button when it differs from them. The people who see it could read that name in the More menu already.
- **D201. Everything that stops a press gives a reader one answer, `404`:** no such rule, a rule that is off or paused, one that starts another way, one of another space, automation off. Only someone who may manage the rule is told that it is off (`409 rule_off`) or that someone else holds it. What stays readable is the text itself: the id of the rule and the words are in the document, as every setting of a block is.
- **D202. One press runs the rule once.** The browser gives each press an id. The server makes the id of the event from the rule, the page, the person and that id, looks for its run under the lock of the rule, and answers a repeat with the run it already made. The id of the browser is never the event's id by itself, so nobody can claim the event of another. The run counts as one against the limit of the hour.
- **D203. The answer of a press says what became of it.** `POST /rules/{id}/run` answers `202` with the run and its state, where before it said nothing, also when the rule had just reached its limit. The new `GET /rules/{id}/runs/{run}/outcome` gives the person who started a run by hand its state and nothing else: `queued`, `running`, `done`, `partly` (it ended, and a step was left out or failed, or a sweep stopped before the end of its scope: at a limit, or because its rule was switched off or changed), `skipped` or `failed`. Why stays in the run log, for those who manage the rule. The browser says that the rule is running once the server took the press, not before. It asks once a second for at most 15 seconds, then says that the rule is still running. The outcome is `404` once the person cannot see the page any more, because the rule or someone else deleted, restricted or moved it, or once the rule is gone, and on a node of the previous release, which does not know the question. The run may not have ended by then, so the message says only that the person can no longer see its result. The More menu uses the same, so it no longer says that a rule runs when it does not.
- **D204. The button works in one place: the page as it is read.** That is the page itself and the start screen that shows it. In the editor the writer sees the button and cannot press it, because the run would act on the published page and not on the draft. In a version, a comparison, a preview, a presentation, a template and a page that is read for review only, it is not drawn. In text shown from another page (an excerpt, an embedded page, a synced block) it is not drawn: the rule was offered on the page it stands on, and would otherwise act on the page around it.
- **D205. Nothing outside gets a button.** A public site, an HTML or PDF file and a printed page leave it out, and Markdown keeps its line for a dynamic block, without the words or the rule. The words are not in the search text: a snippet would show them to people for whom there is no button. A released page always shows "This part is not available here", as it does for a page from a template. A rule of the draft space does not reach the published space. A rule of the instance can, and its button is left out as well: keeping it there is a wish for later.
- **D206. A writer sees why there is no button:** no rule chosen, the rule is off or paused, automation is off here, or the rule cannot be used here, which covers one that is gone, one of another space and one that starts another way. The first says something of a rule to people who may not manage it, so the server names only whether it is off, by its id, to those who may edit the page, and only for rules that start by hand and reach the space. In a template there is no page to ask about: the block is not offered there, and one that is there shows its words.
- **D207. Load.** A page without a button asks nothing more. With one or more, the page asks once for its list, which the More menu shares. The editor of a page asks once for the writer's list, while automation is on. A press is one transaction, and at most 15 questions about its outcome follow, each one read by key.
- **D208. A press is judged by its page as it is when the run starts, and takes the rule before the page.** (Decided on the product owner's behalf on 2026-12-28, after the review of this wave.) The transaction of a press locks the rule's row first, as D189 orders it, then the page's row (`FOR SHARE`), and then asks again whether the person sees the page and which space it is in. So a page that was hidden or moved to another space while the press waited is not acted on, and a move that is under way is waited for. Nothing that locks a page goes on to lock a rule: a move takes the spaces and their pages, and the purge of a space takes its rules before its pages (D195). So the two never wait for each other in a circle. Presses on one page do not wait for each other's page lock, because it is shared; a publish or a move waits only for as long as a press takes to write its run. Hiding a page after that moment stops nothing that has started: the run is that of the rule's account, whose rights are asked again at each step.
- **D209. A press over the limit of the hour is refused and never pauses the rule** (`429 rule_at_limit`, with a plain message), from the button and from the More menu. Pausing guards against a rule that runs away; a person who presses is no such thing, and could otherwise switch the rule off for everybody. A start by an event keeps the pause. The two are counted apart, each against the limit the administrator set: presses do not count in the hour of the events, so nobody can bring a rule to its pause by pressing it, and events do not use up the presses. What a pressed rule changes can still start another rule by an event, and that rule pauses at its own limit, as intended. The usage screen follows this: the most runs in one hour leaves presses out, and the number of runs holds them. One person may also start one rule by hand at most ten times an hour, and never more than half of the limit of the hour (`429 too_many_presses`), so that others can start it too; with a limit of 1 that is one time. A press whose run did nothing counts for its person as well. A repeat of a press that started a run is answered with that run, also at the limit.

## Questions for the product owner

1. **Before or after 1.0?** **Answered by the product owner on 2026-12-07: before 1.0, all the AU waves.** The question as asked: automation is an experimental part that starts off, so it cannot hold 1.0 back (ADR-043). Recommended then: after 1.0, as the roadmap had it. If you want automation to work well in 1.0 even while experimental, the waves that matter most are AU1 (the editor), AU2 (the rule's screen with Runs), AU4, AU5 and AU13 (one rule over a space) and AU8 (the guard for dangerous steps), about 45 hours together.
2. **Which waves are a must for 1.0, if any?** **Answered by the product owner on 2026-12-07: all of AU1 to AU13; AU12 still waits for SG5.** The question as asked: recommended then: none is a must. If you choose some, take the six of question 1 and leave AU3, AU6, AU7, AU9 to AU12 for after.
3. **A visible remove button on cards?** Recommended: no, as D7 decided: Delete, the context menu and Remove on a placeholder's list. A button on each card adds a target to every card and a second way to do one thing. Say so if you want one anyway.
4. **Should the wheel zoom only with Ctrl held?** Recommended: no, as you asked (D5). The cost: on a touchpad, two fingers then zoom too, rather than scroll. If that bothers you, Ctrl with the wheel to zoom is the other choice.
5. **The numbers of a sweep** (D3): 10,000 pages and 1,000 actions per run. Large enough for your spaces? Recommended: yes, until the measurement of AU13 says otherwise.
6. **Secrets only in a session** (D19): a script cannot make its own webhook secret. Recommended: keep it so. The alternative is a route for tokens that shows a secret once to a script.
7. **Dangerous steps** (PLT-177, D12): is the list right, and is a dry run in the last 24 hours the right demand? Recommended: yes.
8. **Unsigned addresses:** should the old addresses stop working at some release, after a warning in the administration? Recommended: not before 1.0. They keep working, and their screen nudges toward a signed one.
9. **Set a property** (asked in the brief of this study): pages have no properties yet, so the action waits for them. Should a rule instead be able to change a value in a page's page facts, which edits the text of the page? Recommended: no; wait for properties (DOC-120).
10. **The order of the waves.** Every planned line can start as early as before or earlier (see "Waves"), but the waves now have other names, and the Automation screen of the former AU1 is now AU3. Is that order right? Recommended: yes, with AU1 and AU4 first, because they answer points 1 to 3 of your test.

## Acceptance criteria

- [ ] Every line of the table "Every planned line, and where it lands" is in the lines of exactly one wave in the roadmap, and nothing that works today stops working: Find pages, the incoming addresses already handed out, the form while `rule_cards` is off, and the holder rules.
- [x] AU1: a placeholder, a condition and an action can be removed from the keyboard and by Remove on a placeholder's list; a card can be dragged with a mouse and on a touch screen, and Escape cancels; the wheel and a pinch zoom around the pointer between 20 and 200 percent, and Fit shows the whole chain; Undo and Redo reverse and repeat every change; axe finds nothing from 50 to 150 percent, with a menu open and while a card is dragged.
- [x] AU2: a saved rule has the tabs Rule, Runs and Settings, each with its own address; the Runs tab shows each step of a run, and never a title the viewer may not see.
- [x] AU5: a *for each* step can be added from the add menu, takes one of its five sets with the fields of that set, and holds conditions and steps in an arm drawn off the main line; a card can be dragged and moved with Move up and Move down into and out of the arm, never a *for each* or Find pages into it; a problem inside an arm shows on the inner card; the rule saves and reloads as the server judged it; axe finds nothing at 360 pixels, from right to left and at 20 and 200 percent.
- [ ] AU4 and AU13: the rule "on a schedule, for each page of this space, if it has the label *archive*, archive it" archives every visible page with that label, over several runs if needed, never acts twice on a page after a crash, and never sees a page its account cannot.
- [ ] AU7: every field that takes values has the picker, with a search, a filter by kind and groups under what gives them; a placeholder that does not exist is a problem beside its field and the rule cannot be switched on; a value of something the account of the rule may not see (a comment for editors, the name of a person without the permission to view profiles) is never filled in and the step is skipped without saying what it was.
- [ ] AU8: a rule with a dangerous step cannot be switched on without its holder's fresh dry run and confirmation, through the screen, the API or MCP.
- [x] AU9: an unsigned, wrongly signed, late, repeated, too large or too frequent call starts nothing and pauses nothing; a body value never chooses what a step acts on.
- [x] AU10: an outgoing call is signed, never reaches the instance's own address or a non-public one, and leaves no secret or body in any log.
- [x] AU11: a rule has a description, labels, who may change it and a failure notice; a take-over needs a reason that only the audit log keeps; a change by a manager the holder allowed leaves the rule off and tells the holder; a run that fails tells its owner as the rule says; the new triggers start rules and an older node runs none of them.
- [ ] Each wave's mutation lines are in `scripts/mutation-check.sh`, and each wave's routes are in `docs/api/routes.txt` with their scope.

## How the product owner tests it

When AU1, AU2, AU4, AU5 and AU13 have landed:

1. Turn on Automation and Rules as a chain of cards. In a space, open Settings, Automation, Create rule.
2. Choose "On a schedule", every day. Press the plus, choose Condition, then press Delete: the empty card goes away. Press Ctrl Z: it comes back. Press Delete again.
3. Add the condition "Has the label" *archive* and the action "Archive the page". Both cards warn. Open one: the warning has the button "Run this for each page of the space". Press it: the warnings are gone, and the two cards sit in an arm under "For each page of this space".
4. Drag the archive card above the condition with the mouse: a line shows where it goes. Press Escape before letting go: it goes back.
5. Turn the mouse wheel over the canvas: it zooms around the pointer. Press Fit: the whole rule shows.
6. Press Save and switch on: a dialog says that archiving is dangerous and how many pages the test run found. Confirm.
7. Open the tab Runs after the next run: the run shows how many pages it looked at and archived. Open the row: each step with its counts.
8. Open the tab Settings: where it acts, as whom, and (after AU9) the incoming address with its secret.

## Provenance

Own design, in our own words, from:

- The product owner's feedback of 2026-12-06 on the screen of a rule. A screenshot was looked at; it is not in the repository.
- The code on `main` at `724fae0c` (named under "Current state") and specs 015, 033, 068, 074, 091, 092, 093, 096, 105 and 110.
- Blueprint 03 chapter 12, blueprint 04 (ARC-233, ARC-238), blueprint 08 (`05-waves-to-1-0.md`, the roadmap lines on DQL, flows and connectors), and the design standard.
- **Standard Webhooks specification** v1.0.0, `https://github.com/standard-webhooks/standard-webhooks/blob/main/spec/standard-webhooks.md`, read 2026-12-06: the headers, the signed content `id.timestamp.payload`, `v1,` with HMAC-SHA256, `whsec_` secrets of 24 to 64 bytes, several signatures during a rotation, a timestamp tolerance and ids kept as idempotency keys against replay, constant-time comparison, and routing calls past internal addresses.
- **OWASP Server-Side Request Forgery Prevention Cheat Sheet**, `https://cheatsheetseries.owasp.org/cheatsheets/Server_Side_Request_Forgery_Prevention_Cheat_Sheet.html`, read 2026-12-06: allow-lists where possible, only public addresses after normalising mapped addresses, the check at connect time against DNS rebinding, no redirects, only http and https, and network controls.
- **RFC 2104** (HMAC) and **RFC 6901** (JSON Pointer), by name.
- **WCAG 2.2**, success criteria 2.1.1, 2.4.11, 2.5.7, 2.5.8 and 4.1.3.

No other product's automation, its screens, texts or design was consulted.
