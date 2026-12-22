// SPDX-License-Identifier: Apache-2.0

package example

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/features"
)

// testReferences gives every person, file and page of the plan an id, as making the space would.
func testReferences(t *testing.T, p plan) references {
	t.Helper()
	people := map[string]uuid.UUID{}
	for _, person := range p.People {
		people[person.Handle] = uuid.New()
	}
	refs := newReferences(uuid.New(), people, time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC))
	for _, name := range p.assets() {
		refs.files[name] = uuid.New()
	}
	p.walk(func(page planPage, _ *planPage) { refs.pages[page.Slug] = uuid.New() })
	return refs
}

func documents(t *testing.T) map[string]document.Node {
	t.Helper()
	plan, err := loadPlan()
	if err != nil {
		t.Fatal(err)
	}
	refs := testReferences(t, plan)
	out := map[string]document.Node{}
	for _, file := range plan.documents() {
		raw, err := content.ReadFile("content/" + file)
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		filled, err := refs.fill(raw)
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		doc, err := document.Normalize(filled)
		if err != nil {
			t.Fatalf("%s does not pass the gate: %v", file, err)
		}
		out[file] = doc
	}
	return out
}

func TestEveryDocumentPassesTheGate(t *testing.T) {
	if len(documents(t)) < 10 {
		t.Fatal("the example should have ten documents at least")
	}
}

// "Everything that is possible" would go stale without anyone noticing. When this
// fails, the format gained something: show it in internal/example/content.
func TestTheExampleShowsEverythingTheFormatCanHold(t *testing.T) {
	s := shownIn(documents(t))
	// Nobody writes the unknown block: it is what a block of a newer release turns into.
	// A value of a template makes its template a guided one (spec 074), which a new
	// installation does not offer while that experimental part is off, so the example's
	// template stays plain. A section a condition shows makes it guided as well.
	// A board is the whole text of a whiteboard, never a block of a page, and the example holds
	// no whiteboard while the part has no screen (spec 128).
	notWritten := map[string]bool{document.TypeUnknownBlock: true, document.TypeTemplateValue: true, document.TypeConditional: true,
		document.TypeBoard: true}
	missing := []string{}
	for _, name := range document.NodeTypes() {
		if !s.nodes[name] && !notWritten[name] {
			missing = append(missing, "node "+name)
		}
	}
	missing = append(missing, absent("mark", document.MarkTypes(), s.marks)...)
	missing = append(missing, absent("panel", document.PanelKinds(), s.panels)...)
	missing = append(missing, absent("text colour", document.TextColors(), s.colours)...)
	missing = append(missing, absent("highlight", document.MarkColors(), s.highlights)...)
	if len(missing) > 0 {
		t.Fatalf("the example does not show: %s. Add it to internal/example/content.", strings.Join(missing, ", "))
	}
}

// shown is what the documents of the example hold, by kind.
type shown struct{ nodes, marks, panels, colours, highlights map[string]bool }

func shownIn(docs map[string]document.Node) shown {
	s := shown{nodes: map[string]bool{}, marks: map[string]bool{}, panels: map[string]bool{},
		colours: map[string]bool{}, highlights: map[string]bool{}}
	for _, doc := range docs {
		document.Walk(doc, s.add)
	}
	return s
}

func (s shown) add(n document.Node) {
	s.nodes[n.Type] = true
	if n.Type == document.TypePanel {
		kind, _ := n.Attrs["kind"].(string)
		s.panels[kind] = true
	}
	for _, m := range n.Marks {
		s.marks[m.Type] = true
		color, _ := m.Attrs["color"].(string)
		if m.Type == document.MarkTextColor {
			s.colours[color] = true
		}
		if m.Type == document.MarkHighlight {
			s.highlights[color] = true
		}
	}
}

// absent lists the names the example does not show, each after the kind it is.
func absent(kind string, names []string, have map[string]bool) []string {
	var out []string
	for _, name := range names {
		if !have[name] {
			out = append(out, kind+" "+name)
		}
	}
	return out
}

func TestTheExampleShowsAStretchedTableAndAnUncommonLanguage(t *testing.T) {
	stretched, rust := false, false
	for _, doc := range documents(t) {
		document.Walk(doc, func(n document.Node) {
			stretched = stretched || (n.Type == document.TypeTable && n.Attrs["stretch"] != nil)
			rust = rust || (n.Type == document.TypeCodeBlock && n.Attrs["language"] == "rust")
		})
	}
	if !stretched || !rust {
		t.Fatalf("stretched table %v, rust %v", stretched, rust)
	}
}

func TestEveryQuoteOfACommentIsInItsPage(t *testing.T) {
	plan, err := loadPlan()
	if err != nil {
		t.Fatal(err)
	}
	docs := documents(t)
	quotes := 0
	plan.walk(func(p planPage, _ *planPage) {
		for _, comment := range p.Comments {
			if comment.Quote == "" {
				continue
			}
			quotes++
			if !document.HoldsQuote(docs[p.Document], comment.Quote) {
				t.Errorf("%s does not hold %q", p.Document, comment.Quote)
			}
		}
	})
	if quotes == 0 {
		t.Fatal("the example should show a comment on words")
	}
}

