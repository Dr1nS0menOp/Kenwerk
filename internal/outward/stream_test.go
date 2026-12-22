// SPDX-License-Identifier: Apache-2.0

package outward

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	testFileHost = "files.example.com"
	testSiteHost = "site.example.com"
	// testSignedQuery stands for the part of a download address that works as a credential.
	testSignedQuery = "token=not-a-real-credential"
)

// seen is one request that reached the test server.
type seen struct {
	host, authorization, cookie, path string
}

// rig is a TLS server that answers for every host a test names, and a fetcher that reaches it
// whatever host it is asked for, so redirects to other hosts can be watched without a network.
type rig struct {
	t        *testing.T
	mu       sync.Mutex
	requests []seen
	fetch    *fetcher
	// failDial makes a connection to this host fail, with the address in the error.
	failDial string
}

func newRig(t *testing.T, handler func(w http.ResponseWriter, r *http.Request, n int)) *rig {
	t.Helper()
	g := &rig{t: t}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.mu.Lock()
		g.requests = append(g.requests, seen{host: r.Host, authorization: r.Header.Get("Authorization"), cookie: r.Header.Get("Cookie"), path: r.URL.Path})
		n := len(g.requests)
		g.mu.Unlock()
		handler(w, r, n)
	}))
	t.Cleanup(srv.Close)
	base := srv.Client().Transport.(*http.Transport).Clone()
	base.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, _, _ := net.SplitHostPort(address)
		if g.failDial != "" && host == g.failDial {
			return nil, errors.New("dial " + address + " refused by the test")
		}
		return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
	}
	g.fetch = &fetcher{client: &http.Client{Transport: base, CheckRedirect: noRedirect}, downloadHost: testFileHost, idle: 2 * time.Second}
	return g
}

func (g *rig) count() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.requests)
}

func (g *rig) request(i int) seen {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.requests[i]
}

// mustParse stands for a check that passed: these tests are about what follows it.
func mustParse(t *testing.T, address string) checkedAddress {
	t.Helper()
	u, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	return checkedAddress{u}
}

func siteGet(redirect RedirectRule) GetRequest {
	return GetRequest{URL: "https://" + testSiteHost + "/wiki/api/v2/spaces", Authorization: "Basic dGVzdA==", Redirect: redirect, MaxBytes: 1 << 20}
}

func redirectTo(location string) func(http.ResponseWriter, *http.Request, int) {
	return func(w http.ResponseWriter, _ *http.Request, _ int) {
		w.Header().Set("Location", location)
		w.WriteHeader(http.StatusFound)
	}
}

// A download is sent only to the host the site names for files, and to no other host, however
// close the name looks. The call that was refused must have made no second request.
func TestARedirectToAnyOtherHostIsRefused(t *testing.T) {
	for _, location := range []string{
		"https://files.example.com.evil.example/f?" + testSignedQuery,
		"https://evil-files.example.com/f",
		"https://sub.files.example.com/f",
		"https://files.example.com@evil.example/f",
		"https://user@files.example.com/f",
		"https://" + testSiteHost + "/other",
		"https://files.example.com:8443/f",
		"http://files.example.com/f",
		"//files.example.com/f",
		"/relative/path",
		"ftp://files.example.com/f",
		"https://user:pass@files.example.com/f",
		"",
	} {
		g := newRig(t, redirectTo(location))
		_, err := g.fetch.get(context.Background(), mustParse(t, siteGet(DownloadHostOnly).URL), siteGet(DownloadHostOnly))
		if !errors.Is(err, ErrRedirectRefused) {
			t.Errorf("%q: got %v, want the refusal of a redirect", location, err)
		}
		if n := g.count(); n != 1 {
			t.Errorf("%q: %d requests reached the server, want only the first", location, n)
		}
	}
}

func TestARedirectIsRefusedByACallThatAllowsNone(t *testing.T) {
	g := newRig(t, redirectTo("https://"+testFileHost+"/f"))
	_, err := g.fetch.get(context.Background(), mustParse(t, siteGet(NoRedirect).URL), siteGet(NoRedirect))
	if !errors.Is(err, ErrRedirectRefused) {
		t.Fatalf("got %v, want the refusal of a redirect", err)
	}
	if n := g.count(); n != 1 {
		t.Fatalf("%d requests reached the server", n)
	}
}

func TestASecondRedirectIsRefused(t *testing.T) {
	g := newRig(t, redirectTo("https://"+testFileHost+"/f?"+testSignedQuery))
	_, err := g.fetch.get(context.Background(), mustParse(t, siteGet(DownloadHostOnly).URL), siteGet(DownloadHostOnly))
	if !errors.Is(err, ErrRedirectRefused) {
		t.Fatalf("got %v, want the refusal of a second redirect", err)
	}
	if n := g.count(); n != 2 {
		t.Fatalf("%d requests reached the server, want the call and one redirect", n)
	}
}

