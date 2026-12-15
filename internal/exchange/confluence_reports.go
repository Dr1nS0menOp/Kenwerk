// SPDX-License-Identifier: Apache-2.0

package exchange

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/labels"
)

// The macros that list pages and tasks, and the two that have no list (spec 119, wave CI1c, D40 to
// D44). A list is never wider than the space it is in: a backup holds one space, and what
// Confluence listed from other spaces is not here to list. Every parameter that these converters
// cannot carry exactly makes the macro stay a note that names it, so a list never shows more than
// the macro asked for, and nothing is dropped without a trace (D10).

// documentStateLine stands where a document-state macro was: the state itself lives in the app
// that made it, not in the backup, and the band of a page under a workflow shows its own (D44).
const documentStateLine = "Document state: not carried over. A page under a workflow shows its state in the band above the page."

// onlyParameters says whether every parameter that holds something is one of these. A parameter
// that is not known may narrow or widen what a list shows, so a macro that has one stays a note.
// So does a macro with a parameter that was cut or names an element: what it reads as is less than
// it said, and no parameter that reads as empty may stand for one that was not given.
func (m macroCall) onlyParameters(known ...string) bool {
	if len(m.unreadable) > 0 {
		return false
	}
	for name, value := range m.params {
		if value != "" && !slices.Contains(known, name) {
			return false
		}
	}
	return true
}

// wordsOfList cuts a list written with commas or spaces into its words.
func wordsOfList(raw string) []string {
	return strings.FieldsFunc(raw, func(c rune) bool { return c == ',' || unicode.IsSpace(c) })
}

// isThisSpace says whether a word names the space the macro is in: the key the space of the
// backup had, or the words Confluence has for the space of the page.
func (r *storageReader) isThisSpace(word string) bool {
	if word == "@self" || strings.EqualFold(word, "currentSpace()") {
		return true
	}
	return r.links.spaceKey != "" && strings.EqualFold(word, r.links.spaceKey)
}

// namesOnlyThisSpace says whether a list of spaces holds nothing but this space. An empty list is
// the default of Confluence, every space, which is narrowed to this one (D40).
func (r *storageReader) namesOnlyThisSpace(raw string) bool {
	for _, word := range wordsOfList(raw) {
		if !r.isThisSpace(word) {
			return false
		}
	}
	return true
}

// cleanLabels makes labels of words the way a label of a page is made, or says that one is none.
func cleanLabels(words []string) ([]any, bool) {
	out := make([]any, 0, len(words))
	for _, word := range words {
		label, err := labels.Clean(word)
		if err != nil {
			return nil, false
		}
		out = append(out, label)
	}
	return out, len(out) > 0
}

// contentQuery is what a list of pages by label asks for.
type contentQuery struct {
	include, exclude []any
	// kind is the content_type setting of the block.
	kind string
}

// contentKinds are the kinds of content a list can be limited to, by the word Confluence uses.
var contentKinds = map[string]string{"page": "page", "blogpost": "post"}

// contentKindOf is the kind of content a type names. No type shows pages and posts, which is the
// closest to every type: files are not listed here.
func contentKindOf(raw string) (string, bool) {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if raw == "" {
		return "all", true
	}
	kind, ok := contentKinds[raw]
	return kind, ok
}

// labelQueryOf reads the labels of a list: words with a minus before them are left out, and the
// others are any of them. Labels that must all be there (a plus before them, or the operator AND
// with several) cannot be said here, where a filter lists the pages with any of its labels.
func labelQueryOf(raw, operator string) (include, exclude []any, ok bool) {
	plain, required, excluded := sortLabelWords(wordsOfList(raw))
	if len(required) > 0 && (len(required) > 1 || len(plain) > 0) || strings.EqualFold(operator, "and") && len(plain) > 1 {
		return nil, nil, false
	}
	include, ok = cleanLabels(append(plain, required...))
	if !ok {
		return nil, nil, false
	}
	if len(excluded) == 0 {
		return include, nil, true
	}
	exclude, ok = cleanLabels(excluded)
	return include, exclude, ok
}

