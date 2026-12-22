// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/virusscan/virusscantest"
)

// What the rules of wave AT2 (spec 127) never do: tell someone about a page or file that the
// rule's account may not see or that they may not see, or let a name out in a value, a run log or
// a mail. The failing paths come first.

// handle gives the automation consumer one event, as the stream does, with the id given.
func (e *env) handle(id uuid.UUID, eventType string, payload map[string]any) {
	e.t.Helper()
	message, err := json.Marshal(map[string]any{"id": id, "type": eventType, "payload": payload})
	if err != nil {
		e.t.Fatal(err)
	}
	if err := e.app.Automation().Handle(context.Background(), message); err != nil {
		e.t.Fatal(err)
	}
}

// runsOf is the run log of a rule as its reader gets it, as text.
func runsOf(u *user, rule string) string {
	u.e.t.Helper()
	return u.want(200, "GET", "/api/v1/rules/"+rule+"/runs", nil)
}

// wantNothingSaid fails when the rules told u anything, or when the run log names one of names.
func wantNothingSaid(u, reader *user, rule string, names ...string) {
	u.e.t.Helper()
	if got := u.e.ruleTexts(u.id); len(got) != 0 {
		u.e.t.Fatalf("%s was told: %v", u.email, got)
	}
	log := runsOf(reader, rule)
	for _, name := range names {
		if strings.Contains(log, name) {
			u.e.t.Fatalf("the run log names %q: %s", name, log)
		}
	}
}

// refused uploads the EICAR file to a page as u and lets the scanner refuse it.
func (s *scannerSetup) refused(u *user, page, name string) {
	s.t.Helper()
	u.file(page, name, string(virusscantest.EICAR()))
	s.scan()
	s.settle()
}

func scanRejectedRule(to, target, text string) map[string]any {
	action := map[string]any{"type": "notify", "to": to, "text": text}
	if target != "" {
		action["target_id"] = target
	}
	return map[string]any{"trigger": map[string]any{"kind": "attachment.scan_rejected"}, "actions": []map[string]any{action}}
}

func TestARefusedFileIsNotNamedToARuleWhoseAccountMayNotSeeItsPage(t *testing.T) {
	s := newScannerSetup(t, withScanner(virusscantest.NewClamd(t).Address))
	outsider := s.user("outsider@example.com", identity.PermUseProduct)
	rule := s.owner.rule(s.space, "Refused", scanRejectedRule("user", s.admin.id, "{attachment.name} on {page.title}"))
	s.sql("UPDATE automation_rules SET account_id = $2 WHERE id = $1", rule, outsider.id)

	s.refused(s.owner, s.page, "invoice.pdf")

	run := lastRun(s.owner, rule)
	if run["report"] != "not_visible" {
		t.Fatalf("run %v", run)
	}
	// The reader of the log may see the page, so its title is there; the file is not.
	wantNothingSaid(s.admin, s.owner, rule, "invoice.pdf")
}

func TestARefusedFileIsNotNamedToARecipientWhoMayNotSeeItsPage(t *testing.T) {
	s := newScannerSetup(t, withScanner(virusscantest.NewClamd(t).Address))
	reader := s.user("reader@example.com", identity.PermUseProduct)
	s.owner.grant(s.space, "user", reader.id, "viewer")
	s.owner.restrict(s.page, "view", s.owner.id)
	rule := s.owner.rule(s.space, "Refused", scanRejectedRule("user", reader.id, "{attachment.name} on {page.title}"))

	s.refused(s.owner, s.page, "invoice.pdf")

	wantNothingSaid(reader, s.owner, rule, "invoice.pdf")
	if lastRun(s.owner, rule)["state"] == "queued" {
		t.Fatal("the run never ended")
	}
}

// A reader of a controlled page reads the approved version, so a file of the working version is
// not theirs to hear of, with or without its name in the words.
func TestARefusedFileOfAWorkingVersionIsNotNamedToAReader(t *testing.T) {
	for _, text := range []string{"{attachment.name} on {page.title}", "A file was refused."} {
		t.Run(text, func(t *testing.T) {
			e := newEnvWith(t, withScanner(virusscantest.NewClamd(t).Address))
			w := newControlWorld(e, "ATS")
			setScanning(admin(e), true)
			page := w.controlled("Procedure", "approved words")
			w.approve(page)
			rule := w.admin.rule(w.space, "Refused", scanRejectedRule("user", w.reader.id, text))
			s := &scannerSetup{env: e, admin: w.admin, owner: w.admin, space: w.space, page: page}

			s.refused(w.author, page, "secretdraft.pdf")

			wantNothingSaid(w.reader, w.admin, rule, "secretdraft.pdf")
			wantStep(w.admin, rule, "skipped:nobody_may_hear")
		})
	}
}

