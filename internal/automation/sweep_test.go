// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/jobs"
	"github.com/kenwerk/kenwerk/internal/pages"
)

func TestAQueryScopeLeavesEveryConditionToBeJudgedOnEachPage(t *testing.T) {
	label := &Condition{Kind: CondLabel, Value: "archive"}
	if got := pushdownFor(scopeSet(ScopeQuery), label, time.Now()); !reflect.DeepEqual(got, pushdown{}) {
		t.Fatalf("the listing of a query scope answers %+v of a label", got)
	}
	if got := pushdownFor(scopeSet(ScopeSpace), label, time.Now()); !got.whole {
		t.Fatalf("the listing of a space answers %+v of a label", got)
	}
}

func TestABatchPutBackRestsAsLongAsItHasWaitedUpToFiveMinutes(t *testing.T) {
	cases := map[time.Duration]time.Duration{
		0:                time.Second,
		3 * time.Second:  3 * time.Second,
		90 * time.Second: 90 * time.Second,
		time.Hour:        5 * time.Minute,
	}
	for waited, want := range cases {
		if got := sweepRest(waited); got != want {
			t.Errorf("a batch that waited %v rests %v, want %v", waited, got, want)
		}
	}
}

func TestABatchThatFindsTheMachineBusyWaitsAndTriesAgain(t *testing.T) {
	err := (&Service{}).failOrRetry(context.Background(), nil, nil, apperr.Busy("The database is busy."))
	if !errors.Is(err, jobs.ErrNotYet) {
		t.Fatalf("a busy step ends the batch with %v, want it to wait", err)
	}
}

func TestABatchOfAWorkerThatShutsDownGoesBackToTheQueue(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := (&Service{}).failOrRetry(ctx, nil, nil, context.Canceled)
	if !errors.Is(err, jobs.ErrNotYet) {
		t.Fatalf("a batch stopped by a shutdown ends with %v, want it queued again", err)
	}
}

func scopeSet(of string) *Set { return &Set{Kind: SetScope, Of: of} }

func sweepOf(set *Set, when *Condition, steps ...Action) Action {
	return Action{Type: ActForEach, Set: set, When: when, Steps: steps}
}

func problemCodes(ps []Problem) []string {
	out := []string{}
	for _, p := range ps {
		out = append(out, p.Code+"@"+p.Where)
	}
	return out
}

