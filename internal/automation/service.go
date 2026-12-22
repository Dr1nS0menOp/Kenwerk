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
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/attachments"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/comments"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/features"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/jobs"
	"github.com/kenwerk/kenwerk/internal/keys"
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
	Pool        db.Pool
	Settings    *settings.Service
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
	// Keyring seals the signing secrets of the calls a rule sends (spec 121, PLT-182).
	Keyring *keys.Keyring
	Origin  string
	// Log records what a request cannot tell its caller. Nil records nothing.
	Log *slog.Logger
}

// Service keeps rules and runs them.
type Service struct {
	Deps
	now func() time.Time
	// sweep holds the numbers of a sweep (PLT-173).
	sweep SweepLimits
}

// NewService creates the service, and registers the job that runs a rule.
func NewService(d Deps) *Service {
	s := &Service{Deps: d, now: time.Now, sweep: defaultSweepLimits}
	d.Jobs.RegisterRule(JobRun, s.runJob)
	d.Jobs.OnInterrupted(JobRun, s.runInterrupted)
	// The parts of a sweep can take minutes, so they never take the slot kept for short jobs, and
	// at most two of them run at once on the instance, dry runs included (PLT-173).
	d.Jobs.RegisterLong(JobSweep, s.sweepJob)
	d.Jobs.RegisterLong(JobSweepTest, s.sweepTestJob)
	d.Jobs.Limit(jobs.Group{Name: sweepGroupName, Kinds: []string{JobSweep, JobSweepTest}, Max: sweepSlots})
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
	// Hook is the incoming address of a rule with the trigger incoming, as one rule is read: signed
	// or not, and what it refused this hour (PLT-179). It never holds a secret.
	Hook     *HookAddress `json:"hook"`
	Problems []Problem    `json:"problems"`
	// Format is the oldest format that holds the definition, worked out from it (spec 121, D32):
	// 1 unless it uses something a previous release does not know.
	Format int `json:"format"`
	// YouHold says whether the person asking holds the rule (spec 092), so a screen offers a
	// take-over rather than a save that fails. The server decides either way.
	YouHold   bool      `json:"you_hold"`
	UpdatedAt time.Time `json:"updated_at"`
	// Labels and Description say what the rule is for, so a list of hundreds can be sorted and
	// filtered (PLT-079, PLT-084).
	Labels      []string `json:"labels"`
	Description string   `json:"description"`
	// WhoMayChange says whether others who manage automation may change the rule when they do not
	// hold it (PLT-082). Whoever changes it, it goes off, and only its holder switches it on.
	WhoMayChange string `json:"who_may_change"`
	// FailureNotice says what a failed run tells the owner (PLT-080).
	FailureNotice string `json:"failure_notice"`
	// FromTemplate is the key of the template the rule was made from; empty for a rule that was not
	// (PLT-088, PLT-144).
	FromTemplate string `json:"from_template"`
	// YouMayChange says whether the person asking may save changes to the rule as it is: they hold
	// it, or its holder let managers change it. The screen offers a take-over only when it is false.
	YouMayChange bool `json:"you_may_change"`
	// ChangedByOtherAt is when someone other than the holder last changed the rule, until the holder
	// confirms its steps and switches it on (spec 121, D134). A screen opens the rule rather than
	// switching it on from the list.
	ChangedByOtherAt *time.Time `json:"changed_by_other_at"`
	// Space names the space of a rule of a space, for the list of rules, which only fills it in.
	Space *RulePlace `json:"space"`
	// ReadOnly marks a rule of the instance in the list of a space (PLT-116): its row is cut down
	// to what the list shows, and the person asking cannot open or change it.
	ReadOnly bool `json:"read_only"`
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
	skipToldAt  *time.Time
	dryRunAt    *time.Time
	dryRunHash  string
	dryRunBy    uuid.UUID
}

// RulePlace is the space a rule acts in, as the list of rules shows it: its badge and name.
type RulePlace struct {
	Key     string `json:"key"`
	Name    string `json:"name"`
	Icon    string `json:"icon"`
	HasIcon bool   `json:"has_icon"`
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
	// The details of a rule are pointers: a request that leaves one out keeps what the rule has, so
	// a client that does not know them, and a call that only switches a rule off, never wipe them.
	Description *string   `json:"description"`
	Labels      *[]string `json:"labels"`
	// WhoMayChange and FailureNotice are the holder's to choose.
	WhoMayChange  *string `json:"who_may_change"`
	FailureNotice *string `json:"failure_notice"`
	// FromTemplate names the template a new rule was made from. It is read only when the rule is made.
	FromTemplate *string `json:"from_template"`
	// TakeOverReason says why the caller takes the rule over, and is needed with TakeOver (PLT-083).
	TakeOverReason string `json:"take_over_reason"`
	// builtFromTemplate says that the server built the definition from the catalogue (CreateFrom). It has no
	// JSON name, so no request, file or token can set it.
	builtFromTemplate bool
}

