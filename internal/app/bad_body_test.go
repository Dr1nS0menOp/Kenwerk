// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/apperr"
)

// A body that cannot be read is refused with the field it is about and what belongs there. The
// answer never repeats what was sent, and never speaks of the types of the program.
func TestABodyThatCannotBeReadNamesTheFieldAndWhatWasExpected(t *testing.T) {
	e := newEnv(t)
	w := newAuditedSpace(e)
	_, secret := w.token("content:write", "content:share", "spaces:manage")
	space, page := "/api/v1/spaces/"+w.space, "/api/v1/pages/"+w.home
	tests := map[string]struct {
		method, path, body, field string
		says                      []string
	}{
		"an unknown field":       {"POST", page + "/labels", `{"label":"x","lable":"quokkaword"}`, "lable", []string{"unknown field", "label"}},
		"an unknown field below": {"POST", space + "/grants/preview", `{"subject":{"type":"user","ident":"quokkaword"},"permissions":[]}`, "subject.ident", []string{"unknown field", "id, type"}},
		"a number for text":      {"POST", page + "/labels", `{"label":12345}`, "label", []string{"must be text"}},
		"text for a number":      {"POST", page + "/publish", `{"title":"x","base_version":"quokkaword"}`, "base_version", []string{"must be a whole number"}},
		"a part of a number":     {"POST", page + "/publish", `{"title":"x","base_version":1.5}`, "base_version", []string{"must be a whole number"}},
		"text for yes or no":     {"POST", page + "/publish", `{"title":"x","overwrite":"quokkaword"}`, "overwrite", []string{"must be true or false"}},
		"text for an id":         {"POST", page + "/comments", `{"body":{},"parent_id":"quokkaword"}`, "parent_id", []string{"must be an id"}},
		"a wrong id in a list":   {"POST", space + "/content/run", `{"action":"label_add","page_ids":["` + w.home + `","quokkaword"]}`, "page_ids[1]", []string{"must be an id"}},
		"text for a time":        {"PUT", page + "/schedule", `{"at":"quokkaword"}`, "at", []string{"must be a date and time", "2026-01-31T09:00:00Z"}},
		"text for a list":        {"POST", space + "/content/run", `{"action":"label_add","page_ids":"quokkaword"}`, "page_ids", []string{"must be a list"}},
		"text for an object":     {"POST", space + "/grants/preview", `{"subject":"quokkaword"}`, "subject", []string{"must be an object"}},
		"broken JSON":            {"POST", page + "/labels", `{"label":quokkaword}`, "", []string{"not valid JSON", "byte 10"}},
		"JSON that breaks off":   {"POST", page + "/labels", `{"label":"quokkaword"`, "", []string{"not valid JSON", "ends too early"}},
		"no body":                {"POST", page + "/labels", ``, "", []string{"empty", "JSON object"}},
		"a list for a body":      {"POST", page + "/labels", `["quokkaword"]`, "", []string{"must be a JSON object"}},
		"two bodies":             {"POST", page + "/labels", `{"label":"x"} {"label":"quokkaword"}`, "", []string{"more than one"}},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			out := e.bearerAnswer(name, test.method, test.path, secret, test.body, http.StatusBadRequest)
			checkRefusedBody(t, out, test.field, test.says)
		})
	}
}

// checkRefusedBody holds a refusal to its field, if it is about one, to words it must say, and to
// saying nothing of what was sent or of the program.
func checkRefusedBody(t *testing.T, out, field string, says []string) {
	t.Helper()
	var answer struct {
		Error struct {
			Code, Message string
			Fields        []apperr.FieldProblem
		}
	}
	if err := json.Unmarshal([]byte(out), &answer); err != nil || answer.Error.Code != "bad_request" {
		t.Fatalf("no refusal of the body: %v %s", err, out)
	}
	message := answer.Error.Message
	for _, words := range append(says, field) {
		if !strings.Contains(message, words) {
			t.Errorf("the message lacks %q: %s", words, message)
		}
	}
	var named []string
	for _, f := range answer.Error.Fields {
		named = append(named, f.Field)
	}
	if strings.Join(named, ",") != field {
		t.Errorf("the fields: %v, want %q", named, field)
	}
	for _, leak := range []string{"quokkaword", "12345", "json:", "uuid", "Go ", "struct", "int", "bool"} {
		if strings.Contains(message, leak) {
			t.Errorf("the message holds %q: %s", leak, message)
		}
	}
}

// An id in a query that is no id is told by its own name, not as a fault of a body there is not.
func TestAQueryThatHoldsNoIDNamesTheParameter(t *testing.T) {
	e := newEnv(t)
	w := newAuditedSpace(e)
	out := w.owner.want(http.StatusBadRequest, "GET", "/api/v1/spaces/"+w.space+"/files?uploader=quokkaword", nil)
	if errorCode(t, out) != "bad_request" || !strings.Contains(out, "uploader") || strings.Contains(out, "body") || strings.Contains(out, "quokkaword") {
		t.Errorf("a wrong uploader: %s", out)
	}
}
