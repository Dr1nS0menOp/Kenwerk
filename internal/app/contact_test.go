// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/contact"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/mail"
)

// The way to reach the administrators (spec 107). Refusals first: signed out, the form off, mail
// not set up, a flood, a message that may not be stored; then what a send and a change do.

const (
	contactRoute      = "/api/v1/contact"
	contactAdminRoute = "/api/v1/admin/contact"
	contactWords      = "The wiki shows an error when I open the plan."
)

func send(text string) map[string]any { return map[string]any{"text": text} }

// helpDesk is a message of the administrators with one mail link.
func helpDesk() map[string]any {
	return map[string]any{"type": "doc", "content": []any{map[string]any{"type": "paragraph", "content": []any{
		map[string]any{"type": "text", "text": "Write to "},
		map[string]any{"type": "text", "text": "the help desk", "marks": []any{map[string]any{"type": "link",
			"attrs": map[string]any{"href": "mailto:help@example.org"}}}},
	}}}}
}

func contactPage(message any, formOn bool) map[string]any {
	return map[string]any{"message": message, "form_enabled": formOn}
}

// queuedContactMail counts the messages for the administrators in the queue.
func queuedContactMail(e *env) int {
	return e.count("SELECT count(*) FROM mail_queue WHERE kind = $1", mail.KindContact)
}

// assertNothingSent fails when a message was queued or a send audited.
func assertNothingSent(t *testing.T, e *env) {
	t.Helper()
	if n := queuedContactMail(e); n != 0 {
		t.Fatalf("%d messages were queued", n)
	}
	if n := e.auditActions(contact.ActionSent); n != 0 {
		t.Fatalf("%d sends were audited", n)
	}
}

func TestASignedOutPersonCannotReachTheContactPage(t *testing.T) {
	e := newEnv(t)
	admin(e)
	e.app.UseMailForTest()
	c := e.client()
	for _, call := range []struct{ method, path, body string }{
		{"GET", contactRoute, ""},
		{"POST", contactRoute, `{"text":"hello"}`},
		{"GET", contactAdminRoute, ""},
		{"PUT", contactAdminRoute, `{"message":null,"form_enabled":true}`},
	} {
		if resp, out := e.do(c, call.method, call.path, call.body); resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s %s signed out: %d %s", call.method, call.path, resp.StatusCode, out)
		}
	}
	assertNothingSent(t, e)
}

func TestASendWhileTheFormIsOffIsRefused(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	member := e.user("member@example.com", identity.PermUseProduct)
	e.app.UseMailForTest()
	root.ok("PUT", contactAdminRoute, contactPage(helpDesk(), false))
	if got := member.ok("GET", contactRoute, nil); got["form_enabled"] != false || got["message"] == nil {
		t.Fatalf("the page of a form that is off: %v", got)
	}
	mailRefusal(t, member, http.StatusConflict, "POST", contactRoute, send(contactWords), contact.CodeFormOff)
	assertNothingSent(t, e)
}

func TestASendWhileMailIsNotSetUpIsRefused(t *testing.T) {
	e := newEnv(t)
	admin(e)
	member := e.user("member@example.com", identity.PermUseProduct)
	if got := member.ok("GET", contactRoute, nil); got["mail_ready"] != false || got["form_enabled"] != true {
		t.Fatalf("the page without mail: %v", got)
	}
	mailRefusal(t, member, http.StatusConflict, "POST", contactRoute, send(contactWords), contact.CodeMailNotSetUp)
	assertNothingSent(t, e)
}

func TestASendWithoutAnyAdministratorIsRefused(t *testing.T) {
	e := newEnv(t)
	member := e.user("member@example.com", identity.PermUseProduct)
	e.app.UseMailForTest()
	mailRefusal(t, member, http.StatusConflict, "POST", contactRoute, send(contactWords), contact.CodeNoRecipients)
	assertNothingSent(t, e)
}

func TestChangingTheContactPageNeedsAFreshLogin(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	e.sql("UPDATE sessions SET created_at = now() - interval '11 minutes', reauth_at = NULL WHERE user_id = $1", root.id)
	mailRefusal(t, root, http.StatusForbidden, "PUT", contactAdminRoute, contactPage(helpDesk(), false), "reauth_required")
	if n := len(contactChanges(t, e)); n != 0 {
		t.Fatalf("%d changes were stored without a fresh login", n)
	}
	root.ok("POST", "/api/v1/auth/reauth", map[string]any{"password": adminPassword})
	root.ok("PUT", contactAdminRoute, contactPage(helpDesk(), false))
}

