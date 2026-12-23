// SPDX-License-Identifier: Apache-2.0

package linkpreview

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/outward"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

const site = "https://news.example.org/one"

// siteStub answers for the other sites and counts what was asked of them. The addresses are checked by
// the real service; what a connection may reach is tested in internal/outward.
type siteStub struct {
	*outward.Service
	mu       sync.Mutex
	pages    []string
	pictures []string
	page     string
	picture  []byte
	err      error
	during   func()
}

func (s *siteStub) PreviewPage(_ context.Context, a outward.PreviewAddress) ([]byte, string, error) {
	s.mu.Lock()
	s.pages = append(s.pages, a.String())
	page, err, during := s.page, s.err, s.during
	s.mu.Unlock()
	if during != nil {
		during()
	}
	return []byte(page), "text/html; charset=utf-8", err
}

func (s *siteStub) PreviewPicture(_ context.Context, a outward.PreviewAddress) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pictures = append(s.pictures, a.String())
	return s.picture, nil
}

func (s *siteStub) asked() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.pages) + len(s.pictures)
}

type world struct {
	t    *testing.T
	ctx  context.Context
	db   testutil.TestDB
	site *siteStub
	logs *bytes.Buffer
	svc  *Service
}

func newWorld(t *testing.T, domains ...string) *world {
	t.Helper()
	public, err := url.Parse("https://wiki.example.com")
	if err != nil {
		t.Fatal(err)
	}
	w := &world{t: t, ctx: context.Background(), db: testutil.Database(t), logs: &bytes.Buffer{}}
	w.site = &siteStub{Service: outward.NewService(nil, outward.Options{PublicURL: public, RefuseLoopback: true}),
		page:    `<title>One</title><meta property="og:description" content="About one"><meta property="og:image" content="/p.png">`,
		picture: asPNG(t, plainPicture(8, 8))}
	w.svc = NewService(w.db.Pool, w.site, slog.New(slog.NewTextHandler(w.logs, nil)))
	w.allow(domains...)
	return w
}

func (w *world) allow(domains ...string) {
	w.t.Helper()
	if _, err := w.svc.SetDomains(w.ctx, identity.Caller{UserID: ids.New()}, domains); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) of(address string) *Preview {
	w.t.Helper()
	p, err := w.svc.Of(w.ctx, address)
	if err != nil {
		w.t.Fatal(err)
	}
	return p
}

func (w *world) sql(statement string, args ...any) {
	w.t.Helper()
	if _, err := w.db.Pool.Exec(w.ctx, statement, args...); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) rows() (n int) {
	w.t.Helper()
	if err := w.db.Pool.QueryRow(w.ctx, "SELECT count(*) FROM link_previews").Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}

// With no domain allowed, as an installation starts, nothing outside is ever asked: not for a card, not
// for a name, not for a picture, and not when a copy from before is there (spec 127, D22).
func TestWithNoDomainAllowedNothingOutsideIsAsked(t *testing.T) {
	w := newWorld(t)
	for range 2 {
		if p := w.of(site); p != nil {
			t.Errorf("a card shows %+v", p)
		}
	}
	if name, err := w.svc.TitleOf(w.ctx, site); err != nil || name != "news.example.org" {
		t.Errorf("the name is %q (%v), want the host", name, err)
	}
	if _, _, err := w.svc.Picture(w.ctx, site); !isNotFound(err) {
		t.Errorf("a picture: %v", err)
	}
	if w.site.asked() != 0 || w.rows() != 0 {
		t.Errorf("%d requests went out and %d rows were kept", w.site.asked(), w.rows())
	}
}

func isNotFound(err error) bool {
	e, ok := apperr.As(err)
	return ok && e.Error() == apperr.NotFound().Error()
}

func TestAnAddressOutsideTheListIsNotAsked(t *testing.T) {
	w := newWorld(t, "example.org")
	for _, address := range []string{"https://example.net/", "https://badexample.org/", "http://news.example.org/", "/pages/x",
		"mailto:a@example.org", "https://wiki.example.com/", "https://10.1.2.3/", ""} {
		if p := w.of(address); p != nil {
			t.Errorf("%q shows %+v", address, p)
		}
	}
	if w.site.asked() != 0 || w.rows() != 0 {
		t.Errorf("%d requests went out and %d rows were kept", w.site.asked(), w.rows())
	}
}

