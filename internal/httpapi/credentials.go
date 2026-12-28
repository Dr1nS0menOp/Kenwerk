// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kenwerk/kenwerk/internal/features"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/settings"
)

// The limits of a credential on top of tokenCallsPerMinute (spec 096, "Rate limits"). Like
// every limiter here they count per node.
const (
	// personCallsPerMinute counts every token of one person together, so ten tokens are not
	// ten times the room of one.
	personCallsPerMinute = 1200
	// assistantChangesPerMinute and assistantRiskyPerMinute hold back an assistant that a page
	// may have steered: a change, and more so a delete, a share or a change to a space's
	// access, comes at most this often from one assistant token. Scripts with ordinary tokens
	// keep the limit they had (spec 096, D7).
	assistantChangesPerMinute = 120
	assistantRiskyPerMinute   = 20
	// rateLimitedRetrySeconds is what Retry-After says: every window is a minute.
	rateLimitedRetrySeconds = 60
)

// Names of the limits, as the audit log and the error code give them.
const (
	limitCredential = "credential"
	limitPerson     = "person"
	limitChanges    = "changes"
	limitRisky      = "deletes_and_sharing"
)

// credentialLimits are the counters of spec 096.
type credentialLimits struct {
	person  *limiter
	changes *limiter
	risky   *limiter
	// refusalNotes lets one refusal a minute per token into the audit log.
	refusalNotes *limiter
}

func newCredentialLimits() credentialLimits {
	return credentialLimits{
		person:       newLimiter(personCallsPerMinute, time.Minute),
		changes:      newLimiter(assistantChangesPerMinute, time.Minute),
		risky:        newLimiter(assistantRiskyPerMinute, time.Minute),
		refusalNotes: newLimiter(1, time.Minute),
	}
}

// overLimit counts one call of a token against its limits and names the first it is past,
// or "" when it may go on.
func (s *Server) overLimit(r *http.Request, a Access, p *identity.Principal) string {
	token := p.TokenID.String()
	switch {
	case !s.tokenCalls.allow(token):
		return limitCredential
	case !s.credentialLimits.person.allow(p.User.ID.String()):
		return limitPerson
	case s.heavyOverLimit(r, p):
		return limitHeavy
	case !p.Assistant || isRead(r):
		return ""
	case !s.credentialLimits.changes.allow(token):
		return limitChanges
	case identity.ScopeIs(a.scope, identity.ClassRisky) && !s.credentialLimits.risky.allow(token):
		return limitRisky
	}
	return ""
}

// tokenMayGoOn applies the limits, the scope and the space limit of a token, and answers the
// request when it refuses. A refusal is audited: a script has gone wrong, an assistant was
// steered, or someone is trying a stolen token.
func (s *Server) tokenMayGoOn(w http.ResponseWriter, r *http.Request, a Access, p *identity.Principal) bool {
	if limit := s.overLimit(r, a, p); limit != "" {
		s.refuseRate(w, r, p, limit)
		return false
	}
	if a.scope != identity.ScopeAny && !p.Holds(a.scope) {
		return s.refuseScope(w, r, p, a.scope)
	}
	if p.Spaces != nil && (spaceBoundless[r.Pattern] || identity.IsAdminScope(a.scope)) {
		return s.refuseToken(w, r, p, a.scope, "token_spaces", "This token is limited to some spaces, and this is not in one.")
	}
	if p.Assistant && !s.assistantMayGoOn(w, r, a.scope) {
		return false
	}
	p.UsesOldWrite = p.HeldThroughOldWrite(a.scope)
	return true
}

// assistantMayGoOn applies what holds for every credential of an assistant, whatever its scopes:
// the instance's switch (spec 096, D30). A read-only instance leaves an assistant what neither
// changes nor exports (spec 129, D22), so an export is refused though it is a read. It answers the
// request when it refuses.
func (s *Server) assistantMayGoOn(w http.ResponseWriter, r *http.Request, scope string) bool {
	mode, err := s.assistantsMode(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return false
	}
	switch {
	case mode == settings.AssistantsOff:
		writeError(w, http.StatusForbidden, "assistants_off", "An administrator turned assistants off.")
	case mode == settings.AssistantsReadOnly && !isRead(r):
		writeError(w, http.StatusForbidden, "assistants_read_only", "An administrator set assistants to read only.")
	case mode == settings.AssistantsReadOnly && identity.ScopeIs(scope, identity.ClassExports):
		writeError(w, http.StatusForbidden, "assistants_read_only", "An administrator set assistants to read only.")
	default:
		return true
	}
	return false
}

// assistantRules are what the instance decides for every assistant: its switch for them, and the
// experimental parts that are on, whose tools they get.
type assistantRules struct {
	mode  string
	parts []string
}

// assistantRulesKey holds the rules for assistants in the context of one /mcp message.
type assistantRulesKey struct{}

// withAssistantRules keeps rules in ctx for the rest of one /mcp message, so the requests its tool makes
// inside it do not read the settings again: one read for a message, however many requests it makes
// (spec 122, PF2f, M8). A change of a setting counts from the next message.
func withAssistantRules(ctx context.Context, rules assistantRules) context.Context {
	return context.WithValue(ctx, assistantRulesKey{}, rules)
}