// errHeld answers someone who may manage a rule but does not hold it, and tries to
// change more than switching it off (spec 092 D1).
func errHeld() error {
	return apperr.Conflict("rule_held", "This rule acts as someone else, so only they can change it. You can switch it off, or take it over.")
}

const ruleFields = `r.id, r.space_id, r.name, r.enabled, r.definition, r.owner_id, COALESCE(o.display_name, ''), r.account_id,
	r.paused_at, r.next_run_at, r.told_at,
	(SELECT max(x.created_at) FROM automation_runs x WHERE x.rule_id = r.id),
	COALESCE((SELECT x.state FROM automation_runs x WHERE x.rule_id = r.id ORDER BY x.created_at DESC LIMIT 1), ''),
	EXISTS (SELECT 1 FROM automation_hooks h WHERE h.rule_id = r.id), r.updated_at,
	r.dry_run_at, COALESCE(r.dry_run_hash, ''), COALESCE(r.dry_run_by, '00000000-0000-0000-0000-000000000000'::uuid),
	r.description, r.labels, r.who_may_change, r.failure_notice, r.from_template, r.skip_told_at, r.changed_by_other_at`

const ruleColumns = ruleFields + `
	FROM automation_rules r LEFT JOIN users o ON o.id = r.owner_id `

func scanRule(row pgx.Row) (Rule, error) {
	return scanRuleWith(row)
}

