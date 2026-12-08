// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/attachments"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/comments"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/features"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/jobs"
	"github.com/kenwerk/kenwerk/internal/notify"
	"github.com/kenwerk/kenwerk/internal/outbox"
	"github.com/kenwerk/kenwerk/internal/outward"
	"github.com/kenwerk/kenwerk/internal/pages"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/search"
	"github.com/kenwerk/kenwerk/internal/settings"
	"github.com/kenwerk/kenwerk/internal/spaces"
	"github.com/kenwerk/kenwerk/internal/tasks"
	"github.com/kenwerk/kenwerk/internal/templates"
	"github.com/kenwerk/kenwerk/internal/watches"
)

const (
	// JobRun is the job kind of one run.
	JobRun = "automation.run"

	settingsKey         = "automation"
	defaultRunsPerHour  = 100
	maxRunsPerHour      = 10000
	maxLookupPages      = 100
	maxChain            = 5
	runLogDays          = 30
	maxNameRunes        = 200
	hookTokenBytes      = 32
	maxRulesListed      = 500
	maxRuleSpaces       = 500
	failureNoticeSpacer = time.Hour
)

// Deps are the modules a rule acts through.
type Deps struct {
	Pool        *pgxpool.Pool
	Perms       *permissions.Service
	Identity    *identity.Service
	Pages       *pages.Service
	Spaces      *spaces.Service
	Tasks       *tasks.Service
	Comments    *comments.Service
	Watches     *watches.Service
	Attachments *attachments.Service
	Templates   *templates.Service
	Notify      *notify.Service
	Jobs        *jobs.Service
	Features    *features.Service
	Outward     *outward.Service
	// Search judges the query condition, as the account of the run (spec 121, PLT-069).
	Search *search.Service
	Origin string
}

// Service keeps rules and runs them.
type Service struct {
	Deps
	now func() time.Time
}

// NewService creates the service, and registers the job that runs a rule.
func NewService(d Deps) *Service {
	s := &Service{Deps: d, now: time.Now}
	d.Jobs.Register(JobRun, s.runJob)
	return s
}

// Rule is one rule.
type Rule struct {
	ID         uuid.UUID  `json:"id"`
	SpaceID    *uuid.UUID `json:"space_id"`
	Name       string     `json:"name"`
	Enabled    bool       `json:"enabled"`
	Definition Definition `json:"definition"`
	OwnerID    uuid.UUID  `json:"owner_id"`
	OwnerName  string     `json:"owner_name"`
	AccountID  uuid.UUID  `json:"account_id"`
	PausedAt   *time.Time `json:"paused_at"`
	LastRunAt  *time.Time `json:"last_run_at"`
	LastState  string     `json:"last_state"`
	HasHook    bool       `json:"has_hook"`
	Problems   []Problem  `json:"problems"`
	// Format is the oldest format that holds the definition, worked out from it (spec 121, D32):
	// 1 unless it uses something a previous release does not know.
	Format int `json:"format"`
	// YouHold says whether the person asking holds the rule (spec 092), so a screen offers a
	// take-over rather than a save that fails. The server decides either way.
	YouHold bool `json:"you_hold"`
	// Gives says what the trigger gives the steps (the same word as the check), so the dialog of a
	// dry run asks for a page to try on only when there is one.
	Gives string `json:"gives"`
	// Dangerous names the steps that need the holder's dry run and a confirmation before the
	// rule goes on (PLT-177, PLT-178).
	Dangerous []DangerousStep `json:"dangerous_steps"`
	// DefinitionHash is what a confirmation must name: the steps and who holds the rule.
	DefinitionHash string `json:"definition_hash"`
	// DryRunAt is when the holder last tested these very steps; empty when they tested others.
	DryRunAt *time.Time `json:"dry_run_at"`
	// DryRunFresh says whether that test still counts for switching the rule on.
	DryRunFresh bool `json:"dry_run_fresh"`
	nextRunAt   *time.Time
	toldAt      *time.Time
	dryRunAt    *time.Time
	dryRunHash  string
	dryRunBy    uuid.UUID
}

