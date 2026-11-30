// SPDX-License-Identifier: Apache-2.0

// Package contact is the way to reach the administrators of the instance (spec 107): their own
// message on the contact page, a switch for the contact form, and the form itself, which mails
// what a person writes to every administrator through the mail queue.
package contact

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/outbox"
	"github.com/kenwerk/kenwerk/internal/settings"
)

// settingKey is where the message and the switch are stored; it is no section of the settings, so
// the generic route of the sections cannot write past the document gate (D1).
const settingKey = "contact"

// The fields, as the API and a refusal name them.
const (
	FieldMessage     = "message"
	FieldFormEnabled = "form_enabled"
	FieldText        = "text"
)

// MaxTextCharacters is the longest message a person may send, after trimming (D8).
const MaxTextCharacters = 4000

// The codes of a send that cannot go (D6).
const (
	CodeFormOff      = "contact_form_off"
	CodeMailNotSetUp = "mail_not_set_up"
	CodeNoRecipients = "no_recipients"
)

// ActionSent is the audit action of a message sent to the administrators (D12).
const ActionSent = "contact.sent"

// stored is what the settings row holds. A switch that is absent is on (D3).
type stored struct {
	Message     *document.Node `json:"message"`
	FormEnabled *bool          `json:"form_enabled,omitempty"`
	ChangedAt   *time.Time     `json:"changed_at,omitempty"`
	ChangedBy   *uuid.UUID     `json:"changed_by,omitempty"`
}

func (s stored) formOn() bool { return s.FormEnabled == nil || *s.FormEnabled }

// View is what a person reads on the contact page. A nil message means the standard one.
type View struct {
	Message     *document.Node `json:"message"`
	FormEnabled bool           `json:"form_enabled"`
	MailReady   bool           `json:"mail_ready"`
}

// Person is who changed the message last, as the administration shows them.
type Person struct {
	ID     uuid.UUID `json:"id"`
	Name   string    `json:"name"`
	Active bool      `json:"active"`
}

// AdminView is what the administration reads: the message, the switch, whether mail can go, who
// changed it last and the limits of the message.
type AdminView struct {
	Message     *document.Node              `json:"message"`
	FormEnabled bool                        `json:"form_enabled"`
	MailReady   bool                        `json:"mail_ready"`
	ChangedAt   *time.Time                  `json:"changed_at"`
	ChangedBy   *Person                     `json:"changed_by"`
	Limits      document.HeaderFooterLimits `json:"limits"`
}

// Input is a change: the message as a document, or null for none, and the switch.
type Input struct {
	Message     json.RawMessage `json:"message"`
	FormEnabled *bool           `json:"form_enabled"`
}

// SendInput is what a person sends.
type SendInput struct {
	Text string `json:"text"`
}

// Sent says how many administrators a message went to.
type Sent struct {
	Recipients int `json:"recipients"`
}

// Mail is one message as it waits in the queue, sealed, for one administrator (D5). It holds
// nothing of a page and no secret.
type Mail struct {
	SenderName    string    `json:"sender_name"`
	SenderAddress string    `json:"sender_address"`
	Text          string    `json:"text"`
	SentAt        time.Time `json:"sent_at"`
}

// Mailer puts a message in the mail queue, sealed, and says whether mail can go now.
type Mailer interface {
	Ready() bool
	Queue(ctx context.Context, q db.Querier, recipient uuid.UUID, m Mail) error
}

// Service keeps the message and sends what people write.
type Service struct {
	pool     *pgxpool.Pool
	identity *identity.Service
	mailer   Mailer
	now      func() time.Time
}

// NewService creates the service.
func NewService(pool *pgxpool.Pool, id *identity.Service, mailer Mailer) *Service {
	return &Service{pool: pool, identity: id, mailer: mailer, now: time.Now}
}

// read gives the stored message and switch, in one statement.
func read(ctx context.Context, q db.Querier) (stored, error) {
	raw, err := settings.LoadEach(ctx, q, settingKey)
	if err != nil {
		return stored{}, err
	}
	return decode(raw)
}

// decode reads the stored value from what LoadEach or LoadEachLocked gave.
func decode(raw map[string][]byte) (stored, error) {
	var v stored
	if value, ok := raw[settingKey]; ok {
		if err := json.Unmarshal(value, &v); err != nil {
			return stored{}, fmt.Errorf("contact: the stored value: %w", err)
		}
	}
	return v, nil
}

