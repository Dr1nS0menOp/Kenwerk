// SPDX-License-Identifier: Apache-2.0

// Package spelling says which ways to write a word are the same word to a search (spec 080,
// wave FX55): with or without accents, and a word inside text that puts no spaces between words.
// The database keeps the same rule in the functions of migration 0146, which make the words that
// are stored; this package makes the words that are asked for. TestTheDatabaseFoldsAsWeDo and
// TestTheDatabaseSplitsAsWeDo hold the two equal.
package spelling

import (
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// foldable is a letter that loses its marks: Latin and Greek ones. A mark on a letter of another
// script makes another letter there, such as the Japanese ga beside ka, and stays.
var foldable = regexp.MustCompile(`([a-zßæœøłđðħŧıþŋ\x{0370}-\x{03ff}])[\x{0300}-\x{036f}]+`)

// lettersFor are the letters that are written without a mark of their own, or as two letters.
var lettersFor = strings.NewReplacer("ø", "o", "ł", "l", "đ", "d", "ð", "d", "ħ", "h", "ŧ", "t", "ı", "i", "ŋ", "n", "ё", "е",
	"ß", "ss", "æ", "ae", "œ", "oe", "þ", "th", "ĳ", "ij")

// Normal is a word the way the index holds it: lower case, each letter with its marks as one sign.
func Normal(word string) string { return norm.NFC.String(strings.ToLower(word)) }

// Fold is text in lower case without accents: coördinator becomes coordinator, straße strasse.
func Fold(text string) string {
	bare := foldable.ReplaceAllString(norm.NFD.String(strings.ToLower(text)), "$1")
	return lettersFor.Replace(norm.NFC.String(bare))
}

// unspacedSigns are the signs of the scripts whose words are found inside a run of them: Chinese
// and Japanese, which put no spaces between words, Korean, which joins endings and other words to
// a word, and Thai. search_split of migration 0146 names the same ones.
var unspacedSigns = &unicode.RangeTable{
	R16: []unicode.Range16{
		{Lo: 0x0e01, Hi: 0x0e3a, Stride: 1},
		{Lo: 0x0e40, Hi: 0x0e4e, Stride: 1},
		{Lo: 0x3005, Hi: 0x3007, Stride: 1},
		{Lo: 0x3041, Hi: 0x309f, Stride: 1},
		{Lo: 0x30a1, Hi: 0x30fa, Stride: 1},
		{Lo: 0x30fc, Hi: 0x30ff, Stride: 1},
		{Lo: 0x31f0, Hi: 0x31ff, Stride: 1},
		{Lo: 0x3400, Hi: 0x4dbf, Stride: 1},
		{Lo: 0x4e00, Hi: 0x9fff, Stride: 1},
		{Lo: 0xac00, Hi: 0xd7a3, Stride: 1},
		{Lo: 0xf900, Hi: 0xfaff, Stride: 1},
		{Lo: 0xff66, Hi: 0xff9f, Stride: 1},
	},
	R32: []unicode.Range32{{Lo: 0x20000, Hi: 0x3ffff, Stride: 1}},
}

// thaiMarks stand above, below or after a Thai letter and belong to it.
var thaiMarks = &unicode.RangeTable{R16: []unicode.Range16{
	{Lo: 0x0e31, Hi: 0x0e31, Stride: 1}, {Lo: 0x0e33, Hi: 0x0e3a, Stride: 1}, {Lo: 0x0e47, Hi: 0x0e4e, Stride: 1},
}}

func isUnspaced(r rune) bool { return unicode.Is(unspacedSigns, r) }

// standsInWord says whether r is part of a word: a mark is one only once the word has begun.
func standsInWord(r rune, begun bool) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || isUnspaced(r) || (begun && unicode.IsMark(r))
}

// Words splits text at everything that is not a letter, a digit, a mark on one of them, or a sign
// that also accepts.
func Words(text string, also func(rune) bool) []string {
	var out []string
	start := -1
	for i, r := range text {
		inWord := standsInWord(r, start >= 0) || (also != nil && also(r))
		switch {
		case inWord && start < 0:
			start = i
		case !inWord && start >= 0:
			out = append(out, text[start:i])
			start = -1
		}
	}
	if start >= 0 {
		out = append(out, text[start:])
	}
	return out
}

// run is a part of a word in one kind of script.
type run struct {
	text     string
	unspaced bool
}

func runsOf(word string) []run {
	var out []run
	start, before := 0, false
	for i, r := range word {
		unspaced := isUnspaced(r)
		if i > 0 && unspaced != before {
			out = append(out, run{text: word[start:i], unspaced: before})
			start = i
		}
		before = unspaced
	}
	if start < len(word) {
		out = append(out, run{text: word[start:], unspaced: before})
	}
	return out
}

// HasUnspaced says whether a word holds signs of a script without spaces between words.
func HasUnspaced(word string) bool { return strings.ContainsFunc(word, isUnspaced) }

// signsOf splits a run without spaces into its signs, each with the Thai marks that belong to it.
func signsOf(text string) []string {
	var out []string
	for _, r := range text {
		if len(out) > 0 && unicode.Is(thaiMarks, r) {
			out[len(out)-1] += string(r)
			continue
		}
		out = append(out, string(r))
	}
	return out
}