// Input is what a person sends to make or change a rule.
type Input struct {
	Name       string     `json:"name"`
	Enabled    bool       `json:"enabled"`
	Definition Definition `json:"definition"`
	AccountID  *uuid.UUID `json:"account_id"`
	// TakeOver makes the rule act as whoever saves it, when someone else holds it
	// (spec 092 D3). The holder never needs it.
	TakeOver bool `json:"take_over"`
	// Format is the format the client wrote the rule in, if it says: one newer than this release
	// knows is refused rather than read without what it does not know (spec 121, D32).
	Format int `json:"format,omitempty"`
	// ConfirmDangerous is the definition_hash of the steps the holder confirms, to switch on a
	// rule with a dangerous step (PLT-178). It is read only when the rule goes on.
	ConfirmDangerous string `json:"confirm_dangerous"`
}

// errHeld answers someone who may manage a rule but does not hold it, and tries to
// change more than switching it off (spec 092 D1).
func errHeld() error {
	return apperr.Conflict("rule_held", "This rule acts as someone else, so only they can change it. You can switch it off, or take it over.")
}

const ruleColumns = `r.id, r.space_id, r.name, r.enabled, r.definition, r.owner_id, COALESCE(o.display_name, ''), r.account_id,
	r.paused_at, r.next_run_at, r.told_at,
	(SELECT max(x.created_at) FROM automation_runs x WHERE x.rule_id = r.id),
	COALESCE((SELECT x.state FROM automation_runs x WHERE x.rule_id = r.id ORDER BY x.created_at DESC LIMIT 1), ''),
	EXISTS (SELECT 1 FROM automation_hooks h WHERE h.rule_id = r.id),
	r.dry_run_at, COALESCE(r.dry_run_hash, ''), COALESCE(r.dry_run_by, '00000000-0000-0000-0000-000000000000'::uuid)
	FROM automation_rules r LEFT JOIN users o ON o.id = r.owner_id `

func scanRule(row pgx.Row) (Rule, error) {
	var r Rule
	var definition []byte
	err := row.Scan(&r.ID, &r.SpaceID, &r.Name, &r.Enabled, &definition, &r.OwnerID, &r.OwnerName, &r.AccountID,
		&r.PausedAt, &r.nextRunAt, &r.toldAt, &r.LastRunAt, &r.LastState, &r.HasHook, &r.dryRunAt, &r.dryRunHash, &r.dryRunBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, apperr.NotFound()
	}
	if err != nil {
		return r, err
	}
	err = json.Unmarshal(definition, &r.Definition)
	r.Format = r.Definition.Format()
	return r, err
}

func (s *Service) load(ctx context.Context, q db.Querier, id uuid.UUID) (Rule, error) {
	return scanRule(q.QueryRow(ctx, "SELECT "+ruleColumns+"WHERE r.id = $1", id))
}

// mayManage is the rule on rules: automation on the space (spec 036), or administrator
// for an instance rule (spec 015, H5).
func (s *Service) mayManage(ctx context.Context, c identity.Caller, spaceID *uuid.UUID) error {
	if spaceID != nil {
		return s.Perms.RequireSpace(ctx, s.Pool, c.UserID, *spaceID, permissions.SpaceAutomation)
	}
	allowed, err := s.Identity.HasGlobalPermission(ctx, c.UserID, identity.PermAdministrator)
	if err != nil {
		return err
	}
	if !allowed {
		return apperr.Forbidden()
	}
	return nil
}

func (s *Service) withProblems(ctx context.Context, r Rule) (Rule, error) {
	r.Problems = append(r.Definition.Problems(), r.Definition.valueProblems(r.SpaceID != nil)...)
	gone, err := s.goneThings(ctx, r)
	r.Problems = append(r.Problems, gone...)
	return r, err
}

