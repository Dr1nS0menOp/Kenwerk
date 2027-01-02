// SPDX-License-Identifier: Apache-2.0

package confluenceapi

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/outward"
)

// testToken stands for a token in these tests. It is no key and looks like none.
const testToken = "synthetic-token-for-tests"

// reply is one answer of the fake site.
type reply struct {
	status int
	header http.Header
	body   string
	err    error
	// redirected says the answer came from the host of downloads.
	redirected bool
	// stream, when set, is the body instead of body.
	stream io.ReadCloser
}

func ok(body string) reply { return reply{status: http.StatusOK, body: body} }

func status(code int) reply { return reply{status: code} }

func withHeader(r reply, key, value string) reply {
	if r.header == nil {
		r.header = http.Header{}
	}
	r.header.Set(key, value)
	return r
}

// fakeSite answers in the order it was given and keeps what it was asked.
type fakeSite struct {
	mu       sync.Mutex
	replies  []reply
	requests []outward.GetRequest
}

func (f *fakeSite) Get(_ context.Context, req outward.GetRequest) (*outward.Stream, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, req)
	if len(f.replies) == 0 {
		return nil, errors.New("the fake site has no more answers")
	}
	r := f.replies[0]
	f.replies = f.replies[1:]
	if r.err != nil {
		return nil, r.err
	}
	header := r.header
	if header == nil {
		header = http.Header{}
	}
	body := r.stream
	if body == nil {
		body = io.NopCloser(strings.NewReader(r.body))
	}
	return &outward.Stream{Status: r.status, Header: header, Body: body, Redirected: r.redirected}, nil
}

func (f *fakeSite) asked() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.requests)
}

// harness is a client over a fake site, a fake clock and a captured log.
type harness struct {
	t     *testing.T
	site  *fakeSite
	clock *fakeClock
	log   *bytes.Buffer
	c     *Client
}

func newHarness(t *testing.T, replies ...reply) *harness {
	t.Helper()
	h := &harness{t: t, site: &fakeSite{replies: replies}, clock: newFakeClock(), log: &bytes.Buffer{}}
	h.c = New("https://site.example.com", Credential{Email: "a@example.com", Token: testToken}, h.site, Options{
		CallsPerMinute: 600, Clock: h.clock.clock(), Jitter: func(time.Duration) time.Duration { return 0 },
		Log: slog.New(slog.NewTextHandler(h.log, &slog.HandlerOptions{Level: slog.LevelDebug})),
	})
	return h
}

type spaceAnswer struct {
	ID string `json:"id"`
}

func (h *harness) get(call Call) (spaceAnswer, error) {
	var out spaceAnswer
	err := h.c.GetJSON(context.Background(), call, "/wiki/api/v2/spaces/1", nil, &out)
	return out, err
}

func wantClass(t *testing.T, err error, want Class) *Error {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) || e.Class != want {
		t.Fatalf("got %v, want class %d", err, want)
	}
	return e
}

func TestAnExpiredTokenStopsWithItsSentenceAndIsNeverRetried(t *testing.T) {
	h := newHarness(t, status(401), ok(`{"id":"1"}`))
	_, err := h.get(CallPages)
	e := wantClass(t, err, ClassCredential)
	if !e.Stops() || !strings.Contains(e.Error(), "The token was refused, or it has no access to the site: it expired, was revoked, or the address and e-mail do not belong together.") {
		t.Fatalf("%v", e)
	}
	if h.site.asked() != 1 {
		t.Fatalf("%d calls were made, want one", h.site.asked())
	}
}

func TestARefusedCallThatNeedsAScopeNamesTheScope(t *testing.T) {
	h := newHarness(t, status(403))
	_, err := h.get(CallPages)
	e := wantClass(t, err, ClassScope)
	if len(e.Missing) != 1 || e.Missing[0] != "read:page:confluence" || !strings.Contains(e.Error(), "read:page:confluence") {
		t.Fatalf("%v %v", e.Missing, e)
	}
}

