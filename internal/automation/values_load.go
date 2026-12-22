// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/pages"
)

// errNoValue says that a value the step writes is about something the account of the rule may not
// see, or that is gone. The step is then skipped as a whole: a value is never filled in for
// someone who could not have read it, and a placeholder is never sent as it was typed.
var errNoValue = errors.New("automation: the value is not available to the account")

// noteValueNotAvailable is the note of a step that was skipped for errNoValue. It holds no words of
// the thing itself, so the log never tells what it may not.
const noteValueNotAvailable = "value_not_available"

// asNoValue turns a refusal of a module (not found, or not allowed) into errNoValue and leaves
// every other error as it was: a database that fails is a failed step, not a hidden value.
func asNoValue(err error) error {
	if err == nil {
		return nil
	}
	if e, ok := apperr.As(err); ok && (e.Code == apperr.NotFound().Code || e.Code == apperr.Forbidden().Code) {
		return errNoValue
	}
	return err
}

// valueLoader fills in the values one step writes. Each thing a value is about is read once, as
// the account of the rule (spec 092 D4), and only when the step writes a value of it.
type valueLoader struct {
	s    *Service
	r    *run
	page *uuid.UUID
	used map[string]bool
	out  map[string]string
	aud  valueAudience
}

// valueAudience says who may be told what the values of a step say. The account of the rule read them,
// but a message goes to other people, and a word taken from something that only some may read must
// reach only those.
type valueAudience struct {
	// editorsOnly: what is told is about a comment kept for those who may edit its page, which is
	// editorsPage. That is not the page the step acts on after Find pages or in For each.
	editorsOnly bool
	editorsPage *uuid.UUID
	// named are the people whose names the values hold.
	named []uuid.UUID
	// spaces are what the values name besides the pages: who may not see them is not told about
	// them. A file a value names is the file of the run, which every message asks about.
	spaces []uuid.UUID
}

// values reads the placeholders of a step, as the account sees the things they are about (spec 121,
// PLT-076). Nothing here is an expression: a person picks them from a list (spec 015 D13). A test
// run changes and reads nothing, so it fills in nothing. page is the page the step acts on. The
// audience says who may be told the result.
func (s *Service) values(ctx context.Context, r *run, a Action, page *uuid.UUID) (map[string]string, valueAudience, error) {
	out := map[string]string{}
	names := a.usedValues()
	if r.dry || len(names) == 0 {
		return out, valueAudience{}, nil
	}
	l := &valueLoader{s: s, r: r, page: page, used: map[string]bool{}, out: out}
	var needed []subject
	for _, name := range names {
		l.used[name] = true
		def, _ := valueNamed(name) // a name that is not known stops the run before it gets here
		subj := def.needs
		if subj == subjectFound {
			subj = subjectPage
		}
		if !containsSubject(needed, subj) {
			needed = append(needed, subj)
		}
	}
	for _, subj := range needed {
		if err := l.load(ctx, subj); err != nil {
			return nil, valueAudience{}, err
		}
	}
	return out, l.aud, nil
}

func containsSubject(list []subject, one subject) bool {
	for _, s := range list {
		if s == one {
			return true
		}
	}
	return false
}

func (l *valueLoader) load(ctx context.Context, subj subject) error {
	switch subj {
	case subjectNone, subjectHook:
		return l.loadHeld(ctx)
	case subjectPage:
		return l.loadPage(ctx)
	case subjectSpace:
		return l.loadSpace(ctx)
	case subjectStarter:
		return l.loadStarter(ctx)
	case subjectComment:
		return l.loadComment(ctx)
	case subjectTask:
		return l.loadTask(ctx)
	case subjectAttachment:
		return l.loadAttachment(ctx)
	case subjectLabel:
		return l.loadLabel(ctx)
	case subjectPerson:
		return l.loadPerson(ctx)
	}
	return fmt.Errorf("automation: no way to read the values of subject %d", subj)
}

// loadHeld gives the values the run already holds, which cost no query: the name of the rule, and
// the fields of the body of the call that started the run, as the run's context holds them while
// it runs (D174). A run without a body, such as one of an unsigned address, gives those empty:
// they came from outside and say nothing of what the account may see.
func (l *valueLoader) loadHeld(ctx context.Context) error {
	l.out["rule.name"] = l.r.rule.Name
	for name := range l.used {
		if field, ok := strings.CutPrefix(name, hookValuePrefix); ok {
			l.out[name] = l.r.context.Hook[field]
		}
	}
	if !l.wants(valueRunDate) {
		return nil
	}
	day, err := l.s.dayOf(ctx, l.r.started)
	l.out[valueRunDate] = day
	return err
}

// wants says whether the step writes a value that costs more to give than the rest.
func (l *valueLoader) wants(name string) bool { return l.used[name] }

// pageAddress is the address of a page as the account sees it.
func (l *valueLoader) pageAddress(ctx context.Context, id uuid.UUID) (string, error) {
	v, err := l.s.Pages.ForRule(ctx, l.r.caller, id)
	if err != nil {
		return "", asNoValue(err)
	}
	return l.s.Origin + v.Address, nil
}

