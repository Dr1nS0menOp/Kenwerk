// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/automation"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// Templates of rules on the server (spec 127, wave AT1; PLT-190 to PLT-194): the list every client
// reads, and a rule made from a template with choices, which may fill only what the template marks.

// templatesOf reads the list of templates of a place, by key.
func templatesOf(t *testing.T, u *user, scope string) (sections []any, byKey map[string]map[string]any, order []string) {
	t.Helper()
	got := u.ok("GET", "/api/v1/rule-templates?scope="+scope, nil)
	byKey = map[string]map[string]any{}
	for _, raw := range got["templates"].([]any) {
		tpl := raw.(map[string]any)
		key := tpl["key"].(string)
		byKey[key] = tpl
		order = append(order, key)
	}
	return got["sections"].([]any), byKey, order
}

func TestTheListOfTemplatesHoldsEveryTemplateOfThePlaceInTheOrderOfItsSections(t *testing.T) {
	e := newEnv(t)
	owner, _, _, _ := ruleTeam(t, e)
	sections, inSpace, order := templatesOf(t, owner, "space")
	if len(sections) != 6 || sections[0] != "order" || sections[5] != "ai" {
		t.Fatalf("sections: %v", sections)
	}
	if want := len(automation.TemplatesFor(automation.ForSpace, nil)); len(inSpace) != want || len(order) != want {
		t.Fatalf("%d templates for a space, the catalogue has %d", len(inSpace), want)
	}
	rank := func(key string) int { return slices.Index(sections, any(inSpace[key]["section"])) }
	if !slices.IsSortedFunc(order, func(a, b string) int { return rank(a) - rank(b) }) {
		t.Fatalf("the templates are not in the order of the sections: %v", order)
	}
	_, inInstance, _ := templatesOf(t, owner, "instance")
	if _, ok := inInstance["archiveLabelled"]; ok {
		t.Fatal("a template that goes through the pages of a space is offered to the instance")
	}
	if _, ok := inSpace["archiveLabelled"]; !ok {
		t.Fatal("the template of the pages of a space is not offered to a space")
	}
}

func TestTheListOfTemplatesSaysWhatACardNeeds(t *testing.T) {
	e := newEnv(t)
	owner, _, _, _ := ruleTeam(t, e)
	_, byKey, _ := templatesOf(t, owner, "space")
	archive := byKey["archiveInactive"]
	if archive["dangerous"] != true || archive["trigger"] != "schedule" || archive["title"] == "" || archive["description"] == "" {
		t.Fatalf("archiveInactive: %v", archive)
	}
	if label := byKey["labelNew"]; label["dangerous"] != false || len(label["choices"].([]any)) != 0 {
		t.Fatalf("labelNew: %v", label)
	}
	if tools := byKey["sendPublished"]["tools"].([]any); !slices.Equal(tools, []any{"kenwerk", "webhooks"}) {
		t.Fatalf("tools of sendPublished: %v", tools)
	}
	if _, ok := byKey["restrictOnMove"]["definition"].(map[string]any)["trigger"]; !ok {
		t.Fatal("a template does not carry the rule it starts as")
	}
}

func TestTheListOfTemplatesNeedsAScopeThatIsSpaceOrInstanceAndASignedInPerson(t *testing.T) {
	e := newEnv(t)
	owner, reader, _, _ := ruleTeam(t, e)
	for _, scope := range []string{"", "everywhere", "Space", "space,instance"} {
		owner.want(http.StatusBadRequest, "GET", "/api/v1/rule-templates?scope="+scope, nil)
	}
	if resp, _ := e.do(e.client(), "GET", "/api/v1/rule-templates?scope=space", ""); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("someone who is not signed in read the templates: %d", resp.StatusCode)
	}
	if status, _ := e.doToken(reader.scopedToken("people:read"), "GET", "/api/v1/rule-templates?scope=space", nil); status != http.StatusForbidden {
		t.Fatalf("a token without content:read read the templates: %d", status)
	}
	if status, _ := e.doToken(reader.scopedToken("content:read"), "GET", "/api/v1/rule-templates?scope=space", nil); status != http.StatusOK {
		t.Fatalf("a token with content:read could not read the templates: %d", status)
	}
}

// fromTemplate is the body of a request for a rule from a template.
func fromTemplate(key string, choices map[string]any) map[string]any {
	return map[string]any{"from_template": key, "choices": choices}
}

func rulesStored(e *env) int { return e.count("SELECT count(*) FROM automation_rules") }

