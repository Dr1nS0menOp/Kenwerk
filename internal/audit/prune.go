// SPDX-License-Identifier: Apache-2.0

package audit

import (
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/signature"
)

// Pruned says what a prune did.
type Pruned struct {
	Removed   int64
	AnchorSeq int64
}

type anchor struct {
	seq       int64
	prevHash  []byte
	signature []byte
	publicKey signature.PublicKey
}

// anchorMessage is the position and hash where verification starts after a prune. Under
// SLH-DSA the context keeps it apart from a checkpoint of the same shape (spec 112, D4).
func anchorMessage(seq int64, prevHash []byte) []byte {
	return append(binary.BigEndian.AppendUint64(nil, uint64(seq)), prevHash...) // #nosec G115 -- seq comes from a bigserial and is never negative.
}

// latestAnchor finds where the chain starts after pruning, if it was ever pruned.
func latestAnchor(ctx context.Context, q db.Querier) (*anchor, error) {
	var a anchor
	var alg string
	err := q.QueryRow(ctx, "SELECT seq, prev_hash, signature, public_key, algorithm FROM audit_anchors ORDER BY seq DESC LIMIT 1").
		Scan(&a.seq, &a.prevHash, &a.signature, &a.publicKey.Key, &alg)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	a.publicKey.Algorithm = signature.Algorithm(alg)
	return &a, nil
}

func (a *anchor) valid() bool {
	return a.publicKey.Verify(signature.ContextAnchor, anchorMessage(a.seq, a.prevHash), a.signature)
}

// pruneUpTo is the newest sealed event before the moment: the anchor's position.
func pruneUpTo(ctx context.Context, q db.Querier, before time.Time) (int64, []byte, bool, error) {
	var seq int64
	var hash []byte
	err := q.QueryRow(ctx, "SELECT seq, hash FROM audit_events WHERE occurred_at < $1 ORDER BY seq DESC LIMIT 1", before).
		Scan(&seq, &hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil, false, nil
	}
	return seq, hash, err == nil, err
}

// Prune removes events older than the given moment, and leaves a signed anchor for
// verification to start from (spec 013, D11). Only the owner of the tables can do
// this: the application role cannot touch the triggers, and has no right to delete.
// A chain that does not verify is left alone, because pruning would hide the damage.
// The anchor is signed with SLH-DSA by the key of the checkpoints, which is not in the
// database. Signing takes about 2 s, so it happens before the lock of the chain is taken; under
// the lock the position is read again, and signed again only if it moved.
func Prune(ctx context.Context, owner *pgxpool.Pool, before time.Time, signer *signature.Signer) (Pruned, error) {
	check, err := Verify(ctx, owner)
	if err != nil {
		return Pruned{}, err
	}
	if !check.OK {
		return Pruned{}, fmt.Errorf("audit: the chain is damaged at %d: %s", check.FirstBadSeq, check.Reason)
	}
	// Before the switch no SLH-DSA key is known to the chain, so its anchor would not verify.
	if switched, _, err := Switched(ctx, owner); err != nil || !switched {
		return Pruned{}, cmp.Or(err, ErrNotSwitched)
	}
	public := signer.Public()
	seq, hash, found, err := pruneUpTo(ctx, owner, before)
	if err != nil || !found {
		return Pruned{}, err
	}
	sig, err := signer.Sign(signature.ContextAnchor, anchorMessage(seq, hash))
	if err != nil {
		return Pruned{}, err
	}
	var out Pruned
	err = pgx.BeginFunc(ctx, owner, func(tx pgx.Tx) error {
		// The chain stays still until this ends: nothing is sealed or appended between the
		// anchor and the event that records the prune.
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", chainLockKey); err != nil {
			return fmt.Errorf("audit: lock chain: %w", err)
		}
		lockedSeq, lockedHash, found, err := pruneUpTo(ctx, tx, before)
		if err != nil || !found {
			return err
		}
		if lockedSeq != seq || !bytes.Equal(lockedHash, hash) {
			// An event of before the moment was sealed meanwhile.
			seq, hash = lockedSeq, lockedHash
			if sig, err = signer.Sign(signature.ContextAnchor, anchorMessage(seq, hash)); err != nil {
				return err
			}
		}
		out.AnchorSeq = seq
		if _, err := Record(ctx, tx, Event{ActorType: ActorSystem, Action: "audit.pruned", Result: ResultSuccess,
			Details: map[string]any{"up_to_seq": out.AnchorSeq}}); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO audit_anchors (seq, prev_hash, signature, public_key, algorithm) VALUES ($1, $2, $3, $4, $5)",
			out.AnchorSeq, hash, sig, public.Key, string(public.Algorithm)); err != nil {
			return err
		}
		// In this transaction only: a failure brings the protection back with the rollback.
		if _, err := tx.Exec(ctx, "ALTER TABLE audit_events DISABLE TRIGGER audit_events_no_update_delete"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM audit_personal WHERE seq <= $1", out.AnchorSeq); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, "DELETE FROM audit_events WHERE seq <= $1", out.AnchorSeq)
		if err != nil {
			return err
		}
		out.Removed = tag.RowsAffected()
		if _, err = tx.Exec(ctx, "ALTER TABLE audit_events ENABLE TRIGGER audit_events_no_update_delete"); err != nil {
			return err
		}
		// Sealed in this transaction, so the chain goes on from the anchor even when every
		// event was removed, and no release that appends directly finds an empty table.
		_, err = SealIn(ctx, tx, 0)
		return err
	})
	return out, err
}
