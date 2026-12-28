// SPDX-License-Identifier: Apache-2.0

package assistants

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// An app on a person's computer that publishes its details (spec 096, D38): it listens on a port of its own at each
// start, so its redirect address may differ from a listed one in the port, and in nothing else.

// listing makes a document list these redirect addresses.
func listing(redirects ...string) func(doc map[string]any, self string) {
	return func(doc map[string]any, _ string) { doc["redirect_uris"] = redirects }
}

// queryTo is the request of app clientID that wants its answer at redirect.
func queryTo(t *testing.T, clientID, redirect string) string {
	t.Helper()
	q, err := url.ParseQuery(authorizeQuery(clientID))
	if err != nil {
		t.Fatal(err)
	}
	q.Set("redirect_uri", redirect)
	return q.Encode()
}

// screenAt opens the consent screen of a request that wants its answer at redirect.
func screenAt(t *testing.T, s *Service, clientID, redirect string) (Consent, error) {
	t.Helper()
	consent, sentTo, err := s.Prepare(context.Background(), Person{UserID: uuid.New(), SessionID: uuid.New()}, queryTo(t, clientID, redirect))
	if sentTo != "" {
		t.Errorf("%s: the browser is sent to %q", redirect, sentTo)
	}
	return consent, err
}

func TestANativeAppMayListLocalhost(t *testing.T) {
	const listed = "http://localhost:43210/callback"
	srv, id := publishedApp(t, listing(listed))
	if _, err := screenAt(t, newTestService(t, srv.Client()), id, listed); err != nil {
		t.Fatalf("the address as listed: %v", err)
	}
}

func TestANativeAppMayComeBackOnAnotherPort(t *testing.T) {
	srv, id := publishedApp(t, listing("http://127.0.0.1/callback", "http://[::1]:8000/callback?app=1"))
	s := newTestService(t, srv.Client())
	for redirect, host := range map[string]string{
		"http://127.0.0.1/callback":         "127.0.0.1",
		"http://127.0.0.1:51234/callback":   "127.0.0.1:51234",
		"http://[::1]:51234/callback?app=1": "[::1]:51234",
	} {
		consent, err := screenAt(t, s, id, redirect)
		if err != nil {
			t.Errorf("%s: %v", redirect, err)
			continue
		}
		if consent.Client.RedirectHost != host || !consent.Client.LocalOnly {
			t.Errorf("%s: the screen shows %q, warning %v", redirect, consent.Client.RedirectHost, consent.Client.LocalOnly)
		}
	}
}

// TestClaudeCodeGetsAConsentScreen: the document as Claude Code publishes it.
func TestClaudeCodeGetsAConsentScreen(t *testing.T) {
	srv, id := publishedApp(t, func(doc map[string]any, _ string) {
		doc["client_name"], doc["client_uri"] = "Claude Code", "https://claude.ai"
		doc["redirect_uris"] = []string{"http://localhost/callback", "http://127.0.0.1/callback"}
	})
	s := newTestService(t, srv.Client())
	for _, redirect := range []string{"http://localhost:51234/callback", "http://127.0.0.1:61234/callback"} {
		consent, err := screenAt(t, s, id, redirect)
		if err != nil || consent.Client.Name != "Claude Code" || !consent.Client.LocalOnly {
			t.Errorf("%s: %+v %v", redirect, consent.Client, err)
		}
	}
}

func TestOnlyThePortOfANativeAppMayDiffer(t *testing.T) {
	srv, id := publishedApp(t, listing("http://localhost/callback", "http://127.0.0.1/callback", "http://[::1]/callback?app=1",
		"http://someone@127.0.0.1/named", "https://app.example/callback"))
	s := newTestService(t, srv.Client())
	if _, err := screenAt(t, s, id, "http://localhost:51234/callback"); err != nil {
		t.Fatalf("another port alone: %v", err)
	}
	for name, redirect := range map[string]string{
		"https in place of http":           "https://localhost:51234/callback",
		"a host in capitals":               "http://LOCALHOST:51234/callback",
		"a host with a final dot":          "http://localhost.:51234/callback",
		"a name below localhost":           "http://app.localhost:51234/callback",
		"a host that starts as localhost":  "http://localhost.evil.example:51234/callback",
		"another address of this computer": "http://127.0.0.2:51234/callback",
		"another spelling of the address":  "http://127.1:51234/callback",
		"a slash more":                     "http://localhost:51234/callback/",
		"another path":                     "http://localhost:51234/other",
		"a path spelled otherwise":         "http://localhost:51234/c%61llback",
		"a query":                          "http://localhost:51234/callback?x=1",
		"an empty query":                   "http://localhost:51234/callback?",
		"without the listed query":         "http://[::1]:51234/callback",
		"a user":                           "http://someone@localhost:51234/callback",
		"an empty user":                    "http://@localhost:51234/callback",
		"a listed user":                    "http://someone@127.0.0.1/named",
		"a listed user on another port":    "http://someone@127.0.0.1:51234/named",
		"a fragment":                       "http://localhost:51234/callback#part",
		"an empty fragment":                "http://localhost:51234/callback#",
		"another port on the internet":     "https://app.example:8443/callback",
	} {
		if _, err := screenAt(t, s, id, redirect); err == nil {
			t.Errorf("%s (%s) gets a consent screen", name, redirect)
		}
	}
}

