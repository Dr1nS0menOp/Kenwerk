// SPDX-License-Identifier: Apache-2.0

package search

import (
	"reflect"
	"regexp"
	"testing"

	"github.com/kenwerk/kenwerk/internal/spelling"
)

// wide is a word in every spelling, with its forms, as Parse writes it.
func wide(word string, ask spelling.Ask) string {
	ask.Forms = forms
	return spelling.Term(word, ask)
}

// f is a word with its forms, as Parse writes it.
func f(word, suffix string) string { return formsTerm(word, suffix) }

func TestSearchLanguage(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{"plan", f("plan", ":*")},
		{"plan budget", f("plan", "") + " & " + f("budget", ":*")},
		// Quotes ask for the words as typed.
		{`"open plan"`, "'open' <-> 'plan'"},
		{"plan AND budget", f("plan", "") + " & " + f("budget", "")},
		{"plan OR budget", f("plan", "") + " | " + f("budget", "")},
		{"plan or budget", f("plan", "") + " & " + f("or", "") + " & " + f("budget", ":*")},
		{"NOT draft", "!(" + f("draft", "") + ")"},
		// A number has no other forms.
		{"(plan OR budget) AND 2026", "(" + f("plan", "") + " | " + f("budget", "") + ") & '2026'"},
		{"plan*", "'plan':*"},
		// A field holds what was typed after it, as typed.
		{"title:plan", "'plan':A"},
		{`title:"open plan"`, "'open':A <-> 'plan':A"},
		{"foo:bar", f("foo", "") + " & " + f("bar", ":*")},
		{"pl*n budget", "'pl':* & " + f("budget", "")},
		{"*plan", f("plan", "")},
		// What cannot be read falls back to plain words.
		{"(plan", f("plan", ":*")},
		{"plan AND", f("plan", "") + " & " + f("and", ":*")},
		{"plan)", f("plan", ":*")},
		{"NOT", f("not", ":*")},
		{`"unfinished quote`, f("unfinished", "") + " & " + f("quote", ":*")},
		{"!!! :: &&", ""},
		{"", ""},
	}
	for _, c := range cases {
		if got := Parse(c.input, false).TSQuery; got != c.want {
			t.Errorf("Parse(%q) = %q, want %q", c.input, got, c.want)
		}
	}
}

func TestFieldsBecomeFilters(t *testing.T) {
	got := Parse(`plan label:hr space:ENG author:"Anna Visser" label:legal`, false)
	got.marks = nil
	want := Parsed{AnyTerm: spelling.Term("plan", spelling.Ask{}), TSQuery: f("plan", ""), Wide: wide("plan", spelling.Ask{}), Labels: []string{"hr", "legal"}, Spaces: []string{"eng"}, Authors: []string{"Anna Visser"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestWildcardsInsideAWordAreChecked(t *testing.T) {
	got := Parse("pla? pl*n", false)
	want := []string{`\m` + spelling.Pattern("pla") + `\w\M`, `\m` + spelling.Pattern("pl") + `\w*` + spelling.Pattern("n") + `\M`}
	if !reflect.DeepEqual(got.Patterns, want) {
		t.Fatalf("got %v", got.Patterns)
	}
	if many := Parse("a?b c?d e?f g?h i?j", false); len(many.Patterns) != maxWildcards {
		t.Fatalf("patterns: %v", many.Patterns)
	}
}

// What is found takes every spelling of a word outside quotes, and what ranks only the word as typed.
func TestASearchAsksForEverySpellingOutsideQuotes(t *testing.T) {
	none := spelling.Ask{}
	for typed, want := range map[string]string{
		`coördinator`:           wide("coördinator", spelling.Ask{Prefix: true}),
		`coördinator AND plan`:  wide("coördinator", none) + " & " + wide("plan", none),
		`"head coördinator"`:    "'head' <-> 'coördinator'",
		`title:coördinator`:     "'coördinator':A",
		`NOT coördinator`:       "!(" + wide("coördinator", none) + ")",
		`coörd*`:                spelling.Term("coörd", spelling.Ask{Prefix: true}),
		`"東京タワー"`:               "'東京' <-> '京タ' <-> 'タワ' <-> 'ワー'",
		`coördinator OR "東京"`:   wide("coördinator", none) + " | '東京'",
		`(coördinator OR) plan`: wide("coördinator", none) + " & " + wide("or", none) + " & " + wide("plan", spelling.Ask{Prefix: true}),
	} {
		if got := Parse(typed, false); got.Wide != want {
			t.Errorf("Parse(%q) finds %s, want %s", typed, got.Wide, want)
		}
	}
	if got := Parse(`coördinator AND plan`, false); got.TSQuery != f("coördinator", "")+" & "+f("plan", "") || !got.Accented || got.Negated {
		t.Errorf("the words as typed: %+v", got)
	}
	if got := Parse(`plan NOT budget`, false); got.Accented || !got.Negated {
		t.Errorf("a search with NOT: %+v", got)
	}
}

func TestTitlesOnlyLimitsEveryTerm(t *testing.T) {
	if got := Parse("plan budget", true).TSQuery; got != f("plan", ":A")+" & "+f("budget", ":*A") {
		t.Fatalf("got %q", got)
	}
	if got := Parse(`"open plan" OR budget`, true).TSQuery; got != "'open':A <-> 'plan':A | "+f("budget", ":A") {
		t.Fatalf("got %q", got)
	}
}

func TestASearchHasAtMostTwentyTerms(t *testing.T) {
	long := ""
	for range 30 {
		long += "(a) "
	}
	if got := Parse(long, false).TSQuery; len(regexp.MustCompile(`'a'`).FindAllString(got, -1)) != maxTerms {
		t.Fatalf("got %q", got)
	}
}

var safeQuery = regexp.MustCompile(`^[\p{L}\p{M}\p{N}'&|!()<>:* -]*$`)

func FuzzParseQuery(f *testing.F) {
	for _, seed := range []string{`"a b" OR (c AND NOT d)`, "title:x label:y", "pl*n ?", "((((", `'; DROP TABLE pages; --`, "a\x00b"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, input string) {
		for _, titles := range []bool{false, true} {
			got := Parse(input, titles)
			for _, query := range []string{got.TSQuery, got.Wide, got.AnyTerm} {
				if !safeQuery.MatchString(query) {
					t.Fatalf("Parse(%q) wrote unsafe query %q", input, query)
				}
			}
			for _, pattern := range got.Patterns {
				if _, err := regexp.Compile(pattern); err != nil && len(pattern) < 200 {
					t.Logf("pattern %q is for PostgreSQL only: %v", pattern, err)
				}
			}
		}
	})
}

func TestSuggestionsComeFromTitlesOnly(t *testing.T) {
	titles := []string{"Holiday plan", "Budget 2026"}
	if got := suggest("holliday plam", titles); got != "holiday plan" {
		t.Fatalf("got %q", got)
	}
	if got := suggest("zzzzzz", titles); got != "" {
		t.Fatalf("a word nothing like any title: %q", got)
	}
	if got := suggest("plan", titles); got != "" {
		t.Fatalf("a word that exists needs no suggestion: %q", got)
	}
}
