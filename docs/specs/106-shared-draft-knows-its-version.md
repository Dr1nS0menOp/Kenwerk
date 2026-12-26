# 106: The shared draft knows which version it agrees with

Status: built
Phase: before 1.0 (waves DV1 and DV2), a check asked for on 2026-11-30; wave FX29 added what the server remembers (D15 to D18)

## Problem

PAG-023 promises that a person who publishes after someone else published in between is told, and chooses: compare, keep editing, or publish anyway. ARC-131 keeps that promise on the server with `base_version`.

With the editing service installed, a page has one shared draft (COL-092). Spec 015 let the conflict dialog go away for such pages, because the people typing together all write into the same document, so a publish by one of them holds the work of the others. That reasoning holds for people in the shared draft. It does not hold for a version that arrives another way: a publish through the API or by an assistant (`update_page`), a restore from the history, a ticked task, a rename, a rule. Such a version is not in the shared draft, and the shared draft is kept between visits. Before this spec, the editor published a shared draft with `overwrite` always on, so the next Publish from the shared draft replaced such a version, also days later, without the choice PAG-023 promises.

Spec 105 (suggest mode, planned) already decided how it must be (section 2.8, D25): a version that arrives another way does not touch the working text, the shared draft notes the version it last agreed with when it is first filled and at every publish, and Publish compares. This spec builds that part now, for every shared draft, with or without proposals.

## Study

### What exists

| Part | Where | Before this spec |
|---|---|---|
| The conflict check | `internal/pages/versions.go`, `Publish` | Refuses with `409 version_conflict` when the head is not `base_version`, unless `overwrite` |
| The shared draft | `collab/server.mjs`, `internal/collab`, table `collab_documents` | Yjs state kept through the API; one browser fills it once with the published page; never reset |
| Publishing it | `web/src/views/edit.tsx` | `base_version` the version the editor was opened at, and `overwrite` always on |
| After a publish | `internal/httpapi/handlers_collab.go`, `publishedTogether` | Names the people who took part; called for every publish through the route, also from a script (until wave DV2, D12) |
| A scheduled publish | `internal/pages/schedule.go` | Published the person's private draft, else the current text, with `overwrite` on (until wave DV2, D7, D8) |

### Every way a version arrives without the editor

All of them go through `appendVersion` and raise the head that `Publish` compares with: a publish through the API, MCP's `update_page`, a restore from the reading view (`POST …/versions/{n}/restore`), a ticked task (`POST /tasks/{id}/done`, spec 010 D8), a rename (`PATCH /pages/{id}`), a rule (`internal/automation`), a scheduled publication, and the import, which publishes only into the pages it makes. So the server half was already right: a publish that names the version it builds on is refused when another version came in between. The editor of a shared draft did not name it, and asked to overwrite.

### Where the number can live

| Option | For | Against |
|---|---|---|
| **A. In the shared draft itself**, an entry of its `meta` map, written by the browser that fills it and by the browser whose publish made the version | It travels with the text, to every browser in the draft and through the store, and survives the service and the API restarting. The service needs no change (ARC-113) | A client with edit rights can write any number into it |
| B. A column in `collab_documents`, set by the API | The server holds it | The API does not know which version a browser filled the draft from, so a version that arrives between loading and the first store would be agreed with by mistake; and `publishedTogether` cannot tell a publish of the shared draft from one by a script |
| C. Reset or fill the shared draft again at every outside version | People see the new version at once | Throws away what people typed, which COL-090 and spec 105 D25 forbid |
| D. The version the editor was opened at | Nothing to store | A shared draft opened again after the outside version agrees with it by mistake: the loss stays |

## Behaviour

1. **Filling.** The browser the service names to fill a new shared draft notes the version of the text it fills it with, in the same step as the text and the title.
2. **Publishing.** Publish from a shared draft sends the noted version as `base_version`, and asks to overwrite only when the person chose **Publish anyway**. When the server answers `version_conflict`, the editor shows the choice of PAG-023: compare, keep editing, publish anyway. When the publish succeeds, the browser notes the new version in the shared draft, and every browser in it gets the number.
3. **Nothing else changes.** People typing together still publish without a dialog when nobody published in between, as spec 015 says. The shared draft is not touched by a version that arrives another way (spec 105, D25): the person who keeps editing can restore that version into the draft from History (PAG-089), or publish anyway.
4. **A shared draft from before this spec** noted no version. Its first Publish on a published page asks once; after that the number is noted.
5. **A scheduled publish (wave DV2).** At the due time Kenwerk publishes the text of that moment (PAG-026): the shared draft when the page is edited together, else the person's draft, else the head. It builds on the version that text agrees with and never overwrites: when a version arrived since, nothing is published, the schedule ends, the draft stays, and the person is told why. Someone else's publish before the due time ends the schedule, as spec 011 says, and the person who scheduled is told.
6. **Who a version names (wave DV2).** Only a publish of the shared draft names the people who typed there (COL-092), and starts their list anew. A publish through the API, by a token or an assistant, names nobody from the shared draft and leaves the list for the next publish of it.
7. **A failed publish from a shared draft (wave DV2)** saves no private draft, whatever the reason, also when the editor is left.

