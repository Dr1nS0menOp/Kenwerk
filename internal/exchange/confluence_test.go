// SPDX-License-Identifier: Apache-2.0

package exchange

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/pages"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

// zipped writes a zip with these entries, in this order.
func zipped(t testing.TB, entries ...[2]string) *zip.Reader {
	t.Helper()
	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	for _, e := range entries {
		w, err := zw.Create(e[0])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(e[1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatal(err)
	}
	return zr
}

// indexOf reads a synthetic backup as an import does, with this much room to unpack.
func indexOf(t *testing.T, b *testutil.ConfluenceBackup, room int64) (*cfIndex, error) {
	t.Helper()
	data, err := b.Zip()
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	files, err := filesOf(zr, maxConfluenceEntries)
	if err != nil {
		return nil, err
	}
	format, root := confluenceLayout(files)
	if format != confluenceCSV {
		t.Fatalf("not recognised as a CSV backup: %q", format)
	}
	x, err := readConfluenceIndex(files, root, &unpackBudget{left: room}, t.TempDir())
	if x != nil {
		t.Cleanup(x.close)
	}
	return x, err
}

func isKind(err error, kind apperr.Kind) bool {
	e, ok := apperr.As(err)
	return ok && e.Kind == kind
}

func readText(t *testing.T, text string, limits tableLimits) (TableCount, []string, error) {
	t.Helper()
	var firsts []string
	count, err := readTable(strings.NewReader(text), limits, func(r tableRow) error {
		firsts = append(firsts, r.text("a"))
		return nil
	})
	return count, firsts, err
}

func TestAConfluenceZipWithTooManyEntriesIsRefused(t *testing.T) {
	zr := zipped(t, [2]string{"a", "1"}, [2]string{"b", "2"}, [2]string{"c", "3"})
	if _, err := filesOf(zr, 2); !isKind(err, apperr.KindTooLarge) {
		t.Fatalf("three entries past a limit of two: %v", err)
	}
	if files, err := filesOf(zr, 3); err != nil || len(files) != 3 {
		t.Fatalf("three entries at a limit of three: %v %d", err, len(files))
	}
}

// climbsOrHides says whether a name leaves its folder, starts at the root, uses the other
// slash, or is hidden.
func climbsOrHides(name string) bool {
	return strings.Contains(name, "..") || strings.HasPrefix(name, "/") || strings.Contains(name, `\`) || strings.HasPrefix(name, ".")
}

func TestAClimbingPathInAConfluenceZipIsNeverRead(t *testing.T) {
	b := testutil.NewConfluenceBackup()
	page := b.Page("Home", 0, 0, "u1", "<p>x</p>")
	b.Extra["../content.csv.gz"] = []byte("contentid,contenttype\n1,PAGE\n")
	b.Extra[`attachments\..\..\x`] = []byte("climb")
	b.Extra["attachments/../../1/2/3"] = []byte("climb")
	b.Extra[".hidden/spaces.csv.gz"] = []byte("hidden")
	data, err := b.Zip()
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	files, err := filesOf(zr, maxConfluenceEntries)
	if err != nil {
		t.Fatal(err)
	}
	for name := range files {
		if climbsOrHides(name) {
			t.Errorf("a climbing or hidden name is listed: %q", name)
		}
	}
	x, err := indexOf(t, b, 1<<30)
	if err != nil {
		t.Fatal(err)
	}
	if len(x.pages) != 1 || x.pages[0].id != page || len(x.entries) != 0 {
		t.Fatalf("pages %d, files %d", len(x.pages), len(x.entries))
	}
}

func TestAGzipBombInATableStopsAtTheLimit(t *testing.T) {
	var bomb bytes.Buffer
	gw := gzip.NewWriter(&bomb)
	if _, err := gw.Write([]byte("a,b\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := gw.Write(bytes.Repeat([]byte("1,2\n"), 4<<20)); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	zr := zipped(t, [2]string{"content.csv.gz", bomb.String()})
	budget := &unpackBudget{left: 1 << 20}
	rc, err := openTable(zr.File[0], budget)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rc.Close() }()
	rows := 0
	_, err = readTable(rc, confluenceTableLimits, func(tableRow) error { rows++; return nil })
	if !isKind(err, apperr.KindTooLarge) {
		t.Fatalf("a table of 16 MiB in a budget of 1 MiB: %v", err)
	}
	if rows*4 > 2<<20 {
		t.Fatalf("read %d rows past the budget", rows)
	}
}

func TestATableIsReadByItsBytesNotItsName(t *testing.T) {
	for _, gzipped := range []bool{false, true} {
		b := testutil.NewConfluenceBackup()
		b.Page("Home", 0, 0, "u1", "<p>one</p>")
		b.Gzipped["content"] = gzipped
		b.Gzipped["bodycontent"] = gzipped
		x, err := indexOf(t, b, 1<<30)
		if err != nil {
			t.Fatalf("gzip %v: %v", gzipped, err)
		}
		body, err := x.bodyOf(x.pages[0])
		if err != nil || body != "<p>one</p>" {
			t.Fatalf("gzip %v: %q %v", gzipped, body, err)
		}
	}
}

func TestATableNamedGzipThatIsBrokenGzipIsRefused(t *testing.T) {
	zr := zipped(t, [2]string{"content.csv.gz", "\x1f\x8bnot gzip at all"})
	if _, err := openTable(zr.File[0], &unpackBudget{left: 1 << 20}); !isKind(err, apperr.KindInvalid) {
		t.Fatalf("broken gzip: %v", err)
	}
}

func TestARowWithTheWrongNumberOfFieldsIsCountedAndSkipped(t *testing.T) {
	count, firsts, err := readText(t, "a,b\n1,2\n3\n4,5,6\n7,8\n", confluenceTableLimits)
	if err != nil || count.Rows != 2 || count.Skipped != 2 || count.Stopped || strings.Join(firsts, " ") != "1 7" {
		t.Fatalf("%+v %v %v", count, firsts, err)
	}
}

func TestABrokenQuoteIsCountedAndTheTableStops(t *testing.T) {
	count, firsts, err := readText(t, "a,b\n1,2\n3,x\"y\n5,6\n", confluenceTableLimits)
	if err != nil || !count.Stopped || count.Rows != 1 || strings.Join(firsts, " ") != "1" {
		t.Fatalf("%+v %v %v", count, firsts, err)
	}
}

func TestARowLargerThanTheLimitStopsTheTable(t *testing.T) {
	limits := tableLimits{rowBytes: 10_000, rows: 100}
	big := strings.Repeat("x", 50_000)
	if _, _, err := readText(t, "a,b\n1,"+big+"\n2,3\n", limits); !isKind(err, apperr.KindTooLarge) {
		t.Fatalf("a row of 50,000 bytes past a limit of 10,000: %v", err)
	}
	fits := strings.Repeat("x", 5_000)
	count, _, err := readText(t, "a,b\n1,"+fits+"\n2,"+fits+"\n3,"+fits+"\n", limits)
	if err != nil || count.Rows != 3 {
		t.Fatalf("rows of 5,000 bytes in a limit of 10,000: %+v %v", count, err)
	}
}

func TestRowsPastTheLimitOfATableAreCountedAndStayOutWithoutFailingTheImport(t *testing.T) {
	limits := tableLimits{rowBytes: maxConfluenceRowBytes, rows: 2}
	count, firsts, err := readText(t, "a\n1\n2\n3\n4\n", limits)
	if err != nil || count.Rows != 2 || count.Over != 2 || count.Skipped != 0 || strings.Join(firsts, " ") != "1 2" {
		t.Fatalf("four rows at a limit of two: %+v %v %v", count, firsts, err)
	}
	if count, _, err := readText(t, "a\n1\n2\n", limits); err != nil || count.Rows != 2 {
		t.Fatalf("two rows at a limit of two: %+v %v", count, err)
	}
}

func TestANullValueReadsAsEmpty(t *testing.T) {
	_, firsts, err := readText(t, "a\n\\N\nx\n", confluenceTableLimits)
	if err != nil || len(firsts) != 2 || firsts[0] != "" || firsts[1] != "x" {
		t.Fatalf("%q %v", firsts, err)
	}
}

func TestDatesAreReadInEachKnownForm(t *testing.T) {
	r := tableRow{columns: map[string]int{"d": 0}}
	for _, v := range []string{"2024-03-01 10:00:00", "2024-03-01 10:00:00.123", "2024-03-01T10:00:00Z", "2024-03-01 10:00:00+00", "1709287200000"} {
		r.values = []string{v}
		got, ok := r.moment("d")
		if !ok || got.Year() != 2024 || got.Month() != 3 || got.Day() != 1 {
			t.Errorf("%q read as %v %v", v, got, ok)
		}
	}
	for _, v := range []string{"", "tomorrow", "-5"} {
		r.values = []string{v}
		if _, ok := r.moment("d"); ok {
			t.Errorf("%q was read as a date", v)
		}
	}
}

// chain makes pages with these parents, by id.
func chain(parents map[int64]int64) []*cfItem {
	var out []*cfItem
	for id, parent := range parents {
		out = append(out, &cfItem{id: id, parent: parent, kind: cfPage})
	}
	return out
}

func TestALoopOfParentsEndsAtTheTop(t *testing.T) {
	ordered, orphans, loops := treeOrder(chain(map[int64]int64{1: 0, 2: 3, 3: 2, 4: 3}))
	if len(ordered) != 4 || orphans != 0 || loops != 1 {
		t.Fatalf("%d pages, %d orphans, %d loops", len(ordered), orphans, loops)
	}
	seen := map[int64]bool{}
	for _, it := range ordered {
		if it.parent != 0 && !seen[it.parent] {
			t.Fatalf("page %d comes before its parent %d", it.id, it.parent)
		}
		seen[it.id] = true
	}
	for _, it := range ordered {
		if it.id == 2 && it.parent != 0 {
			t.Fatal("the loop was not broken at its lowest id")
		}
	}
}

func TestAMissingParentPutsThePageAtTheTop(t *testing.T) {
	ordered, orphans, loops := treeOrder(chain(map[int64]int64{1: 0, 2: 99, 3: 2}))
	if len(ordered) != 3 || orphans != 1 || loops != 0 {
		t.Fatalf("%d pages, %d orphans, %d loops", len(ordered), orphans, loops)
	}
	for _, it := range ordered {
		if it.id == 2 && it.parent != 0 || it.id == 3 && it.parent != 2 {
			t.Fatalf("page %d has parent %d", it.id, it.parent)
		}
	}
}

func TestTheReportCountsWhyAParentStayedOutAndWhichKindsItSkips(t *testing.T) {
	b := testutil.NewConfluenceBackup()
	home := b.Page("Home", 0, 0, "u1", "<p>x</p>")
	b.Add("content", map[string]string{"contentid": "900", "contenttype": "WHITEBOARD", "title": "A board", "content_status": "current"})
	b.Add("content", map[string]string{"contentid": "901", "contenttype": "Not-a-word!", "content_status": "current"})
	b.Add("content", map[string]string{"contentid": "902", "contenttype": "PAGE", "title": "A draft", "content_status": "draft"})
	b.Page("In a folder", 900, 0, "u1", "<p>a</p>")
	b.Page("Under a draft", 902, 0, "u1", "<p>b</p>")
	b.Page("Under nothing", 999, 0, "u1", "<p>c</p>")
	b.Page("Child", home, 0, "u1", "<p>d</p>")
	x, err := indexOf(t, b, 1<<30)
	if err != nil {
		t.Fatal(err)
	}
	if x.otherKinds["WHITEBOARD"] != 1 || x.otherKinds["OTHER"] != 1 {
		t.Fatalf("other kinds: %v", x.otherKinds)
	}
	if x.parentGaps[goneStatus] != 1 || x.parentGaps[goneAbsent] != 1 || x.parentGaps[goneKind] != 0 || x.orphans != 2 {
		t.Fatalf("parent gaps %v, orphans %d", x.parentGaps, x.orphans)
	}
}

// parentsOf is the parent of each page of an index, by id.
func parentsOf(x *cfIndex) map[int64]int64 {
	out := make(map[int64]int64, len(x.pages))
	for _, it := range x.pages {
		out[it.id] = it.parent
	}
	return out
}

// nestedFolders is a backup with a folder inside a folder inside the home page, an empty folder
// and a page below a folder that is a draft.
func nestedFolders() (b *testutil.ConfluenceBackup, home, inner int64) {
	b = testutil.NewConfluenceBackup()
	home = b.Page("Home", 0, 0, "u1", "<p>x</p>")
	b.Add("content", map[string]string{"contentid": "900", "contenttype": "FOLDER", "title": "Outer", "content_status": "current", "parentid": itoa64(home)})
	b.Add("content", map[string]string{"contentid": "901", "contenttype": "FOLDER", "title": "Inner", "content_status": "current", "parentid": "900"})
	b.Add("content", map[string]string{"contentid": "902", "contenttype": "FOLDER", "title": "Empty", "content_status": "current"})
	b.Add("content", map[string]string{"contentid": "903", "contenttype": "FOLDER", "title": "Gone", "content_status": "draft"})
	inner = b.Page("Inside", 901, 0, "u1", "<p>a</p>")
	b.Page("Under a draft folder", 903, 0, "u1", "<p>b</p>")
	return b, home, inner
}

func TestAFolderComesInAsAFolderAlsoWhenNothingHangsBelowIt(t *testing.T) {
	b, home, inner := nestedFolders()
	x, _ := plannerOf(t, b, nil, nil)
	parents := parentsOf(x)
	want := map[int64]int64{900: home, 901: 900, inner: 901, 902: 0}
	for id, parent := range want {
		if got, ok := parents[id]; !ok || got != parent {
			t.Fatalf("page %d hangs below %d (known: %v), want %d", id, got, ok, parent)
		}
	}
	if x.folders != 3 || x.placeholders != 0 || x.orphans != 1 || x.parentGaps[goneStatus] != 1 {
		t.Fatalf("folders %d, placeholders %d, orphans %d, gaps %v", x.folders, x.placeholders, x.orphans, x.parentGaps)
	}
}

func TestAFolderIsPublishedWithOneEmptyVersion(t *testing.T) {
	b, _, _ := nestedFolders()
	x, p := plannerOf(t, b, nil, nil)
	plan, err := p.plan(x.items[900])
	if err != nil {
		t.Fatal(err)
	}
	if plan.page.Kind != pages.KindFolder || len(plan.page.Versions) != 1 || plan.page.Title != "Outer" || !document.IsBlank(mustNormalize(t, plan.page.Versions[0].Document)) {
		t.Fatalf("%+v", plan.page)
	}
}

func mustNormalize(t *testing.T, raw []byte) document.Node {
	t.Helper()
	doc, err := document.Normalize(raw)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestAnItemOfAnotherKindThatHoldsPagesComesInAsAPageWithANote(t *testing.T) {
	b := testutil.NewConfluenceBackup()
	home := b.Page("Home", 0, 0, "u1", "<p>x</p>")
	b.Add("content", map[string]string{"contentid": "910", "contenttype": "WHITEBOARD", "title": "Board", "content_status": "current", "parentid": itoa64(home)})
	b.Add("content", map[string]string{"contentid": "911", "contenttype": "WHITEBOARD", "title": "Empty board", "content_status": "current"})
	inside := b.Page("Inside", 910, 0, "u1", "<p>a</p>")
	x, p := plannerOf(t, b, nil, nil)
	if parents := parentsOf(x); parents[910] != home || parents[inside] != 910 || len(parents) != 3 {
		t.Fatalf("parents %v", parents)
	}
	if x.placeholders != 1 {
		t.Fatalf("placeholders %d", x.placeholders)
	}
	plan, err := p.plan(x.items[910])
	if err != nil {
		t.Fatal(err)
	}
	if raw := string(plan.page.Versions[0].Document); plan.page.Kind != pages.KindPage || !strings.Contains(raw, "this was a whiteboard") {
		t.Fatalf("no note: %s", raw)
	}
}

func TestADatabaseAlwaysComesInAsAPageThatSaysItsRowsAreNotThere(t *testing.T) {
	b := testutil.NewConfluenceBackup()
	home := b.Page("Home", 0, 0, "u1", "<p>x</p>")
	b.Add("content", map[string]string{"contentid": "920", "contenttype": "DATABASE", "title": "Table", "content_status": "current", "parentid": itoa64(home)})
	b.Add("content", map[string]string{"contentid": "921", "contenttype": "DATABASE", "title": "Old", "content_status": "draft"})
	x, p := plannerOf(t, b, nil, nil)
	if x.databases != 1 || parentsOf(x)[920] != home {
		t.Fatalf("databases %d, parents %v", x.databases, parentsOf(x))
	}
	plan, err := p.plan(x.items[920])
	if err != nil {
		t.Fatal(err)
	}
	if raw := string(plan.page.Versions[0].Document); !strings.Contains(raw, "this was a database") || !strings.Contains(raw, "not in the backup") {
		t.Fatalf("no note: %s", raw)
	}
}

func TestContentOfAppsIsCountedByAppAndOnlyHoldersOfPagesComeIn(t *testing.T) {
	b := testutil.NewConfluenceBackup()
	home := b.Page("Home", 0, 0, "u1", "<p>x</p>")
	for i, key := range []string{"com.example.app:thing", "com.example.app:thing", "native-embed:database", strings.Repeat("k", maxPluginKey+1), "bad key!"} {
		b.Add("content", map[string]string{"contentid": strconv.Itoa(930 + i), "contenttype": "CUSTOM", "pluginkey": key, "content_status": "current"})
	}
	b.Add("content", map[string]string{"contentid": "940", "contenttype": "CUSTOM", "pluginkey": "com.example.holder:thing", "title": "Holder", "content_status": "current", "parentid": itoa64(home)})
	b.Add("content", map[string]string{"contentid": "941", "contenttype": "CUSTOM", "pluginkey": "com.example.app:thing", "content_status": "draft"})
	b.Page("Inside", 940, 0, "u1", "<p>a</p>")
	x, p := plannerOf(t, b, nil, nil)
	want := map[string]int{"com.example.app:thing": 2, "native-embed:database": 1, "com.example.holder:thing": 1, otherName: 2}
	if len(x.plugins) != len(want) || x.plugins["com.example.app:thing"] != 2 || x.plugins[otherName] != 2 || x.plugins["com.example.holder:thing"] != 1 {
		t.Fatalf("plugins %v", x.plugins)
	}
	if x.placeholders != 1 {
		t.Fatalf("placeholders %d", x.placeholders)
	}
	plan, err := p.plan(x.items[940])
	if err != nil {
		t.Fatal(err)
	}
	if raw := string(plan.page.Versions[0].Document); !strings.Contains(raw, "content of the app com.example.holder:thing") {
		t.Fatalf("no note: %s", raw)
	}
}

func TestTheNamesOfAppsInTheReportAreCappedAndNeverText(t *testing.T) {
	b := testutil.NewConfluenceBackup()
	for i := range maxCountedKeys + 25 {
		b.Add("content", map[string]string{"contentid": strconv.Itoa(1000 + i), "contenttype": "CUSTOM", "pluginkey": "app-" + strconv.Itoa(i), "content_status": "current"})
	}
	x, err := indexOf(t, b, 1<<30)
	if err != nil {
		t.Fatal(err)
	}
	if len(x.plugins) != maxCountedKeys+1 || x.plugins[otherName] != 25 {
		t.Fatalf("%d names, other %d", len(x.plugins), x.plugins[otherName])
	}
}

func TestSiblingsKeepTheirOrderAndPostsStandAtTheTop(t *testing.T) {
	list := []*cfItem{{id: 1, kind: cfPage}, {id: 2, parent: 1, position: 2, kind: cfPage}, {id: 3, parent: 1, position: 1, kind: cfPage},
		{id: 4, parent: 1, kind: cfPost}}
	ordered, _, _ := treeOrder(list)
	var got []int64
	for _, it := range ordered {
		got = append(got, it.id)
	}
	if len(got) != 4 || got[0] != 1 || got[1] != 3 || got[2] != 2 || got[3] != 4 || list[3].parent != 0 {
		t.Fatalf("order %v", got)
	}
}

// plannerOf plans a synthetic backup with nobody matched.
func plannerOf(t *testing.T, b *testutil.ConfluenceBackup, people, groups map[string]uuid.UUID) (*cfIndex, *cfPlanner) {
	t.Helper()
	x, err := indexOf(t, b, 1<<30)
	if err != nil {
		t.Fatal(err)
	}
	if people == nil {
		people = map[string]uuid.UUID{}
	}
	if groups == nil {
		groups = map[string]uuid.UUID{}
	}
	return x, newPlanner(x, map[string]uuid.UUID{}, people, groups, uuid.New(), uuid.New(), 1<<20)
}

func TestAMissingFileIsAWarningNotAFailure(t *testing.T) {
	b := testutil.NewConfluenceBackup()
	page := b.Page("Home", 0, 0, "u1", `<p><ac:image><ri:attachment ri:filename="gone.png"/></ac:image></p>`)
	b.File(page, "gone.png", "u1", nil)
	b.File(page, "here.txt", "u1", []byte("x"))
	b.File(page, "big.bin", "u1", bytes.Repeat([]byte("x"), 2<<20))
	x, p := plannerOf(t, b, nil, nil)
	plan, err := p.plan(x.pages[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.files) != 1 || plan.files[0].name != "here.txt" || p.counts.missingFiles != 1 || p.counts.largeFiles != 1 {
		t.Fatalf("files %d, missing %d, large %d", len(plan.files), p.counts.missingFiles, p.counts.largeFiles)
	}
	if !strings.Contains(string(plan.page.Versions[0].Document), "gone.png") {
		t.Fatalf("the image of a missing file did not stay as words: %s", plan.page.Versions[0].Document)
	}
}

func TestVersionsComeInOrderWithTheirAuthorsAndTheCurrentLast(t *testing.T) {
	b := testutil.NewConfluenceBackup()
	page := b.Page("Now", 0, 0, "u3", "<p>three</p>")
	b.SetVersion(page, 3)
	b.Version(page, 2, "Then", "u2", "2024-02-01 10:00:00", "<p>two</p>")
	b.Version(page, 1, "First", "u1", "2024-01-01 10:00:00", "<p>one</p>")
	b.Person("u2", "acc-2")
	second := uuid.New()
	x, p := plannerOf(t, b, map[string]uuid.UUID{"acc-2": second}, nil)
	plan, err := p.plan(x.pages[0])
	if err != nil {
		t.Fatal(err)
	}
	v := plan.page.Versions
	if len(v) != 3 || v[0].Number != 1 || v[2].Number != 3 || v[0].Title != "First" || v[2].Title != "Now" {
		t.Fatalf("%+v", v)
	}
	if v[1].AuthorID != second || v[0].AuthorID != p.importer || v[0].CreatedAt.Month() != 1 {
		t.Fatal("authors or dates of versions are wrong")
	}
}

func TestADraftOrDeletedRowStaysOut(t *testing.T) {
	b := testutil.NewConfluenceBackup()
	b.Page("Kept", 0, 0, "u1", "<p>x</p>")
	b.Add("content", map[string]string{"contentid": "50", "contenttype": "PAGE", "title": "Draft", "content_status": "draft", "spaceid": "9001"})
	b.Add("content", map[string]string{"contentid": "51", "contenttype": "PAGE", "title": "Trash", "content_status": "deleted", "spaceid": "9001"})
	x, err := indexOf(t, b, 1<<30)
	if err != nil {
		t.Fatal(err)
	}
	if len(x.pages) != 1 || x.drafts != 2 {
		t.Fatalf("pages %d, drafts %d", len(x.pages), x.drafts)
	}
}

func TestABackupWithTwoSpacesIsRefused(t *testing.T) {
	b := testutil.NewConfluenceBackup()
	b.Add("spaces", map[string]string{"spaceid": "2", "spacekey": "TWO"})
	if _, err := indexOf(t, b, 1<<30); !isKind(err, apperr.KindInvalid) {
		t.Fatalf("two spaces: %v", err)
	}
}

func TestABackupWithoutContentIsNotAConfluenceBackup(t *testing.T) {
	zr := zipped(t, [2]string{"exportDescriptor.properties.gz", "x"}, [2]string{"spaces.csv.gz", "spaceid\n1\n"})
	files, err := filesOf(zr, maxConfluenceEntries)
	if err != nil {
		t.Fatal(err)
	}
	if format, _ := confluenceLayout(files); format != confluenceOther {
		t.Fatalf("recognised as %q", format)
	}
}

func TestABackupInAFolderIsFound(t *testing.T) {
	b := testutil.NewConfluenceBackup()
	b.Prefix = "export-folder/"
	b.Page("Home", 0, 0, "u1", "<p>x</p>")
	if x, err := indexOf(t, b, 1<<30); err != nil || len(x.pages) != 1 {
		t.Fatalf("%v", err)
	}
}

func TestTheReportNamesTheTablesItDoesNotRead(t *testing.T) {
	b := testutil.NewConfluenceBackup()
	b.Page("Home", 0, 0, "u1", "<p>x</p>")
	x, err := indexOf(t, b, 1<<30)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(x.unread, ",") != "likes" {
		t.Fatalf("unread %v", x.unread)
	}
}

func TestAnUnmatchedRestrictionBecomesTheImporter(t *testing.T) {
	b := testutil.NewConfluenceBackup()
	page := b.Page("Secret", 0, 0, "u1", "<p>x</p>")
	b.Restrict(page, "View", "stranger", "")
	b.Restrict(page, "Edit", "", "unknown-group")
	b.Restrict(page, "View", "", "Readers")
	readers := uuid.New()
	x, p := plannerOf(t, b, nil, map[string]uuid.UUID{"readers": readers})
	plan, err := p.plan(x.pages[0])
	if err != nil {
		t.Fatal(err)
	}
	want := map[cfRestrictionPlan]bool{}
	want[cfRestrictionPlan{kind: "view", subjectType: permissions.SubjectUser, subject: p.importer}] = true
	want[cfRestrictionPlan{kind: "edit", subjectType: permissions.SubjectUser, subject: p.importer}] = true
	want[cfRestrictionPlan{kind: "view", subjectType: permissions.SubjectGroup, subject: readers}] = true
	if len(plan.restrictions) != len(want) || p.counts.unmatched != 2 {
		t.Fatalf("%+v, unmatched %d", plan.restrictions, p.counts.unmatched)
	}
	for _, r := range plan.restrictions {
		if !want[r] {
			t.Fatalf("unexpected %+v", r)
		}
	}
}

func TestARestrictionStateWithoutSubjectsKeepsThePageClosed(t *testing.T) {
	b := testutil.NewConfluenceBackup()
	page := b.Page("Secret", 0, 0, "u1", "<p>x</p>")
	b.Add("content_restriction_states", map[string]string{"content_id": itoa64(page), "content_restriction_state": "VIEW_RESTRICTED"})
	open := b.Page("Open", 0, 1, "u1", "<p>x</p>")
	b.Add("content_restriction_states", map[string]string{"content_id": itoa64(open), "content_restriction_state": "UNRESTRICTED"})
	x, p := plannerOf(t, b, nil, nil)
	for _, it := range x.pages {
		plan, err := p.plan(it)
		if err != nil {
			t.Fatal(err)
		}
		closed := len(plan.restrictions) == 1 && plan.restrictions[0].subject == p.importer && plan.restrictions[0].kind == "view"
		if it.id == page && !closed || it.id == open && len(plan.restrictions) != 0 {
			t.Fatalf("page %d: %+v", it.id, plan.restrictions)
		}
	}
}

func itoa64(n int64) string { return strconv.FormatInt(n, 10) }

func TestSpaceGrantsGoToMatchedSubjectsAtMostEditor(t *testing.T) {
	b := testutil.NewConfluenceBackup()
	b.Grant("VIEWSPACE", "readers", "", false)
	b.Grant("COMMENT", "readers", "", false)
	b.Grant("VIEWSPACE", "writers", "", false)
	b.Grant("EDITSPACE", "writers", "", false)
	b.Grant("SETSPACEPERMISSIONS", "writers", "", false)
	b.Grant("SETSPACEPERMISSIONS", "admins", "", false)
	b.Grant("EDITSPACE", "unknown", "", false)
	b.Grant("VIEWSPACE", "", "", true)
	readers, writers, admins := uuid.New(), uuid.New(), uuid.New()
	_, p := plannerOf(t, b, nil, map[string]uuid.UUID{"readers": readers, "writers": writers, "admins": admins})
	access, everyone := p.spaceAccess()
	got := map[uuid.UUID]string{}
	for _, a := range access {
		got[a.subject.ID] = a.template
	}
	if !everyone || len(got) != 2 || got[readers] != permissions.TemplateViewer || got[writers] != permissions.TemplateEditor {
		t.Fatalf("%v everyone %v", got, everyone)
	}
}

// readStorage turns a body into a document with no link found.
func readStorage(body string) storageResult {
	none := storageLinks{
		page:   func(string, string) (uuid.UUID, bool) { return uuid.Nil, false },
		file:   func(string, string) (uuid.UUID, bool) { return uuid.Nil, false },
		person: func(string, string) (uuid.UUID, bool) { return uuid.Nil, false },
	}
	return storageToDocument(body, none)
}

func mustPassGate(t *testing.T, doc document.Node) string {
	t.Helper()
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := document.Normalize(raw); err != nil {
		t.Fatalf("fails the gate: %v\n%s", err, raw)
	}
	return string(raw)
}

func TestAnUnknownMacroStaysVisibleAsText(t *testing.T) {
	got := readStorage(`<ac:structured-macro ac:name="roadmap-planner"><ac:parameter ac:name="key">ABC-1</ac:parameter>` +
		`<ac:rich-text-body><p>inside words</p></ac:rich-text-body></ac:structured-macro>` +
		`<p>before <strong><ac:structured-macro ac:name="mystery-inline"/></strong> after</p>`)
	raw := mustPassGate(t, got.doc)
	text := document.Text(got.doc)
	for _, want := range []string{"Not carried over: roadmap-planner", "key: ABC-1", "inside words", "[Not carried over: mystery-inline]", "after"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in %q", want, text)
		}
	}
	if got.notes["roadmap-planner"] != 1 || got.notes["mystery-inline"] != 1 || !strings.Contains(raw, `"panel"`) {
		t.Fatalf("notes %v\n%s", got.notes, raw)
	}
}

func TestTheReportNamesMacrosAndStatesOnlyInTheProductsOwnWords(t *testing.T) {
	long := strings.Repeat("x", 65)
	got := readStorage(`<ac:structured-macro ac:name="Page Title: secret plan"/>` +
		`<ac:structured-macro ac:name="` + long + `"/><ac:structured-macro ac:name="roadmap-planner"/>`)
	if got.notes["other"] != 2 || got.notes["roadmap-planner"] != 1 || len(got.notes) != 2 {
		t.Fatalf("notes by name: %v", got.notes)
	}
	b := testutil.NewConfluenceBackup()
	b.Page("Home", 0, 0, "u1", "<p>x</p>")
	b.Add("content", map[string]string{"contentid": "900", "contenttype": "PAGE", "content_status": "Some words of a page"})
	x, err := indexOf(t, b, 1<<30)
	if err != nil {
		t.Fatal(err)
	}
	if x.statuses["other"] != 1 || x.statuses["current"] != 1 || len(x.statuses) != 2 {
		t.Fatalf("statuses: %v", x.statuses)
	}
}

func TestKnownMacrosBecomeTheirEqual(t *testing.T) {
	got := readStorage(`<ac:structured-macro ac:name="warning"><ac:rich-text-body><p>careful</p></ac:rich-text-body></ac:structured-macro>` +
		`<ac:structured-macro ac:name="code"><ac:parameter ac:name="language">go</ac:parameter><ac:plain-text-body><![CDATA[if a < b {}]]></ac:plain-text-body></ac:structured-macro>` +
		`<ac:structured-macro ac:name="expand"><ac:parameter ac:name="title">More</ac:parameter><ac:rich-text-body><p>hidden</p></ac:rich-text-body></ac:structured-macro>` +
		`<p><ac:structured-macro ac:name="status"><ac:parameter ac:name="colour">Green</ac:parameter><ac:parameter ac:name="title">DONE</ac:parameter></ac:structured-macro></p>`)
	raw := mustPassGate(t, got.doc)
	for _, want := range []string{`"kind":"error"`, `"codeBlock"`, `"language":"go"`, `"expand"`, `"status"`, `"DONE"`} {
		if !strings.Contains(raw, want) {
			t.Errorf("missing %s in %s", want, raw)
		}
	}
	if !strings.Contains(allWordsOf(got.doc), "if a < b {}") {
		t.Errorf("the code lost its text: %s", raw)
	}
	if len(got.notes) != 0 {
		t.Fatalf("known macros became notes: %v", got.notes)
	}
}

func TestARefusedBlockBecomesWordsAndTheRestKeepsItsForm(t *testing.T) {
	r := &storageReader{out: storageResult{notes: map[string]int{}}}
	refused := document.Node{Type: "noSuchBlock", Content: []document.Node{{Type: document.TypeText, Text: "kept words"}}}
	good := document.Node{Type: document.TypeHeading, Attrs: map[string]any{"level": 2}, Content: []document.Node{{Type: document.TypeText, Text: "title"}}}
	doc := r.gated([]document.Node{good, refused})
	raw := mustPassGate(t, doc)
	if r.out.kept != 1 || !strings.Contains(raw, `"heading"`) || !strings.Contains(document.Text(doc), "kept words") {
		t.Fatalf("kept %d\n%s", r.out.kept, raw)
	}
}

func TestTheStorageFormatReadsSelfClosingElementsCDATAAndEntities(t *testing.T) {
	got := readStorage(`<p>a&nbsp;b &amp; c&eacute;<br/>d</p><ac:structured-macro ac:name="noformat"><ac:plain-text-body><![CDATA[<raw> & text]]></ac:plain-text-body></ac:structured-macro>` +
		`<p><ac:link><ri:page ri:content-title="Elsewhere"/></ac:link></p><ul><li>one<li>two</ul>`)
	raw := mustPassGate(t, got.doc)
	text := document.Text(got.doc)
	for _, want := range []string{"a b & cé", "d", "<raw> & text", "Elsewhere", "one", "two"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in %q", want, text)
		}
	}
	if got.unread || !strings.Contains(raw, `"hardBreak"`) {
		t.Fatalf("unread %v\n%s", got.unread, raw)
	}
}

func TestAnOutsideEntityIsNeverRead(t *testing.T) {
	got := readStorage(`<!DOCTYPE p [<!ENTITY secret SYSTEM "file:///etc/passwd"><!ENTITY lol "lollollollol">]>` +
		`<p>&secret;&lol;&lol;&lol;</p>`)
	mustPassGate(t, got.doc)
	text := document.Text(got.doc)
	if strings.Contains(text, "root:") || strings.Contains(text, "lollol") {
		t.Fatalf("an entity was read: %q", text)
	}
}

func TestScriptsAndScriptLinksNeverComeIn(t *testing.T) {
	got := readStorage(`<p>x<script>alert(1)</script> <a href="javascript:alert(2)">y</a></p>` +
		`<p><ac:link><ri:url ri:value="javascript:alert(3)"/><ac:plain-text-link-body><![CDATA[z]]></ac:plain-text-link-body></ac:link></p>` +
		`<ac:image><ri:url ri:value="javascript:alert(4)"/></ac:image><iframe src="https://example.invalid"></iframe>` +
		`<p><a href="https://example.invalid/ok">safe</a></p>`)
	raw := mustPassGate(t, got.doc)
	if strings.Contains(raw, "javascript") || strings.Contains(raw, "alert") || strings.Contains(raw, "iframe") {
		t.Fatalf("a script came in: %s", raw)
	}
	if !strings.Contains(raw, "https://example.invalid/ok") || !strings.Contains(document.Text(got.doc), "y") {
		t.Fatalf("safe parts went missing: %s", raw)
	}
}

func TestABodyThatBreaksOffKeepsItsRestAsText(t *testing.T) {
	got := readStorage(`<p>first</p><p>second <b>bold</p></b><<<`)
	mustPassGate(t, got.doc)
	if !strings.Contains(document.Text(got.doc), "first") {
		t.Fatalf("%q", document.Text(got.doc))
	}
}

func TestAVeryDeepBodyStillPassesTheGate(t *testing.T) {
	body := strings.Repeat("<div>", 5000) + "deep" + strings.Repeat("</div>", 5000)
	got := readStorage(body)
	mustPassGate(t, got.doc)
	if !strings.Contains(document.Text(got.doc), "deep") {
		t.Fatal("the words of a deep body went missing")
	}
}

func TestTheXMLAndHTMLExportsAreNamedAndRefused(t *testing.T) {
	xmlExport := zipped(t, [2]string{"entities.xml", "<hibernate-generic/>"}, [2]string{"exportDescriptor.properties", "x"})
	files, err := filesOf(xmlExport, maxConfluenceEntries)
	if err != nil {
		t.Fatal(err)
	}
	if format, _ := confluenceLayout(files); format != confluenceXML {
		t.Fatalf("the XML export read as %q", format)
	}
	err = refuseConfluenceExport([]entry{{name: "entities.xml"}})
	if e, ok := apperr.As(err); !ok || !strings.Contains(e.Message, "XML export") {
		t.Fatalf("%v", err)
	}
	err = refuseConfluenceExport([]entry{{name: "SYN/exportDescriptor.properties.gz"}})
	if e, ok := apperr.As(err); !ok || !strings.Contains(e.Message, "Administration") {
		t.Fatalf("%v", err)
	}
	if err := refuseConfluenceExport([]entry{{name: "Space/index.html"}, {name: "Space/Page.md"}}); err != nil {
		t.Fatalf("an ordinary archive was refused: %v", err)
	}
}

func TestAnErrorOfATableReaderEndsTheImport(t *testing.T) {
	stop := errors.New("stop")
	_, err := readTable(strings.NewReader("a\n1\n2\n"), confluenceTableLimits, func(tableRow) error { return stop })
	if !errors.Is(err, stop) {
		t.Fatalf("%v", err)
	}
}
