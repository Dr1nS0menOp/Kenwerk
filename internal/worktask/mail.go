// SPDX-License-Identifier: Apache-2.0

package worktask

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/identity"
)

// The kinds of mail about tasks; notify holds their words, spelled out there because notify does
// not import this package.
const (
	// MailAsked goes to every system administrator when a task of the second or third tier is
	// asked for (CSL-454).
	MailAsked = "worker_task_asked"
	// MailFailed goes to the administrators when a task failed (CSL-442).
	MailFailed = "worker_task_failed"
)

// mailFailureAtMost is how often a kind of task that keeps failing is mailed about: failures
// within it fold into the mail already sent, as the failures of backups do (spec 058, D6).
const mailFailureAtMost = 12 * time.Hour

// mailRequest tells every system administrator that a task of the second or third tier was asked
// for, with who, when and from which address, in the transaction that asked (CSL-454, CSL-711).
func (s *Service) mailRequest(ctx context.Context, tx pgx.Tx, a Ask, words string, tier Tier) error {
	if !s.mailReady() {
		return nil
	}
	var now time.Time
	if err := tx.QueryRow(ctx, "SELECT now()").Scan(&now); err != nil {
		return err
	}
	who := a.Name
	if who == "" {
		who = "An administrator"
	}
	detail := fmt.Sprintf("%s asked at %s, from %s, to %s.", who, now.UTC().Format("2006-01-02 15:04 UTC"), addressOf(a.Caller), words)
	if tier == TierCode {
		detail += " The worker waits for a confirmation code from its log before it does anything. Until it runs, any administrator can cancel it in the Worker section."
	}
	recipients, err := s.people.SystemAdministratorRecipients(ctx, tx)
	if err != nil {
		return fmt.Errorf("worktask: list the system administrators: %w", err)
	}
	for _, r := range recipients {
		if err := s.mailer.Send(ctx, tx, identity.AccountMail{To: r.Email, Kind: MailAsked, Link: s.console, Detail: detail}); err != nil {
			return err
		}
	}
	return nil
}

// mailReady says whether a mail goes now.
func (s *Service) mailReady() bool { return s.mailer != nil && s.mailer.Ready() }

func addressOf(c identity.Caller) string {
	if c.Meta.IP == "" {
		return "an address that was not recorded"
	}
	return c.Meta.IP
}

// MailFailures mails the administrators about tasks that failed since the last look, at most once
// per kind of task in 12 hours; failures within those 12 hours are folded into the mail already
// sent. A server node runs it every few minutes, because only the server holds the key that seals
// mail; the worker only writes the rows (CSL-442, D30).
func (s *Service) MailFailures(ctx context.Context) error {
	// A failure that waits for a mail server stays unmailed, and is mailed once one is in force.
	if !s.mailReady() {
		return nil
	}
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT t.kind FROM ops.tasks t
		WHERE t.state = $1 AND t.finished_at > COALESCE((SELECT m.through FROM ops.task_mails m WHERE m.kind = t.kind), '-infinity')
		ORDER BY t.kind`, StateFailed)
	if IsMissingTable(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("worktask: look for failures: %w", err)
	}
	kinds, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return fmt.Errorf("worktask: look for failures: %w", err)
	}
	for _, kind := range kinds {
		if err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error { return s.mailFailure(ctx, tx, kind) }); err != nil {
			return fmt.Errorf("worktask: mail the failure of %s: %w", kind, err)
		}
	}
	return nil
}

func (s *Service) mailFailure(ctx context.Context, tx pgx.Tx, kind string) error {
	// The lock makes two nodes that look at once send one mail, not two.
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext($1))", "worker task mail "+kind); err != nil {
		return err
	}
	var sentAt *time.Time
	var now time.Time
	err := tx.QueryRow(ctx, `SELECT (SELECT sent_at FROM ops.task_mails WHERE kind = $1), now()`, kind).Scan(&sentAt, &now)
	if err != nil {
		return err
	}
	var step string
	var params Params
	err = tx.QueryRow(ctx, `SELECT step, params FROM ops.tasks WHERE kind = $1 AND state = $2
		ORDER BY finished_at DESC LIMIT 1`, kind, StateFailed).Scan(&step, &params)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	mailed := sentAt != nil && now.Sub(*sentAt) < mailFailureAtMost
	if !mailed {
		if err := s.sendFailure(ctx, tx, kind, step, params); err != nil {
			return err
		}
	}
	// What failed up to now is mailed or folded into a mail; the one statement reads the newest
	// end and writes it, so a failure that ends after it is looked at next time.
	_, err = tx.Exec(ctx, `INSERT INTO ops.task_mails (kind, sent_at, through)
		SELECT $1::text, $2::timestamptz, max(finished_at) FROM ops.tasks WHERE kind = $1 AND state = $3
		ON CONFLICT (kind) DO UPDATE SET through = EXCLUDED.through,
			sent_at = CASE WHEN $4 THEN ops.task_mails.sent_at ELSE EXCLUDED.sent_at END`, kind, now, StateFailed, mailed)
	return err
}

func (s *Service) sendFailure(ctx context.Context, tx pgx.Tx, kind, step string, params Params) error {
	words := "a task this release does not know"
	if k := s.currentKinds().Find(kind); k != nil {
		words = k.Words(params)
	}
	detail := fmt.Sprintf("The task to %s failed. %s", words, step)
	recipients, err := s.people.AdministratorRecipients(ctx, tx)
	if err != nil {
		return fmt.Errorf("worktask: list the administrators: %w", err)
	}
	for _, r := range recipients {
		if err := s.mailer.Send(ctx, tx, identity.AccountMail{To: r.Email, Kind: MailFailed, Link: s.console, Detail: detail}); err != nil {
			return err
		}
	}
	return nil
}
