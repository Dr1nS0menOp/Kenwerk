# 114: When someone leaves

Status: built
Phase: 1.0 (`docs/blueprint/08-roadmap/05-waves-to-1-0.md`, wave LV1)

## Problem

A team in daily use loses people: they change jobs, contracts end, a guest's project closes. Kenwerk already ends their access the moment an account is disabled (ADM-007), and an administrator can anonymise them later (SEC-917). What it does not do yet is look after what they leave behind. Their pages keep a disabled owner, so review reminders and comments about those pages go nowhere useful. A page that only the leaver could open is listed in the administration's console, but the people who run its space never hear of it and cannot recover it themselves. Nothing reminds an administrator, months later, that the account is still there with the person's name and address on it. And when an administrator anonymises someone, the dialog says that names typed in text stay, without helping to find them.

Four lines of the 1.0 plan cover this: ACC-073, ADM-010, SEC-913 and SEC-919.

## The study

Each line was read against the code on 2026-12-06 (blueprint 09, "Every phase starts with a study").

| Line | Status before | What it asks | What the code had |
|---|---|---|---|
| ACC-073 | partly | When the last person on a restriction is disabled, a space administrator is told, and can recover the page | The console's attention list counts such pages (`restrictions_orphaned`) and lists them by id and space name, without a title; an *administrator* recovers one (`POST /admin/pages/{id}/recover`, ACC-070). Nobody in the space is told, and a space administrator has no way in |
| ADM-010 | partly | A user's screen shows groups, spaces, last login and pages owned, and offers to hand over ownership | `identity.UserReach` shows groups, spaces and a count of published pages owned. `pages.SetOwner` changes one page, for someone who may edit it. No hand-over of everything a person owns |
| SEC-913 | new | A reminder for accounts disabled long ago, to hand over content and anonymise | Nothing. `users` has no date of disabling: `updated_at` moves with every change |
| SEC-919 | new | Names typed in pages and comments are not found by anonymising; the dialog should offer a search for the person's name | The dialog says what it cannot reach. Search already finds a phrase in pages and, with `kind=comment`, in comments, each only as far as the searcher may see them |

What else the study found:

