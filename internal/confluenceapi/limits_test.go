// SPDX-License-Identifier: Apache-2.0

package confluenceapi

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/outward"
)

// The limits of a read of a site: how long a pause may be, how many may follow each other, and how far
// a list is followed. A site is not trusted to keep any of them.

func TestAHugeRetryAfterIsHeldToTheLongestPause(t *testing.T) {
	farDate := time.Date(9999, time.December, 31, 0, 0, 0, 0, time.UTC).Format(http.TimeFormat)
	for _, value := range []string{"99999999999", "9223372036854775807", "3000000000", farDate} {
		t.Run(value, func(t *testing.T) {
			h := newHarness(t, withHeader(status(429), "Retry-After", value), ok(`{"id":"1"}`))
			start := h.clock.Now()
			if _, err := h.get(CallPages); err != nil {
				t.Fatal(err)
			}
			waited := h.clock.Now().Sub(start)
			if waited > longestPause+time.Second || waited < longestPause-time.Second {
				t.Fatalf("waited %v for a Retry-After of %s, want the longest pause of %v", waited, value, longestPause)
			}
		})
	}
}

func TestANegativeRetryAfterIsNotObeyedAndTheDoublingWaitApplies(t *testing.T) {
	h := newHarness(t, withHeader(status(429), "Retry-After", "-5"), ok(`{"id":"1"}`))
	start := h.clock.Now()
	if _, err := h.get(CallPages); err != nil {
		t.Fatal(err)
	}
	if waited := h.clock.Now().Sub(start); waited < firstPause-time.Second || waited > firstPause+time.Second {
		t.Fatalf("waited %v for a negative Retry-After, want about %v", waited, firstPause)
	}
}

func TestASiteThatKeepsAskingForPausesStopsTheReadAndItCanGoOnLater(t *testing.T) {
	replies := make([]reply, 0, pausesInARow+2)
	for range pausesInARow + 1 {
		replies = append(replies, withHeader(status(429), "Retry-After", "1"))
	}
	replies = append(replies, ok(`{"id":"1"}`))
	h := newHarness(t, replies...)
	_, err := h.get(CallPages)
	e := wantClass(t, err, ClassTooManyPauses)
	if !e.Stops() || !e.Resumable() {
		t.Fatalf("the read of a site that never stops asking for pauses does not stop, resumably: %v", e)
	}
	if h.site.asked() != pausesInARow+1 {
		t.Fatalf("%d calls were made, want %d", h.site.asked(), pausesInARow+1)
	}
}

func TestAnAnswerBetweenPausesStartsTheCountOfPausesAgain(t *testing.T) {
	var replies []reply
	for range 2 {
		for range pausesInARow {
			replies = append(replies, withHeader(status(429), "Retry-After", "1"))
		}
		replies = append(replies, ok(`{"id":"1"}`))
	}
	h := newHarness(t, replies...)
	for i := range 2 {
		if _, err := h.get(CallPages); err != nil {
			t.Fatalf("read %d: %v", i, err)
		}
	}
}

// listOf answers the pages of a list: each names the cursor of the next, from the cursors given, and
// the last names none.
func listOf(cursors ...string) []reply {
	replies := make([]reply, 0, len(cursors)+1)
	for _, next := range cursors {
		link := ""
		if next != "" {
			link = `"next":"/wiki/api/v2/pages?cursor=` + next + `"`
		}
		replies = append(replies, ok(`{"results":[{"id":"1"}],"_links":{`+link+`}}`))
	}
	return replies
}

func eachOf(h *harness, from string) (pages int, err error) {
	err = h.c.Each(context.Background(), CallPages, V2+"/pages", url.Values{}, from, func([]json.RawMessage, string) error {
		pages++
		return nil
	})
	return pages, err
}

func TestAListThatNamesACursorItHadAlreadyIsStoppedAsHostile(t *testing.T) {
	for name, cursors := range map[string][]string{
		"the same cursor again": {"a", "a"},
		"an earlier cursor":     {"a", "b", "c", "a"},
	} {
		t.Run(name, func(t *testing.T) {
			replies := listOf(cursors...)
			replies = append(replies, listOf("", "")...)
			h := newHarness(t, replies...)
			pages, err := eachOf(h, "")
			e := wantClass(t, err, ClassHostile)
			if e.Stops() {
				t.Fatalf("a list that loops is a warning about that list, as for any answer that is no use: %v", e)
			}
			if pages > len(cursors) {
				t.Fatalf("%d pages were read of a list that loops after %d", pages, len(cursors))
			}
		})
	}
}

