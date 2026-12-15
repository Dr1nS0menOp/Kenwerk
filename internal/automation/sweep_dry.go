// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/jobs"
)

// The dry run of a sweep over its whole scope (spec 121, "Running a sweep"): it goes through the
// scope in the same batches as a sweep, changing nothing, and says how many pages each step would act
// on, with the first 20 named. It looks at no more than 10,000 pages, in one job in the background,
// which counts as one of the two sweeps the instance runs at once.

// JobSweepTest is the job kind of the dry run of a sweep.
const JobSweepTest = "automation.sweep_test"

// outcomeTestTheScope answers a test of one page for a rule that sweeps: such a rule is tried over its
// scope (TestScope).
const outcomeTestTheScope = "test_the_scope"

// ScopeTally says how far the dry run of a sweep went through its scope.
type ScopeTally struct {
	LookedAt int    `json:"looked_at"`
	Stopped  string `json:"stopped,omitempty"`
}

// scopeTest is what the job of a dry run carries: the rule, the hash of the rule as it was asked
// about, and how the person asked, which decides whether the try counts for the guard (D82).
type scopeTest struct {
	RuleID    uuid.UUID  `json:"rule_id"`
	Hash      string     `json:"hash"`
	Via       *audit.Via `json:"via,omitempty"`
	RequestID string     `json:"request_id,omitempty"`
}

// maxScopeTestsAnHour is how many dry runs over a scope one person may ask for in an hour: each goes
// through up to 10,000 pages, and holds one of the two places of sweeps the instance runs at once.
const maxScopeTestsAnHour = 20

// TestScope starts the dry run of a rule that sweeps, and gives the job to follow (GET
// /api/v1/jobs/{id}), whose result is a TestResult. Whoever may manage the rule may try it; as with
// Test, the dry run reads as the caller unless the caller holds the rule (spec 092 D4). Asking again
// while the person's dry run of the rule as it is now waits or goes on gives that one.
func (s *Service) TestScope(ctx context.Context, c identity.Caller, id uuid.UUID) (uuid.UUID, error) {
	rule, err := s.Get(ctx, c, id)
	if err != nil {
		return uuid.Nil, err
	}
	if rule.Definition.sweepStep() < 0 {
		return uuid.Nil, apperr.Conflict("no_scope", "This rule goes through no scope. Try it on a page instead.")
	}
	hash, err := guardHash(rule.Definition, rule.OwnerID, rule.AccountID)
	if err != nil {
		return uuid.Nil, err
	}
	in := scopeTest{RuleID: id, Hash: hash, Via: c.Meta.Via, RequestID: c.Meta.RequestID}
	var job uuid.UUID
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		job, err = s.openScopeTest(ctx, tx, c, in)
		if err != nil || job != uuid.Nil {
			return err
		}
		job, err = s.Jobs.Enqueue(ctx, tx, JobSweepTest, in, c.UserID)
		return err
	})
	return job, err
}

