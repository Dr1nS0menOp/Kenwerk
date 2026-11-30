# 106: The shared draft knows which version it agrees with

Status: built
Phase: before 1.0 (wave DV1), a check asked for on 2026-11-30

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
| After a publish | `internal/httpapi/handlers_collab.go`, `publishedTogether` | Names the people who took part; called for every publish through the route, also from a script |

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

## Through the API

No route changes. `POST /api/v1/pages/{id}/publish` keeps `base_version` and `overwrite` as ARC-131 describes; the editor now sends them for shared drafts as it does for private ones.

## Permissions and audit

None change. Nothing new is stored on the server: the number is part of the Yjs state the service already stores through the gate (SEC-546). A publish that is refused writes nothing, as before.

## Data

The `meta` map of the shared document gains the entry `base`, a whole number. `collab_documents` and every migration stay as they are.

## Load budget

None. One entry in the shared document, written once per fill and once per publish; no statement more on any path.

## Acceptance criteria

- [x] AC-1 A version published through the API while the shared draft is open is not replaced by Publish without the conflict choice; Publish anyway then publishes the shared draft (`collab.spec.ts`)
- [x] AC-2 The same for a version restored from the history, and Keep editing keeps the shared draft (`collab.spec.ts`)
- [x] AC-3 The same for a ticked task, when the shared draft was published, left, and opened again after the tick (`collab.spec.ts`)
- [x] AC-4 A colleague who publishes the shared draft is not a conflict for the other person in it, and a person who publishes, leaves and publishes again is not asked (`collab.spec.ts`)
- [x] AC-5 Every way a version arrives without the editor (API, restore, task, rename) makes a publish that builds on the version before answer `version_conflict`, and Publish anyway still works (`TestAVersionMadeAnotherWayIsNeverPublishedOverUnasked`)
- [x] AC-6 The number is noted at the fill and at a publish, reaches other browsers, and is unknown (0) when it was not noted or is not a version number (`shared-base.test.ts`)

## How the product owner tests it

With the editing service on: open a page in the editor and type a word. In a second tab, tick a task on that page, or restore an older version from its history. Back in the editor, press Publish: Kenwerk says that someone else published, and offers to compare, keep editing, or publish anyway. Then, with two people in the same draft, let one publish and the other publish after: no question is asked.

## Upgrade notes

Nothing to do. A page whose shared draft was made before this release asks once at its next Publish, because that draft never noted a version (D4).

## Decided in wave DV1 on 2026-11-30 on the product owner's behalf, may be overruled

- **D1. The number lives in the shared draft** (option A). It is the only place that is with the text wherever the text goes, and the service stays without business logic (ARC-113). The number protects against a mistake, not against a person: someone with edit rights may publish anything with `overwrite` already, so a client that writes a wrong number only takes its own protection away.
- **D2. The browser whose publish succeeded notes the new number, after the answer.** Noting before the answer would leave a number of a version that may never exist, and a later version of that number would then be agreed with by mistake. The server cannot note it, because `publishedTogether` runs for every publish through the route, also from a script, and cannot tell which came from the shared draft.
- **D3. The conflict dialog comes back for shared drafts, for versions that arrive another way.** This narrows the line of spec 015 "The conflict dialog goes away for pages in shared mode" to the people typing together, as spec 105 (section 2.8, D25) requires. The dialog and its words are those of PAG-023; no screen changes.
- **D4. A number that is missing or not a whole number of zero or more counts as 0.** No published page has version 0, so such a draft asks once before it replaces a version, and a page never published has nothing to replace. Trusting the version the editor was opened at instead would keep every shared draft from before this release open to the loss.
- **D5. Every race ends in a question, never in a silent replace.** A colleague who presses Publish while the number of another publish is on its way is asked, which is true: someone did publish. A number that never reached the service, because the tab closed at once, makes the next Publish ask once.
- **D6. A conflict in a shared draft saves no private draft.** Before, the editor saved the person's own draft on a conflict, which with the service on would start a second draft beside the shared one, offered at the next visit.

## Supersedes

- Spec 015, part 5, the row "The conflict dialog: goes away for pages in shared mode", for versions that arrive another way (D3).

## Provenance

Own design, on specs 010, 015, 082 and 105 and on ARC-113 to ARC-131. No other product was read.
