// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

// passThrough enforces nothing, for tests of the table itself.
func passThrough(_ Access, h http.Handler) http.Handler { return h }

func TestRouteWithoutAccessRulePanics(t *testing.T) {
	r := newRouter(passThrough, map[string]string{"GET /x": "page:read"})
	defer func() {
		if recover() == nil {
			t.Fatal("registering a route without an access rule must panic")
		}
	}()
	r.Handle("GET /x", Access{}, http.NotFoundHandler())
}

func TestAnAdministrationChangeIsSessionOnlyWhateverRuleItWasGiven(t *testing.T) {
	cases := []struct {
		pattern string
		access  Access
		want    string
	}{
		{"PUT /api/v1/admin/features", Permission("administrator"), "session-only permission:administrator scope:admin.settings:write classic:admin:write ask"},
		{"DELETE /api/v1/admin/pages/{id}/versions/{number}", Permission("administrator"), "session-only permission:administrator scope:admin.settings:write classic:admin:write ask"},
		{"/api/v1/admin/anything", Permission("administrator"), "session-only permission:administrator scope:admin.settings:write classic:admin:write ask"},
		{"POST /api/v1/admin/users", SessionOnly(Permission("administrator")), "session-only permission:administrator scope:admin.settings:write classic:admin:write ask"},
		{"POST /api/v1/admin/maintenance", Sensitive(Permission("administrator")), "sensitive permission:administrator scope:admin.settings:write classic:admin:write ask"},
		{"GET /api/v1/admin/features", Permission("administrator"), "permission:administrator scope:admin.settings:read classic:admin:read"},
		{"HEAD /api/v1/admin/features", Permission("administrator"), "permission:administrator scope:admin.settings:read classic:admin:read"},
		{"PUT /api/v1/pages/{id}", Authenticated(), "authenticated scope:page:write classic:content:write"},
		{"POST /api/v1/administrators", Authenticated(), "authenticated scope:page:write classic:content:write"},
	}
	for _, c := range cases {
		r := newRouter(passThrough, map[string]string{c.pattern: strings.Fields(c.want[strings.Index(c.want, "scope:")+len("scope:"):])[0]})
		r.Handle(c.pattern, c.access, http.NotFoundHandler())
		if got := r.Routes()[0].Access.String(); got != c.want {
			t.Errorf("%s: rule %q, want %q", c.pattern, got, c.want)
		}
	}
}

func TestTheRouterEnforcesTheSessionOnlyRuleOfAnAdministrationChange(t *testing.T) {
	var enforced Access
	r := newRouter(func(a Access, h http.Handler) http.Handler { enforced = a; return h },
		map[string]string{"POST /api/v1/admin/webhooks": "admin.automation:write"})
	r.Handle("POST /api/v1/admin/webhooks", Permission("administrator"), http.NotFoundHandler())
	if !enforced.sessionOnly {
		t.Fatal("the rule the router enforces must be the session-only one it lists")
	}
}

func TestPermissionNeedsAName(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("Permission(\"\") must panic")
		}
	}()
	Permission("")
}

func TestClientIPTrustsOnlyConfiguredProxies(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	var got string
	h := withClientIP(trusted)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = ClientIPFrom(r.Context()) }))

	cases := []struct{ remote, xff, want string }{
		{"203.0.113.9:5000", "1.2.3.4", "203.0.113.9"},              // untrusted peer: header ignored
		{"10.0.0.5:5000", "198.51.100.7", "198.51.100.7"},           // via trusted proxy
		{"10.0.0.5:5000", "6.6.6.6, 198.51.100.7", "198.51.100.7"},  // spoofed left-most entry ignored
		{"10.0.0.5:5000", "198.51.100.7, 10.0.0.9", "198.51.100.7"}, // two trusted hops
		{"10.0.0.5:5000", "", "10.0.0.5"},
	}
	for _, c := range cases {
		req := httptest.NewRequest("GET", "/", nil)
		req.RemoteAddr = c.remote
		if c.xff != "" {
			req.Header.Set("X-Forwarded-For", c.xff)
		}
		h.ServeHTTP(httptest.NewRecorder(), req)
		if got != c.want {
			t.Errorf("remote=%s xff=%q: got %s, want %s", c.remote, c.xff, got, c.want)
		}
	}
}

// A proxy that appends its own X-Forwarded-For line, as HAProxy does, leaves the line the client
// sent first; reading only that line would believe the client's forgery.
func TestClientIPReadsEveryLineOfXForwardedFor(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	var got string
	h := withClientIP(trusted)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = ClientIPFrom(r.Context()) }))

	cases := []struct {
		name  string
		lines []string
		want  string
	}{
		{"a forged line first, the proxy's own line after it", []string{"6.6.6.6", "198.51.100.7"}, "198.51.100.7"},
		{"a forged line first, then a line with two hops", []string{"6.6.6.6", "198.51.100.7, 10.0.0.9"}, "198.51.100.7"},
		{"one line with a forged hop and a second line of the proxy", []string{"6.6.6.6, 5.5.5.5", "198.51.100.7"}, "198.51.100.7"},
		{"a second line that holds only a trusted hop", []string{"198.51.100.7", "10.0.0.9"}, "198.51.100.7"},
	}
	for _, c := range cases {
		req := httptest.NewRequest("GET", "/", nil)
		req.RemoteAddr = "10.0.0.5:5000"
		for _, line := range c.lines {
			req.Header.Add("X-Forwarded-For", line)
		}
		h.ServeHTTP(httptest.NewRecorder(), req)
		if got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
}

func TestATokenInAPathStaysOutOfTheRequestLog(t *testing.T) {
	var written bytes.Buffer
	handler := withLogAndRecover(slog.New(slog.NewJSONHandler(&written, nil)))(http.NotFoundHandler())
	for _, path := range []string{"/api/v1/mail/unsubscribe/sealed-token", "/unsubscribe/sealed-token", "/hooks/sealed-token"} {
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, path, nil))
		if line := written.String(); strings.Contains(line, "sealed-token") || !strings.Contains(line, strings.TrimSuffix(path, "sealed-token")) {
			t.Fatalf("%s logged as: %s", path, line)
		}
		written.Reset()
	}
	// A signed address (spec 121, AU9) is no secret, but logs under /hooks/ as the unsigned one does.
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/hooks/in/an-address", nil))
	if line := written.String(); strings.Contains(line, "an-address") || !strings.Contains(line, "/hooks/{token}") {
		t.Fatalf("a signed address logged as: %s", line)
	}
	written.Reset()
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/v1/pages/some-page", nil))
	if !strings.Contains(written.String(), "/api/v1/pages/some-page") {
		t.Fatalf("other paths stay readable: %s", written.String())
	}
}

func TestLimiter(t *testing.T) {
	l := newLimiter(2, time.Minute)
	now := time.Unix(0, 0)
	l.now = func() time.Time { return now }
	first, second, third := l.allow("k"), l.allow("k"), l.allow("k")
	if !first || !second || third {
		t.Fatalf("attempts allowed = %v %v %v, want true true false", first, second, third)
	}
	now = now.Add(time.Minute)
	if !l.allow("k") {
		t.Fatal("a new window must allow again")
	}
	l.allow("k")
	l.reset("k")
	if !l.allow("k") {
		t.Fatal("reset must clear the counter")
	}
}
