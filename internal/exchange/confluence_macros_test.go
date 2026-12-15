// SPDX-License-Identifier: Apache-2.0

package exchange

import (
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/document"
)

// world is what a body can point to in these tests: pages and files by name, the page the body
// is on, and the Jira sites that were given an address.
type world struct {
	pages map[string]uuid.UUID
	files map[string]uuid.UUID
	self  uuid.UUID
	sites map[string]string
	// space is the key of the space of the backup.
	space string
}

func newWorld() world {
	return world{pages: map[string]uuid.UUID{"Other": uuid.New()}, files: map[string]uuid.UUID{"plan.pdf": uuid.New()},
		self: uuid.New(), sites: map[string]string{}, space: "TEAM"}
}

func (w world) read(body string) storageResult {
	parent := uuid.New()
	return storageToDocument(body, storageLinks{
		page:     func(title, _ string) (uuid.UUID, bool) { id, ok := w.pages[title]; return id, ok },
		file:     func(name, _ string) (uuid.UUID, bool) { id, ok := w.files[name]; return id, ok },
		person:   func(string, string) (uuid.UUID, bool) { return uuid.Nil, false },
		self:     func() uuid.UUID { return w.self },
		parent:   func() (uuid.UUID, bool) { return parent, true },
		jira:     func(id string) (string, bool) { site, ok := w.sites[id]; return site, ok },
		spaceKey: w.space,
	})
}

func macro(name, params, body string) string {
	rich := ""
	if body != "" {
		rich = `<ac:rich-text-body>` + body + `</ac:rich-text-body>`
	}
	return `<ac:structured-macro ac:name="` + name + `">` + params + rich + `</ac:structured-macro>`
}

func param(name, value string) string {
	return `<ac:parameter ac:name="` + name + `">` + value + `</ac:parameter>`
}

func pageRef(title string) string {
	return `<ac:link><ri:page ri:content-title="` + title + `"/></ac:link>`
}

// dynamicOf is the first block of a document, which must be a dynamic block of this kind.
func dynamicOf(t *testing.T, got storageResult, kind string) map[string]any {
	t.Helper()
	mustPassGate(t, got.doc)
	if len(got.doc.Content) == 0 || got.doc.Content[0].Type != document.TypeDynamic || got.doc.Content[0].Attrs["kind"] != kind {
		t.Fatalf("not a %s block: %+v", kind, got.doc)
	}
	settings, _ := got.doc.Content[0].Attrs["settings"].(map[string]any)
	return settings
}

func wantNote(t *testing.T, got storageResult, name string) {
	t.Helper()
	mustPassGate(t, got.doc)
	if got.notes[name] != 1 || !strings.Contains(document.Text(got.doc), notCarriedOver+name) {
		t.Fatalf("%s did not stay a note: notes %v\n%s", name, got.notes, document.Text(got.doc))
	}
}

func TestAnIncludeOfAPageThatDoesNotComeAlongStaysANote(t *testing.T) {
	w := newWorld()
	wantNote(t, w.read(macro("include", param("", pageRef("Missing")), "")), "include")
	wantNote(t, w.read(macro("include", param("", "plain words"), "")), "include")
	wantNote(t, w.read(macro("include", "", "")), "include")
}

func TestAPageThatIncludesItselfStaysANoteSoNoLoopIsMadeHere(t *testing.T) {
	w := newWorld()
	w.pages["Me"] = w.self
	wantNote(t, w.read(macro("include", param("", pageRef("Me")), "")), "include")
	wantNote(t, w.read(macro("excerpt-include", param("", pageRef("Me")), "")), "excerpt-include")
}

func TestAnIncludeOfAnotherPageBecomesAnEmbeddedPage(t *testing.T) {
	w := newWorld()
	settings := dynamicOf(t, w.read(macro("include", param("", pageRef("Other")), "")), document.KindEmbeddedPage)
	if settings["page"] != w.pages["Other"].String() {
		t.Fatalf("%v", settings)
	}
}

