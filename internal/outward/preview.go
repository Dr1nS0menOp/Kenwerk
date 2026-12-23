// SPDX-License-Identifier: Apache-2.0

package outward

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"golang.org/x/net/publicsuffix"

	"github.com/kenwerk/kenwerk/internal/apperr"
)

// The preview of an outside page (spec 127, EDT-067) is the one call whose address any writer may
// choose, so its fence is the narrowest: https on its normal port, a name within a domain an
// administrator allowed for previews, an address on the open internet whatever the instance allows
// other calls, no redirect, nothing sent but two fixed headers, and an answer read up to a limit.

const (
	// PreviewTime bounds everything one preview fetches, its page and its picture together.
	PreviewTime = 10 * time.Second

	maxPreviewAddress = 2048
	maxPreviewHeaders = 64 << 10
	maxPreviewPage    = 512 << 10
	maxPreviewPicture = 1 << 20
	maxLabelLen       = 63
)

// PreviewRefusal says why a preview was not fetched, in fixed words, so a log line can say it
// without a word that the other site chose. It never reaches a reader.
type PreviewRefusal string

// Why a preview was not fetched.
const (
	PreviewAddressForm  PreviewRefusal = "the address is not a plain https address"
	PreviewNotAllowed   PreviewRefusal = "the domain is not allowed"
	PreviewOwnAddress   PreviewRefusal = "the address is this installation or this machine"
	PreviewNotPublic    PreviewRefusal = "the name leads to an address that is not public"
	PreviewUnreachable  PreviewRefusal = "the site did not answer in time or as https"
	PreviewRedirected   PreviewRefusal = "the site answered with a redirect"
	PreviewStatus       PreviewRefusal = "the site did not answer with the page"
	PreviewCompressed   PreviewRefusal = "the answer is compressed, which was not asked for"
	PreviewWrongContent PreviewRefusal = "the answer is not a web page"
	PreviewTooLarge     PreviewRefusal = "the answer is too large"
)

func (r PreviewRefusal) Error() string { return "outward: no preview: " + string(r) }

// Is makes every refusal an ErrRefused, as other calls that were not made are.
func (r PreviewRefusal) Is(target error) bool { return target == ErrRefused }

// PreviewAddress is an address a preview may be fetched from. Only PreviewAddress and Within of
// this package make one, so holding one means that its form and its domain were checked.
type PreviewAddress struct {
	url *url.URL
	// domain is the entry of the administrator's list that covers the address.
	domain string
}

// String is the address as it is fetched: the host in its one form, and no fragment.
func (a PreviewAddress) String() string { return a.url.String() }

// Domain is the entry of the administrator's list that covers the address.
func (a PreviewAddress) Domain() string { return a.domain }

// Within checks an address that the page at a names, such as the one of its picture: it may be
// relative, and it must lie within the same allowed domain as the page.
func (s *Service) Within(a PreviewAddress, reference string) (PreviewAddress, error) {
	if len(reference) > maxPreviewAddress {
		return PreviewAddress{}, PreviewAddressForm
	}
	u, err := a.url.Parse(reference)
	if err != nil {
		return PreviewAddress{}, PreviewAddressForm
	}
	return s.previewAddress(u, []string{a.domain})
}

// PreviewAddress checks an address against the domains an administrator allowed for previews.
func (s *Service) PreviewAddress(address string, domains []string) (PreviewAddress, error) {
	if len(address) > maxPreviewAddress {
		return PreviewAddress{}, PreviewAddressForm
	}
	u, err := url.Parse(address)
	if err != nil {
		return PreviewAddress{}, PreviewAddressForm
	}
	return s.previewAddress(u, domains)
}

func (s *Service) previewAddress(u *url.URL, domains []string) (PreviewAddress, error) {
	if !isPlainHTTPS(u) {
		return PreviewAddress{}, PreviewAddressForm
	}
	host, err := canonicalHost(u.Hostname())
	if err != nil || !isDomainName(host) {
		return PreviewAddress{}, PreviewAddressForm
	}
	// The host of the installation is refused also when an allowed domain covers it.
	if s.isOwnOrUnclear(u) || s.options.isThisMachine(host) {
		return PreviewAddress{}, PreviewOwnAddress
	}
	domain := coveringDomain(host, domains)
	if domain == "" {
		return PreviewAddress{}, PreviewNotAllowed
	}
	clean := &url.URL{Scheme: "https", Host: host, Path: u.Path, RawPath: u.RawPath, RawQuery: u.RawQuery}
	return PreviewAddress{url: clean, domain: domain}, nil
}

// isPlainHTTPS says whether an address is https on its normal port, with nothing to log in with.
func isPlainHTTPS(u *url.URL) bool {
	return u.Scheme == "https" && u.Opaque == "" && u.User == nil && (u.Port() == "" || u.Port() == "443")
}

// coveringDomain is the longest of the domains that is the host itself or a name above it, on
// whole labels: example.com covers docs.example.com and never badexample.com.
func coveringDomain(host string, domains []string) string {
	longest := ""
	for _, d := range domains {
		if d != "" && (host == d || strings.HasSuffix(host, "."+d)) && len(d) > len(longest) {
			longest = d
		}
	}
	return longest
}

