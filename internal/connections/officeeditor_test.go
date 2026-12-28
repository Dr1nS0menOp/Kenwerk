// SPDX-License-Identifier: Apache-2.0

package connections

import (
	"net/url"
	"testing"

	"github.com/kenwerk/kenwerk/internal/outward"
)

// The office editor (spec 126): refusals first, then what passes.

func editorOnServer(address, public string) OfficeEditorChange {
	return OfficeEditorChange{Engine: EngineCollabora, Placement: PlacementServer, URL: address, PublicURL: public}
}

func editorInCompose(public string) OfficeEditorChange {
	return OfficeEditorChange{Engine: EngineCollabora, Placement: PlacementCompose, PublicURL: public}
}

func TestAnInvalidOfficeEditorIsRefused(t *testing.T) {
	const public = "https://office.example.com"
	unknownEngine := editorInCompose(public)
	unknownEngine.Engine = "euro-office"
	unknownPlacement := editorInCompose(public)
	unknownPlacement.Placement = "cloud"
	typedInCompose := editorInCompose(public)
	typedInCompose.URL = "https://engine.example.com"
	for name, ch := range map[string]OfficeEditorChange{
		"an engine Kenwerk does not know":     unknownEngine,
		"a placement Kenwerk does not know":   unknownPlacement,
		"an address for the one of Compose":   typedInCompose,
		"a server without an address":         editorOnServer("", public),
		"a server with a path":                editorOnServer("https://engine.example.com/office", public),
		"a server over plain http":            editorOnServer("http://engine.example.com", public),
		"a server on this machine":            editorOnServer("https://127.0.0.1:9980", public),
		"a server on a private network":       editorOnServer("https://10.0.0.5", public),
		"no address for people":               editorInCompose(""),
		"Kenwerk's own address for people":    editorInCompose("https://wiki.example.com"),
		"Kenwerk's own name on another port":  editorInCompose("https://WIKI.example.com:8443"),
		"Kenwerk's own name with a last dot":  editorInCompose("https://wiki.example.com."),
		"plain http beside a site with https": editorInCompose("http://office.example.com"),
		"a path in the address for people":    editorInCompose("https://office.example.com/edit"),
		"a password in the address":           editorInCompose("https://user:pw@office.example.com"),
		"what is no host name":                editorInCompose("https://office!.example.com"),
		"an address without an engine":        {Placement: PlacementServer, URL: "https://engine.example.com", PublicURL: public},
		"a placement without an engine":       {Placement: PlacementCompose},
	} {
		if got, err := checker(false).checkOfficeEditor(ch); err == nil {
			t.Errorf("%s was accepted: %+v", name, got)
		}
	}
}

func TestAValidOfficeEditorIsCleaned(t *testing.T) {
	for name, c := range map[string]struct {
		change OfficeEditorChange
		want   OfficeEditor
	}{
		"in Compose": {editorInCompose(" https://Office.example.com/ "),
			OfficeEditor{Engine: EngineCollabora, Placement: PlacementCompose, PublicURL: "https://office.example.com"}},
		"on a server": {editorOnServer("https://engine.example.com:9980/", "https://office.example.com:443"),
			OfficeEditor{Engine: EngineCollabora, Placement: PlacementServer, URL: "https://engine.example.com:9980", PublicURL: "https://office.example.com"}},
		"in Compose, as the administration shows it": {
			OfficeEditorChange{Engine: EngineCollabora, Placement: PlacementCompose, URL: composeEditorURL, PublicURL: "https://office.example.com"},
			OfficeEditor{Engine: EngineCollabora, Placement: PlacementCompose, PublicURL: "https://office.example.com"}},
		"on a server, written as in the environment": {editorOnServer("HTTPS://Engine.Example.com:443", "https://office.example.com"),
			OfficeEditor{Engine: EngineCollabora, Placement: PlacementServer, URL: "https://engine.example.com", PublicURL: "https://office.example.com"}},
		"off": {OfficeEditorChange{}, OfficeEditor{}},
	} {
		if got, err := checker(false).checkOfficeEditor(c.change); err != nil || got != c.want {
			t.Errorf("%s: %+v %v", name, got, err)
		}
	}
}

// Without https Kenwerk itself has no secure page around the frame, so the editor may do without too.
func TestASiteWithoutHTTPSMayHaveItsEditorWithout(t *testing.T) {
	public, _ := url.Parse("http://localhost:8080")
	s := &Service{o: Options{Outward: outward.Options{AllowPrivate: true}, PublicURL: public}}
	got, err := s.checkOfficeEditor(editorOnServer("http://10.0.0.5:9980", "http://office.localhost:8080"))
	if err != nil || got.PublicURL != "http://office.localhost:8080" || got.URL != "http://10.0.0.5:9980" {
		t.Fatalf("%+v %v", got, err)
	}
}