func TestTheFourthMessageOfAPersonInAnHourIsRefused(t *testing.T) {
	e := newEnv(t)
	admin(e)
	member := e.user("member@example.com", identity.PermUseProduct)
	other := e.user("other@example.com", identity.PermUseProduct)
	e.app.UseMailForTest()
	for i := range 3 {
		member.ok("POST", contactRoute, send(fmt.Sprintf("%s (%d)", contactWords, i)))
	}
	mailRefusal(t, member, http.StatusTooManyRequests, "POST", contactRoute, send(contactWords), "rate_limited")
	if n := queuedContactMail(e); n != 3 {
		t.Fatalf("%d messages were queued, want 3", n)
	}
	// One person's flood does not stop another.
	other.ok("POST", contactRoute, send(contactWords))
}

func TestTheInstanceTakesAtMostThirtyMessagesAnHour(t *testing.T) {
	e := newEnv(t)
	admin(e)
	e.app.UseMailForTest()
	for i := range 10 {
		u := e.user(fmt.Sprintf("member%d@example.com", i), identity.PermUseProduct)
		for range 3 {
			u.ok("POST", contactRoute, send(contactWords))
		}
	}
	late := e.user("late@example.com", identity.PermUseProduct)
	mailRefusal(t, late, http.StatusTooManyRequests, "POST", contactRoute, send(contactWords), "rate_limited")
	if n := queuedContactMail(e); n != 30 {
		t.Fatalf("%d messages were queued, want 30", n)
	}
}

func TestAMessageThatDidNotGoDoesNotCountAgainstThePerson(t *testing.T) {
	e := newEnv(t)
	admin(e)
	member := e.user("member@example.com", identity.PermUseProduct)
	for range 4 {
		mailRefusal(t, member, http.StatusConflict, "POST", contactRoute, send(contactWords), contact.CodeMailNotSetUp)
	}
	e.app.UseMailForTest()
	for range 3 {
		member.ok("POST", contactRoute, send(contactWords))
	}
}

func TestTheTextOfAMessageIsChecked(t *testing.T) {
	e := newEnv(t)
	admin(e)
	member := e.user("member@example.com", identity.PermUseProduct)
	e.app.UseMailForTest()
	for why, text := range map[string]string{
		"empty":          "  \n ",
		"too long":       strings.Repeat("a", contact.MaxTextCharacters+1),
		"a control mark": "Hello\x1bworld",
		"turned around":  "Hello \u202eworld",
	} {
		if out := member.want(http.StatusBadRequest, "POST", contactRoute, send(text)); !strings.Contains(out, `"field":"text"`) {
			t.Errorf("%s: the refusal names no field: %s", why, out)
		}
	}
	assertNothingSent(t, e)
	member.ok("POST", contactRoute, send(strings.Repeat("a", contact.MaxTextCharacters)))
}

// queuedContactFor gives who the queued messages go to, and fails when the queue can read one.
func queuedContactFor(t *testing.T, e *env, readable ...string) map[string]bool {
	t.Helper()
	rows, err := e.app.Pool().Query(context.Background(), "SELECT user_id, sealed FROM mail_queue WHERE kind = $1", mail.KindContact)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	to := map[string]bool{}
	for rows.Next() {
		var id uuid.UUID
		var sealed []byte
		if err := rows.Scan(&id, &sealed); err != nil {
			t.Fatal(err)
		}
		for _, words := range readable {
			if bytes.Contains(sealed, []byte(words)) {
				t.Fatalf("the queue can read %q", words)
			}
		}
		to[id.String()] = true
	}
	return to
}

// assertSendAudited fails unless the one send is audited with its number of administrators and
// without its words.
func assertSendAudited(t *testing.T, e *env, recipients int) {
	t.Helper()
	events, err := audit.List(context.Background(), e.app.Pool(), audit.Filter{Action: contact.ActionSent, Limit: 5})
	if err != nil || len(events) != 1 {
		t.Fatalf("the audit of the send: %v %v", events, err)
	}
	if details := fmt.Sprint(events[0].Details); events[0].Details["recipients"] != float64(recipients) || strings.Contains(details, "plan") {
		t.Fatalf("the audit holds %s", details)
	}
}

// assertMailSaysWhoWroteWhat fails unless a mail names the sender and holds the words, and its
// subject holds none of them.
func assertMailSaysWhoWroteWhat(t *testing.T, m mail.Message, sender *user) {
	t.Helper()
	if strings.Contains(m.Subject, "plan") || !strings.Contains(m.Subject, "Test") {
		t.Errorf("the subject: %q", m.Subject)
	}
	if !strings.Contains(m.Text, contactWords) || !strings.Contains(m.Text, "Test "+sender.email) {
		t.Errorf("the mail does not say who wrote what: %q", m.Text)
	}
}

