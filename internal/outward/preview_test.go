// SPDX-License-Identifier: Apache-2.0

package outward

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/tlsnote"
)

var allowedForTests = []string{"example.org", "docs.example.org", "xn--bcher-kva.example"}

// An address of a preview is refused when it is no plain https address, hides where it goes, or is
// outside the allowed domains. Refusals first (spec 127, D65 and D66).
func TestAPreviewAddressOfAnotherFormIsRefused(t *testing.T) {
	s := connectionService(t, true)
	for _, raw := range []string{
		"", "example.org", "/pages/1", "http://example.org/", "ftp://example.org/", "//example.org/", "https:example.org",
		"https:///x", "https://user@example.org/", "https://user:word@example.org/", "https://example.org:8443/",
		"https://example.org:80/", "https://exa mple.org/", "https://a..example.org/", "https://a!b.example.org/",
		"https://8.8.8.8/", "https://[2606:4700::1111]/", "https://" + strings.Repeat("a", 64) + ".example.org/",
		"https://example.org/" + strings.Repeat("a", 2048),
	} {
		if _, err := s.PreviewAddress(raw, append(allowedForTests, "8.8.8.8")); err != PreviewAddressForm {
			t.Errorf("%q: %v, want %v", raw, err, PreviewAddressForm)
		}
	}
}

// Domains match on whole labels, after case, the dot that ends a name and letters of other scripts
// are put in one form; an entry covers the names below it and never its neighbour or its parent.
func TestAPreviewAddressOutsideTheAllowedDomainsIsRefused(t *testing.T) {
	s := connectionService(t, true)
	for _, raw := range []string{"https://badexample.org/", "https://example.org.evil.example/", "https://org/x.example.org",
		"https://example.com/", "https://evil.example/?u=https://example.org/", "https://evil.example/#.example.org"} {
		if _, err := s.PreviewAddress(raw, allowedForTests); err != PreviewNotAllowed && err != PreviewAddressForm {
			t.Errorf("%q: %v, want a refusal", raw, err)
		}
	}
	if _, err := s.PreviewAddress("https://example.org/", nil); err != PreviewNotAllowed {
		t.Errorf("an address passed with no domain allowed: %v", err)
	}
	if _, err := s.PreviewAddress("https://example.org/", []string{""}); err != PreviewNotAllowed {
		t.Errorf("an empty entry covers every address: %v", err)
	}
}

func TestAnAllowedDomainCoversItselfAndEveryNameBelowIt(t *testing.T) {
	s := connectionService(t, false)
	for raw, want := range map[string][2]string{
		"https://example.org/a?b=c#d":            {"https://example.org/a?b=c", "example.org"},
		"https://EXAMPLE.org.:443/a%2Fb":         {"https://example.org/a%2Fb", "example.org"},
		"https://www.example.org":                {"https://www.example.org", "example.org"},
		"https://a.docs.example.org/":            {"https://a.docs.example.org/", "docs.example.org"},
		"https://B\u00fccher.example/":           {"https://xn--bcher-kva.example/", "xn--bcher-kva.example"},
		"https://\uff45xample\u3002org/fullwide": {"https://example.org/fullwide", "example.org"},
	} {
		a, err := s.PreviewAddress(raw, allowedForTests)
		if err != nil {
			t.Errorf("%q was refused: %v", raw, err)
			continue
		}
		if a.String() != want[0] || a.Domain() != want[1] {
			t.Errorf("%q became %q of %q, want %q of %q", raw, a, a.Domain(), want[0], want[1])
		}
	}
}

// The installation itself is refused also when an administrator allowed the domain it lies in, and
// a service that does not know its own host refuses everything.
func TestThePreviewOfThisInstallationIsRefused(t *testing.T) {
	s := connectionService(t, true)
	domains := []string{"example.com", "machine.localhost"}
	for _, raw := range []string{"https://wiki.example.com/pages/1", "https://WIKI.example.com./", "https://machine.localhost/"} {
		if _, err := s.PreviewAddress(raw, domains); err != PreviewOwnAddress {
			t.Errorf("%q: %v, want %v", raw, err, PreviewOwnAddress)
		}
	}
	if _, err := NewService(nil, Options{}).PreviewAddress("https://example.com/", domains); err != PreviewOwnAddress {
		t.Errorf("a service that does not know its host let an address pass: %v", err)
	}
}

// What a page names, such as its picture, stays within the domain that covers the page.
func TestAPictureOfAPreviewStaysWithinTheDomainOfItsPage(t *testing.T) {
	s := connectionService(t, false)
	page, err := s.PreviewAddress("https://www.example.org/news/one", allowedForTests)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"https://evil.example/p.png", "//evil.example/p.png", "http://example.org/p.png",
		"data:image/png;base64,AAAA", "javascript:1", "https://xn--bcher-kva.example/p.png", "https://10.1.2.3/p.png", "%zz",
		strings.Repeat("a", 2049)} {
		if got, err := s.Within(page, bad); !errors.Is(err, ErrRefused) {
			t.Errorf("%q became %v (%v)", bad, got, err)
		}
	}
	for ref, want := range map[string]string{"p.png": "https://www.example.org/news/p.png", "/p.png": "https://www.example.org/p.png",
		"https://img.example.org/p.png": "https://img.example.org/p.png"} {
		got, err := s.Within(page, ref)
		if err != nil || got.String() != want {
			t.Errorf("%q became %v (%v), want %s", ref, got, err, want)
		}
	}
}

