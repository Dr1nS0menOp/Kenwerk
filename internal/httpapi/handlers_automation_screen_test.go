// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestTheRuleFilterRefusesWhatItDoesNotKnow(t *testing.T) {
	for name, raw := range map[string]string{
		"an owner that is no id": "owner=amy",
		"a column it lacks":      "sort=secret",
		"a double minus":         "sort=--name",
		"a name past the cap":    "q=" + strings.Repeat("x", 201),
		"a step that is no step": "action=format_disk",
		"a trigger it lacks":     "trigger=page.exploded",
	} {
		q, err := url.ParseQuery(raw)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := parseRuleFilter(q); err == nil {
			t.Errorf("%s was taken", name)
		}
	}
}

func TestTheRuleFilterTakesANameOfTheCapAndEveryKnownKind(t *testing.T) {
	q := url.Values{"q": {strings.Repeat("é", 200)}}
	if _, err := parseRuleFilter(q); err != nil {
		t.Errorf("a name of exactly the cap was refused: %v", err)
	}
	for _, trigger := range []string{"schedule", "manual", "incoming", "page.commented", "space.created"} {
		if _, err := parseRuleFilter(url.Values{"trigger": {trigger}}); err != nil {
			t.Errorf("the trigger %q was refused: %v", trigger, err)
		}
	}
	for _, action := range []string{"archive", "webhook", "for_each", "find_pages", "comments_closed"} {
		if _, err := parseRuleFilter(url.Values{"action": {action}}); err != nil {
			t.Errorf("the step %q was refused: %v", action, err)
		}
	}
}

func TestTheRuleFilterReadsEveryParameter(t *testing.T) {
	owner := uuid.New()
	q := url.Values{
		"q": {"  tag "}, "owner": {owner.String()}, "action": {"webhook"}, "trigger": {"manual"},
		"label": {"order"}, "place": {"instance"}, "sort": {"-last_run"},
	}
	got, err := parseRuleFilter(q)
	if err != nil {
		t.Fatal(err)
	}
	if got.Owner == nil || *got.Owner != owner {
		t.Errorf("the owner was lost: %v", got.Owner)
	}
	words := []string{got.Name, got.Action, got.Trigger, got.Label, got.Place, got.Sort}
	if want := []string{"tag", "webhook", "manual", "order", "instance", "last_run"}; !slices.Equal(words, want) || !got.Reverse {
		t.Errorf("a parameter was lost: %v, reversed %v", words, got.Reverse)
	}
}

func TestNoRuleFilterIsTheListByName(t *testing.T) {
	if empty, err := parseRuleFilter(url.Values{}); err != nil || empty.Sort != "name" || empty.Reverse {
		t.Errorf("no parameters is the list by name: %+v, %v", empty, err)
	}
}
func TestTheRunQueryRefusesWhatItDoesNotKnow(t *testing.T) {
	for name, raw := range map[string]string{
		"a rule that is no id":      "rule=abc",
		"a run number of zero":      "run=0",
		"a negative run number":     "run=-3",
		"a run number that is text": "run=first",
		"a day that is no day":      "since=yesterday",
		"a day that does not exist": "until=2026-02-30",
	} {
		q, err := url.ParseQuery(raw)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := parseRunQuery(q); err == nil {
			t.Errorf("%s was taken", name)
		}
	}
}

func TestTheEndOfAPeriodGivenAsADayIncludesThatWholeDay(t *testing.T) {
	q := url.Values{"since": {"2026-12-01"}, "until": {"2026-12-07"}, "run": {"42"}}
	got, err := parseRunQuery(q)
	if err != nil {
		t.Fatal(err)
	}
	if want := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC); got.Since == nil || !got.Since.Equal(want) {
		t.Errorf("since: %v, want %v", got.Since, want)
	}
	if want := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC); got.Until == nil || !got.Until.Equal(want) {
		t.Errorf("until: %v, want the start of the next day, %v", got.Until, want)
	}
	if got.Number != 42 {
		t.Errorf("run number: %d", got.Number)
	}
	moment, err := parseRunQuery(url.Values{"until": {"2026-12-07T09:30:00Z"}})
	if err != nil || moment.Until == nil || !moment.Until.Equal(time.Date(2026, 12, 7, 9, 30, 0, 0, time.UTC)) {
		t.Errorf("a moment is taken as it is: %v, %v", moment.Until, err)
	}
}

func TestTheUsagePeriodIsTheLastThirtyDaysUnlessAsked(t *testing.T) {
	now := time.Date(2026, 12, 7, 15, 4, 5, 0, time.UTC)
	got, err := parseUsageQuery(url.Values{}, now)
	if err != nil {
		t.Fatal(err)
	}
	if want := time.Date(2026, 11, 8, 0, 0, 0, 0, time.UTC); !got.From.Equal(want) {
		t.Errorf("from: %v, want %v: thirty days with today in them", got.From, want)
	}
	if want := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC); !got.To.Equal(want) {
		t.Errorf("to: %v, want %v", got.To, want)
	}
	asked, err := parseUsageQuery(url.Values{"from": {"2026-01-01"}, "to": {"2026-01-31"}}, now)
	if err != nil || asked.From.Day() != 1 || asked.To.Day() != 31 {
		t.Errorf("the asked period was not kept: %+v, %v", asked, err)
	}
	for _, raw := range []string{"from=last-week", "to=2026-13-01"} {
		q, _ := url.ParseQuery(raw)
		if _, err := parseUsageQuery(q, now); err == nil {
			t.Errorf("%q was taken", raw)
		}
	}
}
