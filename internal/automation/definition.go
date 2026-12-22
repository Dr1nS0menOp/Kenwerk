// SPDX-License-Identifier: Apache-2.0

// Package automation runs rules: a trigger, conditions and actions (spec 015, part 2).
// A rule acts as its account through the same module methods as a person, so it can
// never do more than that account may do. Rule code changes no content table itself.
package automation

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

// The triggers that do not come from an event.
const (
	TriggerSchedule = "schedule"
	TriggerManual   = "manual"
	TriggerIncoming = "incoming"
)

// eventTriggers are the triggers that follow from events (PLT-025).
var eventTriggers = []string{
	"page.published", "page.edited", "page.moved", "page.copied", "page.archived", "page.deleted", "page.commented",
	"page.labelled", "page.status_changed", "page.owner_changed", "blog.published", "blog.commented", "blog.labelled",
	"attachment.added", "attachment.removed", "task.created", "task.ticked", "person.mentioned",
	"group.member_added", "group.member_removed", "space.created", "space.archived",
	// Wave AU11 (PLT-059, PLT-060). The files are told apart by the kind of page they are on, and a
	// task by what happened to it. Each is a kind of its own, never a field on an old kind, so a node
	// of the previous release reads it as unknown and runs nothing (see format.go). The two
	// triggers for files above keep working for the rules that have them, and are not offered any more.
	"database.created", "folder.created", "task.reopened", "task.changed",
	"attachment.added_page", "attachment.added_post", "attachment.removed_page", "attachment.removed_post",
	// Wave AT2 (spec 127). A node of the previous release reads them as unknown (format.go).
	TriggerReviewDue, TriggerScanRejected,
}

// The triggers of wave AT2 that code outside the lists asks about.
const (
	TriggerReviewDue    = "page.review_due"
	TriggerScanRejected = "attachment.scan_rejected"
	// triggerTrashed is the only trigger whose page may be in the trash when its rule runs.
	triggerTrashed = "page.deleted"
)

// instanceOnlyTriggers have no space, so a rule of a space never hears them.
var instanceOnlyTriggers = []string{"group.member_added", "group.member_removed", "space.created"}

// The ways a schedule repeats (D14). Times are in UTC, and the form says so.
const (
	EveryHour  = "hourly"
	EveryDay   = "daily"
	EveryWeek  = "weekly"
	EveryMonth = "monthly"
)

// Trigger says when a rule runs.
type Trigger struct {
	Kind  string `json:"kind"`
	Every string `json:"every,omitempty"`
	At    string `json:"at,omitempty"`
	// Fields name the parts of the body of an incoming call that later steps may write, as
	// {hook.<name>} (spec 121, PLT-181). Only the trigger incoming takes them.
	Fields []BodyField `json:"fields,omitempty"`
}

// The kinds of condition. All, any and not group others.
const (
	CondAll     = "all"
	CondAny     = "any"
	CondNot     = "not"
	CondSpace   = "in_space"
	CondBelow   = "below_page"
	CondLabel   = "has_label"
	CondStatus  = "has_status"
	CondTitle   = "title_contains"
	CondText    = "text_contains"
	CondAuthor  = "created_by"
	CondOlder   = "older_than"
	CondInGroup = "member_of"
	// The kinds of wave AU6 (spec 121): compare two values, a page with criteria, a person, and a
	// query in the search language. Each is a kind of its own, never a new field on an old kind, so
	// the previous release reads it as unknown and runs nothing (see format.go).
	CondCompare = "compare"
	CondPage    = "page"
	CondPerson  = "person"
	CondQuery   = "query"
	// CondGroupIs holds for one group: the group whose membership changed (spec 127, wave AT2).
	CondGroupIs  = "group_is"
	maxCondDepth = 5
	maxCondCount = 50
)

// Condition is one test, or a group of them. Value, Days and Items are those of the first kinds;
// the fields after them are read by the kinds of wave AU6 alone, each by the kind named.
type Condition struct {
	Kind  string      `json:"kind"`
	Value string      `json:"value,omitempty"`
	Days  int         `json:"days,omitempty"`
	Items []Condition `json:"items,omitempty"`
	// First, Compare and Second belong to compare: a required value, one of the comparisons
	// (empty means equals) and an optional second value. A query keeps its text in Value.
	First   string `json:"first,omitempty"`
	Compare string `json:"compare,omitempty"`
	Second  string `json:"second,omitempty"`
	// MatchCase makes the text comparisons of compare and page tell capitals from small letters.
	MatchCase bool `json:"match_case,omitempty"`
	// Criteria belong to page: rows that must all match.
	Criteria []PageCriterion `json:"criteria,omitempty"`
	// Who, People and Groups belong to person: which person is tested, and against whom.
	Who    string      `json:"who,omitempty"`
	People []uuid.UUID `json:"people,omitempty"`
	Groups []uuid.UUID `json:"groups,omitempty"`
	// Language belongs to query: the language the text was written in. A stored query keeps it,
	// so the search syntax goes on meaning the same when another language joins (PLT-175).
	Language string `json:"language,omitempty"`
}

