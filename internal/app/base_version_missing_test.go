// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"net/http"
	"strings"
	"testing"
)

const baseVersionMissing = "base_version_missing"

// A change that does not say which version it was made on is told exactly that. Nobody else changed
// anything, so the answer of a real conflict would send its sender looking for a change that is not
// there.
func TestAChangeWithoutBaseVersionIsToldThatItIsMissing(t *testing.T) {
	w := newControlWorld(newEnv(t), "ENG")
	page := w.admin.page(w.space, nil, "Plan", "first")
	workflow := w.admin.ok("GET", "/api/v1/workflows/"+w.workflow, nil)
	tests := map[string]struct {
		method, path string
		body         map[string]any
	}{
		"a publish":  {"POST", "/api/v1/pages/" + page + "/publish", map[string]any{"title": "Plan", "document": para("second")}},
		"a draft":    {"PUT", "/api/v1/pages/" + page + "/draft", map[string]any{"title": "Plan", "document": para("second")}},
		"a null":     {"POST", "/api/v1/pages/" + page + "/publish", map[string]any{"title": "Plan", "document": para("second"), "base_version": nil}},
		"a workflow": {"PUT", "/api/v1/workflows/" + w.workflow, map[string]any{"name": workflow["name"], "description": "", "definition": workflow["definition"]}},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			out := w.admin.want(http.StatusBadRequest, test.method, test.path, test.body)
			if errorCode(t, out) != baseVersionMissing || !strings.Contains(out, `"field":"base_version"`) || strings.Contains(out, "omeone else") {
				t.Errorf("without base_version: %s", out)
			}
			test.body["base_version"] = 0
			if test.method == http.MethodPut && strings.HasSuffix(test.path, "/draft") {
				w.admin.ok(test.method, test.path, test.body)
				return
			}
			if out := w.admin.want(http.StatusConflict, test.method, test.path, test.body); errorCode(t, out) != "version_conflict" {
				t.Errorf("on an older version: %s", out)
			}
		})
	}
}

// A text with proposals is held against the shared ones first, and that answer says that the version
// changed too. Without a base version nobody knows whether it did.
func TestAPublishWithProposalsWithoutBaseVersionIsToldThatItIsMissing(t *testing.T) {
	p := newTurns(t)
	p.share(p.anna, sharing(1, 0, proposing(added(proposalID(1), p.anna.id))))
	publish := "/api/v1/pages/" + p.page + "/publish"
	body := sharing(1, 0, proposing(added(proposalID(2), p.bruno.id)))
	delete(body, "base_version")
	if out := p.bruno.want(http.StatusBadRequest, "POST", publish, body); errorCode(t, out) != baseVersionMissing {
		t.Errorf("without base_version: %s", out)
	}
	// Who replaces whatever version is there needs none, and still hears of the proposals.
	body["overwrite"] = true
	p.refused(p.bruno, body, "proposals_conflict")
	// So does who says on which older version the text was made.
	if told := p.refused(p.bruno, sharing(0, 0, body["document"].(map[string]any)), "proposals_conflict"); told.param("proposals", "version_changed") != "true" {
		t.Errorf("on an older version: %+v", told)
	}
	p.wantState(proposalID(1), "open")
}

// A page without a version has nothing to build on, so its first text needs no base_version, and
// neither does a publish that says it replaces whatever is there.
func TestAChangeThatReplacesNothingNeedsNoBaseVersion(t *testing.T) {
	e := newEnv(t)
	owner, _, viewer, space := e.team("ENG")
	made := owner.ok("POST", "/api/v1/pages", map[string]any{"space_id": space, "parent_id": nil, "title": "New"})
	path := "/api/v1/pages/" + made["id"].(string)
	owner.ok("PUT", path+"/draft", map[string]any{"title": "New", "document": para("first")})
	owner.ok("POST", path+"/publish", map[string]any{"title": "New", "document": para("first")})
	owner.ok("POST", path+"/publish", map[string]any{"title": "New", "document": para("second"), "overwrite": true})

	// Someone who may not edit hears that, and nothing of versions.
	viewer.want(http.StatusForbidden, "POST", path+"/publish", map[string]any{"title": "New", "document": para("x")})
	viewer.want(http.StatusForbidden, "PUT", path+"/draft", map[string]any{"title": "New", "document": para("x")})
}
