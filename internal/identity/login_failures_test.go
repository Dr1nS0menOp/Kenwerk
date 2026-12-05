// SPDX-License-Identifier: Apache-2.0

package identity_test

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/keys"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

func loginFailureService(t *testing.T) (*identity.Service, testutil.TestDB) {
	t.Helper()
	tdb := testutil.Database(t)
	ring, err := keys.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	return identity.NewService(tdb.Pool, ids.New(), identity.Options{Params: fast, Keyring: ring,
		SessionIdleTimeout: time.Hour, SessionMaxAge: 8 * time.Hour}), tdb
}

func countFailure(t *testing.T, svc *identity.Service, window time.Duration, keys ...string) {
	t.Helper()
	if err := svc.CountLoginFailure(context.Background(), keys, window); err != nil {
		t.Fatal(err)
	}
}

func TestLoginFailuresKeepNoAddressAndEndWithTheirWindow(t *testing.T) {
	svc, tdb := loginFailureService(t)
	ctx := context.Background()
	address, account := "ip:198.51.100.1", "acc:ann@example.com"
	countFailure(t, svc, time.Hour, address, account)
	countFailure(t, svc, time.Hour, address, account)
	counts, err := svc.LoginFailures(ctx, []string{address, account, "ip:192.0.2.1"})
	if err != nil {
		t.Fatal(err)
	}
	if counts[address] != 2 || counts[account] != 2 || counts["ip:192.0.2.1"] != 0 {
		t.Fatalf("counts: %v, want 2, 2 and 0", counts)
	}

	rows, err := tdb.Pool.Query(ctx, "SELECT key_hash FROM login_failures")
	if err != nil {
		t.Fatal(err)
	}
	stored, err := pgx.CollectRows(rows, pgx.RowTo[[]byte])
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range stored {
		if bytes.Contains(key, []byte("198.51.100.1")) || bytes.Contains(key, []byte("ann@example.com")) || len(key) != 32 {
			t.Fatalf("a stored key is not a fingerprint: %q", key)
		}
	}

	if err := svc.ForgetLoginFailures(ctx, account); err != nil {
		t.Fatal(err)
	}
	if counts, _ := svc.LoginFailures(ctx, []string{address, account}); counts[address] != 2 || counts[account] != 0 {
		t.Fatalf("after forgetting the account: %v, want the address kept", counts)
	}
}

func TestAnEndedWindowOfLoginFailuresStartsAgainAndIsCleanedUp(t *testing.T) {
	svc, tdb := loginFailureService(t)
	ctx := context.Background()
	countFailure(t, svc, time.Hour, "ip:198.51.100.1")
	countFailure(t, svc, time.Microsecond, "ip:203.0.113.5")
	if counts, _ := svc.LoginFailures(ctx, []string{"ip:203.0.113.5"}); counts["ip:203.0.113.5"] != 0 {
		t.Fatalf("an ended window still counts %d", counts["ip:203.0.113.5"])
	}
	countFailure(t, svc, time.Microsecond, "ip:203.0.113.6")
	countFailure(t, svc, time.Hour, "ip:203.0.113.6")
	if counts, _ := svc.LoginFailures(ctx, []string{"ip:203.0.113.6"}); counts["ip:203.0.113.6"] != 1 {
		t.Fatalf("a failure after an ended window counts %d, want 1", counts["ip:203.0.113.6"])
	}
	if err := svc.PurgeExpired(ctx); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := tdb.Pool.QueryRow(ctx, "SELECT count(*) FROM login_failures").Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 2 {
		t.Fatalf("%d rows after the clean-up, want the 2 whose window runs", left)
	}
}
