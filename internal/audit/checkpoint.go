// SPDX-License-Identifier: Apache-2.0

package audit

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/signature"
)

// checkpointMessage is what gets signed: the position and hash of the chain head. Under
// SLH-DSA the purpose is the FIPS 205 context (spec 112, D4).
func checkpointMessage(seq int64, hash []byte) []byte {
	out := make([]byte, 8, 8+len(hash))
	binary.BigEndian.PutUint64(out, uint64(seq))
	return append(out, hash...)
}

// checkpointSignedAction is the event that records a new checkpoint.
const checkpointSignedAction = "audit.checkpoint_signed"

// Checkpoint is one signed head of the chain.
type Checkpoint struct {
	Seq       int64
	Hash      []byte
	Signature []byte
	PublicKey signature.PublicKey
}

// SignCheckpoint signs the head of the chain (ADR-013, ADR-039) with SLH-DSA (spec 112). A
// hash chain alone can be rewritten end to end by someone with database access; a signature
// cannot be forged without the key, which is not in the database. It reports false when there
// was nothing new to sign, so a quiet instance does not grow its log by a checkpoint every few
// minutes. A key that a later one replaced gets ErrKeyNotInForce (spec 070), and before the
// switch every key gets ErrNotSwitched.
//
// Signing takes about 2 s, so it happens outside the transaction that stores the checkpoint:
// the head it signs stays what it was, whatever came after it meanwhile.
func SignCheckpoint(ctx context.Context, pool *pgxpool.Pool, signer *signature.Signer) (Checkpoint, bool, error) {
	public := signer.Public()
	from, err := mayCheckpoint(ctx, pool, public)
	if err != nil {
		return Checkpoint{}, false, err
	}
	out := Checkpoint{PublicKey: public}
	var action string
	err = pool.QueryRow(ctx, "SELECT seq, hash, action FROM audit_events ORDER BY seq DESC LIMIT 1").Scan(&out.Seq, &out.Hash, &action)
	// Nothing at all, or only the record of the last checkpoint came after it: nothing happened
	// since. A head before the position of the key in force is not this key's to sign: the
	// record of the key's coming in is still waiting to be sealed.
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (action == checkpointSignedAction || out.Seq < from)) {
		return Checkpoint{}, false, nil
	}
	if err != nil {
		return Checkpoint{}, false, err
	}
	if out.Signature, err = signer.Sign(signature.ContextCheckpoint, checkpointMessage(out.Seq, out.Hash)); err != nil {
		return Checkpoint{}, false, err
	}
	signed := false
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := mayCheckpoint(ctx, tx, public); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `INSERT INTO audit_checkpoints (seq, hash, signature, public_key, algorithm) VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (seq) DO NOTHING`, out.Seq, out.Hash, out.Signature, public.Key, string(public.Algorithm))
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23514" {
			// The trigger of migrations 0055 and 0092: another key came in force after the read above.
			return ErrKeyNotInForce
		}
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		if _, err = Record(ctx, tx, Event{ActorType: ActorSystem, ActorID: "worker", Action: checkpointSignedAction,
			ObjectType: "audit_log", Result: ResultSuccess, Details: map[string]any{"seq": out.Seq}}); err != nil {
			return err
		}
		signed = true
		return nil
	})
	if err != nil || !signed {
		return Checkpoint{}, false, err
	}
	return out, true, nil
}

// mayCheckpoint says whether public is the key in force, and from which position it signs: the
// switch must be made, and no later key may have taken over.
func mayCheckpoint(ctx context.Context, q db.Querier, public signature.PublicKey) (int64, error) {
	inForce, from, found, err := keyInForceFrom(ctx, q)
	if err != nil {
		return 0, err
	}
	if !found || inForce.Algorithm != signature.SLHDSASHAKE256s {
		switched, _, err := Switched(ctx, q)
		if err != nil {
			return 0, err
		}
		if !switched {
			return 0, ErrNotSwitched
		}
	}
	if !inForce.Equal(public) {
		return 0, ErrKeyNotInForce
	}
	return from, nil
}

// BadCheckpointError says which signed checkpoint does not hold.
type BadCheckpointError struct {
	Seq    int64
	Reason string
}

func (e *BadCheckpointError) Error() string {
	return fmt.Sprintf("audit: %s at seq %d", e.Reason, e.Seq)
}

// Check verifies the chain and then the signed checkpoints. The chain alone can be
// rewritten end to end by someone with database access, and the signatures cannot, so
// everything that verifies goes through here (SEC-814).
func Check(ctx context.Context, q db.Querier, roots Installation) (VerifyResult, error) {
	res, err := Verify(ctx, q)
	if err != nil || !res.OK {
		return res, err
	}
	res.Checkpoints, err = VerifyCheckpoints(ctx, q, roots)
	var bad *BadCheckpointError
	if errors.As(err, &bad) {
		res.OK, res.FirstBadSeq, res.Reason = false, bad.Seq, bad.Reason
		return res, nil
	}
	return res, err
}

// VerifyCheckpoints checks every checkpoint against the key in force at its position and the
// chain itself; roots are the installation's keys, derived from master.key, which endorse
// every later key (spec 070, spec 112). It returns how many are valid, and a
// BadCheckpointError for the first one that is not.
func VerifyCheckpoints(ctx context.Context, q db.Querier, roots Installation) (int, error) {
	keys, err := loadKeyChain(ctx, q, roots)
	if err != nil {
		return 0, err
	}
	start, err := latestAnchor(ctx, q)
	if err != nil {
		return 0, err
	}
	var prunedUpTo int64
	if start != nil {
		if err := keys.checkAnchor(start); err != nil {
			return 0, err
		}
		prunedUpTo = start.seq
	}
	rows, err := q.Query(ctx, `SELECT c.seq, c.hash, c.signature, e.hash FROM audit_checkpoints c
		LEFT JOIN audit_events e ON e.seq = c.seq ORDER BY c.seq`)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var seq int64
		var hash, sig, chain []byte
		if err := rows.Scan(&seq, &hash, &sig, &chain); err != nil {
			return n, err
		}
		if !keys.at(seq).Verify(signature.ContextCheckpoint, checkpointMessage(seq, hash), sig) {
			return n, &BadCheckpointError{Seq: seq, Reason: "the checkpoint has a bad signature"}
		}
		if seq > prunedUpTo && string(chain) != string(hash) {
			return n, &BadCheckpointError{Seq: seq, Reason: "the chain does not match the checkpoint"}
		}
		n++
	}
	return n, rows.Err()
}

// checkAnchor verifies the anchor verification starts from. A prune is signed by the key in
// force when it ran, which may be later than the key of its position. After the switch, an
// Ed25519 anchor holds only at the position the switch's acceptance names: a newer one would
// have been signed with SLH-DSA (spec 112, D6).
func (c keyChain) checkAnchor(a *anchor) error {
	if !c.knows(a.publicKey) {
		return &BadCheckpointError{Seq: a.seq, Reason: "the anchor is signed by a key the chain does not know"}
	}
	if c.sw != nil && a.publicKey.Algorithm == signature.Ed25519 && a.seq != c.sw.anchorSeq {
		return &BadCheckpointError{Seq: a.seq, Reason: "an Ed25519 anchor appears after the switch to SLH-DSA"}
	}
	if !a.valid() {
		return &BadCheckpointError{Seq: a.seq, Reason: "the anchor has a bad signature"}
	}
	return nil
}
