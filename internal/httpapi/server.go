// SPDX-License-Identifier: Apache-2.0

// Package httpapi is the HTTP layer: the router with mandatory access rules,
// middleware, and the /api/v1 handlers.
package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kenwerk/kenwerk/internal/ai"
	"github.com/kenwerk/kenwerk/internal/analytics"
	"github.com/kenwerk/kenwerk/internal/assistants"
	"github.com/kenwerk/kenwerk/internal/attachments"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/automation"
	"github.com/kenwerk/kenwerk/internal/backups"
	"github.com/kenwerk/kenwerk/internal/blocks"
	"github.com/kenwerk/kenwerk/internal/collab"
	"github.com/kenwerk/kenwerk/internal/comments"
	"github.com/kenwerk/kenwerk/internal/config"
	"github.com/kenwerk/kenwerk/internal/connections"
	"github.com/kenwerk/kenwerk/internal/console"
	"github.com/kenwerk/kenwerk/internal/contact"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/example"
	"github.com/kenwerk/kenwerk/internal/exchange"
	"github.com/kenwerk/kenwerk/internal/failures"
	"github.com/kenwerk/kenwerk/internal/features"
	"github.com/kenwerk/kenwerk/internal/feed"
	"github.com/kenwerk/kenwerk/internal/hardening"
	"github.com/kenwerk/kenwerk/internal/headerfooter"
	"github.com/kenwerk/kenwerk/internal/health"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/jobs"
	"github.com/kenwerk/kenwerk/internal/linkpreview"
	"github.com/kenwerk/kenwerk/internal/mail"
	"github.com/kenwerk/kenwerk/internal/mcp"
	"github.com/kenwerk/kenwerk/internal/metrics"
	"github.com/kenwerk/kenwerk/internal/nextcloud"
	"github.com/kenwerk/kenwerk/internal/notify"
	"github.com/kenwerk/kenwerk/internal/officedocs"
	"github.com/kenwerk/kenwerk/internal/outward"
	"github.com/kenwerk/kenwerk/internal/pages"
	"github.com/kenwerk/kenwerk/internal/pending"
	"github.com/kenwerk/kenwerk/internal/people"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/presence"
	"github.com/kenwerk/kenwerk/internal/proposals"
	"github.com/kenwerk/kenwerk/internal/publishing"
	"github.com/kenwerk/kenwerk/internal/savedblocks"
	"github.com/kenwerk/kenwerk/internal/scim"
	"github.com/kenwerk/kenwerk/internal/search"
	"github.com/kenwerk/kenwerk/internal/settings"
	"github.com/kenwerk/kenwerk/internal/setup"
	"github.com/kenwerk/kenwerk/internal/sharing"
	"github.com/kenwerk/kenwerk/internal/sites"
	"github.com/kenwerk/kenwerk/internal/spaces"
	"github.com/kenwerk/kenwerk/internal/sso"
	"github.com/kenwerk/kenwerk/internal/tasks"
	"github.com/kenwerk/kenwerk/internal/templates"
	"github.com/kenwerk/kenwerk/internal/tracing"
	"github.com/kenwerk/kenwerk/internal/trash"
	"github.com/kenwerk/kenwerk/internal/watches"
	"github.com/kenwerk/kenwerk/internal/webhooks"
	"github.com/kenwerk/kenwerk/internal/worktask"
)

// tokenCallsPerMinute limits one token, so a runaway script cannot take the server.
const tokenCallsPerMinute = 600