// sortLabelWords sets apart the words with a plus before them, the words with a minus before
// them, and the plain ones.
func sortLabelWords(words []string) (plain, required, excluded []string) {
	for _, word := range words {
		switch word[0] {
		case '-':
			excluded = append(excluded, word[1:])
		case '+':
			required = append(required, word[1:])
		default:
			plain = append(plain, word)
		}
	}
	return plain, required, excluded
}

func (r *storageReader) queryOfParameters(m macroCall) (contentQuery, bool) {
	include, exclude, ok := labelQueryOf(m.params["labels"], m.params["operator"])
	if !ok || !r.namesOnlyThisSpace(m.params["spaces"]) {
		return contentQuery{}, false
	}
	kind, ok := contentKindOf(m.params["type"])
	return contentQuery{include: include, exclude: exclude, kind: kind}, ok
}

var (
	cqlClause  = regexp.MustCompile(`(?is)^(label|space|type)\s*(!=|=|not\s+in|in)\s*(.+)$`)
	cqlAnd     = regexp.MustCompile(`(?i)^\s+and\s+`)
	cqlOrderBy = regexp.MustCompile(`(?i)^\s+order\s+by\s`)
)

// splitCQL cuts a query at each AND outside quotes, and stops at ORDER BY, which only says how
// to sort. A run of spaces is looked at once, at its first space: the words that follow it are the
// same from each of its spaces, and looking at all of them takes the square of its length.
func splitCQL(query string) []string {
	var clauses []string
	start, skipTo, quote, afterSpace := 0, 0, rune(0), false
	for i, c := range query {
		isSpace := unicode.IsSpace(c)
		if i >= skipTo && quote == 0 && isSpace && !afterSpace {
			andLength, orderBy := cqlJoint(query[i:])
			if orderBy {
				return append(clauses, query[start:i])
			}
			if andLength > 0 {
				clauses = append(clauses, query[start:i])
				start, skipTo = i+andLength, i+andLength
			}
		}
		quote, afterSpace = quoteAfter(quote, c), isSpace
	}
	return append(clauses, query[start:])
}

// cqlJoint says what the spaces that start rest lead to: an AND, and how far it reaches, or the
// ORDER BY that ends the clauses.
func cqlJoint(rest string) (andLength int, orderBy bool) {
	if loc := cqlAnd.FindStringIndex(rest); loc != nil {
		return loc[1], false
	}
	return 0, cqlOrderBy.MatchString(rest)
}

// quoteAfter is the quote that is open after c, given the one that was open before it, or 0.
func quoteAfter(open, c rune) rune {
	switch {
	case open != 0 && c == open:
		return 0
	case open == 0 && (c == '"' || c == '\''):
		return c
	}
	return open
}

// hasOnlyQuerySpaces says whether a query holds no space but a blank, a tab, a line break or a
// form feed. The patterns that read it know these and no others, while a space of Unicode cuts
// words elsewhere: a query with another one would be read as other than it says.
func hasOnlyQuerySpaces(query string) bool {
	return !strings.ContainsFunc(query, func(c rune) bool { return unicode.IsSpace(c) && !strings.ContainsRune(" \t\n\r\f", c) })
}

// unquoteWord is a value of a query: a word, or words inside one pair of quotes. A quote that does
// not belong to a pair, or words without quotes that hold a space, are not a value.
func unquoteWord(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false
	}
	if first := raw[0]; first == '"' || first == '\'' {
		inner := raw[1:]
		if !strings.HasSuffix(inner, string(first)) {
			return "", false
		}
		inner = strings.TrimSuffix(inner, string(first))
		return inner, inner != "" && !strings.ContainsAny(inner, `"'`)
	}
	return raw, !strings.ContainsAny(raw, "\"' \t\r\n")
}

// cqlValues are the values of a clause: one, or a list inside brackets.
func cqlValues(raw string) ([]string, bool) {
	raw = strings.TrimSpace(raw)
	parts := []string{raw}
	if strings.HasPrefix(raw, "(") && strings.HasSuffix(raw, ")") {
		parts = strings.Split(raw[1:len(raw)-1], ",")
	}
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		word, ok := unquoteWord(part)
		if !ok {
			return nil, false
		}
		out = append(out, word)
	}
	return out, true
}

