// SPDX-License-Identifier: Apache-2.0

package spelling

import (
	"slices"
	"strings"
)

// otherMark starts a stored word that was made from another spelling: a text with coördinator
// holds that word, and coordinator behind this mark. So a word in quotes, which asks for the word
// as typed, does not find the made one. It is a letter, because the parser of PostgreSQL would
// drop a sign, and a letter of phonetic writing that no language uses in a word.
const otherMark = "ʬ"

// maxWordBytes is the longest word PostgreSQL keeps in an index.
const maxWordBytes = 2046

// Never is a condition that no text meets, whatever it holds.
const Never = "('" + otherMark + "' & !'" + otherMark + "')"

// Lexeme writes one word of a query, with suffix for what to match of it. A word too long for the index
// is in no text. PostgreSQL would leave it out of the query, which then finds texts without it.
func Lexeme(word, suffix string) string {
	if len(word) > maxWordBytes {
		return Never
	}
	return "'" + word + "'" + suffix
}

// maxPairs bounds the pairs asked for one run of signs without spaces.
const maxPairs = 64

// followedBy joins words that stand next to each other.
const followedBy = " <-> "

// Ask says how a typed word is looked for.
type Ask struct {
	// Weight is the part of a page to look in, such as "A" for its title, or empty for all.
	Weight string
	// Prefix also finds words that start with this one.
	Prefix bool
	// AsTyped finds the word with its accents as typed, and no other forms.
	AsTyped bool
	// Forms gives the other forms of a word, such as its plural. nil asks for none.
	Forms func(string) []string
	// more says that another word follows in a phrase, so a run of signs must end where it ends.
	more bool
}

// Term writes a word for to_tsquery against the words of search_vector (migration 0146). Letters,
// digits and marks are all that a word holds, so nothing typed can act as query syntax.
func Term(word string, ask Ask) string { return strings.Join(parts(word, ask), followedBy) }

// AllOf writes the words of a text for a match with all of them, in any spelling and any order. It is
// empty for a text without a word, and an empty query matches nothing.
func AllOf(text string) string {
	terms := Words(text, nil)
	for i, word := range terms {
		terms[i] = Term(word, Ask{})
	}
	return strings.Join(terms, " & ")
}

// Phrase writes words that stand next to each other, as typed.
func Phrase(words []string, weight string) string {
	var all []string
	for i, word := range words {
		all = append(all, parts(word, Ask{Weight: weight, AsTyped: true, more: i < len(words)-1})...)
	}
	return strings.Join(all, followedBy)
}

// parts are the words of the index that stand next to each other where the typed word stands.
func parts(word string, ask Ask) []string {
	var out []string
	runs := runsOf(Normal(word))
	for i, r := range runs {
		last := i == len(runs)-1
		if r.unspaced {
			out = append(out, pairsOf(r.text, ask, last && !ask.more)...)
			continue
		}
		each := ask
		each.Prefix = ask.Prefix && last
		if len(runs) > 1 {
			each.Forms = nil
		}
		out = append(out, spellings(r.text, each))
	}
	return out
}

// spellings writes a word as a choice between the ways to write it.
func spellings(word string, ask Ask) string {
	if ask.AsTyped {
		return quoted(word, ask.Weight, ask.Prefix)
	}
	forms := ask.Forms
	if forms == nil {
		forms = func(w string) []string { return []string{w} }
	}
	all := slices.Clone(forms(word))
	folded := forms(Fold(word))
	for _, form := range folded {
		if !slices.Contains(all, form) {
			all = append(all, form)
		}
	}
	for _, form := range folded {
		all = append(all, otherMark+form)
	}
	for i, form := range all {
		all[i] = quoted(form, ask.Weight, ask.Prefix)
	}
	return "(" + strings.Join(all, " | ") + ")"
}

// pairsOf writes a run of signs as the pairs the index holds: each sign with the next, and the last
// one alone. A run that may go on is asked for without its last sign alone, and a single sign as
// the start of a pair.
func pairsOf(text string, ask Ask, open bool) []string {
	signs := signsOf(text)
	if len(signs) > maxPairs {
		signs, open = signs[:maxPairs], true
	}
	if open && len(signs) == 1 {
		return []string{quoted(signs[0], ask.Weight, true)}
	}
	out := make([]string, 0, len(signs))
	for i := range signs[:len(signs)-1] {
		out = append(out, quoted(signs[i]+signs[i+1], ask.Weight, false))
	}
	if !open {
		out = append(out, quoted(signs[len(signs)-1], ask.Weight, false))
	}
	return out
}

// quoted writes one word of a query with what to match of it.
func quoted(word, weight string, prefix bool) string {
	switch {
	case prefix:
		return Lexeme(word, ":*"+weight)
	case weight != "":
		return Lexeme(word, ":"+weight)
	}
	return Lexeme(word, "")
}
