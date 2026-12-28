// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/kenwerk/kenwerk/internal/db"
)

// A file belongs to the space of its page. One that came while its page moved could keep the space the page
// had left, and a migration puts that right.

const fileSpacesMigration = "files_in_the_space_of_their_page"

func isFileSpacesMigration(m db.Migration) bool { return m.Name == fileSpacesMigration }

// stray gives files the space their page is not in.
func (e *env) stray(space string, files ...string) {
	e.t.Helper()
	e.sql("UPDATE attachments SET space_id = $1 WHERE id = ANY($2)", space, files)
}

func TestTheMigrationGivesFilesAndTheirTrashItemsTheSpaceOfTheirPage(t *testing.T) {
	c := newCollabTeam(t)
	other, _ := c.editor.space("OLD")
	elsewhere := c.editor.page(other, nil, "Elsewhere", "x")
	there := c.editor.file(elsewhere, "there.txt", "words")
	c.uploaded("right.txt", "words")
	comment := c.trashedComment("words")
	active, trashed, onlyItem := c.uploaded("active.txt", "words"), c.trashedFile(), c.trashedFile()
	c.e.stray(other, active, trashed)
	c.e.sql("UPDATE trash_items SET space_id = $1 WHERE object_id = ANY($2)", other, []string{trashed, onlyItem})
	// A write gives a row another xmin, so this tells whether a row was written.
	const rows = `SELECT string_agg(id::text || space_id::text || made, ',' ORDER BY id) FROM (
		SELECT id, space_id, xmin::text AS made FROM attachments WHERE id <> ALL($1)
		UNION ALL SELECT id, space_id, xmin::text FROM trash_items WHERE object_id <> ALL($2)) r`
	strayFiles, strayItems := []string{active, trashed}, []string{trashed, onlyItem}
	before := c.e.scalar(rows, strayFiles, strayItems)
	// A published space takes no other write than that of a release.
	c.e.sql("UPDATE spaces SET pair_role = 'published' WHERE id = $1", c.space)

	for range 2 {
		rerunMigrationWhere(t, c.e, fileSpacesMigration, isFileSpacesMigration)
		c.e.wantRows(2, "SELECT count(*) FROM attachments WHERE id = ANY($1) AND space_id = $2", strayFiles, c.space)
		c.e.wantRows(2, "SELECT count(*) FROM trash_items WHERE object_id = ANY($1) AND space_id = $2", strayItems, c.space)
		if after := c.e.scalar(rows, strayFiles, strayItems); after != before {
			t.Errorf("the migration wrote a row that was right:\n%s\nbefore it:\n%s", after, before)
		}
	}
	c.e.wantRows(1, "SELECT count(*) FROM attachments WHERE id = $1 AND space_id = $2", there, other)
	c.e.wantRows(1, "SELECT count(*) FROM trash_items WHERE object_id = $1 AND space_id = $2", comment, c.space)
}

// The run of the migrations tries again after this error, and nobody waits for the migration meanwhile.
func TestTheMigrationOfFilesDoesNotWaitForAPageThatIsHeld(t *testing.T) {
	c := newCollabTeam(t)
	other, _ := c.editor.space("OLD")
	file := c.uploaded("part.txt", "words")
	c.e.stray(other, file)
	migs, err := db.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	migration := migs[slices.IndexFunc(migs, isFileSpacesMigration)].SQL
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	tx, _ := c.e.holding("SELECT 1 FROM pages WHERE id = $1 FOR NO KEY UPDATE", c.page)
	_, err = c.e.app.Pool().Exec(ctx, migration)
	if refused := (*pgconn.PgError)(nil); !errors.As(err, &refused) || refused.Code != "55P03" {
		t.Errorf("the migration ended with %v, want a lock that is not available", err)
	}
	c.e.letGo(tx)
	rerunMigrationWhere(t, c.e, fileSpacesMigration, isFileSpacesMigration)
	c.e.wantRows(1, "SELECT count(*) FROM attachments WHERE id = $1 AND space_id = $2", file, c.space)
}

// strayChange is a request about a file, and what it gives while the file is in the space its page left.
type strayChange struct {
	fileChange
	before []int
}

