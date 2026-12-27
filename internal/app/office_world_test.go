// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/config"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/officedocs"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

// engineHost is where the stand-in engine believes it reaches Kenwerk. It signs this address, while
// the listener of a test has another one, so a check that believed the Host of a call would fail.
const engineHost = "http://kenwerk.engine:8081"

// officeWorld is an installation with a stand-in engine in force and an office file on a page.
type officeWorld struct {
	*env
	engine                *testutil.OfficeEngine
	listener              *httptest.Server
	owner, editor, viewer *user
	space, page, file     string
}

func newOfficeWorld(t *testing.T) *officeWorld {
	t.Helper()
	return officeWorldOn(newEnv(t))
}

func officeWorldOn(e *env) *officeWorld {
	e.t.Helper()
	w := engineOn(e)
	w.owner, w.editor, w.viewer, w.space = e.team("OFF")
	w.page = w.owner.page(w.space, nil, "Plans", "x")
	w.file = w.owner.file(w.page, "plan.docx", "first")
	return w
}

// engineOn puts a stand-in engine in force on an installation, without a file to open.
func engineOn(e *env) *officeWorld {
	e.t.Helper()
	w := &officeWorld{env: e, engine: testutil.NewOfficeEngine(e.t), listener: httptest.NewServer(e.app.EngineHandler())}
	e.t.Cleanup(w.listener.Close)
	host, err := url.Parse(engineHost)
	if err != nil {
		e.t.Fatal(err)
	}
	adapter := officedocs.NewWOPI(w.engine.URL(), host)
	if err := adapter.Discover(context.Background()); err != nil {
		e.t.Fatal(err)
	}
	e.app.Office().UseEngine(adapter)
	return w
}

// principal is the login u has now.
func (u *user) principal() identity.Principal {
	u.e.t.Helper()
	id := uuid.MustParse(u.e.scalar("SELECT id::text FROM sessions WHERE user_id = $1 ORDER BY created_at DESC LIMIT 1", u.id))
	p, err := u.e.app.Identity().PeekSessionByID(context.Background(), id)
	if err != nil {
		u.e.t.Fatal(err)
	}
	return p
}

// openFile is a file a person has open in the engine.
type openFile struct {
	w      *officeWorld
	token  string
	name   string
	opened officedocs.Opened
}

func (w *officeWorld) tryOpen(u *user, file string, version int) (officedocs.Opened, error) {
	w.t.Helper()
	return w.app.Office().Open(context.Background(), u.principal(), identity.RequestMeta{},
		officedocs.OpenRequest{AttachmentID: uuid.MustParse(file), Version: version})
}

func (w *officeWorld) openAt(u *user, file string, version int) openFile {
	w.t.Helper()
	opened, err := w.tryOpen(u, file, version)
	if err != nil {
		w.t.Fatal(err)
	}
	page, err := url.Parse(opened.FramePage)
	if err != nil {
		w.t.Fatal(err)
	}
	name, ok := strings.CutPrefix(page.Query().Get("WOPISrc"), engineHost+"/wopi/files/")
	if !ok {
		w.t.Fatalf("the engine is told %s", opened.FramePage)
	}
	return openFile{w: w, token: opened.Fields["access_token"], name: name, opened: opened}
}

// open opens the file of the world for u.
func (w *officeWorld) open(u *user) openFile {
	w.t.Helper()
	return w.openAt(u, w.file, 0)
}

// engineAnswer is what the engine gets back.
type engineAnswer struct {
	status int
	header http.Header
	body   string
}

func (a engineAnswer) field(t *testing.T, name string) any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(a.body), &m); err != nil {
		t.Fatalf("%v in %q", err, a.body)
	}
	return m[name]
}

// send makes a call to the listener. It fails the test only from the goroutine of the test, so the
// tests that save in another goroutine use trySend.
func (w *officeWorld) send(method, uri string, h http.Header, body io.Reader) engineAnswer {
	w.t.Helper()
	answer, err := w.trySend(method, uri, h, body)
	if err != nil {
		w.t.Fatal(err)
	}
	return answer
}

