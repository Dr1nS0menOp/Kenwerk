// SPDX-License-Identifier: Apache-2.0

package identity

import (
	"fmt"
	"math/bits"
	"slices"
	"strings"
)

// The catalogue of scopes (spec 129, ADR-064). A scope comes in one of two styles. The classic
// scopes are the thirteen of spec 096, one per kind of work. A granular scope names one resource
// and one action, `<resource>:<action>`, and lies inside exactly one classic scope, its parent,
// which follows from its resource and action alone (D4). A classic scope holds every granular
// scope whose parent it is, also those a later release adds (D6); a granular scope holds only
// itself. Every route of the API names one granular scope (internal/httpapi, routeScopes), and a
// credential reaches it only when the scopes it holds contain that one.

// The six actions a scope ends in, the classic scopes' own (spec 129, D3).
const (
	ActionRead   = "read"
	ActionWrite  = "write"
	ActionDelete = "delete"
	ActionShare  = "share"
	ActionExport = "export"
	ActionManage = "manage"
)

// The styles of a scope, and of a token by what it stores (spec 129, D8).
const (
	StyleClassic  = "classic"
	StyleGranular = "granular"
	// StyleMixed is a token that stores scopes of both styles.
	StyleMixed = "mixed"
)

// ScopeClass is a kind of scope the guards ask about instead of comparing names (spec 129, D9).
// A scope may have several.
type ScopeClass uint8

// The classes of a scope. A granular scope has the classes of its parent.
const (
	// ClassReads is a scope that reads.
	ClassReads ScopeClass = 1 << iota
	// ClassChanges is a scope that changes something: every action but read and export.
	ClassChanges
	// ClassExports is a scope that exports.
	ClassExports
	// ClassRisky is a scope that deletes, shares or changes access, which the strictest limit of an
	// assistant counts.
	ClassRisky
	// ClassOutward is a scope that reaches outside: sharing.
	ClassOutward
	// ClassAdministration is a scope of Administration, which a token limited to spaces never holds.
	ClassAdministration
)

// scopeClassNames name the classes in GET /api/v1/scopes, in a fixed order.
var scopeClassNames = []struct {
	class ScopeClass
	name  string
}{
	{ClassReads, "reads"}, {ClassChanges, "changes"}, {ClassExports, "exports"}, {ClassRisky, "risky"},
	{ClassOutward, "outward"}, {ClassAdministration, "administration"},
}

// scopeFamily is the family of a resource, which decides the classic scope of each of its actions.
type scopeFamily int

const (
	familyContent scopeFamily = iota
	familyPeople
	familyAccount
	familyAdministration
)

var scopeFamilyNames = map[scopeFamily]string{familyContent: "content", familyPeople: "people", familyAccount: "account",
	familyAdministration: "administration"}

// classicScope is one scope of the classic style: the action it stands for, and its words.
type classicScope struct {
	name   string
	family scopeFamily
	action string
	words  string
}

// classicScopes are the thirteen classic scopes in their fixed order (spec 129, section 2.1).
var classicScopes = []classicScope{
	{ScopeContentRead, familyContent, ActionRead, "Read pages, spaces, comments, files and everything people write"},
	{ScopeContentWrite, familyContent, ActionWrite, "Write and edit pages, comments, files and everything people write"},
	{ScopeContentDelete, familyContent, ActionDelete, "Delete and archive pages, comments and files"},
	{ScopeContentShare, familyContent, ActionShare, "Share outside: links, sites, restrictions, letting people in"},
	{ScopeContentExport, familyContent, ActionExport, "Export pages, spaces and one's own data"},
	{ScopeSpacesManage, familyContent, ActionManage, "Look after spaces: settings, access, automation, workflows, publishing, the trash"},
	{ScopePeopleRead, familyPeople, ActionRead, "Read the directory and people"},
	{ScopeAccountRead, familyAccount, ActionRead, "Read your own account"},
	{ScopeAccountWrite, familyAccount, ActionWrite, "Change your own account"},
	{ScopeAdminRead, familyAdministration, ActionRead, "Read Administration"},
	{ScopeAdminAudit, familyAdministration, ActionRead, "Read the audit log"},
	{ScopeAdminSystem, familyAdministration, ActionRead, "Read what runs the installation"},
	{ScopeAdminWrite, familyAdministration, ActionWrite, "Ask for changes of Administration, which a person approves"},
}

