// SPDX-License-Identifier: Apache-2.0

package app_test

import "testing"

// Document control, wave DC6 of spec 116: editing together on a controlled page (DOC-332).
// The live document is the working version, so nobody who reads only the approved version
// may receive it.

// controlledCollabPage puts the page of the team under a workflow whose review state asks the
// reader, approves it once, and sends a change for review: the reader is now asked to review.
func controlledCollabPage(t *testing.T, c collabTeam) {
	t.Helper()
	flow := c.editor.ok("POST", "/api/v1/spaces/"+c.space+"/workflows", map[string]any{"name": "Review",
		"definition": reviewedDef(review("any", 0, entry("user", c.reader.id)))})["id"].(string)
	c.editor.ok("PUT", "/api/v1/pages/"+c.page+"/workflow", map[string]any{"workflow_id": flow})
	head := func() int {
		return int(c.editor.ok("GET", "/api/v1/pages/"+c.page, nil)["control"].(map[string]any)["head_version"].(float64))
	}
	c.editor.ok("POST", "/api/v1/pages/"+c.page+"/transitions", map[string]any{"transition": "submit", "version": head()})
	c.reader.ok("POST", "/api/v1/pages/"+c.page+"/review/answer", map[string]any{"answer": "approve", "comment": "fine", "version": head()})
	c.editor.ok("POST", "/api/v1/pages/"+c.page+"/publish", map[string]any{"title": "Shared", "document": para("working words"), "base_version": head()})
	c.editor.ok("POST", "/api/v1/pages/"+c.page+"/transitions", map[string]any{"transition": "submit", "version": head()})
}

// TestAReaderNeverReceivesTheLiveDocumentOfAControlledPage is DOC-332: a reader, and a
// reviewer who may not edit, are told not to join and their socket is never passed on; the
// author edits the working version together as before.
func TestAReaderNeverReceivesTheLiveDocumentOfAControlledPage(t *testing.T) {
	c := newCollabTeam(t)
	controlledCollabPage(t, c)
	if band := c.reader.ok("GET", "/api/v1/pages/"+c.page, nil)["control"].(map[string]any); band["reviewing"] != true {
		t.Fatalf("the reader is not asked to review: %v", band)
	}
	if got := c.reader.ok("GET", "/api/v1/pages/"+c.page+"/collab?level=2", nil); got["enabled"] != false {
		t.Fatalf("a reviewer who may not edit is told to join: %v", got)
	}
	if status, reached := c.connect(c.reader.c, c.page); status != 404 || reached != nil {
		t.Fatalf("a reviewer's socket got %d, passed on: %v", status, reached != nil)
	}
	if got := c.authorize(c.editor); got["allowed"] != true {
		t.Fatalf("the author was refused: %v", got)
	}
}

// TestPuttingAPageUnderControlMakesTheServiceCheckAgain is the edge of DOC-332: whoever is
// connected when a page comes under control is checked again at once.
func TestPuttingAPageUnderControlMakesTheServiceCheckAgain(t *testing.T) {
	c := newCollabTeam(t)
	flow := c.editor.ok("POST", "/api/v1/spaces/"+c.space+"/workflows", map[string]any{"name": "Review", "definition": reviewFlow()})["id"].(string)
	c.e.settle()
	before := c.checked.Load()
	c.editor.ok("PUT", "/api/v1/pages/"+c.page+"/workflow", map[string]any{"workflow_id": flow})
	c.e.settle()
	afterPage := c.checked.Load()
	if afterPage <= before {
		t.Fatal("a page workflow did not make the service check again")
	}
	c.editor.ok("PUT", "/api/v1/pages/"+c.page+"/workflow", map[string]any{"workflow_id": nil})
	c.e.settle()
	afterRemoval := c.checked.Load()
	c.editor.ok("PUT", "/api/v1/spaces/"+c.space+"/workflow", map[string]any{"workflow_id": flow, "kinds": []string{"page"}})
	c.e.settle()
	if afterPage <= before || c.checked.Load() <= afterRemoval {
		t.Fatal("a space workflow did not make the service check again")
	}
}
