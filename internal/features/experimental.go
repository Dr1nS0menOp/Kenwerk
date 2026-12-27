// SPDX-License-Identifier: Apache-2.0

package features

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/settings"
)

// The parts that are experimental for 1.0 (ADR-043, spec 069). Each is off on a new
// installation until an administrator turns it on. Public sites and analytics are
// experimental too, but keep the switches they already had, which start off.
const (
	ExperimentalAutomation     = "automation"
	ExperimentalDatabases      = "databases"
	ExperimentalBundles        = "bundles"
	ExperimentalConsoleRestore = "console_restore"
	// ExperimentalPublishing is draft and published spaces (spec 073, PUB-1415).
	ExperimentalPublishing      = "publishing"
	ExperimentalGuidedTemplates = "guided_templates"
	// ExperimentalSecurityOverview is the security overview of the administration (spec 088).
	ExperimentalSecurityOverview = "security_overview"
	// ExperimentalHeaderFooter is the installation's header and footer (spec 089).
	ExperimentalHeaderFooter = "header_footer"
	// ExperimentalRuleCards shows rules as a chain of cards (spec 091). It does something only
	// while automation is on too.
	ExperimentalRuleCards = "rule_cards"
	// ExperimentalSuggestMode is suggest mode: proposals in the working text (spec 105).
	ExperimentalSuggestMode = "suggest_mode"
	// ExperimentalVirusScanner holds every new file in quarantine until a virus scanner passed it
	// (spec 111).
	ExperimentalVirusScanner = "virus_scanner"
	// ExperimentalNextcloud is the connection to an existing Nextcloud and the accounts people link
	// to it (spec 127, wave NC1).
	ExperimentalNextcloud = "nextcloud"
	// ExperimentalWhiteboards is the whiteboard as a kind of item (spec 128).
	ExperimentalWhiteboards = "whiteboards"
	// ExperimentalOfficeDocuments is the office document as a kind of item (spec 126). It is not in
	// ExperimentalParts, so nobody can turn it on, until wave OF4 gives it screens and counts work in
	// an office editor as activity of the person (D41, D58).
	ExperimentalOfficeDocuments = "office_documents"
	// ExperimentalAI is the AI model an administrator connects, and Write with it (spec 127, wave CR4).
	ExperimentalAI = "ai"
)

// ExperimentalParts lists every part that the experimental switch covers.
var ExperimentalParts = []string{ExperimentalAutomation, ExperimentalDatabases, ExperimentalBundles, ExperimentalConsoleRestore,
	ExperimentalPublishing, ExperimentalGuidedTemplates, ExperimentalSecurityOverview, ExperimentalHeaderFooter,
	ExperimentalRuleCards, ExperimentalSuggestMode, ExperimentalVirusScanner, ExperimentalNextcloud,
	ExperimentalWhiteboards, ExperimentalAI}

// partsHeldForOlderReleases are parts that a previous release, still running beside this
// one during an upgrade, would damage: it drops what it does not know of a guided template
// on save (spec 074, TPL-1103), and its gate refuses a shared draft that holds a proposal, which
// closes every connection to it (spec 105, section 4.8), and it serves a file that waits for the
// virus scanner, because it does not know the quarantine (spec 111, D11). They cannot be turned on
// while such a release runs. It also lists and opens a whiteboard as if it were a page,
// and an office document as well.
var partsHeldForOlderReleases = []string{ExperimentalWhiteboards, ExperimentalOfficeDocuments,
	ExperimentalGuidedTemplates, ExperimentalSuggestMode, ExperimentalVirusScanner}

// CodeOlderReleaseRunning is the code of a refusal that ends by itself, once every node runs this
// release.
const CodeOlderReleaseRunning = "older_release_running"

// experimentalKey holds the parts an administrator turned on. Migration 0054 writes it
// on upgrade from what the installation already used; without it, every part is off.
const experimentalKey = "experimental"

// Experimental is what an administrator turned on.
type Experimental struct {
	On []string `json:"on"`
	// OnSince says when each part that is on was last turned on, so a part can do once what
	// turning it on again asks, such as the check of draft and published spaces (spec 073,
	// PUB-1305). A value written before it existed has none, which counts as long ago.
	OnSince map[string]time.Time `json:"on_since,omitempty"`
}

// ExperimentalIn reads which experimental parts are on, through q, for a reader that has no
// service, such as the health facts.
func ExperimentalIn(ctx context.Context, q db.Querier) (Experimental, error) {
	v := Experimental{On: []string{}}
	err := settings.Load(ctx, q, experimentalKey, &v)
	return v, err
}

// ExperimentalKey is the key of settings under which the parts that are on are stored, for a
// reader that reads it together with other values in one statement.
const ExperimentalKey = experimentalKey

// PartOnIn reports whether part is on in raw, the stored value of ExperimentalKey; nothing stored
// means every part is off.
func PartOnIn(raw []byte, part string) (bool, error) {
	on, err := PartsOnIn(raw)
	return slices.Contains(on, part), err
}

// PartsOnIn lists the parts that are on in raw, the stored value of ExperimentalKey.
func PartsOnIn(raw []byte) ([]string, error) {
	if raw == nil {
		return []string{}, nil
	}
	stored := Experimental{On: []string{}}
	if err := json.Unmarshal(raw, &stored); err != nil {
		return nil, err
	}
	return stored.On, nil
}

// PartOff is the answer for a part that is off, for a module that read the switch itself.
func PartOff() error { return experimentalOff() }

