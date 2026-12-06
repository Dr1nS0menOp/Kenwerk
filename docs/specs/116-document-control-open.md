# 116: Document control, what is still open (wave DC6)

Status: built in part (wave DC6); the lines that stay partly say what is open
Phase: 1.0 (`docs/blueprint/08-roadmap/05-waves-to-1-0.md`, wave DC6)

## Problem

Spec 064 built document control in five waves, DC1 to DC5. Twenty-five lines of blueprint 09 stayed **partly** or **new** after them: DOC-007, DOC-010, DOC-011, DOC-100, DOC-104, DOC-120, DOC-140, DOC-300, DOC-302, DOC-303, DOC-331, DOC-332, DOC-401, DOC-532, DOC-608, DOC-772, DOC-801, DOC-821, DOC-823, DOC-1000, DOC-1020, DOC-1105, DOC-1211, DOC-1252 and DOC-1305. Most of them did not say what was open. Document control is in the stable set of 1.0, and its open lines are about who sees which version, and about the proofs an auditor relies on.

## The study

Each line was read against the code and the tests on 2026-12-06, on main `eabf712e`, before anything was built (blueprint 09, "Every phase starts with a study"). "Test" names the Go test or the browser test that proves a part; "none" means a search of `internal/`, `web/e2e/` and `scripts/` found no test.