// The kinds of action.
const (
	ActFind      = "find_pages"
	ActTemplate  = "new_from_template"
	ActCopy      = "copy"
	ActMove      = "move"
	ActArchive   = "archive"
	ActDelete    = "delete"
	ActRestrict  = "restrict"
	ActAddLabel  = "add_label"
	ActDropLabel = "remove_label"
	ActStatus    = "set_status"
	ActOwner     = "set_owner"
	ActComment   = "add_comment"
	ActWatch     = "add_watcher"
	ActUnwatch   = "remove_watcher"
	ActNotify    = "notify"
	ActMail      = "email"
	ActTask      = "assign_task"
	ActWebhook   = "webhook"
	ActChat      = "chat"

	// The page steps of spec 121 (PLT-176). Each goes through the method a person uses.
	ActRename         = "rename"
	ActUnarchive      = "unarchive"
	ActSetReview      = "set_review"
	ActAskApproval    = "ask_approval"
	ActCommentsClosed = "comments_closed"
)

// What a step of set_review and comments_closed does, in its Mode.
const (
	ModeSet   = "set"
	ModeClear = "clear"
	ModeClose = "close"
	ModeOpen  = "open"
	// ModeTriggerSpace makes a new page in the space that was just made (spec 127, wave AT2).
	ModeTriggerSpace = "trigger_space"

	// maxReviewDays is as far ahead as a rule sets the next review: ten years.
	maxReviewDays = 3650
)

// Who a message or watcher can be.
const (
	ToOwner  = "owner"
	ToAuthor = "author"
	ToUser   = "user"
	ToGroup  = "group"
	// ToPerson is the person the trigger names, such as the new member of a group. Only a
	// message goes to them (spec 127, wave AT2).
	ToPerson = "person"
)

// Action is one step. Which fields count depends on the type, and validate says so.
type Action struct {
	Type       string     `json:"type"`
	Text       string     `json:"text,omitempty"`
	Label      string     `json:"label,omitempty"`
	Color      string     `json:"color,omitempty"`
	To         string     `json:"to,omitempty"`
	TargetID   *uuid.UUID `json:"target_id,omitempty"`
	SpaceID    *uuid.UUID `json:"space_id,omitempty"`
	ParentID   *uuid.UUID `json:"parent_id,omitempty"`
	Title      string     `json:"title,omitempty"`
	OlderDays  int        `json:"older_days,omitempty"`
	Address    string     `json:"address,omitempty"`
	Body       string     `json:"body,omitempty"`
	WithText   bool       `json:"with_text,omitempty"`
	Restricted string     `json:"restricted,omitempty"`
	// Set, When and Steps belong to a For each step alone (spec 121, D25): the pages it goes
	// through, the conditions each must meet, and the steps done on each. No other type reads
	// them, so the previous release, which drops them, never runs a step with another meaning.
	Set   *Set       `json:"set,omitempty"`
	When  *Condition `json:"when,omitempty"`
	Steps []Action   `json:"steps,omitempty"`
	// Mode says which way set_review (set or clear) and comments_closed (close or open) go. It
	// is a word, not a flag, so a step that lost it in a round trip is a problem, never a guess.
	Mode string `json:"mode,omitempty"`
	// Days is how many days from the day the rule runs the next review falls (set_review, set).
	Days int `json:"days,omitempty"`
}

// Definition is what a rule does.
type Definition struct {
	Trigger    Trigger    `json:"trigger"`
	Conditions *Condition `json:"conditions,omitempty"`
	Actions    []Action   `json:"actions"`
	// Spaces narrows a rule of the instance to these spaces; empty means every space.
	// A rule of a space never has any (spec 033).
	Spaces []uuid.UUID `json:"spaces,omitempty"`
}

