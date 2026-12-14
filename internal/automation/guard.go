// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// dryRunLifetime is how long a holder's dry run counts for the guard of PLT-178.
const dryRunLifetime = 24 * time.Hour

// Touch says what a dry run found one dangerous step would do: how many pages it would act
// on, and how many times it would run at all (a call to a webhook has no page).
type Touch struct {
	Step  int    `json:"step"`
	Where string `json:"where"`
	Type  string `json:"type"`
	Pages int    `json:"pages"`
	Runs  int    `json:"runs"`
}

// enabling is a request to leave a rule on: the rule as it would be saved, and as it was.
type enabling struct {
	caller  identity.Caller
	rule    Rule
	was     *Rule // nil for a rule that is being made
	confirm string
	// asking says that the request is only asked whether it must wait for a person's approval
	// (NeedsApproval), so who it comes from is left to the save that an approved request reaches.
	asking bool
}

// switchOn is what the guard found about an enabling: the dangerous steps it newly puts to
// work, and the hash of what they are. No steps and no review means the guard has nothing to say.
type switchOn struct {
	hash  string
	steps []DangerousStep
	// review says that someone else changed the rule since its holder last switched it on, so the
	// holder confirms all its steps, dangerous or not (spec 121, D125).
	review bool
}

// asks says whether the guard has something to ask before the rule goes on.
func (so switchOn) asks() bool { return len(so.steps) > 0 || so.review }

// hasFreshDryRun says whether the last dry run was of exactly these steps, made by the person
// who holds the rule, and is less than a day old. A time in the future is not fresh.
func (r Rule) hasFreshDryRun(hash string, now time.Time) bool {
	if r.dryRunAt == nil || r.dryRunHash != hash || r.dryRunBy != r.OwnerID {
		return false
	}
	age := now.Sub(*r.dryRunAt)
	return age >= 0 && age < dryRunLifetime
}

// withGuard fills in what a screen or a client needs to meet the guard: the dangerous steps,
// the hash a confirmation must name, and whether the dry run still counts.
func (s *Service) withGuard(r Rule) (Rule, error) {
	hash, err := guardHash(r.Definition, r.OwnerID, r.AccountID)
	if err != nil {
		return r, err
	}
	r.Gives = r.Definition.Trigger.gives()
	r.Dangerous = r.Definition.dangerousSteps(r.SpaceID)
	r.DefinitionHash = hash
	r.DryRunFresh = r.hasFreshDryRun(hash, s.now())
	if r.dryRunHash == hash {
		r.DryRunAt = r.dryRunAt
	}
	return r, nil
}

// switchOn finds the dangerous steps a request puts to work. A rule that is already on and not
// paused, with the same steps and holder, keeps running and is not asked again: rules switched on before
// the guard existed are not stopped by it (spec 121, D12), and renaming one asks nothing.
func (e enabling) switchOn() (switchOn, error) {
	steps := e.rule.Definition.dangerousSteps(e.rule.SpaceID)
	review := e.was != nil && e.was.ChangedByOtherAt != nil
	if len(steps) == 0 && !review {
		return switchOn{}, nil
	}
	hash, err := guardHash(e.rule.Definition, e.rule.OwnerID, e.rule.AccountID)
	if err != nil {
		return switchOn{}, err
	}
	if !review {
		same, err := e.keepsRunning(hash)
		if err != nil || same {
			return switchOn{}, err
		}
	}
	return switchOn{hash: hash, steps: steps, review: review}, nil
}

// keepsRunning says whether the rule was on, not paused, with exactly the steps and holder the
// hash names. A rule that was paused is switched on again by saving it, so it is asked like one
// that was off.
func (e enabling) keepsRunning(hash string) (bool, error) {
	if e.was == nil || !e.was.Enabled || e.was.PausedAt != nil {
		return false, nil
	}
	before, err := guardHash(e.was.Definition, e.was.OwnerID, e.was.AccountID)
	if err != nil {
		return false, err
	}
	return before == hash, nil
}

