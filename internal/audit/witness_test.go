// SPDX-License-Identifier: Apache-2.0

package audit_test

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

// signAndLog signs a checkpoint the way the server does, and writes its witness line.
func signAndLog(t *testing.T, tdb testutil.TestDB, log *slog.Logger) {
	t.Helper()
	if _, err := audit.SealWaiting(context.Background(), tdb.Pool); err != nil {
		t.Fatal(err)
	}
	cp, signed, err := audit.SignCheckpoint(context.Background(), tdb.Pool, installationKey)
	if err != nil || !signed {
		t.Fatalf("signed %v: %v", signed, err)
	}
	log.Info(audit.WitnessMessage, cp.WitnessAttrs()...)
}

// A log collector or the container runtime can put a prefix before each line, and the
// same log holds every other kind of line too.
func TestTheWitnessIsReadFromAMixedLog(t *testing.T) {
	tdb := testutil.Database(t)
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, nil))
	record(t, tdb, sample("page.created"))
	switchOver(t, tdb)
	signAndLog(t, tdb, log)
	log.Info("request", "path", "/api/v1/me", "status", 200)
	record(t, tdb, sample("page.updated"))
	signAndLog(t, tdb, log)

	var mixed strings.Builder
	for i, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		if i%2 == 0 {
			mixed.WriteString("2026-11-10T01:00:00.000Z stderr F ")
		}
		mixed.WriteString(line + "\nnot json at all\n")
	}
	witness, err := audit.ReadWitness(strings.NewReader(mixed.String()))
	if err != nil || len(witness) != 2 {
		t.Fatalf("witness %d: %v", len(witness), err)
	}
	res, err := audit.CompareWitness(context.Background(), tdb.Pool, roots, witness)
	if err != nil || !res.OK || res.Compared != 2 {
		t.Fatalf("%+v, %v", res, err)
	}
}

// A witness line that was cut or changed must stop the check, not be skipped.
func TestABrokenWitnessLineIsAnError(t *testing.T) {
	for name, line := range map[string]string{
		"cut":          `{"msg":"audit checkpoint","witness":"audit-checkpoint-1","seq":4,"hash":"ab`,
		"bad hex":      `{"msg":"audit checkpoint","witness":"audit-checkpoint-1","seq":4,"hash":"zz","signature":"00","public_key":"00"}`,
		"bad position": `{"msg":"audit checkpoint","witness":"audit-checkpoint-1","seq":0,"hash":"00","signature":"00","public_key":"00"}`,
	} {
		if _, err := audit.ReadWitness(strings.NewReader(line + "\n")); err == nil {
			t.Errorf("%s: read without an error", name)
		}
	}
}

// Checkpoints from before the retention period have no rows left, and that is no damage.
func TestWitnessCheckpointsBeforeAPruneAreSkipped(t *testing.T) {
	tdb := testutil.Database(t)
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, nil))
	record(t, tdb, sample("page.created"))
	switchOver(t, tdb)
	signAndLog(t, tdb, log)
	if _, err := audit.Prune(context.Background(), tdb.Pool, time.Now().Add(time.Hour), installationKey); err != nil {
		t.Fatal(err)
	}
	record(t, tdb, sample("page.updated"))
	signAndLog(t, tdb, log)
	witness, err := audit.ReadWitness(&buf)
	if err != nil {
		t.Fatal(err)
	}
	res, err := audit.CompareWitness(context.Background(), tdb.Pool, roots, witness)
	if err != nil || !res.OK || res.Pruned != 1 || res.Compared != 1 {
		t.Fatalf("%+v, %v", res, err)
	}
}

// A chain changed at a checkpoint the witness holds disagrees with it, also when the
// changed rows were made to verify again.
func TestAChainThatDiffersFromTheWitnessIsNamed(t *testing.T) {
	tdb := testutil.Database(t)
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, nil))
	record(t, tdb, sample("page.created"))
	switchOver(t, tdb)
	signAndLog(t, tdb, log)
	witness, err := audit.ReadWitness(&buf)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, q := range []string{
		"ALTER TABLE audit_events DISABLE TRIGGER audit_events_no_update_delete",
		"UPDATE audit_events SET hash = decode(repeat('11', 32), 'hex') WHERE seq = (SELECT max(seq) FROM audit_checkpoints)",
		"ALTER TABLE audit_events ENABLE TRIGGER audit_events_no_update_delete",
	} {
		if _, err := tdb.Pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	res, err := audit.CompareWitness(ctx, tdb.Pool, roots, witness)
	if err != nil || res.OK || res.FirstBadSeq != witness[0].Seq || !strings.Contains(res.Reason, "differs") {
		t.Fatalf("%+v, %v", res, err)
	}
}

// A witness line of a release before spec 112 (hex, Ed25519) still compares after the switch,
// and a changed signature in it is named.
func TestAnOldWitnessLineStillCompares(t *testing.T) {
	tdb := testutil.Database(t)
	ctx := context.Background()
	record(t, tdb, sample("page.created"))
	old := legacySign(t, tdb)
	switchOver(t, tdb)
	line := func(sig []byte) string {
		return fmt.Sprintf(`{"msg":"audit checkpoint","witness":"audit-checkpoint-1","seq":%d,"hash":%q,"signature":%q,"public_key":%q}`+"\n",
			old.Seq, hex.EncodeToString(old.Hash), hex.EncodeToString(sig), hex.EncodeToString(old.PublicKey.Key))
	}
	witness, err := audit.ReadWitness(strings.NewReader(line(old.Signature)))
	if err != nil {
		t.Fatal(err)
	}
	if res, err := audit.CompareWitness(ctx, tdb.Pool, roots, witness); err != nil || !res.OK || res.Compared != 1 {
		t.Fatalf("an old witness line: %+v, %v", res, err)
	}
	bad := bytes.Clone(old.Signature)
	bad[0] ^= 1
	if witness, err = audit.ReadWitness(strings.NewReader(line(bad))); err != nil {
		t.Fatal(err)
	}
	if res, err := audit.CompareWitness(ctx, tdb.Pool, roots, witness); err != nil || res.OK || !strings.Contains(res.Reason, "bad signature") {
		t.Fatalf("a changed old witness line: %+v, %v", res, err)
	}
}

// A witness line of an SLH-DSA checkpoint names its algorithm; one that names another is refused.
func TestAWitnessLineNamesItsAlgorithm(t *testing.T) {
	line := `{"msg":"audit checkpoint","witness":"audit-checkpoint-2","seq":4,"hash":"00","algorithm":"rsa","signature":"AA==","public_key":"AA=="}`
	if _, err := audit.ReadWitness(strings.NewReader(line + "\n")); err == nil {
		t.Fatal("a witness line of an unknown algorithm was read")
	}
}
