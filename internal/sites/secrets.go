// SPDX-License-Identifier: Apache-2.0

package sites

import "regexp"

// secretPatterns are what often holds a secret on a page: the block of a private key, or a
// password, key or token given a value. Words that only speak of a password do not match
// (SEC-384).
var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY( BLOCK)?-----`),
	regexp.MustCompile(`(?i)\b(password|passwd|pwd|secret|api[_-]?key|access[_-]?key|client[_-]?secret|token)\s*[:=]\s*["']?[^\s"'<>]{4,}`),
}

// looksLikeSecret says whether text seems to hold a secret. A build only warns about it, in its
// report, because the page may explain such a thing rather than hold one; the report names the
// page and never what was found.
func looksLikeSecret(text string) bool {
	for _, p := range secretPatterns {
		if p.MatchString(text) {
			return true
		}
	}
	return false
}