// TestADocumentThatListsLocalhostIsHeldToEveryOtherCheck: letting localhost through takes no other check away.
func TestADocumentThatListsLocalhostIsHeldToEveryOtherCheck(t *testing.T) {
	const local = "http://localhost/callback"
	for name, change := range map[string]func(doc map[string]any, self string){
		"an app of the web": func(doc map[string]any, _ string) {
			doc["redirect_uris"], doc["application_type"] = []string{local}, "web"
		},
		"an app that does not say what it is": func(doc map[string]any, _ string) {
			doc["redirect_uris"] = []string{local}
			delete(doc, "application_type")
		},
		"http to another computer":              listing(local, "http://elsewhere.example/callback"),
		"http to a name that starts as it does": listing(local, "http://localhost.evil.example/callback"),
		"a listed fragment":                     listing(local + "#part"),
		"a listed query that holds a code":      listing(local + "?code=1"),
		"a pairwise subject over two hosts": func(doc map[string]any, _ string) {
			doc["redirect_uris"], doc["subject_type"] = []string{local, "http://127.0.0.1/callback"}, "pairwise"
		},
	} {
		srv, id := publishedApp(t, change)
		s := newTestService(t, srv.Client())
		if _, err := screenAt(t, s, id, "http://localhost:51234/callback"); err == nil {
			t.Errorf("%s gets a consent screen", name)
		}
		var kept int
		if err := s.pool.QueryRow(context.Background(), `SELECT count(*) FROM assistant_clients`).Scan(&kept); err != nil || kept != 0 {
			t.Errorf("%s: %d documents kept, %v", name, kept, err)
		}
	}
}

// TestTheScreenWarnsWhenThisRequestGoesToThePersonsComputer: an app that also lists an address on the internet sends
// the code to this computer all the same when its request says so.
func TestTheScreenWarnsWhenThisRequestGoesToThePersonsComputer(t *testing.T) {
	srv, id := publishedApp(t, listing("https://app.example/callback", "http://localhost/callback"))
	s := newTestService(t, srv.Client())
	for redirect, warns := range map[string]bool{"http://localhost:51234/callback": true, "https://app.example/callback": false} {
		consent, err := screenAt(t, s, id, redirect)
		if err != nil || consent.Client.LocalOnly != warns {
			t.Errorf("%s: warning %v, %v", redirect, consent.Client.LocalOnly, err)
		}
	}
}

// TestAnAddedAppKeepsItsExactPort: only an app that publishes its details may change its port (D38).
func TestAnAddedAppKeepsItsExactPort(t *testing.T) {
	s := newTestService(t, nil)
	added := uuid.NewString()
	if _, err := s.pool.Exec(context.Background(), `INSERT INTO assistant_clients (id, client_id, kind, name, redirect_uris)
		VALUES ($1::uuid, ($1::uuid)::text, 'registered', 'Added app', $2)`, added, []string{testRedirect, "http://localhost/callback"}); err != nil {
		t.Fatal(err)
	}
	if _, err := screenAt(t, s, added, testRedirect); err != nil {
		t.Fatalf("the address as added: %v", err)
	}
	for _, redirect := range []string{strings.Replace(testRedirect, "43210", "43211", 1), "http://localhost:51234/callback"} {
		if _, err := screenAt(t, s, added, redirect); err == nil {
			t.Errorf("%s: an added app comes back on a port nobody added", redirect)
		}
	}
}
