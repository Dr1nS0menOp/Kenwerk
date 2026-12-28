// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/kenwerk/kenwerk/internal/config"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

// Spec 105, wave SG6, sections 4.9 and 5: the server applies decisions to the text people type
// together. A stand-in takes the place of the editing service here. It keeps to the protocol of the
// real one, whose own tests are in collab/.

// heldState is what the stand-in keeps as the state of a draft, in place of a Yjs document.
type heldState struct {
	Title    string          `json:"title"`
	Base     int             `json:"base"`
	Document json.RawMessage `json:"document"`
	Replaced bool            `json:"replaced"`
}

// editingService is the stand-in. The hooks let a test come in between.
type editingService struct {
	t   *testing.T
	api string
	mu  sync.Mutex
	// editing says that somebody is in the document.
	editing bool
	// tooMuch says that every replace is more work than the service does in one go.
	tooMuch bool
	// afterRead runs once a draft was read, and beforeStore may change what goes back to the API.
	afterRead   func()
	beforeStore func(body map[string]any)
	// replaced holds every replace that was asked, and answers what the API said to each store.
	replaced []map[string]any
	answers  []string
}

func (s *editingService) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) != 3 || r.Header.Get("Authorization") != "Bearer "+collabToken {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	var answer map[string]any
	if parts[2] == "replace" {
		answer = map[string]any{"kind": "replaced", "result": s.replace(parts[1], body)}
	} else {
		answer = s.read(parts[1])
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(answer)
}

func (s *editingService) call(method, page, query string, body any) (int, []byte) {
	raw, _ := json.Marshal(body)
	req, _ := http.NewRequest(method, s.api+"/collab/documents/"+page+query, bytes.NewReader(raw)) //nolint:gosec // G704: the server this test started
	req.Header.Set("Authorization", "Bearer "+collabToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req) //nolint:gosec // G704: the server this test started
	if err != nil {
		s.t.Errorf("the service cannot reach the API: %v", err)
		return 0, nil
	}
	defer func() { _ = resp.Body.Close() }()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, out
}

// load gives the stored state, whether there is one, and its mark.
func (s *editingService) load(page string) (heldState, bool, string) {
	status, raw := s.call("GET", page, "?hidden=true", nil)
	var held heldState
	if status == http.StatusOK {
		if err := json.Unmarshal(raw, &held); err != nil {
			s.t.Errorf("state: %v", err)
		}
	}
	mark := sha256.Sum256(raw)
	return held, status == http.StatusOK, hex.EncodeToString(mark[:])
}

func (s *editingService) read(page string) map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.editing {
		return map[string]any{"kind": "shared_draft", "editing": true}
	}
	held, found, mark := s.load(page)
	answer := map[string]any{"kind": "shared_draft", "editing": false, "state": "none", "mark": mark, "title": held.Title, "base": held.Base,
		"document": map[string]any{"type": "doc", "content": []any{}}}
	if found {
		answer["state"], answer["document"] = "present", held.Document
	}
	if hook := s.afterRead; hook != nil {
		s.afterRead = nil
		hook()
	}
	return answer
}

func (s *editingService) replace(page string, asked map[string]any) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.replaced = append(s.replaced, asked)
	if s.editing {
		return "being_edited"
	}
	if s.tooMuch {
		return "too_much"
	}
	held, found, mark := s.load(page)
	if mark != asked["mark"] {
		return "changed"
	}
	held.Document, _ = json.Marshal(asked["document"])
	if base, takesOver := asked["base"].(float64); takesOver {
		held.Base, held.Title, held.Replaced = int(base), asked["title"].(string), found
	}
	body := held.body()
	body["decision"] = asked["decision"]
	if s.beforeStore != nil {
		s.beforeStore(body)
	}
	status, out := s.call("PUT", page, "", body)
	s.answers = append(s.answers, string(out))
	return storeResult(status, string(out))
}

