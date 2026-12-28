// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/keys"
	"github.com/kenwerk/kenwerk/internal/outward"
	"github.com/kenwerk/kenwerk/internal/pages"
	"github.com/kenwerk/kenwerk/internal/settings"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

// TestMain migrates one database and copies it for every test.
func TestMain(m *testing.M) { os.Exit(testutil.MainWithTemplate(m)) }

// personPassword is one fixed password for every person of the tests: the list of leaked passwords is
// a Bloom filter, so a random one is refused now and then.
const personPassword = "a long enough password for the stub"

var fast = identity.Params{Memory: 64, Time: 1, Threads: 1, SaltLen: 16, KeyLen: 32}

// fakePages holds the pages of a test. The real rules of who may read what are tested through the API
// in internal/app; here it matters when this package asks, and what it does with a refusal.
type fakePages struct {
	mu      sync.Mutex
	texts   map[uuid.UUID]pages.SendableText
	made    []pages.Written
	refused error
}

func (p *fakePages) MayWriteHere(context.Context, identity.Caller, uuid.UUID, *uuid.UUID) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.refused
}

func (p *fakePages) TextToSend(_ context.Context, _ identity.Caller, id uuid.UUID) (pages.SendableText, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	text, ok := p.texts[id]
	if !ok {
		return pages.SendableText{}, apperr.NotFound()
	}
	return text, nil
}

func (p *fakePages) AddWritten(_ context.Context, _ identity.Caller, in pages.Written, _ func(pgx.Tx, pages.Page) error) (pages.Page, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.made = append(p.made, in)
	return pages.Page{ID: ids.New(), SpaceID: in.SpaceID, Title: in.Title}, nil
}

// add keeps a page that can be chosen.
func (p *fakePages) add(title, text string) uuid.UUID {
	p.mu.Lock()
	defer p.mu.Unlock()
	id := ids.New()
	p.texts[id] = pages.SendableText{Title: title, Markdown: text}
	return id
}

func (p *fakePages) written() []pages.Written {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]pages.Written(nil), p.made...)
}

// safeLog is a log that several goroutines write.
type safeLog struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *safeLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *safeLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// world is one database, one fake provider and the people of a test.
type world struct {
	t      *testing.T
	ctx    context.Context
	pool   testutil.TestDB
	people *identity.Service
	fake   *fakeProvider
	pages  *fakePages
	svc    *Service
	o      Options
	logs   *safeLog
	key    string
	admin  identity.Caller
	ann    identity.Caller
	bob    identity.Caller
}

func newWorld(t *testing.T) *world {
	t.Helper()
	tdb := testutil.Database(t)
	kek := make([]byte, 32)
	_, _ = rand.Read(kek)
	ring, err := keys.New(kek)
	if err != nil {
		t.Fatal(err)
	}
	w := &world{t: t, ctx: context.Background(), pool: tdb, fake: newFake(t), logs: &safeLog{}, key: randomKey(),
		pages: &fakePages{texts: map[uuid.UUID]pages.SendableText{}}}
	w.people = identity.NewService(tdb.Pool, ids.New(), identity.Options{Params: fast, Keyring: ring,
		SessionIdleTimeout: time.Hour, SessionMaxAge: 8 * time.Hour})
	w.admin = w.person("admin@example.com", identity.TypeMember, identity.PermSystemAdministrator)
	w.ann = w.person("ann@example.com", identity.TypeMember)
	w.bob = w.person("bob@example.com", identity.TypeMember)
	public, _ := url.Parse("https://wiki.example.com")
	w.o = Options{Sealer: ring, Outward: outward.NewService(tdb.Pool, outward.Options{AllowPrivate: true, PublicURL: public}),
		Identity: w.people, Pages: w.pages, Log: slog.New(slog.NewTextHandler(w.logs, nil)),
		// The fence itself is tested in internal/outward and, for this connection, in internal/app.
		Client: func(*url.URL, bool) *http.Client { return noRedirects(w.fake.srv.Client()) }}
	w.svc = NewService(tdb.Pool, w.o)
	return w
}

func (w *world) person(email, kind string, perms ...string) identity.Caller {
	w.t.Helper()
	u, err := w.people.CreateLocalUser(w.ctx, identity.NewUser{Email: email, DisplayName: strings.Split(email, "@")[0], Type: kind,
		Password: personPassword, GlobalPermissions: append(perms, identity.PermUseProduct)}, identity.SystemActor("test"), identity.RequestMeta{})
	if err != nil {
		w.t.Fatal(err)
	}
	return identity.Caller{UserID: u.ID}
}

