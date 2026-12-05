// SPDX-License-Identifier: Apache-2.0

package audit

import (
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/signature"
)

// The checkpoints are signed by a chain of keys (spec 070, spec 112). The first is the
// installation's Ed25519 key, derived from master.key, and needs no row. Each later Ed25519 key
// is a row of audit_signing_keys, endorsed by it. Then comes the switch (audit_key_switch): from
// its position on, the installation's SLH-DSA key signs, and every later key is SLH-DSA,
// endorsed by that key. Verifying needs only the root of master.key, from which both
// installation keys are derived, and existing checkpoints keep the key they were made with.

// checkpointKeyChangedAction records the point where another key starts to sign.
const checkpointKeyChangedAction = "audit.checkpoint_key_changed"

// signingSwitchedAction records the switch to SLH-DSA (spec 112, D6).
const signingSwitchedAction = "audit.signing_switched"

// ErrKeyNotInForce means a later key signs the checkpoints now.
var ErrKeyNotInForce = errors.New("audit: this key no longer signs checkpoints")

// ErrNotSwitched means the installation has not switched to SLH-DSA yet, so this release signs
// nothing: it never makes a new Ed25519 signature (spec 112, D8).
var ErrNotSwitched = errors.New("audit: the installation has not switched to SLH-DSA yet")

// Installation is the pair of keys every verification starts from, both derived from the root
// of master.key: the Ed25519 key of the history before the switch, and the SLH-DSA key after.
type Installation struct {
	Legacy  signature.PublicKey
	Current signature.PublicKey
}

// keyChangeLabel keeps an endorsement apart from every other message the key signs.
var keyChangeLabel = []byte("kenwerk checkpoint key v1\x00")

// keyChangeMessage is what the endorsing key signs to bring in a key at a position.
func keyChangeMessage(fromSeq int64, public []byte) []byte {
	out := append([]byte(nil), keyChangeLabel...)
	out = binary.BigEndian.AppendUint64(out, uint64(fromSeq)) // #nosec G115 -- from_seq is checked positive.
	return append(out, public...)
}

// switchAcceptanceMessage is what the new key signs at the switch: the position, both
// installation keys, and the newest prune anchor of that moment, so none of them can be moved
// later by someone who can forge Ed25519 (spec 112, D6).
func switchAcceptanceMessage(fromSeq int64, legacy, current []byte, anchorSeq int64) []byte {
	out := binary.BigEndian.AppendUint64(nil, uint64(fromSeq)) // #nosec G115 -- from_seq is checked positive.
	out = append(out, legacy...)
	out = append(out, current...)
	return binary.BigEndian.AppendUint64(out, uint64(anchorSeq)) // #nosec G115 -- anchor_seq is checked non-negative.
}

type era struct {
	from   int64
	public signature.PublicKey
	// switchKey marks the era the switch starts.
	switchKey bool
}

// switchRow is the switch as stored.
type switchRow struct {
	from        int64
	public      signature.PublicKey
	legacy      []byte
	endorsement []byte
	acceptance  []byte
	anchorSeq   int64
	createdAt   time.Time
}

// keyChain says which key signs the checkpoint at each position.
type keyChain struct {
	roots Installation
	eras  []era // by from, oldest first; the switch is one of them
	sw    *switchRow
}

// missingTable is a database from before spec 070, which has no later keys.
func missingTable(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "42P01"
}

// valid says whether the switch names exactly the installation's two keys, and whether both
// signatures over it hold.
func (s *switchRow) valid(roots Installation) bool {
	return s.public.Equal(roots.Current) && bytes.Equal(s.legacy, roots.Legacy.Key) &&
		signature.VerifyEndorsement(roots.Legacy, s.public, s.endorsement) &&
		roots.Current.Verify(signature.ContextKeySwitch,
			switchAcceptanceMessage(s.from, s.legacy, s.public.Key, s.anchorSeq), s.acceptance)
}