// openScopeTest gives the person's dry run of the rule as it is now that waits or goes on, so asking
// again follows it rather than queuing another, and refuses a person who asked for too many in the
// last hour. uuid.Nil means a new one may be queued. The lock of the rule's row keeps two asks at
// once from both queuing one.
func (s *Service) openScopeTest(ctx context.Context, tx pgx.Tx, c identity.Caller, in scopeTest) (uuid.UUID, error) {
	if _, err := tx.Exec(ctx, "SELECT 1 FROM automation_rules WHERE id = $1 FOR UPDATE", in.RuleID); err != nil {
		return uuid.Nil, err
	}
	var open uuid.UUID
	err := tx.QueryRow(ctx, `SELECT id FROM jobs WHERE kind = $1 AND created_by = $2 AND status IN ('queued', 'running')
		AND payload->>'rule_id' = $3 AND payload->>'hash' = $4 LIMIT 1`, JobSweepTest, c.UserID, in.RuleID.String(), in.Hash).Scan(&open)
	if !errors.Is(err, pgx.ErrNoRows) {
		return open, err
	}
	var asked int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM jobs WHERE kind = $1 AND created_by = $2 AND created_at > now() - interval '1 hour'`,
		JobSweepTest, c.UserID).Scan(&asked); err != nil {
		return uuid.Nil, err
	}
	if asked >= maxScopeTestsAnHour {
		return uuid.Nil, apperr.TooMany("too_many_scope_tests", "You asked for 20 tries over a scope in the last hour. Try again later.")
	}
	return uuid.Nil, nil
}

// sweepTestJob does the dry run of a sweep as the person who asked for it. The result names pages
// by id only: the console lists results, and a page is named only for whoever reads it.
func (s *Service) sweepTestJob(ctx context.Context, j jobs.Job) (any, error) {
	var in scopeTest
	if err := json.Unmarshal(j.Payload, &in); err != nil {
		return nil, fmt.Errorf("automation: read job: %v", err)
	}
	c := identity.Caller{UserID: j.CreatedBy, Meta: identity.RequestMeta{RequestID: in.RequestID, Via: in.Via}}
	return s.testScope(ctx, c, in)
}

// testScope does the dry run over the scope of a rule as the person who asked for it, and counts it
// for the guard of dangerous steps when that person holds the rule.
func (s *Service) testScope(ctx context.Context, c identity.Caller, in scopeTest) (TestResult, error) {
	out := TestResult{Steps: []Step{}, Warnings: []string{}, Touches: []Touch{}}
	rule, outcome, err := s.ruleToTest(ctx, c, in)
	if err != nil || outcome != "" {
		out.Outcome = outcome
		return out, err
	}
	held, err := s.holds(ctx, c, rule)
	if err != nil {
		return out, err
	}
	r := dryRunOf(rule, c, held)
	if rule.Definition.Conditions.usesActor() || rule.Definition.Actions[rule.Definition.sweepStep()].When.usesActor() {
		out.Warnings = append(out.Warnings, "actor_is_tester")
	}
	st, counts, err := s.drySweep(ctx, r)
	var unjudged scopeUnjudged
	if errors.As(err, &unjudged) {
		out.Outcome = unjudged.reason
		return out, nil
	}
	if err != nil {
		return out, err
	}
	tallyScope(&out, r, st, counts)
	if held {
		out.Counted, err = s.recordDryRun(ctx, c, rule, out.Touches)
	}
	return out, err
}

// ruleToTest reads the rule of a dry run over the scope as the person who asked for it. An outcome
// that is not empty says why there is nothing to try: the rule changed since it was asked for, so
// what it would do is no longer the question, or it has problems.
func (s *Service) ruleToTest(ctx context.Context, c identity.Caller, in scopeTest) (Rule, string, error) {
	rule, err := s.Get(ctx, c, in.RuleID)
	if err != nil {
		return rule, "", err
	}
	hash, err := guardHash(rule.Definition, rule.OwnerID, rule.AccountID)
	switch {
	case err != nil:
		return rule, "", err
	case hash != in.Hash:
		return rule, stopRuleChanged, nil
	case len(rule.Problems) > 0:
		return rule, "rule_has_problems", nil
	}
	return rule, "", nil
}

// dryRunOf is the run of a dry run over the scope. It reads as the rule's account when the person
// who asked holds the rule, and as that person otherwise (spec 092 D4).
func dryRunOf(rule Rule, c identity.Caller, held bool) *run {
	r := &run{rule: rule, dry: true, context: runContext{SpaceID: rule.SpaceID, ActorID: &c.UserID, Trigger: rule.Definition.Trigger.Kind}}
	r.caller = r.callerFor()
	if !held {
		r.caller.UserID = c.UserID
	}
	return r
}

// tallyScope puts what a dry run over the scope found into its result: the lines, the pages looked
// at, and how many pages each step of the sweep would act on.
func tallyScope(out *TestResult, r *run, st *sweepState, counts map[string]int) {
	rule := r.rule
	out.Outcome, out.Steps, out.Hash = "would_run", r.steps, rule.DefinitionHash
	out.Scope = &ScopeTally{LookedAt: st.Looked, Stopped: st.Stopped}
	out.Touches = touchesOf(rule.Definition, rule.SpaceID, r.steps)
	for k := range out.Touches {
		if n, swept := counts[out.Touches[k].Where]; swept {
			out.Touches[k].Pages, out.Touches[k].Runs = n, n
		}
	}
	if writesIntoPages(rule.Definition) {
		out.Warnings = append(out.Warnings, "writes_into_page")
	}
	if st.Stopped != "" {
		// The try still counts for the guard, as a run that stops at the same limit would; whoever
		// confirms is told the pages after it were not tried.
		out.Warnings = append(out.Warnings, "scope_cut_off")
	}
}

// drySweep goes through the steps of a rule that sweeps without changing anything: those before the
// sweep, every batch of the scope, and those after it. It keeps the first 20 lines of each step of
// the sweep and counts, for each, the pages it would act on.
func (s *Service) drySweep(ctx context.Context, r *run) (*sweepState, map[string]int, error) {
	index := r.rule.Definition.sweepStep()
	if err := s.runStepsBetween(ctx, r, 0, index); err != nil {
		return nil, nil, err
	}
	st := &sweepState{Step: index, Lines: []Step{}}
	counts := map[string]int{}
	named := map[string]int{}
	keep := func(line Step) error {
		place := whereOfKey(line.Key)
		if line.State == stepWould && line.Note == "would_"+line.Action {
			counts[place]++
		}
		if named[place] < sweepFirstNamed {
			named[place]++
			r.steps = append(r.steps, line)
		}
		return nil
	}
	for {
		ended, err := s.sweepBatch(ctx, r, st, keep)
		if err != nil {
			return nil, nil, err
		}
		if ended {
			break
		}
	}
	if st.Stopped == stopFailures {
		return st, counts, nil
	}
	err := s.runStepsBetween(ctx, r, index+1, len(r.rule.Definition.Actions))
	return st, counts, err
}

// writesIntoPages says whether a rule writes into a page others read (GAP-016).
func writesIntoPages(d Definition) bool {
	writes := false
	d.walkSteps(func(at stepAt) {
		writes = writes || at.action.Type == ActComment || at.action.Type == ActTask || at.action.Type == ActTemplate
	})
	return writes
}
