// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"context"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// usageRulesShown is how many rules the ranking names (PLT-127). The totals count every rule.
const usageRulesShown = 100

// UsageQuery is the period of the usage figures (PLT-125): whole days, both included.
type UsageQuery struct {
	// SpaceID is the space whose rules count, or nil for the administration.
	SpaceID *uuid.UUID
	From    time.Time
	To      time.Time
}

// UsedRule is one line of the ranking of the rules that did most (PLT-127).
type UsedRule struct {
	ID        uuid.UUID  `json:"id"`
	Name      string     `json:"name"`
	SpaceID   *uuid.UUID `json:"space_id"`
	Enabled   bool       `json:"enabled"`
	Paused    bool       `json:"paused"`
	OwnerID   uuid.UUID  `json:"owner_id"`
	OwnerName string     `json:"owner_name"`
	Runs      int        `json:"runs"`
	Steps     int        `json:"steps"`
	// PeakHour is the most runs the rule had in one clock hour of the period, to be read against
	// the limit of runs per hour (PLT-032). Runs started by hand never bring the rule to its pause,
	// so they count in Runs and not here (spec 121, D209).
	PeakHour int `json:"peak_hour"`
}

// Usage is what the rules did in a period (PLT-125 to PLT-127). It is worked out from the run
// log when asked, so ComputedAt is the moment of the question, and KeptFrom says how far back
// the log goes: a period that starts before it is counted from there.
type Usage struct {
	ComputedAt time.Time  `json:"computed_at"`
	From       string     `json:"from"`
	To         string     `json:"to"`
	KeptFrom   *time.Time `json:"kept_from"`
	Limit      int        `json:"limit"`
	Runs       int        `json:"runs"`
	Steps      int        `json:"steps"`
	Rules      []UsedRule `json:"rules"`
}

const usageDay = "2006-01-02"

// Usage counts the runs and the steps that ran, for the rules the caller may manage, in a period.
func (s *Service) Usage(ctx context.Context, c identity.Caller, q UsageQuery) (Usage, error) {
	if err := s.mayManageNarrowed(ctx, c, q.SpaceID); err != nil {
		return Usage{}, err
	}
	if q.To.Before(q.From) {
		return Usage{}, apperr.Invalid("The period ends before it starts.")
	}
	since, until := q.From, q.To.AddDate(0, 0, 1)
	scope := RunQuery{SpaceID: q.SpaceID, Since: &since, Until: &until}.scope(ctx, c)
	out := Usage{ComputedAt: s.now(), From: q.From.Format(usageDay), To: q.To.Format(usageDay), Rules: []UsedRule{}}
	var err error
	if out.Limit, err = runsPerHour(ctx, s.Pool); err != nil {
		return out, err
	}
	// The oldest run of the rules the caller manages, not of every rule: when other rules ran is theirs.
	everything := RunQuery{SpaceID: q.SpaceID}.scope(ctx, c)
	if err = s.Pool.QueryRow(ctx, "SELECT min(x.created_at)"+runFrom+everything.where, everything.args...).Scan(&out.KeptFrom); err != nil {
		return out, err
	}
	ranked, err := s.usedRules(ctx, scope)
	if err != nil {
		return out, err
	}
	peaks, err := s.peakHours(ctx, scope)
	if err != nil {
		return out, err
	}
	for i := range ranked {
		out.Runs += ranked[i].Runs
		out.Steps += ranked[i].Steps
		ranked[i].PeakHour = peaks[ranked[i].ID]
	}
	out.Rules = ranked[:min(len(ranked), usageRulesShown)]
	return out, nil
}

// usedRules counts, for each rule with runs in the scope, its runs and its steps that were done.
func (s *Service) usedRules(ctx context.Context, scope runScope) ([]UsedRule, error) {
	rows, err := s.Pool.Query(ctx, `SELECT r.id, r.name, r.space_id, r.enabled, r.paused_at IS NOT NULL, r.owner_id,
			COALESCE(o.display_name, ''), count(*)::int, COALESCE(sum(d.done), 0)::int
		FROM automation_runs x JOIN automation_rules r ON r.id = x.rule_id LEFT JOIN users o ON o.id = r.owner_id
		CROSS JOIN LATERAL (SELECT count(*) AS done FROM jsonb_array_elements(x.steps) st WHERE st->>'state' = 'done') d `+scope.where+`
		GROUP BY r.id, o.display_name
		ORDER BY sum(d.done) DESC, count(*) DESC, r.name`, scope.args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (UsedRule, error) {
		var u UsedRule
		err := row.Scan(&u.ID, &u.Name, &u.SpaceID, &u.Enabled, &u.Paused, &u.OwnerID, &u.OwnerName, &u.Runs, &u.Steps)
		return u, err
	})
}

// peakHours finds, for each rule, the most runs it had in one clock hour. It counts what overLimit
// counts toward the pause, so not the runs that were skipped nor those started by hand.
func (s *Service) peakHours(ctx context.Context, scope runScope) (map[uuid.UUID]int, error) {
	rows, err := s.Pool.Query(ctx, `SELECT hours.rule_id, max(hours.runs)::int FROM (
			SELECT x.rule_id, date_trunc('hour', x.created_at) AS hour, count(*) AS runs`+runFrom+scope.where+` AND x.state <> 'skipped'
				AND x.context->>'trigger' IS DISTINCT FROM $`+strconv.Itoa(scope.next())+`
			GROUP BY x.rule_id, date_trunc('hour', x.created_at)) hours
		GROUP BY hours.rule_id`, append(slices.Clone(scope.args), TriggerManual)...)
	if err != nil {
		return nil, err
	}
	peaks := map[uuid.UUID]int{}
	for rows.Next() {
		var id uuid.UUID
		var peak int
		if err := rows.Scan(&id, &peak); err != nil {
			return nil, err
		}
		peaks[id] = peak
	}
	return peaks, rows.Err()
}