// loadPage gives the page the step acts on. After a Find pages step that is the page found, which
// the names found.* mean as well.
func (l *valueLoader) loadPage(ctx context.Context) error {
	if l.page == nil {
		return errNoValue
	}
	if l.r.isTrashedPage(*l.page) {
		return l.loadTrashedPage(ctx)
	}
	v, err := l.s.Pages.ForRule(ctx, l.r.caller, *l.page)
	if err != nil {
		return asNoValue(err)
	}
	// The same two values name the page as page.* and as found.*, which mean the page each step acts on.
	head := pageHeadValues(l.s.Origin, v.Title, v.Address)
	l.out["page.title"], l.out["page.url"] = head["page.title"], head["page.url"]
	l.out["found.title"], l.out["found.url"] = head["page.title"], head["page.url"]
	for _, name := range []string{"page", "found"} {
		if err := l.namePageFolk(ctx, name, v); err != nil {
			return err
		}
	}
	l.out["page.status"] = v.Status
	l.out["page.labels"] = strings.Join(v.Labels, ", ")
	if !l.wants("page.text") {
		return nil
	}
	raw, err := l.s.Pages.DocumentForRule(ctx, l.r.caller, *l.page)
	if err != nil {
		return asNoValue(err)
	}
	l.out["page.text"], err = plainText(raw)
	return err
}

// namePageFolk gives the author and the owner of the page, under the name the step uses for the page
// (page or found), when the step writes them.
func (l *valueLoader) namePageFolk(ctx context.Context, name string, v pages.RuleView) error {
	for _, who := range []struct {
		key string
		id  uuid.UUID
	}{{"author", v.AuthorID}, {"owner", v.OwnerID}} {
		if !l.wants(name + "." + who.key) {
			continue
		}
		person, _, err := l.namePerson(ctx, &who.id)
		if err != nil {
			return err
		}
		l.out[name+"."+who.key] = person
	}
	return nil
}

func (l *valueLoader) loadSpace(ctx context.Context) error {
	id := l.r.rule.SpaceID
	if id == nil {
		id = l.r.context.SpaceID
	}
	if id == nil {
		return errNoValue
	}
	v, err := l.s.Spaces.ForRule(ctx, l.r.caller, *id)
	if err != nil {
		return asNoValue(err)
	}
	l.out["space.name"], l.out["space.key"], l.out["space.url"] = v.Name, v.Key, l.s.Origin+"/spaces/"+v.Key
	l.aud.spaces = append(l.aud.spaces, *id)
	return nil
}

// namePerson gives the name and the profile address of a person, to an account that may see that
// person: the rule of the directory, which people.Get answers by as well (view_profiles, or a space
// in common). A person the account may not see is not found, never an empty name.
func (l *valueLoader) namePerson(ctx context.Context, id *uuid.UUID) (name, profile string, err error) {
	if id == nil {
		return "", "", errNoValue
	}
	seen, err := l.s.Perms.CheckPerson(ctx, l.s.Pool, l.r.caller.UserID, *id)
	if err != nil {
		return "", "", err
	}
	if !seen {
		return "", "", errNoValue
	}
	u, err := l.s.Identity.GetUser(ctx, l.s.Pool, *id)
	if err != nil {
		return "", "", asNoValue(err)
	}
	l.aud.named = append(l.aud.named, *id)
	return u.DisplayName, l.s.Origin + "/people/" + id.String(), nil
}

func (l *valueLoader) loadStarter(ctx context.Context) error {
	name, profile, err := l.namePerson(ctx, l.r.context.ActorID)
	if err != nil {
		return err
	}
	l.out["starter.name"], l.out["starter.profile"] = name, profile
	return nil
}

func (l *valueLoader) loadPerson(ctx context.Context) error {
	name, profile, err := l.namePerson(ctx, l.r.context.PersonID)
	if err != nil {
		return err
	}
	l.out["person.name"], l.out["person.profile"] = name, profile
	return nil
}

func (l *valueLoader) loadComment(ctx context.Context) error {
	id := l.r.context.CommentID
	if id == nil {
		return errNoValue
	}
	v, err := l.s.Comments.ForRule(ctx, l.r.caller, *id)
	if err != nil {
		return asNoValue(err)
	}
	l.out["comment.text"], l.out["comment.words"] = clipValue(v.Text), clipValue(v.Words)
	if v.EditorsOnly {
		l.aud.editorsOnly, l.aud.editorsPage = true, &v.PageID
	}
	if l.wants("comment.author") {
		name, _, err := l.namePerson(ctx, &v.AuthorID)
		if err != nil {
			return err
		}
		l.out["comment.author"] = name
	}
	if !l.wants("comment.url") {
		return nil
	}
	address, err := l.pageAddress(ctx, v.PageID)
	if err != nil {
		return err
	}
	l.out["comment.url"] = address + "#comment-" + id.String()
	return nil
}