// scanRuleWith reads the columns of ruleFields, and then any more that the query selects after
// them into extra.
func scanRuleWith(row pgx.Row, extra ...any) (Rule, error) {
	r := Rule{Labels: []string{}}
	var definition []byte
	dest := append([]any{&r.ID, &r.SpaceID, &r.Name, &r.Enabled, &definition, &r.OwnerID, &r.OwnerName, &r.AccountID,
		&r.PausedAt, &r.nextRunAt, &r.toldAt, &r.LastRunAt, &r.LastState, &r.HasHook, &r.UpdatedAt,
		&r.dryRunAt, &r.dryRunHash, &r.dryRunBy,
		&r.Description, &r.Labels, &r.WhoMayChange, &r.FailureNotice, &r.FromTemplate, &r.skipToldAt, &r.ChangedByOtherAt}, extra...)
	err := row.Scan(dest...)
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
// for an instance rule (spec 015, H5). A rule of the instance belongs to no space, so a
// credential limited to some spaces never manages one, whoever it belongs to: reading, changing
// and deleting one are refused, as is making one (D96).
func (s *Service) mayManage(ctx context.Context, c identity.Caller, spaceID *uuid.UUID) error {
	if spaceID == nil && permissions.CredentialSpaces(ctx) != nil {
		return apperr.Forbidden()
	}
	return s.mayManageNarrowed(ctx, c, spaceID)
}

// mayManageNarrowed is mayManage for the three lists of the administration, which are narrowed by
// the credential's spaces in their own queries (AU3): a limited credential reads from them only what
// lies in its spaces, so the administration's door stays open to it.
func (s *Service) mayManageNarrowed(ctx context.Context, c identity.Caller, spaceID *uuid.UUID) error {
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
	gone, err := s.goneThings(ctx, []Rule{r})
	if err != nil {
		return r, err
	}
	r.Problems = problemsOf(r, gone[0])
	return r, nil
}

// problemsOf joins what a rule still lacks: in its definition, in the values its steps use, and
// the things it names that are gone. A rule is switched on only when none is left (PLT-078).
func problemsOf(r Rule, gone []Problem) []Problem {
	out := append(r.Definition.Problems(), r.Definition.valueProblems(r.SpaceID != nil)...)
	return append(out, gone...)
}

// namesGroup says whether a step points at a group by its id.
func (a Action) namesGroup() bool {
	return (a.To == ToGroup || a.Type == ActRestrict) && a.TargetID != nil
}

// goneThings finds groups and hosts the rules still name, so each shows on its rule and stops it
// from running (H5). It answers for all the rules in two queries at most, however many there are,
// and gives each rule its own list, in the order of the rules.
func (s *Service) goneThings(ctx context.Context, rules []Rule) ([][]Problem, error) {
	addresses, groups := namedThings(rules)
	refused, err := s.Outward.Refusals(ctx, addresses)
	if err != nil {
		return nil, err
	}
	existing, err := s.existingGroups(ctx, groups)
	if err != nil {
		return nil, err
	}
	out := make([][]Problem, len(rules))
	for n, r := range rules {
		if out[n], err = goneOn(r.Definition, refused, existing); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// namesHost says whether a step sends something to an address.
func (a Action) namesHost() bool { return a.Type == ActWebhook || a.Type == ActChat }

// namedThings collects the addresses and the groups the steps of the rules point at.
func namedThings(rules []Rule) ([]string, []uuid.UUID) {
	var addresses []string
	var groups []uuid.UUID
	for _, r := range rules {
		// Every step, inside a For each step or not, through the one walk that goes no deeper than a
		// rule may go.
		r.Definition.walkSteps(func(at stepAt) {
			if at.action.namesHost() {
				addresses = append(addresses, at.action.Address)
			}
			if at.action.namesGroup() {
				groups = append(groups, *at.action.TargetID)
			}
		})
	}
	return addresses, groups
}

// goneOn gives the problems of the steps of one definition: an address that is refused, a group
// that is gone.
func goneOn(d Definition, refused map[string]error, existing map[uuid.UUID]bool) ([]Problem, error) {
	problems := []Problem{}
	var failed error
	d.walkSteps(func(at stepAt) {
		found, err := goneFrom(at, refused, existing)
		problems = append(problems, found...)
		failed = errors.Join(failed, err)
	})
	return problems, failed
}

// goneFrom finds a host or a group that one step still names and that is refused or gone.
func goneFrom(at stepAt, refused map[string]error, existing map[uuid.UUID]bool) ([]Problem, error) {
	a := at.action
	out := []Problem{}
	if cause, bad := refused[a.Address]; bad && a.namesHost() {
		e, ok := apperr.As(cause)
		if !ok {
			return nil, cause
		}
		out = append(out, fault{code: "host_not_allowed", message: e.Message}.at(at.index, at.where))
	}
	if a.namesGroup() && !existing[*a.TargetID] {
		out = append(out, fault{code: "group_gone", message: "This group no longer exists."}.at(at.index, at.where))
	}
	return out, nil
}

// existingGroups says which of these groups still exist, with one query.
func (s *Service) existingGroups(ctx context.Context, groups []uuid.UUID) (map[uuid.UUID]bool, error) {
	existing := map[uuid.UUID]bool{}
	if len(groups) == 0 {
		return existing, nil
	}
	rows, err := s.Pool.Query(ctx, "SELECT id FROM groups WHERE id = ANY ($1)", groups)
	if err != nil {
		return nil, err
	}
	found, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	for _, id := range found {
		existing[id] = true
	}
	return existing, err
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
	if r, err = s.forViewer(ctx, c, r); err != nil {
		return r, err
	}
	// The address is the holder's to hand out, so the holder alone sees it (spec 121, D192).
	if r.YouHold && r.Definition.Trigger.Kind == TriggerIncoming {
		r.Hook, err = s.hookOf(ctx, r.ID)
	}
	return r, err
}

// forViewer adds what the person asking needs to see of a rule: its problems, and whether
// they hold it.
func (s *Service) forViewer(ctx context.Context, c identity.Caller, r Rule) (Rule, error) {
	list := []Rule{r}
	err := s.forViewers(ctx, c, list)
	return list[0], err
}

// forViewers does that for a list of rules in place, in a number of queries that does not grow
// with the rules: the list of a space shows hundreds of them. Each rule also gets what the guard of
// PLT-178 needs a client to know (withGuard): its dangerous steps, the hash a confirmation must
// name and whether the holder's dry run still counts. A rule the guard cannot work out is an error,
// never a rule that looks safe.
func (s *Service) forViewers(ctx context.Context, c identity.Caller, rules []Rule) error {
	gone, err := s.goneThings(ctx, rules)
	if err != nil {
		return err
	}
	held, err := s.holdsAll(ctx, c, rules)
	if err != nil {
		return err
	}
	for i := range rules {
		rules[i].Problems = problemsOf(rules[i], gone[i])
		if rules[i], err = s.withGuard(rules[i]); err != nil {
			return err
		}
		rules[i].YouHold = held[i]
		rules[i].YouMayChange = held[i] || rules[i].mayBeChangedByManagers()
	}
	return nil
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
	held, err := s.holdsAll(ctx, c, []Rule{r})
	return held[0], err
}

// holdsAll says that of each rule of a list, with at most two queries however long it is: whether
// the caller may lend a service account, and which of the accounts are service accounts.
func (s *Service) holdsAll(ctx context.Context, c identity.Caller, rules []Rule) ([]bool, error) {
	held := make([]bool, len(rules))
	var lent []int
	for i, r := range rules {
		switch {
		case c.UserID == r.AccountID:
			held[i] = true
		case c.UserID == r.OwnerID:
			lent = append(lent, i)
		}
	}
	if len(lent) == 0 {
		return held, nil
	}
	isAdmin, err := s.Identity.HasGlobalPermission(ctx, c.UserID, identity.PermAdministrator)
	if err != nil || !isAdmin {
		return held, err
	}
	accounts := make([]uuid.UUID, 0, len(lent))
	for _, i := range lent {
		accounts = append(accounts, rules[i].AccountID)
	}
	service, err := s.serviceAccounts(ctx, accounts)
	for _, i := range lent {
		held[i] = slices.Contains(service, rules[i].AccountID)
	}
	return held, err
}

// serviceAccounts picks the service accounts out of these accounts, with one query.
func (s *Service) serviceAccounts(ctx context.Context, accounts []uuid.UUID) ([]uuid.UUID, error) {
	rows, err := s.Pool.Query(ctx, "SELECT id FROM users WHERE id = ANY ($1) AND type = $2", accounts, identity.TypeService)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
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
	if err != nil || !so.asks() {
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

// newRule is a rule that has passed every check and waits to be stored.
type newRule struct {
	rule Rule
	raw  []byte
	// builtFromTemplate is copied from the Input: the audit log says it of a rule the server built.
	builtFromTemplate bool
}

// prepare checks a rule that someone who may manage rules there wants to add, and gives it its
// id, its owner and the account it acts as. A rule with open problems may be stored, and stays off.
func (s *Service) prepare(ctx context.Context, c identity.Caller, spaceID *uuid.UUID, in Input) (newRule, error) {
	name, err := cleanName(in.Name)
	if err != nil {
		return newRule{}, err
	}
	if err := s.admit(ctx, in, nil); err != nil {
		return newRule{}, err
	}
	account, err := s.account(ctx, c, in)
	if err != nil {
		return newRule{}, err
	}
	if err := s.checkSpaces(ctx, spaceID, &in.Definition); err != nil {
		return newRule{}, err
	}
	r := Rule{ID: ids.New(), SpaceID: spaceID, Name: name, Enabled: in.Enabled, Definition: in.Definition, OwnerID: c.UserID, AccountID: account,
		Labels: []string{}, WhoMayChange: ChangeOwnerOnly, FailureNotice: NoticeFirst}
	if _, err := r.applyDetails(in); err != nil {
		return newRule{}, err
	}
	if in.FromTemplate != nil {
		if r.FromTemplate, err = cleanTemplateKey(*in.FromTemplate); err != nil {
			return newRule{}, err
		}
	}
	if r.Enabled {
		// A rule that does not exist yet has no dry run, so one with a dangerous step is made off.
		if _, err := s.mayEnable(ctx, enabling{caller: c, rule: r, confirm: in.ConfirmDangerous}); err != nil {
			return newRule{}, err
		}
	}
	raw, err := json.Marshal(in.Definition)
	return newRule{rule: r, raw: raw, builtFromTemplate: in.builtFromTemplate}, err
}

// insert stores a checked rule, and records that it was made, in the transaction of the caller.
func (s *Service) insert(ctx context.Context, tx pgx.Tx, c identity.Caller, n newRule) error {
	r := n.rule
	if _, err := tx.Exec(ctx, `INSERT INTO automation_rules (id, space_id, name, enabled, definition, trigger, owner_id, account_id, next_run_at, format,
		description, labels, who_may_change, failure_notice, from_template)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)`, r.ID, r.SpaceID, r.Name, r.Enabled, n.raw, r.Definition.Trigger.Kind,
		r.OwnerID, r.AccountID, s.scheduleFrom(r.Definition), r.Definition.Format(),
		r.Description, r.Labels, r.WhoMayChange, r.FailureNotice, r.FromTemplate); err != nil {
		return err
	}
	if err := s.recordWith(ctx, tx, c, "rule.created", r, createdDetails(r, n.builtFromTemplate)); err != nil {
		return err
	}
	if len(r.Labels) == 0 {
		return nil
	}
	return s.recordLabelsChanged(ctx, tx, c, r, detailChange{added: r.Labels})
}

// createdDetails are what the audit event of a new rule says: the same as for any change, and the key of the
// template the rule was made from, which names a catalogue entry and never a person's text. A rule the
// server built from the template says so too; one that only names a template, as the editor does after a
// person changed the steps, does not.
func createdDetails(r Rule, builtFromTemplate bool) map[string]any {
	details := map[string]any{"name": r.Name, "enabled": r.Enabled, "format": r.Definition.Format()}
	if r.FromTemplate != "" {
		details["from_template"] = r.FromTemplate
	}
	if builtFromTemplate {
		details["built_from_template"] = true
	}
	return details
}

// recordLabelsChanged records which labels a rule gained and lost, with the labels themselves:
// they are names for finding rules, never personal text.
func (s *Service) recordLabelsChanged(ctx context.Context, tx pgx.Tx, c identity.Caller, r Rule, change detailChange) error {
	return s.recordWith(ctx, tx, c, "rule.labels_changed", r, map[string]any{
		"name": r.Name, "labels": r.Labels, "added": nonNil(change.added), "removed": nonNil(change.removed)})
}

// nonNil makes a list that marshals as [] rather than null.
func nonNil(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}

// Create adds a rule. A rule with open problems is stored, and stays off.
func (s *Service) Create(ctx context.Context, c identity.Caller, spaceID *uuid.UUID, in Input) (Rule, error) {
	if err := s.mayManage(ctx, c, spaceID); err != nil {
		return Rule{}, err
	}
	return s.createChecked(ctx, c, spaceID, in)
}

// createChecked adds a rule for a caller whom mayManage let through.
func (s *Service) createChecked(ctx context.Context, c identity.Caller, spaceID *uuid.UUID, in Input) (Rule, error) {
	made, err := s.prepare(ctx, c, spaceID, in)
	if err != nil {
		return Rule{}, err
	}
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error { return s.insert(ctx, tx, c, made) })
	if err != nil {
		return made.rule, err
	}
	return s.Get(ctx, c, made.rule.ID)
}

// maxImportedRules bounds a file of rules that is taken in one go.
const maxImportedRules = 100

// Import adds a list of rules, each switched off and acting as the caller, as one: every one is
// checked before any is stored, and they are stored in one transaction, so a list that holds a
// rule that cannot be added adds none (PLT-106). The error names the rule that failed.
func (s *Service) Import(ctx context.Context, c identity.Caller, spaceID *uuid.UUID, list []Input) ([]Rule, error) {
	if err := s.mayManage(ctx, c, spaceID); err != nil {
		return nil, err
	}
	if len(list) == 0 || len(list) > maxImportedRules {
		return nil, apperr.Invalid("Import between 1 and 100 rules at a time.")
	}
	checked, err := s.prepareAll(ctx, c, spaceID, list)
	if err != nil {
		return nil, err
	}
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		for _, made := range checked {
			if err := s.insert(ctx, tx, c, made); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.imported(ctx, c, checked), nil
}

// imported gives the rules of an import that was committed, as the caller sees them. The rules are
// stored whatever happens here, so a rule that cannot be read back is no reason to tell the client
// that the import failed: it would import them all again. Then the answer is made from the rules
// as they were prepared, which holds their ids.
func (s *Service) imported(ctx context.Context, c identity.Caller, checked []newRule) []Rule {
	read, err := s.readBack(ctx, c, checked)
	if err == nil {
		return read
	}
	// Recorded here, once, with the ids and never the names or steps of the rules: the caller
	// is not told, so this is where an operator finds out.
	ruleIDs := make([]uuid.UUID, len(checked))
	prepared := make([]Rule, len(checked))
	for i, made := range checked {
		ruleIDs[i] = made.rule.ID
		prepared[i] = s.asPrepared(made.rule)
	}
	s.logger().Error("an import was stored, but its rules could not be read back; the answer holds them as prepared",
		"rules", ruleIDs, "error", err)
	return prepared
}

// readBack gives the rules of a stored import as the caller sees them.
func (s *Service) readBack(ctx context.Context, c identity.Caller, checked []newRule) ([]Rule, error) {
	read := make([]Rule, len(checked))
	for i, made := range checked {
		r, err := s.load(ctx, s.Pool, made.rule.ID)
		if err != nil {
			return nil, err
		}
		read[i] = r
	}
	if err := s.forViewers(ctx, c, read); err != nil {
		return nil, err
	}
	return read, nil
}

// logger is the log of the service, or one that records nothing where it was given none.
func (s *Service) logger() *slog.Logger {
	if s.Log == nil {
		return slog.New(slog.DiscardHandler)
	}
	return s.Log
}

// asPrepared is a rule as it was prepared, told with lists where a list belongs and with the steps
// that need a try and a confirmation, so a client that gets it can still not switch it on blindly.
func (s *Service) asPrepared(r Rule) Rule {
	r.Problems, r.Labels = []Problem{}, nonNil(r.Labels)
	if guarded, err := s.withGuard(r); err == nil {
		return guarded
	}
	// The hash could not be made: the steps are named without it, and the server refuses to switch
	// the rule on without the hash in any case.
	r.Dangerous = r.Definition.dangerousSteps(r.SpaceID)
	return r
}

// prepareAll checks every rule of an imported list, each as one that is off and acts as the caller.
func (s *Service) prepareAll(ctx context.Context, c identity.Caller, spaceID *uuid.UUID, list []Input) ([]newRule, error) {
	checked := make([]newRule, 0, len(list))
	for i, in := range list {
		in.Enabled, in.AccountID, in.TakeOver = false, nil, false
		made, err := s.prepare(ctx, c, spaceID, in)
		if err != nil {
			return nil, inRule(i, in.Name, err)
		}
		checked = append(checked, made)
	}
	return checked, nil
}

// inRule says which rule of an imported list was refused, in the words of the refusal.
func inRule(index int, name string, err error) error {
	refused, ok := apperr.As(err)
	if !ok {
		return err
	}
	named := *refused
	named.Message = "Rule " + strconv.Itoa(index+1) + " (" + strings.TrimSpace(name) + "): " + refused.Message
	return &named
}

// Update changes a rule. Saving a rule ends a pause: the person looked at it. Only its
// holder changes it; someone else may switch it off, take it over with a reason (spec 092,
// PLT-083), or, when the holder let managers change it, change it and leave it off (PLT-082).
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
	// Who may do what with a rule they do not hold (PLT-082, D24): a take-over asks for a reason; a
	// change is open to managers only when the holder let them, and then it leaves the rule off;
	// otherwise only switching off is open.
	switch {
	case held:
		return s.change(ctx, c, r, name, in)
	case in.TakeOver:
		return s.takeOver(ctx, c, r, name, in)
	case r.mayBeChangedByManagers():
		return s.changeAsManager(ctx, c, r, name, in)
	}
	return s.switchOff(ctx, c, r, name, in)
}

// errMoved answers a save that lost a race with a take-over: the rule changed hands
// after it was read.
func errMoved() error {
	return apperr.Conflict("rule_changed", "Someone else changed this rule. Open it again.")
}

// ruleEdit is what a write of a rule needs: the rule as it was read and as it is to be, and what the
// change was, for the audit.
type ruleEdit struct {
	before, after Rule
	guarded       switchOn
	changed       []string
	details       detailChange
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
	details, err := r.applyDetails(in)
	if err != nil {
		return r, err
	}
	guarded, err := s.guardChange(ctx, c, read, r, in)
	if err != nil {
		return r, err
	}
	changed, err := changedFields(read, r, details)
	if err != nil {
		return r, err
	}
	if err := s.writeChange(ctx, c, ruleEdit{before: read, after: r, guarded: guarded, changed: changed, details: details}); err != nil {
		return r, err
	}
	return s.Get(ctx, c, r.ID)
}

// guardChange asks the guard of dangerous steps when a change leaves the rule on.
func (s *Service) guardChange(ctx context.Context, c identity.Caller, read, r Rule, in Input) (switchOn, error) {
	if !r.Enabled {
		return switchOn{}, nil
	}
	return s.mayEnable(ctx, enabling{caller: c, rule: r, was: &read, confirm: in.ConfirmDangerous})
}

// writeChange stores the change of a holder with its audit entries, in one transaction.
func (s *Service) writeChange(ctx context.Context, c identity.Caller, e ruleEdit) error {
	r := e.after
	raw, err := json.Marshal(r.Definition)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE automation_rules SET name = $2, enabled = $3, definition = $4, trigger = $5, account_id = $6,
			next_run_at = $7, paused_at = NULL, updated_at = now(), format = $10, description = $11, labels = $12,
			who_may_change = $13, failure_notice = $14,
			changed_by_other_at = CASE WHEN $3 THEN NULL ELSE changed_by_other_at END
			WHERE id = $1 AND owner_id = $8 AND account_id = $9`, r.ID, r.Name, r.Enabled, raw,
			r.Definition.Trigger.Kind, r.AccountID, s.scheduleFrom(r.Definition), e.before.OwnerID, e.before.AccountID, r.Definition.Format(),
			r.Description, r.Labels, r.WhoMayChange, r.FailureNotice)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errMoved()
		}
		if err := s.recordWith(ctx, tx, c, "rule.changed", r, changeDetails(r, e.guarded, e.changed)); err != nil {
			return err
		}
		return s.recordLabelsIfChanged(ctx, tx, c, r, e.details)
	})
}

// changedFields names what a save changed of a rule, for the audit event: the names of the fields,
// never what they now hold.
func changedFields(before, after Rule, details detailChange) ([]string, error) {
	changed := []string{}
	if before.Name != after.Name {
		changed = append(changed, "name")
	}
	same, err := sameDefinition(before.Definition, after.Definition)
	if err != nil {
		return nil, err
	}
	if !same {
		changed = append(changed, "definition")
	}
	if before.Enabled != after.Enabled {
		changed = append(changed, "enabled")
	}
	if before.AccountID != after.AccountID {
		changed = append(changed, "account")
	}
	return append(changed, details.fields...), nil
}

// recordLabelsIfChanged writes rule.labels_changed when a save changed the labels of the rule.
func (s *Service) recordLabelsIfChanged(ctx context.Context, tx pgx.Tx, c identity.Caller, r Rule, details detailChange) error {
	if !details.has("labels") {
		return nil
	}
	return s.recordLabelsChanged(ctx, tx, c, r, details)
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
func changeDetails(r Rule, guarded switchOn, changed []string) map[string]any {
	details := map[string]any{"name": r.Name, "enabled": r.Enabled, "changed": changed}
	if guarded.asks() {
		details["hash"] = guarded.hash
	}
	if len(guarded.steps) > 0 {
		details["confirmed_dangerous"] = true
		details["dry_run_at"] = r.dryRunAt
	}
	if guarded.review {
		details["confirmed_review"] = true
	}
	return details
}

// switchOff lets someone who may manage a rule, but does not hold it, switch it off
// at once (PLT-083). Anything else would choose what the holder's rights are used for.
func (s *Service) switchOff(ctx context.Context, c identity.Caller, r Rule, name string, in Input) (Rule, error) {
	if err := r.refuseAskForMoreThanSwitchingOff(name, in); err != nil {
		return r, err
	}
	if !r.Enabled {
		return r, nil
	}
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE automation_rules SET enabled = false, updated_at = now() WHERE id = $1", r.ID); err != nil {
			return err
		}
		r.Enabled = false
		return s.recordWith(ctx, tx, c, "rule.changed", r, changeDetails(r, switchOn{}, []string{"enabled"}))
	})
	if err != nil {
		return r, err
	}
	return s.Get(ctx, c, r.ID)
}

// refuseAskForMoreThanSwitchingOff refuses a request that changes anything of a rule but its
// switch: the name, the steps, the account, the description or the labels, or that switches it on.
func (r Rule) refuseAskForMoreThanSwitchingOff(name string, in Input) error {
	same, err := sameDefinition(r.Definition, in.Definition)
	if err != nil {
		return err
	}
	otherAccount := in.AccountID != nil && *in.AccountID != r.AccountID
	details, err := r.applyDetails(in)
	if err != nil {
		return err
	}
	if in.Enabled || !same || name != r.Name || otherAccount || !details.none() {
		return errHeld()
	}
	return nil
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

// endWhatThePreviousHolderKnows ends the incoming address of a rule and its signing secret: the
// previous holder knows both, and the next call makes a new secret.
func endWhatThePreviousHolderKnows(ctx context.Context, tx pgx.Tx, ruleID uuid.UUID) error {
	// The rule is locked by now, so its address is taken next and its ids last (D189).
	if _, _, err := lockHookOf(ctx, tx, ruleID); err != nil {
		return err
	}
	if err := forgetSeenCalls(ctx, tx, ruleID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM automation_hooks WHERE rule_id = $1", ruleID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, "DELETE FROM automation_secrets WHERE rule_id = $1", ruleID)
	return err
}

// changeAsManager saves a change to a rule for someone who does not hold it, when its holder let
// everyone who manages automation change it (PLT-082). The change never lends the holder's rights
// to what the holder did not choose, so the rule is left off whatever was asked (D24): only the
// holder switches it on again, after looking at the new steps: the change marks the rule, and while the
// mark is set the holder's switch-on needs a confirmation of all its steps (D134). The account, the owner
// and the choices that are the holder's stay as they are, and the holder is told.
func (s *Service) changeAsManager(ctx context.Context, c identity.Caller, r Rule, name string, in Input) (Rule, error) {
	if err := r.refuseAskForMoreThanAManagerMay(in); err != nil {
		return r, err
	}
	if err := s.admit(ctx, in, &r.Definition); err != nil {
		return r, err
	}
	read := r
	r.Name, r.Enabled, r.Definition = name, false, in.Definition
	details, err := r.applyDetails(in)
	if err != nil {
		return r, err
	}
	changed, err := changedFields(read, r, details)
	if err != nil {
		return r, err
	}
	if changesNothingButStayingOn(changed, in) {
		return read, nil
	}
	if err := s.writeManagerChange(ctx, c, ruleEdit{before: read, after: r, changed: changed, details: details}); err != nil {
		return r, err
	}
	return s.Get(ctx, c, r.ID)
}

// refuseAskForMoreThanAManagerMay refuses a request that lends the rule another account, chooses
// what only the holder chooses, or switches a rule on that is off.
func (r Rule) refuseAskForMoreThanAManagerMay(in Input) error {
	otherAccount := in.AccountID != nil && *in.AccountID != r.AccountID
	if otherAccount || r.holderDetailsDiffer(in) || (in.Enabled && !r.Enabled) {
		return errHeld()
	}
	return nil
}

// changesNothingButStayingOn says whether a change by a manager writes nothing: it changes no field,
// or only asks a rule that is on to stay on, which a change by a manager never does.
func changesNothingButStayingOn(changed []string, in Input) bool {
	return len(changed) == 0 || (len(changed) == 1 && changed[0] == "enabled" && in.Enabled)
}

// writeManagerChange stores a change by a manager, off and marked, and tells the holders. The row must still
// have the owner and account that were read, and still let managers change it, so a take-over or a
// change of that choice in between is never undone.
func (s *Service) writeManagerChange(ctx context.Context, c identity.Caller, e ruleEdit) error {
	r := e.after
	raw, err := json.Marshal(r.Definition)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE automation_rules SET name = $2, enabled = false, definition = $3, trigger = $4, next_run_at = $5,
			updated_at = now(), format = $6, description = $7, labels = $8, changed_by_other_at = now()
			WHERE id = $1 AND owner_id = $9 AND account_id = $10 AND who_may_change = $11`,
			r.ID, r.Name, raw, r.Definition.Trigger.Kind, s.scheduleFrom(r.Definition), r.Definition.Format(),
			r.Description, r.Labels, e.before.OwnerID, e.before.AccountID, ChangeManagers)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errMoved()
		}
		audited := changeDetails(r, switchOn{}, e.changed)
		audited["by_other_than_holder"] = true
		if err := s.recordWith(ctx, tx, c, "rule.changed", r, audited); err != nil {
			return err
		}
		if err := s.recordLabelsIfChanged(ctx, tx, c, r, e.details); err != nil {
			return err
		}
		return s.tellHolders(ctx, tx, c, e.before, "changed_by_other")
	})
}

