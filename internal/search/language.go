// SPDX-License-Identifier: Apache-2.0

package search

import (
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/kenwerk/kenwerk/internal/spelling"
)

const (
	maxTerms     = 20
	maxWildcards = 3
	titleWeight  = "A"
)

// maxQueryRunes is how much of a typed text a search reads, the same as the query of a rule may hold.
const maxQueryRunes = 1000

// read is the part of a typed text that a search reads.
func read(text string) string {
	if len(text) <= maxQueryRunes {
		return text
	}
	runes := []rune(text)
	return string(runes[:min(len(runes), maxQueryRunes)])
}

// held is TSQuery for a condition that says what is found, beside Wide: other_words counts places only
// up to 16,383, in signs, so in a long text it does not know which words stand next to each other
// where the words as written still do. It is a condition that nothing meets when the search leaves
// something out: a page may hold that in another spelling, which only Wide sees.
func (p Parsed) held() string {
	if p.Negated {
		return spelling.Never
	}
	return p.TSQuery
}

// Parsed is what a typed search means. Every term in TSQuery is letters and digits
// only, so nothing typed can act as query syntax (spec 011, D18).
type Parsed struct {
	// TSQuery asks for the words as they were typed. It ranks a page and never decides alone.
	TSQuery string
	// Wide is TSQuery with every spelling of the words outside quotes: with or without accents,
	// and inside text that puts no spaces between words (package spelling). It says what is found.
	Wide string
	// Accented says that a typed word has an accent, so it is spelled otherwise in a text without.
	Accented bool
	// Negated says that the search leaves something out with NOT.
	Negated bool
	// marks are the words to mark in an excerpt.
	marks []spelling.Sought
	// Patterns check wildcards inside a word against the text. There is no index
	// for these, so a search has at most three.
	Patterns []string
	Labels   []string
	Spaces   []string
	Authors  []string
	// Templates are the names typed after template:, which finds pages by the template they
	// were made from (spec 074, TPL-703). Only a search that knows the filter reads them.
	Templates []string
	// AnyTerm holds each typed word as an alternative, to look for names of people
	// mentioned. Empty for a search with no words.
	AnyTerm string
	// Plain is typed words without any of the language, so the text can also be a title.
	Plain bool
}

type tokenKind int

const (
	tokenWord tokenKind = iota
	tokenPhrase
	tokenField
	tokenAnd
	tokenOr
	tokenNot
	tokenOpen
	tokenClose
)

type token struct {
	kind  tokenKind
	text  string
	field string
	// quoted says the value of a field was typed in quotes.
	quoted bool
	// at is where the token starts in the typed text, counted in characters from 0, so a strict
	// reading can say where it went wrong.
	at int
}

var fieldPattern = regexp.MustCompile(`^(title|label|space|author|template):(.*)$`)

// words splits text at everything that is not a letter, a digit or a mark on one.
func words(text string) []string { return spelling.Words(text, nil) }

func isWildcard(r rune) bool { return r == '*' || r == '?' }

func readQuoted(runes []rune, from int) (string, int, bool) {
	for i := from; i < len(runes); i++ {
		if runes[i] == '"' {
			return string(runes[from:i]), i + 1, true
		}
	}
	return "", from, false
}

func readBare(runes []rune, from int) (string, int) {
	i := from
	for i < len(runes) && !unicode.IsSpace(runes[i]) && runes[i] != '(' && runes[i] != ')' && runes[i] != '"' {
		i++
	}
	return string(runes[from:i]), i
}

func wordToken(text string) token {
	switch text {
	case "AND":
		return token{kind: tokenAnd}
	case "OR":
		return token{kind: tokenOr}
	case "NOT":
		return token{kind: tokenNot}
	}
	return token{kind: tokenWord, text: text}
}

func tokenize(input string) []token {
	out, _ := scan(input)
	return out
}

