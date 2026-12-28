// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/settings"
)

func TestNothingIsSentBeforeThePersonAcceptedTheNotice(t *testing.T) {
	w := newWorld(t)
	w.connected(w.change(), w.bob)
	page := w.pages.add("Budget", "Numbers")
	_, err := w.ask(w.ann, "Write a plan", page)
	w.refused("a request without acceptance", err, "ai_notice")
	w.nothingSent("a request without acceptance")

	before := w.count("SELECT count(*) FROM audit_entries WHERE action = $1", ActionNoticeAccepted)
	w.accept(w.ann)
	if n := w.count("SELECT count(*) FROM audit_entries WHERE action = $1", ActionNoticeAccepted); n != before+1 {
		t.Errorf("accepting the notice left %d audit event(s), want 1", n-before)
	}
	if _, err := w.ask(w.ann, "Write a plan", page); err != nil {
		t.Fatal(err)
	}
	// Another address is another place for the text, so everyone is asked again.
	old, err := w.svc.StatusFor(w.ctx, w.ann)
	if err != nil {
		t.Fatal(err)
	}
	ch := kept(w.change())
	ch.Address = w.fake.srv.URL + "/moved"
	w.save(ch)
	_, err = w.ask(w.ann, "Write a plan")
	w.refused("a request after the address changed", err, "ai_notice")
	w.refused("an old notice", w.svc.Accept(w.ctx, w.ann, *old.NoticeID), "ai_changed")
	if n := len(w.fake.got()); n != 1 {
		t.Fatalf("%d calls reached the provider, want the one that was accepted", n)
	}
	// Another name asks nobody again.
	w.accept(w.ann)
	ch.Name = "Writer"
	w.save(ch)
	if st, err := w.svc.StatusFor(w.ctx, w.ann); err != nil || !st.Accepted {
		t.Fatalf("another name asked again: %+v %v", st, err)
	}
}

// TestAConnectionThatChangedWhileARequestWaitedSendsNothing reserves with the connection as it was
// read before an administrator moved it.
func TestAConnectionThatChangedWhileARequestWaitedSendsNothing(t *testing.T) {
	w := newWorld(t)
	w.connected(w.change(), w.ann)
	before, err := w.svc.current(w.ctx, w.pool.Pool)
	if err != nil {
		t.Fatal(err)
	}
	ch := kept(w.change())
	ch.Address = w.fake.srv.URL + "/moved"
	w.save(ch)
	_, err = w.svc.reserve(w.ctx, w.ann.UserID, before)
	w.refused("a place at an address that moved", err, "ai_changed")
	now, err := w.svc.current(w.ctx, w.pool.Pool)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.svc.Switch(w.ctx, w.admin, false); err != nil {
		t.Fatal(err)
	}
	_, err = w.svc.reserve(w.ctx, w.ann.UserID, now)
	w.refused("a place at a connection that is off", err, "ai_changed")
}

func TestTheRequestAndTheChosenPagesGoOutAndThePageComesBack(t *testing.T) {
	w := newWorld(t)
	w.connected(w.change(), w.ann)
	w.pages.add("Secret", "Nobody chose this")
	chosen := w.pages.add("Budget\n2026", "Numbers of the year")
	h, err := w.ask(w.ann, "  Write a plan  ", chosen, chosen)
	if err != nil {
		t.Fatal(err)
	}
	sent := w.fake.got()[0].body.Messages[1]["content"]
	if sent != "Write a plan\n\n=== Page of the wiki: Budget 2026 ===\n\nNumbers of the year" {
		t.Errorf("sent %q", sent)
	}
	if h.started != 1 || len(h.cut) != 0 || h.text != "# A plan\n\nFirst step." {
		t.Errorf("the listener heard %+v", h)
	}
	made := w.pages.written()
	if len(made) != 1 || made[0].Title != "A plan" || strings.TrimSpace(plain(made[0].Document)) != "First step." || made[0].With != "Scribe" {
		t.Errorf("the page is %+v", made)
	}
}

func TestOnePageThatCannotBeReadRefusesTheWholeRequest(t *testing.T) {
	w := newWorld(t)
	w.connected(w.change(), w.ann)
	readable := w.pages.add("Budget", "Numbers")
	h, err := w.ask(w.ann, "Write a plan", readable, ids.New())
	if !apperr.IsNotFound(err) || h.started != 0 {
		t.Fatalf("got %v, started %d", err, h.started)
	}
	w.nothingSent("a page that cannot be read")
	if n := w.count("SELECT count(*) FROM ai_requests"); n != 0 {
		t.Errorf("a request that sent nothing counts: %d", n)
	}
}

