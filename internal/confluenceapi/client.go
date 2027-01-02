// SPDX-License-Identifier: Apache-2.0

package confluenceapi

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/outward"
)

// The two interfaces of a site, as paths below its address (spec 125, D6): v2 for everything it
// has, v1 only where v2 has no equal.
const (
	V2 = "/wiki/api/v2"
	V1 = "/wiki/rest/api"
)

const (
	// GatewayHost is the host of the gateway of the vendor, where a token with scopes works.
	GatewayHost = "api.atlassian.com"
	// scopeCheckCategory is the value of the header X-Failure-Category of an answer that says the
	// token lacks a scope.
	scopeCheckCategory = "FAILURE_CLIENT_SCOPE_CHECK"
	// maxJSONBytes is the largest answer of the API that is read (spec 125, section 11).
	maxJSONBytes = 32 << 20
	// transientRetries is how often a call that failed without a pause asked for is tried again.
	transientRetries = 3
	// failuresInARow is how many calls may fail, after their retries, before the run stops.
	failuresInARow = 10
	// deniedInARow is how many refusals (403) in a row of one kind of call say that the token lacks
	// its scope, and that the items are not each hidden.
	deniedInARow = 5
	// pageLimit is the most items a page of a list holds.
	pageLimit = "250"

	// pausesInARow is how many pauses the site may ask for with no good answer between them. At the
	// longest pause that is about two hours, after which a read gives the site its rest and is taken up
	// again by a fresh job.
	pausesInARow = 12
	// maxPagesPerList is the most pages one list is followed for: far more than the largest space an
	// import takes holds (maxSiteItems in internal/exchange), so only a list that never ends reaches it.
	maxPagesPerList = 2_000

	firstPause    = 30 * time.Second
	longestPause  = 10 * time.Minute
	firstBackoff  = time.Second
	nearLimitHold = time.Minute
)

// Getter makes the calls out of the installation. outward.Service is one.
type Getter interface {
	Get(ctx context.Context, req outward.GetRequest) (*outward.Stream, error)
}

// Secret is a token of a site. It prints as nothing in every format (text, Go syntax, JSON, a logger),
// so a struct that holds one and is printed or logged by mistake leaks nothing. Only Reveal gives it.
type Secret string

// Reveal is the token itself, for the code that sends it.
func (s Secret) Reveal() string { return string(s) }

// String keeps the token out of every message that holds it by mistake.
func (Secret) String() string { return "" }

// GoString is the same for %#v.
func (Secret) GoString() string { return `""` }

// LogValue is the same for a logger.
func (Secret) LogValue() slog.Value { return slog.StringValue("") }

// MarshalJSON is the same for JSON.
func (Secret) MarshalJSON() ([]byte, error) { return []byte(`""`), nil }

// MarshalText is the same for every other text format.
func (Secret) MarshalText() ([]byte, error) { return []byte{}, nil }

// Credential is what the site is told, with every call. It prints as nothing.
type Credential struct {
	// Email goes with the token of a person (basic authentication). The token of a service account
	// goes alone (bearer).
	Email string
	Token Secret
}

func (c Credential) authorization() string {
	if c.Email == "" {
		return "Bearer " + c.Token.Reveal()
	}
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(c.Email+":"+c.Token.Reveal()))
}

// String, GoString and LogValue keep the credential out of every message that holds it by mistake.
func (Credential) String() string { return "confluenceapi.Credential{}" }

// GoString is the same for %#v.
func (Credential) GoString() string { return "confluenceapi.Credential{}" }

// LogValue is the same for a logger.
func (Credential) LogValue() slog.Value { return slog.StringValue("credential") }

// Options are what a client is made with.
type Options struct {
	// CallsPerMinute is the pace, within MinCallsPerMinute and MaxCallsPerMinute; anything else is
	// the default.
	CallsPerMinute int
	Log            *slog.Logger
	// Clock and Jitter are for tests; the zero values keep the real time and a random jitter.
	Clock  Clock
	Jitter func(max time.Duration) time.Duration
}

// Stats is what the calls of a client went through, for the report (spec 125, D26).
type Stats struct {
	// Retried counts calls tried again after a failure, Throttled the pauses the site asked for.
	Retried, Throttled int
	// Hidden counts the items a token could not read, by the kind of call.
	Hidden map[string]int
}

