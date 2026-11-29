// SPDX-License-Identifier: Apache-2.0

package identity

import (
	"context"
	"errors"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// What the approval of a credential's pending action needs to know of identity (spec 096,
// wave MC5). Each is one indexed read, on the rare path of asking or approving.

// TokenFacts are what a pending action needs of the token that asked.
type TokenFacts struct {
	Name string
	// Maker made the token; nil for a token made before spec 096 MC5, or whose maker was removed.
	Maker *uuid.UUID
}

// TokenFactsOf reads the facts of a token, or ErrNoSession when there is no such token.
func (s *Service) TokenFactsOf(ctx context.Context, tokenID uuid.UUID) (TokenFacts, error) {
	var f TokenFacts
	err := s.pool.QueryRow(ctx, `SELECT name, created_by FROM api_tokens WHERE id = $1`, tokenID).Scan(&f.Name, &f.Maker)
	if errors.Is(err, pgx.ErrNoRows) {
		return TokenFacts{}, ErrNoSession
	}
	return f, err
}

// LockLiveToken says, inside tx, whether a token still works, and holds its row and its
// account's row until tx ends. Revoking the token or disabling the account waits for tx, so an
// approval that claims the token's action in tx cannot cross a revocation (spec 096, MC5b).
func (s *Service) LockLiveToken(ctx context.Context, tx pgx.Tx, tokenID uuid.UUID) (bool, error) {
	var id uuid.UUID
	err := tx.QueryRow(ctx, `SELECT t.id FROM api_tokens t JOIN users u ON u.id = t.user_id
		WHERE t.id = $1 AND t.revoked_at IS NULL AND t.expires_at > now()
		  AND u.status = 'active' AND (u.expires_at IS NULL OR u.expires_at > now())
		FOR SHARE OF t, u`, tokenID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// ActiveUser reads an active account, as a principal names it; ErrInvalidCredentials for an
// account that is not active.
func (s *Service) ActiveUser(ctx context.Context, id uuid.UUID) (User, error) {
	p, err := s.principalByID(ctx, s.pool, id)
	return p.User, err
}

// HasSecondFactor says whether a person has a second factor set up: an authenticator app or a
// passkey.
func (s *Service) HasSecondFactor(ctx context.Context, userID uuid.UUID) (bool, error) {
	methods, err := s.secondFactors(ctx, s.pool, userID)
	return len(methods) > 0, err
}

// OnlyPasskeys says whether a person's only second factor is a passkey: no authenticator app,
// so a code cannot confirm anything for them.
func (s *Service) OnlyPasskeys(ctx context.Context, userID uuid.UUID) (bool, error) {
	methods, err := s.secondFactors(ctx, s.pool, userID)
	return slices.Equal(methods, []string{SecondFactorPasskey}), err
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