- **Every way a person leaves.** An account stops being active through `SetUserStatus` (an administrator, the bulk action, SCIM's delete), `UpdateExternalUser` (SCIM and the identity provider), `EndExpiredAccounts` (an account past its end date) and `Anonymise`. Each writes an audit event and an outbox event in the same transaction, with the person's id as `object_id`: `user.disabled`, `user.expired`, `user.anonymised`. `Anonymise` sets the status without `user.disabled`.
- **Where a notification can hang.** A notification row points at a page, and is shown, mailed and listed only while its person may view that page (`visibleRows`, `mayHear`, spec 010 D11). A row cannot point at the page nobody can open. `TypePairEnded` (spec 073) solves the same problem by hanging on the space's home page.
- **One event, several spaces.** A row is unique per person and event (`ON CONFLICT (user_id, source_event)`). One person leaving can leave pages behind in two spaces run by the same administrator; with the event's own id the second row would be dropped silently.
- **The orphan rule lives in the console** (`console.orphanedRestrictions`): a page whose view restriction names nobody who is active. A group counts as someone. The page itself must carry the restriction; a page below it is reached through it.
- **Recovering by an administrator** adds them to every view restriction on the page and the pages above it, and to the page's edit restriction. A space administrator doing the same would also open restrictions above that still have people on them: that would be a way into content those people meant to keep from them.
- **Ownership gives no right** (spec 011, D9): the owner gets reminders and comments about the page, and is the person its byline names. Handing ownership over changes nobody's access.
- **`UserReach` counts** published pages, also the hidden pages of templates, which a hand-over could never reach.
- **`SetOwner` sets `updated_at`**, which fires `search_pages_sync` and makes the page look freshly changed in every list.
- **The audit of a space** reads the events whose space is that space; `page.owner_changed` lands there today.
- **Search and quotes.** The search language reads `"…"` as a phrase; a quote inside a name would end it early.
- **The administration's attention link** for removal requests filters the audit log on an action name that does not exist (`account.removal_requested`; the event is `user.removal_requested`). Fixed in this wave, with an end-to-end test that follows the link (`people.spec.ts`).

## Decisions

- **D1. Who is told (ACC-073).** When a person leaves (`user.disabled`, `user.expired` or `user.anonymised`), the worker finds the pages whose own view restriction named that person directly and now names nobody who is active. For each space that holds such pages, the people who hold *administer* in it, directly or through a group (at most 100, as for an ended pair), get one notification of the new type `restriction_orphaned`. A person named only through a group leaves nobody behind, because a group counts as someone (the rule of the console). Re-enabled before the worker runs, the person leaves nothing behind, and nobody is told.
- **D2. Where the row hangs.** On the home page of the space, as `TypePairEnded` does, so it is shown while the person may see that page and goes when they lose the space. A space without a home page, or one in the trash, gives no notification; the console still lists the page. The row holds ids and a count, never a title. Its words: "A restricted page in the space of {home page} has nobody left who can open it", and with more than one page, the number. Its link is the Content screen of the space, where the person acts (D4).
- **D3. One row per space and event.** The row's event id is derived from the leave event and the space (a name-based UUID, version 5), so one person leaving pages in two spaces reaches an administrator of both twice, once per space, and a second run of the same event still adds nothing. While unread, rows of the same space group into one line, as rows on one page do.
- **D4. A space administrator can recover such a page (ACC-073).** `POST /api/v1/spaces/{id}/orphaned-pages/{page}/recover`, with a reason, for a person with *administer* in the space, with a fresh login (as recovering access by an administrator, ADM-005). It is allowed only while the page's own view restriction names nobody who is active, re-read inside the transaction. Every view restriction on the page and above it must either already let the person in, or name nobody who is active itself; one that still has someone on it refuses the whole recovery (`409 restriction_held`), because those people chose to keep the page from the space's administrators and are there to ask. The person is added to each restriction that names nobody active (view restrictions on the page and above it, and the page's edit restriction when it names nobody active); a restriction that still has someone on it is never widened. A page of another space, or one that is not orphaned, is refused as not found (`404`) or `409 not_orphaned`. The recovery is audited as `access.recovered` in the space, with the reason and `by: space_administrator`, and the owner hears of it as before (ACC-071). This is a new way into restricted content, kept as narrow as the line allows; **a question for the product owner** (Q1).
- **D5. Where a space administrator sees them.** `GET /api/v1/spaces/{id}/orphaned-pages` lists, for a person with *administer* in the space, the pages of that space that nobody can open: the id and when the page last changed, never a title, at most 100. The Content screen shows them above its tool row, in a warning notice with one row each ("A restricted page", its last change) and **Recover**, only while there is one; a reason is asked in a dialog. Nothing on the screen changes while there is none.
- **D6. One orphan rule.** The rule moves from the console to the permissions module, which owns `page_restrictions`: one SQL fragment, used by the console's count and list, the worker's search of D1, the list of D5 and the check of D4.
- **D7. Hand-over of pages (ADM-010).** `POST /api/v1/admin/users/{id}/handover` with `{ "to": <person> }`, for an *administrator*. The receiver must be an active member, not the leaver; a guest, a service account or an example person is refused (`400`). It hands over every published page the leaver owns (owner, or creator where no owner was set) that the receiver may view; templates' own pages are left out, as their owner is the template's. A page the receiver may not view stays with the leaver: ownership cannot go to someone who cannot see the page (as `SetOwner` holds), and an administrator who reads no content (ADM-012) cannot judge it. The answer says how many were handed over and how many stay; for those the administrator picks someone else, or a space administrator changes the owner on the Content screen. At most 5,000 pages go in one request; the answer's count of those that stay includes any beyond that, and the button hands over the rest. Titles never show.
- **D8. One predicate for the count and the hand-over.** The pages a person owns, in the user's screen and in the hand-over, are the same: published, not a template's own page. `UserReach` leaves templates' pages out from now on.
- **D9. What a hand-over writes.** Only `owner_id`; `updated_at` stays, so the pages do not look changed and search is not rewritten. Per space, one audit event `page.owners_handed_over` in that space (object: the leaver; details: the receiver and the number), so the audit of every space shows it; and one outbox event `user.pages_handed_over` with ids and the number. The receiver is not notified: ownership changes nothing they can do, and their bylines say it. Spaces of the leaver, templates, rules, saved blocks, webhooks and the personal space are not part of it: a space without an active administrator has its own hand-over in the attention list (ADM-034), and the rest belong to their own modules and waves.
- **D10. When an account was disabled (SEC-913).** `users.disabled_at`, migration 0094 (expand). A trigger on `users` sets it when the status becomes `disabled` and clears it when it becomes `active` again, so every way of D1, and the previous release while both run, keep it right without a change of their own. Accounts disabled before the migration get their `updated_at`, which is at least as late as the disabling: the reminder can come late, never early.
- **D11. The reminder (SEC-913).** An account disabled **90 days** ago or longer, not anonymised, of a member or a guest, is "left long ago". The administration's attention list counts them (`accounts_left_long_ago`), linked to the list of users filtered on them (`left_days=90`). The person's dialog says since when the account is disabled and, once it is left long ago, that its pages can be handed over and the account anonymised. 90 days is fixed in the code, not a setting: long enough for the last questions about someone's work, short for storage limitation, and an administrator decides what to do, never the software. Recommended on the product owner's behalf (Q2).
- **D12. Search for the name (SEC-919).** The anonymise dialog offers two links, before anything is done: pages that name the person, and comments that name them. Each opens search with the person's display name as a phrase, in a new tab, so the dialog stays. Quotes in the name are left out of the phrase. The dialog says that search shows only what the administrator may see, and that names in restricted pages or written another way are not found. Nothing is removed by the software: an administrator decides per page, or asks its writers.
- **D13. Routes and scopes (spec 096).**

  | Route | Rule | Scope | Assistant |
  |---|---|---|---|
  | `POST /api/v1/admin/users/{id}/handover` | *administrator*, session only | `admin:write` | asks, as every change below Administration |
  | `GET /api/v1/spaces/{id}/orphaned-pages` | object: *space.administer*, checked in the module | `content:read` | reads it |
  | `POST /api/v1/spaces/{id}/orphaned-pages/{page}/recover` | object: *space.administer*, session only, fresh login | `spaces:manage` | asks: the person approves in a signed-in session with a fresh login |

  The reminder is part of `GET /admin/attention` and of `GET /admin/users` (`left_days`), and the search of D12 is `GET /search`, all of which exist. Every feature is reachable through the API.
- **D14. Two releases side by side.** The column and its trigger keep the previous release working: it does not read the column, and its changes of status fill it through the trigger. A node of the previous release that handles `user.disabled` writes no notification; the new node does, once, as the event is unique per person.

## Behaviour

1. An administrator disables Anna. A restricted page in the space Finance named only her. Within a minute the space's administrators get a notification: a restricted page in the space of Finance has nobody left who can open it.
2. Bob, one of them, follows it to the Content screen of Finance. Above the list stands a warning with the page, without its title, and **Recover**. He gives a reason, confirms who he is if his login is older than ten minutes, and the page opens to him. The audit of the space says that he recovered access, and why.
3. In Administration, Users, Anna's dialog shows the pages she owns and **Hand over pages**. The administrator picks Carol. The answer: 41 pages handed over to Carol, 2 stay with Anna, because Carol cannot see them.
4. Ninety days after Anna was disabled, the summary of the administration says that one account was disabled long ago. The link lists her. Her dialog says since when she is disabled, and that her pages can be handed over and her account anonymised.
5. In the anonymise dialog the administrator opens "Pages that name her" and "Comments that name her", looks, and then anonymises.

## Permissions and audit

- `RecoverOrphanedPage` and `OrphanedPagesOf` require *space.administer* in the space through `permissions.RequireSpace` in the module, and deny by default: another space, a page that is not orphaned, or a restriction above that still has someone on it, refuse.
- The hand-over requires *administrator* at the route; the module checks the receiver and asks the access rule per page through `perm_visible_pages` of the receiver.
- New audit events: `page.owners_handed_over` (actor: the administrator; object: the leaver; space: each space). `access.recovered` gains `by: space_administrator` when a space administrator recovers.
- New outbox event: `user.pages_handed_over`. `access.recovered` is the existing event. No permission rule of `Evaluate` changes.

## Privacy

- **The leaver's personal data.** Nothing new is kept about them except `users.disabled_at`, a date on their own account row. It is account data (data class: account), kept while the account exists, and anonymising keeps it, because it holds no identity and the reminder must stop: an anonymised account is not left long ago. The notification rows of D1 hold ids and a count, never a name: the leaver is not named in them at all, only the page and the space. They go after 90 days with every notification.
- **What stays for the record.** The audit keeps who disabled, recovered and handed over what, and why (`access.recovered` with its reason, `page.owners_handed_over`). The reason a space administrator types is theirs; the dialog asks for a short one and never shows the page's title, so the title does not end up in it by the screen's doing.
- **The search of D12.** The name the administrator searches for is in their own browser's recent searches (blueprint 06, 10.3), as any search is; nothing new is stored on the server. The search reads only what the administrator may see, so it shows them nothing new.
- **Ownership** moves to a colleague; the pages and their history keep the leaver as author until they are anonymised, as before.

## Load budget

The work of this wave is rare: a person leaves, an administrator acts. Each part has room for at least four times its database work.

- **A leave event (worker).** One read of `page_restrictions` for rows that name the person, with the orphan check per page found (at most 1,000 pages), then per space: one read of the space, one read of its administrators (at most 100), and one notification each. `page_restrictions` has no index on `subject_id`; a sequential read of it, once per person who leaves, is a few milliseconds at 50,000 restrictions, which is more than four times what a team of 5,000 people sets. No index is added for it.
- **The list of D5.** One query over the space's view restrictions, bounded by 100 rows, only when a space administrator opens Content: one more query on that screen, class lists.
- **A recovery.** One locked read of the page, the restrictions above it (the same read as every check), and at most a few inserts, one audit row and one outbox row.
- **A hand-over.** One `UPDATE` of at most 5,000 pages against `perm_visible_pages` of the receiver, one count, one audit row per space and one outbox row, in one transaction. `perm_visible_pages` over every page of an instance is tens of milliseconds today; four times the pages stays well under a second, for an action an administrator takes a few times a year. `updated_at` and search are not touched.
- **The reminder.** One count over `users` (5,000 rows, at 4x 20,000) in the attention list, and the same condition as a filter of the user list: no index needed at that size.
- **The column and trigger.** One `timestamptz` per account; the trigger runs on a change of `status` only.

## Acceptance criteria

- [x] Disabling, ending or anonymising the last person on a view restriction tells the space's administrators once, on the home page, without the title; a person named through a group, a restriction that still has someone, or a person re-enabled first, tells nobody (`TestTheAdministratorsOfASpaceHearWhenARestrictedPageHasNobodyLeft`, `TestNobodyIsToldWhileSomeoneIsStillOnTheRestriction`).
- [x] One person leaving pages in two spaces run by the same administrator gives that administrator one row per space (`TestOneLeaverWithPagesInTwoSpacesGivesARowPerSpace`).
- [x] A space administrator lists and recovers an orphaned page of their space, with a reason, audited in the space; someone without *administer*, another space, a page that is not orphaned, a restriction above that still has someone, and a person re-enabled in the meantime are refused (`TestASpaceAdministratorRecoversAPageNobodyCanOpen`, `TestRecoveringAnOrphanedPageIsRefusedWhenItIsNotTheirsToRecover`, `TestARestrictionAboveThatStillHasSomeoneIsNeverOpened`).
- [x] The console's count and list keep their answers after the rule moved (`TestARestrictedPageWithNobodyLeftIsShownWithoutItsTitle`).
- [x] An administrator hands over the pages a person owns to an active member; pages the receiver cannot see stay; a guest, a disabled person, the leaver themselves and an unknown person are refused; `updated_at` does not move; the audit of each space shows it (`TestAnAdministratorHandsOverThePagesOfSomeoneWhoLeft`, `TestAHandOverIsRefusedToSomeoneWhoCannotTakeIt`).
- [x] The number of pages owned and the hand-over count the same pages, without templates' own (`TestThePagesOwnedAreThePagesAHandOverMoves`).
- [x] `disabled_at` follows every way of disabling and enabling (`TestTheDateOfDisablingFollowsTheStatus`); an account disabled 90 days ago and not anonymised is counted and listed, a newer one, an anonymised one and a service account are not (`TestAccountsDisabledLongAgoAreCountedAndListed`).
- [x] The anonymise dialog offers the search for the name in pages and comments (`name-search.test.ts`, `people.spec.ts`).
- [x] In the browser, a space administrator recovers a page nobody can open from Content, and an administrator hands over what the leaver's successor can see (`people.spec.ts`); the notice and the dialog have design pictures (`0-design.spec.ts`).
- [x] A mutation line for each new rule.

## How the product owner tests it

1. Make a page in a space you run and restrict viewing to one colleague, then disable that colleague in Administration, Users. Within a minute the bell says that a restricted page in that space has nobody left who can open it.
2. Follow it. The Content screen shows the page without its title and **Recover**. Give a reason: the page opens to you. Space settings, Audit, shows that you recovered access.
3. Open the disabled colleague in Administration, Users: their pages are counted, and **Hand over pages** gives them to another colleague. The answer says how many went and how many stayed.
4. Their dialog says since when the account is disabled. (Ninety days later the summary reminds you; to see it now, ask a developer to move the date back.)
5. Press **Anonymise**: the dialog has two links that search for the name in pages and in comments. Close it without anonymising.

## Provenance

Own design, from blueprint 03 (ACC-073, ADM-010), blueprint 06 section 10 (SEC-913, SEC-919) and the GDPR's principle of storage limitation (Article 5(1)(e)) as blueprint 06 reads it.
