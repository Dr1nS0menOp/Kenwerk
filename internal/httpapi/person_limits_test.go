// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/config"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/ids"
)

func sessionPrincipal(person uuid.UUID) *identity.Principal {
	return &identity.Principal{User: identity.User{ID: person}, SessionID: ids.New()}
}

func requestTo(method, path string) *http.Request {
	return &http.Request{Method: method, URL: &url.URL{Path: path}}
}

// sessionCallsUntilRefused sends up to most requests of a session and reports which one was
// refused first, and by which limit, or 0 when none was.
func sessionCallsUntilRefused(s *Server, r *http.Request, p *identity.Principal, most int) (int, string) {
	for n := 1; n <= most; n++ {
		if limit := s.sessionOverLimit(r, p); limit != "" {
			return n, limit
		}
	}
	return 0, ""
}

func TestEverySessionOfAPersonCountsTowardsOneLimit(t *testing.T) {
	s, person := limitsServer(), ids.New()
	page := requestTo(http.MethodGet, "/api/v1/pages/x")
	if n, limit := sessionCallsUntilRefused(s, page, sessionPrincipal(person), sessionCallsPerMinute/2); n != 0 {
		t.Fatalf("the first session was refused at %d by %q", n, limit)
	}
	if n, limit := sessionCallsUntilRefused(s, page, sessionPrincipal(person), sessionCallsPerMinute/2); n != 0 {
		t.Fatalf("the second session was refused at %d by %q", n, limit)
	}
	if limit := s.sessionOverLimit(page, sessionPrincipal(person)); limit != limitSession {
		t.Fatalf("request %d of one person: limit %q, want %q", sessionCallsPerMinute+1, limit, limitSession)
	}
	if limit := s.sessionOverLimit(page, sessionPrincipal(ids.New())); limit != "" {
		t.Fatalf("another person was limited too: %q", limit)
	}
}

func TestTheLimitsOfAnOperatorReplaceTheDefaults(t *testing.T) {
	s, person := limitsServer(), ids.New()
	s.personLimits = newPersonLimits(config.RequestLimits{SessionPerMinute: 5, HeavyPerMinute: 2})
	if n, limit := sessionCallsUntilRefused(s, requestTo(http.MethodGet, "/api/v1/search"), sessionPrincipal(person), 10); n != 3 || limit != limitHeavy {
		t.Fatalf("searches refused at %d by %q, want 3 by %q", n, limit, limitHeavy)
	}
	if n, limit := sessionCallsUntilRefused(s, requestTo(http.MethodGet, "/api/v1/pages/x"), sessionPrincipal(person), 10); n != 3 || limit != limitSession {
		t.Fatalf("pages refused at %d by %q, want 3 by %q", n, limit, limitSession)
	}
}

func TestHeavyRequestsOfAPersonStopAt120AMinute(t *testing.T) {
	s, person := limitsServer(), ids.New()
	n, limit := sessionCallsUntilRefused(s, requestTo(http.MethodGet, "/api/v1/search"), sessionPrincipal(person), 200)
	if n != heavyCallsPerMinute+1 || limit != limitHeavy {
		t.Fatalf("searches refused at %d by %q, want %d by %q", n, limit, heavyCallsPerMinute+1, limitHeavy)
	}
	if limit := s.sessionOverLimit(requestTo(http.MethodGet, "/api/v1/spaces/x/export.zip"), sessionPrincipal(person)); limit != limitHeavy {
		t.Fatalf("an export after the limit: %q, want %q", limit, limitHeavy)
	}
	if limit := s.sessionOverLimit(requestTo(http.MethodGet, "/api/v1/pages/x"), sessionPrincipal(person)); limit != "" {
		t.Fatalf("a page after the heavy limit was refused by %q", limit)
	}
	if limit := s.sessionOverLimit(requestTo(http.MethodPost, "/api/v1/pages"), sessionPrincipal(person)); limit != "" {
		t.Fatalf("saving after the heavy limit was refused by %q", limit)
	}
}

func TestHeavyRequestsCountThroughEveryCredentialOfAPerson(t *testing.T) {
	s, person := limitsServer(), ids.New()
	search := requestTo(http.MethodGet, "/api/v1/search")
	if n, limit := sessionCallsUntilRefused(s, search, sessionPrincipal(person), heavyCallsPerMinute); n != 0 {
		t.Fatalf("the session was refused at %d by %q", n, limit)
	}
	if limit := s.overLimit(search, Access{scope: identity.ScopeContentRead}, tokenOf(person, false)); limit != limitHeavy {
		t.Fatalf("a token's search after the person's limit: %q, want %q", limit, limitHeavy)
	}
	if limit := s.overLimit(search, Access{scope: identity.ScopeContentRead}, tokenOf(ids.New(), false)); limit != "" {
		t.Fatalf("another person's token was limited too: %q", limit)
	}
}