// scopeResource is one resource of the granular style, with the actions it has.
type scopeResource struct {
	name   string
	family scopeFamily
	// label names the resource in the words of a scope, such as "Write comments".
	label string
	// about says what the resource covers.
	about   string
	actions []string
}

// granularResources are the 33 resources of spec 129, section 2.2, in the order the catalogue
// lists them. Each action is written in the order of the six actions.
var granularResources = []scopeResource{
	{"page", familyContent, "pages", "Pages and posts, drafts, versions, publishing a page, moving, copying, search and the feed; sharing a page and its public link; exporting one page",
		[]string{ActionRead, ActionWrite, ActionDelete, ActionShare, ActionExport}},
	{"comment", familyContent, "comments", "Comments, replies, reactions on comments, resolving",
		[]string{ActionRead, ActionWrite, ActionDelete}},
	{"attachment", familyContent, "files", "Files of pages, their versions, text and previews, the files of a space",
		[]string{ActionRead, ActionWrite, ActionDelete}},
	{"label", familyContent, "labels", "Labels of pages and files; renaming the labels of a space",
		[]string{ActionRead, ActionWrite, ActionManage}},
	{"task", familyContent, "tasks", "Your tasks; marking a task done",
		[]string{ActionRead, ActionWrite}},
	{"template", familyContent, "templates", "Page templates, their entries, versions and use; who may use a template; the templates of a space",
		[]string{ActionRead, ActionWrite, ActionShare, ActionExport, ActionManage}},
	{"workflow", familyContent, "workflows", "Document control: approvals, reviews, workflow steps, verification, signatures read, control reports; the workflows of a space",
		[]string{ActionRead, ActionWrite, ActionManage}},
	{"watch", familyContent, "watches", "Watching and favourites of pages, spaces and templates, watchers, the approvals digest",
		[]string{ActionRead, ActionWrite}},
	{"import", familyContent, "imports", "Imports into a space, their state and undo",
		[]string{ActionRead, ActionWrite}},
	{"installation", familyContent, "the installation", "What the installation says to any reader: the API description, the scopes, system information, header and footer, contact, categories, role names, your own background jobs",
		[]string{ActionRead}},
	{"insight", familyContent, "insights", "Insights of pages and spaces",
		[]string{ActionRead}},
	{"space", familyContent, "spaces", "Spaces, their overview, tree, people and settings; making a space; exporting a space and one's own data",
		[]string{ActionRead, ActionExport, ActionManage}},
	{"space-audit", familyContent, "the audit trail of a space", "The audit trail of one space and the auditor's export",
		[]string{ActionRead, ActionExport}},
	{"access", familyContent, "access", "Who may see what; asking for access; page restrictions and answering access requests; space grants, roles and owners",
		[]string{ActionRead, ActionWrite, ActionShare, ActionManage}},
	{"member", familyContent, "members", "Letting people in: guests of a space, members of a group, invitation requests",
		[]string{ActionShare}},
	{"site", familyContent, "sites", "Published sites",
		[]string{ActionRead, ActionShare}},
	{"release", familyContent, "releases", "Publishing of a space: releases, linking, leaving pages out",
		[]string{ActionRead, ActionManage}},
	{"automation", familyContent, "automation", "Rules, their runs and webhooks; running a rule by hand; making and changing rules and webhooks",
		[]string{ActionRead, ActionWrite, ActionManage}},
	{"trash", familyContent, "the trash", "The trash of a space, orphaned pages, deleting unused files",
		[]string{ActionRead, ActionManage}},
	{"person", familyPeople, "people", "The directory, people, follows, groups",
		[]string{ActionRead}},
	{"profile", familyAccount, "your profile", "Your profile, e-mail, picture, absence, follows, contact form, logging out",
		[]string{ActionRead, ActionWrite}},
	{"notification", familyAccount, "your notifications", "Your notifications and their settings",
		[]string{ActionRead, ActionWrite}},
	{"preference", familyAccount, "your preferences", "Your preferences, favourites, watches list, pulse",
		[]string{ActionRead, ActionWrite}},
	{"admin.overview", familyAdministration, "the overview of Administration", "Attention, summary, reports, security overview",
		[]string{ActionRead}},
	{"admin.users", familyAdministration, "users in Administration",
		"Users, sessions, invitations; writing includes resetting a person's password and second factors and ending their sessions",
		[]string{ActionRead, ActionWrite}},
	{"admin.groups", familyAdministration, "groups in Administration", "Groups, their members and owners",
		[]string{ActionRead, ActionWrite}},
	{"admin.permissions", familyAdministration, "permissions in Administration",
		"Global permissions of people and groups (who is an administrator), permission sets, roles",
		[]string{ActionRead, ActionWrite}},
	{"admin.settings", familyAdministration, "settings in Administration", "Settings, features, look, mail, connections, contact, analytics",
		[]string{ActionRead, ActionWrite}},
	{"admin.content", familyAdministration, "content in Administration", "Templates of the instance, bundles, example space, recovering pages and spaces, storage, imports from Confluence",
		[]string{ActionRead, ActionWrite}},
	{"admin.automation", familyAdministration, "automation in Administration", "Rules, runs and webhooks of the instance, workflow templates",
		[]string{ActionRead, ActionWrite}},
	{"admin.tokens", familyAdministration, "tokens in Administration", "Tokens, SCIM tokens, service accounts",
		[]string{ActionRead, ActionWrite}},
	{"admin.audit", familyAdministration, "the audit log", "The audit log",
		[]string{ActionRead}},
	{"admin.system", familyAdministration, "the system in Administration", "Health, upgrades, backups, jobs, events, workers, log level, maintenance",
		[]string{ActionRead, ActionWrite}},
}

