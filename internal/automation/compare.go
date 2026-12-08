// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"regexp"
	"regexp/syntax"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Comparing values (spec 121, wave AU6; PLT-064 to PLT-067). A comparison takes two pieces of
// text that have had their placeholders filled in, and says whether it holds. It is pure: it
// reads no page and no person.

// The comparisons. The first eight are those of PLT-065, for text. The last four put two values in
// order, as numbers or as days.
const (
	CmpEquals            = "equals"
	CmpNotEquals         = "not_equals"
	CmpStartsWith        = "starts_with"
	CmpContains          = "contains"
	CmpNotContains       = "not_contains"
	CmpHasPattern        = "has_pattern"
	CmpMatchesPattern    = "matches_pattern"
	CmpNotMatchesPattern = "not_matches_pattern"
	CmpLess              = "less"
	CmpLessOrEqual       = "less_or_equal"
	CmpGreater           = "greater"
	CmpGreaterOrEqual    = "greater_or_equal"
)

// The limits of the conditions of AU6. Each keeps one judgement cheap and bounded.
const (
	// maxPatternRunes is the length of a pattern after its placeholders were filled in.
	maxPatternRunes = 200
	// maxPatternInstructions is the size of the program a pattern compiles to. A match takes about as
	// long as the program is big, times the text, and 10,000 characters against a program of 1,000
	// steps stays far below a tenth of a second, where a pattern of 200 characters can compile to
	// tens of thousands.
	maxPatternInstructions = 1000
	// maxComparedRunes is how much of the first value a comparison reads.
	maxComparedRunes = 10000
	maxNumberDigits  = 15
	maxDateRunes     = 40
	// maxCriteriaPerPage is the rows of a page condition.
	maxCriteriaPerPage = 10
	// maxQueryConditions is how many query conditions a rule holds. Each costs one search for every
	// page it judges, so the number is small.
	maxQueryConditions = 3
	maxQueryRunes      = 1000
	// maxPeoplePerSubject is the people, and the groups, of a person condition or a criterion.
	maxPeoplePerSubject = 20
)

var (
	textComparisons  = []string{CmpEquals, CmpNotEquals, CmpStartsWith, CmpContains, CmpNotContains, CmpHasPattern, CmpMatchesPattern, CmpNotMatchesPattern}
	orderComparisons = []string{CmpLess, CmpLessOrEqual, CmpGreater, CmpGreaterOrEqual}
	// numberText is a number as people write it in a rule: digits with an optional sign and one
	// decimal point. Anything else, such as 1,5 or 1e3 or 12 apples, is not a number, so a value is
	// never read as a number by luck.
	numberText = regexp.MustCompile(`^[+-]?[0-9]{1,` + strconv.Itoa(maxNumberDigits) + `}(\.[0-9]{1,` + strconv.Itoa(maxNumberDigits) + `})?$`)
)

// The reasons a condition cannot be judged. They are codes of the run log. A condition that cannot
// be judged holds for nobody and is not turned into an answer by not: the whole tree is then
// unjudged, and the run does nothing (spec 092 D5).
const (
	reasonNotComparable    = "not_comparable"
	reasonValueMissing     = "value_missing"
	reasonPatternTooLong   = "pattern_too_long"
	reasonPatternNotValid  = "pattern_not_valid"
	reasonNoPerson         = "no_person"
	reasonQueryNotClear    = "query_not_understood"
	reasonAuthorNotAllowed = "author_not_allowed"
)

func isPattern(how string) bool {
	return how == CmpHasPattern || how == CmpMatchesPattern || how == CmpNotMatchesPattern
}

// compilePattern compiles a pattern for the comparisons that take one. It runs on Go's regexp,
// which guarantees time linear in the text it is matched against (RE2), so no pattern can stall the
// queue (PLT-065). It is at most 200 characters, counted after its placeholders were filled in, and
// unless matchCase says otherwise it ignores case, as the other conditions do. A pattern that
// matches as a whole must match the whole text. The second answer is the reason the pattern is
// refused, or empty.
//
// A short pattern can still compile to a long program, because a counted repeat such as {0,1000} is
// copied once for each count. The time of a match grows with the size of the program, so a program
// of more than maxPatternInstructions is refused as too long as well.
func compilePattern(pattern string, whole, matchCase bool) (*regexp.Regexp, string) {
	if utf8.RuneCountInString(pattern) > maxPatternRunes {
		return nil, reasonPatternTooLong
	}
	// The pattern must be valid on its own before it is wrapped: a pattern such as a)|(?:b would
	// otherwise close the wrapper that makes it match the whole text, and open one of its own.
	if _, err := syntax.Parse(pattern, syntax.Perl); err != nil {
		return nil, reasonPatternNotValid
	}
	if whole {
		pattern = `^(?:` + pattern + `)$`
	}
	if !matchCase {
		pattern = `(?i)` + pattern
	}
	size, err := programSize(pattern)
	if err != nil {
		return nil, reasonPatternNotValid
	}
	if size > maxPatternInstructions {
		return nil, reasonPatternTooLong
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, reasonPatternNotValid
	}
	return re, ""
}

// programSize is the number of instructions the regexp package runs for a pattern, after it has
// written the counted repeats out, as regexp.Compile does.
func programSize(pattern string) (int, error) {
	parsed, err := syntax.Parse(pattern, syntax.Perl)
	if err != nil {
		return 0, err
	}
	prog, err := syntax.Compile(parsed.Simplify())
	if err != nil {
		return 0, err
	}
	return len(prog.Inst), nil
}

