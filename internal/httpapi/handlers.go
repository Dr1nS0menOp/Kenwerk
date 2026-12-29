// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/features"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/settings"
	"github.com/kenwerk/kenwerk/internal/version"
	"github.com/kenwerk/kenwerk/internal/webui"
)

const loginWindow = 15 * time.Minute

func (s *Server) registerRoutes() {
	r := s.router
	s.registerCSPRoutes()
	// Public: probes from Docker/Kubernetes/load balancers carry no session.
	r.HandleFunc("GET /livez", Public, handleLivez)
	r.HandleFunc("GET /readyz", Public, readyzHandler(s.deps.Ready, s.readyNotes, s.deps.Log))
	// Public because a scraper has no session: the handler checks its own token.
	r.HandleFunc("GET /metrics", Public, s.handleMetrics)
	// Public: this is how a session is obtained. Rate limited and audited.
	r.HandleFunc("POST /api/v1/auth/login", Public, s.handleLogin)
	// Public: the web app itself is static files with no data in them. The login
	// page has to load before anyone is logged in. Unknown API paths get a JSON 404.
	r.Handle("/", Public, webui.Handler(func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "Not found.")
	}, s.drawingOrigin, s.deps.Config.PublicOrigin()))

	r.HandleFunc("POST /api/v1/auth/logout", Authenticated(), s.handleLogout)
	r.HandleFunc("GET /api/v1/me", Authenticated(), s.handleMe)
	r.HandleFunc("GET /api/v1/me/credential", Authenticated(), s.handleMyCredential)
	r.HandleFunc("GET /api/v1/scopes", Authenticated(), s.handleScopes)
	r.HandleFunc("GET /api/v1/system/info", Permission(identity.PermUseProduct), s.handleSystemInfo)
	r.HandleFunc("GET /api/v1/system/capabilities", Permission(identity.PermUseProduct), s.handleCapabilities)

	auditor := SessionOnly(Permission(identity.PermAdministrator))
	r.HandleFunc("GET /api/v1/admin/audit-events", auditor, s.handleAuditList)
	r.HandleFunc("GET /api/v1/admin/audit-events/export", auditor, s.handleAuditExport)
	r.HandleFunc("GET /api/v1/admin/audit-events/verify", auditor, s.handleAuditVerify)

	s.registerContentRoutes()
	s.registerWhiteboardRoutes()
	s.registerOfficeItemRoutes()
	s.registerReadingRoutes()
	s.registerBlockRoutes()
	s.registerLinkRoutes()
	s.registerPreviewRoutes()
	s.registerLeavingRoutes()
	s.registerFileRoutes()
	s.registerOrganisingRoutes()
	s.registerWorkflowRoutes()
	s.registerTemplateRoutes()
	s.registerTogetherRoutes()
	s.registerMailRoutes()
	s.registerConnectionRoutes()
	s.registerNextcloudRoutes()
	s.registerAIRoutes()
	s.registerSavedBlockRoutes()
	s.registerIdentityRoutes()
	s.registerProviderOnlyRoutes()
	s.registerAppearanceRoutes()
	s.registerSecurityTxtRoute()
	s.registerHeaderFooterRoutes()
	s.registerPulseRoute()
	s.registerContactRoutes()
	s.registerPeopleRoutes()
	s.registerEmailRoutes()
	s.registerExchangeRoutes()
	s.registerSiteRoutes()
	s.registerConsoleRoutes()
	s.registerSecurityRoutes()
	s.registerVirusScannerRoutes()
	s.registerTokenRoutes()
	s.registerRoleRoutes()
	s.registerInsightRoutes()
	s.registerRuleRoutes()
	s.registerCollabRoutes()
	s.registerProposalRoutes()
	s.registerSetupRoutes()
	s.registerRunningRoutes()
	s.registerWorkerTaskRoutes()
	s.registerPublishingRoutes()
	s.registerReleaseRoutes()
	s.registerMCPRoutes()
	s.registerOAuthRoutes()
	s.registerPendingRoutes()
}

type userJSON struct {
	ID          string    `json:"id"`
	Email       string    `json:"email"`
	DisplayName string    `json:"display_name"`
	Type        string    `json:"type"`
	CreatedAt   time.Time `json:"created_at"`
}

