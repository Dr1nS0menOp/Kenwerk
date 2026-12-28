// SPDX-License-Identifier: Apache-2.0

package identity

import (
	"strings"
	"testing"
)

// starts is the query for the start of each word in a name, with and without the accents a name has.
func starts(words ...string) string {
	terms := make([]string, len(words))
	for i, w := range words {
		terms[i] = "('" + w + "':* | 'ʬ" + w + "':*)"
	}
	return strings.Join(terms, " & ")
}

func TestNameWordsAreStartsOfWords(t *testing.T) {
	for typed, want := range map[string]string{
		"":                    "",
		"   ":                 "",
		"Jan":                 starts("jan"),
		"jan VR":              starts("jan", "vr"),
		"anne-m":              starts("anne", "m"),
		"o'brien":             starts("o", "brien"),
		"Zoë":                 "('zoë':* | 'zoe':* | 'ʬzoe':*)",
		"user42":              starts("user42"),
		"a & b | !c:* (d)":    starts("a", "b", "c", "d"),
		`back\slash 'quoted'`: starts("back", "slash", "quoted"),
		"@#$%":                "",
		"one two three four five six seven eight nine": starts("one", "two", "three", "four", "five", "six", "seven", "eight"),
	} {
		if got := NameWords(typed); got != want {
			t.Errorf("NameWords(%q) = %q, want %q", typed, got, want)
		}
	}
}

func TestNameWordsNeverCarryTheSyntaxOfAQuery(t *testing.T) {
	if got := NameWords(`x' | 'y':* & !z\`); got != starts("x", "y", "z") {
		t.Fatalf("a typed sign reached the query: %q", got)
	}
}

func TestAnAddressStartIsMatchedLiterally(t *testing.T) {
	for typed, want := range map[string]string{
		"":          "",
		"Jan@Ex":    "jan@ex%",
		"50%_off\\": `50\%\_off\\%`,
	} {
		if got := addressStart(typed); got != want {
			t.Errorf("addressStart(%q) = %q, want %q", typed, got, want)
		}
	}
}