func readSwitch(ctx context.Context, q db.Querier) (*switchRow, error) {
	var s switchRow
	var alg string
	err := q.QueryRow(ctx, `SELECT from_seq, algorithm, public_key, legacy_public_key, endorsement, acceptance,
		anchor_seq, created_at FROM audit_key_switch`).
		Scan(&s.from, &alg, &s.public.Key, &s.legacy, &s.endorsement, &s.acceptance, &s.anchorSeq, &s.createdAt)
	if errors.Is(err, pgx.ErrNoRows) || missingTable(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("audit: read the switch: %w", err)
	}
	s.public.Algorithm = signature.Algorithm(alg)
	return &s, nil
}

// storedKey is one row of audit_signing_keys.
type storedKey struct {
	from        int64
	public      signature.PublicKey
	endorsement []byte
	createdAt   time.Time
}

func readStoredKeys(ctx context.Context, q db.Querier) ([]storedKey, error) {
	rows, err := q.Query(ctx, "SELECT from_seq, public_key, endorsement, algorithm, created_at FROM audit_signing_keys ORDER BY from_seq")
	if missingTable(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (storedKey, error) {
		var k storedKey
		var alg string
		err := row.Scan(&k.from, &k.public.Key, &k.endorsement, &alg, &k.createdAt)
		k.public.Algorithm = signature.Algorithm(alg)
		return k, err
	})
}

// endorsed says whether the right installation key brought k in: the Ed25519 key before the
// switch, and only the SLH-DSA key from the switch on, for an SLH-DSA key.
func (k storedKey) endorsed(roots Installation, sw *switchRow) bool {
	if sw != nil && k.from >= sw.from {
		return k.public.Algorithm == signature.SLHDSASHAKE256s && k.public.Valid() &&
			roots.Current.Verify(signature.ContextKeyEra, keyChangeMessage(k.from, k.public.Key), k.endorsement)
	}
	return k.public.Algorithm == signature.Ed25519 && k.public.Valid() &&
		roots.Legacy.Verify("", keyChangeMessage(k.from, k.public.Key), k.endorsement)
}

// loadKeyChain reads the later keys and the switch, and checks that each was brought in by the
// right installation key. A key without that is a BadCheckpointError at its position.
func loadKeyChain(ctx context.Context, q db.Querier, roots Installation) (keyChain, error) {
	chain := keyChain{roots: roots}
	sw, err := readSwitch(ctx, q)
	if err != nil {
		return chain, err
	}
	if sw != nil {
		if !sw.valid(roots) {
			return chain, &BadCheckpointError{Seq: sw.from, Reason: "the switch to SLH-DSA is not the installation's"}
		}
		chain.sw = sw
		chain.eras = append(chain.eras, era{from: sw.from, public: sw.public, switchKey: true})
	}
	stored, err := readStoredKeys(ctx, q)
	if err != nil {
		return chain, err
	}
	for _, k := range stored {
		if !k.endorsed(roots, sw) {
			return chain, &BadCheckpointError{Seq: k.from, Reason: "a checkpoint key is not endorsed by the installation's key"}
		}
		chain.eras = append(chain.eras, era{from: k.from, public: k.public})
	}
	slices.SortStableFunc(chain.eras, func(a, b era) int { return cmp.Compare(a.from, b.from) })
	return chain, nil
}

// at is the key that signs the checkpoint at seq.
func (c keyChain) at(seq int64) signature.PublicKey {
	key := c.roots.Legacy
	for _, e := range c.eras {
		if e.from > seq {
			break
		}
		key = e.public
	}
	return key
}

// knows says whether public is an installation key or an endorsed one.
func (c keyChain) knows(public signature.PublicKey) bool {
	if public.Equal(c.roots.Legacy) || (c.sw != nil && public.Equal(c.roots.Current)) {
		return true
	}
	for _, e := range c.eras {
		if public.Equal(e.public) {
			return true
		}
	}
	return false
}

// inForceSQL is the newest key that signs: the newest row of either table.
const inForceSQL = `SELECT k.public_key, k.algorithm, k.from_seq FROM (
		SELECT from_seq, public_key, algorithm FROM audit_signing_keys
		UNION ALL SELECT from_seq, public_key, algorithm FROM audit_key_switch) k
	ORDER BY k.from_seq DESC LIMIT 1`

// KeyInForce is the newest key after the installation's own Ed25519 key, and false when none
// was added: then that Ed25519 key would sign, which this release never does.
func KeyInForce(ctx context.Context, q db.Querier) (signature.PublicKey, bool, error) {
	public, _, found, err := keyInForceFrom(ctx, q)
	return public, found, err
}