| Line | What exists (code, test) | What is open | Verdict |
|---|---|---|---|
| DOC-007 | Page statuses per space (`pages/ownership.go`, `SetStage`, `applyStage`). The band and the byline show the workflow state of a controlled page (`ControlBand`, `EditorByline`) | The status picker is shown on controlled pages (`StageControl` asks only `page.edit`); the API takes a status on a controlled page; the status shows beside the state in lists. No test | build |
| DOC-010 | `space.workflows` split off `space.administer` in migration 0051; every workflow action asks it (`workflows.go`, `assign.go`, `exempt.go`, `signing.go`). `TestSplittingOffWorkflowsChangesNoDecision` compares every decision before and after the split; `TestTheMigrationAddsOnlyTheWorkflowPermissions`; `TestOnlyThoseWhoLookAfterWorkflowsTouchAnExemptLabel` | Nothing | **built**, turned with this evidence |
| DOC-011 | `page.workflow` split off `page.edit` in migration 0051; `SetPageWorkflow` and `SetReviewPeriod` ask it. `TestSettingAWorkflowIsApartFromEditing` (the rule), `TestAPeriodicReviewConfirmsWithoutANewVersion` (the shorter period) | No test at the route that `page.edit` alone sets no workflow | test, then built |
| DOC-100 | Name check (`WorkflowInput.cleaned`), unique active name (index `workflows_active_name`, conflict `workflow_name_taken`), kinds on the space assignment (`cleanKinds`, DC1 decision 5) | No test of a missing name, a taken name, a name freed by archiving, an empty list of kinds, or that a refused workflow is not stored | tests, then built (D3) |
| DOC-104 | Validator rules `same_state` and `duplicate_name` with `TestEachRuleOfAWorkflowIsChecked` and `TestTwoTransitionsBetweenTheSameStatesMayDifferByName`; each step writes one audit entry (`control.go`) | The entry names the step by id only, and no test reads its fields | build (D4) |
| DOC-120 | Conditions on labels, changes and files, failing closed on a label the space no longer allows (`workflow/conditions.go`); `TestEachConditionKindDecidesAndFailsClosed`, `TestAStepWithConditionsSaysWhyItCannotBeTaken` | The condition on a page property: Kenwerk has no page properties. No test that a renamed label keeps its condition | test; the property condition stays open (D5) |
| DOC-140 | Preview and apply in one transaction, audited (`assign.go`, `SetSpaceWorkflow`, `SetPageWorkflow`); `TestAssignmentLandsApprovedPagesAndAFailureLeavesNothing` | No screen: the preview and the confirmation exist only in the API. No background work for a large space. The counts `leaving` and `unchanged` are not tested | build (D11, D12) |
| DOC-300 | `permissions.ReadsWorking`, `Evaluate`, `perm_editable_pages`; many route tests (`TestANeverApprovedPageIsAbsentForReadersOnEveryRoute`, `TestReadersSeeTheApprovedVersionWhileAChangeWaits`, `TestTheAPIGivesEachCallerTheVersionTheyMaySee`, the tests of `control_around_test.go`) | No matrix that crosses reader, author, reviewer, former reviewer, administrator and guest with every state kind on every read route. The study found that a reader of a page in review learns the state, the due date and that a review runs: the band shows the state of the head, not of the version the reader sees | build (D6) |
| DOC-302 | `ControlBand` shows the state, "Version N is approved", the approver and a relative time | The date is relative only; no link to the record of the approval; no picture of a reader's band | build (D7) |
| DOC-303 | The note "You see version N, which is not approved yet", and "Never approved" | No switch "show the approved version"; no picture of the band with a working version | build (D8) |
| DOC-331 | Nothing | Everything | build (D9) |
| DOC-332 | `collab.Authorize` asks `page.edit`; the service checks again on changes of rights (`TestOnlySomeoneWhoMayEditCanConnect`, `TestAChangeOfRightsMakesTheServiceCheckAgain`), on ordinary pages only | No test on a controlled page; putting a page under control does not make the service check again | build (D10) |
| DOC-401 | `SetSpaceWorkflow` lands pages approved today in the first approved state and others in the start state; `TestTodaysApprovalsMoveToAWorkflowByChoice` proves the three landing cases | As DOC-140: no screen and no background work; no test that a page not approved disappears for readers through the plain assignment | build (D11, D12) |
| DOC-532 | `BundleControl` and `InsertImportedControl` carry workflows, rounds, answers, reviewers, review comments and signatures; `TestABundleKeepsTheRecordAndShowsReadersOnlyWhatWasApproved`, `TestImportedSignaturesVerifyAndNeverApprove` | The round trip counts rounds and answers only, not the reviewers and comments it carries | test, then built |
| DOC-608 | Removal and delegation tell the person and the authors (`onReviewerRemoved`); `TestDelegationNeverWidensWhoMayApprove` | A stand-in who takes an absent reviewer's place is asked, but neither the absent person nor the authors hear of it. The removal test reads only the authors' notification | build (D14) |
| DOC-772 | `kenwerk signatures verify` runs in the restore drill after the restore; the guide warns; the restored log holds `backup.restored` | The drill holds no signed page, so the check runs on nothing | build (D22) |
| DOC-801 | The band shows "Next periodic review" to readers; `TestAPeriodicReviewConfirmsWithoutANewVersion`, the browser test of reading | No picture | picture (D7) |
| DOC-821 | `ConfirmRead` is bound to the version and to opening it, never through a token, audited; `TestAReadConfirmationIsBoundToTheVersionAndToOpeningIt` | No signature of meaning "read and understood"; the test counts the entry but does not read its fields | build (D15) |
| DOC-823 | `ReadList` and the reading report under `space.audit`, JSON and CSV; `TestPeopleWhoJoinTheGroupLaterAreAsked` | No reminder to those who have not confirmed; the auditor's export holds no confirmations | build (D16, D18) |
| DOC-1000 | Most steps write an entry | A due date set writes none; about half the entries have no test, and only three have their fields read | build (D20) |
| DOC-1020 | JSON Lines while the request waits, for at most 1000 pages (`auditor_export.go`), verified outside Kenwerk (`TestTheAuditorsExportVerifiesOutsideKenwerk`) | The PDF report, background work with a link that needs `space.audit` and expires, and in the file: reading confirmations, imported signatures, entries about the workflows, obsolete versions with their dates | build (D17, D18) |
| DOC-1105 | `approval_rule_move.go` keeps the old rule and its approvers readable (`moved_to_workflow`); the rule does not apply to controlled pages; `TestTodaysApprovalsMoveToAWorkflowByChoice` | The screen of the old rule still offers its form after the move; "Ask for approval" stays on controlled pages and the API takes it | build (D13) |
| DOC-1211 | The due job escalates a past date (`TestEscalationAddsTheTargetOnceAndNeverAnAuthor`) | No restore drill step with an open round and a signed page | build (D22) |
| DOC-1252 | The outbox keeps an event until its handler succeeds; mail retries a failing sender (`TestMailRetriesThenGivesUpAndTheAdminSeesNoAddresses`, for a mention) | No test with a document-control event and a failing sender | test, then built (D21) |
| DOC-1305 | Reports are reads under the limit of every request, at most 5000 rows (`reports.go`) | No test of a report within budget; the export is not background work | build (D17, D19) |