func TestAnAllowedPageGivesItsTitleDescriptionAndPictureOnceADay(t *testing.T) {
	w := newWorld(t, "example.org")
	first := w.of(site)
	if first == nil || len(first.Picture) != 64 {
		t.Fatalf("got %+v", first)
	}
	if want := (Preview{Title: "One", Description: "About one", Picture: first.Picture}); *first != want {
		t.Errorf("got %+v, want %+v", *first, want)
	}
	if again := w.of(site + "#part"); again == nil || *again != *first {
		t.Errorf("the second reader got %+v", again)
	}
	if w.site.asked() != 2 || w.site.pictures[0] != "https://news.example.org/p.png" {
		t.Errorf("asked %v and %v", w.site.pages, w.site.pictures)
	}
}

func TestThePictureOfAPreviewIsGivenWithItsHash(t *testing.T) {
	w := newWorld(t, "example.org")
	p := w.of(site)
	picture, hash, err := w.svc.Picture(w.ctx, site)
	if err != nil || hash != p.Picture || !bytes.HasPrefix(picture, []byte("\x89PNG")) {
		t.Errorf("the picture has %d bytes and hash %q: %v", len(picture), hash, err)
	}
}

func TestAPreviewPastItsTimeIsFetchedAgain(t *testing.T) {
	w := newWorld(t, "example.org")
	w.of(site)
	w.sql("UPDATE link_previews SET expires_at = now() - interval '1 second'")
	w.site.page = "<title>Two</title>"
	if p := w.of(site); p == nil || *p != (Preview{Title: "Two"}) {
		t.Errorf("after a day: %+v", p)
	}
}

// Whatever the other site does, the card falls back and the error stays here: the reader learns nothing,
// and the site is not asked again at every view.
func TestAPageThatIsRefusedGivesNothingAndIsNotAskedAgainAtOnce(t *testing.T) {
	for _, refusal := range []outward.PreviewRefusal{outward.PreviewRedirected, outward.PreviewNotPublic, outward.PreviewTooLarge, outward.PreviewUnreachable} {
		w := newWorld(t, "example.org")
		w.site.err = refusal
		for range 2 {
			if p := w.of(site); p != nil {
				t.Errorf("%s: a card shows %+v", refusal, p)
			}
		}
		if w.site.asked() != 1 {
			t.Errorf("%s: asked %d times", refusal, w.site.asked())
		}
		if log := w.logs.String(); !strings.Contains(log, string(refusal)) || strings.Contains(log, "news.example.org") {
			t.Errorf("%s: the log says %s", refusal, log)
		}
		w.sql("UPDATE link_previews SET expires_at = expires_at - $1::interval", keptShort)
		w.site.err = nil
		if p := w.of(site); p == nil || p.Title != "One" {
			t.Errorf("%s: after an hour: %+v", refusal, p)
		}
	}
}

func TestAPictureThatIsRefusedLeavesTheWords(t *testing.T) {
	for name, change := range map[string]func(*siteStub){
		"another kind of file": func(s *siteStub) { s.picture = []byte("<svg></svg>") },
		"another domain": func(s *siteStub) {
			s.page = `<title>One</title><meta property="og:image" content="https://example.net/p.png">`
		},
		"an address inside": func(s *siteStub) {
			s.page = `<title>One</title><meta property="og:image" content="https://10.0.0.1/p.png">`
		},
	} {
		w := newWorld(t, "example.org")
		change(w.site)
		if p := w.of(site); p == nil || p.Title != "One" || p.Picture != "" {
			t.Errorf("%s: %+v", name, p)
		}
		if _, _, err := w.svc.Picture(w.ctx, site); !isNotFound(err) {
			t.Errorf("%s: the picture answers %v", name, err)
		}
		for _, asked := range w.site.pictures {
			if !strings.HasPrefix(asked, "https://news.example.org/") {
				t.Errorf("%s: asked %s", name, asked)
			}
		}
	}
}