// quotePlaceholders escapes the values that are filled into a pattern, so a title is matched as the
// letters it is made of and can never act as the syntax of the pattern (D13).
func quotePlaceholders(values map[string]string) map[string]string {
	out := make(map[string]string, len(values))
	for name, value := range values {
		out[name] = regexp.QuoteMeta(value)
	}
	return out
}

// clip keeps the start of a value that is very long, so a comparison never reads more than a fixed
// amount.
func clip(text string) string {
	if utf8.RuneCountInString(text) <= maxComparedRunes {
		return text
	}
	return string([]rune(text)[:maxComparedRunes])
}

// readNumber reads a number written with digits and at most one decimal point.
func readNumber(text string) (float64, bool) {
	if !numberText.MatchString(text) {
		return 0, false
	}
	n, err := strconv.ParseFloat(text, 64)
	return n, err == nil
}

// readDay reads a day, written 2026-12-07 or with a time as 2026-12-07T09:30:00Z. Dates are
// compared by their day in UTC, the zone the schedules of a rule use.
func readDay(text string) (time.Time, bool) {
	if utf8.RuneCountInString(text) > maxDateRunes {
		return time.Time{}, false
	}
	if day, err := time.Parse(time.DateOnly, text); err == nil {
		return day, true
	}
	moment, err := time.Parse(time.RFC3339, text)
	if err != nil {
		return time.Time{}, false
	}
	return moment.UTC().Truncate(24 * time.Hour), true
}

// inOrder says which of two values comes first: -1, 0 or 1. Two numbers are put in order as
// numbers, and two days as days; two values that are neither cannot be put in order.
func inOrder(first, second string) (int, bool) {
	if a, ok := readNumber(first); ok {
		b, ok := readNumber(second)
		if !ok {
			return 0, false
		}
		switch {
		case a < b:
			return -1, true
		case a > b:
			return 1, true
		}
		return 0, true
	}
	a, ok := readDay(first)
	if !ok {
		return 0, false
	}
	b, ok := readDay(second)
	if !ok {
		return 0, false
	}
	return a.Compare(b), true
}

// orderHolds applies one of the four comparisons that put values in order.
func orderHolds(how, first, second string) (held bool, unjudged string) {
	order, ok := inOrder(first, second)
	if !ok {
		return false, reasonNotComparable
	}
	switch how {
	case CmpLess:
		return order < 0, ""
	case CmpLessOrEqual:
		return order <= 0, ""
	case CmpGreater:
		return order > 0, ""
	}
	return order >= 0, ""
}

// textHolds applies one of the comparisons for text to two values, whose spaces at both ends are
// already gone. An empty second value tests whether the first is empty, for equals and for does
// not equal (PLT-064); for the others it is nothing to compare with.
func textHolds(how, first, second string, matchCase bool) (held bool, unjudged string) {
	if second == "" && !slices.Contains([]string{CmpEquals, CmpNotEquals}, how) {
		return false, reasonValueMissing
	}
	if !matchCase {
		first, second = strings.ToLower(first), strings.ToLower(second)
	}
	switch how {
	case CmpEquals:
		return first == second, ""
	case CmpNotEquals:
		return first != second, ""
	case CmpStartsWith:
		return strings.HasPrefix(first, second), ""
	case CmpContains:
		return strings.Contains(first, second), ""
	}
	return !strings.Contains(first, second), ""
}

// patternHolds applies one of the comparisons that take a pattern, which is the second value
// with its placeholders filled in as plain letters.
func patternHolds(how, first, pattern string, matchCase bool) (held bool, unjudged string) {
	if pattern == "" {
		return false, reasonValueMissing
	}
	re, reason := compilePattern(pattern, how != CmpHasPattern, matchCase)
	if reason != "" {
		return false, reason
	}
	found := re.MatchString(first)
	if how == CmpNotMatchesPattern {
		return !found, ""
	}
	return found, ""
}

// comparisonHolds compares two values as the comparison says. The values are trimmed and the first
// is clipped; second is a pattern, already filled in, for the comparisons that take one.
func comparisonHolds(how, first, second string, matchCase bool) (held bool, unjudged string) {
	if how == "" {
		how = CmpEquals
	}
	first = clip(strings.TrimSpace(first))
	switch {
	case isPattern(how):
		return patternHolds(how, first, second, matchCase)
	case slices.Contains(orderComparisons, how):
		return orderHolds(how, first, strings.TrimSpace(second))
	}
	return textHolds(how, first, strings.TrimSpace(second), matchCase)
}

// patternProblem judges the pattern of a comparison when the rule is checked, before anything
// runs: a pattern that cannot be compiled or is too long is a problem beside its field, rather
// than a run that never holds. Placeholders are still unfilled here, which a pattern reads as
// plain letters.
func patternProblem(how, pattern string) fault {
	if !isPattern(how) {
		return fault{}
	}
	_, reason := compilePattern(pattern, how != CmpHasPattern, false)
	switch reason {
	case reasonPatternTooLong:
		return fault{code: "pattern_too_long", message: "A pattern is at most 200 characters, after its values are filled in."}
	case reasonPatternNotValid:
		return fault{code: "pattern_not_valid", message: "This pattern cannot be read."}
	}
	return fault{}
}

// comparisonKnown says whether a comparison is one of the twelve, or empty, which means equals.
func comparisonKnown(how string) bool {
	return how == "" || slices.Contains(textComparisons, how) || slices.Contains(orderComparisons, how)
}