// ForPeople gives what the contact page shows. The route requires use of the product.
func (s *Service) ForPeople(ctx context.Context) (View, error) {
	v, err := read(ctx, s.pool)
	if err != nil {
		return View{}, err
	}
	return View{Message: v.Message, FormEnabled: v.formOn(), MailReady: s.mailer.Ready()}, nil
}

// ForAdministration reads the message for the administration. The route requires administrator.
func (s *Service) ForAdministration(ctx context.Context) (AdminView, error) {
	v, err := read(ctx, s.pool)
	if err != nil {
		return AdminView{}, err
	}
	return s.adminView(ctx, v)
}

func (s *Service) adminView(ctx context.Context, v stored) (AdminView, error) {
	view := AdminView{Message: v.Message, FormEnabled: v.formOn(), MailReady: s.mailer.Ready(),
		ChangedAt: v.ChangedAt, Limits: document.ContactMessageLimitsInForce()}
	if v.ChangedBy == nil {
		return view, nil
	}
	person := Person{ID: *v.ChangedBy}
	u, err := s.identity.GetUser(ctx, s.pool, *v.ChangedBy)
	switch {
	case apperr.IsNotFound(err):
		// Removed since: the administration shows that the person is no longer active.
	case err != nil:
		return AdminView{}, err
	default:
		person.Name, person.Active = u.DisplayName, u.Status == identity.StatusActive
	}
	view.ChangedBy = &person
	return view, nil
}

// Set stores a new message and switch. It checks administration itself, refuses a message outside
// the subset of D2 before it stores anything, and refuses a form that is off without a message of
// the administrators' own (D3). A change is audited with what changed, in the same transaction; a
// save that changes nothing writes nothing.
func (s *Service) Set(ctx context.Context, c identity.Caller, in Input) (AdminView, error) {
	allowed, err := s.identity.HasGlobalPermission(ctx, c.UserID, identity.PermAdministrator)
	if err != nil {
		return AdminView{}, err
	}
	if !allowed {
		return AdminView{}, apperr.Forbidden()
	}
	if in.FormEnabled == nil {
		return AdminView{}, apperr.InvalidFields("invalid", []apperr.FieldProblem{{Field: FieldFormEnabled,
			Problem: "missing", Message: "Say whether the contact form is on."}})
	}
	message, err := content(in.Message)
	if err != nil {
		return AdminView{}, err
	}
	if !*in.FormEnabled && message == nil {
		return AdminView{}, apperr.InvalidFields("invalid", []apperr.FieldProblem{{Field: FieldFormEnabled,
			Problem: "needs_message",
			Message: "The contact form can only be off while the administrators' own message says how to get help."}})
	}
	var after stored
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		after, err = s.store(ctx, tx, c, message, *in.FormEnabled)
		return err
	})
	if err != nil {
		return AdminView{}, err
	}
	return s.adminView(ctx, after)
}

// store compares with what is stored under a row lock, and stores, audits and enqueues a change.
func (s *Service) store(ctx context.Context, tx pgx.Tx, c identity.Caller, message *document.Node, formOn bool) (stored, error) {
	raw, err := settings.LoadEachLocked(ctx, tx, settingKey)
	if err != nil {
		return stored{}, err
	}
	before, err := decode(raw)
	if err != nil {
		return stored{}, err
	}
	changes := map[string]any{}
	if !sameContent(before.Message, message) {
		change := map[string]any{"before": before.Message, "after": message}
		if message == nil {
			change["removed"] = true
		}
		changes[FieldMessage] = change
	}
	if before.formOn() != formOn {
		changes[FieldFormEnabled] = map[string]any{"before": before.formOn(), "after": formOn}
	}
	if len(changes) == 0 {
		return before, nil
	}
	now, by := s.now().UTC(), c.UserID
	after := stored{Message: message, FormEnabled: &formOn, ChangedAt: &now, ChangedBy: &by}
	value, err := json.Marshal(after)
	if err != nil {
		return stored{}, err
	}
	if err := settings.Store(ctx, tx, settingKey, value); err != nil {
		return stored{}, err
	}
	if _, err := audit.Record(ctx, tx, c.Event("settings.updated", "settings", settingKey, "",
		map[string]any{"key": settingKey, "changes": changes})); err != nil {
		return stored{}, err
	}
	_, err = outbox.Enqueue(ctx, tx, "settings.updated", map[string]any{"key": settingKey})
	return after, err
}

