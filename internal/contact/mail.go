// SPDX-License-Identifier: Apache-2.0

package contact

import (
	"context"
	"fmt"
	"html"
	"strings"
	"unicode"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/mail"
)

// The words of the mail (D5). Nothing a person typed goes into the subject.
const (
	mailSubject = "A message for the administrators of %s"
	mailBody    = "%s (%s) sent this message to the administrators of %s on %s:\n\n%s\n\n" +
		"To answer, write to %s. You get this mail because you are an administrator of %s."
	mailTime   = "2 January 2006 at 15:04 UTC"
	mailReason = "contact"
)

// Render writes the mail of a message for one administrator at the moment it leaves. Someone who
// is no longer an administrator then gets nothing (D4).
func (s *Service) Render(ctx context.Context, recipient uuid.UUID, m Mail, instance string) (mail.Rendered, error) {
	to, still, err := s.identity.AdministratorAddress(ctx, s.pool, recipient)
	if err != nil {
		return mail.Rendered{}, err
	}
	if !still {
		return mail.Rendered{Drop: true}, nil
	}
	return mail.Rendered{Message: Message(to, m, instance)}, nil
}

// Message writes the mail of m for the administrator at address to. The text is plain, and its
// HTML part the same text escaped.
func Message(to string, m Mail, instance string) mail.Message {
	name := oneLine(m.SenderName)
	text := fmt.Sprintf(mailBody, name, m.SenderAddress, instance, m.SentAt.UTC().Format(mailTime), m.Text,
		m.SenderAddress, instance)
	return mail.Message{To: to, Subject: fmt.Sprintf(mailSubject, instance), Text: text,
		HTML: "<pre>" + html.EscapeString(text) + "</pre>", Reason: mailReason}
}

// oneLine keeps a name on its line: a line break or control character in it cannot start a part
// of the mail that seems to come from Kenwerk.
func oneLine(s string) string {
	return strings.Join(strings.FieldsFunc(s, unicode.IsControl), " ")
}