func TestAPlaceThePersonMayNotWriteSendsNothing(t *testing.T) {
	w := newWorld(t)
	w.connected(w.change(), w.ann)
	w.pages.refused = apperr.Forbidden()
	if _, err := w.ask(w.ann, "Write a plan"); err == nil {
		t.Fatal("the request was taken")
	}
	w.nothingSent("a place without the right to write")
}

func TestARequestThatDoesNotFitSendsNothing(t *testing.T) {
	w := newWorld(t)
	w.connected(w.change(), w.ann)
	six := []string{"1", "2", "3", "4", "5", "6"}
	r := Request{SpaceID: ids.New(), Request: "Write"}
	for _, title := range six {
		r.Pages = append(r.Pages, w.pages.add(title, "x"))
	}
	for name, in := range map[string]Request{"empty": {Request: " \n"}, "a null": {Request: "a\x00b"}, "not text": {Request: "a\xff"},
		"too long": {Request: strings.Repeat("é", maxRequestRunes+1)}, "six pages": r} {
		if _, err := w.svc.Write(w.ctx, w.ann, in, &heard{}); err == nil {
			t.Errorf("%s was taken", name)
		}
	}
	w.nothingSent("a request that does not fit")
	if _, err := w.ask(w.ann, strings.Repeat("é", maxRequestRunes)); err != nil {
		t.Errorf("the longest request was refused: %v", err)
	}
}

func TestTheDailyLimitHoldsForADay(t *testing.T) {
	w := newWorld(t)
	ch := w.change()
	ch.DailyLimit = 2
	w.connected(ch, w.ann, w.bob)
	for range 2 {
		if _, err := w.ask(w.ann, "Write a plan"); err != nil {
			t.Fatal(err)
		}
	}
	_, err := w.ask(w.ann, "Write a plan")
	w.refused("the third request", err, "ai_day_used")
	if _, err := w.ask(w.bob, "Write a plan"); err != nil {
		t.Errorf("another person was refused: %v", err)
	}
	w.sql("UPDATE ai_requests SET started_at = now() - interval '25 hours' WHERE user_id = $1", w.ann.UserID)
	if _, err := w.ask(w.ann, "Write a plan"); err != nil {
		t.Errorf("a day later: %v", err)
	}
}

func TestOnePersonHasOneRequestAndTheInstallationItsPlaces(t *testing.T) {
	w := newWorld(t)
	ch := w.change()
	ch.AtOnce = 1
	w.connected(ch, w.ann, w.bob)
	conn, err := w.svc.current(w.ctx, w.pool.Pool)
	if err != nil {
		t.Fatal(err)
	}
	place, err := w.svc.reserve(w.ctx, w.ann.UserID, conn)
	if err != nil {
		t.Fatal(err)
	}
	_, err = w.ask(w.ann, "Write a plan")
	w.refused("a second request of the same person", err, "ai_already_writing")
	_, err = w.ask(w.bob, "Write a plan")
	w.refused("a request past the places", err, "ai_all_busy")
	w.nothingSent("no place")
	if err := w.svc.leavePlace(w.ctx, place); err != nil {
		t.Fatal(err)
	}
	if _, err := w.ask(w.bob, "Write a plan"); err != nil {
		t.Errorf("the place was not freed: %v", err)
	}
	// A place whose node stopped frees itself.
	if _, err := w.svc.reserve(w.ctx, w.ann.UserID, conn); err != nil {
		t.Fatal(err)
	}
	w.sql("UPDATE ai_requests SET running_until = clock_timestamp() - interval '1 second'")
	if _, err := w.ask(w.ann, "Write a plan"); err != nil {
		t.Errorf("a place of a stopped node stays taken: %v", err)
	}
}

func TestPlacesTakenSideBySideStayWithinTheLimit(t *testing.T) {
	w := newWorld(t)
	ch := w.change()
	ch.AtOnce = 2
	w.connected(ch)
	conn, err := w.svc.current(w.ctx, w.pool.Pool)
	if err != nil {
		t.Fatal(err)
	}
	people := []identity.Caller{w.admin, w.ann, w.bob, w.person("c@example.com", identity.TypeMember), w.person("d@example.com", identity.TypeMember)}
	// The test holds the connection until all five wait for it, so they do run side by side.
	hold, err := w.pool.Pool.Begin(w.ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = hold.Rollback(w.ctx) })
	if _, err := hold.Exec(w.ctx, "SELECT 1 FROM ai_connections WHERE id = $1 FOR UPDATE", conn.ID); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	taken := 0
	for _, c := range people {
		wg.Go(func() {
			if _, err := w.svc.reserve(w.ctx, c.UserID, conn); err == nil {
				mu.Lock()
				taken++
				mu.Unlock()
			}
		})
	}
	w.waitForLockWaits(len(people))
	if err := hold.Rollback(w.ctx); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	if taken != 2 {
		t.Fatalf("%d places were taken, want 2", taken)
	}
}

