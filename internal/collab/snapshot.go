// SPDX-License-Identifier: Apache-2.0

package collab

import (
	"cmp"
	"encoding/binary"
	"errors"
	"slices"
)

// MaxSnapshotBytes bounds a snapshot. A browser and the service leave out a larger one.
const MaxSnapshotBytes = 256 << 10

// maxClock is the largest whole number a browser counts to exactly.
const maxClock = 1<<53 - 1

// ErrSnapshot says that bytes are not the snapshot of a shared draft that holds anything.
var ErrSnapshot = errors.New("collab: not a snapshot of a shared draft")

// span is a run of changes of one writer, from its first up to and without end.
type span struct{ start, end uint64 }

// snapshot is which changes a shared draft holds, as Yjs writes it (encodeSnapshot, version 1):
// how many each writer made, and which of all of them were deleted since. It holds no text.
type snapshot struct {
	made    map[uint64]uint64
	deleted map[uint64][]span
}

// CheckSnapshot refuses bytes that SnapshotHolds cannot compare.
func CheckSnapshot(raw []byte) error {
	_, err := readSnapshot(raw)
	return err
}

// SnapshotHolds says whether a shared draft holds everything another one held: every change made
// and every change deleted there. Two shared drafts that were filled apart never hold each other,
// because every browser counts its changes under a number of its own.
func SnapshotHolds(whole, part []byte) (bool, error) {
	w, err := readSnapshot(whole)
	if err != nil {
		return false, err
	}
	p, err := readSnapshot(part)
	if err != nil {
		return false, err
	}
	for writer, count := range p.made {
		if w.made[writer] < count {
			return false, nil
		}
	}
	for writer, spans := range p.deleted {
		if !covers(w.deleted[writer], spans) {
			return false, nil
		}
	}
	return true, nil
}

// covers says whether every one of spans lies within one of joined, which joinSpans made.
func covers(joined, spans []span) bool {
	for _, s := range spans {
		// The only one it can lie in is the last that does not start after it.
		after, _ := slices.BinarySearchFunc(joined, s.start+1, func(j span, start uint64) int { return cmp.Compare(j.start, start) })
		if after == 0 || joined[after-1].end < s.end {
			return false
		}
	}
	return true
}

// joinSpans sorts spans and joins those that touch, so one span is never covered by two.
func joinSpans(spans []span) []span {
	slices.SortFunc(spans, func(a, b span) int { return cmp.Compare(a.start, b.start) })
	var joined []span
	for _, s := range spans {
		if last := len(joined) - 1; last >= 0 && s.start <= joined[last].end {
			joined[last].end = max(joined[last].end, s.end)
			continue
		}
		joined = append(joined, s)
	}
	return joined
}

func readSnapshot(raw []byte) (snapshot, error) {
	if len(raw) > MaxSnapshotBytes {
		return snapshot{}, ErrSnapshot
	}
	r := numberReader{rest: raw}
	var s snapshot
	s.deleted = r.deleted() // comes first in the bytes
	s.made = r.made()
	// An empty snapshot would be held by every shared draft.
	if r.failed || len(r.rest) > 0 || len(s.made) == 0 {
		return snapshot{}, ErrSnapshot
	}
	return s, nil
}

// numberReader reads the numbers Yjs writes. After the first that is not one it only fails.
type numberReader struct {
	rest   []byte
	failed bool
}

func (r *numberReader) next() uint64 {
	n, size := binary.Uvarint(r.rest)
	if r.failed || size <= 0 || n > maxClock {
		r.failed = true
		return 0
	}
	r.rest = r.rest[size:]
	return n
}

// deleted reads the deleted changes of each writer. Yjs lists a writer once; sorting the changes of
// one again for every time it is listed would take ever longer.
func (r *numberReader) deleted() map[uint64][]span {
	deleted := map[uint64][]span{}
	for writers := r.next(); writers > 0 && !r.failed; writers-- {
		writer := r.next()
		if _, listed := deleted[writer]; listed {
			r.failed = true
			break
		}
		var spans []span
		for count := r.next(); count > 0 && !r.failed; count-- {
			start := r.next()
			spans = append(spans, span{start: start, end: start + r.next()})
		}
		deleted[writer] = joinSpans(spans)
	}
	return deleted
}

// made reads how many changes each writer made, without a writer who made none.
func (r *numberReader) made() map[uint64]uint64 {
	made := map[uint64]uint64{}
	for writers := r.next(); writers > 0 && !r.failed; writers-- {
		writer := r.next()
		if count := r.next(); count > 0 {
			made[writer] = count
		}
	}
	return made
}
