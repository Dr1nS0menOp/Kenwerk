// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Values are the words a step may put into its texts, written {kind.property} (spec 015 D13, spec
// 121 PLT-075 and PLT-076). They are plain placeholders: nothing here is an expression, so a value
// can never become an instruction. This file says which values exist and which a step may use; the
// file values_load.go fills them in, as the account of the rule sees each thing.

// The kinds of value: what a value is about. The picker filters on them.
const (
	KindRule       = "rule"
	KindStarter    = "starter"
	KindSpace      = "space"
	KindPage       = "page"
	KindComment    = "comment"
	KindTask       = "task"
	KindAttachment = "attachment"
	KindLabel      = "label"
	KindPerson     = "person"
	// KindHook is a field of the body of an incoming call, named by the holder (PLT-181).
	KindHook = "hook"
	// KindRun is about this one run.
	KindRun = "run"
)

// hookValuePrefix starts the name of a value of the body of an incoming call: {hook.<name>}.
const hookValuePrefix = KindHook + "."

// Where a value comes from, for the heading the picker puts above it: the trigger, the rule
// itself, or a Find pages step, written "step/<n>" as the problems write a step's place.
const (
	FromTrigger = "trigger"
	FromRule    = "rule"
	// FromFound is how the catalogue says that a Find pages step gives a value; a step writes it as its place.
	FromFound = "found"
	// FromHook is the body of the incoming call that started the run.
	FromHook = "hook"
)

// Value is one placeholder a step may use, as the picker lists it.
type Value struct {
	// Name is what is written between the braces, such as page.title.
	Name string `json:"name"`
	// Kind is what the value is about.
	Kind string `json:"kind"`
	// From is what gives it to the step.
	From string `json:"from"`
}

// subject is something a run can be about. A trigger gives some of them to the run, and every
// value needs one.
type subject uint16

const (
	subjectNone subject = 0
	subjectPage subject = 1 << iota
	subjectSpace
	subjectComment
	subjectTask
	subjectAttachment
	subjectLabel
	subjectPerson
	subjectStarter
	subjectFound
	// subjectHook is the body of an incoming call: only a signed call brings one.
	subjectHook
)

// valueDef is a value of the catalogue.
type valueDef struct {
	name string
	kind string
	// needs is the subject the run must have for the value to be given.
	needs subject
	// withText marks the value that is only given to a step that asks for the text of the page.
	withText bool
	// inCondition marks the value a condition may use: the ones the run reads from the page and the
	// rule alone, which is what a condition can judge without doing anything (spec 121, PLT-076).
	inCondition bool
}

// catalogue lists every value, in the order the picker shows them: first what the trigger gives,
// then what a Find pages step gives, then the rule's own. It is the one place that says what exists
// (spec 091 D5): the screen shows what the server's check answers, and keeps no list of its own.
var catalogue = []valueDef{
	{name: "starter.name", kind: KindStarter, needs: subjectStarter},
	{name: "starter.profile", kind: KindStarter, needs: subjectStarter},
	{name: "space.name", kind: KindSpace, needs: subjectSpace},
	{name: "space.key", kind: KindSpace, needs: subjectSpace},
	{name: "space.url", kind: KindSpace, needs: subjectSpace},
	{name: "page.title", kind: KindPage, needs: subjectPage, inCondition: true},
	{name: "page.url", kind: KindPage, needs: subjectPage, inCondition: true},
	{name: "page.author", kind: KindPage, needs: subjectPage, inCondition: true},
	{name: "page.owner", kind: KindPage, needs: subjectPage, inCondition: true},
	{name: "page.status", kind: KindPage, needs: subjectPage},
	{name: "page.labels", kind: KindPage, needs: subjectPage},
	{name: "page.text", kind: KindPage, needs: subjectPage, withText: true},
	{name: "comment.text", kind: KindComment, needs: subjectComment},
	{name: "comment.author", kind: KindComment, needs: subjectComment},
	{name: "comment.words", kind: KindComment, needs: subjectComment},
	{name: "comment.url", kind: KindComment, needs: subjectComment},
	{name: "task.text", kind: KindTask, needs: subjectTask},
	{name: "task.person", kind: KindTask, needs: subjectTask},
	{name: "task.due", kind: KindTask, needs: subjectTask},
	{name: "task.state", kind: KindTask, needs: subjectTask},
	{name: "attachment.name", kind: KindAttachment, needs: subjectAttachment},
	{name: "attachment.type", kind: KindAttachment, needs: subjectAttachment},
	{name: "attachment.size", kind: KindAttachment, needs: subjectAttachment},
	{name: "attachment.url", kind: KindAttachment, needs: subjectAttachment},
	{name: "label.name", kind: KindLabel, needs: subjectLabel},
	{name: "person.name", kind: KindPerson, needs: subjectPerson},
	{name: "person.profile", kind: KindPerson, needs: subjectPerson},
	{name: "found.title", kind: KindPage, needs: subjectFound},
	{name: "found.url", kind: KindPage, needs: subjectFound},
	{name: "found.author", kind: KindPage, needs: subjectFound},
	{name: "found.owner", kind: KindPage, needs: subjectFound},
	{name: "rule.name", kind: KindRule, needs: subjectNone, inCondition: true},
	{name: valueRunDate, kind: KindRun, needs: subjectNone},
}