// Client reads one site with one credential. It is safe for use by one reader at a time.
type Client struct {
	base   string
	cred   Credential
	get    Getter
	pace   *pacer
	clock  Clock
	jitter func(time.Duration) time.Duration
	log    *slog.Logger
	// viaGateway says that the calls go to the gateway of the vendor, and not to the address of a site.
	viaGateway bool
	// beforeRetry is asked before a call is sent again; see BeforeRetry.
	beforeRetry func(ctx context.Context) error

	mu     sync.Mutex
	stats  Stats
	denied map[string]int
	failed int
	pauses int
	// brokenFiles counts the files that did not come, or not to their end, in a row.
	brokenFiles int
}

// New makes a client for the site at base: its address, or the gateway of the vendor with the cloud
// id of the site, without a trailing slash.
func New(base string, cred Credential, get Getter, o Options) *Client {
	if o.Clock.Now == nil || o.Clock.Sleep == nil {
		o.Clock = realClock()
	}
	if o.Jitter == nil {
		o.Jitter = jitter
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	return &Client{base: strings.TrimRight(base, "/"), cred: cred, get: get, pace: newPacer(o.CallsPerMinute, maxInFlight, o.Clock),
		clock: o.Clock, jitter: o.Jitter, log: o.Log, stats: Stats{Hidden: map[string]int{}}, denied: map[string]int{},
		viaGateway: onGateway(base)}
}

// onGateway says whether an address is the gateway of the vendor.
func onGateway(base string) bool {
	u, err := url.Parse(base)
	return err == nil && strings.EqualFold(u.Hostname(), GatewayHost)
}

// jitter is a random share, up to a quarter, of a wait, so that waits of many calls do not meet.
func jitter(wait time.Duration) time.Duration {
	if wait < 4 {
		return 0
	}
	// Seven bytes make up to two years, far more than any wait, and never a negative number.
	var random [7]byte
	rand.Read(random[:])
	var share time.Duration
	for _, b := range random {
		share = share<<8 | time.Duration(b)
	}
	return share % (wait / 4)
}

// Stats says what the calls went through so far.
func (c *Client) Stats() Stats {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.stats
	out.Hidden = make(map[string]int, len(c.stats.Hidden))
	for k, v := range c.stats.Hidden {
		out.Hidden[k] = v
	}
	return out
}

// TakeStats says what the calls went through since the last time it was asked, and starts the count
// again, so that a reader that saves its progress now and then counts each call once.
func (c *Client) TakeStats() Stats {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.stats
	c.stats = Stats{Hidden: map[string]int{}}
	return out
}

// Page is one page of a list: its items, and the cursor of the next page, or "" at the end.
type Page struct {
	Items []json.RawMessage
	Next  string
	// Bodiless says that the items were asked for without their bodies, which were too large to read.
	Bodiless bool
}

type pageAnswer struct {
	Results []json.RawMessage `json:"results"`
	Links   struct {
		Next string `json:"next"`
	} `json:"_links"`
}

// Page reads one page of a list at path. A list is followed by its cursor only: the link of the
// next page names where the vendor keeps it, and the importer asks the same address again with the
// cursor, so a link to another host is never followed.
func (c *Client) Page(ctx context.Context, call Call, path string, query url.Values, cursor string) (Page, error) {
	q := url.Values{"limit": {pageLimit}}
	for k, v := range query {
		q[k] = v
	}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	var in pageAnswer
	if err := c.GetJSON(ctx, call, path, q, &in); err != nil {
		return Page{}, err
	}
	// A list without its items, not even none, is some other answer, and no end of the list.
	if in.Results == nil {
		return Page{}, &Error{Class: ClassHostile, Call: call}
	}
	next, err := cursorOf(in.Links.Next)
	if err != nil {
		return Page{}, &Error{Class: ClassHostile, Call: call}
	}
	return Page{Items: in.Results, Next: next}, nil
}

// cursorOf is the cursor in the link of a next page, "" when there is none.
func cursorOf(link string) (string, error) {
	if link == "" {
		return "", nil
	}
	u, err := url.Parse(link)
	if err != nil {
		return "", err
	}
	cursor := u.Query().Get("cursor")
	if cursor == "" {
		return "", errors.New("confluenceapi: a next page without a cursor")
	}
	return cursor, nil
}

// GetJSON reads one answer into a typed value. Fields it does not know are ignored.
func (c *Client) GetJSON(ctx context.Context, call Call, path string, query url.Values, into any) error {
	address := c.base + path
	if len(query) > 0 {
		address += "?" + query.Encode()
	}
	for attempt := 0; ; attempt++ {
		if err := c.pace.acquire(ctx); err != nil {
			return err
		}
		// The wait for the pace, after a pause of the site, can last ten minutes: what the caller wanted
		// when the call began may be gone, and then the token is not sent again.
		if err := c.mayRetry(ctx, attempt); err != nil {
			c.pace.release()
			return err
		}
		reply, err := c.once(ctx, address)
		c.pace.release()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		retry, err := c.settle(call, reply, err, into, attempt)
		if !retry {
			return err
		}
	}
}

// BeforeRetry sets what the client asks its caller before it sends a call again, after a pause of the
// site or a failure: an error from it ends the call with that error, and nothing more is sent. It is set
// before the first call and not changed after.
func (c *Client) BeforeRetry(f func(ctx context.Context) error) { c.beforeRetry = f }

// mayRetry asks the caller whether a call that is made again is still wanted. The first try is not asked.
func (c *Client) mayRetry(ctx context.Context, attempt int) error {
	if attempt == 0 || c.beforeRetry == nil {
		return nil
	}
	return c.beforeRetry(ctx)
}

// answer is what one call brought: the status, the headers and a body that was read.
type answer struct {
	status int
	header http.Header
	body   []byte
}

func (c *Client) once(ctx context.Context, address string) (answer, error) {
	stream, err := c.get.Get(ctx, outward.GetRequest{URL: address, Authorization: c.cred.authorization(),
		Redirect: outward.NoRedirect, MaxBytes: maxJSONBytes})
	if err != nil {
		return answer{}, err
	}
	defer func() { _ = stream.Body.Close() }()
	a := answer{status: stream.Status, header: stream.Header}
	if stream.Status/100 != 2 {
		return a, nil
	}
	a.body, err = io.ReadAll(stream.Body)
	return a, err
}

// settle says what a call's end means. It reports whether to ask again, and the error otherwise.
func (c *Client) settle(call Call, a answer, err error, into any, attempt int) (bool, error) {
	if err != nil {
		return c.settleFailure(call, err, attempt)
	}
	switch {
	case a.status/100 == 2:
		return false, c.accept(call, a, into)
	case a.status == http.StatusUnauthorized:
		return false, c.unauthorized(call, a)
	case a.status == http.StatusForbidden:
		return false, c.denied403(call)
	case a.status == http.StatusNotFound:
		return false, c.notFound(call)
	case a.status == http.StatusTooManyRequests, a.status >= 500 && a.header.Get("Retry-After") != "":
		return c.waitAsked(call, a)
	case a.status >= 500 || a.status == http.StatusRequestTimeout:
		return c.settleFailure(call, errors.New("the site failed"), attempt)
	}
	return false, &Error{Class: ClassOurMistake, Call: call, Status: a.status}
}

// waitAsked obeys a pause the site asked for. It reports whether to ask again, which it does
// unless the site asked for too many pauses in a row.
func (c *Client) waitAsked(call Call, a answer) (bool, error) {
	if err := c.pause(call, a); err != nil {
		return false, err
	}
	return true, nil
}

// accept reads the body of a good answer.
func (c *Client) accept(call Call, a answer, into any) error {
	c.noteHeaders(a.header)
	if err := json.Unmarshal(a.body, into); err != nil {
		// The error of the decoder can hold a piece of the answer, so it is not kept.
		return &Error{Class: ClassHostile, Call: call}
	}
	c.resetRuns(call)
	return nil
}

// succeeded notes a good answer whose body is not read here.
func (c *Client) succeeded(call Call, header http.Header) {
	c.noteHeaders(header)
	c.resetRuns(call)
}

// resetRuns ends the runs of failures, pauses and refusals that a good answer breaks.
func (c *Client) resetRuns(call Call) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.failed, c.pauses, c.denied[call.Kind] = 0, 0, 0
}

