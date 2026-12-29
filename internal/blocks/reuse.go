// SPDX-License-Identifier: Apache-2.0

package blocks

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// factsReport makes one table of the facts of the pages that pass the filter. A
// fact of a page the reader may not see never counts, because the filter comes first.
func factsReport(ctx context.Context, r reader) (Answer, error) {
	pages, err := r.pages(ctx, r.fromSettings(maxRows))
	if err != nil {
		return Answer{}, err
	}
	values, columns, err := r.factValues(ctx, pages)
	if err != nil {
		return Answer{}, err
	}
	out := tableOfFacts(pages, values, columns)
	sortFacts(out, slices.Index(columns, r.text("sort_key")), r.on("descending"))
	return Answer{Rows: out, Columns: columns}, nil
}

// factValues reads the facts of these pages, per page and key. Without chosen columns,
// every key found becomes a column, in the order it first appears.
func (r reader) factValues(ctx context.Context, pages []Row) (map[uuid.UUID]map[string]string, []string, error) {
	ids := make([]uuid.UUID, len(pages))
	for i, p := range pages {
		ids[i] = p.ID
	}
	rows, err := r.s.pool.Query(ctx, `SELECT page_id, key, value FROM page_facts
		WHERE page_id = ANY($1) AND facts_id = $2 ORDER BY position`, ids, r.text("facts_id"))
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	columns := r.list("columns")
	wanted := len(columns) > 0
	values := map[uuid.UUID]map[string]string{}
	for rows.Next() {
		var id uuid.UUID
		var key, value string
		if err := rows.Scan(&id, &key, &value); err != nil {
			return nil, nil, err
		}
		if !wanted && !slices.Contains(columns, key) {
			columns = append(columns, key)
		}
		if values[id] == nil {
			values[id] = map[string]string{}
		}
		if old := values[id][key]; old != "" {
			value = old + ", " + value // two rows with one key: both show, in one cell
		}
		values[id][key] = value
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	return values, columns, nil
}

// tableOfFacts gives each page that has facts one cell per column.
func tableOfFacts(pages []Row, values map[uuid.UUID]map[string]string, columns []string) []Row {
	out := []Row{}
	for _, p := range pages {
		if values[p.ID] == nil {
			continue
		}
		p.Cells = make([]string, len(columns))
		for i, key := range columns {
			p.Cells[i] = values[p.ID][key]
		}
		out = append(out, p)
	}
	return out
}

// showInclude shows text from another page. The server walks includes, so no client
// can skip the check at a level, and a loop stops in one place (spec 012, D10).
func showInclude(ctx context.Context, r reader) (Answer, error) {
	include := document.Include{Page: r.target(), Name: r.text("name")}
	seen := map[uuid.UUID]bool{}
	if r.pageID != uuid.Nil {
		seen[r.pageID] = true
	}
	blocks, source, err := r.expand(ctx, include, seen, 1)
	if err != nil || source == nil {
		return Answer{}, err
	}
	d, err := r.s.perms.CheckPage(ctx, r.s.pool, r.userID, source.ID, permissions.PageEdit, uuid.Nil)
	if err != nil {
		return Answer{}, err
	}
	source.CanEdit = d.Allowed
	raw, err := document.Marshal(document.Node{Type: document.TypeDoc, Content: fillBlanks(blocks, r.blanks())})
	return Answer{Document: raw, Source: source}, err
}

// blanks reads name=value lines. A line without a name is left out.
func (r reader) blanks() map[string]string {
	out := map[string]string{}
	for _, line := range r.list("values") {
		if name, value, ok := strings.Cut(line, "="); ok && strings.TrimSpace(name) != "" {
			out[strings.TrimSpace(name)] = strings.TrimSpace(value)
		}
	}
	return out
}

// maxFilledText is how many bytes the texts with blanks of one block may hold once they are filled.
const maxFilledText = 1 << 20

// fillBlanks puts values into {{name}} blanks of text nodes. It runs after every check,
// and only touches text, so a value can never become markup or point anywhere.
func fillBlanks(nodes []document.Node, values map[string]string) []document.Node {
	if len(values) == 0 {
		return nodes
	}
	pairs := make([]string, 0, 2*len(values))
	for _, name := range slices.Sorted(maps.Keys(values)) {
		pairs = append(pairs, "{{"+name+"}}", values[name])
	}
	f := &filler{values: strings.NewReplacer(pairs...), left: maxFilledText}
	return f.fill(nodes)
}

// filler fills blanks in one pass over a text: what a value brings in is not read again, or
// values that name each other would double the text with every name.
type filler struct {
	values *strings.Replacer
	left   int
}

func (f *filler) fill(nodes []document.Node) []document.Node {
	out := make([]document.Node, len(nodes))
	for i, n := range nodes {
		if n.Type == document.TypeText {
			n.Text = f.text(n.Text)
		}
		n.Content = f.fill(n.Content)
		out[i] = n
	}
	return out
}

// text fills one text, or leaves its blanks as they are when it would grow past what is left.
func (f *filler) text(text string) string {
	if !strings.Contains(text, "{{") {
		return text
	}
	filled := &cappedText{left: f.left}
	if _, err := f.values.WriteString(filled, text); err != nil {
		return text
	}
	f.left = filled.left
	return filled.String()
}

var errTextTooLong = errors.New("the text grows past its limit")

// cappedText is a text that refuses to grow past a number of bytes.
type cappedText struct {
	strings.Builder
	left int
}

func (c *cappedText) WriteString(s string) (int, error) {
	if len(s) > c.left {
		return 0, errTextTooLong
	}
	c.left -= len(s)
	return c.Builder.WriteString(s)
}

func messageBlock(text string) []document.Node {
	return []document.Node{{Type: document.TypeParagraph, Content: []document.Node{{Type: document.TypeText, Text: text}}}}
}

// noDeeper says why the text of a page is not shown inside the pages around it, or nothing when it
// may be.
func noDeeper(page uuid.UUID, around map[uuid.UUID]bool, depth int) string {
	switch {
	case around[page]:
		return "This page shows itself here, so it stops."
	case depth > maxDepth:
		return "Text is shown at most five levels deep."
	}
	return ""
}

// expand returns the blocks of one include. No rights at a level means nothing at all
// from that level, not even a message.
func (r reader) expand(ctx context.Context, in document.Include, seen map[uuid.UUID]bool, depth int) ([]document.Node, *Row, error) {
	if why := noDeeper(in.Page, seen, depth); why != "" {
		return messageBlock(why), &Row{ID: in.Page}, nil
	}
	if !r.left.takePage() {
		words, err := r.left.leaveOut("More pages are shown here than one answer holds.")
		return words, &Row{ID: in.Page}, err
	}
	if ok, err := r.visible(ctx, in.Page); !ok {
		return nil, nil, err
	}
	blocks, source, err := r.textOf(ctx, in)
	if err != nil || source == nil {
		return nil, nil, err
	}
	inner := map[uuid.UUID]bool{in.Page: true}
	for id := range seen {
		inner[id] = true
	}
	out, err := r.expandAll(ctx, blocks, inner, depth)
	return out, source, err
}

// textOf reads the page of an include, or the part of it that has the name asked for. It gives no
// source when there is none, and a message when the text is more than the request may still read.
func (r reader) textOf(ctx context.Context, in document.Include) ([]document.Node, *Row, error) {
	var raw []byte
	source := &Row{ID: in.Page}
	// The database measures the text, so one that does not fit never gets here.
	err := r.s.pool.QueryRow(ctx, `SELECT CASE WHEN octet_length(v.document::text) <= $2::bigint THEN v.document END, p.title
		FROM pages p JOIN page_versions v ON v.page_id = p.id AND v.number = p.current_version WHERE p.id = $1`,
		in.Page, r.left.longestDocument()).Scan(&raw, &source.Title)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	if raw == nil {
		words, err := r.left.leaveOut("The pages shown here hold more text than one answer reads.")
		return words, source, err
	}
	r.left.takeDocument(len(raw))
	doc, err := document.Parse(raw)
	if err != nil {
		return nil, nil, err
	}
	if in.Name == "" {
		return doc.Content, source, nil
	}
	found, ok := document.Excerpt(doc, in.Name)
	if !ok {
		return nil, nil, nil
	}
	return found, source, nil
}

func (r reader) expandAll(ctx context.Context, nodes []document.Node, seen map[uuid.UUID]bool, depth int) ([]document.Node, error) {
	out := make([]document.Node, 0, len(nodes))
	for _, n := range nodes {
		if include, ok := document.IncludeOf(n); ok {
			blocks, _, err := r.expand(ctx, include, seen, depth+1)
			if err != nil {
				return nil, err
			}
			out = append(out, blocks...)
			continue
		}
		children, err := r.expandAll(ctx, n.Content, seen, depth)
		if err != nil {
			return nil, err
		}
		n.Content = children
		out = append(out, n)
	}
	return out, nil
}
