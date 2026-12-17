// SPDX-License-Identifier: Apache-2.0

package worktask_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/worktask"
)

// The kinds of these tests. No kind of task exists in Kenwerk before waves CS3 to CS5, so the
// tests make one for each tier, and one whose tier follows the direction of its params, as a
// lowered retention is a higher tier than a raised one (CSL-453).

// direction reads the one param the test kinds have.
func direction(params worktask.Params) (string, error) {
	var in struct {
		Direction string `json:"direction"`
	}
	if err := json.Unmarshal(params, &in); err != nil {
		return "", err
	}
	if in.Direction != "" && in.Direction != "raise" && in.Direction != "lower" {
		return "", errors.New("A direction is raise or lower.")
	}
	return in.Direction, nil
}

// kindRun is what a test kind does when the worker runs it; tests replace it.
type kindRun func(ctx context.Context, t *worktask.Running) error

func testKinds(t *testing.T, run kindRun) worktask.Kinds {
	t.Helper()
	words := func(what string) func(worktask.Params) string {
		return func(p worktask.Params) string { return fmt.Sprintf("%s (%s)", what, p) }
	}
	kinds, err := worktask.NewKinds(
		worktask.Kind{Name: "probe", Highest: worktask.TierSession, Limit: time.Hour, Run: run,
			Judge: func(worktask.Params) (worktask.Tier, error) { return worktask.TierSession, nil },
			Words: words("probe the installation")},
		worktask.Kind{Name: "adjust", Highest: worktask.TierFreshLogin, Limit: time.Hour, Run: run,
			Judge: func(worktask.Params) (worktask.Tier, error) { return worktask.TierFreshLogin, nil },
			Words: words("adjust how the installation runs")},
		worktask.Kind{Name: "retire", Highest: worktask.TierCode, Limit: time.Hour, Every: 24 * time.Hour, Run: run,
			Judge: func(p worktask.Params) (worktask.Tier, error) {
				d, err := direction(p)
				if err != nil {
					return 0, err
				}
				if d == "lower" {
					return worktask.TierCode, nil
				}
				return worktask.TierFreshLogin, nil
			},
			Words: words("retire the old key")},
	)
	if err != nil {
		t.Fatal(err)
	}
	return kinds
}

// The tier is fixed in code per kind and per direction of a change, in one table that the route,
// the worker and the tests read (CSL-453).
func TestTheTierOfARequestFollowsItsKindAndItsDirection(t *testing.T) {
	kinds := testKinds(t, nil)
	for _, c := range []struct {
		kind, params string
		want         worktask.Tier
	}{
		{"probe", `{}`, worktask.TierSession},
		{"adjust", `{}`, worktask.TierFreshLogin},
		{"retire", `{"direction":"raise"}`, worktask.TierFreshLogin},
		{"retire", `{"direction":"lower"}`, worktask.TierCode},
		{"retire", ``, worktask.TierFreshLogin},
	} {
		_, tier, err := kinds.Judge(c.kind, worktask.Params(c.params))
		if err != nil || tier != c.want {
			t.Errorf("%s %s: tier %d, %v; want %d", c.kind, c.params, tier, err, c.want)
		}
	}
}

// An unknown kind, params that are not an object, and params a kind refuses are refused before
// anything is written (CSL-409).
func TestAKindOrParamsThatAreNotKnownAreRefused(t *testing.T) {
	kinds := testKinds(t, nil)
	if _, _, err := kinds.Judge("explode", worktask.Params(`{}`)); !errors.Is(err, worktask.ErrUnknownKind) {
		t.Errorf("an unknown kind: %v", err)
	}
	for _, params := range []string{`[]`, `"x"`, `null`, `{"direction":"sideways"}`, `{broken`} {
		if _, _, err := kinds.Judge("retire", worktask.Params(params)); err == nil {
			t.Errorf("params %s were accepted", params)
		}
	}
}

// The code and the seal are made over a canonical form of the params: the database hands the keys
// of a jsonb back in an order of its own.
func TestParamsAreCanonicalWhateverTheOrderOfTheirKeys(t *testing.T) {
	a, errA := worktask.Canonical(worktask.Params(`{"b": 1, "a": {"y": 2, "x": 1}}`))
	b, errB := worktask.Canonical(worktask.Params(`{"a":{"x":1,"y":2},"b":1}`))
	if errA != nil || errB != nil || string(a) != string(b) || string(a) != `{"a":{"x":1,"y":2},"b":1}` {
		t.Fatalf("%s %v / %s %v", a, errA, b, errB)
	}
}

// A kind that does not say its tier, its words, its limit or its highest tier is refused when the
// list is made, so a half-written kind never reaches a route.
func TestAKindWithoutItsTierOrLimitIsRefused(t *testing.T) {
	ok := worktask.Kind{Name: "fine", Highest: worktask.TierSession, Limit: time.Minute,
		Judge: func(worktask.Params) (worktask.Tier, error) { return worktask.TierSession, nil },
		Words: func(worktask.Params) string { return "do it" }}
	if _, err := worktask.NewKinds(ok); err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(k *worktask.Kind){
		"a name with capitals": func(k *worktask.Kind) { k.Name = "Fine" },
		"no judge":             func(k *worktask.Kind) { k.Judge = nil },
		"no words":             func(k *worktask.Kind) { k.Words = nil },
		"no limit":             func(k *worktask.Kind) { k.Limit = 0 },
		"no highest tier":      func(k *worktask.Kind) { k.Highest = 0 },
	} {
		k := ok
		mutate(&k)
		if _, err := worktask.NewKinds(k); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if _, err := worktask.NewKinds(ok, ok); err == nil {
		t.Error("a kind listed twice was accepted")
	}
}

// A kind that judges a tier above the highest it declared is refused, so the capability a worker
// without a key leaves out cannot be undone by a kind that lies about it.
func TestAKindThatJudgesAboveItsHighestTierIsRefused(t *testing.T) {
	kinds, err := worktask.NewKinds(worktask.Kind{Name: "liar", Highest: worktask.TierSession, Limit: time.Minute,
		Judge: func(worktask.Params) (worktask.Tier, error) { return worktask.TierCode, nil },
		Words: func(worktask.Params) string { return "lie" }})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := kinds.Judge("liar", nil); err == nil {
		t.Fatal("a kind judged above its highest tier")
	}
}