8. **A number that was never noted (wave FX29).** The browser that published can go before it notes the number: a reload, a closed tab, a lost network. The next publish of the shared draft then still builds on that version, when the draft holds everything the version was made of. A version made any other way asks as before.

## When the browser that published is gone (wave FX29)

Every publish of the shared draft, and every store by the service, says which changes the draft holds: its Yjs snapshot, which counts the changes of each browser and lists the deleted ones, and holds no text. The server keeps the number and the snapshot of the last version it made from the shared draft, in the transaction of that version. When a publish of a shared draft names an older version, the server takes the remembered one in its place if, and only if, the snapshot of the draft holds the whole remembered snapshot. The check on the head follows as before.

| Option | For | Against |
|---|---|---|
| **A. The server remembers what its last version of the shared draft was made of, and compares** (chosen) | Right whatever happened to the browser, the service or a node; one row per page; covers schedules and live documents | A migration, and about 100 lines that read a Yjs snapshot |
| B. The server marks a version as made from the shared draft, and a publish passes over marked versions | Smallest | Wrong when the socket of a browser was down while its publish went through: its words are only in the version, and the next publish of the others would remove them unasked |
| C. The API tells the service to note the number | No change to the check | Lost when the service is down, restarts, or does not hold the page; and it notes the number in the case of B too |
| D. The API compares the text of a store with the text of the version | No snapshot | Whoever types on makes the two differ, so the common case would still ask |

## Scheduled publishing and the shared draft (wave DV2)

### What was found

| Gap | Before wave DV2 |
|---|---|
| A version made between scheduling and the due time | Replaced in silence: `publishDue` published with `overwrite` and the current version as its base, with or without the service. A rename, a restore, a ticked task or a rule in between was lost |
| The text of a page edited together | Not the shared draft: the API kept only its Yjs state, so the schedule published a private draft of the person (one from before the service, or a stray one) or the current text again |
| Telling the person | `page.schedule_failed` went to the outbox, and nothing turned it into a notification, so the person of spec 011 D16 was never told |
| A colleague's publish before the due time | Ended the schedule (spec 011), and the person who scheduled heard nothing |
| Who a version names | Every publish through the route named the people of the shared draft and cleared their list, also a script's or an assistant's |
| A publish refused for another reason than a conflict | Marked the draft as changed, so leaving the editor saved a private draft beside the shared one |

### What a due schedule publishes

| Option | For | Against |
|---|---|---|
| **A. The API keeps the text and the noted version the service sends at every store** (chosen) | The service already sends the text, which passes the gate; the schedule works while the service is down; testable in Go | One more column written per store |
| B. Ask the service at the due time | Nothing more stored | The schedule then depends on the service running, and the service gains a route that turns state into text |
| C. Publish the private draft or the current text, as before | No change | Publishes the wrong words or nothing new, while spec 105 section 2.8 says the working text of that moment |

### When the head moved since it was scheduled

| Option | For | Against |
|---|---|---|
| **A. Publish nothing, end the schedule, keep the draft, tell the person why** (chosen) | The choice of PAG-023, made when the person comes back to Publish; no screen changes | The person schedules again |
| B. Keep the schedule as failed | The mark stays | A new state and a mark on the page, so a screen and pictures, and a schedule that fails every minute |
| C. Publish anyway | Publishes on time | The silent loss this spec forbids |

## Through the API

`POST /api/v1/pages/{id}/publish` keeps `base_version` and `overwrite` as ARC-131 describes; the editor now sends them for shared drafts as it does for private ones. Since wave DV2 it also takes `shared_draft` (default false): the editor sets it when it publishes the shared draft, and only then does the version name the people who typed there (D12). It is ignored for a token, which can never join a shared draft (spec 067).