// scan splits typed text into tokens. A quote that is never closed is left out of the tokens,
// as the box reads it; unclosed says where it was, counted from 1, or 0 when there was none.
func scan(input string) (out []token, unclosed int) {
	runes := []rune(input)
	for i := 0; i < len(runes); {
		r := runes[i]
		start := i
		switch {
		case unicode.IsSpace(r):
			i++
		case r == '(':
			out = append(out, token{kind: tokenOpen, at: start})
			i++
		case r == ')':
			out = append(out, token{kind: tokenClose, at: start})
			i++
		case r == '"':
			text, next, closed := readQuoted(runes, i+1)
			if !closed {
				if unclosed == 0 {
					unclosed = start + 1
				}
				i++
				continue
			}
			out = append(out, token{kind: tokenPhrase, text: text, at: start})
			i = next
		default:
			var word token
			word, i = scanBare(runes, i)
			out = append(out, word)
		}
	}
	return out, unclosed
}

// scanBare reads a word, or a field with its value, that starts at i, and says where it ends.
func scanBare(runes []rune, i int) (token, int) {
	text, next := readBare(runes, i)
	m := fieldPattern.FindStringSubmatch(text)
	if m == nil {
		word := wordToken(text)
		word.at = i
		return word, next
	}
	value, quoted := m[2], false
	if value == "" && next < len(runes) && runes[next] == '"' {
		if quotedText, after, closed := readQuoted(runes, next+1); closed {
			value, next, quoted = quotedText, after, true
		}
	}
	return token{kind: tokenField, field: m[1], text: value, quoted: quoted, at: i}, next
}

type parser struct {
	tokens []token
	at     int
	terms  int
	weight string
	out    *Parsed
	failed bool
	// wide writes every spelling of a word, for Parsed.Wide, instead of the word as typed.
	wide bool
	// anyTerms are the words seen, for Parsed.AnyTerm.
	anyTerms []string
	// The rest serves the strict reading (ParseStrict): the first thing it refuses, where the
	// token being read starts (from 1), the places of the fields that become filters, and the
	// filters seen. The box ignores all of it.
	err     *SyntaxError
	cur     int
	end     int
	filters []int
	seen    map[string]bool
}

// useFilter records a field that becomes a filter of the whole search. A filter is a plain
// condition on the page, so it cannot be one of several, nor be denied, and each is typed once:
// the box takes two of the same as a choice between them.
func (p *parser) useFilter(t token) {
	p.filters = append(p.filters, t.at+1)
	if p.seen == nil {
		p.seen = map[string]bool{}
	}
	if p.seen[t.field] {
		p.note(ReasonFilterTwice, t.at+1)
	}
	p.seen[t.field] = true
}

// note records the first thing a strict reading refuses. The box goes on without it.
func (p *parser) note(reason string, at int) {
	if p.err == nil {
		p.err = &SyntaxError{Reason: reason, At: at}
	}
}

// fail records that the text cannot be read as a query, which the box answers with plain words.
func (p *parser) fail(reason string, at int) {
	p.failed = true
	p.note(reason, at)
}

func (p *parser) next() (token, bool) {
	if p.at >= len(p.tokens) {
		return token{}, false
	}
	return p.tokens[p.at], true
}

// term writes one word with its common forms. A word past the limit is left out.
func (p *parser) term(word string) string {
	if !p.count(word, spelling.Ask{Weight: p.weight, Forms: forms}) {
		return ""
	}
	if p.wide {
		return spelling.Term(word, spelling.Ask{Weight: p.weight, Forms: forms})
	}
	return formsTerm(word, weightSuffix("", p.weight))
}

// exactTerm writes one word as typed: quotes ask for these words and no other forms.
func (p *parser) exactTerm(word string) string {
	return spelling.Lexeme(spelling.Normal(word), weightSuffix("", p.weight))
}

// count keeps to the limit on words, and remembers what to mark in an excerpt and to look for in
// names.
func (p *parser) count(word string, ask spelling.Ask) bool {
	if p.terms >= maxTerms {
		p.note(ReasonTooManyWords, p.cur)
		return false
	}
	p.terms++
	p.anyTerms = append(p.anyTerms, spelling.Term(word, spelling.Ask{Prefix: ask.Prefix, AsTyped: ask.AsTyped}))
	p.out.marks = append(p.out.marks, spelling.Sought{Word: word, Ask: ask})
	return true
}