// takeOver makes a rule act as the caller, who may manage it but did not hold it
// (spec 092 D3). It starts off, so nothing runs before its new holder switches it on,
// and its incoming address ends, because the previous holder knows it. The caller says why
// (PLT-083); the reason is kept in the audit log, as the reason of a recovery of access is
// (ACC-070), and goes nowhere else: not to the outbox, not to the notices.
func (s *Service) takeOver(ctx context.Context, c identity.Caller, r Rule, name string, in Input) (Rule, error) {
	reason, err := cleanReason(in.TakeOverReason)
	if err != nil {
		return r, err
	}
	if err := s.admit(ctx, in, &r.Definition); err != nil {
		return r, err
	}
	account, err := s.account(ctx, c, in)
	if err != nil {
		return r, err
	}
	previous := r
	r.Name, r.Enabled, r.Definition, r.OwnerID, r.AccountID = name, false, in.Definition, c.UserID, account
	// Who may change the rule and what a failure tells are the holder's choices, so the new holder
	// starts from the defaults, and keeps what the request names (spec 121, D135).
	r.WhoMayChange, r.FailureNotice = ChangeOwnerOnly, NoticeFirst
	details, err := r.applyDetails(in)
	if err != nil {
		return r, err
	}
	if err := s.writeTakeOver(ctx, c, ruleEdit{before: previous, after: r, details: details}, reason); err != nil {
		return r, err
	}
	return s.Get(ctx, c, r.ID)
}