// storeResult is what the service makes of the answer of the API to a store of a decision.
func storeResult(status int, answer string) string {
	switch {
	case status < 300:
		return "done"
	case status == http.StatusUnprocessableEntity:
		return "refused"
	case status == http.StatusForbidden || status == http.StatusNotFound:
		return "forbidden"
	case status == http.StatusConflict && strings.Contains(answer, "proposal_closed"):
		return "closed"
	case status == http.StatusConflict:
		return "changed"
	}
	return "failed"
}

func (h heldState) body() map[string]any {
	state, _ := json.Marshal(h)
	return map[string]any{"state": base64.StdEncoding.EncodeToString(state), "title": h.Title, "document": h.Document, "base": h.Base, "authors": []string{}}
}

// newTogether is an installation whose service can decide.
func newTogether(t *testing.T) (installation, *editingService) {
	t.Helper()
	return togetherOn(t, testutil.Database(t), func(*config.Config) {})
}

// togetherOn is newTogether on a database, with a change to the settings of the one with the service.
func togetherOn(t *testing.T, tdb testutil.TestDB, change func(*config.Config)) (installation, *editingService) {
	t.Helper()
	service := &editingService{t: t}
	server := httptest.NewServer(service)
	t.Cleanup(server.Close)
	dir := t.TempDir()
	without := newEnvOn(t, tdb, func(c *config.Config) { c.DataDir = dir }, slog.New(slog.DiscardHandler))
	with := newEnvOn(t, tdb, func(c *config.Config) {
		c.DataDir, c.CollabURL, c.CollabToken = dir, server.URL, collabToken
		change(c)
	}, slog.New(slog.DiscardHandler))
	service.api = with.srv.URL
	i := installation{turns: turnsOn(without), with: with, without: without}
	i.owner, i.anna, i.bruno, i.reader = i.owner.at(with), i.anna.at(with), i.bruno.at(with), i.reader.at(with)
	return i, service
}

// typed is what people typed together, stored by the service.
func (s *editingService) typed(page string, doc map[string]any, base int, authors ...string) {
	s.t.Helper()
	raw, _ := json.Marshal(doc)
	body := heldState{Title: "Page", Base: base, Document: raw}.body()
	body["authors"] = authors
	if status, out := s.call("PUT", page, "", body); status != http.StatusNoContent {
		s.t.Fatalf("store: %d %s", status, out)
	}
}

// typedTwo is a page whose shared draft holds two proposals of anna.
func typedTwo(t *testing.T) (installation, *editingService) {
	t.Helper()
	i, service := newTogether(t)
	service.typed(i.page, proposing(added(proposalID(1), i.anna.id), added(proposalID(2), i.anna.id)), 1, i.anna.id)
	return i, service
}

// draftText is the stored text of the shared draft.
func (i installation) draftText() string {
	i.e.t.Helper()
	var text string
	if err := i.e.app.Pool().QueryRow(i.e.t.Context(), "SELECT document::text FROM collab_documents WHERE page_id = $1", i.page).Scan(&text); err != nil {
		i.e.t.Fatal(err)
	}
	return text
}

func (i installation) refusesDecision(u *user, body map[string]any, status int, code string) {
	i.e.t.Helper()
	got, out := u.do("POST", decisionsPath(i.page), body)
	wantRefusal(i.e.t, got, out, status, code)
}

func TestTheServerDecidesInTheTextTypedTogether(t *testing.T) {
	i, _ := typedTwo(t)
	got := i.bruno.ok("POST", decisionsPath(i.page), asking([]string{proposalID(1)}, []string{proposalID(2)}, nil))
	wantCounted(t, got, "accepted", 1)
	wantCounted(t, got, "rejected", 1)
	i.wantState(proposalID(1), "accepted")
	i.wantState(proposalID(2), "rejected")
	if text := i.draftText(); !strings.Contains(text, "word01") || strings.Contains(text, "word02") || strings.Contains(text, "proposedInsertion") {
		t.Fatalf("draft: %s", text)
	}
	i.e.wantRows(2, "SELECT count(*) FROM page_proposals WHERE page_id = $1 AND decided_by = $2", i.page, i.bruno.id)
	i.e.wantRows(1, "SELECT count(*) FROM collab_documents WHERE page_id = $1 AND $2 = ANY(authors)", i.page, i.bruno.id)
	if details := i.e.auditDetails("proposal.accepted")[0]; details["applied_by"] != "server" {
		t.Fatalf("event: %v", details)
	}
	i.e.wantRows(1, "SELECT count(*) FROM outbox_events WHERE type = 'proposal.decided'")
	i.wantVersions(1)
}

