// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/alerts"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/health"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/mail"
)

// What needs a person reaches the administrators (spec 113). Failure paths first: without mail,
// within the cap, someone who is no longer an administrator, a burst just below its threshold;
// then what an alert says and to whom.

// runAlerts seals what waits and runs every rule once.
func runAlerts(t *testing.T, e *env) {
	t.Helper()
	ctx := context.Background()
	if err := e.app.SealAudit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := e.app.RunAlertsForTest(ctx); err != nil {
		t.Fatal(err)
	}
}

// queuedAlertsFor counts the alert mails in the queue per administrator.
func queuedAlertsFor(t *testing.T, e *env) map[string]int {
	t.Helper()
	rows, err := e.app.Pool().Query(context.Background(), "SELECT user_id FROM mail_queue WHERE kind = $1", mail.KindAlert)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		out[id.String()]++
	}
	return out
}

// raisedAlerts gives the details of the alerts audited, newest first.
func raisedAlerts(t *testing.T, e *env) []map[string]any {
	t.Helper()
	events, err := audit.List(context.Background(), e.app.Pool(), audit.Filter{Action: alerts.ActionRaised, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	out := make([]map[string]any, 0, len(events))
	for _, ev := range events {
		out = append(out, ev.Details)
	}
	return out
}

// recordMany writes n events of an action with a result, as an anonymous caller would cause them.
func recordMany(t *testing.T, e *env, n int, action, result string) {
	t.Helper()
	for i := range n {
		if err := audit.RecordStandalone(context.Background(), e.app.Pool(), audit.Event{ActorType: audit.ActorAnonymous,
			Action: action, ObjectType: "user", ObjectID: fmt.Sprint(i), Result: result}); err != nil {
			t.Fatal(err)
		}
	}
}

// failChainCheck records a daily check of the chain that failed, as the worker writes it.
func failChainCheck(t *testing.T, e *env) {
	t.Helper()
	if err := audit.RecordStandalone(context.Background(), e.app.Pool(), audit.Event{ActorType: audit.ActorSystem,
		ActorID: "worker", Action: "audit.verified", ObjectType: "audit_log", Result: audit.ResultFailure,
		Details: map[string]any{"ok": false}}); err != nil {
		t.Fatal(err)
	}
}

// makeAdministratorThroughAGroup gives a new group the right administrator and puts u in it.
func makeAdministratorThroughAGroup(t *testing.T, e *env, u *user) {
	t.Helper()
	g, err := e.app.Identity().CreateGroup(context.Background(), identity.SystemCaller("test"), identity.NewGroup{Name: "Operations"})
	if err != nil {
		t.Fatal(err)
	}
	e.sql(`INSERT INTO global_grants (subject_type, subject_id, permission) VALUES ('group', $1, 'administrator')`, g.ID)
	e.sql(`INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)`, g.ID, u.id)
}

func TestWithoutMailAnAlertIsAuditedAsNotMailedAndDoesNotWait(t *testing.T) {
	e := newEnv(t)
	admin(e)
	runAlerts(t, e) // the first run looks only forward
	failChainCheck(t, e)
	runAlerts(t, e)
	if got := queuedAlertsFor(t, e); len(got) != 0 {
		t.Fatalf("an alert was queued without mail: %v", got)
	}
	raised := raisedAlerts(t, e)
	if len(raised) != 1 || raised[0]["kind"] != alerts.KindChainFailed || raised[0]["mailed"] != false || raised[0]["recipients"] != float64(0) {
		t.Fatalf("the alert without mail: %v", raised)
	}
	// Mail now set up: the old alert does not follow.
	e.app.UseMailForTest()
	runAlerts(t, e)
	if got := queuedAlertsFor(t, e); len(got) != 0 {
		t.Fatalf("an alert of before mail was set up was mailed: %v", got)
	}
}

func TestASecondAlertWithinTheHourWaitsAndGoesAfterTheHour(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	e.app.UseMailForTest()
	runAlerts(t, e)
	failChainCheck(t, e)
	runAlerts(t, e)
	if got := queuedAlertsFor(t, e)[root.id]; got != 1 {
		t.Fatalf("the first failure mailed %d times", got)
	}
	failChainCheck(t, e)
	runAlerts(t, e)
	if got := queuedAlertsFor(t, e)[root.id]; got != 1 {
		t.Fatalf("a second failure within the hour mailed at once: %d", got)
	}
	e.sql("UPDATE alert_state SET told_at = told_at - interval '61 minutes' WHERE kind = $1", alerts.KindChainFailed)
	runAlerts(t, e)
	if got := queuedAlertsFor(t, e)[root.id]; got != 2 {
		t.Fatalf("the failure that waited was not mailed after the hour: %d", got)
	}
	runAlerts(t, e)
	if got := queuedAlertsFor(t, e)[root.id]; got != 2 {
		t.Fatalf("an alert was mailed twice: %d", got)
	}
}

func TestBurstsAlertAtTheirThresholdAndNotBelow(t *testing.T) {
	for _, c := range []struct {
		kind, action, result string
		threshold            int
	}{
		{alerts.KindFailedLogins, "auth.login", audit.ResultFailure, alerts.FailedLoginsBurst},
		{alerts.KindRefusals, "access.denied", audit.ResultDenied, alerts.RefusalsBurst},
	} {
		t.Run(c.kind, func(t *testing.T) {
			e := newEnv(t)
			admin(e)
			e.app.UseMailForTest()
			runAlerts(t, e)
			recordMany(t, e, c.threshold-1, c.action, c.result)
			// Successes and other results never count.
			recordMany(t, e, 5, c.action, audit.ResultSuccess)
			runAlerts(t, e)
			if raised := raisedAlerts(t, e); len(raised) != 0 {
				t.Fatalf("%d below the threshold alerted: %v", c.threshold-1, raised)
			}
			recordMany(t, e, 1, c.action, c.result)
			runAlerts(t, e)
			raised := raisedAlerts(t, e)
			if len(raised) != 1 || raised[0]["kind"] != c.kind || raised[0]["count"] != float64(c.threshold) || raised[0]["mailed"] != true {
				t.Fatalf("the burst at its threshold: %v", raised)
			}
			// The same burst is told once: what was told before does not count again.
			runAlerts(t, e)
			if raised := raisedAlerts(t, e); len(raised) != 1 {
				t.Fatalf("one burst was told twice: %v", raised)
			}
		})
	}
}

func TestWithoutMailOneBurstIsToldOnce(t *testing.T) {
	e := newEnv(t)
	admin(e)
	runAlerts(t, e)
	recordMany(t, e, alerts.FailedLoginsBurst, "auth.login", audit.ResultFailure)
	runAlerts(t, e)
	// No cap holds a second alert back without mail: only the time it was told does.
	runAlerts(t, e)
	if raised := raisedAlerts(t, e); len(raised) != 1 || raised[0]["mailed"] != false {
		t.Fatalf("one burst without mail: %v", raised)
	}
}

func TestFailedLoginsOutsideTheWindowDoNotAlert(t *testing.T) {
	e := newEnv(t)
	admin(e)
	runAlerts(t, e)
	before := time.Now().Add(-alerts.BurstWindow - time.Minute)
	for i := range alerts.FailedLoginsBurst {
		if err := audit.RecordStandalone(context.Background(), e.app.Pool(), audit.Event{OccurredAt: before,
			ActorType: audit.ActorAnonymous, Action: "auth.login", ObjectType: "user", ObjectID: fmt.Sprint(i),
			Result: audit.ResultFailure}); err != nil {
			t.Fatal(err)
		}
	}
	// The second factor counts with the password.
	recordMany(t, e, alerts.FailedLoginsBurst-1, "auth.login_mfa", audit.ResultFailure)
	runAlerts(t, e)
	if raised := raisedAlerts(t, e); len(raised) != 0 {
		t.Fatalf("failed logins before the window alerted: %v", raised)
	}
	recordMany(t, e, 1, "auth.login", audit.ResultFailure)
	runAlerts(t, e)
	if raised := raisedAlerts(t, e); len(raised) != 1 || raised[0]["count"] != float64(alerts.FailedLoginsBurst) {
		t.Fatalf("passwords and second factors count together: %v", raised)
	}
}

func TestTheFirstRunOfTheAlertsLooksOnlyForward(t *testing.T) {
	e := newEnv(t)
	admin(e)
	e.app.UseMailForTest()
	failChainCheck(t, e)
	e.sql(`INSERT INTO users (id, origin_instance_id, type, status, email, display_name)
		SELECT gen_random_uuid(), origin_instance_id, 'member', 'active', 'second@example.com', 'Second' FROM users LIMIT 1`)
	e.sql(`INSERT INTO global_grants (subject_type, subject_id, permission)
		SELECT 'user', id, 'administrator' FROM users WHERE email = 'second@example.com'`)
	runAlerts(t, e)
	if raised := raisedAlerts(t, e); len(raised) != 0 {
		t.Fatalf("the first run alerted about the past: %v", raised)
	}
}

func TestBecomingAnAdministratorThroughAGroupTellsEveryAdministratorTheActorIncluded(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	other := e.user("other-admin@example.com", identity.PermUseProduct, identity.PermAdministrator)
	member := e.user("member@example.com", identity.PermUseProduct)
	e.app.UseMailForTest()
	runAlerts(t, e)
	runAlerts(t, e)
	if raised := raisedAlerts(t, e); len(raised) != 0 {
		t.Fatalf("nothing changed, yet: %v", raised)
	}
	makeAdministratorThroughAGroup(t, e, member)
	runAlerts(t, e)
	raised := raisedAlerts(t, e)
	if len(raised) != 1 || raised[0]["kind"] != alerts.KindAdministratorAdded || raised[0]["count"] != float64(1) || raised[0]["recipients"] != float64(3) {
		t.Fatalf("the new administrator: %v", raised)
	}
	got := queuedAlertsFor(t, e)
	if got[root.id] != 1 || got[other.id] != 1 || got[member.id] != 1 {
		t.Fatalf("every administrator, the new one included, is told once: %v", got)
	}
	// Losing the right and getting it back is news again.
	e.sql("DELETE FROM group_members WHERE user_id = $1", member.id)
	e.sql("UPDATE alert_state SET told_at = told_at - interval '61 minutes'")
	runAlerts(t, e)
	e.sql(`INSERT INTO global_grants (subject_type, subject_id, permission) VALUES ('user', $1, 'administrator')`, member.id)
	runAlerts(t, e)
	if raised := raisedAlerts(t, e); len(raised) != 2 {
		t.Fatalf("regaining the right was not told: %v", raised)
	}
}

// A grant that the one rule does not honour, such as the grant of a disabled account, makes no
// administrator, so it is no news (D7).
func TestAGrantToADisabledAccountIsNoNewAdministrator(t *testing.T) {
	e := newEnv(t)
	admin(e)
	sleeper := e.user("sleeper@example.com", identity.PermUseProduct)
	e.sql("UPDATE users SET status = 'disabled' WHERE id = $1", sleeper.id)
	runAlerts(t, e)
	e.sql(`INSERT INTO global_grants (subject_type, subject_id, permission) VALUES ('user', $1, 'administrator')`, sleeper.id)
	runAlerts(t, e)
	if raised := raisedAlerts(t, e); len(raised) != 0 {
		t.Fatalf("a disabled account counted as an administrator: %v", raised)
	}
	e.sql("UPDATE users SET status = 'active' WHERE id = $1", sleeper.id)
	runAlerts(t, e)
	if raised := raisedAlerts(t, e); len(raised) != 1 || raised[0]["kind"] != alerts.KindAdministratorAdded {
		t.Fatalf("enabling the account made an administrator, unseen: %v", raised)
	}
}

func TestARecoveredAccessIsTold(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	e.app.UseMailForTest()
	runAlerts(t, e)
	space, _ := root.space("OPS")
	root.want(204, "POST", "/api/v1/admin/spaces/"+space+"/recover", map[string]any{"reason": "the team left"})
	runAlerts(t, e)
	raised := raisedAlerts(t, e)
	if len(raised) != 1 || raised[0]["kind"] != alerts.KindAccessRecovered || raised[0]["count"] != float64(1) {
		t.Fatalf("a recovered access: %v", raised)
	}
}

func TestAnAlertMailNamesNobodyAndSkipsWhoIsNoLongerAnAdministrator(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	gone := e.user("leaving-admin@example.com", identity.PermUseProduct, identity.PermAdministrator)
	e.app.UseMailForTest()
	runAlerts(t, e)
	makeAdministratorThroughAGroup(t, e, e.user("new-admin@example.com", identity.PermUseProduct))
	runAlerts(t, e)
	e.sql("DELETE FROM global_grants WHERE subject_type = 'user' AND subject_id = $1 AND permission = 'administrator'", gone.id)
	jobs := sealedAlertJobs(t, e)
	if len(jobs) != 3 {
		t.Fatalf("queued: %d", len(jobs))
	}
	for _, j := range jobs {
		r, err := e.app.RenderMailForTest(context.Background(), j)
		if err != nil {
			t.Fatal(err)
		}
		if j.UserID.String() == gone.id {
			if !r.Drop {
				t.Fatal("someone who is no longer an administrator got the alert")
			}
			continue
		}
		if r.Drop {
			t.Fatalf("an administrator got no alert: %+v", j)
		}
		checkAlertMailNamesNobody(t, r.Message, "new-admin@example.com", "Test new-admin", root.email, "Operations")
	}
}

// sealedAlertJobs reads the alert mails in the queue, and fails when the queue can read one.
func sealedAlertJobs(t *testing.T, e *env) []mail.Job {
	t.Helper()
	rows, err := e.app.Pool().Query(context.Background(), "SELECT id, user_id, sealed FROM mail_queue WHERE kind = $1", mail.KindAlert)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var jobs []mail.Job
	for rows.Next() {
		j := mail.Job{Kind: mail.KindAlert}
		if err := rows.Scan(&j.ID, &j.UserID, &j.Sealed); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(j.Sealed), alerts.KindAdministratorAdded) {
			t.Fatal("the queue can read the alert")
		}
		jobs = append(jobs, j)
	}
	return jobs
}

// checkAlertMailNamesNobody checks the mail about a new administrator: its subject and link, and
// none of the private words in it.
func checkAlertMailNamesNobody(t *testing.T, m mail.Message, private ...string) {
	t.Helper()
	if !strings.Contains(m.Subject, "A new administrator on") || !strings.Contains(m.Text, "/admin/audit?action=permission.global.granted") {
		t.Fatalf("the mail: %+v", m)
	}
	for _, word := range private {
		if strings.Contains(m.Subject+m.Text, word) {
			t.Fatalf("the mail names %q: %s", word, m.Text)
		}
	}
}

func TestAnAlertOfAKindThisReleaseDoesNotKnowIsDropped(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	e.app.UseMailForTest()
	body, err := json.Marshal(alerts.Mail{Kind: "from_a_newer_release", Count: 1})
	if err != nil {
		t.Fatal(err)
	}
	r, err := e.app.RenderAlertBodyForTest(context.Background(), uuid.MustParse(root.id), body)
	if err != nil || !r.Drop {
		t.Fatalf("an unknown kind: %+v %v", r, err)
	}
}

// The daily check reaches System health: a failure needs a person now, outranks everything else
// on the audit line, and a pass clears it (D11).
func TestAFailedChainCheckIsAProblemOnSystemHealthUntilACheckPasses(t *testing.T) {
	e := newEnv(t)
	admin(e)
	auditLine := func() health.Check {
		t.Helper()
		if err := e.app.SealAudit(context.Background()); err != nil {
			t.Fatal(err)
		}
		facts, err := e.app.ReadFreshHealthFacts(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range health.Evaluate(facts) {
			if c.Name == "audit" {
				return c
			}
		}
		t.Fatal("no audit line")
		return health.Check{}
	}
	if c := auditLine(); c.Code != "audit_ok" {
		t.Fatalf("before any check: %+v", c)
	}
	failChainCheck(t, e)
	if c := auditLine(); c.State != health.Problem || c.Code != "chain_failed" {
		t.Fatalf("after a failed check: %+v", c)
	}
	if err := e.app.VerifyAuditForTest(context.Background()); err != nil {
		t.Fatal(err)
	}
	if c := auditLine(); c.Code != "audit_ok" {
		t.Fatalf("after a check that passed: %+v", c)
	}
}