// The minute is one for the installation, over nodes and people, and the picture counts too. A
// fetch above it is not made, breaks nothing, and may be made by the next reader after it.
func TestThe31stFetchInAMinuteIsNotMade(t *testing.T) {
	w := newWorld(t, "example.org")
	other := NewService(w.db.Pool, w.site, slog.New(slog.DiscardHandler))
	for i := range maxFetchesAMinute / 2 {
		if p, err := []*Service{w.svc, other}[i%2].Of(w.ctx, fmt.Sprintf("%s/%d", site, i)); err != nil || p == nil || p.Picture == "" {
			t.Fatalf("preview %d: %+v %v", i, p, err)
		}
	}
	if p := w.of(site + "/more"); p != nil || w.site.asked() != maxFetchesAMinute {
		t.Fatalf("a fetch above the limit gave %+v after %d requests", p, w.site.asked())
	}
	if w.rows() != maxFetchesAMinute/2 {
		t.Errorf("%d rows are kept", w.rows())
	}
	w.sql("UPDATE link_preview_pace SET sent = ARRAY(SELECT t - interval '61 seconds' FROM unnest(sent) AS t)")
	if p := w.of(site + "/more"); p == nil || p.Title != "One" {
		t.Errorf("after the minute: %+v", p)
	}
}

// Requests that count at the same moment each see the others.
func TestFetchesAtTheSameMomentStayWithinTheLimit(t *testing.T) {
	w := newWorld(t)
	var made sync.Map
	var wg sync.WaitGroup
	for i := range 3 * maxFetchesAMinute {
		wg.Go(func() {
			if w.svc.takeTurn(w.ctx) == nil {
				made.Store(i, true)
			}
		})
	}
	wg.Wait()
	n := 0
	made.Range(func(any, any) bool { n++; return true })
	if n != maxFetchesAMinute {
		t.Errorf("%d fetches were counted, want %d", n, maxFetchesAMinute)
	}
}

func TestAPreviewWithoutItsPictureForTheLimitIsTriedAgainAfterAnHour(t *testing.T) {
	w := newWorld(t, "example.org")
	for range maxFetchesAMinute - 1 {
		if err := w.svc.takeTurn(w.ctx); err != nil {
			t.Fatal(err)
		}
	}
	if p := w.of(site); p == nil || p.Title != "One" || p.Picture != "" {
		t.Fatalf("got %+v", p)
	}
	w.sql("UPDATE link_preview_pace SET sent = '{}'")
	w.sql("UPDATE link_previews SET expires_at = expires_at - $1::interval", keptShort)
	if p := w.of(site); p == nil || p.Picture == "" {
		t.Errorf("after an hour: %+v", p)
	}
}

// While one reader's request fetches a page, others neither wait nor fetch it too; they see the copy
// from before when there is one.
func TestTwoReadersOfACardFetchItsPageOnce(t *testing.T) {
	w := newWorld(t, "example.org")
	w.of(site)
	w.sql("UPDATE link_previews SET expires_at = now() - interval '1 second'")
	w.site.page = "<title>Two</title>"
	var meanwhile *Preview
	w.site.during = func() { meanwhile, _ = NewService(w.db.Pool, w.site, w.svc.log).Of(w.ctx, site) }
	if p := w.of(site); p == nil || p.Title != "Two" {
		t.Errorf("the first reader got %+v", p)
	}
	if meanwhile == nil || meanwhile.Title != "One" {
		t.Errorf("the second reader got %+v, want the copy from before", meanwhile)
	}
	if len(w.site.pages) != 2 {
		t.Errorf("the page was asked %d times", len(w.site.pages))
	}
}

func TestANodeFetchesAFewAtATimeAndMakesNobodyWait(t *testing.T) {
	w := newWorld(t, "example.org")
	for range maxAtOnce {
		w.svc.fetching <- struct{}{}
	}
	if p := w.of(site); p != nil || w.site.asked() != 0 {
		t.Errorf("got %+v after %d requests", p, w.site.asked())
	}
	<-w.svc.fetching
	if p := w.of(site); p == nil {
		t.Error("with room again, nothing was fetched")
	}
}

