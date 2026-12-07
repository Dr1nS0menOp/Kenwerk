// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/notify"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// leavingWorld is a space run by keeper, in which writer, who runs it too, wrote a page only
// writer may open (spec 114).
type leavingWorld struct {
	e                    *env
	root, keeper, writer *user
	space, home, alone   string
}

func (e *env) leavingWorld() leavingWorld {
	e.t.Helper()
	root := admin(e)
	keeper := e.user("keeper@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	writer := e.user("writer@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	space, home := keeper.space("FIN")
	keeper.grant(space, "user", writer.id, permissions.TemplateSpaceAdmin)
	alone := writer.page(space, nil, "Salaries", "x")
	writer.restrict(alone, "view", writer.id)
	return leavingWorld{e: e, root: root, keeper: keeper, writer: writer, space: space, home: home, alone: alone}
}

func (w leavingWorld) disable(u *user) {
	w.e.t.Helper()
	w.root.ok("POST", "/api/v1/admin/users/"+u.id+"/disable", nil)
}

func orphanedRows(e *env, u *user) int {
	return notificationCount(e, u, notify.TypeRestrictionOrphaned)
}

// orphanedNotification is the last row of a page nobody can open that u was given, or nil.
func orphanedNotification(u *user) map[string]any {
	var found map[string]any
	for _, n := range u.notifications() {
		if n["type"] == notify.TypeRestrictionOrphaned {
			found = n
		}
	}
	return found
}

// audited is what the audit of the space holds for one action.
func (w leavingWorld) audited(action string) []audit.Stored {
	w.e.t.Helper()
	events, err := audit.List(context.Background(), w.e.app.Pool(), audit.Filter{Action: action, SpaceID: w.space, Limit: 10})
	if err != nil {
		w.e.t.Fatal(err)
	}
	return events
}

// ownerOf is who owns a page as the user's screen counts it.
func ownerOf(e *env, page string) string {
	return e.scalar("SELECT COALESCE(owner_id, created_by)::text FROM pages WHERE id = $1", page)
}

// ACC-073: the people who run the space hear of it, on the home page, without the title.
func TestTheAdministratorsOfASpaceHearWhenARestrictedPageHasNobodyLeft(t *testing.T) {
	e := newEnv(t)
	w := e.leavingWorld()
	w.disable(w.writer)
	deliver(t, e)
	if n := orphanedRows(e, w.keeper); n != 1 {
		t.Fatalf("the administrator of the space got %d rows", n)
	}
	if n := orphanedRows(e, w.root); n != 0 {
		t.Fatal("someone who does not run the space was told")
	}
	body := w.keeper.want(200, "GET", "/api/v1/me/notifications", nil)
	if strings.Contains(body, "Salaries") || strings.Contains(body, w.alone) {
		t.Fatalf("the row names the page: %s", body)
	}
	found := orphanedNotification(w.keeper)
	if found == nil || found["page_id"] != w.home || found["space_id"] != w.space {
		t.Fatalf("the row hangs on the home page of the space: %v", found)
	}
	if data, _ := found["data"].(map[string]any); data["pages"] != float64(1) {
		t.Fatalf("the row counts the pages: %v", found["data"])
	}
	// Running the worker again tells nobody twice.
	deliver(t, e)
	if n := orphanedRows(e, w.keeper); n != 1 {
		t.Fatalf("a second run added rows: %d", n)
	}
}

// ACC-073: an account that ends, or is anonymised, leaves the page behind as disabling does.
func TestEndingOrAnonymisingTheLastPersonAlsoTells(t *testing.T) {
	e := newEnv(t)
	w := e.leavingWorld()
	other := e.user("other@example.com", identity.PermUseProduct)
	w.keeper.grant(w.space, "user", other.id, permissions.TemplateSpaceAdmin)
	theirs := other.page(w.space, nil, "Reviews", "x")
	other.restrict(theirs, "view", other.id)

	e.sql("UPDATE users SET expires_at = now() - interval '1 minute' WHERE id = $1", w.writer.id)
	if err := e.app.Identity().EndExpiredAccounts(context.Background()); err != nil {
		t.Fatal(err)
	}
	w.root.ok("POST", "/api/v1/admin/users/"+other.id+"/anonymise", map[string]any{"reason": "left the company"})
	deliver(t, e)
	if n := orphanedRows(e, w.keeper); n != 2 {
		t.Fatalf("an end and an anonymisation give a row each: %d", n)
	}
}

func TestNobodyIsToldWhileSomeoneIsStillOnTheRestriction(t *testing.T) {
	e := newEnv(t)
	w := e.leavingWorld()
	colleague := e.user("colleague@example.com", identity.PermUseProduct)
	w.keeper.grant(w.space, "user", colleague.id, permissions.TemplateManager)
	shared := colleague.page(w.space, nil, "Shared", "x")
	colleague.restrict(shared, "view", colleague.id, w.keeper.id)
	group := w.root.ok("POST", "/api/v1/admin/groups", map[string]any{"name": "Payroll"})["id"].(string)
	w.root.want(204, "PUT", "/api/v1/admin/groups/"+group+"/members/"+colleague.id, nil)
	byGroup := colleague.page(w.space, nil, "Through a group", "x")
	colleague.ok("PUT", "/api/v1/pages/"+byGroup+"/restrictions", map[string]any{"kind": "view",
		"subjects": []any{map[string]any{"type": "group", "id": group}}})

	// Back before the worker ran: nothing was left behind.
	w.disable(w.writer)
	w.root.ok("POST", "/api/v1/admin/users/"+w.writer.id+"/enable", nil)
	deliver(t, e)
	if n := orphanedRows(e, w.keeper); n != 0 {
		t.Fatalf("someone re-enabled left nothing behind: %d", n)
	}
	w.disable(colleague)
	deliver(t, e)
	if n := orphanedRows(e, w.keeper); n != 0 {
		t.Fatalf("a restriction with someone on it, or a group, is no page left behind: %d", n)
	}
	// A group on a restriction counts as someone, whoever is in it today.
	if pages := w.keeper.ok("GET", "/api/v1/spaces/"+w.space+"/orphaned-pages", nil)["pages"].([]any); len(pages) != 0 {
		t.Fatalf("listed as left behind: %v", pages)
	}
}

func TestOneLeaverWithPagesInTwoSpacesGivesARowPerSpace(t *testing.T) {
	e := newEnv(t)
	w := e.leavingWorld()
	second, _ := w.keeper.space("HR")
	w.keeper.grant(second, "user", w.writer.id, permissions.TemplateSpaceAdmin)
	there := w.writer.page(second, nil, "Contracts", "x")
	w.writer.restrict(there, "view", w.writer.id)
	w.disable(w.writer)
	deliver(t, e)
	if n := e.count(`SELECT count(DISTINCT space_id) FROM notifications WHERE user_id = $1 AND type = $2`,
		w.keeper.id, notify.TypeRestrictionOrphaned); n != 2 {
		t.Fatalf("one row per space: %d spaces", n)
	}
}

// ACC-073: a space administrator recovers a page that nobody can open, with a reason.
func TestASpaceAdministratorRecoversAPageNobodyCanOpen(t *testing.T) {
	e := newEnv(t)
	w := e.leavingWorld()
	list := "/api/v1/spaces/" + w.space + "/orphaned-pages"
	if pages := w.keeper.ok("GET", list, nil)["pages"].([]any); len(pages) != 0 {
		t.Fatalf("too early: %v", pages)
	}
	w.disable(w.writer)
	body := w.keeper.want(200, "GET", list, nil)
	if strings.Contains(body, "Salaries") {
		t.Fatalf("the list names the page: %s", body)
	}
	pages := w.keeper.ok("GET", list, nil)["pages"].([]any)
	if len(pages) != 1 || pages[0].(map[string]any)["id"] != w.alone {
		t.Fatalf("listed: %v", pages)
	}
	w.keeper.want(404, "GET", "/api/v1/pages/"+w.alone, nil)
	recover := list + "/" + w.alone + "/recover"
	w.keeper.want(400, "POST", recover, map[string]any{"reason": " "})
	w.keeper.want(204, "POST", recover, map[string]any{"reason": "the writer left"})
	w.keeper.want(200, "GET", "/api/v1/pages/"+w.alone, nil)
	if pages := w.keeper.ok("GET", list, nil)["pages"].([]any); len(pages) != 0 {
		t.Fatalf("still listed: %v", pages)
	}
	if events := w.audited("access.recovered"); len(events) != 1 || events[0].Details["by"] != "space_administrator" || events[0].ActorID != w.keeper.id {
		t.Fatalf("the recovery is audited in the space: %+v", events)
	}
	if e.outboxCount("access.recovered") != 1 {
		t.Fatal("no outbox event")
	}
}

func TestRecoveringAnOrphanedPageIsRefusedWhenItIsNotTheirsToRecover(t *testing.T) {
	e := newEnv(t)
	w := e.leavingWorld()
	viewer := e.user("viewer@example.com", identity.PermUseProduct)
	w.keeper.grant(w.space, "user", viewer.id, permissions.TemplateEditor)
	elsewhere, _ := w.keeper.space("OTHER")
	open := w.writer.page(w.space, nil, "Open", "x")
	reason := map[string]any{"reason": "the writer left"}
	recoverIn := func(space, page string) string {
		return "/api/v1/spaces/" + space + "/orphaned-pages/" + page + "/recover"
	}

	// Still someone on it: the writer is active.
	w.keeper.want(409, "POST", recoverIn(w.space, w.alone), reason)
	w.disable(w.writer)
	// Not someone who runs the space.
	viewer.want(403, "GET", "/api/v1/spaces/"+w.space+"/orphaned-pages", nil)
	viewer.want(403, "POST", recoverIn(w.space, w.alone), reason)
	// Through another space the keeper runs.
	w.keeper.want(404, "POST", recoverIn(elsewhere, w.alone), reason)
	// A page that has no restriction at all.
	w.keeper.want(409, "POST", recoverIn(w.space, open), reason)
	// Back in the meantime.
	w.root.ok("POST", "/api/v1/admin/users/"+w.writer.id+"/enable", nil)
	w.keeper.want(409, "POST", recoverIn(w.space, w.alone), reason)
	if n := e.count("SELECT count(*) FROM page_restrictions WHERE subject_id = $1", w.keeper.id); n != 0 {
		t.Fatalf("a refusal added the keeper to %d restrictions", n)
	}
	if e.auditActions("access.recovered") != 0 {
		t.Fatal("a refusal was recorded as a recovery")
	}
}

// D4: a restriction above that still has people on it is theirs to keep.
func TestARestrictionAboveThatStillHasSomeoneIsNeverOpened(t *testing.T) {
	e := newEnv(t)
	w := e.leavingWorld()
	guard := e.user("guard@example.com", identity.PermUseProduct)
	w.keeper.grant(w.space, "user", guard.id, permissions.TemplateEditor)
	parent := w.writer.page(w.space, nil, "Board", "x")
	child := w.writer.page(w.space, parent, "Minutes", "x")
	w.writer.restrict(parent, "view", w.writer.id, guard.id)
	w.writer.restrict(child, "view", w.writer.id)
	held := w.writer.page(w.space, nil, "Held", "x")
	w.writer.restrict(held, "view", w.writer.id)
	w.writer.restrict(held, "edit", w.writer.id, guard.id)
	w.disable(w.writer)

	body := w.keeper.want(409, "POST", "/api/v1/spaces/"+w.space+"/orphaned-pages/"+child+"/recover",
		map[string]any{"reason": "the writer left"})
	if !strings.Contains(body, "restriction_held") {
		t.Fatalf("the refusal says why: %s", body)
	}
	if n := e.count("SELECT count(*) FROM page_restrictions WHERE subject_id = $1", w.keeper.id); n != 0 {
		t.Fatalf("the keeper was added to %d restrictions", n)
	}
	// An edit restriction with someone on it stays theirs; the view restriction opens.
	w.keeper.want(204, "POST", "/api/v1/spaces/"+w.space+"/orphaned-pages/"+held+"/recover",
		map[string]any{"reason": "the writer left"})
	w.keeper.want(200, "GET", "/api/v1/pages/"+held, nil)
	if n := e.count("SELECT count(*) FROM page_restrictions WHERE page_id = $1 AND kind = 'edit' AND subject_id = $2",
		held, w.keeper.id); n != 0 {
		t.Fatal("an edit restriction with someone on it was widened")
	}
}

// ADM-010: the pages of someone who left go to a colleague, as far as the colleague can see them.
func TestAnAdministratorHandsOverThePagesOfSomeoneWhoLeft(t *testing.T) {
	e := newEnv(t)
	w := e.leavingWorld()
	carol := e.user("carol@example.com", identity.PermUseProduct)
	w.keeper.grant(w.space, "user", carol.id, permissions.TemplateViewer)
	first := w.writer.page(w.space, nil, "Plan", "x")
	second := w.writer.page(w.space, nil, "Budget", "x")
	w.disable(w.writer)
	reach := "/api/v1/admin/users/" + w.writer.id + "/reach"
	if n := w.root.ok("GET", reach, nil)["pages_owned"]; n != float64(3) {
		t.Fatalf("owned before: %v", n)
	}
	changed := e.scalar("SELECT updated_at::text FROM pages WHERE id = $1", first)

	got := w.root.ok("POST", "/api/v1/admin/users/"+w.writer.id+"/handover", map[string]any{"to": carol.id})
	if got["handed"] != float64(2) || got["kept"] != float64(1) {
		t.Fatalf("the answer: %v", got)
	}
	if owners := []string{ownerOf(e, first), ownerOf(e, second), ownerOf(e, w.alone)}; owners[0] != carol.id ||
		owners[1] != carol.id || owners[2] != w.writer.id {
		t.Fatalf("handed over only what the receiver can see; owners now %v", owners)
	}
	if now := e.scalar("SELECT updated_at::text FROM pages WHERE id = $1", first); now != changed {
		t.Fatal("handing over made the page look changed")
	}
	if n := w.root.ok("GET", reach, nil)["pages_owned"]; n != float64(1) {
		t.Fatalf("owned after: %v", n)
	}
	wantHandOverRecorded(w, 2)
}

// wantHandOverRecorded checks the audit of the space and the outbox after one hand-over.
func wantHandOverRecorded(w leavingWorld, pages int) {
	w.e.t.Helper()
	events := w.audited("page.owners_handed_over")
	if len(events) != 1 || events[0].ObjectID != w.writer.id || events[0].Details["pages"] != float64(pages) {
		w.e.t.Fatalf("the audit of the space: %+v", events)
	}
	if w.e.outboxCount("user.pages_handed_over") != 1 {
		w.e.t.Fatal("no outbox event")
	}
}

func TestAHandOverIsRefusedToSomeoneWhoCannotTakeIt(t *testing.T) {
	e := newEnv(t)
	w := e.leavingWorld()
	guest := e.userOfType("guest@example.com", identity.TypeGuest, identity.PermUseProduct)
	gone := e.user("gone@example.com", identity.PermUseProduct)
	w.disable(gone)
	path := "/api/v1/admin/users/" + w.writer.id + "/handover"
	for name, to := range map[string]string{"a guest": guest.id, "someone disabled": gone.id, "the leaver": w.writer.id,
		"nobody": "00000000-0000-7000-8000-000000000001"} {
		if status, out := w.root.do("POST", path, map[string]any{"to": to}); status != 400 {
			t.Errorf("%s: %d %s", name, status, out)
		}
	}
	w.keeper.want(403, "POST", path, map[string]any{"to": w.keeper.id})
	if n := e.count("SELECT count(*) FROM pages WHERE owner_id IS NOT NULL AND owner_id <> created_by"); n != 0 {
		t.Fatalf("a refusal handed over %d pages", n)
	}
	if e.auditActions("page.owners_handed_over") != 0 {
		t.Fatal("a refusal was audited as a hand-over")
	}
}

// D8: the count on the person's screen and the hand-over speak of the same pages.
func TestThePagesOwnedAreThePagesAHandOverMoves(t *testing.T) {
	e := newEnv(t)
	w := e.leavingWorld()
	template := w.writer.page(w.space, nil, "A template's own page", "x")
	e.sql("UPDATE pages SET kind = 'template' WHERE id = $1", template)
	w.writer.restrict(w.alone, "view")
	reach := "/api/v1/admin/users/" + w.writer.id + "/reach"
	if n := w.root.ok("GET", reach, nil)["pages_owned"]; n != float64(1) {
		t.Fatalf("a template's own page counts: %v", n)
	}
	got := w.root.ok("POST", "/api/v1/admin/users/"+w.writer.id+"/handover", map[string]any{"to": w.keeper.id})
	if got["handed"] != float64(1) || got["kept"] != float64(0) {
		t.Fatalf("the answer: %v", got)
	}
	if owner := e.scalar("SELECT COALESCE(owner_id, created_by)::text FROM pages WHERE id = $1", template); owner != w.writer.id {
		t.Fatal("a template's own page was handed over")
	}
}

// SEC-913: the date of disabling follows every change of status, also one the previous release makes.
func TestTheDateOfDisablingFollowsTheStatus(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	anna := e.user("anna@example.com", identity.PermUseProduct)
	disabledAt := func() string {
		return e.scalar("SELECT COALESCE(disabled_at::text, '') FROM users WHERE id = $1", anna.id)
	}
	if disabledAt() != "" {
		t.Fatal("an active account has a date of disabling")
	}
	root.ok("POST", "/api/v1/admin/users/"+anna.id+"/disable", nil)
	first := disabledAt()
	if first == "" {
		t.Fatal("disabling left no date")
	}
	if got := root.ok("GET", "/api/v1/admin/users/"+anna.id, nil)["disabled_at"]; got == nil {
		t.Fatal("the account does not show the date")
	}
	e.sql("UPDATE users SET display_name = 'Anna B' WHERE id = $1", anna.id)
	if disabledAt() != first {
		t.Fatal("another change moved the date")
	}
	root.ok("POST", "/api/v1/admin/users/"+anna.id+"/enable", nil)
	if disabledAt() != "" {
		t.Fatal("enabling kept the date")
	}
	e.sql("UPDATE users SET status = 'disabled' WHERE id = $1", anna.id)
	if disabledAt() == "" {
		t.Fatal("a change of status by plain SQL, as the previous release makes it, left no date")
	}
	left := disabledAt()
	root.ok("POST", "/api/v1/admin/users/"+anna.id+"/anonymise", map[string]any{"reason": "left"})
	if disabledAt() != left {
		t.Fatal("anonymising someone who left moved the date they left")
	}
}

// SEC-913: accounts disabled long ago, and not anonymised, are a reminder.
func TestAccountsDisabledLongAgoAreCountedAndListed(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	long := e.user("long@example.com", identity.PermUseProduct)
	recent := e.user("recent@example.com", identity.PermUseProduct)
	erased := e.user("erased@example.com", identity.PermUseProduct)
	script := root.ok("POST", "/api/v1/admin/service-accounts", map[string]any{"name": "Importer"})["id"].(string)
	for _, id := range []string{long.id, recent.id, erased.id, script} {
		root.ok("POST", "/api/v1/admin/users/"+id+"/disable", nil)
	}
	root.ok("POST", "/api/v1/admin/users/"+erased.id+"/anonymise", map[string]any{"reason": "left"})
	e.sql("UPDATE users SET disabled_at = now() - interval '91 days' WHERE id = ANY($1::uuid[])",
		[]string{long.id, erased.id, script})
	e.sql("UPDATE users SET disabled_at = now() - interval '89 days' WHERE id = $1", recent.id)

	attention := root.want(200, "GET", "/api/v1/admin/attention", nil)
	if !strings.Contains(attention, `{"kind":"accounts_left_long_ago","count":1}`) {
		t.Fatalf("the attention list: %s", attention)
	}
	listed := root.ok("GET", "/api/v1/admin/users?left_days=90", nil)
	users := listed["users"].([]any)
	if len(users) != 1 || users[0].(map[string]any)["id"] != long.id || listed["total"] != float64(1) {
		t.Fatalf("the list: %v", listed)
	}
	if got := root.ok("GET", "/api/v1/admin/users/"+long.id, nil)["left_long_ago"]; got != true {
		t.Fatal("the account does not say it was left long ago")
	}
	if got := root.ok("GET", "/api/v1/admin/users/"+recent.id, nil)["left_long_ago"]; got != false {
		t.Fatal("a recent one says it was left long ago")
	}
	if status, _ := root.do("GET", "/api/v1/admin/users?left_days=-1", nil); status != 400 {
		t.Fatalf("a negative number of days: %d", status)
	}
}
