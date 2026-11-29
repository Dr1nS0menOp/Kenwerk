// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/config"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// Tokens for the person and for the administrator (spec 102, wave TK1).

const (
	listRoute   = "/api/v1/admin/tokens"
	endAllRoute = "/api/v1/me/tokens/revoke-all"
	// revokeAllPerToken is what each token adds to revoking every token: an audit row and an
	// outbox row (spec 102, "Load budget").
	revokeAllPerToken = 2
)

func revokeOfRoute(id string) string { return "/api/v1/admin/tokens/" + id + "/revoke" }

// makeToken makes a token of u that reads, and gives its id and its secret.
func (u *user) makeToken(name string) (id, secret string) {
	u.e.t.Helper()
	made := u.ok("POST", "/api/v1/me/tokens", map[string]any{"name": name, "scopes": []string{"read"}})
	return made["token"].(map[string]any)["id"].(string), made["secret"].(string)
}

// staleLogin makes u's login older than the window in which it counts as fresh.
func (e *env) staleLogin(u *user) {
	e.t.Helper()
	e.sql("UPDATE sessions SET created_at = now() - interval '11 minutes', reauth_at = NULL WHERE user_id = $1", u.id)
}

// works says whether a token still gets through to the person's own account.
func (e *env) works(secret string) bool {
	e.t.Helper()
	status, out := e.bearer("GET", "/api/v1/me", secret, "")
	if status != http.StatusOK && status != http.StatusUnauthorized {
		e.t.Fatalf("a token asked for its person: %d %s", status, out)
	}
	return status == http.StatusOK
}

// worksAll fails unless each token works as said.
func (e *env) worksAll(what string, want bool, secrets ...string) {
	e.t.Helper()
	for _, secret := range secrets {
		if e.works(secret) != want {
			e.t.Fatalf("%s: a token works is %v, want %v", what, !want, want)
		}
	}
}

// answeredCode fails unless an answer has this error code.
func answeredCode(t *testing.T, what, out, code string) {
	t.Helper()
	if got := errorCode(t, out); got != code {
		t.Fatalf("%s: %q, want %q: %s", what, got, code, out)
	}
}

// bearerAnswer asks with a token and fails unless the status is as said; it gives the answer.
func (e *env) bearerAnswer(what, method, path, secret, body string, status int) string {
	e.t.Helper()
	got, out := e.bearer(method, path, secret, body)
	if got != status {
		e.t.Fatalf("%s: %d %s, want %d", what, got, out, status)
	}
	return out
}

// listedTokens reads the administrator's list with a query.
func listedTokens(t *testing.T, u *user, query string) (names []string, total int) {
	t.Helper()
	var answer struct {
		Tokens []struct {
			Name string `json:"name"`
		} `json:"tokens"`
		Total int `json:"total"`
	}
	if err := json.Unmarshal([]byte(u.want(http.StatusOK, "GET", listRoute+query, nil)), &answer); err != nil {
		t.Fatal(err)
	}
	for _, row := range answer.Tokens {
		names = append(names, row.Name)
	}
	return names, answer.Total
}

// revokedEvents are the token.revoked events about one person.
func (e *env) revokedEvents(owner *user) []audit.Stored {
	e.t.Helper()
	evs, err := audit.List(context.Background(), e.app.Pool(), audit.Filter{Action: "token.revoked", ObjectID: owner.id, Limit: 500})
	if err != nil {
		e.t.Fatal(err)
	}
	return evs
}