// reaches says whether the rule acts on something in this space. An event without a
// space, such as a new group member, is not narrowed by spaces.
func (d Definition) reaches(space *uuid.UUID) bool {
	return len(d.Spaces) == 0 || space == nil || slices.Contains(d.Spaces, *space)
}

// Problem is something a person must fix before a rule can be turned on. Step is the
// number of the action, or -1 for the trigger and -2 for the conditions. Where, Kind and
// Code say the same for the screen of cards (spec 091): Where is "trigger", "conditions",
// "condition/<n>" for the n-th item of an all group, "step/<n>" or "steps"; Kind is input
// or fit; Code is what the screen translates, and Message the same in English.
type Problem struct {
	Step    int    `json:"step"`
	Message string `json:"message"`
	Where   string `json:"where"`
	Kind    string `json:"kind"`
	Code    string `json:"code"`
	// At and Reason say, for a query that cannot be understood, the character where it went wrong
	// (from 1) and why, as a code the screen translates.
	At     int    `json:"at,omitempty"`
	Reason string `json:"reason,omitempty"`
	// Field and Value say which text of the step a problem with a value is in and which value it is,
	// so the screen puts it beside that field (spec 121, PLT-076).
	Field string `json:"field,omitempty"`
	Value string `json:"value,omitempty"`
}

// The kinds of problem: a value is missing or wrong, or a step does not fit its trigger.
const (
	kindInput = "input"
	kindFit   = "fit"
)

const (
	stepTrigger     = -1
	stepConditions  = -2
	maxActions      = 50
	maxTextRunes    = 2000
	whereTrigger    = "trigger"
	whereConditions = "conditions"
	whereSteps      = "steps"
)

// fault is one problem before it knows its place; an empty code is none.
type fault struct {
	code, message string
	// within names the part of a condition the fault is in, such as criterion/2; column and reason
	// serve a query that cannot be understood: where it went wrong, counted from 1, and why.
	within string
	column int
	reason string
}

func (f fault) at(step int, where string) Problem {
	if f.within != "" {
		where += "/" + f.within
	}
	return Problem{Step: step, Where: where, Kind: kindInput, Code: f.code, Message: f.message, At: f.column, Reason: f.reason}
}

func whereStep(i int) string { return "step/" + strconv.Itoa(i) }

func whereCondition(i int) string { return "condition/" + strconv.Itoa(i) }

func needsPage(kind string) bool {
	return !slices.Contains([]string{ActFind, ActTemplate, ActWebhook, ActChat}, kind)
}

// timeOfDay reads "09:30".
func timeOfDay(at string) (hour, minute int, ok bool) {
	t, err := time.Parse("15:04", at)
	if err != nil {
		return 0, 0, false
	}
	return t.Hour(), t.Minute(), true
}

func (t Trigger) problems() []Problem {
	wrong := func(code, message string) []Problem {
		return []Problem{fault{code: code, message: message}.at(stepTrigger, whereTrigger)}
	}
	switch {
	case t.Kind == TriggerManual, t.Kind == TriggerIncoming, slices.Contains(eventTriggers, t.Kind):
		return nil
	case t.Kind != TriggerSchedule:
		return wrong("choose_trigger", "Choose when this rule runs.")
	case !slices.Contains([]string{EveryHour, EveryDay, EveryWeek, EveryMonth}, t.Every):
		return wrong("choose_every", "Choose how often: hourly, daily, weekly or monthly.")
	}
	if _, _, ok := timeOfDay(t.At); t.Every != EveryHour && !ok {
		return wrong("give_time", "Give the time as 09:30.")
	}
	return nil
}

func (c Condition) problem(depth int, count *int) fault {
	*count++
	if depth > maxCondDepth || *count > maxCondCount {
		return fault{code: "too_deep", message: "These conditions go too deep."}
	}
	switch c.Kind {
	case CondAll, CondAny, CondNot:
		return c.groupProblem(depth, count)
	case CondOlder:
		if c.Days < 1 {
			return fault{code: "give_days", message: "Give the number of days."}
		}
		return fault{}
	case CondSpace, CondBelow, CondAuthor, CondInGroup, CondGroupIs:
		if _, err := uuid.Parse(c.Value); err != nil {
			return fault{code: "choose_subject", message: "Choose who or what this is about."}
		}
		return fault{}
	case CondLabel, CondStatus, CondTitle, CondText:
		if strings.TrimSpace(c.Value) == "" {
			return fault{code: "needs_value", message: "This condition needs a value."}
		}
		return fault{}
	}
	return c.valueConditionProblem()
}

