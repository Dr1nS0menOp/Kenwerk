// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/notify"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// Document control, wave DC6 of spec 116: the lines that were built in waves DC1 to DC5 and
// only lacked their proof, and the small rules DC6 adds around them. Failure paths come first.

// lastAudit is the newest audit entry of an action on an object, sealed in the chain or still
// waiting for the sealer.
func (e *env) lastAudit(action, object string) audit.Event {
	e.t.Helper()
	raw := e.scalar(`SELECT payload FROM (SELECT action, object_id, payload FROM audit_events
		UNION ALL SELECT action, object_id, payload FROM audit_pending) a
		WHERE action = $1 AND object_id = $2 ORDER BY (payload::jsonb->>'occurred_at')::timestamptz DESC LIMIT 1`, action, object)
	var ev audit.Event
	if err := json.Unmarshal([]byte(raw), &ev); err != nil {
		e.t.Fatalf("audit entry %s of %s: %v", action, object, err)
	}
	return ev
}

// wantDetails fails unless every named detail of the entry has the given value.
func wantDetails(t *testing.T, ev audit.Event, want map[string]any) {
	t.Helper()
	for k, v := range want {
		if got, ok := ev.Details[k]; !ok || got != v {
			t.Errorf("%s: detail %s is %v, want %v (all: %v)", ev.Action, k, got, v, ev.Details)
		}
	}
}

// wantActor stops the test unless the entry names the given actor.
func wantActor(t *testing.T, what string, ev audit.Event, actorType, actorID string) {
	t.Helper()
	if ev.ActorType != actorType || ev.ActorID != actorID {
		t.Fatalf("%s: the actor is %s %s, want %s %s", what, ev.ActorType, ev.ActorID, actorType, actorID)
	}
}

// wantLocked stops the test unless a band says the page is locked, or not.
func wantLocked(t *testing.T, what string, band map[string]any, locked bool) {
	t.Helper()
	if band["locked"] != locked {
		t.Fatalf("%s: the band says locked %v, want %v: %v", what, band["locked"], locked, band)
	}
}

// TestOnlyWhoMaySetAWorkflowSetsItOnAPage is DOC-011: the right to edit is not the right to put
// a page under a workflow or to change its review period; a custom role without page.workflow is
// refused on both routes, and the default editor may.
func TestOnlyWhoMaySetAWorkflowSetsItOnAPage(t *testing.T) {
	e := newEnv(t)
	w := newReviewWorld(e, "DPA")
	role := w.root.ok("POST", "/api/v1/admin/roles", map[string]any{"scope": permissions.ScopeSpace, "name": "Writer without workflow",
		"description": "", "permissions": []string{permissions.SpaceView, permissions.PageEdit}})["id"].(string)
	writer := e.user("dpa-writer@example.com", identity.PermUseProduct)
	w.admin.ok("PUT", "/api/v1/spaces/"+w.space+"/role-assignments", map[string]any{
		"subject": map[string]any{"type": permissions.SubjectUser, "id": writer.id}, "roles": []any{role}})
	page := w.author.page(w.space, w.home, "Guarded", "text")

	writer.want(403, "PUT", "/api/v1/pages/"+page+"/workflow", map[string]any{"workflow_id": w.workflow})
	if n := e.count("SELECT count(*) FROM page_control WHERE page_id = $1", page); n != 0 {
		t.Fatal("a refused assignment left the page under control")
	}
	w.author.ok("PUT", "/api/v1/pages/"+page+"/workflow", map[string]any{"workflow_id": w.workflow})
	writer.want(403, "PUT", "/api/v1/pages/"+page+"/review-period", map[string]any{"months": 6})
	writer.want(403, "PUT", "/api/v1/pages/"+page+"/workflow", map[string]any{"workflow_id": nil})
	if w.state(page) == "" {
		t.Fatal("a writer without page.workflow took the page out of control")
	}
}

