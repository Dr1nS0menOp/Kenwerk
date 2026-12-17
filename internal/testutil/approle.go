// SPDX-License-Identifier: Apache-2.0

package testutil

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kenwerk/kenwerk/internal/db"
)

// AppPool makes an application role with the rights GrantApp gives it, as a real installation
// holds it beside the owner of the tables, and connects to tdb as that role. The role goes with
// the test.
func AppPool(t testing.TB, tdb TestDB) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()
	role := "dfl_app_" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	if _, err := tdb.Pool.Exec(ctx, "CREATE ROLE "+role+" LOGIN PASSWORD 'app'"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = tdb.Pool.Exec(context.Background(), "DROP OWNED BY "+role)
		_, _ = tdb.Pool.Exec(context.Background(), "DROP ROLE "+role)
	})
	if err := db.GrantApp(ctx, tdb.Pool, role); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(tdb.URL)
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword(role, "app")
	pool, err := db.Open(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}
