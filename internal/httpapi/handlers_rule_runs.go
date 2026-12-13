// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"net/http"
	"net/url"

	"github.com/kenwerk/kenwerk/internal/automation"
)

// The runs of one rule, for the Runs tab of its screen (spec 121, wave AU2, PLT-170). The module
// decides who may read them: whoever manages the rule.

// registerRuleRunRoutes adds the three routes of the runs of a rule, held like the rule: by its
// manager, and only while automation is on.
func (s *Server) registerRuleRunRoutes(manage Access, on func(http.HandlerFunc) http.HandlerFunc) {
	r := s.router
	r.HandleFunc("GET /api/v1/rules/{id}/runs", manage, on(s.handleRuleRuns))
	r.HandleFunc("GET /api/v1/rules/{id}/runs/{run}", manage, on(s.handleRuleRunOne))
	r.HandleFunc("GET /api/v1/rules/{id}/runs/{run}/steps/{key}/pages", manage, on(s.handleRuleRunPages))
}

// parseRuleRunsQuery reads the filters of the runs of one rule: a status, a period and a cursor.
func parseRuleRunsQuery(q url.Values) (automation.RuleRunsQuery, error) {
	out := automation.RuleRunsQuery{Status: q.Get("status"), Cursor: q.Get("cursor")}
	var err error
	if out.Since, err = parseMoment(q.Get("since"), "since", false); err != nil {
		return out, err
	}
	out.Until, err = parseMoment(q.Get("until"), "until", true)
	return out, err
}

func (s *Server) handleRuleRuns(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	query, err := parseRuleRunsQuery(r.URL.Query())
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	log, err := s.deps.Automation.Runs(r.Context(), s.caller(r), id, query)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, log)
}

func (s *Server) handleRuleRunOne(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	runID, ok := pathID(w, r, "run")
	if !ok {
		return
	}
	run, err := s.deps.Automation.Run(r.Context(), s.caller(r), id, runID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, run)
}

func (s *Server) handleRuleRunPages(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	runID, ok := pathID(w, r, "run")
	if !ok {
		return
	}
	pages, err := s.deps.Automation.RunPages(r.Context(), s.caller(r), id, runID, r.PathValue("key"), r.URL.Query().Get("cursor"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, pages)
}