func TestAnExcerptKeepsItsBlocksAndItsNameWhenTheNameIsOne(t *testing.T) {
	w := newWorld()
	got := w.read(macro("excerpt", param("name", "Summary one")+param("hidden", "true"), "<p>kept words</p>"))
	mustPassGate(t, got.doc)
	block := got.doc.Content[0]
	if block.Type != document.TypeExcerpt || block.Attrs["name"] != "Summary one" || block.Attrs["hidden"] != true {
		t.Fatalf("%+v", block)
	}
	for _, bad := range []string{"", "<b>", strings.Repeat("a", 65), "-start"} {
		got = w.read(macro("excerpt", param("name", bad), "<p>x</p>"))
		mustPassGate(t, got.doc)
		if name := got.doc.Content[0].Attrs["name"]; name != defaultExcerpt {
			t.Errorf("the name %q became %v", bad, name)
		}
	}
	wantNote(t, w.read(macro("excerpt", "", "")), "excerpt")
}

func TestAnExcerptIncludeShowsTheExcerptOfAnotherPage(t *testing.T) {
	w := newWorld()
	settings := dynamicOf(t, w.read(macro("excerpt-include", param("", pageRef("Other"))+param("nopanel", "true")+param("name", "Summary"), "")),
		document.KindShowExcerpt)
	if settings["page"] != w.pages["Other"].String() || settings["name"] != "Summary" || settings["frame"] != nil {
		t.Fatalf("%v", settings)
	}
	settings = dynamicOf(t, w.read(macro("excerpt-include", param("", pageRef("Other")), "")), document.KindShowExcerpt)
	if settings["frame"] != true {
		t.Fatalf("%v", settings)
	}
}

func TestViewFileShowsTheImportedFileAndStaysANoteWhenTheFileIsGone(t *testing.T) {
	w := newWorld()
	got := w.read(macro("view-file", param("name", `<ri:attachment ri:filename="plan.pdf"/>`), ""))
	mustPassGate(t, got.doc)
	block := got.doc.Content[0]
	if block.Type != document.TypeFile || block.Attrs["attachment_id"] != w.files["plan.pdf"].String() || block.Attrs["filename"] != "plan.pdf" {
		t.Fatalf("%+v", block)
	}
	wantNote(t, w.read(macro("view-file", param("name", `<ri:attachment ri:filename="gone.pdf"/>`), "")), "view-file")
}

func TestADrawingShowsItsPreviewAndItsSource(t *testing.T) {
	w := newWorld()
	w.files["flow.png"], w.files["flow"] = uuid.New(), uuid.New()
	got := w.read(macro("drawio", param("diagramName", "flow"), ""))
	mustPassGate(t, got.doc)
	if len(got.doc.Content) != 2 || got.doc.Content[0].Type != document.TypeImage || got.doc.Content[1].Type != document.TypeFile {
		t.Fatalf("%+v", got.doc)
	}
	delete(w.files, "flow.png")
	if got = w.read(macro("drawio", param("diagramName", "flow"), "")); got.doc.Content[0].Type != document.TypeFile {
		t.Fatalf("the source alone should stay: %+v", got.doc)
	}
	wantNote(t, w.read(macro("drawio", param("diagramName", "nothing"), "")), "drawio")
	wantNote(t, w.read(macro("drawio", "", "")), "drawio")
}

func TestAContentsTableTakesItsLevelsAndItsStyle(t *testing.T) {
	w := newWorld()
	settings := dynamicOf(t, w.read(macro("toc", param("minLevel", "2")+param("maxLevel", "4")+param("type", "flat")+param("outline", "true")+
		param("exclude", "Draft.*"), "")), "toc")
	if settings["from"] != 2 || settings["to"] != 4 || settings["style"] != "line" || settings["numbered"] != true || settings["exclude"] != "Draft.*" {
		t.Fatalf("%v", settings)
	}
	// A level that is no level is dropped, and the block still comes in.
	dynamicOf(t, w.read(macro("toc", param("minLevel", "99")+param("maxLevel", "x"), "")), "toc")
}

func TestAListOfChildrenPointsToItsPageOrToThePageItself(t *testing.T) {
	w := newWorld()
	settings := dynamicOf(t, w.read(macro("children", param("page", pageRef("Other"))+param("depth", "3")+param("sort", "creation")+param("reverse", "true"), "")),
		"child_pages")
	if settings["page"] != w.pages["Other"].String() || settings["levels"] != 3 || settings["sort"] != "created" || settings["descending"] != true {
		t.Fatalf("%v", settings)
	}
	if settings = dynamicOf(t, w.read(macro("children", param("all", "true"), "")), "child_pages"); settings["levels"] != childPageLevels || settings["page"] != nil {
		t.Fatalf("%v", settings)
	}
	wantNote(t, w.read(macro("children", param("page", pageRef("Missing")), "")), "children")
}

