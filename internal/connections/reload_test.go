// SPDX-License-Identifier: Apache-2.0

package connections

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

// A stored address was good when it was saved. PUBLIC_URL can have changed since, after a move or a
// restore, so the address is checked again each time it is put in force.

func TestAStoredAddressThatNoLongerMeetsTheRulesIsNotUsed(t *testing.T) {
	const own = "https://wiki.example.com"
	for part, r := range map[string]row{
		PartDrawing: {drawing: Address{URL: own}},
		PartOfficeEditor: {officeEditor: OfficeEditor{Engine: EngineCollabora, Placement: PlacementServer,
			URL: "https://engine.example.com", PublicURL: own}},
	} {
		var logged bytes.Buffer
		s := checker(false)
		s.o.Log = slog.New(slog.NewTextHandler(&logged, nil))
		if got := s.merge(r, opened{}); got != (Values{}) {
			t.Errorf("%s: in force: %+v", part, got)
		}
		if line := logged.String(); !strings.Contains(line, "part="+part) || strings.Contains(line, "wiki.example.com") {
			t.Errorf("%s: want a line with the part and not the address, got %q", part, line)
		}
	}
}

func TestTheAdministrationShowsWhyAStoredAddressIsNotUsed(t *testing.T) {
	s := checker(false)
	editor := OfficeEditor{Engine: EngineCollabora, Placement: PlacementCompose, PublicURL: "https://wiki.example.com:8443"}
	refused := row{drawing: Address{URL: "https://wiki.example.com"}, officeEditor: editor}
	if got := s.drawingView(refused); got.URL != "https://wiki.example.com" || !strings.Contains(got.Problem, "another origin than PUBLIC_URL") {
		t.Errorf("the drawing service: %+v", got)
	}
	if got := s.officeEditorView(refused); got.Engine == "" || !strings.Contains(got.Problem, "another host name than PUBLIC_URL") {
		t.Errorf("the office editor: %+v", got)
	}
	editor.PublicURL = "https://office.example.com"
	for name, r := range map[string]row{"off": {}, "good": {drawing: Address{URL: "https://draw.example.com"}, officeEditor: editor}} {
		if drawing, office := s.drawingView(r).Problem, s.officeEditorView(r).Problem; drawing != "" || office != "" {
			t.Errorf("%s: want no problem, got %q and %q", name, drawing, office)
		}
	}
}