// TestAWorkflowNeedsANameOfItsOwnAndKindsToGovern is DOC-100: a workflow without a name, or with
// the name of another in the space whatever its case, stores nothing; an archived workflow frees
// its name; a space assignment that names no kind is refused and changes nothing.
func TestAWorkflowNeedsANameOfItsOwnAndKindsToGovern(t *testing.T) {
	e := newEnv(t)
	w := newControlWorld(e, "DPB")
	before := e.count("SELECT count(*) FROM workflow_versions")
	w.admin.want(400, "POST", "/api/v1/spaces/"+w.space+"/workflows", map[string]any{"name": "", "definition": reviewFlow()})
	if code := w.admin.want(409, "POST", "/api/v1/spaces/"+w.space+"/workflows", map[string]any{"name": "REVIEW", "definition": reviewFlow()}); !strings.Contains(code, "workflow_name_taken") {
		t.Fatalf("a name taken in another case: %s", code)
	}
	if e.count("SELECT count(*) FROM workflows WHERE space_id = $1", w.space) != 1 || e.count("SELECT count(*) FROM workflow_versions") != before {
		t.Fatal("a refused workflow was stored")
	}

	w.admin.want(400, "PUT", "/api/v1/spaces/"+w.space+"/workflow", map[string]any{"workflow_id": w.workflow, "kinds": []string{}})
	if n := e.count("SELECT count(*) FROM space_workflows WHERE space_id = $1", w.space); n != 0 {
		t.Fatal("a space assignment without kinds was stored")
	}

	w.admin.ok("POST", "/api/v1/workflows/"+w.workflow+"/archive", map[string]any{})
	w.admin.ok("POST", "/api/v1/spaces/"+w.space+"/workflows", map[string]any{"name": "Review", "definition": reviewFlow()})
}

// TestEveryStepIsOnRecordWithItsNameAndWho is DOC-104 and DOC-1000: a step by hand, an approval,
// a withdrawal and the step a passed review takes each say which step, from where to where, on
// which version, and who took it; the date a round must be answered by is on record too.
func TestEveryStepIsOnRecordWithItsNameAndWho(t *testing.T) {
	e := newEnv(t)
	w := newReviewWorld(e, "DPC")
	page := w.controlled("Recorded", "text")
	w.step(page, "submit")
	ev := e.lastAudit("page.transition", page)
	wantActor(t, "the step", ev, "user", w.author.id)
	wantDetails(t, ev, map[string]any{"transition": "submit", "transition_name": "Send for review", "from": "draft", "to": "review", "version": float64(1)})
	w.step(page, "approve")
	wantDetails(t, e.lastAudit("page.approved", page), map[string]any{"transition": "approve", "transition_name": "Approve", "from": "review", "to": "approved"})
	w.step(page, "withdraw")
	wantDetails(t, e.lastAudit("page.withdrawn", page), map[string]any{"transition": "withdraw", "transition_name": "Withdraw", "from": "approved", "to": "withdrawn"})

	reviewed := w.reviewedPage(w.workflowOf("Due", dueDef(review("any", 0, entry("user", w.r1.id)), 5, 1, "")), "Reviewed")
	due := e.lastAudit("page.review_due_set", reviewed)
	wantActor(t, "the due date", due, "system", "workflow")
	wantDetails(t, due, map[string]any{"stage": float64(1), "working_days": float64(5)})
	if s, _ := due.Details["due_at"].(string); s == "" {
		t.Fatalf("the due date is not on record: %v", due.Details)
	}
	if code, out := w.answer(w.r1, reviewed, "approve"); code != 200 {
		t.Fatalf("%d %s", code, out)
	}
	passed := e.lastAudit("page.review_approved", reviewed)
	if passed.ActorID != w.r1.id && passed.ActorID != "workflow" {
		t.Fatalf("the passed review's actor: %s %s", passed.ActorType, passed.ActorID)
	}
	wantDetails(t, passed, map[string]any{"transition": "approve", "transition_name": "Approve", "from": "review", "to": "approved"})
	approved := e.lastAudit("page.approved", reviewed)
	wantActor(t, "the approval after a review", approved, "system", "workflow")
	wantDetails(t, approved, map[string]any{"transition": "approve", "transition_name": "Approve", "from": "review", "to": "approved",
		"caused_by": w.r1.id})
}