func TestTheRedirectCarriesNoCredentials(t *testing.T) {
	g := newRig(t, func(w http.ResponseWriter, r *http.Request, n int) {
		if n == 1 {
			// A cookie the site sets must not follow either.
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "x"}) //nolint:gosec // G124: the cookie is the bait of this test
			redirectTo("https://"+testFileHost+"/f?"+testSignedQuery)(w, r, n)
			return
		}
		_, _ = io.WriteString(w, "file bytes")
	})
	req := siteGet(DownloadHostOnly)
	req.Authorization = "Bearer must-not-follow"
	stream, err := g.fetch.get(context.Background(), mustParse(t, req.URL), req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stream.Body.Close() }()
	body, err := io.ReadAll(stream.Body)
	if err != nil || string(body) != "file bytes" {
		t.Fatalf("body %q, err %v", body, err)
	}
	wantRedirectWithoutCredentials(t, g)
	if !stream.Redirected {
		t.Error("the stream does not say it was redirected")
	}
}

// wantRedirectWithoutCredentials checks that the call went to the site with its credential and that
// the second request went to the host of downloads with none.
func wantRedirectWithoutCredentials(t *testing.T, g *rig) {
	t.Helper()
	first, second := g.request(0), g.request(1)
	if first.host != testSiteHost || first.authorization != "Bearer must-not-follow" {
		t.Errorf("the first call: %+v", first)
	}
	if second.host != testFileHost {
		t.Errorf("the redirect went to %q", second.host)
	}
	if second.authorization != "" || second.cookie != "" {
		t.Errorf("the redirect carried credentials: %+v", second)
	}
}

// A refused redirect and a failed one both name the host at most: the address of a download is
// signed, and works as a credential for as long as it lives.
func TestNoErrorHoldsTheSignedAddressOfADownload(t *testing.T) {
	g := newRig(t, redirectTo("https://"+testFileHost+"/f?"+testSignedQuery))
	g.failDial = testFileHost
	_, err := g.fetch.get(context.Background(), mustParse(t, siteGet(DownloadHostOnly).URL), siteGet(DownloadHostOnly))
	if err == nil {
		t.Fatal("the failed download was not an error")
	}
	if strings.Contains(err.Error(), "not-a-real-credential") || strings.Contains(err.Error(), "token=") {
		t.Fatalf("the error holds the signed address: %v", err)
	}
	refused := newRig(t, redirectTo("https://evil.example/f?"+testSignedQuery))
	_, err = refused.fetch.get(context.Background(), mustParse(t, siteGet(DownloadHostOnly).URL), siteGet(DownloadHostOnly))
	if err == nil || strings.Contains(err.Error(), "not-a-real-credential") {
		t.Fatalf("the refusal holds the signed address: %v", err)
	}
}

func TestAnAnswerOfAnotherKindThanARedirectIsReturnedAsItIs(t *testing.T) {
	g := newRig(t, func(w http.ResponseWriter, _ *http.Request, _ int) {
		w.Header().Set("Retry-After", "7")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	stream, err := g.fetch.get(context.Background(), mustParse(t, siteGet(NoRedirect).URL), siteGet(NoRedirect))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stream.Body.Close() }()
	if stream.Status != http.StatusTooManyRequests || stream.Header.Get("Retry-After") != "7" {
		t.Fatalf("status %d, headers %v", stream.Status, stream.Header)
	}
}

func TestABodyPastTheLimitIsAnErrorAndNeverATruncatedBody(t *testing.T) {
	g := newRig(t, func(w http.ResponseWriter, _ *http.Request, _ int) {
		w.Header().Set("Transfer-Encoding", "chunked")
		_, _ = io.WriteString(w, strings.Repeat("x", 100))
	})
	req := siteGet(NoRedirect)
	req.MaxBytes = 10
	stream, err := g.fetch.get(context.Background(), mustParse(t, req.URL), req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stream.Body.Close() }()
	if _, err := io.ReadAll(stream.Body); !errors.Is(err, ErrBodyTooLarge) {
		t.Fatalf("got %v, want the error of a body that is too large", err)
	}
}

func TestABodyThatAnnouncesMoreThanTheLimitIsRefusedAtOnce(t *testing.T) {
	g := newRig(t, func(w http.ResponseWriter, _ *http.Request, _ int) {
		w.Header().Set("Content-Length", "100")
		_, _ = io.WriteString(w, strings.Repeat("x", 100))
	})
	req := siteGet(NoRedirect)
	req.MaxBytes = 10
	if _, err := g.fetch.get(context.Background(), mustParse(t, req.URL), req); !errors.Is(err, ErrBodyTooLarge) {
		t.Fatalf("got %v, want the error of a body that is too large", err)
	}
}

func TestABodyThatStopsSendingEnds(t *testing.T) {
	release := make(chan struct{})
	g := newRig(t, func(w http.ResponseWriter, _ *http.Request, _ int) {
		_, _ = io.WriteString(w, "start")
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-time.After(5 * time.Second):
		}
	})
	t.Cleanup(func() { close(release) })
	g.fetch.idle = 100 * time.Millisecond
	stream, err := g.fetch.get(context.Background(), mustParse(t, siteGet(NoRedirect).URL), siteGet(NoRedirect))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stream.Body.Close() }()
	began := time.Now()
	if _, err := io.ReadAll(stream.Body); err == nil {
		t.Fatal("a body that stopped was read to its end")
	}
	if time.Since(began) > 3*time.Second {
		t.Fatal("the stalled body held the call for too long")
	}
}

func TestTheHostOfDownloadsIsTheOneTheSiteSendsFilesTo(t *testing.T) {
	if downloadHost != "api.media.atlassian.com" {
		t.Fatalf("the host of downloads is %q", downloadHost)
	}
}
