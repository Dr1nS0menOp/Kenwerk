// SPDX-License-Identifier: Apache-2.0

package spelling

import (
	"slices"
	"strings"
	"testing"
)

// The regular expression of an excerpt stays small, whatever is typed, and still finds the first words.
func TestAFinderIsBounded(t *testing.T) {
	long := Sought{Word: strings.Repeat("aeioucn", 100), Ask: Ask{Forms: func(w string) []string { return []string{w, w + "s", w + "en"} }}}
	marks := Marks{Words: []Sought{{Word: "plan"}}}
	for range 20 {
		marks.Words = append(marks.Words, long)
	}
	finder := marks.Finder()
	if len(finder) > 16<<10 || !strings.HasPrefix(finder, `\m`+Pattern("plan")+`\M|`) {
		t.Errorf("a finder of %d bytes that starts with %.40s", len(finder), finder)
	}
}

func TestAWordWithoutItsAccents(t *testing.T) {
	for typed, want := range map[string]string{
		"Coördinator":     "coordinator",
		"coo\u0308rdinat": "coordinat",
		"Straße":          "strasse",
		"Łódź":            "lodz",
		"Ærø":             "aero",
		"Ελλάδα":          "ελλαδα",
		"ёлка":            "елка",
		// A mark that makes another letter stays.
		"йод":  "йод",
		"がか":   "がか",
		"서울":   "서울",
		"2026": "2026",
	} {
		if got := Fold(typed); got != want {
			t.Errorf("Fold(%q) = %q, want %q", typed, got, want)
		}
	}
}

func TestTextIsSplitIntoWords(t *testing.T) {
	for text, want := range map[string][]string{
		"head-coördinator, 2026": {"head", "coördinator", "2026"},
		"coo\u0308rdinator":      {"coo\u0308rdinator"},
		"\u0308 x":               {"x"},
		"東京、大阪":                  {"東京", "大阪"},
		"ที่นี่ คือ":             {"ที่นี่", "คือ"},
		"!!":                     nil,
	} {
		if got := Words(text, nil); !slices.Equal(got, want) {
			t.Errorf("Words(%q) = %q, want %q", text, got, want)
		}
	}
}

func TestAWordIsAskedForInEverySpelling(t *testing.T) {
	plural := func(w string) []string { return []string{w, w + "s"} }
	for _, c := range []struct {
		word string
		ask  Ask
		want string
	}{
		{"Plan", Ask{}, "('plan' | 'ʬplan')"},
		{"coördinator", Ask{}, "('coördinator' | 'coordinator' | 'ʬcoordinator')"},
		{"Straß", Ask{Prefix: true}, "('straß':* | 'strass':* | 'ʬstrass':*)"},
		{"plan", Ask{Weight: "A", Forms: plural}, "('plan':A | 'plans':A | 'ʬplan':A | 'ʬplans':A)"},
		{"Coördinator", Ask{AsTyped: true, Prefix: true, Weight: "A"}, "'coördinator':*A"},
		{"東京タワー", Ask{}, "'東京' <-> '京タ' <-> 'タワ' <-> 'ワー'"},
		{"京", Ask{Weight: "A"}, "'京':*A"},
		{"ที่", Ask{}, "'ที่':*"},
		{"DB設計", Ask{Forms: plural}, "('db' | 'ʬdb') <-> '設計'"},
	} {
		if got := Term(c.word, c.ask); got != c.want {
			t.Errorf("Term(%q) = %s, want %s", c.word, got, c.want)
		}
	}
}

func TestAPhraseAsksForItsWordsNextToEachOther(t *testing.T) {
	for _, c := range []struct {
		words []string
		want  string
	}{
		{[]string{"head", "Coördinator"}, "'head':A <-> 'coördinator':A"},
		{[]string{"東京", "plan"}, "'東京':A <-> '京':A <-> 'plan':A"},
		{nil, ""},
	} {
		if got := Phrase(c.words, "A"); got != c.want {
			t.Errorf("Phrase(%q) = %s, want %s", c.words, got, c.want)
		}
	}
	if got, want := AllOf("head coördinator!"), "('head' | 'ʬhead') & ('coördinator' | 'coordinator' | 'ʬcoordinator')"; got != want {
		t.Errorf("all of the words: %s, want %s", got, want)
	}
}

func TestALongRunOfSignsAsksForABoundedNumberOfPairs(t *testing.T) {
	long := ""
	for range 3 * maxPairs {
		long += "京"
	}
	if got := len(parts(long, Ask{})); got != maxPairs-1 {
		t.Errorf("%d pairs, want %d", got, maxPairs-1)
	}
}

func TestMarksStandAroundTheWordAsItIsWritten(t *testing.T) {
	word := func(w string) Marks { return Marks{Start: "[", End: "]", Words: []Sought{{Word: w}}} }
	quoted := word("coordinator")
	quoted.Words[0].Ask.AsTyped = true
	prefix := word("coord")
	prefix.Words[0].Ask.Prefix = true
	for _, c := range []struct {
		marks      Marks
		text, want string
	}{
		{word("coordinator"), "De Coördinator, coo\u0308rdinator.", "De [Coördinator], [coo\u0308rdinator]."},
		{word("coördinator"), "a coordinator and coordinators", "a [coordinator] and coordinators"},
		{word("strasse"), "Straße x", "[Straße] x"},
		{prefix, "Coördinatie coo", "[Coördinatie] coo"},
		{quoted, "coördinator coordinator", "coördinator [coordinator]"},
		{word("coordinator"), "[coordinator] coördinator", "[coordinator] [coördinator]"},
		{word("coordinator"), "coördinator [cut", "[coördinator] [cut"},
		{word("東京"), "明日は東京タワー、東京", "明日は[東京]タワー、[東京]"},
		{word("x"), "nothing here", "nothing here"},
		{Marks{Start: "[", End: "]"}, "nothing sought", "nothing sought"},
	} {
		if got := c.marks.Add(c.text); got != c.want {
			t.Errorf("Add(%q) = %q, want %q", c.text, got, c.want)
		}
	}
}
