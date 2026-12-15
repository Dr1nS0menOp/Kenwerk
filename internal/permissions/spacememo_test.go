// SPDX-License-Identifier: Apache-2.0

package permissions

import (
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
)

func memoWithClock() (*SpaceMemo, *time.Time) {
	m := NewSpaceMemo()
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	m.now = func() time.Time { return now }
	return m, &now
}

func someSpaces() ViewableSpaces {
	active, archived := uuid.New(), uuid.New()
	return ViewableSpaces{Active: []uuid.UUID{active}, All: []uuid.UUID{active, archived}}
}

func TestAKeptSetOfSpacesComesBackUnderItsGeneration(t *testing.T) {
	m, _ := memoWithClock()
	person, spaces := uuid.New(), someSpaces()
	if _, _, ok := m.Lookup(person, nil); ok {
		t.Fatal("an empty memo knew a person")
	}
	m.Keep(7, person, nil, spaces)
	got, gen, ok := m.Lookup(person, nil)
	if !ok || gen != 7 || len(got.All) != 2 || len(got.Active) != 1 {
		t.Fatalf("kept under 7: %+v, generation %d, found %v", got, gen, ok)
	}
}

func TestASetOfSpacesIsKeptPerPersonAndPerLimitOfTheCredential(t *testing.T) {
	m, _ := memoWithClock()
	person, other, inside, outside := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	m.Keep(1, person, nil, someSpaces())
	if _, _, ok := m.Lookup(other, nil); ok {
		t.Fatal("another person read it")
	}
	if _, _, ok := m.Lookup(person, []uuid.UUID{inside}); ok {
		t.Fatal("a credential limited to a space read the set of a credential without a limit")
	}
	m.Keep(1, person, []uuid.UUID{inside, outside}, ViewableSpaces{All: []uuid.UUID{inside}})
	// The same limit in another order is the same limit.
	if got, _, ok := m.Lookup(person, []uuid.UUID{outside, inside}); !ok || len(got.All) != 1 {
		t.Fatalf("the same limit, written in another order: %+v %v", got, ok)
	}
	if _, _, ok := m.Lookup(person, []uuid.UUID{inside}); ok {
		t.Fatal("a narrower limit read the set of a wider one")
	}
}

// The database compares the generation of every search with its own, so whichever generation the
// memo names is safe; what matters is that a set is never given under a generation it was not read
// under, and that the memo follows the database when its generation goes down, as after a restore.
func TestAGenerationThatDiffersEmptiesTheMemoWhicheverWayItMoved(t *testing.T) {
	m, _ := memoWithClock()
	person := uuid.New()
	m.Keep(5, person, nil, someSpaces())
	m.Keep(4, uuid.New(), nil, someSpaces())
	if _, gen, ok := m.Lookup(person, nil); ok {
		t.Fatalf("a set read under 5 was given after the memo moved to 4, with generation %d", gen)
	}
	other := uuid.New()
	m.Keep(6, other, nil, someSpaces())
	if _, _, ok := m.Lookup(person, nil); ok {
		t.Fatal("a newer generation still held what was kept before it")
	}
	if _, gen, ok := m.Lookup(other, nil); !ok || gen != 6 {
		t.Fatalf("the set kept under 6 was not given under 6: %d, %v", gen, ok)
	}
}

func TestNoLimitAndALimitOfNoSpaceAreDifferentKeys(t *testing.T) {
	m, _ := memoWithClock()
	person := uuid.New()
	m.Keep(1, person, nil, someSpaces())
	if _, _, ok := m.Lookup(person, []uuid.UUID{}); ok {
		t.Fatal("a credential limited to no space was given the set of one without a limit")
	}
	m.Keep(1, person, []uuid.UUID{}, ViewableSpaces{})
	if got, _, ok := m.Lookup(person, nil); !ok || len(got.All) != 2 {
		t.Fatalf("a set of no spaces replaced the set of one without a limit: %+v", got)
	}
}

func manySpaces(n int) ViewableSpaces {
	ids := make([]uuid.UUID, n)
	for i := range ids {
		ids[i] = uuid.UUID{byte(i), byte(i >> 8), byte(i >> 16)}
	}
	return ViewableSpaces{Active: ids, All: ids}
}

