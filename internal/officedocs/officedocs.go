// SPDX-License-Identifier: Apache-2.0

// Package officedocs lets people edit office files in an office engine beside Kenwerk (spec 126).
//
// The engine calls Kenwerk to read and save a file, on a listener of its own and without a login. A
// token stands in for the person. Every call is refused unless it proves that it comes from the
// engine, its token is open, the login that made the token is still open, the address names the
// token's file, and the person has the right at that moment.
package officedocs

import (
	"context"
	"log/slog"
	"sync/atomic"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/attachments"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/pages"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/settings"
)

// Deps are the modules this one builds on.
type Deps struct {
	Pool     db.Pool
	Perms    *permissions.Service
	Identity *identity.Service
	Files    *attachments.Service
	Pages    *pages.Service
	Settings *settings.Service
	Log      *slog.Logger
}

// Service keeps the tokens, the locks and the sessions of files open in the engine.
type Service struct {
	pool     db.Pool
	perms    *permissions.Service
	identity *identity.Service
	files    *attachments.Service
	pages    *pages.Service
	settings *settings.Service
	log      *slog.Logger
	inForce  atomic.Pointer[engineInForce]
	refusals *refusalBudget
}

// NewService creates the service. No engine is in force until UseEngine names one.
func NewService(d Deps) *Service {
	return &Service{pool: d.Pool, perms: d.Perms, identity: d.Identity, files: d.Files, pages: d.Pages, settings: d.Settings,
		log: d.Log, refusals: newRefusalBudget(refusalsPerMinute)}
}

// UseEngine puts an engine in force on this node; nil means none. It works without a restart.
func (s *Service) UseEngine(e Engine) {
	if e == nil {
		s.inForce.Store(nil)
		return
	}
	s.inForce.Store(&engineInForce{engine: e})
}

// HasEngine says whether an engine is in force. Without one the listener answers "not found" to
// everything.
func (s *Service) HasEngine() bool { return s.inForce.Load() != nil }

func (s *Service) engine() (Engine, bool) {
	e := s.inForce.Load()
	if e == nil {
		return nil, false
	}
	return e.engine, true
}

// mayEdit says whether a person may change a file on a page now. Saving changes the item and adds a
// version to its file, so it takes the right for each (D37).
func (s *Service) mayEdit(ctx context.Context, q db.Querier, userID, pageID uuid.UUID) (bool, error) {
	user, err := s.perms.LoadUser(ctx, q, userID)
	if err != nil {
		return false, err
	}
	space, page, err := s.perms.LoadPage(ctx, q, pageID)
	if apperr.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	allowed := func(right string) bool {
		return permissions.Evaluate(permissions.Input{User: user, Space: space, Page: &page, Action: right, Owner: page.CreatedBy}).Allowed
	}
	return allowed(permissions.PageEdit) && allowed(permissions.AttachmentAdd), nil
}