Since wave FX29 it takes `snapshot`: the Yjs snapshot of the shared draft (`encodeSnapshot`, version 1) in base64, at most 256 KiB. It is read only together with `shared_draft`, never from a token, and one that cannot be read is refused with `400`. Without it a publish goes by `base_version` alone. The store of the service takes the same field and refuses one that cannot be read with `422`.

The service's `PUT /collab/documents/{id}` takes `base`, what the shared draft noted, passed on as it is; the API reads it as a version only when it is a whole number of zero or more (D4).

A notification of the kind `schedule_failed` carries `failure`: `version_conflict` (a version was made since), `published` (someone else published first, who is its actor) or `refused` (any other refusal, such as lost rights or a shared draft whose text is unknown).

## Permissions and audit

None change. The number is part of the Yjs state the service already stores through the gate (SEC-546), and since wave DV2 the API also keeps it with the text that passed the same gate. A publish that is refused writes nothing, as before. A scheduled publish still runs under the rights of its moment, as the person who scheduled it (spec 011 D16). A failed one is told only to that person, and only while they may see the page.

## Data

The `meta` map of the shared document gains the entry `base`, a whole number. Migration 0086 (wave DV2) gives `collab_documents` the columns `document` (jsonb, the text as it passed the gate) and `base_version` (integer), both empty for a shared draft stored before it. No table points at a person anew.

Migration 0134 (wave FX29) adds the table `shared_draft_versions`, one row per page: `page_id`, `number` and `snapshot`. It goes with the page. `collab_documents` gains `snapshot` and `snapshot_at`; the snapshot counts only while `snapshot_at` is the `updated_at` of the row, because the previous release stores a newer text without it. The `meta` map gains `replaced`, set while an older text stands in the shared draft (D17).

## Load budget

Wave DV1: none. One entry in the shared document, written once per fill and once per publish; no statement more on any path.

Wave DV2: a store writes the text it already received into the same row, in the same statement, so a store of a page of 5 MiB writes up to 5 MiB more; stores come at most once per 2 to 10 seconds per open page. A due schedule reads one row more. A publish ends a schedule with the same one statement, which now returns who scheduled it. No statement is added to reading or typing.

Wave FX29: a publish of a shared draft writes one row more, and reads one row more only when it names an older version than the head. A publish and a store carry at most 256 KiB more, usually a few hundred bytes to a few KiB. Comparing two snapshots takes time in proportion to their size, apart from sorting.

## Acceptance criteria

- [x] AC-1 A version published through the API while the shared draft is open is not replaced by Publish without the conflict choice; Publish anyway then publishes the shared draft (`collab.spec.ts`)
- [x] AC-2 The same for a version restored from the history, and Keep editing keeps the shared draft (`collab.spec.ts`)
- [x] AC-3 The same for a ticked task, when the shared draft was published, left, and opened again after the tick (`collab.spec.ts`)
- [x] AC-4 A colleague who publishes the shared draft is not a conflict for the other person in it, and a person who publishes, leaves and publishes again is not asked (`collab.spec.ts`)
- [x] AC-5 Every way a version arrives without the editor (API, restore, task, rename) makes a publish that builds on the version before answer `version_conflict`, and Publish anyway still works (`TestAVersionMadeAnotherWayIsNeverPublishedOverUnasked`)
- [x] AC-6 The number is noted at the fill and at a publish, reaches other browsers, and is unknown (0) when it was not noted or is not a version number (`shared-base.test.ts`)
- [x] AC-7 A scheduled publish never replaces a version made since (a rename, a restore); the draft and the head stay, the schedule ends, and the person is told why (`TestAScheduledPublishNeverReplacesAVersionMadeSince`)
- [x] AC-8 Editing together, a scheduled publish publishes the shared draft, not a private one, and names who typed it (`TestAScheduledPublishWithTheServicePublishesTheSharedDraft`); a shared draft behind the head is not published (`TestAScheduledSharedDraftBehindTheHeadIsNotPublished`), nor one whose text the API never kept (`TestAScheduledSharedDraftWhoseTextIsUnknownIsNotPublished`)
- [x] AC-9 A schedule ended by someone else's publish is told to the person who scheduled it, and not after their own publish (`TestAScheduleEndedBySomeoneElsesPublishIsTold`)
- [x] AC-10 The API keeps a noted value only when it is a version number (`TestASharedDraftNotesOnlyAVersionNumber`)
- [x] AC-11 A publish through the API or by a token names nobody of the shared draft and keeps their list; the publish of the shared draft names them (`TestOnlyAPublishOfTheSharedDraftNamesItsAuthors`, `shared-base.test.ts`)
- [x] AC-12 A publish from a shared draft that fails for another reason leaves no private draft when the editor is left (`collab.spec.ts`)
- [x] AC-14 A publish of the shared draft is not refused for a version made from that same draft whose number was never noted: after a reload during a publish (`collab.spec.ts`), with several publishes at once, a schedule and a live document (`internal/app/shared_draft_versions_test.go`)
- [x] AC-15 It still asks for a version made another way (a private draft or script, a restore, a rename, someone who overwrites, a token that claims the shared draft, a version this release knows nothing of), and for a version with words or deletions the draft lacks (the same file, `internal/collab/snapshot_test.go`)
- [x] AC-16 The answer to a publish does not take a person who left the editor back to the page (`collab.spec.ts`)
- [x] AC-17 A new page with a private draft, such as one from a template, opens with that text while editing together, and the draft is not offered beside it; that of a published page is still only offered (`collab.spec.ts`)

