// SPDX-License-Identifier: Apache-2.0

package permissions_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

// The generated matrix from blueprint 05: user type × group membership × space
// grant × restriction position × action. Three independent answers are compared:
//
//  1. literalRule below, a direct transcription of the rule in spec 002
//  2. permissions.Evaluate, what the application uses for single decisions
//  3. the SQL functions, what lists, search and exports use
//
// Every bug found later must add a case here.

type userCase struct {
	name    string
	typ     string
	active  bool
	product bool // holds use_product
	inGroup bool
	// expires says when the account ends: "", "past" or "future".
	expires string
	// productViaGroup gives use_product through the group, not to the person (PRM-155).
	productViaGroup bool
	// viewProfiles holds view_profiles, which decides about people and never about pages.
	viewProfiles bool
	// inGroup2 puts the person in a second group as well.
	inGroup2 bool
	// extra marks a value added by spec 040. The SQL half pairs extra values with the
	// plain values of the other dimensions only (PRM-173).
	extra bool
}

var userCases = []userCase{
	{name: "member", typ: "member", active: true, product: true},
	{name: "member-in-group", typ: "member", active: true, product: true, inGroup: true},
	{name: "guest", typ: "guest", active: true, product: true},
	{name: "guest-in-group", typ: "guest", active: true, product: true, inGroup: true},
	{name: "disabled-member", typ: "member", product: true, inGroup: true},
	{name: "member-no-product", typ: "member", active: true, inGroup: true},
	{name: "expired-guest", typ: "guest", active: true, product: true, expires: "past"},
	{name: "expired-member", typ: "member", active: true, product: true, inGroup: true, expires: "past"},
	{name: "guest-expiring-tomorrow", typ: "guest", active: true, product: true, expires: "future"},
	{name: "service-account", typ: "service", active: true, product: true, extra: true},
	{name: "service-in-group", typ: "service", active: true, product: true, inGroup: true, extra: true},
	{name: "member-product-through-group", typ: "member", active: true, product: true, inGroup: true, productViaGroup: true, extra: true},
	{name: "member-who-sees-people", typ: "member", active: true, product: true, viewProfiles: true, extra: true},
	{name: "member-in-two-groups", typ: "member", active: true, product: true, inGroup: true, inGroup2: true, extra: true},
	{name: "member-in-second-group-only", typ: "member", active: true, product: true, inGroup2: true, extra: true},
}

// grantCase says which subject holds which permissions in the space. A second subject
// can hold other permissions at the same time (PRM-158).
type grantCase struct {
	name    string
	subject string // user, group, group2, all_members, all_guests, none
	perms   []string
	also    string // a second subject, or ""
	alsoP   []string
	extra   bool
}

var viewerPerms = []string{permissions.SpaceView, permissions.SpaceExport, permissions.CommentAdd, permissions.CommentDeleteOwn}
var editorPerms = []string{permissions.SpaceView, permissions.PageCreate, permissions.PageEdit, permissions.PageArchive,
	permissions.PageDeleteOwn, permissions.AttachmentAdd, permissions.AttachmentDeleteOwn,
	permissions.CommentAdd, permissions.CommentDeleteOwn, permissions.PostCreate, permissions.DatabaseCreate,
	permissions.DatabaseEdit}
var adminPerms = permissions.AllSpacePermissions
var managerPerms = permissions.Templates[permissions.TemplateManager]

// splitOffAdministerPerms is everything split off space administration, in specs 036 and 040.
var splitOffAdministerPerms = []string{permissions.SitePublish, permissions.SpaceAutomation, permissions.SpaceTemplates,
	permissions.SpaceAudit, permissions.SpaceLabels, permissions.SpaceStatuses, permissions.SpaceApprovals,
	permissions.SpaceBundle, permissions.SpaceLook, permissions.PageWatchers, permissions.SpaceWorkflows, permissions.SpaceRelease}

var grantCases = []grantCase{
	{name: "none", subject: "none"},
	{name: "user-viewer", subject: "user", perms: viewerPerms},
	{name: "user-editor", subject: "user", perms: editorPerms},
	{name: "user-admin", subject: "user", perms: adminPerms},
	{name: "user-manager", subject: "user", perms: managerPerms},
	{name: "group-manager", subject: "group", perms: managerPerms},
	{name: "administer-only", subject: "user", perms: []string{permissions.SpaceView, permissions.SpaceAdminister}},
	{name: "split-off-administer", subject: "user", perms: append([]string{permissions.SpaceView}, splitOffAdministerPerms...)},
	{name: "group-viewer", subject: "group", perms: viewerPerms},
	{name: "group-editor", subject: "group", perms: editorPerms},
	{name: "members-viewer", subject: "all_members", perms: viewerPerms},
	{name: "members-editor", subject: "all_members", perms: editorPerms},
	{name: "guests-viewer", subject: "all_guests", perms: viewerPerms},
	{name: "guests-editor", subject: "all_guests", perms: editorPerms},
	{name: "edit-without-view", subject: "user", perms: []string{permissions.PageEdit}},
	// PRM-158 and PRM-159.
	{name: "user-viewer-and-group-editor", subject: "user", perms: viewerPerms, also: "group", alsoP: editorPerms, extra: true},
	{name: "members-viewer-and-user-admin", subject: "all_members", perms: viewerPerms, also: "user",
		alsoP: []string{permissions.SpaceAdminister}, extra: true},
	{name: "delete-own-only", subject: "user", perms: []string{permissions.SpaceView, permissions.PageDeleteOwn,
		permissions.AttachmentDeleteOwn, permissions.CommentDeleteOwn}, extra: true},
	{name: "delete-any-only", subject: "user", perms: []string{permissions.SpaceView, permissions.PageDeleteAny,
		permissions.AttachmentDeleteAny, permissions.CommentDeleteAny}, extra: true},
	{name: "comment-rights", subject: "group", perms: []string{permissions.SpaceView, permissions.CommentAdd,
		permissions.CommentDeleteOwn}, extra: true},
	{name: "restrict-without-administer", subject: "user", perms: []string{permissions.SpaceView, permissions.RestrictionManage}, extra: true},
	{name: "manage-access-without-administer", subject: "user", perms: []string{permissions.SpaceView, permissions.SpaceManageAccess}, extra: true},
	{name: "second-group-editor", subject: "group2", perms: editorPerms, extra: true},
	// Spec 040: the finer permissions alone, and edit without moving out.
	{name: "move-out-without-edit", subject: "user", perms: []string{permissions.SpaceView, permissions.PageMoveOut,
		permissions.PageCreate}, extra: true},
	{name: "invite-guests-only", subject: "user", perms: []string{permissions.SpaceView, permissions.SpaceInviteGuests}, extra: true},
	{name: "edit-without-move-out", subject: "user", perms: []string{permissions.SpaceView, permissions.PageEdit,
		permissions.PageCreate}, extra: true},
	// Spec 045: each kind of item made on its own, and pages without the other two.
	{name: "posts-only", subject: "user", perms: []string{permissions.SpaceView, permissions.PostCreate}, extra: true},
	{name: "databases-only", subject: "group", perms: []string{permissions.SpaceView, permissions.DatabaseCreate}, extra: true},
	{name: "pages-without-posts-or-databases", subject: "user", perms: []string{permissions.SpaceView, permissions.PageCreate,
		permissions.PageEdit}, extra: true},
	// Spec 049: databases edited apart from pages, both ways round.
	{name: "edit-pages-not-databases", subject: "group", perms: []string{permissions.SpaceView, permissions.PageEdit,
		permissions.AttachmentAdd}, extra: true},
	{name: "edit-databases-only", subject: "user", perms: []string{permissions.SpaceView, permissions.DatabaseEdit}, extra: true},
}