func weightSuffix(prefix, weight string) string {
	if prefix == "" && weight == "" {
		return ""
	}
	return ":" + prefix + weight
}

// wildcard turns pl*n into the prefix pl, with a check on the text for the rest.
func (p *parser) wildcard(word string) string {
	head := strings.IndexAny(word, "*?")
	stem, ask := word[:head], spelling.Ask{Weight: p.weight, Prefix: true}
	if !p.count(stem, ask) {
		return ""
	}
	onlyEnd := head == len(word)-1 && word[head] == '*'
	if !onlyEnd && len(p.out.Patterns) >= maxWildcards {
		p.note(ReasonTooManyWildcards, p.cur)
	}
	if !onlyEnd && len(p.out.Patterns) < maxWildcards {
		p.out.Patterns = append(p.out.Patterns, wildcardPattern(word))
	}
	if p.wide {
		return spelling.Term(stem, ask)
	}
	return spelling.Lexeme(spelling.Normal(stem), weightSuffix("*", p.weight))
}

// wildcardPattern is a regular expression built only from letters with their accents, digits and
// what the two wildcards stand for. A word of a script without spaces may stand inside a sentence,
// so only other words must start and end where the typed one does. Of a long word only the start is
// checked: each letter costs the database a set of all its accents.
func wildcardPattern(typed string) string {
	var b strings.Builder
	word, whole := spelling.StartOf(typed)
	letters := 0
	for i, r := range word {
		if !isWildcard(r) {
			continue
		}
		b.WriteString(spelling.Pattern(word[letters:i]))
		b.WriteString(`\w`)
		if r == '*' {
			b.WriteString(`*`)
		}
		letters = i + 1
	}
	b.WriteString(spelling.Pattern(word[letters:]))
	switch {
	case spelling.HasUnspaced(word):
		return b.String()
	case !whole:
		return `\m` + b.String()
	}
	return `\m` + b.String() + `\M`
}

func join(parts []string, operator string) string {
	kept := parts[:0:0]
	for _, part := range parts {
		if part != "" {
			kept = append(kept, part)
		}
	}
	return strings.Join(kept, operator)
}

// wordPiece renders typed text that may hold signs and wildcards. Signs split it
// into plain words, so `foo:bar` means foo and bar.
func (p *parser) wordPiece(text string) string {
	var parts []string
	pieces := spelling.Words(text, isWildcard)
	if len(pieces) == 0 {
		p.note(ReasonWordWithoutLetters, p.cur)
	}
	for _, piece := range pieces {
		trimmed := strings.TrimLeft(piece, "*?")
		if trimmed != piece {
			p.note(ReasonLeadingWildcard, p.cur)
		}
		switch {
		case trimmed == "":
		case strings.ContainsAny(trimmed, "*?"):
			parts = append(parts, p.wildcard(trimmed))
		default:
			parts = append(parts, p.term(trimmed))
		}
	}
	return join(parts, " & ")
}

// phrase writes the words of quoted text. A wildcard has no meaning there, and a phrase with no
// word in it asks for nothing, so the strict reading refuses both.
func (p *parser) phrase(text string) string {
	var parts []string
	if strings.ContainsAny(text, "*?") {
		p.note(ReasonWildcardInQuotes, p.cur)
	}
	typed := words(text)
	if len(typed) == 0 {
		p.note(ReasonWordWithoutLetters, p.cur)
	}
	taken := typed[:0:0]
	for _, word := range typed {
		if p.count(word, spelling.Ask{Weight: p.weight, AsTyped: true}) {
			taken = append(taken, word)
			parts = append(parts, p.exactTerm(word))
		}
	}
	if p.wide {
		return spelling.Phrase(taken, p.weight)
	}
	return join(parts, " <-> ")
}