// unchoosableGranular are granular scopes nobody may choose for a new token yet: the audit log
// names only routes no token reaches, as admin:audit does (spec 129, D23).
var unchoosableGranular = []string{"admin.audit:read"}

// actionWords start the words of a granular scope.
var actionWords = map[string]string{ActionRead: "Read", ActionWrite: "Write", ActionDelete: "Delete", ActionShare: "Share",
	ActionExport: "Export", ActionManage: "Manage"}

// contentParents are the classic scopes of the actions of a content resource (spec 129, section 2.4).
var contentParents = map[string]string{ActionRead: ScopeContentRead, ActionWrite: ScopeContentWrite,
	ActionDelete: ScopeContentDelete, ActionShare: ScopeContentShare, ActionExport: ScopeContentExport, ActionManage: ScopeSpacesManage}

// familyParents are the classic scopes of the actions of each family (spec 129, section 2.4).
var familyParents = map[scopeFamily]map[string]string{
	familyContent:        contentParents,
	familyPeople:         {ActionRead: ScopePeopleRead},
	familyAccount:        {ActionRead: ScopeAccountRead, ActionWrite: ScopeAccountWrite},
	familyAdministration: {ActionRead: ScopeAdminRead, ActionWrite: ScopeAdminWrite},
}

// ownReadParents are the areas of Administration read with a classic scope of their own.
var ownReadParents = map[string]string{"admin.audit": ScopeAdminAudit, "admin.system": ScopeAdminSystem}

