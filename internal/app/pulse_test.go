// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// The pulse (spec 124, BW2): one small answer that replaces the three timers of an open tab, the
// bell, the appearance and the header and footer. Refusals first, then what it holds.

const pulseRoute = "/api/v1/me/pulse"

// pulseOf reads the pulse as a person's open tab does, as a background request.
func pulseOf(t *testing.T, u *user) map[string]any {
	t.Helper()
	resp, out := u.e.do(u.c, "GET", pulseRoute, "", "X-Background", "1")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("the pulse of %s: %d %s", u.email, resp.StatusCode, out)
	}
	return decode(t, out)
}

func TestThePulseNeedsALogin(t *testing.T) {
	e := newEnv(t)
	resp, _ := e.do(e.client(), "GET", pulseRoute, "")
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("the pulse without a session: %d", resp.StatusCode)
	}
}

func TestATokenWithoutTheAccountScopeGetsNoPulse(t *testing.T) {
	e := newEnv(t)
	anna := e.user("anna@example.com", identity.PermUseProduct)
	made := anna.ok("POST", "/api/v1/me/tokens", map[string]any{"name": "reader", "scopes": []string{identity.ScopeContentRead}})
	if status, out := e.bearer("GET", pulseRoute, made["secret"].(string), ""); status != http.StatusForbidden || !strings.Contains(out, "token_scope") {
		t.Fatalf("a token without account:read got the pulse: %d %s", status, out)
	}
	made = anna.ok("POST", "/api/v1/me/tokens", map[string]any{"name": "account", "scopes": []string{identity.ScopeAccountRead}})
	if status, out := e.bearer("GET", pulseRoute, made["secret"].(string), ""); status != http.StatusOK {
		t.Fatalf("a token with account:read got no pulse: %d %s", status, out)
	}
}

