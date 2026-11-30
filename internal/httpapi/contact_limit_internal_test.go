// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"testing"
	"time"
)

// The flood limit of messages to the administrators (spec 107, D7).

func contactLimits(perPerson, perInstance int) *Server {
	return &Server{contactByPerson: newLimiter(perPerson, time.Hour), contactAll: newLimiter(perInstance, time.Hour)}
}

func TestAPersonWhoFloodsDoesNotUseUpTheInstance(t *testing.T) {
	s := contactLimits(1, 2)
	if !s.allowContact("anna") {
		t.Fatal("the first message was refused")
	}
	for range 5 {
		if s.allowContact("anna") {
			t.Fatal("a second message of one person went")
		}
	}
	if !s.allowContact("bram") {
		t.Fatal("a flood of one person used up the instance")
	}
	if s.allowContact("carl") {
		t.Fatal("the instance took more than its limit")
	}
}

func TestAPersonRefusedByTheInstanceKeepsTheirOwnCount(t *testing.T) {
	s := contactLimits(1, 1)
	if !s.allowContact("anna") || s.allowContact("bram") {
		t.Fatal("the instance limit of one does not hold")
	}
	// A new hour for the instance: bram's own count must still be untouched.
	s.contactAll = newLimiter(1, time.Hour)
	if !s.allowContact("bram") {
		t.Fatal("a refusal by the instance used up the person's own count")
	}
}