// waitForLockWaits waits until n statements of the database of this test wait for a lock.
func (w *world) waitForLockWaits(n int) {
	w.t.Helper()
	waiting := 0
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		waiting = w.count("SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'")
		if waiting == n {
			return
		}
	}
	w.t.Fatalf("%d statements wait for a lock, want %d", waiting, n)
}

func TestStopEndsTheCallAndMakesNoPage(t *testing.T) {
	w := newWorld(t)
	w.connected(w.change(), w.ann)
	w.fake.answers(w.fake.neverEnding)
	ctx, stop := context.WithCancel(w.ctx)
	defer stop()
	_, err := w.svc.Write(ctx, w.ann, Request{SpaceID: ids.New(), Request: "Write a plan"}, &heard{onText: stop})
	if !isFailure(err, FailStopped) {
		t.Fatalf("got %v", err)
	}
	select {
	case <-w.fake.left:
	case <-time.After(5 * time.Second):
		t.Fatal("the call to the provider went on after Stop")
	}
	w.madeNothing("ai_stopped")
}

func TestARequestWhosePersonLeftBeforeItWentOutDoesNotCount(t *testing.T) {
	w := newWorld(t)
	w.connected(w.change(), w.ann)
	_, err := w.svc.Write(w.ctx, w.ann, Request{SpaceID: ids.New(), Request: "Write a plan"}, &heard{gone: io.ErrClosedPipe})
	if !isFailure(err, FailStopped) {
		t.Fatalf("got %v", err)
	}
	w.nothingSent("a person who left before the start")
	if n := w.count("SELECT count(*) FROM ai_requests"); n != 0 {
		t.Errorf("%d request(s) were counted", n)
	}
}

func TestAnOutcomeTheAuditLogMissesIsLoggedWithoutText(t *testing.T) {
	w := newWorld(t)
	w.connected(w.change(), w.ann)
	w.fake.answers(streamOf(piece("internal words")))
	// The audit log fails once the answer is coming, so only the end of the request is missed.
	h := &heard{onText: func() { w.sql("ALTER TABLE audit_pending RENAME TO audit_pending_away") }}
	_, err := w.svc.Write(w.ctx, w.ann, Request{SpaceID: ids.New(), Request: "Write a secret plan"}, h)
	if !isFailure(err, FailBroken) {
		t.Fatalf("the person does not hear why: %v", err)
	}
	logged := w.logs.String()
	if !strings.Contains(logged, "not in the audit log") || !strings.Contains(logged, "ai_request_id") {
		t.Errorf("the log says nothing of it: %s", logged)
	}
	if strings.Contains(logged, "secret plan") || strings.Contains(logged, "internal words") {
		t.Errorf("the log holds text: %s", logged)
	}
}

func TestAnAnswerNestedPastTheLimitIsRefusedWithoutParsingIt(t *testing.T) {
	const levels = 5000
	for name, text := range map[string]string{
		"lists":  "# T\n\n" + strings.Repeat("- ", levels) + "a",
		"quotes": "# T\n\n" + strings.Repeat(">", levels) + " a",
	} {
		var err error
		allocations := testing.AllocsPerRun(1, func() { _, _, err = pageOf(text, "request") })
		if !isFailure(err, FailAnswer) {
			t.Errorf("%s: got %v", name, err)
		}
		// The parser would refuse it too, but only after it made something for every level.
		if allocations >= levels {
			t.Errorf("%s: %.0f allocations, so the text was parsed", name, allocations)
		}
	}
}

func TestAnAnswerBecomesAPageOnlyInAPlaceForMarkdown(t *testing.T) {
	w := newWorld(t)
	w.o.MarkdownPlaces = make(chan struct{}, 1)
	w.svc = NewService(w.pool.Pool, w.o)
	w.svc.convertWait = 50 * time.Millisecond
	w.connected(w.change(), w.ann)
	w.o.MarkdownPlaces <- struct{}{}
	_, err := w.ask(w.ann, "Write a plan")
	w.refused("an answer while every place is taken", err, "busy")
	if made := w.pages.written(); len(made) != 0 {
		t.Fatalf("a page was made: %+v", made)
	}
	<-w.o.MarkdownPlaces
	if _, err := w.ask(w.ann, "Write a plan"); err != nil {
		t.Fatal(err)
	}
	if n := len(w.o.MarkdownPlaces); n != 0 {
		t.Errorf("%d place(s) are still held", n)
	}
}

