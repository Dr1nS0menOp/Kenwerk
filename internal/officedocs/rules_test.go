// SPDX-License-Identifier: Apache-2.0

package officedocs

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestALockIsShortPrintableText(t *testing.T) {
	for value, want := range map[string]bool{
		"":                        false,
		"lock-1 {a}":              true,
		strings.Repeat("x", 1024): true,
		strings.Repeat("x", 1025): false,
		"two\r\nlines":            false,
		"caf\u00e9":               false,
		"tab\there":               false,
		"\x7f":                    false,
	} {
		if got := validLock(value); got != want {
			t.Errorf("%.20q: %v, want %v", value, got, want)
		}
	}
}

func TestASaveMeetsTheLockAndTheVersionThatHold(t *testing.T) {
	const now, before = "2026-12-21T10:00:00.000002Z", "2026-12-21T10:00:00.000001Z"
	for name, c := range map[string]struct {
		in       SaveRequest
		held     string
		conflict bool
		changed  bool
	}{
		"its lock and the version it read":      {in: SaveRequest{Lock: "a", LoadedStamp: now}, held: "a"},
		"another lock":                          {in: SaveRequest{Lock: "b", LoadedStamp: now}, held: "a", conflict: true},
		"no lock while one holds":               {in: SaveRequest{LoadedStamp: now}, held: "a", conflict: true},
		"its lock and an older version":         {in: SaveRequest{Lock: "a", LoadedStamp: before}, held: "a", changed: true},
		"its lock and a person who overwrites":  {in: SaveRequest{Lock: "a"}, held: "a"},
		"a lock that ran out, nothing changed":  {in: SaveRequest{Lock: "a", LoadedStamp: now}},
		"a lock that ran out, the file changed": {in: SaveRequest{Lock: "a", LoadedStamp: before}, changed: true},
		"overwriting without a lock that holds": {in: SaveRequest{Lock: "a"}, changed: true},
		"nothing said about lock or version":    {in: SaveRequest{}, changed: true},
	} {
		err := c.in.conflictWith(c.held, now)
		var conflict *LockConflict
		if errors.As(err, &conflict) != c.conflict || errors.Is(err, ErrChanged) != c.changed {
			t.Errorf("%s: %v", name, err)
		}
		if c.conflict && conflict.Held != c.held {
			t.Errorf("%s: the answer names %q, want the lock that holds", name, conflict.Held)
		}
	}
}

func TestStampsOfTwoVersionsStoredAfterEachOtherDiffer(t *testing.T) {
	at := time.Date(2026, 12, 21, 11, 0, 0, 1000, time.FixedZone("", 3600))
	if got := Stamp(at); got != "2026-12-21T10:00:00.000001Z" {
		t.Fatalf("stamp %s", got)
	}
}

func TestRefusalsPastTheirNumberWaitForTheNextMinute(t *testing.T) {
	b, start, person := newRefusalBudget(2), time.Now(), uuid.New()
	for i := range 3 {
		if got := b.take(person, start.Add(time.Duration(i)*time.Second)); got != i+1 {
			t.Fatalf("refusal %d is counted as %d", i+1, got)
		}
	}
	if b.take(uuid.New(), start) != 1 || b.take(uuid.Nil, start) != 1 {
		t.Fatal("the refusals of one person used up those of another")
	}
	if b.take(person, start.Add(time.Minute)) != 1 {
		t.Fatal("the next minute did not start a new number")
	}
}

func TestWhatTheAuditLogLeavesOutIsCountedOncePerPerson(t *testing.T) {
	b, start, busy, quiet := newRefusalBudget(2), time.Now(), uuid.New(), uuid.New()
	for range 5 {
		b.take(busy, start)
	}
	b.take(quiet, start)
	if early := b.leftOut(start.Add(59 * time.Second)); len(early) != 0 {
		t.Fatalf("counted before the minute was over: %v", early)
	}
	if got := b.leftOut(start.Add(time.Minute)); len(got) != 1 || got[busy] != 3 {
		t.Fatalf("left out: %v, want 3 of one person", got)
	}
	if again := b.leftOut(start.Add(2 * time.Minute)); len(again) != 0 {
		t.Fatalf("counted twice: %v", again)
	}
	// A refusal that starts the next minute keeps the count of the one before.
	for range 3 {
		b.take(busy, start.Add(3*time.Minute))
	}
	b.take(quiet, start.Add(4*time.Minute))
	if got := b.leftOut(start.Add(4 * time.Minute)); got[busy] != 1 {
		t.Fatalf("left out after the minute turned: %v", got)
	}
	for range 4 {
		b.take(busy, start.Add(5*time.Minute))
	}
	if got := b.close(); got[busy] != 2 {
		t.Fatalf("a node that stops leaves out %v", got)
	}
}

func TestATriedNameIsKeptShortAndPlain(t *testing.T) {
	for name, want := range map[string]string{
		"0197-v2":                 "0197-v2",
		"a\x00b\nc":               "a%00b%0Ac",
		strings.Repeat("x", 1000): strings.Repeat("x", 64),
		strings.Repeat("\n", 64):  strings.Repeat("%0A", 21) + "%",
	} {
		if got := triedName(name); got != want {
			t.Errorf("%.20q is kept as %q, want %q", name, got, want)
		}
	}
}