// restrictionCase places restrictions on the chain root → mid → leaf; the page
// under test is the leaf. Each field lists who is on that restriction, as names joined
// by "+": user, group, group2, other (someone else), disabled (a disabled person), gone
// (a group that no longer exists).
type restrictionCase struct {
	name                        string
	viewRoot, viewMid, viewLeaf string
	editLeaf, editOnMid         string
	extra                       bool
}

var restrictionCases = []restrictionCase{
	{name: "unrestricted"},
	{name: "view-root-user", viewRoot: "user"},
	{name: "view-root-group", viewRoot: "group"},
	{name: "view-root-other", viewRoot: "other"},
	{name: "view-leaf-user", viewLeaf: "user"},
	{name: "view-leaf-other", viewLeaf: "other"},
	{name: "view-root-user-leaf-other", viewRoot: "user", viewLeaf: "other"},
	{name: "view-root-other-leaf-user", viewRoot: "other", viewLeaf: "user"},
	{name: "edit-leaf-user", editLeaf: "user"},
	{name: "edit-leaf-group", editLeaf: "group"},
	{name: "edit-leaf-other", editLeaf: "other"},
	{name: "edit-on-parent-only", editOnMid: "other"},
	{name: "view-user-edit-other", viewLeaf: "user", editLeaf: "other"},
	// PRM-161.
	{name: "view-mid-user", viewMid: "user", extra: true},
	{name: "view-mid-other", viewMid: "other", extra: true},
	{name: "view-three-levels", viewRoot: "group", viewMid: "user", viewLeaf: "user+group", extra: true},
	{name: "view-two-on-a-list", viewLeaf: "other+user", extra: true},
	{name: "view-second-group", viewLeaf: "group2", extra: true},
	{name: "view-gone-group", viewLeaf: "gone", extra: true},
	{name: "view-gone-group-and-user", viewLeaf: "gone+user", extra: true},
	{name: "view-disabled-person", viewLeaf: "disabled", extra: true},
	{name: "edit-two-on-a-list", editLeaf: "other+group", extra: true},
	{name: "edit-gone-group", editLeaf: "gone", extra: true},
}

type pageState struct {
	name, status string
	ownDraft     bool
	archived     bool
	kind         string
	// noPage asks at space level, with no page at all (PRM-166).
	noPage bool
	// control puts the page under document control (spec 064): "" not controlled, "never"
	// never approved, "approved" with an approved version, "withdrawn" in an obsolete state.
	control string
}

// Control states of a page, as pageState.control names them.
const (
	controlNever     = "never"
	controlApproved  = "approved"
	controlWithdrawn = "withdrawn"
)

var pageStates = []pageState{
	{"published", "published", false, false, "page", false, ""},
	{"others-draft", "draft", false, false, "page", false, ""},
	{"own-draft", "draft", true, false, "page", false, ""},
	{"trashed", "trashed", false, false, "page", false, ""},
	{"archived", "published", false, true, "page", false, ""},
	{"own-archived", "published", true, true, "page", false, ""},
	{"post", "published", false, false, "post", false, ""},
	{"template", "published", false, false, "template", false, ""},
	{"own-template", "published", true, false, "template", false, ""},
	{"folder", "published", false, false, "folder", false, ""},
	{"link", "published", false, false, "link", false, ""},
	{"database", "published", false, false, "database", false, ""},
	{"whiteboard", "published", false, false, "whiteboard", false, ""},
	{"office", "published", false, false, "office", false, ""},
	{name: "no-page", noPage: true},
	// Spec 064: what readers see of a controlled page.
	{"controlled-never-approved", "published", false, false, "page", false, controlNever},
	{"controlled-approved", "published", false, false, "page", false, controlApproved},
	{"controlled-withdrawn", "published", false, false, "page", false, controlWithdrawn},
	{"controlled-database-never-approved", "published", false, false, "database", false, controlNever},
	{"controlled-whiteboard-never-approved", "published", false, false, "whiteboard", false, controlNever},
	{"controlled-office-never-approved", "published", false, false, "office", false, controlNever},
	{"controlled-archived-never-approved", "published", false, true, "page", false, controlNever},
}

// spaceStates are the states of a space, and the two sides of a pair, which are active spaces
// (spec 073).
var spaceStates = []string{"active", "archived", "trashed", permissions.PairPublished, permissions.PairDraft}

// spaceFactsOf is a state of spaceStates as the facts of a space.
func spaceFactsOf(id uuid.UUID, state string, grants []permissions.Grant) permissions.SpaceFacts {
	switch state {
	case permissions.PairPublished, permissions.PairDraft:
		return permissions.SpaceFacts{ID: id, Status: "active", Grants: grants, PairRole: state}
	}
	return permissions.SpaceFacts{ID: id, Status: state, Grants: grants}
}

var actions = []string{
	permissions.SpaceView, permissions.ActionPageView, permissions.PageCreate, permissions.PageEdit, permissions.PageArchive,
	permissions.ActionPageDelete, permissions.AttachmentAdd, permissions.ActionAttachmentDelete,
	permissions.RestrictionManage, permissions.SpaceExport, permissions.SpaceAdminister, permissions.SpaceManageAccess,
	permissions.CommentAdd, permissions.ActionCommentDelete, permissions.ActionReact, permissions.AnalyticsView,
	permissions.SitePublish, permissions.SpaceAutomation, permissions.SpaceTemplates, permissions.SpaceAudit,
	permissions.SpaceLabels, permissions.SpaceStatuses, permissions.SpaceApprovals, permissions.SpaceBundle,
	permissions.SpaceLook, permissions.PageWatchers, permissions.PageMoveOut, permissions.SpaceInviteGuests,
	permissions.PostCreate, permissions.DatabaseCreate, permissions.DatabaseEdit,
	permissions.SpaceWorkflows, permissions.PageWorkflow, permissions.SpaceRelease, permissions.TemplatePropose,
}

// Credentials of the matrix (spec 096): a browser session or a token without a limit, a token
// limited to spaces that hold the space asked about, and one limited to other spaces only.
const (
	credNone    = "none"
	credInside  = "inside"
	credOutside = "outside"
)

var credentialCases = []string{credNone, credInside, credOutside}

// isDeleteAction says whether the creator of the object decides, through "delete own".
func isDeleteAction(action string) bool {
	return action == permissions.ActionPageDelete || action == permissions.ActionAttachmentDelete ||
		action == permissions.ActionCommentDelete
}

