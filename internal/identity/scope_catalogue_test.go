// SPDX-License-Identifier: Apache-2.0

package identity

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
)

// The scope catalogue of spec 129 (wave TK2). The lists below are written out from the spec, apart
// from the catalogue, so a change to the catalogue has to change them too.

// classicChildren is section 3 of spec 129: the granular scopes each classic scope holds.
var classicChildren = map[string][]string{
	"content:read": {"page:read", "comment:read", "attachment:read", "label:read", "task:read", "template:read",
		"workflow:read", "watch:read", "import:read", "installation:read", "insight:read", "space:read", "space-audit:read",
		"access:read", "site:read", "release:read", "automation:read", "trash:read"},
	"content:write": {"page:write", "comment:write", "attachment:write", "label:write", "task:write", "template:write",
		"workflow:write", "watch:write", "import:write", "access:write", "automation:write"},
	"content:delete": {"page:delete", "comment:delete", "attachment:delete"},
	"content:share":  {"page:share", "template:share", "access:share", "member:share", "site:share"},
	"content:export": {"page:export", "template:export", "space:export", "space-audit:export"},
	"spaces:manage": {"label:manage", "template:manage", "workflow:manage", "space:manage", "access:manage",
		"release:manage", "automation:manage", "trash:manage"},
	"people:read":   {"person:read"},
	"account:read":  {"profile:read", "notification:read", "preference:read"},
	"account:write": {"profile:write", "notification:write", "preference:write"},
	"admin:read": {"admin.overview:read", "admin.users:read", "admin.groups:read", "admin.permissions:read",
		"admin.settings:read", "admin.content:read", "admin.automation:read", "admin.tokens:read"},
	"admin:audit":  {"admin.audit:read"},
	"admin:system": {"admin.system:read"},
	"admin:write": {"admin.users:write", "admin.groups:write", "admin.permissions:write", "admin.settings:write",
		"admin.content:write", "admin.automation:write", "admin.tokens:write", "admin.system:write"},
}

func sortedNames(set ScopeSet) []string {
	names := set.Names()
	slices.Sort(names)
	return names
}

func sorted(names []string) []string {
	out := slices.Clone(names)
	slices.Sort(out)
	return out
}

func TestAnUnknownNameHoldsNothing(t *testing.T) {
	for _, stored := range [][]string{{"comment:writ"}, {"admin:foo"}, {"admin.users:delete"}, {""}, {"none"}, {"any"},
		{"Content:Read"}, {"content:read "}, {"page"}, {":read"}} {
		if held := GrantedScopes(stored); !held.IsEmpty() {
			t.Errorf("%q holds %v", stored, held.Names())
		}
	}
}

func TestAnUnknownNameIsNeverInASet(t *testing.T) {
	everything := GrantedScopes(allHeldScopes)
	if got := len(everything.Names()); got != 74 {
		t.Fatalf("every classic scope holds %d granular scopes, want 74", got)
	}
	for _, name := range []string{"", "none", "any", "page", "page:", ":read", "whiteboard:write", "admin.users:delete", "read", "write"} {
		if everything.Contains(name) {
			t.Errorf("a set of every scope contains %q", name)
		}
		if ScopeIs(name, ClassReads|ClassChanges|ClassExports|ClassAdministration) {
			t.Errorf("%q has a class", name)
		}
		if ClassicScopeOf(name) != "" {
			t.Errorf("%q lies inside %q", name, ClassicScopeOf(name))
		}
	}
}

func TestEveryClassicScopeHoldsExactlyItsChildren(t *testing.T) {
	if len(classicChildren) != len(allHeldScopes) {
		t.Fatalf("the test names %d classic scopes, the catalogue %d", len(classicChildren), len(allHeldScopes))
	}
	for classic, children := range classicChildren {
		if got := sortedNames(GrantedScopes([]string{classic})); !slices.Equal(got, sorted(children)) {
			t.Errorf("%s holds %v, want %v", classic, got, sorted(children))
		}
	}
}

func TestAGranularScopeHoldsOnlyItself(t *testing.T) {
	for _, children := range classicChildren {
		for _, name := range children {
			if got := GrantedScopes([]string{name}).Names(); !slices.Equal(got, []string{name}) {
				t.Errorf("%s holds %v", name, got)
			}
		}
	}
}

func TestEveryGranularScopeLiesInsideExactlyOneClassicScope(t *testing.T) {
	seen := map[string]string{}
	for classic, children := range classicChildren {
		for _, name := range children {
			if other, twice := seen[name]; twice {
				t.Errorf("%s lies inside %s and %s", name, other, classic)
			}
			seen[name] = classic
			if got := ClassicScopeOf(name); got != classic {
				t.Errorf("the parent of %s is %q, want %q", name, got, classic)
			}
		}
	}
	for _, s := range Catalogue() {
		if s.Style == StyleGranular && seen[s.Name] == "" {
			t.Errorf("%s lies inside no classic scope of the spec", s.Name)
		}
	}
	if len(seen) != 74 {
		t.Fatalf("%d granular scopes, want 74", len(seen))
	}
}

