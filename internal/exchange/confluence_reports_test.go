// SPDX-License-Identifier: Apache-2.0

package exchange

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/document"
)

// handledSettings are the settings the block handlers of the two reports read. A converter that
// writes any other passes the gate and does nothing, which only hides what the macro asked for.
var handledSettings = map[string][]string{
	"filter_list": {"labels", "exclude_labels", "this_space", "content_type", "sort", "descending", "max", "heading", "preview"},
	"task_report": {"labels", "this_space", "done", "mine", "max", "created_after"},
}

func TestAContentByLabelListBecomesAListOfTheLabelsOfThisSpace(t *testing.T) {
	w := newWorld()
	settings := dynamicOf(t, w.read(macro("contentbylabel", param("labels", "alpha, beta")+param("sort", "creation")+param("reverse", "true")+
		param("max", "30")+param("title", "Related")+param("excerpt", "true")+param("showLabels", "false")+param("type", "page"), "")), "filter_list")
	want := map[string]any{"labels": []any{"alpha", "beta"}, "this_space": true, "content_type": "page", "sort": "created",
		"descending": true, "max": 30, "heading": "Related", "preview": true}
	for key, value := range want {
		if got := settings[key]; !equalSetting(got, value) {
			t.Errorf("%s: %v, want %v", key, got, value)
		}
	}
}

func equalSetting(a, b any) bool {
	listA, okA := a.([]any)
	listB, okB := b.([]any)
	if okA && okB {
		return slices.Equal(listA, listB)
	}
	return a == b
}

func TestAContentByLabelListWithoutATypeShowsPagesAndPosts(t *testing.T) {
	w := newWorld()
	settings := dynamicOf(t, w.read(macro("contentbylabel", param("labels", "alpha"), "")), "filter_list")
	if settings["content_type"] != "all" || settings["sort"] != nil {
		t.Fatalf("%v", settings)
	}
	posts := dynamicOf(t, w.read(macro("contentbylabel", param("labels", "alpha")+param("type", "blogpost"), "")), "filter_list")
	if posts["content_type"] != "post" {
		t.Fatalf("%v", posts)
	}
}

func TestAContentByLabelListTakesTheSpaceOfTheBackupAndNoOther(t *testing.T) {
	w := newWorld()
	for _, own := range []string{"", "@self", "team", "TEAM, @self"} {
		got := w.read(macro("contentbylabel", param("labels", "alpha")+param("spaces", own), ""))
		if settings := dynamicOf(t, got, "filter_list"); settings["this_space"] != true {
			t.Errorf("spaces %q: %v", own, settings)
		}
	}
	for _, other := range []string{"@all", "*", "OTHER", "@global", "TEAM,OTHER", "-TEAM", "@favorite"} {
		wantNote(t, w.read(macro("contentbylabel", param("labels", "alpha")+param("spaces", other), "")), "contentbylabel")
	}
}

func TestAContentByLabelListThatCannotBeKeptExactlyStaysANote(t *testing.T) {
	w := newWorld()
	cases := map[string]string{
		"no label":                       param("title", "x"),
		"a label that is none":           param("labels", "a/b"),
		"only excluded":                  param("labels", "-alpha"),
		"every label":                    param("labels", "alpha beta") + param("operator", "AND"),
		"two required":                   param("labels", "+alpha +beta"),
		"an author":                      param("labels", "alpha") + param("author", "someone"),
		"attachments":                    param("labels", "alpha") + param("type", "attachment"),
		"not a type":                     param("labels", "alpha") + param("type", "-page"),
		"a parameter of unknown meaning": param("labels", "alpha") + param("ancestor", "x"),
		"a query and labels":             param("labels", "alpha") + param("cql", `label = "alpha"`),
	}
	for name, params := range cases {
		t.Run(name, func(t *testing.T) { wantNote(t, w.read(macro("contentbylabel", params, "")), "contentbylabel") })
	}
}

func TestAMinusBeforeALabelExcludesIt(t *testing.T) {
	w := newWorld()
	settings := dynamicOf(t, w.read(macro("contentbylabel", param("labels", "alpha,beta,-draft")+param("operator", "OR"), "")), "filter_list")
	if !equalSetting(settings["exclude_labels"], []any{"draft"}) || !equalSetting(settings["labels"], []any{"alpha", "beta"}) {
		t.Fatalf("%v", settings)
	}
}