// Deps are what the API needs from the rest of the application.
type Deps struct {
	Config   config.Config
	Pool     *pgxpool.Pool
	Identity *identity.Service

	Permissions *permissions.Service
	Spaces      *spaces.Service
	Pages       *pages.Service
	Attachments *attachments.Service
	Blocks      *blocks.Service
	People      *people.Service
	Console     *console.Service
	Search      *search.Service
	Trash       *trash.Service
	Settings    *settings.Service
	Features    *features.Service
	Templates   *templates.Service
	Jobs        *jobs.Service
	Exchange    *exchange.Service
	Sites       *sites.Service
	Publishing  *publishing.Service
	Example     *example.Service
	SCIM        *scim.Service
	// SSO holds the identity provider in force, if any; the administration can change it.
	SSO *sso.Switch
	// Connections are the outside services in force and their part of the administration.
	Connections *connections.Service
	// LinkPreviews fetches and keeps what cards show of outside pages (spec 127, EDT-067).
	LinkPreviews *linkpreview.Service
	// Nextcloud is the connection to an existing Nextcloud and the accounts linked to it (spec 127).
	Nextcloud *nextcloud.Service
	// AI is the AI model an administrator connected, and Write with it (spec 127, wave CR4).
	AI *ai.Service
	// MarkdownPlaces holds a place for every text being converted, shared with the AI. It has
	// MarkdownSlots places.
	MarkdownPlaces chan struct{}

	Comments    *comments.Service
	Watches     *watches.Service
	Tasks       *tasks.Service
	Notify      *notify.Service
	Mail        *mail.Service
	Sharing     *sharing.Service
	SavedBlocks *savedblocks.Service
	Feed        *feed.Service
	Analytics   *analytics.Service
	Presence    *presence.Service
	Outward     *outward.Service
	Automation  *automation.Service
	Webhooks    *webhooks.Service
	Collab      *collab.Service
	Failures    *failures.Service
	Setup       *setup.Service
	Backups     *backups.Service
	// Proposals lists the proposals of a page and records decisions (spec 105).
	Proposals *proposals.Service
	// WorkerTasks are the requests the console makes of the worker (spec 118, wave CS2b).
	WorkerTasks *worktask.Service
	// HeaderFooter is the installation's header and footer (spec 089).
	HeaderFooter *headerfooter.Service
	// Contact is the way to reach the administrators (spec 107).
	Contact *contact.Service
	// Office lets people edit office files in an engine beside Kenwerk (spec 126).
	Office *officedocs.Service
	// Assistants is the authorization server for the apps of assistants (spec 096, MC4b).
	Assistants *assistants.Service
	// Pending keeps the requests of credentials that wait for a person's approval (spec 096, MC5).
	Pending *pending.Service

	// SystemStatus reports nodes, versions and queues for the admin console.
	SystemStatus func(ctx context.Context) (any, error)
	// OfficeEditorState says whether people can use the office editor (spec 126).
	OfficeEditorState func(ctx context.Context) (any, error)
	// HelpersDown names the optional helpers that did not answer the last check (ARC-072).
	HelpersDown func(ctx context.Context) (map[string]bool, error)
	// Gauges reads the numbers that /metrics shows beside the request counters.
	Gauges func(ctx context.Context) []metrics.Gauge
	// Histograms are the timings that /metrics shows beside them; nil = none.
	Histograms func() []*metrics.Histogram
	// CheckAudit verifies the audit chain and the signed checkpoints.
	CheckAudit func(ctx context.Context) (audit.VerifyResult, error)
	// HealthChecks judges disk, database, backup, migrations, work, mail, login and the
	// age of the release for the console (spec 051).
	HealthChecks func(ctx context.Context) ([]health.Check, error)
	// ReadyNotes are what /readyz adds while this node is ready but not at its best, such
	// as a nearly full disk. Nil means none.
	ReadyNotes func(ctx context.Context) []string
	// SecurityOverview judges the steps that make the installation safer, for an administrator
	// (spec 088). It reads, never writes. Nil answers not found, so a test server needs none.
	SecurityOverview func(ctx context.Context, c identity.Caller) (hardening.Overview, error)
	// Installation is what the console's areas of the running installation read (spec 075).
	Installation Installation
	// VirusScanner is the virus scanner of the administration (spec 111). Nil parts answer not
	// found, so a test server needs none.
	VirusScanner VirusScanner

	InstanceID uuid.UUID
	Log        *slog.Logger
	// Ready returns nil when this node may receive traffic, or an error whose
	// message is a short reason code ("database", "queue", "migrations", "draining").
	Ready func(ctx context.Context) error
}