// cqlQuery collects the clauses of a query, in the order they are read.
type cqlQuery struct {
	contentQuery
	// groups are the clauses that name labels to have: more than one are all of them, which a
	// filter cannot say.
	groups int
}

func (q *cqlQuery) labelClause(op string, values []string) bool {
	found, ok := cleanLabels(values)
	if !ok {
		return false
	}
	switch op {
	case "=", "in":
		q.groups++
		q.include = found
	case "!=", "not in":
		q.exclude = append(q.exclude, found...)
	default:
		return false
	}
	return true
}

func (q *cqlQuery) typeClause(op string, values []string) bool {
	kind, ok := contentKindOf(values[0])
	if op != "=" || len(values) != 1 || q.kind != "all" || !ok {
		return false
	}
	q.kind = kind
	return true
}

func (r *storageReader) spaceClause(op string, values []string) bool {
	if op != "=" && op != "in" {
		return false
	}
	return !slices.ContainsFunc(values, func(word string) bool { return !r.isThisSpace(word) })
}

func (r *storageReader) clause(q *cqlQuery, text string) bool {
	match := cqlClause.FindStringSubmatch(strings.TrimSpace(text))
	if match == nil {
		return false
	}
	values, ok := cqlValues(match[3])
	if !ok {
		return false
	}
	op := strings.Join(strings.Fields(strings.ToLower(match[2])), " ")
	switch strings.ToLower(match[1]) {
	case "label":
		return q.labelClause(op, values)
	case "space":
		return r.spaceClause(op, values)
	}
	return q.typeClause(op, values)
}

// queryOfCQL reads a query made of clauses on label, space and type joined by AND. Any other
// field, operator or join, and labels that must all be there, mean a list that would show other
// pages than the macro showed, so it is not read.
func (r *storageReader) queryOfCQL(cql string) (contentQuery, bool) {
	if !hasOnlyQuerySpaces(cql) {
		return contentQuery{}, false
	}
	q := &cqlQuery{contentQuery: contentQuery{kind: "all"}}
	for _, text := range splitCQL(cql) {
		if !r.clause(q, text) {
			return contentQuery{}, false
		}
	}
	return q.contentQuery, q.groups == 1
}

func (r *storageReader) contentQueryOf(m macroCall) (contentQuery, bool) {
	cql := m.params["cql"]
	if cql == "" {
		return r.queryOfParameters(m)
	}
	if m.params["labels"] != "" || m.params["spaces"] != "" || m.params["type"] != "" {
		return contentQuery{}, false
	}
	return r.queryOfCQL(cql)
}

// exactDynamic is a block of the kind with these settings, only when the block keeps every item of
// every list in them as it stands. A block cuts a list at maxSettingItems items and each item at
// maxSettingBytes, without a word: the label a list was to leave out could be the one that is cut.
func (r *storageReader) exactDynamic(kind string, settings map[string]any) ([]document.Node, bool) {
	kept := document.CleanSettings(kind, settings)
	for key, value := range settings {
		list, isList := value.([]any)
		if isList && !slices.Equal(list, keptList(kept[key])) {
			return nil, false
		}
	}
	return r.dynamic(kind, settings)
}

func keptList(value any) []any {
	list, _ := value.([]any)
	return list
}

// listLook is how a list sorts and what it shows besides the titles.
func listLook(m macroCall, settings map[string]any) {
	if sort, ok := childSorts[strings.ToLower(m.params["sort"])]; ok {
		settings["sort"] = sort
		if strings.EqualFold(m.params["reverse"], "true") {
			settings["descending"] = true
		}
	}
	if most, err := strconv.Atoi(m.params["max"]); err == nil {
		settings["max"] = most
	}
	if title := m.params["title"]; title != "" {
		settings["heading"] = title
	}
	if strings.EqualFold(m.params["excerpt"], "true") {
		settings["preview"] = true
	}
}

