// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// Rules started by hand on a page: from the More menu and from a button in the text (spec 015 H5,
// spec 121 D196 to D209).

// Press is one start of a rule by hand on a page.
type Press struct {
	RuleID, PageID uuid.UUID
	// ID is the browser's id of the press, so a request sent twice starts one run. Without one,
	// every request is a press of its own.
	ID uuid.UUID
}

// event is the id of the event the press stands for. It holds the page and the person, so the
// browser's id never names the press of someone else (D202).
func (p Press) event(by uuid.UUID) uuid.UUID {
	if p.ID == uuid.Nil {
		return ids.New()
	}
	return uuid.NewSHA1(p.RuleID, []byte("by-hand:"+p.PageID.String()+":"+by.String()+":"+p.ID.String()))
}

// StartedRun is what the person who started a run by hand is told of it: its state and no reason,
// because the reasons are for those who manage the rule (D203).
type StartedRun struct {
	RunID uuid.UUID `json:"run_id"`
	State string    `json:"state"`
}

// statePartly is the state told of a run that ended with a step left out or failed.
const statePartly = "partly"

// maxPressesPerPerson bounds how often one person starts one rule by hand in an hour.
const maxPressesPerPerson = 10

// RunByHand starts a rule with a manual trigger, for someone who can see the page. Its
// holder chose to offer it there. A rule with another trigger runs by hand only for its
// holder, because the run uses the rights of the rule's account (spec 093). Someone who may not
// manage the rule gets one answer for everything that stops a press (D201).
func (s *Service) RunByHand(ctx context.Context, c identity.Caller, press Press) (StartedRun, error) {
	// Asked again under the locks (D208); here it keeps someone without the right from taking them.
	if err := s.Perms.RequirePage(ctx, s.Pool, c.UserID, press.PageID, permissions.ActionPageView, uuid.Nil); err != nil {
		return StartedRun{}, err
	}
	r, err := s.load(ctx, s.Pool, press.RuleID)
	if err != nil {
		return StartedRun{}, err
	}
	manages, err := s.manages(ctx, c, r.SpaceID)
	if err != nil {
		return StartedRun{}, err
	}
	if r.Definition.Trigger.Kind != TriggerManual {
		if !manages {
			return StartedRun{}, apperr.NotFound()
		}
		if err := s.requireHolder(ctx, c, r); err != nil {
			return StartedRun{}, err
		}
	}
	var out StartedRun
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		out, err = s.pressIn(ctx, tx, r, press, c.UserID)
		return err
	})
	if manages && errors.Is(err, errPressRefused) {
		return StartedRun{}, apperr.Conflict("rule_off", "This rule is off.")
	}
	if errors.Is(err, errPressRefused) {
		return StartedRun{}, apperr.NotFound()
	}
	return out, err
}

// errPressRefused says that a rule is off or paused, or that automation is off for the space.
var errPressRefused = errors.New("automation: the rule does not run now")

// pressIn starts the run of a press under the lock of its rule and then of its page, so presses take
// turns and each is judged by both as they are when its run starts. seen is the rule the person was
// checked against.
func (s *Service) pressIn(ctx context.Context, tx pgx.Tx, seen Rule, press Press, by uuid.UUID) (StartedRun, error) {
	if _, err := tx.Exec(ctx, "SELECT 1 FROM automation_rules WHERE id = $1 FOR NO KEY UPDATE", press.RuleID); err != nil {
		return StartedRun{}, err
	}
	r, err := s.load(ctx, tx, press.RuleID)
	if err != nil {
		return StartedRun{}, err
	}
	rc, err := s.pressedOn(ctx, tx, press, by)
	if err != nil {
		return StartedRun{}, err
	}
	event := press.event(by)
	made, err := startedRun(ctx, tx, r.ID, event)
	if err != nil || made.RunID != uuid.Nil {
		return made, err
	}
	if changedHands(seen, r) {
		return StartedRun{}, apperr.NotFound()
	}
	// A rule of the instance acts only in the spaces its holder chose, as Manual lists it.
	otherSpace := r.SpaceID != nil && *r.SpaceID != *rc.SpaceID
	if otherSpace || !r.Definition.reaches(rc.SpaceID) {
		return StartedRun{}, apperr.NotFound()
	}
	allowed, err := s.spaceAllowsRules(ctx, tx, rc)
	if err != nil {
		return StartedRun{}, err
	}
	if !allowed || !r.Enabled || r.PausedAt != nil {
		return StartedRun{}, errPressRefused
	}
	if err := refusePressOverLimit(ctx, tx, r.ID, by); err != nil {
		return StartedRun{}, err
	}
	if err := s.queueRun(ctx, tx, r, event, rc); err != nil {
		return StartedRun{}, err
	}
	return startedRun(ctx, tx, r.ID, event)
}

