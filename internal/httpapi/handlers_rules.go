// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"net/http"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/automation"
	"github.com/kenwerk/kenwerk/internal/features"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/webhooks"
)

func (s *Server) registerRuleRoutes() {
	r := s.router
	admin := Permission(identity.PermAdministrator)
	manage := Object(permissions.SpaceAutomation)

	// Automation is an experimental part (spec 069): while it is off, every route of it
	// answers 404 experimental_off, except the list of a page, which is then empty.
	on := func(next http.HandlerFunc) http.HandlerFunc {
		return s.experimental(features.ExperimentalAutomation, next)
	}
	// The check of the screen of cards needs both parts, and stores nothing (spec 091).
	cards := func(next http.HandlerFunc) http.HandlerFunc {
		return on(s.experimental(features.ExperimentalRuleCards, next))
	}
	r.HandleFunc("GET /api/v1/spaces/{id}/rules", manage, on(s.handleSpaceRules))
	r.HandleFunc("POST /api/v1/spaces/{id}/rules", manage, on(s.handleSpaceRuleCreate))
	r.HandleFunc("POST /api/v1/spaces/{id}/rules/check", manage, cards(s.handleSpaceRuleCheck))
	r.HandleFunc("POST /api/v1/admin/rules/check", admin, cards(s.handleInstanceRuleCheck))
	s.registerRuleHelpRoutes(on)
	r.HandleFunc("GET /api/v1/rules/{id}", manage, on(s.handleRule))
	r.HandleFunc("PUT /api/v1/rules/{id}", manage, on(s.handleRuleUpdate))
	r.HandleFunc("DELETE /api/v1/rules/{id}", manage, on(s.handleRuleDelete))
	r.HandleFunc("POST /api/v1/rules/{id}/test", manage, on(s.handleRuleTest))
	s.registerRuleRunRoutes(manage, on)
	s.registerRuleSecretRoutes(manage, on)
	s.registerByHandRoutes(on)
	r.HandleFunc("GET /api/v1/admin/rules", admin, on(s.handleInstanceRules))
	r.HandleFunc("POST /api/v1/admin/rules", admin, on(s.handleInstanceRuleCreate))
	r.HandleFunc("GET /api/v1/admin/automation", admin, on(s.handleAutomationLimit))
	r.HandleFunc("PUT /api/v1/admin/automation", SessionOnly(admin), on(s.handleAutomationLimitSet))
	s.registerHookRoutes(on)

	r.HandleFunc("GET /api/v1/spaces/{id}/webhooks", manage, s.handleSpaceWebhooks)
	r.HandleFunc("POST /api/v1/spaces/{id}/webhooks", manage, s.handleSpaceWebhookCreate)
	r.HandleFunc("GET /api/v1/webhooks/{id}", manage, s.handleWebhook)
	r.HandleFunc("PATCH /api/v1/webhooks/{id}", manage, s.handleWebhookUpdate)
	r.HandleFunc("DELETE /api/v1/webhooks/{id}", manage, s.handleWebhookDelete)
	r.HandleFunc("GET /api/v1/webhooks/{id}/deliveries", manage, s.handleWebhookDeliveries)
	r.HandleFunc("POST /api/v1/webhooks/{id}/deliveries/{delivery}/resend", manage, s.handleWebhookResend)
	r.HandleFunc("POST /api/v1/webhooks/{id}/rotate", SessionOnly(manage), s.handleWebhookRotate)
	r.HandleFunc("GET /api/v1/admin/webhooks", admin, s.handleInstanceWebhooks)
	r.HandleFunc("POST /api/v1/admin/webhooks", admin, s.handleInstanceWebhookCreate)
	s.registerAutomationScreenRoutes()
}

// registerByHandRoutes registers what someone who sees a page asks of its rules: which they can
// start, to start one, and what became of it.
func (s *Server) registerByHandRoutes(on func(http.HandlerFunc) http.HandlerFunc) {
	r := s.router
	view := Object(permissions.ActionPageView)
	r.HandleFunc("GET /api/v1/pages/{id}/rules", view, s.handlePageRules)
	// The module decides: page.view for a rule with a manual trigger, otherwise its holder.
	r.HandleFunc("POST /api/v1/rules/{id}/run", view, on(s.handleRuleRun))
	r.HandleFunc("GET /api/v1/rules/{id}/runs/{run}/outcome", view, on(s.handleRuleRunOutcome))
}