// assertMailsSaidWhoWroteWhat fails unless every mail went to one of to and says who wrote what.
func assertMailsSaidWhoWroteWhat(t *testing.T, sent []mail.Message, sender *user, to ...string) {
	t.Helper()
	for _, m := range sent {
		if !slices.Contains(to, m.To) {
			t.Errorf("a mail went to %s", m.To)
		}
		assertMailSaysWhoWroteWhat(t, m, sender)
	}
}

func TestAMessageGoesSealedToEveryActiveAdministrator(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	second := e.user("second@example.com", identity.PermUseProduct, identity.PermAdministrator)
	gone := e.user("gone@example.com", identity.PermUseProduct, identity.PermAdministrator)
	e.sql("UPDATE users SET status = $1 WHERE id = $2", identity.StatusDisabled, gone.id)
	robot := e.user("robot@example.com", identity.PermUseProduct, identity.PermAdministrator)
	e.sql("UPDATE users SET type = 'service' WHERE id = $1", robot.id)
	guest := e.userOfType("guest@example.com", identity.TypeGuest, identity.PermUseProduct)
	sender, queue := withQueuedMail(e)

	if got := guest.ok("POST", contactRoute, send(contactWords)); got["recipients"] != float64(2) {
		t.Fatalf("the send: %v", got)
	}
	if to := queuedContactFor(t, e, "plan", guest.email); len(to) != 2 || !to[root.id] || !to[second.id] {
		t.Fatalf("the message went to %v", to)
	}
	assertSendAudited(t, e, 2)
	if n, err := queue.RunOnce(context.Background()); n != 2 || err != nil {
		t.Fatalf("sent %d: %v", n, err)
	}
	assertMailsSaidWhoWroteWhat(t, sender.sent, guest, root.email, second.email)
	if left := e.count("SELECT count(*) FROM mail_queue WHERE sealed IS NOT NULL"); left != 0 {
		t.Fatalf("%d sealed messages stayed behind", left)
	}
}
func TestSomeoneNoLongerAnAdministratorWhenTheMailLeavesGetsNothing(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	second := e.user("second@example.com", identity.PermUseProduct, identity.PermAdministrator)
	member := e.user("member@example.com", identity.PermUseProduct)
	sender, queue := withQueuedMail(e)
	member.ok("POST", contactRoute, send(contactWords))
	e.sql("UPDATE users SET status = $1 WHERE id = $2", identity.StatusDisabled, second.id)
	if _, err := queue.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(sender.sent) != 1 || sender.sent[0].To != root.email {
		t.Fatalf("sent: %+v", sender.sent)
	}
	if dropped := e.count("SELECT count(*) FROM mail_queue WHERE kind = $1 AND status = 'dropped'", mail.KindContact); dropped != 1 {
		t.Fatalf("%d messages were dropped, want 1", dropped)
	}
}

func TestATokenSendsAMessageOnlyWithItsScope(t *testing.T) {
	e := newEnv(t)
	admin(e)
	member := e.user("member@example.com", identity.PermUseProduct)
	e.app.UseMailForTest()
	reader := member.ok("POST", "/api/v1/me/tokens", map[string]any{"name": "r", "scopes": []string{identity.ScopeRead}})["secret"].(string)
	writer := member.ok("POST", "/api/v1/me/tokens", map[string]any{"name": "w", "scopes": []string{identity.ScopeWrite}})["secret"].(string)
	body, _ := json.Marshal(send(contactWords))
	if status, out := e.bearer("POST", contactRoute, reader, string(body)); status != http.StatusForbidden {
		t.Fatalf("a token without account:write sent: %d %s", status, out)
	}
	if status, out := e.bearer("GET", contactRoute, reader, ""); status != http.StatusOK {
		t.Fatalf("a reading token reads the page: %d %s", status, out)
	}
	if status, out := e.bearer("POST", contactRoute, writer, string(body)); status != http.StatusOK {
		t.Fatalf("a token with account:write: %d %s", status, out)
	}
}

func TestTheServiceSendsOnlyForSomeoneWhoMayUseTheProduct(t *testing.T) {
	e := newEnv(t)
	admin(e)
	locked := e.user("locked@example.com", identity.PermUseProduct)
	e.app.UseMailForTest()
	e.sql("DELETE FROM global_grants WHERE subject_id = $1", locked.id)
	_, err := e.app.Contact().Send(context.Background(), identity.Caller{UserID: uuid.MustParse(locked.id)}, contact.SendInput{Text: contactWords})
	if refusal, ok := apperr.As(err); !ok || refusal.Kind != apperr.KindForbidden {
		t.Fatalf("the service sent for someone without use of the product: %v", err)
	}
	assertNothingSent(t, e)
}