// literalRule is the rule of spec 002, written out independently of Evaluate.
// It deliberately works on the case tables, not on the production types. ownObject says
// that the person asking made the object the action is about, which for a file or a
// comment need not be the page (PRM-166).
func literalRule(u userCase, g grantCase, r restrictionCase, ps pageState, spaceStatus, action string, ownObject bool, cred string) bool {
	// A credential limited to some spaces reaches nothing in any other space (spec 096).
	if cred == credOutside {
		return false
	}
	pageStatus, ownPage := ps.status, ps.ownDraft
	applies := func(subject string) bool {
		switch subject {
		case "user":
			return true
		case "group":
			return u.inGroup
		case "group2":
			return u.inGroup2
		case "all_members":
			return u.typ == "member"
		case "all_guests":
			return u.typ == "guest"
		}
		return false
	}
	has := func(perm string) bool {
		return (applies(g.subject) && slices.Contains(g.perms, perm)) ||
			(g.also != "" && applies(g.also) && slices.Contains(g.alsoP, perm))
	}
	matches := func(list string) bool {
		if list == "" {
			return true // no restriction
		}
		for _, who := range strings.Split(list, "+") {
			switch {
			case who == "user", who == "group" && u.inGroup, who == "group2" && u.inGroup2:
				return true
			}
		}
		return false // someone else, a disabled person or a group that is gone
	}

	// Global layer and account. Past its end date an account counts as not active.
	if !u.active || u.expires == "past" || !u.product {
		return false
	}
	// Space state, and every action needs view.
	if spaceStatus == "trashed" || !has(permissions.SpaceView) {
		return false
	}
	if !ps.noPage {
		// Page state. A template is never a page, whoever asks.
		known := []string{"page", "post", "folder", "link", "database", "whiteboard", "office"}
		if pageStatus == "trashed" || (pageStatus == "draft" && !ownPage) || !slices.Contains(known, ps.kind) {
			return false
		}
		// View restrictions on every ancestor including the page.
		if !matches(r.viewRoot) || !matches(r.viewMid) || !matches(r.viewLeaf) {
			return false
		}
		// A controlled page that was never approved, or was withdrawn, exists only for its
		// authors: the edit permission of its kind and the edit restriction on it. Whether it
		// is archived does not matter (spec 064, DOC-300 to DOC-322).
		if ps.control == controlNever || ps.control == controlWithdrawn {
			edit := permissions.PageEdit
			if ps.kind == "database" {
				edit = permissions.DatabaseEdit
			}
			if !has(edit) || !matches(r.editLeaf) {
				return false
			}
		}
	}
	// Archived spaces are read-only. What only looks after the space keeps working.
	switch action {
	case permissions.SpaceView, permissions.ActionPageView, permissions.SpaceExport, permissions.SpaceAdminister,
		permissions.SpaceManageAccess, permissions.SpaceInviteGuests, permissions.AnalyticsView,
		permissions.SitePublish, permissions.SpaceAutomation, permissions.SpaceTemplates, permissions.SpaceAudit,
		permissions.SpaceLabels, permissions.SpaceStatuses, permissions.SpaceApprovals, permissions.SpaceBundle,
		permissions.SpaceLook, permissions.PageWatchers, permissions.SpaceWorkflows, permissions.SpaceRelease:
	default:
		if spaceStatus == "archived" {
			return false
		}
	}
	// An archived page can be read, exported and deleted, brought back, and
	// restricted, and the space around it looked after. Nothing else.
	switch action {
	case permissions.ActionPageView, permissions.SpaceExport, permissions.SpaceAdminister,
		permissions.ActionPageDelete, permissions.PageArchive, permissions.RestrictionManage, permissions.AnalyticsView,
		permissions.SitePublish, permissions.SpaceAutomation, permissions.SpaceTemplates, permissions.SpaceAudit,
		permissions.SpaceLabels, permissions.SpaceStatuses, permissions.SpaceApprovals, permissions.SpaceBundle,
		permissions.SpaceLook, permissions.PageWatchers, permissions.SpaceWorkflows, permissions.SpaceRelease:
	default:
		if ps.archived {
			return false
		}
	}
	// A published space is changed only by releases, whoever asks; a draft space is never on
	// the web (spec 073, PUB-220, PUB-610).
	switch action {
	case permissions.PageCreate, permissions.PostCreate, permissions.DatabaseCreate, permissions.PageEdit,
		permissions.DatabaseEdit, permissions.PageArchive, permissions.ActionPageDelete, permissions.AttachmentAdd,
		permissions.ActionAttachmentDelete, permissions.PageMoveOut, permissions.PageWorkflow, permissions.SpaceWorkflows,
		permissions.SpaceTemplates, permissions.SpaceAutomation, permissions.SpaceLabels, permissions.SpaceStatuses,
		permissions.SpaceApprovals, permissions.SpaceRelease, permissions.TemplatePropose:
		if spaceStatus == permissions.PairPublished {
			return false
		}
	case permissions.SitePublish:
		if spaceStatus == permissions.PairDraft {
			return false
		}
	}
	// Space permission for the action.
	switch action {
	case permissions.SpaceView, permissions.ActionPageView, permissions.ActionReact:
	case permissions.ActionPageDelete:
		if !has(permissions.PageDeleteAny) && !(ownObject && has(permissions.PageDeleteOwn)) {
			return false
		}
	case permissions.ActionAttachmentDelete:
		if !has(permissions.AttachmentDeleteAny) && !(ownObject && has(permissions.AttachmentDeleteOwn)) {
			return false
		}
	case permissions.SpaceManageAccess, permissions.SpaceInviteGuests:
		if !has(action) && !has(permissions.SpaceAdminister) {
			return false
		}
	case permissions.ActionCommentDelete:
		if !has(permissions.CommentDeleteAny) && !(ownObject && has(permissions.CommentDeleteOwn)) {
			return false
		}
	case permissions.PageEdit:
		// Editing a database needs database.edit; every other item, page.edit (spec 049).
		need := permissions.PageEdit
		if !ps.noPage && ps.kind == "database" {
			need = permissions.DatabaseEdit
		}
		if !has(need) {
			return false
		}
	default:
		if !has(action) {
			return false
		}
	}
	// Edit restriction on the page itself, for edits only. A restriction on the
	// parent never counts.
	switch action {
	case permissions.PageEdit, permissions.PageArchive, permissions.ActionPageDelete,
		permissions.AttachmentAdd, permissions.ActionAttachmentDelete, permissions.PageMoveOut, permissions.DatabaseEdit,
		permissions.PageWorkflow:
		if !ps.noPage && !matches(r.editLeaf) {
			return false
		}
	}
	return true
}