// Server is the API handler.
type Server struct {
	deps       Deps
	// description builds the API description on its first reading and keeps it.
	description func() ([]byte, error)
	router     *Router
	handler    http.Handler
	cookieName string
	// flowCookie binds a login through the identity provider to the browser that started it.
	flowCookie, flowCookiePath string
	// nextcloudCookie binds a round trip through Nextcloud's sign-in to the browser that started it.
	nextcloudCookie string
	loginByIP       *limiter
	loginByAcc      *limiter
	// loginByAllIPs counts tries on one account from every address together.
	loginByAllIPs *limiter
	tokenCalls    *limiter
	// credentialLimits are the limits of spec 096 on top of tokenCalls.
	credentialLimits credentialLimits
	// personLimits are the limits of one person's sessions and heavy work (spec 110).
	personLimits personLimits
	// setupTries limits tries at the first setup per address (spec 038).
	setupTries *limiter
	// mailsTo limits account mail per recipient, whoever asks for it (SEC-190).
	mailsTo  *limiter
	requests *metrics.Requests
	// markdownBusy holds a place for every paste being converted.
	markdownBusy chan struct{}
	// admission keeps the order of work when the database is full (ARC-233).
	admission *admission
	// sockets caps the open editing sockets of this node and of each login.
	sockets *socketCap
	// accountLinkWork holds a place for every forgot-password or sign-up request whose work
	// runs on beside its answer.
	accountLinkWork chan struct{}
	// appearanceCalls limits the appearance answer per address for those without a login.
	appearanceCalls *limiter
	// mailTests limits the test mails of one person (spec 098, D6).
	mailTests *limiter
	// consentScreens limits the consent screens one person is shown (spec 096).
	consentScreens *limiter
	// contactByPerson and contactAll are the flood limit of messages to the administrators: per
	// person, and for the instance as one key (spec 107, D7).
	contactByPerson *limiter
	contactAll      *limiter
	// titlesOfAddresses limits the smart links one person leaves to be named after their address, since
	// each may fetch a page and the fetches of a minute are for everyone (spec 127, D68).
	titlesOfAddresses *limiter
	// emailChanges limits the changes of address one account asks for (spec 108, D6).
	emailChanges *limiter
	// cspReportsByAddress and cspReportsAll limit the reports of the Content Security Policy:
	// per address, and for the instance as one key (SEC-255).
	cspReportsByAddress *limiter
	cspReportsAll       *limiter
	// hookCallsByAddress, hookCallsAll and hookCallsByHook limit the incoming calls of rules on this
	// node before the database is asked anything: per network address, for the node as one key, and
	// per signed address (spec 121, D173, D190).
	hookCallsByAddress *limiter
	hookCallsAll       *limiter
	hookCallsByHook    *limiter
	// logoutsByAddress and logoutsAll limit the logout tokens of the identity provider: per
	// address, and for the instance as one key (spec 117, D12).
	logoutsByAddress *limiter
	logoutsAll       *limiter
	// inner runs a request a tool of /mcp makes: the router behind the parts of the chain that
	// belong to each request, after the message itself was authenticated and admitted (spec 096).
	inner http.Handler
	// catalogue is the tools of /mcp, built with the routes and only read after that.
	catalogue *mcp.Catalogue
	// engineRouter and engineHandler are the listener of the office engine, apart from everything
	// people reach (spec 126, D18).
	engineRouter  *Router
	engineHandler http.Handler
}