func (p *parser) field(t token) string {
	value := strings.TrimSpace(t.text)
	if value == "" {
		p.note(ReasonEmptyField, p.cur)
		return ""
	}
	if t.field != "title" {
		p.useFilter(t)
	}
	switch t.field {
	case "label":
		p.out.Labels = append(p.out.Labels, strings.ToLower(value))
	case "space":
		p.out.Spaces = append(p.out.Spaces, strings.ToLower(value))
	case "author":
		p.out.Authors = append(p.out.Authors, value)
	case "template":
		p.out.Templates = append(p.out.Templates, value)
	case "title":
		before := p.weight
		p.weight = titleWeight
		defer func() { p.weight = before }()
		return p.phrase(value)
	}
	return ""
}

// group reads what follows an opening bracket, up to and including the closing one.
func (p *parser) group(open token) string {
	if next, ok := p.next(); ok && next.kind == tokenClose {
		p.fail(ReasonEmptyGroup, open.at+1)
		return ""
	}
	filters := len(p.filters)
	inner := p.or()
	closing, ok := p.next()
	if !ok || closing.kind != tokenClose {
		p.fail(ReasonUnclosedBracket, open.at+1)
		return ""
	}
	p.at++
	if inner == "" {
		if len(p.filters) == filters {
			p.note(ReasonEmptyGroup, open.at+1)
		}
		return ""
	}
	return "(" + inner + ")"
}

func (p *parser) primary() string {
	t, ok := p.next()
	if !ok {
		p.fail(ReasonMissingTerm, p.end)
		return ""
	}
	p.at++
	p.cur = t.at + 1
	switch t.kind {
	case tokenOpen:
		return p.group(t)
	case tokenPhrase:
		return p.phrase(t.text)
	case tokenField:
		return p.field(t)
	case tokenWord:
		if unknownField.MatchString(t.text) {
			p.note(ReasonUnknownField, p.cur)
		}
		return p.wordPiece(t.text)
	case tokenClose:
		p.fail(ReasonUnexpectedBracket, t.at+1)
		return ""
	}
	p.fail(ReasonMissingTerm, t.at+1)
	return ""
}

func (p *parser) negated() string {
	t, ok := p.next()
	if !ok || t.kind != tokenNot {
		return p.primary()
	}
	p.at++
	p.out.Negated = true
	filters := len(p.filters)
	inner := p.negated()
	if len(p.filters) > filters {
		p.note(ReasonFilterNegated, p.filters[filters])
	}
	if inner == "" {
		return ""
	}
	return "!(" + inner + ")"
}

func (p *parser) and() string {
	parts := []string{p.negated()}
	for !p.failed {
		t, ok := p.next()
		if !ok || t.kind == tokenOr || t.kind == tokenClose {
			break
		}
		if t.kind == tokenAnd {
			p.at++
		}
		parts = append(parts, p.negated())
	}
	return join(parts, " & ")
}

func (p *parser) or() string {
	filters := len(p.filters)
	parts := []string{p.and()}
	for !p.failed {
		t, ok := p.next()
		if !ok || t.kind != tokenOr {
			break
		}
		p.at++
		parts = append(parts, p.and())
	}
	if len(parts) > 1 && len(p.filters) > filters {
		p.note(ReasonFilterInChoice, p.filters[filters])
	}
	return join(parts, " | ")
}

// isPlainWords: a search without any of the language keeps the rule that the
// last word is also a prefix (ORG-012).
func isPlainWords(tokens []token, input string) bool {
	if strings.ContainsAny(input, "*?") {
		return false
	}
	for _, t := range tokens {
		if t.kind != tokenWord {
			return false
		}
	}
	return true
}

// plainWords are the words of text typed without any of the language, as many as a search takes.
func plainWords(input string) []string {
	fields := words(input)
	return fields[:min(len(fields), maxTerms)]
}