func toUserJSON(u identity.User) userJSON {
	return userJSON{ID: u.ID.String(), Email: u.Email, DisplayName: u.DisplayName, Type: u.Type, CreatedAt: u.CreatedAt}
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := decodeJSON(w, r, 16<<10, &in); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "Send JSON with email and password.")
		return
	}
	meta := metaFrom(r)
	keys := newLoginKeys(in.Email, meta.IP)
	failures, ok := s.loginMayTry(w, r, keys)
	if !ok {
		return
	}
	token, p, err := s.deps.Identity.Login(r.Context(), in.Email, in.Password, meta)
	if errors.Is(err, identity.ErrInvalidCredentials) {
		if err := s.deps.Identity.CountLoginFailure(r.Context(), keys.all(), loginWindow); err != nil {
			s.internalError(w, r, err)
			return
		}
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "Email or password is incorrect.")
		return
	}
	var mfa *identity.MFARequiredError
	if errors.As(err, &mfa) {
		s.loginByIP.giveBack(keys.address)
		writeJSON(w, http.StatusOK, map[string]any{"mfa_required": true, "mfa_token": mfa.Token, "mfa_methods": mfa.Methods})
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if err := s.loginSucceeded(r.Context(), keys, failures); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.answerSignedIn(w, r, token, p.User)
}

func identityKey(email string) string {
	b := []byte(email)
	if len(b) > 254 {
		b = b[:254]
	}
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}

// endSession ends the session a request came with, and what rests on it.
func (s *Server) endSession(r *http.Request, p identity.Principal) error {
	// A round trip through Nextcloud that the person left open ends with the session, so no one who
	// signs in next on this browser finishes it (spec 127, D54).
	if s.deps.Nextcloud != nil {
		if err := s.deps.Nextcloud.EndRoundTrips(r.Context(), p.User.ID); err != nil {
			return err
		}
	}
	return s.deps.Identity.Logout(r.Context(), p, metaFrom(r))
}

// startSession hands the browser the session of a sign-in that succeeded, and ends the one its
// cookie held until now: the browser forgets that cookie, so nobody could end the session any more.
// The browser gets no new session when the old one could not be ended, and the person tries again.
func (s *Server) startSession(w http.ResponseWriter, r *http.Request, token string) error {
	if p := PrincipalFrom(r.Context()); p != nil && fromCookie(p) {
		if err := s.endSession(r, *p); err != nil {
			return err
		}
	}
	s.setSessionCookie(w, token)
	return nil
}

// answerSignedIn starts the session of a sign-in that succeeded and answers who signed in.
func (s *Server) answerSignedIn(w http.ResponseWriter, r *http.Request, token string, u identity.User) {
	if err := s.startSession(w, r, token); err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": toUserJSON(u)})
}