// madeNothing checks a request that failed: no page, its outcome in the audit log, its place free
// and its turn counted.
func (w *world) madeNothing(outcome string) {
	w.t.Helper()
	if made := w.pages.written(); len(made) != 0 {
		w.t.Errorf("a page was made: %+v", made)
	}
	if got := w.audited(ActionRequest); !strings.Contains(got, outcome) {
		w.t.Errorf("the audit log does not say %s: %s", outcome, got)
	}
	if n := w.count("SELECT count(*) FROM ai_requests WHERE running_until <= clock_timestamp()"); n != 1 {
		w.t.Errorf("%d request(s) counted with their place free, want 1", n)
	}
}

func TestAnAnswerThatTakesTooLongIsEnded(t *testing.T) {
	w := newWorld(t)
	w.connected(w.change(), w.ann)
	w.fake.answers(w.fake.neverEnding)
	calls := &timedCalls{next: w.fake.srv.Client().Transport}
	w.o.Client = func(*url.URL, bool) *http.Client { return &http.Client{Transport: calls} }
	w.svc = NewService(w.pool.Pool, w.o)
	w.svc.timeout = 200 * time.Millisecond
	if _, err := w.ask(w.ann, "Write a plan"); !isFailure(err, FailTimeout) {
		t.Fatalf("got %v", err)
	}
	w.madeNothing("ai_timeout")
	// The time a call has left is read, not how long it took, so a slow machine changes nothing.
	if len(calls.left) != 1 || calls.left[0] > w.svc.timeout {
		t.Errorf("the calls had %v left, want one of at most %s", calls.left, w.svc.timeout)
	}
}

// timedCalls keeps how much time each call to the provider has left when it goes out.
type timedCalls struct {
	next http.RoundTripper
	left []time.Duration
}

func (c *timedCalls) RoundTrip(r *http.Request) (*http.Response, error) {
	until, ok := r.Context().Deadline()
	if !ok {
		return nil, errors.New("a call to the provider went out without an end")
	}
	c.left = append(c.left, time.Until(until))
	return c.next.RoundTrip(r)
}

func TestAnAnswerPastItsLimitOrWithoutTextMakesNoPage(t *testing.T) {
	for want, events := range map[Failure][]string{
		FailTooLong: pieces(strings.Repeat("a", maxAnswerRunes), "b"),
		FailEmpty:   pieces("  \n"),
		FailCut:     {piece("half"), chunk(map[string]any{}, "length"), doneLine},
		FailBroken:  {piece("half")},
	} {
		t.Run(string(want), func(t *testing.T) {
			w := newWorld(t)
			w.connected(w.change(), w.ann)
			w.fake.answers(streamOf(events...))
			if _, err := w.ask(w.ann, "Write a plan"); !isFailure(err, want) {
				t.Fatalf("got %v", err)
			}
			w.madeNothing(string(want))
		})
	}
}

func TestTheAuditLogHoldsCountsAndNoText(t *testing.T) {
	w := newWorld(t)
	w.connected(w.change(), w.ann)
	page := w.pages.add("Pagetitle", "Pagetext")
	if _, err := w.ask(w.ann, "Requesttext", page); err != nil {
		t.Fatal(err)
	}
	// The fake pages do not run what the real ones run in the transaction of the page, so the last
	// event is checked for a request that failed.
	w.fake.answers(streamOf(piece("Answertext"), chunk(map[string]any{}, "length")))
	if _, err := w.ask(w.ann, "Requesttext", page); !isFailure(err, FailCut) {
		t.Fatal(err)
	}
	for _, action := range []string{ActionRequestStarted, ActionRequest} {
		got := w.audited(action)
		for _, want := range []string{page.String(), "characters_sent"} {
			if !strings.Contains(got, want) {
				t.Errorf("%s lacks %s: %s", action, want, got)
			}
		}
	}
	for _, text := range []string{"Pagetitle", "Pagetext", "Requesttext", "Answertext"} {
		w.showsNowhere(text, text)
	}
}