// keyInForceFrom is KeyInForce with the first position the key signs.
func keyInForceFrom(ctx context.Context, q db.Querier) (signature.PublicKey, int64, bool, error) {
	var public signature.PublicKey
	var alg string
	var from int64
	err := q.QueryRow(ctx, inForceSQL).Scan(&public.Key, &alg, &from)
	if errors.Is(err, pgx.ErrNoRows) || missingTable(err) {
		return signature.PublicKey{}, 0, false, nil
	}
	if err != nil {
		return signature.PublicKey{}, 0, false, err
	}
	public.Algorithm = signature.Algorithm(alg)
	return public, from, true, nil
}

// Switched says whether the installation switched to SLH-DSA, and from which position.
func Switched(ctx context.Context, q db.Querier) (bool, int64, error) {
	sw, err := readSwitch(ctx, q)
	if err != nil || sw == nil {
		return false, 0, err
	}
	return true, sw.from, nil
}

// SwitchKeys is what the switch needs: the new key, which signs the acceptance, and the old
// public key with its one endorsement of the new key (keys.Keyring.SwitchEndorsement).
type SwitchKeys struct {
	Signer      *signature.Signer
	Legacy      signature.PublicKey
	Endorsement []byte
}

// nextPositionSQL is past every position a checkpoint, key or the switch already holds, so
// each keeps its key.
const nextPositionSQL = `SELECT GREATEST(
		(SELECT COALESCE(max(seq), 0) FROM audit_events),
		(SELECT COALESCE(max(seq), 0) FROM audit_checkpoints),
		(SELECT COALESCE(max(from_seq), 0) FROM audit_signing_keys),
		(SELECT COALESCE(max(from_seq), 0) FROM audit_key_switch)) + 1`

// Switch makes the SLH-DSA installation key the one that signs from the next position on, and
// records it (spec 112, D6). It holds the lock of the chain, so nothing is sealed meanwhile. It
// returns the position, and false when the switch was made before. The caller makes sure no node
// of an older release runs (D8); the database lets the application role switch only where no
// backup service ever signed (D9).
func Switch(ctx context.Context, pool *pgxpool.Pool, k SwitchKeys) (int64, bool, error) {
	current := k.Signer.Public()
	if !signature.VerifyEndorsement(k.Legacy, current, k.Endorsement) {
		return 0, false, errors.New("audit: the endorsement of the switch does not hold")
	}
	var from int64
	switched := false
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", chainLockKey); err != nil {
			return fmt.Errorf("audit: lock chain: %w", err)
		}
		done, at, err := Switched(ctx, tx)
		if err != nil {
			return err
		}
		if done {
			from = at
			return nil
		}
		from, err = recordSwitch(ctx, tx, k)
		switched = err == nil
		return err
	})
	return from, switched, err
}

// recordSwitch is Switch under the lock of the chain, once it is known that no switch was made:
// it signs the acceptance at the next position and records the switch.
func recordSwitch(ctx context.Context, tx pgx.Tx, k SwitchKeys) (int64, error) {
	current := k.Signer.Public()
	var from int64
	if err := tx.QueryRow(ctx, nextPositionSQL).Scan(&from); err != nil {
		return 0, err
	}
	var anchorSeq int64
	if err := tx.QueryRow(ctx, "SELECT COALESCE(max(seq), 0) FROM audit_anchors").Scan(&anchorSeq); err != nil {
		return 0, err
	}
	acceptance, err := k.Signer.Sign(signature.ContextKeySwitch, switchAcceptanceMessage(from, k.Legacy.Key, current.Key, anchorSeq))
	if err != nil {
		return 0, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO audit_key_switch (from_seq, algorithm, public_key, legacy_public_key,
		endorsement, acceptance, anchor_seq) VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		from, string(current.Algorithm), current.Key, k.Legacy.Key, k.Endorsement, acceptance, anchorSeq); err != nil {
		return 0, fmt.Errorf("audit: record the switch: %w", err)
	}
	_, err = Record(ctx, tx, Event{ActorType: ActorSystem, ActorID: "worker", Action: signingSwitchedAction,
		ObjectType: "audit_log", Result: ResultSuccess,
		Details: map[string]any{"from_seq": from, "algorithm": string(current.Algorithm),
			"public_key": current.ID(), "legacy_public_key": k.Legacy.ID()}})
	return from, err
}

