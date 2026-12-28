// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/pages"
)

// Request is what a person asks: what to write, the pages to base it on, and where the page goes.
type Request struct {
	SpaceID  uuid.UUID   `json:"space_id"`
	ParentID *uuid.UUID  `json:"parent_id"`
	Request  string      `json:"request"`
	Pages    []uuid.UUID `json:"pages"`
}

// Listener hears a request while it runs. Started comes once, right before the request is sent, with
// the pages that are not sent whole; Text comes for each piece. An error of either ends the request.
type Listener interface {
	Started(cut []uuid.UUID) error
	Text(piece string) error
}

func (r Request) clean() (Request, error) {
	r.Request = strings.TrimSpace(r.Request)
	if r.Request == "" || !utf8.ValidString(r.Request) || strings.Contains(r.Request, "\x00") || utf8.RuneCountInString(r.Request) > maxRequestRunes {
		return r, apperr.Invalid("Say in 1 to 4000 characters what to write.")
	}
	distinct := []uuid.UUID{}
	for _, id := range r.Pages {
		if !slices.Contains(distinct, id) {
			distinct = append(distinct, id)
		}
	}
	if len(distinct) > maxPages {
		return r, apperr.Invalid("Choose at most 5 pages.")
	}
	r.Pages = distinct
	return r, nil
}

// running is one request on its way.
type running struct {
	id      uuid.UUID
	c       identity.Caller
	conn    Connection
	in      Request
	started time.Time
	sent    int
	got     answer
	// went says that the request was handed to the provider, so it counts for the day.
	went bool
}

// Write sends a request to the AI, gives its answer to the listener as it comes, and makes an
// unpublished page of it when it is whole. A failure of the AI is a Failure; every other refusal is
// given before anything was sent. Ending ctx stops the call to the AI (D97).
func (s *Service) Write(ctx context.Context, c identity.Caller, in Request, to Listener) (pages.Page, error) {
	in, err := in.clean()
	if err != nil {
		return pages.Page{}, err
	}
	conn, err := s.usable(ctx, c)
	if err != nil {
		return pages.Page{}, err
	}
	accepted, err := s.accepted(ctx, c.UserID, conn)
	if err != nil {
		return pages.Page{}, err
	}
	if !accepted {
		return pages.Page{}, errNotAccepted
	}
	if err := s.o.Pages.MayWriteHere(ctx, c, in.SpaceID, in.ParentID); err != nil {
		return pages.Page{}, err
	}
	provider, err := s.provider(conn, s.timeout)
	if err != nil {
		return pages.Page{}, err
	}
	id, err := s.reserve(ctx, c.UserID, conn)
	if err != nil {
		return pages.Page{}, err
	}
	r := &running{id: id, c: c, conn: conn, in: in, started: time.Now()}
	defer s.release(ctx, r)
	prompt, cut, err := s.gather(ctx, r)
	if err != nil {
		return pages.Page{}, err
	}
	return s.send(ctx, r, provider, prompt, cut, to)
}

// release frees the place of a request when it ended, also when its person left. One that never went
// out does not count for the day.
func (s *Service) release(ctx context.Context, r *running) {
	closing, cancel := context.WithTimeout(context.WithoutCancel(ctx), closingTimeout)
	defer cancel()
	free := s.giveBack
	if r.went {
		free = s.leavePlace
	}
	if err := free(closing, r.id); err != nil {
		// The person has their answer or their refusal; the place frees itself after placeHeld.
		s.o.Log.Error("ai: the place of a request was not freed", "error", err, "ai_request_id", r.id)
	}
}

// gather reads the chosen pages as the person may read them at this moment, right before they are
// sent, and records the request (D89, D94). One page that cannot be read refuses all.
func (s *Service) gather(ctx context.Context, r *running) (Prompt, []uuid.UUID, error) {
	chosen := make([]source, 0, len(r.in.Pages))
	for _, id := range r.in.Pages {
		text, err := s.o.Pages.TextToSend(ctx, r.c, id)
		if err != nil {
			return Prompt{}, nil, err
		}
		chosen = append(chosen, source{id: id, title: text.Title, text: text.Markdown})
	}
	sources, cut := material(chosen)
	prompt := promptOf(r.in.Request, sources)
	r.sent = utf8.RuneCountInString(prompt.Text)
	return prompt, cut, audit.RecordStandalone(ctx, s.pool, r.event(ActionRequestStarted, nil))
}

