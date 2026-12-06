# Wave DC6: document control, what was still open (spec 116)

Built on 2026-12-06 on branch `wave-dc6`, cut from `main` at `eabf712e` and rebased on `b300303d` (wave AV1) before the last gates. Lint and the mutation checks ran on the build VM; `make check`, the browser tests and the design pictures ran on the developer's PC in WSL.

## In short

Of the 25 open lines of blueprint 09 in this wave, 15 are now built: DOC-007, DOC-010, DOC-011, DOC-100, DOC-104, DOC-300, DOC-302, DOC-303, DOC-331, DOC-332, DOC-532, DOC-608, DOC-801, DOC-1105 and DOC-1252. The other ten stay partly, each with a note that names exactly what is open: DOC-120, DOC-140, DOC-401, DOC-772, DOC-821, DOC-823, DOC-1000, DOC-1020, DOC-1211 and DOC-1305. No migration and no new table. Spec 116 holds the decisions, D1 to D23, which were decided on the product owner's behalf and may be overruled.

## What was built

- **Who sees which version** (DOC-300, DOC-302, DOC-303): a matrix test with every role against every kind of state, on the page, its Markdown export, its history, the tree and search, with the expected answers written out by hand. The same holds through a token and MCP. A reader's band holds nothing of the head.
- **The band** (DOC-801, DOC-100): a reader sees the approved state, the approver, the day and a link to the history. An author or reviewer can open the approved version beside the working one.
- **Putting pages under a workflow** (DOC-010, DOC-011, DOC-140): the workflow of a whole space, and the workflow of a page or branch, each with a preview in numbers before anything changes. Only `page.workflow` sets either one.
- **A review that locks editing** (DOC-331): a review state can refuse every new version while its round runs, by every route that writes a version.
- **Statuses and approval rounds step aside** (DOC-007, DOC-1105): a controlled page takes no status and no approval round of before. A moved approval rule reads as history.
- **Stand-ins** (DOC-608): the absent reviewer and the authors are told; one audit entry records it.
- **The record** (DOC-104, DOC-1000): each step names its id, its name at that moment, where it came from and went to, the version and who took it. Due dates are on record.
- **Labels** (DOC-120): a label that a condition names cannot be renamed.
- **The auditor's export** (DOC-823, part of DOC-1020): who was asked to read and who confirmed it.
- **Reports** (D19): measured on 5,000 controlled pages, each report sends no more queries than on one page. The slowest took about 85 ms on the development database.
- **Mail** (DOC-1252): a failing mail server never undoes a step.

## The study, and what was weighed

- Every new version passes through one function, `appendVersion`, so the lock is enforced there. The only other insert into `page_versions` is the import of new pages, which are not yet controlled.
- A dialog for the approved version was chosen over a switch. It shows both versions without changing which one the page holds, and needs no state that outlives the visit.
- Renaming a label that a condition names is refused, rather than giving labels identifiers. A refusal is simpler, and conditions on page properties wait for page properties, which Kenwerk does not have.
- Report times under the race detector on a shared machine measure the machine. The report test therefore bounds the number of queries, and bounds the time only where the load budget is measured.

## The gates

- Every new Go test ran green in the development container; the touched packages ran in full (`internal/app` 924 s), all green.
- `make lint` (build VM, before and after the rebase): the ratchet holds (funlen 422, gocyclo 531, gosec 113 listed). Its first run found the wave's tests too long and too branched; they were split into helpers, not listed.
- Mutation check, apply only (build VM): all 1,858 mutations still apply and build after the rebase on `main` with wave AV1 (1,816 before it). One new line first did not build and was rewritten.
- The 17 new mutation lines (`MUTATION_JOBS=2`, build VM, before the rebase): every one caught.
- `make check` with `TEST_SHARDS=2`: green on the developer's PC (after the rebase: `internal/app` shards 658 s and 773 s; 1,084 vitest tests). On the build VM, shared by several waves at that moment, the second shard of `internal/app` reached the 45-minute limit under the race detector while the first took 40 minutes, so the gate ran on the PC as agreed.
- `scripts/e2e control.spec.ts editor-feedback.spec.ts editor-rest.spec.ts editor.spec.ts new-version.spec.ts reading.spec.ts pending-approval.spec.ts publishing.spec.ts`: 114 passed, before and after the rebase.
- The design pictures: four new (`control-band-reader`, `control-band-approved-version`, `page-workflow-dialog`, `space-workflow-assignment`) and eight changed on purpose (the band with its day and history link in `publishing-controlled-page`, `signed-band`, `signing-dialog`, `review-panel`, `review-panel-phone-rtl`; Workflow in the page menu in `page-menu`, `page-menu-watch`, `page-menu-phone-rtl`), each looked at. Then `0-design.spec.ts` passed twice in a row without updates, after the rebase (231 each, with the picture of wave AV1).

## Research notes

- The flow of a version write: `internal/pages/pages.go` (`appendVersion`), `imported.go`.
- Who is told what: `internal/notify/fanout.go`, `onReviewerRemoved`.
