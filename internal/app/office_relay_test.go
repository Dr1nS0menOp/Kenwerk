// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/config"
	"github.com/kenwerk/kenwerk/internal/officedocs"
)

// The host name of the office editor (spec 126, wave OF3): only the relay answers there, and it asks
// Kenwerk before the engine hears anything.

const (
	editorHost = "edit.example.com"
	siteOrigin = "http://localhost"
	// neverOpened is the name of a document that Kenwerk never gave out.
	neverOpened = "0199a0c4-1111-7222-8333-444455556666"
)

// withEditorHost gives an installation the host name of the editor. The engine itself is put in
// force by the test.
func withEditorHost(c *config.Config) {
	c.OfficeEditorURL = "http://engine.invalid"
	c.OfficeEditorPublicURL = &url.URL{Scheme: "https", Host: editorHost}
}

func newRelayWorld(t *testing.T) *officeWorld {
	t.Helper()
	return officeWorldOn(newEnvWith(t, withEditorHost))
}

// atEditor sends a request to the host name of the editor. It carries the login of a person, which
// must open nothing there.
func (w *officeWorld) atEditor(method, target, form string, headers ...string) int {
	w.t.Helper()
	req, err := http.NewRequestWithContext(w.t.Context(), method, w.srv.URL+target, strings.NewReader(form))
	if err != nil {
		w.t.Fatal(err)
	}
	req.Host = editorHost
	req.Header.Set("Origin", siteOrigin)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := w.owner.c.Do(req)
	if err != nil {
		w.t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	return resp.StatusCode
}

// postPage posts the page of the editor for a document with a token, as Kenwerk's page does.
func (w *officeWorld) postPage(name, token string, headers ...string) int {
	w.t.Helper()
	form := url.Values{"access_token": {token}, "access_token_ttl": {"1800000000123"}}
	return w.atEditor(http.MethodPost, "/office-engine/browser/0123abcd/cool.html?WOPISrc="+url.QueryEscape(engineHost+"/wopi/files/"+name),
		form.Encode(), headers...)
}

// download fetches a file the engine made of a document.
func (w *officeWorld) download(name string) int {
	w.t.Helper()
	source := url.QueryEscape(engineHost + "/wopi/files/" + name)
	return w.atEditor(http.MethodGet, "/office-engine/cool/"+source+"/download/onceOnly123?WOPISrc="+source, "")
}

func TestOnlyTheRelayAnswersAtTheHostOfTheEditor(t *testing.T) {
	w := newRelayWorld(t)
	for _, path := range []string{"/", "/api/v1/me", "/api/v1/system/capabilities", "/livez", "/wopi/files/x", "/office-engine/hosting/discovery"} {
		if status := w.atEditor(http.MethodGet, path, ""); status != http.StatusNotFound {
			t.Errorf("%s answers %d", path, status)
		}
	}
	if status := w.atEditor(http.MethodPost, "/api/v1/auth/logout", ""); status != http.StatusNotFound {
		t.Errorf("a post to Kenwerk answers %d", status)
	}
	w.owner.ok("GET", "/api/v1/me", nil)
}

func TestATokenOpensItsDocumentAtTheEditorOnlyWhileItStands(t *testing.T) {
	w := newRelayWorld(t)
	open := w.open(w.editor)
	elsewhere := w.openAt(w.editor, w.owner.file(w.page, "other.docx", "second"), 0)
	if status := w.postPage(open.name, open.token); status != http.StatusOK {
		t.Fatalf("a good token: %d", status)
	}
	wantShut := func(what, name, token string) {
		t.Helper()
		if status := w.postPage(name, token); status != http.StatusForbidden {
			t.Errorf("%s: %d", what, status)
		}
	}
	wantShut("the token of another document", open.name, elsewhere.token)
	wantShut("a token nobody made", open.name, strings.Repeat("a", len(open.token)))
	wantShut("an empty token", open.name, "")
	if err := w.app.Office().Close(context.Background(), w.editor.principal(), elsewhere.token); err != nil {
		t.Fatal(err)
	}
	wantShut("a token whose person left the document", elsewhere.name, elsewhere.token)
	w.sql("UPDATE sessions SET expires_at = now() - interval '1 second' WHERE user_id = $1", w.editor.id)
	wantShut("a token whose login ended", open.name, open.token)
	viewed := w.open(w.viewer)
	if status := w.postPage(viewed.name, viewed.token); status != http.StatusOK {
		t.Fatalf("the token of a viewer: %d", status)
	}
	w.sql("UPDATE office_tokens SET expires_at = now() - interval '1 second'")
	wantShut("a token past its end", viewed.name, viewed.token)
}

// A document gets another name in the engine when its session ends; the token of the name before then
// opens nothing, also when nothing else was said about it.
func TestATokenOfASessionThatEndedOpensNothing(t *testing.T) {
	w := newRelayWorld(t)
	open := w.open(w.editor)
	w.sql("UPDATE office_sessions SET file_id = gen_random_uuid()")
	if status := w.postPage(open.name, open.token); status != http.StatusForbidden {
		t.Fatalf("%d", status)
	}
}

func TestADownloadNeedsADocumentThatIsOpen(t *testing.T) {
	w := newRelayWorld(t)
	open := w.open(w.editor)
	if status := w.download(open.name); status != http.StatusOK {
		t.Fatalf("a document that is open: %d", status)
	}
	if status := w.download(neverOpened); status != http.StatusForbidden {
		t.Errorf("a document that nobody opened: %d", status)
	}
	// The last two are the largest number the database can hold and the one after it.
	for _, version := range []string{"-v1", "-v2147483647", "-v2147483648"} {
		if status := w.download(open.name + version); status != http.StatusForbidden {
			t.Errorf("the older version %s, which nobody opened: %d", version, status)
		}
	}
	w.sql("UPDATE office_tokens SET expires_at = now() - interval '1 second'")
	if status := w.download(open.name); status != http.StatusForbidden {
		t.Errorf("a document whose tokens expired: %d", status)
	}
}

// The address a request says it was forwarded for counts only from a proxy the installation trusts.
func TestGuessingAtTheEditorStopsAfterAMinutesWorth(t *testing.T) {
	w := newRelayWorld(t)
	open := w.open(w.editor)
	for i := range 60 {
		if status := w.postPage(open.name, "guess", "X-Forwarded-For", fmt.Sprintf("192.0.2.%d", i)); status != http.StatusForbidden {
			t.Fatalf("guess %d: %d", i, status)
		}
	}
	if status := w.postPage(open.name, open.token, "X-Forwarded-For", "198.51.100.1"); status != http.StatusTooManyRequests {
		t.Fatalf("after 60 guesses: %d", status)
	}
}

func TestGuessingAtTheEditorBehindATrustedProxyCountsForEachAddress(t *testing.T) {
	w := officeWorldOn(newEnvWith(t, func(c *config.Config) {
		withEditorHost(c)
		c.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}
	}))
	open := w.open(w.editor)
	for range 60 {
		w.postPage(open.name, "guess", "X-Forwarded-For", "192.0.2.1")
	}
	if status := w.postPage(open.name, open.token, "X-Forwarded-For", "192.0.2.1"); status != http.StatusTooManyRequests {
		t.Errorf("the address that guessed: %d", status)
	}
	if status := w.postPage(open.name, open.token, "X-Forwarded-For", "198.51.100.1"); status != http.StatusOK {
		t.Errorf("another address: %d", status)
	}
}

