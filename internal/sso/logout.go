// SPDX-License-Identifier: Apache-2.0

package sso

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/kenwerk/kenwerk/internal/identity"
)

// Back-channel logout (OpenID Connect Back-Channel Logout 1.0, SEC-148): the provider tells this
// instance, server to server, that a session of a person ended there.

// BackchannelEvent is the member of the events claim that makes a token a logout token.
const BackchannelEvent = "http://schemas.openid.net/event/backchannel-logout"

// ErrBadLogoutToken is a logout token that does not hold. The provider gets 400.
var ErrBadLogoutToken = errors.New("sso: the logout token does not hold")

// logoutClaims are the claims a logout token carries, beside what the verifier checks.
type logoutClaims struct {
	Subject  string                     `json:"sub"`
	SID      string                     `json:"sid"`
	IssuedAt *int64                     `json:"iat"`
	JTI      string                     `json:"jti"`
	Events   map[string]json.RawMessage `json:"events"`
	Nonce    *string                    `json:"nonce"`
}

// Logout checks a logout token and ends the sessions it names. The verifier of the provider
// checks the signature (never alg none), iss, aud and exp; this checks the rest the
// specification asks: iat, jti, the event, no nonce, and a sub or a sid. A refusal is audited
// with its reason and answered with ErrBadLogoutToken.
func (p *Provider) Logout(ctx context.Context, raw string, meta identity.RequestMeta) (int64, error) {
	verifier, _, err := p.discover(ctx)
	if err != nil {
		return 0, p.refuseLogout(ctx, "provider_unavailable", meta)
	}
	token, err := verifier.Verify(ctx, raw)
	if err != nil {
		return 0, p.refuseLogout(ctx, "bad_token", meta)
	}
	var c logoutClaims
	if err := token.Claims(&c); err != nil {
		return 0, p.refuseLogout(ctx, "bad_claims", meta)
	}
	if reason := c.problem(p.now()); reason != "" {
		return 0, p.refuseLogout(ctx, reason, meta)
	}
	return p.identity.EndProviderSessions(ctx, identity.ProviderLogout{Issuer: p.cfg.Issuer, Subject: c.Subject,
		SID: c.SID, IssuedAt: time.Unix(*c.IssuedAt, 0)}, meta)
}

// problem names what is wrong with the claims of a logout token, or "" when they hold.
func (c logoutClaims) problem(now time.Time) string {
	_, isLogout := c.Events[BackchannelEvent]
	switch {
	case c.IssuedAt == nil:
		return "no_iat"
	case time.Unix(*c.IssuedAt, 0).After(now.Add(freshSkew)):
		return "iat_ahead"
	case c.JTI == "":
		return "no_jti"
	case !isLogout:
		return "no_logout_event"
	case c.Nonce != nil:
		// An id token carries a nonce; a logout token never does, so one can never pass for the other.
		return "nonce_present"
	case c.Subject == "" && c.SID == "":
		return "no_sub_or_sid"
	}
	return ""
}

func (p *Provider) refuseLogout(ctx context.Context, reason string, meta identity.RequestMeta) error {
	if err := p.identity.RecordLogoutRefused(ctx, reason, meta); err != nil {
		return err
	}
	return fmt.Errorf("%w: %s", ErrBadLogoutToken, reason)
}
