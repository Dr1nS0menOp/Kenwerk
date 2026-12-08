// SPDX-License-Identifier: Apache-2.0

package search

import (
	"fmt"
	"regexp"
	"unicode/utf8"
)

// The reasons a strict reading refuses a query (spec 121, PLT-069). Each is a code a screen can
// translate; none of them is something the box refuses, because the box falls back to plain
// words (ORG-032).
const (
	// ReasonEmpty: nothing to search for.
	ReasonEmpty = "empty"
	// ReasonUnclosedQuote: a quotation mark that is never closed.
	ReasonUnclosedQuote = "unclosed_quote"
	// ReasonUnclosedBracket: an opening bracket without its closing one.
	ReasonUnclosedBracket = "unclosed_bracket"
	// ReasonUnexpectedBracket: a closing bracket that closes nothing.
	ReasonUnexpectedBracket = "unexpected_bracket"
	// ReasonEmptyGroup: brackets with nothing in them.
	ReasonEmptyGroup = "empty_group"
	// ReasonMissingTerm: AND, OR or NOT with nothing to work on, or two operators in a row.
	ReasonMissingTerm = "missing_term"
	// ReasonEmptyField: a field such as label: with no value.
	ReasonEmptyField = "empty_field"
	// ReasonUnknownField: a word that looks like a field, such as lable:archive, but is none;
	// the box would search for its two words.
	ReasonUnknownField = "unknown_field"
	// ReasonFieldNotAllowed: template: filters pages by their template, which a rule's query
	// does not offer.
	ReasonFieldNotAllowed = "field_not_allowed"
	// ReasonFilterInChoice: label:, space: or author: next to an OR. They are conditions on the
	// whole search, so the box would read the OR as an AND.
	ReasonFilterInChoice = "filter_in_choice"
	// ReasonFilterNegated: NOT in front of label:, space: or author:, which the box would read
	// without the NOT.
	ReasonFilterNegated = "filter_negated"
	// ReasonFilterTwice: the same field twice, which the box reads as a choice between them.
	ReasonFilterTwice = "filter_twice"
	// ReasonLeadingWildcard: a wildcard at the start of a word, which the box drops.
	ReasonLeadingWildcard = "leading_wildcard"
	// ReasonWordWithoutLetters: a word or a phrase with no letter or digit in it, such as !!! or
	// "", which the box drops.
	ReasonWordWithoutLetters = "word_without_letters"
	// ReasonWildcardInQuotes: a * or ? inside quotes, or in a title: field, which the box reads as
	// the sign it is and not as a wildcard.
	ReasonWildcardInQuotes = "wildcard_in_quotes"
	// ReasonTooManyWords: more words than a search takes; the box leaves the rest out.
	ReasonTooManyWords = "too_many_words"
	// ReasonTooManyWildcards: more wildcards inside a word than a search checks.
	ReasonTooManyWildcards = "too_many_wildcards"
)

// unknownField is a bare word of letters, a colon and more, which people type for a field:
// lable:archive, or Label:archive in capitals, which the box does not know either.
var unknownField = regexp.MustCompile(`^[A-Za-z]+:[^:\s]`)

// SyntaxError says why a query cannot be understood, and where.
type SyntaxError struct {
	// Reason is one of the Reason codes.
	Reason string
	// At is the character where it went wrong, counted from 1; the end of the text for a query
	// that stops too soon.
	At int
}

func (e *SyntaxError) Error() string {
	return fmt.Sprintf("the query is not understood at character %d: %s", e.At, e.Reason)
}

// ParseStrict reads the search language as the box does, but refuses what the box would
// quietly change: it never falls back to plain words, and it never drops a word, a quote, a
// wildcard or a field that the typed text asked for. A query it accepts means to the box exactly
// what it says, which is what a rule needs, since nobody is looking at its results.
func ParseStrict(input string) (Parsed, error) {
	if e := strictCheck(input); e != nil {
		return Parsed{}, e
	}
	return parse(input, false, false), nil
}

// strictCheck runs the parser of the box on the typed text and reports the first thing it
// would have changed or left out.
func strictCheck(input string) *SyntaxError {
	tokens, unclosed := scan(input)
	if unclosed > 0 {
		return &SyntaxError{Reason: ReasonUnclosedQuote, At: unclosed}
	}
	if e := forbiddenField(tokens); e != nil {
		return e
	}
	if len(tokens) == 0 {
		return &SyntaxError{Reason: ReasonEmpty, At: 1}
	}
	out := Parsed{}
	p := &parser{tokens: tokens, out: &out, end: utf8.RuneCountInString(input) + 1}
	query := p.or()
	if p.at < len(tokens) && p.err == nil {
		p.fail(ReasonUnexpectedBracket, tokens[p.at].at+1)
	}
	if p.err != nil {
		return p.err
	}
	if query == "" && len(out.Labels)+len(out.Spaces)+len(out.Authors) == 0 {
		return &SyntaxError{Reason: ReasonEmpty, At: 1}
	}
	return nil
}

// forbiddenField reports the first field a rule may not use: template: names a set of templates
// the person searching may see, which a rule has no way to say.
func forbiddenField(tokens []token) *SyntaxError {
	for _, t := range tokens {
		if t.kind == tokenField && t.field == "template" {
			return &SyntaxError{Reason: ReasonFieldNotAllowed, At: t.at + 1}
		}
	}
	return nil
}