// New builds the API.
func New(d Deps) (*Server, error) {
	if d.Log == nil {
		d.Log = slog.New(slog.DiscardHandler)
	}
	s := &Server{
		deps:             d,
		cookieName:       "kenwerk_session",
		flowCookie:       oidcCookie,
		flowCookiePath:   "/api/v1/auth/oidc",
		nextcloudCookie:  nextcloudCookie,
		loginByIP:        newLimiter(loginTriesPerAddress, loginWindow),
		loginByAcc:       newLimiter(loginTriesPerAccountAtAddress, loginWindow),
		tokenCalls:       newLimiter(tokenCallsPerMinute, time.Minute),
		credentialLimits: newCredentialLimits(),
		personLimits:     newPersonLimits(d.Config.RequestLimits),
		requests:         metrics.NewRequests(),

		loginByAllIPs: newLimiter(loginTriesPerAccount, loginWindow),
		setupTries:    newLimiter(setupTriesPerAddress, setupWindow),
		mailsTo:       newLimiter(accountMailsPerRecipient, loginWindow),
		markdownBusy:  d.MarkdownPlaces,
		admission:     newAdmission(poolSize(d)),
		sockets:       newSocketCap(socketsPerNode, socketsPerLogin),

		accountLinkWork: make(chan struct{}, accountLinkWorkers),
		appearanceCalls: newLimiter(appearanceCallsPerWindow, appearanceWindow),
		mailTests:       newLimiter(mailTestsPerPerson, mailTestWindow),
		consentScreens:  newLimiter(consentScreensPerHour, time.Hour),
		contactByPerson: newLimiter(contactPerPerson, contactWindow),
		contactAll:      newLimiter(contactPerInstance, contactWindow),
		emailChanges:    newLimiter(emailChangesPerAccount, loginWindow),

		titlesOfAddresses: newLimiter(titlesOfAddressesPerMinute, time.Minute),

		cspReportsByAddress: newLimiter(cspReportsPerAddress, cspReportWindow),
		cspReportsAll:       newLimiter(cspReportsPerInstance, cspReportWindow),
		hookCallsByAddress:  newLimiter(automation.CallsPerNetworkAddress, hookWindow),
		hookCallsAll:        newLimiter(hookCallsPerNode, hookWindow),
		hookCallsByHook:     newLimiter(automation.ReceivedPerAddress, hookWindow),

		logoutsByAddress: newLimiter(logoutTokensPerAddress, logoutTokenWindow),
		logoutsAll:       newLimiter(logoutTokensPerInstance, logoutTokenWindow),
	}
	if d.Config.SecureCookies() {
		// The __Host- prefix makes browsers refuse the cookie unless it is
		// Secure, has Path=/ and no Domain, which blocks subdomain overrides.
		s.cookieName = "__Host-kenwerk_session"
		// The flow cookies live at the root so they can take __Host- too: a browser then takes
		// them only from this host (SEC-153; spec 127, D54).
		s.flowCookie, s.flowCookiePath = "__Host-"+oidcCookie, "/"
		s.nextcloudCookie = "__Host-" + nextcloudCookie
	}
	s.router = newRouter(s.enforce, routeScopes)
	s.registerRoutes()
	// No route is registered from here on, so one description serves the life of the server.
	s.description = sync.OnceValues(func() ([]byte, error) { return OpenAPI(s.Routes()) })
	s.inner = chain(s.router, s.admission.innerMiddleware, withQueryLimit, withPermissionMemo, withReadFreshness, s.withMaintenance)

	cop := http.NewCrossOriginProtection()
	if err := cop.AddTrustedOrigin(d.Config.PublicOrigin()); err != nil {
		return nil, err
	}
	// A browser sends a report of the Content Security Policy as a request of its own, which
	// need not say it came from this origin. The route holds no session and changes nothing.
	cop.AddInsecureBypassPattern("POST " + CSPReportPath)
	// The identity provider sends a logout token server to server, from no origin of a browser.
	// The route holds no session; the signature of the provider is what it trusts.
	cop.AddInsecureBypassPattern("POST " + BackchannelLogoutPath)
	cop.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusForbidden, "cross_origin_blocked", "Cross-origin requests are not allowed.")
	}))

	var traced []func(http.Handler) http.Handler
	if tracing.On() {
		// First, so the span holds everything the request does (spec 060).
		traced = append(traced, tracing.Middleware)
	}
	s.handler = chain(s.router, append(traced,
		withRequestID,
		withMetrics(s.requests),
		withClientIP(d.Config.TrustedProxies),
		withLogAndRecover(d.Log),
		// The host name of the office editor is another site: nothing of Kenwerk itself answers there.
		s.withOfficeRelay(),
		s.admission.middleware,
		withAcquireLimit,
		withQueryLimit,
		withSecurityHeaders(d.Config.SecureCookies()),
		cop.Handler,
		s.withAuthentication,
		withSamePerson,
		withPermissionMemo,
		// After authentication, so a session is always read current (ARC-228).
		withReadFreshness,
		s.withMaintenance,
	)...)
	s.buildEngineListener()
	return s, nil
}

// Handler returns the complete HTTP handler.
func (s *Server) Handler() http.Handler { return s.handler }

// Routes lists every registered route with its access rule.
func (s *Server) Routes() []Route { return s.router.Routes() }

// enforce wraps a handler with its access rule.
func (s *Server) enforce(a Access, h http.Handler) http.Handler {
	base := s.enforceKind(a, h)
	if a.kind == accessPublic || a.kind == accessSCIM || a.kind == accessWOPI {
		return base
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p := PrincipalFrom(r.Context()); p != nil && !s.allowedByCredential(w, r, a, p) {
			return
		}
		base.ServeHTTP(w, r)
	})
}