// A pulse is a GET that writes nothing (SEC-243): the session is not counted as active, and the
// audit log, the notifications and the queue stay as they were, with or without the header that
// marks a request as one nobody asked for.
func TestAPulseWritesNothingAndKeepsNoSessionAlive(t *testing.T) {
	e := newEnv(t)
	anna := e.user("anna@example.com", identity.PermUseProduct)
	seen := func() string {
		var at string
		if err := e.app.Pool().QueryRow(context.Background(), "SELECT last_seen_at::text FROM sessions WHERE user_id = $1", anna.id).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	rows := func() [3]int {
		var n [3]int
		if err := e.app.Pool().QueryRow(context.Background(),
			"SELECT (SELECT count(*) FROM audit_events), (SELECT count(*) FROM notifications), (SELECT count(*) FROM outbox_events)").
			Scan(&n[0], &n[1], &n[2]); err != nil {
			t.Fatal(err)
		}
		return n
	}
	e.sql("UPDATE sessions SET last_seen_at = now() - interval '5 minutes' WHERE user_id = $1", anna.id)
	beforeSeen, beforeRows := seen(), rows()
	pulseOf(t, anna)
	anna.want(http.StatusOK, "GET", pulseRoute, nil)
	if got := seen(); got != beforeSeen {
		t.Fatalf("a pulse counted as activity: %s, was %s", got, beforeSeen)
	}
	if got := rows(); got != beforeRows {
		t.Fatalf("a pulse wrote rows: %v, was %v", got, beforeRows)
	}
}

func TestThePulseCountsTheBell(t *testing.T) {
	e := newEnv(t)
	owner := e.user("owner@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	reader := e.user("reader@example.com", identity.PermUseProduct)
	space, _ := owner.space("PULSE")
	owner.grant(space, "user", reader.id, permissions.TemplateViewer)
	page := owner.page(space, nil, "Pulse page", "x")
	root := reader.comment(page, "a question")
	if got := pulseOf(t, reader)["unread"]; got != float64(0) {
		t.Fatalf("unread before any reply: %v", got)
	}
	owner.ok("POST", "/api/v1/pages/"+page+"/comments", map[string]any{"body": commentBody("an answer"), "parent_id": root})
	want := reader.unread()
	if want == 0 {
		t.Fatal("the reply left no notification, so this test proves nothing")
	}
	if got := pulseOf(t, reader)["unread"]; got != float64(want) {
		t.Fatalf("the pulse counts %v, the bell %d", got, want)
	}
}

func TestThePulseNamesTheRevisionOfTheAppearanceAndMovesWithIt(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	anna := e.user("anna@example.com", identity.PermUseProduct)
	public := func() string {
		resp, out := e.do(e.client(), "GET", "/api/v1/appearance", "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("appearance: %d %s", resp.StatusCode, out)
		}
		revision, _ := decode(t, out)["revision"].(string)
		return revision
	}
	first := public()
	if first == "" {
		t.Fatal("the appearance names no revision")
	}
	if got := pulseOf(t, anna)["appearance"]; got != first {
		t.Fatalf("the pulse holds revision %v, the appearance %s", got, first)
	}
	if again := public(); again != first {
		t.Fatalf("the revision moved with nothing changed: %s, then %s", first, again)
	}

	root.ok("PUT", "/api/v1/admin/settings/look", map[string]any{"instance_name": "Team wiki", "banner_text": "Back soon", "banner_level": "info"})
	banner := public()
	if banner == first {
		t.Fatal("a new banner left the revision as it was")
	}
	if got := pulseOf(t, anna)["appearance"]; got != banner {
		t.Fatalf("the pulse holds revision %v, the appearance %s", got, banner)
	}

	root.ok("PUT", "/api/v1/admin/maintenance", map[string]any{"on": true, "message": "Restoring"})
	maintenance := public()
	if maintenance == banner {
		t.Fatal("maintenance mode left the revision as it was")
	}
	if got := pulseOf(t, anna)["appearance"]; got != maintenance {
		t.Fatalf("the pulse holds revision %v, the appearance %s", got, maintenance)
	}
}

func TestThePulseCarriesTheVersionOfTheHeaderAndFooterOnlyToWhoMayReadThem(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	reader := e.user("reader@example.com", identity.PermUseProduct)
	// A person who may not use the product is refused the band, and is told nothing of it.
	outsider := e.user("outsider@example.com")
	root.ok("PUT", bandAdminRoute, band(classification(), nil))
	shown := reader.ok("GET", bandRoute, nil)["version"].(string)
	if shown == "" {
		t.Fatal("a saved band has no version")
	}
	if got := pulseOf(t, reader)["header_footer"]; got != shown {
		t.Fatalf("the pulse holds version %v, the band %s", got, shown)
	}
	if got := pulseOf(t, outsider)["header_footer"]; got != "" {
		t.Fatalf("someone who may not read the band was told its version: %v", got)
	}
	root.ok("PUT", bandAdminRoute, band(classification(), contactTo("https://example.com/help")))
	if got := pulseOf(t, reader)["header_footer"]; got == shown {
		t.Fatal("a new band left the version as it was")
	}
}

// GET /header-footer wants content:read of a token, so a token with account:read alone must not learn
// the version of the band through the pulse either.
func TestAPulseOfATokenWithoutContentReadCarriesNoVersionOfTheHeaderAndFooter(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	reader := e.user("reader@example.com", identity.PermUseProduct)
	root.ok("PUT", bandAdminRoute, band(classification(), nil))
	shown := reader.ok("GET", bandRoute, nil)["version"].(string)
	headerFooterOf := func(scopes ...string) any {
		made := reader.ok("POST", "/api/v1/me/tokens", map[string]any{"name": strings.Join(scopes, "+"), "scopes": scopes})
		status, out := e.bearer("GET", pulseRoute, made["secret"].(string), "")
		if status != http.StatusOK {
			t.Fatalf("the pulse for a token of %v: %d %s", scopes, status, out)
		}
		return decode(t, out)["header_footer"]
	}

	if got := headerFooterOf(identity.ScopeAccountRead); got != "" {
		t.Fatalf("a token without content:read was told the version of the band: %v", got)
	}
	if got := headerFooterOf(identity.ScopeAccountRead, identity.ScopeContentRead); got != shown {
		t.Fatalf("a token with content:read got version %v, want %s", got, shown)
	}
}

// The study of the client side budgets the pulse at three statements beyond the session. The bell is
// one of them; with a band saved the check of who may read it is the second.
func TestThePulseCostsTheBellAndOneCheckOfTheBand(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	reader := e.user("reader@example.com", identity.PermUseProduct)
	root.ok("PUT", bandAdminRoute, band(classification(), nil))
	bell := queriesOf(t, e, reader, "/api/v1/me/notifications/count")
	if got := queriesOf(t, e, reader, pulseRoute); got > bell+1 {
		t.Fatalf("the pulse costs %d statements, the bell %d: more than one check of the band", got, bell)
	}
}

func TestThePulseStillAnswersWhileTheHeaderAndFooterAreOff(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	reader := e.user("reader@example.com", identity.PermUseProduct)
	root.ok("PUT", bandAdminRoute, band(classification(), nil))
	setParts(root, partsBut("header_footer"))
	got := pulseOf(t, reader)
	if got["header_footer"] != "" {
		t.Fatalf("a part that is off showed a version: %v", got["header_footer"])
	}
	if _, ok := got["unread"]; !ok {
		t.Fatalf("the bell went missing with the part: %v", got)
	}
}

// Nothing in the pulse is a counter an outsider could watch: no generation of the permissions, no
// number of anything but the person's own bell.
func TestThePulseHoldsOnlyWhatTheTabNeeds(t *testing.T) {
	e := newEnv(t)
	anna := e.user("anna@example.com", identity.PermUseProduct)
	got := pulseOf(t, anna)
	for key := range got {
		switch key {
		case "unread", "appearance", "header_footer":
		default:
			t.Errorf("the pulse holds %q, which the tab does not read", key)
		}
	}
}
