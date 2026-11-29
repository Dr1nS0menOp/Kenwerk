// SPDX-License-Identifier: Apache-2.0

package identity

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// What the approval of a credential's pending action needs to know of identity (spec 096,
// wave MC5). Each is one indexed read, on the rare path of asking or approving.

// TokenFacts are what a pending action needs of the token that asked.
type TokenFacts struct {
	Name string
	// Maker made the token; nil for a token made before spec 096 MC5 or on the command line.
	Maker *uuid.UUID
	// Live says the token still works: not revoked, not ended, and its account active.
	Live bool
}

// TokenFactsOf reads the facts of a token, or ErrNoSession when there is no such token.
func (s *Service) TokenFactsOf(ctx context.Context, tokenID uuid.UUID) (TokenFacts, error) {
	var f TokenFacts
	err := s.pool.QueryRow(ctx, `SELECT t.name, t.created_by,
		       t.revoked_at IS NULL AND t.expires_at > now() AND u.status = 'active' AND (u.expires_at IS NULL OR u.expires_at > now())
		FROM api_tokens t JOIN users u ON u.id = t.user_id WHERE t.id = $1`, tokenID).Scan(&f.Name, &f.Maker, &f.Live)
	if errors.Is(err, pgx.ErrNoRows) {
		return TokenFacts{}, ErrNoSession
	}
	return f, err
}

// HasSecondFactor says whether a person has a second factor set up: an authenticator app or a
// passkey.
func (s *Service) HasSecondFactor(ctx context.Context, userID uuid.UUID) (bool, error) {
	methods, err := s.secondFactors(ctx, s.pool, userID)
	return len(methods) > 0, err
}

// OtherAdministratorExists says whether an active person other than besides holds the global
// permission administrator, so four eyes are possible.
func (s *Service) OtherAdministratorExists(ctx context.Context, besides uuid.UUID) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users u
		WHERE u.id <> $1 AND u.status = 'active' AND u.type <> 'service' AND (u.expires_at IS NULL OR u.expires_at > now())
		  AND perm_has_global(u.id, $2))`, besides, PermAdministrator).Scan(&ok)
	return ok, err
}