// TestMatrixEvaluate runs the whole generated matrix through the pure function, one
// person at a time in parallel.
func TestMatrixEvaluate(t *testing.T) {
	me, grp, grp2, productGroup, other, disabled, gone := ids.New(), ids.New(), ids.New(), ids.New(), ids.New(), ids.New(), ids.New()
	root, mid, leaf := ids.New(), ids.New(), ids.New()
	subjects := func(list string) []permissions.Subject {
		if list == "" {
			return nil
		}
		var out []permissions.Subject
		for _, who := range strings.Split(list, "+") {
			switch who {
			case "user":
				out = append(out, permissions.Subject{Type: permissions.SubjectUser, ID: me})
			case "group":
				out = append(out, permissions.Subject{Type: permissions.SubjectGroup, ID: grp})
			case "group2":
				out = append(out, permissions.Subject{Type: permissions.SubjectGroup, ID: grp2})
			case "other":
				out = append(out, permissions.Subject{Type: permissions.SubjectUser, ID: other})
			case "disabled":
				out = append(out, permissions.Subject{Type: permissions.SubjectUser, ID: disabled})
			case "gone":
				out = append(out, permissions.Subject{Type: permissions.SubjectGroup, ID: gone})
			}
		}
		return out
	}
	grantSubject := func(who string) permissions.Subject {
		sub := permissions.Subject{Type: who}
		switch who {
		case "user":
			sub.ID = me
		case "group":
			sub.ID = grp
		case "group2":
			sub = permissions.Subject{Type: permissions.SubjectGroup, ID: grp2}
		}
		return sub
	}

	var n atomic.Int64
	t.Run("people", func(t *testing.T) {
		for _, u := range userCases {
			t.Run(u.name, func(t *testing.T) {
				t.Parallel()
				n.Add(evaluateOnePerson(t, u, matrixIDs{me: me, grp: grp, grp2: grp2, productGroup: productGroup, other: other,
					root: root, mid: mid, leaf: leaf}, subjects, grantSubject))
			})
		}
	})
	t.Logf("%d cases compared", n.Load())
	if n.Load() < 1_000_000 {
		t.Fatalf("matrix shrank to %d cases", n.Load())
	}
}

// matrixIDs are the fixed ids of the pure half of the matrix.
type matrixIDs struct {
	me, grp, grp2, productGroup, other uuid.UUID
	root, mid, leaf                    uuid.UUID
}

// evaluateOnePerson compares Evaluate with the rule for every case of one person, and
// says how many it compared.
func evaluateOnePerson(t *testing.T, u userCase, id matrixIDs, subjects func(string) []permissions.Subject,
	grantSubject func(string) permissions.Subject) int64 {
	// LoadUser turns the end date into Active. The SQL test covers that step.
	facts := permissions.UserFacts{ID: id.me, Type: u.typ, Active: u.active && u.expires != "past"}
	if u.inGroup {
		facts.Groups = append(facts.Groups, id.grp)
	}
	if u.inGroup2 {
		facts.Groups = append(facts.Groups, id.grp2)
	}
	if u.productViaGroup {
		facts.Groups = append(facts.Groups, id.productGroup)
	}
	if u.product {
		facts.Global = append(facts.Global, "use_product")
	}
	if u.viewProfiles {
		facts.Global = append(facts.Global, "view_profiles")
	}
	var n int64
	for _, g := range grantCases {
		var grants []permissions.Grant
		for _, p := range g.perms {
			grants = append(grants, permissions.Grant{Subject: grantSubject(g.subject), Permission: p})
		}
		for _, p := range g.alsoP {
			grants = append(grants, permissions.Grant{Subject: grantSubject(g.also), Permission: p})
		}
		for _, r := range restrictionCases {
			var chain []permissions.RestrictionLevel
			for _, level := range []struct {
				page uuid.UUID
				list string
			}{{id.root, r.viewRoot}, {id.mid, r.viewMid}, {id.leaf, r.viewLeaf}} {
				if level.list != "" {
					chain = append(chain, permissions.RestrictionLevel{PageID: level.page, Subjects: subjects(level.list)})
				}
			}
			for _, ps := range pageStates {
				if ps.noPage && r.name != "unrestricted" {
					continue // restrictions sit on pages
				}
				creator := id.other
				if ps.ownDraft {
					creator = id.me
				}
				var page *permissions.PageFacts
				if !ps.noPage {
					page = &permissions.PageFacts{ID: id.leaf, Status: ps.status, CreatedBy: creator, Kind: ps.kind,
						Archived: ps.archived, ViewChain: chain, EditSubjects: subjects(r.editLeaf),
						ControlHidden: ps.control == controlNever || ps.control == controlWithdrawn}
				}
				for _, ss := range spaceStates {
					space := spaceFactsOf(id.leaf, ss, grants)
					for _, cred := range credentialCases {
						if cred != credNone && r.name != "unrestricted" {
							continue // the limit is checked before restrictions, so one restriction case is enough
						}
						n += evaluateActions(t, matrixCase{u: u, g: g, r: r, ps: ps, ss: ss, cred: cred},
							permissions.Input{User: limitedFacts(facts, cred, id), Space: space, Page: page}, creator, id)
					}
				}
			}
		}
	}
	return n
}

// matrixCase is one combination of the case tables.
type matrixCase struct {
	u    userCase
	g    grantCase
	r    restrictionCase
	ps   pageState
	ss   string
	cred string
}

// limitedFacts gives the facts of a person the limit of a credential case. The space asked
// about is id.leaf.
func limitedFacts(facts permissions.UserFacts, cred string, id matrixIDs) permissions.UserFacts {
	switch cred {
	case credInside:
		facts.Spaces = []uuid.UUID{id.other, id.leaf}
	case credOutside:
		facts.Spaces = []uuid.UUID{id.other}
	}
	return facts
}

// evaluateActions compares Evaluate with the rule for every action of one combination, and
// says how many it compared.
func evaluateActions(t *testing.T, c matrixCase, in permissions.Input, creator uuid.UUID, id matrixIDs) int64 {
	var n int64
	for _, action := range actions {
		owners := []uuid.UUID{creator}
		if isDeleteAction(action) {
			// A file or comment of mine on someone else's page, and the other way round.
			owners = append(owners, map[uuid.UUID]uuid.UUID{id.me: id.other, id.other: id.me}[creator])
		}
		for _, owner := range owners {
			n++
			in.Action, in.Owner = action, owner
			got := permissions.Evaluate(in)
			want := literalRule(c.u, c.g, c.r, c.ps, c.ss, action, owner == id.me, c.cred)
			if got.Allowed != want {
				t.Fatalf("user=%s grant=%s restriction=%s page=%s space=%s credential=%s action=%s own=%v: Evaluate=%v, rule=%v\nchecks: %+v",
					c.u.name, c.g.name, c.r.name, c.ps.name, c.ss, c.cred, action, owner == id.me, got.Allowed, want, got.Checks)
			}
		}
	}
	return n
}

