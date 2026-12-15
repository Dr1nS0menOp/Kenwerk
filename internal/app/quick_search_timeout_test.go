// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/kenwerk/kenwerk/internal/identity"
)

// A quick search of pages that runs out of time leaves its transaction unusable. The box still
// answers: the groups read before it are there, and the pages say nothing (spec 122, PF2f).
func TestAQuickSearchThatRunsOutOfTimeStillAnswersWithTheOtherGroups(t *testing.T) {
	e := newEnv(t)
	reader := e.user("quick-timeout@example.com", identity.PermUseProduct, identity.PermCreateSpace, identity.PermViewProfiles)
	space, home := reader.space("TMO")
	page := reader.page(space, home, "Timeoutword plan", "text")
	reader.file(page, "timeoutword-figures.txt", "figures")
	ctx := context.Background()
	tx, err := e.app.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "LOCK TABLE search_pages IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	out := reader.want(200, "GET", "/api/v1/search/quick?q=timeoutword", nil)
	var body struct {
		Pages []any `json:"pages"`
		Files []struct {
			Filename string `json:"filename"`
		} `json:"files"`
	}
	if err := json.Unmarshal([]byte(out), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Pages) != 0 || len(body.Files) != 1 || body.Files[0].Filename != "timeoutword-figures.txt" {
		t.Fatalf("a search that ran out of time answered %s", out)
	}
}

// What filters alone find, such as a label in the box, is still found in the one transaction.
func TestAQuickSearchOfALabelAloneStillFindsItsPages(t *testing.T) {
	e := newEnv(t)
	reader := e.user("quick-label@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	space, home := reader.space("LBL")
	page := reader.page(space, home, "Labelled page", "text")
	reader.ok("POST", "/api/v1/pages/"+page+"/labels", map[string]any{"label": "quickfilter"})
	if got := titlesOfQuickSearch(t, reader, "label:quickfilter"); len(got) != 1 || got[0] != "Labelled page" {
		t.Fatalf("a label alone found %v", got)
	}
}
