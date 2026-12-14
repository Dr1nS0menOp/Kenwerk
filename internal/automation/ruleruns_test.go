// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"slices"
	"testing"

	"github.com/google/uuid"
)

func TestPlaceOfKeyKeepsTheNumbersOfAStepAndNeverAPage(t *testing.T) {
	page := uuid.NewString()
	for key, want := range map[string]string{
		"2":              "2",
		"2:" + page:      "2",
		"3.1:" + page:    "3.1",
		"3.limit":        "3",
		"3.unjudged":     "3",
		"12.10:" + page:  "12.10",
		"":               "",
		"x":              "",
		"x:" + page:      "",
		".1:" + page:     "",
		"3.1.2:" + page:  "3.1",
		"3.1x:" + page:   "3",
		"-1":             "",
		"99999999999999": "",
	} {
		if got := placeOfKey(key); got != want {
			t.Errorf("placeOfKey(%q) = %q, want %q", key, got, want)
		}
	}
}

func TestAPlaceIsValidOnlyAsOneOrTwoNumbers(t *testing.T) {
	for place, want := range map[string]bool{
		"0": true, "12": true, "3.1": true, "123.456": true,
		"": false, "x": false, "3.": false, ".3": false, "3.1.2": false, "-1": false, "3:1": false, "1234": false,
	} {
		if got := validPlace(place); got != want {
			t.Errorf("validPlace(%q) = %v, want %v", place, got, want)
		}
	}
}

// rawSteps are the lines of a run as they are stored, out of the order of their places.
func rawSteps() []LoggedStep {
	page := func() *uuid.UUID { id := uuid.New(); return &id }
	ms := func(n int64) *int64 { return &n }
	return []LoggedStep{
		{Index: 1, Place: "1", Action: "archive", State: "done", PageID: page(), TookMs: ms(5)},
		{Place: "0", Action: "find_pages", State: "done", Note: "3 found"},
		{Place: "1", Action: "archive", State: "skipped", Note: "account_may_not", PageID: page()},
		{Place: "1", Action: "archive", State: "done", PageID: page(), TookMs: ms(7)},
		{Place: "2.0", Action: "add_label", State: "done", PageID: page()},
		{Place: "2", Action: "for_each", State: "done", Note: "1 found"},
		{Place: "4", Action: "notify", State: "done"},
		{Place: "4", Action: "notify", State: "failed"},
		{Place: "10", Action: "notify", State: "failed", Note: "forbidden"},
	}
}

func TestStepsAreTalliedByPlaceStateAndNoteInTheOrderOfTheirPlaces(t *testing.T) {
	type told struct {
		place, state, note string
		count, pages       int
	}
	var have []told
	for _, s := range tally(rawSteps()) {
		if s.PageID != nil || s.PageTitle != nil || s.PageHidden {
			t.Fatalf("a tallied step names a page: %+v", s)
		}
		have = append(have, told{s.Place, s.State, s.Note, s.Count, s.Pages})
	}
	want := []told{
		{"0", "done", "3 found", 1, 0},
		{"1", "done", "", 2, 2},
		{"1", "skipped", "account_may_not", 1, 1},
		{"2", "done", "1 found", 1, 0},
		{"2.0", "done", "", 1, 1},
		{"4", "done", "", 1, 0},
		{"4", "failed", "", 1, 0},
		{"10", "failed", "forbidden", 1, 0},
	}
	if !slices.Equal(have, want) {
		t.Fatalf("tallied %v, want %v", have, want)
	}
}

func TestTheTimeOfATalliedStepIsTheSumOfItsLines(t *testing.T) {
	got := tally(rawSteps())
	if got[1].TookMs == nil || *got[1].TookMs != 12 || got[1].Index != 1 {
		t.Fatalf("the time of a tallied step is the sum of its lines: %+v", got[1])
	}
	if got[0].TookMs != nil {
		t.Fatalf("a step without a time was given one: %+v", got[0])
	}
}

func TestTheIndexOfAStepInAnArmIsThatOfItsOuterStep(t *testing.T) {
	page := uuid.NewString()
	for key, want := range map[string]int{"2": 2, "2:" + page: 2, "3.1:" + page: 3, "3.limit": 3, "x": 0} {
		if got := actionIndex(key); got != want {
			t.Errorf("actionIndex(%q) = %d, want %d", key, got, want)
		}
	}
}
