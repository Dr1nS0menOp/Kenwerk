// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/pending"
)

func TestTheApprovalClassIsEveryChangeOfAdministrationAndItsList(t *testing.T) {
	for _, c := range []struct {
		pattern, scope string
		want           bool
	}{
		{"PUT /api/v1/admin/features", identity.ScopeAdminWrite, true},
		{"/api/v1/admin/anything", identity.ScopeAdminWrite, true},
		{"GET /api/v1/admin/features", identity.ScopeAdminRead, false},
		{"POST /api/v1/admin/roles/{id}/preview", identity.ScopeAdminWrite, false},
		{"POST /api/v1/admin/backups/restore/code", identity.ScopeNone, false},
		{"POST /api/v1/pages/{id}/share", identity.ScopeContentShare, true},
		{"GET /api/v1/spaces/{id}/export.zip", identity.ScopeContentExport, true},
		{"PATCH /api/v1/pages/{id}", identity.ScopeContentWrite, false},
	} {
		if got := asks(c.pattern, c.scope); got != c.want {
			t.Errorf("%s with %s asks %v, want %v", c.pattern, c.scope, got, c.want)
		}
	}
}

func TestASecretFieldIsFoundAtAnyDepth(t *testing.T) {
	for body, want := range map[string]bool{
		`{"name":"x"}`:                         false,
		`{"Password":"x"}`:                     true,
		`{"settings":{"mail":{"secret":"x"}}}`: true,
		`{"list":[{"a":1},{"token":"x"}]}`:     true,
		`{"code":""}`:                          true,
		`["code"]`:                             false,
		`{"tokens":"plural is a name"}`:        false,
		`{"client_secret":{"set":"x"}}`:        true,
		`{"smtp_password":"x"}`:                true,
	} {
		var v any
		if err := json.Unmarshal([]byte(body), &v); err != nil {
			t.Fatal(err)
		}
		if got := hasSecretField(v); got != want {
			t.Errorf("%s: %v, want %v", body, got, want)
		}
	}
}

func TestACredentialKeepsNoSecretAndNoFile(t *testing.T) {
	secret := pending.Action{SecretAnswer: true}
	if got, hidden := keptAnswer(secret, 201, "application/json", []byte(`{"secret":"kenwerk_scim_abc"}`), false); string(got) != string(secretShownInBrowser) || !hidden {
		t.Fatalf("a secret route keeps %s", got)
	}
	// A route that makes a secret keeps nothing, also when its answer names the secret otherwise.
	if got, hidden := keptAnswer(secret, 201, "application/json", []byte(`{"hook":"opaque-abc"}`), false); string(got) != string(secretShownInBrowser) || !hidden {
		t.Fatalf("a secret route with a plain answer keeps %s", got)
	}
	for _, body := range []string{`{"link":"https://x/invite/abc"}`, `{"user":{"reset_link":"https://x"}}`, `{"note":"kenwerk_abcdefghijklmnopqrstuvwxyz"}`} {
		if got, hidden := keptAnswer(pending.Action{}, 200, "application/json", []byte(body), false); !hidden || strings.Contains(string(got), "https") {
			t.Errorf("%s keeps %s", body, got)
		}
	}
	if _, hidden := keptAnswer(pending.Action{}, 403, "application/json", []byte(`{"error":{"code":"forbidden","message":"no token"}}`), false); hidden {
		t.Error("a refusal was taken for a secret")
	}
}

func TestACredentialKeepsAReadableAnswerOrItsSize(t *testing.T) {
	plain := pending.Action{}
	if got, _ := keptAnswer(plain, 200, "application/json", []byte(`{"id":"1"}`), false); string(got) != `{"id":"1"}` {
		t.Fatalf("a JSON answer keeps %s", got)
	}
	for _, c := range []struct {
		contentType string
		body        []byte
		tooLarge    bool
	}{
		{"application/zip", []byte("PK..."), false},
		{"application/json", []byte(strings.Repeat("a", pending.MaxBody+1)), false},
		{"application/json", nil, true},
	} {
		kept, _ := keptAnswer(plain, 200, c.contentType, c.body, c.tooLarge)
		got := string(kept)
		if !strings.Contains(got, `"note"`) || strings.Contains(got, "PK...") {
			t.Errorf("%s of %d bytes keeps %.80s", c.contentType, len(c.body), got)
		}
	}
	if got, _ := keptAnswer(plain, 200, "text/plain; charset=utf-8", []byte("fine"), false); string(got) != `{"text":"fine"}` {
		t.Fatalf("a text answer keeps %s", got)
	}
}