// goneThings finds groups and hosts a rule still names, so it shows on the rule and
// stops it from running (H5).
func (s *Service) goneThings(ctx context.Context, r Rule) ([]Problem, error) {
	out := []Problem{}
	var failed error
	// Every step, inside a For each step or not, through the one walk that goes no deeper than a
	// rule may go.
	r.Definition.walkSteps(func(at stepAt) {
		if failed != nil {
			return
		}
		var gone []Problem
		gone, failed = s.goneFrom(ctx, at)
		out = append(out, gone...)
	})
	return out, failed
}

// goneFrom finds a host or a group that one step still names and that is gone.
func (s *Service) goneFrom(ctx context.Context, at stepAt) ([]Problem, error) {
	a := at.action
	out := []Problem{}
	if a.Type == ActWebhook || a.Type == ActChat {
		if _, err := s.Outward.Target(ctx, a.Address); err != nil {
			e, ok := apperr.As(err)
			if !ok {
				return nil, err
			}
			out = append(out, fault{code: "host_not_allowed", message: e.Message}.at(at.index, at.where))
		}
	}
	if a.To != ToGroup && a.Type != ActRestrict || a.TargetID == nil {
		return out, nil
	}
	var found bool
	if err := s.Pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM groups WHERE id = $1)", *a.TargetID).Scan(&found); err != nil {
		return nil, err
	}
	if !found {
		out = append(out, fault{code: "group_gone", message: "This group no longer exists."}.at(at.index, at.where))
	}
	return out, nil
}

// Get returns a rule for someone who may manage it.
func (s *Service) Get(ctx context.Context, c identity.Caller, id uuid.UUID) (Rule, error) {
	r, err := s.load(ctx, s.Pool, id)
	if err != nil {
		return r, err
	}
	if err := s.mayManage(ctx, c, r.SpaceID); err != nil {
		return r, err
	}
	return s.forViewer(ctx, c, r)
}

// forViewer adds what the person asking needs to see of a rule: its problems, and whether
// they hold it.
func (s *Service) forViewer(ctx context.Context, c identity.Caller, r Rule) (Rule, error) {
	r, err := s.withProblems(ctx, r)
	if err != nil {
		return r, err
	}
	if r, err = s.withGuard(r); err != nil {
		return r, err
	}
	r.YouHold, err = s.holds(ctx, c, r)
	return r, err
}

// List gives the rules of a space, or of the instance when spaceID is nil.
func (s *Service) List(ctx context.Context, c identity.Caller, spaceID *uuid.UUID) ([]Rule, error) {
	if err := s.mayManage(ctx, c, spaceID); err != nil {
		return nil, err
	}
	rows, err := s.Pool.Query(ctx, "SELECT "+ruleColumns+`WHERE r.space_id IS NOT DISTINCT FROM $1 ORDER BY r.name LIMIT $2`, spaceID, maxRulesListed)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Rule, error) { return scanRule(row) })
	if err != nil {
		return nil, err
	}
	out := make([]Rule, 0, len(list))
	for _, r := range list {
		v, err := s.forViewer(ctx, c, r)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// Manual lists the rules someone can start by hand on a page, for the More menu.
func (s *Service) Manual(ctx context.Context, c identity.Caller, pageID uuid.UUID) ([]Rule, error) {
	if err := s.Perms.RequirePage(ctx, s.Pool, c.UserID, pageID, permissions.ActionPageView, uuid.Nil); err != nil {
		return nil, err
	}
	rows, err := s.Pool.Query(ctx, "SELECT "+ruleColumns+`WHERE r.enabled AND r.trigger = $1 AND r.paused_at IS NULL
		AND (r.space_id IS NULL OR r.space_id = (SELECT space_id FROM pages WHERE id = $2)) ORDER BY r.name`, TriggerManual, pageID)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Rule, error) { return scanRule(row) })
	if err != nil {
		return nil, err
	}
	var space uuid.UUID
	if err := s.Pool.QueryRow(ctx, "SELECT space_id FROM pages WHERE id = $1", pageID).Scan(&space); err != nil {
		return nil, err
	}
	out := []Rule{}
	for _, r := range list {
		if r.Definition.reaches(&space) {
			out = append(out, r)
		}
	}
	return out, nil
}

