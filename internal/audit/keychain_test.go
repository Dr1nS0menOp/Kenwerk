// SPDX-License-Identifier: Apache-2.0

package audit_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/signature"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

// newSigner derives an SLH-DSA key from a seed of one repeated byte.
func newSigner(b byte) *signature.Signer {
	s, err := signature.NewSigner(bytes.Repeat([]byte{b}, signature.SeedSize))
	if err != nil {
		panic(err)
	}
	return s
}

func ed25519Public(key ed25519.PrivateKey) signature.PublicKey {
	return signature.PublicKey{Algorithm: signature.Ed25519, Key: key.Public().(ed25519.PublicKey)}
}

// The installation's two keys (derived from master.key in the product), the backup service's
// key (derived from the backup key, spec 070) and keys of a stranger, who holds neither.
var (
	legacyKey       = ed25519.NewKeyFromSeed(bytes.Repeat([]byte{7}, ed25519.SeedSize))
	installationKey = newSigner(7)
	roots           = audit.Installation{Legacy: ed25519Public(legacyKey), Current: installationKey.Public()}
	workerKey       = newSigner(9)
	strangerKey     = newSigner(3)
	strangerLegacy  = ed25519.NewKeyFromSeed(bytes.Repeat([]byte{3}, ed25519.SeedSize))
)

// switchKeys is what the switch needs, with the endorsement legacy makes of next.
func switchKeys(legacy ed25519.PrivateKey, next *signature.Signer) audit.SwitchKeys {
	return audit.SwitchKeys{Signer: next, Legacy: ed25519Public(legacy),
		Endorsement: ed25519.Sign(legacy, signature.SwitchMessage(next.Public()))}
}

// switchOver makes the installation's switch to SLH-DSA and returns its position.
func switchOver(t *testing.T, tdb testutil.TestDB) int64 {
	t.Helper()
	from, switched, err := audit.Switch(context.Background(), tdb.Pool, switchKeys(legacyKey, installationKey))
	if err != nil || !switched {
		t.Fatalf("switched %v: %v", switched, err)
	}
	return from
}

func sign(t *testing.T, tdb testutil.TestDB, key *signature.Signer) audit.Checkpoint {
	t.Helper()
	if _, err := audit.SealWaiting(context.Background(), tdb.Pool); err != nil {
		t.Fatal(err)
	}
	cp, signed, err := audit.SignCheckpoint(context.Background(), tdb.Pool, key)
	if err != nil || !signed {
		t.Fatalf("signed %v: %v", signed, err)
	}
	return cp
}

func legacySign(t *testing.T, tdb testutil.TestDB) audit.Checkpoint {
	t.Helper()
	if _, err := audit.SealWaiting(context.Background(), tdb.Pool); err != nil {
		t.Fatal(err)
	}
	cp, err := audit.LegacyCheckpointForTest(context.Background(), tdb.Pool, legacyKey)
	if err != nil {
		t.Fatal(err)
	}
	return cp
}

func changeKey(t *testing.T, tdb testutil.TestDB, endorser, next *signature.Signer) int64 {
	t.Helper()
	from, changed, err := audit.ChangeKey(context.Background(), tdb.Pool, endorser, next)
	if err != nil || !changed {
		t.Fatalf("changed %v: %v", changed, err)
	}
	return from
}

