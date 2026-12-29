// SPDX-License-Identifier: Apache-2.0

package jobs

import (
	"context"
	"reflect"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

// enqueueFor queues a job of kind for c.
func enqueueFor(t *testing.T, s *Service, kind string, c identity.Caller) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	var id uuid.UUID
	if err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		id, err = s.EnqueueFor(ctx, tx, kind, map[string]any{}, c)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return id
}

// The person and the credential of the request are those of its job, so what the job does is
// audited as what the request asked for (spec 096).
func TestAJobKeepsWhoAskedForItAndThroughWhat(t *testing.T) {
	s := worker(testutil.Database(t).Pool)
	var ran []Job
	s.Register("asked", func(_ context.Context, j Job) (any, error) { ran = append(ran, j); return nil, nil })
	person := ids.New()
	via := &audit.Via{Kind: audit.ViaGrant, Assistant: true, GrantID: "g", ClientID: "c", ClientName: "Test assistant"}
	for _, through := range []*audit.Via{via, nil} {
		id := enqueueFor(t, s, "asked", identity.Caller{UserID: person, Meta: identity.RequestMeta{RequestID: "r", Via: through}})
		if did, err := s.RunOnce(context.Background()); err != nil || !did {
			t.Fatalf("the job did not run: %v %v", did, err)
		}
		want := identity.Caller{UserID: person, Meta: identity.RequestMeta{RequestID: "job-" + id.String(), Via: through}}
		if got := ran[len(ran)-1].Caller(); !reflect.DeepEqual(got, want) {
			t.Errorf("the job works as %+v, want %+v", got, want)
		}
	}
}

// What settles a job that a worker left behind may queue the rest of it, and that is still the
// credential's work.
func TestTheSettlementOfALeftJobKnowsWhatItCameThrough(t *testing.T) {
	ctx := context.Background()
	tdb := testutil.Database(t)
	s := worker(tdb.Pool)
	s.Register("left", func(context.Context, Job) (any, error) { return nil, nil })
	var settled []Job
	s.OnInterrupted("left", func(_ context.Context, _ pgx.Tx, j Job) error { settled = append(settled, j); return nil })
	id := enqueueFor(t, s, "left", identity.Caller{UserID: ids.New(), Meta: identity.RequestMeta{Via: &audit.Via{Kind: audit.ViaToken, TokenID: "t"}}})
	if did, err := s.settle(ctx, id, leftJob{where: "status = 'queued'", reason: stoppedWorker}); err != nil || !did {
		t.Fatalf("the job was not settled: %v %v", did, err)
	}
	if len(settled) != 1 || settled[0].Via == nil || settled[0].Via.TokenID != "t" {
		t.Errorf("the settlement was told of %+v", settled)
	}
}
