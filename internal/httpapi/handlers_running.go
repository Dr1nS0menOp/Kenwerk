// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/backups"
	"github.com/kenwerk/kenwerk/internal/features"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/restore"
)

// registerRunningRoutes are the parts of the console that run the installation (spec 058):
// backups, the settings the server started with, and logging people out.
func (s *Server) registerRunningRoutes() {
	r := s.router
	admin := SessionOnly(Permission(identity.PermAdministrator))
	// The reads of backups and of the settings the server started with are open to a token with
	// admin:system (spec 118, D23); every change stays a session's.
	r.HandleFunc("GET /api/v1/admin/backups", Permission(identity.PermAdministrator), s.handleBackups)
	r.HandleFunc("POST /api/v1/admin/backups/request", admin, s.handleBackupRequest)
	// A restore over the live installation is the most dangerous action there is: it asks
	// for a fresh login and, on top of it, a second factor or a passkey (spec 059). It
	// brings back every account and grant of the backup, so it is for system
	// administrators only (spec 066).
	system := SessionOnly(Permission(identity.PermSystemAdministrator))
	// Restore from the console is an experimental part (spec 069). Cancelling stays open,
	// so a restore asked for before the part was turned off can still be stopped.
	r.HandleFunc("POST /api/v1/admin/backups/restore", Sensitive(system), s.experimental(features.ExperimentalConsoleRestore, s.handleRestoreRequest))
	// The backup service goes on only with the code it wrote to its own log (spec 070): the
	// code is the proof, and the request before it already asked for a fresh login. Like
	// cancelling, it stays open with the part off, for a request asked for before.
	r.HandleFunc("POST /api/v1/admin/backups/restore/code", system, s.handleRestoreCode)
	// Taking a restore back is for whoever may ask for one (spec 076).
	r.HandleFunc("DELETE /api/v1/admin/backups/restore", system, s.handleRestoreCancel)
	// Keeping fewer backups goes on only with the code the backup service wrote to its own
	// log; the change before it already asked for a fresh login and a second factor (spec 076).
	r.HandleFunc("POST /api/v1/admin/backups/schedule/code", system, s.handleScheduleCode)
	r.HandleFunc("GET /api/v1/admin/configuration", Permission(identity.PermAdministrator), s.handleConfiguration)
	// Logging everyone out is an incident action; asking for the password again first
	// keeps a stolen session from using it as a weapon.
	r.HandleFunc("POST /api/v1/admin/sessions/end", Sensitive(admin), s.handleEndSessions)
	s.registerInstallationRoutes()
}

func (s *Server) handleBackups(w http.ResponseWriter, r *http.Request) {
	overview, err := s.deps.Backups.Overview(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	latest, err := restore.Latest(r.Context(), s.deps.Pool)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		backups.Overview
		Restore          *restore.Restore `json:"restore"`
		InstallationName string           `json:"installation_name"`
		RestoresPerDay   int              `json:"restores_per_day"`
		RestoreCodeTries int              `json:"restore_code_tries"`
	}{overview, latest, s.deps.Config.InstanceName, restore.PerDay, restore.CodeTries})
}

// handleRestoreRequest asks the backup worker to restore a backup over the installation.
// The name is checked before the second factor, so a typing error costs no code.
func (s *Server) handleRestoreRequest(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name    string `json:"name"`
		Confirm string `json:"confirm"`
		Code    string `json:"code"`
	}
	if decodeJSON(w, r, maxSmallBody, &in) != nil {
		badBody(w)
		return
	}
	installation := s.deps.Config.InstanceName
	if strings.TrimSpace(in.Confirm) != installation {
		s.fail(w, r, apperr.Invalid("Type the name of this installation, "+installation+", to confirm."))
		return
	}
	// The same limit on wrong codes per account as every other second factor.
	if !s.confirmSecondFactor(w, r, in.Code) {
		return
	}
	p := PrincipalFrom(r.Context())
	c := s.caller(r)
	rs, err := restore.Request(r.Context(), s.deps.Pool, restore.Ask{BackupName: in.Name, Confirm: in.Confirm,
		Installation: installation, Caller: c, CallerName: p.User.DisplayName})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, rs)
}

// handleRestoreCode passes the code from the backup service's log on to it.
func (s *Server) handleRestoreCode(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Code string `json:"code"`
	}
	if decodeJSON(w, r, maxSmallBody, &in) != nil {
		badBody(w)
		return
	}
	if err := restore.EnterCode(r.Context(), s.deps.Pool, s.caller(r), in.Code); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleScheduleCode passes the code from the backup service's log on to it, for keeping
// fewer backups or backing up less often.
func (s *Server) handleScheduleCode(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Code string `json:"code"`
	}
	if decodeJSON(w, r, maxSmallBody, &in) != nil {
		badBody(w)
		return
	}
	code, ok := restore.CleanCode(in.Code)
	if !ok {
		s.fail(w, r, apperr.Invalid(fmt.Sprintf("A confirmation code has %d digits, such as 12345-67890.", restore.CodeDigits)))
		return
	}
	if err := s.deps.Backups.EnterScheduleCode(r.Context(), s.caller(r), code); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRestoreCancel(w http.ResponseWriter, r *http.Request) {
	if err := restore.Cancel(r.Context(), s.deps.Pool, s.caller(r)); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleBackupRequest(w http.ResponseWriter, r *http.Request) {
	if err := s.deps.Backups.RequestNow(r.Context(), s.caller(r)); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) handleEndSessions(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email string `json:"email"`
		All   bool   `json:"all"`
	}
	if decodeJSON(w, r, maxSmallBody, &in) != nil {
		badBody(w)
		return
	}
	// Everyone needs all, so a missing address can never log everyone out by mistake.
	if (strings.TrimSpace(in.Email) == "") == !in.All {
		s.fail(w, r, apperr.Invalid("Give either one address, or all."))
		return
	}
	c := s.caller(r)
	ended, err := s.deps.Identity.EndSessions(r.Context(), c.Actor(), strings.TrimSpace(in.Email), c.Meta)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ended": ended})
}