func check(t *testing.T, tdb testutil.TestDB) audit.VerifyResult {
	t.Helper()
	if _, err := audit.SealWaiting(context.Background(), tdb.Pool); err != nil {
		t.Fatal(err)
	}
	res, err := audit.Check(context.Background(), tdb.Pool, roots)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// Before the switch this release signs nothing: it never makes a new Ed25519 signature, and an
// SLH-DSA key has nothing to stand on yet (spec 112, D8).
func TestNothingIsSignedBeforeTheSwitch(t *testing.T) {
	tdb := testutil.Database(t)
	ctx := context.Background()
	record(t, tdb, sample("page.created"))
	if _, err := audit.SealWaiting(ctx, tdb.Pool); err != nil {
		t.Fatal(err)
	}
	if _, _, err := audit.SignCheckpoint(ctx, tdb.Pool, installationKey); !errors.Is(err, audit.ErrNotSwitched) {
		t.Fatalf("a checkpoint before the switch: %v", err)
	}
	if _, _, err := audit.ChangeKey(ctx, tdb.Pool, installationKey, workerKey); !errors.Is(err, audit.ErrNotSwitched) {
		t.Fatalf("a key change before the switch: %v", err)
	}
	if _, err := audit.Prune(ctx, tdb.Pool, time.Now().Add(time.Hour), installationKey); !errors.Is(err, audit.ErrNotSwitched) {
		t.Fatalf("a prune before the switch: %v", err)
	}
}

// A head of the chain before the switch's position is not signed with the new key, which would
// not verify there: the record of the switch must be sealed first.
func TestAHeadBeforeTheSwitchIsNotSigned(t *testing.T) {
	tdb := testutil.Database(t)
	ctx := context.Background()
	record(t, tdb, sample("page.created"))
	if _, err := audit.SealWaiting(ctx, tdb.Pool); err != nil {
		t.Fatal(err)
	}
	switchOver(t, tdb)
	if _, signed, err := audit.SignCheckpoint(ctx, tdb.Pool, installationKey); err != nil || signed {
		t.Fatalf("a head before the switch: signed %v, %v", signed, err)
	}
	sign(t, tdb, installationKey)
	if res := check(t, tdb); !res.OK || res.Checkpoints != 1 {
		t.Fatalf("after sealing: %+v", res)
	}
}

// A switch whose endorsement does not hold is refused before anything is written.
func TestASwitchWithABadEndorsementIsRefused(t *testing.T) {
	tdb := testutil.Database(t)
	keys := switchKeys(legacyKey, installationKey)
	keys.Endorsement = ed25519.Sign(strangerLegacy, signature.SwitchMessage(installationKey.Public()))
	if _, _, err := audit.Switch(context.Background(), tdb.Pool, keys); err == nil {
		t.Fatal("a switch with another key's endorsement was made")
	}
	if switched, _, err := audit.Switched(context.Background(), tdb.Pool); err != nil || switched {
		t.Fatalf("switched %v: %v", switched, err)
	}
}

// History of the Ed25519 era, the switch, checkpoints of the installation's SLH-DSA key, a change
// of key and checkpoints of the backup service: all of it verifies with only the installation's
// two public keys, and the witness lines of every key compare.
func TestAMixedChainVerifiesAcrossTheSwitchAndTheChangeOfKey(t *testing.T) {
	tdb := testutil.Database(t)
	ctx := context.Background()
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, nil))
	record(t, tdb, sample("page.created"))
	old := legacySign(t, tdb)
	log.Info(audit.WitnessMessage, old.WitnessAttrs()...)

	at := switchOver(t, tdb)
	if at <= old.Seq {
		t.Fatalf("the switch at %d is not past the last checkpoint %d", at, old.Seq)
	}
	record(t, tdb, sample("page.updated"))
	first := sign(t, tdb, installationKey)
	log.Info(audit.WitnessMessage, first.WitnessAttrs()...)
	if first.PublicKey.Algorithm != signature.SLHDSASHAKE256s || len(first.Signature) != signature.Size {
		t.Fatalf("the first checkpoint after the switch: %s, %d bytes", first.PublicKey.Algorithm, len(first.Signature))
	}

	changeKey(t, tdb, installationKey, workerKey)
	if inForce, found, err := audit.KeyInForce(ctx, tdb.Pool); err != nil || !found || !inForce.Equal(workerKey.Public()) {
		t.Fatalf("the key in force: %v %v %v", inForce, found, err)
	}
	record(t, tdb, sample("page.deleted"))
	log.Info(audit.WitnessMessage, sign(t, tdb, workerKey).WitnessAttrs()...)

	if res := check(t, tdb); !res.OK || res.Checkpoints != 3 {
		t.Fatalf("across the switch: %+v", res)
	}
	witness, err := audit.ReadWitness(&buf)
	if err != nil {
		t.Fatal(err)
	}
	res, err := audit.CompareWitness(ctx, tdb.Pool, roots, witness)
	if err != nil || !res.OK || res.Compared != 3 {
		t.Fatalf("the witness across the switch: %+v, %v", res, err)
	}
}

