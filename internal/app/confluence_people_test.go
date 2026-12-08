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

func TestAUserAccountNobodyMatchedLeavesItsPageClosedToTheImporterAlone(t *testing.T) {
	e, admin := confluenceSetup(t)
	s := newSyntheticSpace()
	s.b.Restrict(s.home, "View", "key-1", "")
	run := admin.confluenceRead(s.b)
	id := run["id"].(string)
	if accountsOf(run)["account-1"]["restrictions"] != 1.0 || accountsOf(run)["account-1"]["mapped"] != false {
		t.Fatalf("%+v", accountsOf(run)["account-1"])
	}
	admin.ok("PUT", "/api/v1/imports/"+id+"/mapping", map[string]any{"space_key": "USERCLOSED"})
	if done := admin.carryOut(id); done["state"] != "done" {
		t.Fatalf("%+v", done)
	}
	home := pageOfTitle(t, e, spaceOfKey(t, e, "USERCLOSED"), "Home")
	if e.count(`SELECT count(*) FROM page_restrictions WHERE page_id = $1 AND kind = 'view' AND subject_id = $2`, home, admin.id) != 1 ||
		e.count(`SELECT count(*) FROM page_restrictions WHERE page_id = $1 AND subject_id <> $2`, home, admin.id) != 0 {
		t.Error("the page of an account nobody matched is not closed to the importer alone")
	}
}

