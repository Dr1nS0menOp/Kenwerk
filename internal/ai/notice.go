// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"context"
	"net/url"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// errNotAccepted refuses a request of a person who has not agreed that their text leaves the
// installation. It is checked before anything of the request is read or sent (PLT-187).
var errNotAccepted = apperr.Conflict("ai_notice", "First accept what is sent to the AI. You do that in Kenwerk itself, when you use it the first time.")

// Status is what a person learns of the AI: its name, where their text goes, and whether they
// agreed to that.
type Status struct {
	Usable     bool       `json:"usable"`
	Name       string     `json:"name"`
	Host       string     `json:"host"`
	NoticeID   *uuid.UUID `json:"notice_id"`
	Accepted   bool       `json:"accepted"`
	DailyLimit int        `json:"daily_limit"`
}

// hostOf is the host of a connection, as the notice and the audit log name it.
func hostOf(c Connection) string {
	u, err := url.Parse(c.Address)
	if err != nil {
		return ""
	}
	return u.Host
}

// StatusFor reads what a person may know of the AI; someone it is not offered to learns only that.
func (s *Service) StatusFor(ctx context.Context, c identity.Caller) (Status, error) {
	conn, err := s.usable(ctx, c)
	if apperr.IsNotFound(err) {
		return Status{}, nil
	}
	if err != nil {
		return Status{}, err
	}
	accepted, err := s.accepted(ctx, c.UserID, conn)
	return Status{Usable: true, Name: conn.Name, Host: hostOf(conn), NoticeID: &conn.noticeID, Accepted: accepted,
		DailyLimit: conn.DailyLimit}, err
}

// accepted says whether a person agreed to the notice the connection has now.
func (s *Service) accepted(ctx context.Context, person uuid.UUID, conn Connection) (bool, error) {
	var yes bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM ai_acceptances WHERE user_id = $1 AND connection_id = $2 AND notice_id = $3)`,
		person, conn.ID, conn.noticeID).Scan(&yes)
	return yes, err
}

// Accept stores that a person agreed to the notice they were shown. A notice of another address is
// refused, so nobody agrees to what they did not see (D87). The route takes it only from a session.
func (s *Service) Accept(ctx context.Context, c identity.Caller, notice uuid.UUID) error {
	conn, err := s.usable(ctx, c)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `INSERT INTO ai_acceptances (user_id, connection_id, notice_id)
			SELECT $1, id, notice_id FROM ai_connections WHERE id = $2 AND notice_id = $3
			ON CONFLICT (user_id, connection_id) DO UPDATE SET notice_id = EXCLUDED.notice_id, accepted_at = now()`, c.UserID, conn.ID, notice)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errChangedSince
		}
		return recordConnection(ctx, tx, c, ActionNoticeAccepted, conn.ID, map[string]any{"notice_id": notice, "host": hostOf(conn)})
	})
}