func (l *valueLoader) loadTask(ctx context.Context) error {
	id := l.r.context.TaskID
	if id == nil {
		return errNoValue
	}
	v, err := l.s.Tasks.ForRule(ctx, l.r.caller, *id)
	if err != nil {
		return asNoValue(err)
	}
	state := "open"
	if v.Done {
		state = "done"
	}
	l.out["task.text"], l.out["task.due"], l.out["task.state"] = clipValue(v.Text), v.Due, state
	return l.loadTaskPerson(ctx, v.AssigneeID)
}

// loadTaskPerson names the person a task is for, when a step writes it. A task for nobody gives an
// empty name; a person the account may not see leaves the value out, like any other person.
func (l *valueLoader) loadTaskPerson(ctx context.Context, assignee *uuid.UUID) error {
	if !l.wants("task.person") {
		return nil
	}
	if assignee == nil {
		l.out["task.person"] = ""
		return nil
	}
	name, _, err := l.namePerson(ctx, assignee)
	if err != nil {
		return err
	}
	l.out["task.person"] = name
	return nil
}

func (l *valueLoader) loadAttachment(ctx context.Context) error {
	id := l.r.context.AttachmentID
	if id == nil {
		return errNoValue
	}
	v, err := l.s.Attachments.ForRule(ctx, l.r.caller, *id)
	if err != nil {
		return asNoValue(err)
	}

	l.out["attachment.name"], l.out["attachment.type"] = v.Filename, v.ContentType
	l.out["attachment.size"] = humanSize(v.Size)
	l.out["attachment.url"] = l.s.Origin + "/api/v1/attachments/" + id.String() + "/content"
	return nil
}

// loadLabel gives the label put on the page last. The event holds no label, because an event holds
// ids and never words (a purged page must leave none behind), so the label is read from the page, as
// the account of the rule sees it. That is the page that was labelled, which is not the page a step
// after Find pages acts on.
func (l *valueLoader) loadLabel(ctx context.Context) error {
	labelled := l.r.context.PageID
	if labelled == nil {
		return errNoValue
	}
	name, err := l.s.Pages.NewestLabel(ctx, l.r.caller, *labelled)
	if err != nil {
		return asNoValue(err)
	}
	l.out["label.name"] = name
	return nil
}

// humanSize writes a size of a file the way a person reads it: 5 B, 1.5 KB, 12.0 MB.
func humanSize(bytes int64) string {
	const step = 1024
	if bytes < step {
		return fmt.Sprintf("%d B", bytes)
	}
	units := []string{"KB", "MB", "GB"}
	size, unit := float64(bytes)/step, 0
	for size >= step && unit < len(units)-1 {
		size /= step
		unit++
	}
	return fmt.Sprintf("%.1f %s", size, units[unit])
}

// takeSubjects notes, from the event that started a run, what it is about besides the page. The
// trigger decides which key of the payload counts, because one event can start several triggers.
// The person of an event is the first one it names.
func (rc *runContext) takeSubjects(payload map[string]any) {
	switch rc.Trigger {
	case "page.commented", "blog.commented":
		rc.CommentID = uuidField(payload, "comment_id")
		rc.EditorsOnly = boolField(payload, "editors_only")
	case "attachment.removed", "attachment.removed_page", "attachment.removed_post":
		rc.RemovedID = uuidField(payload, "attachment_id")
	case "task.ticked", "task.reopened", "task.changed":
		rc.TaskID = uuidField(payload, "task_id")
	case "attachment.added", "attachment.added_page", "attachment.added_post":
		rc.AttachmentID = uuidField(payload, "attachment_id")
	case "group.member_added", "group.member_removed":
		// An event of the previous release names no person: then nobody is the person.
		rc.PersonID, rc.GroupID = uuidField(payload, "user_id"), uuidField(payload, "object_id")
	case TriggerScanRejected:
		rc.AttachmentID = uuidField(payload, "attachment_id")
	case "person.mentioned":
		rc.PersonID = firstID(payload, "mentions")
		rc.EditorsOnly = mentionForEditors(payload)
	case "task.created":
		rc.PersonID = firstID(payload, "assigned")
	case "page.owner_changed":
		rc.PersonID = uuidField(payload, "owner_id")
	}
}

// mentionForEditors reads it from the event of a mention: one of a page is for whoever reads the
// page, and one of a comment says so itself.
func mentionForEditors(payload map[string]any) *bool {
	if uuidField(payload, "comment_id") == nil {
		return new(bool)
	}
	return boolField(payload, "editors_only")
}

// boolField reads a yes or no of a payload, nil when the payload does not say.
func boolField(payload map[string]any, key string) *bool {
	v, ok := payload[key].(bool)
	if !ok {
		return nil
	}
	return &v
}

// firstID reads the first id of a list in a payload.
func firstID(payload map[string]any, key string) *uuid.UUID {
	list, ok := payload[key].([]any)
	if !ok || len(list) == 0 {
		return nil
	}
	raw, ok := list[0].(string)
	if !ok {
		return nil
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return nil
	}
	return &id
}
