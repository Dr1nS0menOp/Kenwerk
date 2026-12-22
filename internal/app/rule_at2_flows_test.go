// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/identity"
)

// The templates and parts of wave AT2 (spec 127) as they run: a page due for review, a page in the
// trash, messages without a page, the space of a new space and the day of a run.

// templateRule makes a rule from a template with its choices and switches it on.
func (u *user) templateRule(path, key string, choices map[string]any) string {
	u.e.t.Helper()
	made := u.ok("POST", path, fromTemplate(key, choices))
	if problems, _ := made["problems"].([]any); len(problems) > 0 {
		u.e.t.Fatalf("%s has problems: %v", key, problems)
	}
	id := made["id"].(string)
	u.enableTested(id)
	return id
}

// enableTested switches a rule on as its holder does: a rule with a dangerous step is tested first
// and confirmed.
func (u *user) enableTested(rule string) {
	u.e.t.Helper()
	read := u.ok("GET", "/api/v1/rules/"+rule, nil)
	body := map[string]any{"name": read["name"], "enabled": true, "definition": read["definition"]}
	if status, _ := u.do("PUT", "/api/v1/rules/"+rule, body); status == http.StatusConflict {
		u.ok("POST", "/api/v1/rules/"+rule+"/test", map[string]any{})
		body["confirm_dangerous"] = u.ok("GET", "/api/v1/rules/"+rule, nil)["definition_hash"]
		u.ok("PUT", "/api/v1/rules/"+rule, body)
	}
}

// said lists the texts of the rule notifications a person can read.
func (u *user) said() []string {
	u.e.t.Helper()
	out := []string{}
	for _, n := range u.notifications() {
		if n["type"] == "rule" {
			data, _ := n["data"].(map[string]any)
			out = append(out, fmt.Sprint(data["text"], " / ", n["page_title"]))
		}
	}
	return out
}

func (e *env) remindReviews() {
	e.t.Helper()
	if err := e.app.Pages().RemindReviews(context.Background()); err != nil {
		e.t.Fatal(err)
	}
}

func TestAPageDueForReviewGivesItsOwnerATask(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	rule := owner.templateRule("/api/v1/spaces/"+space+"/rules", "reviewDueTask", nil)
	owner.ok("PUT", "/api/v1/pages/"+page+"/review", map[string]any{"on": "2020-01-01"})

	e.remindReviews()
	e.settle()

	if run := lastRun(owner, rule); run["state"] != "done" || run["page_id"] != page {
		t.Fatalf("run %v", run)
	}
}

// One pass tells of at most 50 pages, so that a day with very many due pages does not use up the
// runs a rule has in an hour; the rest follow in the next pass, each once.
func TestOnePassTellsOfFiftyDuePagesAndTheNextOfTheRest(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	for i := range 55 {
		owner.page(space, nil, fmt.Sprint("Due ", i), "x")
	}
	e.sql("UPDATE pages SET review_on = '2020-01-01' WHERE space_id = $1 AND status = 'published'", space)
	due := e.count("SELECT count(*) FROM pages WHERE review_on = '2020-01-01'")

	e.remindReviews()
	if got := e.outboxCount("page.review_due"); got != 50 {
		t.Fatalf("%d in one pass", got)
	}
	e.remindReviews()
	e.remindReviews()
	if got := e.outboxCount("page.review_due"); got != due {
		t.Fatalf("%d of %d pages were told of", got, due)
	}
}

func TestAReviewDueRuleWhoseAccountMayNotSeeThePageDoesNothing(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	rule := owner.rule(space, "Due", map[string]any{"trigger": map[string]any{"kind": "page.review_due"},
		"actions": []map[string]any{{"type": "notify", "to": "user", "target_id": reader.id, "text": "{page.title} is due"}}})
	outsider := e.user("outsider@example.com", identity.PermUseProduct)
	e.sql("UPDATE automation_rules SET account_id = $2 WHERE id = $1", rule, outsider.id)
	owner.ok("PUT", "/api/v1/pages/"+page+"/review", map[string]any{"on": "2020-01-01"})

	e.remindReviews()
	e.settle()

	if got := e.ruleTexts(reader.id); len(got) != 0 {
		t.Fatalf("told %q", got)
	}
	wantRunReport(owner, rule, "not_visible")
}