func TestOneHiddenItemIsCountedAndTheReadGoesOn(t *testing.T) {
	h := newHarness(t, status(403), status(404), ok(`{"id":"7"}`))
	for range 2 {
		_, err := h.get(CallAttachments)
		if e := wantClass(t, err, ClassNotVisible); e.Stops() {
			t.Fatal("a hidden item stops the read")
		}
	}
	if got, err := h.get(CallAttachments); err != nil || got.ID != "7" {
		t.Fatalf("%+v %v", got, err)
	}
	if n := h.c.Stats().Hidden[CallAttachments.Kind]; n != 2 {
		t.Fatalf("%d hidden items counted, want 2", n)
	}
}

// A token without the scope of a kind of call is refused on every item of it: that is no list of
// hidden items but a missing scope, and the run says which.
func TestFiveRefusals403InARowOfOneKindOfCallAreAMissingScope(t *testing.T) {
	h := newHarness(t, status(403), status(403), status(403), status(403), status(403))
	var err error
	for range 5 {
		_, err = h.get(CallFooterComments)
	}
	e := wantClass(t, err, ClassScope)
	if e.Missing[0] != "read:comment:confluence" {
		t.Fatalf("%v", e.Missing)
	}
}

func TestASuccessBetweenRefusalsStartsTheCountAgain(t *testing.T) {
	h := newHarness(t, status(403), status(403), status(403), status(403), ok(`{"id":"1"}`), status(403), status(403))
	for range 4 {
		_, _ = h.get(CallFooterComments)
	}
	_, _ = h.get(CallFooterComments)
	for range 2 {
		if _, err := h.get(CallFooterComments); ClassOf(err) != ClassNotVisible {
			t.Fatalf("got %v", err)
		}
	}
}

func TestAMissingSpaceStopsTheRunAndAMissingItemDoesNot(t *testing.T) {
	h := newHarness(t, status(404), status(404))
	_, err := h.get(CallSpace)
	wantClass(t, err, ClassGone)
	_, err = h.get(CallFolder)
	wantClass(t, err, ClassNotVisible)
}

// Confluence Cloud answers a wrong or missing credential with 404 (not found) and never with 401, so a
// 404 on the first calls is the answer of a token that was not accepted.
func TestA404OnTheFirstCallsSaysTheTokenWasNotAcceptedAndIsNotRetried(t *testing.T) {
	for _, call := range []Call{CallCurrentUser, CallSpaces} {
		h := newHarness(t, status(404))
		_, err := h.get(call)
		e := wantClass(t, err, ClassCredential)
		if !e.Stops() || !strings.Contains(e.Error(), "has no access to the site") || strings.Contains(strings.ToLower(e.Error()), "not found") {
			t.Errorf("%s: %q", call.Kind, e.Error())
		}
		if got := h.site.asked(); got != 1 {
			t.Errorf("%s: %d calls, want one", call.Kind, got)
		}
	}
}

func TestARefusedFormOfRequestStopsWithTheCallAndNeverTheQuery(t *testing.T) {
	h := newHarness(t, reply{status: http.StatusBadRequest, body: `{"message":"private words of the site"}`})
	var out spaceAnswer
	err := h.c.GetJSON(context.Background(), CallPages, "/wiki/api/v2/spaces/1/pages", url.Values{"title": {"a secret title"}}, &out)
	e := wantClass(t, err, ClassOurMistake)
	if !e.Stops() || strings.Contains(e.Error(), "secret title") || strings.Contains(e.Error(), "private words") {
		t.Fatalf("%v", e)
	}
}

func TestARetryAfterIsObeyedExactlyAndNeverFails(t *testing.T) {
	h := newHarness(t, withHeader(status(429), "Retry-After", "17"), ok(`{"id":"1"}`))
	start := h.clock.Now()
	if _, err := h.get(CallPages); err != nil {
		t.Fatal(err)
	}
	if got := h.clock.Now().Sub(start); got < 17*time.Second {
		t.Fatalf("waited %v, want at least the 17s the site asked for", got)
	}
	if h.c.Stats().Throttled != 1 {
		t.Fatalf("%+v", h.c.Stats())
	}
}