// valueConditionProblem judges the kinds of wave AU6, and says that anything else is no condition.
func (c Condition) valueConditionProblem() fault {
	switch c.Kind {
	case CondCompare:
		return c.compareProblem()
	case CondPage:
		return c.pageProblem()
	case CondPerson:
		return c.personProblem()
	case CondQuery:
		return c.queryProblem()
	}
	return fault{code: "not_a_condition", message: "That is not a condition."}
}

func (c Condition) groupProblem(depth int, count *int) fault {
	if len(c.Items) == 0 {
		return fault{code: "group_empty", message: "A group needs a condition."}
	}
	if c.Kind == CondNot && len(c.Items) != 1 {
		return fault{code: "not_takes_one", message: "Not takes one condition."}
	}
	for _, item := range c.Items {
		if f := item.problem(depth+1, count); f.code != "" {
			return f
		}
	}
	return fault{}
}

// conditionProblemsAt judges a tree of conditions: the rule's own, with step -2 and no prefix,
// or those of an arm, with the step of the arm and its place. Each item of an all group is a
// card of its own on the screen, so each gets its own problem; any other tree is one card.
func (c Condition) conditionProblemsAt(step int, prefix string) []Problem {
	count := 0
	if c.Kind != CondAll || len(c.Items) == 0 {
		if f := c.problem(0, &count); f.code != "" {
			return []Problem{f.at(step, prefix+whereConditions)}
		}
		return nil
	}
	count++
	out := []Problem{}
	for i, item := range c.Items {
		if f := item.problem(1, &count); f.code != "" {
			out = append(out, f.at(step, prefix+whereCondition(i)))
		}
	}
	return out
}

func (a Action) needsRecipient() bool {
	return slices.Contains([]string{ActNotify, ActMail, ActWatch, ActUnwatch, ActTask}, a.Type)
}

func (a Action) problem() fault {
	if len([]rune(a.Text)) > maxTextRunes || len([]rune(a.Body)) > maxTextRunes {
		return fault{code: "text_too_long", message: "This text is too long."}
	}
	if a.needsRecipient() {
		if f := a.recipientProblem(); f.code != "" {
			return f
		}
	}
	switch a.Type {
	case ActCopy, ActArchive, ActDelete, ActWatch, ActUnwatch, ActFind:
		return fault{}
	case ActMove:
		if a.ParentID == nil && a.SpaceID == nil {
			return fault{code: "choose_place", message: "Choose where the page goes."}
		}
	case ActTemplate:
		return a.templateProblem()
	case ActRestrict:
		return a.restrictProblem()
	case ActAddLabel, ActDropLabel:
		if strings.TrimSpace(a.Label) == "" {
			return fault{code: "give_label", message: "Give the label."}
		}
	case ActStatus:
		if strings.TrimSpace(a.Text) == "" {
			return fault{code: "give_status", message: "Give the status."}
		}
	case ActOwner:
		if a.TargetID == nil {
			return fault{code: "choose_owner", message: "Choose the new owner."}
		}
	case ActComment, ActNotify, ActMail, ActTask, ActChat:
		if strings.TrimSpace(a.Text) == "" {
			return fault{code: "write_text", message: "Write the text."}
		}
		if a.Type == ActChat {
			return a.addressProblem()
		}
	case ActWebhook:
		return a.addressProblem()
	default:
		return a.pageStepProblem()
	}
	return fault{}
}

// pageStepProblem judges the page steps of PLT-176. It is where the cases of problem end, so
// a type that actionKinds does not know, or knows and no case handles, is refused here: a step
// can never be switched on that nothing has checked.
func (a Action) pageStepProblem() fault {
	switch a.Type {
	case ActUnarchive, ActAskApproval:
		return fault{}
	case ActRename:
		if strings.TrimSpace(a.Title) == "" {
			return fault{code: "give_new_title", message: "Give the new title."}
		}
		return fault{}
	case ActSetReview:
		return a.reviewProblem()
	case ActCommentsClosed:
		if a.Mode != ModeClose && a.Mode != ModeOpen {
			return fault{code: "choose_comments", message: "Choose whether to close or open the comments."}
		}
		return fault{}
	}
	return fault{code: "not_an_action", message: "Choose what this step does."}
}