func TestWhileSomebodyEditsTheServerDecidesNothing(t *testing.T) {
	i, service := typedTwo(t)
	body := asking([]string{proposalID(1)}, nil, nil)
	service.editing = true
	i.refusesDecision(i.bruno, body, http.StatusConflict, "being_edited")
	service.editing = false
	service.afterRead = func() { service.editing = true }
	i.refusesDecision(i.bruno, body, http.StatusConflict, "being_edited")
	i.wantState(proposalID(1), "open")
}

func TestADecisionThatIsTooMuchForTheServiceSaysSoAndIsNotRepeated(t *testing.T) {
	i, service := typedTwo(t)
	service.tooMuch = true
	i.refusesDecision(i.bruno, asking([]string{proposalID(1)}, nil, nil), http.StatusConflict, "too_much_at_once")
	i.wantState(proposalID(1), "open")
	if len(service.replaced) != 1 {
		t.Fatalf("%d replaces, want 1", len(service.replaced))
	}
}

func TestADecisionIsMadeOnceMoreWhenTheTextChangedUnderIt(t *testing.T) {
	i, service := typedTwo(t)
	more := func(words string) func() {
		doc := proposing(added(proposalID(1), i.anna.id), added(proposalID(2), i.anna.id))
		doc["content"] = append(doc["content"].([]any), para(words)["content"].([]any)...)
		return func() { service.typed(i.page, doc, 1, i.anna.id) }
	}
	service.afterRead = more("Typed meanwhile.")
	i.bruno.ok("POST", decisionsPath(i.page), asking([]string{proposalID(1)}, nil, nil))
	if text := i.draftText(); !strings.Contains(text, "Typed meanwhile.") || len(service.replaced) != 2 {
		t.Fatalf("%d replaces, draft: %s", len(service.replaced), text)
	}
	// Twice is enough: somebody is at work on the page.
	service.afterRead = func() {
		more("Again.")()
		service.afterRead = more("And again.")
	}
	i.refusesDecision(i.bruno, asking([]string{proposalID(2)}, nil, nil), http.StatusConflict, "being_edited")
	i.wantState(proposalID(2), "open")
}

func TestOneClosedProposalStopsTheWholeDecision(t *testing.T) {
	i, service := typedTwo(t)
	i.bruno.ok("POST", decisionsPath(i.page), asking(nil, []string{proposalID(1)}, nil))
	i.refusesDecision(i.bruno, asking([]string{proposalID(2), proposalID(1)}, nil, nil), http.StatusConflict, "proposal_closed")
	// Also when it closed after the server looked.
	service.beforeStore = func(map[string]any) {
		if _, err := i.e.app.Pool().Exec(t.Context(), "UPDATE page_proposals SET state = 'closed' WHERE id = $1", proposalID(2)); err != nil {
			t.Error(err)
		}
	}
	before := i.draftText()
	i.refusesDecision(i.bruno, asking([]string{proposalID(2)}, nil, nil), http.StatusConflict, "proposal_closed")
	if i.draftText() != before || i.e.auditActions("proposal.accepted") != 0 {
		t.Fatal("a refused decision left something behind")
	}
}