// valueRunDate is the day of the run, in the time zone of the instance (spec 127, wave AT2).
const valueRunDate = "run.date"

func byName(name string) (valueDef, bool) {
	i := slices.IndexFunc(catalogue, func(v valueDef) bool { return v.name == name })
	if i < 0 {
		return valueDef{}, false
	}
	return catalogue[i], true
}

// hookValue is the value of a field of the body that the holder named. It fills text only, and
// never a condition (spec 121, D177).
func hookValue(field string) valueDef {
	return valueDef{name: hookValuePrefix + field, kind: KindHook, needs: subjectHook}
}

// valueNamed is the value a run fills in for a name the check let through: one of the catalogue,
// or one of the body of an incoming call.
func valueNamed(name string) (valueDef, bool) {
	if field, ok := strings.CutPrefix(name, hookValuePrefix); ok {
		return hookValue(field), true
	}
	return byName(name)
}

// aboutPage is what a page event is about.
const aboutPage = subjectPage | subjectSpace | subjectStarter

// triggerSubjects says what each trigger gives to a run. A trigger not listed gives nothing, and
// TestEveryTriggerSaysWhatItGives fails for a new one that is not listed. The person of an event
// is the first one it names: the first person mentioned, the first given a task, the new owner.
var triggerSubjects = map[string]subject{
	TriggerSchedule: subjectNone,
	// An incoming call brings the fields of its body that the holder named (PLT-181).
	TriggerIncoming:       subjectHook,
	TriggerManual:         aboutPage,
	"page.published":      aboutPage,
	"page.live_digest":    aboutPage,
	"page.edited":         aboutPage,
	"page.moved":          aboutPage,
	"page.copied":         aboutPage,
	"page.archived":       aboutPage,
	"page.deleted":        aboutPage,
	"page.status_changed": aboutPage,
	"blog.published":      aboutPage,
	"page.owner_changed":  aboutPage | subjectPerson,
	"page.labelled":       aboutPage | subjectLabel,
	"blog.labelled":       aboutPage | subjectLabel,
	"page.commented":      aboutPage | subjectComment,
	"blog.commented":      aboutPage | subjectComment,
	"task.created":        aboutPage | subjectPerson,
	"task.ticked":         aboutPage | subjectTask,
	"person.mentioned":    aboutPage | subjectPerson,
	"attachment.added":    aboutPage | subjectAttachment,
	// A removed file is in the trash and is not found by the readers of values, so it gives none of its own.
	"attachment.removed": aboutPage,
	// A group event names the person added or removed (wave AT2), and no actor.
	"group.member_added":   subjectPerson,
	"group.member_removed": subjectPerson,
	"space.created":        subjectSpace | subjectStarter,
	"space.archived":       subjectSpace | subjectStarter,
	// Wave AU11 (PLT-059, PLT-060). A file that was removed is in the trash, as above.
	"database.created":        aboutPage,
	"folder.created":          aboutPage,
	"task.reopened":           aboutPage | subjectTask,
	"task.changed":            aboutPage | subjectTask,
	"attachment.added_page":   aboutPage | subjectAttachment,
	"attachment.added_post":   aboutPage | subjectAttachment,
	"attachment.removed_page": aboutPage,
	"attachment.removed_post": aboutPage,
	// Wave AT2: nobody caused these, so they give no starter.
	TriggerReviewDue:    subjectPage | subjectSpace,
	TriggerScanRejected: subjectPage | subjectSpace | subjectAttachment,
}

