// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"slices"
	"strings"
)

// The condition that compares two values (spec 121, wave AU6; PLT-064 to PLT-066): a required
// first value, a comparison and an optional second value, each typed text, placeholders or both.
// Placeholders are filled in before the comparison, as the account sees the page.

func (c Condition) compareProblem() fault {
	how := comparisonOf(c.Compare)
	switch {
	case strings.TrimSpace(c.First) == "":
		return fault{code: "needs_first", message: "A comparison needs a first value."}
	case len([]rune(c.First)) > maxTextRunes || len([]rune(c.Second)) > maxTextRunes:
		return fault{code: "text_too_long", message: "This text is too long."}
	case !comparisonKnown(c.Compare):
		return fault{code: "choose_comparison", message: "Choose how to compare."}
	case strings.TrimSpace(c.Second) == "" && !slices.Contains(sameOrNot, how):
		return fault{code: "needs_second", message: "This comparison needs a second value."}
	}
	return patternProblem(how, c.Second)
}

func (j *judging) compare(c Condition) bool {
	how := comparisonOf(c.Compare)
	second := expand(c.Second, j.f.values)
	if isPattern(how) {
		second = expand(c.Second, quotePlaceholders(j.f.values))
	}
	held, reason := comparisonHolds(how, expand(c.First, j.f.values), second, c.MatchCase)
	if reason != "" {
		return j.cannot(reason)
	}
	return held
}