// classicParent is the parent rule of spec 129, D4: the classic scope of a granular scope follows
// from its resource's family and its action alone. It is "" where the family has no such action.
func classicParent(family scopeFamily, resource, action string) string {
	if own, ok := ownReadParents[resource]; ok && family == familyAdministration && action == ActionRead {
		return own
	}
	return familyParents[family][action]
}

// classesOf are the classes of an action of a family (spec 129, section 4.4).
func classesOf(family scopeFamily, action string) ScopeClass {
	var c ScopeClass
	switch action {
	case ActionRead:
		c = ClassReads
	case ActionExport:
		c = ClassExports
	case ActionWrite:
		c = ClassChanges
	case ActionDelete, ActionManage:
		c = ClassChanges | ClassRisky
	case ActionShare:
		c = ClassChanges | ClassRisky | ClassOutward
	}
	if family == familyAdministration {
		c |= ClassAdministration
	}
	return c
}

// maxGranularScopes is how many granular scopes a ScopeSet has room for.
const maxGranularScopes = 128

// ScopeSet is a set of granular scopes, one bit each, which a credential holds after its stored
// names are expanded. Its zero value holds nothing.
type ScopeSet struct{ bits [2]uint64 }

func (s *ScopeSet) add(i int)     { s.bits[i/64] |= 1 << (i % 64) }
func (s ScopeSet) has(i int) bool { return s.bits[i/64]&(1<<(i%64)) != 0 }
func (s ScopeSet) union(o ScopeSet) ScopeSet {
	return ScopeSet{[2]uint64{s.bits[0] | o.bits[0], s.bits[1] | o.bits[1]}}
}
func (s ScopeSet) holdsAll(o ScopeSet) bool {
	return s.bits[0]&o.bits[0] == o.bits[0] && s.bits[1]&o.bits[1] == o.bits[1]
}
func (s ScopeSet) size() int                                    { return bits.OnesCount64(s.bits[0]) + bits.OnesCount64(s.bits[1]) }
func (s ScopeSet) contains(c *scopeCatalogue, name string) bool { return c.contains(s, name) }
func (s ScopeSet) namesIn(c *scopeCatalogue) []string           { return c.names(s) }

// IsEmpty says whether the set holds nothing.
func (s ScopeSet) IsEmpty() bool { return s.size() == 0 }

// Contains says whether the set holds a scope: a granular scope itself, or a classic scope with
// every one of its granular scopes. A name the catalogue does not know is never held.
func (s ScopeSet) Contains(name string) bool { return s.contains(releaseScopes, name) }

// Names are the granular scopes of the set, in the catalogue's order.
func (s ScopeSet) Names() []string { return s.namesIn(releaseScopes) }

// ContainsFunc says whether the set holds a granular scope for which f is true.
func (s ScopeSet) ContainsFunc(f func(name string) bool) bool {
	return slices.ContainsFunc(s.Names(), f)
}

// granularScope is one scope of the granular style, at its bit in the catalogue.
type granularScope struct {
	name, resource, action, parent string
	classes                        ScopeClass
}

// classicEntry is a classic scope as the catalogue holds it, with the granular scopes it holds.
type classicEntry struct {
	classicScope
	classes  ScopeClass
	children ScopeSet
}

// scopeCatalogue holds every scope once (spec 129, D9).
type scopeCatalogue struct {
	resources []scopeResource
	granular  []granularScope
	index     map[string]int
	classic   map[string]classicEntry
}

