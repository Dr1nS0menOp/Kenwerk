// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/config"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/officedocs"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

func TestTheEngineListenerAnswersNothingWhileNoEngineIsInForce(t *testing.T) {
	w := newOfficeWorld(t)
	f := w.open(w.editor)
	w.app.Office().UseEngine(nil)
	for _, method := range []string{"GET", "POST", "DELETE"} {
		for _, suffix := range []string{"", "/contents"} {
			got := w.send(method, f.uri(suffix), f.signed(suffix), nil)
			if got.status != 404 || got.body != "" || got.header.Get("Allow") != "" {
				t.Errorf("%s %s without an engine: %d %q", method, suffix, got.status, got.body)
			}
		}
	}
	if _, err := w.tryOpen(w.editor, w.file, 0); errorKindOf(err) != http.StatusNotFound {
		t.Fatalf("a file opened without an engine: %v", err)
	}
}

func TestOnlyTheEngineListenerHasTheRoutesOfTheEngine(t *testing.T) {
	w := newOfficeWorld(t)
	f := w.open(w.editor)
	for _, r := range w.app.Routes() {
		if strings.Contains(r.Pattern, "/wopi") {
			t.Errorf("the listener for people has %s", r.Pattern)
		}
	}
	req, _ := http.NewRequest("GET", w.srv.URL+f.uri(""), nil)
	req.Header = f.signed("")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode == 200 && strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
		t.Errorf("the listener for people answered a call of the engine: %d", resp.StatusCode)
	}
	for _, path := range []string{"/", "/api/v1/me", "/livez", "/metrics"} {
		if got := w.send("GET", path, http.Header{}, nil); got.status != 404 {
			t.Errorf("the listener of the engine answers %s: %d", path, got.status)
		}
	}
	expectMCPForPeopleOnly(t, w)
}