// templateAsWords gives template: back the meaning it had before it was a filter, for a
// search without guided templates: the words it was typed as, so nothing changes there.
func templateAsWords(tokens []token) []token {
	out := make([]token, 0, len(tokens))
	for _, t := range tokens {
		switch {
		case t.kind != tokenField || t.field != "template":
			out = append(out, t)
		case t.quoted:
			out = append(out, wordToken(t.field+":"), token{kind: tokenPhrase, text: t.text})
		default:
			out = append(out, wordToken(t.field+":"+t.text))
		}
	}
	return out
}

// TemplateNames lists the names typed after template:, for the caller to turn into the
// templates the reader may see before searching (spec 074, TPL-703).
func TemplateNames(input string) []string {
	var out []string
	for _, t := range tokenize(input) {
		if value := strings.TrimSpace(t.text); t.kind == tokenField && t.field == "template" && value != "" {
			out = append(out, value)
		}
	}
	return out
}

// Prefixes reads typed text as plain words, for what has no search language of its own: every
// spelling of them, which says what is found, and the words as typed, which come first.
func Prefixes(input string) (wide, asTyped string) {
	parsed := parsedPlain(input, "")
	return parsed.Wide, parsed.TSQuery
}

// plainAsks says how each of count plain words is looked for: the last one also as a prefix.
func plainAsks(count int, weight string) []spelling.Ask {
	asks := make([]spelling.Ask, count)
	for i := range asks {
		asks[i] = spelling.Ask{Weight: weight, Forms: forms, Prefix: i == count-1}
	}
	return asks
}

// plainTerms writes typed words as they were typed, with the last one also as a prefix.
func plainTerms(fields []string, weight string) []string {
	terms := make([]string, len(fields))
	for i, f := range fields {
		terms[i] = formsTerm(f, weightSuffix("", weight))
	}
	last := len(fields) - 1
	terms[last] = formsTerm(fields[last], weightSuffix("*", weight))
	return terms
}

func parsedPlain(input, weight string) Parsed {
	fields := plainWords(input)
	if len(fields) == 0 {
		return Parsed{Plain: true}
	}
	out := Parsed{TSQuery: strings.Join(plainTerms(fields, weight), " & "), Plain: true}
	wide, names := make([]string, len(fields)), make([]string, len(fields))
	for i, ask := range plainAsks(len(fields), weight) {
		wide[i] = spelling.Term(fields[i], ask)
		out.marks = append(out.marks, spelling.Sought{Word: fields[i], Ask: ask})
		ask.Weight = ""
		names[i] = spelling.Term(fields[i], ask)
	}
	out.Wide, out.AnyTerm = strings.Join(wide, " & "), strings.Join(names, " | ")
	out.Accented = hasAccents(out.marks)
	return out
}

// hasAccents says whether a sought word is spelled otherwise without its accents.
func hasAccents(sought []spelling.Sought) bool {
	return slices.ContainsFunc(sought, func(s spelling.Sought) bool { return spelling.Fold(s.Word) != spelling.Normal(s.Word) })
}

// Parse reads the search language. It never fails: what cannot be understood falls
// back to plain words (ORG-032).
func Parse(input string, titlesOnly bool) Parsed {
	return parse(input, titlesOnly, false)
}

// parse is Parse, with template: as a filter when templates says so.
func parse(input string, titlesOnly, templates bool) Parsed {
	weight := ""
	if titlesOnly {
		weight = titleWeight
	}
	input = read(input)
	tokens := tokenize(input)
	if !templates {
		tokens = templateAsWords(tokens)
	}
	if isPlainWords(tokens, input) {
		return parsedPlain(input, weight)
	}
	out := Parsed{}
	p := &parser{tokens: tokens, weight: weight, out: &out}
	query := p.or()
	if p.failed || p.at < len(tokens) {
		return parsedPlain(input, weight)
	}
	out.TSQuery = query
	out.AnyTerm = strings.Join(p.anyTerms, " | ")
	out.Accented = hasAccents(out.marks)
	// The same tokens once more, for every spelling: what the filters are is known already.
	out.Wide = (&parser{tokens: tokens, weight: weight, out: &Parsed{}, wide: true}).or()
	return out
}