// buildCatalogue makes the catalogue from its resources. A resource whose action has no classic
// scope, a name twice, more scopes than a set holds or a classic scope left without a granular
// scope is a mistake in the data above, so it panics.
func buildCatalogue(resources []scopeResource) *scopeCatalogue {
	c := &scopeCatalogue{resources: resources, index: map[string]int{}, classic: map[string]classicEntry{}}
	for _, cs := range classicScopes {
		c.classic[cs.name] = classicEntry{classicScope: cs, classes: classesOf(cs.family, cs.action)}
	}
	for _, r := range resources {
		for _, action := range r.actions {
			name := r.name + ":" + action
			parent := classicParent(r.family, r.name, action)
			entry, known := c.classic[parent]
			if _, twice := c.index[name]; twice || !known || len(c.granular) == maxGranularScopes {
				panic(fmt.Sprintf("identity: granular scope %q (parent %q) cannot join the catalogue", name, parent))
			}
			c.index[name] = len(c.granular)
			entry.children.add(len(c.granular))
			c.classic[parent] = entry
			c.granular = append(c.granular, granularScope{name: name, resource: r.name, action: action, parent: parent,
				classes: classesOf(r.family, action)})
		}
	}
	// A classic scope without children would be held by every set, the empty one too.
	for name, entry := range c.classic {
		if entry.children.IsEmpty() {
			panic(fmt.Sprintf("identity: classic scope %q holds no granular scope", name))
		}
	}
	return c
}

// releaseScopes is the catalogue of this release. It is data, built once and never changed, so every
// package reads the same one.
var releaseScopes = buildCatalogue(granularResources)

// expand turns stored names into the granular scopes they hold: an older word becomes its bundle
// of classic scopes, a classic scope every granular scope it holds, a granular scope itself, and a
// name the catalogue does not know nothing.
func (c *scopeCatalogue) expand(stored []string) ScopeSet {
	var out ScopeSet
	for _, name := range stored {
		for _, classic := range legacyBundles[name] {
			out = out.union(c.classic[classic].children)
		}
		if entry, ok := c.classic[name]; ok {
			out = out.union(entry.children)
		}
		if i, ok := c.index[name]; ok {
			out.add(i)
		}
	}
	return out
}

func (c *scopeCatalogue) contains(s ScopeSet, name string) bool {
	if i, ok := c.index[name]; ok {
		return s.has(i)
	}
	if entry, ok := c.classic[name]; ok {
		return s.holdsAll(entry.children)
	}
	return false
}

func (c *scopeCatalogue) names(s ScopeSet) []string {
	out := make([]string, 0, s.size())
	for i, g := range c.granular {
		if s.has(i) {
			out = append(out, g.name)
		}
	}
	return out
}

// classes are the classes of a scope of either style, or none for a name the catalogue does not know.
func (c *scopeCatalogue) classes(name string) ScopeClass {
	if i, ok := c.index[name]; ok {
		return c.granular[i].classes
	}
	return c.classic[name].classes
}

// GrantedScopes turns what a credential has stored into the set of granular scopes it holds
// (spec 129, section 5.1). It reads nothing from the database.
func GrantedScopes(stored []string) ScopeSet { return releaseScopes.expand(stored) }

// ScopeIs says whether a scope of either style has one of the classes in c. A name the catalogue
// does not know has none.
func ScopeIs(name string, c ScopeClass) bool { return releaseScopes.classes(name)&c != 0 }

// ClassicScopeOf is the classic scope a scope lies inside: the parent of a granular scope, a
// classic scope itself, and "" for a name the catalogue does not know.
func ClassicScopeOf(name string) string {
	if i, ok := releaseScopes.index[name]; ok {
		return releaseScopes.granular[i].parent
	}
	if _, ok := releaseScopes.classic[name]; ok {
		return name
	}
	return ""
}

// ClassicScopesOf are the classic scopes that scopes lie inside, each once, in the order of scopes.
func ClassicScopesOf(scopes []string) []string {
	var classics []string
	for _, scope := range scopes {
		if classic := ClassicScopeOf(scope); !slices.Contains(classics, classic) {
			classics = append(classics, classic)
		}
	}
	return classics
}

// IsGranularScope says whether name is a granular scope of the catalogue.
func IsGranularScope(name string) bool {
	_, ok := releaseScopes.index[name]
	return ok
}