// TestARenameNeverChangesWhatAStepAsks is DOC-120: a condition names a label by its word, so a
// label the newest version of a workflow names cannot be renamed; once the step no longer
// names it, it can.
func TestARenameNeverChangesWhatAStepAsks(t *testing.T) {
	e := newEnv(t)
	w := newControlWorld(e, "DPD")
	def := reviewFlow()
	def["transitions"].([]any)[0].(map[string]any)["conditions"] = map[string]any{"match": "all",
		"tests": []any{map[string]any{"kind": "label_absent", "label": "unchecked"}}}
	flow := w.admin.ok("POST", "/api/v1/spaces/"+w.space+"/workflows", map[string]any{"name": "Checked", "definition": def})["id"].(string)
	page := w.author.page(w.space, w.home, "Labelled", "text")
	w.author.ok("POST", "/api/v1/pages/"+page+"/labels", map[string]any{"label": "unchecked"})

	if out := w.admin.want(409, "POST", "/api/v1/spaces/"+w.space+"/labels/rename", map[string]any{"from": "unchecked", "to": "checked"}); !strings.Contains(out, "label_in_condition") {
		t.Fatalf("a rename of a label a condition names: %s", out)
	}
	if e.count("SELECT count(*) FROM page_labels WHERE page_id = $1 AND label = 'unchecked'", page) != 1 {
		t.Fatal("a refused rename changed the label")
	}
	// Another label is renamed as before.
	w.author.ok("POST", "/api/v1/pages/"+page+"/labels", map[string]any{"label": "draft-note"})
	w.admin.ok("POST", "/api/v1/spaces/"+w.space+"/labels/rename", map[string]any{"from": "draft-note", "to": "note"})
	// Once the step no longer names the label, and no page follows the version that did, the
	// rename goes ahead.
	w.admin.ok("PUT", "/api/v1/workflows/"+flow, map[string]any{"name": "Checked", "description": "", "definition": reviewFlow(), "base_version": 1})
	w.admin.ok("POST", "/api/v1/spaces/"+w.space+"/labels/rename", map[string]any{"from": "unchecked", "to": "checked"})
}

// TestAStatusMakesWayForTheStateOfAWorkflow is DOC-007: a page under control shows its state, not
// a status; a status set before is cleared, with the old status on record, and setting one is
// refused while the page is controlled.
func TestAStatusMakesWayForTheStateOfAWorkflow(t *testing.T) {
	e := newEnv(t)
	w := newControlWorld(e, "DPE")
	page := w.author.page(w.space, w.home, "With status", "text")
	w.author.ok("PUT", "/api/v1/pages/"+page+"/stage", map[string]any{"text": "Needs review", "color": "purple"})
	w.author.ok("PUT", "/api/v1/pages/"+page+"/workflow", map[string]any{"workflow_id": w.workflow})
	if got := e.scalar("SELECT stage_text FROM pages WHERE id = $1", page); got != "" {
		t.Fatalf("the status stayed beside the state: %q", got)
	}
	wantDetails(t, e.lastAudit("page.controlled", page), map[string]any{"status_cleared": "Needs review"})
	if out := w.author.want(409, "PUT", "/api/v1/pages/"+page+"/stage", map[string]any{"text": "Early draft", "color": "yellow"}); !strings.Contains(out, "controlled_status") {
		t.Fatalf("a status on a controlled page: %s", out)
	}
	// Clearing an empty status asks nothing of the workflow.
	w.author.ok("PUT", "/api/v1/pages/"+page+"/stage", map[string]any{"text": "", "color": ""})
	// Out of control, a status can be set again.
	w.author.ok("PUT", "/api/v1/pages/"+page+"/workflow", map[string]any{"workflow_id": nil})
	w.author.ok("PUT", "/api/v1/pages/"+page+"/stage", map[string]any{"text": "Needs review", "color": "purple"})
}