// refusePressOverLimit refuses a press on a rule that was started by hand as often as it may in an
// hour, or by this person as often as one person may. It never pauses the rule, and overLimit does
// not count presses: whoever sees the page could else switch the rule off for everybody (spec 121,
// D209). The rule is locked, so the presses it counts cannot grow meanwhile.
func refusePressOverLimit(ctx context.Context, tx pgx.Tx, rule, by uuid.UUID) error {
	limit, err := runsPerHour(ctx, tx)
	if err != nil {
		return err
	}
	// A press whose run did nothing counts for its person, because it was started all the same.
	var ran, own int
	if err := tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE state <> 'skipped'),
			count(*) FILTER (WHERE context->>'actor_id' = $3)
		FROM automation_runs
		WHERE rule_id = $1 AND context->>'trigger' = $2 AND created_at > now() - interval '1 hour'`,
		rule, TriggerManual, by.String()).Scan(&ran, &own); err != nil {
		return err
	}
	if ran >= limit {
		return apperr.TooMany("rule_at_limit", "This rule was started by hand as often as it may be in an hour. Try again later.")
	}
	if own >= pressesPerPerson(limit) {
		return apperr.TooMany("too_many_presses", "You have started this rule as often as one person may in an hour. Try again later.")
	}
	return nil
}

// pressesPerPerson is how often one person may start one rule by hand in an hour: never more than
// half of the presses the rule takes, so that others can start it too.
func pressesPerPerson(runsPerHour int) int {
	return max(1, min(maxPressesPerPerson, runsPerHour/2))
}

// pressedOn is what a press gives its run: the page, for a person who still sees it, and the space it
// is in, which it cannot leave before the run is there.
func (s *Service) pressedOn(ctx context.Context, tx pgx.Tx, press Press, by uuid.UUID) (runContext, error) {
	space, err := s.Pages.HoldSpace(ctx, tx, press.PageID)
	if err != nil {
		return runContext{}, err
	}
	if err := s.Perms.RequirePage(ctx, tx, by, press.PageID, permissions.ActionPageView, uuid.Nil); err != nil {
		return runContext{}, err
	}
	return runContext{PageID: &press.PageID, SpaceID: &space, ActorID: &by, Trigger: TriggerManual}, nil
}

// changedHands says whether a rule no longer is what the caller was checked against: it starts
// another way, or runs for someone else.
func changedHands(seen, now Rule) bool {
	return seen.Definition.Trigger.Kind != now.Definition.Trigger.Kind || seen.OwnerID != now.OwnerID || seen.AccountID != now.AccountID
}

// startedRun reads the run of an event; it is empty when there is none.
func startedRun(ctx context.Context, tx pgx.Tx, rule, event uuid.UUID) (StartedRun, error) {
	var row runRow
	err := tx.QueryRow(ctx, "SELECT id, state, report, steps FROM automation_runs WHERE rule_id = $1 AND event_id = $2", rule, event).
		Scan(&row.id, &row.state, &row.report, &row.steps)
	if errors.Is(err, pgx.ErrNoRows) {
		return StartedRun{}, nil
	}
	if err != nil {
		return StartedRun{}, err
	}
	return row.told()
}

// runRow is what a run stores that decides what is told of it.
type runRow struct {
	id            uuid.UUID
	state, report string
	steps         []byte
}

// told folds a run into the one state that is told. A run that is done with a report is a sweep that
// stopped before the end of its scope.
func (r runRow) told() (StartedRun, error) {
	var steps []Step
	if err := json.Unmarshal(r.steps, &steps); err != nil {
		return StartedRun{}, err
	}
	state := r.state
	leftOut := slices.ContainsFunc(steps, func(st Step) bool { return st.State != stepDone })
	if state == "done" && (leftOut || r.report != "") {
		state = statePartly
	}
	return StartedRun{RunID: r.id, State: state}, nil
}

// Outcome tells the person who started a run by hand what became of it, while they can see its
// page. To everyone else the run does not exist.
func (s *Service) Outcome(ctx context.Context, c identity.Caller, ruleID, runID uuid.UUID) (StartedRun, error) {
	var page uuid.UUID
	row := runRow{id: runID}
	err := s.Pool.QueryRow(ctx, `SELECT (context->>'page_id')::uuid, state, report, steps FROM automation_runs
		WHERE id = $1 AND rule_id = $2 AND context->>'trigger' = $3 AND context->>'actor_id' = $4`,
		runID, ruleID, TriggerManual, c.UserID.String()).Scan(&page, &row.state, &row.report, &row.steps)
	if errors.Is(err, pgx.ErrNoRows) {
		return StartedRun{}, apperr.NotFound()
	}
	if err != nil {
		return StartedRun{}, err
	}
	if err := s.Perms.RequirePage(ctx, s.Pool, c.UserID, page, permissions.ActionPageView, uuid.Nil); err != nil {
		return StartedRun{}, err
	}
	return row.told()
}

// manages is mayManage as an answer and not as a refusal.
func (s *Service) manages(ctx context.Context, c identity.Caller, spaceID *uuid.UUID) (bool, error) {
	err := s.mayManage(ctx, c, spaceID)
	if _, refused := apperr.As(err); refused {
		return false, nil
	}
	return err == nil, err
}

// spaceOfPage asks for a right on a page and answers its space.
func (s *Service) spaceOfPage(ctx context.Context, c identity.Caller, pageID uuid.UUID, action string) (uuid.UUID, error) {
	if err := s.Perms.RequirePage(ctx, s.Pool, c.UserID, pageID, action, uuid.Nil); err != nil {
		return uuid.Nil, err
	}
	var space uuid.UUID
	err := s.Pool.QueryRow(ctx, "SELECT space_id FROM pages WHERE id = $1", pageID).Scan(&space)
	return space, err
}

// Manual lists the rules someone can start by hand on a page, for the More menu and the buttons of
// the text. While automation is off for the space no rule can start, so none is listed.
func (s *Service) Manual(ctx context.Context, c identity.Caller, pageID uuid.UUID) ([]Rule, error) {
	space, err := s.spaceOfPage(ctx, c, pageID, permissions.ActionPageView)
	if err != nil {
		return nil, err
	}
	allowed, err := s.spaceAllowsRules(ctx, s.Pool, runContext{SpaceID: &space})
	if err != nil || !allowed {
		return []Rule{}, err
	}
	reaching, err := s.manualReaching(ctx, space)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(reaching, func(r Rule) bool { return !r.startsNow() }), nil
}

// startsNow says whether a rule is on and not paused.
func (r Rule) startsNow() bool { return r.Enabled && r.PausedAt == nil }

// manualReaching reads the rules that start by hand on the pages of a space, on or off, by name.
func (s *Service) manualReaching(ctx context.Context, space uuid.UUID) ([]Rule, error) {
	rows, err := s.Pool.Query(ctx, "SELECT "+ruleColumns+`WHERE r.trigger = $1 AND (r.space_id IS NULL OR r.space_id = $2)
		ORDER BY r.name`, TriggerManual, space)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Rule, error) { return scanRule(row) })
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(list, func(r Rule) bool { return !r.Definition.reaches(&space) }), nil
}

// ButtonChoice is what the editor needs for the button of a page: the rules it can start, and why
// one it names cannot (D206).
type ButtonChoice struct {
	Rules []Rule
	// Off are the rules that would reach the page, but are off or paused.
	Off []uuid.UUID
	// Automation says whether automation is on for the space.
	Automation bool
	// Held says that a node of the previous release still runs, so a page takes no first button (D198).
	Held bool
}

// ForEditor answers what a button on a page can start, for someone who may edit the page.
func (s *Service) ForEditor(ctx context.Context, c identity.Caller, pageID uuid.UUID) (ButtonChoice, error) {
	out := ButtonChoice{Rules: []Rule{}, Off: []uuid.UUID{}}
	space, err := s.spaceOfPage(ctx, c, pageID, permissions.PageEdit)
	if err != nil {
		return out, err
	}
	if out.Held, err = s.heldForOlderRelease(ctx); err != nil {
		return out, err
	}
	out.Automation, err = s.spaceAllowsRules(ctx, s.Pool, runContext{SpaceID: &space})
	if err != nil || !out.Automation {
		return out, err
	}
	reaching, err := s.manualReaching(ctx, space)
	if err != nil {
		return out, err
	}
	for _, r := range reaching {
		if r.startsNow() {
			out.Rules = append(out.Rules, r)
			continue
		}
		out.Off = append(out.Off, r.ID)
	}
	return out, nil
}

func (s *Service) heldForOlderRelease(ctx context.Context) (bool, error) {
	err := s.Features.RefuseFormatWhileOlderReleaseRuns(ctx)
	if _, held := apperr.As(err); held {
		return true, nil
	}
	return false, err
}