// trashSetup is a space with the template that tells the owner of a deleted page, and a page another
// person owns.
func trashSetup(t *testing.T) (e *env, holder, pageOwner *user, space, page, rule string) {
	t.Helper()
	e = newEnv(t)
	holder, _, space, page = ruleTeam(t, e)
	pageOwner = e.user("page.owner@example.com", identity.PermUseProduct)
	holder.grant(space, "user", pageOwner.id, "editor")
	holder.ok("PUT", "/api/v1/pages/"+page+"/owner", map[string]any{"user_id": pageOwner.id})
	rule = holder.templateRule("/api/v1/spaces/"+space+"/rules", "tellOwnerDeleted", nil)
	return e, holder, pageOwner, space, page, rule
}

func TestTheOwnerOfAPageThatGoesToTheTrashIsToldItsTitle(t *testing.T) {
	e, holder, pageOwner, space, page, rule := trashSetup(t)
	title := holder.ok("GET", "/api/v1/pages/"+page, nil)["title"].(string)

	holder.want(http.StatusNoContent, "DELETE", "/api/v1/pages/"+page, nil)
	e.settle()

	if run := lastRun(holder, rule); run["state"] != "done" {
		t.Fatalf("run %v", run)
	}
	if got := strings.Join(pageOwner.said(), "|"); !strings.Contains(got, title) {
		t.Fatalf("the owner reads %q", got)
	}
	if pageOwner.unread() == 0 {
		t.Fatal("the count does not have it")
	}

	// Without the space there is neither the row nor its count.
	holder.ok("PUT", "/api/v1/spaces/"+space+"/grants", map[string]any{
		"subject": map[string]any{"type": "user", "id": pageOwner.id}, "permissions": []string{}})
	if got := pageOwner.said(); len(got) != 0 {
		t.Fatalf("still read: %q", got)
	}
	if got := pageOwner.unread(); got != 0 {
		t.Fatalf("still counted: %d", got)
	}
}

func TestAPageInTheTrashThatTheAccountOfTheRuleMayNotSeeIsNotNamed(t *testing.T) {
	e, holder, pageOwner, _, page, rule := trashSetup(t)
	outsider := e.user("outsider@example.com", identity.PermUseProduct)
	e.sql("UPDATE automation_rules SET account_id = $2 WHERE id = $1", rule, outsider.id)

	holder.want(http.StatusNoContent, "DELETE", "/api/v1/pages/"+page, nil)
	e.settle()

	if run := lastRun(holder, rule); run["report"] != "not_visible" {
		t.Fatalf("run %v", run)
	}
	if got := e.ruleTexts(pageOwner.id); len(got) != 0 {
		t.Fatalf("told %q", got)
	}
}

func TestARecipientWhoMayNotSeeThePageInTheTrashIsNotToldOfIt(t *testing.T) {
	e, holder, pageOwner, _, page, _ := trashSetup(t)
	holder.restrict(page, "view", holder.id)

	holder.want(http.StatusNoContent, "DELETE", "/api/v1/pages/"+page, nil)
	e.settle()

	if got := e.ruleTexts(pageOwner.id); len(got) != 0 {
		t.Fatalf("told %q", got)
	}
}

// A restriction of a page above holds for the page in the trash as it did before it went there.
func TestARestrictionFromAbovePersistsForAPageInTheTrash(t *testing.T) {
	for _, withParent := range []bool{false, true} {
		t.Run(fmt.Sprint("parent in the trash too ", withParent), func(t *testing.T) {
			e, holder, pageOwner, space, _, rule := trashSetup(t)
			parent := holder.page(space, nil, "Closed", "x")
			child := holder.page(space, parent, "Inside secret", "x")
			holder.ok("PUT", "/api/v1/pages/"+child+"/owner", map[string]any{"user_id": pageOwner.id})
			holder.restrict(parent, "view", holder.id)

			// The page goes first and its parent after it, both before the run is judged.
			holder.want(http.StatusNoContent, "DELETE", "/api/v1/pages/"+child, nil)
			if withParent {
				holder.want(http.StatusNoContent, "DELETE", "/api/v1/pages/"+parent, nil)
			}
			e.settle()

			if got := strings.Join(e.ruleTexts(pageOwner.id), "|"); strings.Contains(got, "Inside secret") {
				t.Fatalf("told %q", got)
			}
			// The first run is the one of the page, whose notice was made before that of its parent.
			if run := firstRun(holder, rule); !slices.Contains(stepNotes(run), "skipped:nobody_may_hear") {
				t.Fatalf("the run of the page ended %v", run)
			}
		})
	}
}