func TestAListThatNamesTheCursorItWasStartedFromIsStoppedAsHostile(t *testing.T) {
	h := newHarness(t, append(listOf("start"), listOf("")...)...)
	if _, err := eachOf(h, "start"); err == nil {
		t.Fatal("a list that leads back to where the read began was followed")
	}
}

func TestAListIsFollowedNoFurtherThanItsPageLimit(t *testing.T) {
	cursors := make([]string, 0, maxPagesPerList+5)
	for i := range maxPagesPerList + 5 {
		cursors = append(cursors, "c"+strconv.Itoa(i))
	}
	h := newHarness(t, listOf(cursors...)...)
	pages, err := eachOf(h, "")
	wantClass(t, err, ClassHostile)
	if pages != maxPagesPerList {
		t.Fatalf("%d pages were read, want the limit of %d", pages, maxPagesPerList)
	}
}

func TestAListWithManyPagesUnderTheLimitIsReadToItsEnd(t *testing.T) {
	cursors := make([]string, 0, 60)
	for i := range 59 {
		cursors = append(cursors, "c"+strconv.Itoa(i))
	}
	cursors = append(cursors, "")
	h := newHarness(t, listOf(cursors...)...)
	if pages, err := eachOf(h, ""); err != nil || pages != 60 {
		t.Fatalf("%d pages, %v", pages, err)
	}
}

func TestADialRefusalNamesNoAddressInItsSentence(t *testing.T) {
	cause := fmt.Errorf("Get %q: dial tcp 10.9.8.7:443: %w", "https://site.example.com/wiki?token=secret", outward.ErrRefused)
	h := newHarness(t, reply{err: cause})
	_, err := h.get(CallPages)
	e := wantClass(t, err, ClassRefused)
	for _, leaked := range []string{"10.9.8.7", "site.example.com", "secret", "dial"} {
		if strings.Contains(e.Error(), leaked) {
			t.Fatalf("the sentence of a refusal holds %q: %s", leaked, e.Error())
		}
	}
	if !strings.Contains(e.Error(), "does not call that address") {
		t.Fatalf("the refusal has no sentence of its own: %s", e.Error())
	}
}

func TestASecretPrintsAsNothingInAnyFormat(t *testing.T) {
	secret := Secret(testToken)
	type holder struct{ Token Secret }
	encoded, err := json.Marshal(holder{Token: secret})
	if err != nil {
		t.Fatal(err)
	}
	for _, got := range []string{
		secret.String(), secret.GoString(), slog.AnyValue(secret).Resolve().String(), string(encoded),
		fmt.Sprintf("%v %+v %#v %s %q %x", secret, secret, secret, secret, secret, secret),
		fmt.Sprintf("%v %+v %#v", holder{Token: secret}, holder{Token: secret}, holder{Token: secret}),
	} {
		if strings.Contains(got, testToken) || strings.Contains(got, fmt.Sprintf("%x", testToken)) {
			t.Fatalf("a secret prints as %q", got)
		}
	}
	if secret.Reveal() != testToken {
		t.Fatal("a secret does not give its value back to the code that asks for it")
	}
}

// A list says what it holds, also when that is nothing. An answer that does not is no answer to a
// list, and not the end of one.
func TestAnAnswerWithoutTheListItWasAskedForIsNoEndOfTheList(t *testing.T) {
	for _, body := range []string{`{}`, `{"results":null}`, `{"_links":{}}`, `{"message":"try later"}`} {
		h := newHarness(t, ok(body))
		pages, err := eachOf(h, "")
		wantClass(t, err, ClassHostile)
		if pages != 0 {
			t.Fatalf("%s: handled %d pages", body, pages)
		}
	}
	h := newHarness(t, ok(`{"results":[],"_links":{}}`))
	if pages, err := eachOf(h, ""); err != nil || pages != 1 {
		t.Fatal(pages, err)
	}
}
