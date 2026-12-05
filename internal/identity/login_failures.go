// SPDX-License-Identifier: Apache-2.0

package identity

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"time"
)

// loginLimitPurpose is the purpose of the fingerprints that stand for the keys of failed
// logins: a network address, an account, or both (spec 110, D5).
const loginLimitPurpose = "login limit"

// errNoKeyring is returned where a fingerprint is needed and none can be made.
var errNoKeyring = errors.New("identity: no keyring configured")

// LoginFailures reports how many failed logins each key has in its current window, counted
// by every node (spec 110, D4). A key without failures is missing from the answer.
func (s *Service) LoginFailures(ctx context.Context, keys []string) (map[string]int, error) {
	hashes, err := s.loginKeyHashes(keys)
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT key_hash, failures FROM login_failures
		WHERE key_hash = ANY($1) AND window_ends_at > now()`, hashes)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := map[string]int{}
	for rows.Next() {
		var hash []byte
		var failures int
		if err := rows.Scan(&hash, &failures); err != nil {
			return nil, err
		}
		if i := slices.IndexFunc(hashes, func(h []byte) bool { return bytes.Equal(h, hash) }); i >= 0 {
			counts[keys[i]] = failures
		}
	}
	return counts, rows.Err()
}

// CountLoginFailure adds one failed login to each key. A key whose window ended starts a new
// one of the given length.
func (s *Service) CountLoginFailure(ctx context.Context, keys []string, window time.Duration) error {
	hashes, err := s.loginKeyHashes(keys)
	if err != nil {
		return err
	}
	// ORDER BY takes the rows in one order, so two failed logins never wait on each other in turn.
	_, err = s.pool.Exec(ctx, `INSERT INTO login_failures (key_hash, failures, window_ends_at)
		SELECT k, 1, now() + $2::interval FROM unnest($1::bytea[]) AS k ORDER BY k
		ON CONFLICT (key_hash) DO UPDATE SET
			failures = CASE WHEN login_failures.window_ends_at > now() THEN login_failures.failures + 1 ELSE 1 END,
			window_ends_at = CASE WHEN login_failures.window_ends_at > now() THEN login_failures.window_ends_at
				ELSE EXCLUDED.window_ends_at END`, hashes, window)
	return err
}

// ForgetLoginFailures ends the count of one key, after a good login.
func (s *Service) ForgetLoginFailures(ctx context.Context, key string) error {
	hashes, err := s.loginKeyHashes([]string{key})
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, "DELETE FROM login_failures WHERE key_hash = $1", hashes[0])
	return err
}

// loginKeyHashes gives the fingerprint of each key, in the same order.
func (s *Service) loginKeyHashes(keys []string) ([][]byte, error) {
	if s.keyring == nil {
		return nil, errNoKeyring
	}
	hashes := make([][]byte, len(keys))
	for i, key := range keys {
		sum, err := s.keyring.Fingerprint(loginLimitPurpose, []byte(key))
		if err != nil {
			return nil, err
		}
		hashes[i] = sum
	}
	return hashes, nil
}