// fieldsOf names each step of a refusal, so a client can say which; the problem says why it is named.
func fieldsOf(steps []DangerousStep, problem, message string) []apperr.FieldProblem {
	out := make([]apperr.FieldProblem, 0, len(steps))
	for _, st := range steps {
		out = append(out, apperr.FieldProblem{Field: st.Where, Problem: problem, Params: map[string]string{"type": st.Type}, Message: message})
	}
	return out
}

func errNeedsDryRun(steps []DangerousStep) error {
	return &apperr.Error{Kind: apperr.KindConflict, Code: "rule_needs_dry_run", Fields: fieldsOf(steps, "dangerous", "This step is dangerous."),
		Message: "This rule has dangerous steps. Its holder must test it first, in Kenwerk, within the last 24 hours. A test by an assistant or a script does not count."}
}

func errNeedsConfirmation(steps []DangerousStep) error {
	return &apperr.Error{Kind: apperr.KindConflict, Code: "rule_needs_confirmation", Fields: fieldsOf(steps, "dangerous", "This step is dangerous."),
		Message: "Confirm the dangerous steps with confirm_dangerous set to the definition_hash of the rule."}
}

// errNeedsReview answers a switch-on of a rule that someone else changed, which its holder has to
// look at first. It names every step of the rule, because the holder confirms all of them.
func errNeedsReview(d Definition, message string) error {
	return &apperr.Error{Kind: apperr.KindConflict, Code: "rule_needs_review",
		Fields:  fieldsOf(d.allSteps(), "changed", "Someone else changed this rule."),
		Message: message}
}

const (
	askToConfirmChangedSteps = "Someone else changed this rule, so it stays off until its holder has looked at its steps. Confirm them with confirm_dangerous set to the definition_hash of the rule."
	askForAPersonToConfirm   = "Someone else changed this rule. Only a person in Kenwerk, or a person who approves the request there, switches it on after looking at its steps."
)

// seenByAPerson says whether a person stands behind a request: it is their own, or it was made by
// an assistant or an app and a person approved it in Kenwerk. The holder's confirmation of a rule
// that someone else changed counts only from a person (spec 121, D125).
func seenByAPerson(via *audit.Via) bool {
	if triedByAPerson(via) {
		return true
	}
	return via.PendingActionID != "" && (via.ApprovedBy != "" || via.ApprovedInSession != "")
}

// requireDryRun is the guard of PLT-178 for a request that switches steps on that the holder has to
// look at: only the holder, for dangerous steps only after their own fresh dry run of these very
// steps, and only with a confirmation that names them. A rule that someone else changed asks for the
// confirmation of all its steps, from a person. Each refusal leaves the rule as it was.
func (s *Service) requireDryRun(ctx context.Context, e enabling, so switchOn) error {
	if err := s.requireHolder(ctx, e.caller, e.rule); err != nil {
		return err
	}
	if len(so.steps) > 0 && !e.rule.hasFreshDryRun(so.hash, s.now()) {
		return errNeedsDryRun(so.steps)
	}
	if e.confirm != so.hash && so.review {
		return errNeedsReview(e.rule.Definition, askToConfirmChangedSteps)
	}
	if e.confirm != so.hash {
		return errNeedsConfirmation(so.steps)
	}
	if so.review && !e.asking && !seenByAPerson(e.caller.Meta.Via) {
		return errNeedsReview(e.rule.Definition, askForAPersonToConfirm)
	}
	return nil
}