// isDomainName says whether a host in canonical form is a name with at least two labels, each of
// letters, digits, hyphens and underscores, whose last one is not a number: the resolvers of some
// systems read a name that ends in a number as an address.
func isDomainName(host string) bool {
	if len(host) > maxHostLen {
		return false
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return false
	}
	labels := strings.Split(host, ".")
	for _, label := range labels {
		if label == "" || len(label) > maxLabelLen || strings.Trim(label, "abcdefghijklmnopqrstuvwxyz0123456789-_") != "" {
			return false
		}
	}
	top := labels[len(labels)-1]
	return len(labels) > 1 && top[0] >= 'a' && top[0] <= 'z'
}

// PreviewDomain puts a domain that an administrator allows in its one form, or refuses it. An entry
// covers every name below it, so an ending under which anyone may register, such as com or co.uk,
// is refused.
func (s *Service) PreviewDomain(domain string) (string, error) {
	host, err := canonicalHost(strings.TrimSpace(domain))
	if err != nil || !isDomainName(host) {
		return "", apperr.Invalid("A domain is a name such as example.com, without https://, a port or a path.")
	}
	if s.ownHost == "" || host == s.ownHost || s.options.isThisMachine(host) {
		return "", errOwnOrigin()
	}
	// An ending with a dot in it is on the list of public endings, also when a company runs it, as
	// github.io; one without a dot that nobody manages is a name of an internal network.
	if ending, managed := publicsuffix.PublicSuffix(host); ending == host && (managed || strings.Contains(ending, ".")) {
		return "", apperr.Invalid("Anyone may register a name below this ending. Name the domain of one organisation.")
	}
	return host, nil
}

// PreviewPage fetches a page and gives its bytes and its Content-Type.
func (s *Service) PreviewPage(ctx context.Context, a PreviewAddress) (page []byte, contentType string, err error) {
	return fetchPreview(ctx, s.previewClient(a), a, previewAnswer{accept: "text/html,application/xhtml+xml", most: maxPreviewPage, kinds: []string{"text/html", "application/xhtml+xml"}})
}

// PreviewPicture fetches a picture. Its Content-Type is not looked at: the caller reads what it is
// from its bytes.
func (s *Service) PreviewPicture(ctx context.Context, a PreviewAddress) ([]byte, error) {
	picture, _, err := fetchPreview(ctx, s.previewClient(a), a, previewAnswer{accept: "image/png,image/jpeg,image/gif", most: maxPreviewPicture})
	return picture, err
}

// previewFence is the connection of one preview: its own host on the open internet, and never this
// machine, whatever the options of the service say.
func (s *Service) previewFence(a PreviewAddress) connection {
	c := s.connection(a.url, false)
	c.o.RefuseLoopback = true
	// Any writer may name a host below an allowed domain, so noting each would fill the book of the
	// Cryptography page, which holds a fixed number.
	c.o.TLSNotes = nil
	return c
}

func (s *Service) previewClient(a PreviewAddress) *http.Client {
	c := s.previewFence(a)
	return c.clientOver(c.previewTransport(), PreviewTime)
}

// previewTransport asks for no compression, so a small answer cannot grow while it is read, and
// reads a bounded head.
func (c connection) previewTransport() *http.Transport {
	t := c.transport()
	t.DisableCompression = true
	t.MaxResponseHeaderBytes = maxPreviewHeaders
	return t
}

// previewAnswer is what a fetch takes: how much, and of which kinds; no kinds is any.
type previewAnswer struct {
	accept string
	most   int64
	kinds  []string
}

func fetchPreview(ctx context.Context, client *http.Client, a PreviewAddress, want previewAnswer) ([]byte, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.url.String(), nil)
	if err != nil {
		return nil, "", PreviewAddressForm
	}
	// Nothing of the reader, the page or the installation goes out: these three are all.
	req.Header = http.Header{"User-Agent": {"Kenwerk"}, "Accept": {want.accept}, "Accept-Encoding": {"identity"}}
	// The address is a PreviewAddress: within a domain an administrator allowed, bound to its host,
	// and connected to a public address only, checked at the moment of connecting (spec 127, D22).
	// codeql[go/request-forgery]
	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, ErrRefused) {
			return nil, "", PreviewNotPublic
		}
		return nil, "", PreviewUnreachable
	}
	defer func() { _ = resp.Body.Close() }()
	if err := want.refuses(resp); err != nil {
		return nil, "", err
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, want.most+1))
	if err != nil {
		return nil, "", PreviewUnreachable
	}
	if int64(len(body)) > want.most {
		return nil, "", PreviewTooLarge
	}
	return body, resp.Header.Get("Content-Type"), nil
}

// refuses judges an answer by its head, before a byte of its body is read.
func (want previewAnswer) refuses(resp *http.Response) error {
	switch {
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		return PreviewRedirected
	case resp.StatusCode != http.StatusOK:
		return PreviewStatus
	case resp.Header.Get("Content-Encoding") != "" && !strings.EqualFold(resp.Header.Get("Content-Encoding"), "identity"):
		return PreviewCompressed
	case resp.ContentLength > want.most:
		return PreviewTooLarge
	}
	return want.refusesKind(resp.Header.Get("Content-Type"))
}

func (want previewAnswer) refusesKind(contentType string) error {
	if len(want.kinds) == 0 {
		return nil
	}
	kind, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return PreviewWrongContent
	}
	for _, k := range want.kinds {
		if kind == k {
			return nil
		}
	}
	return PreviewWrongContent
}