func TestAPlaceholderWithoutATargetIsRefused(t *testing.T) {
	refs := newReferences(uuid.New(), nil, time.Now())
	if _, err := refs.fill([]byte(`{"href":"/pages/@page:nowhere"}`)); err == nil {
		t.Fatal("an unknown page must not pass silently")
	}
	if _, err := refs.fill([]byte(`{"attachment_id":"@file:missing.png"}`)); err == nil {
		t.Fatal("an unknown file must not pass silently")
	}
	if _, err := refs.fill([]byte(`{"id":"@person:nobody"}`)); err == nil {
		t.Fatal("an unknown person must not pass silently")
	}
}

func TestADateIsCountedFromTheDayOfTheInstallation(t *testing.T) {
	refs := newReferences(uuid.New(), nil, time.Date(2026, 11, 28, 15, 0, 0, 0, time.UTC))
	out, err := refs.fill([]byte(`["@date:+7","@date:-1","@date:0"]`))
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != `["2026-12-05","2026-11-27","2026-11-28"]` {
		t.Fatalf("dates: %s", out)
	}
}

func TestEveryPersonOfThePlanIsKnownAndInvented(t *testing.T) {
	plan, err := loadPlan()
	if err != nil {
		t.Fatal(err)
	}
	refs := testReferences(t, plan)
	if len(plan.People) < 3 {
		t.Fatal("the example needs several people to show working together")
	}
	check := func(where, handle string) {
		if _, err := refs.person(handle); err != nil {
			t.Errorf("%s: %v", where, err)
		}
	}
	plan.walk(func(p planPage, _ *planPage) {
		check(p.Slug, p.By)
		for _, v := range p.History {
			check(p.Slug, v.By)
		}
		for _, h := range append(append([]string{}, p.Watchers...), p.ViewOnly...) {
			check(p.Slug, h)
		}
		for _, c := range p.Comments {
			check(p.Slug, c.By)
		}
	})
	for _, post := range plan.Posts {
		check(post.Title, post.By)
	}
}

// The tour shows each optional and experimental part, or says why not (spec 104). When this
// fails, a part was added: show it in internal/example/content, or list it under left_out with
// a reason.
func TestTheExampleShowsOrExplainsEveryFeature(t *testing.T) {
	plan, err := loadPlan()
	if err != nil {
		t.Fatal(err)
	}
	slugs := map[string]bool{}
	plan.walk(func(p planPage, _ *planPage) { slugs[p.Slug] = true })
	for _, part := range append(append([]string{}, features.All...), features.ExperimentalParts...) {
		if problem := plan.coverage(part, slugs); problem != "" {
			t.Error(problem)
		}
	}
}

// coverage says what is wrong with how the plan shows a part, or nothing.
func (p plan) coverage(part string, slugs map[string]bool) string {
	where, shown := p.Shows[part]
	reason := strings.TrimSpace(p.LeftOut[part])
	switch {
	case shown && reason != "":
		return part + " is both shown and left out"
	case !shown && reason == "":
		return "the example neither shows " + part + " nor says why it is left out"
	case shown:
		return p.shownOn(part, where, slugs)
	}
	return ""
}

// shownOn says what is wrong with the place that shows a part, or nothing.
func (p plan) shownOn(part, where string, slugs map[string]bool) string {
	if where == "posts" && len(p.Posts) == 0 {
		return part + " is shown by the posts, and there are none"
	}
	if where != "posts" && !slugs[where] {
		return part + " is shown on " + where + ", which is no page of the example"
	}
	return ""
}

// work counts what the plan shows of people working together.
type work struct {
	authors, reactors                          map[string]bool
	history, replies, watchers, viewOnly, uses int
}

func (w *work) add(p planPage) {
	w.authors[p.By] = true
	w.history = max(w.history, len(p.History))
	w.watchers += len(p.Watchers)
	w.viewOnly += len(p.ViewOnly)
	for _, c := range p.Comments {
		w.replies += len(c.Replies)
	}
	for _, r := range p.Reactions {
		for _, by := range r.By {
			w.reactors[by] = true
		}
	}
}

func TestTheExampleShowsWorkTogether(t *testing.T) {
	plan, err := loadPlan()
	if err != nil {
		t.Fatal(err)
	}
	w := work{authors: map[string]bool{}, reactors: map[string]bool{}, uses: len(plan.Uses)}
	plan.walk(func(p planPage, _ *planPage) { w.add(p) })
	enough := len(w.authors) >= 4 && w.history >= 2 && w.replies >= 2 && len(w.reactors) >= 3
	if !enough || w.watchers == 0 || w.viewOnly == 0 || w.uses == 0 {
		t.Fatalf("authors %d, history %d, replies %d, reactors %d, watchers %d, view restrictions %d, pages from a template %d",
			len(w.authors), w.history, w.replies, len(w.reactors), w.watchers, w.viewOnly, w.uses)
	}
}
