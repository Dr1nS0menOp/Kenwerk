// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"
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

func TestARuleKeepsItsDetailsAndAnOldClientNeverWipesThem(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	made := owner.ok("POST", "/api/v1/spaces/"+space+"/rules", withDetails(ruleBody("Tag", false, tagDefinition("x")), map[string]any{
		"description": "  Labels new comments.  ", "labels": []string{"Beta Test", "alpha", "alpha"},
		"who_may_change": "managers", "failure_notice": "every", "from_template": "labelNew"}))
	id := made["id"].(string)
	if made["description"] != "Labels new comments." || fmt.Sprint(made["labels"]) != "[alpha beta-test]" ||
		made["who_may_change"] != "managers" || made["failure_notice"] != "every" || made["from_template"] != "labelNew" {
		t.Fatalf("the rule came back as %v", made)
	}
	// A client that knows none of the details, and a call that only switches the rule on or off.
	owner.ok("PUT", "/api/v1/rules/"+id, ruleBody("Tag", true, tagDefinition("x")))
	owner.ok("PUT", "/api/v1/rules/"+id, ruleBody("Tag", false, tagDefinition("x")))
	kept := owner.ok("GET", "/api/v1/rules/"+id, nil)
	if kept["description"] != "Labels new comments." || fmt.Sprint(kept["labels"]) != "[alpha beta-test]" ||
		kept["who_may_change"] != "managers" || kept["failure_notice"] != "every" || kept["from_template"] != "labelNew" {
		t.Fatalf("an old client wiped the details: %v", kept)
	}
	// Saying so clears them; the template is told once and never changes.
	cleared := owner.ok("PUT", "/api/v1/rules/"+id, withDetails(ruleBody("Tag", false, tagDefinition("x")),
		map[string]any{"description": "", "labels": []string{}, "from_template": "somethingElse"}))
	if cleared["description"] != "" || fmt.Sprint(cleared["labels"]) != "[]" || cleared["from_template"] != "labelNew" {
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
	// The holder needs no reason for what they do with their own rule.
	second.ok("PUT", "/api/v1/rules/"+id, map[string]any{"name": "Tag", "enabled": true, "definition": tag, "take_over": true})
}

func TestWhenManagersMayChangeARuleTheirChangeSwitchesItOffAndOnlyTheHolderSwitchesItOn(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	second := secondManager(t, e, space, owner)
	id := owner.rule(space, "Tag", tagDefinition("x"))
	changed := tagDefinition("y")

	// By default only the owner changes it: the details are the owner's too.
	second.want(409, "PUT", "/api/v1/rules/"+id, withDetails(ruleBody("Tag", true, tagDefinition("x")), map[string]any{"description": "mine"}))
	owner.ok("PUT", "/api/v1/rules/"+id, withDetails(ruleBody("Tag", true, tagDefinition("x")), map[string]any{"who_may_change": "managers"}))
	if got := second.ok("GET", "/api/v1/rules/"+id, nil); got["you_may_change"] != true || got["you_hold"] != false {
		t.Fatalf("the second manager is told %v", got)
	}

	got := second.ok("PUT", "/api/v1/rules/"+id, withDetails(ruleBody("Tag", true, changed), map[string]any{"description": "By the second."}))
	if got["enabled"] != false || got["account_id"] != owner.id || got["owner_id"] != owner.id || got["description"] != "By the second." {
		t.Fatalf("a change by someone else must leave the rule off, as the owner's: %v", got)
	}
	if e.count("SELECT count(*) FROM notifications WHERE user_id = $1 AND type = 'rule' AND data->>'what' = 'changed_by_other'", owner.id) != 1 {
		t.Fatal("the holder was not told")
	}
	if e.count(`SELECT count(*) FROM audit_entries WHERE action = 'rule.changed' AND actor_id = $1 AND payload::text LIKE '%"changed":["definition","enabled","description"]%'`, second.id) != 1 {
		t.Fatal("the audit does not say who changed what")
	}
	// Never on again but by the holder, however it is asked, and the holder's choices are theirs.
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

func TestWhatAFailureTellsTheOwnerFollowsTheRule(t *testing.T) {
	failing := func(t *testing.T, notice string) (*env, *user, string, string) {
		t.Helper()
		e := newEnv(t)
		owner, reader, space, page := ruleTeam(t, e)
		id := owner.ok("POST", "/api/v1/spaces/"+space+"/rules", withDetails(ruleBody("Tag", true, tagDefinition("x")),
			map[string]any{"failure_notice": notice}))["id"].(string)
		// The account of the rule loses the right to edit, so every run fails.
		e.sql("UPDATE automation_rules SET account_id = $2 WHERE id = $1", id, reader.id)
		return e, reader, id, page
	}
	told := func(e *env, owner string) int {
		return e.count("SELECT count(*) FROM notifications WHERE user_id = $1 AND type = 'rule' AND data->>'what' = 'failed'", owner)
	}
	fail := func(e *env, reader *user, page string) {
		reader.comment(page, "hello")
		e.settle()
	}
	agedAnHour := func(e *env, id string) {
		// A notice is told once for each rule and second, so time must have passed.
		time.Sleep(1100 * time.Millisecond)
		e.sql("UPDATE automation_rules SET told_at = told_at - interval '61 minutes' WHERE id = $1", id)
	}

	t.Run("never tells nothing", func(t *testing.T) {
		e, reader, id, page := failing(t, "never")
		fail(e, reader, page)
		if e.count("SELECT count(*) FROM automation_runs WHERE rule_id = $1 AND state = 'failed'", id) != 1 || told(e, ruleOwner(e, id)) != 0 {
			t.Fatal("a rule that wants no notice told its owner")
		}
	})
	t.Run("first tells the first failure only, and again after a run that went well", func(t *testing.T) {
		e, reader, id, page := failing(t, "first")
		owner := ruleOwner(e, id)
		fail(e, reader, page)
		agedAnHour(e, id)
		fail(e, reader, page)
		if got := told(e, owner); got != 1 {
			t.Fatalf("%d notices for two failures in a row", got)
		}
		e.sql(`INSERT INTO automation_runs (id, rule_id, event_id, state) VALUES (gen_random_uuid(), $1, gen_random_uuid(), 'done')`, id)
		agedAnHour(e, id)
		fail(e, reader, page)
		if got := told(e, owner); got != 2 {
			t.Fatalf("%d notices after a failure that followed a good run", got)
		}
	})
	t.Run("every tells each failure, at most once an hour", func(t *testing.T) {
		e, reader, id, page := failing(t, "every")
		owner := ruleOwner(e, id)
		fail(e, reader, page)
		fail(e, reader, page)
		if got := told(e, owner); got != 1 {
			t.Fatalf("%d notices for two failures within the hour", got)
		}
		agedAnHour(e, id)
		fail(e, reader, page)
		if got := told(e, owner); got != 2 {
			t.Fatalf("%d notices an hour later", got)
		}
	})
}

// ruleOwner reads the owner of a rule.
func ruleOwner(e *env, rule string) string {
	var owner string
	if err := e.app.Pool().QueryRow(context.Background(), "SELECT owner_id::text FROM automation_rules WHERE id = $1", rule).Scan(&owner); err != nil {
		e.t.Fatal(err)
	}
	return owner
}

func TestTheOwnerIsToldOnceADayOfAStepSkippedForAValueOnEveryRun(t *testing.T) {
	skipped := `[{"key":"1","action":"notify","state":"skipped","note":"value_not_available"}]`
	clean := `[{"key":"1","action":"notify","state":"done"}]`
	pass := func(e *env) {
		if err := e.app.Automation().NotifySkippedValues(context.Background()); err != nil {
			e.t.Fatal(err)
		}
	}
	made := func(t *testing.T, notice string, runs ...string) (*env, string, string) {
		t.Helper()
		e := newEnv(t)
		owner, _, space, _ := ruleTeam(t, e)
		id := owner.ok("POST", "/api/v1/spaces/"+space+"/rules", withDetails(ruleBody("Tell", true, tagDefinition("x")),
			map[string]any{"failure_notice": notice}))["id"].(string)
		for _, steps := range runs {
			e.sql(`INSERT INTO automation_runs (id, rule_id, event_id, state, steps) VALUES (gen_random_uuid(), $1, gen_random_uuid(), 'done', $2::jsonb)`, id, steps)
		}
		return e, owner.id, id
	}
	told := func(e *env, owner string) int {
		return e.count("SELECT count(*) FROM notifications WHERE user_id = $1 AND type = 'rule' AND data->>'what' = 'skipped_values'", owner)
	}

	t.Run("tells once, then again a day later", func(t *testing.T) {
		e, owner, id := made(t, "first", skipped, skipped)
		pass(e)
		pass(e)
		if got := told(e, owner); got != 1 {
			t.Fatalf("%d notices in a day", got)
		}
		time.Sleep(1100 * time.Millisecond)
		e.sql("UPDATE automation_rules SET skip_told_at = skip_told_at - interval '25 hours' WHERE id = $1", id)
		pass(e)
		if got := told(e, owner); got != 2 {
			t.Fatalf("%d notices on the next day", got)
		}
	})
	t.Run("says nothing when one run of the day went whole", func(t *testing.T) {
		e, owner, _ := made(t, "first", skipped, clean)
		pass(e)
		if got := told(e, owner); got != 0 {
			t.Fatalf("%d notices although a run did all its steps", got)
		}
	})
	t.Run("says nothing to an owner who wants no notices", func(t *testing.T) {
		e, owner, _ := made(t, "never", skipped)
		pass(e)
		if got := told(e, owner); got != 0 {
			t.Fatalf("%d notices to an owner who asked for none", got)
		}
	})
	t.Run("says nothing about a rule that never ran", func(t *testing.T) {
		e, owner, _ := made(t, "first")
		pass(e)
		if got := told(e, owner); got != 0 {
			t.Fatalf("%d notices for a rule without runs", got)
		}
	})
}