// expectMCPForPeopleOnly posts to /mcp on both listeners. /mcp takes only POST, so a GET would
// prove nothing.
func expectMCPForPeopleOnly(t *testing.T, w *officeWorld) {
	t.Helper()
	if got := w.send("POST", "/mcp", http.Header{}, strings.NewReader("{}")); got.status != 404 {
		t.Errorf("the listener of the engine answers POST /mcp: %d", got.status)
	}
	resp, err := http.Post(w.srv.URL+"/mcp", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode == 404 {
		t.Error("the listener for people does not serve POST /mcp")
	}
}

func TestEveryRouteOfTheEngineTakesOnlyItsCalls(t *testing.T) {
	w := newOfficeWorld(t)
	routes := w.app.EngineRoutes()
	if len(routes) != 4 {
		t.Fatalf("%d routes, want 4", len(routes))
	}
	for _, r := range routes {
		if r.Access.String() != "wopi-token" {
			t.Errorf("%s is open to %s", r.Pattern, r.Access)
		}
		method, path, _ := strings.Cut(r.Pattern, " ")
		if got := w.send(method, strings.ReplaceAll(path, "{file}", uuid.NewString()), http.Header{}, nil); got.status != 401 {
			t.Errorf("%s without a token: %d", r.Pattern, got.status)
		}
	}
}

func TestTheEngineLearnsWhatItNeedsOfAFileAndReadsIt(t *testing.T) {
	w := newOfficeWorld(t)
	f := w.open(w.editor)
	info := f.info()
	wantStatus(t, "CheckFileInfo", info, 200)
	stored := w.scalar(`SELECT to_char(created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') FROM attachment_versions WHERE attachment_id = $1`, w.file)
	for name, want := range map[string]any{
		"BaseFileName": "plan.docx", "OwnerId": w.owner.id, "UserId": w.editor.id, "UserFriendlyName": "Test editor@example.com",
		"Size": 5.0, "Version": "1", "LastModifiedTime": stored, "UserCanWrite": true, "UserCanNotWriteRelative": true,
		"SupportsLocks": true, "SupportsGetLock": true, "SupportsUpdate": true, "SupportsExtendedLockLength": true, "PostMessageOrigin": "http://localhost",
	} {
		if got := info.field(t, name); got != want {
			t.Errorf("%s is %v, want %v", name, got, want)
		}
	}
	read := f.read()
	if read.status != 200 || read.body != "first" || read.header.Get("X-WOPI-ItemVersion") != "1" || read.header.Get("Content-Type") != "application/octet-stream" {
		t.Fatalf("GetFile: %d %q %v", read.status, read.body, read.header)
	}
	if w.count("SELECT count(*) FROM office_tokens WHERE joined_at IS NOT NULL") != 1 {
		t.Fatal("the person was not noted as someone who took part")
	}
}

func TestACallTheEngineDidNotMakeIsRefused(t *testing.T) {
	w := newOfficeWorld(t)
	f := w.open(w.editor)
	address := engineHost + f.uri("")
	unsigned := http.Header{}
	byHost := w.engine.Sign(f.token, w.listener.URL+f.uri(""), time.Now())
	for name, h := range map[string]http.Header{
		"no proof":                        unsigned,
		"a proof of twenty minutes ago":   w.engine.Sign(f.token, address, time.Now().Add(-21*time.Minute)),
		"a proof for another token":       w.engine.Sign("other", address, time.Now()),
		"a proof for reading the file":    f.signed("/contents"),
		"a proof for the host it came to": byHost,
	} {
		if got := w.send("GET", f.uri(""), h, nil); got.status != 401 || got.body != "" {
			t.Errorf("%s: %d %q", name, got.status, got.body)
		}
	}
	if n := w.refusals("not_proved"); n != 5 {
		t.Fatalf("%d refusals recorded, want 5", n)
	}
}

func TestAStrangerCannotMakeKenwerkCallTheEngine(t *testing.T) {
	w := newOfficeWorld(t)
	f := w.open(w.editor)
	before := w.engine.Asked()
	stranger := f
	stranger.token = strings.Repeat("A", len(f.token))
	w.wantRefused("a token nobody made", w.send("GET", stranger.uri(""), http.Header{}, nil), 401, "token_unknown")
	twice := f.uri("") + "&access_token=" + stranger.token
	if got := w.send("GET", twice, w.engine.Sign(f.token, engineHost+twice, time.Now()), nil); got.status != 401 {
		t.Fatalf("a call with two tokens: %d", got.status)
	}
	if w.engine.Asked() != before {
		t.Fatal("a call without a token made Kenwerk ask the engine for its keys")
	}
}

func TestAnExpiredTokenIsRefused(t *testing.T) {
	w := newOfficeWorld(t)
	f := w.open(w.editor)
	w.sql("UPDATE office_tokens SET expires_at = now()")
	w.wantRefused("an expired token", f.info(), 401, "token_expired")
}

func TestATokenReachesNoFileButItsOwn(t *testing.T) {
	w := newOfficeWorld(t)
	other := w.openAt(w.owner, w.owner.file(w.page, "other.docx", "other"), 0)
	f := w.open(w.editor)
	f.name = other.name
	w.wantRefused("a token on another file", f.read(), 404, "other_file")
	f.name = uuid.NewString()
	wantStatus(t, "a token on a file that does not exist", f.read(), 404)
}

func TestATokenEndsWithTheLoginThatMadeIt(t *testing.T) {
	for name, end := range map[string]func(w *officeWorld){
		"a logout":             func(w *officeWorld) { w.editor.want(204, "POST", "/api/v1/auth/logout", nil) },
		"a login that ran out": func(w *officeWorld) { w.sql("UPDATE sessions SET expires_at = now() WHERE user_id = $1", w.editor.id) },
		"a login past its limit": func(w *officeWorld) {
			w.sql("UPDATE sessions SET created_at = now() - interval '25 hours' WHERE user_id = $1", w.editor.id)
		},
		"a second factor to give": func(w *officeWorld) {
			w.sql("UPDATE sessions SET needs_second_factor = true WHERE user_id = $1", w.editor.id)
		},
		"an account shut": func(w *officeWorld) { w.sql("UPDATE users SET status = 'disabled' WHERE id = $1", w.editor.id) },
		// The row of a login never changes hands; the check stands for a mistake in the code around it.
		"someone else's login": func(w *officeWorld) {
			w.sql("UPDATE sessions SET user_id = $2 WHERE user_id = $1", w.editor.id, w.viewer.id)
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newOfficeWorld(t)
			f := w.open(w.editor)
			wantStatus(t, "before it", f.info(), 200)
			end(w)
			w.wantRefused(name, f.info(), 401, "login_ended")
		})
	}
}

func TestAPersonWhoMayNoLongerViewThePageLosesTheFileAtOnce(t *testing.T) {
	w := newOfficeWorld(t)
	f := w.open(w.editor)
	w.owner.restrict(w.page, "view", w.owner.id)
	w.wantRefused("reading after the right went", f.read(), 404, "no_view_right")
	wantStatus(t, "CheckFileInfo after the right went", f.info(), 404)
	wantStatus(t, "saving after the right went", f.save("", "", "stolen"), 404)
	if w.content() != "first" {
		t.Fatal("the file changed")
	}
}