func TestTheRelayLeavesNoTokenOrDocumentInTheLog(t *testing.T) {
	var logs bytes.Buffer
	w := officeWorldLogging(t, &logs, withEditorHost)
	open := w.open(w.editor)
	logs.Reset()
	w.postPage(open.name, open.token)
	w.download(open.name)
	w.download(neverOpened)
	w.srv.Close() // waits for the requests, so their lines are written
	written := logs.String()
	if !strings.Contains(written, "/office-engine/") {
		t.Fatalf("the requests are not in the log: %s", written)
	}
	for what, secret := range map[string]string{"the token": open.token, "the document": open.name, "the file to fetch": "onceOnly123"} {
		if strings.Contains(written, secret) {
			t.Errorf("the log holds %s", what)
		}
	}
}

// An engine at Kenwerk's own address makes the relay send its request to itself.
func TestAnEngineThatIsKenwerkItselfEndsTheRequest(t *testing.T) {
	w := newRelayWorld(t)
	w.app.Office().UseEngine(officedocs.NewWOPI(parsed(t, w.srv.URL), parsed(t, engineHost)))
	if status := w.atEditor(http.MethodGet, "/office-engine/browser/0123abcd/bundle.js", ""); status != http.StatusLoopDetected {
		t.Fatalf("a request that comes back: %d", status)
	}
}