func (s *Service) account(ctx context.Context, c identity.Caller, in Input) (uuid.UUID, error) {
	if in.AccountID == nil || *in.AccountID == c.UserID {
		return c.UserID, nil
	}
	allowed, err := s.mayLend(ctx, c, *in.AccountID)
	if err != nil {
		return uuid.Nil, err
	}
	if !allowed {
		return uuid.Nil, apperr.Invalid("A rule acts as you, or as a service account an administrator chose.")
	}
	return *in.AccountID, nil
}

// mayLend says whether the caller may let a rule act as another account. That lends
// the account's rights to the rule, so only a service account, and only by someone who
// runs them.
func (s *Service) mayLend(ctx context.Context, c identity.Caller, account uuid.UUID) (bool, error) {
	isAdmin, err := s.Identity.HasGlobalPermission(ctx, c.UserID, identity.PermAdministrator)
	if err != nil || !isAdmin {
		return false, err
	}
	return s.isServiceAccount(ctx, account)
}

// isServiceAccount says whether an account is a service account. An account that does not
// exist is not one.
func (s *Service) isServiceAccount(ctx context.Context, account uuid.UUID) (bool, error) {
	var kind string
	err := s.Pool.QueryRow(ctx, "SELECT type FROM users WHERE id = $1", account).Scan(&kind)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return kind == identity.TypeService, nil
}

// holds says whether the caller holds a rule: the person it acts as, or the
// administrator who lent it a service account. The steps of a rule use the rights of
// its account, so only its holder chooses them (spec 092). Both columns are compared,
// so an owner never holds a rule that acts as another person.
func (s *Service) holds(ctx context.Context, c identity.Caller, r Rule) (bool, error) {
	if c.UserID == r.AccountID {
		return true, nil
	}
	if c.UserID != r.OwnerID {
		return false, nil
	}
	return s.mayLend(ctx, c, r.AccountID)
}

func cleanName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > maxNameRunes {
		return "", apperr.Invalid("A rule needs a name of at most 200 characters.")
	}
	return name, nil
}