// Nobody sees another person's tokens unless they are an administrator: not in their own list,
// not through the administrator's list, not with a token, and not by calling the module.
func TestNobodyButAnAdministratorSeesAnotherPersonsTokens(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	member := e.user("member@example.com", identity.PermUseProduct)
	guest := e.userOfType("guest@example.com", identity.TypeGuest, identity.PermUseProduct)
	e.user("other@example.com", identity.PermUseProduct).makeToken("Secretwalk of other")

	answers := []string{member.want(http.StatusOK, "GET", "/api/v1/me/tokens", nil),
		member.want(http.StatusForbidden, "GET", listRoute, nil), guest.want(http.StatusForbidden, "GET", listRoute, nil)}
	if resp, _ := e.do(http.DefaultClient, "GET", listRoute, ""); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("without a login: %d", resp.StatusCode)
	}
	// A member's token with the scope of Administration still reaches nothing of it.
	memberAdminScope := member.ok("POST", "/api/v1/me/tokens", map[string]any{"name": "t", "scopes": []string{"admin:read"}})["secret"].(string)
	answers = append(answers, e.bearerAnswer("a member's token with admin:read", "GET", listRoute, memberAdminScope, "", http.StatusForbidden))
	for i, out := range answers {
		if strings.Contains(out, "Secretwalk") {
			t.Fatalf("answer %d to someone who is not an administrator holds another's token: %s", i, out)
		}
	}
	_, readOnly := root.makeToken("reads only")
	answeredCode(t, "an administrator's token without admin:read",
		e.bearerAnswer("an administrator's token without admin:read", "GET", listRoute, readOnly, "", http.StatusForbidden), "token_scope")
	if out := e.bearerAnswer("an administrator's token with admin:read", "GET", listRoute, adminToken(root), "", http.StatusOK); !strings.Contains(out, "Secretwalk of other") {
		t.Fatalf("an administrator's token with admin:read: %s", out)
	}
	if names, _ := listedTokens(t, root, ""); !strings.Contains(strings.Join(names, "|"), "Secretwalk of other") {
		t.Fatalf("the administrator's list: %v", names)
	}
	_, _, err := e.app.Identity().AllTokens(context.Background(), identity.Caller{UserID: uuid.MustParse(member.id)}, identity.TokenFilter{})
	var refused *apperr.Error
	if !errors.As(err, &refused) || refused.Kind != apperr.KindForbidden {
		t.Fatalf("the module listed every token for a member: %v", err)
	}
}

// plantedTokens makes tokens of a member and of a service account, uses one, revokes some, and
// gives their secrets and every answer of the token routes on the way.
func plantedTokens(t *testing.T, e *env) (secrets map[string]string, answers []string) {
	t.Helper()
	root := admin(e)
	_, recovery := root.enrolTOTP()
	member := e.user("member@example.com", identity.PermUseProduct)
	_, used := member.makeToken("used")
	_, spare := member.makeToken("spare")
	e.worksAll("a new token", true, used)
	account := root.ok("POST", "/api/v1/admin/service-accounts", map[string]any{"name": "Backup script"})["id"].(string)
	service := root.ok("POST", "/api/v1/admin/service-accounts/"+account+"/tokens", map[string]any{"name": "nightly"})
	serviceID, serviceSecret := service["token"].(map[string]any)["id"].(string), service["secret"].(string)
	answers = []string{
		member.want(http.StatusOK, "GET", "/api/v1/me/tokens", nil),
		root.want(http.StatusOK, "GET", listRoute, nil),
		root.want(http.StatusOK, "GET", listRoute+"?state=live&sort=-expires", nil),
		e.bearerAnswer("an administrator's token", "GET", listRoute, adminToken(root), "", http.StatusOK),
		member.want(http.StatusOK, "POST", endAllRoute, nil),
		root.want(http.StatusNoContent, "POST", revokeOfRoute(serviceID), map[string]any{"reason": "leaked", "code": recovery[0]}),
		root.want(http.StatusOK, "GET", listRoute+"?state=ended", nil),
	}
	secrets = map[string]string{"a used token": used, "a spare token": spare, "a service account's token": serviceSecret}
	for what, secret := range maps.Clone(secrets) {
		// The stored hash would let anyone try secrets against it offline.
		hash := sha256.Sum256([]byte(secret))
		secrets["the hash of "+what+" in hex"] = hex.EncodeToString(hash[:])
		secrets["the hash of "+what+" in base64"] = base64.StdEncoding.EncodeToString(hash[:])
	}
	return secrets, answers
}

// storedEvents is every audit and outbox event as text.
func storedEvents(t *testing.T, e *env) string {
	t.Helper()
	var stored strings.Builder
	for _, query := range []string{
		"SELECT coalesce(string_agg(payload, ' '), '') FROM audit_entries",
		"SELECT coalesce(string_agg(p::text, ' '), '') FROM audit_pending p",
		"SELECT coalesce(string_agg(payload::text, ' '), '') FROM outbox_events",
	} {
		var text string
		if err := e.app.Pool().QueryRow(context.Background(), query).Scan(&text); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		stored.WriteString(text)
	}
	return stored.String()
}

