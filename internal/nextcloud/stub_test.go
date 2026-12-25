// SPDX-License-Identifier: Apache-2.0

package nextcloud

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/oauth2"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/keys"
	"github.com/kenwerk/kenwerk/internal/outward"
	"github.com/kenwerk/kenwerk/internal/settings"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

// TestMain migrates one database and copies it for every test.
func TestMain(m *testing.M) { os.Exit(testutil.MainWithTemplate(m)) }

// random makes a value that looks like nothing a scanner of secrets knows, at run time, so no
// token-like text is ever in the repository.
// personPassword is one fixed password for every person of the tests. The list of leaked passwords
// is a Bloom filter, so a random password is refused now and then; this one passes, every time.
const personPassword = "a long enough password for the stub"

func random(prefix string) string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

// stubNextcloud plays the parts of Nextcloud this package uses: status.php, the OAuth token route
// with codes that work once and refresh tokens that rotate, and the OCS user route. It is never a
// real Nextcloud (spec 127: no real Nextcloud is contacted in tests).
type stubNextcloud struct {
	srv          *httptest.Server
	clientID     string
	clientSecret string

	mu        sync.Mutex
	codes     map[string]stubCode
	refreshes map[string]string // refresh token -> user
	accesses  map[string]string // access token -> user
	exchanges int
	refreshed map[string]int // refresh token -> times it was presented
	// onRefresh runs inside the token route before a refresh is answered, outside the lock.
	onRefresh func()
	// onExchange runs inside the token route before a code is answered, outside the lock.
	onExchange func()
	// refuseRefresh answers every refresh with invalid_grant, as after the person removed the access.
	refuseRefresh bool
	// failRefresh answers every refresh with a server error.
	failRefresh bool
	// sameRefresh answers a refresh with the refresh token it was sent, which Nextcloud never does.
	sameRefresh bool
	// statusDown makes status.php answer with a server error.
	statusDown bool
	expiresIn  int
}

func newStub(t *testing.T) *stubNextcloud {
	t.Helper()
	st := &stubNextcloud{clientID: random("client"), clientSecret: random("secret"), codes: map[string]stubCode{},
		refreshes: map[string]string{}, accesses: map[string]string{}, refreshed: map[string]int{}, expiresIn: 3600}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /status.php", st.status)
	mux.HandleFunc("POST "+tokenPath, st.token)
	mux.HandleFunc("GET /ocs/v2.php/cloud/user", st.user)
	st.srv = httptest.NewServer(mux)
	t.Cleanup(st.srv.Close)
	return st
}

// stubCode is a code the stub gave, for its user and the PKCE challenge of the sign-in it ended.
type stubCode struct {
	user, challenge string
}

// issueCode is what Nextcloud would give the browser after the person allowed the access; the
// token route then takes any verifier, but never none.
func (st *stubNextcloud) issueCode(user string) string { return st.issueCodeFor(user, "") }

// issueCodeFor gives a code for a sign-in that carried challenge: the token route takes it only with
// the verifier whose S256 is that challenge (RFC 7636).
func (st *stubNextcloud) issueCodeFor(user, challenge string) string {
	st.mu.Lock()
	defer st.mu.Unlock()
	code := random("code")
	st.codes[code] = stubCode{user: user, challenge: challenge}
	return code
}

