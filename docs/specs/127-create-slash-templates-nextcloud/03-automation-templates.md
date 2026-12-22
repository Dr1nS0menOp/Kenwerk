# 127.3: Templates of rules

Part of [spec 127](../127-create-slash-templates-nextcloud.md). Lines: PLT-033, PLT-086 to PLT-088, PLT-121 to PLT-124, PLT-177, PLT-178, PLT-184, and the new lines PLT-190 to PLT-195.

## The request

The product owner asked on 2026-12-20 for a gallery of rule templates, as the other wiki has one: grouped by what a rule is for, with a search and filters by category, app and trigger, and with templates made from Kenwerk's own triggers, conditions and actions.

## What exists already

**A gallery exists.** Wave AU3 of spec 121 built it (PLT-121 to PLT-124) and wave AU11 added templates (PLT-086, PLT-088). It is the tab **Templates** of the Automation screen of a space (`/spaces/:key/settings/automation/templates`) and of the administration (`/admin/automation/templates`): a tinted band with a heading and one sentence, then a search and filters by category and by trigger, all kept in the address, then one section per category, each a grid of equal cards (`.template-card` in `design/automation.css`), and the Create rule split button links to it too.

The product owner may not have seen it because the whole Automation screen exists only while the experimental part **automation** is on, and a template opens in the chain of cards only while the experimental part **rule_cards** is on (otherwise it saves a rule at once, switched off, in the older form). Both start off on a new installation today (ADR-043). The product owner decided on 2026-12-20 that both start on (question 7, D28 of spec 127): wave AT1 changes their defaults for a new installation, and an instance where an administrator turned them off keeps its choice.

What it holds today (`RULE_TEMPLATES` in `web/src/views/rule-definition.ts`, sections in `web/src/views/automation/templates-model.ts`): **11 templates in two sections**, *Keep order* (6) and *Keep people informed* (5).

| Key | Section | Trigger | Steps |
|---|---|---|---|
| remindOwner | Keep order | every week at 09:00 | find pages unchanged for 365 days; notify their owner |
| labelNew | Keep order | page published | add the label *new* |
| askReview | Keep order | status of a page changed | notify the owner |
| archiveInactive | Keep order | every week | find pages unchanged for 365 days; archive them |
| replaceLabel | Keep order | every week | find pages with a label; remove it; add another |
| restrictOnMove | Keep order | page moved | restrict viewing to a group |
| tellOnPost | Keep people informed | blog post published | notify the owner |
| manyComments | Keep people informed | page commented | notify the owner |
| newOwner | Keep people informed | every day | for each page whose owner is disabled: set a new owner |
| ownerOnMove | Keep people informed | page moved | set the owner |
| labelByPeople | Keep people informed | page published, by chosen authors | add a label |

**What it lacks:**

1. Only 11 templates in two sections, and none for half of the triggers: nothing starts from a group, a space, a folder, a database, an incoming call, a manual run, a task, a file, a mention or a schedule over a scope.
2. **The catalogue lives in the browser only.** The server stores only the key a rule came from (`from_template`, migration 0105). An API client or an assistant cannot list the templates or start from one, which breaks the rule that every feature is reachable through the API (ADR-059, item 6; PLT-184).
3. The search looks at the title only. The app filter of PLT-122 is not drawn, since no app exists.
4. Nothing on a card says that a template holds a dangerous step, although such a rule can only go on after a test run (PLT-178).

So this part extends what is there. It adds no second gallery.

## The templates

**39 templates in six sections: the 11 of today, kept as they are, and 28 new.** 32 of them use only triggers, conditions and actions that exist today; 7 need something new, which is named in the table and listed at the end. "Existing parts" in the tables is a judgement made by reading the catalogue, not a proof: wave AT1 proves it with a test per template that its definition passes the server's check and runs on test data. Three are the least certain and are checked first: 22 (whether the page-deleted trigger still knows the owner of a page in the trash), 26 (whether the group condition applies to a group trigger) and 32 (whether a comment can be added to a database item). One that fails moves to AT2 with what it needs. They were made from Kenwerk's own catalogue of 33 triggers, 16 conditions and 25 actions (`internal/automation/definition.go`, `foreach.go`, `dangerous.go`), starting from the triggers that no template used yet; no template is a rewording of another product's.

