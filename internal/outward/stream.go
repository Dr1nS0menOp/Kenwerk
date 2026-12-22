// SPDX-License-Identifier: Apache-2.0

package outward

// The streaming GET that imports use (spec 125, D7, SEC-357). It differs from Post in what it must
// get right: it carries a credential, it may be followed by one redirect to a fixed host, and it
// reads answers and files that are larger than Post's 64 KiB.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync/atomic"
	"time"
)

// downloadHost is the host that a Confluence Cloud site sends the download of a file to (spec 125,
// V1). It is a name in the code, never a setting and never taken from an answer: a redirect to any
// other host is refused.
const downloadHost = "api.media.atlassian.com"

const (
	// noProgressTimeout is how long a call may wait for its answer, and a body for its next byte.
	noProgressTimeout = 60 * time.Second
	httpsPort         = "443"
)

// ErrRedirectRefused says a redirect was not followed. It is an ErrRefused too.
var ErrRedirectRefused = fmt.Errorf("%w: a redirect was not followed", ErrRefused)

// ErrBodyTooLarge says an answer is larger than the call allows. The body is never cut short and
// handed on as if it were whole.
var ErrBodyTooLarge = errors.New("outward: the answer is larger than allowed")

// ErrBodyStalled says an answer stopped coming.
var ErrBodyStalled = errors.New("outward: the answer stopped coming")

// RedirectRule says which redirect a call follows.
type RedirectRule uint8

// The redirects a call may follow.
const (
	// NoRedirect follows none: a redirect is an error.
	NoRedirect RedirectRule = iota
	// DownloadHostOnly follows one redirect, to the fixed host of downloads, without credentials.
	DownloadHostOnly
)

// GetRequest is one streaming GET.
type GetRequest struct {
	// URL is the address, which must pass Target.
	URL string
	// Authorization is the value of the header of that name. It goes to URL and never to a redirect.
	Authorization string
	Redirect      RedirectRule
	// MaxBytes is the most the body may hold; more is ErrBodyTooLarge.
	MaxBytes int64
}

// Stream is an answer whose body is still being read. The caller closes it.
type Stream struct {
	Status int
	Header http.Header
	Body   io.ReadCloser
	// Redirected says the body came from the host of downloads.
	Redirected bool
}

// Get makes a GET to an allowed address and streams the answer.
func (s *Service) Get(ctx context.Context, req GetRequest) (*Stream, error) {
	to, err := s.check(ctx, req.URL)
	if err != nil {
		return nil, err
	}
	return s.fetch.get(ctx, to, req)
}

// fetcher makes the streaming calls. Its client follows no redirect by itself: net/http would keep
// or strip headers by its own rules, and a credential must never depend on them.
type fetcher struct {
	client       *http.Client
	downloadHost string
	idle         time.Duration
}

func newFetcher(o Options) *fetcher { return newFetcherWithPatience(o, noProgressTimeout) }

// newFetcherWithPatience sets how long a call waits at each step: for the connection, for the
// handshake, for the headers of the answer and for the next byte of its body. The timeouts go on the
// transport before the notes of TLS wrap it, because a wrapped transport cannot be reached.
func newFetcherWithPatience(o Options, patience time.Duration) *fetcher {
	t := o.transport(patience)
	t.TLSHandshakeTimeout = patience
	t.ResponseHeaderTimeout = patience
	// The call has no total time: a file may take long, and ends when it stops coming.
	return &fetcher{client: o.clientOver(t, 0), downloadHost: downloadHost, idle: patience}
}

func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

func isRedirect(status int) bool {
	switch status {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		return true
	}
	return false
}

func (f *fetcher) get(ctx context.Context, to checkedAddress, req GetRequest) (*Stream, error) {
	callCtx, cancel := context.WithCancel(ctx)
	resp, err := f.send(callCtx, to, req.Authorization)
	if err != nil {
		cancel()
		return nil, err
	}
	redirected := false
	if isRedirect(resp.StatusCode) {
		resp, err = f.followOnce(callCtx, req.Redirect, resp)
		if err != nil {
			cancel()
			return nil, err
		}
		redirected = true
	}
	return f.stream(resp, cancel, req.MaxBytes, redirected)
}