// A rule that does more than tell has no page to work on in the trash, as before this wave.
func TestARuleThatChangesAPageStillFindsAPageInTheTrashGone(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	rule := owner.rule(space, "Label", map[string]any{"trigger": map[string]any{"kind": "page.deleted"},
		"actions": []map[string]any{{"type": "add_label", "label": "x"}}})

	owner.want(http.StatusNoContent, "DELETE", "/api/v1/pages/"+page, nil)
	e.settle()

	if run := lastRun(owner, rule); run["report"] != "gone" {
		t.Fatalf("run %v", run)
	}
}

func TestAnArchivedSpaceIsToldToTheMembersWhoMaySeeIt(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	member := e.user("member@example.com", identity.PermUseProduct)
	outsider := e.user("outsider@example.com", identity.PermUseProduct)
	owner.grant(space, "user", member.id, "viewer")
	group := owner.groupWith("Team", member, outsider)
	rule := owner.templateRule("/api/v1/spaces/"+space+"/rules", "mailSpaceArchived", map[string]any{"group": group})
	// Words that name nothing of the space are held back by the right to see it alone.
	owner.rule(space, "Plain", eventRuleBody("space.archived", "notify", "user", outsider.id, "Plain news"))

	owner.ok("POST", "/api/v1/spaces/"+space+"/archive", nil)
	e.settle()

	if run := lastRun(owner, rule); run["state"] != "done" {
		t.Fatalf("run %v", run)
	}
	if got := e.ruleTexts(member.id); len(got) != 1 || !strings.Contains(got[0], "was archived") {
		t.Fatalf("the member was told %q", got)
	}
	if got := e.ruleTexts(outsider.id); len(got) != 0 {
		t.Fatalf("the outsider was told %q", got)
	}
	if len(member.said()) != 1 || member.unread() != 1 {
		t.Fatalf("the member reads %q, unread %d", member.said(), member.unread())
	}
	owner.ok("PUT", "/api/v1/spaces/"+space+"/grants", map[string]any{
		"subject": map[string]any{"type": "user", "id": member.id}, "permissions": []string{}})
	if len(member.said()) != 0 || member.unread() != 0 {
		t.Fatalf("after losing the space: %q, unread %d", member.said(), member.unread())
	}
}

func TestANewSpaceGetsAPageFromTheTemplateWhenTheAccountMayMakeOne(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	tpl := root.ok("POST", "/api/v1/admin/templates", map[string]any{"name": "Start", "document": para("welcome")})["id"].(string)
	rule := root.templateRule("/api/v1/admin/rules", "starterPagesInNewSpace", map[string]any{"template": tpl})

	mine, _ := root.space("NEW")
	e.settle()

	if run := lastRun(root, rule); run["state"] != "done" {
		t.Fatalf("run %v", run)
	}
	if got := e.count("SELECT count(*) FROM pages WHERE space_id = $1 AND title = 'Start here'", mine); got != 1 {
		t.Fatalf("%d pages", got)
	}

	maker := e.user("maker@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	theirs, _ := maker.space("OTHER")
	e.settle()

	if got := e.count("SELECT count(*) FROM pages WHERE space_id = $1 AND title = 'Start here'", theirs); got != 0 {
		t.Fatalf("a page was made in a space the account may not write in: %d", got)
	}
	if notes := stepNotes(lastRun(root, rule)); !slices.Contains(notes, "skipped:account_may_not") {
		t.Fatalf("steps %v", notes)
	}
}

func TestTheDayOfARunIsTheDayInTheTimeZoneOfTheInstance(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	rule := owner.rule(space, "Day", map[string]any{"trigger": map[string]any{"kind": "page.commented"},
		"actions": []map[string]any{{"type": "notify", "to": "user", "target_id": reader.id, "text": "{run.date}"}}})

	reader.comment(page, "hello")
	e.settle()

	if run := lastRun(owner, rule); run["state"] != "done" {
		t.Fatalf("run %v", run)
	}
	// The instance of a test is in UTC; a run near midnight may be on either day.
	today, yesterday := time.Now().UTC().Format(time.DateOnly), time.Now().UTC().Add(-time.Minute).Format(time.DateOnly)
	if got := e.ruleTexts(reader.id); len(got) != 1 || (got[0] != today && got[0] != yesterday) {
		t.Fatalf("told %q", got)
	}
}