func TestTheCatalogueHas74GranularScopesOver33Resources(t *testing.T) {
	granular, classic := 0, 0
	for _, s := range Catalogue() {
		switch s.Style {
		case StyleGranular:
			granular++
		case StyleClassic:
			classic++
		default:
			t.Errorf("%s has style %q", s.Name, s.Style)
		}
	}
	if granular != 74 || classic != 13 || len(ScopeResources()) != 33 {
		t.Fatalf("%d granular, %d classic, %d resources; want 74, 13 and 33", granular, classic, len(ScopeResources()))
	}
}

// TestTheNameOfAScopeSaysItsStyle: a granular resource is never one of the five classic areas,
// and the resources of Administration all start with admin., so no classic name is a prefix of one
// (spec 129, D2).
func TestTheNameOfAScopeSaysItsStyle(t *testing.T) {
	for _, r := range ScopeResources() {
		if slices.Contains([]string{"content", "spaces", "people", "account", "admin"}, r.Name) {
			t.Errorf("resource %s is a classic area", r.Name)
		}
		if (r.Family == "administration") != strings.HasPrefix(r.Name, "admin.") {
			t.Errorf("resource %s of family %s", r.Name, r.Family)
		}
		for _, action := range r.Actions {
			if !slices.Contains([]string{ActionRead, ActionWrite, ActionDelete, ActionShare, ActionExport, ActionManage}, action) {
				t.Errorf("%s:%s has an action outside the six", r.Name, action)
			}
		}
	}
}

// classicClassesToday is how each place of spec 129, section 1.2, judged the classic scopes before
// wave TK2, written out as a table: reads, changes, exports, risky, outward, administration.
var classicClassesToday = map[string]ScopeClass{
	"content:read":   ClassReads,
	"content:write":  ClassChanges,
	"content:delete": ClassChanges | ClassRisky,
	"content:share":  ClassChanges | ClassRisky | ClassOutward,
	"content:export": ClassExports,
	"spaces:manage":  ClassChanges | ClassRisky,
	"people:read":    ClassReads,
	"account:read":   ClassReads,
	"account:write":  ClassChanges,
	"admin:read":     ClassReads | ClassAdministration,
	"admin:audit":    ClassReads | ClassAdministration,
	"admin:system":   ClassReads | ClassAdministration,
	"admin:write":    ClassChanges | ClassAdministration,
}

func classesOfName(name string) ScopeClass {
	var out ScopeClass
	for _, c := range []ScopeClass{ClassReads, ClassChanges, ClassExports, ClassRisky, ClassOutward, ClassAdministration} {
		if ScopeIs(name, c) {
			out |= c
		}
	}
	return out
}

func TestTheClassicScopesKeepTheClassesTheGuardsGaveThem(t *testing.T) {
	for name, want := range classicClassesToday {
		if got := classesOfName(name); got != want {
			t.Errorf("%s has classes %b, want %b", name, got, want)
		}
	}
}

func TestAGranularScopeHasTheClassesOfItsParent(t *testing.T) {
	for classic, children := range classicChildren {
		for _, name := range children {
			if got, want := classesOfName(name), classicClassesToday[classic]; got != want {
				t.Errorf("%s has classes %b, its parent %s %b", name, got, classic, want)
			}
		}
	}
}

func TestTheOlderWordsHoldWhatTheyHeld(t *testing.T) {
	for word, bundle := range legacyBundles {
		want := GrantedScopes(bundle)
		if got := GrantedScopes([]string{word}); got != want {
			t.Errorf("%s holds %v, want %v", word, got.Names(), want.Names())
		}
	}
	if n := len(GrantedScopes([]string{ScopeRead}).Names()); n != 22 {
		t.Errorf("read holds %d granular scopes, want 22", n)
	}
}

// TestAGranularTokenNeverGainsALaterScope: a release that adds a scope gives it to a classic
// token of its kind, never to a granular token (spec 129, D6).
func TestAGranularTokenNeverGainsALaterScope(t *testing.T) {
	later := buildCatalogue(append(slices.Clone(granularResources),
		scopeResource{name: "whiteboard", family: familyContent, label: "whiteboards", actions: []string{ActionRead, ActionWrite}}))
	if !later.expand([]string{ScopeContentWrite}).contains(later, "whiteboard:write") {
		t.Error("a classic token does not gain the later whiteboard:write")
	}
	if !later.expand([]string{ScopeRead}).contains(later, "whiteboard:read") {
		t.Error("a token of the older word read does not gain the later whiteboard:read")
	}
	granular := later.expand([]string{"page:read", "page:write", "comment:write"})
	if granular.contains(later, "whiteboard:write") || granular.contains(later, "whiteboard:read") {
		t.Error("a granular token gained a later scope")
	}
	if got := len(granular.namesIn(later)); got != 3 {
		t.Errorf("the granular token holds %d scopes, want 3", got)
	}
}