// TestTheOldApprovalRuleStepsAsideForAWorkflow is DOC-1105: a controlled page is reviewed through
// its workflow, never through the approval of before, and a rule moved to a workflow stays as
// history that cannot be changed.
func TestTheOldApprovalRuleStepsAsideForAWorkflow(t *testing.T) {
	e := newEnv(t)
	w := newReviewWorld(e, "DPF")
	page := w.controlled("Controlled", "text")
	if out := w.author.want(409, "POST", "/api/v1/pages/"+page+"/approvals", map[string]any{"user_ids": []string{w.r1.id}}); !strings.Contains(out, `"controlled"`) {
		t.Fatalf("an approval round on a controlled page: %s", out)
	}
	if n := e.count("SELECT count(*) FROM approval_rounds WHERE page_id = $1", page); n != 0 {
		t.Fatal("a refused approval round was stored")
	}

	w.admin.ok("PUT", "/api/v1/spaces/"+w.space+"/approvals", map[string]any{"required": true, "approvers": []string{w.r1.id}})
	w.admin.ok("PUT", "/api/v1/pages/"+page+"/workflow", map[string]any{"workflow_id": nil})
	w.admin.ok("POST", "/api/v1/spaces/"+w.space+"/workflow/from-approval-rule", map[string]any{})
	if out := w.admin.want(409, "PUT", "/api/v1/spaces/"+w.space+"/approvals", map[string]any{"required": false, "approvers": []string{}}); !strings.Contains(out, "moved_to_workflow") {
		t.Fatalf("a change to a moved rule: %s", out)
	}
	if rule := w.admin.ok("GET", "/api/v1/spaces/"+w.space+"/approvals", nil); rule["required"] != true {
		t.Fatalf("the moved rule changed: %v", rule)
	}

	// The screen of the space workflow sends back what the assignment holds; changing the kinds
	// of the workflow made from the rule keeps it that workflow.
	var moved map[string]any
	for _, item := range w.admin.ok("GET", "/api/v1/spaces/"+w.space+"/workflows", nil)["workflows"].([]any) {
		if wf := item.(map[string]any); wf["space_workflow"] == true {
			moved = wf
		}
	}
	if moved == nil || len(moved["space_kinds"].([]any)) == 0 {
		t.Fatalf("the list does not give the assignment of the space workflow: %v", moved)
	}
	w.admin.ok("PUT", "/api/v1/spaces/"+w.space+"/workflow", map[string]any{"workflow_id": moved["id"], "kinds": []string{"page"}, "exempt_labels": []string{}})
	if rule := w.admin.ok("GET", "/api/v1/spaces/"+w.space+"/approvals", nil); rule["moved_to_workflow"] != true {
		t.Fatalf("changing the kinds forgot the move: %v", rule)
	}
	w.admin.want(409, "PUT", "/api/v1/spaces/"+w.space+"/approvals", map[string]any{"required": false, "approvers": []string{}})
}

// TestAStandInIsToldAsADelegationIs is DOC-608: when a stand-in takes the place of someone
// absent, the absent person and the authors hear of it, as when a reviewer is removed.
func TestAStandInIsToldAsADelegationIs(t *testing.T) {
	e := newEnv(t)
	w := newReviewWorld(e, "DPG")
	// The page was approved once, so the absent reviewer, who only views the space, may still
	// see it and be told; a page never approved does not exist for them (DOC-301).
	page := w.reviewedPage(w.workflowOf("Group", reviewedDef(review("any", 0, entry("group", w.group)))), "Stood in")
	if code, out := w.answer(w.r2, page, "approve"); code != 200 {
		t.Fatalf("%d %s", code, out)
	}
	w.r2.ok("PUT", "/api/v1/me/absence", map[string]any{"starts_on": "2000-01-01", "ends_on": "2999-12-31", "stand_in": w.r3.id})
	w.publishAs(w.author, page, "Stood in", "a change", false)
	w.step(page, "submit")
	e.deliver()
	if !w.isAsked(page, w.r3) || w.isAsked(page, w.r2) {
		t.Fatal("the stand-in did not take the place")
	}
	if notificationCount(e, w.r2, notify.TypeReviewerRemoved) != 1 {
		t.Fatal("the absent reviewer was not told someone stood in")
	}
	if notificationCount(e, w.author, notify.TypeReviewerRemoved) != 1 {
		t.Fatal("the author was not told who stood in")
	}
	// One fact, one record: the stand-in's entry, and no removal that never happened.
	wantDetails(t, e.lastAudit("page.review_stand_in", page), map[string]any{"absent": w.r2.id, "stand_in": w.r3.id})
	if e.auditActions("page.reviewer_removed") != 0 {
		t.Fatal("a stand-in is recorded as a removal")
	}
}

