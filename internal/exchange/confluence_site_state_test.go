// SPDX-License-Identifier: Apache-2.0

package exchange

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"testing"
	"time"
)

func spoolWith(t *testing.T, text string) *os.File {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "spool-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	if _, err := f.WriteString(text); err != nil {
		t.Fatal(err)
	}
	return f
}

func inventedState() *siteState {
	st := newSiteState()
	st.SpaceID, st.SpaceKey, st.SpaceName, st.HomeID = "9001", "EXA", "Example space", 101
	st.Phase = phaseDetails
	st.Next = 1
	st.SpoolSize = int64(len("<p>home</p><p>reply</p>"))
	st.Records = []siteRecord{
		{ID: 101, Kind: siteKindPage, Title: "Home", Version: 2, Creator: "acct-a", Author: "acct-b", Body: siteBody{At: 0, Size: 11, Set: true},
			Labels: []string{"kept"}, Files: []siteFile{{ID: 601, Name: "notes.txt", Size: 11, Version: 1, Author: "acct-a"}},
			Comments: []siteComment{{ID: 501, Author: "acct-b", Created: time.Date(2024, 3, 1, 10, 0, 0, 0, time.UTC), Body: siteBody{At: 11, Size: 12, Set: true}}}},
		{ID: 102, Kind: siteKindPage, Parent: 101, Title: "Guide", Version: 1, Restriction: "view"},
		{ID: 301, Kind: siteKindFolder, Title: "A folder", Version: 1},
		{ID: 401, Kind: siteKindWhiteboard, Parent: 101, Title: "A board", Version: 1},
		{ID: 402, Kind: siteKindDatabase, Parent: 101, Title: "A table", Version: 1},
		{ID: 701, Kind: siteKindPost, Title: "News", Version: 1},
	}
	return st
}

func TestASnapshotComesBackAsItWasSaved(t *testing.T) {
	spool := spoolWith(t, "<p>home</p><p>reply</p>")
	st := inventedState()
	body, err := snapshotReader(st, spool)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := io.ReadAll(body)
	if err != nil {
		t.Fatal(err)
	}
	back := spoolWith(t, "")
	got, err := readSnapshot(bytes.NewReader(stored), back)
	if err != nil {
		t.Fatal(err)
	}
	if got.SpaceKey != "EXA" || got.Phase != phaseDetails || got.Next != 1 || len(got.Records) != len(st.Records) {
		t.Fatalf("%+v", got)
	}
	text, _ := io.ReadAll(io.NewSectionReader(back, 0, got.SpoolSize))
	if string(text) != "<p>home</p><p>reply</p>" {
		t.Fatalf("the spool came back as %q", text)
	}
	if got.Records[0].Comments[0].Created != st.Records[0].Comments[0].Created {
		t.Fatalf("the date of a comment changed: %v", got.Records[0].Comments[0].Created)
	}
}

func TestADamagedSnapshotIsRefusedNotTrusted(t *testing.T) {
	spool := spoolWith(t, "<p>home</p><p>reply</p>")
	body, _ := snapshotReader(inventedState(), spool)
	whole, _ := io.ReadAll(body)
	huge := append([]byte(nil), whole...)
	binary.BigEndian.PutUint64(huge, maxSnapshotHeader+1)
	zero := append([]byte(nil), whole...)
	binary.BigEndian.PutUint64(zero, 0)
	for name, damaged := range map[string][]byte{
		"empty":                   {},
		"shorter than its header": whole[:5],
		"a header too large":      huge,
		"a header of nothing":     zero,
		"a state cut short":       whole[:20],
		"a spool cut short":       whole[:len(whole)-3],
		"noise":                   bytes.Repeat([]byte{0xff}, 64),
	} {
		if _, err := readSnapshot(bytes.NewReader(damaged), spoolWith(t, "")); err == nil {
			t.Errorf("%s was read", name)
		}
	}
}

func inventedIndex(t *testing.T) *cfIndex {
	t.Helper()
	return buildSiteIndex(inventedState(), spoolWith(t, "<p>home</p><p>reply</p>"), &unpackBudget{left: 1 << 20})
}

func TestTheIndexOfASiteHoldsItsTreeAndTheNamesOfWhatItDoesNotCarry(t *testing.T) {
	x := inventedIndex(t)
	if x.space.key != "EXA" || x.space.home != 101 {
		t.Fatalf("%+v", x.space)
	}
	// Home, the guide, the folder, the post and the two names that stand for a board and a table.
	if len(x.pages) != 6 {
		t.Fatalf("%d pages", len(x.pages))
	}
	if x.folders != 1 || x.databases != 1 || x.placeholders != 1 {
		t.Fatalf("folders %d, databases %d, placeholders %d", x.folders, x.databases, x.placeholders)
	}
	if !x.items[402].fromSite || x.items[402].placeholder != "database" {
		t.Fatalf("%+v", x.items[402])
	}
}

func TestTheIndexOfASiteHoldsTheCommentsFilesAndBodiesOfAPage(t *testing.T) {
	x := inventedIndex(t)
	if got := x.comments[101]; len(got) != 1 || got[0].id != 501 {
		t.Fatalf("comments: %+v", got)
	}
	if size, ok := x.fileSize(x.files[101][0]); !ok || size != 11 {
		t.Fatalf("file size %d %v", size, ok)
	}
	if body, err := x.bodyOf(x.items[101]); err != nil || body != "<p>home</p>" {
		t.Fatalf("body %q %v", body, err)
	}
	if body, err := x.bodyOf(x.items[501]); err != nil || body != "<p>reply</p>" {
		t.Fatalf("comment %q %v", body, err)
	}
}

func TestARestrictionOfASiteThatNamesNobodyStaysClosed(t *testing.T) {
	x := inventedIndex(t)
	if got := x.restrictions[102]; len(got) != 1 || got[0].kind != "view" || got[0].userKey != "" || got[0].group != "" {
		t.Fatalf("a restriction that names nobody must stay closed: %+v", got)
	}
}

func TestAKindOfItemThatIsNoWordOfTheApiComesInAsAnItem(t *testing.T) {
	for _, kind := range []string{"", "Weird Kind", "<script>", "a/b", string(bytes.Repeat([]byte("a"), 40))} {
		if got := placeholderKind(kind); got != "item" {
			t.Errorf("%q came in as %q", kind, got)
		}
	}
	if got := placeholderKind("whiteboard"); got != "whiteboard" {
		t.Fatalf("%q", got)
	}
}

func TestAnIdThatIsNoNumberOfTheApiIsRefused(t *testing.T) {
	for _, id := range []string{"", "-1", "1e3", "12a", " 12", "9999999999999999999", "٣"} {
		if n, ok := parseID(id); ok {
			t.Errorf("%q was read as %d", id, n)
		}
	}
	if n, ok := parseID("123456789"); !ok || n != 123456789 {
		t.Fatalf("%d %v", n, ok)
	}
}
