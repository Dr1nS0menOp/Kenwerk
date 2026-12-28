// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"testing"
	"time"
)

func TestASiteThatShowsNothingIsNotLookedAt(t *testing.T) {
	s := siteSetup(t)
	tx, _ := s.holder()
	if _, err := tx.Exec(context.Background(), `SELECT 1 FROM public_sites WHERE id = $1 FOR UPDATE`, s.site); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := s.app.Sites().Enforce(ctx); err != nil {
		t.Fatalf("the check waited for a site that was never published: %v", err)
	}
}
