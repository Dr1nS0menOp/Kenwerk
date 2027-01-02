// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"encoding/csv"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// What an app or an API token did as a person is shown as such beside that person, in the log of
// the space and in that of the installation (spec 096).

const (
	pageLabelled  = "page.labelled"
	labelBody     = `{"label":"through"}`
	adminLabelled = "/api/v1/admin/audit-events?action=" + pageLabelled
)

func labelsAddress(page string) string { return "/api/v1/pages/" + page + "/labels" }

func spaceLog(space string) string { return "/api/v1/spaces/" + space + "/audit" }

// throughRow is an event as either log answers it.
type throughRow struct {
	Action    string         `json:"action"`
	ActorType string         `json:"actor_type"`
	ActorID   string         `json:"actor_id"`
	ObjectID  string         `json:"object_id"`
	Via       map[string]any `json:"via"`
	ViaName   string         `json:"via_name"`
}

// throughOf reads a log as u and gives its newest event of an action by actor.
func throughOf(u *user, path, action, actor string) throughRow {
	u.e.t.Helper()
	var answer struct {
		Events []throughRow `json:"events"`
	}
	if err := json.Unmarshal([]byte(u.want(http.StatusOK, "GET", path, nil)), &answer); err != nil {
		u.e.t.Fatal(err)
	}
	i := slices.IndexFunc(answer.Events, func(r throughRow) bool { return r.Action == action && r.ActorID == actor })
	if i < 0 {
		u.e.t.Fatalf("%s holds no %s: %+v", path, action, answer.Events)
	}
	return answer.Events[i]
}

// auditedSpace is a space with an owner and someone who only reads its log.
type auditedSpace struct {
	root, owner, auditor *user
	space, home          string
}

func newAuditedSpace(e *env) auditedSpace {
	e.t.Helper()
	w := auditedSpace{root: admin(e), owner: e.user("owner@example.com", identity.PermUseProduct, identity.PermCreateSpace),
		auditor: e.user("auditor@example.com", identity.PermUseProduct)}
	w.space, w.home = w.owner.space("ENG")
	grantExactly(w.owner, w.space, w.auditor.id, permissions.SpaceView, permissions.SpaceAudit)
	return w
}

// token makes a token named "Nightly sums" for the owner.
func (w auditedSpace) token(scopes ...string) (id, secret string) {
	w.owner.e.t.Helper()
	made := w.owner.ok("POST", "/api/v1/me/tokens", map[string]any{"name": "Nightly sums", "scopes": scopes})
	return made["token"].(map[string]any)["id"].(string), made["secret"].(string)
}

func TestBothLogsNameTheAppAChangeCameThrough(t *testing.T) {
	e := newEnv(t)
	w := newAuditedSpace(e)
	app := e.registerApp(w.root)
	client := e.httpMCPClient(app.connect(w.owner, []string{"content:read", "content:write"}, nil).access)
	call := map[string]any{"method": "POST", "path": labelsAddress(w.home), "body": map[string]any{"label": "through"}}
	if out, failed := client.call("call_api", call); failed {
		t.Fatalf("the app's change: %s", out)
	}

	inSpace := throughOf(w.auditor, spaceLog(w.space), pageLabelled, w.owner.id)
	if inSpace.ViaName != "Test assistant" || inSpace.Via["kind"] != audit.ViaGrant || inSpace.Via["assistant"] != true {
		t.Errorf("the log of the space: %+v", inSpace)
	}
	// The screen looks up only an actor that is a person.
	if inSpace.ActorType != audit.ActorUser {
		t.Errorf("the log of the space does not say that a person did it: %+v", inSpace)
	}
	if len(inSpace.Via) != 2 {
		t.Errorf("the log of the space tells more of the connection than its kind: %v", inSpace.Via)
	}
	installation := throughOf(w.root, adminLabelled, pageLabelled, w.owner.id)
	if installation.ViaName != "Test assistant" || installation.Via["client_name"] != "Test assistant" {
		t.Errorf("the log of the installation: %+v", installation)
	}

	w.owner.ok("POST", labelsAddress(w.home), map[string]any{"label": "by-hand"})
	if byHand := throughOf(w.auditor, spaceLog(w.space), pageLabelled, w.owner.id); byHand.Via != nil || byHand.ViaName != "" {
		t.Errorf("a change in the browser says that it came through something: %+v", byHand)
	}
}

// The name of a token is what its owner typed, so the log of a space gives it to the owner alone.
// An administrator reads it in the list of tokens too, and so in the log of the installation.
func TestTheLogOfASpaceKeepsTheNameOfAnotherPersonsToken(t *testing.T) {
	e := newEnv(t)
	w := newAuditedSpace(e)
	tokenID, secret := w.token("content:write")
	e.bearerAnswer("the token's change", "POST", labelsAddress(w.home), secret, labelBody, http.StatusOK)

	if out := w.auditor.want(http.StatusOK, "GET", spaceLog(w.space), nil); strings.Contains(out, "Nightly sums") {
		t.Errorf("another person reads the name of the token: %s", out)
	}
	seen := throughOf(w.auditor, spaceLog(w.space), pageLabelled, w.owner.id)
	if seen.Via["kind"] != audit.ViaToken || seen.Via["assistant"] != false || len(seen.Via) != 2 {
		t.Errorf("another person must see that it was a token, and no more: %+v", seen)
	}
	if own := throughOf(w.owner, spaceLog(w.space), pageLabelled, w.owner.id); own.ViaName != "Nightly sums" {
		t.Errorf("the owner of the token: %+v", own)
	}
	if installation := throughOf(w.root, adminLabelled, pageLabelled, w.owner.id); installation.ViaName != "Nightly sums" {
		t.Errorf("an administrator: %+v", installation)
	}

	e.sql("DELETE FROM api_tokens WHERE id = $1", tokenID)
	gone := throughOf(w.root, adminLabelled, pageLabelled, w.owner.id)
	if gone.ViaName != "" || gone.Via["token_id"] != tokenID {
		t.Errorf("a token that is gone has no name left, and the event still holds its id: %+v", gone)
	}
}

