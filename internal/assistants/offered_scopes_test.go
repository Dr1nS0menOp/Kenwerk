// SPDX-License-Identifier: Apache-2.0

package assistants

import (
	"slices"
	"testing"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/settings"
)

// What the consent screen offers and starts with (spec 129, D80 and D81).

// outsideAdministration are the scopes of a style that do not reach Administration.
func outsideAdministration(scopes []string) []string {
	return slices.DeleteFunc(slices.Clone(scopes), identity.IsAdminScope)
}

// TestNoSwitchOfTheScreenLiesInsideAnother: a switch that is off means that the app cannot do it, so no scope is offered
// beside the classic scope that holds it. What the app asked for and the person may give stays within reach.
func TestNoSwitchOfTheScreenLiesInsideAnother(t *testing.T) {
	requests := map[string][]string{
		"everything":                     OfferedScopes,
		"every classic scope":            identity.ChoosableScopes,
		"every granular scope":           identity.ChoosableGranularScopes(),
		"a classic scope and its part":   {"content:write", "page:write"},
		"a part of another classic one":  {"content:read", "comment:write"},
		"changes of Administration, too": {"page:read", "admin:write", "admin.users:write"},
		"nothing":                        nil,
	}
	modes := map[string]settings.Assistants{
		"on":                  {Mode: settings.AssistantsOn},
		"with Administration": {Mode: settings.AssistantsOn, Administration: true},
		"read only":           {Mode: settings.AssistantsReadOnly},
	}
	for request, asked := range requests {
		for mode, a := range modes {
			for _, admin := range []bool{false, true} {
				offered := offeredScopes(Person{Administrator: admin}, admin, a, asked)
				if inside := insideAnother(offered); len(inside) != 0 {
					t.Errorf("%s, %s, administrator %v: %v are offered beside the scope that holds them", request, mode, admin, inside)
				}
				if lost := outOfReach(asked, offered); mode != "read only" && len(lost) != 0 {
					t.Errorf("%s, %s, administrator %v: %v are out of reach", request, mode, admin, lost)
				}
			}
		}
	}
}

// insideAnother are the granular scopes of offered whose classic scope it holds too.
func insideAnother(offered []string) []string {
	return slices.DeleteFunc(slices.Clone(offered), func(scope string) bool {
		return !identity.IsGranularScope(scope) || !slices.Contains(offered, identity.ClassicScopeOf(scope))
	})
}

// outOfReach are the granular scopes outside Administration that the app asked for and no offered scope holds.
func outOfReach(asked, offered []string) []string {
	held := identity.GrantedScopes(offered)
	return slices.DeleteFunc(outsideAdministration(asked), func(scope string) bool {
		return !identity.IsGranularScope(scope) || held.Contains(scope)
	})
}

// TestAnAppThatAsksForEverythingStartsWithReading: its screen starts with the scopes that read, and none of
// Administration, also when an administrator trusted the app. Any other app starts with what it asked for.
func TestAnAppThatAsksForEverythingStartsWithReading(t *testing.T) {
	classicReads := []string{"content:read", "people:read", "account:read"}
	granular := outsideAdministration(identity.ChoosableGranularScopes())
	granularReads := slices.DeleteFunc(slices.Clone(granular), func(s string) bool { return !identity.ScopeIs(s, identity.ClassReads) })
	withoutOne := slices.DeleteFunc(slices.Clone(granular), func(s string) bool { return s == "page:write" })
	withoutExport := slices.DeleteFunc(outsideAdministration(identity.ChoosableScopes), func(s string) bool { return s == "content:export" })
	for name, c := range map[string]struct{ asked, starts []string }{
		"everything":                             {OfferedScopes, classicReads},
		"everything and offline access":          {askableScopes(), classicReads},
		"every classic scope outside":            {outsideAdministration(identity.ChoosableScopes), classicReads},
		"every granular scope outside":           {granular, granularReads},
		"every granular scope but one":           {withoutOne, granularReads},
		"every classic kind but one":             {withoutExport, withoutExport},
		"some scopes, one that changes":          {[]string{"content:read", "content:write"}, []string{"content:read", "content:write"}},
		"reading, Administration of it included": {[]string{"content:read", "admin:read"}, []string{"content:read", "admin:read"}},
		"nothing":                                {nil, classicReads},
	} {
		a := settings.Assistants{Mode: settings.AssistantsOn, Administration: true}
		starts := startingScopes(c.asked, offeredScopes(Person{Administrator: true}, true, a, c.asked))
		slices.Sort(starts)
		want := slices.Sorted(slices.Values(c.starts))
		if !slices.Equal(starts, want) {
			t.Errorf("%s: the screen starts with %v, want %v", name, starts, want)
		}
	}
}