// foundFrom says which Find pages step before this one gives its pages to the step, as "step/<n>",
// or "" when none does. Only the last one counts: the step acts on the pages it found.
func (d Definition) foundFrom(step int) string {
	for i := min(step, len(d.Actions)) - 1; i >= 0; i-- {
		if d.Actions[i].Type == ActFind {
			return whereStep(i)
		}
	}
	return ""
}

// baseSubjects is what the run is about from its trigger and its place alone. A rule of a space
// always has its space; a rule of the instance has one only when its trigger gives one.
func (d Definition) baseSubjects(inSpace bool) subject {
	have := triggerSubjects[d.Trigger.Kind]
	if inSpace {
		have |= subjectSpace
	}
	return have
}

// subjectsAt is what the run is about when it reaches a step. A step that does not act on a page
// (a call out, a page from a template) runs once, not for each page found, so the pages a Find
// pages step found are not its subject.
func (d Definition) subjectsAt(step int, inSpace bool) subject {
	have := d.baseSubjects(inSpace)
	actsOnFound := step >= len(d.Actions) || needsPage(d.Actions[step].Type)
	if d.foundFrom(step) != "" && actsOnFound {
		have |= subjectFound
	}
	return have
}

// outlook is what a text of a rule may use where it stands: what its run is about, which Find
// pages step gave it pages, and which For each step gives it the page of each item.
type outlook struct {
	have subject
	// found is the place of the Find pages step whose pages it acts on, or "".
	found string
	// item is the place of the For each step it stands inside, or "" outside one. Inside, the page
	// is the page of each item, whatever the trigger gives (D1).
	item string
	// hook names the fields of the body of an incoming call that the holder listed (PLT-181).
	hook []string
}

// hookFields names the fields of the body the trigger lists, in their order.
func (d Definition) hookFields() []string {
	names := make([]string, 0, len(d.Trigger.Fields))
	for _, f := range d.Trigger.Fields {
		names = append(names, f.Name)
	}
	return names
}

// outlookAt is the outlook of a step, at the top of the rule or inside a For each step.
func (d Definition) outlookAt(s stepAt, inSpace bool) outlook {
	if s.inArm {
		return outlook{have: d.baseSubjects(inSpace) | subjectPage, item: whereStep(s.index), hook: d.hookFields()}
	}
	return outlook{have: d.subjectsAt(s.index, inSpace), found: d.foundFrom(s.index), hook: d.hookFields()}
}

// conditionOutlook is the outlook of the conditions of a rule, or of the arm at step arm when
// arm is not negative. They are judged for the page of the trigger, or for each item of the arm.
// Conditions do not judge the body of a call (D177), so they get no fields of it.
func (d Definition) conditionOutlook(arm int, inSpace bool) outlook {
	if arm < 0 {
		return outlook{have: d.baseSubjects(inSpace)}
	}
	return outlook{have: d.baseSubjects(inSpace) | subjectPage, item: whereStep(arm)}
}

// named finds a value by its name: one of the catalogue, or a field of the body that the trigger
// lists. A field the trigger does not list does not exist.
func (o outlook) named(name string) (valueDef, bool) {
	if field, ok := strings.CutPrefix(name, hookValuePrefix); ok {
		return hookValue(field), slices.Contains(o.hook, field)
	}
	return byName(name)
}

// from says what gives a value, for the heading the picker puts above it.
func (o outlook) from(v valueDef) string {
	switch {
	case v.needs == subjectFound:
		return o.found
	case v.needs == subjectNone:
		return FromRule
	case v.needs == subjectHook:
		return FromHook
	case v.needs == subjectPage && o.item != "":
		return o.item
	}
	return FromTrigger
}