func TestAPersonWhoMayNoLongerEditThePageOnlyReadsIt(t *testing.T) {
	w := newOfficeWorld(t)
	f := w.open(w.editor)
	stamp := f.stamp()
	w.owner.restrict(w.page, "edit", w.owner.id)
	if info := f.info(); info.status != 200 || info.field(t, "UserCanWrite") != false {
		t.Fatalf("the engine is told %d %s", info.status, info.body)
	}
	w.wantRefused("saving after the right went", f.save("", stamp, "changed"), 401, "no_edit_right")
	wantStatus(t, "a lock after the right went", f.lockCall("LOCK", "a"), 401)
	if w.versions() != 1 {
		t.Fatal("a version was added")
	}
}

func TestEditingTakesTheRightToAddFilesToo(t *testing.T) {
	w := newOfficeWorld(t)
	for _, missing := range []string{permissions.AttachmentAdd, permissions.PageEdit} {
		rights := slices.DeleteFunc(slices.Clone(permissions.Templates[permissions.TemplateEditor]), func(p string) bool { return p == missing })
		grantExactly(w.owner, w.space, w.editor.id, rights...)
		if f := w.open(w.editor); f.opened.Mode != officedocs.ModeView {
			t.Errorf("someone without %s opens to %s", missing, f.opened.Mode)
		}
	}
}

func TestATokenToViewNeverChangesTheFile(t *testing.T) {
	w := newOfficeWorld(t)
	f := w.open(w.viewer)
	if f.opened.Mode != officedocs.ModeView {
		t.Fatalf("a viewer opens to %s", f.opened.Mode)
	}
	// The right to edit arrives later, but the token was made to view.
	w.owner.grant(w.space, "user", w.viewer.id, "editor")
	if info := f.info(); info.field(t, "UserCanWrite") != false {
		t.Fatalf("the engine is told %s", info.body)
	}
	removals := w.queuedRemovals()
	w.wantRefused("saving with a token to view", f.save("", f.stamp(), "changed"), 401, "view_token")
	if w.queuedRemovals() != removals {
		t.Fatal("the body of a save that may not be was stored first")
	}
	for _, override := range []string{"LOCK", "UNLOCK", "REFRESH_LOCK"} {
		wantStatus(t, override+" with a token to view", f.lockCall(override, "a"), 401)
	}
	wantStatus(t, "UNLOCK_AND_RELOCK with a token to view", f.lockCall("UNLOCK_AND_RELOCK", "a", "X-WOPI-OldLock", "a"), 401)
	if w.versions() != 1 || w.count("SELECT count(*) FROM office_sessions WHERE lock_value IS NOT NULL") != 0 {
		t.Fatal("the file or its lock changed")
	}
}

func TestANewKeyOfTheEngineStopsNobody(t *testing.T) {
	w := newOfficeWorld(t)
	f := w.open(w.editor)
	w.engine.ReplaceKey()
	wantStatus(t, "a call signed with the new key", f.info(), 200)
}

func TestRefusedCallsCannotFillTheAuditLog(t *testing.T) {
	logs := &lockedBuffer{}
	w := officeWorldLogging(t, logs, func(*config.Config) {})
	f := w.open(w.editor)
	stranger := f
	stranger.token = strings.Repeat("A", len(f.token))
	for range 15 {
		wantStatus(t, "a stranger", w.send("GET", stranger.uri(""), http.Header{}, nil), 401)
	}
	if n := w.refusals("token_unknown"); n != 10 {
		t.Fatalf("15 calls of a stranger left %d events, want 10", n)
	}
	// Anyone can send these without end, so the log says once a minute that there are more.
	if n := strings.Count(logs.String(), "too many this minute"); n != 1 {
		t.Fatalf("the log tells %d times of the 5 calls the audit log does not have", n)
	}
	w.wantRefused("a known token after the flood", w.send("GET", f.uri(""), http.Header{}, nil), 401, "not_proved")
}

