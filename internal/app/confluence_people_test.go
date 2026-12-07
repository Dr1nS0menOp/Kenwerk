// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/identity"
)

// accountsOf is the list of accounts of the people step in the report of a run, by account.
func accountsOf(run map[string]any) map[string]map[string]any {
	report, _ := run["report"].(map[string]any)["confluence"].(map[string]any)
	out := map[string]map[string]any{}
	list, _ := report["accounts"].([]any)
	for _, a := range list {
		row := a.(map[string]any)
		out[row["account"].(string)] = row
	}
	return out
}

func TestThePeopleStepListsEachAccountWithWhatItTouches(t *testing.T) {
	_, admin := confluenceSetup(t)
	run := admin.confluenceRead(newSyntheticSpace().b)
	accounts := accountsOf(run)
	first, second := accounts["account-1"], accounts["account-2"]
	if len(accounts) != 2 || first == nil || second == nil {
		t.Fatalf("%+v", accounts)
	}
	if first["pages"] != 2.0 || first["comments"] != 1.0 || first["user_key"] != "key-1" || first["mapped"] != false {
		t.Fatalf("the first account: %+v", first)
	}
	if second["restrictions"] != 1.0 || second["comments"] != 1.0 {
		t.Fatalf("the second account: %+v", second)
	}
}

func TestOnlyActivePeopleCanBeMatchedToAnAccount(t *testing.T) {
	e, admin := confluenceSetup(t)
	gone := e.user("gone@example.com", identity.PermUseProduct)
	if _, err := e.app.Pool().Exec(context.Background(), `UPDATE users SET status = 'disabled' WHERE id = $1`, gone.id); err != nil {
		t.Fatal(err)
	}
	id := admin.confluenceRead(newSyntheticSpace().b)["id"].(string)
	path := "/api/v1/imports/" + id + "/mapping"
	for name, accounts := range map[string]map[string]any{
		"a person who is disabled":     {"account-1": gone.id},
		"a person who does not exist":  {"account-1": "0190a1b2-0000-7000-8000-000000000000"},
		"an account that is not there": {"nobody": admin.id},
		"an account without a name":    {"": admin.id},
	} {
		if status, out := admin.do("PUT", path, map[string]any{"accounts": accounts}); status != http.StatusBadRequest {
			t.Errorf("%s was taken: %d %s", name, status, out)
		}
	}
	if got := admin.ok("GET", path, nil); got["accounts"] != nil {
		t.Fatalf("a refused choice was stored: %+v", got)
	}
}

func TestAPersonMadeInactiveAfterTheMatchGetsNoRestrictionAndTheRunStillEnds(t *testing.T) {
	e, admin := confluenceSetup(t)
	member := e.user("leaver@example.com", identity.PermUseProduct)
	id := admin.confluenceRead(newSyntheticSpace().b)["id"].(string)
	admin.ok("PUT", "/api/v1/imports/"+id+"/mapping", map[string]any{"space_key": "LEAVERSYN", "accounts": map[string]any{"account-2": member.id}})
	if _, err := e.app.Pool().Exec(context.Background(), `UPDATE users SET status = 'disabled' WHERE id = $1`, member.id); err != nil {
		t.Fatal(err)
	}
	if done := admin.carryOut(id); done["state"] != "done" {
		t.Fatalf("%+v", done)
	}
	child := pageOfTitle(t, e, spaceOfKey(t, e, "LEAVERSYN"), "Child")
	if e.count(`SELECT count(*) FROM page_restrictions WHERE page_id = $1 AND subject_id = $2`, child, member.id) != 0 {
		t.Error("a restriction names a person who can no longer sign in")
	}
	if e.count(`SELECT count(*) FROM page_restrictions WHERE page_id = $1 AND kind = 'view' AND subject_id = $2`, child, admin.id) != 1 {
		t.Error("the page is not closed to the importer alone")
	}
}

func TestChoicesOfThePeopleStepStayWhenOnlyTheKeyChanges(t *testing.T) {
	e, admin := confluenceSetup(t)
	member := e.user("member@example.com", identity.PermUseProduct)
	id := admin.confluenceRead(newSyntheticSpace().b)["id"].(string)
	path := "/api/v1/imports/" + id + "/mapping"
	admin.ok("PUT", path, map[string]any{"accounts": map[string]any{"account-2": member.id}, "names": map[string]any{"account-1": "Ada L."}})
	admin.ok("PUT", path, map[string]any{"space_key": "KEPT"})
	got := admin.ok("GET", path, nil)
	accounts, _ := got["accounts"].(map[string]any)
	names, _ := got["names"].(map[string]any)
	if accounts["account-2"] != member.id || names["account-1"] != "Ada L." || got["space_key"] != "KEPT" {
		t.Fatalf("a request that only changed the key wiped the choices: %+v", got)
	}
	admin.ok("PUT", path, map[string]any{"names": map[string]any{}})
	if got := admin.ok("GET", path, nil); got["names"] != nil || got["accounts"] == nil {
		t.Fatalf("an empty set of names should clear the names alone: %+v", got)
	}
}

func TestThePeopleStepIsOnlyForTheMakerOfTheImport(t *testing.T) {
	e, admin := confluenceSetup(t)
	other := e.user("other@example.com", identity.AllGlobalPermissions...)
	id := admin.confluenceRead(newSyntheticSpace().b)["id"].(string)
	path := "/api/v1/imports/" + id + "/mapping"
	other.want(http.StatusNotFound, "GET", path, nil)
	other.want(http.StatusNotFound, "PUT", path, map[string]any{"names": map[string]any{"account-1": "Ada"}})
}

func TestAFinishedRunKeepsTheCountsOfThePeopleAndNotWhoTheyAre(t *testing.T) {
	e, admin := confluenceSetup(t)
	member := e.user("member@example.com", identity.PermUseProduct)
	id := admin.confluenceRead(newSyntheticSpace().b)["id"].(string)
	admin.ok("PUT", "/api/v1/imports/"+id+"/mapping", map[string]any{"space_key": "PEOPLESYN",
		"accounts": map[string]any{"account-2": member.id}, "names": map[string]any{"account-1": "Ada L."}})
	done := admin.carryOut(id)
	if done["state"] != "done" {
		t.Fatalf("%+v", done)
	}
	report := done["report"].(map[string]any)["confluence"].(map[string]any)
	if report["accounts"] != nil {
		t.Fatalf("the finished report still lists who the accounts are: %+v", report["accounts"])
	}
	people := report["people"].(map[string]any)
	if people["accounts"] != 2.0 || people["mapped"] != 1.0 || people["named"] != 1.0 || people["unmatched"] != 0.0 {
		t.Fatalf("%+v", people)
	}
	var stored string
	if err := e.app.Pool().QueryRow(context.Background(), `SELECT report::text FROM import_runs WHERE id = $1`, id).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{"account-1", "account-2", "key-1", "Ada L."} {
		if strings.Contains(stored, leak) {
			t.Errorf("the stored report of a finished run holds %q", leak)
		}
	}
}