// settleFailure handles a call that got no good answer: refused here, cut, too large or a failure
// of the site. Only the last may be tried again.
func (c *Client) settleFailure(call Call, err error, attempt int) (bool, error) {
	if errors.Is(err, outward.ErrBodyTooLarge) {
		return false, &Error{Class: ClassHostile, Call: call, TooLarge: true}
	}
	var refusal *apperr.Error
	if errors.Is(err, outward.ErrRefused) || errors.As(err, &refusal) {
		return false, &Error{Class: ClassRefused, Call: call, cause: err}
	}
	if attempt < transientRetries {
		wait := firstBackoff << attempt
		c.mu.Lock()
		c.stats.Retried++
		c.mu.Unlock()
		c.log.Debug("a call of the import is tried again", "call", call.Kind, "attempt", attempt+1)
		c.pace.hold(c.clock.Now().Add(wait + c.jitter(wait)))
		return true, nil
	}
	c.mu.Lock()
	c.failed++
	tooMany := c.failed >= failuresInARow
	c.mu.Unlock()
	if tooMany {
		return false, &Error{Class: ClassTooManyFailures, Call: call}
	}
	return false, &Error{Class: ClassTransient, Call: call}
}

// unauthorized tells the three kinds of 401 apart: a failed scope check, a token with scopes that was
// sent to the address of a site and not to the gateway (it answers with the challenge OAuth), and a
// token that was refused.
func (c *Client) unauthorized(call Call, a answer) error {
	switch {
	case a.header.Get("X-Failure-Category") == scopeCheckCategory:
		return &Error{Class: ClassScope, Call: call, Status: a.status, ScopeCheck: true}
	case !c.viaGateway && strings.HasPrefix(strings.ToLower(strings.TrimSpace(a.header.Get("WWW-Authenticate"))), "oauth"):
		return &Error{Class: ClassGateway, Call: call, Status: a.status}
	}
	return &Error{Class: ClassCredential, Call: call, Status: a.status}
}

