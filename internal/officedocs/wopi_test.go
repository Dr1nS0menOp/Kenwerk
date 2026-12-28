// SPDX-License-Identifier: Apache-2.0

package officedocs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

const (
	testHost = "http://kenwerk.engine:8081"
	testCall = FilesPath + "f?access_token=t"
)

// newAdapter gives an engine and the adapter for it, before anything was read.
func newAdapter(t *testing.T) (*testutil.OfficeEngine, *WOPI) {
	t.Helper()
	engine := testutil.NewOfficeEngine(t)
	host, err := url.Parse(testHost)
	if err != nil {
		t.Fatal(err)
	}
	return engine, NewWOPI(engine.URL(), host)
}

// newKnownAdapter gives an adapter that has read what its engine offers.
func newKnownAdapter(t *testing.T) (*testutil.OfficeEngine, *WOPI) {
	t.Helper()
	engine, w := newAdapter(t)
	if err := w.Discover(context.Background()); err != nil {
		t.Fatal(err)
	}
	return engine, w
}

func incoming(h http.Header) IncomingCall {
	return IncomingCall{Token: "t", File: "f", RequestURI: testCall, Header: h}
}

func signedNow(e *testutil.OfficeEngine) IncomingCall {
	return incoming(e.Sign("t", testHost+testCall, time.Now()))
}

func TestACallSignedByTheEngineIsProved(t *testing.T) {
	engine, w := newKnownAdapter(t)
	if err := w.Incoming(context.Background(), signedNow(engine)); err != nil {
		t.Fatal(err)
	}
	if engine.Asked() != 1 {
		t.Fatalf("the engine was asked %d times, want once", engine.Asked())
	}
}

func TestACallIsJudgedByTheKnownKeysWithoutAskingTheEngine(t *testing.T) {
	engine, w := newKnownAdapter(t)
	if !w.Proved(signedNow(engine)) {
		t.Fatal("a call signed by the engine is not proved")
	}
	engine.ReplaceKey()
	if w.Proved(signedNow(engine)) || engine.Asked() != 1 {
		t.Fatalf("a call with an unknown key was believed, or made Kenwerk ask the engine (%d times)", engine.Asked())
	}
}

func TestACallSignedForSomethingElseIsNotProved(t *testing.T) {
	engine, w := newKnownAdapter(t)
	for name, h := range map[string]http.Header{
		"another token":   engine.Sign("other", testHost+testCall, time.Now()),
		"another address": engine.Sign("t", testHost+FilesPath+"g?access_token=t", time.Now()),
		"another host":    engine.Sign("t", "http://elsewhere:8081"+testCall, time.Now()),
	} {
		if err := w.Incoming(context.Background(), incoming(h)); !errors.Is(err, errProofFailed) {
			t.Errorf("signed for %s: %v", name, err)
		}
	}
	moved := engine.Sign("t", testHost+testCall, time.Now())
	moved.Set("X-WOPI-TimeStamp", engine.Sign("t", testHost+testCall, time.Now().Add(-time.Minute)).Get("X-WOPI-TimeStamp"))
	if err := w.Incoming(context.Background(), incoming(moved)); !errors.Is(err, errProofFailed) {
		t.Errorf("signed for another moment: %v", err)
	}
}

func TestAnAddressOutsideTheFilesIsNotProved(t *testing.T) {
	engine, w := newKnownAdapter(t)
	// A request line may hold a full address. Behind the host of Kenwerk that would be another one.
	for _, uri := range []string{"http://elsewhere/wopi/files/f", "/other", ""} {
		call := IncomingCall{Token: "t", File: "f", RequestURI: uri, Header: engine.Sign("t", testHost+uri, time.Now())}
		if err := w.Incoming(context.Background(), call); !errors.Is(err, errProofFailed) {
			t.Errorf("%q: %v", uri, err)
		}
	}
}

func TestAChangedKeyIsFetchedOnceAndTheCallGoesOn(t *testing.T) {
	engine, w := newKnownAdapter(t)
	engine.ReplaceKey()
	if err := w.Incoming(context.Background(), signedNow(engine)); err != nil {
		t.Fatalf("a call signed with the new key: %v", err)
	}
	if engine.Asked() != 2 {
		t.Fatalf("the engine was asked %d times, want twice", engine.Asked())
	}
}

