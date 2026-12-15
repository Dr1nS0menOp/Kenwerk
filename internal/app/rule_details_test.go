// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// The details of a rule, who may change it, the reason of a take-over, and what a failure tells the
// owner (spec 121, wave AU11).

// withDetails adds details to the body of a rule.
func withDetails(body map[string]any, details map[string]any) map[string]any {
	for key, value := range details {
		body[key] = value
	}
	return body
}

// tagDefinition is a rule that cannot do harm, for the tests of the details.
func tagDefinition(label string) map[string]any {
	return onComment(map[string]any{"type": "add_label", "label": label})
}

// detailsAre says whether a rule has these details.
func detailsAre(rule map[string]any, description, labels, who, notice, template string) bool {
	return rule["description"] == description && fmt.Sprint(rule["labels"]) == labels &&
		rule["who_may_change"] == who && rule["failure_notice"] == notice && rule["from_template"] == template
}

func TestARuleKeepsItsDetailsAndAnOldClientNeverWipesThem(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	made := owner.ok("POST", "/api/v1/spaces/"+space+"/rules", withDetails(ruleBody("Tag", false, tagDefinition("x")), map[string]any{
		"description": "  Labels new comments.  ", "labels": []string{"Beta Test", "alpha", "alpha"},
		"who_may_change": "managers", "failure_notice": "every", "from_template": "labelNew"}))
	id := made["id"].(string)
	if !detailsAre(made, "Labels new comments.", "[alpha beta-test]", "managers", "every", "labelNew") {
		t.Fatalf("the rule came back as %v", made)
	}
	// A client that knows none of the details, and a call that only switches the rule on or off.
	owner.ok("PUT", "/api/v1/rules/"+id, ruleBody("Tag", true, tagDefinition("x")))
	owner.ok("PUT", "/api/v1/rules/"+id, ruleBody("Tag", false, tagDefinition("x")))
	if kept := owner.ok("GET", "/api/v1/rules/"+id, nil); !detailsAre(kept, "Labels new comments.", "[alpha beta-test]", "managers", "every", "labelNew") {
		t.Fatalf("an old client wiped the details: %v", kept)
	}
}

func TestSayingSoClearsTheDescriptionAndLabelsButNeverTheTemplate(t *testing.T) {
	owner, _, space, _ := ruleTeam(t, newEnv(t))
	id := owner.ok("POST", "/api/v1/spaces/"+space+"/rules", withDetails(ruleBody("Tag", false, tagDefinition("x")), map[string]any{
		"description": "Words.", "labels": []string{"alpha"}, "from_template": "labelNew"}))["id"].(string)
	cleared := owner.ok("PUT", "/api/v1/rules/"+id, withDetails(ruleBody("Tag", false, tagDefinition("x")),
		map[string]any{"description": "", "labels": []string{}, "from_template": "somethingElse"}))
	if !detailsAre(cleared, "", "[]", "owner", "first", "labelNew") {
		t.Fatalf("got %v", cleared)
	}
}

func TestARuleWithBadDetailsIsRefusedAndStoresNothing(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	tooMany := make([]string, 21)
	for i := range tooMany {
		tooMany[i] = fmt.Sprintf("label-%d", i)
	}
	for name, details := range map[string]map[string]any{
		"a description of 1001 characters": {"description": strings.Repeat("a", 1001)},
		"21 labels":                        {"labels": tooMany},
		"a label with a symbol":            {"labels": []string{"no!"}},
		"a choice of who that is unknown":  {"who_may_change": "everyone"},
		"a failure notice that is unknown": {"failure_notice": "sometimes"},
		"a template with a path in it":     {"from_template": "../etc"},
	} {
		owner.want(400, "POST", "/api/v1/spaces/"+space+"/rules", withDetails(ruleBody("Tag", false, tagDefinition("x")), details))
		if n := e.count("SELECT count(*) FROM automation_rules"); n != 0 {
			t.Fatalf("%s: %d rules were stored by a refused request", name, n)
		}
	}
	id := owner.ruleOff(space, "Tag", tagDefinition("x"))
	owner.want(400, "PUT", "/api/v1/rules/"+id, withDetails(ruleBody("Tag", false, tagDefinition("x")), map[string]any{"who_may_change": "everyone"}))
}