## How the product owner tests it

With the editing service on: open a page in the editor and type a word. In a second tab, tick a task on that page, or restore an older version from its history. Back in the editor, press Publish: Kenwerk says that someone else published, and offers to compare, keep editing, or publish anyway. Then, with two people in the same draft, let one publish and the other publish after: no question is asked.

For wave FX29: with two people in the same draft, let one press Publish and reload the browser at once. Then let the other type a word and publish: no question is asked, and the page has the words of both.

## Upgrade notes

Nothing to do. A page whose shared draft was made before this release asks once at its next Publish, because that draft never noted a version (D4).

Wave DV2: migration 0086 adds two empty columns. A page scheduled before the update whose shared draft is not stored again before the due time is not published, and the person is told (D9); a version made since a schedule is no longer replaced (D7). Update the service and the application together: an older service sends no `base`, which counts as 0 (D4), and a newer service is refused at every store by an older application.

Wave FX29: migration 0134 runs by itself. Update the service first, as always: it stores without the snapshot on a node that refuses it. While nodes of both releases run, a browser that loaded the new editor and publishes a shared draft through a node of the previous release is refused with `400`; the text stays in the shared draft, and publishing again works once that node is updated. A version made by such a node is not remembered, so the next publish may ask once.

## Decided in wave DV1 on 2026-11-30 on the product owner's behalf, may be overruled

- **D1. The number lives in the shared draft** (option A). It is the only place that is with the text wherever the text goes, and the service stays without business logic (ARC-113). The number protects against a mistake, not against a person: someone with edit rights may publish anything with `overwrite` already, so a client that writes a wrong number only takes its own protection away.
- **D2. The browser whose publish succeeded notes the new number, after the answer.** Noting before the answer would leave a number of a version that may never exist, and a later version of that number would then be agreed with by mistake. The server cannot note it, because `publishedTogether` runs for every publish through the route, also from a script, and cannot tell which came from the shared draft.
- **D3. The conflict dialog comes back for shared drafts, for versions that arrive another way.** This narrows the line of spec 015 "The conflict dialog goes away for pages in shared mode" to the people typing together, as spec 105 (section 2.8, D25) requires. The dialog and its words are those of PAG-023; no screen changes.
- **D4. A number that is missing or not a whole number of zero or more counts as 0.** No published page has version 0, so such a draft asks once before it replaces a version, and a page never published has nothing to replace. Trusting the version the editor was opened at instead would keep every shared draft from before this release open to the loss.
- **D5. Every race ends in a question, never in a silent replace.** A colleague who presses Publish while the number of another publish is on its way is asked, which is true: someone did publish. A number that never reached the service, because the tab closed at once, makes the next Publish ask once.
- **D6. A conflict in a shared draft saves no private draft.** Before, the editor saved the person's own draft on a conflict, which with the service on would start a second draft beside the shared one, offered at the next visit.

## Decided in wave DV2 on 2026-11-30 on the product owner's behalf, may be overruled

