// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"strings"
	"testing"
	"time"
)

// The comparisons of wave AU6 (spec 121, D36 to D41): what they read as a number, as a day and as
// a pattern, and what they refuse to judge rather than answer by luck.

func TestAValueThatIsNoNumberIsNeverReadAsOne(t *testing.T) {
	// The limits are written out here, so a change of the constant is a change of the test.
	for _, text := range []string{"", "1,5", "1e3", "12 apples", "0x10", "--1", "1.", ".5", "NaN", "Inf", "1_000", "+", strings.Repeat("9", 16), "1." + strings.Repeat("9", 16)} {
		if n, ok := readNumber(text); ok {
			t.Errorf("%q was read as the number %v", text, n)
		}
	}
	for text, want := range map[string]float64{"0": 0, "12": 12, "-3.5": -3.5, "+7": 7, "007": 7, "0.25": 0.25} {
		if n, ok := readNumber(text); !ok || n != want {
			t.Errorf("%q was read as %v, %v", text, n, ok)
		}
	}
}

func TestAValueThatIsNoDayIsNeverReadAsOne(t *testing.T) {
	for _, text := range []string{"", "yesterday", "2026-13-01", "2026-02-30", "07-12-2026", "2026-12-07 10:00", strings.Repeat("2", 41), "2026-12-07T09:30:00." + strings.Repeat("0", 25) + "Z"} {
		if day, ok := readDay(text); ok {
			t.Errorf("%q was read as the day %v", text, day)
		}
	}
}

func TestADayIsTheDayInUTC(t *testing.T) {
	plain, _ := readDay("2026-12-07")
	late, ok := readDay("2026-12-07T23:59:59Z")
	if !ok || !plain.Equal(late) {
		t.Errorf("the same day at the end of it is %v, not %v", late, plain)
	}
	// 00:30 in Amsterdam is still the day before in UTC.
	early, _ := readDay("2026-12-07T00:30:00+01:00")
	before, _ := readDay("2026-12-06")
	if !early.Equal(before) {
		t.Errorf("a time just after midnight in +01:00 is the day %v in UTC, not %v", early, before)
	}
}

func TestTwoValuesAreOnlyPutInOrderWhenBothAreNumbersOrBothDays(t *testing.T) {
	unjudged := [][2]string{{"abc", "1"}, {"1", "abc"}, {"2026-12-07", "5"}, {"5", "2026-12-07"}, {"", ""}, {"1", ""}}
	for _, pair := range unjudged {
		if held, reason := comparisonHolds(CmpLess, pair[0], pair[1], false); held || reason != reasonNotComparable {
			t.Errorf("%q < %q: held %v, reason %q", pair[0], pair[1], held, reason)
		}
	}
	cases := []struct {
		how, first, second string
		want               bool
	}{
		{CmpLess, "9", "10", true}, // as numbers, not as text, where "9" > "10"
		{CmpLess, "10", "9", false},
		{CmpLessOrEqual, "10", "10.0", true},
		{CmpGreater, "-1", "-2", true},
		{CmpGreaterOrEqual, "3", "3", true},
		{CmpGreater, "3", "3", false},
		{CmpLess, "2026-12-06", "2026-12-07", true},
		{CmpGreater, "2026-12-07T23:00:00Z", "2026-12-07", false},
		{CmpGreaterOrEqual, "2026-12-07T23:00:00Z", "2026-12-07", true},
	}
	for _, c := range cases {
		held, reason := comparisonHolds(c.how, c.first, c.second, false)
		if reason != "" || held != c.want {
			t.Errorf("%q %s %q: held %v, reason %q", c.first, c.how, c.second, held, reason)
		}
	}
}

func TestTextComparisonsIgnoreCaseUnlessToldOtherwise(t *testing.T) {
	cases := []struct {
		how, first, second string
		matchCase          bool
		want               bool
	}{
		{CmpEquals, "Draft", "draft", false, true},
		{CmpEquals, "Draft", "draft", true, false},
		{CmpNotEquals, "Draft", "draft", false, false},
		{CmpStartsWith, "Draft plan", "DRAFT", false, true},
		{CmpStartsWith, "Draft plan", "plan", false, false},
		{CmpContains, "A Draft plan", "draft", false, true},
		{CmpContains, "A Draft plan", "draft", true, false},
		{CmpNotContains, "A plan", "draft", false, true},
		{CmpEquals, "  padded  ", "padded", false, true}, // spaces at both ends are not part of a value
	}
	for _, c := range cases {
		held, reason := comparisonHolds(c.how, c.first, c.second, c.matchCase)
		if reason != "" || held != c.want {
			t.Errorf("%q %s %q (match case %v): held %v, reason %q", c.first, c.how, c.second, c.matchCase, held, reason)
		}
	}
}