// values lists the values offered, in the order the picker shows them: those of a condition only
// when conditions is true. The fields of a body come last, in the order the trigger lists them.
func (o outlook) values(conditions bool) []Value {
	out := []Value{}
	for _, v := range catalogue {
		if v.withText || (conditions && !v.inCondition) || (v.needs != subjectNone && o.have&v.needs == 0) {
			continue
		}
		out = append(out, Value{Name: v.name, Kind: v.kind, From: o.from(v)})
	}
	if conditions || o.have&subjectHook == 0 {
		return out
	}
	for _, field := range o.hook {
		v := hookValue(field)
		out = append(out, Value{Name: v.name, Kind: v.kind, From: o.from(v)})
	}
	return out
}

// valuesAt lists the values a step at the top of the rule is offered, in the order the picker
// shows them.
func (d Definition) valuesAt(step int, inSpace bool) []Value {
	return d.outlookAt(stepAt{index: step}, inSpace).values(false)
}

// canUse says whether a step may use a value that exists. The names of a page stay understood
// after a Find pages step, as they were before values had a catalogue: there they mean the page
// each step acts on, which is the page found.
func (o outlook) canUse(v valueDef, a Action) bool {
	if v.withText {
		return a.WithText && o.have&(subjectPage|subjectFound) != 0
	}
	if v.needs == subjectNone || o.have&v.needs != 0 {
		return true
	}
	return v.needs == subjectPage && o.have&subjectFound != 0
}

// placeholder is {word.word}: a name with at least one dot. A webhook body is JSON, full of braces
// that are none of this, and a word without a dot in braces is the person's own text.
var placeholder = regexp.MustCompile(`\{([A-Za-z][A-Za-z0-9_]*(?:\.[A-Za-z0-9_]+)+)\}`)

// placeholdersIn lists the names between braces in a text, each once, in the order they appear.
func placeholdersIn(text string) []string {
	var out []string
	for _, m := range placeholder.FindAllStringSubmatch(text, -1) {
		if !slices.Contains(out, m[1]) {
			out = append(out, m[1])
		}
	}
	return out
}

// The fields of a step that take values.
const (
	fieldLabel = "label"
	fieldText  = "text"
	fieldTitle = "title"
	fieldBody  = "body"
)

// valueField is a text of a step that takes values.
type valueField struct {
	name string
	text string
}

// valueFields lists the texts of a step in which values are filled in. The runner expands exactly
// these, so a text that is not here is never filled in and never judged.
func (a Action) valueFields() []valueField {
	switch a.Type {
	case ActAddLabel, ActDropLabel:
		return []valueField{{fieldLabel, a.Label}}
	case ActStatus, ActComment, ActNotify, ActMail, ActTask, ActChat, ActAskApproval:
		return []valueField{{fieldText, a.Text}}
	case ActTemplate, ActRename:
		return []valueField{{fieldTitle, a.Title}}
	case ActWebhook:
		return []valueField{{fieldBody, a.Body}}
	}
	return nil
}

// usedValues lists the values a step writes, each once. Only these are loaded when it runs.
func (a Action) usedValues() []string {
	var out []string
	for _, f := range a.valueFields() {
		for _, name := range placeholdersIn(f.text) {
			if !slices.Contains(out, name) {
				out = append(out, name)
			}
		}
	}
	return out
}

// valueProblems judges the values the steps write: one that does not exist, and one that exists
// but that nothing gives at that step, each beside its field. A placeholder that stays in a text
// as it was typed would reach a person as it is, so it is a problem the person sees, not a blank.
// inSpace says whether the rule belongs to a space.
func (d Definition) valueProblems(inSpace bool) []Problem {
	out := []Problem{}
	d.walkSteps(func(s stepAt) {
		look := d.outlookAt(s, inSpace)
		for _, f := range s.action.valueFields() {
			for _, name := range placeholdersIn(f.text) {
				if p, bad := valueProblem(s, look, f.name, name); bad {
					out = append(out, p)
				}
			}
			if s.action.Type == ActWebhook {
				out = append(out, outsideTextProblems(s, f)...)
			}
		}
		out = append(out, addressValueProblems(s)...)
	})
	return out
}