func (a Action) reviewProblem() fault {
	switch {
	case a.Mode == ModeClear:
		return fault{}
	case a.Mode != ModeSet:
		return fault{code: "choose_review", message: "Choose whether to set or clear the next review."}
	case a.Days < 1 || a.Days > maxReviewDays:
		return fault{code: "give_review_days", message: "Give the days until the next review, from 1 to 3650."}
	}
	return fault{}
}

func (a Action) templateProblem() fault {
	if a.TargetID == nil {
		return fault{code: "choose_template", message: "Choose a template."}
	}
	if a.Mode == ModeTriggerSpace && (a.SpaceID != nil || a.ParentID != nil) {
		return fault{code: "choose_place", message: "Choose where the page goes."}
	}
	if strings.TrimSpace(a.Title) == "" {
		return fault{code: "needs_title", message: "A new page needs a title."}
	}
	return fault{}
}

func (a Action) restrictProblem() fault {
	if a.Restricted != "view" && a.Restricted != "edit" {
		return fault{code: "choose_restriction", message: "Choose whether viewing or editing is restricted."}
	}
	if a.TargetID == nil {
		return fault{code: "choose_group", message: "Choose the group that keeps access."}
	}
	return fault{}
}

func (a Action) recipientProblem() fault {
	switch a.To {
	case ToOwner, ToAuthor:
		return fault{}
	case ToUser, ToGroup:
		if a.TargetID == nil {
			return fault{code: "choose_recipient", message: "Choose who this is for."}
		}
		return fault{}
	case ToPerson:
		if isMessage(a.Type) {
			return fault{}
		}
	}
	return fault{code: "choose_recipient", message: "Choose who this is for."}
}

func (a Action) addressProblem() fault {
	if a.Address == "" {
		return fault{code: "choose_host", message: "Choose an allowed host."}
	}
	return fault{}
}

// Problems lists what is wrong with a definition, so each message can sit beside its
// field, and a rule cannot be turned on while one is open.
func (d Definition) Problems() []Problem {
	out := append(append([]Problem{}, d.Trigger.problems()...), d.Trigger.fieldProblems()...)
	if d.Conditions != nil {
		out = append(out, d.Conditions.conditionProblemsAt(stepConditions, "")...)
		// Conditions are judged once, on the page the run starts with, so a Find pages
		// step does not help them (spec 092 D5). Conditions inside a For each step have the
		// page of each item (spec 121, D1).
		if !d.Trigger.bringsPage() && !d.judgesWithoutPage() {
			out = append(out, Problem{Step: stepConditions, Where: whereConditions, Kind: kindFit, Code: "conditions_need_page",
				Message: "Conditions look at a page, and this trigger brings none. Choose a trigger that gives a page, or put them inside a For each step."})
		}
	}
	if d.tooManyQueries() {
		out = append(out, fault{code: "too_many_queries", message: "A rule holds at most 3 query conditions."}.at(stepConditions, whereConditions))
	}
	out = append(out, d.stepProblems()...)
	out = append(out, d.triggerPartProblems()...)
	return append(out, d.sweepProblems()...)
}

// stepProblems judges the list of actions and each action, in order: a step that needs a page
// needs a trigger that brings one or a Find pages step before it.
func (d Definition) stepProblems() []Problem {
	out := []Problem{}
	if len(d.Actions) == 0 {
		out = append(out, fault{code: "no_actions", message: "A rule needs at least one action."}.at(0, whereSteps))
	}
	if d.stepCount() > maxActions {
		out = append(out, fault{code: "too_many_steps", message: "A rule holds at most 50 steps, inside For each steps or not."}.at(maxActions, whereSteps))
	}
	for i, a := range d.Actions {
		// A For each step gives its pages to the steps inside it only, never to those after it.
		if a.Type == ActForEach {
			out = append(out, a.forEachProblems(i, d.Trigger)...)
			continue
		}
		if f := a.problem(); f.code != "" {
			out = append(out, f.at(i, whereStep(i)))
			continue
		}
		if needsPage(a.Type) && !d.hasPageAt(i) && !a.tellsWithoutPage() {
			out = append(out, Problem{Step: i, Where: whereStep(i), Kind: kindFit, Code: "needs_page",
				Message: "This step needs a page. Choose a trigger that gives a page, add a Find pages step before it, or put it inside a For each step."})
		}
	}
	return out
}

// references are the ids a definition names, by what they are, each once and in order.
type references struct {
	pages, spaces, people, groups, templates []uuid.UUID
}