// fromCookie says that a request came with the session cookie of a browser, not with a token.
func fromCookie(p *identity.Principal) bool { return p.SessionID != uuid.Nil && !p.ViaToken }

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if err := s.endSession(r, *PrincipalFrom(r.Context())); err != nil {
		s.internalError(w, r, err)
		return
	}
	// Secure follows the public address: on for https, off only where a browser would drop it, on plain http.
	// nosemgrep: go.lang.security.audit.net.cookie-missing-secure.cookie-missing-secure
	http.SetCookie(w, &http.Cookie{Name: s.cookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true,
		Secure: s.deps.Config.SecureCookies(), SameSite: http.SameSiteStrictMode})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFrom(r.Context())
	perms, err := s.deps.Identity.GlobalPermissions(r.Context(), p.User.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if perms == nil {
		perms = []string{}
	}
	preferences, err := s.deps.Identity.Preferences(r.Context(), p.User.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	personal, err := s.personalSpaceKey(r.Context(), p.User.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	signIn, err := s.deps.Identity.SignInStatus(r.Context(), p.User.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	access := settings.DefaultAccess
	if err := s.deps.Settings.ReadSection(r.Context(), settings.SectionAccess, &access); err != nil {
		s.internalError(w, r, err)
		return
	}
	menu, err := s.aiMenuFor(r, perms)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": toUserJSON(p.User), "global_permissions": perms, "preferences": preferences, "ai": menu,
		"personal_space": personal, "needs_second_factor": p.NeedsSecondFactor, "sign_in": signIn, "idle_minutes": access.IdleMinutes, "drawing_origin": s.drawingOrigin(),
		"office_preview": s.deps.Exchange.OfficeAvailable()})
}

// personalSpaceKey is the key of someone's own space, or empty when they have none.
func (s *Server) personalSpaceKey(ctx context.Context, userID uuid.UUID) (string, error) {
	mine, err := s.deps.Spaces.PersonalOf(ctx, userID)
	if err != nil || mine == nil {
		return "", err
	}
	return mine.Key, nil
}

// handleCapabilities says in one answer which optional parts are on (ARC-071), so a screen
// never offers what would fail. It says only whether a part is on, never where it runs.
func (s *Server) handleCapabilities(w http.ResponseWriter, r *http.Request) {
	down := map[string]bool{}
	if s.deps.HelpersDown != nil {
		found, err := s.deps.HelpersDown(r.Context())
		if err != nil {
			s.fail(w, r, err)
			return
		}
		down = found
	}
	experimental, err := s.deps.Features.Experimental(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// A helper that is set up but did not answer its last check is not offered either,
	// because the screen would offer what fails (ARC-071, ARC-072). An experimental part
	// that is off is not offered at all (spec 069).
	writeJSON(w, http.StatusOK, map[string]any{
		"pdf_export":        s.deps.Exchange.PDFAvailable() && !down["pdf"],
		"office_preview":    s.deps.Exchange.OfficeAvailable() && !down["office"],
		"drawing":           s.drawingOrigin() != "",
		"office_documents":  slices.Contains(experimental.On, features.ExperimentalOfficeDocuments) && !down["office_editor"],
		"collaboration":     s.deps.Config.CollabURL != "" && !down["collaboration"],
		"automation":        slices.Contains(experimental.On, features.ExperimentalAutomation),
		"databases":         slices.Contains(experimental.On, features.ExperimentalDatabases),
		"bundles":           slices.Contains(experimental.On, features.ExperimentalBundles),
		"console_restore":   slices.Contains(experimental.On, features.ExperimentalConsoleRestore),
		"publishing":        slices.Contains(experimental.On, features.ExperimentalPublishing),
		"guided_templates":  slices.Contains(experimental.On, features.ExperimentalGuidedTemplates),
		"security_overview": slices.Contains(experimental.On, features.ExperimentalSecurityOverview),
		"header_footer":     slices.Contains(experimental.On, features.ExperimentalHeaderFooter),
		"nextcloud":         slices.Contains(experimental.On, features.ExperimentalNextcloud),
		"ai":                slices.Contains(experimental.On, features.ExperimentalAI),
		// On whether a scanner answers or not: a scanner that is down holds files, never lets them out (spec 111).
		"virus_scanner": slices.Contains(experimental.On, features.ExperimentalVirusScanner),
		// The cards are a way of showing rules, so they are on only while rules are (spec 091).
		"rule_cards": slices.Contains(experimental.On, features.ExperimentalAutomation) &&
			slices.Contains(experimental.On, features.ExperimentalRuleCards),
		// Whether the part is on. Suggesting needs a text several people share, so in wave SG3 the
		// editor offers it only where the editing service runs as well (spec 105, D61).
		"suggest_mode": slices.Contains(experimental.On, features.ExperimentalSuggestMode),
		// The part alone: "drawing" says whether the service is there. Boards made before the service went
		// away keep their name and icon (spec 128).
		"whiteboards": slices.Contains(experimental.On, features.ExperimentalWhiteboards),
	})
}

func (s *Server) handleSystemInfo(w http.ResponseWriter, r *http.Request) {
	name, err := s.deps.Settings.InstanceName(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"name":        name,
		"instance_id": s.deps.InstanceID.String(),
		"version":     version.Version,
	})
}

// auditAdmin records a read-only admin action (viewing, exporting, verifying).
func (s *Server) auditAdmin(r *http.Request, action string, details map[string]any) error {
	p := PrincipalFrom(r.Context())
	m := metaFrom(r)
	return audit.RecordStandalone(r.Context(), s.deps.Pool, audit.Event{
		ActorType: audit.ActorUser, ActorID: p.User.ID.String(), Action: action, ObjectType: "audit_log",
		Result: audit.ResultSuccess, IP: m.IP, UserAgent: m.UserAgent, RequestID: m.RequestID, Details: details,
	})
}

// auditFilterDetails are the details of a read of the audit log: every filter it was read
// with, so the event says what was looked at, and the extra details of the read.
func auditFilterDetails(f audit.Filter, extra map[string]any) map[string]any {
	at := func(t time.Time) string {
		if t.IsZero() {
			return ""
		}
		return t.UTC().Format(time.RFC3339)
	}
	details := map[string]any{"filter_actor_id": f.ActorID, "filter_action": f.Action, "filter_object_type": f.ObjectType,
		"filter_object_id": f.ObjectID, "filter_space_id": f.SpaceID, "filter_result": f.Result,
		"filter_since": at(f.Since), "filter_until": at(f.Until)}
	maps.Copy(details, extra)
	return details
}

func parseAuditFilter(r *http.Request) (audit.Filter, error) {
	q := r.URL.Query()
	f := audit.Filter{ActorID: q.Get("actor_id"), Action: q.Get("action"), ObjectType: q.Get("object_type"),
		ObjectID: q.Get("object_id"), SpaceID: q.Get("space_id"), Result: q.Get("result"), Limit: 100}
	var err error
	parseTime := func(key string) time.Time {
		v := q.Get(key)
		if v == "" || err != nil {
			return time.Time{}
		}
		t, perr := time.Parse(time.RFC3339, v)
		if perr != nil {
			err = fmt.Errorf("%s must be an RFC 3339 time like 2026-11-03T09:00:00Z", key)
		}
		return t
	}
	f.Since, f.Until = parseTime("since"), parseTime("until")
	if v := q.Get("before_seq"); v != "" && err == nil {
		f.BeforeSeq, err = strconv.ParseInt(v, 10, 64)
		if err != nil || f.BeforeSeq < 0 {
			err = errors.New("before_seq must be a positive number")
		}
	}
	if v := q.Get("limit"); v != "" && err == nil {
		f.Limit, err = strconv.Atoi(v)
		if err != nil || f.Limit < 1 || f.Limit > 500 {
			err = errors.New("limit must be between 1 and 500")
		}
	}
	return f, err
}

type auditEventJSON struct {
	// Seq is zero, and Sealed false, while the event waits for the sealer (ADR-041).
	Seq    int64 `json:"seq"`
	Sealed bool  `json:"sealed"`
	audit.Event
	// ViaName is the name of the app or API token the event came through, if it has one.
	ViaName string `json:"via_name,omitempty"`
}

func (s *Server) handleAuditList(w http.ResponseWriter, r *http.Request) {
	f, err := parseAuditFilter(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if f.Censor, err = s.deps.Pages.AuditCensor(r.Context(), s.caller(r)); err != nil {
		s.internalError(w, r, err)
		return
	}
	events, err := audit.List(r.Context(), s.deps.Pool, f)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if err := s.auditAdmin(r, "audit.viewed", auditFilterDetails(f, nil)); err != nil {
		s.internalError(w, r, err)
		return
	}
	names, err := identity.ViaNamesOf(r.Context(), s.deps.Pool, events)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := make([]auditEventJSON, 0, len(events))
	for _, e := range events {
		out = append(out, auditEventJSON{Seq: e.Seq, Sealed: e.Sealed, Event: e.Event, ViaName: names.ForAdministrator(e.Via)})
	}
	// The next page starts below the last event of this one. A full page that ends on a
	// waiting event has no position yet; it is sealed within seconds, so asking again then
	// gives one.
	var next any
	if len(events) > 0 && len(events) == f.Limit {
		last := events[len(events)-1]
		if last.Sealed {
			next = last.Seq
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": out, "next_before_seq": next})
}

const maxExportRows = 1_000_000

func (s *Server) handleAuditExport(w http.ResponseWriter, r *http.Request) {
	f, err := parseAuditFilter(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if f.Censor, err = s.deps.Pages.AuditCensor(r.Context(), s.caller(r)); err != nil {
		s.internalError(w, r, err)
		return
	}
	// Audit first: an export is recorded even if the download is interrupted.
	if err := s.auditAdmin(r, "audit.exported", auditFilterDetails(f, map[string]any{"format": "csv"})); err != nil {
		s.internalError(w, r, err)
		return
	}
	name := "kenwerk-audit-" + time.Now().UTC().Format("20060102-150405") + ".csv"
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	// A long log takes longer to send than the server's write timeout. Each query of the
	// export reads one page, so the limit on one query of a read still holds.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(uploadDeadline))
	if _, err := audit.ExportCSV(r.Context(), s.deps.Pool, f, maxExportRows, w); err != nil {
		// Headers are already sent: the file ends with a line that says it stopped.
		s.deps.Log.Error("audit export interrupted", "error", err, "request_id", RequestIDFrom(r.Context()))
	}
}

// auditWalkLimit is how long the check from the console may walk the chain in its one
// query: long enough for millions of events, and still an end. The nightly check and
// `kenwerk audit verify` have no limit. Only auditors ask, and the class of search and
// reports bounds how many walks run at once.
const auditWalkLimit = 10 * time.Minute

func (s *Server) handleAuditVerify(w http.ResponseWriter, r *http.Request) {
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(auditWalkLimit + time.Minute))
	res, err := s.deps.CheckAudit(db.WithQueryLimit(r.Context(), auditWalkLimit))
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if err := s.auditAdmin(r, "audit.verified", map[string]any{"ok": res.OK, "checked": res.Checked, "checkpoints": res.Checkpoints}); err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
