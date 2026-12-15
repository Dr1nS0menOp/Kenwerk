// SPDX-License-Identifier: Apache-2.0

package permissions

import (
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// The memo is bounded by what it holds, not by how many sets it holds, because a person who may view
// every one of thousands of spaces has a set as big as the installation. spaceMemoEntryLimit bounds
// the sets (a person, or a person with a limited key, is one), spaceMemoIDLimit the ids of all of
// them together (16 bytes each, so about 16 MB), and spaceMemoSetSize the ids of one set: a bigger
// set is not kept, and the search that wants it reads it as before. Past a bound the memo drops what
// expired and, if that is not enough, starts again from empty, as the fact cache does.
const (
	spaceMemoEntryLimit = 10_000
	spaceMemoIDLimit    = 1_000_000
	spaceMemoSetSize    = 10_000
)

// ViewableSpaces are the spaces perm_spaces(person, 'space.view', credential) gives, as search
// narrows by them: All of them, and Active the ones whose status is active.
type ViewableSpaces struct {
	Active []uuid.UUID
	All    []uuid.UUID
}

// SpaceMemo keeps the spaces a person may view between searches of one node, under the
// permission generation that was current when they were read (spec 122, PF2f). It exists only
// to save a statement and its CPU: search uses it to narrow what it picks, and every row it
// returns still passes perm_visible_pages. So a set that is too old can cost a result, never
// show one.
//
// The generation decides, like the fact cache's (ARC-231), but here the database is the one that
// compares: Lookup gives the generation a set was read under, the search statement sends it back
// and the database answers whether it is still the current one, inside the snapshot that reads
// the spaces. That saves the statement that would read the generation alone.
//
// The generation counts accounts, group members, grants and the status of a space. It does not
// count what changes with time, an account that reaches its end date, so every set also ends
// after FactMaxAge. It does not count restrictions of pages either, so a set of hidden pages is
// never kept here: search reads those every time.
type SpaceMemo struct {
	mu      sync.Mutex
	gen     int64
	entries map[string]spaceEntry
	// ids is the number of ids in all the entries, which spaceMemoIDLimit bounds.
	ids int
	// swept is when expired entries were last dropped, so that dropping them costs one pass of the
	// memo in every FactMaxAge and not one in every Keep.
	swept time.Time
	now   func() time.Time
}

type spaceEntry struct {
	spaces ViewableSpaces
	at     time.Time
}

func (e spaceEntry) ids() int { return len(e.spaces.Active) + len(e.spaces.All) }

// NewSpaceMemo makes an empty memo.
func NewSpaceMemo() *SpaceMemo {
	return &SpaceMemo{entries: map[string]spaceEntry{}, now: time.Now}
}

// spaceKey names a person and the spaces their credential is limited to, in any order. No limit
// and a limit of no spaces are different keys, though a credential limited to spaces names at least
// one.
func spaceKey(person uuid.UUID, limit []uuid.UUID) string {
	if limit == nil {
		return person.String() + "|*"
	}
	names := make([]string, len(limit))
	for i, id := range limit {
		names[i] = id.String()
	}
	slices.Sort(names)
	return person.String() + "|" + strings.Join(names, ",")
}

// Lookup gives the set kept for a person and the generation it was kept under. The caller must
// let the database confirm that generation before it relies on the set, and must not change
// what it gets.
func (m *SpaceMemo) Lookup(person uuid.UUID, limit []uuid.UUID) (spaces ViewableSpaces, gen int64, ok bool) {
	key := spaceKey(person, limit)
	m.mu.Lock()
	defer m.mu.Unlock()
	e, found := m.entries[key]
	if !found || m.now().Sub(e.at) >= FactMaxAge {
		return ViewableSpaces{}, 0, false
	}
	return e.spaces, m.gen, true
}

// Keep remembers a set read under gen. Any other generation than the memo's own empties the memo,
// because nothing kept under it can be trusted: a newer one is a change, and an older one is a
// database that was restored. A search that started before a change may thus empty the memo once
// more, which costs a statement and never a wrong answer, since the database compares the
// generation of every search.
func (m *SpaceMemo) Keep(gen int64, person uuid.UUID, limit []uuid.UUID, spaces ViewableSpaces) {
	key, at := spaceKey(person, limit), m.now()
	size := len(spaces.Active) + len(spaces.All)
	fits := size <= spaceMemoSetSize
	var kept spaceEntry
	if fits {
		kept = spaceEntry{spaces: ViewableSpaces{Active: slices.Clone(spaces.Active), All: slices.Clone(spaces.All)}, at: at}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if gen != m.gen {
		m.gen = gen
		m.empty()
	}
	// An older set of this person goes in any case: a newer one that is too big to keep must not
	// leave the older one to be given.
	m.forget(key)
	if !fits {
		return
	}
	m.makeRoom(at, size)
	m.entries[key] = kept
	m.ids += size
}

// makeRoom drops what expired, once in every FactMaxAge and whenever a bound is reached, and then
// everything if a bound is still reached. The caller holds the lock.
func (m *SpaceMemo) makeRoom(at time.Time, size int) {
	full := func() bool { return len(m.entries) >= spaceMemoEntryLimit || m.ids+size > spaceMemoIDLimit }
	if at.Sub(m.swept) >= FactMaxAge || full() {
		m.dropExpired(at)
	}
	if full() {
		m.empty()
	}
}

// empty drops every set. The caller holds the lock.
func (m *SpaceMemo) empty() {
	clear(m.entries)
	m.ids = 0
}

// forget drops one set. The caller holds the lock.
func (m *SpaceMemo) forget(key string) {
	if old, found := m.entries[key]; found {
		m.ids -= old.ids()
		delete(m.entries, key)
	}
}

// dropExpired drops the sets that Lookup would no longer give. The caller holds the lock.
func (m *SpaceMemo) dropExpired(at time.Time) {
	m.swept = at
	for key, e := range m.entries {
		if at.Sub(e.at) >= FactMaxAge {
			m.ids -= e.ids()
			delete(m.entries, key)
		}
	}
}

func (m *SpaceMemo) size() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.entries)
}

func (m *SpaceMemo) idCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.ids
}
