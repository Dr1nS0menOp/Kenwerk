// SPDX-License-Identifier: Apache-2.0

package contact

import (
	"strings"
	"testing"
	"time"
)

// What the mail to an administrator holds (spec 107, D5) and which text may be sent (D8).

func TestTheMailSaysWhoWroteWhatAndNothingTypedReachesTheSubject(t *testing.T) {
	m := Mail{SenderName: "Anna\r\nSubject: urgent", SenderAddress: "anna@example.org",
		Text: "Line one\nline <b>two</b>", SentAt: time.Date(2026, 11, 30, 9, 5, 0, 0, time.UTC)}
	got := Message("admin@example.org", m, "Wiki")
	if got.To != "admin@example.org" || got.Subject != "A message for the administrators of Wiki" {
		t.Fatalf("to %q, subject %q", got.To, got.Subject)
	}
	for _, part := range []string{"Anna Subject: urgent (anna@example.org)", "30 November 2026 at 09:05 UTC",
		"Line one\nline <b>two</b>", "write to anna@example.org"} {
		if !strings.Contains(got.Text, part) {
			t.Errorf("the text lacks %q: %q", part, got.Text)
		}
	}
	if strings.Contains(got.HTML, "<b>") || !strings.Contains(got.HTML, "&lt;b&gt;") {
		t.Errorf("the HTML part is not escaped: %q", got.HTML)
	}
	if strings.Contains(got.Text, "Anna\r\n") {
		t.Error("a line break in the name starts a line of its own")
	}
}

func TestOnlyPlainTextOfAFittingLengthIsSent(t *testing.T) {
	for why, text := range map[string]string{
		"empty":            " \n\t ",
		"too long":         strings.Repeat("é", MaxTextCharacters+1),
		"an escape":        "a\x1bb",
		"a turning mark":   "a\u2066b",
		"an override mark": "a\u202eb",
	} {
		if _, err := checkText(text); err == nil {
			t.Errorf("%s: accepted", why)
		}
	}
	for why, text := range map[string]string{
		"the longest":      strings.Repeat("é", MaxTextCharacters),
		"lines and a tab":  "first\r\nsecond\n\tthird",
		"words in Hebrew":  "שלום",
		"spaces around it": "  hello  ",
	} {
		if _, err := checkText(text); err != nil {
			t.Errorf("%s: refused: %v", why, err)
		}
	}
	if got, _ := checkText("  hello \n"); got != "hello" {
		t.Errorf("the text is not trimmed: %q", got)
	}
}