// Every version of a controlled page that a reader cannot see is out of reach of a rule whose
// account is that reader, too.
func TestARuleWhoseAccountReadsTheApprovedVersionHearsNothingOfAWorkingFile(t *testing.T) {
	// Words with no value in them are held back by what the account sees of the file alone.
	for _, text := range []string{"{attachment.name}", "A file was refused."} {
		t.Run(text, func(t *testing.T) {
			e := newEnvWith(t, withScanner(virusscantest.NewClamd(t).Address))
			w := newControlWorld(e, "ATR")
			setScanning(admin(e), true)
			page := w.controlled("Procedure", "approved words")
			w.approve(page)
			rule := w.admin.rule(w.space, "Refused", scanRejectedRule("user", w.author.id, text))
			e.sql("UPDATE automation_rules SET account_id = $2 WHERE id = $1", rule, w.reader.id)
			s := &scannerSetup{env: e, admin: w.admin, owner: w.admin, space: w.space, page: page}

			s.refused(w.author, page, "secretdraft.pdf")

			wantNothingSaid(w.author, w.admin, rule, "secretdraft.pdf")
		})
	}
}

// A reader of a controlled page gets the approved version of a file, and nothing of the next.
func TestANewVersionOfAPinnedFileIsNotToldToAReader(t *testing.T) {
	e := newEnv(t)
	w := newControlWorld(e, "ATV")
	page, _ := w.approvedWithFile("Procedure")
	e.settle()
	rule := w.admin.rule(w.space, "Changed", tell("attachment.added", w.reader.id, "A file changed"))

	w.author.file(page, "form.txt", "other words")
	e.settle()

	if got := e.ruleTexts(w.reader.id); len(got) != 0 {
		t.Fatalf("the reader was told %q", got)
	}
	wantStep(w.admin, rule, "skipped:nobody_may_hear")
}
func TestTheFindingOfTheScannerNeverReachesARule(t *testing.T) {
	s := newScannerSetup(t, withScanner(virusscantest.NewClamd(t).Address))
	reader := s.user("reader@example.com", identity.PermUseProduct)
	s.owner.grant(s.space, "user", reader.id, "viewer")
	rule := s.owner.rule(s.space, "Refused", scanRejectedRule("user", reader.id, "{attachment.name} on {page.title}"))

	s.refused(s.owner, s.page, "invoice.pdf")

	said := s.ruleTexts(reader.id)
	if len(said) != 1 || said[0] != "invoice.pdf on Report" {
		t.Fatalf("the reader was told %q", said)
	}
	var everywhere string
	if err := s.app.Pool().QueryRow(context.Background(), `SELECT
		COALESCE((SELECT string_agg(data::text, ' ') FROM notifications), '') ||
		COALESCE((SELECT string_agg(context::text || COALESCE(report, '') || COALESCE(steps::text, ''), ' ') FROM automation_runs), '') ||
		COALESCE((SELECT string_agg(payload::text, ' ') FROM outbox_events), '')`).Scan(&everywhere); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(everywhere, virusscantest.EICARFinding) {
		t.Fatalf("the finding left the scanner: %s", everywhere)
	}
	if strings.Contains(runsOf(s.owner, rule), virusscantest.EICARFinding) {
		t.Fatal("the run log holds the finding")
	}
}

