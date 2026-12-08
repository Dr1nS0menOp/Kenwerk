// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/automation"
	"github.com/kenwerk/kenwerk/internal/features"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// The parameters of the Automation screen's lists (spec 121, wave AU3).

const (
	// dayLayout is a day as the lists take it: 2026-12-07.
	dayLayout = "2006-01-02"
	// defaultUsageDays is the period of the usage figures when none is asked for (PLT-125).
	defaultUsageDays = 30
	// maxFilterNameRunes caps the part of a rule's name a list is filtered by: no name is longer
	// than the form allows, and the value goes into a query.
	maxFilterNameRunes = 200
)

// registerAutomationScreenRoutes serves the run log and the usage figures of the Automation screen:
// every rule the caller may manage, which the module decides, in a space or in the administration.
func (s *Server) registerAutomationScreenRoutes() {
	r := s.router
	admin := Permission(identity.PermAdministrator)
	manage := Object(permissions.SpaceAutomation)
	on := func(next http.HandlerFunc) http.HandlerFunc {
		return s.experimental(features.ExperimentalAutomation, next)
	}
	r.HandleFunc("GET /api/v1/spaces/{id}/runs", manage, on(s.handleSpaceRuns))
	r.HandleFunc("GET /api/v1/admin/runs", admin, on(s.handleInstanceRuns))
	r.HandleFunc("GET /api/v1/spaces/{id}/automation/usage", manage, on(s.handleSpaceUsage))
	r.HandleFunc("GET /api/v1/admin/automation/usage", admin, on(s.handleInstanceUsage))
	r.HandleFunc("POST /api/v1/spaces/{id}/rules/import", manage, on(s.handleSpaceRuleImport))
	r.HandleFunc("POST /api/v1/admin/rules/import", admin, on(s.handleInstanceRuleImport))
}

// maxImportBody bounds a file of rules sent to be imported: up to 100 rules of a definition each.
const maxImportBody = 1 << 20

// importRules adds the rules of a list as one, each off (PLT-106): the answer is the rules made, or
// the refusal of the first that cannot be made, with none of them added.
func (s *Server) importRules(w http.ResponseWriter, r *http.Request, spaceID *uuid.UUID) {
	var in struct {
		Rules []automation.Input `json:"rules"`
	}
	if decodeJSON(w, r, maxImportBody, &in) != nil {
		badBody(w)
		return
	}
	made, err := s.deps.Automation.Import(r.Context(), s.caller(r), spaceID, in.Rules)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"rules": made})
}

func (s *Server) handleSpaceRuleImport(w http.ResponseWriter, r *http.Request) {
	if id, ok := pathID(w, r, "id"); ok {
		s.importRules(w, r, &id)
	}
}

func (s *Server) handleInstanceRuleImport(w http.ResponseWriter, r *http.Request) {
	s.importRules(w, r, nil)
}

// parseRuleFilter reads the parameters of the list of rules, refusing a value it does not know.
func parseRuleFilter(q url.Values) (automation.RuleFilter, error) {
	out := automation.RuleFilter{
		Name: strings.TrimSpace(q.Get("q")), Action: q.Get("action"), Trigger: q.Get("trigger"),
		Label: q.Get("label"), Place: q.Get("place"),
	}
	if utf8.RuneCountInString(out.Name) > maxFilterNameRunes {
		return out, fmt.Errorf("q may hold %d characters at most", maxFilterNameRunes)
	}
	if out.Trigger != "" && !automation.KnownTrigger(out.Trigger) {
		return out, errors.New("trigger is not a kind of trigger")
	}
	if out.Action != "" && !automation.KnownAction(out.Action) {
		return out, errors.New("action is not a type of step")
	}
	if raw := q.Get("owner"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			return out, errors.New("owner must be the id of a person")
		}
		out.Owner = &id
	}
	order, err := parseListSort(q.Get("sort"), automation.RuleSorts...)
	out.Sort, out.Reverse = order.Column, order.Reverse
	return out, err
}

// parseMoment reads a day or a moment. A day given as the end of a period includes the whole day.
func parseMoment(raw, name string, endOfPeriod bool) (*time.Time, error) {
	if raw == "" {
		return nil, nil
	}
	if day, err := time.Parse(dayLayout, raw); err == nil {
		if endOfPeriod {
			day = day.AddDate(0, 0, 1)
		}
		return &day, nil
	}
	moment, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return nil, fmt.Errorf("%s must be a day such as 2026-12-07 or a moment such as 2026-12-07T09:00:00Z", name)
	}
	return &moment, nil
}

// parseRunQuery reads the parameters of the run log, refusing a value it does not know.
func parseRunQuery(q url.Values) (automation.RunQuery, error) {
	out := automation.RunQuery{Status: q.Get("status"), Action: q.Get("action"), Trigger: q.Get("trigger"), Cursor: q.Get("cursor")}
	if raw := q.Get("rule"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			return out, errors.New("rule must be the id of a rule")
		}
		out.RuleID = &id
	}
	if raw := q.Get("run"); raw != "" {
		number, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || number < 1 {
			return out, errors.New("run must be the number of a run")
		}
		out.Number = number
	}
	var err error
	if out.Since, err = parseMoment(q.Get("since"), "since", false); err != nil {
		return out, err
	}
	out.Until, err = parseMoment(q.Get("until"), "until", true)
	return out, err
}

// parseUsageQuery reads the period of the usage figures: whole days, the last 30 by default.
func parseUsageQuery(q url.Values, now time.Time) (automation.UsageQuery, error) {
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	out := automation.UsageQuery{From: today.AddDate(0, 0, 1-defaultUsageDays), To: today}
	var err error
	if out.From, err = parseDay(q.Get("from"), "from", out.From); err != nil {
		return out, err
	}
	out.To, err = parseDay(q.Get("to"), "to", out.To)
	return out, err
}

// parseDay reads a whole day, or gives the fallback when none is asked for.
func parseDay(raw, name string, fallback time.Time) (time.Time, error) {
	if raw == "" {
		return fallback, nil
	}
	day, err := time.Parse(dayLayout, raw)
	if err != nil {
		return fallback, fmt.Errorf("%s must be a day such as 2026-12-07", name)
	}
	return day, nil
}

func (s *Server) writeRunLog(w http.ResponseWriter, r *http.Request, spaceID *uuid.UUID) {
	query, err := parseRunQuery(r.URL.Query())
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	query.SpaceID = spaceID
	log, err := s.deps.Automation.RunLog(r.Context(), s.caller(r), query)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, log)
}

func (s *Server) writeUsage(w http.ResponseWriter, r *http.Request, spaceID *uuid.UUID) {
	query, err := parseUsageQuery(r.URL.Query(), time.Now())
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	query.SpaceID = spaceID
	usage, err := s.deps.Automation.Usage(r.Context(), s.caller(r), query)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, usage)
}

func (s *Server) handleSpaceRuns(w http.ResponseWriter, r *http.Request) {
	if id, ok := pathID(w, r, "id"); ok {
		s.writeRunLog(w, r, &id)
	}
}

func (s *Server) handleInstanceRuns(w http.ResponseWriter, r *http.Request) {
	s.writeRunLog(w, r, nil)
}

func (s *Server) handleSpaceUsage(w http.ResponseWriter, r *http.Request) {
	if id, ok := pathID(w, r, "id"); ok {
		s.writeUsage(w, r, &id)
	}
}

func (s *Server) handleInstanceUsage(w http.ResponseWriter, r *http.Request) {
	s.writeUsage(w, r, nil)
}