// sqlShape gives, for the SQL half, the space and page states a combination is built
// in, and false when it is left to Evaluate. Values added in spec 040 are paired with
// the plain values of the other dimensions only, in fewer states (PRM-173): the rows are
// real, and the full product would take minutes.
func sqlShape(u userCase, g grantCase, r restrictionCase) ([]string, []pageState, bool) {
	extras := 0
	for _, e := range []bool{u.extra, g.extra, r.extra} {
		if e {
			extras++
		}
	}
	var pages []pageState
	for _, ps := range pageStates {
		if !ps.noPage {
			pages = append(pages, ps)
		}
	}
	// The SQL lists read the side of a pair only to keep published spaces out of editing,
	// and a draft space is an active space to them: the published side is built for every
	// person, grant and page without restrictions, and the draft side is left to Evaluate
	// (spec 073). The full product took thirteen minutes.
	states := []string{"active", "archived", "trashed"}
	if r.name == "unrestricted" {
		states = append(states, permissions.PairPublished)
	}
	switch extras {
	case 0:
		return states, pages, true
	case 1:
		return []string{"active", "archived"}, []pageState{pageStates[0], pageStates[1], pageStates[2], pageStates[4]}, true
	}
	return nil, nil, false
}

// maxPeopleAtOnce is how many people of the SQL half are built and compared at the same time.
// Each has a database of its own and a few connections, and the PostgreSQL of CI allows 100.
const maxPeopleAtOnce = 4

// checkWorkersPerPerson is how many pages of one person are compared at once. With
// maxPeopleAtOnce it keeps the pages compared at once at eight, as when one person at a time
// was compared by eight.
const checkWorkersPerPerson = 2

// TestMatrixSQLAgreesWithEvaluate builds the matrix as real rows and compares
// what lists see (SQL) with what direct access decides (Go), for every
// user × space × page combination that sqlShape keeps. Each person gets a database of their
// own, a copy of the migrated one, so people are built at the same time and the lists of one
// person never read through the rows of another.
func TestMatrixSQLAgreesWithEvaluate(t *testing.T) {
	var compared atomic.Int64
	turns := make(chan struct{}, maxPeopleAtOnce)
	t.Run("people", func(t *testing.T) {
		for _, u := range userCases {
			t.Run(u.name, func(t *testing.T) {
				t.Parallel()
				turns <- struct{}{}
				defer func() { <-turns }()
				compared.Add(int64(compareSQLForPerson(t, u)))
			})
		}
	})
	t.Logf("%d pages compared", compared.Load())
}

// compareSQLForPerson builds every combination sqlShape keeps for one person, compares the
// answers of SQL with the rule, and says how many pages it compared.
func compareSQLForPerson(t *testing.T, u userCase) int {
	m := newSQLMatrix(t)
	ru := m.addPerson(u)
	pages := m.buildPages(ru)
	m.compare(ru, pages)
	return len(pages)
}

// sqlMatrix is the database of one person's share of the SQL half, and the rows every share
// stands on: two groups, someone else, someone disabled, and one workflow.
type sqlMatrix struct {
	t    *testing.T
	pool *pgxpool.Pool
	svc  *permissions.Service

	inst, grp, grp2, other, disabled, gone, workflow uuid.UUID
}

// realUser is a person of the matrix as a row in the database.
type realUser struct {
	id uuid.UUID
	userCase
}

// builtPage is the page under test of one combination, as rows in the database.
type builtPage struct {
	space, leaf uuid.UUID
	g           grantCase
	r           restrictionCase
	spaceStatus string
	page        pageState
}

func newSQLMatrix(t *testing.T) *sqlMatrix {
	tdb := testutil.Database(t)
	m := &sqlMatrix{t: t, pool: tdb.Pool, svc: permissions.NewService(tdb.Pool), inst: ids.New(),
		grp: ids.New(), grp2: ids.New(), other: ids.New(), disabled: ids.New(), gone: ids.New()}
	m.exec("INSERT INTO groups (id, origin_instance_id, name, source) VALUES ($1, $2, 'g', 'local'), ($3, $2, 'g2', 'local')", m.grp, m.inst, m.grp2)
	m.exec(`INSERT INTO users (id, origin_instance_id, type, status, email, display_name)
		VALUES ($1, $2, 'member', 'active', 'other@example.com', 'o'), ($3, $2, 'member', 'disabled', 'disabled@example.com', 'd')`,
		m.other, m.inst, m.disabled)
	// One workflow serves every controlled page: the rule reads the state of a page, not
	// its workflow.
	workflowSpace := ids.New()
	m.workflow = ids.New()
	m.exec(`INSERT INTO spaces (id, origin_instance_id, key, name, status, created_by) VALUES ($1, $2, $3, 'w', 'active', $4)`,
		workflowSpace, m.inst, workflowSpace.String(), m.other)
	m.exec(`INSERT INTO workflows (id, space_id, name, created_by) VALUES ($1, $2, 'w', $3)`, m.workflow, workflowSpace, m.other)
	return m
}

func (m *sqlMatrix) exec(sql string, args ...any) {
	m.t.Helper()
	if _, err := m.pool.Exec(context.Background(), sql, args...); err != nil {
		m.t.Fatalf("%s: %v", sql, err)
	}
}

// addPerson writes the person of a case, with the end date, grants and groups it names.
func (m *sqlMatrix) addPerson(u userCase) realUser {
	status := "active"
	if !u.active {
		status = "disabled"
	}
	id := ids.New()
	m.exec(`INSERT INTO users (id, origin_instance_id, type, status, email, display_name)
		VALUES ($1, $2, $3, $4, $5, $5)`, id, m.inst, u.typ, status, u.name+"@example.com")
	switch u.expires {
	case "past":
		m.exec("UPDATE users SET expires_at = now() - interval '1 hour' WHERE id = $1", id)
	case "future":
		m.exec("UPDATE users SET expires_at = now() + interval '1 day' WHERE id = $1", id)
	}
	switch {
	case u.productViaGroup:
		// A group of its own, so nobody else in the shared groups gains the product.
		productGroup := ids.New()
		m.exec("INSERT INTO groups (id, origin_instance_id, name, source) VALUES ($1, $2, $3, 'local')", productGroup, m.inst, "p-"+u.name)
		m.exec("INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)", productGroup, id)
		m.exec("INSERT INTO global_grants (subject_type, subject_id, permission) VALUES ('group', $1, 'use_product')", productGroup)
	case u.product:
		m.exec("INSERT INTO global_grants (subject_type, subject_id, permission) VALUES ('user', $1, 'use_product')", id)
	}
	if u.viewProfiles {
		m.exec("INSERT INTO global_grants (subject_type, subject_id, permission) VALUES ('user', $1, 'view_profiles')", id)
	}
	if u.inGroup {
		m.exec("INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)", m.grp, id)
	}
	if u.inGroup2 {
		m.exec("INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)", m.grp2, id)
	}
	return realUser{id, u}
}

// shareBuilder queues the rows of one person's share: the rows go to the database in one
// batch, in order, and one round trip for thousands of rows keeps the test quick.
type shareBuilder struct {
	m     *sqlMatrix
	ru    realUser
	batch pgx.Batch
	built []builtPage
}

