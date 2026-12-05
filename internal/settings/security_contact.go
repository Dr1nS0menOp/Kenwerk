// SPDX-License-Identifier: Apache-2.0

package settings

import (
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"
)

// maxSecurityContact is the longest address for security reports (spec 113, D13).
const maxSecurityContact = 300

// SecurityContactValid says whether contact may be the address for security reports: empty, or
// one mailto: address with exactly one @ and nothing after the address, or one https: address
// with a host and without a user name, at most 300 characters, without spaces or control
// characters, so it stays one line of security.txt (RFC 9116).
func SecurityContactValid(contact string) bool {
	if contact == "" {
		return true
	}
	if utf8.RuneCountInString(contact) > maxSecurityContact || strings.ContainsFunc(contact, isBreakOrSpace) {
		return false
	}
	u, err := url.Parse(contact)
	if err != nil {
		return false
	}
	switch u.Scheme {
	case "mailto":
		return isOneMailAddress(u)
	case "https":
		return u.Host != "" && u.User == nil
	}
	return false
}

// isOneMailAddress says whether a mailto: address names exactly one mailbox and nothing else.
func isOneMailAddress(u *url.URL) bool {
	local, domain, found := strings.Cut(u.Opaque, "@")
	return found && local != "" && domain != "" && !strings.ContainsAny(domain, "@/?#") &&
		u.RawQuery == "" && u.Fragment == ""
}

func isBreakOrSpace(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }
