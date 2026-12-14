// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/labels"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// RuleSorts are the columns the list of rules sorts by (PLT-111). The first is the default.
var RuleSorts = []string{"name", "labels", "trigger", "owner", "place", "changed", "last_run", "on"}

// KnownTrigger says whether kind is a kind of trigger, so a filter for one that does not exist is
// refused rather than answered with an empty list.
func KnownTrigger(kind string) bool {
	return kind == TriggerSchedule || kind == TriggerManual || kind == TriggerIncoming || slices.Contains(eventTriggers, kind)
}

// KnownAction says whether kind is a type of step, a For each step included.
func KnownAction(kind string) bool {
	_, judged := actionKinds[kind]
	return judged || kind == ActForEach
}

// The values of RuleFilter.Place that name no space (PLT-115).
const (
	// PlaceOwn keeps the rules of the space whose list it is.
	PlaceOwn = "space"
	// PlaceInstance keeps the rules of the whole instance.
	PlaceInstance = "instance"
)

// RuleFilter narrows and orders the list of rules of the Automation screen (PLT-111, PLT-115).
// Every field is optional.
type RuleFilter struct {
	// Name is part of a rule's name, case aside.
	Name    string
	Owner   *uuid.UUID
	Action  string
	Trigger string
	Label   string
	// Place is PlaceOwn or PlaceInstance in the list of a space, and PlaceInstance or the id of
	// a space in the list of the administration, which then keeps the rules that act there.
	Place string
	// Sort is one of RuleSorts, empty for the first.
	Sort    string
	Reverse bool
}

// rulePlace is a Place once it is understood.
type rulePlace struct {
	instanceOnly bool
	ownOnly      bool
	space        *uuid.UUID
}

func (f RuleFilter) place(inSpace bool) (rulePlace, error) {
	switch f.Place {
	case "":
		return rulePlace{}, nil
	case PlaceInstance:
		return rulePlace{instanceOnly: true}, nil
	case PlaceOwn:
		if inSpace {
			return rulePlace{ownOnly: true}, nil
		}
	default:
		if id, err := uuid.Parse(f.Place); err == nil && !inSpace {
			return rulePlace{space: &id}, nil
		}
	}
	if inSpace {
		return rulePlace{}, apperr.Invalid("Where a rule acts is this space or the instance.")
	}
	return rulePlace{}, apperr.Invalid("Where a rule acts is the instance or a space.")
}

// RuleList is the list the Automation screen shows. Truncated says that more rules matched than
// the list holds, so the person narrows the filters to see the rest (PLT-110).
type RuleList struct {
	Rules     []Rule `json:"rules"`
	Truncated bool   `json:"truncated"`
}

// ruleQuery builds the conditions of the list. A condition names its arguments {1}, {2} and so on,
// which stand for the values given with it.
type ruleQuery struct {
	conditions []string
	args       []any
}

func (q *ruleQuery) add(condition string, values ...any) {
	base := len(q.args)
	for i := range values {
		condition = strings.ReplaceAll(condition, "{"+strconv.Itoa(i+1)+"}", "$"+strconv.Itoa(base+i+1))
	}
	q.args = append(q.args, values...)
	q.conditions = append(q.conditions, condition)
}

// addOwner keeps the rules of one owner. In the list of a space a rule of the instance names its
// owner only to a reader who may see that person (cutDown), so the filter keeps it only then too:
// otherwise the list would tell who owns a row that hides it. A manager of the space reads the
// owner of the rules of the space itself, and the administration reads every owner.
func (q *ruleQuery) addOwner(owner, reader uuid.UUID, inSpace bool) {
	if !inSpace {
		q.add(`r.owner_id = {1}`, owner)
		return
	}
	q.add(`r.owner_id = {1} AND (r.space_id IS NOT NULL OR EXISTS (SELECT 1 FROM perm_visible_people({2}) v WHERE v.user_id = {1}))`,
		owner, reader)
}

// addLabel keeps the rules with one label. A label is stored as cleaned, so a person typing it in
// capitals or with spaces still finds it; one that is not a label finds nothing, rather than an
// error in a filter.
func (q *ruleQuery) addLabel(typed string) {
	label, err := labels.Clean(typed)
	if err != nil {
		q.add(`false`)
		return
	}
	q.add(`{1}::text = ANY (r.labels)`, label)
}

