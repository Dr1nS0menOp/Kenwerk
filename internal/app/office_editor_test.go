// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kenwerk/kenwerk/internal/config"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

// Whether people can use the office editor (spec 126, wave OF3): the engine must answer with its
// keys, reach every node that serves people, and prove a call.

const editorStateRoute = "/api/v1/admin/office-editor/state"

// editorWorld is an installation with an engine set in its environment.
type editorWorld struct {
	*env
	engine *testutil.OfficeEngine
	root   *user
}

func newEditorWorld(t *testing.T) *editorWorld {
	t.Helper()
	engine := testutil.NewOfficeEngine(t)
	e := newEnvWith(t, func(c *config.Config) {
		c.OfficeEditorURL = engine.URL().String()
		c.OfficeEditorPublicURL = &url.URL{Scheme: "https", Host: "edit.example.com"}
		c.WOPIURL = parsed(t, engineHost)
	})
	listener := httptest.NewServer(e.app.EngineHandler())
	t.Cleanup(listener.Close)
	engine.ReachKenwerkAt(listener.URL)
	w := &editorWorld{env: e, engine: engine, root: admin(e)}
	w.readEngine()
	return w
}

func parsed(t *testing.T, address string) *url.URL {
	t.Helper()
	u, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// readEngine has the node ask its engine what it offers. One that does not answer is a case too.
func (w *editorWorld) readEngine() { _ = w.app.Office().ReadEngine(context.Background()) }

// beat is the heartbeat of the node, whose listener a test serves itself.
func (w *editorWorld) beat() {
	w.t.Helper()
	if err := w.app.RegisterNode(context.Background()); err != nil {
		w.t.Fatal(err)
	}
	w.sql("UPDATE nodes SET office_listener = 'listening' WHERE office_listener = 'off' AND role <> 'worker'")
}

// check runs the worker's task twice with a heartbeat between, as a minute would.
func (w *editorWorld) check() {
	w.t.Helper()
	w.runTask("check-office-editor")
	w.beat()
	w.runTask("check-office-editor")
}

// anotherNode adds a live node that says state about its listener.
func (w *editorWorld) anotherNode(role, state string) {
	w.t.Helper()
	w.sql(`INSERT INTO nodes (id, role, version, max_migration, office_listener) VALUES (gen_random_uuid(), $1, 'x', 9999, $2)`, role, state)
}

func (w *editorWorld) wantState(state, reason string) {
	w.t.Helper()
	got := w.root.ok("GET", editorStateRoute, nil)
	if got["state"] != state || got["reason"] != reason {
		w.t.Fatalf("the office editor is %v because of %q, want %s because of %q", got["state"], got["reason"], state, reason)
	}
}

func (w *editorWorld) wantOffered(offered bool) {
	w.t.Helper()
	if got := w.root.ok("GET", "/api/v1/system/capabilities", nil)["office_documents"]; got != offered {
		w.t.Fatalf("office documents are offered: %v, want %v", got, offered)
	}
}

func TestWithoutAnOfficeEditorNothingIsOffered(t *testing.T) {
	w := &editorWorld{env: newEnv(t)}
	w.root = admin(w.env)
	w.turnOfficeOn()
	w.check()
	w.wantState("not_set", "")
	w.wantOffered(false)
	if n := w.scalar("SELECT count(*)::text FROM helper_health"); n != "0" {
		t.Fatalf("%s helpers are kept for an installation without any", n)
	}
}

func TestTheOfficeEditorIsReadyAfterItAnsweredAndProvedACall(t *testing.T) {
	w := newEditorWorld(t)
	w.turnOfficeOn()
	w.wantState("waiting", "not_checked")
	w.wantOffered(false)
	w.beat()
	w.runTask("check-office-editor")
	w.wantState("waiting", "engine_does_not_call")
	w.beat()
	w.runTask("check-office-editor")
	w.wantState("ready", "")
	w.wantOffered(true)
	if n := w.auditActions("office.call_refused"); n != 0 {
		t.Fatalf("the check left %d refused calls in the audit log", n)
	}
	w.runTask("check-helpers")
	w.wantState("ready", "")
	w.turnOfficeOff()
	w.wantOffered(false)
}

func TestTheOfficeEditorIsNotReadyWhileSomethingIsMissing(t *testing.T) {
	const list = `<wopi-discovery><net-zone name="external-http"><app name="writer">
		<action name="edit" ext="docx" urlsrc="http://e/office-engine/browser/0123abcd/cool.html?"/></app></net-zone>`
	for name, c := range map[string]struct {
		reason string
		breaks func(w *editorWorld)
	}{
		"the engine answers with an error": {"unreachable", func(w *editorWorld) {
			w.engine.AnswerWith(func(rw http.ResponseWriter, _ *http.Request) { rw.WriteHeader(http.StatusBadGateway) })
		}},
		"the engine lists no key": {"no_proof_key", func(w *editorWorld) {
			w.engine.AnswerWith(func(rw http.ResponseWriter, _ *http.Request) { _, _ = rw.Write([]byte(list + `</wopi-discovery>`)) })
		}},
		"the engine cannot reach Kenwerk":        {"engine_does_not_call", func(w *editorWorld) { w.engine.ReachKenwerkAt("") }},
		"the engine signs with another key":      {"engine_does_not_call", func(w *editorWorld) { w.engine.ForgeCalls() }},
		"the listener of another node is down":   {"listener_down", func(w *editorWorld) { w.anotherNode("api", "down") }},
		"a node of the release before runs":      {"listener_down", func(w *editorWorld) { w.anotherNode("all", "") }},
		"another node does not know its engine":  {"engine_unknown_on_a_node", func(w *editorWorld) { w.anotherNode("api", "engine_unknown") }},
		"the last call of the engine is too old": {"engine_does_not_call", func(w *editorWorld) { w.engine.ReachKenwerkAt(""); w.oldCall() }},
	} {
		t.Run(name, func(t *testing.T) {
			w := newEditorWorld(t)
			c.breaks(w)
			w.check()
			w.wantState("waiting", c.reason)
		})
	}
}

// oldCall adds a node that got its last call long ago.
func (w *editorWorld) oldCall() {
	w.t.Helper()
	w.anotherNode("api", "listening")
	w.sql("UPDATE nodes SET office_called_at = now() - interval '10 minutes'")
}

func TestAWorkerNeedsNoListenerForTheOfficeEditor(t *testing.T) {
	w := newEditorWorld(t)
	w.anotherNode("worker", "off")
	w.check()
	w.wantState("ready", "")
}

func TestAnEngineThatEditsOnlySomeKindsIsNotReady(t *testing.T) {
	w := newEditorWorld(t)
	list := httptest.NewRecorder()
	w.engine.ListPages(list)
	fewer := strings.Replace(list.Body.String(), `ext="xlsx"`, `ext="other"`, 1)
	w.engine.AnswerWith(func(rw http.ResponseWriter, _ *http.Request) { _, _ = rw.Write([]byte(fewer)) })
	w.check()
	w.wantState("waiting", "missing_types")
}

func TestAnOfficeEditorThatStopsIsNoLongerOffered(t *testing.T) {
	w := newEditorWorld(t)
	w.turnOfficeOn()
	w.check()
	w.wantOffered(true)
	w.sql("UPDATE helper_health SET checked_at = now() - interval '4 minutes'")
	w.wantState("not_answering", "not_checked")
	w.wantOffered(false)
	w.engine.AnswerWith(func(rw http.ResponseWriter, _ *http.Request) { rw.WriteHeader(http.StatusBadGateway) })
	w.runTask("check-office-editor")
	w.wantState("not_answering", "unreachable")
	w.wantOffered(false)
}

// An editor that is being set up is no helper that is down; one that was ready and stopped is.
func TestAnOfficeEditorCountsAsDownOnlyAfterItWasReady(t *testing.T) {
	w := newEditorWorld(t)
	wantDown := func(down bool) {
		t.Helper()
		if out := w.root.want(200, "GET", "/api/v1/admin/attention", nil); strings.Contains(out, "helpers_down") != down {
			t.Errorf("a helper is down: want %v in %s", down, out)
		}
		if out := w.root.want(200, "GET", "/api/v1/admin/system", nil); strings.Contains(out, `"name":"office_editor"`) != down {
			t.Errorf("the system screen lists the editor: want %v in %s", down, out)
		}
	}
	works := httptest.NewRecorder()
	w.engine.ListPages(works)
	fails := func(rw http.ResponseWriter, _ *http.Request) { rw.WriteHeader(http.StatusBadGateway) }
	w.engine.AnswerWith(fails)
	w.check()
	w.wantState("waiting", "unreachable")
	wantDown(false)
	w.engine.AnswerWith(func(rw http.ResponseWriter, _ *http.Request) { _, _ = rw.Write(works.Body.Bytes()) })
	w.check()
	w.wantState("ready", "")
	w.engine.AnswerWith(fails)
	w.sql("UPDATE helper_health SET checked_at = now() - interval '2 minutes'")
	w.runTask("check-office-editor")
	w.wantState("not_answering", "unreachable")
	wantDown(true)
}

// A call without a proof is a stranger's, whatever file it names: it counts for nothing and is in
// the audit log.
func TestACallThatIsNotProvedDoesNotCountForTheCheck(t *testing.T) {
	w := newEditorWorld(t)
	rec := httptest.NewRecorder()
	w.app.EngineHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/wopi/files/check?access_token=x", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("answered %d", rec.Code)
	}
	if _, called := w.app.Office().LastProvedCall(); called {
		t.Fatal("a call without a proof counts")
	}
	if n := w.auditActions("office.call_refused"); n != 1 {
		t.Fatalf("%d refused calls in the audit log, want 1", n)
	}
}