func TestWhileKeysChangeEitherSideMayBeOneKeyBehind(t *testing.T) {
	engine, w := newKnownAdapter(t)
	before := signedNow(engine)
	engine.RotateKey()
	after := signedNow(engine)
	if err := w.Incoming(context.Background(), after); err != nil {
		t.Fatalf("an engine one key ahead: %v", err)
	}
	if engine.Asked() != 1 {
		t.Fatal("the proof with the key before was not used")
	}
	if err := w.Discover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := w.Incoming(context.Background(), before); err != nil {
		t.Fatalf("a call signed before the change: %v", err)
	}
	if err := w.Incoming(context.Background(), signedNow(engine)); err != nil {
		t.Fatalf("a call signed after the change: %v", err)
	}
	if engine.Asked() != 2 {
		t.Fatal("the key before or the new key was not used")
	}
}

func TestWrongProofsAskTheEngineForItsKeysAtMostOnceInAWhile(t *testing.T) {
	engine, w := newKnownAdapter(t)
	wrong := incoming(engine.Sign("other", testHost+testCall, time.Now()))
	for range 20 {
		if err := w.Incoming(context.Background(), wrong); err == nil {
			t.Fatal("a wrong proof passed")
		}
	}
	if engine.Asked() != 2 {
		t.Fatalf("20 wrong proofs asked the engine %d times, want once after the first read", engine.Asked()-1)
	}
	w.refetchedAt = time.Now().Add(-refetchEvery)
	_ = w.Incoming(context.Background(), wrong)
	if engine.Asked() != 3 {
		t.Fatal("after the wait the engine was not asked again")
	}
}

func TestACallThatWaitedForTheKeysUsesThoseAnotherCallFetched(t *testing.T) {
	engine, w := newKnownAdapter(t)
	known := w.found.Load()
	if err := w.Discover(context.Background()); err != nil {
		t.Fatal(err)
	}
	fresh, err := w.refetch(context.Background(), known)
	if err != nil || fresh == known || engine.Asked() != 2 {
		t.Fatalf("fresh %v, %v, asked %d times", fresh != known, err, engine.Asked())
	}
}

func TestAFetchOfTheKeysOutlivesTheCallThatStartedIt(t *testing.T) {
	engine, w := newKnownAdapter(t)
	engine.ReplaceKey()
	gone, leave := context.WithCancel(context.Background())
	leave()
	if err := w.Incoming(gone, signedNow(engine)); err != nil {
		t.Fatalf("the fetch ended with the call: %v", err)
	}
}

func TestADiscoveryThatCannotBeTrustedIsRefused(t *testing.T) {
	engine, w := newAdapter(t)
	text := func(body string) http.HandlerFunc {
		return func(rw http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(rw, body) }
	}
	valid := `<wopi-discovery><proof-key modulus="` + strings.Repeat("/", 344) + `" exponent="AQAB"/></wopi-discovery>`
	elsewhere := httptest.NewServer(text(valid))
	t.Cleanup(elsewhere.Close)
	for name, h := range map[string]http.HandlerFunc{
		"a redirect": func(rw http.ResponseWriter, r *http.Request) {
			http.Redirect(rw, r, elsewhere.URL, http.StatusFound)
		},
		"an error":           func(rw http.ResponseWriter, _ *http.Request) { rw.WriteHeader(http.StatusBadGateway) },
		"too large":          text(valid + strings.Repeat(" ", maxDiscoveryBytes)),
		"not XML":            text("hello"),
		"another list":       text("<other/>"),
		"no key":             text("<wopi-discovery></wopi-discovery>"),
		"a small key":        text(`<wopi-discovery><proof-key modulus="` + strings.Repeat("/", 172) + `" exponent="AQAB"/></wopi-discovery>`),
		"a garbled key":      text(`<wopi-discovery><proof-key modulus="%" exponent="AQAB"/></wopi-discovery>`),
		"an exponent of one": text(`<wopi-discovery><proof-key modulus="` + strings.Repeat("/", 344) + `" exponent="AQ=="/></wopi-discovery>`),
	} {
		engine.AnswerWith(h)
		if err := w.Discover(context.Background()); err == nil || w.found.Load() != nil {
			t.Errorf("%s was taken: %v", name, err)
		}
	}
}