// reachesSQL is Definition.reaches for the space in {1}: a rule of the instance acts there when it
// names no spaces or names that one. The two must agree.
const reachesSQL = `(jsonb_array_length(COALESCE(r.definition->'spaces', '[]'::jsonb)) = 0 OR r.definition->'spaces' ? {1}::text)`

// where makes the conditions of the list of a space, or of the administration when spaceID is nil:
// what the person manages there, and then what the filter asks. The filter is applied here, in the
// database, so that the cap on the list holds back rules the person asked for, never others.
func (f RuleFilter) where(ctx context.Context, c identity.Caller, spaceID *uuid.UUID, place rulePlace) *ruleQuery {
	q := &ruleQuery{}
	if spaceID != nil {
		q.add(`(r.space_id = {1} OR (r.space_id IS NULL AND `+reachesSQL+`))`, *spaceID)
	} else {
		// A rule of the instance lies in no space, so a credential limited to some spaces ({3}) lists none.
		q.add(`((r.space_id IS NULL AND {3}::uuid[] IS NULL) OR r.space_id IN (SELECT ps.space_id FROM perm_spaces({1}, {2}, {3}) ps))`,
			c.UserID, permissions.SpaceAutomation, permissions.CredentialSpaces(ctx))
	}
	if f.Name != "" {
		q.add(`strpos(lower(r.name), lower({1})) > 0`, f.Name)
	}
	if f.Owner != nil {
		q.addOwner(*f.Owner, c.UserID, spaceID != nil)
	}
	if f.Trigger != "" {
		q.add(`r.trigger = {1}`, f.Trigger)
	}
	if f.Label != "" {
		q.addLabel(f.Label)
	}
	if f.Action != "" {
		q.add(`r.definition->'actions' @> jsonb_build_array(jsonb_build_object('type', {1}::text))`, f.Action)
	}
	switch {
	case place.instanceOnly:
		q.add(`r.space_id IS NULL`)
	case place.ownOnly:
		q.add(`r.space_id IS NOT NULL`)
	case place.space != nil:
		q.add(`(r.space_id = {1} OR (r.space_id IS NULL AND `+reachesSQL+`))`, *place.space)
	}
	return q
}

// List gives the rules the Automation screen shows (PLT-110 to PLT-116). In a space those are
// its own rules, which the person manages, and the rules of the instance that act there, which
// they only read: such a row is cut down to what the list shows. In the administration they are
// the rules of the instance and those of the spaces the person manages.
func (s *Service) List(ctx context.Context, c identity.Caller, spaceID *uuid.UUID, f RuleFilter) (RuleList, error) {
	if err := s.mayManageNarrowed(ctx, c, spaceID); err != nil {
		return RuleList{}, err
	}
	place, err := f.place(spaceID != nil)
	if err != nil {
		return RuleList{}, err
	}
	found, err := s.listed(ctx, f.where(ctx, c, spaceID, place))
	if err != nil {
		return RuleList{}, err
	}
	out := RuleList{Truncated: len(found) > maxRulesListed}
	found = found[:min(len(found), maxRulesListed)]
	if out.Rules, err = s.forTheList(ctx, c, found, spaceID != nil); err != nil {
		return RuleList{}, err
	}
	sortRules(out.Rules, f.Sort, f.Reverse)
	return out, nil
}

// forTheList adds to the rules found what each row shows. In a space the rules of the instance
// are cut down to what a reader of the space may know, and the rest are the rules it manages.
func (s *Service) forTheList(ctx context.Context, c identity.Caller, found []Rule, inSpace bool) ([]Rule, error) {
	managed, instance := []Rule{}, []Rule{}
	for _, r := range found {
		if inSpace && r.SpaceID == nil {
			instance = append(instance, r)
		} else {
			managed = append(managed, r)
		}
	}
	if err := s.forViewers(ctx, c, managed); err != nil {
		return nil, err
	}
	cut, err := s.cutDown(ctx, c, instance)
	return append(managed, cut...), err
}

// listColumns are the columns of a rule and the space it acts in, for the list.
const listColumns = ruleFields + `, COALESCE(sp.key, ''), COALESCE(sp.name, ''), COALESCE(sp.icon, ''), COALESCE(sp.icon_object <> '', false)
	FROM automation_rules r LEFT JOIN users o ON o.id = r.owner_id LEFT JOIN spaces sp ON sp.id = r.space_id `