func TestTheFormCannotBeOffWithoutTheAdministratorsOwnMessage(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	mailRefusal(t, root, http.StatusBadRequest, "PUT", contactAdminRoute, contactPage(nil, false), "needs_message")
	if got := root.ok("GET", contactAdminRoute, nil); got["form_enabled"] != true || got["message"] != nil {
		t.Fatalf("a refused change was stored: %v", got)
	}
	root.ok("PUT", contactAdminRoute, contactPage(helpDesk(), false))
	// Emptying the message while the form is off is the same rule, from the other side.
	mailRefusal(t, root, http.StatusBadRequest, "PUT", contactAdminRoute, contactPage(nil, false), "needs_message")
	if got := root.ok("GET", contactAdminRoute, nil); got["form_enabled"] != false || got["message"] == nil {
		t.Fatalf("the message was emptied while the form is off: %v", got)
	}
	root.ok("PUT", contactAdminRoute, contactPage(nil, true))
	mailRefusal(t, root, http.StatusBadRequest, "PUT", contactAdminRoute, map[string]any{"message": nil}, contact.FieldFormEnabled)
}

func TestOnlyAnAdministratorChangesTheContactPage(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	member := e.user("member@example.com", identity.PermUseProduct)
	member.want(http.StatusForbidden, "GET", contactAdminRoute, nil)
	member.want(http.StatusForbidden, "PUT", contactAdminRoute, contactPage(helpDesk(), true))
	if status, out := e.bearer("PUT", contactAdminRoute, adminToken(root), `{"message":null,"form_enabled":false}`); status != http.StatusForbidden {
		t.Fatalf("a token changed the contact page: %d %s", status, out)
	}
	off := false
	_, err := e.app.Contact().Set(context.Background(), identity.Caller{UserID: uuid.MustParse(member.id)},
		contact.Input{Message: []byte(`null`), FormEnabled: &off})
	if refusal, ok := apperr.As(err); !ok || refusal.Kind != apperr.KindForbidden {
		t.Fatalf("the service stored for a member: %v", err)
	}
	if n := len(contactChanges(t, e)); n != 0 {
		t.Fatalf("%d changes were audited", n)
	}
}

// contactChanges are the audit events of changes to the contact page, newest first.
func contactChanges(t *testing.T, e *env) []audit.Stored {
	t.Helper()
	events, err := audit.List(context.Background(), e.app.Pool(), audit.Filter{Action: "settings.updated", ObjectID: "contact", Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	return events
}

func TestTheAdministratorsMessageIsNeverMarkup(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	for why, message := range map[string]any{
		"HTML":          "<p>Write to <a href=\"https://help.example.org\">us</a></p>",
		"a script link": contactTo("javascript:alert(1)"),
		"plain http":    contactTo("http://help.example.org/"),
	} {
		if out := root.want(http.StatusBadRequest, "PUT", contactAdminRoute, contactPage(message, true)); !strings.Contains(out, `"field":"message"`) {
			t.Errorf("%s: %s", why, out)
		}
	}
	if got := root.ok("GET", contactAdminRoute, nil); got["message"] != nil {
		t.Fatalf("a refused message was stored: %v", got)
	}
	root.want(http.StatusNotFound, "PUT", "/api/v1/admin/settings/contact", contactPage(nil, false))
}

func TestAChangeOfTheContactPageIsAuditedWithWhatChanged(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	member := e.user("member@example.com", identity.PermUseProduct)
	outbox := e.outboxCount("settings.updated")
	root.ok("PUT", contactAdminRoute, contactPage(helpDesk(), false))
	root.ok("PUT", contactAdminRoute, contactPage(helpDesk(), false))
	events := contactChanges(t, e)
	if len(events) != 1 {
		t.Fatalf("saving the same value twice wrote %d events", len(events))
	}
	changes, _ := events[0].Details["changes"].(map[string]any)
	form, _ := changes[contact.FieldFormEnabled].(map[string]any)
	message, _ := changes[contact.FieldMessage].(map[string]any)
	if form["before"] != true || form["after"] != false || message["after"] == nil {
		t.Fatalf("the change recorded %v", changes)
	}
	if e.outboxCount("settings.updated") != outbox+1 {
		t.Fatal("the change was not sent on")
	}
	if got := member.ok("GET", contactRoute, nil); got["message"] == nil || got["changed_by"] != nil {
		t.Fatalf("a person reads %v", got)
	}
}
