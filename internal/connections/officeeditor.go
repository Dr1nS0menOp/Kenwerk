// SPDX-License-Identifier: Apache-2.0

package connections

import (
	"context"
	"net/url"
	"strings"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/config"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// PartOfficeEditor is the program people edit office documents with in the browser (spec 126).
// PartOffice is another service: it makes the previews of office files.
const PartOfficeEditor = "office_editor"

// EngineCollabora is Collabora Online, the only engine so far.
const EngineCollabora = "collabora"

// Where the engine runs.
const (
	// PlacementCompose is the service office-editor of Kenwerk's own Compose project.
	PlacementCompose = "compose"
	// PlacementServer is a server the administrator runs, at an address they type.
	PlacementServer = "server"
)

// composeEditorURL is the engine in Compose. It is fixed here and never typed, so it is no way to
// make the server call another address (spec 126, D5).
const composeEditorURL = "http://office-editor:9980"

// OfficeEditor is the office editor, as stored and as the administration shows it. Without an
// engine it is off and every other field is empty.
type OfficeEditor struct {
	Engine    string `json:"engine"`
	Placement string `json:"placement"`
	// URL is where Kenwerk reaches the engine. For Compose it is not stored.
	URL string `json:"url"`
	// PublicURL is the origin the browser reaches the engine at, through Kenwerk: a host name of
	// its own (spec 126, D22).
	PublicURL string `json:"public_url"`
}

// OfficeEditorView is the office editor in force.
type OfficeEditorView struct {
	OfficeEditor
	Origin
	// Problem says why the stored editor is not used; empty when it is.
	Problem string `json:"problem"`
}

// OfficeEditorChange is what a system administrator saves for the office editor.
type OfficeEditorChange struct {
	Engine    string `json:"engine"`
	Placement string `json:"placement"`
	URL       string `json:"url"`
	PublicURL string `json:"public_url"`
}

// withAddress is the editor with the address of the engine, also where that is not stored.
func (e OfficeEditor) withAddress() OfficeEditor {
	if e.Placement == PlacementCompose {
		e.URL = composeEditorURL
	}
	return e
}

func editorOfEnvironment(env config.Config) OfficeEditor {
	e := OfficeEditor{Engine: EngineCollabora, Placement: PlacementServer, URL: env.OfficeEditorURL, PublicURL: env.OfficeEditorOrigin()}
	if e.URL == composeEditorURL {
		e.Placement = PlacementCompose
	}
	return e
}

func (s *Service) officeEditorView(r row) OfficeEditorView {
	if s.locked(PartOfficeEditor) != nil {
		return OfficeEditorView{OfficeEditor: editorOfEnvironment(s.o.Environment), Origin: s.origin(PartOfficeEditor, true)}
	}
	_, err := s.storedOfficeEditor(r)
	return OfficeEditorView{OfficeEditor: r.officeEditor.withAddress(), Origin: s.origin(PartOfficeEditor, r.officeEditor.Engine != ""),
		Problem: problemOf(err)}
}

func (s *Service) mergeOfficeEditor(v *Values, r row) {
	if s.locked(PartOfficeEditor) != nil {
		v.OfficeEditor = editorOfEnvironment(s.o.Environment)
		return
	}
	editor, err := s.storedOfficeEditor(r)
	if err != nil {
		s.warnNotUsed(PartOfficeEditor)
		return
	}
	v.OfficeEditor = editor
	v.OfficeEditorTyped = editor.Placement == PlacementServer
}

// storedOfficeEditor is the editor of the row, with the address people use checked again: that rule
// depends on PUBLIC_URL, which can have changed since the editor was saved. The address of the
// engine is held to the rules of outgoing calls each time the server connects.
func (s *Service) storedOfficeEditor(r row) (OfficeEditor, error) {
	editor := r.officeEditor.withAddress()
	if editor.Engine == "" {
		return OfficeEditor{}, nil
	}
	public, err := s.checkEditorPublicURL(editor.PublicURL)
	if err != nil {
		return OfficeEditor{}, err
	}
	editor.PublicURL = public
	return editor, nil
}

// checkOfficeEditor refuses an editor that breaks a rule and returns it cleaned. Without any field
// the part is off; other fields without an engine are a mistake, not a wish to turn it off.
func (s *Service) checkOfficeEditor(ch OfficeEditorChange) (OfficeEditor, error) {
	if ch == (OfficeEditorChange{}) {
		return OfficeEditor{}, nil
	}
	if ch.Engine == "" {
		return OfficeEditor{}, apperr.Invalid("Name the engine of the office editor, or leave every field empty to turn it off.")
	}
	if ch.Engine != EngineCollabora {
		return OfficeEditor{}, apperr.Invalid("The office editor is collabora.")
	}
	public, err := s.checkEditorPublicURL(ch.PublicURL)
	if err != nil {
		return OfficeEditor{}, err
	}
	address, err := s.checkEngineAddress(ch.Placement, strings.TrimSpace(ch.URL))
	if err != nil {
		return OfficeEditor{}, err
	}
	return OfficeEditor{Engine: ch.Engine, Placement: ch.Placement, URL: address, PublicURL: public}, nil
}

// checkEditorPublicURL checks the address people use for the editor, and returns it cleaned.
func (s *Service) checkEditorPublicURL(raw string) (string, error) {
	public, err := config.ParseOfficeEditorAddress(strings.TrimSpace(raw), s.o.PublicURL)
	if err != nil {
		return "", apperr.Invalid("The address people use for the editor " + err.Error() + ".")
	}
	return public.String(), nil
}

// checkEngineAddress checks where the engine runs, and returns the address to store. For Compose
// the administration shows its fixed address, so that one may come back.
func (s *Service) checkEngineAddress(placement, address string) (string, error) {
	switch placement {
	case PlacementCompose:
		if address != "" && address != composeEditorURL {
			return "", apperr.Invalid("The office editor in this Compose project has a fixed address: leave it empty.")
		}
		return "", nil
	case PlacementServer:
		clean, err := s.checkHelper(address)
		if err != nil {
			return "", err
		}
		u, err := url.Parse(clean)
		if err != nil || u.Host == "" || u.Path != "" {
			return "", apperr.Invalid("The address of the office editor looks like https://engine.example.com, without a path.")
		}
		return u.Scheme + "://" + config.WithoutUsualPort(u.Scheme, u.Host), nil
	}
	return "", apperr.Invalid("The office editor runs in compose or on a server.")
}

// SetOfficeEditor stores the office editor. An empty engine turns it off.
func (s *Service) SetOfficeEditor(ctx context.Context, c identity.Caller, ch OfficeEditorChange) (View, error) {
	clean, err := s.checkOfficeEditor(ch)
	if err != nil {
		return View{}, err
	}
	return s.change(ctx, c, PartOfficeEditor, func(r *row) error {
		r.officeEditor = clean
		return nil
	})
}
