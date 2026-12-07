// SPDX-License-Identifier: Apache-2.0

package alerts

import (
	"context"
	"fmt"
	"html"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/mail"
)

// words are the subject and the opening of the mail of one kind (D8). The subject has room for
// the instance name; the opening for the count, where the kind has one.
type words struct {
	subject string
	opening string
	// page is where in the console the administrator looks: a path under the console.
	page string
}

var kindWords = map[string]words{
	KindChainFailed: {"The audit log of %s failed its daily check",
		"The daily check of the audit log found that the chain does not hold. The log may have been changed. Open System health and follow the incident steps of the operations guide.",
		"/system"},
	KindAdministratorAdded: {"A new administrator on %s",
		"%d account(s) became an administrator. If you did not expect this, look in the audit log at once: it says who gave the right and to whom.",
		"/audit?action=permission.global.granted"},
	KindAccessRecovered: {"An administrator recovered access on %s",
		"An administrator recovered access to a space or a page %d time(s). The audit log says who, where, and the reason they gave.",
		"/audit?action=access.recovered"},
	KindFailedLogins: {"Many failed logins on %s",
		"There were %d failed logins in a short time. Someone may be guessing passwords. The audit log lists them.",
		"/audit?action=auth.login"},
	KindRefusals: {"Many refused requests on %s",
		"%d requests were refused in a short time. Someone may be probing what they can reach. The audit log lists them.",
		"/audit?action=access.denied"},
}

// mailFooter says why the administrator gets the mail, and how often.
const mailFooter = "You get this mail because you are an administrator of %s. Each kind of alert is mailed at most once an hour; what happens in between follows in the next one."

// mailReason names the mail for the queue's list in the console.
const mailReason = "alert"

// Render writes the mail of an alert for one administrator at the moment it leaves. Someone who
// is no longer an administrator then gets nothing (D3), and a kind this release does not know is
// dropped rather than sent without words.
func (s *Service) Render(ctx context.Context, recipient uuid.UUID, m Mail, instance string) (mail.Rendered, error) {
	if _, known := kindWords[m.Kind]; !known {
		return mail.Rendered{Drop: true}, nil
	}
	to, still, err := s.identity.AdministratorAddress(ctx, s.pool, recipient)
	if err != nil {
		return mail.Rendered{}, err
	}
	if !still {
		return mail.Rendered{Drop: true}, nil
	}
	return mail.Rendered{Message: Message(to, m, instance, s.console)}, nil
}

// Message writes the mail of an alert of a known kind for the administrator at address to. The
// text is plain, and its HTML part the same text escaped.
func Message(to string, m Mail, instance, console string) mail.Message {
	w := kindWords[m.Kind]
	opening := w.opening
	if m.Kind != KindChainFailed {
		opening = fmt.Sprintf(w.opening, m.Count)
	}
	text := opening + "\n\n" + console + w.page + "\n\n" + fmt.Sprintf(mailFooter, instance)
	return mail.Message{To: to, Subject: fmt.Sprintf(w.subject, instance), Text: text,
		HTML: "<pre>" + html.EscapeString(text) + "</pre>", Reason: mailReason}
}