func TestAQueryOfSimpleClausesIsReadAndAnyOtherIsNotCarried(t *testing.T) {
	w := newWorld()
	settings := dynamicOf(t, w.read(macro("contentbylabel", param("cql",
		`label in ("alpha", "beta") AND space = currentSpace() and type = page and label != "draft" order by title asc`), "")), "filter_list")
	if !equalSetting(settings["labels"], []any{"alpha", "beta"}) || !equalSetting(settings["exclude_labels"], []any{"draft"}) ||
		settings["this_space"] != true || settings["content_type"] != "page" {
		t.Fatalf("%v", settings)
	}
	own := dynamicOf(t, w.read(macro("contentbylabel", param("cql", `label = alpha and space = "TEAM"`), "")), "filter_list")
	if !equalSetting(own["labels"], []any{"alpha"}) {
		t.Fatalf("%v", own)
	}
	for _, query := range []string{
		`label = "alpha" and label = "beta"`,
		`label = "alpha" or label = "beta"`,
		`label = "alpha" and space = "OTHER"`,
		`label = "alpha" and space != currentSpace()`,
		`label = "alpha" and creator = "someone"`,
		`label = "alpha" and ancestor = 123`,
		`label = "alpha" and text ~ "words and more"`,
		`label = "alpha" and type in (page, blogpost)`,
		`label = "alpha" and type = page and type = blogpost`,
		`space = currentSpace()`,
		``,
		`label = "a/b"`,
	} {
		wantNote(t, w.read(macro("contentbylabel", param("cql", query), "")), "contentbylabel")
	}
}

func TestAWordAndInsideAQuotedLabelDoesNotSplitTheQuery(t *testing.T) {
	w := newWorld()
	got := w.read(macro("contentbylabel", param("cql", `label = "rock and roll"`), ""))
	settings := dynamicOf(t, got, "filter_list")
	if !equalSetting(settings["labels"], []any{"rock-and-roll"}) {
		t.Fatalf("%v", settings)
	}
}

func TestATasksReportBecomesTheTaskReportOfThisSpace(t *testing.T) {
	w := newWorld()
	settings := dynamicOf(t, w.read(macro("tasks-report-macro", param("status", "complete")+param("assignee", "@self")+param("labels", "alpha,Beta")+
		param("createddateFrom", "03-02-2024")+param("pageSize", "40")+param("columns", "description,duedate")+param("sortBy", "pagetitle"), "")), "task_report")
	want := map[string]any{"done": true, "mine": true, "this_space": true, "max": 40, "created_after": "2024-02-03", "labels": []any{"alpha", "beta"}}
	for key, value := range want {
		if got := settings[key]; !equalSetting(got, value) {
			t.Errorf("%s: %v, want %v", key, got, value)
		}
	}
	open := dynamicOf(t, w.read(macro("tasks-report-macro", param("status", "incomplete")+param("spaceAndPage", "@self"), "")), "task_report")
	if open["done"] != nil || open["mine"] != nil || open["this_space"] != true {
		t.Fatalf("%v", open)
	}
	if bare := dynamicOf(t, w.read(macro("tasks-report-macro", "", "")), "task_report"); bare["this_space"] != true || bare["done"] != nil {
		t.Fatalf("a report with no parameters is the open tasks of this space: %v", bare)
	}
}

func TestATasksReportThatNamesAnotherPersonPlaceOrDateStaysANote(t *testing.T) {
	w := newWorld()
	cases := map[string]string{
		"another assignee":     param("assignee", "someone"),
		"a creator":            param("creator", "someone"),
		"another space":        param("spaceAndPage", "OTHER"),
		"a page":               param("spaceAndPage", "@self,Some page"),
		"a date that is none":  param("createddateFrom", "yesterday"),
		"a status of its own":  param("status", "complete,incomplete"),
		"a label that is none": param("labels", "a/b"),
		"an unknown filter":    param("duedateFrom", "01-01-2024"),
	}
	for name, params := range cases {
		t.Run(name, func(t *testing.T) { wantNote(t, w.read(macro("tasks-report-macro", params, "")), "tasks-report-macro") })
	}
}

func TestNoReportOfThisWaveReachesBeyondThisSpaceOrWritesWhatNothingReads(t *testing.T) {
	w := newWorld()
	bodies := []string{
		macro("contentbylabel", param("labels", "a"), ""),
		macro("contentbylabel", param("cql", `label in (a, b)`), ""),
		macro("tasks-report-macro", "", ""),
		macro("tasks-report-macro", param("status", "complete")+param("labels", "a")+param("assignee", "@self")+param("pageSize", "10"), ""),
	}
	for _, body := range bodies {
		got := w.read(body)
		mustPassGate(t, got.doc)
		block := got.doc.Content[0]
		kind, _ := block.Attrs["kind"].(string)
		settings, _ := block.Attrs["settings"].(map[string]any)
		if settings["this_space"] != true || settings["spaces"] != nil || settings["below"] != nil {
			t.Errorf("%s reaches beyond the space: %v", body, settings)
		}
		for key := range settings {
			if !slices.Contains(handledSettings[kind], key) {
				t.Errorf("%s writes %q, which the block never reads", kind, key)
			}
		}
	}
}