func TestAnEmptySecondValueTestsForNothingOnlyWhereThatMeansSomething(t *testing.T) {
	for how, want := range map[string]bool{CmpEquals: true, CmpNotEquals: false} {
		if held, reason := comparisonHolds(how, "  ", "", false); reason != "" || held != want {
			t.Errorf("an empty first %s empty: held %v, reason %q", how, held, reason)
		}
	}
	for _, how := range []string{CmpStartsWith, CmpContains, CmpNotContains, CmpHasPattern, CmpMatchesPattern, CmpNotMatchesPattern, CmpLess, CmpGreater} {
		if held, reason := comparisonHolds(how, "x", "", false); held || reason == "" {
			t.Errorf("%s with nothing to compare to: held %v, reason %q", how, held, reason)
		}
	}
}

func TestAPatternThatCannotBeReadIsNotJudged(t *testing.T) {
	cases := map[string]string{
		"(unclosed":                            reasonPatternNotValid,
		"[z-a]":                                reasonPatternNotValid,
		`(?=ahead)`:                            reasonPatternNotValid, // RE2 has no look-ahead, so no pattern can backtrack
		`(a)\1`:                                reasonPatternNotValid,
		strings.Repeat("a", maxPatternRunes+1): reasonPatternTooLong,
	}
	for pattern, want := range cases {
		if held, reason := comparisonHolds(CmpHasPattern, "aaa", pattern, false); held || reason != want {
			t.Errorf("%.20q: held %v, reason %q, want %q", pattern, held, reason, want)
		}
	}
}

func TestAPatternIsAtMostTwoHundredCharactersLong(t *testing.T) {
	if _, reason := compilePattern(strings.Repeat("a", maxPatternRunes), false, false); reason != "" {
		t.Errorf("a pattern of exactly %d characters is refused: %q", maxPatternRunes, reason)
	}
	// Counted in characters, not in bytes.
	if _, reason := compilePattern(strings.Repeat("é", maxPatternRunes), false, false); reason != "" {
		t.Errorf("a pattern of %d letters of two bytes is refused: %q", maxPatternRunes, reason)
	}
	if _, reason := compilePattern(strings.Repeat("é", maxPatternRunes+1), false, false); reason != reasonPatternTooLong {
		t.Errorf("one letter more is read as %q", reason)
	}
}

func TestAPatternIsLinearAndBounded(t *testing.T) {
	// The classic patterns that make a backtracking engine stall on a long text.
	text := strings.Repeat("a", 9000) + "!"
	for _, pattern := range []string{`(a+)+$`, `(a|aa)+$`, `(a*)*b`, `^(a+)+$`} {
		started := time.Now()
		held, reason := comparisonHolds(CmpHasPattern, text, pattern, false)
		if reason != "" {
			t.Errorf("%s: %q", pattern, reason)
		}
		_ = held
		if took := time.Since(started); took > time.Second {
			t.Errorf("%s took %v on a text of %d characters", pattern, took, len(text))
		}
	}
	long := strings.Repeat("a", maxComparedRunes*3)
	if held, _ := comparisonHolds(CmpHasPattern, long+"z", "z$", false); held {
		t.Error("the part of the first value past the limit was read")
	}
}

// A counted repeat is copied into the program once for each count, so a short pattern can compile to
// a program that takes seconds for every match (PLT-065). The size of the program is what is bounded.
func TestAPatternThatCompilesToAHugeProgramIsRefused(t *testing.T) {
	text := strings.Repeat("ab", maxComparedRunes/2)
	huge := []string{
		strings.Repeat(`[ab]{0,1000}`, 16) + "c",
		strings.Repeat(`\w{0,1000}`, 19),
	}
	for _, pattern := range huge {
		started := time.Now()
		_, reason := comparisonHolds(CmpHasPattern, text, pattern, false)
		if reason != reasonPatternTooLong {
			t.Errorf("%.20s...: reason %q, want %q", pattern, reason, reasonPatternTooLong)
		}
		if took := time.Since(started); took > hugePatternBudget {
			t.Errorf("%.20s... took %v to be judged, budget %v", pattern, took, hugePatternBudget)
		}
	}
	for _, pattern := range []string{`\d{4}-\d{2}-\d{2}`, `[a-z]{1,50}`, `(?:ab){1,100}`} {
		if _, reason := comparisonHolds(CmpHasPattern, text, pattern, false); reason != "" {
			t.Errorf("%s is refused: %q", pattern, reason)
		}
	}
}