- **D7. A due schedule builds on the version its text agrees with, and never overwrites.** A private draft brings the version it was made on, the shared draft the version it noted, and with no draft the head is published again. When the head moved, nothing is published, the schedule ends, the draft stays, and the person is told. This is PAG-023 at the due time: the choice is made when the person comes back to Publish. A schedule kept as failed would need a new mark on the page, so a screen, and nothing in the specs asks for one.
- **D8. Editing together, a schedule publishes the shared draft as last stored.** Spec 105 section 2.8 says scheduled publishing publishes the working text of that moment, and PAG-026 that later edits are included. The API keeps the text and the noted version the service sends with each store, so the schedule does not depend on the service running; typing of the last seconds before the due time may not be in it, as with a private draft that saves after a pause. The version names the people who typed it (COL-092). A private draft of the person is never published while the page has a shared draft.
- **D9. A shared draft whose text the API never kept is not published by a schedule.** That is one stored before this release and not since. Falling back to a private draft or the head would publish words nobody chose; the person is told and schedules again.
- **D10. The person is told by a notification of its own kind,** `schedule_failed`, in the app, with no choice to turn it off, like the answer to an export: it answers something the person asked for. The words say why. It is not mailed: a kind without a choice is not reached by the link that stops all mail, and a mail that link cannot stop would break its promise. Offering it in the notification settings would change that screen. The type is not offered there, so no screen changes.
- **D11. Someone else's publish ends a schedule and tells the person who scheduled it.** Spec 011 makes a publish end the schedule, and the person who scheduled must not find out only when nothing happens. A person's own publish ends their own schedule in silence. A version made another way (a rename, a restore, a task) leaves the schedule, which then fails as D7 says.
- **D12. Only a publish of the shared draft names its people.** The editor says it publishes the shared draft (`shared_draft`), and a token is never taken for one, because a token cannot join a shared draft (spec 067). A session that sets the field without being in the shared draft can only name the people who typed there; it gains no right. A scheduled publish of the shared draft names them too (D8). This replaces the reason D2 gives: the server still cannot note the number in the Yjs state, but it no longer names people for every publish.
- **D13. No private draft beside a shared one.** While editing together, nothing saves a private draft: not a publish that fails for any reason, not leaving the editor, not saving by hand. The service keeps the text. This widens D6 from a conflict to every failure.
- **D14. After a scheduled publish of the shared draft, the next Publish from the editor asks once.** The API cannot write the new number into the Yjs state (ARC-113), so the shared draft still notes the version before. Asking is true, the version was made without the editor, and D5 already accepts it. Until someone publishes from the editor, a second schedule of the same shared draft fails as D7 says, and tells the person.

## Decided in wave FX29 on 2026-12-26 on the product owner's behalf, may be overruled

- **D15. The server remembers the last version it made from the shared draft and what the draft held then, and a publish builds on that version when the draft still holds all of it** (option A). The noted number stays, and is what a draft goes by when it says nothing of what it holds. A mark on the version alone would lose words in silence: a browser whose socket is down publishes words that no other browser has. This narrows D5: a publish by a colleague at the same moment asks only when the draft of the person lacks something the other one published.
- **D16. The snapshot is trusted as far as the number was, and no further.** It comes from the browser, so a person with edit rights can claim to hold more than they do, as they can already overwrite (D1). It can only ever stand for a version that was itself published as the shared draft. A version made another way is never remembered, so no claim passes over one. A session that publishes text of its own as the shared draft, with a snapshot to match, gives up the question for its own version only.
- **D17. A shared draft whose text was replaced by an older one says nothing of what it holds until its next publish is answered.** Bringing in shared proposals (spec 105, D81) puts the text of an older version in place, while the changes of the newer one stay counted in the document.
- **D18. An automatic version of a live document that kept a newer name than the shared draft has is not remembered.** The draft still has the old name, so a publish of it would undo the rename.
- **D14 no longer holds:** after a scheduled publish of the shared draft, the next publish from the editor and the next schedule build on it.
- **The answer to a publish goes to the page only while the person is still in that editor.** Elsewhere they stay where they are, and the message after a first publish still shows.

## Decided in wave FX30 on 2026-12-26 on the product owner's behalf, may be overruled

- **D19. The private draft of a page nobody published yet fills its shared draft.** A page from a template keeps its text there, so the editor opened empty with the text behind an offer. Such a page is visible only to its maker, so nothing private is shared by it. The shared draft notes which private draft it holds (`draft` in the `meta` map, the moment that draft was saved), and that draft is not offered again. It stays until the publish ends it. The private draft of a published page is offered as before, because it could undo what others published.

## Supersedes

- D5 and D14, as far as D15 changes them.
- Spec 015, part 5, the row "The conflict dialog: goes away for pages in shared mode", for versions that arrive another way (D3).
- Spec 011, D16 and AC-13: a scheduled publish now also stops when the page was changed since (D7), and telling the person is now built (D10).
- The reason D2 gives for the server not noting the number, as far as who a version names (D12).

## Provenance

Own design, on specs 010, 011, 015, 067, 082 and 105 and on ARC-113 to ARC-131. No other product was read.