func (st *stubNextcloud) status(w http.ResponseWriter, _ *http.Request) {
	st.mu.Lock()
	down := st.statusDown
	st.mu.Unlock()
	if down {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	writeStubJSON(w, map[string]any{"installed": true, "versionstring": "31.0.4", "productname": "Nextcloud"})
}

func (st *stubNextcloud) user(w http.ResponseWriter, r *http.Request) {
	st.mu.Lock()
	user, ok := st.accesses[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
	st.mu.Unlock()
	if !ok || r.Header.Get("OCS-APIRequest") != "true" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	writeStubJSON(w, map[string]any{"ocs": map[string]any{"data": map[string]any{"id": user}}})
}

func (st *stubNextcloud) token(w http.ResponseWriter, r *http.Request) {
	st.mu.Lock()
	id, secret := st.clientID, st.clientSecret
	st.mu.Unlock()
	if err := r.ParseForm(); err != nil || r.PostForm.Get("client_id") != id || r.PostForm.Get("client_secret") != secret {
		writeStubJSONStatus(w, http.StatusBadRequest, map[string]any{"error": "invalid_client"})
		return
	}
	switch r.PostForm.Get("grant_type") {
	case "authorization_code":
		st.exchange(w, r.PostForm.Get("code"), r.PostForm.Get("code_verifier"))
	case "refresh_token":
		st.refresh(w, r.PostForm.Get("refresh_token"))
	default:
		w.WriteHeader(http.StatusBadRequest)
	}
}

// exchange answers a code once, and only with a verifier, which must match the code's challenge.
func (st *stubNextcloud) exchange(w http.ResponseWriter, given, verifier string) {
	st.mu.Lock()
	hook := st.onExchange
	st.mu.Unlock()
	if hook != nil {
		hook()
	}
	st.mu.Lock()
	st.exchanges++
	code, ok := st.codes[given]
	delete(st.codes, given)
	st.mu.Unlock()
	if !ok || verifier == "" || (code.challenge != "" && oauth2.S256ChallengeFromVerifier(verifier) != code.challenge) {
		writeStubJSONStatus(w, http.StatusBadRequest, map[string]any{"error": "invalid_grant"})
		return
	}
	st.answerPair(w, code.user, "")
}

func (st *stubNextcloud) refresh(w http.ResponseWriter, old string) {
	st.mu.Lock()
	hook := st.onRefresh
	st.mu.Unlock()
	if hook != nil {
		hook()
	}
	st.mu.Lock()
	st.refreshed[old]++
	user, ok := st.refreshes[old]
	refuse, fail, same := st.refuseRefresh, st.failRefresh, st.sameRefresh
	if !fail {
		// Every refresh Nextcloud handles makes the old pair invalid.
		delete(st.refreshes, old)
	}
	st.mu.Unlock()
	switch {
	case fail:
		w.WriteHeader(http.StatusInternalServerError)
	case refuse || !ok:
		writeStubJSONStatus(w, http.StatusBadRequest, map[string]any{"error": "invalid_grant", "error_description": "the token " + old + " is unknown"})
	case same:
		st.answerPair(w, user, old)
	default:
		st.answerPair(w, user, "")
	}
}

// answerPair answers a new pair for user, with keep as its refresh token when it is not empty.
func (st *stubNextcloud) answerPair(w http.ResponseWriter, user, keep string) {
	access, refreshToken := random("access"), random("refresh")
	if keep != "" {
		refreshToken = keep
	}
	st.mu.Lock()
	st.accesses[access] = user
	st.refreshes[refreshToken] = user
	expires := st.expiresIn
	st.mu.Unlock()
	writeStubJSON(w, map[string]any{"access_token": access, "token_type": "Bearer", "expires_in": expires,
		"refresh_token": refreshToken, "user_id": user})
}

// set changes the stub while its server may be answering.
func (st *stubNextcloud) set(change func(*stubNextcloud)) {
	st.mu.Lock()
	defer st.mu.Unlock()
	change(st)
}

// exchanged is how many times a code was presented.
func (st *stubNextcloud) exchanged() int {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.exchanges
}

func (st *stubNextcloud) timesRefreshed() int {
	st.mu.Lock()
	defer st.mu.Unlock()
	n := 0
	for _, times := range st.refreshed {
		n += times
	}
	return n
}

func writeStubJSON(w http.ResponseWriter, v any) { writeStubJSONStatus(w, http.StatusOK, v) }

func writeStubJSONStatus(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// world is one database, one stub Nextcloud and the people of a test.
type world struct {
	t        *testing.T
	ctx      context.Context
	pool     testutil.TestDB
	ring     *keys.Keyring
	people   *identity.Service
	stub     *stubNextcloud
	svc      *Service
	logs     *bytes.Buffer
	admin    uuid.UUID
	ann      uuid.UUID
	conn     Connection
	outbound *outward.Service
}

var fast = identity.Params{Memory: 64, Time: 1, Threads: 1, SaltLen: 16, KeyLen: 32}

func newWorld(t *testing.T) *world {
	t.Helper()
	ctx := context.Background()
	tdb := testutil.Database(t)
	kek := make([]byte, 32)
	_, _ = rand.Read(kek)
	ring, err := keys.New(kek)
	if err != nil {
		t.Fatal(err)
	}
	w := &world{t: t, ctx: ctx, pool: tdb, ring: ring, stub: newStub(t), logs: &bytes.Buffer{}}
	w.people = identity.NewService(tdb.Pool, ids.New(), identity.Options{Params: fast, Keyring: ring,
		SessionIdleTimeout: time.Hour, SessionMaxAge: 8 * time.Hour})
	w.admin = w.person("admin@example.com", identity.TypeMember, identity.PermSystemAdministrator, identity.PermAdministrator)
	w.ann = w.person("ann@example.com", identity.TypeMember)
	public, _ := url.Parse("https://wiki.example.com")
	// The stub listens on this machine in plain http, which the operator's setting for private
	// networks allows; the fence of the internal network itself is tested in internal/outward.
	w.outbound = outward.NewService(tdb.Pool, outward.Options{AllowPrivate: true, PublicURL: public})
	w.svc = w.service()
	w.conn = w.add(w.change())
	return w
}

// service is one node: a service of its own over the same database.
func (w *world) service() *Service {
	svc := NewService(w.pool.Pool, Options{Sealer: w.ring, Outward: w.outbound, Identity: w.people,
		PublicOrigin: "https://wiki.example.com", Log: slog.New(slog.NewTextHandler(syncWriter{w}, nil)),
		Client: func(*url.URL, bool) *http.Client { return w.stub.srv.Client() }})
	svc.waitStep, svc.waitFor = 20*time.Millisecond, 2*time.Second
	return svc
}

type syncWriter struct{ w *world }

var logMu sync.Mutex

func (s syncWriter) Write(p []byte) (int, error) {
	logMu.Lock()
	defer logMu.Unlock()
	return s.w.logs.Write(p)
}

func (w *world) person(email, kind string, perms ...string) uuid.UUID {
	w.t.Helper()
	perms = append(perms, identity.PermUseProduct)
	u, err := w.people.CreateLocalUser(w.ctx, identity.NewUser{Email: email, DisplayName: strings.Split(email, "@")[0],
		Type: kind, Password: personPassword, GlobalPermissions: perms},
		identity.SystemActor("test"), identity.RequestMeta{})
	if err != nil {
		w.t.Fatal(err)
	}
	return u.ID
}

func (w *world) caller(id uuid.UUID) identity.Caller { return identity.Caller{UserID: id} }

func (w *world) change() Change {
	return Change{Name: "Files", Address: w.stub.srv.URL, ClientID: w.stub.clientID,
		ClientSecret:    settings.SecretChange{Action: settings.SecretSet, Value: w.stub.clientSecret},
		InternalNetwork: true, LinkWho: LinkEveryoneButGuests, SpacesWhere: SpacesEvery, AllowCopy: true}
}

func (w *world) add(ch Change) Connection {
	w.t.Helper()
	c, err := w.svc.Add(w.ctx, w.caller(w.admin), ch)
	if err != nil {
		w.t.Fatal(err)
	}
	return c
}

// started begins a link for a person and returns the state of the address Nextcloud was sent to.
func (w *world) started(person uuid.UUID) (Started, string) {
	w.t.Helper()
	st, err := w.svc.StartLink(w.ctx, w.caller(person))
	if err != nil {
		w.t.Fatal(err)
	}
	u, err := url.Parse(st.Redirect)
	if err != nil {
		w.t.Fatal(err)
	}
	return st, u.Query().Get("state")
}

// link links a person's account through the whole round trip: the sign-in with its PKCE challenge,
// the return, and the confirmation from the person's own session.
func (w *world) link(person uuid.UUID, remote string) {
	w.t.Helper()
	if err := w.svc.Confirm(w.ctx, w.caller(person), w.returned(person, remote)); err != nil {
		w.t.Fatalf("confirming the link: %v", err)
	}
}

// returned runs a person's round trip up to the return, and answers the offer it left to confirm.
func (w *world) returned(person uuid.UUID, remote string) string {
	w.t.Helper()
	st, state := w.started(person)
	landed, err := w.svc.Callback(w.ctx, Return{State: state, Code: w.stub.issueCodeFor(remote, w.challengeOf(st.Redirect)),
		Binding: st.Binding})
	if err != nil || landed.Kind != LandingLinkConfirm || landed.Offer == "" {
		w.t.Fatalf("the return ended at %v: %v", landed.Kind, err)
	}
	return landed.Offer
}

// challengeOf is the PKCE challenge of an address Nextcloud was sent to; it must be S256.
func (w *world) challengeOf(redirect string) string {
	w.t.Helper()
	u, err := url.Parse(redirect)
	if err != nil {
		w.t.Fatal(err)
	}
	if u.Query().Get("code_challenge_method") != "S256" || u.Query().Get("code_challenge") == "" {
		w.t.Fatalf("the sign-in carries no S256 challenge: %s", u.RawQuery)
	}
	return u.Query().Get("code_challenge")
}

func (w *world) count(query string, args ...any) int {
	w.t.Helper()
	var n int
	if err := w.pool.Pool.QueryRow(w.ctx, query, args...).Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}

// audited lists the details of the audit rows of an action.
func (w *world) audited(action string) []string {
	w.t.Helper()
	rows, err := w.pool.Pool.Query(w.ctx, "SELECT payload::text FROM audit_entries WHERE action = $1 ORDER BY occurred_at", action)
	if err != nil {
		w.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			w.t.Fatal(err)
		}
		out = append(out, d)
	}
	return out
}

// expire makes a person's access token out of date, as an hour later.
func (w *world) expire(person uuid.UUID) {
	w.t.Helper()
	if _, err := w.pool.Pool.Exec(w.ctx, "UPDATE tool_accounts SET access_expires_at = now() - interval '1 second' WHERE user_id = $1", person); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) mustNotContain(where, text string, secrets ...string) {
	w.t.Helper()
	for _, s := range secrets {
		if s != "" && strings.Contains(text, s) {
			w.t.Errorf("%s holds a secret: %s", where, fmt.Sprintf("%.200s", text))
		}
	}
}

// stateOf is the state of an address Nextcloud was sent to.
func stateOf(t *testing.T, redirect string) string {
	t.Helper()
	u, err := url.Parse(redirect)
	if err != nil {
		t.Fatal(err)
	}
	return u.Query().Get("state")
}