// ruleMade is the part of a stored rule these tests read back.
type ruleMade struct {
	Name         string `json:"name"`
	Description  string `json:"description"`
	Enabled      bool   `json:"enabled"`
	FromTemplate string `json:"from_template"`
	Problems     []any  `json:"problems"`
	Definition   struct {
		Trigger struct {
			Kind string `json:"kind"`
		} `json:"trigger"`
		Actions []struct {
			Label string `json:"label"`
		} `json:"actions"`
	} `json:"definition"`
}

// labelsOfSteps lists the label each step of the rule names, in order.
func (r ruleMade) labelsOfSteps() []string {
	labels := make([]string, 0, len(r.Definition.Actions))
	for _, step := range r.Definition.Actions {
		labels = append(labels, step.Label)
	}
	return labels
}

func TestARuleFromATemplateIsSavedOffWithTheDefinitionOfTheCatalogue(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	made := owner.want(http.StatusCreated, "POST", "/api/v1/spaces/"+space+"/rules", fromTemplate("replaceLabel", map[string]any{"from": "draft", "to": "ready"}))
	var rule ruleMade
	if err := json.Unmarshal([]byte(made), &rule); err != nil {
		t.Fatal(err)
	}
	if rule.Enabled || rule.FromTemplate != "replaceLabel" || len(rule.Problems) != 0 {
		t.Fatalf("rule: %s", made)
	}
	if rule.Name != "Replace one label by another" || !strings.HasPrefix(rule.Description, "Every week") {
		t.Fatalf("the name and the line of the template were not kept: %q, %q", rule.Name, rule.Description)
	}
	if got := rule.labelsOfSteps(); rule.Definition.Trigger.Kind != "schedule" || !slices.Equal(got, []string{"draft", "draft", "ready"}) {
		t.Fatalf("definition: %s", made)
	}
}

func TestTheAuditLogNamesTheTemplateARuleCameFrom(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	owner.want(http.StatusCreated, "POST", "/api/v1/spaces/"+space+"/rules", fromTemplate("replaceLabel", map[string]any{"from": "draft", "to": "ready"}))
	if e.auditActions("rule.created") != 1 {
		t.Fatal("making the rule is not in the audit log")
	}
	if got := e.count(`SELECT count(*) FROM audit_entries WHERE action = 'rule.created' AND payload LIKE '%replaceLabel%'`); got != 1 {
		t.Fatalf("the audit event does not say which template the rule came from: %d", got)
	}
}

func TestAChoiceLeftOutIsAProblemOfTheRuleAndTheRuleStaysOff(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	made := owner.ok("POST", "/api/v1/spaces/"+space+"/rules", map[string]any{"from_template": "restrictOnMove"})
	problems := made["problems"].([]any)
	if len(problems) != 1 || problems[0].(map[string]any)["code"] != "choose_group" || made["enabled"] != false {
		t.Fatalf("a restriction with no group: %v", made)
	}
}

// refused makes a request for a rule that must be refused, and sees that nothing was stored.
func refused(t *testing.T, e *env, u *user, path string, body any, status int, code string) {
	t.Helper()
	before := rulesStored(e)
	out := u.want(status, "POST", path, body)
	if got := errorCode(t, out); got != code {
		t.Errorf("%v: the code is %q, wanted %q (%s)", body, got, code, out)
	}
	if rulesStored(e) != before {
		t.Errorf("%v: a rule was stored", body)
	}
}

