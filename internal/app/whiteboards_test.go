// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/config"
	"github.com/kenwerk/kenwerk/internal/pages"
	"github.com/kenwerk/kenwerk/internal/workflow"
)

// The whiteboard as an item kind (spec 128, wave WB1).

func drawingOf(word string) string {
	return `<mxfile><diagram name="Page-1" id="a"><mxGraphModel><root><mxCell id="0"/><mxCell id="1" parent="0"/>` +
		`<mxCell id="2" value="` + word + `" style="rounded=0;" vertex="1" parent="1"><mxGeometry x="0" y="0" width="100" height="40" as="geometry"/></mxCell>` +
		`</root></mxGraphModel></diagram></mxfile>`
}

func boardText(word string) map[string]any {
	return map[string]any{"type": "doc", "content": []any{map[string]any{"type": "board", "attrs": map[string]any{"xml": drawingOf(word)}}}}
}

func withDrawingService(c *config.Config) { c.DrawingURL, _ = url.Parse("https://draw.example.com") }

func whiteboardBody(space string) map[string]any {
	return map[string]any{"space_id": space, "title": "Ideas", "kind": "whiteboard", "diagram": drawingOf("zebrafish")}
}

// controlSpace puts a space under document control.
func controlSpace(u *user, space string) {
	u.e.t.Helper()
	workflow := u.ok("POST", "/api/v1/spaces/"+space+"/workflows", map[string]any{"name": "Review", "definition": reviewFlow()})["id"]
	u.ok("PUT", "/api/v1/spaces/"+space+"/workflow", map[string]any{"workflow_id": workflow, "kinds": []string{"page"}})
}

func TestAWhiteboardIsRefusedWithoutThePartTheDrawingServiceOrAFreeSpace(t *testing.T) {
	off := newInstalledEnv(t, withDrawingService)
	root := admin(off)
	space, _ := root.space("OFF")
	root.want(http.StatusNotFound, "POST", "/api/v1/pages", whiteboardBody(space))

	bare := newEnv(t)
	owner, _, _, noService := bare.team("ENG")
	if out := owner.want(http.StatusConflict, "POST", "/api/v1/pages", whiteboardBody(noService)); !strings.Contains(out, "no_drawing_service") {
		t.Errorf("the refusal does not say why: %s", out)
	}

	e := newEnvWith(t, withDrawingService)
	owner, _, _, controlled := e.team("ENG")
	controlSpace(owner, controlled)
	if out := owner.want(http.StatusConflict, "POST", "/api/v1/pages", whiteboardBody(controlled)); !strings.Contains(out, "controlled_space") {
		t.Errorf("the refusal does not say why: %s", out)
	}
}

func TestAWhiteboardChangesOnlyThroughItsOwnSavesAndOnlyItHoldsABoard(t *testing.T) {
	e := newEnvWith(t, withDrawingService)
	owner, _, viewer, space := e.team("ENG")
	viewer.want(http.StatusForbidden, "POST", "/api/v1/pages", whiteboardBody(space))
	owner.want(http.StatusBadRequest, "POST", "/api/v1/pages", map[string]any{"space_id": space, "title": "Bad", "kind": "whiteboard", "diagram": "<svg/>"})
	owner.want(http.StatusBadRequest, "POST", "/api/v1/pages", map[string]any{"space_id": space, "title": "Bad", "diagram": drawingOf("x")})

	made := owner.ok("POST", "/api/v1/pages", whiteboardBody(space))
	if made["status"] != "published" || made["kind"] != "whiteboard" {
		t.Fatalf("a whiteboard has its surface at once: %v", made)
	}
	id := made["id"].(string)
	if tree := owner.want(http.StatusOK, "GET", "/api/v1/spaces/"+space+"/tree", nil); !strings.Contains(tree, "Ideas") {
		t.Errorf("not in the tree: %s", tree)
	}
	publish := map[string]any{"title": "Ideas", "document": docOf(paraOf(textOf("x"))), "base_version": 1}
	owner.want(http.StatusConflict, "POST", "/api/v1/pages/"+id+"/publish", publish)
	owner.want(http.StatusConflict, "PUT", "/api/v1/pages/"+id+"/draft", publish)
	// A text people work on holds no board, whatever its page is.
	publish["document"] = boardText("x")
	owner.want(http.StatusBadRequest, "POST", "/api/v1/pages/"+id+"/publish", publish)
	owner.want(http.StatusBadRequest, "PUT", "/api/v1/pages/"+id+"/draft", publish)
	owner.want(http.StatusConflict, "POST", "/api/v1/pages/"+id+"/kind", map[string]any{"kind": "page"})
	owner.want(http.StatusBadRequest, "POST", "/api/v1/pages/"+id+"/save-as-template", map[string]any{"name": "Board"})

	page := owner.page(space, nil, "Words", "text")
	words := map[string]any{"title": "Words", "document": boardText("x"), "base_version": 1}
	owner.want(http.StatusBadRequest, "POST", "/api/v1/pages/"+page+"/publish", words)
	owner.want(http.StatusBadRequest, "PUT", "/api/v1/pages/"+page+"/draft", words)

	owner.want(http.StatusBadRequest, "POST", "/api/v1/saved-blocks", map[string]any{"name": "Board", "document": boardText("x")})

	owner.ok("PATCH", "/api/v1/pages/"+id, map[string]any{"title": "Plans"})
	owner.ok("POST", "/api/v1/pages/"+id+"/versions/1/restore", map[string]any{})
}