func TestADomainForPreviewsIsOneNameAnOrganisationHolds(t *testing.T) {
	s := connectionService(t, true)
	for _, bad := range []string{"", " ", "com", "co.uk", "localhost", "a.localhost", "127.0.0.1", "[::1]", "8.8.8.8", "10.1", "https://example.org",
		"example.org/x", "example.org:443", "*.example.org", "user@example.org", ".example.org", "example..org", "wiki.example.com", "WIKI.example.com.",
		"github.io", "pages.dev", "blogspot.com", "s3.amazonaws.com", "azurewebsites.net", "GitHub.io.",
		strings.Repeat("a.", 130) + "org"} {
		if got, err := s.PreviewDomain(bad); err == nil {
			t.Errorf("%q was accepted as %q", bad, got)
		}
	}
	for raw, want := range map[string]string{"Example.ORG.": "example.org", " docs.example.org ": "docs.example.org",
		"b\u00fccher.example": "xn--bcher-kva.example", "example.com": "example.com", "intra.corp": "intra.corp",
		"one-team.github.io": "one-team.github.io"} {
		if got, err := s.PreviewDomain(raw); err != nil || got != want {
			t.Errorf("%q became %q (%v), want %q", raw, got, err, want)
		}
	}
	if _, err := NewService(nil, Options{}).PreviewDomain("example.org"); err == nil {
		t.Error("a service that does not know its host took a domain")
	}
}

// previewOf is a checked address of the test site.
func previewOf(t *testing.T, s *Service, raw string) PreviewAddress {
	t.Helper()
	a, err := s.PreviewAddress(raw, allowedForTests)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// A preview reaches the open internet only, also on an instance that opened private networks for
// its other calls and in a test build that lets those reach this machine.
func TestAPreviewReachesOnlyPublicAddressesWhateverTheInstanceAllows(t *testing.T) {
	s := connectionService(t, true)
	s.options.RefuseLoopback = false
	fence := s.previewFence(previewOf(t, s, "https://example.org/"))
	dial := fence.dialer(time.Second)
	for _, bad := range []string{"127.0.0.1", "::1", "0.0.0.0", "10.1.2.3", "10.9.8.7", "192.0.2.7", "192.168.1.60", "172.16.0.9", "fd12::9",
		"169.254.169.254", "fe80::1", "100.64.0.1", "198.18.0.1", "::ffff:127.0.0.1", "64:ff9b::7f00:1", "168.63.129.16"} {
		if err := dial.Control("tcp", net.JoinHostPort(bad, "443"), nil); !errors.Is(err, ErrRefused) {
			t.Errorf("connecting to %s was not refused: %v", bad, err)
		}
	}
	if !fence.allows(netip.MustParseAddr("8.8.8.8")) {
		t.Error("a public address was refused")
	}
	for _, other := range []string{"evil.example:443", "example.org:80", "8.8.8.8:443"} {
		if _, err := fence.dialContext(context.Background(), "tcp", other); !errors.Is(err, ErrRefused) {
			t.Errorf("a dial to %s was not refused: %v", other, err)
		}
	}
}

// testSite answers on this machine as example.org does. The client keeps everything of the real one but
// the address it connects to and the authority it trusts.
func testSite(t *testing.T, answer http.HandlerFunc) (*http.Client, PreviewAddress) {
	t.Helper()
	srv := httptest.NewTLSServer(answer)
	t.Cleanup(srv.Close)
	s := connectionService(t, false)
	a := previewOf(t, s, "https://example.org/page?q=1#part")
	fence := s.previewFence(a)
	transport := fence.previewTransport()
	transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
	}
	authorities := x509.NewCertPool()
	authorities.AddCert(srv.Certificate())
	transport.TLSClientConfig = &tls.Config{RootCAs: authorities, ServerName: "example.com", MinVersion: tls.VersionTLS12}
	return fence.clientOver(transport, PreviewTime), a
}

var pageForTests = previewAnswer{accept: "text/html", most: maxPreviewPage, kinds: []string{"text/html", "application/xhtml+xml"}}