// checkSpaces refuses spaces on a rule of a space, and spaces that do not exist, so a
// rule of the instance never quietly reaches nowhere.
func (s *Service) checkSpaces(ctx context.Context, spaceID *uuid.UUID, d *Definition) error {
	if len(d.Spaces) == 0 {
		d.Spaces = nil
		return nil
	}
	if spaceID != nil {
		return apperr.Invalid("Only a rule of the whole instance chooses spaces.")
	}
	slices.SortFunc(d.Spaces, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
	d.Spaces = slices.Compact(d.Spaces)
	if len(d.Spaces) > maxRuleSpaces {
		return apperr.Invalid("A rule chooses at most 500 spaces.")
	}
	var found int
	if err := s.Pool.QueryRow(ctx, "SELECT count(*) FROM spaces WHERE id = ANY($1)", d.Spaces).Scan(&found); err != nil {
		return err
	}
	if found != len(d.Spaces) {
		return apperr.Invalid("One of the chosen spaces does not exist.")
	}
	return nil
}

// mayEnable decides whether a rule may be left on: it has no problems left (PLT-078), and
// every dangerous step it newly puts to work has the holder's own fresh dry run and a
// confirmation (PLT-178). It answers with what the guard found, for the audit event.
func (s *Service) mayEnable(ctx context.Context, e enabling) (switchOn, error) {
	if err := s.ruleReady(ctx, e.rule); err != nil {
		return switchOn{}, err
	}
	so, err := e.switchOn()
	if err != nil || len(so.steps) == 0 {
		return so, err
	}
	return so, s.requireDryRun(ctx, e, so)
}

// ruleReady refuses to switch on a rule that still has problems, and names each, so the
// screen can show them on their cards (spec 091, PLT-078).
func (s *Service) ruleReady(ctx context.Context, r Rule) error {
	checked, err := s.withProblems(ctx, r)
	if err != nil {
		return err
	}
	if len(checked.Problems) == 0 {
		return nil
	}
	fields := make([]apperr.FieldProblem, 0, len(checked.Problems))
	for _, p := range checked.Problems {
		fields = append(fields, apperr.FieldProblem{Field: p.Where, Problem: p.Code, Message: p.Message})
	}
	return &apperr.Error{Kind: apperr.KindInvalid, Code: "rule_not_ready", Fields: fields,
		Message: "Fix what the rule still needs before turning it on."}
}

// requireTrigger refuses a definition that does not say when it runs: a rule without a
// trigger cannot be saved, by any client (spec 091, D7).
func requireTrigger(d Definition) error {
	if strings.TrimSpace(d.Trigger.Kind) == "" {
		return apperr.Invalid("Choose when this rule runs.")
	}
	return nil
}

// admit refuses a definition that cannot be saved: one without a trigger, one a client wrote in
// a format newer than this release knows, and a new or changed one of a format above 1 while a
// node of an older release runs, because that node would drop what it does not know when it
// saves the rule (spec 121, D33). stored is the definition the rule has, or nil for a new rule:
// keeping it as it is, such as to switch the rule off, writes nothing new and is never held. The
// format stored is always the one worked out from the definition.
func (s *Service) admit(ctx context.Context, in Input, stored *Definition) error {
	if err := requireTrigger(in.Definition); err != nil {
		return err
	}
	if in.Format > formatNewest {
		return &apperr.Error{Kind: apperr.KindInvalid, Code: "format_too_new",
			Message: "This rule was written for a newer release. Save it once every node runs that release."}
	}
	if in.Definition.Format() <= formatOne {
		return nil
	}
	if stored != nil {
		if same, err := sameDefinition(*stored, in.Definition); err != nil || same {
			return err
		}
	}
	return s.Features.RefuseFormatWhileOlderReleaseRuns(ctx)
}

func (s *Service) recordChange(ctx context.Context, tx pgx.Tx, c identity.Caller, action string, r Rule) error {
	return s.recordWith(ctx, tx, c, action, r, map[string]any{"name": r.Name, "enabled": r.Enabled, "format": r.Definition.Format()})
}

func (s *Service) recordWith(ctx context.Context, tx pgx.Tx, c identity.Caller, action string, r Rule, details map[string]any) error {
	space := ""
	if r.SpaceID != nil {
		space = r.SpaceID.String()
	}
	if _, err := audit.Record(ctx, tx, c.Event(action, "rule", r.ID.String(), space, details)); err != nil {
		return err
	}
	_, err := outbox.Enqueue(ctx, tx, action, map[string]any{"rule_id": r.ID, "space_id": r.SpaceID})
	return err
}

func (s *Service) scheduleFrom(d Definition) *time.Time {
	if d.Trigger.Kind != TriggerSchedule || len(d.Trigger.problems()) > 0 {
		return nil
	}
	next := nextRun(d.Trigger, s.now())
	return &next
}

// Create adds a rule. A rule with open problems is stored, and stays off.
func (s *Service) Create(ctx context.Context, c identity.Caller, spaceID *uuid.UUID, in Input) (Rule, error) {
	if err := s.mayManage(ctx, c, spaceID); err != nil {
		return Rule{}, err
	}
	name, err := cleanName(in.Name)
	if err != nil {
		return Rule{}, err
	}
	if err := s.admit(ctx, in, nil); err != nil {
		return Rule{}, err
	}
	account, err := s.account(ctx, c, in)
	if err != nil {
		return Rule{}, err
	}
	if err := s.checkSpaces(ctx, spaceID, &in.Definition); err != nil {
		return Rule{}, err
	}
	r := Rule{ID: ids.New(), SpaceID: spaceID, Name: name, Enabled: in.Enabled, Definition: in.Definition, OwnerID: c.UserID, AccountID: account}
	if r.Enabled {
		// A rule that does not exist yet has no dry run, so one with a dangerous step is made off.
		if _, err := s.mayEnable(ctx, enabling{caller: c, rule: r, confirm: in.ConfirmDangerous}); err != nil {
			return r, err
		}
	}
	raw, err := json.Marshal(in.Definition)
	if err != nil {
		return r, err
	}
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO automation_rules (id, space_id, name, enabled, definition, trigger, owner_id, account_id, next_run_at, format)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`, r.ID, r.SpaceID, r.Name, r.Enabled, raw, in.Definition.Trigger.Kind,
			r.OwnerID, r.AccountID, s.scheduleFrom(in.Definition), in.Definition.Format()); err != nil {
			return err
		}
		return s.recordChange(ctx, tx, c, "rule.created", r)
	})
	if err != nil {
		return r, err
	}
	return s.Get(ctx, c, r.ID)
}

// Update changes a rule. Saving a rule ends a pause: the person looked at it. Only its
// holder changes it; someone else may switch it off, or take it over (spec 092).
func (s *Service) Update(ctx context.Context, c identity.Caller, id uuid.UUID, in Input) (Rule, error) {
	r, err := s.Get(ctx, c, id)
	if err != nil {
		return r, err
	}
	name, err := cleanName(in.Name)
	if err != nil {
		return r, err
	}
	if err := s.checkSpaces(ctx, r.SpaceID, &in.Definition); err != nil {
		return r, err
	}
	held, err := s.holds(ctx, c, r)
	if err != nil {
		return r, err
	}
	switch {
	case held:
		return s.change(ctx, c, r, name, in)
	case in.TakeOver:
		return s.takeOver(ctx, c, r, name, in)
	}
	return s.switchOff(ctx, c, r, name, in)
}

// errMoved answers a save that lost a race with a take-over: the rule changed hands
// after it was read.
func errMoved() error {
	return apperr.Conflict("rule_changed", "Someone else changed this rule. Open it again.")
}

// change saves a rule for its holder. The row must still have the owner and account
// that were read, so a take-over in between is never undone.
func (s *Service) change(ctx context.Context, c identity.Caller, r Rule, name string, in Input) (Rule, error) {
	if err := s.admit(ctx, in, &r.Definition); err != nil {
		return r, err
	}
	account, err := s.accountFor(ctx, c, r, in)
	if err != nil {
		return r, err
	}
	read := r
	r.Name, r.Enabled, r.Definition, r.AccountID = name, in.Enabled, in.Definition, account
	var guarded switchOn
	if r.Enabled {
		if guarded, err = s.mayEnable(ctx, enabling{caller: c, rule: r, was: &read, confirm: in.ConfirmDangerous}); err != nil {
			return r, err
		}
	}
	raw, err := json.Marshal(in.Definition)
	if err != nil {
		return r, err
	}
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE automation_rules SET name = $2, enabled = $3, definition = $4, trigger = $5, account_id = $6,
			next_run_at = $7, paused_at = NULL, updated_at = now(), format = $10 WHERE id = $1 AND owner_id = $8 AND account_id = $9`, r.ID, r.Name, r.Enabled, raw,
			in.Definition.Trigger.Kind, r.AccountID, s.scheduleFrom(in.Definition), read.OwnerID, read.AccountID, in.Definition.Format())
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errMoved()
		}
		return s.recordWith(ctx, tx, c, "rule.changed", r, changeDetails(r, guarded))
	})
	if err != nil {
		return r, err
	}
	return s.Get(ctx, c, r.ID)
}