// registerRuleHelpRoutes registers the two reads that help someone write a rule: the values a step
// may write, and the templates a rule may start from.
func (s *Server) registerRuleHelpRoutes(on func(http.HandlerFunc) http.HandlerFunc) {
	r := s.router
	// Which values a step may write, for the help and for those who write rules through the API (spec 121).
	r.HandleFunc("GET /api/v1/rule-values", Authenticated(), on(s.handleRuleValues))
	// The one catalogue the screen, the API and MCP read (spec 127, AT1).
	r.HandleFunc("GET /api/v1/rule-templates", Authenticated(), on(s.handleRuleTemplates))
}

func (s *Server) writeRules(w http.ResponseWriter, r *http.Request, spaceID *uuid.UUID) {
	filter, err := parseRuleFilter(r.URL.Query())
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	list, err := s.deps.Automation.List(r.Context(), s.caller(r), spaceID, filter)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) createRule(w http.ResponseWriter, r *http.Request, spaceID *uuid.UUID) {
	var in automation.Request
	if decodeJSON(w, r, maxSmallBody, &in) != nil {
		badBody(w)
		return
	}
	rule, err := s.deps.Automation.CreateFrom(r.Context(), s.caller(r), spaceID, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, rule)
}

func (s *Server) handleSpaceRules(w http.ResponseWriter, r *http.Request) {
	if id, ok := pathID(w, r, "id"); ok {
		s.writeRules(w, r, &id)
	}
}

func (s *Server) handleSpaceRuleCreate(w http.ResponseWriter, r *http.Request) {
	if id, ok := pathID(w, r, "id"); ok {
		s.createRule(w, r, &id)
	}
}

func (s *Server) handleInstanceRules(w http.ResponseWriter, r *http.Request) { s.writeRules(w, r, nil) }

func (s *Server) checkRule(w http.ResponseWriter, r *http.Request, spaceID *uuid.UUID) {
	var in struct {
		Definition automation.Definition `json:"definition"`
	}
	if decodeJSON(w, r, maxSmallBody, &in) != nil {
		badBody(w)
		return
	}
	out, err := s.deps.Automation.Check(r.Context(), s.caller(r), spaceID, in.Definition)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// handleRuleValues lists every value of the catalogue. It names no content: it says which placeholders
// exist, so it is open to anyone who is signed in.
func (s *Server) handleRuleValues(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"values": automation.Catalogue()})
}

// handleRuleTemplates lists the templates a rule of a space, or of the instance, may start from. Like the
// list of values it names no content, so it is open to anyone who is signed in.
func (s *Server) handleRuleTemplates(w http.ResponseWriter, r *http.Request) {
	place := automation.TemplatePlace(r.URL.Query().Get("scope"))
	if place != automation.ForSpace && place != automation.ForInstance {
		writeError(w, http.StatusBadRequest, "bad_request", "scope must be space or instance")
		return
	}
	have, err := s.deps.Automation.Capabilities(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sections": automation.TemplateSections, "templates": automation.TemplatesFor(place, have)})
}

func (s *Server) handleSpaceRuleCheck(w http.ResponseWriter, r *http.Request) {
	if id, ok := pathID(w, r, "id"); ok {
		s.checkRule(w, r, &id)
	}
}

func (s *Server) handleInstanceRuleCheck(w http.ResponseWriter, r *http.Request) {
	s.checkRule(w, r, nil)
}

func (s *Server) handleInstanceRuleCreate(w http.ResponseWriter, r *http.Request) {
	s.createRule(w, r, nil)
}

func (s *Server) handleRule(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	rule, err := s.deps.Automation.Get(r.Context(), s.caller(r), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, rule)
}

func (s *Server) handleRuleUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if s.ruleSwitchOnWaits(w, r, id) {
		return
	}
	var in automation.Input
	if decodeJSON(w, r, maxSmallBody, &in) != nil {
		badBody(w)
		return
	}
	rule, err := s.deps.Automation.Update(r.Context(), s.caller(r), id, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, rule)
}

