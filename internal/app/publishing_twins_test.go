// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/pages"
)

// WriteTwins against WriteTwin one write at a time (spec 122, M5): the same twins, rows, audit and
// events, in the same order, whichever writes of a set go alone. A run never names a twin twice
// and never releases a template, so those shapes are reached here and not through a run.

// twinForm writes a list of twin writes in one of the two forms.
type twinForm func(ctx context.Context, tx pgx.Tx, c identity.Caller, list []pages.TwinWrite) error

// twinForms are WriteTwin called for each write in turn, and WriteTwins.
func twinForms(svc *pages.Service) (oneByOne, asSet twinForm) {
	oneByOne = func(ctx context.Context, tx pgx.Tx, c identity.Caller, list []pages.TwinWrite) error {
		for _, w := range list {
			if _, err := svc.WriteTwin(ctx, tx, c, w); err != nil {
				return err
			}
		}
		return nil
	}
	asSet = func(ctx context.Context, tx pgx.Tx, c identity.Caller, list []pages.TwinWrite) error {
		_, err := svc.WriteTwins(ctx, tx, c, list)
		return err
	}
	return oneByOne, asSet
}

// keptWrite is a new version of the twin of a page of the grid that stays where it is, with the
// look and labels it has, as a release of a page that only changed its text writes.
func keptWrite(g *gridWorld, tx pgx.Tx, title string) pages.TwinWrite {
	g.e.t.Helper()
	w := pages.TwinWrite{ID: uuid.MustParse(g.twin(g.pages[title])), Labels: []string{}, Same: true,
		Version: &pages.TwinVersion{Title: title, Summary: "a set", Doc: document.Node{Type: "doc", Content: []document.Node{
			{Type: "paragraph", Content: []document.Node{{Type: "text", Text: title + ", written again"}}}}}}}
	if err := tx.QueryRow(context.Background(), "SELECT parent_id FROM pages WHERE id = $1", w.ID).Scan(&w.Parent); err != nil {
		g.e.t.Fatal(err)
	}
	return w
}

// rareTwinWrites are writes that go together around each kind that goes alone: a move, one with
// no version, a controlled twin, a template and a twin named twice. The published space follows
// a workflow, as one linked before the check at linking could.
func rareTwinWrites(g *gridWorld, tx pgx.Tx) []pages.TwinWrite {
	g.e.t.Helper()
	ctx := context.Background()
	template := keptWrite(g, tx, "Plain 1")
	if _, err := tx.Exec(ctx, "UPDATE pages SET kind = 'template' WHERE id = $1", template.ID); err != nil {
		g.e.t.Fatal(err)
	}
	controlled := keptWrite(g, tx, "Section")
	if _, err := tx.Exec(ctx, `INSERT INTO page_control (page_id, workflow_id, workflow_version, state_id, state_kind, governed_by)
		SELECT $1, workflow_id, 1, 'draft', 'draft', 'page' FROM space_workflows WHERE space_id = $2`, controlled.ID, g.published); err != nil {
		g.e.t.Fatal(err)
	}
	annex := uuid.MustParse(g.twin(g.pages["Annex"]))
	moved := keptWrite(g, tx, "Forms")
	moved.Parent = &annex
	lookOnly := keptWrite(g, tx, "Guide")
	lookOnly.Version, lookOnly.Same, lookOnly.Look, lookOnly.Labels = nil, false, pages.Look{Emoji: "📕"}, []string{"later"}
	return []pages.TwinWrite{keptWrite(g, tx, "Plain 0"), moved, keptWrite(g, tx, "Chapter"), lookOnly, controlled,
		template, keptWrite(g, tx, "Annex"), keptWrite(g, tx, "Plain 2"), keptWrite(g, tx, "Plain 2"), keptWrite(g, tx, "Plain 3")}
}