// writeTakeOver stores a take-over, ends what the previous holder knows, writes the audit entry with
// the reason and tells the previous holders, all in one transaction.
func (s *Service) writeTakeOver(ctx context.Context, c identity.Caller, e ruleEdit, reason string) error {
	r, previous := e.after, e.before
	raw, err := json.Marshal(r.Definition)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE automation_rules SET name = $2, enabled = false, definition = $3, trigger = $4, owner_id = $5,
			account_id = $6, next_run_at = $7, paused_at = NULL, dry_run_at = NULL, dry_run_hash = NULL, dry_run_by = NULL, updated_at = now(), format = $10,
			description = $11, labels = $12, who_may_change = $13, failure_notice = $14
			WHERE id = $1 AND owner_id = $8 AND account_id = $9`,
			r.ID, r.Name, raw, r.Definition.Trigger.Kind, r.OwnerID, r.AccountID, s.scheduleFrom(r.Definition), previous.OwnerID, previous.AccountID,
			r.Definition.Format(), r.Description, r.Labels, r.WhoMayChange, r.FailureNotice)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errMoved()
		}
		if err := endWhatThePreviousHolderKnows(ctx, tx, r.ID); err != nil {
			return err
		}
		if err := s.recordWith(ctx, tx, c, "rule.taken_over", r, map[string]any{"name": r.Name, "format": r.Definition.Format(),
			"from_owner": previous.OwnerID.String(), "from_account": previous.AccountID.String(), "reason": reason}); err != nil {
			return err
		}
		if err := s.recordLabelsIfChanged(ctx, tx, c, r, e.details); err != nil {
			return err
		}
		return s.tellHolders(ctx, tx, c, previous, "taken_over")
	})
}

// tellHolders tells the owner and the account a rule had, other than whoever changed it or took it
// over, what happened to it.
func (s *Service) tellHolders(ctx context.Context, tx pgx.Tx, c identity.Caller, previous Rule, what string) error {
	for _, person := range slices.Compact([]uuid.UUID{previous.OwnerID, previous.AccountID}) {
		if person == c.UserID {
			continue
		}
		told := previous
		told.OwnerID = person
		if err := s.tellOwner(ctx, tx, told, what, nil); err != nil {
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
		// The rule, then its address, then the ids of its calls (D189): the ids go before the rule does,
		// so the foreign key never removes them in an order of its own.
		if _, err := tx.Exec(ctx, "SELECT 1 FROM automation_rules WHERE id = $1 FOR UPDATE", id); err != nil {
			return err
		}
		if _, _, err := lockHookOf(ctx, tx, id); err != nil {
			return err
		}
		if err := forgetSeenCalls(ctx, tx, id); err != nil {
			return err
		}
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
		if err := lockHeld(ctx, tx, r); err != nil {
			return err
		}
		// An unsigned address replaces a signed one too: a rule has one address (spec 121, D170).
		if _, _, err := lockHookOf(ctx, tx, id); err != nil {
			return err
		}
		if err := forgetSeenCalls(ctx, tx, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO automation_hooks (rule_id, token_hash) VALUES ($1, $2)
			ON CONFLICT (rule_id) DO UPDATE SET token_hash = EXCLUDED.token_hash, id = NULL, secret = NULL,
				old_secret = NULL, old_until = NULL`, id, hashToken(token)); err != nil {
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
	if _, err := s.Pool.Exec(ctx, "DELETE FROM automation_runs WHERE created_at < now() - make_interval(days => $1)", runLogDays); err != nil {
		return err
	}
	// A node of the previous release ends a run without removing the words of a body, so an ended run
	// loses them after a day anyway. A run that has not ended keeps them: it runs on them (spec 121,
	// D174).
	_, err := s.Pool.Exec(ctx, "UPDATE automation_runs SET context = context - 'hook' WHERE context ? 'hook' AND NOT ("+runUnderWay+") AND created_at < now() - interval '1 day'")
	return err
}
