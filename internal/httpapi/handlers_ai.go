// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/ai"
	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/features"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// The AI a system administrator connects, and the page a person starts with it (spec 127, CR4).

const (
	aiWritePath = "/api/v1/ai/write"
	// aiStreamTime is how long a stream may last: longer than the longest answer of an AI and the
	// making of its page, and past the limits that hold for every other request.
	aiStreamTime = 3 * time.Minute
	// aiKeepAlive is how often a stream says something while the AI is silent, so no proxy closes it.
	aiKeepAlive = 15 * time.Second
	// pageReadScope is what a token needs as well when a request names pages (spec 129, D140).
	pageReadScope = "page:read"
)

func (s *Server) registerAIRoutes() {
	r := s.router
	on := func(next http.HandlerFunc) http.HandlerFunc {
		return s.experimental(features.ExperimentalAI, next)
	}
	r.HandleFunc("GET /api/v1/admin/ai-connection", Permission(identity.PermSystemAdministrator), on(s.handleAIConnection))
	// The address decides where the text of people goes and the key what it costs, so a change is a
	// system administrator's with a fresh login and, in the handler, a second factor (D86).
	system := Sensitive(Permission(identity.PermSystemAdministrator))
	r.HandleFunc("PUT /api/v1/admin/ai-connection", system, on(s.handleAIConnectionSave))
	r.HandleFunc("DELETE /api/v1/admin/ai-connection", system, on(s.handleAIConnectionRemove))
	r.HandleFunc("PUT /api/v1/admin/ai-connection/switch", system, on(s.handleAIConnectionSwitch))
	r.HandleFunc("POST /api/v1/admin/ai-connection/check",
		SessionOnly(Permission(identity.PermSystemAdministrator)), on(s.handleAIConnectionCheck))

	r.HandleFunc("GET /api/v1/ai", Authenticated(), on(s.handleAI))
	// A person agrees for themselves, in their own session: never a token or an assistant (D87).
	r.HandleFunc("PUT /api/v1/ai/acceptance", SessionOnly(Authenticated()), on(s.handleAIAcceptance))
	// The module asks for page.create in the space, and to view each chosen page.
	r.HandleFunc("POST "+aiWritePath, Authenticated(), on(s.handleAIWrite))
}