func TestAnAnswerThatIsNotThePageItselfIsRefused(t *testing.T) {
	html := func(w http.ResponseWriter) { w.Header().Set("Content-Type", "text/html; charset=utf-8") }
	for name, c := range map[string]struct {
		answer http.HandlerFunc
		want   PreviewRefusal
	}{
		"a redirect": {func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/page" {
				t.Error("the redirect was followed")
			}
			http.Redirect(w, r, "https://example.org/other", http.StatusFound)
		}, PreviewRedirected},
		"an error page":          {func(w http.ResponseWriter, _ *http.Request) { html(w); w.WriteHeader(http.StatusNotFound) }, PreviewStatus},
		"a part of a page":       {func(w http.ResponseWriter, _ *http.Request) { html(w); w.WriteHeader(http.StatusPartialContent) }, PreviewStatus},
		"another kind of answer": {func(w http.ResponseWriter, _ *http.Request) { w.Header().Set("Content-Type", "application/json") }, PreviewWrongContent},
		"no kind at all":         {func(w http.ResponseWriter, _ *http.Request) { w.Header()["Content-Type"] = nil }, PreviewWrongContent},
		"a compressed answer": {func(w http.ResponseWriter, _ *http.Request) {
			html(w)
			w.Header().Set("Content-Encoding", "gzip")
		}, PreviewCompressed},
		"a size over the limit": {func(w http.ResponseWriter, _ *http.Request) {
			html(w)
			w.Header().Set("Content-Length", fmt.Sprint(maxPreviewPage+1))
			_, _ = w.Write([]byte("<title>"))
		}, PreviewTooLarge},
		"a body over the limit that names no size": {func(w http.ResponseWriter, _ *http.Request) {
			html(w)
			w.(http.Flusher).Flush()
			_, _ = w.Write(bytes.Repeat([]byte("a"), maxPreviewPage+1))
		}, PreviewTooLarge},
		"a head over the limit": {func(w http.ResponseWriter, _ *http.Request) {
			html(w)
			w.Header().Set("X-Long", strings.Repeat("a", 2*maxPreviewHeaders))
		}, PreviewUnreachable},
	} {
		client, a := testSite(t, c.answer)
		if body, _, err := fetchPreview(context.Background(), client, a, pageForTests); err != c.want || body != nil {
			t.Errorf("%s: %d bytes and %v, want %v", name, len(body), err, c.want)
		}
	}
}

// The time covers the whole answer, so a site that sends a byte now and then ends the fetch too.
func TestASlowAnswerEndsWithTheTimeOfThePreview(t *testing.T) {
	client, a := testSite(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		for r.Context().Err() == nil {
			_, _ = w.Write([]byte("a"))
			w.(http.Flusher).Flush()
			time.Sleep(10 * time.Millisecond)
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if _, _, err := fetchPreview(ctx, client, a, pageForTests); err != PreviewUnreachable {
		t.Fatalf("got %v, want %v", err, PreviewUnreachable)
	}
}

func TestTheClientOfAPreviewHasItsTime(t *testing.T) {
	s := connectionService(t, false)
	if got := s.previewClient(previewOf(t, s, "https://example.org/")).Timeout; got != PreviewTime {
		t.Fatalf("the client waits %v, want %v", got, PreviewTime)
	}
}

// Nothing of the reader or the installation goes out: the request holds these headers and no others.
func TestAPreviewSendsNothingButTheAddressAndFixedHeaders(t *testing.T) {
	var got *http.Request
	client, a := testSite(t, func(w http.ResponseWriter, r *http.Request) {
		got = r.Clone(context.Background())
		w.Header().Set("Content-Type", "text/html; charset=iso-8859-1")
		w.Header().Set("Set-Cookie", "a=b")
		_, _ = w.Write(bytes.Repeat([]byte("a"), maxPreviewPage))
	})
	for range 2 {
		body, contentType, err := fetchPreview(context.Background(), client, a, pageForTests)
		if err != nil {
			t.Fatal(err)
		}
		if len(body) != maxPreviewPage || contentType != "text/html; charset=iso-8859-1" {
			t.Fatalf("%d bytes of %q", len(body), contentType)
		}
	}
	if sent := got.Method + " " + got.Host + got.URL.String(); sent != "GET example.org/page?q=1" {
		t.Errorf("sent %s", sent)
	}
	names := slices.Sorted(maps.Keys(got.Header))
	// Connection: close comes from the client that keeps no connection.
	if want := []string{"Accept", "Accept-Encoding", "Connection", "User-Agent"}; !slices.Equal(names, want) {
		t.Errorf("sent the headers %v, want %v", names, want)
	}
	if got.Header.Get("User-Agent") != "Kenwerk" || got.Header.Get("Accept-Encoding") != "identity" {
		t.Errorf("sent %v", got.Header)
	}
}

// A certificate of another name ends the call: a preview never goes on without the check.
func TestAPreviewOfASiteWithAnotherCertificateIsRefused(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	s := connectionService(t, false)
	a := previewOf(t, s, "https://example.org/")
	fence := s.previewFence(a)
	transport := fence.previewTransport()
	transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
	}
	if _, _, err := fetchPreview(context.Background(), fence.clientOver(transport, PreviewTime), a, pageForTests); err != PreviewUnreachable {
		t.Fatalf("got %v, want %v", err, PreviewUnreachable)
	}
}

// The name of the site is noted nowhere: any writer may choose it, and the book of TLS is bounded.
func TestAPreviewLeavesNoNoteOfItsTLS(t *testing.T) {
	s := connectionService(t, false)
	s.options.TLSNotes = tlsnote.NewBook(slog.New(slog.DiscardHandler))
	if s.previewFence(previewOf(t, s, "https://example.org/")).o.TLSNotes != nil {
		t.Fatal("a preview would note its host in the book of TLS")
	}
}