// references lists what a definition refers to by id, so the screen can name each as its
// viewer may see it (spec 091, E4). A value that is not an id is no reference.
func (d Definition) references() references {
	var out references
	d.walkConditions(out.addCondition)
	d.walkSteps(func(at stepAt) { out.addAction(at.action) })
	return out
}

func addOnce(list *[]uuid.UUID, id *uuid.UUID) {
	if id != nil && !slices.Contains(*list, *id) {
		*list = append(*list, *id)
	}
}

func (r *references) addCondition(c Condition) {
	switch c.Kind {
	case CondPerson:
		addAllOnce(&r.people, c.People)
		addAllOnce(&r.groups, c.Groups)
		return
	case CondPage:
		for _, row := range c.Criteria {
			addAllOnce(&r.people, row.People)
		}
		return
	}
	id, err := uuid.Parse(c.Value)
	if err != nil {
		return
	}
	switch c.Kind {
	case CondBelow:
		addOnce(&r.pages, &id)
	case CondSpace:
		addOnce(&r.spaces, &id)
	case CondAuthor:
		addOnce(&r.people, &id)
	case CondInGroup:
		addOnce(&r.groups, &id)
	}
}

func addAllOnce(list *[]uuid.UUID, ids []uuid.UUID) {
	for k := range ids {
		addOnce(list, &ids[k])
	}
}

func (r *references) addAction(a Action) {
	addOnce(&r.pages, a.ParentID)
	addOnce(&r.spaces, a.SpaceID)
	switch {
	case a.Type == ActTemplate:
		addOnce(&r.templates, a.TargetID)
	case a.Type == ActRestrict, a.To == ToGroup:
		addOnce(&r.groups, a.TargetID)
	case a.Type == ActOwner, a.To == ToUser:
		addOnce(&r.people, a.TargetID)
	case a.Type == ActForEach && a.Set != nil:
		// The page whose pages below it a scope goes through is named like any other page.
		addOnce(&r.pages, a.Set.PageID)
		for _, row := range a.Set.Criteria {
			for k := range row.People {
				addOnce(&r.people, &row.People[k])
			}
		}
	}
}

// walk calls see for the condition and every condition inside it, at most as deep as a
// rule may go, so a tree sent by a client cannot make it work without end.
func (c Condition) walk(see func(Condition)) {
	c.walkTo(see, 0)
}

func (c Condition) walkTo(see func(Condition), depth int) {
	if depth > maxCondDepth {
		return
	}
	see(c)
	for _, item := range c.Items {
		item.walkTo(see, depth+1)
	}
}

// bringsPage says whether a run starts with a page.
func (t Trigger) bringsPage() bool {
	return t.Kind == TriggerManual || (slices.Contains(eventTriggers, t.Kind) && !strings.HasPrefix(t.Kind, "group.") && !strings.HasPrefix(t.Kind, "space."))
}

// expand fills in {name} from values, and leaves what it does not know alone. There
// is no expression language, so a value can never become an instruction (D13).
func expand(text string, values map[string]string) string {
	pairs := make([]string, 0, len(values))
	for name, value := range values {
		pairs = append(pairs, "{"+name+"}", value)
	}
	return strings.NewReplacer(pairs...).Replace(text)
}

// expandJSON fills in a JSON body: each value is escaped, so a title cannot change the
// shape of what is sent.
func expandJSON(body string, values map[string]string) (string, error) {
	escaped := make(map[string]string, len(values))
	for name, value := range values {
		raw, err := json.Marshal(value)
		if err != nil {
			return "", err
		}
		escaped[name] = string(raw[1 : len(raw)-1])
	}
	out := expand(body, escaped)
	if !json.Valid([]byte(out)) {
		return "", fmt.Errorf("the body is not JSON")
	}
	return out, nil
}

// nextRun gives the first moment after now for a schedule.
func nextRun(t Trigger, now time.Time) time.Time {
	now = now.UTC()
	if t.Every == EveryHour {
		return now.Truncate(time.Hour).Add(time.Hour)
	}
	hour, minute, _ := timeOfDay(t.At)
	next := time.Date(now.Year(), now.Month(), now.Day(), hour, minute, 0, 0, time.UTC)
	step := func(at time.Time) time.Time {
		switch t.Every {
		case EveryWeek:
			return at.AddDate(0, 0, 7)
		case EveryMonth:
			return at.AddDate(0, 1, 0)
		}
		return at.AddDate(0, 0, 1)
	}
	for !next.After(now) {
		next = step(next)
	}
	return next
}