func (w *world) change() Change {
	return Change{Kind: KindOpenAICompatible, Name: "Scribe", Address: w.fake.srv.URL + "/v1", Model: "local/model",
		Key: settings.SecretChange{Action: settings.SecretSet, Value: w.key}, InternalNetwork: true, Who: EveryoneButGuests,
		DailyLimit: 50, AtOnce: 4}
}

// kept is a change that leaves the stored key as it is.
func kept(ch Change) Change {
	ch.Key = settings.SecretChange{Action: settings.SecretKeep}
	return ch
}

func (w *world) save(ch Change) Connection {
	w.t.Helper()
	v, err := w.svc.Save(w.ctx, w.admin, ch)
	if err != nil {
		w.t.Fatal(err)
	}
	return *v.Connection
}

// connected saves a connection, turns it on and lets the named people accept its notice.
func (w *world) connected(ch Change, accepting ...identity.Caller) {
	w.t.Helper()
	w.save(ch)
	if _, err := w.svc.Switch(w.ctx, w.admin, true); err != nil {
		w.t.Fatal(err)
	}
	for _, c := range accepting {
		w.accept(c)
	}
}

func (w *world) accept(c identity.Caller) {
	w.t.Helper()
	st, err := w.svc.StatusFor(w.ctx, c)
	if err != nil || st.NoticeID == nil {
		w.t.Fatalf("no notice to accept: %+v %v", st, err)
	}
	if err := w.svc.Accept(w.ctx, c, *st.NoticeID); err != nil {
		w.t.Fatal(err)
	}
}

// heard is a listener that keeps what it is told.
type heard struct {
	mu      sync.Mutex
	started int
	cut     []uuid.UUID
	text    string
	onText  func()
	// gone is what Started answers when whoever listened has left already.
	gone error
}

func (h *heard) Started(cut []uuid.UUID) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.started++
	h.cut = cut
	return h.gone
}

func (h *heard) Text(piece string) error {
	h.mu.Lock()
	h.text += piece
	then := h.onText
	h.mu.Unlock()
	if then != nil {
		then()
	}
	return nil
}

func (w *world) ask(c identity.Caller, request string, chosen ...uuid.UUID) (*heard, error) {
	h := &heard{}
	_, err := w.svc.Write(w.ctx, c, Request{SpaceID: ids.New(), Request: request, Pages: chosen}, h)
	return h, err
}

// refused fails unless err is the refusal with code.
func (w *world) refused(what string, err error, code string) {
	w.t.Helper()
	e, ok := apperr.As(err)
	if !ok || e.Code != code {
		w.t.Fatalf("%s: got %v, want %s", what, err, code)
	}
}

func (w *world) nothingSent(what string) {
	w.t.Helper()
	if n := len(w.fake.got()); n != 0 {
		w.t.Fatalf("%s: %d call(s) reached the provider", what, n)
	}
}

func (w *world) count(query string, args ...any) int {
	w.t.Helper()
	var n int
	if err := w.pool.Pool.QueryRow(w.ctx, query, args...).Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}

func (w *world) sql(query string, args ...any) {
	w.t.Helper()
	if _, err := w.pool.Pool.Exec(w.ctx, query, args...); err != nil {
		w.t.Fatal(err)
	}
}

// audited is the payload of every audit row of an action, in one text.
func (w *world) audited(action string) string {
	w.t.Helper()
	var out string
	if err := w.pool.Pool.QueryRow(w.ctx, "SELECT coalesce(string_agg(payload::text, ' '), '') FROM audit_entries WHERE action LIKE $1",
		action).Scan(&out); err != nil {
		w.t.Fatal(err)
	}
	return out
}

func (w *world) showsNowhere(what, secret string) {
	w.t.Helper()
	overview, err := w.svc.Overview(w.ctx)
	if err != nil {
		w.t.Fatal(err)
	}
	stored := ""
	if err := w.pool.Pool.QueryRow(w.ctx, "SELECT coalesce(string_agg(encode(key_sealed, 'escape'), ' '), '') FROM ai_connections").Scan(&stored); err != nil {
		w.t.Fatal(err)
	}
	for where, text := range map[string]string{"the audit log": w.audited("%"), "the log": w.logs.String(),
		"the overview": fmt.Sprintf("%+v", *overview.Connection), "the database": stored} {
		if strings.Contains(text, secret) {
			w.t.Errorf("%s shows in %s", what, where)
		}
	}
}

func isFailure(err error, want Failure) bool {
	var f Failure
	return errors.As(err, &f) && f == want
}

func plain(doc document.Node) string {
	return document.ToMarkdown(doc, func(uuid.UUID) string { return "" })
}