// listed reads the rules that match, by name, one more than the list may hold so that a cut shows.
func (s *Service) listed(ctx context.Context, q *ruleQuery) ([]Rule, error) {
	rows, err := s.Pool.Query(ctx, "SELECT "+listColumns+" WHERE "+strings.Join(q.conditions, " AND ")+
		" ORDER BY r.name LIMIT "+strconv.Itoa(maxRulesListed+1), q.args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Rule, error) {
		var place RulePlace
		r, err := scanRuleWith(row, &place.Key, &place.Name, &place.Icon, &place.HasIcon)
		if err == nil && r.SpaceID != nil {
			r.Space = &place
		}
		return r, err
	})
}

// cutDown makes read-only rows of rules of the instance that a space's list shows. The owner stays
// only for a reader who may see that person, as everywhere else (perm_visible_people).
func (s *Service) cutDown(ctx context.Context, c identity.Caller, rules []Rule) ([]Rule, error) {
	if len(rules) == 0 {
		return rules, nil
	}
	owners := make([]uuid.UUID, 0, len(rules))
	for _, r := range rules {
		owners = append(owners, r.OwnerID)
	}
	rows, err := s.Pool.Query(ctx, `SELECT user_id FROM perm_visible_people($1) WHERE user_id = ANY ($2)`, c.UserID, owners)
	if err != nil {
		return nil, err
	}
	visible, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return nil, err
	}
	for i, r := range rules {
		rules[i] = r.readOnly(slices.Contains(visible, r.OwnerID))
	}
	return rules, nil
}

// readOnly cuts a rule of the instance down to what a space's list shows of it: no address,
// text, account or problem, because whoever reads the list does not manage that rule and may
// not open it (PLT-116). Its owner is named only when the reader may see that person.
func (r Rule) readOnly(ownerVisible bool) Rule {
	actions := make([]Action, 0, len(r.Definition.Actions))
	for _, a := range r.Definition.Actions {
		actions = append(actions, Action{Type: a.Type})
	}
	cut := Rule{
		ID: r.ID, Name: r.Name, Enabled: r.Enabled, OwnerID: r.OwnerID, OwnerName: r.OwnerName,
		PausedAt: r.PausedAt, LastRunAt: r.LastRunAt, LastState: r.LastState, UpdatedAt: r.UpdatedAt,
		Labels: r.Labels, Description: r.Description, Problems: []Problem{}, ReadOnly: true,
		// A row the reader may not manage is never switched on from the list, so it carries no
		// dangerous step, hash or test: nothing there to confirm.
		Dangerous:  []DangerousStep{},
		Definition: Definition{Trigger: r.Definition.Trigger, Actions: actions},
	}
	if !ownerVisible {
		cut.OwnerID, cut.OwnerName = uuid.Nil, ""
	}
	return cut
}

// sortRules orders a list by one of RuleSorts. Rules that tie come by name from A, whichever way
// the column runs, so a list never shuffles.
func sortRules(list []Rule, column string, reverse bool) {
	slices.SortStableFunc(list, func(a, b Rule) int {
		c := compareBy(column, a, b)
		if reverse {
			c = -c
		}
		if c == 0 {
			return compareText(a.Name, b.Name)
		}
		return c
	})
}

func compareText(a, b string) int {
	return strings.Compare(strings.ToLower(a), strings.ToLower(b))
}

func compareTime(a, b *time.Time) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return -1
	case b == nil:
		return 1
	}
	return a.Compare(*b)
}

func placeName(r Rule) string {
	if r.Space == nil {
		return ""
	}
	return r.Space.Name
}

func compareBy(column string, a, b Rule) int {
	switch column {
	case "labels":
		return compareText(strings.Join(a.Labels, " "), strings.Join(b.Labels, " "))
	case "trigger":
		return strings.Compare(a.Definition.Trigger.Kind, b.Definition.Trigger.Kind)
	case "owner":
		return compareText(a.OwnerName, b.OwnerName)
	case "place":
		return compareText(placeName(a), placeName(b))
	case "changed":
		return a.UpdatedAt.Compare(b.UpdatedAt)
	case "last_run":
		return compareTime(a.LastRunAt, b.LastRunAt)
	case "on":
		return boolToInt(a.Enabled) - boolToInt(b.Enabled)
	}
	return compareText(a.Name, b.Name)
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}