// buildPages writes the spaces and pages of every combination of grants and restrictions
// that sqlShape keeps for the person, and returns the page under test of each.
func (m *sqlMatrix) buildPages(ru realUser) []builtPage {
	b := &shareBuilder{m: m, ru: ru}
	for _, g := range grantCases {
		for _, r := range restrictionCases {
			states, pages, ok := sqlShape(ru.userCase, g, r)
			if !ok {
				continue
			}
			for _, ss := range states {
				b.addSpace(g, r, ss, pages)
			}
		}
	}
	b.flush()
	// Tables just filled have no statistics, and the planner takes them for a few rows: without
	// this the lists of a person took minutes each, with it seconds.
	m.exec("ANALYZE")
	return b.built
}

func (b *shareBuilder) queue(sql string, args ...any) { b.batch.Queue(sql, args...) }

func (b *shareBuilder) flush() {
	b.m.t.Helper()
	// Pages of a published space are written as a release writes them (spec 073, PUB-224).
	var marked pgx.Batch
	marked.Queue("SELECT set_config('kenwerk.release', 'on', false)")
	for _, q := range b.batch.QueuedQueries {
		marked.Queue(q.SQL, q.Arguments...)
	}
	if err := b.m.pool.SendBatch(context.Background(), &marked).Close(); err != nil {
		b.m.t.Fatal(err)
	}
	b.batch = pgx.Batch{}
}

// addSpace writes one space in state ss, with the grants of g, and under it the chain of pages
// of every page state in pages, restricted as r says.
func (b *shareBuilder) addSpace(g grantCase, r restrictionCase, ss string, pages []pageState) {
	space := ids.New()
	facts := spaceFactsOf(space, ss, nil)
	b.queue(`INSERT INTO spaces (id, origin_instance_id, key, name, status, created_by, pair_role)
		VALUES ($1, $2, $3, 's', $4, $5, NULLIF($6, ''))`, space, b.m.inst, space.String(), facts.Status, b.m.other, facts.PairRole)
	b.grantTo(space, g.subject, g.perms)
	b.grantTo(space, g.also, g.alsoP)
	for _, ps := range pages {
		creator := b.m.other
		if ps.ownDraft {
			creator = b.ru.id
		}
		root := b.addPage(space, nil, pageStates[0], b.m.other)
		mid := b.addPage(space, &root, pageStates[0], b.m.other)
		leaf := b.addPage(space, &mid, ps, creator)
		b.restrict(root, "view", r.viewRoot)
		b.restrict(mid, "view", r.viewMid)
		b.restrict(leaf, "view", r.viewLeaf)
		b.restrict(leaf, "edit", r.editLeaf)
		b.restrict(mid, "edit", r.editOnMid)
		b.built = append(b.built, builtPage{space, leaf, g, r, ss, ps})
	}
}

func (b *shareBuilder) addPage(space uuid.UUID, parent *uuid.UUID, ps pageState, by uuid.UUID) uuid.UUID {
	id := ids.New()
	b.queue(`INSERT INTO pages (id, origin_instance_id, space_id, parent_id, title, status, created_by, updated_by, kind, archived_at)
		VALUES ($1, $2, $3, $4, 't', $5, $6, $6, $7, CASE WHEN $8::boolean THEN now() END)`, id, b.m.inst, space, parent, ps.status, by, ps.kind, ps.archived)
	b.queue("INSERT INTO page_tree (ancestor_id, descendant_id, depth) VALUES ($1, $1, 0)", id)
	if parent != nil {
		b.queue(`INSERT INTO page_tree (ancestor_id, descendant_id, depth)
			SELECT ancestor_id, $2, depth + 1 FROM page_tree WHERE descendant_id = $1`, *parent, id)
	}
	if ps.control != "" {
		kind := map[string]string{controlNever: "draft", controlApproved: "approved", controlWithdrawn: "obsolete"}[ps.control]
		b.queue(`INSERT INTO page_control (page_id, workflow_id, workflow_version, state_id, state_kind, approved_version, governed_by)
			VALUES ($1, $2, 1, $3, $3, CASE WHEN $4::boolean THEN NULL ELSE 1 END, 'page')`,
			id, b.m.workflow, kind, ps.control == controlNever)
	}
	return id
}

// grantTo gives a space the grants of a case. The "user" subject has to name someone, so it
// names the person of this share.
func (b *shareBuilder) grantTo(space uuid.UUID, who string, perms []string) {
	typ, sub := who, uuid.Nil
	switch who {
	case "user":
		sub = b.ru.id
	case "group":
		sub = b.m.grp
	case "group2":
		typ, sub = "group", b.m.grp2
	case "none", "":
		return
	}
	for _, p := range perms {
		b.queue("INSERT INTO space_grants (space_id, subject_type, subject_id, permission) VALUES ($1, $2, $3, $4)",
			space, typ, sub, p)
	}
}

// restrict puts the people of list, names joined by "+", on a restriction of the page.
func (b *shareBuilder) restrict(page uuid.UUID, kind, list string) {
	if list == "" {
		return
	}
	for _, who := range strings.Split(list, "+") {
		typ, id := "user", b.m.other
		switch who {
		case "user":
			id = b.ru.id
		case "group":
			typ, id = "group", b.m.grp
		case "group2":
			typ, id = "group", b.m.grp2
		case "disabled":
			id = b.m.disabled
		case "gone":
			typ, id = "group", b.m.gone
		}
		b.queue("INSERT INTO page_restrictions (page_id, kind, subject_type, subject_id) VALUES ($1, $2, $3, $4)",
			page, kind, typ, id)
	}
}

// sqlAnswers are what the SQL lists say of one person, as the leaf pages they list. The "In"
// ones are for a credential limited to every other space of the share: the lists must keep to
// it, and Evaluate with it, as the rule does (spec 096).
type sqlAnswers struct {
	visible, listed, editable       map[uuid.UUID]bool
	visibleIn, listedIn, editableIn map[uuid.UUID]bool
	readable                        map[uuid.UUID]bool
	// allowed are the spaces of that credential, and inLimit says for each space whether it is one.
	allowed []uuid.UUID
	inLimit map[uuid.UUID]bool
}

// compare checks every page of the share against the rule, in the lists and in Evaluate with
// facts loaded from the database. The first difference ends the test.
func (m *sqlMatrix) compare(ru realUser, all []builtPage) {
	answers := m.askLists(ru, all)
	facts, err := m.svc.LoadUser(context.Background(), m.pool, ru.id)
	if err != nil {
		m.t.Fatal(err)
	}
	c := sqlComparison{m: m, ru: ru, facts: facts, answers: answers}
	// Loading the facts of each page is one round trip after another, so several run at once.
	if err := checkAll(all, checkWorkersPerPerson, c.check); err != nil {
		m.t.Fatal(err)
	}
}