// The pattern is wrapped to match the whole text; a pattern must not be able to close that wrapper
// and open its own, or it would match what the wrapper says it cannot.
func TestAPatternCannotBreakOutOfTheWholeTextWrapper(t *testing.T) {
	held, reason := comparisonHolds(CmpMatchesPattern, "axyz", `a)|(?:b`, false)
	if reason != reasonPatternNotValid || held {
		t.Errorf("held %v, reason %q, want a refused pattern", held, reason)
	}
}

func TestAPatternThatMatchesAsAWholeMatchesTheWholeText(t *testing.T) {
	cases := []struct {
		how, first, pattern string
		want                bool
	}{
		{CmpHasPattern, "Plan 2026-12", `\d{4}-\d{2}`, true},
		{CmpMatchesPattern, "Plan 2026-12", `\d{4}-\d{2}`, false},
		{CmpMatchesPattern, "2026-12", `\d{4}-\d{2}`, true},
		{CmpMatchesPattern, "ab", `a|ab`, true}, // the whole text, whichever side of the choice
		{CmpNotMatchesPattern, "Plan 2026-12", `\d{4}-\d{2}`, true},
		{CmpNotMatchesPattern, "2026-12", `\d{4}-\d{2}`, false},
		{CmpHasPattern, "DRAFT", `draft`, true},
	}
	for _, c := range cases {
		held, reason := comparisonHolds(c.how, c.first, c.pattern, false)
		if reason != "" || held != c.want {
			t.Errorf("%q %s %q: held %v, reason %q", c.first, c.how, c.pattern, held, reason)
		}
	}
	if held, _ := comparisonHolds(CmpHasPattern, "DRAFT", `draft`, true); held {
		t.Error("a pattern that matches the case matched another case")
	}
}

func TestAValueFilledIntoAPatternIsOnlyLetters(t *testing.T) {
	values := map[string]string{"page.title": "a.c|(x"}
	filled := expand("^{page.title}$", quotePlaceholders(values))
	if held, reason := comparisonHolds(CmpHasPattern, "a.c|(x", filled, false); reason != "" || !held {
		t.Errorf("the title does not match itself: held %v, reason %q", held, reason)
	}
	if held, _ := comparisonHolds(CmpHasPattern, "abc", filled, false); held {
		t.Error("a dot in a title acted as any character")
	}
	// A title that is no pattern must not make the rule unreadable either.
	if _, reason := comparisonHolds(CmpHasPattern, "x", filled, false); reason != "" {
		t.Errorf("a title with a bracket in it made the pattern %q", reason)
	}
}

func TestTheLengthOfAPatternIsCountedAfterItsValuesAreFilledIn(t *testing.T) {
	c := Condition{Kind: CondCompare, First: "x", Compare: CmpHasPattern, Second: "{page.title}"}
	if got := c.compareProblem(); got.code != "" {
		t.Fatalf("the pattern is short when written: %+v", got)
	}
	f := facts{values: map[string]string{"page.title": strings.Repeat("t", maxPatternRunes+1)}}
	if held, unjudged := c.holds(f, time.Now()); held || unjudged != reasonPatternTooLong {
		t.Errorf("a filled pattern of %d characters: held %v, unjudged %q", maxPatternRunes+1, held, unjudged)
	}
	// Escaping makes a value longer; the count is of what the engine reads, which is what bounds it.
	f.values["page.title"] = strings.Repeat(".", maxPatternRunes/2+1)
	if held, unjudged := c.holds(f, time.Now()); held || unjudged != reasonPatternTooLong {
		t.Errorf("a filled pattern that grows past the limit when escaped: held %v, unjudged %q", held, unjudged)
	}
}

func TestAValueFilledIntoAConditionPatternIsOnlyLetters(t *testing.T) {
	const title = "a.c|(x"
	values := map[string]string{"page.title": title}
	conditions := map[string]func(first string) (*Condition, facts){
		"a comparison": func(first string) (*Condition, facts) {
			return &Condition{Kind: CondCompare, First: first, Compare: CmpHasPattern, Second: "^{page.title}$"}, facts{values: values}
		},
		"a row of a page condition": func(first string) (*Condition, facts) {
			row := PageCriterion{Field: FieldTitle, Compare: CmpHasPattern, Value: "^{page.title}$"}
			return &Condition{Kind: CondPage, Criteria: []PageCriterion{row}}, facts{values: values, title: first}
		},
	}
	for name, build := range conditions {
		c, f := build("abc")
		if held, unjudged := c.holds(f, time.Now()); held || unjudged != "" {
			t.Errorf("%s: a dot in a title acted as any character: held %v, unjudged %q", name, held, unjudged)
		}
		c, f = build(title)
		if held, unjudged := c.holds(f, time.Now()); !held || unjudged != "" {
			t.Errorf("%s: a title with a bracket in it does not match itself: held %v, unjudged %q", name, held, unjudged)
		}
	}
}