// ChangeKey makes next the key that signs checkpoints from the next position of the chain on,
// endorsed by the SLH-DSA installation key, and records the change. It holds the lock of the
// chain while it signs the endorsement, about 2 s, once per backup key. It returns the
// position, and false when next is in force already. Only the owner of the tables may add a
// key, and only after the switch.
func ChangeKey(ctx context.Context, owner *pgxpool.Pool, installation, next *signature.Signer) (int64, bool, error) {
	public := next.Public()
	var from int64
	changed := false
	err := pgx.BeginFunc(ctx, owner, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", chainLockKey); err != nil {
			return fmt.Errorf("audit: lock chain: %w", err)
		}
		done, _, err := Switched(ctx, tx)
		if err != nil {
			return err
		}
		if !done {
			return ErrNotSwitched
		}
		inForce, _, err := KeyInForce(ctx, tx)
		if err != nil {
			return err
		}
		if inForce.Equal(public) {
			return nil
		}
		from, err = addCheckpointKey(ctx, tx, installation, public)
		changed = err == nil
		return err
	})
	return from, changed, err
}

// addCheckpointKey is ChangeKey under the lock of the chain, once it is known that public is not
// in force: it endorses the key at the next position and records the change.
func addCheckpointKey(ctx context.Context, tx pgx.Tx, installation *signature.Signer, public signature.PublicKey) (int64, error) {
	var from int64
	if err := tx.QueryRow(ctx, nextPositionSQL).Scan(&from); err != nil {
		return 0, err
	}
	endorsement, err := installation.Sign(signature.ContextKeyEra, keyChangeMessage(from, public.Key))
	if err != nil {
		return 0, err
	}
	if _, err := tx.Exec(ctx, "INSERT INTO audit_signing_keys (from_seq, public_key, endorsement, algorithm) VALUES ($1, $2, $3, $4)",
		from, public.Key, endorsement, string(public.Algorithm)); err != nil {
		return 0, fmt.Errorf("audit: add the checkpoint key: %w", err)
	}
	_, err = Record(ctx, tx, Event{ActorType: ActorSystem, ActorID: "backup", Action: checkpointKeyChangedAction,
		ObjectType: "audit_log", Result: ResultSuccess,
		Details: map[string]any{"from_seq": from, "public_key": hex.EncodeToString(public.Key),
			"algorithm": string(public.Algorithm)}})
	return from, err
}

// WorkerCheckpoint is a round of the backup service (spec 070, spec 112). It makes the switch
// when it was not made yet, brings the worker's key in force when it is not yet, endorsed by the
// installation's SLH-DSA key, and signs the head of the chain when the key just changed or the
// newest checkpoint is older than every. It seals what waits first, so the checkpoint covers
// everything committed before it. The caller makes sure no node of an older release runs.
func WorkerCheckpoint(ctx context.Context, owner *pgxpool.Pool, installation SwitchKeys, worker *signature.Signer,
	every time.Duration) (Checkpoint, bool, error) {
	if _, _, err := Switch(ctx, owner, installation); err != nil {
		return Checkpoint{}, false, err
	}
	_, changed, err := ChangeKey(ctx, owner, installation.Signer, worker)
	if err != nil {
		return Checkpoint{}, false, err
	}
	if !changed {
		due, err := CheckpointDue(ctx, owner, every)
		if err != nil || !due {
			return Checkpoint{}, false, err
		}
	}
	if _, err := SealWaiting(ctx, owner); err != nil {
		return Checkpoint{}, false, err
	}
	return SignCheckpoint(ctx, owner, worker)
}

// CheckpointDue says whether the newest checkpoint is older than every, or there is none.
func CheckpointDue(ctx context.Context, q db.Querier, every time.Duration) (bool, error) {
	var newest *time.Time
	if err := q.QueryRow(ctx, "SELECT max(created_at) FROM audit_checkpoints").Scan(&newest); err != nil {
		return false, err
	}
	return newest == nil || time.Since(*newest) >= every, nil
}
