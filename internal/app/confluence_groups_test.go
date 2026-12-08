// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"net/http"
	"testing"

	"github.com/kenwerk/kenwerk/internal/permissions"
)

// A group of a backup is matched to a group here only when an administrator confirms it, as an
// account is; the name is an offer and never a match (spec 119, D35).

// groupsOf is the list of groups of the people step in the report of a run, by their name in
// small letters.
func groupsOf(run map[string]any) map[string]map[string]any {
	report, _ := run["report"].(map[string]any)["confluence"].(map[string]any)
	out := map[string]map[string]any{}
	list, _ := report["groups"].([]any)
	for _, g := range list {
		row := g.(map[string]any)
		out[row["key"].(string)] = row
	}
	return out
}

// groupedSpace is a synthetic space whose home page is open to the group Readers and which
// gives that group, and another that nobody made here, access to the space.
func groupedSpace() syntheticSpace {
	s := newSyntheticSpace()
	s.b.Restrict(s.home, "View", "", "Readers")
	s.b.Grant("VIEWSPACE", "Readers", "", false)
	s.b.Grant("VIEWSPACE", "Ghosts", "", false)
	return s
}

func TestAGroupOfTheBackupIsOfferedByItsNameAndNeverMatchedBySayingSo(t *testing.T) {
	_, admin := confluenceSetup(t)
	readers := admin.ok("POST", "/api/v1/admin/groups", map[string]any{"name": "readers"})["id"].(string)
	run := admin.confluenceRead(groupedSpace().b)
	groups := groupsOf(run)
	if len(groups) != 2 {
		t.Fatalf("%+v", groups)
	}
	offered, _ := groups["readers"]["suggested"].(map[string]any)
	if offered["id"] != readers || groups["readers"]["confirmed"] != false || groups["readers"]["restrictions"] != 1.0 || groups["readers"]["grants"] != 1.0 {
		t.Fatalf("the group with the same name is not offered, or is taken already: %+v", groups["readers"])
	}
	if groups["ghosts"]["suggested"] != nil || groups["ghosts"]["grants"] != 1.0 {
		t.Fatalf("a group nobody made here is offered: %+v", groups["ghosts"])
	}
	people := run["report"].(map[string]any)["confluence"].(map[string]any)["people"].(map[string]any)
	if people["groups"] != 2.0 || people["groups_confirmed"] != 0.0 {
		t.Fatalf("%+v", people)
	}
}

func TestAGroupNobodyConfirmedGetsNoAccessAndItsRestrictionStaysClosed(t *testing.T) {
	e, admin := confluenceSetup(t)
	admin.ok("POST", "/api/v1/admin/groups", map[string]any{"name": "Readers"})
	run := admin.confluenceRead(groupedSpace().b)
	id := run["id"].(string)
	admin.ok("PUT", "/api/v1/imports/"+id+"/mapping", map[string]any{"space_key": "NOGROUP"})
	if done := admin.carryOut(id); done["state"] != "done" {
		t.Fatalf("%+v", done)
	}
	space := spaceOfKey(t, e, "NOGROUP")
	if n := e.count(`SELECT count(DISTINCT subject_id) FROM space_grants WHERE space_id = $1`, space); n != 1 {
		t.Errorf("%d subjects hold the space; a group that nobody confirmed got in", n)
	}
	home := pageOfTitle(t, e, space, "Home")
	if e.count(`SELECT count(*) FROM page_restrictions WHERE page_id = $1 AND kind = 'view' AND subject_id = $2`, home, admin.id) != 1 ||
		e.count(`SELECT count(*) FROM page_restrictions WHERE page_id = $1 AND subject_id <> $2`, home, admin.id) != 0 {
		t.Error("the page of an unconfirmed group is not closed to the importer alone")
	}
}