So two lines are built already (DOC-010 and, with one test, DOC-011), five need only tests (DOC-100, DOC-532, DOC-1252, and the proofs in DOC-104 and DOC-1000), and the rest need code. The wave stays large.

## Decisions

Decided on the product owner's behalf on 2026-12-06, may be overruled. Each is about behaviour the blueprint leaves open; none changes the look.

| # | Decision | Reason |
|---|---|---|
| D1 | DOC-010 is turned built with the evidence above; nothing is built for it | The adoption test is the proof the line names |
| D2 | DOC-011 is turned built once a route test shows that `page.edit` alone sets no workflow and no review period | The rule is proved; the route was not |
| D3 | The kinds a workflow governs belong to its assignment to a space, as DC1 decided: a page or branch workflow governs pages, blog posts and databases. The line's "a workflow that governs no kind is refused when saved" is read as "a space assignment that governs no kind is refused", and the line says so | One workflow serves a space and its pages; kinds on the workflow would be a second place to say the same |
| D4 | The audit entry of a person's step names the step by its id and by its name at that moment (`transition_name`), with the state it left, the state it entered, the version and the person. Steps into an approved or obsolete state keep their own actions (`page.approved`, `page.withdrawn`) with the same fields | An auditor reads names; a renamed step keeps its id |
| D5 | The condition on a page property waits for page properties, which Kenwerk does not have; DOC-120 stays partly with exactly that open. A condition names a label by its word, so a rename would change what a step asks: renaming a label that the newest version of a workflow of the space, or a version pages still follow, names in a condition is refused with `label_in_condition`, until the step no longer names it. The line's edge case says so | No code for a need that does not exist yet; a refusal is simpler and safer than labels with identifiers |
| D6 | A reader of a controlled page sees the state of the version they read, which is the approved state, and nothing of the head: no state in review, no due date, no "in review". The permission matrix of DOC-300 is a literal table, never computed through `ReadsWorking` | The comment of `fillControl` already promises it; a reader must not learn that a change waits |
| D7 | A reader's band names the approved state, "Version N is approved", the approver and the day written out, and a link to the history of the page. The history shows the control history to whoever reads the audit of the space, so the link is the same for everyone. The picture of a reader's band shows the next review date too (DOC-801) | ISO 9001 7.5.2 a asks for identification; the control history is the record of the approval |
| D8 | An author or reviewer looking at a working version gets the button "Show the approved version" in the band; it opens what readers see in a dialog. With no approved version there is no button and the band says "Never approved" | The line asks for a switch; a dialog shows both versions without changing which one the page holds, and needs no state that outlives the visit |
| D9 | A review state may lock editing (`lock_editing`, off by default, DOC-1411; only a state of kind in review, else `workflow_lock_not_in_review`). While a page waits in such a state, every new version is refused with `locked_in_review` and the reason: publishing, renaming, restoring, ticking a task and a scheduled publication, which then tells its author. The draft itself can still be edited and saved. The lock ends with the round. Stored workflows without the field read as off. The band says the page is locked, to authors and reviewers only | Enforced where every version is written (`appendVersion`); the only other insert of a version is the import of new pages, which are not controlled yet |
| D10 | The collab service checks its connections again when a page comes under control, changes workflow or leaves control. A reader never held `page.edit`, so no reader could connect before; the tests prove it on a controlled page | DOC-332 asks for the test and for the disconnect |
| D11 | Not built in this wave: the assignment of a space of more than 500 governed pages as background work. It runs in one request and one transaction today, as before. DOC-140 and DOC-401 stay partly with exactly that open | The wave spent its time on the proofs and the screens; background work needs the measurement first |
| D12 | Space settings, Workflows, gets "Use for the whole space", with the kinds and the preview in numbers before anything happens; the page menu of someone with `page.workflow` gets "Workflow", with the preview for the page or its branch, and "Remove the workflow". The move of a space's approval rule to a workflow stays beside the rule, where wave DC5 put it | DOC-140 says a person sees the preview; the API alone does not show it |
| D13 | After a space moves to a workflow, the old approval rule is shown read-only with its approvers as history, and `PUT /spaces/{id}/approvals` is refused with `moved_to_workflow`; changing the kinds of that workflow keeps the mark. On a controlled page "Ask for approval" leaves the approvals dialog, and the API refuses it with `controlled` (DOC-1105). A controlled page takes no status: the picker is hidden and the API refuses one with `controlled_status`; a status set before control is cleared when the page comes under control, with the old status in the audit entry `page.controlled` (DOC-007). An import skips the status of a controlled page; an automation rule whose step sets one is refused, and the refusal shows in the runs of the rule | The workflow state takes the place of both |
| D14 | When a stand-in takes an absent reviewer's place, the absent person and the authors are told, as for a removal (`page.review_stood_in`, an event without a second audit entry: `page.review_stand_in` is the record) | DOC-608: both sides, one record per fact |
| D15 | Not built in this wave: confirming reading with a signature of meaning "read and understood". DOC-821 stays partly | It needs a change to the signatures table, whose records bind a step of a workflow |
| D16 | Not built in this wave: reminders to people who have not confirmed reading. DOC-823 stays partly | Time |
| D17 | Not built in this wave: the auditor's export as background work and as a PDF report. The export while the request waits stays, at most 1000 pages. DOC-1020 and DOC-1305 stay partly | Time |
| D18 | The export adds the requests to read and the confirmations (`read_request`, `read_confirmation`). A confirmation names a person and a moment, never words of the page, so a page the exporter may not read gives them too. Still open: lines for imported signatures, the workflow entries and the date each version became obsolete | DOC-823, the part of DOC-1020 an auditor of reading needs first |
| D19 | The five reports are measured on 5,000 controlled pages generated in the test, each with a periodic review and a request to read: each report, for a space and across spaces, sends no more queries than on one page. The times are logged, and bounded at 2 seconds only where the load budget is measured (`KENWERK_LOAD_BUDGET`), as the other load tests do | A wall clock under the race detector on a shared machine measures the machine |
| D20 | A stage that gets a due date writes `page.review_due_set` with the date. Every action of document control has a test that reads its fields | DOC-1000 lists due dates |
| D21 | DOC-1252 is proved with a failing mail sender: the step commits, its notification waits, and the mail is retried | The line's proof |
| D22 | Not built in this wave: a signed page and an open round in the restore drill. DOC-772 and DOC-1211 stay partly | The drill runs nightly on its own machine; the step must be proven there |
| D23 | Every new route is reachable with a token, and so through MCP's `call_api`, except signing and confirming reading with a signature, which need a person present (DOC-1413, DC5-12) | ADR of the product owner of 2026-11-17: every feature reachable through the API |