The sections, in this order (PLT-191): **Keep order**, **Work together**, **Keep people informed**, **Other tools**, **Care and safety**, **With AI**. *With AI* shows only while an AI connection is set up and on ([127.1](01-create-menu.md#write-with-name-plt-185-to-plt-189)), as PLT-124 leaves out what is not set up. A template whose trigger only a rule of the instance hears (a group, a new space) shows only in the administration's gallery; one that needs a space shows only in a space's gallery.

"Choose" in a step means the template leaves that choice to the person, and the rule screen marks the step until it is made (PLT-088). Steps marked **dangerous** are those of PLT-177. Values in braces are existing values of the value picker (`internal/automation/values.go`), except where marked new.

### Keep order (11)

| # | Key | What it does (own words) | Trigger | Conditions | Steps | New? |
|---|---|---|---|---|---|---|
| 1 | remindOwner | Tells owners about pages that have not changed for a year | every week, 09:00 | | find pages unchanged 365 days; notify owner | exists |
| 2 | labelNew | Labels every new page *new* | page published | | add label *new* | exists |
| 3 | askReview | Asks the owner to look when a page's status changes | page status changed | | notify owner | exists |
| 4 | archiveInactive | Archives pages unchanged for a year | every week | | find pages unchanged 365 days; archive (**dangerous**) | exists |
| 5 | replaceLabel | Replaces one label with another everywhere | every week | | find pages with a label (choose); remove it; add another (choose) | exists |
| 6 | archiveLabelled | Archives every page that someone labelled *archive*, across the whole space, each night | every day, 02:00 | | for each page of this space with the label *archive*: archive (**dangerous**, a sweep) | existing parts |
| 7 | reviewOnPublish | Sets a review date half a year ahead on every new page | page published | | set review in 180 days | existing parts |
| 8 | markOutdated | Marks pages that nobody touched for a year as outdated, and tells their owners | every week, 09:00 | | for each page not active for 12 months: set status *Outdated*; notify owner | existing parts |
| 9 | labelMeetingNotes | Labels pages whose title says they are meeting notes | page published | title contains *meeting* (choose the word) | add label *meeting-notes* | existing parts |
| 10 | fileMeetingNotes | Moves new meeting notes under the page that collects them | page published | has label *meeting-notes* | move below a page (choose; **dangerous**) | existing parts |
| 11 | closeCommentsArchived | Closes comments on a page when it is archived | page archived | | close comments | existing parts |

### Work together (8)

| # | Key | What it does | Trigger | Conditions | Steps | New? |
|---|---|---|---|---|---|---|
| 12 | newOwner | Gives pages of people who left a new owner | every day, 09:00 | | for each page whose owner is disabled: set owner (choose; **dangerous**) | exists |
| 13 | ownerOnMove | Gives a moved page a new owner | page moved | | set owner (choose; **dangerous**) | exists |
| 14 | labelByPeople | Labels pages written by chosen people | page published | the author is one of (choose) | add label (choose) | exists |
| 15 | approvalOnLabel | Asks for approval when a page is labelled *needs-approval* | page labelled | has label *needs-approval* | ask for approval, with a line of text | existing parts |
| 16 | watchBranch | Makes a chosen person watch every new page under a page | page published | below a page (choose) | add watcher, a person (choose) | existing parts |
| 17 | checklistOnRequirements | Adds a comment with a checklist to new pages labelled *requirements* | page published | has label *requirements* | add comment (text with the checklist) | existing parts |
| 18 | weeklyMeetingPage | Starts the page for this week's meeting from a template every Monday | every week, Monday 08:00 | | new page from a template (choose), titled *Team meeting {run.date}* | **new value** `run.date` |
| 19 | reviewDueTask | Gives the owner a task when a page's review date has come | **new trigger** review date reached | | assign a task to the owner: *Review {page.title}* | **new trigger** `page.review_due` |

### Keep people informed (8)

| # | Key | What it does | Trigger | Conditions | Steps | New? |
|---|---|---|---|---|---|---|
| 20 | tellOnPost | Tells the owner when a blog post is published | blog post published | | notify owner | exists |
| 21 | manyComments | Tells the owner about each new comment | page commented | | notify owner | exists |
| 22 | tellOwnerDeleted | Tells the owner when someone deletes their page | page deleted | | notify owner: *{page.title} went to the trash* | existing parts |
| 23 | tellOwnerArchived | Tells the owner when someone archives their page | page archived | | notify owner | existing parts |
| 24 | readyForReview | Tells a group when a page's status becomes *Ready for review* | page status changed | has status *Ready for review* | notify a group (choose) | existing parts |
| 25 | openTasksWeekly | Reminds owners of pages that still hold open tasks | every week, Monday 09:00 | | for each page with open tasks: notify owner | existing parts |
| 26 | welcomeMember | Welcomes a person who joins a group | person added to a group (instance) | the group is (choose) | notify **the person of the trigger** | **new recipient** `person` |
| 27 | mailSpaceArchived | Mails a group when a space is archived | space archived | | e-mail a group (choose; **dangerous**) | existing parts |

### Other tools (5)

| # | Key | What it does | Trigger | Conditions | Steps | New? |
|---|---|---|---|---|---|---|
| 28 | sendPublished | Sends every published page to another system | page published | | call a webhook (choose the address; **dangerous**) | existing parts |
| 29 | chatOnBranch | Posts to a chat room when a page under a page changes | page edited | below a page (choose) | post to chat (choose; **dangerous**) | existing parts |
| 30 | incomingNotice | Turns a call from another system into a notification | incoming call, with the field *summary* | | notify a group (choose): *{hook.summary}* | existing parts |
| 31 | sendToChatByHand | Lets readers send a page to a chat room with one press | run by hand from a page | | post to chat: *{page.title}* (choose; **dangerous**) | existing parts |
| 32 | newDatabaseNote | Asks for a description of every new database | database created | | add comment: *Say what each column holds.* | existing parts |

### Care and safety (5)

| # | Key | What it does | Trigger | Conditions | Steps | New? |
|---|---|---|---|---|---|---|
| 33 | restrictOnMove | Restricts a moved page to a group | page moved | | restrict viewing to a group (choose; **dangerous**) | exists (moves here from Keep order) |
| 34 | restrictConfidential | Restricts a page to a group when it is labelled *confidential* | page labelled | has label *confidential* | restrict viewing to a group (choose; **dangerous**); notify owner | existing parts |
| 35 | guestEditTellsOwner | Tells the owner when a guest changes a page | page edited | the editor is in a group (choose the guests' group) | notify owner | existing parts |
| 36 | refusedFileAlert | Tells a group when the virus scanner refuses a file | **new trigger** file refused by the scanner | | notify a group (choose) | **new trigger** `attachment.scan_rejected`; needs the virus scanner (spec 111) |
| 37 | starterPagesInNewSpace | Puts a starting page into every new space | space created (instance) | | new page from a template (choose) in **the space of the trigger** | **new target** for *new page from a template* |

### With AI (2, only while AI is set up)

| # | Key | What it does | Trigger | Conditions | Steps | New? |
|---|---|---|---|---|---|---|
| 38 | summariseMeetingNotes | Mails a short summary and the tasks of new meeting notes to a group | page published | has label *meeting-notes* | **ask the AI to summarise** the page; e-mail a group with *{ai.text}* (**dangerous**) | **new step** `ai_summarise`, **new value** `ai.text` (PLT-087) |
| 39 | labelByAI | Adds the label the AI finds best | page published | | **ask the AI for a label** from the space's labels; add label *{ai.label}* | **new step** `ai_label`, **new value** `ai.label` (PLT-087) |

The third template of PLT-087 (offer a database when a page holds a plan) waits: it needs a step that offers rather than acts, which does not exist (D16 of spec 127).

The texts in the tables are the meaning; the words of each template's title and description are written once in `en.json` in the wave, in sentence case, as every other text.

### What the templates need that does not exist

| Need | For | What it is | Wave |
|---|---|---|---|
| Trigger `page.review_due` | 19 | A page's review date (`set_review`) has come; a daily periodic task gives one event per page whose date passed since its last run (the wave checks whether the deadline task of `internal/pages/deadlines.go` can carry it) | AT2 |
| Trigger `attachment.scan_rejected` | 36 | The scanner (spec 111) refused a file; from the outbox event `attachment.scan_rejected` that the scanner already writes | AT2 |
| Recipient `person` | 26 | The person the trigger is about (`person.*` of the value catalogue), for group and mention triggers | AT2 |
| Value `run.date` | 18 | The day the rule runs, as 2026-12-21, in the instance's time zone | AT2 |
| Target "the space of the trigger" | 37 | *New page from a template* in the space a `space.created` event names, for rules of the instance | AT2 |
| Steps `ai_summarise` and `ai_label`, values `ai.text` and `ai.label` | 38, 39 | Ask the AI connection, as the rule's account, using only what that account may read (PLT-045, PLT-104), with the AI's audit and limits | AT3, after CR4 |

## How a template becomes a rule

The behaviour of PLT-088 stays, and three things are added.

1. **Choosing a card** opens the chain of cards with an **unsaved** draft, its name and description from the template, and every step that needs a choice marked (exists). The draft is the person's own: nothing is stored until Save.
2. **A template with a dangerous step** shows, above the canvas, an information `Notice`: "This rule has steps that change or send things. It can be switched on only after you test it." (PLT-194). Its card says **Dangerous** in words, in the existing `.danger-word`, after its tiles; the card's name for screen readers already lists the steps and now adds the word.
3. **Save** stores the rule **switched off**, as every new rule (exists). For a template, the saved screen opens on the **Runs** tab with **Test this rule** in focus, so the first thing offered is the dry run (`POST /api/v1/rules/{id}/test`), which changes nothing (exists, `Service.Test`). A dry run needs a saved rule, which is why the order is save, then test, then switch on; the draft itself cannot be tested, and the rule stays off until then.
4. **Switching on** a rule with a dangerous step needs the holder's own fresh dry run and confirmation (PLT-178, exists). A rule with only safe steps can be switched on without a test, as today; the screen still offers the test first.

Through the API (PLT-190): `GET /api/v1/rule-templates?scope=space|instance` lists the templates with key, section, trigger, step types, what it needs, whether it is dangerous and its title and description in the asker's language; scope `automation:read`, or whatever scope the rule routes use today (the wave checks `docs/api/routes.txt`). `POST /api/v1/spaces/{id}/rules` and `POST /api/v1/admin/rules` accept `{from_template, choices}` without a `definition`: the server builds the definition from its own catalogue, fills in the choices given, and saves the rule switched off; choices left out are problems of the rule, as in the screen. MCP reaches both through `call_api`; no tool of its own is added, since rules have none (D17 of spec 127).

So the catalogue moves to the server: one Go list in `internal/automation/templates.go`, with a test that every template's definition passes `Definition.Problems` with its choices filled in by test values, and with no problem left except the marked choices. The web app reads it from the route instead of `RULE_TEMPLATES`, so the screen, the API and MCP see the same list. The keys of today stay, so `from_template` of stored rules keeps its meaning.

## The gallery screen

It stays the screen of PLT-121 to PLT-123, with the same frame, band, `.template-card` and tokens; nothing in its look changes, and its design pictures change only where content grows. Changes:

- **Six sections** (PLT-191), each under its bold heading, in the order above; empty ones are not drawn.
- **Search** (PLT-192) matches words of the title, the description and the names of the trigger and steps, word by word as in [127.2](02-slash-commands.md#priority-1-in-detail-wave-sl1), so *chat*, *archive* or *group* find what holds them.
- **Filters** stay one row of the search and buttons, as today: **Section**, **Trigger**, and **Tool** (PLT-193). Tool is drawn once there is more than one value: *Kenwerk* (every template), *Webhooks* (the templates that call or are called by another system) and, when connected, *Nextcloud* ([127.4](04-nextcloud.md)) and *AI*. A filter lists only values some offered template has.
- **No result** shows one muted sentence and a button that clears the search and filters.
- **Cards** keep their tiles and title; a dangerous template adds the word (above). Six to a row on a wide screen, as today.
- **Keyboard and screen readers** stay as built: the search and each filter in the Tab order, each card one link with its name, the sections as headings.

## Permissions and audit

Unchanged. Seeing the gallery needs what the Automation screen needs (`space.automation` in a space, an administrator for the instance). Creating a rule from a template is creating a rule: `rule.created` with `from_template`, and the guard of PLT-178 for switching on. The new triggers fire only for rules whose account may see the page or file (spec 092); `attachment.scan_rejected` names the file only to an account that may see it, and a scanner's verdict text never enters a value (it may hold the file's name from inside an archive).

## Load budget

| Part | Budget |
|---|---|
| The gallery | one request; the catalogue is a constant in the binary, so no statement beyond the session and the capability check |
| Creating from a template | as creating a rule today |
| `page.review_due` | one indexed query every 65 minutes for at most 50 pages whose review date passed and were not told of, and one event per such page (D62). The event also serves the owner's reminder, so the task runs whether or not a rule listens |
| `attachment.scan_rejected` | one event per refused file, from an outbox event that exists; refusals are rare |
| `run.date`, the recipient `person`, the target space | one read of the instance's time zone for `run.date`, and the permission checks of the recipient as for any message |

None of this adds work per page view, so 4x more people leave it as it is.