// TestABundleCarriesWhoReviewedAndWhatTheySaid is the rest of DOC-532: the record in a bundle
// names the reviewers of each round and keeps their answers with the reason given.
func TestABundleCarriesWhoReviewedAndWhatTheySaid(t *testing.T) {
	e := newEnv(t)
	w := newReviewWorld(e, "DPH")
	page := w.reviewedPage(w.workflowOf("One", reviewedDef(review("any", 0, entry("user", w.r1.id)))), "Bundled review")
	if code, out := w.answer(w.r1, page, "approve"); code != 200 {
		t.Fatalf("%d %s", code, out)
	}
	control := zipNames(t, bundleOf(t, w.admin, w.space))["control.json"]
	for _, want := range []string{page, `"user_id":"` + w.r1.id, `"comment":"a reason"`, `"reviewers":[{`} {
		if !strings.Contains(control, want) {
			t.Errorf("the bundle's record lacks %s", want)
		}
	}
}

// TestALockedReviewRefusesNewVersionsUntilItEnds is DOC-331: a review state that locks editing
// refuses a new version while its round runs, and says why; once the round ends the author
// publishes again. A workflow without the lock restarts review as before.
func TestALockedReviewRefusesNewVersionsUntilItEnds(t *testing.T) {
	e := newEnv(t)
	w := newReviewWorld(e, "DPJ")
	locked := reviewedDef(review("any", 0, entry("user", w.r1.id)))
	locked["states"].([]any)[1].(map[string]any)["lock_editing"] = true
	page := w.reviewedPage(w.workflowOf("Locked", locked), "Locked")
	wantLocked(t, "the author's band", w.control(w.author, page), true)
	wantLocked(t, "the reviewer's band", w.control(w.r1, page), true)
	body := map[string]any{"title": "Locked", "document": para("a change during review"), "base_version": w.head(page)}
	if out := w.author.want(409, "POST", "/api/v1/pages/"+page+"/publish", body); !strings.Contains(out, "locked_in_review") {
		t.Fatalf("a publish during a locked review: %s", out)
	}
	// A rename writes a version too, by another route.
	if out := w.author.want(409, "PATCH", "/api/v1/pages/"+page, map[string]any{"title": "Renamed in review"}); !strings.Contains(out, "locked_in_review") {
		t.Fatalf("a rename during a locked review: %s", out)
	}
	if w.head(page) != 1 || w.state(page) != "review" {
		t.Fatal("a refused version changed the page")
	}
	if code, out := w.answer(w.r1, page, "approve"); code != 200 {
		t.Fatalf("%d %s", code, out)
	}
	wantLocked(t, "after the round", w.control(w.author, page), false)
	w.publishAs(w.author, page, "Locked", "after the round", false)
	// In the second locked round a reader keeps the approved version and learns nothing of the lock.
	w.step(page, "submit")
	wantLocked(t, "a reader's band", w.control(w.reader, page), false)

	open := w.reviewedPage(w.workflowOf("Open", reviewedDef(review("any", 0, entry("user", w.r1.id)))), "Open")
	w.publishAs(w.author, open, "Open", "a change during review", false)
	if w.state(open) != "draft" {
		t.Fatalf("a change without the lock did not restart review: %s", w.state(open))
	}
}