func TestTheRightToDecideIsThatOfTheMomentOfTheStore(t *testing.T) {
	for name, end := range map[string]struct {
		change func(i installation)
		status int
		code   string
	}{
		"the right to edit ended":     {func(i installation) { i.owner.grant(i.space, "user", i.bruno.id, permissions.TemplateViewer) }, http.StatusForbidden, "forbidden"},
		"suggest mode was turned off": {func(i installation) { setSuggestMode(admin(i.with), false) }, http.StatusNotFound, "experimental_off"},
	} {
		t.Run(name, func(t *testing.T) {
			i, service := typedTwo(t)
			before := i.draftText()
			service.beforeStore = func(map[string]any) { end.change(i) }
			i.refusesDecision(i.bruno, asking([]string{proposalID(1)}, nil, nil), end.status, end.code)
			i.wantState(proposalID(1), "open")
			if i.draftText() != before {
				t.Fatal("the text changed for someone who may no longer decide")
			}
		})
	}
}

// The store of the service has no credential, so the limit has to travel with the decision.
func TestACredentialDecidesOnlyInsideItsSpaces(t *testing.T) {
	i, service := typedTwo(t)
	secret := i.bruno.ok("POST", "/api/v1/me/tokens", map[string]any{"name": "script", "scopes": []string{"read", "write"},
		"spaces": []string{i.space}})["secret"].(string)
	other, _ := i.owner.space("ELS")
	body := `{"accept":["` + proposalID(1) + `"]}`
	service.beforeStore = func(map[string]any) {
		if _, err := i.e.app.Pool().Exec(t.Context(), "UPDATE pages SET space_id = $2 WHERE id = $1", i.page, other); err != nil {
			t.Error(err)
		}
		i.owner.grant(other, "user", i.bruno.id, permissions.TemplateEditor)
	}
	if status, out := i.with.bearer("POST", decisionsPath(i.page), secret, body); status == http.StatusOK {
		t.Fatalf("decided outside the spaces of the credential: %s", out)
	}
	i.wantState(proposalID(1), "open")
}

func TestASealedDecisionHoldsForOneTextOfOnePage(t *testing.T) {
	i, service := typedTwo(t)
	other := i.owner.page(i.space, nil, "Other", "x")
	body := asking([]string{proposalID(1)}, nil, nil)
	for name, change := range map[string]func(store map[string]any){
		"another text": func(store map[string]any) {
			store["document"] = proposing(added(proposalID(2), i.anna.id), added(proposalID(1), i.anna.id))
		},
		"a changed seal": func(store map[string]any) {
			sealed := store["decision"].(string)
			store["decision"] = sealed[:len(sealed)-8] + "AAAAAAAA"
		},
		"no seal at all": func(store map[string]any) { store["decision"] = "decided" },
	} {
		service.beforeStore = change
		i.refusesDecision(i.bruno, body, http.StatusServiceUnavailable, "editing_service_unreachable")
		i.wantState(proposalID(1), "open")
		if last := service.answers[len(service.answers)-1]; !strings.Contains(last, "invalid_input") {
			t.Errorf("%s: %s", name, last)
		}
	}
	service.beforeStore = func(store map[string]any) {
		if status, out := service.call("PUT", other, "", store); status != http.StatusBadRequest {
			t.Errorf("a decision about one page was taken for another: %d %s", status, out)
		}
	}
	i.bruno.ok("POST", decisionsPath(i.page), body)
}

func TestTheHashOfATextDoesNotDependOnTheOrderOfItsFields(t *testing.T) {
	i, service := typedTwo(t)
	service.beforeStore = func(store map[string]any) {
		var doc any
		if err := json.Unmarshal(store["document"].(json.RawMessage), &doc); err != nil {
			t.Error(err)
		}
		store["document"] = doc // a map is written in the order of its keys
	}
	i.bruno.ok("POST", decisionsPath(i.page), asking([]string{proposalID(1)}, nil, nil))
}

