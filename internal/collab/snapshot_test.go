// SPDX-License-Identifier: Apache-2.0

package collab

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"
)

// yjsSnapshot is what Yjs writes for writer 1 who typed "abc" and deleted the "b". The test of the
// service (collab/document.test.mjs) and that of the browser hold Yjs to the same bytes.
var yjsSnapshot = []byte{1, 1, 1, 1, 1, 1, 1, 3}

func numbers(list ...uint64) []byte {
	var raw []byte
	for _, n := range list {
		raw = binary.AppendUvarint(raw, n)
	}
	return raw
}

func TestASharedDraftHoldsAnotherOnlyWithEveryChangeAndDeletionOfIt(t *testing.T) {
	for name, c := range map[string]struct {
		whole []byte
		holds bool
	}{
		"the same":                          {yjsSnapshot, true},
		"with more typed":                   {numbers(1, 1, 1, 1, 1, 1, 1, 9), true},
		"with more writers":                 {numbers(1, 1, 1, 1, 1, 2, 5, 2, 1, 3), true},
		"with more deleted":                 {numbers(1, 1, 1, 0, 3, 1, 1, 3), true},
		"with the deletion in two parts":    {numbers(1, 1, 3, 2, 1, 1, 1, 0, 1, 1, 1, 3), true},
		"with less typed":                   {numbers(1, 1, 1, 1, 1, 1, 1, 2), false},
		"without the deletion":              {numbers(0, 1, 1, 3), false},
		"with another deletion before it":   {numbers(1, 1, 1, 0, 1, 1, 1, 3), false},
		"with another deletion after it":    {numbers(1, 1, 1, 2, 1, 1, 1, 3), false},
		"of other writers":                  {numbers(1, 2, 1, 1, 1, 1, 2, 3), false},
		"with the deletion of someone else": {numbers(1, 2, 1, 1, 1, 2, 1, 3, 2, 3), false},
	} {
		holds, err := SnapshotHolds(c.whole, yjsSnapshot)
		if err != nil || holds != c.holds {
			t.Errorf("a shared draft %s: %v, %v", name, holds, err)
		}
	}
	// One draft can list as two deletions what another lists as one.
	if holds, err := SnapshotHolds(numbers(1, 1, 3, 2, 1, 1, 1, 0, 1, 1, 1, 3), numbers(1, 1, 1, 0, 3, 1, 1, 3)); err != nil || !holds {
		t.Errorf("a deletion made in parts: %v, %v", holds, err)
	}
	// A deletion that spans two of the other draft is not in it when there is a hole.
	if holds, err := SnapshotHolds(numbers(1, 1, 2, 0, 1, 2, 1, 1, 1, 3), numbers(1, 1, 1, 0, 3, 1, 1, 3)); err != nil || holds {
		t.Errorf("a hole in what was deleted: %v, %v", holds, err)
	}
}

func TestWhatIsNoSnapshotIsRefused(t *testing.T) {
	for name, raw := range map[string][]byte{
		"nothing":                     {},
		"cut short":                   yjsSnapshot[:7],
		"more than a snapshot":        append(bytes.Clone(yjsSnapshot), 0),
		"no change at all":            numbers(0, 0),
		"a writer who made nothing":   numbers(0, 1, 1, 0),
		"a number past what is exact": numbers(0, 1, 1, 1<<53),
		"a count that is not there":   numbers(1<<50, 1),
		// Yjs lists a writer once. Joining the deletions of one listed over and over takes ever longer.
		"a writer listed twice": numbers(2, 1, 1, 0, 1, 1, 1, 2, 1, 1, 1, 3),
		"too long":              append(numbers(0, MaxSnapshotBytes), bytes.Repeat([]byte{1}, 2*MaxSnapshotBytes)...),
	} {
		if err := CheckSnapshot(raw); !errors.Is(err, ErrSnapshot) {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := SnapshotHolds(yjsSnapshot, raw); !errors.Is(err, ErrSnapshot) {
			t.Errorf("%s, held: %v", name, err)
		}
		if _, err := SnapshotHolds(raw, yjsSnapshot); !errors.Is(err, ErrSnapshot) {
			t.Errorf("%s, holding: %v", name, err)
		}
	}
}
