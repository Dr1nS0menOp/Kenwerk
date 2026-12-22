// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/virusscan/virusscantest"
)

// The narrower ways a message of wave AT2 (spec 127) could reach someone it is not for.

// eventRuleBody is a rule of one message on a trigger.
func eventRuleBody(trigger, kind, to, target, text string) map[string]any {
	action := map[string]any{"type": kind, "to": to, "text": text}
	if target != "" {
		action["target_id"] = target
	}
	return map[string]any{"trigger": map[string]any{"kind": trigger}, "actions": []map[string]any{action}}
}

func TestAFileOfAWorkingVersionThatWasAddedIsNotNamedToAReader(t *testing.T) {
	e := newEnv(t)
	w := newControlWorld(e, "ATA")
	page := w.controlled("Procedure", "approved words")
	w.approve(page)
	rule := w.admin.rule(w.space, "Added", eventRuleBody("attachment.added", "notify", "user", w.reader.id, "{attachment.name}"))

	w.author.file(page, "secretdraft.pdf", "%PDF-1.4 words")
	e.settle()

	if got := e.ruleTexts(w.reader.id); len(got) != 0 {
		t.Fatalf("the reader was told %q", got)
	}
	wantStep(w.admin, rule, "skipped:nobody_may_hear")
}

func TestTheNameOfASpaceTheRecipientMayNotSeeIsNotSent(t *testing.T) {
	e := newEnv(t)
	owner, reader, _, page := ruleTeam(t, e)
	closed, _ := owner.space("CLOSED")
	// A rule of the instance: one of a space would not hear an event of another.
	rule := owner.enabledInstanceRule("Commented", eventRuleBody("page.commented", "notify", "user", reader.id, "{space.name}"))

	// The event names the space the page was in then, which the reader may not see.
	e.handle(uuid.New(), "comment.created", map[string]any{"page_id": page, "space_id": closed, "actor_id": owner.id, "editors_only": false})
	e.settle()

	if got := e.ruleTexts(reader.id); len(got) != 0 {
		t.Fatalf("the reader was told %q", got)
	}
	wantStep(owner, rule, "skipped:nobody_may_hear")
}

// wantStep fails unless the last run of a rule has a step with that state and note, so a test of
// silence cannot pass because no run was made.
func wantStep(u *user, rule, want string) {
	u.e.t.Helper()
	if run := lastRun(u, rule); !slices.Contains(stepNotes(run), want) {
		u.e.t.Fatalf("no step %s: %v", want, run)
	}
}

// wantRunReport fails unless the last run of a rule was skipped for that reason.
func wantRunReport(u *user, rule, want string) {
	u.e.t.Helper()
	if run := lastRun(u, rule); run["report"] != want {
		u.e.t.Fatalf("no report %s: %v", want, run)
	}
}

// A rule of the instance tells people who need not share anything with its account.
func TestAMessageWithoutAPageNamesNoAccountToItsReader(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	newcomer := e.user("newcomer@example.com", identity.PermUseProduct)
	sender := &fakeSender{}
	queue := e.mailer(sender)
	group := root.ok("POST", "/api/v1/admin/groups", map[string]any{"name": "Team"})["id"].(string)
	root.enableTested(root.instanceRule("Welcome", eventRuleBody("group.member_added", "email", "person", "", "Welcome")))

	root.want(204, "PUT", "/api/v1/admin/groups/"+group+"/members/"+newcomer.id, nil)
	e.settle()
	e.dueNow()
	if _, err := queue.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}

	list := newcomer.want(http.StatusOK, "GET", "/api/v1/me/notifications", nil)
	if !strings.Contains(list, `"rule"`) || strings.Contains(list, root.email) {
		t.Fatalf("list %s", list)
	}
	found := false
	for _, m := range sender.sent {
		if m.To != newcomer.email {
			continue
		}
		found = true
		if strings.Contains(m.Subject+m.Text+m.HTML, root.email) {
			t.Fatalf("the mail names the account: %+v", m)
		}
	}
	if !found {
		t.Fatalf("no mail: %+v", sender.sent)
	}
}

