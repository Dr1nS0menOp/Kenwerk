// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

// hookServer is a server with only the counts a node keeps of incoming calls (spec 121, D190).
func hookServer(perNetworkAddress, perNode, perAddress int) *Server {
	return &Server{
		hookCallsByAddress: newLimiter(perNetworkAddress, hookWindow),
		hookCallsAll:       newLimiter(perNode, hookWindow),
		hookCallsByHook:    newLimiter(perAddress, hookWindow),
	}
}

// sendHook sends a call from a network address to a path, through handler.
func sendHook(handler http.HandlerFunc, from, path string) int {
	req := httptest.NewRequest(http.MethodPost, path, nil)
	req = req.WithContext(context.WithValue(req.Context(), ctxClientIP, from))
	req.SetPathValue("address", path[len("/hooks/in/"):])
	rec := httptest.NewRecorder()
	handler(rec, req)
	return rec.Code
}

// A flood from many network addresses is refused by the count of the node, before the database is
// asked anything: what stands behind the counts is never reached.
func TestANodeRefusesAFloodFromManyNetworkAddressesBeforeTheDatabase(t *testing.T) {
	s := hookServer(10, 2, 10)
	reached := 0
	handler := s.hookLimits(func(w http.ResponseWriter, _ *http.Request) {
		reached++
		w.WriteHeader(http.StatusAccepted)
	})
	for i, want := range []int{http.StatusAccepted, http.StatusAccepted, http.StatusTooManyRequests} {
		if got := sendHook(handler, fmt.Sprintf("192.0.2.%d", i+1), "/hooks/in/x"); got != want {
			t.Fatalf("call %d: %d, want %d", i+1, got, want)
		}
	}
	if reached != 2 {
		t.Fatalf("%d calls reached the database", reached)
	}
}

// One network address is refused at its own count, and does not use up the count of the node.
func TestANodeRefusesOneNetworkAddressBeforeItCountsForTheNode(t *testing.T) {
	s := hookServer(1, 2, 10)
	handler := s.hookLimits(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusAccepted) })
	for i, want := range []int{http.StatusAccepted, http.StatusTooManyRequests, http.StatusTooManyRequests} {
		if got := sendHook(handler, "192.0.2.1", "/hooks/in/x"); got != want {
			t.Fatalf("call %d of one address: %d, want %d", i+1, got, want)
		}
	}
	if got := sendHook(handler, "192.0.2.2", "/hooks/in/x"); got != http.StatusAccepted {
		t.Fatalf("another address after a refused flood: %d", got)
	}
}

// The calls of one signed address are counted on the node before the database, whoever sends them,
// and another address keeps its own count. What is no address is refused like any other call.
func TestANodeCountsTheCallsOfOneSignedAddress(t *testing.T) {
	s := hookServer(10, 10, 2)
	reached := 0
	handler := s.signedAddressLimit(func(w http.ResponseWriter, _ *http.Request) {
		reached++
		w.WriteHeader(http.StatusAccepted)
	})
	one := "/hooks/in/0193b5a4-0000-7000-8000-000000000001"
	for i, want := range []int{http.StatusAccepted, http.StatusAccepted, http.StatusTooManyRequests} {
		if got := sendHook(handler, fmt.Sprintf("192.0.2.%d", i+1), one); got != want {
			t.Fatalf("call %d to one address: %d, want %d", i+1, got, want)
		}
	}
	if got := sendHook(handler, "192.0.2.9", "/hooks/in/0193b5a4-0000-7000-8000-000000000002"); got != http.StatusAccepted {
		t.Fatalf("another address: %d", got)
	}
	if got := sendHook(handler, "192.0.2.9", "/hooks/in/0193B5A4-0000-7000-8000-000000000001"); got != http.StatusUnauthorized {
		t.Fatalf("an address written otherwise: %d", got)
	}
	if reached != 3 {
		t.Fatalf("%d calls reached the database", reached)
	}
}