func TestTheMemoIsBoundedByTheIdsItHoldsNotOnlyByItsSets(t *testing.T) {
	m, _ := memoWithClock()
	setSize := spaceMemoSetSize / 2
	for range 2*spaceMemoIDLimit/(2*setSize) + 2 {
		m.Keep(1, uuid.New(), nil, manySpaces(setSize))
		if n := m.idCount(); n > spaceMemoIDLimit {
			t.Fatalf("the memo holds %d ids, over its limit of %d", n, spaceMemoIDLimit)
		}
	}
	if m.size() == 0 {
		t.Fatal("the memo kept nothing")
	}
}

func TestASetOverTheLimitOfOneSetIsNotKept(t *testing.T) {
	m, _ := memoWithClock()
	person := uuid.New()
	m.Keep(1, person, nil, manySpaces(spaceMemoSetSize+1))
	if _, _, ok := m.Lookup(person, nil); ok || m.size() != 0 || m.idCount() != 0 {
		t.Fatalf("a set over the limit was kept: %d sets, %d ids", m.size(), m.idCount())
	}
	m.Keep(1, person, nil, manySpaces(spaceMemoSetSize/2))
	if _, _, ok := m.Lookup(person, nil); !ok {
		t.Fatal("a set within the limit was not kept")
	}
	m.Keep(1, person, nil, manySpaces(spaceMemoSetSize+1))
	if _, _, ok := m.Lookup(person, nil); ok {
		t.Fatal("an older, smaller set of the person stayed after a newer one was too big to keep")
	}
}

func TestExpiredSetsAreDroppedWhenSomethingIsKept(t *testing.T) {
	m, now := memoWithClock()
	for range 5 {
		m.Keep(1, uuid.New(), nil, someSpaces())
	}
	*now = now.Add(FactMaxAge)
	m.Keep(1, uuid.New(), nil, someSpaces())
	if n := m.size(); n != 1 {
		t.Fatalf("%d sets after the five old ones expired and one was kept; expired sets are never read, so they must not be held", n)
	}
	if n := m.idCount(); n != 3 {
		t.Fatalf("the count of ids is %d, not that of the one set that is held", n)
	}
}

func TestAKeptSetOutlivesNeitherItsAgeNorTheLimit(t *testing.T) {
	m, now := memoWithClock()
	person := uuid.New()
	m.Keep(1, person, nil, someSpaces())
	*now = now.Add(FactMaxAge - time.Second)
	if _, _, ok := m.Lookup(person, nil); !ok {
		t.Fatal("a set was dropped before its age")
	}
	*now = now.Add(time.Second)
	if _, _, ok := m.Lookup(person, nil); ok {
		t.Fatal("a set outlived its age, which is what bounds a change that no trigger counts, such as an account that expires")
	}
	for range spaceMemoEntryLimit + 1 {
		m.Keep(1, uuid.New(), nil, someSpaces())
	}
	if n := m.size(); n > spaceMemoEntryLimit {
		t.Fatalf("the memo holds %d sets, over its limit of %d", n, spaceMemoEntryLimit)
	}
}

// A search narrows what it picks with the ids it got and may reorder them, so what it keeps must be
// a copy.
func TestASetTheCallerChangesAfterKeepingItIsKeptAsItWas(t *testing.T) {
	m, _ := memoWithClock()
	person, kept := uuid.New(), someSpaces()
	want := slices.Clone(kept.All)
	m.Keep(1, person, nil, kept)
	kept.All[0], kept.Active[0] = uuid.Nil, uuid.Nil
	got, _, ok := m.Lookup(person, nil)
	if !ok || !slices.Equal(got.All, want) || slices.Contains(got.Active, uuid.Nil) {
		t.Fatalf("the memo followed the slice of the caller: %+v", got)
	}
}

func TestWhatALookupGaveIsNotChangedByLaterKeeps(t *testing.T) {
	m, _ := memoWithClock()
	person, kept := uuid.New(), someSpaces()
	m.Keep(1, person, nil, kept)
	got, _, _ := m.Lookup(person, nil)
	m.Keep(2, person, nil, ViewableSpaces{})
	if len(got.All) != 2 {
		t.Fatal("a set that was handed out changed under the reader")
	}
}