func TestTheReportsOfThisWaveWorkInAParagraphAndInATableCell(t *testing.T) {
	w := newWorld()
	report := macro("tasks-report-macro", "", "")
	list := macro("contentbylabel", param("labels", "alpha"), "")
	got := w.read(`<p>before ` + report + ` after</p><table><tbody><tr><td>` + list + `</td></tr></tbody></table>`)
	mustPassGate(t, got.doc)
	found := map[string]bool{}
	document.Walk(got.doc, func(n document.Node) {
		if n.Type == document.TypeDynamic {
			found[n.Attrs["kind"].(string)] = true
		}
	})
	if !found["task_report"] || !found["filter_list"] || len(got.notes) != 0 {
		t.Fatalf("found %v, notes %v\n%s", found, got.notes, document.Text(got.doc))
	}
}

func TestAMultiExcerptIsAnExcerptWithItsNameAndItsWords(t *testing.T) {
	w := newWorld()
	for _, name := range []string{"multiexcerpt", "multiexcerpt-macro"} {
		got := w.read(macro(name, param("MultiExcerptName", "Summary")+param("hidden", "true"), "<p>kept words</p>"))
		mustPassGate(t, got.doc)
		block := got.doc.Content[0]
		if block.Type != document.TypeExcerpt || block.Attrs["name"] != "Summary" || block.Attrs["hidden"] != true ||
			!strings.Contains(document.Text(got.doc), "kept words") {
			t.Fatalf("%s: %+v", name, block)
		}
	}
	got := w.read(macro("multiexcerpt", param("name", "Other name"), "<p>x</p>"))
	if got.doc.Content[0].Attrs["name"] != "Other name" {
		t.Fatalf("%+v", got.doc)
	}
	// A name that is no name here falls back to the one every excerpt without a name has.
	got = w.read(macro("multiexcerpt", param("MultiExcerptName", "<b>"), "<p>x</p>"))
	if got.doc.Content[0].Attrs["name"] != defaultExcerpt {
		t.Fatalf("%+v", got.doc)
	}
	wantNote(t, w.read(macro("multiexcerpt", param("MultiExcerptName", "Summary"), "")), "multiexcerpt")
}

func TestADocumentStateIsOneLineThatSaysWhereTheStateIsShown(t *testing.T) {
	w := newWorld()
	got := w.read(`<p>before</p>` + macro("document-state", param("x", "y"), ""))
	mustPassGate(t, got.doc)
	text := document.Text(got.doc)
	if len(got.doc.Content) != 2 || got.doc.Content[1].Type != document.TypeParagraph || !strings.Contains(text, documentStateLine) {
		t.Fatalf("%+v", got.doc)
	}
	if got.notes["document-state"] != 0 || got.macros["document-state"] != 1 {
		t.Fatalf("notes %v, macros %v", got.notes, got.macros)
	}
}

// A parameter can hold an element and no words, such as the space or the person it names. Its
// value reads as empty, which must not read as "not given": the list would then be of this space,
// or of everyone, where the macro named another.
func TestAParameterThatNamesAnElementAndHoldsNoWordsMakesTheMacroANote(t *testing.T) {
	w := newWorld()
	otherSpace := `<ri:space ri:space-key="OTHER"/>`
	person := `<ri:user ri:userkey="key-9"/>`
	lists := map[string]string{
		"another space":                param("spaces", otherSpace),
		"this space as an element":     param("spaces", `<ri:space ri:space-key="TEAM"/>`),
		"words and another space":      param("spaces", "@self"+otherSpace),
		"an author as an element":      param("author", person),
		"a group as an element":        param("spaces", `<ri:group ri:name="staff"/>`),
		"an element in a known filter": param("labels", "alpha"+person),
	}
	for name, extra := range lists {
		t.Run("list, "+name, func(t *testing.T) {
			params := extra
			if !strings.Contains(extra, `"labels"`) {
				params += param("labels", "alpha")
			}
			wantNote(t, w.read(macro("contentbylabel", params, "")), "contentbylabel")
		})
	}
	reports := map[string]string{
		"an assignee":            param("assignee", person),
		"a creator":              param("creator", person),
		"a place":                param("spaceAndPage", otherSpace),
		"an assignee with words": param("assignee", "@self"+person),
	}
	for name, params := range reports {
		t.Run("report, "+name, func(t *testing.T) {
			wantNote(t, w.read(macro("tasks-report-macro", params, "")), "tasks-report-macro")
		})
	}
}