func TestAPageTreeKnowsItsRoot(t *testing.T) {
	w := newWorld()
	if settings := dynamicOf(t, w.read(macro("pagetree", param("root", "@self"), "")), "page_tree"); settings["page"] != nil {
		t.Fatalf("%v", settings)
	}
	if settings := dynamicOf(t, w.read(macro("pagetree", param("root", "@parent"), "")), "page_tree"); settings["page"] == nil {
		t.Fatalf("the parent was not found: %v", settings)
	}
	if settings := dynamicOf(t, w.read(macro("pagetree", param("root", pageRef("Other")), "")), "page_tree"); settings["page"] != w.pages["Other"].String() {
		t.Fatalf("%v", settings)
	}
	wantNote(t, w.read(macro("pagetree", param("root", pageRef("Missing")), "")), "pagetree")
	wantNote(t, w.read(macro("pagetree", param("root", "@home"), "")), "pagetree")
}

func TestMoreThanTheLimitOfIncludesInOneTextStayNotes(t *testing.T) {
	w := newWorld()
	var body strings.Builder
	for range maxListedMacros + 5 {
		body.WriteString(macro("include", param("", pageRef("Other")), ""))
	}
	got := w.read(body.String())
	mustPassGate(t, got.doc)
	includes := len(document.Includes(got.doc))
	if includes != maxListedMacros || got.notes["include"] != 5 || got.macros["include"] != maxListedMacros+5 {
		t.Fatalf("%d includes, notes %v, macros %v", includes, got.notes, got.macros)
	}
}

func TestASectionOfColumnsBecomesColumnsWithASidebarWhenOneIsNarrow(t *testing.T) {
	w := newWorld()
	two := macro("section", "", macro("column", param("width", "25%"), "<p>side</p>")+macro("column", param("width", "75%"), "<p>main</p>"))
	got := w.read(two)
	mustPassGate(t, got.doc)
	columns := got.doc.Content[0]
	if columns.Type != document.TypeColumns || len(columns.Content) != 2 || columns.Attrs["layout"] != "sidebar-start" {
		t.Fatalf("%+v", columns)
	}
	flipped := w.read(macro("section", "", macro("column", param("width", "70%"), "<p>a</p>")+macro("column", param("width", "30%"), "<p>b</p>")))
	if flipped.doc.Content[0].Attrs["layout"] != "sidebar-end" {
		t.Fatalf("%+v", flipped.doc)
	}
	even := w.read(macro("section", "", macro("column", param("width", "50%"), "<p>a</p>")+macro("column", param("width", "50%"), "<p>b</p>")))
	if even.doc.Content[0].Attrs != nil {
		t.Fatalf("an even split has no layout: %+v", even.doc.Content[0].Attrs)
	}
	if got.macros["section"] != 1 || got.macros["column"] != 2 {
		t.Fatalf("%v", got.macros)
	}
}

func TestOneColumnOrSixColumnsAreTheBlocksOneAfterTheOther(t *testing.T) {
	w := newWorld()
	column := macro("column", "", "<p>x</p>")
	for _, count := range []int{1, 6} {
		got := w.read(macro("section", "", strings.Repeat(column, count)))
		mustPassGate(t, got.doc)
		if len(got.doc.Content) != count || got.doc.Content[0].Type != document.TypeParagraph {
			t.Fatalf("%d columns: %+v", count, got.doc)
		}
	}
	wantNote(t, w.read(macro("section", "", "<p>no column in it</p>")), "section")
}

func TestACellsOfALayoutBecomeColumns(t *testing.T) {
	w := newWorld()
	cell := func(words string) string { return `<ac:layout-cell><p>` + words + `</p></ac:layout-cell>` }
	got := w.read(`<ac:layout><ac:layout-section ac:type="two_left_sidebar">` + cell("a") + cell("b") + `</ac:layout-section>` +
		`<ac:layout-section ac:type="single">` + cell("alone") + `</ac:layout-section></ac:layout>`)
	mustPassGate(t, got.doc)
	if got.doc.Content[0].Type != document.TypeColumns || got.doc.Content[0].Attrs["layout"] != "sidebar-start" ||
		got.doc.Content[1].Type != document.TypeParagraph || strings.TrimSpace(document.Text(got.doc.Content[1])) != "alone" {
		t.Fatalf("%+v", got.doc)
	}
}