// wantBoardInfo checks what the board's own route tells after one rename.
func wantBoardInfo(u *user, board, title, space string) {
	u.e.t.Helper()
	info := u.ok("GET", board, nil)
	if info["title"] != title || info["version"] != float64(2) || info["space_id"] != space {
		u.e.t.Errorf("the board is told as %v", info)
	}
}

func TestTheReadRoutesOfAWhiteboardFollowViewAccess(t *testing.T) {
	e := newEnvWith(t, withDrawingService)
	owner, _, viewer, space := e.team("ENG")
	id := owner.ok("POST", "/api/v1/pages", whiteboardBody(space))["id"].(string)
	owner.ok("PATCH", "/api/v1/pages/"+id, map[string]any{"title": "Plans"})
	board := "/api/v1/whiteboards/" + id

	wantBoardInfo(viewer, board, "Plans", space)
	if file := viewer.want(http.StatusOK, "GET", board+"/diagram", nil); !strings.HasPrefix(file, "<mxfile") || !strings.Contains(file, "zebrafish") {
		t.Errorf("the drawing is %s", file)
	}
	if words := viewer.want(http.StatusOK, "GET", board+"/text?version=1", nil); !strings.Contains(words, "zebrafish") || !strings.Contains(words, `"version":1`) {
		t.Errorf("the words are %s", words)
	}
	viewer.want(http.StatusNotFound, "GET", board+"/diagram?version=9", nil)
	viewer.want(http.StatusNotFound, "GET", board+"/text?version=0", nil)
	if out := viewer.want(http.StatusOK, "GET", "/api/v1/search?q=zebrafish", nil); !strings.Contains(out, "Plans") {
		t.Errorf("the words of the board are not found: %s", out)
	}
	page := owner.page(space, nil, "Words", "text")
	viewer.want(http.StatusNotFound, "GET", "/api/v1/whiteboards/"+page, nil)

	owner.restrict(id, "view", owner.id)
	for _, path := range []string{board, board + "/diagram", board + "/text"} {
		viewer.want(http.StatusNotFound, "GET", path, nil)
	}
	if out := viewer.want(http.StatusOK, "GET", "/api/v1/search?q=zebrafish", nil); strings.Contains(out, "Plans") {
		t.Errorf("the words of a hidden board are found: %s", out)
	}

}

// Switching the part off closes its routes and makes no new board; an old one stays.
func TestSwitchingWhiteboardsOffClosesTheirRoutesAndKeepsTheBoards(t *testing.T) {
	e := newEnvWith(t, withDrawingService)
	owner, _, _, space := e.team("ENG")
	id := owner.ok("POST", "/api/v1/pages", whiteboardBody(space))["id"].(string)
	board := "/api/v1/whiteboards/" + id
	root := admin(e)
	root.want(http.StatusNoContent, "PUT", "/api/v1/admin/experimental", map[string]any{"on": []string{}})
	for _, path := range []string{board, board + "/diagram", board + "/text"} {
		owner.want(http.StatusNotFound, "GET", path, nil)
	}
	owner.want(http.StatusNotFound, "POST", "/api/v1/pages", whiteboardBody(space))
	owner.want(http.StatusNotFound, "POST", "/api/v1/pages/"+id+"/copy", map[string]any{})
	owner.ok("GET", "/api/v1/pages/"+id, nil)
}