// secondFactorRoutes stay open to a person who still has to set up a second factor: what
// the setup screen reads and sends, confirming who they are, and signing out. They are
// named by route pattern, so a new route under /me is closed until it is listed here.
var secondFactorRoutes = []string{
	"GET /api/v1/me",
	"GET /api/v1/me/security",
	"POST /api/v1/me/password",
	"POST /api/v1/me/totp/begin",
	"POST /api/v1/me/totp/confirm",
	"GET /api/v1/me/passkeys",
	"POST /api/v1/me/passkeys/begin",
	"POST /api/v1/me/passkeys/finish",
	"POST /api/v1/auth/reauth",
	"POST /api/v1/auth/reauth/passkey/begin",
	"POST /api/v1/auth/reauth/passkey/finish",
	"POST /api/v1/auth/logout",
}

// allowedByCredential checks what the kind of credential allows, before the rule
// of the route. It answers the request when it refuses.
func (s *Server) allowedByCredential(w http.ResponseWriter, r *http.Request, a Access, p *identity.Principal) bool {
	switch {
	case mustAsk(a, p):
		// The request does not run: it waits for the person's approval (spec 096, MC5).
		s.askApproval(w, r, a, p)
	case p.ViaToken && a.sessionOnly:
		s.refuse(w, r, "token", "session_only", "This needs a login in the browser, not a token.")
	case !s.credentialMayGoOn(w, r, a, p):
		return false
	case p.NeedsSecondFactor && !slices.Contains(secondFactorRoutes, r.Pattern):
		writeError(w, http.StatusForbidden, "second_factor_required", "Set up a second factor first.")
	case a.sensitive && time.Since(p.ConfirmedAt) > identity.ReauthWindow:
		s.refuse(w, r, "stale_login", "reauth_required", "Confirm who you are to do this.")
	default:
		return true
	}
	return false
}

// credentialMayGoOn applies the limits of the request's credential: those of a token, or those
// of a session's person (spec 110). It answers the request when it refuses.
func (s *Server) credentialMayGoOn(w http.ResponseWriter, r *http.Request, a Access, p *identity.Principal) bool {
	if p.ViaToken {
		return s.tokenMayGoOn(w, r, a, p)
	}
	return s.sessionMayGoOn(w, r, p)
}

func isRead(r *http.Request) bool {
	return r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions
}

func (s *Server) enforceKind(a Access, h http.Handler) http.Handler {
	switch a.kind {
	case accessPublic:
		return h
	case accessAuthenticated, accessObject:
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if PrincipalFrom(r.Context()) == nil {
				writeError(w, http.StatusUnauthorized, "unauthenticated", "Please log in.")
				return
			}
			h.ServeHTTP(w, r)
		})
	case accessPermission:
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p := PrincipalFrom(r.Context())
			if p == nil {
				writeError(w, http.StatusUnauthorized, "unauthenticated", "Please log in.")
				return
			}
			if s.holdsPermission(w, r, a, p) {
				h.ServeHTTP(w, r)
			}
		})
	case accessSCIM:
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			c, ok := s.deps.SCIM.Authenticate(r)
			if !ok {
				w.Header().Set("WWW-Authenticate", "Bearer")
				scim.WriteError(w, http.StatusUnauthorized, "", "A valid bearer token is required.")
				return
			}
			c.Meta = metaFrom(r)
			h.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxSCIMCaller, c)))
		})
	case accessWOPI:
		return s.requireEngineCall(h)
	default:
		panic("httpapi: unknown access kind")
	}
}

func (s *Server) internalError(w http.ResponseWriter, r *http.Request, err error) {
	if s.answerBusyPool(w, r) || s.answerClientGone(w, r, err) {
		return
	}
	// The text of an error can hold what a person typed, such as a name in a request, so it is made
	// safe for a line of the log (CodeQL go/log-injection). The request id is made by withRequestID.
	s.deps.Log.Error("request failed", "error", logText(fmt.Sprint(err)), "request_id", RequestIDFrom(r.Context()))
	writeError(w, http.StatusInternalServerError, "internal_error", "Something went wrong.")
}

// statusClientClosedRequest is the status the log and the counters record for a request the browser
// gave up on, after the word of nginx for it. Nobody reads the answer; the 4xx keeps it out of
// the 5xx counter that the alerts on failed requests watch.
const statusClientClosedRequest = 499