// One person, or an engine with the token of one, cannot hide what happens with the token of another.
func TestTheRefusalsOfOnePersonHideNobodyElse(t *testing.T) {
	logs := &lockedBuffer{}
	w := officeWorldLogging(t, logs, func(*config.Config) {})
	f, other := w.open(w.editor), w.open(w.owner)
	for range 13 {
		wantStatus(t, "a call without a proof", w.send("GET", f.uri(""), http.Header{}, nil), 401)
	}
	if n := w.refusals("not_proved"); n != 10 {
		t.Fatalf("13 calls of one person left %d events, want 10", n)
	}
	if n := strings.Count(logs.String(), "too many this minute"); n != 3 {
		t.Errorf("the log holds %d of the 3 calls of a known person past the limit", n)
	}
	for _, want := range []string{w.editor.id, w.file} {
		if !strings.Contains(logAfter(logs.String(), "too many this minute"), want) {
			t.Errorf("the log of a call past the limit does not name %s", want)
		}
	}
	wantStatus(t, "the call of another person", w.send("GET", other.uri(""), http.Header{}, nil), 401)
	if n := w.refusals("not_proved"); n != 11 {
		t.Fatal("the refusal of another person is missing")
	}
	// The node writes what it left out, at the latest when it stops.
	_, stop := serveUntil(t, w.env)
	stop()
	left := w.refusalEvents("more_this_minute")
	if len(left) != 1 || left[0].ActorID != w.editor.id || left[0].Details["more"] != 3.0 {
		t.Fatalf("the audit log tells of what it left out: %+v", left)
	}
}

// logAfter is the last line of a log that holds text.
func logAfter(log, text string) string {
	line := ""
	for l := range strings.Lines(log) {
		if strings.Contains(l, text) {
			line = l
		}
	}
	return line
}

func TestARefusedCallIsRecordedWithTheNameItTried(t *testing.T) {
	w := newOfficeWorld(t)
	f := w.open(w.editor)
	f.name = uuid.NewString()
	wantStatus(t, "a token on another file", f.read(), 404)
	event := w.lastAudit("office.call_refused", w.file)
	if event.ActorID != w.editor.id || event.Details["file"] != f.name {
		t.Fatalf("the audit log holds %+v", event)
	}
}

// No proxy stands before the listener of the engine, so what a caller writes about its address is a lie.
func TestACallOfTheEngineIsRecordedUnderTheAddressItCameFrom(t *testing.T) {
	w := officeWorldOn(newEnvWith(t, func(c *config.Config) {
		c.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}
	}))
	f := w.open(w.editor)
	h := http.Header{}
	h.Set("X-Forwarded-For", "203.0.113.7")
	w.wantRefused("a call without a proof", w.send("GET", f.uri(""), h, nil), 401, "not_proved")
	if ip := w.refusalEvents("not_proved")[0].IP; ip != "127.0.0.1" {
		t.Fatalf("the audit log says the call came from %q", ip)
	}
}

func TestATokenOfTheEngineIsInNoLogAuditOrTable(t *testing.T) {
	logs := &lockedBuffer{}
	w := officeWorldLogging(t, logs, func(*config.Config) {})
	f := w.open(w.editor)
	wantStatus(t, "saving", f.save("", f.stamp(), "second"), 200)
	wantStatus(t, "a refused call", w.send("GET", f.uri(""), http.Header{}, nil), 401)
	if strings.Contains(logs.String(), f.token) {
		t.Error("the log holds a token")
	}
	if w.count("SELECT count(*) FROM audit_events e WHERE e::text LIKE '%' || $1 || '%'", f.token) != 0 {
		t.Error("the audit log holds a token")
	}
	if w.count("SELECT count(*) FROM office_tokens k WHERE k::text LIKE '%' || $1 || '%'", f.token) != 0 {
		t.Error("the table of tokens holds one as it is")
	}
}

func TestAnAPITokenOpensNoFileInTheEngine(t *testing.T) {
	w := newOfficeWorld(t)
	for name, change := range map[string]func(p *identity.Principal){
		"an API token":         func(p *identity.Principal) { p.ViaToken = true },
		"no login":             func(p *identity.Principal) { p.SessionID = uuid.Nil },
		"half a login":         func(p *identity.Principal) { p.NeedsSecondFactor = true },
		"a login that is gone": func(p *identity.Principal) { p.SessionID = uuid.New() },
		"someone else's login": func(p *identity.Principal) { p.SessionID = w.viewer.principal().SessionID },
	} {
		p := w.editor.principal()
		change(&p)
		if _, err := w.app.Office().Open(context.Background(), p, identity.RequestMeta{}, officedocs.OpenRequest{AttachmentID: uuid.MustParse(w.file)}); errorKindOf(err) != http.StatusNotFound {
			t.Errorf("%s: %v", name, err)
		}
	}
	if w.count("SELECT count(*) FROM office_tokens") != 0 {
		t.Fatal("a token was made")
	}
}