func TestAWhiteboardIsNotMovedOrCopiedIntoAControlledSpace(t *testing.T) {
	e := newEnvWith(t, withDrawingService)
	owner, _, _, space := e.team("ENG")
	controlled, _ := owner.space("CTL")
	controlSpace(owner, controlled)
	folder := owner.ok("POST", "/api/v1/pages", map[string]any{"space_id": space, "title": "Group", "kind": "folder"})["id"].(string)
	body := whiteboardBody(space)
	body["parent_id"] = folder
	id := owner.ok("POST", "/api/v1/pages", body)["id"].(string)

	owner.want(http.StatusConflict, "POST", "/api/v1/pages/"+id+"/move", map[string]any{"space_id": controlled})
	owner.want(http.StatusConflict, "POST", "/api/v1/pages/"+folder+"/move", map[string]any{"space_id": controlled})
	owner.want(http.StatusConflict, "POST", "/api/v1/pages/"+id+"/copy", map[string]any{"space_id": controlled})
	owner.want(http.StatusConflict, "POST", "/api/v1/pages/"+folder+"/copy", map[string]any{"space_id": controlled, "include_children": true})

	copied := owner.ok("POST", "/api/v1/pages/"+id+"/copy", map[string]any{})
	if copied["kind"] != "whiteboard" {
		t.Fatalf("a copy of a whiteboard is a whiteboard: %v", copied)
	}
}

// A node of the previous release serves a board as if it were a page, so the part waits.
func TestWhiteboardsStayOffWhileAnOlderReleaseRuns(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	on := map[string]any{"on": []string{"whiteboards"}}
	root.want(http.StatusNoContent, "PUT", "/api/v1/admin/experimental", map[string]any{"on": []string{}})
	e.sql(`INSERT INTO nodes (id, role, version, max_migration, last_seen_at) VALUES (gen_random_uuid(), 'all', 'older', 86, now())`)
	if out := root.want(http.StatusConflict, "PUT", "/api/v1/admin/experimental", on); !strings.Contains(out, "older_release_running") {
		t.Fatalf("refusal: %s", out)
	}
	e.sql(`UPDATE nodes SET last_seen_at = now() - interval '1 hour' WHERE version = 'older'`)
	root.want(http.StatusNoContent, "PUT", "/api/v1/admin/experimental", on)
}

// Who cannot make a whiteboard is told so before the drawing is read: each of these drawings
// would be refused by its gate.
func TestWhoCannotMakeAWhiteboardIsToldBeforeTheDrawingIsRead(t *testing.T) {
	unreadable := func(space string) map[string]any {
		body := whiteboardBody(space)
		body["diagram"] = "<svg/>"
		return body
	}
	off := newInstalledEnv(t, withDrawingService)
	root := admin(off)
	space, _ := root.space("OFF")
	root.want(http.StatusNotFound, "POST", "/api/v1/pages", unreadable(space))

	bare := newEnv(t)
	owner, _, _, noService := bare.team("ENG")
	owner.want(http.StatusConflict, "POST", "/api/v1/pages", unreadable(noService))

	e := newEnvWith(t, withDrawingService)
	owner, _, viewer, open := e.team("ENG")
	viewer.want(http.StatusForbidden, "POST", "/api/v1/pages", unreadable(open))
	controlled, _ := owner.space("CTL")
	controlSpace(owner, controlled)
	owner.want(http.StatusConflict, "POST", "/api/v1/pages", unreadable(controlled))
}

func TestACommentNeverHoldsABoard(t *testing.T) {
	e := newEnvWith(t, withDrawingService)
	owner, _, _, space := e.team("ENG")
	page := owner.page(space, nil, "Words", "text")
	out := owner.want(http.StatusBadRequest, "POST", "/api/v1/pages/"+page+"/comments", map[string]any{"body": boardText("x")})
	if !strings.Contains(out, "cannot hold a board") {
		t.Errorf("the refusal does not say why: %s", out)
	}
}