// How a change came is about the person, not about the page, so a hidden page keeps it too.
func TestTheLogOfASpaceSaysHowAChangeOfAHiddenPageCame(t *testing.T) {
	e := newEnv(t)
	w := newAuditedSpace(e)
	page := w.owner.page(w.space, nil, "Hidden plan", "x")
	w.owner.restrict(page, "view", w.owner.id)
	secret := assistantToken(w.owner, []string{"content:write"}, "")
	e.bearerAnswer("the assistant's change", "POST", labelsAddress(page), secret, labelBody, http.StatusOK)

	seen := throughOf(w.auditor, spaceLog(w.space), pageLabelled, w.owner.id)
	if seen.ObjectID != "" {
		t.Fatalf("the hidden page shows: %+v", seen)
	}
	if seen.Via["assistant"] != true {
		t.Errorf("a change through an assistant looks like one by hand: %+v", seen)
	}
}

// Work that goes on after the request is still the token's work.
func TestWorkInTheBackgroundStaysWithTheTokenThatAskedForIt(t *testing.T) {
	e := newEnv(t)
	w := newAuditedSpace(e)
	_, secret := w.token("spaces:manage")
	out := e.bearerAnswer("an action on many pages", "POST", "/api/v1/spaces/"+w.space+"/content/run", secret,
		mustJSON(t, map[string]any{"action": "label_add", "page_ids": []string{w.home}, "label": "through"}), http.StatusAccepted)
	var job struct {
		ID string `json:"job_id"`
	}
	if err := json.Unmarshal([]byte(out), &job); err != nil {
		t.Fatal(err)
	}
	e.runJob(w.owner, job.ID)
	if got := throughOf(w.owner, spaceLog(w.space), pageLabelled, w.owner.id); got.ViaName != "Nightly sums" {
		t.Errorf("the job forgot what asked for it: %+v", got)
	}
}

func TestAScheduledPublishStaysWithTheTokenThatPlannedIt(t *testing.T) {
	e := newEnv(t)
	w := newAuditedSpace(e)
	_, secret := w.token("content:write")
	page := w.owner.page(w.space, nil, "Plan", "first")
	schedule := "/api/v1/pages/" + page + "/schedule"
	const later = "2099-01-01T00:00:00Z"
	publishNow := func() throughRow {
		t.Helper()
		e.makeDue(page)
		runDue(e)
		return throughOf(w.owner, spaceLog(w.space), "page.published", w.owner.id)
	}

	w.owner.saveDraft(page, "Plan", 1, "second")
	e.bearerAnswer("the token plans", "PUT", schedule, secret, `{"at":"`+later+`"}`, http.StatusNoContent)
	if got := publishNow(); got.ViaName != "Nightly sums" {
		t.Errorf("the planned publish forgot what planned it: %+v", got)
	}

	w.owner.saveDraft(page, "Plan", 2, "third")
	e.bearerAnswer("the token plans again", "PUT", schedule, secret, `{"at":"`+later+`"}`, http.StatusNoContent)
	w.owner.want(http.StatusNoContent, "PUT", schedule, map[string]any{"at": later})
	if got := publishNow(); got.Via != nil {
		t.Errorf("the person planned it anew by hand, and it still counts as the token's: %+v", got)
	}
}

// The export holds the same credential as the log, and the chain holds.
func TestTheExportOfTheLogSaysHowAChangeCame(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	_, home := root.space("ENG")
	secret := assistantToken(root, []string{"content:write"}, "")
	e.bearerAnswer("the assistant's change", "POST", labelsAddress(home), secret, labelBody, http.StatusOK)

	rows, err := csv.NewReader(strings.NewReader(root.want(http.StatusOK, "GET", "/api/v1/admin/audit-events/export?action="+pageLabelled, nil))).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	last := len(audit.CSVHeader) - 1
	if audit.CSVHeader[last] != "via" || len(rows) < 2 {
		t.Fatalf("the export: %v", rows)
	}
	var via audit.Via
	if err := json.Unmarshal([]byte(rows[1][last]), &via); err != nil || via.Kind != audit.ViaToken || !via.Assistant || via.TokenID == "" {
		t.Errorf("the credential in the export: %v %+v", err, via)
	}
	if got := root.ok("GET", "/api/v1/admin/audit-events/verify", nil); got["ok"] != true {
		t.Errorf("the chain: %v", got)
	}
}