func TestAChoiceCannotReachAStepATriggerAnAccountOrAScopeThroughTheApi(t *testing.T) {
	e := newEnv(t)
	owner, reader, space, _ := ruleTeam(t, e)
	path := "/api/v1/spaces/" + space + "/rules"
	notAField := []string{"actions", "trigger", "definition", "account_id", "spaces", "type", "steps", "conditions", "enabled", "take_over", "format",
		"from_template", "name", "labels", "Label", " label"}
	for _, name := range notAField {
		refused(t, e, owner, path, fromTemplate("replaceLabel", map[string]any{name: "x"}), http.StatusBadRequest, "unknown_choice")
	}
	smuggled := []any{map[string]any{"type": "delete"}, []any{map[string]any{"type": "delete"}}, map[string]any{"account_id": reader.id}, true, 3, nil}
	for _, value := range smuggled {
		refused(t, e, owner, path, fromTemplate("replaceLabel", map[string]any{"from": value}), http.StatusBadRequest, "choice_not_valid")
	}
	// The fields of the request that are not choices: each would make the rule more than its template.
	refused(t, e, owner, path, map[string]any{"from_template": "labelNew", "account_id": reader.id}, http.StatusBadRequest, "template_request_only")
	refused(t, e, owner, path, map[string]any{"from_template": "labelNew", "choices": map[string]any{}, "take_over": true}, http.StatusBadRequest, "template_request_only")
	refused(t, e, owner, path, map[string]any{"from_template": "labelNew", "confirm_dangerous": "abc"}, http.StatusBadRequest, "template_request_only")
	refused(t, e, owner, path, map[string]any{"from_template": "labelNew", "format": 2}, http.StatusBadRequest, "template_request_only")
	refused(t, e, owner, path, map[string]any{"from_template": "labelNew", "enabled": true}, http.StatusBadRequest, "template_starts_off")
	// A definition beside a template is a second source of steps.
	refused(t, e, owner, path, map[string]any{"from_template": "labelNew", "choices": map[string]any{},
		"definition": onComment(map[string]any{"type": "delete"})}, http.StatusBadRequest, "template_with_definition")
	refused(t, e, owner, path, map[string]any{"choices": map[string]any{"label": "x"}}, http.StatusBadRequest, "choices_need_template")
	refused(t, e, owner, path, fromTemplate("noSuchTemplate", map[string]any{}), http.StatusBadRequest, "unknown_template")
	refused(t, e, owner, "/api/v1/admin/rules", fromTemplate("archiveLabelled", map[string]any{}), http.StatusBadRequest, "template_not_for_place")
	// Fields that no request holds are not read: the body is refused before anything is built.
	owner.want(http.StatusBadRequest, "POST", path, map[string]any{"from_template": "labelNew", "trigger": map[string]any{"kind": "page.edited"}})
	owner.want(http.StatusBadRequest, "POST", path, map[string]any{"from_template": "labelNew", "actions": []any{}})
	owner.want(http.StatusBadRequest, "POST", path, map[string]any{"from_template": "labelNew", "spaces": []string{space}})
}

func TestAServiceAccountCannotBeChosenThroughATemplate(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	robot, err := e.app.Identity().CreateServiceAccount(context.Background(), identity.SystemCaller("test"), "Robot")
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/spaces/" + space + "/rules"
	asked := fromTemplate("labelNew", map[string]any{})
	asked["account_id"] = robot.ID.String()
	refused(t, e, owner, path, asked, http.StatusBadRequest, "template_request_only")
	made := owner.ok("POST", path, fromTemplate("labelNew", map[string]any{}))
	if made["account_id"] != owner.id || made["owner_id"] != owner.id {
		t.Fatalf("the rule does not act as the person who made it: %v", made)
	}
}

func TestALabelChoiceIsSavedAsAPageKeepsALabelAndAnImpossibleOneIsRefused(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	path := "/api/v1/spaces/" + space + "/rules"
	var rule ruleMade
	made := owner.want(http.StatusCreated, "POST", path, fromTemplate("replaceLabel", map[string]any{"from": "Needs Review", "to": "Done_2"}))
	if err := json.Unmarshal([]byte(made), &rule); err != nil {
		t.Fatal(err)
	}
	if got := rule.labelsOfSteps(); !slices.Equal(got, []string{"needs-review", "needs-review", "done_2"}) || len(rule.Problems) != 0 {
		t.Fatalf("the labels are not saved as a page writes them: %v, problems %v", got, rule.Problems)
	}
	for _, bad := range []string{"Done!", strings.Repeat("a", 65), "a\u200bb", "{page.title}"} {
		refused(t, e, owner, path, fromTemplate("replaceLabel", map[string]any{"from": "ok", "to": bad}), http.StatusBadRequest, "choice_not_valid")
	}
}