// The drawing service an administrator sets up while the node runs counts as one set at the
// start.
func TestADrawingServiceSetInTheAdministrationMakesWhiteboards(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	space, _ := root.space("ENG")
	root.want(http.StatusConflict, "POST", "/api/v1/pages", whiteboardBody(space))
	_, recovery := root.enrolTOTP()
	root.ok("PUT", connectionsRoute+"/drawing", addressChange("https://draw.example.com", recovery[0]))
	root.ok("POST", "/api/v1/pages", whiteboardBody(space))
}

// A bundle cannot do what no screen or route does: put a whiteboard under document control.
func TestABundleCannotPutAWhiteboardUnderDocumentControl(t *testing.T) {
	e := newEnvWith(t, withDrawingService)
	owner, _, _, space := e.team("ENG")
	board := uuid.MustParse(owner.ok("POST", "/api/v1/pages", whiteboardBody(space))["id"].(string))
	raw, err := json.Marshal(reviewFlow())
	if err != nil {
		t.Fatal(err)
	}
	var definition workflow.Definition
	if err := json.Unmarshal(raw, &definition); err != nil {
		t.Fatal(err)
	}
	flow := uuid.New()
	rec := pages.ControlRecord{
		Workflows: []pages.BundledWorkflow{{ID: flow, Name: "Review", Definition: definition}},
		Pages:     []pages.BundledControl{{PageID: board, WorkflowID: flow, HeadVersion: 1}},
	}
	ctx := context.Background()
	tx, err := e.app.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	err = e.app.Pages().InsertImportedControl(ctx, tx, uuid.MustParse(space), rec, func(id uuid.UUID) uuid.UUID { return id },
		pages.People{Importer: uuid.MustParse(owner.id)}, uuid.New())
	if err == nil || !strings.Contains(err.Error(), "cannot be under document control") {
		t.Fatalf("got %v", err)
	}
}

// A comment of a bundle is a text: one that is a board stays out.
func TestACommentOfABundleHoldsNoBoard(t *testing.T) {
	e, admin, owner, space := bundleSetup(t)
	raw, err := json.Marshal(boardText("x"))
	if err != nil {
		t.Fatal(err)
	}
	e.sql(`UPDATE comments SET body = $1`, raw)
	status, got := admin.post("/api/v1/admin/bundles?filename=b.zip", bundleOf(t, owner, space))
	if status != http.StatusAccepted {
		t.Fatalf("%d %v", status, got)
	}
	e.runJobs()
	id := got["id"].(string)
	admin.ok("PUT", "/api/v1/imports/"+id+"/mapping", map[string]any{"space_key": "COPY"})
	if done := admin.carryOut(id); done["state"] != "done" {
		t.Fatalf("%+v", done)
	}
	var comments int
	if err := e.app.Pool().QueryRow(context.Background(), `SELECT count(*) FROM comments c JOIN spaces s ON s.id = c.space_id
		WHERE s.key = 'COPY'`).Scan(&comments); err != nil {
		t.Fatal(err)
	}
	if comments != 0 {
		t.Errorf("%d comments came in", comments)
	}
}

// A whiteboard has no text, so it has nothing to propose on and takes no share of proposals.
func TestAWhiteboardHoldsNoSharedProposals(t *testing.T) {
	e := newEnvWith(t, withDrawingService)
	owner, _, _, space := e.team("ENG")
	id := owner.ok("POST", "/api/v1/pages", whiteboardBody(space))["id"].(string)
	admin(e).want(http.StatusNoContent, "PUT", "/api/v1/admin/experimental", map[string]any{"on": []string{"suggest_mode", "whiteboards"}})

	share := sharing(1, 0, docOf(paraOf(textOf("x"))))
	owner.want(http.StatusConflict, "POST", "/api/v1/pages/"+id+"/publish", share)
	share["level"] = 2
	owner.want(http.StatusConflict, "PUT", "/api/v1/pages/"+id+"/draft", share)
	if list := owner.want(http.StatusOK, "GET", proposalsPath(id), nil); strings.Contains(list, proposalID(1)) {
		t.Errorf("a whiteboard lists a proposal: %s", list)
	}
	if shared := owner.ok("GET", sharedPath(id), nil); shared["document"] != nil {
		t.Errorf("a whiteboard gives a shared text: %v", shared)
	}
	owner.want(http.StatusOK, "GET", "/api/v1/whiteboards/"+id, nil)
}