func (s *Server) handleRuleDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if err := s.deps.Automation.Delete(r.Context(), s.caller(r), id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRuleTest(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		PageID *uuid.UUID `json:"page_id"`
		// Scope asks for the dry run of a sweep over its whole scope, in the background (spec 121,
		// PLT-173): the answer names the job whose result is what the test would do.
		Scope bool `json:"scope"`
	}
	if decodeJSON(w, r, maxSmallBody, &in) != nil {
		badBody(w)
		return
	}
	if in.Scope {
		job, err := s.deps.Automation.TestScope(r.Context(), s.caller(r), id)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]any{"job_id": job})
		return
	}
	out, err := s.deps.Automation.Test(r.Context(), s.caller(r), id, in.PageID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// handleRuleHook makes the incoming address of a rule. With signed it is a signed address and its
// secret, or a new secret for the signed address the rule has, or with new_address a new address
// as well (spec 121, PLT-179); without it, an unsigned address as before, so an older screen keeps
// working (D170). The answer is shown once.
func (s *Server) handleRuleHook(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		Signed     bool `json:"signed"`
		NewAddress bool `json:"new_address"`
	}
	if r.ContentLength != 0 && decodeJSON(w, r, maxSmallBody, &in) != nil {
		badBody(w)
		return
	}
	if in.Signed {
		sign := s.deps.Automation.SignHook
		if in.NewAddress {
			sign = s.deps.Automation.NewSignedAddress
		}
		made, err := sign(r.Context(), s.caller(r), id)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, made)
		return
	}
	token, err := s.deps.Automation.NewHook(r.Context(), s.caller(r), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"address": s.deps.Config.PublicOrigin() + "/hooks/" + token})
}

// registerRuleSecretRoutes registers the two secrets of a rule that only a person's session makes: the
// address of its incoming webhook and the key that signs its calls (spec 121, PLT-182).
func (s *Server) registerRuleSecretRoutes(manage Access, on func(http.HandlerFunc) http.HandlerFunc) {
	s.router.HandleFunc("POST /api/v1/rules/{id}/hook", SessionOnly(manage), on(s.handleRuleHook))
	s.router.HandleFunc("POST /api/v1/rules/{id}/secret", SessionOnly(manage), on(s.handleRuleSecret))
}

// handleRuleSecret makes the secret that signs the calls a rule sends (spec 121, PLT-182). It is shown
// once, to a person: an assistant asks for it through the approval class, and the secret shows on the
// approval page.
func (s *Server) handleRuleSecret(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	secret, err := s.deps.Automation.ReplaceSecret(r.Context(), s.caller(r), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"secret": secret})
}

func (s *Server) handleRuleRun(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		PageID uuid.UUID `json:"page_id"`
		// Press is the browser's id of the press: a request sent twice starts one run (spec 121, D202).
		Press uuid.UUID `json:"press"`
	}
	if decodeJSON(w, r, maxSmallBody, &in) != nil {
		badBody(w)
		return
	}
	run, err := s.deps.Automation.RunByHand(r.Context(), s.caller(r), automation.Press{RuleID: id, PageID: in.PageID, ID: in.Press})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, run)
}

// handleRuleRunOutcome tells the person who started a run by hand what became of it (spec 121, D203).
func (s *Server) handleRuleRunOutcome(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	runID, ok := pathID(w, r, "run")
	if !ok {
		return
	}
	run, err := s.deps.Automation.Outcome(r.Context(), s.caller(r), id, runID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, run)
}

// ruleNames is all a page is told of the rules someone can start on it.
func ruleNames(list []automation.Rule) []map[string]any {
	names := []map[string]any{}
	for _, rule := range list {
		names = append(names, map[string]any{"id": rule.ID, "name": rule.Name})
	}
	return names
}

