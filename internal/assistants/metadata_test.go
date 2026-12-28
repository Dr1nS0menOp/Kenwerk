// SPDX-License-Identifier: Apache-2.0

package assistants

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/settings"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

const testRedirect = "http://127.0.0.1:43210/callback"

// publishedApp serves the document of an app at /client.json over TLS, as an app that publishes
// its details does (CIMD). change alters the document before it is served.
func publishedApp(t *testing.T, change func(doc map[string]any, self string)) (*httptest.Server, string) {
	t.Helper()
	var self string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		doc := map[string]any{"client_id": self, "client_name": "Published app", "redirect_uris": []string{testRedirect},
			"token_endpoint_auth_method": "none", "grant_types": []string{"authorization_code", "refresh_token"},
			"response_types": []string{"code"}, "application_type": "native"}
		if change != nil {
			change(doc, self)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(doc)
	}))
	t.Cleanup(srv.Close)
	self = srv.URL + "/client.json"
	return srv, self
}

func newTestService(t *testing.T, client *http.Client) *Service {
	t.Helper()
	tdb := testutil.Database(t)
	s, err := NewService(Options{Pool: tdb.Pool, Origin: "http://localhost", TokenKey: make([]byte, 32),
		Settings: settings.NewService(tdb.Pool, nil), MetadataClient: client})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func authorizeQuery(clientID string) string {
	return url.Values{"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {testRedirect},
		"code_challenge": {strings.Repeat("c", 43)}, "code_challenge_method": {"S256"}, "state": {"state-of-the-app"},
		"resource": {"http://localhost/mcp"}}.Encode()
}

// TestAnAppThatPublishesItsDetailsGetsAConsentScreen (AC-9): the document is fetched, checked and
// kept, the fetch is audited, and the screen names the app's host and warns that its only
// redirect address is on the person's computer.
func TestAnAppThatPublishesItsDetailsGetsAConsentScreen(t *testing.T) {
	srv, id := publishedApp(t, nil)
	s := newTestService(t, srv.Client())
	consent, redirect, err := s.Prepare(context.Background(), Person{UserID: uuid.New(), SessionID: uuid.New()}, authorizeQuery(id))
	if err != nil || redirect != "" {
		t.Fatalf("a published app: %v %q", err, redirect)
	}
	if consent.Client.Kind != KindMetadata || consent.Client.Name != "Published app" || !consent.Client.LocalOnly ||
		consent.Client.Host != strings.TrimPrefix(srv.URL, "https://") || consent.Client.RedirectHost != "127.0.0.1:43210" {
		t.Fatalf("the screen of a published app: %+v", consent.Client)
	}
	var fetched int
	if err := s.pool.QueryRow(context.Background(), `SELECT count(*) FROM audit_pending WHERE action = 'assistant.client_fetched'`).Scan(&fetched); err != nil || fetched != 1 {
		t.Fatalf("the fetch in the audit log: %d %v", fetched, err)
	}
}

// TestAPublishedDocumentMustDescribeItsOwnAddress (AC-9): a document naming another client id,
// lacking the redirect address, or larger than 5 kB gets no consent screen and is not kept.
func TestAPublishedDocumentMustDescribeItsOwnAddress(t *testing.T) {
	cases := map[string]func(doc map[string]any, self string){
		"another client id":    func(doc map[string]any, _ string) { doc["client_id"] = "https://elsewhere.example/client.json" },
		"without the redirect": func(doc map[string]any, _ string) { doc["redirect_uris"] = []string{"http://127.0.0.1:9999/other"} },
		"larger than five kB":  func(doc map[string]any, _ string) { doc["client_name"] = strings.Repeat("x", 6000) },
		"with a shared secret": func(doc map[string]any, _ string) { doc["token_endpoint_auth_method"] = "client_secret_post" },
	}
	for name, change := range cases {
		srv, id := publishedApp(t, change)
		s := newTestService(t, srv.Client())
		_, redirect, err := s.Prepare(context.Background(), Person{UserID: uuid.New(), SessionID: uuid.New()}, authorizeQuery(id))
		if err == nil || redirect != "" {
			t.Errorf("%s: %v %q", name, err, redirect)
		}
		// A valid document is kept even when the request names another redirect address.
		var kept int
		if err := s.pool.QueryRow(context.Background(), `SELECT count(*) FROM assistant_clients`).Scan(&kept); err != nil || (kept != 0 && name != "without the redirect") {
			t.Errorf("%s: %d documents kept", name, kept)
		}
	}
}

// TestAPublishedAppThatAsksForEverythingIsNotOfferedAdministration: Claude asks for every scope the
// discovery document names. An app nobody trusted is still offered none of Administration, not even
// to an administrator.
func TestAPublishedAppThatAsksForEverythingIsNotOfferedAdministration(t *testing.T) {
	srv, id := publishedApp(t, nil)
	s := newTestService(t, srv.Client())
	consent, redirect, err := s.Prepare(context.Background(), Person{UserID: uuid.New(), SessionID: uuid.New(), Administrator: true},
		authorizeQuery(id)+"&scope="+url.QueryEscape(strings.Join(OfferedScopes, " ")))
	if err != nil || redirect != "" {
		t.Fatalf("an app that asks for everything: %v %q", err, redirect)
	}
	if !slices.Contains(consent.Offered, "content:read") || slices.ContainsFunc(consent.Offered, identity.IsAdminScope) {
		t.Errorf("offered %v", consent.Offered)
	}
}

// TestAConsentTicketHoldsOnlyForItsSessionRequestAndTime: the CSRF guard of the consent form.
func TestAConsentTicketHoldsOnlyForItsSessionRequestAndTime(t *testing.T) {
	s := &Service{ticket: []byte("0123456789abcdef0123456789abcdef")}
	who := Person{UserID: uuid.New(), SessionID: uuid.New()}
	now := time.Now()
	ticket := s.newTicket(who, "a=1", now)
	if !s.ticketHolds(ticket, who, "a=1", now) {
		t.Fatal("a ticket does not hold for its own screen")
	}
	other := Person{UserID: who.UserID, SessionID: uuid.New()}
	for name, ok := range map[string]bool{
		"another session":   s.ticketHolds(ticket, other, "a=1", now),
		"another request":   s.ticketHolds(ticket, who, "a=2", now),
		"after ten minutes": s.ticketHolds(ticket, who, "a=1", now.Add(consentTicketLife+2e9)),
		"changed":           s.ticketHolds(strings.Replace(ticket, ".", "A.", 1), who, "a=1", now),
		"empty":             s.ticketHolds("", who, "a=1", now),
	} {
		if ok {
			t.Errorf("a ticket holds for %s", name)
		}
	}
}

// TestThePolicyOfTheAdministrationHoldsBeforeAnythingIsFetched (AC-9): with only added apps
// allowed, or the app's domain blocked, a published app gets no consent screen and its document
// is never fetched.
func TestThePolicyOfTheAdministrationHoldsBeforeAnythingIsFetched(t *testing.T) {
	for name, section := range map[string]string{
		"only added apps":  `{"mode":"on","clients":"registered"}`,
		"a blocked domain": `{"mode":"on","blocked_domains":["127.0.0.1"]}`,
	} {
		fetched := 0
		srv, id := publishedApp(t, func(map[string]any, string) { fetched++ })
		s := newTestService(t, srv.Client())
		if _, err := s.pool.Exec(context.Background(), `INSERT INTO settings (key, value) VALUES ('section.assistants', $1)
			ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, section); err != nil {
			t.Fatal(err)
		}
		_, redirect, err := s.Prepare(context.Background(), Person{UserID: uuid.New(), SessionID: uuid.New()}, authorizeQuery(id))
		if err == nil || redirect != "" || fetched != 0 {
			t.Errorf("%s: %v %q, fetched %d times", name, err, redirect, fetched)
		}
	}
}

// TestAnAppThatPublishesItsDetailsIsHeldToTheScopesOfItsDocument (spec 129, D63): a challenge of
// /mcp names granular scopes, which such an app can ask for only when its document lists them. A document
// that lists no scope at all, as that of Claude, holds it to nothing but the scopes there are.
func TestAnAppThatPublishesItsDetailsIsHeldToTheScopesOfItsDocument(t *testing.T) {
	for name, c := range map[string]struct {
		listed, asked string
		refused       bool
	}{
		"a granular scope beside a classic list":  {"content:read content:write", "page:write", true},
		"the classic scope that holds it, listed": {"content:read content:write", "content:write", false},
		"a granular scope the document lists":     {"content:read page:write", "page:write", false},
		"a document that lists no scope":          {"", "content:read", false},
		"a list without a name":                   {" ", "page:write", false},
		"a list of names nobody knows":            {"page:reed other", "page:write", false},
		"no list, a granular scope":               {"", "page:write", false},
		"no list, a scope that does not exist":    {"", "page:reed", true},
	} {
		srv, id := publishedApp(t, func(doc map[string]any, _ string) {
			if c.listed != "" {
				doc["scope"] = c.listed
			}
		})
		s := newTestService(t, srv.Client())
		consent, redirect, err := s.Prepare(context.Background(), Person{UserID: uuid.New(), SessionID: uuid.New()},
			authorizeQuery(id)+"&scope="+url.QueryEscape(c.asked))
		switch {
		case err != nil:
			t.Errorf("%s: %v", name, err)
		case c.refused && !strings.Contains(redirect, "error=invalid_scope"):
			t.Errorf("%s: %q %v", name, redirect, consent.Offered)
		case !c.refused && (redirect != "" || !slices.Contains(consent.Offered, c.asked)):
			t.Errorf("%s: %q %v", name, redirect, consent.Offered)
		}
	}
}