func TestARuleWhoseAccountMayNotSeeTheSpaceTellsNobodyOfIt(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, _ := ruleTeam(t, e)
	rule := owner.rule(space, "Archived", eventRuleBody("space.archived", "notify", "user", reader.id, "{rule.name}"))
	outsider := e.user("outsider@example.com", identity.PermUseProduct)
	e.sql("UPDATE automation_rules SET account_id = $2 WHERE id = $1", rule, outsider.id)

	owner.ok("POST", "/api/v1/spaces/"+space+"/archive", nil)
	e.settle()

	if got := e.ruleTexts(reader.id); len(got) != 0 {
		t.Fatalf("told %q", got)
	}
	if run := lastRun(owner, rule); run["state"] != "skipped" && len(stepNotes(run)) == 0 {
		t.Fatalf("run %v", run)
	}
}

func TestAMessageWithoutAPageIsNotForADeactivatedPerson(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, _ := ruleTeam(t, e)
	rule := owner.enabledInstanceRule("Archived", eventRuleBody("space.archived", "notify", "user", reader.id, "gone"))
	e.sql("UPDATE users SET status = $2 WHERE id = $1", reader.id, identity.StatusDisabled)

	owner.ok("POST", "/api/v1/spaces/"+space+"/archive", nil)
	e.settle()

	if got := e.ruleTexts(reader.id); len(got) != 0 {
		t.Fatalf("told %q", got)
	}
	wantStep(owner, rule, "skipped:nobody_may_hear")
}

func TestAMailOfAnArchivedSpaceLeadsToTheSpaceAndGoesToMembersOnly(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, _ := ruleTeam(t, e)
	sender := &fakeSender{}
	queue := e.mailer(sender)
	outsider := e.user("outsider@example.com", identity.PermUseProduct)
	group := owner.groupWith("Team", reader, outsider)
	owner.templateRule("/api/v1/spaces/"+space+"/rules", "mailSpaceArchived", map[string]any{"group": group})
	key := owner.ok("GET", "/api/v1/spaces/"+space, nil)["key"].(string)

	owner.ok("POST", "/api/v1/spaces/"+space+"/archive", nil)
	e.settle()
	e.dueNow()
	if _, err := queue.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}

	found := false
	for _, m := range sender.sent {
		if m.To == outsider.email {
			t.Fatalf("the outsider was mailed: %+v", m)
		}
		if m.To == reader.email {
			found = true
			if !strings.Contains(m.Text, "/spaces/"+key+"\n") || !strings.Contains(m.Text, "sent a message\n") {
				t.Fatalf("mail %q", m.Text)
			}
		}
	}
	if !found {
		t.Fatalf("no mail to the member: %+v", sender.sent)
	}
}

func TestAControlledPageInTheTrashIsNotNamed(t *testing.T) {
	e := newEnv(t)
	w := newControlWorld(e, "ATT")
	page := w.controlled("Procedure secret", "approved words")
	w.approve(page)
	rule := w.admin.rule(w.space, "Deleted", eventRuleBody("page.deleted", "notify", "user", w.reader.id, "{page.title}"))

	w.admin.want(http.StatusNoContent, "DELETE", "/api/v1/pages/"+page, nil)
	e.settle()

	if got := e.ruleTexts(w.reader.id); len(got) != 0 {
		t.Fatalf("told %q", got)
	}
	wantRunReport(w.admin, rule, "not_visible")
}

func TestADraftOfAnotherPersonInTheTrashIsNotNamedToItsOwner(t *testing.T) {
	e, holder, pageOwner, space, _, rule := trashSetup(t)
	draft := holder.ok("POST", "/api/v1/pages", map[string]any{"space_id": space, "title": "Unpublished secret"})["id"].(string)
	e.sql("UPDATE pages SET owner_id = $2 WHERE id = $1", draft, pageOwner.id)

	holder.want(http.StatusNoContent, "DELETE", "/api/v1/pages/"+draft, nil)
	e.settle()

	if got := strings.Join(e.ruleTexts(pageOwner.id), "|"); strings.Contains(got, "Unpublished secret") {
		t.Fatalf("told %q", got)
	}
	wantStep(holder, rule, "skipped:nobody_may_hear")
}

func TestThereIsNoAddressToGiveForAPageInTheTrash(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	rule := owner.rule(space, "Deleted", eventRuleBody("page.deleted", "notify", "user", reader.id, "{page.url}"))

	owner.want(http.StatusNoContent, "DELETE", "/api/v1/pages/"+page, nil)
	e.settle()

	if got := e.ruleTexts(reader.id); len(got) != 0 {
		t.Fatalf("told %q, run %v", got, lastRun(owner, rule))
	}
}

