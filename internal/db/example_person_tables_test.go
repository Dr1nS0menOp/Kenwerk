// SPDX-License-Identifier: Apache-2.0

package db_test

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kenwerk/kenwerk/internal/testutil"
)

// Spec 104: the database refuses example people every way in. A table that points at a person
// holds either a credential or a way in, which needs a trigger that refuses an example person,
// or it holds neither, which needs a reason written here. A new table that is on neither list
// fails the test below, so a later wave cannot forget the trigger, as MC4b did for
// assistant_grants.

// guardTriggerPrefix starts the name of every function that keeps an example person out.
const guardTriggerPrefix = "example_person_"

// guardedTables hold a credential or a way in. The value is the trigger function that guards the
// table: example_person_refused refuses the row, example_person_no_mail leaves it out.
var guardedTables = map[string]string{
	"api_tokens":            "example_person_refused",
	"assistant_grants":      "example_person_refused",
	"auth_challenges":       "example_person_refused",
	"group_members":         "example_person_refused",
	"known_devices":         "example_person_refused",
	"office_tokens":         "example_person_refused",
	"local_credentials":     "example_person_refused",
	"pending_actions":       "example_person_refused",
	"recovery_codes":        "example_person_refused",
	"sessions":              "example_person_refused",
	"signing_confirmations": "example_person_refused",
	"tool_accounts":         "example_person_refused",
	"totp_credentials":      "example_person_refused",
	"user_identities":       "example_person_refused",
	"webauthn_credentials":  "example_person_refused",
	// Mail never reaches an example person; the row is left out rather than refused.
	"mail_queue": "example_person_no_mail",
}

// Why a table that points at a person is no way in. Most tables only record what a person did,
// chose or was given.
const (
	recordsThePerson = "a record of what the person did, chose or was given; it lets nobody act as them"
	administration   = "a request or a registration of an administrator; it lets nobody act as another person"
)

// notAWayIn holds the tables that point at a person and hold no credential and no way in.
var notAWayIn = map[string]string{
	"whiteboard_locks":         "who is editing a whiteboard; its token saves only together with the person's own sign-in",
	"absences":                 recordsThePerson,
	"ai_acceptances":           recordsThePerson,
	"ai_requests":              recordsThePerson,
	"alert_administrators":     "who the alerts last saw holding administrator (spec 113); it grants nothing",
	"access_requests":          recordsThePerson,
	"approval_answers":         recordsThePerson,
	"approval_subscriptions":   recordsThePerson,
	"assistant_clients":        administration,
	"automation_rules":         "a rule runs as its owner or as a service account an administrator lent; the owner signs in as themselves",
	"backup_requests":          administration,
	"backup_schedule_requests": administration,
	"comment_seen":             recordsThePerson,
	"drafts":                   recordsThePerson,
	"favourites":               recordsThePerson,
	"follows":                  recordsThePerson,
	"group_owners":             "owning a group lets a person change its members, not sign in",
	"invitation_requests":      recordsThePerson,
	"login_history":            recordsThePerson,
	"notifications":            recordsThePerson,
	"page_mentions":            recordsThePerson,
	"page_presence":            recordsThePerson,
	"page_version_authors":     recordsThePerson,
	"page_view_people":         recordsThePerson,
	"reactions":                recordsThePerson,
	"read_confirmations":       recordsThePerson,
	"read_joins":               recordsThePerson,
	"recent_pages":             recordsThePerson,
	"saved_blocks":             recordsThePerson,
	"scheduled_publications":   recordsThePerson,
	"signatures":               "an immutable record of a signature (DOC-770); it needs a signing step in a session to be made",
	"signing_rights":           "the right to sign, given by an administrator; signing still needs a session and a fresh confirmation",
	"space_approvers":          recordsThePerson,
	"space_favourites":         recordsThePerson,
	"space_owners":             recordsThePerson,
	"template_favourites":      recordsThePerson,
	"template_uses":            recordsThePerson,
	"user_preferences":         recordsThePerson,
	"user_profiles":            recordsThePerson,
	"watches":                  recordsThePerson,
	"webhook_endpoints":        "an address that receives events; its owner is shown, nobody acts through it",
	"workflow_answers":         recordsThePerson,
	"workflow_review_comments": recordsThePerson,
	"workflow_reviewers":       recordsThePerson,
}

// tableGuards maps each table that points at a person to the example-person trigger functions
// on it. Tables that point at a person are those with a foreign key to users or a user_id column.
type tableGuards map[string][]string

// problemsWith lists what is wrong between the tables found and the two lists: a table on
// neither, a guarded table without its trigger, an exempt table that has one, a table on both
// lists, and an entry for a table that does not exist.
func problemsWith(found tableGuards, guarded, exempt map[string]string) []string {
	var problems []string
	for table, functions := range found {
		if problem := problemOf(table, functions, guarded, exempt); problem != "" {
			problems = append(problems, problem)
		}
	}
	problems = append(problems, strayEntries("guardedTables", guarded, found)...)
	problems = append(problems, strayEntries("notAWayIn", exempt, found)...)
	sort.Strings(problems)
	return problems
}