func TestAScopeWithoutWhatItNamesIsAProblem(t *testing.T) {
	cases := map[string]struct {
		set  *Set
		want string
	}{
		"no kind of scope": {&Set{Kind: SetScope}, "choose_scope"},
		"another kind":     {&Set{Kind: SetScope, Of: "everything"}, "choose_scope"},
		"below no page":    {scopeSet(ScopeBelow), "choose_page"},
		"no criteria":      {scopeSet(ScopeCriteria), "needs_criteria"},
		"empty query":      {&Set{Kind: SetScope, Of: ScopeQuery, Language: "search"}, ""},
	}
	for name, c := range cases {
		got := c.set.scopeProblem().code
		if c.want == "" {
			if got == "" {
				t.Errorf("%s: no problem", name)
			}
			continue
		}
		if got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	page := uuid.New()
	for name, set := range map[string]*Set{
		"space": scopeSet(ScopeSpace),
		"below": {Kind: SetScope, Of: ScopeBelow, PageID: &page},
		"query": {Kind: SetScope, Of: ScopeQuery, Language: "search", Query: "label:policy"},
	} {
		if got := set.scopeProblem().code; got != "" {
			t.Errorf("%s: a scope that names what it needs has the problem %q", name, got)
		}
	}
}

func TestARuleSweepsOneScopeAndHoldsNoFindPagesBesideIt(t *testing.T) {
	d := Definition{Actions: []Action{
		{Type: ActFind},
		sweepOf(scopeSet(ScopeSpace), nil, Action{Type: ActAddLabel, Label: "x"}),
		sweepOf(scopeSet(ScopeSpace), nil, Action{Type: ActAddLabel, Label: "y"}),
	}}
	got := strings.Join(problemCodes(d.sweepProblems()), " ")
	if !strings.Contains(got, "find_beside_sweep@"+whereStep(0)) || !strings.Contains(got, "second_sweep@"+whereInArm(2, "set")) {
		t.Fatalf("problems %s", got)
	}
	if strings.Contains(got, "second_sweep@"+whereInArm(1, "set")) {
		t.Fatalf("the first sweep is a problem: %s", got)
	}
	one := Definition{Actions: []Action{sweepOf(scopeSet(ScopeSpace), nil, Action{Type: ActAddLabel, Label: "x"})}}
	if got := one.sweepProblems(); len(got) != 0 {
		t.Fatalf("one sweep alone has problems %v", got)
	}
	if got := (Definition{Actions: []Action{{Type: ActFind}}}).sweepProblems(); len(got) != 0 {
		t.Fatalf("a Find pages step without a sweep has problems %v", got)
	}
}

func TestOnlyAPageStepInsideASweepIsDangerousForTheSweep(t *testing.T) {
	d := Definition{Actions: []Action{
		{Type: ActAddLabel, Label: "top"},
		sweepOf(scopeSet(ScopeSpace), nil, Action{Type: ActAddLabel, Label: "x"}, Action{Type: ActWebhook}),
		sweepOf(&Set{Kind: SetInactive, Months: 12}, nil, Action{Type: ActAddLabel, Label: "y"}),
	}}
	got := []string{}
	d.walkSteps(func(at stepAt) {
		if d.inSweep(at) {
			got = append(got, at.where)
		}
	})
	if len(got) != 1 || got[0] != whereInArm(1, "step/0") {
		t.Fatalf("steps in the sweep %v", got)
	}
	found := false
	for _, s := range d.dangerousSteps(nil) {
		found = found || s.Where == whereInArm(1, "step/0")
	}
	if !found {
		t.Fatal("the page step of the sweep is not among the dangerous steps")
	}
}

func TestOnlyExactLeavesOfAllGroupsArePushedIntoTheListing(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	thirtyDays := now.Add(-30 * 24 * time.Hour)
	id := uuid.New()
	upper := strings.ToUpper(id.String())
	label := func(v string) Condition { return Condition{Kind: CondLabel, Value: v} }
	whole := func(f pages.SweepFilter) pushdown { return pushdown{whole: true, filter: f} }
	judged := func(f pages.SweepFilter) pushdown { return pushdown{filter: f} }
	never := whole(pages.SweepFilter{Never: true})
	cases := map[string]struct {
		when *Condition
		want pushdown
	}{
		"nothing":                       {nil, whole(pages.SweepFilter{})},
		"label as stored":               {&Condition{Kind: CondLabel, Value: " Archive "}, whole(pages.SweepFilter{Labels: []string{"archive"}})},
		"space as Go writes it":         {&Condition{Kind: CondSpace, Value: id.String()}, whole(pages.SweepFilter{Spaces: []uuid.UUID{id}})},
		"space in capitals never holds": {&Condition{Kind: CondSpace, Value: upper}, never},
		"author not an id never holds":  {&Condition{Kind: CondAuthor, Value: "nobody"}, never},
		"group not an id never holds":   {&Condition{Kind: CondInGroup, Value: "nobody"}, never},
		"page above in capitals parses": {&Condition{Kind: CondBelow, Value: upper}, whole(pages.SweepFilter{Below: []uuid.UUID{id}})},
		"the older of two ages": {&Condition{Kind: CondAll, Items: []Condition{{Kind: CondOlder, Days: 10}, {Kind: CondOlder, Days: 30}}},
			whole(pages.SweepFilter{CreatedBefore: &thirtyDays})},
		"any is judged":     {&Condition{Kind: CondAny, Items: []Condition{label("a")}}, judged(pages.SweepFilter{})},
		"not is judged":     {&Condition{Kind: CondNot, Items: []Condition{label("a")}}, judged(pages.SweepFilter{})},
		"a title is judged": {&Condition{Kind: CondTitle, Value: "a"}, judged(pages.SweepFilter{})},
		"all with a judged leaf": {&Condition{Kind: CondAll, Items: []Condition{label("a"), {Kind: CondNot, Items: []Condition{label("b")}}}},
			judged(pages.SweepFilter{Labels: []string{"a"}})},
	}
	for name, c := range cases {
		if got := pushed(c.when, now); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v, want %+v", name, got, c.want)
		}
	}
}
