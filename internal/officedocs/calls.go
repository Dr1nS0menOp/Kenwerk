// SPDX-License-Identifier: Apache-2.0

package officedocs

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/attachments"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// ErrNoEngine means no engine is in force, so nothing on its listener exists.
var ErrNoEngine = errors.New("officedocs: no engine is in force")

// The reasons a call is refused, as the audit log records them.
const (
	reasonUnknownToken = "token_unknown"
	reasonExpiredToken = "token_expired"
	reasonNotProved    = "not_proved"
	reasonItemEnded    = "item_session_ended"
	reasonLoginEnded   = "login_ended"
	reasonOtherFile    = "other_file"
	reasonNoViewRight  = "no_view_right"
	reasonViewOnly     = "view_token"
	reasonNoEditRight  = "no_edit_right"
	reasonEmptyFile    = "empty_file"
)

// Refusal is a call that is not let through. The engine is told the status and nothing else; the
// reason is for the audit log.
type Refusal struct {
	Status int
	Reason string
	// cause says why a proof failed, for the server's log.
	cause error
}

func (r *Refusal) Error() string { return "officedocs: call refused: " + r.Reason }

func refused(status int, reason string) *Refusal { return &Refusal{Status: status, Reason: reason} }

// Call is a call of the engine that passed every check. Only Authenticate makes one, so what takes a
// Call cannot be reached without them.
type Call struct {
	token  token
	person identity.User
	caller identity.Caller
	file   attachments.StoredVersion
}

// Authenticate checks a call of the engine: the token, the proof, the login behind the token, the
// file and the right to view it now. The token comes first, so a stranger can never make Kenwerk
// call the engine for its keys.
func (s *Service) Authenticate(ctx context.Context, in IncomingCall, meta identity.RequestMeta) (*Call, error) {
	engine := s.inForce.Load()
	if engine == nil {
		return nil, ErrNoEngine
	}
	t, found, err := s.findToken(ctx, in.Token)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, s.refuseUnknown(ctx, engine, in, refusedCall{caller: identity.Caller{Meta: meta}, file: in.File})
	}
	c := identity.Caller{UserID: t.userID, Meta: meta}
	call, err := s.admit(ctx, engine, in, t, c)
	if err != nil {
		return nil, s.noteRefusal(ctx, refusedCall{caller: c, attachmentID: t.attachmentID, file: in.File}, err)
	}
	return call, nil
}

func (s *Service) admit(ctx context.Context, engine *engineInForce, in IncomingCall, t token, c identity.Caller) (*Call, error) {
	if err := engine.engine.Incoming(ctx, in); err != nil {
		return nil, &Refusal{Status: http.StatusUnauthorized, Reason: reasonNotProved, cause: err}
	}
	engine.noteCall()
	if t.expired {
		return nil, refused(http.StatusUnauthorized, reasonExpiredToken)
	}
	if t.ended {
		return nil, refused(http.StatusUnauthorized, reasonItemEnded)
	}
	person, err := s.personBehind(ctx, t)
	if err != nil {
		return nil, err
	}
	if in.File != t.fileName() {
		return nil, refused(http.StatusNotFound, reasonOtherFile)
	}
	file, err := s.files.VersionFor(ctx, c, t.attachmentID, t.viewedVersion)
	if _, expected := apperr.As(err); expected {
		return nil, refused(http.StatusNotFound, reasonNoViewRight)
	}
	if err != nil {
		return nil, err
	}
	return &Call{token: t, person: person, caller: c, file: file}, nil
}

// personBehind reads the login that made a token, without counting the call as activity: an open
// editor must not keep a login alive.
func (s *Service) personBehind(ctx context.Context, t token) (identity.User, error) {
	p, err := s.identity.PeekSessionByID(ctx, t.sessionID)
	if errors.Is(err, identity.ErrNoSession) {
		return identity.User{}, refused(http.StatusUnauthorized, reasonLoginEnded)
	}
	if err != nil {
		return identity.User{}, err
	}
	if p.User.ID != t.userID || p.NeedsSecondFactor {
		return identity.User{}, refused(http.StatusUnauthorized, reasonLoginEnded)
	}
	return p.User, nil
}

// requireEdit refuses a change by a token made to view, whatever the engine sends, and by a person
// who lost the right to edit since.
func (s *Service) requireEdit(ctx context.Context, q db.Querier, call *Call, pageID uuid.UUID) error {
	if call.token.mode != ModeEdit {
		return refused(http.StatusUnauthorized, reasonViewOnly)
	}
	allowed, err := s.mayEdit(ctx, q, call.token.userID, pageID)
	if err != nil {
		return err
	}
	if !allowed {
		return refused(http.StatusUnauthorized, reasonNoEditRight)
	}
	return nil
}
