// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/alerts"
	"github.com/kenwerk/kenwerk/internal/contact"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/keys"
	"github.com/kenwerk/kenwerk/internal/mail"
	"github.com/kenwerk/kenwerk/internal/notify"
)

// accountMailContext binds sealed account mail to the queue.
const accountMailContext = "account mail"

// accountMailer puts account mail in the mail queue. A link is a secret, so the queue
// only ever holds it sealed, and drops it once the mail has left.
type accountMailer struct {
	keyring *keys.Keyring
	// ready says whether a mail server is in force now; nil means always.
	ready func() bool
}

// Ready says whether account mail can go now. A server set in the administration can come
// and go while the process runs (spec 098).
func (m accountMailer) Ready() bool { return m.ready == nil || m.ready() }

// Send queues one mail about an account.
func (m accountMailer) Send(ctx context.Context, q db.Querier, a identity.AccountMail) error {
	body, err := json.Marshal(a)
	if err != nil {
		return fmt.Errorf("account mail: %w", err)
	}
	sealed, err := m.keyring.Seal(body, accountMailContext)
	if err != nil {
		return fmt.Errorf("account mail: %w", err)
	}
	return mail.EnqueueAccount(ctx, q, sealed)
}

// contactMailer puts a message for the administrators in the mail queue. The words are a person's
// own, so the queue holds them sealed too, under the same context as account mail, which the
// rotation of keys reseals (spec 107, D5).
type contactMailer struct {
	keyring *keys.Keyring
	// ready says whether mail can go now.
	ready func() bool
}

// Ready says whether a message can go now.
func (m contactMailer) Ready() bool { return m.ready() }

// Queue queues the message for one administrator.
func (m contactMailer) Queue(ctx context.Context, q db.Querier, recipient uuid.UUID, c contact.Mail) error {
	body, err := json.Marshal(c)
	if err != nil {
		return fmt.Errorf("contact mail: %w", err)
	}
	sealed, err := m.keyring.Seal(body, accountMailContext)
	if err != nil {
		return fmt.Errorf("contact mail: %w", err)
	}
	return mail.EnqueueContact(ctx, q, recipient, sealed)
}

// alertMailer puts an alert for the administrators in the mail queue, sealed under the context of
// account mail, which the rotation of keys reseals (spec 113, D3).
type alertMailer struct {
	keyring *keys.Keyring
	// ready says whether mail can go now.
	ready func() bool
}

// Ready says whether an alert can be mailed now.
func (m alertMailer) Ready() bool { return m.ready() }

// Queue queues the alert for one administrator.
func (m alertMailer) Queue(ctx context.Context, q db.Querier, recipient uuid.UUID, a alerts.Mail) error {
	body, err := json.Marshal(a)
	if err != nil {
		return fmt.Errorf("alert mail: %w", err)
	}
	sealed, err := m.keyring.Seal(body, accountMailContext)
	if err != nil {
		return fmt.Errorf("alert mail: %w", err)
	}
	return mail.EnqueueAlert(ctx, q, recipient, sealed)
}

// renderMail writes what the queue sends. Account mail and messages for the administrators are
// written here, because only this package holds the key. The rest is up to notify.
func (a *App) renderMail(ctx context.Context, j mail.Job) (mail.Rendered, error) {
	switch j.Kind {
	case mail.KindAccount:
		return a.renderAccountMail(ctx, j)
	case mail.KindContact:
		return a.renderContactMail(ctx, j)
	case mail.KindAlert:
		return a.renderAlertMail(ctx, j)
	}
	return a.notify.Render(ctx, j)
}

// renderAccountMail opens a mail about an account and writes it.
func (a *App) renderAccountMail(ctx context.Context, j mail.Job) (mail.Rendered, error) {
	plain, err := a.keyring.Open(j.Sealed, accountMailContext)
	if err != nil {
		return mail.Rendered{}, fmt.Errorf("account mail: %w", err)
	}
	var m identity.AccountMail
	if err := json.Unmarshal(plain, &m); err != nil {
		return mail.Rendered{}, fmt.Errorf("account mail: %w", err)
	}
	name, err := a.settings.InstanceName(ctx)
	if err != nil {
		return mail.Rendered{}, err
	}
	return mail.Rendered{Message: notify.AccountMessage(m, name)}, nil
}

// renderContactMail opens a message for the administrators and lets contact write it, for the
// administrator the row names.
func (a *App) renderContactMail(ctx context.Context, j mail.Job) (mail.Rendered, error) {
	plain, err := a.keyring.Open(j.Sealed, accountMailContext)
	if err != nil {
		return mail.Rendered{}, fmt.Errorf("contact mail: %w", err)
	}
	var m contact.Mail
	if err := json.Unmarshal(plain, &m); err != nil {
		return mail.Rendered{}, fmt.Errorf("contact mail: %w", err)
	}
	name, err := a.settings.InstanceName(ctx)
	if err != nil {
		return mail.Rendered{}, err
	}
	return a.contact.Render(ctx, j.UserID, m, name)
}

// renderAlertMail opens an alert and lets alerts write it, for the administrator the row names.
func (a *App) renderAlertMail(ctx context.Context, j mail.Job) (mail.Rendered, error) {
	plain, err := a.keyring.Open(j.Sealed, accountMailContext)
	if err != nil {
		return mail.Rendered{}, fmt.Errorf("alert mail: %w", err)
	}
	var m alerts.Mail
	if err := json.Unmarshal(plain, &m); err != nil {
		return mail.Rendered{}, fmt.Errorf("alert mail: %w", err)
	}
	name, err := a.settings.InstanceName(ctx)
	if err != nil {
		return mail.Rendered{}, err
	}
	return a.alerts.Render(ctx, j.UserID, m, name)
}
