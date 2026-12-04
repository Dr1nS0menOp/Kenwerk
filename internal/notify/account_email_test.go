// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/identity"
)

// The mails of a change of address have their own words, and only the one to the new address
// carries the link (spec 108, D3).
func TestTheMailsOfAChangeOfAddressSayWhatHappened(t *testing.T) {
	for _, c := range []struct {
		kind, link string
	}{
		{identity.MailEmailChangeConfirm, "https://wiki.example.com/me/email/confirm?token=abc"},
		{identity.MailEmailChangeRequested, ""},
		{identity.MailEmailChanged, ""},
	} {
		m := AccountMessage(identity.AccountMail{To: "anna@example.com", Kind: c.kind, Link: c.link}, "Our wiki")
		if !strings.Contains(m.Subject, "Our wiki") || !strings.Contains(m.Text, "Our wiki") || strings.Contains(m.Text, "%!") {
			t.Errorf("%s: %q %q", c.kind, m.Subject, m.Text)
		}
		if c.link != "" && !strings.Contains(m.Text, c.link) {
			t.Errorf("%s leaves out its link: %q", c.kind, m.Text)
		}
	}
}