// NeedsApproval says whether this request would switch on a rule with a dangerous step, or one that
// someone else changed, so that a request of an assistant must wait for a person to approve it
// (PLT-184, ADR-053, spec 121 D125). It
// runs the guard the save runs, so a request the save would refuse is refused here and
// never becomes a pending action. Someone who does not hold the rule is not asked: the save
// refuses them.
func (s *Service) NeedsApproval(ctx context.Context, c identity.Caller, id uuid.UUID, in Input) (bool, error) {
	r, err := s.Get(ctx, c, id)
	if err != nil {
		return false, err
	}
	// The same steps as Update, so only a request the save would carry out can wait.
	name, err := cleanName(in.Name)
	if err != nil {
		return false, err
	}
	if err := s.checkSpaces(ctx, r.SpaceID, &in.Definition); err != nil {
		return false, err
	}
	held, err := s.holds(ctx, c, r)
	if err != nil || !held || !in.Enabled {
		return false, err
	}
	if err := requireTrigger(in.Definition); err != nil {
		return false, err
	}
	was := r
	account, err := s.accountFor(ctx, c, r, in)
	if err != nil {
		return false, err
	}
	r.Name, r.Definition, r.AccountID, r.Enabled = name, in.Definition, account, true
	// change checks the details before the guard, so a request with bad ones never waits.
	if _, err := r.applyDetails(in); err != nil {
		return false, err
	}
	so, err := s.mayEnable(ctx, enabling{caller: c, rule: r, was: &was, confirm: in.ConfirmDangerous, asking: true})
	return so.asks(), err
}

// triedByAPerson says whether a request came from a person's own session or token. A try by an
// assistant, an app connected through a grant, or a request replayed after an approval is not
// the holder looking at what the steps would do, so it never counts (spec 121, D82).
func triedByAPerson(via *audit.Via) bool {
	if via == nil {
		return true
	}
	return !via.Assistant && via.Kind != audit.ViaGrant && via.PendingActionID == "" && via.ApprovedBy == ""
}

// recordDryRun keeps that a person who holds the rule tested exactly these steps, with the
// audit event, in one transaction. It does nothing for a rule without dangerous steps, for an
// assistant, a script or a service account, and when the row no longer has its holder, so a
// take-over in between keeps nothing of the old holder's test. The check sits here so that no
// caller can skip it.
func (s *Service) recordDryRun(ctx context.Context, c identity.Caller, rule Rule, touches []Touch) (bool, error) {
	if len(rule.Definition.dangerousSteps(rule.SpaceID)) == 0 || !triedByAPerson(c.Meta.Via) {
		return false, nil
	}
	if service, err := s.isServiceAccount(ctx, c.UserID); err != nil || service {
		return false, err
	}
	hash, err := guardHash(rule.Definition, rule.OwnerID, rule.AccountID)
	if err != nil {
		return false, err
	}
	pages := 0
	for _, t := range touches {
		pages += t.Pages
	}
	counted := false
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE automation_rules SET dry_run_at = $2, dry_run_hash = $3, dry_run_by = $6
			WHERE id = $1 AND owner_id = $4 AND account_id = $5`, rule.ID, s.now(), hash, rule.OwnerID, rule.AccountID, c.UserID)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		counted = true
		return s.recordWith(ctx, tx, c, "rule.dry_run", rule, map[string]any{"name": rule.Name, "hash": hash,
			"dangerous_steps": len(touches), "pages": pages})
	})
	return counted && err == nil, err
}

// whereOfKey is the place of the step that a step key belongs to: "3" and "3:<page>" are step 3,
// and "3.1:<page>" is step 1 of the arm of step 3 (stepKey, armKey). A key that is none gives
// nothing, which no step has.
func whereOfKey(key string) string {
	place, _, _ := strings.Cut(key, ":")
	outer, inner, inArm := strings.Cut(place, ".")
	i, err := strconv.Atoi(outer)
	if err != nil {
		return ""
	}
	if !inArm {
		return whereStep(i)
	}
	j, err := strconv.Atoi(inner)
	if err != nil {
		return ""
	}
	return whereInArm(i, "step/"+strconv.Itoa(j))
}

// touchesOf counts, for each dangerous step, what the dry run found it would do. A step that
// the account may not do, or that its template refuses, would do nothing, and is not counted.
func touchesOf(d Definition, space *uuid.UUID, steps []Step) []Touch {
	out := []Touch{}
	for _, dangerous := range d.dangerousSteps(space) {
		t := Touch{Step: dangerous.Step, Where: dangerous.Where, Type: dangerous.Type}
		for _, st := range steps {
			if st.State != stepWould || st.Note != "would_"+dangerous.Type || whereOfKey(st.Key) != dangerous.Where {
				continue
			}
			t.Runs++
			if st.PageID != nil {
				t.Pages++
			}
		}
		out = append(out, t)
	}
	return out
}