func TestOnlyAnAdministratorSeesTheStateOfTheOfficeEditor(t *testing.T) {
	w := newEditorWorld(t)
	_, _, viewer, _ := w.team("OFF")
	viewer.want(http.StatusForbidden, "GET", editorStateRoute, nil)
}

// storeEditor writes an engine at a typed address into the database, as saving it would.
func (e *env) storeEditor(address string) {
	e.t.Helper()
	e.sql(`INSERT INTO connections (id, office_editor_engine, office_editor_placement, office_editor_url, office_editor_public_url)
		VALUES (true, 'collabora', 'server', $1, 'https://edit.example.com')
		ON CONFLICT (id) DO UPDATE SET office_editor_url = $1, updated_at = clock_timestamp()`, address)
}

func TestAStoredOfficeEditorReachesOnlyAllowedAddresses(t *testing.T) {
	engine := testutil.NewOfficeEngine(t)
	w := &editorWorld{env: newEnv(t), engine: engine}
	w.root = admin(w.env)
	w.storeEditor(engine.URL().String())
	reread(t, w.app)
	w.check()
	w.wantState("waiting", "unreachable")
	if engine.Asked() != 0 {
		t.Fatalf("an engine on this machine was asked %d times", engine.Asked())
	}
}

func TestARedirectOfTheOfficeEditorIsNotFollowed(t *testing.T) {
	engine := testutil.NewOfficeEngine(t)
	var followed atomic.Int32
	elsewhere := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { followed.Add(1) }))
	t.Cleanup(elsewhere.Close)
	engine.AnswerWith(func(rw http.ResponseWriter, r *http.Request) { http.Redirect(rw, r, elsewhere.URL, http.StatusFound) })
	e, _ := privateEnv(t)
	w := &editorWorld{env: e, engine: engine, root: admin(e)}
	w.storeEditor(engine.URL().String())
	reread(t, w.app)
	w.check()
	w.wantState("waiting", "unreachable")
	if engine.Asked() == 0 || followed.Load() != 0 {
		t.Fatalf("the engine was asked %d times and its redirect followed %d times", engine.Asked(), followed.Load())
	}
}