// TestALockOutsideAReviewIsRefusedWhenSaved is DOC-331 through the API: only a review state
// may lock editing.
func TestALockOutsideAReviewIsRefusedWhenSaved(t *testing.T) {
	e := newEnv(t)
	w := newReviewWorld(e, "DPK")
	bad := reviewedDef(review("any", 0, entry("user", w.r1.id)))
	bad["states"].([]any)[0].(map[string]any)["lock_editing"] = true
	if out := w.admin.want(409, "POST", "/api/v1/spaces/"+w.space+"/workflows", map[string]any{"name": "Bad lock", "definition": bad}); !strings.Contains(out, "lock_not_in_review") {
		t.Fatalf("a lock on a draft state: %s", out)
	}
}

// Spec 116, D19: the load budget of the reports. Five thousand controlled pages are the most
// one space is expected to hold under control (09-enterprise/14-load-budget.md), and a report a
// screen shows must come back well inside the read limit of 15 seconds.
const (
	reportPages  = 5000
	reportBudget = 2 * time.Second
)

var reportKinds = []string{"states", "overdue", "periodic", "read", "approvals"}

// reportRuns is how often a report is asked for to measure it. The pool's counter also counts
// what the node does on its own in the same moment, such as reloading its settings every few
// seconds, which depends on how fast the runner is. That only adds queries, so the lowest of a
// few runs is what the report costs; the first run also fills caches, which the next ones keep.
const reportRuns = 5

// reportQueries is what each report costs in queries, for the space and across spaces: the
// lowest count of reportRuns runs, so the measure is the work of the request and not of the clock.
func reportQueries(w reviewWorld) map[string]int64 {
	w.e.t.Helper()
	out := map[string]int64{}
	for _, kind := range reportKinds {
		for _, path := range []string{"/api/v1/spaces/" + w.space + "/control-reports/" + kind, "/api/v1/control-reports/" + kind} {
			lowest, fastest := int64(-1), reportBudget*100
			for range reportRuns {
				before := db.Queries(w.e.app.Pool())
				start := time.Now()
				w.admin.ok("GET", path, nil)
				fastest = min(fastest, time.Since(start))
				if n := db.Queries(w.e.app.Pool()) - before; lowest < 0 || n < lowest {
					lowest = n
				}
			}
			out[path] = lowest
			w.e.t.Logf("%s: %v at best, %d queries at least", path, fastest, lowest)
			if timeBudgets() && fastest > reportBudget {
				w.e.t.Errorf("%s took %v at best, over its budget of %v", path, fastest, reportBudget)
			}
		}
	}
	return out
}

// TestReportsStayInBudgetOnFiveThousandControlledPages is DOC-1305: every report kind, for the
// space and across spaces, costs the same number of queries on one controlled page as on 5,001,
// each with a periodic review and a request to read; the times are bounded where the load budget
// is measured (timeBudgets).
func TestReportsStayInBudgetOnFiveThousandControlledPages(t *testing.T) {
	e := newEnv(t)
	w := newReviewWorld(e, "DPK")
	model := w.controlled("Model", "text")
	w.approve(model)
	small := reportQueries(w)

	e.newerPages(model, reportPages)
	// A copy of the model's control row for each filler, whatever columns the row has.
	e.sql(`INSERT INTO page_control SELECT (jsonb_populate_record(NULL::page_control, to_jsonb(pc) || jsonb_build_object('page_id', f.id))).*
		FROM page_control pc, pages f WHERE pc.page_id = $1 AND f.space_id = $2 AND f.title LIKE 'Filler %'`, model, w.space)
	// Half the periodic reviews are past their date; every page asks the group to read it.
	e.sql(`INSERT INTO periodic_reviews (page_id, version_number, due_at)
		SELECT p.id, 1, now() + CASE WHEN p.position % 2 = 0 THEN interval '-3 days' ELSE interval '30 days' END
		FROM pages p WHERE p.space_id = $1 ON CONFLICT DO NOTHING`, w.space)
	e.sql(`INSERT INTO read_requests (page_id, version_number, groups)
		SELECT p.id, 1, ARRAY[$2::uuid] FROM pages p JOIN page_control pc ON pc.page_id = p.id WHERE p.space_id = $1
		ON CONFLICT DO NOTHING`, w.space, w.group)
	if n := e.count("SELECT count(*) FROM page_control pc JOIN pages p ON p.id = pc.page_id WHERE p.space_id = $1", w.space); n != reportPages+1 {
		t.Fatalf("controlled pages: %d", n)
	}
	e.sql("ANALYZE")
	large := reportQueries(w)
	for path, n := range large {
		// The first call of each fills caches, so the small set may cost more, never less.
		if n > small[path] {
			t.Errorf("%s sends %d queries on 5,001 pages and %d on one: its cost grows with the pages", path, n, small[path])
		}
	}
}