// askLists asks every list of the person, with no limit and with a limit to every other space.
func (m *sqlMatrix) askLists(ru realUser, all []builtPage) sqlAnswers {
	a := sqlAnswers{inLimit: map[uuid.UUID]bool{}}
	for _, b := range all {
		if _, seen := a.inLimit[b.space]; !seen {
			a.inLimit[b.space] = len(a.inLimit)%2 == 0
			if a.inLimit[b.space] {
				a.allowed = append(a.allowed, b.space)
			}
		}
	}
	a.visible, a.listed, a.editable = m.pagesIn(ru, "perm_visible_pages", nil), m.pagesIn(ru, "perm_listed_pages", nil),
		m.pagesIn(ru, "perm_editable_pages", nil)
	a.visibleIn, a.listedIn, a.editableIn = m.pagesIn(ru, "perm_visible_pages", a.allowed), m.pagesIn(ru, "perm_listed_pages", a.allowed),
		m.pagesIn(ru, "perm_editable_pages", a.allowed)
	a.readable = m.readableAmong(ru, all)
	return a
}

// pagesIn reads the pages a list function gives the person, for a credential limited to spaces.
func (m *sqlMatrix) pagesIn(ru realUser, function string, spaces []uuid.UUID) map[uuid.UUID]bool {
	m.t.Helper()
	rows, err := m.pool.Query(context.Background(), "SELECT page_id FROM "+function+"($1, $2)", ru.id, spaces)
	if err != nil {
		m.t.Fatalf("%s: %v", function, err)
	}
	pages, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		m.t.Fatalf("%s: %v", function, err)
	}
	return pageSet(pages)
}

// readableAmong asks perm_page_readers, which asks the same rule per page, of a list of people,
// and gives the pages of the share that the person reads.
func (m *sqlMatrix) readableAmong(ru realUser, all []builtPage) map[uuid.UUID]bool {
	m.t.Helper()
	leaves := make([]uuid.UUID, 0, len(all))
	for _, b := range all {
		leaves = append(leaves, b.leaf)
	}
	rows, err := m.pool.Query(context.Background(), `SELECT l FROM unnest($1::uuid[]) AS l
		WHERE $2 IN (SELECT r.user_id FROM perm_page_readers(l, ARRAY[$2::uuid]) r)`, leaves, ru.id)
	if err != nil {
		m.t.Fatalf("perm_page_readers: %v", err)
	}
	pages, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		m.t.Fatalf("perm_page_readers: %v", err)
	}
	return pageSet(pages)
}
func pageSet(pages []uuid.UUID) map[uuid.UUID]bool {
	set := make(map[uuid.UUID]bool, len(pages))
	for _, id := range pages {
		set[id] = true
	}
	return set
}

// sqlComparison compares one page of a share at a time, and may run on several goroutines.
type sqlComparison struct {
	m       *sqlMatrix
	ru      realUser
	facts   permissions.UserFacts
	answers sqlAnswers
}

func (c *sqlComparison) name(b builtPage) string {
	return fmt.Sprintf("user=%s grant=%s restriction=%s page=%s space=%s", c.ru.name, b.g.name, b.r.name, b.page.name, b.spaceStatus)
}

// credentialOf is the credential case of a page: a token limited to spaces that hold it, or to
// others only.
func (c *sqlComparison) credentialOf(b builtPage) string {
	if c.answers.inLimit[b.space] {
		return credInside
	}
	return credOutside
}

func (c *sqlComparison) check(b builtPage) error {
	space, page, err := c.m.svc.LoadPage(context.Background(), c.m.pool, b.leaf)
	if err != nil {
		return fmt.Errorf("%s: %w", c.name(b), err)
	}
	if err := c.checkLists(b); err != nil {
		return err
	}
	return c.checkActions(b, space, page)
}

// checkLists compares what every list says of the page with the rule.
func (c *sqlComparison) checkLists(b builtPage) error {
	name, a, own := c.name(b), c.answers, b.page.ownDraft
	want := literalRule(c.ru.userCase, b.g, b.r, b.page, b.spaceStatus, permissions.ActionPageView, own, credNone)
	if a.visible[b.leaf] != want {
		return fmt.Errorf("%s: SQL said %v, rule says %v", name, a.visible[b.leaf], want)
	}
	if a.readable[b.leaf] != want {
		return fmt.Errorf("%s: perm_page_readers said %v, rule says %v", name, a.readable[b.leaf], want)
	}
	if a.listed[b.leaf] != (want && !b.page.archived) {
		return fmt.Errorf("%s: lists said %v, rule says %v", name, a.listed[b.leaf], want && !b.page.archived)
	}
	if rule := literalRule(c.ru.userCase, b.g, b.r, b.page, b.spaceStatus, permissions.PageEdit, own, credNone); a.editable[b.leaf] != rule {
		return fmt.Errorf("%s: editable list said %v, rule says %v", name, a.editable[b.leaf], rule)
	}
	cred := c.credentialOf(b)
	if rule := literalRule(c.ru.userCase, b.g, b.r, b.page, b.spaceStatus, permissions.ActionPageView, own, cred); a.visibleIn[b.leaf] != rule {
		return fmt.Errorf("%s credential=%s: SQL said %v, rule says %v", name, cred, a.visibleIn[b.leaf], rule)
	} else if a.listedIn[b.leaf] != (rule && !b.page.archived) {
		return fmt.Errorf("%s credential=%s: lists said %v, rule says %v", name, cred, a.listedIn[b.leaf], rule && !b.page.archived)
	}
	if rule := literalRule(c.ru.userCase, b.g, b.r, b.page, b.spaceStatus, permissions.PageEdit, own, cred); a.editableIn[b.leaf] != rule {
		return fmt.Errorf("%s credential=%s: editable list said %v, rule says %v", name, cred, a.editableIn[b.leaf], rule)
	}
	return nil
}

// checkActions compares Evaluate, on facts loaded from the database, with the rule for every
// action, with no limit and with the limit of the credential.
func (c *sqlComparison) checkActions(b builtPage, space permissions.SpaceFacts, page permissions.PageFacts) error {
	name, own, cred := c.name(b), b.page.ownDraft, c.credentialOf(b)
	limited := c.facts
	limited.Spaces = c.answers.allowed
	for _, action := range actions {
		d := permissions.Evaluate(permissions.Input{User: c.facts, Space: space, Page: &page, Action: action, Owner: page.CreatedBy})
		if rule := literalRule(c.ru.userCase, b.g, b.r, b.page, b.spaceStatus, action, own, credNone); d.Allowed != rule {
			return fmt.Errorf("%s action=%s: loaded facts gave %v, rule says %v\nchecks: %+v", name, action, d.Allowed, rule, d.Checks)
		}
		d = permissions.Evaluate(permissions.Input{User: limited, Space: space, Page: &page, Action: action, Owner: page.CreatedBy})
		if rule := literalRule(c.ru.userCase, b.g, b.r, b.page, b.spaceStatus, action, own, cred); d.Allowed != rule {
			return fmt.Errorf("%s credential=%s action=%s: loaded facts gave %v, rule says %v", name, cred, action, d.Allowed, rule)
		}
	}
	return nil
}