func TestEveryNodeFollowsTheOfficeEditorAndKeepsWhatItKnows(t *testing.T) {
	e, cfg := privateEnv(t)
	other := otherNode(t, cfg)
	w := &editorWorld{env: e, engine: testutil.NewOfficeEngine(t), root: admin(e)}
	w.storeEditor(w.engine.URL().String())
	if other.Office().HasEngine() {
		t.Fatal("the other node knew before it read again")
	}
	reread(t, other)
	if err := other.Office().ReadEngine(context.Background()); err != nil || !other.Office().KnowsEngine() {
		t.Fatalf("the other node does not know the engine: %v", err)
	}
	e.sql("UPDATE connections SET drawing_url = 'https://draw.example.com', updated_at = clock_timestamp()")
	reread(t, other)
	if !other.Office().KnowsEngine() {
		t.Fatal("a change of another connection made the node forget its engine")
	}
	e.sql(`UPDATE connections SET office_editor_engine = '', office_editor_placement = '', office_editor_url = '',
		office_editor_public_url = '', updated_at = clock_timestamp()`)
	reread(t, other)
	if other.Office().HasEngine() {
		t.Fatal("the other node still uses an engine that was turned off")
	}
}

func TestACheckOfTheEngineBeforeCountsForNoOther(t *testing.T) {
	w := newEditorWorld(t)
	w.check()
	w.wantState("ready", "")
	w.sql("UPDATE helper_health SET address = 'http://another-engine:9980'")
	w.wantState("waiting", "not_checked")
	w.engine.AnswerWith(func(rw http.ResponseWriter, _ *http.Request) { rw.WriteHeader(http.StatusBadGateway) })
	w.runTask("check-office-editor")
	w.wantState("waiting", "unreachable")
}