// TestACatalogueWithAChildlessClassicScopeDoesNotStart: a classic scope without granular scopes would
// be held by every set, the empty one too, so the catalogue refuses it.
func TestACatalogueWithAChildlessClassicScopeDoesNotStart(t *testing.T) {
	withoutAudit := slices.DeleteFunc(slices.Clone(granularResources), func(r scopeResource) bool { return r.name == "admin.audit" })
	defer func() {
		if recover() == nil {
			t.Error("a catalogue where admin:audit holds nothing started")
		}
	}()
	buildCatalogue(withoutAudit)
}

func TestHoldingAClassicScopeIsHoldingEachOfItsChildren(t *testing.T) {
	allButOne := GrantedScopes(classicChildren["content:share"][1:])
	if allButOne.Contains("content:share") {
		t.Error("a set missing page:share holds content:share")
	}
	if !GrantedScopes(classicChildren["content:share"]).Contains("content:share") {
		t.Error("a set of every child of content:share does not hold it")
	}
}

func TestOnlyTheOldWriteSetsOldWrite(t *testing.T) {
	for _, c := range []struct {
		stored []string
		scope  string
		want   bool
	}{
		{[]string{"read", "write"}, "page:share", true},
		{[]string{"read", "write"}, "trash:manage", true},
		{[]string{"read", "write"}, "page:write", false},
		{[]string{"write", "page:share"}, "page:share", false},
		{[]string{"write", "content:share"}, "access:share", false},
		{[]string{"write", "spaces:manage"}, "trash:manage", false},
		{[]string{"content:share"}, "page:share", false},
		{[]string{"page:share"}, "page:share", false},
	} {
		if got := heldThroughOldWrite(c.stored, c.scope); got != c.want {
			t.Errorf("%v reaching %s through the old write: %v, want %v", c.stored, c.scope, got, c.want)
		}
	}
}

func TestTheStyleOfATokenFollowsWhatItStores(t *testing.T) {
	for _, c := range []struct {
		stored []string
		want   string
	}{
		{[]string{"read", "write"}, StyleClassic},
		{[]string{"content:read"}, StyleClassic},
		{[]string{"comment:write", "page:read"}, StyleGranular},
		{[]string{"content:read", "comment:write"}, StyleMixed},
		{[]string{"read", "comment:write"}, StyleMixed},
		{[]string{"comment:write", "nonsense"}, StyleGranular},
	} {
		if got := ScopeStyleOf(c.stored); got != c.want {
			t.Errorf("%v: style %q, want %q", c.stored, got, c.want)
		}
	}
}

func invalid(err error) bool {
	var e *apperr.Error
	return errors.As(err, &e) && e.Kind == apperr.KindInvalid
}

func TestANewTokenRefusesAnUnknownOrUnchoosableScope(t *testing.T) {
	for why, in := range map[string]NewToken{
		"a name typed wrong":                       {Scopes: []string{"comment:writ"}},
		"a granular scope of the audit log":        {Scopes: []string{"admin.audit:read"}},
		"the classic scope of the audit log":       {Scopes: []string{"admin:audit"}},
		"a scope with a space after it":            {Scopes: []string{"page:read "}},
		"the mark of a route no token reaches":     {Scopes: []string{"none"}},
		"the mark of a route every token reaches":  {Scopes: []string{"any"}},
		"granular Administration limited to space": {Scopes: []string{"admin.users:read"}, Spaces: []uuid.UUID{uuid.New()}},
	} {
		if _, err := in.scopes(); !invalid(err) {
			t.Errorf("%s: %v, want invalid", why, err)
		}
	}
	_, err := NewToken{Scopes: []string{"commentwrite"}}.scopes()
	if err == nil || !strings.Contains(err.Error(), "comment:write") || !strings.Contains(err.Error(), "content:read") {
		t.Errorf("the refusal does not list the scopes: %v", err)
	}
}

func TestANewTokenStoresClassicGranularAndBothInAFixedOrder(t *testing.T) {
	for _, c := range []struct {
		asked, want []string
	}{
		{[]string{"read", "write"}, []string{"content:read", "content:write", "content:delete", "people:read", "account:read", "account:write"}},
		{[]string{"page:read", "comment:write"}, []string{"page:read", "comment:write"}},
		{[]string{"comment:write", "page:read", "comment:write"}, []string{"page:read", "comment:write"}},
		{[]string{"comment:write", "content:read"}, []string{"content:read", "comment:write"}},
		{[]string{"admin.users:read"}, []string{"admin.users:read"}},
	} {
		got, err := NewToken{Scopes: c.asked}.scopes()
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%v stored %v (%v), want %v", c.asked, got, err, c.want)
		}
	}
}

// The load budget of spec 129, section 13: what authenticating a token adds, measured.

func BenchmarkExpandingWhatATokenStores(b *testing.B) {
	stored := []string{"read", "write", "comment:write", "page:read", "admin.settings:read"}
	for b.Loop() {
		_ = GrantedScopes(stored)
		_ = ExpandScopes(stored)
	}
}

func BenchmarkCheckingTheScopeOfARoute(b *testing.B) {
	p := Principal{granted: GrantedScopes([]string{"comment:write", "page:read"})}
	for b.Loop() {
		_ = p.Holds("comment:write")
		_ = p.Holds("page:write")
	}
}