// experimentalOff answers a route of a part that is off. It is a 404, because for this
// installation the part does not exist, with a code and a message that say why.
func experimentalOff() *apperr.Error {
	return &apperr.Error{Kind: apperr.KindNotFound, Code: "experimental_off",
		Message: "This experimental part is off on this installation. An administrator can turn it on in the console."}
}

// WhenExperimentalChanges gives what runs after this node stored the experimental parts, such as
// dropping a copy of them. The wiring sets it once, before serving.
func (s *Service) WhenExperimentalChanges(dropCopies func()) {
	s.experimentalChanged = dropCopies
}

// Experimental reads which experimental parts are on.
func (s *Service) Experimental(ctx context.Context) (Experimental, error) {
	return s.experimentalIn(ctx, s.pool)
}

func (s *Service) experimentalIn(ctx context.Context, q db.Querier) (Experimental, error) {
	v := Experimental{On: []string{}}
	err := s.settings.ReadIn(ctx, q, experimentalKey, &v)
	return v, err
}

// SetExperimental stores which experimental parts are on. The route requires administrator.
func (s *Service) SetExperimental(ctx context.Context, c identity.Caller, v Experimental) error {
	on := []string{}
	for _, part := range v.On {
		if !slices.Contains(ExperimentalParts, part) {
			return apperr.Invalid("That is not an experimental part.")
		}
		if !slices.Contains(on, part) {
			on = append(on, part)
		}
	}
	if err := s.refuseWhileOlderReleaseRuns(ctx, on); err != nil {
		return err
	}
	before, err := s.Experimental(ctx)
	if err != nil {
		return err
	}
	// Only parts that are on keep a moment, so a part turned off and on again gets a new one.
	since := map[string]time.Time{}
	for _, part := range on {
		at, kept := before.OnSince[part]
		if !kept {
			at = time.Now().UTC()
		}
		since[part] = at
	}
	return s.tellExperimentalChanged(s.settings.Write(ctx, c, experimentalKey, Experimental{On: on, OnSince: since},
		settings.SafeFields{"on", "on_since"}))
}

// tellExperimentalChanged runs what WhenExperimentalChanges gave after a write that held, and
// passes the write's error on.
func (s *Service) tellExperimentalChanged(err error) error {
	if err == nil && s.experimentalChanged != nil {
		s.experimentalChanged()
	}
	return err
}

// refuseWhileOlderReleaseRuns refuses to turn on a part held for older releases while a
// node of one is alive. A part that is on already stays on.
func (s *Service) refuseWhileOlderReleaseRuns(ctx context.Context, on []string) error {
	if s.olderReleaseRuns == nil {
		return nil
	}
	before, err := s.Experimental(ctx)
	if err != nil {
		return err
	}
	for _, part := range on {
		if !slices.Contains(partsHeldForOlderReleases, part) || slices.Contains(before.On, part) {
			continue
		}
		older, err := s.olderReleaseRuns(ctx, s.pool)
		if err != nil {
			return err
		}
		if older {
			return apperr.Conflict(CodeOlderReleaseRunning, "A node of this installation still runs the previous release. "+
				"Turn this part on once every node runs this release; a node that stopped counts after a minute.")
		}
	}
	return nil
}

// RefuseWhileOlderReleaseRuns refuses a change that a node of an older release would misread,
// while one is alive, for a part held for older releases (spec 074, TPL-1103). A part that is
// not held needs no wait.
func (s *Service) RefuseWhileOlderReleaseRuns(ctx context.Context, part string) error {
	if !slices.Contains(partsHeldForOlderReleases, part) {
		return nil
	}
	return s.RefuseFormatWhileOlderReleaseRuns(ctx)
}

// RefuseFormatWhileOlderReleaseRuns refuses to store something in a format that a node of an
// older release would misread, while one is alive, whichever parts are on: such as a rule with a
// For each step, whose inner steps that release would drop when it saves the rule (spec 121,
// D33). A node that stopped counts after a minute.
func (s *Service) RefuseFormatWhileOlderReleaseRuns(ctx context.Context) error {
	return s.RefuseFormatWhileOlderReleaseRunsIn(ctx, s.pool)
}

// RefuseFormatWhileOlderReleaseRunsIn is RefuseFormatWhileOlderReleaseRuns through q. Code that
// holds a transaction reads through it, so it never waits for a second connection (spec 050).
func (s *Service) RefuseFormatWhileOlderReleaseRunsIn(ctx context.Context, q db.Querier) error {
	if s.olderReleaseRuns == nil {
		return nil
	}
	older, err := s.olderReleaseRuns(ctx, q)
	if err != nil {
		return err
	}
	if older {
		return apperr.Conflict(CodeOlderReleaseRunning, "A node of this installation still runs the previous release. "+
			"Try again once every node runs this release; a node that stopped counts after a minute.")
	}
	return nil
}

// HoldWhileOlderReleaseRuns gives the check that tells whether a node of an older release
// is still alive. The wiring sets it, because the nodes are the installation's own table.
func (s *Service) HoldWhileOlderReleaseRuns(check func(ctx context.Context, q db.Querier) (bool, error)) {
	s.olderReleaseRuns = check
}

// ExperimentalOn reports whether an experimental part is on, reading through q.
func (s *Service) ExperimentalOn(ctx context.Context, q db.Querier, part string) (bool, error) {
	v, err := s.experimentalIn(ctx, q)
	if err != nil {
		return false, err
	}
	return slices.Contains(v.On, part), nil
}

// RequireExperimental refuses with a 404 that says why when part is off.
func (s *Service) RequireExperimental(ctx context.Context, q db.Querier, part string) error {
	on, err := s.ExperimentalOn(ctx, q, part)
	if err != nil {
		return err
	}
	if !on {
		return experimentalOff()
	}
	return nil
}
