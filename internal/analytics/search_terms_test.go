// SPDX-License-Identifier: Apache-2.0

package analytics

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// serviceAt is a service that last saw analytics on.
func serviceAt(now time.Time) *Service {
	s := &Service{}
	s.SetClock(func() time.Time { return now })
	s.counting.Store(true)
	return s
}

func TestASearchIsNotCountedWhileAnalyticsWereLastSeenOff(t *testing.T) {
	s := serviceAt(time.Now())
	s.followSwitch(false, "")
	s.RecordSearch("plan", 1)
	if got := s.terms.take(); len(got) != 0 {
		t.Fatalf("%v were counted while analytics were off", got)
	}
	s.followSwitch(true, "")
	s.RecordSearch("plan", 1)
	if got := s.terms.take(); len(got) != 1 {
		t.Fatalf("%v were counted after analytics were switched on", got)
	}
}

func TestSwitchingAnalyticsOffForgetsWhatWasCountedBefore(t *testing.T) {
	s := serviceAt(time.Now())
	s.RecordSearch("plan", 1)
	s.followSwitch(true, "")
	if got := s.terms.take(); len(got) != 1 {
		t.Fatalf("a change that leaves analytics on dropped the terms: %v", got)
	}
	s.RecordSearch("plan", 1)
	s.followSwitch(false, "")
	if got := s.terms.take(); len(got) != 0 {
		t.Fatalf("%v survived the switch off", got)
	}
}

func TestATermIsCountedUnderTheDayOfTheSearchWhateverTheFlush(t *testing.T) {
	s := serviceAt(time.Date(2026, 12, 14, 23, 59, 0, 0, time.UTC))
	s.RecordSearch("Plan", 1)
	s.SetClock(func() time.Time { return time.Date(2026, 12, 15, 0, 0, 30, 0, time.UTC) })
	s.RecordSearch("plan", 0)
	counts := s.terms.take()
	day := func(d int) termKey { return termKey{day: time.Date(2026, 12, d, 0, 0, 0, 0, time.UTC), term: "plan"} }
	if counts[day(14)] != (termCount{searches: 1}) || counts[day(15)] != (termCount{searches: 1, empty: 1}) {
		t.Fatalf("the counts were %v", counts)
	}
}

func TestATermThatCannotBeCountedIsLeftOut(t *testing.T) {
	s := serviceAt(time.Now())
	for _, text := range []string{"", "   ", string([]byte{0xff, 0xfe}), strings.Repeat("a", maxTermRunes+1)} {
		s.RecordSearch(text, 1)
	}
	if got := s.terms.take(); len(got) != 0 {
		t.Fatalf("%v were counted", got)
	}
}

func TestAFloodOfDifferentTermsCannotGrowTheMemoryButKnownTermsStillCount(t *testing.T) {
	s := serviceAt(time.Now())
	s.RecordSearch("known", 1)
	for i := range 2 * maxPendingTerms {
		s.RecordSearch(fmt.Sprintf("term %d", i), 1)
	}
	s.RecordSearch("known", 1)
	counts := s.terms.take()
	if len(counts) != maxPendingTerms {
		t.Fatalf("%d terms are held, the bound is %d", len(counts), maxPendingTerms)
	}
	if got := counts[termKey{day: s.today(), term: "known"}]; got.searches != 2 {
		t.Fatalf("a term already counted stopped counting: %v", got)
	}
}

func TestTermsPutBackAddToWhatWasCountedSinceAndKeepTheBound(t *testing.T) {
	s := serviceAt(time.Now())
	s.RecordSearch("plan", 0)
	back := s.terms.take()
	s.RecordSearch("plan", 1)
	s.terms.putBack(back)
	got := s.terms.take()[termKey{day: s.today(), term: "plan"}]
	if got != (termCount{searches: 2, empty: 1}) {
		t.Fatalf("the counts were %v", got)
	}
	flood := map[termKey]termCount{}
	for i := range 2 * maxPendingTerms {
		flood[termKey{day: s.today(), term: fmt.Sprint(i)}] = termCount{searches: 1}
	}
	s.terms.putBack(flood)
	if n := len(s.terms.take()); n != maxPendingTerms {
		t.Fatalf("%d terms are held, the bound is %d", n, maxPendingTerms)
	}
}