// A service that is away, older, or answers anything else is one that cannot be used.
func TestAServiceThatCannotDecideIsSaidToBeUnreachable(t *testing.T) {
	for name, answer := range map[string]http.HandlerFunc{
		"an older service": func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("Welcome to Hocuspocus!")) },
		"no such address":  func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) },
		"another shape":    func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"state":"none"}`)) },
		"no connection": func(w http.ResponseWriter, _ *http.Request) {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				_ = conn.Close()
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			service := httptest.NewServer(answer)
			t.Cleanup(service.Close)
			p := turnsOn(newEnvWith(t, func(c *config.Config) { c.CollabURL, c.CollabToken = service.URL, collabToken }))
			status, out := p.bruno.do("POST", decisionsPath(p.page), asking([]string{proposalID(1)}, nil, nil))
			wantRefusal(t, status, out, http.StatusServiceUnavailable, "editing_service_unreachable")
		})
	}
}

func TestTheServerFillsTheSharedDraftFromProposalsSharedBefore(t *testing.T) {
	i, service := newTogether(t)
	i.share(i.anna.at(i.without), sharing(1, 0, proposing(added(proposalID(1), i.anna.id), added(proposalID(2), i.anna.id))))
	i.bruno.ok("POST", decisionsPath(i.page), asking([]string{proposalID(1)}, nil, nil))
	i.wantState(proposalID(1), "accepted")
	i.wantState(proposalID(2), "open")
	held, found, _ := service.load(i.page)
	if !found || held.Base != 1 || held.Title != "Page" || held.Replaced || !strings.Contains(string(held.Document), "word02") {
		t.Fatalf("draft: %+v %s", held, held.Document)
	}
	if generation, text := i.sharedText(i.bruno); generation != 2 || text != "null" {
		t.Fatalf("there are two texts: generation %d, %s", generation, text)
	}
}

func TestTheServerReplacesADraftThatOnlyRepeatsAVersion(t *testing.T) {
	i, service := newTogether(t)
	service.typed(i.page, para("Start. "), 1, i.bruno.id)
	i.share(i.anna.at(i.without), sharing(1, 0, proposing(added(proposalID(1), i.anna.id))))
	i.bruno.ok("POST", decisionsPath(i.page), asking([]string{proposalID(1)}, nil, nil))
	held, _, _ := service.load(i.page)
	if !held.Replaced || !strings.Contains(string(held.Document), "word01") {
		t.Fatalf("the stored draft was not replaced: %+v %s", held, held.Document)
	}
}

func TestADecisionOnProposalsSharedBeforeHoldsForTheirGeneration(t *testing.T) {
	i, service := newTogether(t)
	i.share(i.anna.at(i.without), sharing(1, 0, proposing(added(proposalID(1), i.anna.id))))
	service.beforeStore = func(map[string]any) {
		service.beforeStore = nil
		if _, err := i.e.app.Pool().Exec(t.Context(), "UPDATE page_proposal_texts SET generation = generation + 1 WHERE page_id = $1", i.page); err != nil {
			t.Error(err)
		}
	}
	i.bruno.ok("POST", decisionsPath(i.page), asking([]string{proposalID(1)}, nil, nil))
	if len(service.answers) != 2 || !strings.Contains(service.answers[0], "text_changed") {
		t.Fatalf("answers: %v", service.answers)
	}
}

func TestAProposalOfTheOtherTextIsNotDecided(t *testing.T) {
	i, service := newTogether(t)
	i.share(i.anna.at(i.without), sharing(1, 0, proposing(added(proposalID(1), i.anna.id))))
	service.typed(i.page, proposing(added(proposalID(2), i.bruno.id)), 1, i.bruno.id)
	i.refusesDecision(i.bruno, asking([]string{proposalID(1), proposalID(2)}, nil, nil), http.StatusConflict, "not_in_the_text")
	i.wantState(proposalID(2), "open")
	// "all" is what the text people work on holds.
	wantCounted(t, i.bruno.ok("POST", decisionsPath(i.page), map[string]any{"accept": "all"}), "accepted", 1)
	i.wantState(proposalID(1), "open")
}

func TestAllIsEveryOpenProposalThatIsNotNamed(t *testing.T) {
	i, service := newTogether(t)
	service.typed(i.page, proposing(added(proposalID(1), i.anna.id), added(proposalID(2), i.anna.id), added(proposalID(3), i.bruno.id),
		added(proposalID(4), i.bruno.id)), 1, i.anna.id, i.bruno.id)
	path := decisionsPath(i.page)
	for name, body := range map[string]map[string]any{
		"two lists":             {"accept": "all", "reject": "all"},
		"an author without all": {"accept": []string{proposalID(1)}, "author_id": i.anna.id},
		"another word":          {"accept": "every"},
		"reported by an editor": {"accept": "all", "applied": true},
	} {
		if status, out := i.owner.do("POST", path, body); status != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, status, out)
		}
	}
	got := i.owner.ok("POST", path, map[string]any{"accept": "all", "reject": []string{proposalID(1)}, "author_id": i.anna.id})
	wantCounted(t, got, "accepted", 1)
	wantCounted(t, got, "rejected", 1)
	i.wantState(proposalID(2), "accepted")
	i.wantState(proposalID(3), "open")
	// Nobody withdraws for someone else, so "all" of a withdrawal is one's own.
	wantCounted(t, i.anna.ok("POST", path, map[string]any{"withdraw": "all"}), "withdrawn", 0)
	wantCounted(t, i.bruno.ok("POST", path, map[string]any{"withdraw": "all"}), "withdrawn", 2)
}

func TestTheServerDecidesOverADecisionABrowserReported(t *testing.T) {
	i, _ := typedTwo(t)
	i.anna.ok("POST", decisionsPath(i.page), reported([]string{proposalID(1)}, nil, nil))
	i.bruno.ok("POST", decisionsPath(i.page), asking(nil, []string{proposalID(1)}, nil))
	i.wantState(proposalID(1), "rejected")
	replaced, ok := i.e.auditDetails("proposal.rejected")[0]["replaced_reports"].(map[string]any)
	if !ok || replaced["count"] != float64(1) {
		t.Fatalf("event: %v", i.e.auditDetails("proposal.rejected"))
	}
}

// A store the service gave up on must not be kept later: people may be in the old text by then.
func TestADecisionThatWaitedTooLongIsNotKept(t *testing.T) {
	i, service := typedTwo(t)
	hold, err := i.e.app.Pool().Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hold.Rollback(t.Context()) }()
	before := i.draftText()
	service.beforeStore = func(map[string]any) {
		if _, err := hold.Exec(t.Context(), "SELECT 1 FROM page_proposals WHERE id = $1 FOR UPDATE", proposalID(1)); err != nil {
			t.Error(err)
		}
	}
	i.refusesDecision(i.bruno, asking([]string{proposalID(1)}, nil, nil), http.StatusServiceUnavailable, "editing_service_unreachable")
	if !strings.Contains(service.answers[0], "decision_too_late") {
		t.Fatalf("the store answered %s", service.answers[0])
	}
	if err := hold.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	i.wantState(proposalID(1), "open")
	if i.draftText() != before {
		t.Fatal("the store was kept after all")
	}
}

func TestDecisionsByTheServerCountAsHeavyWorkAndReportsDoNot(t *testing.T) {
	service := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(service.Close)
	p := turnsOn(newEnvWith(t, func(c *config.Config) {
		c.CollabURL, c.CollabToken = service.URL, collabToken
		c.RequestLimits.HeavyPerMinute = 2
	}))
	path := decisionsPath(p.page)
	for range 5 {
		p.bruno.ok("POST", path, reported([]string{proposalID(1)}, nil, nil))
	}
	for range 2 {
		p.bruno.want(http.StatusServiceUnavailable, "POST", path, asking([]string{proposalID(1)}, nil, nil))
	}
	p.bruno.want(http.StatusTooManyRequests, "POST", path, asking([]string{proposalID(1)}, nil, nil))
	p.anna.want(http.StatusServiceUnavailable, "POST", path, asking([]string{proposalID(1)}, nil, nil))
}