// checkAll runs check on every item, workers at a time, and returns the first error.
func checkAll[T any](items []T, workers int, check func(T) error) error {
	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		first error
		next  atomic.Int64
	)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				i := int(next.Add(1)) - 1
				if i >= len(items) {
					return
				}
				mu.Lock()
				failed := first != nil
				mu.Unlock()
				if failed {
					return
				}
				if err := check(items[i]); err != nil {
					mu.Lock()
					if first == nil {
						first = err
					}
					mu.Unlock()
					return
				}
			}
		}()
	}
	wg.Wait()
	return first
}

// peopleCase is one viewer and one person, for the rule on who may see whom.
type peopleCase struct {
	viewerType   string
	viewProfiles bool
	viewerActive bool
	shared       string // user, group, all_members, none
	targetType   string
	targetActive bool
}

// literalPeopleRule is the rule of spec 013, F4 and D5, written out by hand.
func literalPeopleRule(c peopleCase) bool {
	if !c.viewerActive || c.targetType == "service" {
		return false
	}
	return c.viewProfiles || c.shared == "user" || c.shared == "group"
}

// TestMatrixPeople compares three answers on who may see whom: the literal rule,
// EvaluatePerson through CheckPerson, and perm_visible_people.
func TestMatrixPeople(t *testing.T) {
	tdb := testutil.Database(t)
	ctx := context.Background()
	pool := tdb.Pool
	svc := permissions.NewService(pool)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	inst := ids.New()
	n := 0
	for _, viewerType := range []string{"member", "guest"} {
		for _, viewProfiles := range []bool{true, false} {
			for _, viewerActive := range []bool{true, false} {
				for _, shared := range []string{"user", "group", "all_members", "none"} {
					for _, targetType := range []string{"member", "guest", "service"} {
						for _, targetActive := range []bool{true, false} {
							c := peopleCase{viewerType, viewProfiles, viewerActive, shared, targetType, targetActive}
							n++
							viewer, target, grp, space := ids.New(), ids.New(), ids.New(), ids.New()
							status := map[bool]string{true: "active", false: "disabled"}
							exec(`INSERT INTO users (id, origin_instance_id, type, status, email, display_name) VALUES ($1, $2, $3, $4, $5, 'v')`,
								viewer, inst, viewerType, status[viewerActive], viewer.String()+"@example.com")
							exec(`INSERT INTO users (id, origin_instance_id, type, status, email, display_name) VALUES ($1, $2, $3, $4, $5, 't')`,
								target, inst, targetType, status[targetActive], target.String()+"@example.com")
							exec("INSERT INTO global_grants (subject_type, subject_id, permission) VALUES ('user', $1, 'use_product')", viewer)
							if viewProfiles {
								exec("INSERT INTO global_grants (subject_type, subject_id, permission) VALUES ('user', $1, 'view_profiles')", viewer)
							}
							exec(`INSERT INTO spaces (id, origin_instance_id, key, name, status, created_by) VALUES ($1, $2, $3, 's', 'active', $4)`,
								space, inst, space.String(), viewer)
							grant := func(typ string, id uuid.UUID) {
								exec("INSERT INTO space_grants (space_id, subject_type, subject_id, permission) VALUES ($1, $2, $3, 'space.view')", space, typ, id)
							}
							switch shared {
							case "user":
								grant("user", viewer)
								grant("user", target)
							case "group":
								exec("INSERT INTO groups (id, origin_instance_id, name, source) VALUES ($1, $2, $3, 'local')", grp, inst, grp.String())
								exec("INSERT INTO group_members (group_id, user_id) VALUES ($1, $2), ($1, $3)", grp, viewer, target)
								grant("group", grp)
							case "all_members":
								grant("all_members", uuid.Nil)
							}
							want := literalPeopleRule(c)
							got, err := svc.CheckPerson(ctx, pool, viewer, target)
							if err != nil {
								t.Fatal(err)
							}
							if got != want {
								t.Fatalf("%+v: CheckPerson=%v, rule=%v", c, got, want)
							}
							var listed bool
							if err := pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM perm_visible_people($1) WHERE user_id = $2)", viewer, target).Scan(&listed); err != nil {
								t.Fatal(err)
							}
							if listed != want {
								t.Fatalf("%+v: SQL=%v, rule=%v", c, listed, want)
							}
						}
					}
				}
			}
		}
	}
	t.Logf("%d cases compared", n)
}

// ActionApprovalRead is view without the rule on unpublished pages, and nothing else.
func TestApprovalReadIsViewWithoutTheDraftRule(t *testing.T) {
	reader, author, pageID := uuid.New(), uuid.New(), uuid.New()
	in := func(p permissions.PageFacts, action string) permissions.Input {
		p.ID, p.CreatedBy = pageID, author
		return permissions.Input{
			User:   permissions.UserFacts{ID: reader, Type: "member", Active: true, Global: []string{"use_product"}},
			Space:  permissions.SpaceFacts{Status: "active", Grants: []permissions.Grant{{Subject: permissions.Subject{Type: permissions.SubjectUser, ID: reader}, Permission: permissions.SpaceView}}},
			Page:   &p,
			Action: action,
		}
	}
	draft := permissions.PageFacts{Status: "draft", Kind: "page"}
	if permissions.Evaluate(in(draft, permissions.ActionPageView)).Allowed {
		t.Fatal("an unpublished page is private")
	}
	if !permissions.Evaluate(in(draft, permissions.ActionApprovalRead)).Allowed {
		t.Fatal("someone named in a round reads what they were asked about")
	}
	restricted := draft
	restricted.ViewChain = []permissions.RestrictionLevel{{PageID: pageID, Subjects: []permissions.Subject{{Type: permissions.SubjectUser, ID: author}}}}
	template := draft
	template.Kind = permissions.KindTemplate
	trashed := draft
	trashed.Status = "trashed"
	for name, p := range map[string]permissions.PageFacts{"restricted": restricted, "template": template, "trashed": trashed} {
		if permissions.Evaluate(in(p, permissions.ActionApprovalRead)).Allowed {
			t.Fatalf("every other rule still counts: %s", name)
		}
	}
}

func TestDeniedVisibilityDecidesNotFoundVersusForbidden(t *testing.T) {
	me := ids.New()
	u := permissions.UserFacts{ID: me, Type: "member", Active: true, Global: []string{"use_product"}}
	view := []permissions.Grant{{Subject: permissions.Subject{Type: permissions.SubjectUser, ID: me}, Permission: permissions.SpaceView}}

	d := permissions.Evaluate(permissions.Input{User: u, Space: permissions.SpaceFacts{Status: "active", Grants: view},
		Page: &permissions.PageFacts{ID: ids.New(), Status: "published", Kind: "page"}, Action: permissions.PageEdit})
	if d.Allowed || !d.Visible {
		t.Fatalf("a viewer who may not edit must get forbidden, not not-found: %+v", d)
	}
	d = permissions.Evaluate(permissions.Input{User: u, Space: permissions.SpaceFacts{Status: "active"},
		Page: &permissions.PageFacts{ID: ids.New(), Status: "published", Kind: "page"}, Action: permissions.PageEdit})
	if d.Allowed || d.Visible {
		t.Fatalf("a user without view must get not-found: %+v", d)
	}
}
