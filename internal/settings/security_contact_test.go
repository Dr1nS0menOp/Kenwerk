// SPDX-License-Identifier: Apache-2.0

package settings

import (
	"strings"
	"testing"
)

// The address for security reports is one line of security.txt (spec 113, D13).

func TestAContactThatIsNotOneMailOrHTTPSAddressIsRefused(t *testing.T) {
	for _, contact := range []string{
		"security@example.com",
		"http://example.com/security",
		"ftp://example.com",
		"mailto:security@example.com\r\nContact: mailto:someone@example.org",
		"mailto:security@example.com security@example.org",
		"mailto:security@example.com\t",
		"mailto:security@example.com?subject=hello",
		"mailto:security@example.com#part",
		"mailto:@example.com",
		"mailto:security@",
		"mailto:securityexample.com",
		"mailto:a@b@example.com",
		"https://user@example.com/security",
		"https:///security",
		"https://example.com/\u0085",
		"https://example.com/a b",
		"https://example.com/ ",
		"mailto:" + strings.Repeat("a", maxSecurityContact) + "@example.com",
	} {
		if SecurityContactValid(contact) {
			t.Errorf("%q was taken", contact)
		}
	}
}

func TestAMailOrHTTPSAddressOrNothingIsTaken(t *testing.T) {
	for _, contact := range []string{
		"",
		"mailto:security@example.com",
		"https://example.com/security",
		"https://example.com/.well-known/report?via=security.txt",
		"mailto:" + strings.Repeat("a", maxSecurityContact-len("mailto:@example.com")) + "@example.com",
	} {
		if !SecurityContactValid(contact) {
			t.Errorf("%q was refused", contact)
		}
	}
}
