// SPDX-License-Identifier: Apache-2.0

package confluenceapi

import (
	"context"
	"errors"
	"testing"
)

// A call is tried again after a pause the site asked for, which can be ten minutes long: whoever uses
// the client may no longer want the call by then, and is asked before each one.

var errNoLongerWanted = errors.New("the caller does not want the call any more")

func TestTheClientStopsBeforeARetryWhenItsCallerNoLongerWantsTheCall(t *testing.T) {
	replies := []reply{}
	for range 6 {
		replies = append(replies, withHeader(status(429), "Retry-After", "1"))
	}
	h := newHarness(t, append(replies, ok(`{"id":"1"}`))...)
	asked := 0
	h.c.BeforeRetry(func(context.Context) error {
		asked++
		if asked == 3 {
			return errNoLongerWanted
		}
		return nil
	})
	_, err := h.get(CallPages)
	if !errors.Is(err, errNoLongerWanted) {
		t.Fatalf("the read went on after its caller stopped it: %v", err)
	}
	if h.site.asked() != 3 {
		t.Fatalf("%d calls were made with the credential, want 3: none after the caller said stop", h.site.asked())
	}
}

func TestTheClientAsksItsCallerBeforeATransientRetryToo(t *testing.T) {
	h := newHarness(t, status(502), status(502), ok(`{"id":"1"}`))
	asked := 0
	h.c.BeforeRetry(func(context.Context) error { asked++; return nil })
	if _, err := h.get(CallPages); err != nil {
		t.Fatal(err)
	}
	if asked != 2 {
		t.Fatalf("the caller was asked %d times, want once before each of the two retries", asked)
	}
}

func TestTheClientDoesNotAskItsCallerBeforeTheFirstCall(t *testing.T) {
	h := newHarness(t, ok(`{"id":"1"}`))
	h.c.BeforeRetry(func(context.Context) error { t.Fatal("asked before the first call"); return nil })
	if _, err := h.get(CallPages); err != nil {
		t.Fatal(err)
	}
}