// accountFor is the account a change of a rule gives it: the one it has, or the one the
// request asks for, when the caller may lend it.
func (s *Service) accountFor(ctx context.Context, c identity.Caller, r Rule, in Input) (uuid.UUID, error) {
	if in.AccountID == nil {
		return r.AccountID, nil
	}
	return s.account(ctx, c, in)
}

// changeDetails are the details of rule.changed. A change that switched dangerous steps on
// says so, with the hash that was confirmed and when the dry run was made (PLT-178): never
// a title, a body or a secret.
func changeDetails(r Rule, guarded switchOn) map[string]any {
	details := map[string]any{"name": r.Name, "enabled": r.Enabled}
	if len(guarded.steps) > 0 {
		details["confirmed_dangerous"] = true
		details["hash"] = guarded.hash
		details["dry_run_at"] = r.dryRunAt
	}
	return details
}

// switchOff lets someone who may manage a rule, but does not hold it, switch it off
// at once (PLT-083). Anything else would choose what the holder's rights are used for.
func (s *Service) switchOff(ctx context.Context, c identity.Caller, r Rule, name string, in Input) (Rule, error) {
	same, err := sameDefinition(r.Definition, in.Definition)
	if err != nil {
		return r, err
	}
	otherAccount := in.AccountID != nil && *in.AccountID != r.AccountID
	if in.Enabled || !same || name != r.Name || otherAccount {
		return r, errHeld()
	}
	if !r.Enabled {
		return r, nil
	}
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE automation_rules SET enabled = false, updated_at = now() WHERE id = $1", r.ID); err != nil {
			return err
		}
		r.Enabled = false
		return s.recordChange(ctx, tx, c, "rule.changed", r)
	})
	if err != nil {
		return r, err
	}
	return s.Get(ctx, c, r.ID)
}