// writtenBy writes a list in one form inside a transaction that is rolled back, and says what it
// left: the published space with every table that follows a version, then the audit and the
// events in the order they were written; or the error that stopped it.
func writtenBy(g *gridWorld, form twinForm, writes func(*gridWorld, pgx.Tx) []pages.TwinWrite) ([]string, error) {
	g.e.t.Helper()
	ctx := context.Background()
	names := g.names()
	tx, err := g.e.app.Pool().Begin(ctx)
	if err != nil {
		g.e.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var pend int64
	if err := tx.QueryRow(ctx, "SELECT set_config('kenwerk.release', 'on', true), COALESCE((SELECT max(pend) FROM audit_pending), 0)").
		Scan(new(string), &pend); err != nil {
		g.e.t.Fatal(err)
	}
	if err := form(ctx, tx, identity.Caller{UserID: uuid.MustParse(g.admin.id)}, writes(g, tx)); err != nil {
		return nil, err
	}
	var out []string
	read := func(label, query string, args ...any) {
		rows, err := tx.Query(ctx, query, args...)
		if err != nil {
			g.e.t.Fatalf("%s: %v", label, err)
		}
		lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			g.e.t.Fatalf("%s: %v", label, err)
		}
		for _, l := range lines {
			out = append(out, label+" "+g.normalise(names, l))
		}
	}
	for _, q := range publishedTables() {
		read(q.label, q.sql+" ORDER BY 1", g.published)
	}
	read("audit", "SELECT action||' '||object_id||' '||payload FROM audit_pending WHERE pend > $1 ORDER BY pend", pend)
	read("event", "SELECT type||' '||payload::text FROM outbox_events WHERE created_at >= now() ORDER BY created_at, id")
	return out, nil
}

// TestWritingTwinsAsASetWritesWhatWritingThemOneByOneWrote: a set with a move, a write with no
// version, a controlled twin, a template and a twin named twice between writes that go together leaves the same
// twins, rows, audit and events, in the same order, as WriteTwin called for each in turn; and a
// write that takes an exempt label off is refused in both forms, as WriteTwin refuses it.
func TestWritingTwinsAsASetWritesWhatWritingThemOneByOneWrote(t *testing.T) {
	e := newEnv(t)
	g := newGridWorld(e, "TWINSET")
	g.release(gridRounds()[0], releaseLimits(false, false), "First")
	flow := g.admin.ok("POST", "/api/v1/spaces/"+g.other+"/workflows", map[string]any{"name": "Review", "definition": reviewFlow()})["id"].(string)
	e.sql("UPDATE workflows SET space_id = $1 WHERE id = $2", g.published, flow)
	e.sql(`INSERT INTO space_workflows (space_id, workflow_id, kinds, set_by, exempt_labels) VALUES ($1, $2, '{page}', $3, '{policy}')`,
		g.published, flow, g.admin.id)
	oneByOne, asSet := twinForms(e.app.PagesForTest())
	want, err := writtenBy(g, oneByOne, rareTwinWrites)
	if err != nil {
		t.Fatal(err)
	}
	got, err := writtenBy(g, asSet, rareTwinWrites)
	if err != nil {
		t.Fatal(err)
	}
	if len(want) != len(got) {
		t.Fatalf("one by one left %d lines, as a set %d", len(want), len(got))
	}
	for i := range want {
		if want[i] != got[i] {
			t.Fatalf("line %d differs:\none by one: %s\nas a set:   %s", i, want[i], got[i])
		}
	}

	dropsExempt := func(g *gridWorld, tx pgx.Tx) []pages.TwinWrite {
		annex := keptWrite(g, tx, "Annex")
		annex.Same, annex.Labels = false, []string{"hr"}
		return []pages.TwinWrite{keptWrite(g, tx, "Plain 0"), annex, keptWrite(g, tx, "Plain 3")}
	}
	_, wantErr := writtenBy(g, oneByOne, dropsExempt)
	_, gotErr := writtenBy(g, asSet, dropsExempt)
	if wantErr == nil || gotErr == nil || wantErr.Error() != gotErr.Error() {
		t.Fatalf("a write that takes an exempt label off: one by one %v, as a set %v", wantErr, gotErr)
	}
}