func (s *Server) handleAIConnection(w http.ResponseWriter, r *http.Request) {
	v, err := s.deps.AI.Overview(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) handleAIConnectionSave(w http.ResponseWriter, r *http.Request) {
	var in confirmed[ai.Change]
	if err := decodeConfirmed(w, r, &in); err != nil {
		badBody(w, err)
		return
	}
	if !s.confirmSecondFactor(w, r, in.Code) {
		return
	}
	v, err := s.deps.AI.Save(r.Context(), s.caller(r), in.Change)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) handleAIConnectionRemove(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Code string `json:"code"`
	}
	if !body(w, r, &in) || !s.confirmSecondFactor(w, r, in.Code) {
		return
	}
	if err := s.deps.AI.Remove(r.Context(), s.caller(r)); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAIConnectionSwitch(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Enabled bool `json:"enabled"`
	}
	if !body(w, r, &in) {
		return
	}
	v, err := s.deps.AI.Switch(r.Context(), s.caller(r), in.Enabled)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) handleAIConnectionCheck(w http.ResponseWriter, r *http.Request) {
	v, err := s.deps.AI.Check(r.Context(), s.caller(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) handleAI(w http.ResponseWriter, r *http.Request) {
	v, err := s.deps.AI.StatusFor(r.Context(), s.caller(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) handleAIAcceptance(w http.ResponseWriter, r *http.Request) {
	var in struct {
		NoticeID uuid.UUID `json:"notice_id"`
	}
	if !body(w, r, &in) {
		return
	}
	if err := s.deps.AI.Accept(r.Context(), s.caller(r), in.NoticeID); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// The states of the entry in the create menu (spec 127, D95).
const (
	aiMenuNone    = "none"
	aiMenuConnect = "connect"
	aiMenuWrite   = "write"
)

// aiMenu is what the create menu shows a person of the AI.
type aiMenu struct {
	State string `json:"state"`
	Name  string `json:"name,omitempty"`
}

// aiMenuFor says which entry a person sees. While no AI is on, or its part is off, a system
// administrator is asked to connect one; nobody else sees an entry that leads nowhere.
func (s *Server) aiMenuFor(r *http.Request, permissions []string) (aiMenu, error) {
	none := aiMenu{State: aiMenuNone}
	if slices.Contains(permissions, identity.PermSystemAdministrator) {
		none.State = aiMenuConnect
	}
	on, err := s.deps.Features.ExperimentalOn(r.Context(), s.deps.Pool, features.ExperimentalAI)
	if err != nil || !on {
		return none, err
	}
	offer, err := s.deps.AI.OfferFor(r.Context(), s.caller(r))
	switch {
	case err != nil:
		return aiMenu{}, err
	case offer.Name != "":
		return aiMenu{State: aiMenuWrite, Name: offer.Name}, nil
	case offer.NoneIsOn:
		return none, nil
	}
	return aiMenu{State: aiMenuNone}, nil
}

// handleAIWrite streams what the AI writes as server-sent events: started, text for each piece, and
// then done with the new page or error with why there is none. Every refusal before anything was
// sent to the AI is an ordinary answer.
func (s *Server) handleAIWrite(w http.ResponseWriter, r *http.Request) {
	var in ai.Request
	if !body(w, r, &in) {
		return
	}
	if p := PrincipalFrom(r.Context()); len(in.Pages) > 0 && p.ViaToken && !p.Holds(pageReadScope) {
		s.refuseScope(w, r, p, pageReadScope)
		return
	}
	ctx, stop := context.WithCancel(r.Context())
	defer stop()
	stream := &aiStream{w: w, r: r, control: http.NewResponseController(w)}
	// Also after a panic: the server takes the response back, and a comment must not go to it.
	defer stream.end()
	page, err := s.deps.AI.Write(ctx, s.caller(r), in, stream)
	if !stream.end() {
		s.fail(w, r, err)
		return
	}
	if err != nil {
		s.sendAIError(stream, r, err)
		return
	}
	// An error here is a person who left: the page is made and is in their drafts.
	_ = stream.send("done", map[string]any{"page_id": page.ID, "space_id": page.SpaceID, "title": page.Title})
}

// sendAIError ends a stream with the reason in words, and logs what is not expected.
func (s *Server) sendAIError(stream *aiStream, r *http.Request, err error) {
	code, message := "internal", "Something went wrong. No page was made."
	var failure ai.Failure
	if e, ok := apperr.As(err); ok {
		code, message = e.Code, e.Message
	} else if errors.As(err, &failure) {
		code, message = string(failure), failure.Message()
	} else {
		s.deps.Log.Error("a request to the AI failed", "error", logText(err.Error()), "request_id", RequestIDFrom(r.Context()))
	}
	// An error here is a person who left, such as after Stop.
	_ = stream.send("error", map[string]any{"code": code, "message": message})
}

// aiStream writes the events of one request, and a comment while the AI is silent.
type aiStream struct {
	w       http.ResponseWriter
	r       *http.Request
	control *http.ResponseController

	mu    sync.Mutex
	quiet chan struct{}
	hush  sync.Once
	beats sync.WaitGroup
}

// Started opens the stream, right before the request goes to the AI.
func (a *aiStream) Started(cut []uuid.UUID) error {
	if err := giveTime(a.w, a.r, aiStreamTime); err != nil {
		return err
	}
	h := a.w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	// Proxies that gather an answer before they pass it on read this header.
	h.Set("X-Accel-Buffering", "no")
	a.w.WriteHeader(http.StatusOK)
	a.quiet = make(chan struct{})
	a.beats.Add(1)
	go a.keepAlive()
	return a.send("started", map[string]any{"cut_pages": cut})
}

// Text gives one piece of the answer on.
func (a *aiStream) Text(piece string) error { return a.send("text", map[string]any{"text": piece}) }

func (a *aiStream) send(event string, data any) error {
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	return a.write("event: " + event + "\ndata: " + string(raw) + "\n\n")
}

func (a *aiStream) write(text string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, err := a.w.Write([]byte(text)); err != nil {
		return err
	}
	// A call through MCP gathers the whole answer and cannot flush; it reads the same events.
	if err := a.control.Flush(); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return err
	}
	return nil
}

func (a *aiStream) keepAlive() {
	defer a.beats.Done()
	tick := time.NewTicker(aiKeepAlive)
	defer tick.Stop()
	for {
		select {
		case <-a.quiet:
			return
		case <-tick.C:
			if a.write(": still writing\n\n") != nil {
				return // the person left; the end of their request stops the AI
			}
		}
	}
}

// end stops the comments, once however often it is called, and says whether the stream was opened.
func (a *aiStream) end() bool {
	if a.quiet == nil {
		return false
	}
	a.hush.Do(func() { close(a.quiet) })
	a.beats.Wait()
	return true
}
