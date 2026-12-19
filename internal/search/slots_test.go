// SPDX-License-Identifier: Apache-2.0

package search

import (
	"context"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/db"
)

// oneSlot is a service whose every class has one slot and the same short patience.
func oneSlot(patience time.Duration) *Service {
	budgets := map[db.Class]budget{}
	for _, class := range db.Classes() {
		budgets[class] = budget{slots: make(chan struct{}, 1), patience: patience}
	}
	return &Service{budgets: budgets}
}

func TestASearchThatFindsNoSlotHearsThatItIsBusy(t *testing.T) {
	s := oneSlot(time.Millisecond)
	leave, err := s.enter(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.enter(context.Background())
	if e, ok := apperr.As(err); !ok || e.Kind != apperr.KindBusy {
		t.Fatalf("the second search: %v", err)
	}
	leave()
	if _, err := s.enter(context.Background()); err != nil {
		t.Fatalf("after the first left: %v", err)
	}
}

func TestASearchThatIsCancelledStopsWaiting(t *testing.T) {
	s := oneSlot(time.Hour)
	if _, err := s.enter(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.enter(ctx); err == nil {
		t.Fatal("a cancelled search kept waiting")
	}
}

// Rule actions search from the background, in the class of the work that runs them. The searches of
// people and those of rules each have slots of their own, so neither makes the other busy.
func TestSearchesInTheBackgroundAndOfPeopleDoNotShareSlots(t *testing.T) {
	people := context.Background()
	for _, class := range []db.Class{db.Events, db.Work} {
		background := db.WithClass(context.Background(), class)
		s := oneSlot(time.Millisecond)
		if _, err := s.enter(background); err != nil {
			t.Fatal(err)
		}
		if _, err := s.enter(people); err != nil {
			t.Errorf("a search in %s made a search of a person busy: %v", class, err)
		}
		s = oneSlot(time.Millisecond)
		if _, err := s.enter(people); err != nil {
			t.Fatal(err)
		}
		if _, err := s.enter(background); err != nil {
			t.Errorf("a search of a person made a search in %s busy: %v", class, err)
		}
	}
}

// Work that no class names counts as the work of people, as it does for the pools.
func TestASearchWithoutAClassUsesTheSlotsOfPeople(t *testing.T) {
	s := oneSlot(time.Millisecond)
	if _, err := s.enter(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.enter(db.WithClass(context.Background(), db.Requests)); err == nil {
		t.Fatal("a search of the class of people had a slot of its own")
	}
}

// A slot goes back to the budget it was taken from, however the search was classed.
func TestASlotGoesBackToTheBudgetItCameFrom(t *testing.T) {
	s := oneSlot(time.Millisecond)
	background := db.WithClass(context.Background(), db.Work)
	leave, err := s.enter(background)
	if err != nil {
		t.Fatal(err)
	}
	leave()
	if _, err := s.enter(background); err != nil {
		t.Fatalf("the slot did not come back: %v", err)
	}
	if got := len(s.budgets[db.Requests].slots); got != 0 {
		t.Fatalf("a search in the background held %d slots of people", got)
	}
}

// Each class gets a quarter of the connections of its own pool, and at least one slot. Nobody watches
// a search in the background, so it waits longer for a slot than a person does.
func TestTheSlotsOfEachClassFollowItsPool(t *testing.T) {
	size := map[db.Class]int{db.Requests: 20, db.Order: 2, db.Events: 6, db.Work: 11}
	budgets := budgetsFor(func(class db.Class) int { return size[class] })
	want := map[db.Class]int{db.Requests: 5, db.Order: 1, db.Events: 1, db.Work: 2}
	for class, slots := range want {
		if got := cap(budgets[class].slots); got != slots {
			t.Errorf("%s has %d slots, want %d", class, got, slots)
		}
	}
	if budgets[db.Requests].patience != slotPatience {
		t.Errorf("a person waits %s for a slot, want %s", budgets[db.Requests].patience, slotPatience)
	}
	for _, class := range []db.Class{db.Events, db.Work} {
		if budgets[class].patience <= slotPatience {
			t.Errorf("a search in %s waits %s, no longer than a person", class, budgets[class].patience)
		}
	}
}

func TestEveryClassOfWorkHasASlotBudget(t *testing.T) {
	budgets := budgetsFor(func(db.Class) int { return 4 })
	for _, class := range db.Classes() {
		if budgets[class].slots == nil {
			t.Errorf("%s has no slots", class)
		}
	}
}
