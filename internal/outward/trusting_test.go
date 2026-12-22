// SPDX-License-Identifier: Apache-2.0

package outward

import (
	"context"
	"testing"
)

// The check of a host that an administrator confirmed comes before the host is put on the list. The
// service that makes it passes that host and nothing else of the list, and leaves the real service as
// it was. The list itself is in the database, so what reaches it is tested with the whole application.

func TestAServiceThatTrustsAHostPassesItAndStillRefusesTheInstanceItself(t *testing.T) {
	s := ownService(t, "https://kenwerk.example.org", false)
	trusting := s.Trusting([]string{"Fresh.Example.com"})
	if _, err := trusting.Target(context.Background(), "https://fresh.example.com/wiki"); err != nil {
		t.Fatalf("a host the check trusts was refused: %v", err)
	}
	if _, err := trusting.Target(context.Background(), "https://kenwerk.example.org/"); err == nil {
		t.Fatal("the instance itself passed because a host was trusted")
	}
	if _, err := trusting.Target(context.Background(), "http://fresh.example.com/"); err == nil {
		t.Fatal("a trusted host was called over plain http")
	}
}

func TestTrustingAHostLeavesTheServiceItCameFromAsItWas(t *testing.T) {
	s := ownService(t, "https://kenwerk.example.org", false)
	_ = s.Trusting([]string{"fresh.example.com"})
	if len(s.trusted) != 0 {
		t.Fatalf("the service that was asked to trust holds %v", s.trusted)
	}
}