// A notice about a rule itself hangs on no page that is in the trash: its owner could not open it,
// and would not see that the run was left unfinished.
func TestAnInterruptedRunOfADeletedPageStillTellsItsOwner(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	owner.rule(space, "Deleted", eventRuleBody("page.deleted", "notify", "user", reader.id, "x"))
	owner.want(http.StatusNoContent, "DELETE", "/api/v1/pages/"+page, nil)
	e.deliver()

	for range 2 {
		e.leaveRunsRunning()
		e.failStaleJobs()
	}

	list := owner.want(http.StatusOK, "GET", "/api/v1/me/notifications", nil)
	if !strings.Contains(list, `"what":"failed"`) {
		t.Fatalf("the owner was not told that the run failed: %s", list)
	}
}

// A rule that reaches its limit still tells its owner.
func TestAPausedRuleOfADeletedPageStillTellsItsOwner(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	owner.ok("PUT", "/api/v1/admin/automation", map[string]any{"runs_per_hour": 1})
	second := owner.page(space, nil, "Second", "x")
	owner.rule(space, "Deleted", eventRuleBody("page.deleted", "notify", "user", owner.id, "x"))

	owner.want(http.StatusNoContent, "DELETE", "/api/v1/pages/"+page, nil)
	e.settle()
	owner.want(http.StatusNoContent, "DELETE", "/api/v1/pages/"+second, nil)
	e.settle()

	if e.count("SELECT count(*) FROM notifications WHERE user_id = $1 AND reason = 'paused'", owner.id) != 1 {
		t.Fatalf("the owner was not told that the rule paused: %d",
			e.count("SELECT count(*) FROM notifications WHERE user_id = $1", owner.id))
	}
}

func TestOnlyTheChosenGroupStartsTheWelcome(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	newcomer := e.user("newcomer@example.com", identity.PermUseProduct)
	chosen := root.ok("POST", "/api/v1/admin/groups", map[string]any{"name": "Chosen"})["id"].(string)
	other := root.ok("POST", "/api/v1/admin/groups", map[string]any{"name": "Other"})["id"].(string)
	root.templateRule("/api/v1/admin/rules", "welcomeMember", map[string]any{"group": chosen})

	root.want(204, "PUT", "/api/v1/admin/groups/"+other+"/members/"+newcomer.id, nil)
	e.settle()
	if got := e.ruleTexts(newcomer.id); len(got) != 0 {
		t.Fatalf("told %q", got)
	}

	root.want(204, "PUT", "/api/v1/admin/groups/"+chosen+"/members/"+newcomer.id, nil)
	e.settle()
	if got := e.ruleTexts(newcomer.id); len(got) != 1 {
		t.Fatalf("told %q", got)
	}
}

func TestTheDayIsTheOneOfTheZoneOfTheInstance(t *testing.T) {
	// The two zones are 26 hours apart, so the day of at least one of them is not the day in UTC.
	for _, zone := range []string{"Pacific/Kiritimati", "Etc/GMT+12"} {
		t.Run(zone, func(t *testing.T) {
			e := newEnv(t)
			owner, reader, space, page := ruleTeam(t, e)
			root := admin(e)
			general := root.ok("GET", "/api/v1/admin/settings/general", nil)
			general["default_time_zone"] = zone
			root.ok("PUT", "/api/v1/admin/settings/general", general)
			owner.rule(space, "Day", eventRuleBody("page.commented", "notify", "user", reader.id, "{run.date}"))
			location, err := time.LoadLocation(zone)
			if err != nil {
				t.Fatal(err)
			}

			before := time.Now().In(location).Format(time.DateOnly)
			reader.comment(page, "hello")
			e.settle()
			after := time.Now().In(location).Format(time.DateOnly)

			if got := e.ruleTexts(reader.id); len(got) != 1 || (got[0] != before && got[0] != after) {
				t.Fatalf("told %q, want %s", got, after)
			}
		})
	}
}

func TestAFileRefusedOnAPageOfARuleIsToldWithItsPage(t *testing.T) {
	s := newScannerSetup(t, withScanner(virusscantest.NewClamd(t).Address))
	reader := s.user("reader@example.com", identity.PermUseProduct)
	s.owner.grant(s.space, "user", reader.id, "viewer")
	group := s.admin.groupWith("Team", reader)
	s.owner.templateRule("/api/v1/spaces/"+s.space+"/rules", "refusedFileAlert", map[string]any{"group": group})

	s.refused(s.owner, s.page, "invoice.pdf")

	if got := reader.said(); len(got) != 1 || !strings.Contains(got[0], "refused by the virus scanner") {
		t.Fatalf("told %q", got)
	}
}
