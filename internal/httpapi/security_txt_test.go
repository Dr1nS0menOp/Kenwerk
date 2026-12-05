// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"strings"
	"testing"
	"time"
)

// The file of RFC 9116 (spec 113, D13, D14).

func TestSecurityTextExpiresLessThanAYearAheadAndIsTheSameAllDay(t *testing.T) {
	morning := time.Date(2026, 12, 5, 0, 0, 1, 0, time.UTC)
	evening := time.Date(2026, 12, 5, 23, 59, 59, 0, time.UTC)
	text := securityText("mailto:security@example.com", "https://wiki.example.com", morning)
	if text != securityText("mailto:security@example.com", "https://wiki.example.com", evening) {
		t.Fatal("the file changes within a day")
	}
	want := "# Where to report a weakness of this installation of Kenwerk.\n" +
		"Contact: mailto:security@example.com\n" +
		"Expires: 2027-06-03T00:00:00Z\n" +
		"Preferred-Languages: en\n" +
		"Canonical: https://wiki.example.com/.well-known/security.txt\n"
	if text != want {
		t.Fatalf("got\n%s\nwant\n%s", text, want)
	}
}

func TestSecurityTextNamesNoCanonicalAddressOnPlainHTTP(t *testing.T) {
	text := securityText("https://example.com/security", "http://localhost:8080", time.Now())
	if strings.Contains(text, "Canonical:") || !strings.Contains(text, "Contact: https://example.com/security\n") {
		t.Fatalf("on plain http: %s", text)
	}
}
