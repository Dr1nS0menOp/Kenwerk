// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"net/http"
	"testing"
	"time"
)

// The requests a tool of /mcp makes inside its message are admitted by the class of their route
// (spec 122, PF2f): the message itself already holds a place for saving.

func TestAnInnerSearchTakesThePlacesOfSearchAndIsTurnedAwayWhenTheyAreFull(t *testing.T) {
	a := quickAdmission(20)
	h := newHold()
	inner := a.innerMiddleware(h)
	searches := fill(t, inner, http.MethodGet, "/api/v1/search?q=plan", a.gates[classHeavy].size(), h.in)

	if !refusedWithin(inner, http.MethodGet, "/api/v1/search?q=plan", time.Second) {
		t.Fatal("a search past the share of search was not turned away")
	}
	if refusedWithin(inner, http.MethodGet, "/api/v1/pages/x", 200*time.Millisecond) {
		t.Fatal("reading a page was turned away because searches are many")
	}
	close(h.release)
	searches.Wait()
}

func TestAnInnerSearchLeavesItsPlacesWhenItIsDone(t *testing.T) {
	a := quickAdmission(20)
	handler := a.innerMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	for range 3 * a.gates[classHeavy].size() {
		if rec := answer(handler, http.MethodGet, "/api/v1/search?q=plan"); rec.Code != http.StatusOK {
			t.Fatalf("a search was refused while none was running: %d", rec.Code)
		}
	}
}

func TestAnInnerSaveTakesNoSecondPlaceForSaving(t *testing.T) {
	a := quickAdmission(8)
	h := newHold()
	outer := a.middleware(h)
	messages := fill(t, outer, http.MethodPost, "/mcp", a.gates[classSave].size(), h.in)

	inner := a.innerMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		if rec := answer(inner, method, "/api/v1/pages/x"); rec.Code != http.StatusOK {
			t.Fatalf("an inner %s waited for a second place for saving and got %d", method, rec.Code)
		}
	}
	close(h.release)
	messages.Wait()
}

func TestAnInnerRefusalSaysBusyWithRetryAfterLikeTheOuterOne(t *testing.T) {
	a := quickAdmission(20)
	h := newHold()
	inner := a.innerMiddleware(h)
	searches := fill(t, inner, http.MethodGet, "/api/v1/search?q=plan", a.gates[classHeavy].size(), h.in)

	rec := answer(inner, http.MethodGet, "/api/v1/search?q=plan")
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("got %d, Retry-After %q", rec.Code, rec.Header().Get("Retry-After"))
	}
	close(h.release)
	searches.Wait()
}
