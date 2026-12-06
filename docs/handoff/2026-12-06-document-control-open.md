# Handoff: wave DC6, document control, what was still open (spec 116)

## State

Built on branch `wave-dc6`, rebased on `main` at `b300303d` (wave AV1), to land through a pull request (see the report). No migration and no new table.

## What changed

- `internal/workflow`: a state may lock editing (`lock_editing`); only a state of kind in review may, else the rule `lock_not_in_review`. A definition stored before reads as unlocked.
- `internal/pages`:
  - `control.go`: `refuseWhileLocked`, called from `appendVersion` (`pages.go`), refuses every new version of a page in a locking review state with `locked_in_review`. The band gains `locked`; `forReader` clears it with the rest of the head. The entry of a step names `transition_name`, `from` and `to`.
  - `review.go`: an approval after a review carries the same fields; a stand-in calls `tellStoodIn` (`delegation.go`), which puts `page.review_stood_in` on the outbox.
  - `deadlines.go`: `page.review_due_set` when a stage gets a due date.
  - `approvals.go`: asking for approval on a controlled page is refused (`controlled`); a moved approval rule cannot change (`moved_to_workflow`). `ownership.go`: a controlled page takes no status (`controlled_status`). `assign.go`: a status is cleared when a page comes under control (`status_cleared` in `page.controlled`), the assignment puts `page.workflow_set` and `space.workflow_set` on the outbox, and changing the kinds keeps the mark of a moved rule.
  - `labels.go`: renaming a label a condition names is refused (`label_in_condition`).
  - `workflows.go`: a workflow lists the kinds and exempt labels of its space assignment.
  - `auditor_export.go`: `read_request` and `read_confirmation` lines.
- `internal/notify`: `page.review_stood_in` goes to the absent person and the authors. `internal/collab`: the workflow events make the service check its connections again. `internal/exchange`: an import skips the status of a controlled page.
- `web`: `workflow-assign.tsx` (the workflow of the whole space, the workflow dialog of a page, both with a preview); the band shows the day of approval, a link to the history, "Show the approved version" and the lock; the status picker and "Ask for approval" leave a controlled page; the workflow editor has the lock; the approval rule of a moved space reads as history.
- Tests: `internal/app/control_proofs_test.go` (with `TestALockOutsideAReviewIsRefusedWhenSaved`), `control_matrix_test.go` and `control_collab_test.go`, and `internal/workflow/lock_test.go`; four new design pictures. 17 new mutation lines after "a reader reaches every version of a controlled page".
- Docs: spec 116, blueprint 09 (15 lines built, the rest partly with what is open), the roadmap (DC6 built), `docs/operations/regulated-use.md`, `docs/guide/space-settings.md`, the changelog.

## For the next waves

What stays open, each named in its blueprint line and in spec 116:

- Assigning a space of more than 500 governed pages as background work (DOC-140, DOC-401).
- Confirming reading with a signature, and reminders to people who have not confirmed (DOC-821, DOC-823). `read_confirmations.reminded_at` exists already.
- The auditor's export as background work and as a PDF, and its lines for imported signatures, workflow entries and the day a version became obsolete (DOC-1020, DOC-1305).
- A signed page and an open round in the restore drill (DOC-772, DOC-1211).
- A condition on a page property, once pages have properties (DOC-120).

The counts of `03-functional-requirements.md` cover blueprint 03 only and did not change.

## For the product owner

- Try it as spec 116, "How the product owner tests it", says.
- Decided on your behalf on 2026-12-06, and may be overruled: decisions D1 to D23 of spec 116.