func TestOnlyARuleTheServerBuiltFromATemplateIsSaidToBeBuiltFromIt(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	path := "/api/v1/spaces/" + space + "/rules"
	definition := onComment(map[string]any{"type": "add_label", "label": "x"})
	// A key of the catalogue on a rule with a definition of its own: kept, as the editor sends it, but the
	// audit log does not say the server built it.
	named := ruleBody("Named", false, definition)
	named["from_template"] = "labelNew"
	if got := owner.ok("POST", path, named)["from_template"]; got != "labelNew" {
		t.Fatalf("a key of the catalogue was not kept: %v", got)
	}
	// A key that is no template is not kept, in a request or in a file of rules.
	claimed := ruleBody("Claimed", false, definition)
	claimed["from_template"] = "madeUpByAClient"
	if got := owner.ok("POST", path, claimed)["from_template"]; got != "" {
		t.Fatalf("a key that names no template was kept: %v", got)
	}
	imported := ruleBody("Imported", false, definition)
	imported["from_template"] = "madeUpByAClient"
	owner.ok("POST", path+"/import", importBody(imported))
	if got := e.count(`SELECT count(*) FROM automation_rules WHERE from_template = 'madeUpByAClient'`); got != 0 {
		t.Fatalf("%d rules kept a key that names no template", got)
	}
	owner.ok("POST", path, fromTemplate("replaceLabel", map[string]any{"from": "a", "to": "b"}))
	if got := e.count(`SELECT count(*) FROM audit_entries WHERE action = 'rule.created' AND payload LIKE '%madeUpByAClient%'`); got != 0 {
		t.Fatalf("the audit log names a template that does not exist: %d", got)
	}
	if got := e.count(`SELECT count(*) FROM audit_entries WHERE action = 'rule.created' AND payload LIKE '%built_from_template%'`); got != 1 {
		t.Fatalf("%d audit entries say a rule was built from a template, want the one the server built", got)
	}
	if got := e.count(`SELECT count(*) FROM audit_entries WHERE action = 'rule.created' AND payload LIKE '%labelNew%'`); got != 1 {
		t.Fatalf("the audit entry of the named template is missing: %d", got)
	}
}

func TestChoicesBelongOnlyToMakingARuleNeverToChangingOrImportingOne(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	id := owner.rule(space, "Tag", onComment(map[string]any{"type": "add_label", "label": "x"}))
	changed := ruleBody("Tag", false, onComment(map[string]any{"type": "add_label", "label": "x"}))
	changed["choices"] = map[string]any{"label": "y"}
	owner.want(http.StatusBadRequest, "PUT", "/api/v1/rules/"+id, changed)
	before := rulesStored(e)
	owner.want(http.StatusBadRequest, "POST", "/api/v1/spaces/"+space+"/rules/import",
		map[string]any{"rules": []any{map[string]any{"name": "x", "definition": onComment(map[string]any{"type": "add_label", "label": "x"}), "choices": map[string]any{}}}})
	if rulesStored(e) != before {
		t.Fatal("a rule was imported with choices")
	}
}

func TestSomeoneWhoMayNotManageRulesCannotMakeOneFromATemplate(t *testing.T) {
	e := newEnv(t)
	_, reader, space, _ := ruleTeam(t, e)
	before := rulesStored(e)
	if status, _ := reader.do("POST", "/api/v1/spaces/"+space+"/rules", fromTemplate("labelNew", map[string]any{})); status != http.StatusForbidden && status != http.StatusNotFound {
		t.Fatalf("a reader made a rule: %d", status)
	}
	if status, _ := reader.do("POST", "/api/v1/admin/rules", fromTemplate("labelNew", map[string]any{})); status != http.StatusForbidden && status != http.StatusNotFound {
		t.Fatalf("a reader made a rule of the instance: %d", status)
	}
	if rulesStored(e) != before {
		t.Fatal("a rule was stored")
	}
}

// choiceFor gives a value a template's choice accepts, from what the list says about it.
func choiceFor(slot map[string]any, w templateWorld) any {
	switch slot["kind"] {
	case "id":
		switch slot["about"] {
		case "group":
			return w.group
		case "page":
			return w.page
		case "template":
			return w.template
		}
		return w.owner.id
	case "ids":
		return []string{w.owner.id}
	case "days":
		return 30
	}
	if slot["about"] == "address" {
		return "https://hooks.example.org/in"
	}
	return "chosen"
}

type templateWorld struct {
	owner       *user
	space, page string
	group       string
	// template is a page template of the space, for the choice of one.
	template string
}

// newTemplateWorld is a space with what the choices of the templates name.
func newTemplateWorld(owner *user, space, page string) templateWorld {
	owner.e.t.Helper()
	template := owner.ok("POST", "/api/v1/spaces/"+space+"/templates", map[string]any{"name": "Minutes", "document": para("x")})["id"].(string)
	return templateWorld{owner: owner, space: space, page: page, group: owner.groupWith("Everyone", owner), template: template}
}

// onlyHostsNotAllowed says whether every problem of a rule is that its address is not allowed on this
// installation, which a test environment does not set up.
func onlyHostsNotAllowed(problems []any) bool {
	for _, p := range problems {
		if p.(map[string]any)["code"] != "host_not_allowed" {
			return false
		}
	}
	return true
}