## Permissions and audit

- No permission rule changes. The new routes use the existing rights: `page.workflow` and `space.workflows` for assignment, `space.audit` for the export and its download, `page.view` for the band.
- New audit event: `page.review_due_set`. The entries of a step and of an approval gain `transition_name`, `from` and `to`; `page.controlled` gains `status_cleared`. New events without an entry: `page.review_stood_in`, and `page.workflow_set` and `space.workflow_set` on the outbox.
- No new table and no migration.

## Load budget

Leave room for four times the database work of today.

- **Reads:** the band of a reader asks nothing new; the approved state's name comes from the definition the band reads already. The switch of DOC-303 reads one version, on demand.
- **Lock (DOC-331):** a version write on a page in a review state reads the definition of its workflow version once, by its primary key; on any other page it adds nothing.
- **Assignment:** unchanged, one transaction; the screen previews first, which runs the change and rolls it back, so a space pays it twice.
- **Labels:** a rename reads the workflows of the space once, with a JSON path test on their newest versions.
- **Auditor's export:** two more bounded reads per page, by the primary keys of the reading tables.
- **Reports:** a constant number of queries on 5,000 controlled pages (D19), each under 100 ms on the development database, far under the 15-second limit of a read.

## Acceptance criteria

1. Readers, guests and former reviewers see the approved version on the page, its Markdown, its history, the tree and search, and a band with the approved state and nothing of the head; authors and administrators see the working version; reviewers see it on the page. The same holds through a token and MCP (`TestWhoSeesWhichVersionOnEveryRoute`, `TestATokenAndMCPGetTheVersionOfTheirPerson`).
2. Nobody who may only read a controlled page gets its live document; putting a page under control makes the collab service check again (`TestAReaderNeverReceivesTheLiveDocumentOfAControlledPage`, `TestPuttingAPageUnderControlMakesTheServiceCheckAgain`).
3. `page.edit` without `page.workflow` sets no workflow and no review period (`TestOnlyWhoMaySetAWorkflowSetsItOnAPage`).
4. A workflow without a name, or with a taken name in any case, is not stored; an empty list of kinds is refused (`TestAWorkflowNeedsANameOfItsOwnAndKindsToGovern`).
5. Every step, approval, withdrawal, approval after a review and due date is on record with its fields (`TestEveryStepIsOnRecordWithItsNameAndWho`).
6. A label a condition names cannot be renamed (`TestARenameNeverChangesWhatAStepAsks`).
7. A controlled page takes no status and no approval round of before; a moved approval rule is history (`TestAStatusMakesWayForTheStateOfAWorkflow`, `TestTheOldApprovalRuleStepsAsideForAWorkflow`).
8. A stand-in is told to both sides, once on record (`TestAStandInIsToldAsADelegationIs`).
9. A bundle carries reviewers and their answers (`TestABundleCarriesWhoReviewedAndWhatTheySaid`).
10. A locked review refuses new versions until its round ends (`TestALockedReviewRefusesNewVersionsUntilItEnds`, `TestALockOutsideAReviewIsRefusedWhenSaved`, `TestOnlyAReviewStateLocksEditing`, `TestADefinitionSavedBeforeTheLockReadsAsUnlocked`).
11. A failing mail server never undoes a step (`TestAStepNeverWaitsForMail`).
12. The reports cost no more on 5,001 controlled pages than on one (`TestReportsStayInBudgetOnFiveThousandControlledPages`).
13. The auditor's export names who was asked to read and who confirmed (`TestTheAuditorsExportHoldsWhoConfirmedReading`).
14. Pictures: the reader's band with the next review, the approved version beside the working one, the workflow dialog of a page and the workflow of the whole space (`0-design.spec.ts`).

## How the product owner tests it

1. In a space, open **Space settings, Workflows**, make a workflow, and under **Workflow of the whole space** choose it and press **Show what changes**. Read the numbers, then **Apply**.
2. Log in as someone who may only view the space: a page never approved is gone; an approved page shows "Version N is approved", the day and the approver.
3. As an author, publish a change: the band says you see a version not approved yet. Press **Show the approved version**.
4. Try to set a status on that page: the status button is gone.
5. In the workflow editor, tick **Lock editing while the review runs** on the review state, send a page for review, and try to publish: the refusal says why.
6. On another page, open the page menu, **Workflow**, choose a workflow, **Show what changes**, and **Apply**.