func TestAnExpandTakesItsTitleAndUiExpandIsTheSame(t *testing.T) {
	w := newWorld()
	for _, name := range []string{"expand", "ui-expand"} {
		got := w.read(macro(name, param("title", "More"), "<p>hidden words</p>"))
		mustPassGate(t, got.doc)
		if got.doc.Content[0].Type != document.TypeExpand || got.doc.Content[0].Attrs["title"] != "More" {
			t.Fatalf("%s: %+v", name, got.doc)
		}
	}
}

func TestPageProperties(t *testing.T) {
	w := newWorld()
	table := `<table><tbody><tr><th>Owner</th><td>Ada</td></tr></tbody></table>`
	got := w.read(macro("details", param("id", "plan")+param("hidden", "true"), `<p>intro</p>`+table))
	mustPassGate(t, got.doc)
	facts := got.doc.Content[0]
	if facts.Type != document.TypePageFacts || facts.Attrs["facts_id"] != "plan" || facts.Attrs["hidden"] != true || len(facts.Content) != 1 ||
		got.doc.Content[1].Type != document.TypeParagraph {
		t.Fatalf("%+v", got.doc)
	}
	wantNote(t, w.read(macro("details", "", "<p>no table</p>")), "details")
}

func TestAReportOfPropertiesNeedsLabelsToChooseByAndOtherQueriesStayNotes(t *testing.T) {
	w := newWorld()
	settings := dynamicOf(t, w.read(macro("detailssummary", param("label", "plan, status")+param("id", "plan")+param("headings", "Owner,Due")+param("sortBy", "Owner"), "")),
		"facts_report")
	if got := settings["labels"].([]any); len(got) != 2 || settings["facts_id"] != "plan" || settings["sort_key"] != "Owner" || settings["this_space"] != true {
		t.Fatalf("%v", settings)
	}
	for _, cql := range []string{`label = "plan"`, `label in ("plan", "status")`, `LABEL="plan"`} {
		got := w.read(macro("detailssummary", param("cql", cql), ""))
		if labels := dynamicOf(t, got, "facts_report")["labels"].([]any); len(labels) == 0 {
			t.Errorf("%s: no labels", cql)
		}
	}
	for _, cql := range []string{`space = "X" and label = "plan"`, `label = "a b"`, `label != "plan"`, `labelling = "x"`, ``} {
		wantNote(t, w.read(macro("detailssummary", param("cql", cql), "")), "detailssummary")
	}
}

func TestAJiraKeyStaysAsTheKeyAndBecomesALinkWhenTheSiteIsKnown(t *testing.T) {
	w := newWorld()
	got := w.read(`<p>See ` + macro("jira", param("key", "ABC-123")+param("serverId", "srv-1"), "") + ` now.</p>`)
	mustPassGate(t, got.doc)
	if len(got.doc.Content) != 1 || document.Text(got.doc) != "See ABC-123 now.\n" && document.Text(got.doc) != "See ABC-123 now." {
		t.Fatalf("the key must stay in its line: %+v", got.doc)
	}
	raw := mustPassGate(t, got.doc)
	if !strings.Contains(raw, `"code"`) || strings.Contains(raw, `"link"`) || got.notes["jira"] != 0 || got.servers["srv-1"] != 1 || got.macros["jira"] != 1 {
		t.Fatalf("%s %v %v", raw, got.notes, got.servers)
	}
	w.sites["srv-1"] = "https://jira.example.org"
	raw = mustPassGate(t, w.read(`<p>`+macro("jira", param("key", "ABC-123")+param("serverId", "srv-1"), "")+`</p>`).doc)
	if !strings.Contains(raw, "https://jira.example.org/browse/ABC-123") {
		t.Fatalf("no link: %s", raw)
	}
}

func TestAJiraQueryOrChartIsShownButNeverRun(t *testing.T) {
	w := newWorld()
	query := macro("jira", param("jqlQuery", "project = ABC and status = Open"), "")
	chart := macro("jirachart", param("jql", "project = ABC"), "")
	got := w.read(`<p>` + query + ` and ` + chart + `</p>`)
	text := document.Text(got.doc)
	for _, want := range []string{"Not carried over: jira", "Not carried over: jirachart", "project = ABC and status = Open", "project = ABC"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in %q", want, text)
		}
	}
	mustPassGate(t, got.doc)
	if got.notes["jira"] != 1 || got.notes["jirachart"] != 1 {
		t.Fatalf("%v", got.notes)
	}
}