func TestARetryAfterAsADateIsObeyed(t *testing.T) {
	h := newHarness(t)
	date := h.clock.Now().Add(45 * time.Second).UTC().Format(http.TimeFormat)
	h.site.replies = []reply{withHeader(status(503), "Retry-After", date), ok(`{"id":"1"}`)}
	start := h.clock.Now()
	if _, err := h.get(CallPages); err != nil {
		t.Fatal(err)
	}
	if got := h.clock.Now().Sub(start); got < 44*time.Second {
		t.Fatalf("waited %v for a date 45s away", got)
	}
}

func TestA429WithoutRetryAfterWaitsThirtySecondsThenDoublesToTenMinutes(t *testing.T) {
	replies := make([]reply, 0, 8)
	for range 7 {
		replies = append(replies, status(429))
	}
	replies = append(replies, ok(`{"id":"1"}`))
	h := newHarness(t, replies...)
	if _, err := h.get(CallPages); err != nil {
		t.Fatal(err)
	}
	var waits []time.Duration
	for _, s := range h.clock.sleeps {
		if s >= time.Second {
			waits = append(waits, s)
		}
	}
	want := []time.Duration{30 * time.Second, 60 * time.Second, 120 * time.Second, 240 * time.Second, 480 * time.Second, 600 * time.Second, 600 * time.Second}
	if len(waits) != len(want) {
		t.Fatalf("waits %v, want %v", waits, want)
	}
	for i := range want {
		if waits[i] < want[i]-time.Second || waits[i] > want[i]+time.Second {
			t.Fatalf("wait %d was %v, want about %v", i, waits[i], want[i])
		}
	}
}

func TestTheJitterOfAWaitStaysBelowAQuarter(t *testing.T) {
	for _, wait := range []time.Duration{4, 8, time.Second, 40 * time.Second, 10 * time.Minute} {
		for range 200 {
			if got := jitter(wait); got < 0 || got >= wait/4 {
				t.Fatalf("the jitter of %v is %v", wait, got)
			}
		}
	}
}

func TestAWaitTooShortForAQuarterHasNoJitter(t *testing.T) {
	for _, wait := range []time.Duration{-time.Second, 0, 1, 3} {
		if got := jitter(wait); got != 0 {
			t.Fatalf("the jitter of %v is %v", wait, got)
		}
	}
}

func TestTheJitterReachesBothHalvesOfAQuarter(t *testing.T) {
	const wait = 10 * time.Minute
	low, high := 0, 0
	for range 200 {
		if jitter(wait) < wait/8 {
			low++
		} else {
			high++
		}
	}
	if low == 0 || high == 0 {
		t.Fatalf("of 200 waits %d got a short jitter and %d a long one", low, high)
	}
}

func TestAServerFailureIsTriedThreeTimesMoreThenTheItemIsAWarning(t *testing.T) {
	h := newHarness(t, status(502), status(502), status(502), status(502), ok(`{"id":"1"}`))
	_, err := h.get(CallPages)
	e := wantClass(t, err, ClassTransient)
	if e.Stops() {
		t.Fatal("one failed item stops the run")
	}
	if h.site.asked() != 4 {
		t.Fatalf("%d calls, want the call and three retries", h.site.asked())
	}
	if h.c.Stats().Retried != 3 {
		t.Fatalf("%d retries counted, want 3", h.c.Stats().Retried)
	}
}

func TestAServerFailureThatPassesIsRetriedWithBackoff(t *testing.T) {
	h := newHarness(t, status(500), status(500), ok(`{"id":"9"}`))
	got, err := h.get(CallPages)
	if err != nil || got.ID != "9" {
		t.Fatalf("%+v %v", got, err)
	}
	var waits []time.Duration
	for _, s := range h.clock.sleeps {
		if s >= time.Second {
			waits = append(waits, s)
		}
	}
	if len(waits) != 2 || waits[0] != time.Second || waits[1] != 2*time.Second {
		t.Fatalf("backoff %v, want 1s then 2s", waits)
	}
}