// The switch is made once and recorded once: a second round keeps the first position.
func TestTheSwitchIsMadeAndRecordedOnce(t *testing.T) {
	tdb := testutil.Database(t)
	ctx := context.Background()
	at := switchOver(t, tdb)
	again, switched, err := audit.Switch(ctx, tdb.Pool, switchKeys(legacyKey, installationKey))
	if err != nil || switched || again != at {
		t.Fatalf("the second switch: at %d, switched %v, %v", again, switched, err)
	}
	if _, err := audit.SealWaiting(ctx, tdb.Pool); err != nil {
		t.Fatal(err)
	}
	var switches int
	if err := tdb.Pool.QueryRow(ctx, "SELECT count(*) FROM audit_events WHERE action = 'audit.signing_switched'").Scan(&switches); err != nil {
		t.Fatal(err)
	}
	if switches != 1 {
		t.Fatalf("the switch is recorded %d times", switches)
	}
}

// A switch that is not the installation's own does not verify: not one made from another
// Ed25519 key, nor one to another SLH-DSA key, nor one whose position or anchor was moved, which
// someone who can forge Ed25519 could try.
func TestAMixedChainVerifiesOnlyWithTheRightSwitch(t *testing.T) {
	for name, tc := range map[string]struct {
		keys   audit.SwitchKeys
		tamper string
	}{
		"from another Ed25519 key": {keys: switchKeys(strangerLegacy, installationKey)},
		"to another SLH-DSA key":   {keys: switchKeys(legacyKey, strangerKey)},
		"a moved position":         {keys: switchKeys(legacyKey, installationKey), tamper: "UPDATE audit_key_switch SET from_seq = from_seq + 1"},
		"a moved anchor":           {keys: switchKeys(legacyKey, installationKey), tamper: "UPDATE audit_key_switch SET anchor_seq = anchor_seq + 1"},
		"a changed endorsement": {keys: switchKeys(legacyKey, installationKey),
			tamper: "UPDATE audit_key_switch SET endorsement = set_byte(endorsement, 0, get_byte(endorsement, 0) # 1)"},
	} {
		t.Run(name, func(t *testing.T) {
			tdb := testutil.Database(t)
			ctx := context.Background()
			record(t, tdb, sample("page.created"))
			legacySign(t, tdb)
			if _, _, err := audit.Switch(ctx, tdb.Pool, tc.keys); err != nil {
				t.Fatal(err)
			}
			if tc.tamper != "" {
				// The row is never changed, also not by its owner, unless the owner first turns
				// the guard off, as only the owner can.
				if _, err := tdb.Pool.Exec(ctx, tc.tamper); err == nil {
					t.Fatal("the switch was changed with its guard on")
				}
				for _, q := range []string{"ALTER TABLE audit_key_switch DISABLE TRIGGER audit_key_switch_guard", tc.tamper} {
					if _, err := tdb.Pool.Exec(ctx, q); err != nil {
						t.Fatal(err)
					}
				}
			}
			if res := check(t, tdb); res.OK || !strings.Contains(res.Reason, "switch") {
				t.Fatalf("a switch that is not the installation's passed: %+v", res)
			}
		})
	}
}