// writeButtonChoice answers a page's rules for the editor, which also says why a button cannot start
// the rule it names (spec 121, D206).
func (s *Server) writeButtonChoice(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	choice, err := s.deps.Automation.ForEditor(r.Context(), s.caller(r), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rules": ruleNames(choice.Rules), "off": choice.Off,
		"automation": choice.Automation, "held": choice.Held})
}

func (s *Server) handlePageRules(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if r.URL.Query().Get("for") == "editor" {
		s.writeButtonChoice(w, r, id)
		return
	}
	// Every page asks this, so while automation is off the answer is an empty list,
	// which is the truth: no rule can run.
	on, err := s.deps.Features.ExperimentalOn(r.Context(), s.deps.Pool, features.ExperimentalAutomation)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !on {
		writeJSON(w, http.StatusOK, map[string]any{"rules": ruleNames(nil)})
		return
	}
	list, err := s.deps.Automation.Manual(r.Context(), s.caller(r), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rules": ruleNames(list)})
}

func (s *Server) handleAutomationLimit(w http.ResponseWriter, r *http.Request) {
	limit, err := s.deps.Automation.RunsPerHour(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs_per_hour": limit})
}

func (s *Server) handleAutomationLimitSet(w http.ResponseWriter, r *http.Request) {
	var in struct {
		RunsPerHour int `json:"runs_per_hour"`
	}
	if decodeJSON(w, r, maxSmallBody, &in) != nil {
		badBody(w)
		return
	}
	if err := s.deps.Automation.SetRunsPerHour(r.Context(), s.caller(r), in.RunsPerHour); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, in)
}

func (s *Server) handleIncomingHook(w http.ResponseWriter, r *http.Request) {
	if err := s.deps.Automation.Incoming(r.Context(), r.PathValue("token")); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) writeWebhooks(w http.ResponseWriter, r *http.Request, spaceID *uuid.UUID) {
	list, err := s.deps.Webhooks.List(r.Context(), s.caller(r), spaceID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"webhooks": list, "events": webhooks.Events})
}

func (s *Server) createWebhook(w http.ResponseWriter, r *http.Request, spaceID *uuid.UUID) {
	var in webhooks.Input
	if decodeJSON(w, r, maxSmallBody, &in) != nil {
		badBody(w)
		return
	}
	endpoint, secret, err := s.deps.Webhooks.Create(r.Context(), s.caller(r), spaceID, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"webhook": endpoint, "secret": secret})
}

func (s *Server) handleSpaceWebhooks(w http.ResponseWriter, r *http.Request) {
	if id, ok := pathID(w, r, "id"); ok {
		s.writeWebhooks(w, r, &id)
	}
}

func (s *Server) handleSpaceWebhookCreate(w http.ResponseWriter, r *http.Request) {
	if id, ok := pathID(w, r, "id"); ok {
		s.createWebhook(w, r, &id)
	}
}

func (s *Server) handleInstanceWebhooks(w http.ResponseWriter, r *http.Request) {
	s.writeWebhooks(w, r, nil)
}

func (s *Server) handleInstanceWebhookCreate(w http.ResponseWriter, r *http.Request) {
	s.createWebhook(w, r, nil)
}

func (s *Server) handleWebhook(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	endpoint, err := s.deps.Webhooks.Get(r.Context(), s.caller(r), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, endpoint)
}

func (s *Server) handleWebhookUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in webhooks.Input
	if decodeJSON(w, r, maxSmallBody, &in) != nil {
		badBody(w)
		return
	}
	endpoint, err := s.deps.Webhooks.Update(r.Context(), s.caller(r), id, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, endpoint)
}

func (s *Server) handleWebhookDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if err := s.deps.Webhooks.Delete(r.Context(), s.caller(r), id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleWebhookDeliveries(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	list, err := s.deps.Webhooks.Deliveries(r.Context(), s.caller(r), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deliveries": list})
}

func (s *Server) handleWebhookResend(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	delivery, ok := pathID(w, r, "delivery")
	if !ok {
		return
	}
	if err := s.deps.Webhooks.Resend(r.Context(), s.caller(r), id, delivery); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) handleWebhookRotate(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	secret, err := s.deps.Webhooks.Rotate(r.Context(), s.caller(r), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"secret": secret})
}
