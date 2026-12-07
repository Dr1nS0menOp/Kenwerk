// SPDX-License-Identifier: Apache-2.0

package search

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

// The strict reading (spec 121, PLT-069): the box falls back to plain words for what it cannot
// read, and silently drops or widens other things. A rule's query is read by nobody, so it must
// never mean anything but what it says.

func TestAStrictQueryNeverFallsBackToPlainWords(t *testing.T) {
	cases := []struct {
		name, input, reason string
		at                  int
	}{
		{"an empty query", "", ReasonEmpty, 1},
		{"only blanks", "   ", ReasonEmpty, 1},
		{"only signs", "!!! :: &&", ReasonEmpty, 1},
		{"an unclosed quote", `plan "unfinished`, ReasonUnclosedQuote, 6},
		{"an unclosed bracket", "label:a AND (plan", ReasonUnclosedBracket, 13},
		{"a bracket that closes nothing", "plan)", ReasonUnexpectedBracket, 5},
		{"empty brackets", "plan ()", ReasonEmptyGroup, 6},
		{"AND with nothing after it", "plan AND", ReasonMissingTerm, 9},
		{"a dangling NOT", "NOT", ReasonMissingTerm, 4},
		{"two operators in a row", "plan AND OR budget", ReasonMissingTerm, 10},
		{"an operator first", "OR plan", ReasonMissingTerm, 1},
		{"a field without a value", "plan label:", ReasonEmptyField, 6},
		{"a title field of signs only", "title:!!!", ReasonEmptyField, 1},
		{"a field that is a typo", "lable:archive", ReasonUnknownField, 1},
		{"a field in capitals", "Label:archive", ReasonUnknownField, 1},
		{"the template filter", "template:Meeting", ReasonFieldNotAllowed, 1},
		{"a label inside a choice", "label:a OR plan", ReasonFilterInChoice, 1},
		{"a label in a choice inside brackets", "plan OR (budget AND space:ENG)", ReasonFilterInChoice, 21},
		{"a label that is denied", "NOT label:keep", ReasonFilterNegated, 5},
		{"a space that is denied inside brackets", "plan AND NOT (space:ENG)", ReasonFilterNegated, 15},
		{"a label typed twice", "label:a label:b", ReasonFilterTwice, 9},
		{"a wildcard at the start of a word", "*plan", ReasonLeadingWildcard, 1},
		{"too many wildcards inside words", "a?b c?d e?f g?h i?j", ReasonTooManyWildcards, 13},
		{"too many words", strings.Repeat("(a) ", 30), ReasonTooManyWords, 0},
	}
	for _, c := range cases {
		_, err := ParseStrict(c.input)
		var syntax *SyntaxError
		if !errors.As(err, &syntax) {
			t.Errorf("%s: %q was accepted", c.name, c.input)
			continue
		}
		if syntax.Reason != c.reason || (c.at != 0 && syntax.At != c.at) {
			t.Errorf("%s: %q is refused as %s at %d, want %s at %d", c.name, c.input, syntax.Reason, syntax.At, c.reason, c.at)
		}
	}
}

func TestAStrictQueryMeansWhatTheBoxMeans(t *testing.T) {
	accepted := []string{
		"plan", "plan budget", `"open plan"`, "plan AND budget", "plan OR budget", "NOT draft", "(plan OR budget) AND 2026",
		"plan*", "pl*n budget", "title:plan", `title:"open plan"`, "label:archive AND space:ENG NOT title:keep",
		`plan label:hr space:ENG author:"Anna Visser"`, "(label:a AND plan)", "plan OR title:budget", "plan and budget", "Note: plan",
	}
	for _, input := range accepted {
		got, err := ParseStrict(input)
		if err != nil {
			t.Errorf("%q is refused: %v", input, err)
			continue
		}
		if want := Parse(input, false); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: strict gives %+v, the box %+v", input, got, want)
		}
	}
}

func TestAFilterBesideAChoiceIsTheBugTheStrictReadingCatches(t *testing.T) {
	// The box reads label:a OR plan as label:a AND plan, and NOT label:keep as label:keep.
	if got := Parse("label:a OR plan", false); len(got.Labels) != 1 || got.TSQuery == "" {
		t.Fatalf("the box no longer reads a filter in a choice as an AND: %+v", got)
	}
	if got := Parse("NOT label:keep AND plan", false); len(got.Labels) != 1 {
		t.Fatalf("the box no longer drops the NOT in front of a filter: %+v", got)
	}
}

func TestAStrictErrorSaysWhereItWentWrong(t *testing.T) {
	_, err := ParseStrict("plan AND (budget")
	var syntax *SyntaxError
	if !errors.As(err, &syntax) || syntax.At != 10 || syntax.Error() == "" {
		t.Fatalf("got %v", err)
	}
}

func FuzzStrictQueryIsEitherRefusedOrReadAsTheBoxReadsIt(f *testing.F) {
	for _, seed := range []string{`"a b" OR (c AND NOT d)`, "title:x label:y", "pl*n ?", "((((", "a\x00b", "label:a OR b"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, input string) {
		got, err := ParseStrict(input)
		if err != nil {
			var syntax *SyntaxError
			if !errors.As(err, &syntax) || syntax.At < 1 || syntax.Reason == "" {
				t.Fatalf("%q: refused without a place: %v", input, err)
			}
			return
		}
		if want := Parse(input, false); !reflect.DeepEqual(got, want) {
			t.Fatalf("%q: strict gives %+v, the box %+v", input, got, want)
		}
		if got.TSQuery == "" && len(got.Labels)+len(got.Spaces)+len(got.Authors) == 0 {
			t.Fatalf("%q was accepted and searches for nothing", input)
		}
	})
}