func TestAnAccountKnownByItsUsernameAloneIsMatchedAndKeepsItsPagesAndRestrictions(t *testing.T) {
	e, admin := confluenceSetup(t)
	member := e.user("ada@example.com", identity.PermUseProduct)
	s := newSyntheticSpace()
	s.b.PersonNamed("key-3", "ada.l", "")
	own := s.b.Page("Ada page", s.home, 7, "key-3", "<p>by hand</p>")
	s.b.Restrict(own, "View", "ada.l", "")
	run := admin.confluenceRead(s.b)
	id := run["id"].(string)
	if row := accountsOf(run)["ada.l"]; row == nil || row["user_key"] != "key-3" || row["pages"] != 1.0 || row["restrictions"] != 1.0 {
		t.Fatalf("the account with a username and no account id is not listed once, with its pages and restrictions: %+v", accountsOf(run))
	}
	admin.ok("PUT", "/api/v1/imports/"+id+"/mapping", map[string]any{"space_key": "BYNAME", "accounts": map[string]any{"ada.l": member.id}})
	if done := admin.carryOut(id); done["state"] != "done" {
		t.Fatalf("%+v", done)
	}
	page := pageOfTitle(t, e, spaceOfKey(t, e, "BYNAME"), "Ada page")
	if e.count(`SELECT count(*) FROM page_versions WHERE page_id = $1 AND author_id = $2`, page, member.id) != 1 {
		t.Error("the page is not by the person the username was matched to")
	}
	if e.count(`SELECT count(*) FROM page_restrictions WHERE page_id = $1 AND kind = 'view' AND subject_id = $2`, page, member.id) != 1 {
		t.Error("the restriction that names the username is not on the person it was matched to")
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
	stored := storedReport(t, e, id)
	for _, leak := range []string{"account-1", "account-2", "key-1", "Ada L."} {
		if strings.Contains(stored, leak) {
			t.Errorf("the stored report of a finished run holds %q", leak)
		}
	}
	if got := storedChoices(t, e, id); got != "{}" {
		t.Errorf("a finished run keeps the choices that name the accounts: %s", got)
	}
}

// storedReport is the report of a run as the table keeps it.
func storedReport(t *testing.T, e *env, id string) string {
	t.Helper()
	var stored string
	if err := e.app.Pool().QueryRow(context.Background(), `SELECT report::text FROM import_runs WHERE id = $1`, id).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	return stored
}

// storedChoices is what the run keeps of the choices of the people step.
func storedChoices(t *testing.T, e *env, id string) string {
	t.Helper()
	var stored string
	if err := e.app.Pool().QueryRow(context.Background(), `SELECT people_map::text FROM import_runs WHERE id = $1`, id).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	return stored
}

func TestTheChoicesOfARunThatStoppedStayToGoOnAndThoseOfAnAbandonedRunGo(t *testing.T) {
	e, admin := confluenceSetup(t)
	member := e.user("member@example.com", identity.PermUseProduct)
	choose := map[string]any{"accounts": map[string]any{"account-2": member.id}, "names": map[string]any{"account-1": "Ada L."}}

	failed := admin.confluenceRead(newSyntheticSpace().b)["id"].(string)
	admin.space("TAKEN")
	admin.ok("PUT", "/api/v1/imports/"+failed+"/mapping", map[string]any{"space_key": "TAKEN", "accounts": choose["accounts"]})
	if run := admin.carryOut(failed); run["state"] != "failed" {
		t.Fatalf("%+v", run)
	}
	if got := storedChoices(t, e, failed); !strings.Contains(got, "account-2") {
		t.Errorf("a run that failed lost its choices, so it cannot go on: %s", got)
	}

	abandoned := admin.confluenceRead(newSyntheticSpace().b)["id"].(string)
	admin.ok("PUT", "/api/v1/imports/"+abandoned+"/mapping", choose)
	if _, err := e.app.Pool().Exec(context.Background(), `UPDATE import_runs SET finished_at = now() - interval '3 days' WHERE id = $1`, abandoned); err != nil {
		t.Fatal(err)
	}
	if err := e.app.Exchange().PurgeImports(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := storedChoices(t, e, abandoned); got != "{}" {
		t.Errorf("an abandoned run keeps the choices that name the accounts: %s", got)
	}
	report := storedReport(t, e, abandoned)
	for _, leak := range []string{"account-1", "account-2", "key-1"} {
		if strings.Contains(report, leak) {
			t.Errorf("an abandoned run keeps the list of accounts: %q", leak)
		}
	}
}

func TestWhoTheAccountsAreIsKeptOutOfJobsAndAwayFromWhoMayNotReadIt(t *testing.T) {
	e, admin := confluenceSetup(t)
	id := admin.confluenceRead(newSyntheticSpace().b)["id"].(string)
	if n := e.count(`SELECT count(*) FROM jobs WHERE result::text LIKE '%account-1%' OR result::text LIKE '%key-2%'`); n != 0 {
		t.Fatalf("%d jobs keep who the accounts of a backup are in their result", n)
	}
	path := "/api/v1/imports/" + id
	if len(accountsOf(admin.ok("GET", path, nil))) != 2 {
		t.Fatal("the administrator who made the run does not read its accounts")
	}
	readsContent := e.tokenWith(admin, []string{"content:read"}, "")
	readsAdministration := e.tokenWith(admin, []string{"content:read", "admin:read"}, "")
	for token, want := range map[string]int{readsContent: 0, readsAdministration: 2} {
		status, out := e.bearer("GET", path, token, "")
		if status != http.StatusOK || strings.Count(out, `"user_key"`) != want {
			t.Errorf("a token reads %d accounts, want %d: %d %s", strings.Count(out, `"user_key"`), want, status, out)
		}
	}
	// A person who was an administrator when the run was made and is none now reads counts only.
	if _, err := e.app.Pool().Exec(context.Background(),
		`DELETE FROM global_grants WHERE subject_type = 'user' AND subject_id = $1 AND permission <> $2`, admin.id, identity.PermUseProduct); err != nil {
		t.Fatal(err)
	}
	later := admin.ok("GET", path, nil)
	if len(accountsOf(later)) != 0 || later["report"].(map[string]any)["confluence"].(map[string]any)["people"].(map[string]any)["accounts"] != 2.0 {
		t.Fatalf("a person who is no administrator now reads who the accounts are: %+v", later)
	}
}