// isClassicName says whether name is a classic scope or a word of a token made before spec 096.
func isClassicName(name string) bool {
	_, classic := releaseScopes.classic[name]
	return classic || legacyBundles[name] != nil
}

// ScopeStyleOf is the style of a credential by what it stores: classic, granular, or mixed when
// it stores both. A name the catalogue does not know counts for neither.
func ScopeStyleOf(stored []string) string {
	granular, classic := slices.ContainsFunc(stored, IsGranularScope), slices.ContainsFunc(stored, isClassicName)
	switch {
	case granular && classic:
		return StyleMixed
	case granular:
		return StyleGranular
	}
	return StyleClassic
}

// ChoosableGranularScopes are the granular scopes a new token may hold, in the catalogue's order.
func ChoosableGranularScopes() []string {
	out := make([]string, 0, len(releaseScopes.granular))
	for _, g := range releaseScopes.granular {
		if !slices.Contains(unchoosableGranular, g.name) {
			out = append(out, g.name)
		}
	}
	return out
}

// ScopeInfo is one scope of the catalogue as GET /api/v1/scopes lists it (spec 129, D18).
type ScopeInfo struct {
	Name  string `json:"name"`
	Style string `json:"style"`
	// Resource is the resource of a granular scope; empty for a classic one.
	Resource string `json:"resource,omitempty"`
	Action   string `json:"action"`
	// ClassicScope is the classic scope it lies inside: its parent, or itself for a classic scope.
	ClassicScope string   `json:"classic_scope"`
	Classes      []string `json:"classes"`
	Words        string   `json:"words"`
	// Choosable says whether a new token may hold it.
	Choosable bool `json:"choosable"`
}

// ScopeResource is one resource of the granular style as GET /api/v1/scopes lists it.
type ScopeResource struct {
	Name    string   `json:"name"`
	Family  string   `json:"family"`
	Words   string   `json:"words"`
	Actions []string `json:"actions"`
}

func classNames(c ScopeClass) []string {
	out := []string{}
	for _, n := range scopeClassNames {
		if c&n.class != 0 {
			out = append(out, n.name)
		}
	}
	return out
}

// Catalogue lists every scope: the classic scopes in their fixed order, then the granular ones.
func Catalogue() []ScopeInfo {
	out := make([]ScopeInfo, 0, len(classicScopes)+len(releaseScopes.granular))
	for _, cs := range classicScopes {
		out = append(out, ScopeInfo{Name: cs.name, Style: StyleClassic, Action: cs.action, ClassicScope: cs.name,
			Classes: classNames(releaseScopes.classic[cs.name].classes), Words: cs.words, Choosable: slices.Contains(ChoosableScopes, cs.name)})
	}
	labels := map[string]string{}
	for _, r := range releaseScopes.resources {
		labels[r.name] = r.label
	}
	for _, g := range releaseScopes.granular {
		out = append(out, ScopeInfo{Name: g.name, Style: StyleGranular, Resource: g.resource, Action: g.action, ClassicScope: g.parent,
			Classes: classNames(g.classes), Words: actionWords[g.action] + " " + labels[g.resource],
			Choosable: !slices.Contains(unchoosableGranular, g.name)})
	}
	return out
}

// ScopeResources lists the resources of the granular style in the catalogue's order.
func ScopeResources() []ScopeResource {
	out := make([]ScopeResource, 0, len(releaseScopes.resources))
	for _, r := range releaseScopes.resources {
		out = append(out, ScopeResource{Name: r.name, Family: scopeFamilyNames[r.family], Words: r.about, Actions: slices.Clone(r.actions)})
	}
	return out
}

// scopeChoices names what a new token may hold, for the refusal of a name it may not.
func scopeChoices() string {
	return strings.Join(slices.Concat(ChoosableScopes, ChoosableGranularScopes()), ", ")
}