// contentByLabelMacro is a list of the pages of this space with some labels (D40, D41).
func (r *storageReader) contentByLabelMacro(m macroCall) ([]document.Node, bool) {
	if !m.onlyParameters("labels", "operator", "spaces", "type", "sort", "reverse", "max", "title",
		"showlabels", "showspace", "excerpt", "cql") {
		return nil, false
	}
	query, ok := r.contentQueryOf(m)
	if !ok {
		return nil, false
	}
	settings := map[string]any{"labels": query.include, "this_space": true, "content_type": query.kind}
	if len(query.exclude) > 0 {
		settings["exclude_labels"] = query.exclude
	}
	listLook(m, settings)
	return r.exactDynamic("filter_list", settings)
}

// taskStep reads one part of a task report into its settings, and says false when it cannot be
// carried exactly.
type taskStep func(r *storageReader, m macroCall, settings map[string]any) bool

func taskStatus(_ *storageReader, m macroCall, settings map[string]any) bool {
	switch strings.ToLower(strings.TrimSpace(m.params["status"])) {
	case "", "incomplete":
	case "complete":
		settings["done"] = true
	default:
		return false
	}
	return true
}

// taskAssignee is the person who reads the report: the other people a macro can name are the
// accounts of the backup, which a filter here cannot tell from each other.
func taskAssignee(_ *storageReader, m macroCall, settings map[string]any) bool {
	switch strings.TrimSpace(m.params["assignee"]) {
	case "":
	case "@self":
		settings["mine"] = true
	default:
		return false
	}
	return true
}

func taskPlace(r *storageReader, m macroCall, _ map[string]any) bool {
	return r.namesOnlyThisSpace(m.params["spaceandpage"])
}

func taskLabels(_ *storageReader, m macroCall, settings map[string]any) bool {
	words := wordsOfList(m.params["labels"])
	if len(words) == 0 {
		return true
	}
	found, ok := cleanLabels(words)
	settings["labels"] = found
	return ok
}

// taskDateLayouts are the ways a date of the parameters is written.
var taskDateLayouts = []string{"02-01-2006", time.DateOnly}

func taskCreated(_ *storageReader, m macroCall, settings map[string]any) bool {
	raw := strings.TrimSpace(m.params["createddatefrom"])
	if raw == "" {
		return true
	}
	for _, layout := range taskDateLayouts {
		if day, err := time.Parse(layout, raw); err == nil {
			settings["created_after"] = day.Format(time.DateOnly)
			return true
		}
	}
	return false
}

func taskCount(_ *storageReader, m macroCall, settings map[string]any) bool {
	if most, err := strconv.Atoi(m.params["pagesize"]); err == nil {
		settings["max"] = most
	}
	return true
}

var taskSteps = []taskStep{taskStatus, taskAssignee, taskPlace, taskLabels, taskCreated, taskCount}

// tasksReportMacro is the report of tasks of this space: the open ones, or the done ones, of the
// reader or of everyone (D40, D42).
func (r *storageReader) tasksReportMacro(m macroCall) ([]document.Node, bool) {
	if !m.onlyParameters("status", "assignee", "labels", "spaceandpage", "createddatefrom", "pagesize", "columns", "sortby") {
		return nil, false
	}
	settings := map[string]any{"this_space": true}
	for _, step := range taskSteps {
		if !step(r, m, settings) {
			return nil, false
		}
	}
	return r.exactDynamic("task_report", settings)
}

// multiExcerptMacro is an excerpt of the app that names its excerpts in a parameter of its own (D43).
func (r *storageReader) multiExcerptMacro(m macroCall) ([]document.Node, bool) {
	params := make(map[string]string, len(m.params)+1)
	for key, value := range m.params {
		params[key] = value
	}
	params["name"] = firstOf(m.params["multiexcerptname"], m.params["name"])
	m.params = params
	return r.excerptMacro(m)
}

// documentStateMacro is one line that says where the state of the page is shown now (D44).
func (r *storageReader) documentStateMacro(_ macroCall) ([]document.Node, bool) {
	return []document.Node{paragraph(documentStateLine)}, true
}