// sameDefinition compares two definitions as they are stored.
func sameDefinition(a, b Definition) (bool, error) {
	rawA, err := json.Marshal(a)
	if err != nil {
		return false, err
	}
	rawB, err := json.Marshal(b)
	if err != nil {
		return false, err
	}
	return bytes.Equal(rawA, rawB), nil
}

// takeOver makes a rule act as the caller, who may manage it but did not hold it
// (spec 092 D3). It starts off, so nothing runs before its new holder switches it on,
// and its incoming address ends, because the previous holder knows it.
func (s *Service) takeOver(ctx context.Context, c identity.Caller, r Rule, name string, in Input) (Rule, error) {
	if err := s.admit(ctx, in, &r.Definition); err != nil {
		return r, err
	}
	account, err := s.account(ctx, c, in)
	if err != nil {
		return r, err
	}
	raw, err := json.Marshal(in.Definition)
	if err != nil {
		return r, err
	}
	previous := r
	r.Name, r.Enabled, r.Definition, r.OwnerID, r.AccountID = name, false, in.Definition, c.UserID, account
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE automation_rules SET name = $2, enabled = false, definition = $3, trigger = $4, owner_id = $5,
			account_id = $6, next_run_at = $7, paused_at = NULL, dry_run_at = NULL, dry_run_hash = NULL, dry_run_by = NULL, updated_at = now(), format = $10
			WHERE id = $1 AND owner_id = $8 AND account_id = $9`,
			r.ID, r.Name, raw, in.Definition.Trigger.Kind, r.OwnerID, r.AccountID, s.scheduleFrom(in.Definition), previous.OwnerID, previous.AccountID,
			in.Definition.Format())
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errMoved()
		}
		if _, err := tx.Exec(ctx, "DELETE FROM automation_hooks WHERE rule_id = $1", r.ID); err != nil {
			return err
		}
		if err := s.recordWith(ctx, tx, c, "rule.taken_over", r, map[string]any{"name": r.Name, "format": r.Definition.Format(),
			"from_owner": previous.OwnerID.String(), "from_account": previous.AccountID.String()}); err != nil {
			return err
		}
		return s.tellPreviousHolders(ctx, tx, c, previous)
	})
	if err != nil {
		return r, err
	}
	return s.Get(ctx, c, r.ID)
}

// tellPreviousHolders tells the owner and the account a rule had, other than whoever
// took it over, that it is no longer theirs.
func (s *Service) tellPreviousHolders(ctx context.Context, tx pgx.Tx, c identity.Caller, previous Rule) error {
	for _, person := range slices.Compact([]uuid.UUID{previous.OwnerID, previous.AccountID}) {
		if person == c.UserID {
			continue
		}
		told := previous
		told.OwnerID = person
		if err := s.tellOwner(ctx, tx, told, "taken_over", nil); err != nil {
			return err
		}
	}
	return nil
}

// Delete removes a rule with its log.
func (s *Service) Delete(ctx context.Context, c identity.Caller, id uuid.UUID) error {
	r, err := s.Get(ctx, c, id)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "DELETE FROM automation_rules WHERE id = $1", id); err != nil {
			return err
		}
		return s.recordChange(ctx, tx, c, "rule.deleted", r)
	})
}

// requireHolder refuses someone who does not hold a rule (spec 092, spec 093).
func (s *Service) requireHolder(ctx context.Context, c identity.Caller, r Rule) error {
	held, err := s.holds(ctx, c, r)
	if err != nil {
		return err
	}
	if !held {
		return errHeld()
	}
	return nil
}

// NewHook makes the secret address of a rule, and ends the old one. The token shows
// once and is stored hashed, like a personal token. Whoever knows the address starts
// the rule with its account's rights, so only its holder hands one out (spec 093).
func (s *Service) NewHook(ctx context.Context, c identity.Caller, id uuid.UUID) (string, error) {
	r, err := s.Get(ctx, c, id)
	if err != nil {
		return "", err
	}
	if err := s.requireHolder(ctx, c, r); err != nil {
		return "", err
	}
	if r.Definition.Trigger.Kind != TriggerIncoming {
		return "", apperr.Invalid("Only a rule with an incoming webhook has an address.")
	}
	secret := make([]byte, hookTokenBytes)
	if _, err := rand.Read(secret); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(secret)
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO automation_hooks (rule_id, token_hash) VALUES ($1, $2)
			ON CONFLICT (rule_id) DO UPDATE SET token_hash = EXCLUDED.token_hash`, id, hashToken(token)); err != nil {
			return err
		}
		return s.recordChange(ctx, tx, c, "rule.hook_changed", r)
	})
	return token, err
}