func TestLongPagesAreCutAndNamed(t *testing.T) {
	w := newWorld(t)
	w.connected(w.change(), w.ann)
	long := w.pages.add("Long", strings.Repeat("a line of text\n", maxPageRunes/15+10))
	short := w.pages.add("Short", "whole")
	h, err := w.ask(w.ann, "Write", short, long)
	if err != nil {
		t.Fatal(err)
	}
	if len(h.cut) != 1 || h.cut[0] != long {
		t.Errorf("cut pages: %v", h.cut)
	}
	if n := utf8.RuneCountInString(w.fake.got()[0].body.Messages[1]["content"]); n > maxPageRunes+200 {
		t.Errorf("%d characters were sent", n)
	}
}

func TestACutKeepsWholeSectionsAndLines(t *testing.T) {
	for name, c := range map[string]struct {
		text  string
		limit int
		want  string
	}{
		"fits":                    {"abc", 3, "abc"},
		"before a late heading":   {"0123456789\n# B\nmore", 14, "0123456789\n"},
		"not at an early one":     {"a\n# B\n0123456789\nmore", 18, "a\n# B\n0123456789\n"},
		"one line":                {"éééé", 2, "éé"},
		"nothing left for a page": {"abc", 0, ""},
	} {
		if got := cutAtHeading(c.text, c.limit); got != c.want {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
	sources, cut := material([]source{{text: strings.Repeat("a", maxPageRunes)}, {text: strings.Repeat("a", maxPageRunes)},
		{text: strings.Repeat("a", maxPageRunes)}, {id: ids.New(), text: "a"}})
	if len(cut) != 1 || sources[3].text != "" {
		t.Errorf("the pages together pass their limit: %d cut", len(cut))
	}
}

func TestAnAnswerPassesTheGateOfTheDocument(t *testing.T) {
	const hostile = "# Hello\n\n<script>alert(1)</script>\n\n<img src=x onerror=alert(1)>\n\n[go](javascript:alert(1))\n\n[fine](https://example.com)\n"
	title, doc, err := pageOf(hostile, "x")
	if err != nil {
		t.Fatal(err)
	}
	got := plain(doc)
	if title != "Hello" || strings.Contains(got, "](javascript:") || !strings.Contains(got, "https://example.com") {
		t.Errorf("title %q, text %s", title, got)
	}
}

func TestTheTitleComesFromTheFirstHeadingOrTheRequest(t *testing.T) {
	for name, c := range map[string]struct{ text, request, title, rest string }{
		"heading":             {"# A **plan**\n\nText", "x", "A plan", "Text"},
		"heading later":       {"Text\n\n## Part", "x", "Part", "Text\n\n## Part"},
		"no heading":          {"Text", "Write  a\nplan", "Write a plan", "Text"},
		"only a heading":      {"# A plan", "x", "A plan", ""},
		"a long request":      {"Text", strings.Repeat("a", 200), strings.Repeat("a", titleFromRequest), "Text"},
		"a very long heading": {"# " + strings.Repeat("a", 400), "x", strings.Repeat("a", maxTitleRunes), ""},
	} {
		title, doc, err := pageOf(c.text, c.request)
		if err != nil || title != c.title || strings.TrimSpace(plain(doc)) != c.rest {
			t.Errorf("%s: title %q, text %q, %v", name, title, plain(doc), err)
		}
	}
}

func TestControlCharactersOfAnAnswerAreLeftOut(t *testing.T) {
	var a answer
	if got, err := a.add("a\x00b\x1b[31m\n\tc"); err != nil || got != "ab[31m\n\tc" {
		t.Errorf("got %q, %v", got, err)
	}
}

func TestAFailureOfTheProviderIsNeverRepeated(t *testing.T) {
	w := newWorld(t)
	w.connected(w.change(), w.ann)
	w.fake.answers(func(rw http.ResponseWriter, _ *http.Request) {
		rw.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(rw, "internal words "+w.key)
	})
	_, err := w.ask(w.ann, "Write a plan")
	if err == nil || strings.Contains(err.Error(), "internal words") {
		t.Fatalf("got %v", err)
	}
	w.showsNowhere("the provider's answer", "internal words")
}

func TestARemovedKeyIsNoLongerSent(t *testing.T) {
	w := newWorld(t)
	w.connected(w.change(), w.ann)
	ch := w.change()
	ch.Key = settings.SecretChange{Action: settings.SecretRemove}
	if c := w.save(ch); c.KeySet {
		t.Fatal("the key is still there")
	}
	if _, err := w.ask(w.ann, "Write a plan"); err != nil {
		t.Fatal(err)
	}
	if got := w.fake.got()[0].authorization; got != "" {
		t.Error("a removed key was sent")
	}
}
