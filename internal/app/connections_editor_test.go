// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/config"
	"github.com/kenwerk/kenwerk/internal/connections"
)

// The office editor as a part of the connections (spec 126, wave OF3). Who may change it, the
// fresh login, the second factor and the audit are tested for every part in connections_test.go.

const composeEngine = "http://office-editor:9980"

// editorChange is a change of the office editor to Collabora, in Compose or on a server.
func editorChange(placement, address, public, code string) map[string]any {
	return map[string]any{"engine": connections.EngineCollabora, "placement": placement, "url": address, "public_url": public, "code": code}
}

func TestAnInvalidOfficeEditorIsRefusedAndNotStored(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	_, recovery := root.enrolTOTP()
	assertRefusedAsInvalid(t, root, recovery, []refusedChange{
		{editorRoute, editorChange(connections.PlacementServer, "https://10.0.0.5", "https://edit.example.com", "")},
		{editorRoute, editorChange(connections.PlacementCompose, "https://engine.example.com", "https://edit.example.com", "")},
		{editorRoute, editorChange(connections.PlacementCompose, "", "https://localhost:9999", "")},
	})
	assertNoConnectionStored(t, e, root)
}

func TestTheOfficeEditorIsUsedByEveryNodeWithoutARestart(t *testing.T) {
	e, cfg := privateEnv(t)
	other := otherNode(t, cfg)
	root := admin(e)
	_, recovery := root.enrolTOTP()
	root.ok("PUT", editorRoute, editorChange(connections.PlacementCompose, "", "https://edit.example.com", recovery[0]))
	want := connections.OfficeEditor{Engine: connections.EngineCollabora, Placement: connections.PlacementCompose,
		URL: composeEngine, PublicURL: "https://edit.example.com"}
	if got := e.app.Connections().InForce(); got.OfficeEditor != want || got.OfficeEditorTyped {
		t.Fatalf("on the node that saved: %+v", got)
	}
	reread(t, other)
	if got := other.Connections().InForce().OfficeEditor; got != want {
		t.Fatalf("on the other node after it read again: %+v", got)
	}
	shown := partOf(t, root, connections.PartOfficeEditor)
	if shown["source"] != connections.SourceDatabase || shown["url"] != composeEngine || shown["public_url"] != "https://edit.example.com" {
		t.Fatalf("the administration shows %v", shown)
	}
	assertConnectionChange(t, e, "public_url", "map[after:https://edit.example.com before:]")

	root.ok("PUT", editorRoute, editorChange(connections.PlacementServer, "https://engine.example.com", "https://edit.example.com", recovery[1]))
	if got := e.app.Connections().InForce(); got.OfficeEditor.URL != "https://engine.example.com" || !got.OfficeEditorTyped {
		t.Fatalf("an address that was typed: %+v", got)
	}
	root.ok("PUT", editorRoute, map[string]any{"engine": "", "code": recovery[2]})
	if got := e.app.Connections().InForce(); got != (connections.Values{}) {
		t.Fatalf("after it was turned off: %+v", got)
	}
}

// The previous release saves the parts it knows by their names, in the same row.
func TestAnotherPartSavedLeavesTheOfficeEditorAsItIs(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	_, recovery := root.enrolTOTP()
	root.ok("PUT", editorRoute, editorChange(connections.PlacementCompose, "", "https://edit.example.com", recovery[0]))
	root.ok("PUT", drawingRoute, addressChange("https://draw.example.com", recovery[1]))
	e.sql("UPDATE connections SET drawing_url = '', updated_at = now() WHERE id")
	reread(t, e.app)
	if got := e.app.Connections().InForce(); got.OfficeEditor.PublicURL != "https://edit.example.com" || got.DrawingOrigin != "" {
		t.Fatalf("in force: %+v", got)
	}
}

// After a move or a restore the row can hold an address that no longer goes with PUBLIC_URL.
func TestAStoredAddressIsCheckedAgainWhenItIsPutInForce(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	_, recovery := root.enrolTOTP()
	root.ok("PUT", editorRoute, editorChange(connections.PlacementCompose, "", "https://edit.example.com", recovery[0]))
	root.ok("PUT", drawingRoute, addressChange("https://draw.example.com", recovery[1]))
	e.sql(`UPDATE connections SET drawing_url = 'https://draw.example.com/path', office_editor_public_url = 'https://localhost:9999',
		pdf_url = 'https://pdf.example.com', updated_at = now() WHERE id`)
	reread(t, e.app)
	if got := e.app.Connections().InForce(); got != (connections.Values{PDFURL: "https://pdf.example.com", PDFStored: true}) {
		t.Fatalf("want only the PDF helper in force, got %+v", got)
	}
	page, _ := e.do(e.client(), http.MethodGet, "/", "")
	if policy := page.Header.Get("Content-Security-Policy"); policy == "" || strings.Contains(policy, "draw.example.com") {
		t.Fatalf("the policy of the page: %q", policy)
	}
	for _, part := range []string{connections.PartDrawing, connections.PartOfficeEditor} {
		if shown := partOf(t, root, part); shown["problem"] == "" || shown["source"] != connections.SourceDatabase {
			t.Errorf("the administration shows for %s: %v", part, shown)
		}
	}
	root.ok("PUT", drawingRoute, addressChange("https://draw.example.com", recovery[2]))
	if got := e.app.Connections().InForce().DrawingOrigin; got != "https://draw.example.com" {
		t.Fatalf("after a right address was saved: %q", got)
	}
}

func TestANodeAtTheAddressOfTheOfficeEditorHasNoEditor(t *testing.T) {
	e, cfg := privateEnv(t)
	root := admin(e)
	_, recovery := root.enrolTOTP()
	root.ok("PUT", editorRoute, editorChange(connections.PlacementCompose, "", "https://edit.example.com", recovery[0]))
	cfg.PublicURL = &url.URL{Scheme: "https", Host: "edit.example.com"}
	if got := otherNode(t, cfg).Connections().InForce().OfficeEditor; got != (connections.OfficeEditor{}) {
		t.Fatalf("in force: %+v", got)
	}
}

func TestTheEnvironmentLocksTheOfficeEditor(t *testing.T) {
	e := newEnvWith(t, func(c *config.Config) {
		c.OfficeEditorURL = composeEngine
		c.OfficeEditorPublicURL = &url.URL{Scheme: "https", Host: "edit.example.com"}
	})
	root := admin(e)
	_, recovery := root.enrolTOTP()
	shown := partOf(t, root, connections.PartOfficeEditor)
	lock, _ := shown["locked"].(map[string]any)
	if lock["setting"] != "KENWERK_OFFICE_EDITOR_URL" || shown["placement"] != connections.PlacementCompose || shown["public_url"] != "https://edit.example.com" {
		t.Fatalf("the office editor of the environment: %v", shown)
	}
	mailRefusal(t, root, http.StatusConflict, "PUT", editorRoute,
		editorChange(connections.PlacementCompose, "", "https://other.example.com", recovery[0]), "connection_locked")
	if got := e.app.Connections().InForce(); got.OfficeEditor.PublicURL != "https://edit.example.com" || got.OfficeEditorTyped {
		t.Fatalf("a locked change was stored: %+v", got)
	}
}