func TestAnEngineThatIsAwayKeepsItsKeysAndOneWithoutAKeyLosesThem(t *testing.T) {
	engine, w := newKnownAdapter(t)
	call := signedNow(engine)
	engine.AnswerWith(func(rw http.ResponseWriter, _ *http.Request) { rw.WriteHeader(http.StatusBadGateway) })
	if err := w.Discover(context.Background()); err == nil {
		t.Fatal("an engine that is away was read")
	}
	if err := w.Incoming(context.Background(), call); err != nil {
		t.Fatalf("a proved call was refused while the engine was away: %v", err)
	}
	engine.AnswerWith(func(rw http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(rw, "<wopi-discovery></wopi-discovery>")
	})
	if err := w.Discover(context.Background()); !errors.Is(err, errNoProofKey) {
		t.Fatalf("an engine without a key: %v", err)
	}
	if err := w.Incoming(context.Background(), call); err == nil {
		t.Fatal("a call was taken from an engine that no longer lists a key")
	}
}

func TestThePageOfAFileIsAPathOnTheEngineAndNeverItsHost(t *testing.T) {
	_, w := newKnownAdapter(t)
	page, err := w.FramePage(FrameRequest{Extension: "docx", Mode: ModeEdit, File: "f"})
	const want = "/office-engine/browser/0123abcd/cool.html?WOPISrc=http%3A%2F%2Fkenwerk.engine%3A8081%2Fwopi%2Ffiles%2Ff"
	if err != nil || page != want {
		t.Fatalf("page %q, %v", page, err)
	}
	if view, err := w.FramePage(FrameRequest{Extension: "docx", Mode: ModeView, File: "f"}); err != nil || view != want {
		t.Fatalf("a type with one page is not viewed on it: %q, %v", view, err)
	}
}

func TestAPageTheEngineCannotShowIsRefused(t *testing.T) {
	_, unread := newAdapter(t)
	_, w := newKnownAdapter(t)
	for name, c := range map[string]struct {
		adapter *WOPI
		in      FrameRequest
		code    string
	}{
		"nothing read yet": {unread, FrameRequest{Extension: "docx", Mode: ModeEdit}, "office_engine_not_ready"},
		"an unknown type":  {w, FrameRequest{Extension: "exe", Mode: ModeEdit}, "office_type_not_supported"},
		"a view-only type": {w, FrameRequest{Extension: "odt", Mode: ModeEdit}, "office_type_not_supported"},
	} {
		if _, err := c.adapter.FramePage(c.in); !isCode(err, c.code) {
			t.Errorf("%s: %v, want %s", name, err, c.code)
		}
	}
}

func isCode(err error, code string) bool {
	e, ok := apperr.As(err)
	return ok && e.Code == code
}

func TestAPageOutsideThePathsOfTheRelayIsNotOffered(t *testing.T) {
	engine, w := newAdapter(t)
	engine.AnswerWith(func(rw http.ResponseWriter, _ *http.Request) {
		key := strings.Repeat("/", 344)
		_, _ = fmt.Fprintf(rw, `<wopi-discovery><net-zone><app><action name="edit" ext="docx" urlsrc="http://x/office-engine/cool/adminws"/></app></net-zone>
			<proof-key modulus="%s" exponent="AQAB"/></wopi-discovery>`, key)
	})
	if err := w.Discover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := w.FramePage(FrameRequest{Extension: "docx", Mode: ModeEdit}); !isCode(err, "office_type_not_supported") {
		t.Fatalf("a page outside the paths of the relay: %v", err)
	}
}

func TestTheRelayPathsAreOnlyWhatABrowserNeeds(t *testing.T) {
	_, w := newAdapter(t)
	for path, want := range map[string]bool{
		"/office-engine/browser/0123abcd/cool.html":       true,
		"/office-engine/cool/ws":                          true,
		"/office-engine/cool/clipboard":                   true,
		"/office-engine/cool/adminws":                     false,
		"/office-engine/cool/convert-to":                  false,
		"/office-engine/hosting/discovery":                false,
		"/office-engine/browser/dist/admin/admin.html":    false,
		"/elsewhere/office-engine/browser/0123/cool.html": false,
	} {
		if got := w.RelayPaths().MatchString(path); got != want {
			t.Errorf("%s: %v, want %v", path, got, want)
		}
	}
}

func TestATokenGoesToThePageWithItsEndInMilliseconds(t *testing.T) {
	_, w := newAdapter(t)
	fields := w.OpenToken("raw", time.UnixMilli(1_800_000_000_123))
	if len(fields) != 2 || fields["access_token"] != "raw" || fields["access_token_ttl"] != "1800000000123" {
		t.Fatalf("fields %v", fields)
	}
}