func TestTheListOfRulesFiltersByLabel(t *testing.T) {
	owner, _, space, _ := ruleTeam(t, newEnv(t))
	owner.ok("POST", "/api/v1/spaces/"+space+"/rules", withDetails(ruleBody("Marked", false, tagDefinition("x")), map[string]any{"labels": []string{"review"}}))
	owner.ok("POST", "/api/v1/spaces/"+space+"/rules", withDetails(ruleBody("Other", false, tagDefinition("y")), map[string]any{"labels": []string{"review-later"}}))
	owner.ruleOff(space, "Plain", tagDefinition("z"))
	list := owner.ok("GET", "/api/v1/spaces/"+space+"/rules?"+url.Values{"label": {"Review"}}.Encode(), nil)["rules"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["name"] != "Marked" {
		t.Fatalf("the filter found %v", list)
	}
}

func TestTheLabelsAndChangesOfARuleAreAudited(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	id := owner.ok("POST", "/api/v1/spaces/"+space+"/rules", withDetails(ruleBody("Tag", false, tagDefinition("x")),
		map[string]any{"labels": []string{"first"}}))["id"].(string)
	if e.auditActions("rule.labels_changed") != 1 {
		t.Fatal("the labels of a new rule were not audited")
	}
	owner.ok("PUT", "/api/v1/rules/"+id, withDetails(ruleBody("Tag renamed", false, tagDefinition("x")),
		map[string]any{"labels": []string{"second"}, "description": "never in the log"}))
	if e.auditActions("rule.labels_changed") != 2 ||
		e.count(`SELECT count(*) FROM audit_entries WHERE action = 'rule.labels_changed' AND payload::text LIKE '%"added":["second"]%' AND payload::text LIKE '%"removed":["first"]%'`) != 1 {
		t.Fatal("the audit does not say which labels came and went")
	}
	if e.count(`SELECT count(*) FROM outbox_events WHERE type = 'rule.labels_changed'`) != 2 {
		t.Fatal("the label change did not reach the outbox with the audit")
	}
	changed := e.count(`SELECT count(*) FROM audit_entries WHERE action = 'rule.changed' AND payload::text LIKE '%"changed":["name","description","labels"]%'`)
	if changed != 1 {
		t.Fatalf("%d audit rows name what changed", changed)
	}
	if e.count(`SELECT count(*) FROM audit_entries WHERE payload::text LIKE '%never in the log%'`) != 0 {
		t.Fatal("a description reached the audit log")
	}
}

func TestATakeOverNeedsAReasonThatIsKeptOnlyInTheAudit(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	second := secondManager(t, e, space, owner)
	tag := tagDefinition("x")
	id := owner.rule(space, "Tag", tag)
	take := func(reason string) map[string]any {
		return map[string]any{"name": "Tag", "enabled": false, "definition": tag, "take_over": true, "take_over_reason": reason}
	}
	for _, reason := range []string{"", "   ", strings.Repeat("a", 501)} {
		second.want(400, "PUT", "/api/v1/rules/"+id, take(reason))
	}
	if e.auditActions("rule.taken_over") != 0 || owner.ok("GET", "/api/v1/rules/"+id, nil)["owner_id"] != owner.id {
		t.Fatal("a take-over without a good reason went through")
	}
	got := second.ok("PUT", "/api/v1/rules/"+id, take("  The owner left the team.  "))
	if got["owner_id"] != second.id {
		t.Fatalf("got %v", got)
	}
	if e.count(`SELECT count(*) FROM audit_entries WHERE action = 'rule.taken_over' AND payload::text LIKE '%"reason":"The owner left the team."%'`) != 1 {
		t.Fatal("the reason is not in the audit log, trimmed")
	}
	if e.count(`SELECT count(*) FROM outbox_events WHERE payload::text LIKE '%left the team%'`) != 0 ||
		e.count(`SELECT count(*) FROM notifications WHERE data::text LIKE '%left the team%'`) != 0 {
		t.Fatal("the reason went somewhere but the audit log")
	}
	if e.count("SELECT count(*) FROM notifications WHERE user_id = $1 AND type = 'rule' AND data->>'what' = 'taken_over'", owner.id) != 1 {
		t.Fatal("the previous holder was not told")
	}
	// The holder needs no reason for what they do with their own rule.
	second.ok("PUT", "/api/v1/rules/"+id, map[string]any{"name": "Tag", "enabled": true, "definition": tag, "take_over": true})
}

func TestATakeOverReasonIsOneLineOfPlainText(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	second := secondManager(t, e, space, owner)
	tag := tagDefinition("x")
	id := owner.rule(space, "Tag", tag)
	for name, reason := range map[string]string{
		"a NUL":                  "the owner\x00left",
		"a line break":           "the owner\nleft",
		"a carriage return":      "the owner\rleft",
		"a text-direction mark":  "the owner \u202eleft",
		"an isolate":             "the owner \u2066left",
		"another control symbol": "the owner\x1bleft",
	} {
		status, out := second.do("PUT", "/api/v1/rules/"+id, map[string]any{"name": "Tag", "enabled": false, "definition": tag, "take_over": true, "take_over_reason": reason})
		if status != http.StatusBadRequest {
			t.Errorf("a reason with %s: %d %s, want 400", name, status, out)
		}
	}
	if e.auditActions("rule.taken_over") != 0 || owner.ok("GET", "/api/v1/rules/"+id, nil)["owner_id"] != owner.id {
		t.Fatal("a reason that is not plain text took the rule over")
	}
}

func TestADescriptionHoldsNoControlCharacterButMayHaveLines(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	id := owner.ruleOff(space, "Tag", tagDefinition("x"))
	for name, description := range map[string]string{
		"a NUL":                 "first\x00second",
		"an escape":             "first\x1bsecond",
		"a text-direction mark": "first\u202esecond",
	} {
		owner.want(400, "PUT", "/api/v1/rules/"+id, withDetails(ruleBody("Tag", false, tagDefinition("x")), map[string]any{"description": description}))
		owner.want(400, "POST", "/api/v1/spaces/"+space+"/rules", withDetails(ruleBody("Other", false, tagDefinition("x")), map[string]any{"description": description}))
		if e.count("SELECT count(*) FROM automation_rules WHERE description <> ''") != 0 {
			t.Fatalf("a description with %s was stored", name)
		}
	}
	got := owner.ok("PUT", "/api/v1/rules/"+id, withDetails(ruleBody("Tag", false, tagDefinition("x")), map[string]any{"description": "first line\nsecond line\twith a tab"}))
	if got["description"] != "first line\nsecond line\twith a tab" {
		t.Fatalf("a description in lines: %q", got["description"])
	}
}

// openedToManagers makes a rule that its owner let every manager change, and a second manager.
func openedToManagers(t *testing.T) (e *env, owner, second *user, id string) {
	t.Helper()
	e = newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	second = secondManager(t, e, space, owner)
	id = owner.rule(space, "Tag", tagDefinition("x"))
	owner.ok("PUT", "/api/v1/rules/"+id, withDetails(ruleBody("Tag", true, tagDefinition("x")), map[string]any{"who_may_change": "managers"}))
	return e, owner, second, id
}

func TestByDefaultOnlyTheOwnerChangesARuleAndItsDetails(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	second := secondManager(t, e, space, owner)
	id := owner.rule(space, "Tag", tagDefinition("x"))
	// Not switched on, so only the choice of who may change the rule keeps the second manager out.
	status, out := second.do("PUT", "/api/v1/rules/"+id, withDetails(ruleBody("Tag", false, tagDefinition("x")), map[string]any{"description": "mine"}))
	if status != 409 || errorCode(t, out) != "rule_held" {
		t.Fatalf("a manager changing a rule its holder kept to itself: %d %s", status, out)
	}
	if got := second.ok("GET", "/api/v1/rules/"+id, nil); got["you_may_change"] != false || got["you_hold"] != false {
		t.Fatalf("the second manager is told %v", got)
	}
}

func TestWhenManagersMayChangeARuleTheirChangeSwitchesItOffAndTellsTheHolder(t *testing.T) {
	e, owner, second, id := openedToManagers(t)
	if got := second.ok("GET", "/api/v1/rules/"+id, nil); got["you_may_change"] != true || got["you_hold"] != false {
		t.Fatalf("the second manager is told %v", got)
	}
	got := second.ok("PUT", "/api/v1/rules/"+id, withDetails(ruleBody("Tag", true, tagDefinition("y")), map[string]any{"description": "By the second."}))
	if got["enabled"] != false || got["account_id"] != owner.id || got["owner_id"] != owner.id || got["description"] != "By the second." {
		t.Fatalf("a change by someone else must leave the rule off, as the owner's: %v", got)
	}
	if e.count("SELECT count(*) FROM notifications WHERE user_id = $1 AND type = 'rule' AND data->>'what' = 'changed_by_other'", owner.id) != 1 {
		t.Fatal("the holder was not told")
	}
	if e.count(`SELECT count(*) FROM audit_entries WHERE action = 'rule.changed' AND actor_id = $1 AND payload::text LIKE '%"changed":["definition","enabled","description"]%' AND payload::text LIKE '%"by_other_than_holder":true%'`, second.id) != 1 {
		t.Fatal("the audit does not say who changed what")
	}
}

func TestAManagerNeverSwitchesOnOrChoosesWhatOnlyTheHolderChooses(t *testing.T) {
	_, owner, second, id := openedToManagers(t)
	changed := tagDefinition("y")
	owner.ok("PUT", "/api/v1/rules/"+id, ruleBody("Tag", false, changed))
	second.want(409, "PUT", "/api/v1/rules/"+id, ruleBody("Tag", true, changed))
	second.want(409, "PUT", "/api/v1/rules/"+id, withDetails(ruleBody("Tag", false, changed), map[string]any{"who_may_change": "owner"}))
	second.want(409, "PUT", "/api/v1/rules/"+id, withDetails(ruleBody("Tag", false, changed), map[string]any{"failure_notice": "never"}))
	second.want(409, "PUT", "/api/v1/rules/"+id, map[string]any{"name": "Tag", "enabled": false, "definition": changed, "account_id": second.id})
	if got := owner.ok("GET", "/api/v1/rules/"+id, nil); got["enabled"] != false || got["who_may_change"] != "managers" || got["failure_notice"] != "first" {
		t.Fatalf("a refused request changed the rule: %v", got)
	}
	if got := owner.ok("PUT", "/api/v1/rules/"+id, ruleBody("Tag", true, changed)); got["enabled"] != true {
		t.Fatalf("the holder could not switch it on: %v", got)
	}
}

func TestAChangeByAManagerAsksTheHolderToTryTheDangerousStepsAgain(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	second := secondManager(t, e, space, owner)
	id := owner.ruleOff(space, "Archive", archiveByHand())
	hash := owner.dryRun(id, page)["hash"].(string)
	if status, out := owner.switchOn(id, "Archive", archiveByHand(), hash); status != 200 {
		t.Fatalf("the holder could not switch on: %d %s", status, out)
	}
	owner.ok("PUT", "/api/v1/rules/"+id, withDetails(ruleBody("Archive", true, archiveByHand()), map[string]any{"who_may_change": "managers", "confirm_dangerous": hash}))

	second.ok("PUT", "/api/v1/rules/"+id, ruleBody("Archive", true, deleteByHand()))
	status, out := owner.switchOn(id, "Archive", deleteByHand(), hash)
	if status != 409 || errorCode(t, out) == "" || owner.enabled(id) {
		t.Fatalf("the steps another changed went on with the old try: %d %s", status, out)
	}
}

// failingRule makes a rule that fails on every comment, because its account has lost the right to
// edit, and says what a failure tells its owner.
func failingRule(t *testing.T, notice string) (e *env, reader *user, id, page string) {
	t.Helper()
	e = newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	id = owner.ok("POST", "/api/v1/spaces/"+space+"/rules", withDetails(ruleBody("Tag", true, tagDefinition("x")),
		map[string]any{"failure_notice": notice}))["id"].(string)
	e.sql("UPDATE automation_rules SET account_id = $2 WHERE id = $1", id, reader.id)
	return e, reader, id, page
}

// failureNotices counts the notices of a failed run that a person has.
func failureNotices(e *env, owner string) int {
	return e.count("SELECT count(*) FROM notifications WHERE user_id = $1 AND type = 'rule' AND data->>'what' = 'failed'", owner)
}

// failOnce makes the rule fail on a comment of the reader and waits for the run to end.
func failOnce(e *env, reader *user, page string) {
	reader.comment(page, "hello")
	e.settle()
}

// ageAnHour lets an hour pass for the notices of a rule. A notice is told once for each rule and
// second, so real time must pass too.
func ageAnHour(e *env, id string) {
	time.Sleep(1100 * time.Millisecond)
	e.sql("UPDATE automation_rules SET told_at = told_at - interval '61 minutes' WHERE id = $1", id)
}

func TestAnOwnerWhoWantsNoFailureNoticesIsToldNothing(t *testing.T) {
	e, reader, id, page := failingRule(t, "never")
	failOnce(e, reader, page)
	if e.count("SELECT count(*) FROM automation_runs WHERE rule_id = $1 AND state = 'failed'", id) != 1 || failureNotices(e, ruleOwner(e, id)) != 0 {
		t.Fatal("a rule that wants no notice told its owner")
	}
}

func TestTheFirstFailureIsToldOnlyOnceAndAgainAfterARunThatWentWell(t *testing.T) {
	e, reader, id, page := failingRule(t, "first")
	owner := ruleOwner(e, id)
	failOnce(e, reader, page)
	ageAnHour(e, id)
	failOnce(e, reader, page)
	if got := failureNotices(e, owner); got != 1 {
		t.Fatalf("%d notices for two failures in a row", got)
	}
	e.sql(`INSERT INTO automation_runs (id, rule_id, event_id, state) VALUES (gen_random_uuid(), $1, gen_random_uuid(), 'done')`, id)
	ageAnHour(e, id)
	failOnce(e, reader, page)
	if got := failureNotices(e, owner); got != 2 {
		t.Fatalf("%d notices after a failure that followed a good run", got)
	}
}

func TestAFailureAfterARecoveryIsToldAtOnceWhateverTheHourSaysForEvery(t *testing.T) {
	e, reader, id, page := failingRule(t, "first")
	owner := ruleOwner(e, id)
	failOnce(e, reader, page)
	e.sql(`INSERT INTO automation_runs (id, rule_id, event_id, state) VALUES (gen_random_uuid(), $1, gen_random_uuid(), 'done')`, id)
	// A second later, so only the hour could keep the second notice away, not the one second a notice
	// is keyed by.
	time.Sleep(1100 * time.Millisecond)
	failOnce(e, reader, page)
	if got := failureNotices(e, owner); got != 2 {
		t.Fatalf("%d notices for a failure that followed a good run within the hour", got)
	}
}

func TestEveryFailureIsToldAtMostOnceAnHour(t *testing.T) {
	e, reader, id, page := failingRule(t, "every")
	owner := ruleOwner(e, id)
	failOnce(e, reader, page)
	// A second later, so only the hour keeps the second failure from being told, not the one second a
	// notice is keyed by.
	time.Sleep(1100 * time.Millisecond)
	failOnce(e, reader, page)
	if got := failureNotices(e, owner); got != 1 {
		t.Fatalf("%d notices for two failures within the hour", got)
	}
	ageAnHour(e, id)
	failOnce(e, reader, page)
	if got := failureNotices(e, owner); got != 2 {
		t.Fatalf("%d notices an hour later", got)
	}
}

// ruleOwner reads the owner of a rule.
func ruleOwner(e *env, rule string) string {
	var owner string
	if err := e.app.Pool().QueryRow(context.Background(), "SELECT owner_id::text FROM automation_rules WHERE id = $1", rule).Scan(&owner); err != nil {
		e.t.Fatal(err)
	}
	return owner
}

const (
	skippedSteps = `[{"key":"1","action":"notify","state":"skipped","note":"value_not_available"}]`
	wholeSteps   = `[{"key":"1","action":"notify","state":"done"}]`
)

// ruleWithRuns makes a rule that wants the given failure notices and gives it finished runs with the
// given steps. It returns the environment, the owner and the rule.
func ruleWithRuns(t *testing.T, notice string, runs ...string) (e *env, owner, id string) {
	t.Helper()
	e = newEnv(t)
	maker, _, space, _ := ruleTeam(t, e)
	id = maker.ok("POST", "/api/v1/spaces/"+space+"/rules", withDetails(ruleBody("Tell", true, tagDefinition("x")),
		map[string]any{"failure_notice": notice}))["id"].(string)
	for _, steps := range runs {
		e.sql(`INSERT INTO automation_runs (id, rule_id, event_id, state, steps) VALUES (gen_random_uuid(), $1, gen_random_uuid(), 'done', $2::jsonb)`, id, steps)
	}
	return e, maker.id, id
}

// tellOwnersOfSkippedValues runs the task that tells them.
func tellOwnersOfSkippedValues(e *env) {
	if err := e.app.Automation().NotifySkippedValues(context.Background()); err != nil {
		e.t.Fatal(err)
	}
}

// skipNotices counts the notices of skipped values that a person has.
func skipNotices(e *env, owner string) int {
	return e.count("SELECT count(*) FROM notifications WHERE user_id = $1 AND type = 'rule' AND data->>'what' = 'skipped_values'", owner)
}

func TestTheOwnerIsToldOnceADayOfAStepSkippedForAValueOnEveryRun(t *testing.T) {
	e, owner, id := ruleWithRuns(t, "first", skippedSteps, skippedSteps)
	tellOwnersOfSkippedValues(e)
	// A second later, so only the day keeps the second notice from being told, not the one second a
	// notice is keyed by.
	time.Sleep(1100 * time.Millisecond)
	tellOwnersOfSkippedValues(e)
	if got := skipNotices(e, owner); got != 1 {
		t.Fatalf("%d notices in a day", got)
	}
	time.Sleep(1100 * time.Millisecond)
	e.sql("UPDATE automation_rules SET skip_told_at = skip_told_at - interval '25 hours' WHERE id = $1", id)
	tellOwnersOfSkippedValues(e)
	if got := skipNotices(e, owner); got != 2 {
		t.Fatalf("%d notices on the next day", got)
	}
}

func TestTheHolderOfAnInstanceRuleIsToldWithoutAPageToHangTheNoticeOn(t *testing.T) {
	e := newEnv(t)
	owner, _, _, _ := ruleTeam(t, e)
	ids := map[string]bool{}
	for _, name := range []string{"Everywhere", "Elsewhere"} {
		id := owner.ok("POST", "/api/v1/admin/rules", ruleBody(name, false, tagDefinition("x")))["id"].(string)
		e.sql("UPDATE automation_rules SET enabled = true WHERE id = $1", id)
		e.sql(`INSERT INTO automation_runs (id, rule_id, event_id, state, steps) VALUES (gen_random_uuid(), $1, gen_random_uuid(), 'done', $2::jsonb)`, id, skippedSteps)
		ids[id] = true
	}
	tellOwnersOfSkippedValues(e)
	if got := skipNotices(e, owner.id); got != 2 {
		t.Fatalf("%d notices for the holder of two instance rules", got)
	}
	// Two lines, one for each rule, each pointing at its rule and at no page.
	lines := 0
	for _, n := range owner.ok("GET", "/api/v1/me/notifications", nil)["notifications"].([]any) {
		item := n.(map[string]any)
		if item["type"] != "rule" {
			continue
		}
		lines++
		if !ids[item["data"].(map[string]any)["rule_id"].(string)] || item["address"] != "" {
			t.Fatalf("the notice does not name its rule, or has a page: %v", item)
		}
	}
	if lines != 2 {
		t.Fatalf("%d lines in the list, want one for each rule", lines)
	}
	if got := owner.ok("GET", "/api/v1/me/notifications/count", nil)["unread"].(float64); got != 2 {
		t.Fatalf("the bell counts %v", got)
	}
	if e.count("SELECT count(*) FROM mail_queue") != 0 {
		t.Fatal("a notice without a page was queued as mail")
	}
}
func TestARuleThatCannotBeToldOfSkippedValuesDoesNotStopTheOthers(t *testing.T) {
	e := newEnv(t)
	maker, _, space, _ := ruleTeam(t, e)
	for _, name := range []string{"First", "Second"} {
		id := maker.ruleOff(space, name, tagDefinition("x"))
		e.sql("UPDATE automation_rules SET enabled = true WHERE id = $1", id)
		e.sql(`INSERT INTO automation_runs (id, rule_id, event_id, state, steps) VALUES (gen_random_uuid(), $1, gen_random_uuid(), 'done', $2::jsonb)`, id, skippedSteps)
	}
	// The rule the task takes first cannot be told: a notification that is refused when it is stored.
	e.sql("UPDATE automation_rules SET name = 'Broken' WHERE id = (SELECT id FROM automation_rules ORDER BY id LIMIT 1)")
	e.sql(`CREATE FUNCTION refuse_broken() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
		IF NEW.data->>'rule' = 'Broken' THEN RAISE EXCEPTION 'refused'; END IF; RETURN NEW; END $$`)
	e.sql(`CREATE TRIGGER refuse_broken BEFORE INSERT ON notifications FOR EACH ROW EXECUTE FUNCTION refuse_broken()`)
	if err := e.app.Automation().NotifySkippedValues(context.Background()); err == nil {
		t.Fatal("a rule that could not be told was not reported")
	}
	if got := skipNotices(e, maker.id); got != 1 {
		t.Fatalf("%d notices: the rule after the broken one was not told", got)
	}
	if e.count("SELECT count(*) FROM automation_rules WHERE name = 'Broken' AND skip_told_at IS NOT NULL") != 0 {
		t.Fatal("the rule that could not be told was marked as told, and would never be")
	}
}

func TestNothingIsToldOfSkippedValuesWhenOneRunOfTheDayWentWhole(t *testing.T) {
	e, owner, _ := ruleWithRuns(t, "first", skippedSteps, wholeSteps)
	tellOwnersOfSkippedValues(e)
	if got := skipNotices(e, owner); got != 0 {
		t.Fatalf("%d notices although a run did all its steps", got)
	}
}

func TestNothingIsToldOfSkippedValuesToAnOwnerWhoWantsNoNoticesOrForARuleThatNeverRan(t *testing.T) {
	e, owner, _ := ruleWithRuns(t, "never", skippedSteps)
	tellOwnersOfSkippedValues(e)
	if got := skipNotices(e, owner); got != 0 {
		t.Fatalf("%d notices to an owner who asked for none", got)
	}
	e, owner, _ = ruleWithRuns(t, "first")
	tellOwnersOfSkippedValues(e)
	if got := skipNotices(e, owner); got != 0 {
		t.Fatalf("%d notices for a rule without runs", got)
	}
}

// heldRuleUpdate starts a change of a rule's row and leaves it uncommitted, as it is between its own
// update and its commit: another connection that writes the row waits for it.
func heldRuleUpdate(t *testing.T, e *env, ruleID, set string, args ...any) pgx.Tx {
	t.Helper()
	ctx := context.Background()
	tx, err := e.app.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(ctx) })
	if _, err := tx.Exec(ctx, "UPDATE automation_rules SET "+set+" WHERE id = $1", append([]any{ruleID}, args...)...); err != nil {
		t.Fatal(err)
	}
	return tx
}

