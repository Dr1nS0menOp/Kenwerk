// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// unpinnedFilesOf lists what perm_unpinned_files says of a person, asked of the given pages
// or, with allPages, of every page.
func unpinnedFilesOf(t *testing.T, e *env, person string, pages []string, allPages bool) []string {
	t.Helper()
	query, args := "SELECT attachment_id::text FROM perm_unpinned_files($1, $2::uuid[])", []any{person, pages}
	if allPages {
		query, args = "SELECT attachment_id::text FROM perm_unpinned_files($1)", []any{person}
	}
	rows, err := e.app.Pool().Query(context.Background(), query, args...)
	if err != nil {
		t.Fatal(err)
	}
	files, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(files)
	return files
}

// TestUnpinnedFilesAskedOfSomePagesAnswersAsForEveryPageAndNoMore holds the new form of the
// rule to the old one: for the pages asked about the answer is the same, for the others it
// says nothing, and an empty list asks about no page (spec 122, PF2f).
func TestUnpinnedFilesAskedOfSomePagesAnswersAsForEveryPageAndNoMore(t *testing.T) {
	e := newEnv(t)
	w := newControlWorld(e, "PFU")
	page, _ := w.approvedWithFile("Forms")
	secret := w.author.file(page, "platypusplan.txt", "secret plan")
	otherPage, _ := w.approvedWithFile("Other forms")
	otherSecret := w.author.file(otherPage, "echidnaplan.txt", "other secret")

	every := unpinnedFilesOf(t, e, w.reader.id, nil, true)
	want := []string{secret, otherSecret}
	slices.Sort(want)
	if !slices.Equal(every, want) {
		t.Fatalf("every page: %v, want %v", every, want)
	}
	if got := unpinnedFilesOf(t, e, w.reader.id, []string{page, otherPage}, false); !slices.Equal(got, want) {
		t.Fatalf("both pages: %v, want %v", got, want)
	}
	if got := unpinnedFilesOf(t, e, w.reader.id, []string{page}, false); !slices.Equal(got, []string{secret}) {
		t.Fatalf("one page: %v, want only %s", got, secret)
	}
	if got := unpinnedFilesOf(t, e, w.reader.id, []string{}, false); len(got) != 0 {
		t.Fatalf("no pages: %v", got)
	}
	if got := unpinnedFilesOf(t, e, w.reader.id, []string{uuid.NewString()}, false); len(got) != 0 {
		t.Fatalf("a page without files: %v", got)
	}
	if got := unpinnedFilesOf(t, e, w.author.id, []string{page, otherPage}, false); len(got) != 0 {
		t.Fatalf("an author, who may edit those pages, is held back: %v", got)
	}
}
