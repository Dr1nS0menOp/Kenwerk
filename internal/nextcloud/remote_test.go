// SPDX-License-Identifier: Apache-2.0

package nextcloud

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// answering is a server that answers every request with the same status, type and body.
func answering(t *testing.T, status int, contentType, body string) (*http.Client, *url.URL) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", contentType)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	return srv.Client(), u
}

// A refusal of the refresh token is known by its code also when Nextcloud does not mark the
// answer as JSON, so the person is asked to link again rather than told to wait for ever.
func TestARefusedRefreshIsKnownWhateverTheTypeOfTheAnswer(t *testing.T) {
	for _, contentType := range []string{"application/json", "text/plain", "text/html"} {
		client, base := answering(t, http.StatusBadRequest, contentType, `{"error":"invalid_grant"}`)
		_, reason := refresh(context.Background(), client, oauthConfig(base, "id", "s", "r"), "old", time.Now())
		if reason != reasonInvalidGrant {
			t.Errorf("a refusal as %s became %q", contentType, reason)
		}
	}
}

// What Nextcloud says beside its code never becomes the reason, which goes into the log and the
// audit: an answer can quote the token or the secret.
func TestTheReasonOfAFailedTokenRequestHoldsNothingOfTheAnswer(t *testing.T) {
	secret := random("secret")
	client, base := answering(t, http.StatusBadRequest, "application/json",
		`{"error":"server_error","error_description":"`+secret+`"}`)
	_, reason := exchange(context.Background(), client, oauthConfig(base, "id", secret, "r"), grant{code: "code"}, time.Now())
	if reason != reasonRefused || strings.Contains(reason, secret) {
		t.Errorf("the reason is %q", reason)
	}
}

// An answer without a refresh token, or without an access token, is no pair.
func TestAnAnswerWithoutBothTokensIsRefused(t *testing.T) {
	for _, body := range []string{`{"access_token":"a","token_type":"Bearer"}`, `{"refresh_token":"r","token_type":"Bearer"}`} {
		client, base := answering(t, http.StatusOK, "application/json", body)
		if _, reason := exchange(context.Background(), client, oauthConfig(base, "id", "s", "r"), grant{code: "code"}, time.Now()); reason != reasonNoPair {
			t.Errorf("%s became %q", body, reason)
		}
	}
}

// An answer that claims a token lasts a year is held to a day.
func TestATokenNeverLastsLongerThanADay(t *testing.T) {
	client, base := answering(t, http.StatusOK, "application/json",
		`{"access_token":"a","refresh_token":"r","token_type":"Bearer","expires_in":31536000}`)
	now := time.Now()
	pair, reason := exchange(context.Background(), client, oauthConfig(base, "id", "s", "r"), grant{code: "code"}, now)
	if reason != "" || pair.expires.After(now.Add(maxTokenLife+time.Second)) {
		t.Errorf("the token lasts until %v (%q)", pair.expires, reason)
	}
}

// A hostile status.php is read up to its cap, as plain text, and a version with markup or control
// characters keeps only its printable part.
func TestAHostileStatusAnswerIsCappedAndKeptAsPlainText(t *testing.T) {
	client, base := answering(t, http.StatusOK, "application/json", `{"installed":true,"versionstring":"`+strings.Repeat("9", maxAnswer)+`"}`)
	if _, reason := readStatus(context.Background(), client, base); reason != "bad_answer" {
		t.Errorf("an answer over the cap became %q", reason)
	}
	client, base = answering(t, http.StatusOK, "application/json", `{"installed":true,"versionstring":"31.0\u0007\n<b>"}`)
	if version, _ := readStatus(context.Background(), client, base); version != "31.0<b>" {
		t.Errorf("the version became %q", version)
	}
	client, base = answering(t, http.StatusOK, "application/json", `{"installed":false}`)
	if _, reason := readStatus(context.Background(), client, base); reason != "not_installed" {
		t.Errorf("a Nextcloud that is not installed became %q", reason)
	}
}

// The OCS user route must name a user: an empty or missing id links nothing.
func TestAnAnswerWithoutAUserIdLinksNothing(t *testing.T) {
	client, base := answering(t, http.StatusOK, "application/json", `{"ocs":{"data":{"id":"  "}}}`)
	if _, reason := currentUser(context.Background(), client, base, "a"); reason != "no_user" {
		t.Errorf("an empty user id became %q", reason)
	}
}