func TestAJiraKeyThatIsNoKeyIsNeverTakenAsOne(t *testing.T) {
	w := newWorld()
	w.sites["srv-1"] = "https://jira.example.org"
	for _, key := range []string{"abc", "ABC-", "-1", "ABC-1/../../x", "ABC-1 DEF-2", "1ABC-1", "ABC-1234567890", "<b>-1"} {
		got := w.read(`<p>` + macro("jira", param("key", key)+param("serverId", "srv-1"), "") + `</p>`)
		raw := mustPassGate(t, got.doc)
		if strings.Contains(raw, "/browse/") || got.notes["jira"] != 1 {
			t.Errorf("%q was taken as a key: %s", key, raw)
		}
	}
}

func TestParametersAreCutAndTheirTargetsAreNamed(t *testing.T) {
	w := newWorld()
	long := strings.Repeat("w", maxParameterRunes+500)
	got := w.read(macro("mystery", param("long", long)+param("", pageRef("Some page")), ""))
	mustPassGate(t, got.doc)
	text := document.Text(got.doc)
	if strings.Contains(text, strings.Repeat("w", maxNoteParameterRunes+1)) || !strings.Contains(text, "Some page") {
		t.Fatalf("%s", text)
	}
	params := macroParameters(&xnode{children: []*xnode{{name: "ac:parameter", attrs: map[string]string{"ac:name": "Long"},
		children: []*xnode{{text: long}}}}})
	if len([]rune(params["long"])) != maxParameterRunes {
		t.Fatalf("%d runes", len([]rune(params["long"])))
	}
}

func TestEveryMacroIsCountedAndTheCountsCannotGrowTheReport(t *testing.T) {
	w := newWorld()
	var body strings.Builder
	for i := range maxCountedKeys + 20 {
		body.WriteString(macro("m"+strconv.Itoa(i), "", ""))
	}
	body.WriteString(macro("include", param("", pageRef("Other")), ""))
	got := w.read(body.String())
	if len(got.macros) > maxCountedKeys+1 || got.macros["include"] != 1 && got.macros[otherName] == 0 {
		t.Fatalf("%d names counted", len(got.macros))
	}
	if len(got.notes) > maxCountedKeys+1 {
		t.Fatalf("%d notes counted", len(got.notes))
	}
}

func TestABlockTheGateRefusesInsideAPanelKeepsTheOtherBlocksOfThePanel(t *testing.T) {
	w := newWorld()
	// A heading inside a table cell is fine, but a column with one column is not: the gate refuses
	// the block, and the words of that block alone stay.
	refused := document.Node{Type: document.TypeColumns, Content: []document.Node{{Type: document.TypeColumn, Content: []document.Node{
		{Type: document.TypeParagraph, Content: []document.Node{{Type: document.TypeText, Text: "lonely words"}}}}}}}
	r := &storageReader{links: storageLinks{}, converters: newConverters(), out: storageResult{notes: map[string]int{}, macros: map[string]int{}, servers: map[string]int{}}}
	panel := document.Node{Type: document.TypePanel, Attrs: map[string]any{"kind": "info"}, Content: []document.Node{
		{Type: document.TypeParagraph, Content: []document.Node{{Type: document.TypeText, Text: "kept words"}}}, refused}}
	doc := r.gated([]document.Node{panel})
	mustPassGate(t, doc)
	text := document.Text(doc)
	if doc.Content[0].Type != document.TypePanel || !strings.Contains(text, "kept words") || !strings.Contains(text, "lonely words") || r.out.kept != 1 {
		t.Fatalf("kept %d: %+v", r.out.kept, doc)
	}
	_ = w
}

func TestAnIncludeLoopBetweenPagesIsImportedAsItIs(t *testing.T) {
	w := newWorld()
	a, b := uuid.New(), uuid.New()
	w.pages["A"], w.pages["B"] = a, b
	w.self = a
	toB := dynamicOf(t, w.read(macro("include", param("", pageRef("B")), "")), document.KindEmbeddedPage)
	w.self = b
	toA := dynamicOf(t, w.read(macro("include", param("", pageRef("A")), "")), document.KindEmbeddedPage)
	if toB["page"] != b.String() || toA["page"] != a.String() {
		t.Fatalf("%v %v", toB, toA)
	}
}