// problemOf says what is wrong with one table found, or nothing.
func problemOf(table string, functions []string, guarded, exempt map[string]string) string {
	want, isGuarded := guarded[table]
	_, isExempt := exempt[table]
	switch {
	case isGuarded && isExempt:
		return table + " is on both lists"
	case isGuarded && !slices.Contains(functions, want):
		return fmt.Sprintf("%s holds a credential or a way in and lacks its trigger %s", table, want)
	case isExempt && len(functions) > 0:
		return table + " is listed as no way in but has a trigger: move it to guardedTables"
	case !isGuarded && !isExempt:
		return table + " points at a person and is on neither list: add it to guardedTables with a trigger " +
			"(migration with example_person_refused) when it holds a credential or a way in, else to notAWayIn with the reason"
	}
	return ""
}

// strayEntries names the entries of a list that match no table found.
func strayEntries(list string, entries map[string]string, found tableGuards) []string {
	var problems []string
	for table := range entries {
		if _, ok := found[table]; !ok {
			problems = append(problems, list+" names "+table+", which no table that points at a person matches")
		}
	}
	return problems
}
func TestProblemsWithNamesEveryKindOfMistake(t *testing.T) {
	found := tableGuards{
		"sessions":      {"example_person_refused"},
		"new_tokens":    nil,
		"unguarded":     nil,
		"wrongly_free":  {"example_person_refused"},
		"fine":          nil,
		"doubled":       nil,
		"wrong_trigger": {"example_person_no_mail"},
	}
	guarded := map[string]string{"sessions": "example_person_refused", "unguarded": "example_person_refused",
		"doubled": "example_person_refused", "gone": "example_person_refused", "wrong_trigger": "example_person_refused"}
	exempt := map[string]string{"wrongly_free": "x", "fine": "x", "doubled": "x", "vanished": "x"}
	got := strings.Join(problemsWith(found, guarded, exempt), "\n")
	for _, want := range []string{
		"doubled is on both lists",
		"new_tokens points at a person and is on neither list",
		"unguarded holds a credential or a way in and lacks its trigger example_person_refused",
		"wrong_trigger holds a credential or a way in and lacks its trigger example_person_refused",
		"wrongly_free is listed as no way in but has a trigger",
		"guardedTables names gone",
		"notAWayIn names vanished",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "fine") || strings.Contains(got, "sessions") {
		t.Errorf("a table that is in order was named:\n%s", got)
	}
}

// tablesPointingAtPeople reads, from the catalog of a migrated database, every table that has a
// foreign key to users or a user_id column, with the example-person triggers on it.
func tablesPointingAtPeople(t *testing.T, pool *pgxpool.Pool) tableGuards {
	t.Helper()
	rows, err := pool.Query(context.Background(), `
		SELECT c.relnamespace::regnamespace::text, c.relname,
		       coalesce(array_agg(p.proname) FILTER (WHERE p.proname LIKE $1), ARRAY[]::text[])
		FROM pg_class c
		LEFT JOIN pg_trigger g ON g.tgrelid = c.oid AND NOT g.tgisinternal
		LEFT JOIN pg_proc p ON p.oid = g.tgfoid
		WHERE c.relkind IN ('r', 'p')
		  AND c.relnamespace::regnamespace::text NOT LIKE 'pg\_%' AND c.relnamespace::regnamespace::text <> 'information_schema'
		  AND (EXISTS (SELECT 1 FROM pg_constraint k WHERE k.conrelid = c.oid AND k.contype = 'f' AND k.confrelid = 'users'::regclass)
		       OR EXISTS (SELECT 1 FROM pg_attribute a WHERE a.attrelid = c.oid AND a.attname = 'user_id' AND a.attnum > 0 AND NOT a.attisdropped))
		GROUP BY c.oid, c.relnamespace, c.relname`, guardTriggerPrefix+"%")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	found := tableGuards{}
	for rows.Next() {
		var schema, table string
		var functions []string
		if err := rows.Scan(&schema, &table, &functions); err != nil {
			t.Fatal(err)
		}
		if schema != "public" {
			table = schema + "." + table
		}
		found[table] = functions
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return found
}

// Every table of a migrated database that has a foreign key to users or a user_id column, which
// is where a credential or a way in for a person would sit, is on one of the two lists.
func TestEveryTablePointingAtAPersonIsGuardedOrExplained(t *testing.T) {
	found := tablesPointingAtPeople(t, testutil.InstalledDatabase(t).Pool)
	if len(found) < len(guardedTables) {
		t.Fatalf("the catalog gave %d tables that point at a person, fewer than the %d that are guarded", len(found), len(guardedTables))
	}
	for _, problem := range problemsWith(found, guardedTables, notAWayIn) {
		t.Error(problem)
	}
}