func TestAConfirmedGroupHoldsItsRestrictionAndItsAccessAtMostEditor(t *testing.T) {
	e, admin := confluenceSetup(t)
	readers := admin.ok("POST", "/api/v1/admin/groups", map[string]any{"name": "Lesers"})["id"].(string)
	run := admin.confluenceRead(groupedSpace().b)
	id := run["id"].(string)
	// Confirmed under another name than the backup's: the choice decides, the name does not.
	admin.ok("PUT", "/api/v1/imports/"+id+"/mapping", map[string]any{"space_key": "YESGROUP", "groups": map[string]any{"Readers": readers}})
	// As for accounts (D17) the report describes the backup before any choice; the choices are read back.
	if got, _ := admin.ok("GET", "/api/v1/imports/"+id+"/mapping", nil)["groups"].(map[string]any); got["readers"] != readers {
		t.Fatalf("the confirmation is not stored under the name of the group in small letters: %v", got)
	}
	if done := admin.carryOut(id); done["state"] != "done" {
		t.Fatalf("%+v", done)
	}
	space := spaceOfKey(t, e, "YESGROUP")
	home := pageOfTitle(t, e, space, "Home")
	if e.count(`SELECT count(*) FROM space_grants WHERE space_id = $1 AND subject_id = $2 AND permission = $3`, space, readers, permissions.SpaceView) != 1 {
		t.Error("the confirmed group did not get to view the space")
	}
	if e.count(`SELECT count(*) FROM page_restrictions WHERE page_id = $1 AND kind = 'view' AND subject_id = $2`, home, readers) != 1 {
		t.Error("the restriction of the confirmed group is not on the page")
	}
	if n := e.count(`SELECT count(DISTINCT subject_id) FROM space_grants WHERE space_id = $1`, space); n != 2 {
		t.Errorf("%d subjects hold the space, want the importer and the confirmed group", n)
	}
}

func TestAConfirmedGroupThatIsGoneBeforeTheRunGetsNothingAndItsPageStaysClosed(t *testing.T) {
	e, admin := confluenceSetup(t)
	readers := admin.ok("POST", "/api/v1/admin/groups", map[string]any{"name": "Readers"})["id"].(string)
	id := admin.confluenceRead(groupedSpace().b)["id"].(string)
	admin.ok("PUT", "/api/v1/imports/"+id+"/mapping", map[string]any{"space_key": "GONEGROUP", "groups": map[string]any{"readers": readers}})
	if status, out := admin.do("DELETE", "/api/v1/admin/groups/"+readers, nil); status >= 300 {
		t.Fatalf("%d %s", status, out)
	}
	if done := admin.carryOut(id); done["state"] != "done" {
		t.Fatalf("%+v", done)
	}
	space := spaceOfKey(t, e, "GONEGROUP")
	home := pageOfTitle(t, e, space, "Home")
	if e.count(`SELECT count(*) FROM space_grants WHERE space_id = $1 AND subject_id = $2`, space, readers) != 0 {
		t.Error("a group that no longer exists was given access to the space")
	}
	if e.count(`SELECT count(*) FROM page_restrictions WHERE page_id = $1 AND subject_id = $2`, home, readers) != 0 ||
		e.count(`SELECT count(*) FROM page_restrictions WHERE page_id = $1 AND kind = 'view' AND subject_id = $2`, home, admin.id) != 1 {
		t.Error("the page of a group that is gone is not closed to the importer alone")
	}
}

func TestAnUnknownOrMissingGroupCannotBeConfirmed(t *testing.T) {
	_, admin := confluenceSetup(t)
	readers := admin.ok("POST", "/api/v1/admin/groups", map[string]any{"name": "Readers"})["id"].(string)
	id := admin.confluenceRead(groupedSpace().b)["id"].(string)
	path := "/api/v1/imports/" + id + "/mapping"
	for name, groups := range map[string]map[string]any{
		"a group that is not in the backup": {"strangers": readers},
		"a group that does not exist here":  {"readers": "0190a1b2-0000-7000-8000-000000000000"},
		"a group without a name":            {"": readers},
	} {
		if status, out := admin.do("PUT", path, map[string]any{"groups": groups}); status != http.StatusBadRequest {
			t.Errorf("%s was taken: %d %s", name, status, out)
		}
	}
	if got := admin.ok("GET", path, nil); got["groups"] != nil {
		t.Fatalf("a refused choice was stored: %+v", got)
	}
}

func TestChoicesOfGroupsStayWhenOnlyTheKeyChangesAndGoWhenCleared(t *testing.T) {
	_, admin := confluenceSetup(t)
	readers := admin.ok("POST", "/api/v1/admin/groups", map[string]any{"name": "Readers"})["id"].(string)
	id := admin.confluenceRead(groupedSpace().b)["id"].(string)
	path := "/api/v1/imports/" + id + "/mapping"
	admin.ok("PUT", path, map[string]any{"groups": map[string]any{"readers": readers}})
	admin.ok("PUT", path, map[string]any{"space_key": "KEPTGROUP"})
	if got := admin.ok("GET", path, nil); got["groups"] == nil {
		t.Fatalf("a request that only changed the key wiped the groups: %+v", got)
	}
	admin.ok("PUT", path, map[string]any{"groups": map[string]any{}})
	if got := admin.ok("GET", path, nil); got["groups"] != nil {
		t.Fatalf("an empty set of groups should clear them: %+v", got)
	}
}