func TestACutConnectionIsTransientAndACancelledCallIsNot(t *testing.T) {
	h := newHarness(t, reply{err: errors.New("connection reset")}, ok(`{"id":"1"}`))
	if _, err := h.get(CallPages); err != nil {
		t.Fatalf("one cut connection failed the call: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	h = newHarness(t, reply{err: context.Canceled})
	var out spaceAnswer
	if err := h.c.GetJSON(ctx, CallPages, "/wiki/api/v2/x", nil, &out); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want the cancellation", err)
	}
}

func TestTenFailuresInARowStopTheRunAndASuccessStartsTheCountAgain(t *testing.T) {
	var replies []reply
	for range 40 {
		replies = append(replies, status(500))
	}
	h := newHarness(t, replies...)
	var last error
	for range 10 {
		_, last = h.get(CallPages)
	}
	e := wantClass(t, last, ClassTooManyFailures)
	if !e.Stops() {
		t.Fatal("ten failures in a row do not stop the run")
	}
	h = newHarness(t)
	for range 9 {
		h.site.replies = append(h.site.replies, status(500), status(500), status(500), status(500))
	}
	h.site.replies = append(h.site.replies, ok(`{"id":"1"}`))
	for range 9 {
		wantClass(t, errOf(h.get(CallPages)), ClassTransient)
	}
	if _, err := h.get(CallPages); err != nil {
		t.Fatal(err)
	}
}

func errOf(_ spaceAnswer, err error) error { return err }

func TestAnAnswerThatIsNotJSONOrTooLargeIsLeftOutAndNeverQuoted(t *testing.T) {
	h := newHarness(t, ok(`<html>words of the site</html>`), reply{err: outward.ErrBodyTooLarge})
	_, err := h.get(CallPages)
	e := wantClass(t, err, ClassHostile)
	if strings.Contains(e.Error(), "words of the site") || strings.Contains(h.log.String(), "words of the site") {
		t.Fatal("the answer was quoted")
	}
	_, err = h.get(CallPages)
	wantClass(t, err, ClassHostile)
}

func TestACallTheInstallationRefusesStopsTheRun(t *testing.T) {
	h := newHarness(t, reply{err: apperr.Invalid("An administrator must allow this host first, under Outgoing calls.")})
	_, err := h.get(CallPages)
	e := wantClass(t, err, ClassRefused)
	if !e.Stops() || !strings.Contains(e.Error(), "allow this host") {
		t.Fatalf("%v", e)
	}
	if h.site.asked() != 1 {
		t.Fatal("a refused call was tried again")
	}
}

func TestTheTokenIsSentOnlyAsTheAuthorizationAndIsInNoErrorOrLog(t *testing.T) {
	cases := []reply{status(401), status(403), status(404), status(400), status(500), ok(`not json`), {err: errors.New("failed")}}
	h := newHarness(t)
	h.site.replies = nil
	for _, r := range cases {
		h.site.replies = []reply{r, r, r, r, r}
		_, err := h.get(CallPages)
		if err != nil && strings.Contains(err.Error(), testToken) {
			t.Fatalf("the token is in the error: %v", err)
		}
	}
	if strings.Contains(h.log.String(), testToken) || strings.Contains(h.log.String(), "a@example.com") {
		t.Fatalf("the credential is in the log: %s", h.log.String())
	}
	for _, req := range h.site.requests {
		if !strings.HasPrefix(req.Authorization, "Basic ") || strings.Contains(req.URL, testToken) {
			t.Fatalf("the credential went another way than the header: %+v", req)
		}
		if req.Redirect != outward.NoRedirect {
			t.Fatal("a call of the API may follow a redirect")
		}
	}
}

func TestACredentialPrintsAsNothingInAnyFormat(t *testing.T) {
	c := Credential{Email: "a@example.com", Token: testToken}
	for _, got := range []string{c.String(), c.GoString(), slog.AnyValue(c).Resolve().String()} {
		if strings.Contains(got, testToken) || strings.Contains(got, "a@example.com") {
			t.Fatalf("the credential prints as %q", got)
		}
	}
}

func TestAnAccountTokenIsBasicAndAServiceAccountTokenIsBearer(t *testing.T) {
	person := Credential{Email: "a@example.com", Token: "t"}
	if got := person.authorization(); got != "Basic "+"YUBleGFtcGxlLmNvbTp0" {
		t.Fatalf("%q", got)
	}
	if got := (Credential{Token: "t"}).authorization(); got != "Bearer t" {
		t.Fatalf("%q", got)
	}
}

func TestAPageTakesOnlyTheCursorOfTheNextLink(t *testing.T) {
	h := newHarness(t, ok(`{"results":[{"id":"1"}],"_links":{"next":"https://evil.example/wiki/api/v2/spaces?limit=250&cursor=abc123"}}`),
		ok(`{"results":[{"id":"2"}],"_links":{}}`))
	first, err := h.c.Page(context.Background(), CallSpaces, "/wiki/api/v2/spaces", url.Values{"limit": {"250"}}, "")
	if err != nil || first.Next != "abc123" || len(first.Items) != 1 {
		t.Fatalf("%+v %v", first, err)
	}
	second, err := h.c.Page(context.Background(), CallSpaces, "/wiki/api/v2/spaces", url.Values{"limit": {"250"}}, first.Next)
	if err != nil || second.Next != "" {
		t.Fatalf("%+v %v", second, err)
	}
	if !strings.HasPrefix(h.site.requests[1].URL, "https://site.example.com/") || !strings.Contains(h.site.requests[1].URL, "cursor=abc123") {
		t.Fatalf("the next call went to %q", h.site.requests[1].URL)
	}
}

func TestANextLinkWithoutACursorIsNotFollowed(t *testing.T) {
	h := newHarness(t, ok(`{"results":[],"_links":{"next":"/wiki/api/v2/spaces?limit=250"}}`))
	_, err := h.c.Page(context.Background(), CallSpaces, "/wiki/api/v2/spaces", nil, "")
	wantClass(t, err, ClassHostile)
}

func TestEveryScopeIsARead(t *testing.T) {
	listed := map[string]bool{}
	for _, s := range Scopes() {
		listed[s] = true
		if !onlyReads(s) {
			t.Errorf("%q is not a scope that only reads", s)
		}
	}
	for _, s := range OptionalScopes() {
		if !onlyReads(s) {
			t.Errorf("%q is not a scope that only reads", s)
		}
	}
	for _, s := range []string{"search:confluence", "readonly:content.attachment:confluence"} {
		if !listed[s] {
			t.Errorf("%s, which the vendor asks for, is not on the list", s)
		}
	}
}

func TestEveryScopeACallNeedsIsOnTheList(t *testing.T) {
	listed := map[string]bool{}
	for _, s := range Scopes() {
		listed[s] = true
	}
	for _, c := range []Call{CallCurrentUser, CallSpaces, CallSpace, CallPages, CallPosts, CallDescendants, CallFolder, CallWhiteboard,
		CallDatabase, CallEmbed, CallFooterComments, CallInlineComments, CallAttachments, CallLabels, CallProperties,
		CallRestrictionState, CallFolderState} {
		if len(c.Scopes) == 0 {
			t.Errorf("%s names no scope", c.Kind)
		}
		for _, s := range c.Scopes {
			if !listed[s] {
				t.Errorf("%s needs %s, which the list of the screen lacks", c.Kind, s)
			}
		}
	}
}

func TestThePaceInTheOptionsIsHeldToWhatAnAdministratorMaySet(t *testing.T) {
	for _, n := range []int{-1, 0, 59, 1201} {
		if got := newPacer(n, 2, newFakeClock().clock()).interval; got != time.Minute/DefaultCallsPerMinute {
			t.Errorf("%d a minute gave a gap of %v", n, got)
		}
	}
	if got := newPacer(1200, 2, newFakeClock().clock()).interval; got != time.Minute/1200 {
		t.Errorf("1200 a minute gave a gap of %v", got)
	}
}

// blockingSite holds every call until it is let go, and counts how many are in its hands at once.
type blockingSite struct {
	mu      sync.Mutex
	inHand  int
	mostAt  int
	release chan struct{}
}

func (b *blockingSite) Get(ctx context.Context, _ outward.GetRequest) (*outward.Stream, error) {
	b.mu.Lock()
	b.inHand++
	b.mostAt = max(b.mostAt, b.inHand)
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		b.inHand--
		b.mu.Unlock()
	}()
	select {
	case <-b.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return &outward.Stream{Status: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"id":"1"}`))}, nil
}

func (b *blockingSite) most() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.mostAt
}

func TestAClientNeverHasMoreThanTwoCallsOnTheirWay(t *testing.T) {
	site := &blockingSite{release: make(chan struct{})}
	clock := newFakeClock()
	c := New("https://site.example.com", Credential{Token: testToken}, site, Options{CallsPerMinute: 1200, Clock: clock.clock()})
	var wg sync.WaitGroup
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var out spaceAnswer
			_ = c.GetJSON(context.Background(), Call{Kind: "space"}, "/wiki/api/v2/spaces/1", nil, &out)
		}()
	}
	deadline := time.Now().Add(5 * time.Second)
	for site.most() < maxInFlight && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	// Time for a third call to go out, if the client let it.
	time.Sleep(100 * time.Millisecond)
	if got := site.most(); got != maxInFlight {
		t.Fatalf("%d calls were on their way at once, want %d", got, maxInFlight)
	}
	close(site.release)
	wg.Wait()
}

// onlyReads says whether a scope of Confluence only reads: reading, reading only, or searching.
func onlyReads(scope string) bool {
	if !strings.HasSuffix(scope, ":confluence") {
		return false
	}
	return strings.HasPrefix(scope, "read:") || strings.HasPrefix(scope, "readonly:") || scope == "search:confluence"
}

func answerWith(r reply, headers ...string) reply {
	for i := 0; i+1 < len(headers); i += 2 {
		r = withHeader(r, headers[i], headers[i+1])
	}
	return r
}

// A token with scopes works only through the gateway; on the address of a site it gets a 401 with the
// challenge OAuth.
func TestAScopedTokenSentToTheAddressOfASiteIsToldToUseTheGateway(t *testing.T) {
	h := newHarness(t, answerWith(status(401), "WWW-Authenticate", "OAuth"))
	_, err := h.get(CallPages)
	e := wantClass(t, err, ClassGateway)
	if !e.Stops() || !strings.Contains(e.Error(), "gateway") || !strings.Contains(e.Error(), "/_edge/tenant_info") {
		t.Fatalf("%v", e)
	}
	if h.site.asked() != 1 {
		t.Fatalf("%d calls were made, want one", h.site.asked())
	}
}

func TestThe401OfTheGatewayThatSaysOAuthIsATokenThatWasRefused(t *testing.T) {
	site := &fakeSite{replies: []reply{answerWith(status(401), "WWW-Authenticate", "OAuth")}}
	c := New("https://"+GatewayHost+"/ex/confluence/00000000-0000-4000-8000-000000000000", Credential{Token: testToken}, site,
		Options{Clock: newFakeClock().clock()})
	var out spaceAnswer
	err := c.GetJSON(context.Background(), CallPages, "/wiki/api/v2/pages", nil, &out)
	wantClass(t, err, ClassCredential)
}

// The site never names the scope that a token lacks, so the sentence lists every scope the import needs.
func TestAFailedScopeCheckSaysTheTokenLacksAScopeAndListsThemAll(t *testing.T) {
	h := newHarness(t, answerWith(status(401), "X-Failure-Category", "FAILURE_CLIENT_SCOPE_CHECK"))
	_, err := h.get(CallPages)
	e := wantClass(t, err, ClassScope)
	if !e.ScopeCheck || !e.Stops() {
		t.Fatalf("%+v", e)
	}
	for _, scope := range Scopes() {
		if !strings.Contains(e.Error(), scope) {
			t.Errorf("the sentence lacks %s: %q", scope, e.Error())
		}
	}
	if h.site.asked() != 1 {
		t.Fatalf("%d calls were made, want one", h.site.asked())
	}
}

// The first call of all is refused too when the address or the token is wrong, and without a
// check of the scopes that failed, nothing says that a scope is what is missing.
func TestARefusedFirstCallDoesNotClaimAMissingScope(t *testing.T) {
	h := newHarness(t, status(403))
	_, err := h.get(CallSpaces)
	e := wantClass(t, err, ClassCredential)
	if !e.Stops() || !strings.Contains(e.Error(), "did not accept the e-mail address and the token together, or the account of the token has no access") {
		t.Fatalf("%v", e)
	}
}
