// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kenwerk/kenwerk/internal/identity"
)

// A closed pool stands for a database that fails after the import was committed.
func TestAnImportThatCannotBeReadBackStillAnswersWithTheRulesItMade(t *testing.T) {
	pool, err := pgxpool.New(context.Background(), "postgres://nobody@localhost:1/none")
	if err != nil {
		t.Fatal(err)
	}
	pool.Close()
	s := &Service{Deps: Deps{Pool: pool}, now: time.Now}
	archive := Definition{Trigger: Trigger{Kind: TriggerManual}, Actions: []Action{{Type: ActArchive}}}
	checked := []newRule{
		{rule: Rule{ID: uuid.New(), Name: "One"}},
		{rule: Rule{ID: uuid.New(), Name: "Two", Definition: archive}},
	}
	got := s.imported(context.Background(), identity.Caller{UserID: uuid.New()}, checked)
	if len(got) != 2 {
		t.Fatalf("%d rules were answered, want the 2 that were stored", len(got))
	}
	for i, r := range got {
		if r.ID != checked[i].rule.ID || r.Name != checked[i].rule.Name {
			t.Errorf("rule %d is %v, want the one that was stored", i, r.ID)
		}
		if r.Problems == nil || r.Labels == nil || r.Dangerous == nil {
			t.Errorf("rule %d would be told as null where a list belongs: %+v", i, r)
		}
	}
	// The answer still says which steps need a try and a confirmation before the rule goes on.
	if len(got[0].Dangerous) != 0 || len(got[1].Dangerous) != 1 || got[1].DefinitionHash == "" {
		t.Errorf("the dangerous steps are %v and %v", got[0].Dangerous, got[1].Dangerous)
	}
}