func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// RunsPerHour reads the limit of the administrator.
func (s *Service) RunsPerHour(ctx context.Context) (int, error) {
	return runsPerHour(ctx, s.Pool)
}

func runsPerHour(ctx context.Context, q db.Querier) (int, error) {
	var v struct {
		RunsPerHour int `json:"runs_per_hour"`
	}
	v.RunsPerHour = defaultRunsPerHour
	if err := settings.Load(ctx, q, settingsKey, &v); err != nil {
		return 0, err
	}
	return v.RunsPerHour, nil
}

// SetRunsPerHour stores the limit. The route requires administrator.
func (s *Service) SetRunsPerHour(ctx context.Context, c identity.Caller, limit int) error {
	if limit < 1 || limit > maxRunsPerHour {
		return apperr.Invalid("A rule runs 1 to 10000 times an hour.")
	}
	raw, err := json.Marshal(map[string]int{"runs_per_hour": limit})
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := settings.Store(ctx, tx, settingsKey, raw); err != nil {
			return err
		}
		if _, err := audit.Record(ctx, tx, c.Event("rule.limit_changed", "settings", "", "", map[string]any{"runs_per_hour": limit})); err != nil {
			return err
		}
		_, err := outbox.Enqueue(ctx, tx, "rule.limit_changed", map[string]any{"runs_per_hour": limit})
		return err
	})
}

// PurgeRuns removes the log past its 30 days (PLT-031).
func (s *Service) PurgeRuns(ctx context.Context) error {
	_, err := s.Pool.Exec(ctx, "DELETE FROM automation_runs WHERE created_at < now() - make_interval(days => $1)", runLogDays)
	return err
}
