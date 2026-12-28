// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/config"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// The AI connection and Write with it through the API (spec 127, wave CR4). The provider is a stub on
// this machine that speaks the public chat completions protocol; no test reaches a real one.

const (
	aiConnectionRoute = "/api/v1/admin/ai-connection"
	aiRoute           = "/api/v1/ai"
	aiAcceptRoute     = "/api/v1/ai/acceptance"
	aiWriteRoute      = "/api/v1/ai/write"
)

// aiStub is the provider. Its answer is one piece, then the wait of a test, then the rest.
type aiStub struct {
	srv  *httptest.Server
	mu   sync.Mutex
	sent []string
	// hold keeps the answer after its first piece until it is closed; nil answers at once.
	hold chan struct{}
	// left gets a value when the caller went away during hold.
	left chan struct{}
}

func aiPiece(text, finish string) string {
	choice := map[string]any{"index": 0, "delta": map[string]any{"content": text}, "finish_reason": nil}
	if finish != "" {
		choice["finish_reason"] = finish
	}
	b, _ := json.Marshal(map[string]any{"id": "c1", "object": "chat.completion.chunk", "model": "stub-model", "choices": []any{choice}})
	return "data: " + string(b) + "\n\n"
}

func newAIStub(t *testing.T) *aiStub {
	t.Helper()
	s := &aiStub{left: make(chan struct{}, 1)}
	s.srv = httptest.NewServer(http.HandlerFunc(s.answer))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *aiStub) answer(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	s.sent = append(s.sent, string(raw))
	hold := s.hold
	s.mu.Unlock()
	w.Header().Set("Content-Type", "text/event-stream")
	_, _ = io.WriteString(w, aiPiece("# Release plan\n\n", ""))
	w.(http.Flusher).Flush()
	if hold != nil {
		select {
		case <-hold:
		case <-r.Context().Done():
			s.left <- struct{}{}
			return
		case <-time.After(30 * time.Second):
			return
		}
	}
	_, _ = io.WriteString(w, aiPiece("First step.", "")+aiPiece("", "stop")+"data: [DONE]\n\n")
}

func (s *aiStub) holds() chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hold = make(chan struct{})
	return s.hold
}

func (s *aiStub) requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.sent...)
}

type aiWorld struct {
	t        *testing.T
	e        *env
	cfg      config.Config
	stub     *aiStub
	key      string
	root     *user
	recovery []string
	ann      *user
	space    string
}

// newAIWorld is an instance with the AI connected and on, and Ann, who accepted the notice and has a
// space of her own.
func newAIWorld(t *testing.T) *aiWorld {
	t.Helper()
	return newAIWorldWith(t, func(*config.Config) {})
}

