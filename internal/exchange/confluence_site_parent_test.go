// SPDX-License-Identifier: Apache-2.0

package exchange

import (
	"testing"

	"github.com/kenwerk/kenwerk/internal/confluenceapi"
)

func TestAParentThatCannotBeToldIsNotTheTop(t *testing.T) {
	for name, c := range map[string]struct {
		id, kind string
		closed   bool
	}{
		"the top":                    {"", "", false},
		"a parent named by its kind": {"", "page", true},
		"a number too long to read":  {"1234567890123456789", "page", true},
		"not a number":               {"abc", "folder", true},
		"nought":                     {"0", "page", true},
		"an item that is not there":  {"77", "page", true},
		"an id without a kind":       {"abc", "", true},
	} {
		rec := recordOf(5, "page", &confluenceapi.Content{ParentID: c.id, ParentType: c.kind})
		if got := orphanedRecords([]siteRecord{rec})[5]; got != c.closed {
			t.Errorf("%s: closed %v, want %v", name, got, c.closed)
		}
	}
}

func TestAnEntryOfTheTreeWithoutAParentIsNotTheTop(t *testing.T) {
	r := &siteReader{st: newSiteState(), byID: map[int64]int{}}
	if err := r.addBelow([]byte(`{"id":"5","type":"whiteboard","title":"A board"}`)); err != nil {
		t.Fatal(err)
	}
	if len(r.st.Records) != 1 || !orphanedRecords(r.st.Records)[5] {
		t.Fatalf("%+v", r.st.Records)
	}
}

// Parents that name each other never reach the top, and neither does what hangs below them.
func TestALoopOfParentsAndWhatHangsBelowItIsNotTheTop(t *testing.T) {
	got := orphanedRecords([]siteRecord{{ID: 1, Parent: 2}, {ID: 2, Parent: 1}, {ID: 3, Parent: 1}, {ID: 4}})
	if len(got) != 3 || !got[1] || !got[2] || !got[3] {
		t.Fatalf("%v", got)
	}
}