func strayChanges() []strayChange {
	list := []strayChange{
		{fileChange{name: "version removed", send: func(c collabTeam, file string) <-chan int {
			return c.posts("DELETE", "/api/v1/attachments/"+file+"/versions/1", "")
		}}, []int{http.StatusConflict}},
		{fileChange{name: "move to another page", send: func(c collabTeam, file string) <-chan int {
			return c.movesFile(file, c.editor.page(c.space, nil, "Target", "x"))
		}}, []int{http.StatusConflict}},
		// These go by the page, or write the file without a look at its space.
		{fileChange{name: "delete", send: func(c collabTeam, file string) <-chan int {
			return c.posts("DELETE", "/api/v1/attachments/"+file, "")
		}}, wentWell},
		{fileChange{name: "delete of several", send: func(c collabTeam, file string) <-chan int { return c.deletesFiles(file) }}, wentWell},
	}
	for _, change := range fileChanges {
		before := []int{http.StatusConflict}
		if change.name == "new version" { // by its name, on the page
			before = wentWell
		}
		list = append(list, strayChange{change, before})
	}
	return list
}

func TestAFileInTheSpaceItsPageLeftCanBeChangedAfterTheMigration(t *testing.T) {
	for _, change := range strayChanges() {
		for _, migrated := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, migrated %v", change.name, migrated), func(t *testing.T) {
				c := newCollabTeam(t)
				other, _ := c.editor.space("OLD")
				file := c.twoVersions()
				c.e.stray(other, file)
				if !migrated {
					awaitStatus(t, change.send(c, file), "the change before the migration", change.before...)
					return
				}
				rerunMigrationWhere(t, c.e, fileSpacesMigration, isFileSpacesMigration)
				awaitStatus(t, change.send(c, file), "the change after the migration", wentWell...)
				c.e.wantRows(0, "SELECT count(*) FROM trash_items WHERE space_id = $1", other)
			})
		}
	}
}

// A move of the page puts the file right as well, so nobody has to wait for a repair.
func TestAMoveOfAPageTakesAFileAlongThatWasInAnotherSpace(t *testing.T) {
	c := newCollabTeam(t)
	other, _ := c.editor.space("OLD")
	target, _ := c.editor.space("DST")
	file := c.uploaded("part.txt", "words")
	c.e.stray(other, file)
	awaitStatus(t, c.movesTo(target), "the move", http.StatusOK)
	c.e.wantRows(1, "SELECT count(*) FROM attachments WHERE id = $1 AND space_id = $2", file, target)
}

// writeLimit is far more than a write takes here. When a client leaves, its request ends, so a write that
// goes on without an end fails the test and does not hold it up.
const writeLimit = 15 * time.Second

func TestAWriteOfAnOfficeDocumentInTheSpaceItsPageLeftEndsAndGoesWellAfterTheMigration(t *testing.T) {
	for name, tc := range map[string]struct {
		refused int
		write   func(w *officeItemWorld) func() int
	}{
		// To the engine a conflict is about its lock, so it gets what it gets when there is no place.
		"a save": {http.StatusServiceUnavailable, func(w *officeItemWorld) func() int {
			f := w.openItem(w.owner, map[string]any{})
			stamp, client := f.stamp(), &http.Client{Timeout: writeLimit}
			return func() int {
				req, err := http.NewRequest("POST", w.listener.URL+f.uri("/contents"), strings.NewReader("second"))
				if err != nil {
					w.t.Fatal(err)
				}
				req.Header = f.signed("/contents", saveHeaders("", stamp)...)
				resp, err := client.Do(req)
				if err != nil {
					w.t.Fatalf("the save did not end: %v", err)
				}
				_ = resp.Body.Close()
				return resp.StatusCode
			}
		}},
		"a restore": {http.StatusConflict, func(w *officeItemWorld) func() int {
			w.owner.c.Timeout = writeLimit
			return func() int { return w.statusOf(w.owner, "POST", w.item+"/versions/1/restore", "") }
		}},
	} {
		t.Run(name, func(t *testing.T) {
			w := newOfficeItemWorld(t)
			other, _ := w.owner.space("OLD")
			write := tc.write(w)
			w.stray(other, w.file)
			if status := write(); status != tc.refused || w.versions() != 1 {
				t.Errorf("before the migration: %d and %d versions, want %d and one", status, w.versions(), tc.refused)
			}
			rerunMigrationWhere(t, w.env, fileSpacesMigration, isFileSpacesMigration)
			if status := write(); status != http.StatusOK || w.versions() != 2 {
				t.Errorf("after the migration: %d and %d versions, want 200 and two", status, w.versions())
			}
		})
	}
}
