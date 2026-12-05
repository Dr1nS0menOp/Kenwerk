// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"context"
	"net/http"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/attachments"
	"github.com/kenwerk/kenwerk/internal/console"
	"github.com/kenwerk/kenwerk/internal/features"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// VirusScanner is what the routes of the virus scanner call (spec 111). Each checks again that
// the caller is an administrator.
type VirusScanner struct {
	// View is whether a scanner is configured and answers, and the files in quarantine.
	View func(ctx context.Context, c identity.Caller) (any, error)
	// ScanAgain puts a file in quarantine back in line for the scanner.
	ScanAgain func(ctx context.Context, c identity.Caller, id uuid.UUID) error
	// Counts counts the files in quarantine, for the things that need attention.
	Counts func(ctx context.Context) (attachments.QuarantineCounts, error)
}

// registerVirusScannerRoutes is the virus scanner of the administration, an experimental part
// that starts off. Reading it is a read of the administration, so a token with admin:read and an
// assistant reach it (spec 096); asking for a scan again changes the administration.
func (s *Server) registerVirusScannerRoutes() {
	admin := Permission(identity.PermAdministrator)
	s.router.HandleFunc("GET /api/v1/admin/virus-scanner", admin,
		s.experimental(features.ExperimentalVirusScanner, s.handleVirusScanner))
	s.router.HandleFunc("POST /api/v1/admin/virus-scanner/files/{id}/scan", admin,
		s.experimental(features.ExperimentalVirusScanner, s.handleScanFileAgain))
}

func (s *Server) handleVirusScanner(w http.ResponseWriter, r *http.Request) {
	if s.deps.VirusScanner.View == nil {
		s.fail(w, r, apperr.NotFound())
		return
	}
	view, err := s.deps.VirusScanner.View(r.Context(), s.caller(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleScanFileAgain(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if s.deps.VirusScanner.ScanAgain == nil {
		s.fail(w, r, apperr.NotFound())
		return
	}
	if err := s.deps.VirusScanner.ScanAgain(r.Context(), s.caller(r), id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// withQuarantinedFiles adds the files in quarantine that need a person to the things that need
// attention, while the part is on: every rejected file, and every file that has waited longer
// than a working scanner ever takes (spec 111, D12).
func (s *Server) withQuarantinedFiles(r *http.Request, list []console.Item) ([]console.Item, error) {
	if s.deps.VirusScanner.Counts == nil {
		return list, nil
	}
	on, err := s.deps.Features.ExperimentalOn(r.Context(), s.deps.Pool, features.ExperimentalVirusScanner)
	if err != nil || !on {
		return list, err
	}
	counts, err := s.deps.VirusScanner.Counts(r.Context())
	if err != nil {
		return list, err
	}
	if counts.Rejected > 0 {
		list = append(list, console.Item{Kind: "files_rejected", Count: counts.Rejected})
	}
	if counts.Stuck > 0 {
		list = append(list, console.Item{Kind: "files_waiting", Count: counts.Stuck})
	}
	return list, nil
}
