// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/settings"
)

// SecurityTxtPath is where a finder looks for whom to tell (RFC 9116).
const SecurityTxtPath = "/.well-known/security.txt"

// securityTxtExpiresAfter is how far ahead the file says it holds: less than the year RFC 9116
// recommends (spec 113, D14).
const securityTxtExpiresAfter = 180 * 24 * time.Hour

func (s *Server) registerSecurityTxtRoute() {
	// Public: a finder of a weakness has no account; the file holds only the address an operator
	// chose to publish. It is registered always, so an unset contact is a plain 404 (spec 113, D13).
	s.router.HandleFunc("GET "+SecurityTxtPath, Public, s.handleSecurityTxt)
}

func (s *Server) handleSecurityTxt(w http.ResponseWriter, r *http.Request) {
	// The same limit as the other public read of the settings (spec 090).
	if PrincipalFrom(r.Context()) == nil && !s.appearanceCalls.allow(addressKey(metaFrom(r).IP)) {
		w.Header().Set("Retry-After", strconv.Itoa(int(appearanceWindow.Seconds())))
		writeError(w, http.StatusTooManyRequests, "rate_limited", "Too many requests. Try again later.")
		return
	}
	a, err := s.deps.Settings.Appearance(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	contact := a.General.SecurityContact
	// Checked again here: a value that did not come through the settings route must not add a
	// line of its own to the file.
	if contact == "" || !settings.SecurityContactValid(contact) {
		writeError(w, http.StatusNotFound, "not_found", "This installation names no address for security reports.")
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "public, max-age=3600")
	_, _ = w.Write([]byte(securityText(contact, s.deps.Config.PublicOrigin(), time.Now())))
}

// securityContactMayChange says whether a new general section may be stored: a change of the
// address for security reports needs a login confirmed within identity.ReauthWindow, so a stolen
// session cannot send finders elsewhere (spec 113, D15). The rest of the section needs none. A
// body that does not parse is left to the section's own check. It answers the request when it
// refuses.
func (s *Server) securityContactMayChange(w http.ResponseWriter, r *http.Request, body []byte) bool {
	var in struct {
		SecurityContact string `json:"security_contact"`
	}
	if json.Unmarshal(body, &in) != nil {
		return true
	}
	a, err := s.deps.Settings.Appearance(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return false
	}
	p := PrincipalFrom(r.Context())
	if in.SecurityContact == a.General.SecurityContact || (p != nil && time.Since(p.ConfirmedAt) <= identity.ReauthWindow) {
		return true
	}
	s.refuse(w, r, "stale_login", "reauth_required", "Confirm who you are to do this.")
	return false
}

// securityText writes the file of RFC 9116 for the contact. Expires is the start of the day in
// UTC plus securityTxtExpiresAfter, so the file is the same all day. Canonical is only written for
// an https address, which the RFC requires of it.
func securityText(contact, origin string, now time.Time) string {
	day := now.UTC().Truncate(24 * time.Hour)
	var b strings.Builder
	b.WriteString("# Where to report a weakness of this installation of Kenwerk.\n")
	b.WriteString("Contact: " + contact + "\n")
	b.WriteString("Expires: " + day.Add(securityTxtExpiresAfter).Format(time.RFC3339) + "\n")
	b.WriteString("Preferred-Languages: en\n")
	if strings.HasPrefix(origin, "https://") {
		b.WriteString("Canonical: " + origin + SecurityTxtPath + "\n")
	}
	return b.String()
}