// A reader who closes the page does not end the fetch, and the time of the fetch is its own.
func TestAFetchGoesOnWhenItsReaderLeaves(t *testing.T) {
	w := newWorld(t, "example.org")
	ctx, leave := context.WithCancel(w.ctx)
	w.site.during = leave
	if p, err := w.svc.Of(ctx, site); err != nil || p == nil || p.Title != "One" {
		t.Errorf("got %+v, %v", p, err)
	}
}

// Taking a domain off the list takes its previews with it at once, also those of names below it and
// the one that is being fetched at that moment (spec 127, D69).
func TestADomainThatLeavesTheListTakesItsPreviewsAlong(t *testing.T) {
	w := newWorld(t, "example.org", "example.net")
	w.of(site)
	w.of("https://example.net/")
	w.site.during = func() { w.allow("example.net") }
	if p := w.of("https://example.org/being-fetched"); p != nil {
		t.Errorf("a page of a domain that left the list shows %+v", p)
	}
	w.site.during = nil
	if w.rows() != 1 {
		t.Errorf("%d rows are kept, want the one of the domain that stayed", w.rows())
	}
	if p := w.of(site); p != nil {
		t.Errorf("a card shows %+v", p)
	}
	if _, _, err := w.svc.Picture(w.ctx, site); !isNotFound(err) {
		t.Errorf("the picture answers %v", err)
	}
	asked := w.site.asked()
	w.allow("example.org", "example.net")
	if p := w.of(site); p == nil || w.site.asked() != asked+2 {
		t.Errorf("back on the list, %+v came from the copy from before", p)
	}
}

// A copy past its time still shows when no newer one could be made, but not when its domain left the list
// during the fetch.
func TestAnOldCopyIsNotShownWhenItsDomainLeavesDuringTheFetch(t *testing.T) {
	w := newWorld(t, "example.org")
	w.of(site)
	w.sql("UPDATE link_previews SET expires_at = now() - interval '1 second'")
	w.site.during = func() { w.allow() }
	if p := w.of(site); p != nil {
		t.Errorf("a card shows %+v", p)
	}
}

// Two lists saved at the same moment do not become one: the second waits for the first and replaces it.
func TestAListSavedDuringAnotherSaveReplacesIt(t *testing.T) {
	w := newWorld(t)
	first, err := w.db.Pool.Begin(w.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = first.Rollback(w.ctx) }() // after the commit there is nothing left to undo
	if _, err := first.Exec(w.ctx, "SELECT pg_advisory_xact_lock(hashtext($1))", domainsLockName); err != nil {
		t.Fatal(err)
	}
	if _, err := first.Exec(w.ctx, "INSERT INTO link_preview_domains (domain) VALUES ('example.net')"); err != nil {
		t.Fatal(err)
	}
	saved := make(chan error, 1)
	go func() {
		_, err := w.svc.SetDomains(w.ctx, identity.Caller{UserID: ids.New()}, []string{"example.org"})
		saved <- err
	}()
	w.untilOneWaitsForALock()
	if err := first.Commit(w.ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-saved; err != nil {
		t.Fatal(err)
	}
	if got, err := w.svc.Domains(w.ctx); err != nil || strings.Join(got, " ") != "example.org" {
		t.Errorf("the list is %v (%v), want the one saved last", got, err)
	}
}

func (w *world) untilOneWaitsForALock() {
	w.t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		var waiting bool
		if err := w.db.Pool.QueryRow(w.ctx, `SELECT EXISTS (SELECT FROM pg_locks WHERE locktype = 'advisory' AND NOT granted
			AND database = (SELECT oid FROM pg_database WHERE datname = current_database()))`).Scan(&waiting); err != nil {
			w.t.Fatal(err)
		}
		if waiting {
			return
		}
	}
	w.t.Error("nothing waited for the lock")
}

