// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/config"
	"github.com/kenwerk/kenwerk/internal/health"
)

// Where a finder reports (spec 113, D13 to D15), and the line of the settings tried at start
// (D12).

const securityTxt = "/.well-known/security.txt"

// generalWith is the general section with a contact for security reports.
func generalWith(contact string) map[string]any {
	return map[string]any{"default_language": "en", "default_time_zone": "UTC", "help_url": "", "embed_hosts": []string{},
		"security_contact": contact}
}

func TestSecurityTxtIsNotThereUntilAnOperatorNamesAContact(t *testing.T) {
	e := newEnv(t)
	admin(e)
	resp, out := e.do(e.client(), "GET", securityTxt, "")
	if resp.StatusCode != http.StatusNotFound || strings.Contains(out, "Contact:") {
		t.Fatalf("without a contact: %d %s", resp.StatusCode, out)
	}
}

func TestAContactForSecurityReportsThatIsNotOneAddressIsRefused(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	for _, contact := range []string{
		"security@example.com",
		"http://example.com/security",
		"mailto:security@example.com\nContact: mailto:someone@example.org",
		"mailto:security@example.com?subject=hello",
		"mailto:security@example.com security@example.org",
		"mailto:@example.com",
		"mailto:a@b@example.com",
		"https://user@example.com/security",
		"javascript:alert(1)",
		"mailto:" + strings.Repeat("a", 300) + "@example.com",
	} {
		if status, out := root.do("PUT", "/api/v1/admin/settings/general", generalWith(contact)); status != http.StatusBadRequest {
			t.Errorf("%q was stored: %d %s", contact, status, out)
		}
	}
	resp, _ := e.do(e.client(), "GET", securityTxt, "")
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("a refused contact is served: %d", resp.StatusCode)
	}
}

// A stolen session must not send finders elsewhere: setting, changing or clearing the address
// needs a fresh login, as the contact page does (D15).
func TestChangingTheAddressForSecurityReportsNeedsAFreshLogin(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	stale := func() {
		e.sql("UPDATE sessions SET created_at = now() - interval '11 minutes', reauth_at = NULL WHERE user_id = $1", root.id)
	}
	stale()
	if status, out := root.do("PUT", "/api/v1/admin/settings/general", generalWith("mailto:security@example.com")); status != http.StatusForbidden || !strings.Contains(out, "reauth_required") {
		t.Fatalf("set with an old login: %d %s", status, out)
	}
	if resp, _ := e.do(e.client(), "GET", securityTxt, ""); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("a refused contact is served: %d", resp.StatusCode)
	}
	// The rest of the section still changes without one, while the address stays as it is.
	root.ok("PUT", "/api/v1/admin/settings/general", generalWith(""))
	root.ok("POST", "/api/v1/auth/reauth", map[string]any{"password": adminPassword})
	root.ok("PUT", "/api/v1/admin/settings/general", generalWith("mailto:security@example.com"))
	stale()
	if status, out := root.do("PUT", "/api/v1/admin/settings/general", generalWith("")); status != http.StatusForbidden || !strings.Contains(out, "reauth_required") {
		t.Fatalf("cleared with an old login: %d %s", status, out)
	}
	root.ok("PUT", "/api/v1/admin/settings/general", generalWith("mailto:security@example.com"))
}

func TestSecurityTxtNamesTheContactAndExpiresWithinAYear(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	root.ok("PUT", "/api/v1/admin/settings/general", generalWith("mailto:security@example.com"))
	resp, out := e.do(e.client(), "GET", securityTxt, "")
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/plain; charset=utf-8" {
		t.Fatalf("the file: %d %q %s", resp.StatusCode, resp.Header.Get("Content-Type"), out)
	}
	if !strings.Contains(out, "\nContact: mailto:security@example.com\n") || !strings.Contains(out, "\nPreferred-Languages: en\n") {
		t.Fatalf("the fields: %s", out)
	}
	checkExpiresWellAheadAndWithinAYear(t, out)
	if events := e.auditActions("settings.updated"); events == 0 {
		t.Fatal("the change is not audited")
	}
	root.ok("PUT", "/api/v1/admin/settings/general", generalWith(""))
	if resp, _ := e.do(e.client(), "GET", securityTxt, ""); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("a cleared contact is still served: %d", resp.StatusCode)
	}
}

// checkExpiresWellAheadAndWithinAYear checks the Expires field of a security.txt (RFC 9116).
func checkExpiresWellAheadAndWithinAYear(t *testing.T, text string) {
	t.Helper()
	_, rest, found := strings.Cut(text, "\nExpires: ")
	expires, err := time.Parse(time.RFC3339, strings.SplitN(rest, "\n", 2)[0])
	if !found || err != nil || !expires.After(time.Now().Add(90*24*time.Hour)) || !expires.Before(time.Now().Add(365*24*time.Hour)) {
		t.Fatalf("Expires is not well ahead and within a year: %s %v", text, err)
	}
}

func TestAContactStoredPastTheSettingsRouteAddsNoLineOfItsOwn(t *testing.T) {
	e := newEnv(t)
	admin(e)
	e.sql(`INSERT INTO settings (key, value) VALUES ('section.general', $1)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`,
		`{"default_language":"en","default_time_zone":"UTC","security_contact":"mailto:security@example.com\nContact: https://elsewhere.example.org"}`)
	if resp, out := e.do(e.client(), "GET", securityTxt, ""); resp.StatusCode != http.StatusNotFound || strings.Contains(out, "elsewhere") {
		t.Fatalf("a contact of two lines is served: %d %s", resp.StatusCode, out)
	}
}

// settingsLine reads the line of the settings tried at start.
func settingsLine(t *testing.T, e *env) health.Check {
	t.Helper()
	facts, err := e.app.ReadFreshHealthFacts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range health.Evaluate(facts) {
		if c.Name == "settings" {
			return c
		}
	}
	t.Fatal("no settings line")
	return health.Check{}
}

// wantSettingsLineOK checks that the settings line is fine, with the code it should read.
func wantSettingsLineOK(t *testing.T, e *env, code string) {
	t.Helper()
	if c := settingsLine(t, e); c.State != health.OK || c.Code != code {
		t.Fatalf("want %s: %+v", code, c)
	}
}

func TestASettingThatFailedAtStartShowsOnSystemHealthByNameOnly(t *testing.T) {
	e := newEnv(t)
	wantSettingsLineOK(t, e, "settings_untried")
	probes := &config.ProbeRecord{}
	e.app.UseProbes(probes)
	probes.Keep(time.Now(), nil)
	wantSettingsLineOK(t, e, "settings_ok")
	probes.Keep(time.Now(), []config.Warning{{Setting: "SMTP_HOST", Message: "mail.internal.example.com does not resolve"}})
	c := settingsLine(t, e)
	if c.State != health.Warn || c.Code != "settings_failing" || c.Values["settings"] != "KENWERK_SMTP_HOST" || c.Values["count"] != 1 {
		t.Fatalf("a failed try: %+v", c)
	}
	if text := health.Describe(c); strings.Contains(text, "mail.internal") || !strings.Contains(text, "KENWERK_SMTP_HOST") {
		t.Fatalf("the line names the reason, or not the setting: %s", text)
	}
}