// followOnce follows the redirect of first, if the call allows it and it goes to the host of
// downloads, with a request made from nothing: no credential, no cookie, nothing of the first one.
// Whatever it returns, first is closed.
func (f *fetcher) followOnce(ctx context.Context, rule RedirectRule, first *http.Response) (*http.Response, error) {
	defer func() { _ = first.Body.Close() }()
	target, err := f.redirectTarget(rule, first.Header.Get("Location"))
	if err != nil {
		return nil, err
	}
	second, err := f.send(ctx, target, "")
	if err != nil {
		return nil, err
	}
	if isRedirect(second.StatusCode) {
		_ = second.Body.Close()
		return nil, fmt.Errorf("%w: the host of downloads redirected too", ErrRedirectRefused)
	}
	return second, nil
}

// redirectTarget checks where a redirect goes. The address of a redirect is signed, so what it
// says is never put in an error.
func (f *fetcher) redirectTarget(rule RedirectRule, location string) (checkedAddress, error) {
	if rule != DownloadHostOnly {
		return checkedAddress{}, fmt.Errorf("%w: this call follows none", ErrRedirectRefused)
	}
	u, err := url.Parse(location)
	if err != nil || location == "" {
		return checkedAddress{}, fmt.Errorf("%w: it names no address", ErrRedirectRefused)
	}
	if err := f.checkDownloadAddress(u); err != nil {
		return checkedAddress{}, err
	}
	u.Fragment = ""
	return checkedAddress{u}, nil
}

// checkDownloadAddress refuses an address that is not a plain https address at the host of downloads.
func (f *fetcher) checkDownloadAddress(u *url.URL) error {
	if u.Scheme != "https" || u.User != nil || u.Opaque != "" {
		return fmt.Errorf("%w: it is not a plain https address", ErrRedirectRefused)
	}
	if port := u.Port(); port != "" && port != httpsPort {
		return fmt.Errorf("%w: it names another port", ErrRedirectRefused)
	}
	host, err := canonicalHost(u.Hostname())
	if err != nil || host != f.downloadHost {
		return fmt.Errorf("%w: it goes to another host", ErrRedirectRefused)
	}
	return nil
}

// send makes one request and returns its answer unread.
func (f *fetcher) send(ctx context.Context, to checkedAddress, authorization string) (*http.Response, error) {
	u := to.u
	if u == nil {
		return nil, fmt.Errorf("%w: the address was not checked", ErrRefused)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, callFailed(u.Hostname(), err)
	}
	req.Header.Set("User-Agent", "Kenwerk")
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	// An administrator chooses this address on purpose, and only a checkedAddress gets here. Service.Get
	// makes one from a host on the list of outgoing calls, or one an administrator just confirmed, and
	// never from this installation's own; redirectTarget makes one only for the fixed host of downloads,
	// which gets no credential. The dialer checks the IP of every connection, and no proxy is used (SEC-357).
	// codeql[go/request-forgery]
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, callFailed(u.Hostname(), err)
	}
	return resp, nil
}

// callFailed is the error of a call that did not get an answer. The error of net/http holds the
// whole address, query included, which for a download works as a credential: only the cause stays.
func callFailed(host string, err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		err = urlErr.Err
	}
	return fmt.Errorf("outward: the call to %s failed: %w", host, err)
}

func (f *fetcher) stream(resp *http.Response, cancel context.CancelFunc, maxBytes int64, redirected bool) (*Stream, error) {
	if resp.ContentLength > maxBytes {
		_ = resp.Body.Close()
		cancel()
		return nil, ErrBodyTooLarge
	}
	body := &guardedBody{body: resp.Body, left: maxBytes, cancel: cancel}
	body.timer = time.AfterFunc(f.idle, func() { body.stalled.Store(true); cancel() })
	body.idle = f.idle
	return &Stream{Status: resp.StatusCode, Header: resp.Header, Body: body, Redirected: redirected}, nil
}

// guardedBody is a body that ends at a limit, with an error, and when it stops coming.
type guardedBody struct {
	body    io.ReadCloser
	left    int64
	idle    time.Duration
	timer   *time.Timer
	cancel  context.CancelFunc
	stalled atomic.Bool
}

func (b *guardedBody) Read(p []byte) (int, error) {
	// One byte more than is left, so a body that is exactly as large as the limit ends cleanly and
	// a larger one is seen.
	if int64(len(p)) > b.left+1 {
		p = p[:b.left+1]
	}
	n, err := b.body.Read(p)
	b.timer.Reset(b.idle)
	if err != nil && b.stalled.Load() {
		return n, ErrBodyStalled
	}
	if int64(n) > b.left {
		n, b.left = int(b.left), 0
		return n, ErrBodyTooLarge
	}
	b.left -= int64(n)
	return n, err
}

func (b *guardedBody) Close() error {
	b.timer.Stop()
	b.cancel()
	return b.body.Close()
}