// answerClientGone ends a request the browser gave up on, and reports whether it did. The search box
// ends the request of every word it types past, so these are many exactly when search is slow: as
// errors and 5xx they would fire the alerts at the moment a person has done nothing wrong (spec 124,
// BW2, D27). Both signs are needed: an error of cancelling that did not come from the browser, such as
// one of a job the request started, is still a fault.
func (s *Server) answerClientGone(w http.ResponseWriter, r *http.Request, err error) bool {
	if !errors.Is(err, context.Canceled) || !errors.Is(r.Context().Err(), context.Canceled) {
		return false
	}
	s.deps.Log.Debug("request ended by the browser", "request_id", RequestIDFrom(r.Context()), "route", r.Pattern)
	writeError(w, statusClientClosedRequest, "client_closed_request", "The request was cancelled.")
	return true
}

// answerBusyPool answers "busy" when the request found no database connection in
// time or one of its queries ran past its limit, and reports whether it did. The person
// can try again, as with admission.
func (s *Server) answerBusyPool(w http.ResponseWriter, r *http.Request) bool {
	switch {
	case db.AcquireRanOut(r.Context()):
		s.deps.Log.Warn("request found no database connection in time", "request_id", RequestIDFrom(r.Context()))
	case db.QueryRanOut(r.Context()):
		s.deps.Log.Warn("a query of a read ran past its limit", "request_id", RequestIDFrom(r.Context()),
			"route", r.Pattern)
	default:
		return false
	}
	w.Header().Set("Retry-After", busyRetrySeconds)
	writeError(w, http.StatusServiceUnavailable, "busy", busyMessage)
	return true
}

// defaultPoolSize is used when there is no pool to measure, as in some tests.
const defaultPoolSize = 20

func poolSize(d Deps) int {
	if d.Pool == nil {
		return defaultPoolSize
	}
	return int(d.Pool.Config().MaxConns)
}

// busy says whether every connection of this node is taken or saving or reading has a long
// queue. A busy node still serves: its requests wait their turn or are told to come back.
func (s *Server) busy() bool {
	return s.admission.overloaded() || s.poolFull()
}

// PeopleWait says whether a request of this node waits now: at a gate of admission, or for a
// connection of the pool of requests, whose every connection is taken. It reads numbers in
// memory only, so background work may ask it before every unit it does (spec 122, M6).
func (s *Server) PeopleWait() bool {
	return s.admission.peopleWait() || s.poolFull()
}

// poolFull says whether every connection of the pool of requests is taken.
func (s *Server) poolFull() bool {
	if s.deps.Pool == nil {
		return false
	}
	stat := s.deps.Pool.Stat()
	return stat.AcquiredConns() >= stat.MaxConns()
}

// readyNotes add "busy" to the notes of the app. Busy is a note, never a reason to be out of
// service: a load balancer that took busy nodes out would move their load to the others, or
// with every node busy send it nowhere, and a start whose tasks all take a connection at once
// would flap (ARC-235). A balancer with a choice may prefer a node without the note.
func (s *Server) readyNotes(ctx context.Context) []string {
	var notes []string
	if s.deps.ReadyNotes != nil {
		notes = s.deps.ReadyNotes(ctx)
	}
	if s.busy() {
		notes = append(notes, "busy")
	}
	return notes
}

// HealthOnly serves just /livez and /readyz, for processes with role=worker.
func HealthOnly(ready func(context.Context) error, notes func(context.Context) []string, log *slog.Logger) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /livez", handleLivez)
	mux.HandleFunc("GET /readyz", readyzHandler(ready, notes, log))
	return mux
}

func handleLivez(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// readyzHandler answers 503 with a reason when this node should get no traffic, and 200
// otherwise. A ready node may add notes, such as "disk_low": it still serves, and a load
// balancer with another node to choose can prefer that one (spec 051, D5).
func readyzHandler(ready func(context.Context) error, notes func(context.Context) []string, log *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := ready(r.Context()); err != nil {
			reason := "unknown"
			var re ReadyError
			if errors.As(err, &re) {
				reason = string(re)
			} else if log != nil {
				log.Warn("readiness check failed", "error", err)
			}
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "not_ready", "reason": reason})
			return
		}
		body := map[string]any{"status": "ready"}
		if notes != nil {
			if list := notes(r.Context()); len(list) > 0 {
				body["notes"] = list
			}
		}
		writeJSON(w, http.StatusOK, body)
	}
}

// ReadyError is a short, safe-to-expose readiness reason.
type ReadyError string

func (e ReadyError) Error() string { return string(e) }