// assistantRules reads the rules for assistants, in one statement.
func (s *Server) assistantRules(ctx context.Context) (assistantRules, error) {
	if rules, held := ctx.Value(assistantRulesKey{}).(assistantRules); held {
		return rules, nil
	}
	raw, err := settings.LoadEach(ctx, s.deps.Pool, settings.AssistantsKey, features.ExperimentalKey)
	if err != nil {
		return assistantRules{}, err
	}
	a, err := settings.AssistantsFrom(raw[settings.AssistantsKey])
	if err != nil {
		return assistantRules{}, err
	}
	parts, err := features.PartsOnIn(raw[features.ExperimentalKey])
	return assistantRules{mode: a.InForce(), parts: parts}, err
}

// assistantsMode is the instance's switch for assistants.
func (s *Server) assistantsMode(ctx context.Context) (string, error) {
	rules, err := s.assistantRules(ctx)
	return rules.mode, err
}

// administrationThroughAssistants says whether assistants may ask for changes of Administration
// on this instance (spec 096, D10).
func (s *Server) administrationThroughAssistants(r *http.Request) (bool, error) {
	a := settings.DefaultAssistants
	if err := s.deps.Settings.ReadSection(r.Context(), settings.SectionAssistants, &a); err != nil {
		return false, err
	}
	return a.AdministrationAllowed(), nil
}

// scopesInMode are the scopes of a credential that the instance's switch for assistants leaves:
// on a read-only instance those that neither change nor export.
func scopesInMode(scopes []string, mode string) []string {
	if mode != settings.AssistantsReadOnly {
		return scopes
	}
	return slices.DeleteFunc(slices.Clone(scopes), func(scope string) bool {
		return changes(scope) || identity.ScopeIs(scope, identity.ClassExports)
	})
}

// refuseScope audits and answers a refusal for a scope the token lacks, and reports false. The
// challenge names the granular scope, the least that would do, so a client that asks again asks
// for no more; the body names the classic scope that would do as well (spec 129, D16).
func (s *Server) refuseScope(w http.ResponseWriter, r *http.Request, p *identity.Principal, scope string) bool {
	return s.refuseScopes(w, r, p, scopeRefusal{lacking: []string{scope}, named: []string{scope}})
}

// scopeRefusal is what a refusal for missing scopes says: the scopes that are lacking, and those
// the challenge names, which are all that the call needs. parameter is added to the challenge as
// it is, and is never made of anything a request holds.
type scopeRefusal struct {
	lacking, named []string
	parameter      string
}

// refuseScopes is refuseScope for every scope a call lacks, in one challenge.
func (s *Server) refuseScopes(w http.ResponseWriter, r *http.Request, p *identity.Principal, refusal scopeRefusal) bool {
	scopes := refusal.lacking
	if err := s.deps.Identity.RecordTokenRefused(r.Context(), s.caller(r), p.TokenID, scopes); err != nil {
		s.fail(w, r, err)
		return false
	}
	classics := identity.ClassicScopesOf(scopes)
	named, classic := strings.Join(scopes, " "), strings.Join(classics, " ")
	lacks := "the scope "
	if len(scopes) > 1 {
		lacks = "the scopes "
	}
	lacks += strings.Join(scopes, ", ") + " (part of " + strings.Join(classics, ", ") + ")."
	code, message := "token_scope", "This token lacks "+lacks
	if slices.ContainsFunc(scopes, changes) && !p.Granted().ContainsFunc(changes) {
		// A token that changes nothing says so in the words it always used.
		code, message = "token_read_only", "This token can only read. It lacks "+lacks
	}
	w.Header().Set("WWW-Authenticate", `Bearer error="insufficient_scope", scope="`+strings.Join(refusal.named, " ")+`"`+refusal.parameter)
	var b errorBody
	b.Error.Code, b.Error.Message, b.Error.Scope, b.Error.ClassicScope = code, message, named, classic
	writeJSON(w, http.StatusForbidden, b)
	return false
}

// refuseToken audits and answers a refusal that names no scope, such as the space limit, and
// reports false.
func (s *Server) refuseToken(w http.ResponseWriter, r *http.Request, p *identity.Principal, scope, code, message string) bool {
	if err := s.deps.Identity.RecordTokenRefused(r.Context(), s.caller(r), p.TokenID, []string{scope}); err != nil {
		s.fail(w, r, err)
		return false
	}
	writeError(w, http.StatusForbidden, code, message)
	return false
}

// changes says whether a scope lets a token change anything without asking. A change of
// Administration only asks, and a person approves it (spec 096, MC5), so a token of admin:write
// alone still counts as one that can only read, as it always did.
func changes(scope string) bool {
	return identity.ScopeIs(scope, identity.ClassChanges) && !identity.IsAdminScope(scope)
}

// refuseRate answers 429 with when to try again, and notes it in the audit log once a minute
// per token, so a runaway client does not fill the log.
func (s *Server) refuseRate(w http.ResponseWriter, r *http.Request, p *identity.Principal, limit string) {
	if s.credentialLimits.refusalNotes.allow(p.TokenID.String()) {
		if err := s.deps.Identity.RecordTokenRateLimited(r.Context(), s.caller(r), p.TokenID, limit); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	w.Header().Set("Retry-After", strconv.Itoa(rateLimitedRetrySeconds))
	writeError(w, http.StatusTooManyRequests, "too_many_requests", "This token made too many calls. Wait a minute.")
}
