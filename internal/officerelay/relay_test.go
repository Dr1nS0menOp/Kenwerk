// SPDX-License-Identifier: Apache-2.0

package officerelay

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/officedocs"
)

const (
	ownOrigin    = "https://wiki.example.com"
	editorOrigin = "https://office.example.com"
	goodToken    = "good-token"
)

// world is a relay before an engine that takes everything, so only the relay can refuse.
type world struct {
	t        *testing.T
	relay    *Relay
	engine   *httptest.Server
	seen     []*http.Request
	bodies   []string
	answer   http.HandlerFunc
	guesses  int
	asked    int
	askError error
	log      bytes.Buffer
}

func (w *world) Upstream() (officedocs.Upstream, bool) {
	return officedocs.Upstream{Address: w.engine.URL, FilesAddress: files, Transport: &http.Transport{DisableKeepAlives: true}}, true
}

func (w *world) CheckOpensWith(_ context.Context, raw, name string) error {
	w.asked++
	if w.askError != nil || (raw == goodToken && name == document) {
		return w.askError
	}
	return officedocs.ErrNotOpen
}

func (w *world) CheckOpen(_ context.Context, name string) error {
	return w.CheckOpensWith(context.Background(), goodToken, name)
}

func (w *world) Spent(*http.Request) bool { return w.guesses >= 3 }
func (w *world) Count(*http.Request)      { w.guesses++ }

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{t: t, answer: func(rw http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(rw, "from the engine") }}
	w.engine = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.seen, w.bodies = append(w.seen, r), append(w.bodies, string(body))
		w.answer(rw, r)
	}))
	t.Cleanup(w.engine.Close)
	w.relay = New(Options{Office: w, Guesses: w, PublicOrigin: ownOrigin, Log: slog.New(slog.NewTextHandler(&w.log, nil))})
	return w
}

func (w *world) serve(r *http.Request) *httptest.ResponseRecorder {
	w.t.Helper()
	out := httptest.NewRecorder()
	w.relay.Serve(out, r, editorOrigin)
	return out
}

func (w *world) wantRefused(what string, r *http.Request, status int) {
	w.t.Helper()
	before := len(w.seen)
	if got := w.serve(r); got.Code != status || got.Body.Len() != 0 {
		w.t.Errorf("%s: %d %q, want %d without words", what, got.Code, got.Body, status)
	}
	if len(w.seen) != before {
		w.t.Errorf("%s: the engine heard of it", what)
	}
}

// page is a post of the editor's page with a form, as Kenwerk's own page sends it.
func page(form string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, engineRoot+"/browser/0123abcd/cool.html?WOPISrc="+encoded, strings.NewReader(form))
	r.Header.Set("Content-Type", formType)
	r.Header.Set("Origin", ownOrigin)
	return r
}

const goodForm = "access_token=" + goodToken + "&access_token_ttl=1800000000123"

func downloadOf(name string) *http.Request {
	src := url.QueryEscape(files + name)
	r := httptest.NewRequest(http.MethodGet, engineRoot+"/cool/"+src+"/download/"+download+"?WOPISrc="+src, nil)
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	return r
}

func TestATokenThatDoesNotOpenTheDocumentNeverReachesTheEngine(t *testing.T) {
	w := newWorld(t)
	w.wantRefused("an unknown token", page("access_token=other&access_token_ttl=1"), http.StatusForbidden)
	w.wantRefused("a document that nobody has open", downloadOf(other), http.StatusForbidden)
	if w.guesses != 2 {
		t.Fatalf("%d guesses were counted, want 2", w.guesses)
	}
	w.wantRefused("the last guess", downloadOf(other), http.StatusForbidden)
	asked := w.asked
	w.wantRefused("a guess too many, now with a good token", page(goodForm), http.StatusTooManyRequests)
	if w.asked != asked {
		t.Fatal("past the limit the database was asked again")
	}
}

func TestAFormThatIsNotThePagesOwnIsRefused(t *testing.T) {
	w := newWorld(t)
	for name, form := range map[string]string{
		"nothing": "", "no token": "access_token_ttl=1", "a token given twice": goodForm + "&access_token=" + goodToken,
		"an end that is no number": "access_token=" + goodToken + "&access_token_ttl=x",
		"a form past the limit":    goodForm + "&x=" + strings.Repeat("a", maxPageForm),
	} {
		w.wantRefused(name, page(form), http.StatusBadRequest)
	}
	other := page(goodForm)
	other.Header.Set("Content-Type", "text/plain")
	w.wantRefused("another kind of body", other, http.StatusBadRequest)
}

func TestARequestFromAnotherSiteIsRefusedAndCostsNoGuess(t *testing.T) {
	w := newWorld(t)
	for _, origin := range []string{"", "null", editorOrigin, "https://elsewhere.example"} {
		r := page("access_token=other&access_token_ttl=1")
		r.Header.Set("Origin", origin)
		w.wantRefused("the page from "+origin, r, http.StatusForbidden)
	}
	for _, site := range []string{"cross-site", "same-site", "none"} {
		r := downloadOf(other)
		r.Header.Set("Sec-Fetch-Site", site)
		w.wantRefused("a download from "+site, r, http.StatusForbidden)
	}
	if w.guesses != 0 || w.asked != 0 {
		t.Fatalf("%d guesses, %d questions, want none", w.guesses, w.asked)
	}
}