func sameContent(a, b *document.Node) bool {
	if a == nil || b == nil {
		return a == b
	}
	x, errA := document.Marshal(*a)
	y, errB := document.Marshal(*b)
	return errA == nil && errB == nil && bytes.Equal(x, y)
}

// content checks the message of a change; null and an empty document are no message.
func content(raw json.RawMessage) (*document.Node, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	n, err := document.ContactMessageContent(raw)
	var refusal *document.HeaderFooterRefusal
	if errors.As(err, &refusal) {
		return nil, apperr.InvalidFields("invalid", []apperr.FieldProblem{{Field: FieldMessage, Problem: refusal.Problem,
			Message: "The message cannot be stored. " + refusal.Reason}})
	}
	return n, err
}

// Send mails what a person wrote to every administrator of the instance (D4 to D8). It checks use
// of the product itself, and refuses while the form is off, while mail is not set up and while
// there is nobody to receive it, before anything is queued. The flood limit is the route's (D7).
func (s *Service) Send(ctx context.Context, c identity.Caller, in SendInput) (Sent, error) {
	allowed, err := s.identity.HasGlobalPermission(ctx, c.UserID, identity.PermUseProduct)
	if err != nil {
		return Sent{}, err
	}
	if !allowed {
		return Sent{}, apperr.Forbidden()
	}
	text, err := checkText(in.Text)
	if err != nil {
		return Sent{}, err
	}
	var sent Sent
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		sent, err = s.queue(ctx, tx, c, text)
		return err
	})
	return sent, err
}

func (s *Service) queue(ctx context.Context, tx pgx.Tx, c identity.Caller, text string) (Sent, error) {
	v, err := read(ctx, tx)
	if err != nil {
		return Sent{}, err
	}
	if !v.formOn() {
		return Sent{}, apperr.Conflict(CodeFormOff, "The contact form is switched off.")
	}
	if !s.mailer.Ready() {
		return Sent{}, apperr.Conflict(CodeMailNotSetUp, "Messages cannot be sent now, because mail is not set up.")
	}
	recipients, err := s.identity.AdministratorRecipients(ctx, tx)
	if err != nil {
		return Sent{}, err
	}
	if len(recipients) == 0 {
		return Sent{}, apperr.Conflict(CodeNoRecipients, "There is no administrator to receive the message.")
	}
	sender, err := s.identity.GetUser(ctx, tx, c.UserID)
	if err != nil {
		return Sent{}, err
	}
	m := Mail{SenderName: sender.DisplayName, SenderAddress: sender.Email, Text: text, SentAt: s.now().UTC()}
	for _, r := range recipients {
		if err := s.mailer.Queue(ctx, tx, r.ID, m); err != nil {
			return Sent{}, err
		}
	}
	// The text stays out of the audit log, which is kept for years (D12).
	if _, err := audit.Record(ctx, tx, c.Event(ActionSent, "contact", c.UserID.String(), "",
		map[string]any{"recipients": len(recipients)})); err != nil {
		return Sent{}, err
	}
	return Sent{Recipients: len(recipients)}, nil
}

// checkText gives the text to send, trimmed, or refuses it: empty, too long, or holding a character
// that could make the mail look like something else (D8).
func checkText(raw string) (string, error) {
	text := strings.TrimSpace(raw)
	refuse := func(problem, message string) error {
		return apperr.InvalidFields("invalid", []apperr.FieldProblem{{Field: FieldText, Problem: problem, Message: message}})
	}
	switch n := utf8.RuneCountInString(text); {
	case !utf8.ValidString(text):
		return "", refuse("text_not_allowed", "The message holds something that is not text.")
	case n == 0:
		return "", refuse("missing", "Write a message first.")
	case n > MaxTextCharacters:
		return "", refuse("too_long", fmt.Sprintf("A message may be at most %d characters.", MaxTextCharacters))
	}
	if strings.ContainsFunc(text, isRefusedCharacter) {
		return "", refuse("text_not_allowed", "The message holds a control character or one that turns text around.")
	}
	return text, nil
}

// isRefusedCharacter is a control character other than a line break or a tab, or one that
// overrides or isolates the direction of text.
func isRefusedCharacter(r rune) bool {
	switch r {
	case '\n', '\r', '\t':
		return false
	}
	return unicode.IsControl(r) || (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069)
}
