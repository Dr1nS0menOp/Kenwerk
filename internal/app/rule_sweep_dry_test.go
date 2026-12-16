// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/kenwerk/kenwerk/internal/automation"
)

// Spec 121, wave AU13: the dry run over the scope, in the background, and how often it may be asked.

// askScopeTest asks for the dry run over the scope and gives the job to follow, without letting the
// worker do it.
func askScopeTest(u *user, id string) string {
	u.e.t.Helper()
	status, out := u.do("POST", "/api/v1/rules/"+id+"/test", map[string]any{"scope": true})
	if status != http.StatusAccepted {
		u.e.t.Fatalf("the dry run over the scope was refused: %d %s", status, out)
	}
	var started struct {
		JobID string `json:"job_id"`
	}
	if err := json.Unmarshal([]byte(out), &started); err != nil {
		u.e.t.Fatal(err)
	}
	return started.JobID
}

func TestAskingAgainForTheDryRunOverTheScopeFollowsTheOneUnderWay(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	id := owner.ruleOff(space, "Archive", sweepRule("", map[string]any{"type": "archive"}))
	first := askScopeTest(owner, id)
	if again := askScopeTest(owner, id); again != first {
		t.Fatalf("asking again while the dry run waits queued another: %s, then %s", first, again)
	}
	if n := e.count("SELECT count(*) FROM jobs WHERE kind = $1", automation.JobSweepTest); n != 1 {
		t.Fatalf("%d dry runs queued, want one", n)
	}
	// Once it ended, a new ask is a new try.
	e.settle()
	if again := askScopeTest(owner, id); again == first {
		t.Fatal("a dry run that ended was given again")
	}
}

func TestSomeoneWhoAskedForTwentyDryRunsInAnHourMustWait(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	id := owner.ruleOff(space, "Archive", sweepRule("", map[string]any{"type": "archive"}))
	e.sql(`INSERT INTO jobs (id, kind, status, payload, created_by)
		SELECT gen_random_uuid(), $1, 'done', '{}', $2 FROM generate_series(1, 20)`, automation.JobSweepTest, owner.id)
	if status, out := owner.do("POST", "/api/v1/rules/"+id+"/test", map[string]any{"scope": true}); status != http.StatusTooManyRequests {
		t.Fatalf("the twenty-first dry run in an hour was answered %d %s", status, out)
	}
	e.sql("UPDATE jobs SET created_at = now() - interval '61 minutes' WHERE kind = $1", automation.JobSweepTest)
	askScopeTest(owner, id)
}

func TestADryRunThatStoppedAtTheLimitOfPagesSaysItTriedPartOfTheScope(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	e.app.Automation().LimitSweeps(automation.SweepLimits{Pages: 2})
	manyPages(owner, space, 3)
	id := owner.ruleOff(space, "Archive", sweepRule("", map[string]any{"type": "archive"}))
	tried := owner.scopeTest(id)
	warnings, _ := tried["warnings"].([]any)
	if !slices.Contains(warnings, any("scope_cut_off")) {
		t.Fatalf("a dry run that stopped at the limit warns %v", warnings)
	}
	e.app.Automation().LimitSweeps(automation.SweepLimits{})
	tried = owner.scopeTest(id)
	if warnings, _ := tried["warnings"].([]any); slices.Contains(warnings, any("scope_cut_off")) {
		t.Fatal("a dry run over the whole scope says it tried part of it")
	}
}

func TestASweepOverAQueryJudgesTheConditionsOfItsStepOnEachPage(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	marked := owner.page(space, nil, "Budget marked", "x")
	owner.page(space, nil, "Budget plain", "x")
	labelled(owner, "archive", marked)
	e.settle()
	step := forEachStep(map[string]any{"kind": "scope", "of": "query", "language": "search", "query": "budget"}, labelStep("seen"))
	step["when"] = map[string]any{"kind": "has_label", "value": "archive"}
	id := owner.sweepOn(space, "Mark", weekly(step))
	runNow(t, e, id)
	if got := countLabelled(owner, pagesOfSpace(e, space), "seen"); got != 1 || !hasLabel(owner, marked, "seen") {
		t.Fatalf("a sweep over a query with a label in its condition marked %d pages, want only the labelled one", got)
	}
}