// Whoever makes many fetches fail does not fill the log: a reason is noted once a minute, each apart.
func TestTheSameReasonIsLoggedOnceAMinute(t *testing.T) {
	w := newWorld(t, "example.org")
	noted := func(reason outward.PreviewRefusal) int { return strings.Count(w.logs.String(), string(reason)) }
	w.site.err = outward.PreviewRedirected
	w.of(site + "/1")
	w.of(site + "/2")
	w.site.err = outward.PreviewTooLarge
	w.of(site + "/3")
	if noted(outward.PreviewRedirected) != 1 || noted(outward.PreviewTooLarge) != 1 {
		t.Errorf("within a minute the log says %s", w.logs)
	}
	w.svc.noted[string(outward.PreviewTooLarge)] = time.Now().Add(-refusalNotedEvery)
	w.of(site + "/4")
	if noted(outward.PreviewTooLarge) != 2 {
		t.Errorf("after a minute the log says %s", w.logs)
	}
}

func TestTheListOfDomainsIsCheckedBoundedAndRecorded(t *testing.T) {
	w := newWorld(t, "example.org")
	who := identity.Caller{UserID: ids.New()}
	many := make([]string, maxDomains+1)
	for i := range many {
		many[i] = fmt.Sprintf("d%d.example", i)
	}
	for _, bad := range [][]string{{"example.net", "com"}, {"https://example.net"}, {"localhost"}, {"wiki.example.com"}, many} {
		if _, err := w.svc.SetDomains(w.ctx, who, bad); err == nil {
			t.Errorf("a list with %q was taken", bad[len(bad)-1])
		}
	}
	got, err := w.svc.SetDomains(w.ctx, who, []string{"Example.NET.", "example.net", "docs.example.org"})
	if err != nil || strings.Join(got, " ") != "docs.example.org example.net" {
		t.Errorf("the list became %v (%v)", got, err)
	}
	var recorded int
	if err := w.db.Pool.QueryRow(w.ctx, "SELECT count(*) FROM audit_pending WHERE action = 'link_previews.domains_changed'").Scan(&recorded); err != nil || recorded != 2 {
		t.Errorf("%d changes are recorded (%v), want 2", recorded, err)
	}
}

// The table stays bounded, and copies nobody renewed go with the hourly clean-up.
func TestOldPreviewsAreRemoved(t *testing.T) {
	w := newWorld(t, "example.org")
	w.sql(`INSERT INTO link_previews (address_hash, domain, fetched_at, expires_at)
		SELECT sha256(n::text::bytea), 'example.org', now() - n * interval '1 second', now() + interval '1 day' FROM generate_series(1, $1) AS n`, maxKept+5)
	w.of(site)
	if w.rows() != maxKept {
		t.Errorf("%d rows are kept, want %d", w.rows(), maxKept)
	}
	w.sql("UPDATE link_previews SET expires_at = now() - interval '59 minutes'")
	if err := w.svc.Purge(w.ctx); err != nil || w.rows() != maxKept {
		t.Errorf("a copy that may still show was removed: %d left, %v", w.rows(), err)
	}
	w.sql("UPDATE link_previews SET expires_at = now() - interval '61 minutes'")
	if p, fresh, err := w.svc.kept(w.ctx, mustAddress(t, w)); err != nil || fresh || p != (Preview{}) {
		t.Errorf("an hour past its time a copy still shows: %+v %v %v", p, fresh, err)
	}
	if err := w.svc.Purge(w.ctx); err != nil || w.rows() != 0 {
		t.Errorf("%d rows are left, %v", w.rows(), err)
	}
}

func mustAddress(t *testing.T, w *world) outward.PreviewAddress {
	t.Helper()
	a, err := w.site.PreviewAddress(site, []string{"example.org"})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// A node that stopped halfway leaves a lease, which ends by itself.
func TestALeaseOfANodeThatStoppedEnds(t *testing.T) {
	w := newWorld(t, "example.org")
	if _, ok, err := w.svc.claim(w.ctx, mustAddress(t, w)); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if p := w.of(site); p != nil {
		t.Errorf("a second node fetched under the lease of the first: %+v", p)
	}
	w.sql("UPDATE link_previews SET fetching_until = now() - interval '1 second', expires_at = now() - interval '1 second'")
	if p := w.of(site); p == nil {
		t.Error("the lease of a node that stopped never ended")
	}
}

func TestTheLeaseOutlivesTheTimeOfAFetch(t *testing.T) {
	if leaseFor < outward.PreviewTime+10*time.Second {
		t.Errorf("the lease of %s ends too soon after a fetch of %s", leaseFor, outward.PreviewTime)
	}
}