// TestTheAuditorsExportHoldsWhoConfirmedReading is DOC-823 and D18: the export names who was
// asked to read which version and who confirmed it, and never asks the exporter to read the page
// for that; someone without the audit right gets no export.
func TestTheAuditorsExportHoldsWhoConfirmedReading(t *testing.T) {
	e := newEnv(t)
	w := newReviewWorld(e, "DPL")
	page := w.controlled("Read me", "text")
	w.approve(page)
	e.sql("INSERT INTO read_requests (page_id, version_number, groups) VALUES ($1, 1, ARRAY[$2::uuid])", page, w.group)
	e.sql(`INSERT INTO read_confirmations (page_id, version_number, user_id, confirmed_at) VALUES ($1, 1, $2, now()), ($1, 1, $3, NULL)`,
		page, w.r2.id, w.r3.id)
	if code, _ := w.author.do("GET", "/api/v1/spaces/"+w.space+"/auditor-export", nil); code != 403 {
		t.Fatalf("an author without the audit right: %d", code)
	}
	code, out := w.admin.do("GET", "/api/v1/spaces/"+w.space+"/auditor-export", nil)
	if code != 200 {
		t.Fatalf("%d %s", code, out)
	}
	if !strings.Contains(out, `"read_request"`) || !strings.Contains(out, w.group) {
		t.Fatal("the export does not say who was asked to read")
	}
	if !strings.Contains(out, `"read_confirmation"`) || !strings.Contains(out, w.r2.id) {
		t.Fatal("the export does not say who confirmed")
	}
	if strings.Contains(out, w.r3.id) {
		t.Fatal("the export counts someone who did not confirm as a confirmation")
	}
}

// TestAStepNeverWaitsForMail is DOC-1252: a mail server that fails does not stop a step; the step
// is taken and stays taken, and the mail is tried again until it leaves.
func TestAStepNeverWaitsForMail(t *testing.T) {
	e := newEnv(t)
	w := newReviewWorld(e, "DPI")
	f := &fakeSender{fail: true}
	queue := e.mailer(f)
	page := w.reviewedPage(w.workflowOf("Mailed", reviewedDef(review("any", 0, entry("user", w.r1.id)))), "Mailed")
	e.deliver()
	e.dueNow()
	if _, err := queue.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if w.state(page) != "review" || !w.isAsked(page, w.r1) {
		t.Fatalf("a failing mail server undid the step: %s", w.state(page))
	}
	if n := e.count("SELECT count(*) FROM mail_queue WHERE user_id = $1 AND status = 'queued' AND attempts = 1", w.r1.id); n != 1 {
		t.Fatalf("the failed mail does not wait to be tried again: %d", n)
	}
	f.mu.Lock()
	f.fail = false
	f.mu.Unlock()
	e.dueNow()
	if _, err := queue.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(f.sent) != 1 || f.sent[0].To != "dpi-r1@example.com" {
		t.Fatalf("the mail did not leave on the next try: %+v", f.sent)
	}
}
