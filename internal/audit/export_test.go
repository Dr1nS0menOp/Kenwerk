// SPDX-License-Identifier: Apache-2.0

package audit

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kenwerk/kenwerk/internal/signature"
)

// SignedHeadForTest signs a head of the chain as a checkpoint does, so a test can write a
// checkpoint straight into the table.
func SignedHeadForTest(signer *signature.Signer, seq int64, hash []byte) []byte {
	sig, err := signer.Sign(signature.ContextCheckpoint, checkpointMessage(seq, hash))
	if err != nil {
		panic(err)
	}
	return sig
}

// LegacySignedHeadForTest signs a head with Ed25519, as every release before spec 112 did.
func LegacySignedHeadForTest(key ed25519.PrivateKey, seq int64, hash []byte) []byte {
	return ed25519.Sign(key, checkpointMessage(seq, hash))
}

// LegacyCheckpointForTest signs the head of the chain with Ed25519 and stores it, as a release
// before spec 112 does, so a test has history from before the switch.
func LegacyCheckpointForTest(ctx context.Context, pool *pgxpool.Pool, key ed25519.PrivateKey) (Checkpoint, error) {
	var cp Checkpoint
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, "SELECT seq, hash FROM audit_events ORDER BY seq DESC LIMIT 1").Scan(&cp.Seq, &cp.Hash); err != nil {
			return err
		}
		public, _ := key.Public().(ed25519.PublicKey)
		cp.PublicKey = signature.PublicKey{Algorithm: signature.Ed25519, Key: public}
		cp.Signature = ed25519.Sign(key, checkpointMessage(cp.Seq, cp.Hash))
		if _, err := tx.Exec(ctx, "INSERT INTO audit_checkpoints (seq, hash, signature, public_key) VALUES ($1, $2, $3, $4)",
			cp.Seq, cp.Hash, cp.Signature, []byte(public)); err != nil {
			return err
		}
		_, err := Record(ctx, tx, Event{ActorType: ActorSystem, ActorID: "worker", Action: checkpointSignedAction,
			ObjectType: "audit_log", Result: ResultSuccess, Details: map[string]any{"seq": cp.Seq}})
		return err
	})
	return cp, err
}

// LegacyChangeKeyForTest brings an Ed25519 key in force, endorsed by an Ed25519 installation
// key, as the backup service of a release before spec 112 does.
func LegacyChangeKeyForTest(ctx context.Context, pool *pgxpool.Pool, installation, next ed25519.PrivateKey) (int64, error) {
	var from int64
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", chainLockKey); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, nextPositionSQL).Scan(&from); err != nil {
			return err
		}
		public, _ := next.Public().(ed25519.PublicKey)
		_, err := tx.Exec(ctx, "INSERT INTO audit_signing_keys (from_seq, public_key, endorsement) VALUES ($1, $2, $3)",
			from, []byte(public), ed25519.Sign(installation, keyChangeMessage(from, public)))
		return err
	})
	return from, err
}

// LegacyPruneForTest prunes as a release before spec 112 does, with an Ed25519 anchor.
func LegacyPruneForTest(ctx context.Context, pool *pgxpool.Pool, before time.Time, key ed25519.PrivateKey) (int64, error) {
	var seq int64
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", chainLockKey); err != nil {
			return err
		}
		s, hash, found, err := pruneUpTo(ctx, tx, before)
		if err != nil || !found {
			return fmt.Errorf("nothing to prune: %v", err)
		}
		seq = s
		public, _ := key.Public().(ed25519.PublicKey)
		for _, q := range []struct {
			sql  string
			args []any
		}{
			{"INSERT INTO audit_anchors (seq, prev_hash, signature, public_key) VALUES ($1, $2, $3, $4)",
				[]any{seq, hash, ed25519.Sign(key, anchorMessage(seq, hash)), []byte(public)}},
			{"ALTER TABLE audit_events DISABLE TRIGGER audit_events_no_update_delete", nil},
			{"DELETE FROM audit_personal WHERE seq <= $1", []any{seq}},
			{"DELETE FROM audit_events WHERE seq <= $1", []any{seq}},
			{"ALTER TABLE audit_events ENABLE TRIGGER audit_events_no_update_delete", nil},
		} {
			if _, err := tx.Exec(ctx, q.sql, q.args...); err != nil {
				return err
			}
		}
		_, err = SealIn(ctx, tx, 0)
		return err
	})
	return seq, err
}

// WithExportPageForTest makes an export with f read n events per query.
func WithExportPageForTest(f Filter, n int) Filter {
	f.exportPage = n
	return f
}