func (w *officeWorld) trySend(method, uri string, h http.Header, body io.Reader) (engineAnswer, error) {
	req, err := http.NewRequest(method, w.listener.URL+uri, body)
	if err != nil {
		return engineAnswer{}, err
	}
	req.Header = h
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return engineAnswer{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	return engineAnswer{status: resp.StatusCode, header: resp.Header, body: string(b)}, err
}

// uri is the address of a call about the file; suffix is empty or "/contents".
func (f openFile) uri(suffix string) string {
	return "/wopi/files/" + f.name + suffix + "?access_token=" + url.QueryEscape(f.token)
}

// signed makes the headers of a call the engine makes now, with headers of its own.
func (f openFile) signed(suffix string, headers ...string) http.Header {
	h := f.w.engine.Sign(f.token, engineHost+f.uri(suffix), time.Now())
	for i := 0; i+1 < len(headers); i += 2 {
		h.Set(headers[i], headers[i+1])
	}
	return h
}

func (f openFile) info() engineAnswer {
	f.w.t.Helper()
	return f.w.send("GET", f.uri(""), f.signed(""), nil)
}

func (f openFile) read() engineAnswer {
	f.w.t.Helper()
	return f.w.send("GET", f.uri("/contents"), f.signed("/contents"), nil)
}

// stamp is the time of the file as the engine is told it.
func (f openFile) stamp() string {
	f.w.t.Helper()
	info := f.info()
	if info.status != 200 {
		f.w.t.Fatalf("CheckFileInfo: %d %s", info.status, info.body)
	}
	return info.field(f.w.t, "LastModifiedTime").(string)
}

// save sends the file back under lock, as read when it had stamp; both may be empty.
func (f openFile) save(lock, stamp, content string) engineAnswer {
	f.w.t.Helper()
	return f.w.send("POST", f.uri("/contents"), f.signed("/contents", saveHeaders(lock, stamp)...), strings.NewReader(content))
}

func saveHeaders(lock, stamp string) []string {
	headers := []string{"X-WOPI-Override", "PUT"}
	if lock != "" {
		headers = append(headers, "X-WOPI-Lock", lock)
	}
	if stamp != "" {
		headers = append(headers, "X-COOL-WOPI-Timestamp", stamp)
	}
	return headers
}

// lockCall makes one of the calls about a lock.
func (f openFile) lockCall(override, lock string, more ...string) engineAnswer {
	f.w.t.Helper()
	headers := append([]string{"X-WOPI-Override", override, "X-WOPI-Lock", lock}, more...)
	return f.w.send("POST", f.uri(""), f.signed("", headers...), nil)
}

// wantStatus fails unless an answer has the status, and says what was asked.
func wantStatus(t *testing.T, what string, got engineAnswer, want int) {
	t.Helper()
	if got.status != want {
		t.Fatalf("%s: %d %s, want %d", what, got.status, got.body, want)
	}
}

// content is the file as it is now, through Kenwerk.
func (w *officeWorld) content() string {
	w.t.Helper()
	_, body := w.do(w.owner.c, "GET", contentOf(w.file), "")
	return body
}

func (w *officeWorld) versions() int {
	w.t.Helper()
	return w.count("SELECT count(*) FROM attachment_versions WHERE attachment_id = $1", w.file)
}

// refusals counts the refused calls the audit log holds for a reason.
func (e *env) refusals(reason string) int {
	e.t.Helper()
	return len(e.refusalEvents(reason))
}

func (e *env) refusalEvents(reason string) []audit.Stored {
	e.t.Helper()
	events, err := audit.List(context.Background(), e.app.Pool(), audit.Filter{Action: "office.call_refused", Limit: 500})
	if err != nil {
		e.t.Fatal(err)
	}
	return slices.DeleteFunc(events, func(ev audit.Stored) bool { return ev.Details["reason"] != reason })
}

// wantRefused fails unless a call was refused with status and nothing else, and recorded once with
// its reason.
func (w *officeWorld) wantRefused(what string, got engineAnswer, status int, reason string) {
	w.t.Helper()
	wantStatus(w.t, what, got, status)
	if got.body != "" {
		w.t.Fatalf("%s: the engine was told %q", what, got.body)
	}
	if n := w.refusals(reason); n != 1 {
		w.t.Fatalf("%s: the audit log holds %d refusals as %s, want one", what, n, reason)
	}
}

func officeWorldLogging(t *testing.T, logs io.Writer, change func(*config.Config)) *officeWorld {
	t.Helper()
	return officeWorldOn(newEnvLogging(t, change, slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))))
}