// denied403 is a refusal. On a call that checks a connection it can as well be a wrong address or
// token, so no scope is named. On another call that is not about one item the token lacks a scope. On an item
// it is a hidden item, until the same kind of call has been refused too often to be a coincidence.
func (c *Client) denied403(call Call) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.denied[call.Kind]++
	if call.First {
		return &Error{Class: ClassCredential, Call: call, Status: http.StatusForbidden}
	}
	if !call.Item || c.denied[call.Kind] >= deniedInARow {
		return &Error{Class: ClassScope, Call: call, Status: http.StatusForbidden, Missing: call.Scopes}
	}
	c.stats.Hidden[call.Kind]++
	return &Error{Class: ClassNotVisible, Call: call, Status: http.StatusForbidden}
}

func (c *Client) notFound(call Call) error {
	if call.First {
		return &Error{Class: ClassCredential, Call: call, Status: http.StatusNotFound}
	}
	if !call.Item {
		return &Error{Class: ClassGone, Call: call, Status: http.StatusNotFound}
	}
	c.mu.Lock()
	c.stats.Hidden[call.Kind]++
	c.mu.Unlock()
	return &Error{Class: ClassNotVisible, Call: call, Status: http.StatusNotFound}
}

// pause holds every call back for as long as the site asked, never longer than longestPause, or as
// long as the doubling wait of spec 125 (D17) says when it did not say. A pause is no failure, but a
// site that asks for one pausesInARow times with no answer between is not read on now: the error says
// so, and the read may be taken up again later.
func (c *Client) pause(call Call, a answer) error {
	c.noteHeaders(a.header)
	c.mu.Lock()
	c.stats.Throttled++
	n := c.pauses
	c.pauses++
	c.mu.Unlock()
	if n >= pausesInARow {
		return &Error{Class: ClassTooManyPauses, Call: call}
	}
	wait, said := retryAfter(a.header.Get("Retry-After"), c.clock.Now())
	if !said {
		wait = min(firstPause<<min(n, 10), longestPause)
		wait += c.jitter(wait)
	}
	c.log.Debug("the site asked for a pause", "seconds", int(wait.Seconds()))
	c.pace.hold(c.clock.Now().Add(wait))
	return nil
}

// retryAfter reads the header of that name: a number of seconds, or a date. What it says is held to
// longestPause: the site is not trusted with how long a read waits, and a number past what a duration
// holds must not turn into a negative wait.
func retryAfter(value string, now time.Time) (time.Duration, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, false
	}
	if seconds, err := strconv.ParseInt(value, 10, 64); err == nil && seconds >= 0 {
		return min(time.Duration(min(seconds, int64(longestPause/time.Second)))*time.Second, longestPause), true
	}
	if at, err := http.ParseTime(value); err == nil {
		return min(max(at.Sub(now), 0), longestPause), true
	}
	return 0, false
}

// noteHeaders halves the pace while the site says it is near its limit.
func (c *Client) noteHeaders(h http.Header) {
	if !strings.EqualFold(h.Get("X-RateLimit-NearLimit"), "true") {
		return
	}
	until := c.clock.Now().Add(nearLimitHold)
	if reset, err := time.Parse(time.RFC3339, h.Get("X-RateLimit-Reset")); err == nil && reset.After(c.clock.Now()) {
		until = reset
	}
	c.pace.slowUntil(until)
}