// What a parameter holds is cut at maxParameterRunes. A list or a report made of the cut text
// would show what the end of the text left out: a label to keep out, for one.
func TestAParameterThatWasCutMakesTheMacroANote(t *testing.T) {
	w := newWorld()
	padded := "alpha" + strings.Repeat(" ", maxParameterRunes) + "-draft"
	wantNote(t, w.read(macro("contentbylabel", param("labels", padded), "")), "contentbylabel")
	wantNote(t, w.read(macro("tasks-report-macro", param("labels", padded), "")), "tasks-report-macro")
	fits := "alpha" + strings.Repeat(" ", maxParameterRunes-len("alpha-draft")) + "-draft"
	settings := dynamicOf(t, w.read(macro("contentbylabel", param("labels", fits), "")), "filter_list")
	if !equalSetting(settings["exclude_labels"], []any{"draft"}) {
		t.Fatalf("a parameter that fits was not read whole: %v", settings)
	}
}

// A block keeps at most 50 items of a list, of at most 200 bytes each, and cuts the rest without a
// word. The labels a macro names that the block would cut are labels a list would not show.
func TestALabelThatTheBlockWouldCutMakesTheMacroANote(t *testing.T) {
	w := newWorld()
	labelsOf := func(n int) string {
		words := make([]string, n)
		for i := range words {
			words[i] = "label" + strconv.Itoa(i)
		}
		return strings.Join(words, " ")
	}
	long := strings.Repeat("\U0001D49C", 64)
	leftOut := "-" + strings.ReplaceAll(labelsOf(51), " ", " -")
	cases := map[string]string{
		"more labels than a list holds":                   labelsOf(51),
		"more labels to leave out than a list holds":      "alpha " + leftOut,
		"a label of more bytes than a setting holds":      long,
		"a label to leave out of more bytes than allowed": "alpha -" + long,
	}
	for name, labels := range cases {
		t.Run("list, "+name, func(t *testing.T) {
			wantNote(t, w.read(macro("contentbylabel", param("labels", labels), "")), "contentbylabel")
		})
	}
	wantNote(t, w.read(macro("tasks-report-macro", param("labels", labelsOf(51)), "")), "tasks-report-macro")
	wantNote(t, w.read(macro("tasks-report-macro", param("labels", long), "")), "tasks-report-macro")
	settings := dynamicOf(t, w.read(macro("contentbylabel", param("labels", labelsOf(50)), "")), "filter_list")
	if list, _ := settings["labels"].([]any); len(list) != 50 {
		t.Fatalf("a list of 50 labels was cut: %d", len(list))
	}
}

// The words of a query are cut where the spaces are. A space that a regular expression of the
// reader does not know is a space only to the cutter: the query would be read as other than it says.
func TestAQueryWithASpaceOfItsOwnIsNotCarried(t *testing.T) {
	w := newWorld()
	for _, space := range []string{" ", " ", "\u0085", " "} {
		query := "label = alpha" + space + "AND" + space + "space = OTHER"
		wantNote(t, w.read(macro("contentbylabel", param("cql", query), "")), "contentbylabel")
		quoted := `label = "al` + space + `pha"`
		wantNote(t, w.read(macro("contentbylabel", param("cql", quoted), "")), "contentbylabel")
	}
	plain := "label = alpha\tAND\nspace = TEAM \r\n AND type = page"
	settings := dynamicOf(t, w.read(macro("contentbylabel", param("cql", plain), "")), "filter_list")
	if !equalSetting(settings["labels"], []any{"alpha"}) || settings["content_type"] != "page" {
		t.Fatalf("%v", settings)
	}
}

// A run of spaces is looked at once, at its first space, however long it is.
func TestCuttingAQueryTakesTimeInStepWithItsLengthNotItsSquare(t *testing.T) {
	// A run of spaces that no AND follows is the case that every one of its spaces looks past.
	query := "label = alpha" + strings.Repeat(" ", 20000) + "or space = TEAM"
	start := time.Now()
	clauses := splitCQL(query)
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("cutting a query of %d characters took %v", len(query), took)
	}
	if len(clauses) != 1 {
		t.Fatalf("%d clauses", len(clauses))
	}
}