// send makes the one call and stores what came of it.
func (s *Service) send(ctx context.Context, r *running, provider Provider, prompt Prompt, cut []uuid.UUID, to Listener) (pages.Page, error) {
	page, err := s.answered(ctx, r, provider, prompt, cut, to)
	if err == nil {
		return page, nil
	}
	outcome := "failed"
	var failure Failure
	if errors.As(err, &failure) {
		outcome = string(failure)
	}
	closing, cancel := context.WithTimeout(context.WithoutCancel(ctx), closingTimeout)
	defer cancel()
	if recorded := audit.RecordStandalone(closing, s.pool, r.event(ActionRequest, map[string]any{"outcome": outcome})); recorded != nil {
		// The person hears why there is no page; that the audit log misses its end is for the operator.
		s.o.Log.Error("ai: the outcome of a request is not in the audit log", "error", recorded, "ai_request_id", r.id,
			"outcome", outcome)
	}
	return pages.Page{}, err
}

func (s *Service) answered(ctx context.Context, r *running, provider Provider, prompt Prompt, cut []uuid.UUID, to Listener) (pages.Page, error) {
	if err := to.Started(cut); err != nil {
		return pages.Page{}, FailStopped
	}
	r.went = true
	call, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	if _, err := provider.Write(call, prompt, func(piece string) error {
		piece, err := r.got.add(piece)
		if err != nil {
			return err
		}
		if to.Text(piece) != nil {
			return FailStopped // whoever listened is gone
		}
		return nil
	}); err != nil {
		return pages.Page{}, err
	}
	title, doc, err := s.convert(ctx, r)
	if err != nil {
		return pages.Page{}, err
	}
	page, err := s.o.Pages.AddWritten(ctx, r.c, pages.Written{SpaceID: r.in.SpaceID, ParentID: r.in.ParentID, Title: title, Document: doc, With: r.conn.Name},
		func(tx pgx.Tx, p pages.Page) error {
			_, err := audit.Record(ctx, tx, r.event(ActionRequest, map[string]any{"outcome": "page_made", "page_id": p.ID}))
			return err
		})
	if err != nil && errors.Is(ctx.Err(), context.Canceled) {
		return pages.Page{}, FailStopped
	}
	return page, err
}

// convert makes a page of the answer in one of the places for Markdown, so answers and pastes together
// never fill every core. It waits a while for one: the answer cost a request and was read already.
func (s *Service) convert(ctx context.Context, r *running) (string, document.Node, error) {
	wait, cancel := context.WithTimeout(ctx, s.convertWait)
	defer cancel()
	select {
	case s.o.MarkdownPlaces <- struct{}{}:
		defer func() { <-s.o.MarkdownPlaces }()
	case <-wait.Done():
		if ctx.Err() != nil {
			return "", document.Node{}, FailStopped
		}
		return "", document.Node{}, apperr.Busy("Too much text is being converted right now, so no page was made of this answer.")
	}
	return pageOf(r.got.text.String(), r.in.Request)
}

// event is an audit event of a request: ids and counts, never text (PLT-188).
func (r *running) event(action string, more map[string]any) audit.Event {
	details := map[string]any{"connection_id": r.conn.ID, "host": hostOf(r.conn), "page_ids": r.in.Pages, "characters_sent": r.sent}
	if action == ActionRequest {
		details["characters_received"] = r.got.runes
		details["milliseconds"] = time.Since(r.started).Milliseconds()
	}
	for key, value := range more {
		details[key] = value
	}
	return r.c.Event(action, "ai_request", r.id.String(), r.in.SpaceID.String(), details)
}
