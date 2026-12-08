// SPDX-License-Identifier: Apache-2.0

package exchange

import (
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

// rowOf is a row of a table with the columns it names, for the readers of a single row.
func rowOf(values map[string]string) tableRow {
	r := tableRow{columns: map[string]int{}}
	for column, value := range values {
		r.columns[column] = len(r.values)
		r.values = append(r.values, value)
	}
	return r
}

// bareIndex is an index with nothing in it, to read single rows into.
func bareIndex() *cfIndex {
	return &cfIndex{extras: newExtras(), interned: map[string]string{}, directory: newDirectory(), items: map[int64]*cfItem{},
		space: cfSpace{key: "SYN"}}
}

func TestAUserNameThatEqualsTheAccountIdOfAnotherPersonNamesNobodyElse(t *testing.T) {
	d := newDirectory()
	d.add("u-a", "bob", "bob", "x1")
	d.add("u-b", "x1", "x1", "")
	if got := d.accountOf("x1"); got != "x1" || d.identityOf(got).userKey != "u-a" {
		t.Fatalf("the account id of one person was taken for the name of another: %q %+v", got, d.identityOf(got))
	}
	b := d.accountOf("u-b")
	if b == "x1" || d.identityOf(b).userKey != "u-b" || len(d.known) != 2 {
		t.Fatalf("two people were merged: %q, %d known", b, len(d.known))
	}
}

func TestANameThatTwoPeopleShareNamesNeitherOfThem(t *testing.T) {
	d := newDirectory()
	d.add("u-a", "sam", "sam", "a1")
	d.add("u-b", "Sam", "sam", "b1")
	if got := d.accountOf("sam"); got != "sam" {
		t.Fatalf("a shared name was given to one of the two: %q", got)
	}
	if d.accountOf("u-a") != "a1" || d.accountOf("b1") != "b1" || d.accountOf("A1") != "a1" {
		t.Fatal("a name that is theirs alone stopped working")
	}
}

func TestARepeatedUserKeyKeepsItsFirstRow(t *testing.T) {
	d := newDirectory()
	d.add("u-a", "first", "first", "a1")
	d.add("u-a", "second", "second", "a2")
	if d.accountOf("u-a") != "a1" || d.accountOf("second") != "second" || len(d.known) != 1 {
		t.Fatalf("a later row took the place of the first: %q, %d known", d.accountOf("u-a"), len(d.known))
	}
}

func TestTheDirectoryOfUserMappingKeepsAtMostSoManyRowsAndNamesNothingTooLong(t *testing.T) {
	x := bareIndex()
	x.extras.rows[tableUsers] = maxDirectoryRows
	if err := x.readUser(rowOf(map[string]string{"user_key": "u-late", "username": "late", "aaid": "a-late"})); err != nil {
		t.Fatal(err)
	}
	if len(x.directory.known) != 0 || x.extras.over[tableUsers] != 1 {
		t.Fatalf("a row past the limit was kept: %d known, %d over", len(x.directory.known), x.extras.over[tableUsers])
	}
	x = bareIndex()
	long := strings.Repeat("n", maxAccountKeyBytes+1)
	rows := []map[string]string{
		{"user_key": "u-1", "username": long, "aaid": "a-1"},
		{"user_key": long, "username": "nobody", "aaid": "a-2"},
		{"user_key": "u-\xff", "username": "broken", "aaid": "a-3"},
	}
	for _, row := range rows {
		if err := x.readUser(rowOf(row)); err != nil {
			t.Fatal(err)
		}
	}
	if len(x.directory.known) != 1 || x.directory.identityOf("a-1").username != "" {
		t.Fatalf("a name that is too long, or no text, was kept or cut: %+v", x.directory.known)
	}
}

func TestAnAccountThatIsNoTextIsNeverListedAndNeverTakenForAnother(t *testing.T) {
	stats := newAccountStats()
	if stats.of("ab") == nil {
		t.Fatal("a plain account was not tracked")
	}
	if c := stats.of("a\xffb"); c != nil {
		t.Fatal("an account that is no text was tracked, and would show as the account ab")
	}
	if len(stats.by) != 1 || stats.over() != 1 {
		t.Fatalf("%d tracked, %d over", len(stats.by), stats.over())
	}
	if err := checkAccountKeys(map[string]bool{"ab": true}, []string{"a\xffb"}); !isKind(err, apperr.KindInvalid) {
		t.Fatalf("a key that is no text was taken: %v", err)
	}
}

func TestAKeyThatIsNoTextOrTooLongNamesNobody(t *testing.T) {
	x := bareIndex()
	for _, key := range []string{"ok", "a\xffb", strings.Repeat("k", maxAccountKeyBytes+1), strings.Repeat("k", maxAccountKeyBytes)} {
		got := x.who(rowOf(map[string]string{"c": key}), "c")
		want := key
		if !listable(key) {
			want = ""
		}
		if got != want {
			t.Errorf("%d bytes became %d bytes", len(key), len(got))
		}
	}
}

func TestNothingKeptFromARowHoldsTheRowItCameFrom(t *testing.T) {
	row := rowOf(map[string]string{"c": "keep-me"})
	if got := row.keep("c"); got != "keep-me" || sameMemory(got, row.values[0]) {
		t.Fatalf("the value kept shares memory with the row: %q", got)
	}
	if got := cell(row.values[0]); sameMemory(got, row.values[0]) {
		t.Fatal("a cell shares memory with its row")
	}
	x := bareIndex()
	if got := x.intern(row.values[0]); sameMemory(got, row.values[0]) {
		t.Fatal("an interned key shares memory with its row")
	}
	if got := technicalName(row.values[0], 64); sameMemory(got, row.values[0]) {
		t.Fatal("a technical name shares memory with its row")
	}
}

// sameMemory says whether two non-empty strings start at the same byte.
func sameMemory(a, b string) bool {
	return reflect.ValueOf(a).Pointer() == reflect.ValueOf(b).Pointer()
}

func TestARowOfThePropertiesTableThatIsPastItsLimitKeepsNothing(t *testing.T) {
	x := bareIndex()
	x.extras.rows[tableProperties] = maxExtraRows
	row := rowOf(map[string]string{"propertyname": propertyEmoji, "contentid": "1", "stringval": "1f600"})
	if err := x.readProperty(row); err != nil {
		t.Fatal(err)
	}
	if len(x.extras.looks) != 0 || len(x.extras.properties) != 0 || x.extras.over[tableProperties] != 1 {
		t.Fatalf("%+v", x.extras)
	}
}

func TestAValueAndANameOfThePropertiesTableAreCut(t *testing.T) {
	x := bareIndex()
	err := x.readProperty(rowOf(map[string]string{"propertyname": propertyAppearance, "contentid": "1", "stringval": strings.Repeat("x", 3*maxCellBytes)}))
	if err != nil {
		t.Fatal(err)
	}
	if got := len(x.extras.looks[1].appearance); got != maxCellBytes {
		t.Fatalf("a value of %d bytes was kept", got)
	}
	padded := propertyAppearance + strings.Repeat(" ", 2*maxCellBytes) + "tail"
	if err := x.readProperty(rowOf(map[string]string{"propertyname": padded, "contentid": "2", "stringval": appearanceWide})); err != nil {
		t.Fatal(err)
	}
	if !x.extras.looks[2].fullWidth() {
		t.Fatal("a name was read past the cut")
	}
}

func TestARowOfTheLinksTableThatIsPastItsLimitIsNotCounted(t *testing.T) {
	x := bareIndex()
	x.items[1] = &cfItem{id: 1, kind: cfPage}
	x.extras.rows[tableLinks] = maxExtraRows
	if err := x.readLink(rowOf(map[string]string{"contentid": "1", "destpagetitle": "Home"})); err != nil {
		t.Fatal(err)
	}
	if x.extras.links != (ConfluenceLinks{}) || x.extras.over[tableLinks] != 1 {
		t.Fatalf("%+v %+v", x.extras.links, x.extras.over)
	}
}

func TestTheSpaceOfALinkIsCut(t *testing.T) {
	x := bareIndex()
	x.items[1] = &cfItem{id: 1, kind: cfPage, title: "Home"}
	padded := "SYN" + strings.Repeat(" ", 2*maxCellBytes) + "tail"
	if err := x.readLink(rowOf(map[string]string{"contentid": "1", "destspacekey": padded, "destpagetitle": "Home"})); err != nil {
		t.Fatal(err)
	}
	if x.extras.links.OtherSpace != 0 || x.extras.links.Checked != 1 {
		t.Fatalf("a space name was read past the cut: %+v", x.extras.links)
	}
}

func TestARowOfTheTaskTableThatIsPastItsLimitIsNotKept(t *testing.T) {
	x := bareIndex()
	x.extras.rows[tableInlineTasks] = maxExtraRows
	if err := x.readInlineTask(rowOf(map[string]string{"content_id": "1", "id": "2", "task_status": "CHECKED"})); err != nil {
		t.Fatal(err)
	}
	if len(x.extras.inline) != 0 || x.extras.over[tableInlineTasks] != 1 {
		t.Fatalf("%+v", x.extras)
	}
}

func TestTheStatusOfATaskIsCutAndItsAssigneeNeverIs(t *testing.T) {
	x := bareIndex()
	long := strings.Repeat("a", maxAccountKeyBytes+1)
	row := rowOf(map[string]string{"content_id": "1", "id": "2", "task_status": "CHECKED" + strings.Repeat(" ", 2*maxCellBytes) + "tail",
		"assignee_user_key": long})
	if err := x.readInlineTask(row); err != nil {
		t.Fatal(err)
	}
	got := x.extras.inline[cfTaskKey{page: 1, task: 2}]
	if !got.checked || got.assignee != "" {
		t.Fatalf("%+v", got)
	}
}

func TestANameWithNothingToSeeOrNoLetterIsRefused(t *testing.T) {
	for name, raw := range map[string]string{
		"a zero-width space":        "Ada\u200bL",
		"a line separator":          "Ada\u2028L",
		"a paragraph separator":     "Ada\u2029L",
		"a byte order mark":         "\ufeffAda",
		"a zero-width joiner":       "Ada\u200dL",
		"a private use character":   "Ada\ue000",
		"a control character":       "Ada\x07",
		"digits and no letter":      "12345",
		"marks and no letter":       "!!! ???",
		"a space that is no letter": "\u00a0\u00a0",
	} {
		if got, ok := cleanDisplayName(raw); ok {
			t.Errorf("%s was taken as %q", name, got)
		}
	}
	for _, good := range []string{"Ada", "Ada L.", "Åsa Öberg", "李雷", "R2-D2"} {
		if got, ok := cleanDisplayName(good); !ok || got != good {
			t.Errorf("%q was refused or changed to %q", good, got)
		}
	}
}

func TestMarksOfDirectionAreStrippedFromANameAndNothingElseIsChanged(t *testing.T) {
	got, ok := cleanDisplayName("\u202eAda\u202c \u200fL.")
	if !ok || got != "Ada L." {
		t.Fatalf("%q %v", got, ok)
	}
}

func TestAnAccountOfTheBackupIsRefusedWithASentenceThatSaysSo(t *testing.T) {
	err := checkAccountKeys(map[string]bool{"acc": true}, []string{"other"})
	if !isKind(err, apperr.KindInvalid) || !strings.Contains(err.Error(), "That account is not in this backup.") {
		t.Fatalf("%v", err)
	}
}

func TestAPersonMatchedHereNeverGetsAGivenNameToo(t *testing.T) {
	b, _ := adaBackup()
	ada := uuid.New()
	_, p := plannerOf(t, b, map[string]uuid.UUID{"acc-ada": ada}, nil)
	p.names = map[string]string{"acc-ada": "Ada L."}
	if got := p.nameOf("u-ada", ""); got != "" {
		t.Fatalf("the name of a matched person was used: %q", got)
	}
	delete(p.people, "acc-ada")
	if got := p.nameOf("u-ada", ""); got != "Ada L." {
		t.Fatalf("an account with only a name lost it: %q", got)
	}
}

func TestAnAccountOfAUserAloneIsClosedToTheImporterAndCounted(t *testing.T) {
	b := testutil.NewConfluenceBackup()
	b.Person("u-ghost", "acc-ghost")
	page := b.Page("Secret", 0, 0, "u-ghost", "<p>x</p>")
	b.Restrict(page, "View", "u-ghost", "")
	x, p := plannerOf(t, b, nil, nil)
	plan, err := p.plan(x.pages[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.restrictions) != 1 || plan.restrictions[0].subject != p.importer || p.counts.unmatched != 1 || p.counts.closedPages != 1 {
		t.Fatalf("%+v, unmatched %d, closed %d", plan.restrictions, p.counts.unmatched, p.counts.closedPages)
	}
}