// A tampered SLH-DSA checkpoint fails, as does one from before the switch with a changed byte.
func TestATamperedPostQuantumCheckpointFails(t *testing.T) {
	tdb := testutil.Database(t)
	ctx := context.Background()
	record(t, tdb, sample("page.created"))
	switchOver(t, tdb)
	record(t, tdb, sample("page.updated"))
	cp := sign(t, tdb, installationKey)
	if res := check(t, tdb); !res.OK || res.Checkpoints != 1 {
		t.Fatalf("before the change: %+v", res)
	}
	// Flipping a bit always changes the signature; writing a fixed byte would not when the byte
	// already held it, one run in 256.
	if _, err := tdb.Pool.Exec(ctx, "UPDATE audit_checkpoints SET signature = set_byte(signature, 99, get_byte(signature, 99) # 1) WHERE seq = $1",
		cp.Seq); err != nil {
		t.Fatal(err)
	}
	if res := check(t, tdb); res.OK || res.FirstBadSeq != cp.Seq || !strings.Contains(res.Reason, "bad signature") {
		t.Fatalf("a tampered SLH-DSA checkpoint passed: %+v", res)
	}
}

// Once the switch is made, Ed25519 signs nothing more: the database refuses such a checkpoint,
// and one slipped past it fails verification. An SLH-DSA key a later one replaced is refused too.
func TestEd25519SignsNothingAfterTheSwitch(t *testing.T) {
	tdb := testutil.Database(t)
	ctx := context.Background()
	record(t, tdb, sample("page.created"))
	legacySign(t, tdb)
	switchOver(t, tdb)
	record(t, tdb, sample("page.updated"))
	if _, err := audit.SealWaiting(ctx, tdb.Pool); err != nil {
		t.Fatal(err)
	}
	// Straight into the table, as a node of the previous release would: the trigger refuses it.
	forge := func() error {
		var seq int64
		var hash []byte
		if err := tdb.Pool.QueryRow(ctx, "SELECT seq, hash FROM audit_events ORDER BY seq DESC LIMIT 1").Scan(&seq, &hash); err != nil {
			t.Fatal(err)
		}
		_, err := tdb.Pool.Exec(ctx, "INSERT INTO audit_checkpoints (seq, hash, signature, public_key) VALUES ($1, $2, $3, $4)",
			seq, hash, audit.LegacySignedHeadForTest(legacyKey, seq, hash), roots.Legacy.Key)
		return err
	}
	if err := forge(); err == nil || !strings.Contains(err.Error(), "no longer in force") {
		t.Fatalf("the database took an Ed25519 checkpoint after the switch: %v", err)
	}
	// With the trigger off, as the owner of the tables could, verification still names it.
	if _, err := tdb.Pool.Exec(ctx, "ALTER TABLE audit_checkpoints DISABLE TRIGGER audit_checkpoints_key_in_force"); err != nil {
		t.Fatal(err)
	}
	if err := forge(); err != nil {
		t.Fatal(err)
	}
	if res := check(t, tdb); res.OK || !strings.Contains(res.Reason, "bad signature") {
		t.Fatalf("an Ed25519 checkpoint after the switch passed: %+v", res)
	}
}

// After the backup service's key came in, the installation's SLH-DSA key signs no checkpoint.
func TestTheInstallationKeySignsNothingAfterTheChange(t *testing.T) {
	tdb := testutil.Database(t)
	ctx := context.Background()
	record(t, tdb, sample("page.created"))
	switchOver(t, tdb)
	changeKey(t, tdb, installationKey, workerKey)
	record(t, tdb, sample("page.updated"))
	if _, err := audit.SealWaiting(ctx, tdb.Pool); err != nil {
		t.Fatal(err)
	}
	if _, _, err := audit.SignCheckpoint(ctx, tdb.Pool, installationKey); !errors.Is(err, audit.ErrKeyNotInForce) {
		t.Fatalf("the installation's key signed after the change: %v", err)
	}
}