// addressValueProblems refuses a value in the address of a call. The address is never filled in,
// so a value there would be sent as it was typed; and a value from outside, such as a field of the
// body of an incoming call, must never choose where a call goes (spec 121, D14).
func addressValueProblems(s stepAt) []Problem {
	if !s.action.namesHost() {
		return nil
	}
	var out []Problem
	for _, name := range placeholdersIn(s.action.Address) {
		out = append(out, Problem{Step: s.index, Where: s.where, Kind: kindInput, Field: "address", Value: name,
			Code: "value_in_address", Message: fmt.Sprintf("The address of a call takes no value, so {%s} cannot stand in it.", name)})
	}
	return out
}

// outsideTextProblems judges a body of JSON: a value is escaped as the text of a JSON string, so it
// may only stand between quotes. Anywhere else it would change the shape of what is sent.
func outsideTextProblems(s stepAt, f valueField) []Problem {
	var out []Problem
	for _, name := range placeholdersOutsideText(f.text) {
		out = append(out, Problem{Step: s.index, Where: s.where, Kind: kindInput, Field: f.name, Value: name,
			Code: "value_outside_text", Message: fmt.Sprintf("The value {%s} must stand inside a text of the body, between quotes.", name)})
	}
	return out
}

// placeholdersOutsideText lists the placeholders of a JSON body that do not stand inside a string,
// each once. A quote after a backslash does not end a string.
func placeholdersOutsideText(body string) []string {
	inText := make([]bool, len(body))
	inString, escaped := false, false
	for i := 0; i < len(body); i++ {
		switch {
		case !inString:
			inString = body[i] == '"'
			inText[i] = inString
		case escaped:
			escaped, inText[i] = false, true
		default:
			escaped = body[i] == '\\'
			inText[i] = true
			inString = body[i] != '"'
		}
	}
	var out []string
	for _, m := range placeholder.FindAllStringSubmatchIndex(body, -1) {
		name := body[m[2]:m[3]]
		if !inText[m[0]] && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

func valueProblem(s stepAt, look outlook, field, name string) (Problem, bool) {
	p := Problem{Step: s.index, Where: s.where, Kind: kindInput, Field: field, Value: name}
	v, exists := look.named(name)
	switch {
	case !exists:
		p.Code, p.Message = "unknown_value", fmt.Sprintf("The value {%s} does not exist.", name)
	case !look.canUse(v, s.action):
		p.Code, p.Message = "value_not_given", fmt.Sprintf("The value {%s} is not given at this step.", name)
	default:
		return p, false
	}
	return p, true
}

// valuesByStep answers, for each step or condition that takes values, the values it is offered,
// keyed by its place. The screen puts them in its picker. The conditions of the rule are under
// conditions, those of a For each step under its place, as step/2/conditions. They are always
// answered, so a condition that is only being written has its list too.
func (d Definition) valuesByStep(inSpace bool) map[string][]Value {
	out := map[string][]Value{whereConditions: d.conditionOutlook(-1, inSpace).values(true)}
	d.walkSteps(func(s stepAt) {
		if len(s.action.valueFields()) > 0 {
			out[s.where] = d.outlookAt(s, inSpace).values(false)
		}
		if s.action.Type == ActForEach && !s.inArm {
			out[whereInArm(s.index, whereConditions)] = d.conditionOutlook(s.index, inSpace).values(true)
		}
	})
	return out
}

// Catalogue gives every value there is, for the help and for those who write rules through the
// API. Which of them a step may use depends on its trigger, and the check says so.
func Catalogue() []Value {
	out := make([]Value, 0, len(catalogue))
	for _, v := range catalogue {
		if v.withText {
			continue
		}
		from := FromTrigger
		switch v.needs {
		case subjectNone:
			from = FromRule
		case subjectFound:
			from = FromFound
		}
		out = append(out, Value{Name: v.name, Kind: v.kind, From: from})
	}
	return out
}

// text of a value that was cut to its limit ends with this.
const cutMark = "…"

// maxValueRunes bounds a free text a value brings in, so one long comment cannot fill a message.
const maxValueRunes = 1000

// clipValue cuts a text to maxValueRunes runes.
func clipValue(text string) string {
	runes := []rune(strings.TrimSpace(text))
	if len(runes) <= maxValueRunes {
		return string(runes)
	}
	return string(runes[:maxValueRunes-1]) + cutMark
}