// A change by a manager that read the rule just before it changed hands, or just before its holder
// closed it to managers, must write nothing: the write checks the row again (PLT-082, D24). The other
// change is held back, uncommitted, so the manager's request has been through its checks by then and
// waits for the row.
func TestAChangeByAManagerThatLostARaceWritesNothing(t *testing.T) {
	for name, handsOver := range map[string]bool{
		"the rule changed hands":                     true,
		"its holder closed it to managers meanwhile": false,
	} {
		t.Run(name, func(t *testing.T) {
			e, owner, second, id := openedToManagers(t)
			var hold pgx.Tx
			if handsOver {
				hold = heldRuleUpdate(t, e, id, "owner_id = $2, account_id = $2", second.id)
			} else {
				hold = heldRuleUpdate(t, e, id, "who_may_change = 'owner'")
			}
			answer := make(chan secretAnswer, 1)
			go func() {
				status, out := second.do("PUT", "/api/v1/rules/"+id, withDetails(ruleBody("Tag", false, tagDefinition("y")),
					map[string]any{"description": "written after the race was lost"}))
				answer <- secretAnswer{status, out}
			}()
			got := answerOrLockWait(e, answer)
			if err := hold.Commit(context.Background()); err != nil {
				t.Fatal(err)
			}
			if got == nil {
				a := <-answer
				got = &a
			}
			if got.status != 409 || errorCode(t, got.out) != "rule_changed" {
				t.Fatalf("a change that lost the race: %d %s", got.status, got.out)
			}
			if e.count("SELECT count(*) FROM automation_rules WHERE id = $1 AND description = ''", id) != 1 ||
				e.count("SELECT count(*) FROM audit_entries WHERE action = 'rule.changed' AND actor_id = $1", second.id) != 0 ||
				e.count("SELECT count(*) FROM notifications WHERE user_id = $1 AND data->>'what' = 'changed_by_other'", owner.id) != 0 {
				t.Fatal("the change that lost the race left a trace")
			}
		})
	}
}