func TestAQuestionThatFailsLetsNothingThrough(t *testing.T) {
	w := newWorld(t)
	w.askError = errors.New("the database is away")
	w.wantRefused("while the database is away", page(goodForm), http.StatusServiceUnavailable)
	if w.guesses != 0 {
		t.Fatal("a fault of ours counted as a guess")
	}
}

func TestTheEngineGetsOnlyWhatTheRelayWrote(t *testing.T) {
	w := newWorld(t)
	r := page(goodForm + "&extra=1")
	for name, value := range map[string]string{"Cookie": "kenwerk_session=secret", "Authorization": "Bearer secret", "X-Forwarded-For": "192.0.2.1",
		"X-Forwarded-Host": "elsewhere.example", "Referer": ownOrigin + "/pages/1", "Accept-Language": "nl"} {
		r.Header.Set(name, value)
	}
	if got := w.serve(r); got.Code != http.StatusOK || got.Body.String() != "from the engine" {
		t.Fatalf("%d %q", got.Code, got.Body)
	}
	sent := w.seen[0]
	if sent.Method != http.MethodPost || sent.RequestURI != engineRoot+"/browser/0123abcd/cool.html?WOPISrc="+encoded || w.bodies[0] != goodForm {
		t.Fatalf("the engine got %s %s with %q", sent.Method, sent.RequestURI, w.bodies[0])
	}
	// net/http adds Connection, because the transport keeps none open.
	want := []string{"Accept-Encoding", "Accept-Language", "Connection", "Content-Length", "Content-Type", "User-Agent",
		"X-Forwarded-Host", "X-Forwarded-Proto", relayMark}
	if !slices.Equal(slices.Sorted(maps.Keys(sent.Header)), want) || sent.Host != "office.example.com" || sent.Header.Get("X-Forwarded-Host") != "office.example.com" {
		t.Fatalf("the engine got the headers %v of %s", sent.Header, sent.Host)
	}
}

func TestTheAnswerOfTheEngineIsFramedByKenwerkOnly(t *testing.T) {
	w := newWorld(t)
	w.answer = func(rw http.ResponseWriter, _ *http.Request) {
		h := rw.Header()
		h.Set("Set-Cookie", "engine=1")
		h.Set("X-Frame-Options", "SAMEORIGIN")
		h.Set("Content-Type", "text/html")
		h.Set("Access-Control-Allow-Origin", "*")
		h.Add("Content-Security-Policy", "default-src 'none'; Frame-Ancestors elsewhere.example; script-src 'self', object-src 'none'")
	}
	got := w.serve(page(goodForm)).Header()
	want := []string{"default-src 'none'; script-src 'self'", "object-src 'none'", "frame-ancestors " + ownOrigin}
	if !slices.Equal(got.Values("Content-Security-Policy"), want) {
		t.Errorf("the policies %q, want %q", got.Values("Content-Security-Policy"), want)
	}
	for _, name := range []string{"Set-Cookie", "X-Frame-Options", "Access-Control-Allow-Origin"} {
		if got.Get(name) != "" {
			t.Errorf("%s was passed on", name)
		}
	}
	if got.Get("Content-Type") != "text/html" || got.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("headers %v", got)
	}
}

func TestARedirectOfTheEngineIsNoAnswer(t *testing.T) {
	w := newWorld(t)
	w.answer = func(rw http.ResponseWriter, r *http.Request) {
		http.Redirect(rw, r, "https://elsewhere.example/", http.StatusFound)
	}
	if got := w.serve(page(goodForm)); got.Code != http.StatusBadGateway || got.Header().Get("Location") != "" {
		t.Fatalf("%d to %q", got.Code, got.Header().Get("Location"))
	}
}

func TestAnEngineThatDoesNotAnswerLeavesNoAddressInTheLog(t *testing.T) {
	w := newWorld(t)
	w.engine.Close()
	if got := w.serve(downloadOf(document)); got.Code != http.StatusBadGateway {
		t.Fatalf("%d", got.Code)
	}
	if line := w.log.String(); !strings.Contains(line, "does not answer") || strings.Contains(line, document) || strings.Contains(line, download) {
		t.Fatalf("the log says %q", line)
	}
}

// The engine's address can lead back to the relay itself, such as when it is Kenwerk's own.
func TestARequestThatComesBackToTheRelayEnds(t *testing.T) {
	w := newWorld(t)
	turns := 0
	w.answer = func(rw http.ResponseWriter, r *http.Request) {
		turns++
		if turns > 3 { // a relay that does not stop must fail this test, not run until it has no sockets left
			return
		}
		w.relay.Serve(rw, r, editorOrigin)
	}
	file := httptest.NewRequest(http.MethodGet, engineRoot+"/browser/0123abcd/bundle.js", nil)
	if got := w.serve(file); got.Code != http.StatusLoopDetected || turns != 1 {
		t.Fatalf("%d after %d turns", got.Code, turns)
	}
}
