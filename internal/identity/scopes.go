// SPDX-License-Identifier: Apache-2.0

package identity

import (
	"slices"
)

// The scopes of a credential (spec 096). A scope limits a credential and never adds a right:
// what a credential may do is what its person may do, within its scopes and its spaces. Each
// route of the API names the one granular scope it needs (internal/httpapi, routeScopes); the
// constants below are the classic scopes, which hold granular ones (scope_catalogue.go).
const (
	ScopeContentRead   = "content:read"
	ScopeContentWrite  = "content:write"
	ScopeContentDelete = "content:delete"
	// ScopeContentShare reaches outside: sharing a page, guests, public links, sites, page
	// restrictions, access requests and the members of a group.
	ScopeContentShare  = "content:share"
	ScopeContentExport = "content:export"
	// ScopeSpacesManage looks after a space: its access and roles, automation, webhooks,
	// templates, statuses, workflows, archiving and deleting it, and its trash.
	ScopeSpacesManage = "spaces:manage"
	ScopePeopleRead   = "people:read"
	ScopeAccountRead  = "account:read"
	ScopeAccountWrite = "account:write"
	ScopeAdminRead    = "admin:read"
	ScopeAdminAudit   = "admin:audit"
	ScopeAdminSystem  = "admin:system"
	ScopeAdminWrite   = "admin:write"
	// ScopeNone marks a route no credential ever reaches, such as one's own password or a
	// signature (class N of spec 096). It is never held.
	ScopeNone = "none"
	// ScopeAny marks a route every credential reaches whatever it holds: only what a credential
	// learns about itself, so a client offers no tool it cannot use (spec 096, wave MC3). It is
	// never held or chosen.
	ScopeAny = "any"
)

// The words of tokens made before spec 096. They stay valid as bundles of the scopes above.
const (
	ScopeRead   = "read"
	ScopeWrite  = "write"
	ScopeExport = "export"
	ScopeAdmin  = "admin"
)

// legacyBundles is what a word of a token made before spec 096 holds, so that token keeps
// exactly what it reached (AC-15). write held sharing and looking after spaces as well; a
// token that has the word keeps them.
var legacyBundles = map[string][]string{
	ScopeRead:   {ScopeContentRead, ScopePeopleRead, ScopeAccountRead},
	ScopeWrite:  {ScopeContentWrite, ScopeContentDelete, ScopeContentShare, ScopeSpacesManage, ScopeAccountWrite},
	ScopeExport: {ScopeContentExport},
	ScopeAdmin:  {ScopeAdminRead},
}

// newTokenWords is what a word asked for when making a token means from spec 096 on. write no
// longer includes sharing out or looking after spaces: a new token names content:share and
// spaces:manage itself (decided on the product owner's behalf on 2026-11-22).
var newTokenWords = map[string][]string{
	ScopeRead:   {ScopeContentRead, ScopePeopleRead, ScopeAccountRead},
	ScopeWrite:  {ScopeContentWrite, ScopeContentDelete, ScopeAccountWrite},
	ScopeExport: {ScopeContentExport},
	ScopeAdmin:  {ScopeAdminRead},
}

// ChoosableScopes are the scopes a new token may hold, in the order the screen shows them.
// admin:write asks for changes of Administration, which run only when the person approves
// them (spec 096, wave MC5). admin:system reads what runs the installation: health, upgrades,
// backups, workers and tasks of the worker, jobs and events (spec 118, D23, the product owner's
// decision of 2026-12-06). admin:audit names routes no token reaches yet, so nobody can choose
// it until a later wave opens those routes.
var ChoosableScopes = []string{
	ScopeContentRead, ScopeContentWrite, ScopeContentDelete, ScopeContentShare, ScopeContentExport,
	ScopeSpacesManage, ScopePeopleRead, ScopeAccountRead, ScopeAccountWrite, ScopeAdminRead, ScopeAdminSystem, ScopeAdminWrite,
}

// allHeldScopes are every scope a stored token can hold, in a fixed order.
var allHeldScopes = []string{
	ScopeContentRead, ScopeContentWrite, ScopeContentDelete, ScopeContentShare, ScopeContentExport,
	ScopeSpacesManage, ScopePeopleRead, ScopeAccountRead, ScopeAccountWrite,
	ScopeAdminRead, ScopeAdminAudit, ScopeAdminSystem, ScopeAdminWrite,
}

// ExpandScopes turns what a token has stored into the names it holds, as the lists and a
// credential show them: an old word becomes its bundle of classic scopes, a classic or granular
// scope stays itself, and anything unknown holds nothing. Classic scopes come first in their fixed
// order, then granular ones in the catalogue's. What a token may reach is GrantedScopes.
func ExpandScopes(stored []string) []string {
	var out []string
	for _, scope := range allHeldScopes {
		if slices.Contains(stored, scope) || slices.ContainsFunc(stored, func(word string) bool {
			return slices.Contains(legacyBundles[word], scope)
		}) {
			out = append(out, scope)
		}
	}
	var granular ScopeSet
	for _, name := range stored {
		if i, ok := releaseScopes.index[name]; ok {
			granular.add(i)
		}
	}
	if !granular.IsEmpty() {
		out = append(out, releaseScopes.names(granular)...)
	}
	return out
}

// IsAdminScope says whether a scope of either style reaches Administration.
func IsAdminScope(scope string) bool { return ScopeIs(scope, ClassAdministration) }

// heldThroughOldWrite says a token reaches scope only because it was made with the word write
// before spec 096, which held sharing and looking after spaces as well: the scope lies inside
// content:share or spaces:manage, and what the token stores besides write does not hold it.
func heldThroughOldWrite(stored []string, scope string) bool {
	parent := ClassicScopeOf(scope)
	if (parent != ScopeContentShare && parent != ScopeSpacesManage) || !slices.Contains(stored, ScopeWrite) {
		return false
	}
	besides := slices.DeleteFunc(slices.Clone(stored), func(name string) bool { return name == ScopeWrite })
	return !GrantedScopes(besides).Contains(scope)
}