// A secret is shown once, when its token is made, and never again: in no answer of the token
// routes, no audit event, no outbox event and no log line (SEC-601, SEC-1025).
func TestATokensSecretAppearsInNoAnswerLogOrAuditEvent(t *testing.T) {
	logs := &lockedBuffer{}
	e := newEnvLogging(t, func(*config.Config) {}, slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	secrets, answers := plantedTokens(t, e)
	places := map[string]string{"an audit or outbox event": storedEvents(t, e), "the log": logs.String()}
	for i, out := range answers {
		places[fmt.Sprintf("answer %d", i)] = out
		if strings.Contains(out, "kenwerk_") || strings.Contains(out, "hash") {
			t.Errorf("answer %d holds a secret or its hash: %s", i, out)
		}
	}
	for what, secret := range secrets {
		for where, text := range places {
			if strings.Contains(text, secret) {
				t.Errorf("%s holds %s", where, what)
			}
		}
	}
	if !strings.Contains(places["an audit or outbox event"], "token.revoked") || !strings.Contains(answers[1], "nightly") {
		t.Fatal("nothing was recorded or listed, so the test proves nothing")
	}
}

// endedByEvents fails unless the events, all made by the owner, name exactly these tokens.
func endedByEvents(t *testing.T, events []audit.Stored, owner *user, ids ...string) {
	t.Helper()
	ended := map[string]bool{}
	for _, ev := range events {
		ended[ev.Details["token_id"].(string)] = true
		if ev.ActorID != owner.id {
			t.Fatalf("an event names %s as the actor", ev.ActorID)
		}
	}
	for _, id := range ids {
		if !ended[id] || len(ended) != len(ids) {
			t.Fatalf("the events name %v, want %v", ended, ids)
		}
	}
}

// Revoking every token needs a fresh login, ends only the caller's own live tokens, records one
// token.revoked per token, and no token can ask for it.
func TestRevokingAllTokensNeedsAFreshLoginAndEndsOnlyTheCallersOwn(t *testing.T) {
	e := newEnv(t)
	member := e.user("member@example.com", identity.PermUseProduct)
	gone, _ := member.makeToken("revoked before")
	member.ok("DELETE", "/api/v1/me/tokens/"+gone, nil)
	firstID, first := member.makeToken("first")
	secondID, second := member.makeToken("second")
	_, others := e.user("other@example.com", identity.PermUseProduct).makeToken("someone else's")

	answeredCode(t, "a token asked to revoke every token",
		e.bearerAnswer("a token asked to revoke every token", "POST", endAllRoute, others, "", http.StatusForbidden), "session_only")
	e.staleLogin(member)
	answeredCode(t, "revoking every token with an old login", member.want(http.StatusForbidden, "POST", endAllRoute, nil), "reauth_required")
	e.worksAll("after a refused revoke-all", true, first, second)

	member.ok("POST", "/api/v1/auth/reauth", map[string]any{"password": adminPassword})
	if got := member.ok("POST", endAllRoute, nil)["revoked"]; got != float64(2) {
		t.Fatalf("revoked %v tokens, want the 2 that still worked", got)
	}
	e.worksAll("after every token was revoked", false, first, second)
	e.worksAll("another person's token", true, others)
	if out := member.want(http.StatusOK, "GET", "/api/v1/me/tokens", nil); strings.Contains(out, "first") {
		t.Fatalf("the list still holds a revoked token: %s", out)
	}
	endedByEvents(t, e.revokedEvents(member), member, gone, firstID, secondID)
	if got := member.ok("POST", endAllRoute, nil)["revoked"]; got != float64(0) || len(e.revokedEvents(member)) != 3 {
		t.Fatalf("revoking with no token left: %v", got)
	}
}

// The load budget of spec 102: revoking every token costs a fixed number of statements and two
// per token, within the limit of live tokens.
func TestRevokingAllTokensStaysWithinItsBudget(t *testing.T) {
	e := newEnv(t)
	member := e.user("member@example.com", identity.PermUseProduct)
	// Background work can add statements in the same moment, never take them away, so the
	// lowest of a few runs is the cost of the request.
	lowest := func(tokens int) int64 {
		t.Helper()
		best := int64(-1)
		for range 3 {
			for range tokens {
				member.makeToken("t")
			}
			before := db.Queries(e.app.Pool())
			member.ok("POST", endAllRoute, nil)
			if n := db.Queries(e.app.Pool()) - before; best < 0 || n < best {
				best = n
			}
		}
		return best
	}
	empty := lowest(0)
	const tokens = 5
	if more := lowest(tokens) - empty; more > tokens*revokeAllPerToken {
		t.Fatalf("revoking %d tokens cost %d statements more than revoking none, over the budget of %d", tokens, more, tokens*revokeAllPerToken)
	}
	t.Logf("revoking no token costs %d statements, the route's checks and the update", empty)
}

// revokeBody is the body of an administrator's revoke.
func revokeBody(reason, code string) map[string]any {
	return map[string]any{"reason": reason, "code": code}
}

// refusedRevokes tries every way an administrator's revoke must be refused; none ends a token.
func refusedRevokes(t *testing.T, e *env, root *user, recovery []string) (tokenID, secret string) {
	t.Helper()
	plain := e.user("plain-admin@example.com", identity.PermUseProduct, identity.PermAdministrator)
	_, plainRecovery := plain.enrolTOTP()
	member := e.user("member@example.com", identity.PermUseProduct)
	tokenID, secret = member.makeToken("laptop")
	rootTokenID, rootSecret := root.makeToken("root's")
	route := revokeOfRoute(tokenID)

	member.want(http.StatusForbidden, "POST", route, revokeBody("mine", ""))
	answeredCode(t, "a token revoked a token", e.bearerAnswer("a token revoked a token", "POST", route, adminToken(root),
		`{"reason":"x","code":"`+recovery[0]+`"}`, http.StatusForbidden), "token_scope") // without admin:write; with it the token could only ask (spec 096, MC5)
	answeredCode(t, "without a second factor", root.want(http.StatusForbidden, "POST", route, revokeBody("leaked", "")), "second_factor_required")
	answeredCode(t, "without a reason", root.want(http.StatusBadRequest, "POST", route, revokeBody("  ", recovery[0])), "invalid_input")
	e.staleLogin(root)
	answeredCode(t, "with an old login", root.want(http.StatusForbidden, "POST", route, revokeBody("leaked", recovery[0])), "reauth_required")
	answeredCode(t, "an administrator revoked a system administrator's token",
		plain.want(http.StatusConflict, "POST", revokeOfRoute(rootTokenID), revokeBody("leaked", plainRecovery[0])), "needs_system_administrator")
	e.worksAll("after a refused revoke", true, secret, rootSecret)
	if len(e.revokedEvents(member)) != 0 {
		t.Fatal("a refused revoke was recorded as done")
	}
	return tokenID, secret
}

// An administrator revokes one token only with a fresh login, a second factor and a reason; a
// system administrator's token needs a system administrator; the end is audited and works at once.
func TestAnAdministratorRevokesATokenWithAFreshLoginASecondFactorAndAReason(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	_, recovery := root.enrolTOTP()
	tokenID, secret := refusedRevokes(t, e, root, recovery)
	member := &user{e: e, id: e.scalar("SELECT user_id::text FROM api_tokens WHERE id = $1", tokenID)}

	root.ok("POST", "/api/v1/auth/reauth", map[string]any{"password": adminPassword})
	root.want(http.StatusNoContent, "POST", revokeOfRoute(tokenID), revokeBody("Left the project", recovery[1]))
	e.worksAll("after an administrator revoked it", false, secret)
	events := e.revokedEvents(member)
	if len(events) != 1 || events[0].ActorID != root.id || events[0].Details["token_id"] != tokenID ||
		events[0].Details["by_administrator"] != true || events[0].Details["reason"] != "Left the project" {
		t.Fatalf("the audit event: %+v", events)
	}
	root.want(http.StatusNotFound, "POST", revokeOfRoute(tokenID), revokeBody("again", recovery[2]))
	root.want(http.StatusNotFound, "POST", revokeOfRoute(uuid.NewString()), revokeBody("unknown", recovery[3]))
	if names, _ := listedTokens(t, root, "?state=ended"); strings.Join(names, "|") != "laptop" {
		t.Fatalf("the ended tokens: %v", names)
	}
}

// ACC-082: an account holds at most 25 tokens that still work; one that ended makes room again.
func TestAnAccountHoldsAtMostTwentyFiveLiveTokens(t *testing.T) {
	e := newEnv(t)
	member := e.user("member@example.com", identity.PermUseProduct)
	var last string
	for range identity.MaxLiveTokens {
		last, _ = member.makeToken("t")
	}
	if got := member.ok("GET", "/api/v1/me/tokens", nil)["limit"]; got != float64(identity.MaxLiveTokens) {
		t.Fatalf("the list says the limit is %v", got)
	}
	answeredCode(t, "the 26th token", member.want(http.StatusConflict, "POST", "/api/v1/me/tokens", map[string]any{"name": "one more"}), "token_limit")
	member.ok("DELETE", "/api/v1/me/tokens/"+last, nil)
	member.makeToken("in its place")
}

// listWorld makes the tokens of the list test: of a member, a guest, an administrator and a
// service account, used and not, for an assistant, ended lately and long ago.
func listWorld(e *env) (root, guest *user) {
	e.t.Helper()
	root = admin(e)
	member := e.user("mira@example.com", identity.PermUseProduct)
	guest = e.userOfType("gus@example.com", identity.TypeGuest, identity.PermUseProduct)
	member.makeToken("alpha")
	used, _ := member.makeToken("beta")
	member.ok("POST", "/api/v1/me/tokens", map[string]any{"name": "helper", "scopes": []string{"content:write"}, "assistant": true})
	guest.makeToken("gamma")
	root.ok("POST", "/api/v1/me/tokens", map[string]any{"name": "console", "scopes": []string{"admin:read"}})
	account := root.ok("POST", "/api/v1/admin/service-accounts", map[string]any{"name": "Robot"})["id"].(string)
	root.ok("POST", "/api/v1/admin/service-accounts/"+account+"/tokens", map[string]any{"name": "robot"})
	ended, _ := member.makeToken("ended lately")
	member.ok("DELETE", "/api/v1/me/tokens/"+ended, nil)
	long, _ := member.makeToken("ended long ago")
	e.sql("UPDATE api_tokens SET revoked_at = now() - interval '40 days', created_at = now() - interval '50 days' WHERE id = $1", long)
	e.sql("UPDATE api_tokens SET last_used_at = now() - interval '40 days' WHERE id = $1", used)
	e.sql("UPDATE api_tokens SET last_used_at = now(), created_at = now() - interval '60 days' WHERE name = 'gamma'")
	e.sql("UPDATE api_tokens SET created_at = now() - interval '60 days' WHERE name IN ('alpha', 'beta', 'console', 'robot')")
	return root, guest
}

// listsAs fails unless the list with a query holds these names, in this order when ordered.
func listsAs(t *testing.T, root *user, query string, ordered bool, want ...string) {
	t.Helper()
	names, total := listedTokens(t, root, query)
	if !ordered {
		names = slices.Sorted(slices.Values(names))
	}
	if !slices.Equal(names, want) || total != len(names) {
		t.Errorf("%q lists %q (total %d), want %q", query, names, total, want)
	}
}

// The administrator's list (ADM-194, ADM-195): every filter narrows and every sort orders on the
// server; an ended token stays listed for 30 days; an unknown value is refused, never ignored.
func TestTheListOfEveryTokenFiltersAndSorts(t *testing.T) {
	e := newEnv(t)
	root, guest := listWorld(e)
	live := []string{"alpha", "beta", "console", "gamma", "helper", "robot"}
	listsAs(t, root, "", false, "alpha", "beta", "console", "ended lately", "gamma", "helper", "robot")
	listsAs(t, root, "?state=live", false, live...)
	listsAs(t, root, "?state=ended", false, "ended lately")
	listsAs(t, root, "?q=ALP", false, "alpha")
	listsAs(t, root, "?q=gus@", false, "gamma")
	listsAs(t, root, "?owner_id="+guest.id, false, "gamma")
	listsAs(t, root, "?owner_type=service", false, "robot")
	listsAs(t, root, "?owner_type=guest", false, "gamma")
	listsAs(t, root, "?assistant=true", false, "helper")
	listsAs(t, root, "?reach=administration", false, "console")
	listsAs(t, root, "?reach=changes", false, "helper")
	listsAs(t, root, "?state=live&reach=reads", false, "alpha", "beta", "gamma", "robot")
	listsAs(t, root, "?unused_days=30", false, "alpha", "beta", "console", "robot")
	// Never used first, then the oldest use; reversed, the latest use first. Ties go newest first.
	listsAs(t, root, "?state=live&sort=last_used", true, "helper", "alpha", "console", "robot", "beta", "gamma")
	listsAs(t, root, "?state=live&sort=-last_used", true, "gamma", "beta", "helper", "alpha", "console", "robot")
	e.sql("UPDATE api_tokens SET expires_at = now() + interval '2 days' WHERE name = 'robot'")
	if names, _ := listedTokens(t, root, "?state=live&sort=expires"); names[0] != "robot" {
		t.Fatalf("by end date: %v", names)
	}
	if names, total := listedTokens(t, root, "?limit=2&offset=1"); len(names) != 2 || total != 7 {
		t.Fatalf("a page of two from the second: %v of %d", names, total)
	}
	for _, bad := range []string{"state=gone", "reach=all", "owner_type=robot", "assistant=maybe", "unused_days=-1",
		"unused_days=x", "owner_id=nobody", "sort=name", "sort=-created"} {
		root.want(http.StatusBadRequest, "GET", listRoute+"?"+bad, nil)
	}
	root.want(http.StatusOK, "GET", listRoute+"?q="+url.QueryEscape(strings.Repeat("x", 300)), nil)
}