func TestEveryTemplateMakesARuleThatPassesTheServersCheckOnceItsChoicesAreMade(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	w := newTemplateWorld(owner, space, page)
	for _, scope := range []string{"space", "instance"} {
		_, byKey, order := templatesOf(t, owner, scope)
		path := "/api/v1/spaces/" + space + "/rules"
		if scope == "instance" {
			path = "/api/v1/admin/rules"
		}
		for _, key := range order {
			choices := map[string]any{}
			for _, raw := range byKey[key]["choices"].([]any) {
				slot := raw.(map[string]any)
				choices[slot["name"].(string)] = choiceFor(slot, w)
			}
			made := owner.ok("POST", path, fromTemplate(key, choices))
			if problems, _ := made["problems"].([]any); !onlyHostsNotAllowed(problems) {
				t.Errorf("%s in %s: the rule has problems: %v", key, scope, problems)
			}
			if made["enabled"] != false || made["from_template"] != key {
				t.Errorf("%s in %s: %v", key, scope, made)
			}
		}
	}
}

func TestEveryTemplateRunsAsATestOnData(t *testing.T) {
	e := newEnv(t)
	owner, _, space, page := ruleTeam(t, e)
	w := newTemplateWorld(owner, space, page)
	_, byKey, order := templatesOf(t, owner, "space")
	for _, key := range order {
		choices := map[string]any{}
		for _, raw := range byKey[key]["choices"].([]any) {
			slot := raw.(map[string]any)
			choices[slot["name"].(string)] = choiceFor(slot, w)
		}
		made := owner.ok("POST", "/api/v1/spaces/"+space+"/rules", fromTemplate(key, choices))
		if problems, _ := made["problems"].([]any); len(problems) > 0 {
			continue // an address that is not allowed here: the check test above covers it
		}
		out := owner.ok("POST", "/api/v1/rules/"+made["id"].(string)+"/test", map[string]any{"page_id": page})
		for _, raw := range out["steps"].([]any) {
			if step := raw.(map[string]any); step["state"] == "failed" {
				t.Errorf("%s: a step failed in the test: %v", key, step)
			}
		}
		switch out["outcome"] {
		case "would_run", "conditions_not_met", "test_the_scope", "other_kind":
		default:
			t.Errorf("%s: the test says %v", key, out["outcome"])
		}
	}
}

// The templates that were the least certain when they were written (spec 127, part 3) are run for
// real, not only tried; the one that tells the owner of a deleted page is in rule_at2_flows_test.go.

// The template about a refused file is listed only while the virus scanner is on (wave AT2).
func TestTheTemplateAboutARefusedFileNeedsTheVirusScanner(t *testing.T) {
	e := newEnv(t)
	root := admin(e)
	listed := func() bool {
		_, byKey, _ := templatesOf(t, root, "instance")
		_, found := byKey["refusedFileAlert"]
		return found
	}
	body := fromTemplate("refusedFileAlert", nil)
	if listed() {
		t.Fatal("listed without a scanner")
	}
	if out := root.want(http.StatusBadRequest, "POST", "/api/v1/admin/rules", body); errorCode(t, out) != "template_needs_virus_scanner" {
		t.Fatal(out)
	}
	setScanning(root, true)
	if !listed() {
		t.Fatal("not listed with a scanner")
	}
}

func ruleDefinitionOf(u *user, id string) map[string]any {
	return u.ok("GET", "/api/v1/rules/"+id, nil)["definition"].(map[string]any)
}

func TestANewDatabaseGetsTheCommentOfItsTemplate(t *testing.T) {
	e := newEnv(t)
	owner, _, space, _ := ruleTeam(t, e)
	made := owner.ok("POST", "/api/v1/spaces/"+space+"/rules", map[string]any{"from_template": "newDatabaseNote"})
	id := made["id"].(string)
	owner.ok("PUT", "/api/v1/rules/"+id, ruleBody(made["name"].(string), true, ruleDefinitionOf(owner, id)))
	database := owner.ok("POST", "/api/v1/pages", databaseBody(space))["id"].(string)
	e.settle()
	if n := e.count("SELECT count(*) FROM comments WHERE page_id = $1 AND body::text LIKE '%Say what each column holds.%'", database); n != 1 {
		t.Fatalf("comments on the new database: %d; runs: %v", n, owner.ok("GET", "/api/v1/rules/"+id+"/runs", nil)["runs"])
	}
}
