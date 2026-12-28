// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"fmt"
	"maps"
	"net/url"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// queryBudgets are the queries each main screen may cost, as one request (ARC-239). A change
// that adds queries fails here, unless the budget is raised on purpose, in the same change,
// with the reason in its spec (ARC-238). A screen that costs less should get a lower budget.
var queryBudgets = map[string]int64{
	"open a page": 25,
	"the tree":    14,
	// Two more since spec 047: titles that hold the typed text, and titles near it, each
	// asked only when the earlier tiers leave room on the page.
	// One more since spec 064, wave DC3: the second entry of a working version, for its authors.
	// Spec 122, PF2f: the settings, the spaces and the way back to each page are read in the
	// transaction of the search, and the spaces in one statement with the rest of what it needs.
	"search": 14,
	// Spec 086: tasks are found like comments, in one transaction with the count, and the way
	// back to each.
	"search for tasks": 10,
	"the bell":         3,
	// Spec 124, BW2: the pulse is the bell, the revision of the appearance and the version of the
	// header and footer in one answer. Warm, the two revisions come from the node's copies and cost
	// nothing, so it costs what the bell costs. Here no band is saved; with one, the check that the
	// person may read it is one more (TestThePulseCostsTheBellAndOneCheckOfTheBand).
	"the pulse":        3,
	"a page's summary": 13,
	"the space":        11,
	// The same where whiteboards can be made: whether this space takes one (spec 128, 6.6).
	"the space with a drawing service": 13,
	// Spec 094: a page someone may not see reads what its space answers, on the failing path only.
	"a page refused": 10,
	// Spec 089: the installation's header and footer ride along with every page view, so warm
	// they cost only the access checks of the route; the node's copy answers the rest.
	"the header and footer": 3,
	// Spec 121, wave AU3: the Automation screen. The list reads the rules of the space and
	// those of the instance, then the access checks; the run log reads one page of runs, the
	// count, and the titles of the pages it names; the usage reads the limit, the first day of the
	// log, the ranking and the peaks. None grows with the number of rules or runs.
	"the rules list": 6,
	"the run log":    7,
	"the usage":      8,
	// Spec 121, wave AU2: the Runs tab of a rule. The pages an answer names, fifty at most, are
	// named in one query through the permission functions, so the cost is flat: it does not grow
	// with the pages, the rules or the runs of other rules. The log holds fifty distinct pages.
	"the runs of a rule":  8,
	"one run of a rule":   6,
	"the pages of a step": 7,
	// Spec 128, D101: every open reading screen of a whiteboard asks this twice a minute. The part, the
	// checks of the right, and one statement for all the answer holds; also while someone edits.
	"a whiteboard someone reads": 7,
}

// queriesOf counts the queries of one request. Background work can add queries in the same
// moment, never take them away, so the lowest of a few runs is the cost of the request.
func queriesOf(t *testing.T, e *env, u *user, path string) int64 {
	t.Helper()
	lowest := int64(-1)
	for range 3 {
		before := db.Queries(e.app.Pool())
		if status, out := u.do("GET", path, nil); status >= 500 {
			t.Fatalf("%s: %d %s", path, status, out)
		}
		if n := db.Queries(e.app.Pool()) - before; lowest < 0 || n < lowest {
			lowest = n
		}
	}
	return lowest
}

// logAutomation gives the space a log of ten rules and runs about fifty different pages, so what the
// Automation screen asks for each rule and each page shows in the count. It answers the first rule,
// which has a full page of fifty runs each on a page of its own, and a run of it that acted on all
// fifty pages in one step.
func logAutomation(e *env, owner *user, space, parent string) (rule, run string) {
	var pages []string
	for i := range 50 {
		pages = append(pages, owner.page(space, parent, fmt.Sprintf("Budget logged %d", i), "x"))
	}
	for i := range 10 {
		made := owner.rule(space, fmt.Sprintf("Budget rule %d", i), onComment(map[string]any{"type": "add_label", "label": "x"}))
		runs := 6
		if i == 0 {
			rule, runs = made, len(pages)
		}
		for j := range runs {
			e.logRun(runRow{rule: made, state: "done", page: pages[(i+j)%len(pages)]})
		}
	}
	var steps []string
	for _, page := range pages {
		steps = append(steps, fmt.Sprintf(`{"key":"0:%[1]s","action":"add_label","state":"done","page_id":%[1]q}`, page))
	}
	return rule, e.logRun(runRow{rule: rule, state: "done", steps: "[" + strings.Join(steps, ",") + "]"})
}

// automationScreens names the routes of the Automation screen and of the Runs tab of a rule that
// the budgets above hold.
func automationScreens(space, rule, run string) map[string]string {
	return map[string]string{
		"the runs of a rule":  "/api/v1/rules/" + rule + "/runs",
		"one run of a rule":   "/api/v1/rules/" + rule + "/runs/" + run,
		"the pages of a step": "/api/v1/rules/" + rule + "/runs/" + run + "/steps/0/pages",
		"the rules list":      "/api/v1/spaces/" + space + "/rules",
		"the run log":         "/api/v1/spaces/" + space + "/runs",
		"the usage":           "/api/v1/spaces/" + space + "/automation/usage",
	}
}

func TestTheMainScreensStayWithinTheirQueryBudget(t *testing.T) {
	e := newEnv(t)
	owner := e.user("budget@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	space, home := owner.space("BUDGET")
	parent := owner.page(space, home, "Budget parent", "plan and review")
	page := owner.page(space, parent, "Budget page", "the release plan and its review")
	owner.page(space, parent, "Budget sibling", "another plan")
	tasks := owner.page(space, parent, "Budget tasks", "x")
	asking, _ := owner.spaceAsMade("BUDGETASK")
	refused := owner.page(asking, nil, "Budget refused", "x")
	stranger := e.user("budget-stranger@example.com", identity.PermUseProduct)
	owner.publish(tasks, "Budget tasks", 1, taskDoc(map[string]any{"checked": false}, "Write the plan"))
	rule, run := logAutomation(e, owner, space, parent)

	paths := map[string]string{
		"open a page":      "/api/v1/pages/" + page,
		"the tree":         "/api/v1/spaces/" + space + "/tree/branches",
		"search":           "/api/v1/search?q=" + url.QueryEscape("plan"),
		"search for tasks": "/api/v1/search?kind=task&q=" + url.QueryEscape("plan"),
		"the bell":         "/api/v1/me/notifications/count",
		"the pulse":        pulseRoute,
		"a page's summary": "/api/v1/pages/" + page + "/summary",
		"the space":        "/api/v1/spaces/" + space,
		"a page refused":   "/api/v1/pages/" + refused,
		// No header or footer is written: the cost of the route is the same either way.
		"the header and footer": "/api/v1/header-footer",
	}
	maps.Copy(paths, automationScreens(space, rule, run))
	for screen, path := range paths {
		who := owner
		if screen == "a page refused" {
			who = stranger
		}
		got := queriesOf(t, e, who, path)
		budget := queryBudgets[screen]
		switch {
		case got > budget:
			t.Errorf("%s costs %d queries, over its budget of %d", screen, got, budget)
		case got < budget:
			t.Logf("%s costs %d queries, under its budget of %d: lower the budget", screen, got, budget)
		}
	}
}
