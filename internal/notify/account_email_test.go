// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/identity"
)

// The mails about a task of the worker name the instance, the detail of the task and the link to
// the Worker section, each once and in its place; no verb is left unfilled (spec 118, D30).
func TestTheMailsAboutATaskOfTheWorkerCarryTheDetailAndTheLink(t *testing.T) {
	for _, kind := range []string{mailWorkerTaskAsked, mailWorkerTaskFailed} {
		m := AccountMessage(identity.AccountMail{To: "root@example.com", Kind: kind, Detail: "Remove 12 backups. Asked by Dana.",
			Link: "https://wiki.example.com/admin/worker"}, "Our wiki")
		if !strings.Contains(m.Subject, "Our wiki") || strings.Contains(m.Text, "%!") || strings.Contains(m.Subject, "%!") {
			t.Errorf("%s: %q %q", kind, m.Subject, m.Text)
		}
		for _, want := range []string{"Remove 12 backups. Asked by Dana.", "https://wiki.example.com/admin/worker"} {
			if strings.Count(m.Text, want) != 1 {
				t.Errorf("%s says %q %d times: %q", kind, want, strings.Count(m.Text, want), m.Text)
			}
		}
		if strings.Index(m.Text, "Remove 12") > strings.Index(m.Text, "https://") {
			t.Errorf("%s puts the link before the detail: %q", kind, m.Text)
		}
	}
}

// The mails of a change of address have their own words, and only the one to the new address
// carries the link (spec 108, D3).
func TestTheMailsOfAChangeOfAddressSayWhatHappened(t *testing.T) {
	for _, c := range []struct {
		kind, link string
	}{
		{identity.MailEmailChangeConfirm, "https://wiki.example.com/me/email?token=abc"},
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
