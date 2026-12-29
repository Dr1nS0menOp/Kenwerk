// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"bytes"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/jsonfault"
	"github.com/kenwerk/kenwerk/internal/settings"
	"github.com/kenwerk/kenwerk/internal/sso"
)

// BackchannelLogoutPath is where the identity provider tells this instance that a session ended
// there (OpenID Connect Back-Channel Logout 1.0, SEC-148, spec 117 D12). An operator gives it
// to the provider as the back-channel logout URI.
const BackchannelLogoutPath = "/api/v1/auth/oidc/backchannel-logout"

// What a provider may send, and how often. A logout token is a signed JWT of a few hundred
// bytes; a provider sends one per session that ends, so a few a second per address is plenty.
// The limit for all addresses together keeps a flood from reaching the signature check.
const (
	maxLogoutTokenBytes     = 16 << 10
	logoutTokensPerAddress  = 30
	logoutTokensPerInstance = 300
	logoutTokenWindow       = time.Minute
	logoutTokenInstanceKey  = "all"
	logoutTokenField        = "logout_token"
	loginSectionRoute       = "PUT /api/v1/admin/settings/" + settings.SectionLogin
	codeNoIdentityProvider  = "no_identity_provider"
)

func (s *Server) registerProviderOnlyRoutes() {
	r := s.router
	// Public: the provider calls it server to server, without a session or a cookie. The token
	// is checked by the signature of the provider, its issuer, audience, age and event; the
	// body and how often an address may send are limited, and every refusal is audited.
	r.HandleFunc("POST "+BackchannelLogoutPath, Public, s.handleBackchannelLogout)
	// The rule and the ways in change how everyone logs in: an administrator with a fresh proof
	// of who they are (spec 117, D2). Letting accounts of the provider in another way again is a
	// confirmed change, through PUT /api/v1/admin/settings/login/confirmed.
	r.HandleFunc(loginSectionRoute, Sensitive(SessionOnly(Permission(identity.PermAdministrator))), s.handleLoginSectionSet)
}

// handleLoginSectionSet stores the login section after checking it fits the provider configured.
func (s *Server) handleLoginSectionSet(w http.ResponseWriter, r *http.Request) {
	body, err := readBody(w, r, maxSmallBody)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.checkLoginFitsProvider(body); err != nil {
		s.fail(w, r, err)
		return
	}
	v, err := s.deps.Settings.SetSection(r.Context(), s.caller(r), settings.SectionLogin, bytes.NewReader(body))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// checkLoginFitsProvider refuses a login section that needs an identity provider when none is
// configured: the rule, or a login page that shows only the provider (spec 117, D1 and D10).
func (s *Server) checkLoginFitsProvider(body []byte) error {
	decoded, err := settings.DecodeSection(settings.SectionLogin, bytes.NewReader(body))
	if err != nil {
		return err
	}
	return loginFitsProvider(*decoded.(*settings.Login), s.deps.SSO.Provider() != nil)
}

// loginFitsProvider is the check of checkLoginFitsProvider, apart from where it reads.
func loginFitsProvider(l settings.Login, hasProvider bool) error {
	if hasProvider {
		return nil
	}
	if l.ProviderOnly || (!l.ShowPassword && !l.ShowPasskeys) {
		return apperr.Conflict(codeNoIdentityProvider,
			"The rule, and a login page that shows only the identity provider, need one configured first.")
	}
	return nil
}

// handleBackchannelLogout ends the sessions a logout token of the provider names. It answers 200
// or 400, never with a body a provider would need, and never lets a cache keep the answer.
func (s *Server) handleBackchannelLogout(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	meta := metaFrom(r)
	if !s.logoutsByAddress.allow(addressKey(meta.IP)) || !s.logoutsAll.allow(logoutTokenInstanceKey) {
		w.Header().Set("Retry-After", strconv.Itoa(int(logoutTokenWindow.Seconds())))
		writeError(w, http.StatusTooManyRequests, "rate_limited", "Too many requests. Try again later.")
		return
	}
	p := s.deps.SSO.Provider()
	if p == nil {
		s.fail(w, r, apperr.NotFound())
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxLogoutTokenBytes)
	if err := r.ParseForm(); err != nil {
		badBody(w, err)
		return
	}
	raw := r.PostForm.Get(logoutTokenField)
	if raw == "" {
		badBody(w, jsonfault.Missing(logoutTokenField))
		return
	}
	_, err := p.Logout(r.Context(), raw, meta)
	if errors.Is(err, sso.ErrBadLogoutToken) {
		writeError(w, http.StatusBadRequest, "invalid_request", "The logout token does not hold.")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusOK)
}
