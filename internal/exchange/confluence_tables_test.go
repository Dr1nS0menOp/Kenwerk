// SPDX-License-Identifier: Apache-2.0

package exchange

import (
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

const taskOfSeven = `<ac:task-list><ac:task><ac:task-id>7</ac:task-id><ac:task-body>Pay the bill</ac:task-body></ac:task></ac:task-list>`

// tasksOf reads the tasks of the current version of the only page of a backup.
func tasksOf(t *testing.T, b *testutil.ConfluenceBackup, people map[string]uuid.UUID) []document.Task {
	t.Helper()
	x, p := plannerOf(t, b, people, nil)
	plan, err := p.plan(x.pages[0])
	if err != nil {
		t.Fatal(err)
	}
	doc, err := document.Normalize(plan.page.Versions[len(plan.page.Versions)-1].Document)
	if err != nil {
		t.Fatal(err)
	}
	return document.Tasks(doc)
}

func TestACodeOfAnEmojiBecomesTheEmoji(t *testing.T) {
	for in, want := range map[string]string{
		"1f600":                             "\U0001F600",
		"1F600":                             "\U0001F600",
		"1f468-200d-1f4bb":                  "\U0001F468\u200d\U0001F4BB",
		"\U0001F600":                        "\U0001F600",
		"110000":                            "",
		"1f600-110000":                      "",
		strings.Repeat("1", maxEmojiCode+1): "",
	} {
		if got := emojiOf(in); got != want {
			t.Errorf("%q became %q, want %q", in, got, want)
		}
	}
}

func TestAPageTakesItsEmojiAndItsWidthFromItsProperties(t *testing.T) {
	b := testutil.NewConfluenceBackup()
	wide := b.Page("Wide", 0, 0, "u1", "<p>x</p>")
	plain := b.Page("Plain", 0, 1, "u1", "<p>x</p>")
	b.Property(wide, "titleEmoji", "1f680")
	b.Property(wide, "contentAppearance", "full-width")
	b.Property(plain, "content-appearance-published", "fixed")
	b.Property(plain, "contentAppearance", "full-width")
	x, p := plannerOf(t, b, nil, nil)
	got := map[string]cfPagePlan{}
	for _, it := range x.pages {
		plan, err := p.plan(it)
		if err != nil {
			t.Fatal(err)
		}
		got[it.title] = plan
	}
	if got["Wide"].page.Emoji != "\U0001F680" || !got["Wide"].page.FullWidth {
		t.Fatalf("%+v", got["Wide"].page)
	}
	if got["Plain"].page.Emoji != "" || got["Plain"].page.FullWidth {
		t.Fatalf("the published form must win over the other: %+v", got["Plain"].page)
	}
}

func TestPropertiesAreCountedByANameThatCannotGrowTheReport(t *testing.T) {
	b := testutil.NewConfluenceBackup()
	page := b.Page("Home", 0, 0, "u1", "<p>x</p>")
	b.Property(page, "share-id", "1")
	b.Property(page, "share-id", "2")
	b.Property(page, "sync-rev-1234567890", "a")
	b.Property(page, "has space and <markup>", "a")
	b.Property(page, strings.Repeat("n", maxReportKey+1), "a")
	b.Property(0, "no-owner", "a")
	for i := range maxCountedKeys + 10 {
		b.Property(page, "name-"+strconv.Itoa(i), "a")
	}
	x, err := indexOf(t, b, 1<<30)
	if err != nil {
		t.Fatal(err)
	}
	counts := x.extras.properties
	if counts["share-id"] != 2 || counts["sync-rev-#"] != 1 || counts[otherName] < 12 {
		t.Fatalf("%v", counts)
	}
	if len(counts) > maxCountedKeys+1 {
		t.Fatalf("%d different names were counted", len(counts))
	}
	for name := range counts {
		if strings.ContainsAny(name, " <>") {
			t.Fatalf("a name with markup was kept: %q", name)
		}
	}
}

func TestRowsOfTheNewTablesThatAreBrokenAreCountedAndNeverFailTheImport(t *testing.T) {
	b := testutil.NewConfluenceBackup()
	page := b.Page("Home", 0, 0, "u1", taskOfSeven)
	b.Add("contentproperties", map[string]string{"propertyname": "titleEmoji", "stringval": "1f600", "contentid": "not a number"})
	b.Add("links", map[string]string{"destpagetitle": "Home", "contentid": "x"})
	b.Add("AO_BAF3AA_AOINLINE_TASK", map[string]string{"content_id": "x", "id": "1"})
	b.Add("AO_BAF3AA_AOINLINE_TASK", map[string]string{"content_id": itoa64(page), "id": ""})
	b.InlineTask(page, 7, "", "year 3000", "UNCHECKED")
	b.InlineTask(page, 8, "", "1850-01-01 00:00:00.0", "CHECKED")
	x, err := indexOf(t, b, 1<<30)
	if err != nil {
		t.Fatal(err)
	}
	if x.tables[tableInlineTasks].Skipped != 2 || x.tables[tableLinks].Skipped != 1 {
		t.Fatalf("skipped: %+v", x.tables)
	}
	if row := x.extras.inline[cfTaskKey{page: page, task: 7}]; row.due != "" {
		t.Fatalf("a date that is no date was kept: %+v", row)
	}
	if row := x.extras.inline[cfTaskKey{page: page, task: 8}]; row.due != "" || !row.checked {
		t.Fatalf("a date of 1850 was believed: %+v", row)
	}
}

func TestAValueOfTheNewTablesIsCutAndATableHoldsAtMostSoManyRows(t *testing.T) {
	// The cut is by bytes, and never in the middle of a character.
	got := cell(strings.Repeat("é", maxCellBytes))
	if len(got) != maxCellBytes || !utf8.ValidString(got) || got != strings.Repeat("é", maxCellBytes/2) {
		t.Fatalf("%d bytes", len(got))
	}
	if got := cell(strings.Repeat("a", maxCellBytes-1) + "é"); len(got) != maxCellBytes-1 {
		t.Fatalf("a character that does not fit was cut in two: %d bytes", len(got))
	}
	if got := cell("a\xffb"); got != "ab" {
		t.Fatalf("bytes that are no text stayed: %q", got)
	}
	e := newExtras()
	e.rows[tableLinks] = maxExtraRows
	if e.room(tableLinks, maxExtraRows) || e.over[tableLinks] != 1 || e.skipped[tableLinks] != 0 {
		t.Fatalf("a table past its limit still takes rows: %+v", e.over)
	}
	if !e.room(tableProperties, maxExtraRows) {
		t.Fatal("another table lost its room")
	}
}

func TestLinksAreCountedAsInsideMissingOrInAnotherSpace(t *testing.T) {
	b := testutil.NewConfluenceBackup()
	home := b.Page("Home", 0, 0, "u1", "<p>x</p>")
	b.Page("Other", 0, 1, "u1", "<p>x</p>")
	old := b.Version(home, 1, "Home", "u1", "2024-01-01 10:00:00", "<p>old</p>")
	b.Link(home, "Other", "")
	b.Link(home, " other ", "syn")
	b.Link(home, "Nowhere", "")
	b.Link(home, "Elsewhere", "OTHERSPACE")
	b.Link(old, "Nowhere", "")
	b.Link(999999, "Nowhere", "")
	x, err := indexOf(t, b, 1<<30)
	if err != nil {
		t.Fatal(err)
	}
	if got := x.extras.links; got != (ConfluenceLinks{Checked: 3, Missing: 1, OtherSpace: 1}) {
		t.Fatalf("%+v", got)
	}
}

func TestATaskTakesItsPersonAndDateFromTheAddOnWhenTheTextHoldsNone(t *testing.T) {
	b := testutil.NewConfluenceBackup()
	b.Person("u-ada", "acc-ada")
	page := b.Page("Home", 0, 0, "u1", taskOfSeven)
	b.InlineTask(page, 7, "u-ada", "2031-05-06 00:00:00.0", "CHECKED")
	ada := uuid.New()
	list := tasksOf(t, b, map[string]uuid.UUID{"acc-ada": ada})
	if len(list) != 1 || list[0].AssigneeID == nil || *list[0].AssigneeID != ada || list[0].Due != "2031-05-06" || !list[0].Done {
		t.Fatalf("%+v", list)
	}
	if list[0].Text != "Pay the bill" {
		t.Fatalf("the person and the date must stay out of the words: %q", list[0].Text)
	}
}

func TestATaskThatNamesNobodyHereKeepsNoAssignee(t *testing.T) {
	b := testutil.NewConfluenceBackup()
	b.Person("u-ada", "acc-ada")
	page := b.Page("Home", 0, 0, "u1", taskOfSeven)
	b.InlineTask(page, 7, "u-ada", "", "UNCHECKED")
	list := tasksOf(t, b, nil)
	if len(list) != 1 || list[0].AssigneeID != nil || list[0].Done {
		t.Fatalf("%+v", list)
	}
}

func TestATextThatHoldsAPersonOrADateOrAStateKeepsItsOwn(t *testing.T) {
	b := testutil.NewConfluenceBackup()
	b.Person("u-ada", "acc-ada")
	b.Person("u-bob", "acc-bob")
	body := `<ac:task-list><ac:task><ac:task-id>7</ac:task-id><ac:task-status>incomplete</ac:task-status><ac:task-body>Ask ` +
		`<ac:link><ri:user ri:userkey="u-bob"/></ac:link> before <time datetime="2030-01-02"/></ac:task-body></ac:task></ac:task-list>`
	page := b.Page("Home", 0, 0, "u1", body)
	b.InlineTask(page, 7, "u-ada", "2031-05-06 00:00:00.0", "CHECKED")
	ada, bob := uuid.New(), uuid.New()
	list := tasksOf(t, b, map[string]uuid.UUID{"acc-ada": ada, "acc-bob": bob})
	if len(list) != 1 || *list[0].AssigneeID != bob || list[0].Due != "2030-01-02" || list[0].Done {
		t.Fatalf("the add-on overruled the text: %+v", list)
	}
}

func TestATaskOfAnotherPageOrNumberGetsNothingFromTheAddOn(t *testing.T) {
	b := testutil.NewConfluenceBackup()
	page := b.Page("Home", 0, 0, "u1", taskOfSeven)
	b.InlineTask(page, 8, "", "2031-05-06 00:00:00.0", "CHECKED")
	b.InlineTask(page+1000, 7, "", "2031-05-06 00:00:00.0", "CHECKED")
	if list := tasksOf(t, b, nil); len(list) != 1 || list[0].Due != "" || list[0].Done {
		t.Fatalf("%+v", list)
	}
}

func TestADateInATextIsADateOnlyWhenItIsAValidDay(t *testing.T) {
	for in, want := range map[string]string{"2024-03-01": "2024-03-01", "2024-03-01T10:00:00Z": "2024-03-01", "2024-02-30": "", "1850-01-01": "",
		"soon": "", "": "", "2024-3-1": ""} {
		got, ok := dayOf(in)
		if got != want || ok != (want != "") {
			t.Errorf("%q: %q %v, want %q", in, got, ok, want)
		}
	}
}

func TestACommentThatHoldsMoreThanACommentCanHoldKeepsItsWords(t *testing.T) {
	b := testutil.NewConfluenceBackup()
	page := b.Page("Home", 0, 0, "u1", "<p>x</p>")
	b.Comment(page, 0, "u1", `<p>Due <time datetime="2024-03-01"/></p><table><tbody><tr><td>cell</td></tr></tbody></table>`)
	b.Comment(page, 0, "u1", `<p>plain <strong>bold</strong></p>`)
	x, p := plannerOf(t, b, nil, nil)
	plan, err := p.plan(x.pages[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.comments) != 2 {
		t.Fatalf("%d comments", len(plan.comments))
	}
	for _, c := range plan.comments {
		doc, err := document.NormalizeComment(c.body)
		if err != nil {
			t.Fatalf("a comment that a comment cannot hold: %v: %s", err, c.body)
		}
		if !document.HoldsQuote(doc, "plain") && !document.HoldsQuote(doc, "cell") {
			t.Fatalf("the words were lost: %s", c.body)
		}
	}
}