func TestOneRefusedFileStartsARuleOnceThoughTheEventArrivesTwice(t *testing.T) {
	s := newScannerSetup(t, withScanner(virusscantest.NewClamd(t).Address))
	rule := s.owner.rule(s.space, "Refused", scanRejectedRule("owner", "", "refused"))
	s.owner.file(s.page, "invoice.pdf", string(virusscantest.EICAR()))
	s.scan()
	var event uuid.UUID
	var raw []byte
	if err := s.app.Pool().QueryRow(context.Background(),
		"SELECT id, payload FROM outbox_events WHERE type = 'attachment.scan_rejected'").Scan(&event, &raw); err != nil {
		t.Fatal(err)
	}
	payload := map[string]any{}
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatal(err)
	}

	s.handle(event, "attachment.scan_rejected", payload)
	s.handle(event, "attachment.scan_rejected", payload)
	s.settle()

	if got := s.count("SELECT count(*) FROM automation_runs WHERE rule_id = $1", rule); got != 1 {
		t.Fatalf("%d runs for one refusal", got)
	}
}

// enabledInstanceRule makes a rule of the instance that is switched on.
func (u *user) enabledInstanceRule(name string, definition map[string]any) string {
	u.e.t.Helper()
	return u.ok("POST", "/api/v1/admin/rules", ruleBody(name, true, definition))["id"].(string)
}

func welcome(trigger, text string) map[string]any {
	return map[string]any{"trigger": map[string]any{"kind": trigger},
		"actions": []map[string]any{{"type": "notify", "to": "person", "text": text}}}
}

func TestThePersonRecipientIsThePersonOfTheTriggerAndNobodyElse(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	newcomer := e.user("newcomer@example.com", identity.PermUseProduct)
	other := e.user("other@example.com", identity.PermUseProduct)
	group := root.ok("POST", "/api/v1/admin/groups", map[string]any{"name": "Team"})["id"].(string)
	root.enabledInstanceRule("Welcome", welcome("group.member_added", "Welcome {person.name}"))

	root.want(204, "PUT", "/api/v1/admin/groups/"+group+"/members/"+newcomer.id, nil)
	e.settle()

	if got := e.ruleTexts(newcomer.id); len(got) != 1 || got[0] != "Welcome Test newcomer@example.com" {
		t.Fatalf("the newcomer was told %q", got)
	}
	for _, u := range []*user{root, other} {
		if got := e.ruleTexts(u.id); len(got) != 0 {
			t.Fatalf("%s was told %q", u.email, got)
		}
	}
}

// An event of a release before this one names no person. It tells nobody, and never someone else.
func TestAGroupEventWithoutAPersonTellsNobody(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	group := root.ok("POST", "/api/v1/admin/groups", map[string]any{"name": "Team"})["id"].(string)
	rule := root.enabledInstanceRule("Welcome", welcome("group.member_added", "Welcome"))

	e.handle(uuid.New(), "group.member_added", map[string]any{"object_id": group})
	e.settle()

	if got := e.count("SELECT count(*) FROM notifications WHERE type = 'rule'"); got != 0 {
		t.Fatalf("%d messages: %s", got, runsOf(root, rule))
	}
}

func TestThePersonRecipientWhoMayNotSeeThePageIsNotTold(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, page := ruleTeam(t, e)
	outsider := e.user("outsider@example.com", identity.PermUseProduct)
	rule := owner.rule(space, "New owner", welcome("page.owner_changed", "{page.title} is yours"))

	e.handle(uuid.New(), "page.owner_changed", map[string]any{"page_id": page, "space_id": space,
		"actor_id": reader.id, "owner_id": outsider.id})
	e.settle()

	wantStep(owner, rule, "skipped:nobody_may_hear")
	wantNothingSaid(outsider, owner, rule)
}

func TestOnlyATriggerWithAPersonOffersThePersonRecipientToAMessage(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	problems := func(definition map[string]any) []string {
		out := []string{}
		for _, p := range owner.ok("POST", "/api/v1/spaces/"+space+"/rules/check", checkBody(definition))["problems"].([]any) {
			out = append(out, p.(map[string]any)["code"].(string))
		}
		return out
	}
	for _, trigger := range []string{"page.owner_changed", "task.created", "person.mentioned"} {
		if got := problems(welcome(trigger, "hello")); len(got) != 0 {
			t.Errorf("%s: %v", trigger, got)
		}
	}
	if got := problems(welcome("page.commented", "hello")); len(got) == 0 {
		t.Error("a comment names no person")
	}
	task := welcome("task.created", "hello")
	task["actions"] = []map[string]any{{"type": "assign_task", "to": "person", "text": "hello"}}
	if got := problems(task); len(got) == 0 {
		t.Error("only a message goes to the person")
	}
}