func newAIWorldWith(t *testing.T, change func(*config.Config)) *aiWorld {
	t.Helper()
	w := &aiWorld{t: t, stub: newAIStub(t), key: randomValue(t, "key")}
	w.e = newEnvWith(t, func(c *config.Config) {
		c.OutwardAllowPrivate, c.OutwardAllowLoopbackInTests = true, true
		change(c)
		w.cfg = *c
	})
	w.root = admin(w.e)
	_, w.recovery = w.root.enrolTOTP()
	w.root.ok("PUT", aiConnectionRoute, w.change(w.code()))
	w.root.ok("PUT", aiConnectionRoute+"/switch", map[string]any{"enabled": true})
	w.ann = w.e.user("ann@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	w.space, _ = w.ann.space("ANN")
	w.accept(w.ann)
	return w
}

// code is a recovery code that was not used yet.
func (w *aiWorld) code() string {
	c := w.recovery[0]
	w.recovery = w.recovery[1:]
	return c
}

func (w *aiWorld) change(code string) map[string]any {
	return map[string]any{"kind": "openai_compatible", "name": "Scribe", "address": w.stub.srv.URL + "/v1", "model": "stub-model",
		"key": secretSet(w.key), "internal_network": true, "who": "everyone_but_guests", "groups": nil, "daily_limit": 50,
		"at_once": 4, "code": code}
}

func (w *aiWorld) accept(u *user) {
	w.t.Helper()
	u.want(http.StatusNoContent, "PUT", aiAcceptRoute, map[string]any{"notice_id": u.ok("GET", aiRoute, nil)["notice_id"]})
}

func (w *aiWorld) request(chosen ...string) map[string]any {
	if chosen == nil {
		chosen = []string{}
	}
	return map[string]any{"space_id": w.space, "parent_id": nil, "request": "Write the plan", "pages": chosen}
}

// sentIs fails unless exactly want requests reached the provider.
func (w *aiWorld) sentIs(what string, want int) {
	w.t.Helper()
	if got := len(w.stub.requests()); got != want {
		w.t.Fatalf("%s: %d request(s) reached the provider, want %d", what, got, want)
	}
}

// aiEvent is one event of the stream.
type aiEvent struct {
	name string
	data map[string]any
}

func aiEvents(t *testing.T, text string) []aiEvent {
	t.Helper()
	var out []aiEvent
	for _, block := range strings.Split(strings.TrimSpace(text), "\n\n") {
		if strings.HasPrefix(block, ":") {
			continue
		}
		name, data, ok := strings.Cut(strings.TrimPrefix(block, "event: "), "\ndata: ")
		ev := aiEvent{name: name}
		if !ok || json.Unmarshal([]byte(data), &ev.data) != nil {
			t.Fatalf("not an event: %q in %s", block, text)
		}
		out = append(out, ev)
	}
	return out
}

// written has Ann write from one page, checks the whole stream and gives the id of the new page.
func (w *aiWorld) written(chosen string) string {
	w.t.Helper()
	events := aiEvents(w.t, w.ann.want(http.StatusOK, "POST", aiWriteRoute, w.request(chosen)))
	if len(events) != 4 || events[0].name != "started" || events[1].data["text"] != "# Release plan\n\n" || events[3].name != "done" {
		w.t.Fatalf("the stream was %v", events)
	}
	return events[3].data["page_id"].(string)
}

func TestWriteWithAnAIMakesAnUnpublishedPageOnlyItsPersonSees(t *testing.T) {
	w := newAIWorld(t)
	id := w.written(w.ann.page(w.space, nil, "Budget", "Numbers of the year"))
	if sent := w.stub.requests()[0]; !strings.Contains(sent, "Write the plan") || !strings.Contains(sent, "Numbers of the year") {
		t.Fatalf("sent %s", sent)
	}
	page := w.ann.ok("GET", "/api/v1/pages/"+id, nil)
	if page["title"] != "Release plan" || page["written_with"] != "Scribe" || page["current_version"].(float64) != 0 {
		t.Fatalf("the page is %v", page)
	}
	reader := w.e.user("reader@example.com", identity.PermUseProduct)
	w.ann.grant(w.space, "user", reader.id, "viewer")
	reader.want(http.StatusNotFound, "GET", "/api/v1/pages/"+id, nil)

	draft := w.ann.ok("GET", "/api/v1/pages/"+id+"/draft", nil)
	raw, _ := json.Marshal(draft)
	if !strings.Contains(string(raw), "First step.") {
		t.Fatalf("the draft is %s", raw)
	}
	w.ann.ok("POST", "/api/v1/pages/"+id+"/publish", map[string]any{"title": "Release plan", "document": para("First step."), "base_version": 0})
	if page := w.ann.ok("GET", "/api/v1/pages/"+id, nil); page["written_with"] != nil {
		t.Fatalf("a published page still says who wrote it: %v", page["written_with"])
	}
}

func TestTheAuditLogOfAWrittenPageHoldsNoText(t *testing.T) {
	w := newAIWorld(t)
	w.written(w.ann.page(w.space, nil, "Budget", "Numbers of the year"))
	if n := w.e.auditActions("ai.request_started") + w.e.auditActions("ai.request"); n != 2 {
		t.Fatalf("%d audit event(s), want 2", n)
	}
	log := w.e.scalar("SELECT coalesce(string_agg(payload::text, ' '), '') FROM audit_entries WHERE action LIKE 'ai.%'")
	for _, text := range []string{"Write the plan", "Numbers", "First step", "Release plan"} {
		if strings.Contains(log, text) {
			t.Errorf("the audit log holds %q", text)
		}
	}
}

func TestTheFirstPieceArrivesWhileTheAIStillWritesAndStopReachesIt(t *testing.T) {
	w := newAIWorld(t)
	w.stub.holds()
	raw, _ := json.Marshal(w.request())
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.e.srv.URL+aiWriteRoute, strings.NewReader(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := w.ann.c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	lines := bufio.NewScanner(resp.Body)
	for lines.Scan() && !strings.Contains(lines.Text(), "Release plan") {
	}
	if lines.Err() != nil || !strings.Contains(lines.Text(), "Release plan") {
		t.Fatalf("the first piece did not arrive while the AI was writing: %v", lines.Err())
	}
	stop()
	select {
	case <-w.stub.left:
	case <-time.After(10 * time.Second):
		t.Fatal("the call to the provider went on after Stop")
	}
	w.eventually("the outcome of the stopped request", func() bool { return w.e.auditActions("ai.request") == 1 })
	if n := w.e.count("SELECT count(*) FROM pages WHERE written_with <> ''"); n != 0 {
		t.Fatalf("%d page(s) were made of a stopped answer", n)
	}
	w.eventually("a free place", func() bool {
		return w.e.count("SELECT count(*) FROM ai_requests WHERE running_until > clock_timestamp()") == 0
	})
}

// eventually waits for what happens after the person left.
func (w *aiWorld) eventually(what string, is func() bool) {
	w.t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if is() {
			return
		}
	}
	w.t.Fatalf("%s did not come", what)
}

func TestAPageThePersonMayNotReadIsNeverSent(t *testing.T) {
	w := newAIWorldWith(t, withDrawingService)
	owner := w.e.user("owner@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	secretSpace, _ := owner.space("SEC")
	elsewhere := owner.page(secretSpace, nil, "Merger", "Classified")
	shared, _ := owner.space("SHARED")
	owner.grant(shared, "user", w.ann.id, "viewer")
	restricted := owner.page(shared, nil, "Salaries", "Classified")
	owner.restrict(restricted, "view", owner.id)
	trashed := w.ann.page(w.space, nil, "Old", "Classified")
	w.ann.ok("DELETE", "/api/v1/pages/"+trashed, nil)
	unpublished := w.ann.ok("POST", "/api/v1/pages", map[string]any{"space_id": w.space, "title": "Classified draft"})["id"].(string)
	// Ann may read her whiteboard, but it is no text to write from.
	board := w.ann.ok("POST", "/api/v1/pages", whiteboardBody(w.space))["id"].(string)
	fine := w.ann.page(w.space, nil, "Budget", "Numbers")

	for name, id := range map[string]string{"another space": elsewhere, "restricted": restricted, "in the trash": trashed,
		"not published": unpublished, "a whiteboard": board, "unknown": "0190a000-0000-7000-8000-000000000001"} {
		out := w.ann.want(http.StatusNotFound, "POST", aiWriteRoute, w.request(fine, id))
		if strings.Contains(out, "Merger") || strings.Contains(out, "Salaries") || strings.Contains(out, "Classified") {
			t.Errorf("%s: the refusal tells of the page: %s", name, out)
		}
	}
	w.sentIs("pages that cannot be read", 0)

	// The right counts at the moment of sending, not when the page was chosen.
	open := owner.page(shared, nil, "Open", "Numbers")
	w.ann.want(http.StatusOK, "POST", aiWriteRoute, w.request(open))
	owner.restrict(open, "view", owner.id)
	w.ann.want(http.StatusNotFound, "POST", aiWriteRoute, w.request(open))
	w.sentIs("a page restricted since", 1)
}

// The rule on reading passes first and the text is read after it; here the page goes to the trash in between.
func TestAPagePutInTheTrashWhileItIsReadIsNeverSent(t *testing.T) {
	w := newAIWorld(t)
	page := w.ann.page(w.space, nil, "Old", "Classified")
	body, err := json.Marshal(w.request(page))
	if err != nil {
		t.Fatal(err)
	}
	tx, _ := w.e.holder()
	if _, err := tx.Exec(t.Context(), "LOCK TABLE page_versions IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	status := inBackground(func() int { return w.e.statusOf(w.ann, "POST", aiWriteRoute, string(body)) })
	w.e.waitForLockWaits(1)
	if _, err := tx.Exec(t.Context(), "UPDATE pages SET status = 'trashed' WHERE id = $1", page); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := <-status; got != http.StatusNotFound {
		t.Errorf("a page put in the trash meanwhile: %d, want 404", got)
	}
	w.sentIs("a page put in the trash meanwhile", 0)
}

func TestNothingLeavesWithoutTheNoticeAPlaceToWriteOrThePart(t *testing.T) {
	w := newAIWorld(t)
	bob := w.e.user("bob@example.com", identity.PermUseProduct)
	w.ann.grant(w.space, "user", bob.id, "viewer")
	mailRefusal(t, bob, http.StatusConflict, "POST", aiWriteRoute, w.request(), "ai_notice")
	w.accept(bob)
	if status, _ := bob.do("POST", aiWriteRoute, w.request()); status != http.StatusForbidden && status != http.StatusNotFound {
		t.Fatalf("a viewer wrote in the space: %d", status)
	}
	guest := w.e.userOfType("guest@example.com", identity.TypeGuest, identity.PermUseProduct)
	mailRefusal(t, guest, http.StatusNotFound, "POST", aiWriteRoute, w.request(), "ai_not_offered")
	if got := guest.ok("GET", aiRoute, nil); got["usable"] != false || got["host"] != "" {
		t.Fatalf("a guest learns of the AI: %v", got)
	}
	w.root.ok("PUT", aiConnectionRoute+"/switch", map[string]any{"enabled": false})
	mailRefusal(t, w.ann, http.StatusNotFound, "POST", aiWriteRoute, w.request(), "ai_not_offered")
	w.sentIs("refused requests", 0)
}

func TestTheAIPartStartsOffAndThenNothingAnswers(t *testing.T) {
	e := newInstalledEnv(t, func(*config.Config) {})
	root := admin(e)
	member := e.user("member@example.com", identity.PermUseProduct)
	mailRefusal(t, root, http.StatusNotFound, "GET", aiConnectionRoute, nil, "experimental_off")
	mailRefusal(t, member, http.StatusNotFound, "GET", aiRoute, nil, "experimental_off")
	mailRefusal(t, member, http.StatusNotFound, "POST", aiWriteRoute, map[string]any{}, "experimental_off")
	if got := aiMenuOf(root); got["state"] != "connect" {
		t.Errorf("a system administrator's menu: %v", got)
	}
	if got := aiMenuOf(member); got["state"] != "none" {
		t.Errorf("a member's menu: %v", got)
	}
}

func aiMenuOf(u *user) map[string]any {
	u.e.t.Helper()
	return u.ok("GET", "/api/v1/me", nil)["ai"].(map[string]any)
}

func TestTheMenuNamesTheAIOnlyToWhoMayUseIt(t *testing.T) {
	w := newAIWorld(t)
	guest := w.e.userOfType("guest@example.com", identity.TypeGuest, identity.PermUseProduct)
	if got := aiMenuOf(w.ann); got["state"] != "write" || got["name"] != "Scribe" {
		t.Errorf("a member's menu: %v", got)
	}
	if got := aiMenuOf(guest); got["state"] != "none" || got["name"] != nil {
		t.Errorf("a guest's menu: %v", got)
	}
	w.root.ok("PUT", aiConnectionRoute+"/switch", map[string]any{"enabled": false})
	if got := aiMenuOf(w.ann); got["state"] != "none" {
		t.Errorf("a member's menu while off: %v", got)
	}
	if got := aiMenuOf(w.root); got["state"] != "connect" {
		t.Errorf("a system administrator's menu while off: %v", got)
	}
}

func TestOnlyASystemAdministratorWithASecondFactorChangesTheAI(t *testing.T) {
	w := newAIWorld(t)
	clerk := w.e.user("clerk@example.com", identity.PermUseProduct, identity.PermAdministrator)
	for _, u := range []*user{clerk, w.ann} {
		u.want(http.StatusForbidden, "GET", aiConnectionRoute, nil)
		u.want(http.StatusForbidden, "PUT", aiConnectionRoute, w.change("000000"))
		u.want(http.StatusForbidden, "PUT", aiConnectionRoute+"/switch", map[string]any{"enabled": false})
		u.want(http.StatusForbidden, "POST", aiConnectionRoute+"/check", nil)
		u.want(http.StatusForbidden, "DELETE", aiConnectionRoute, map[string]any{"code": "000000"})
	}
	mailRefusal(t, w.root, http.StatusForbidden, "PUT", aiConnectionRoute, w.change(""), "second_factor_required")
	mailRefusal(t, w.root, http.StatusForbidden, "DELETE", aiConnectionRoute, map[string]any{"code": ""}, "second_factor_required")
	w.e.staleLogin(w.root)
	for method, path := range map[string]string{"PUT": aiConnectionRoute + "/switch", "DELETE": aiConnectionRoute} {
		if status, out := w.root.do(method, path, map[string]any{"enabled": false, "code": w.code()}); status != http.StatusForbidden {
			t.Errorf("%s %s with an old login: %d %s", method, path, status, out)
		}
	}
	out := w.root.want(http.StatusOK, "GET", aiConnectionRoute, nil)
	if !strings.Contains(out, `"enabled":true`) || strings.Contains(out, w.key) {
		t.Errorf("the connection is %s", out)
	}
	if got := w.root.ok("POST", aiConnectionRoute+"/check", nil); got["works"] != true || got["model"] != "stub-model" {
		t.Errorf("the check says %v", got)
	}
}

func TestATokenWritesOnlyWithTheRightScopesAndNeverAccepts(t *testing.T) {
	w := newAIWorld(t)
	page := w.ann.page(w.space, nil, "Budget", "Numbers")
	other, _ := w.ann.space("OTHER")
	outside := w.ann.page(other, nil, "Outside", "Numbers")
	token := func(spaces []string, scopes ...string) string {
		in := map[string]any{"name": "script", "scopes": scopes}
		if spaces != nil {
			in["spaces"] = spaces
		}
		return w.ann.ok("POST", "/api/v1/me/tokens", in)["secret"].(string)
	}
	body := func(chosen ...string) string { b, _ := json.Marshal(w.request(chosen...)); return string(b) }

	writer := token(nil, "page:write")
	if status, out := w.e.bearer("POST", aiWriteRoute, writer, body(page)); status != http.StatusForbidden || !strings.Contains(out, "page:read") {
		t.Fatalf("a token without page:read named a page: %d %s", status, out)
	}
	w.sentIs("a token without page:read", 0)
	w.e.bearerAnswer("a token that names no page", "POST", aiWriteRoute, writer, body(), http.StatusOK)
	w.e.bearerAnswer("a token that only reads", "POST", aiWriteRoute, token(nil, "page:read"), body(), http.StatusForbidden)

	limited := token([]string{w.space}, "page:read", "page:write")
	w.e.bearerAnswer("a page outside the token's spaces", "POST", aiWriteRoute, limited, body(outside), http.StatusNotFound)
	w.e.bearerAnswer("a page inside the token's spaces", "POST", aiWriteRoute, limited, body(page), http.StatusOK)
	w.sentIs("two requests that were allowed", 2)

	all := adminToken(w.root)
	for _, route := range []string{"PUT " + aiAcceptRoute, "POST " + aiConnectionRoute + "/check"} {
		method, path, _ := strings.Cut(route, " ")
		if out := w.e.bearerAnswer(route, method, path, all, "{}", http.StatusForbidden); !strings.Contains(out, "session_only") {
			t.Errorf("%s with a token: %s", route, out)
		}
	}
}

func TestTheAIConnectionNeverReachesThisMachine(t *testing.T) {
	e := newEnvWith(t, func(c *config.Config) { c.OutwardAllowPrivate = true })
	w := &aiWorld{t: t, e: e, stub: newAIStub(t), key: randomValue(t, "key")}
	w.root = admin(e)
	_, w.recovery = w.root.enrolTOTP()
	for _, address := range []string{w.stub.srv.URL, "http://localhost:11434/v1", "http://[::1]:11434/v1"} {
		change := w.change(w.code())
		change["address"] = address
		if status, out := w.root.do("PUT", aiConnectionRoute, change); status != http.StatusBadRequest || !strings.Contains(out, "this machine") {
			t.Errorf("%s was accepted: %d %s", address, status, out)
		}
	}
}

func TestANewMasterKeySealsTheKeyOfTheAIAgain(t *testing.T) {
	w := newAIWorld(t)
	k := &keyEnv{env: w.e, cfg: w.cfg, owner: w.ann}
	if before := k.check(false); len(before.Failures) != 0 {
		t.Fatalf("the key of the AI does not open with its own context: %+v", before.Failures)
	}
	k.newKey()
	if rep := k.resealAll(); rep.Values < 1 {
		t.Fatalf("the key of the AI was not sealed again: %+v", rep)
	}
	if after := k.check(false); !after.AllCurrent() {
		t.Fatalf("after resealing: %+v", after)
	}
	w.e.sql("DELETE FROM ai_acceptances") // they hold on to the id
	w.e.sql("UPDATE ai_connections SET id = gen_random_uuid()")
	if moved := k.check(false); len(moved.Failures) != 1 {
		t.Fatalf("a key moved to another connection must not open: %+v", moved.Failures)
	}
}

func TestAnonymisingAPersonForgetsTheirUseOfTheAI(t *testing.T) {
	w := newAIWorld(t)
	w.ann.want(http.StatusOK, "POST", aiWriteRoute, w.request())
	const rows = "SELECT (SELECT count(*) FROM ai_acceptances WHERE user_id = $1) + (SELECT count(*) FROM ai_requests WHERE user_id = $1)"
	if n := w.e.count(rows, w.ann.id); n != 2 {
		t.Fatalf("%d row(s) before, want 2", n)
	}
	w.root.ok("POST", "/api/v1/admin/users/"+w.ann.id+"/anonymise", map[string]any{"reason": "request by mail"})
	if n := w.e.count(rows, w.ann.id); n != 0 {
		t.Fatalf("%d row(s) stayed", n)
	}
}