// A key added without the right endorsement, or a change point moved, does not verify: whoever
// owns the tables but holds neither key cannot bring in their own. After the switch an Ed25519
// key is never endorsed, even by the installation's own Ed25519 key.
func TestAKeyWithoutTheInstallationsEndorsementFails(t *testing.T) {
	for name, tamper := range map[string]string{
		"another endorser":        "",
		"a moved point":           "UPDATE audit_signing_keys SET from_seq = from_seq + 1",
		"another key":             "UPDATE audit_signing_keys SET public_key = $1",
		"an Ed25519 key after it": "ed25519",
	} {
		t.Run(name, func(t *testing.T) {
			tdb := testutil.Database(t)
			ctx := context.Background()
			record(t, tdb, sample("page.created"))
			switchOver(t, tdb)
			switch tamper {
			case "":
				changeKey(t, tdb, strangerKey, workerKey)
			case "ed25519":
				if _, err := audit.LegacyChangeKeyForTest(ctx, tdb.Pool, legacyKey, strangerLegacy); err != nil {
					t.Fatal(err)
				}
			default:
				changeKey(t, tdb, installationKey, workerKey)
				var args []any
				if strings.Contains(tamper, "$1") {
					args = append(args, strangerKey.Public().Key)
				}
				if _, err := tdb.Pool.Exec(ctx, tamper, args...); err != nil {
					t.Fatal(err)
				}
			}
			if res := check(t, tdb); res.OK || !strings.Contains(res.Reason, "not endorsed") {
				t.Fatalf("a key without the installation's endorsement passed: %+v", res)
			}
		})
	}
}

// An Ed25519 key of the backup service from before the switch keeps verifying its history.
func TestAnEd25519KeyFromBeforeTheSwitchStillVerifies(t *testing.T) {
	tdb := testutil.Database(t)
	ctx := context.Background()
	record(t, tdb, sample("page.created"))
	legacySign(t, tdb)
	oldWorker := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{9}, ed25519.SeedSize))
	if _, err := audit.LegacyChangeKeyForTest(ctx, tdb.Pool, legacyKey, oldWorker); err != nil {
		t.Fatal(err)
	}
	record(t, tdb, sample("page.updated"))
	if _, err := audit.SealWaiting(ctx, tdb.Pool); err != nil {
		t.Fatal(err)
	}
	if _, err := audit.LegacyCheckpointForTest(ctx, tdb.Pool, oldWorker); err != nil {
		t.Fatal(err)
	}
	switchOver(t, tdb)
	changeKey(t, tdb, installationKey, workerKey)
	record(t, tdb, sample("page.deleted"))
	sign(t, tdb, workerKey)
	if res := check(t, tdb); !res.OK || res.Checkpoints != 3 {
		t.Fatalf("history of an old backup key: %+v", res)
	}
}

// A prune anchor signed by the key in force verifies; one signed by a stranger does not.
func TestAnAnchorFollowsTheKeysOfTheChain(t *testing.T) {
	tdb := testutil.Database(t)
	ctx := context.Background()
	record(t, tdb, sample("page.created"))
	switchOver(t, tdb)
	changeKey(t, tdb, installationKey, workerKey)
	if _, err := audit.SealWaiting(ctx, tdb.Pool); err != nil {
		t.Fatal(err)
	}
	if _, err := audit.Prune(ctx, tdb.Pool, time.Now().Add(time.Hour), workerKey); err != nil {
		t.Fatal(err)
	}
	if res := check(t, tdb); !res.OK {
		t.Fatalf("an anchor of the key in force: %+v", res)
	}
	record(t, tdb, sample("page.updated"))
	if _, err := audit.SealWaiting(ctx, tdb.Pool); err != nil {
		t.Fatal(err)
	}
	if _, err := audit.Prune(ctx, tdb.Pool, time.Now().Add(time.Hour), strangerKey); err != nil {
		t.Fatal(err)
	}
	if res := check(t, tdb); res.OK || !strings.Contains(res.Reason, "anchor") {
		t.Fatalf("an anchor of a stranger's key passed: %+v", res)
	}
}

// An Ed25519 anchor from before the switch is where verification starts; a newer Ed25519
// anchor, as someone who can forge Ed25519 could add, is refused.
func TestAnEd25519AnchorHoldsOnlyFromBeforeTheSwitch(t *testing.T) {
	tdb := testutil.Database(t)
	ctx := context.Background()
	record(t, tdb, sample("page.created"))
	if _, err := audit.SealWaiting(ctx, tdb.Pool); err != nil {
		t.Fatal(err)
	}
	if _, err := audit.LegacyPruneForTest(ctx, tdb.Pool, time.Now().Add(time.Hour), legacyKey); err != nil {
		t.Fatal(err)
	}
	switchOver(t, tdb)
	if res := check(t, tdb); !res.OK {
		t.Fatalf("an Ed25519 anchor from before the switch: %+v", res)
	}
	record(t, tdb, sample("page.updated"))
	if _, err := audit.SealWaiting(ctx, tdb.Pool); err != nil {
		t.Fatal(err)
	}
	if _, err := audit.LegacyPruneForTest(ctx, tdb.Pool, time.Now().Add(time.Hour), legacyKey); err != nil {
		t.Fatal(err)
	}
	if res := check(t, tdb); res.OK || !strings.Contains(res.Reason, "Ed25519 anchor") {
		t.Fatalf("an Ed25519 anchor after the switch passed: %+v", res)
	}
}

// insertSwitchAs adds a switch row as role, or as the owner of the tables when role is empty,
// in a transaction that is rolled back.
func insertSwitchAs(ctx context.Context, tdb testutil.TestDB, role string) error {
	err := pgx.BeginFunc(ctx, tdb.Pool, func(tx pgx.Tx) error {
		if role != "" {
			if _, err := tx.Exec(ctx, "SET LOCAL ROLE "+pgx.Identifier{role}.Sanitize()); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO audit_key_switch (from_seq, algorithm, public_key, legacy_public_key,
			endorsement, acceptance) VALUES (1, 'slh-dsa-shake-256s', $1, $2, $3, $4)`,
			roots.Current.Key, roots.Legacy.Key, make([]byte, 64), make([]byte, signature.Size)); err != nil {
			return err
		}
		return errRollback
	})
	if errors.Is(err, errRollback) {
		return nil
	}
	return err
}

var errRollback = errors.New("roll back")

// Where no backup service ever signed, the server makes the switch as the application role;
// once the backup service signs, only it may (spec 112, D9). Nobody changes the row.
func TestTheApplicationRoleMaySwitchOnlyWithoutABackupService(t *testing.T) {
	tdb := testutil.Database(t)
	ctx := context.Background()
	role := appRole(t, tdb)
	if err := insertSwitchAs(ctx, tdb, role); err != nil {
		t.Fatalf("the application role without a backup service: %v", err)
	}
	if _, err := audit.LegacyChangeKeyForTest(ctx, tdb.Pool, legacyKey, strangerLegacy); err != nil {
		t.Fatal(err)
	}
	err := insertSwitchAs(ctx, tdb, role)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
		t.Fatalf("the application role switched over a backup service: %v", err)
	}
	if err := insertSwitchAs(ctx, tdb, ""); err != nil {
		t.Fatalf("the owner of the tables switches: %v", err)
	}
}

// The backup service signs only when the last checkpoint is old enough.
func TestACheckpointIsDueOnlyAfterItsInterval(t *testing.T) {
	tdb := testutil.Database(t)
	ctx := context.Background()
	if due, err := audit.CheckpointDue(ctx, tdb.Pool, 5*time.Minute); err != nil || !due {
		t.Fatalf("without any checkpoint: %v %v", due, err)
	}
	record(t, tdb, sample("page.created"))
	legacySign(t, tdb)
	if due, err := audit.CheckpointDue(ctx, tdb.Pool, 5*time.Minute); err != nil || due {
		t.Fatalf("right after a checkpoint: %v %v", due, err)
	}
	if _, err := tdb.Pool.Exec(ctx, "UPDATE audit_checkpoints SET created_at = now() - interval '6 minutes'"); err != nil {
		t.Fatal(err)
	}
	if due, err := audit.CheckpointDue(ctx, tdb.Pool, 5*time.Minute); err != nil || !due {
		t.Fatalf("six minutes after a checkpoint: %v %v", due, err)
	}
}
