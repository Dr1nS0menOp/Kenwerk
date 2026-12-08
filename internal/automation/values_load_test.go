// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"context"
	"errors"
	"maps"
	"testing"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
)

func TestARefusalOfAModuleLeavesTheValueOutButAFailureStaysAFailure(t *testing.T) {
	failure := errors.New("the database is gone")
	cases := []struct {
		name string
		in   error
		want error
	}{
		{"no error is no error", nil, nil},
		{"not found leaves the value out", apperr.NotFound(), errNoValue},
		{"forbidden leaves the value out", apperr.Forbidden(), errNoValue},
		{"another refusal stays one", apperr.Invalid("no"), apperr.Invalid("no")},
		{"a failure stays a failure", failure, failure},
	}
	for _, c := range cases {
		got := asNoValue(c.in)
		if c.want == nil && got != nil || c.want != nil && got == nil {
			t.Errorf("%s: got %v", c.name, got)
			continue
		}
		if c.want != nil && got.Error() != c.want.Error() {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

// subjectsOf says what a context holds besides the page, by name, so a case reads as one line.
func subjectsOf(rc runContext) map[string]string {
	out := map[string]string{}
	for name, id := range map[string]*uuid.UUID{"comment": rc.CommentID, "task": rc.TaskID, "attachment": rc.AttachmentID, "person": rc.PersonID} {
		if id != nil {
			out[name] = id.String()
		}
	}
	return out
}

func TestTheEventNamesWhatTheTriggerNeedsBesidesThePage(t *testing.T) {
	comment, task, file, person, other := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	payload := map[string]any{"comment_id": comment, "task_id": task, "attachment_id": file, "label": "urgent",
		"mentions": []any{person, other}, "assigned": []any{other}, "owner_id": person}
	cases := map[string]map[string]string{
		"page.commented":     {"comment": comment},
		"blog.commented":     {"comment": comment},
		"task.ticked":        {"task": task},
		"attachment.added":   {"attachment": file},
		"attachment.removed": {},
		"page.labelled":      {},
		"person.mentioned":   {"person": person},
		"task.created":       {"person": other},
		"page.owner_changed": {"person": person},
		"page.published":     {},
	}
	for trigger, want := range cases {
		rc := runContext{Trigger: trigger}
		rc.takeSubjects(payload)
		if got := subjectsOf(rc); !maps.Equal(got, want) {
			t.Errorf("%s: the context holds %v, want %v", trigger, got, want)
		}
	}
}
func TestAnEventWithoutThePersonOrWithAnIdThatIsNoIdGivesNothing(t *testing.T) {
	for _, payload := range []map[string]any{
		{}, {"mentions": []any{}}, {"mentions": "not a list"}, {"mentions": []any{42}}, {"mentions": []any{"not an id"}},
	} {
		rc := runContext{Trigger: "person.mentioned"}
		rc.takeSubjects(payload)
		if rc.PersonID != nil {
			t.Errorf("%v gave the person %v", payload, rc.PersonID)
		}
	}
}

// An event that names nobody, or that labels no page, gives no value: the step is skipped, not filled
// in with a blank.
func TestAnEventThatNamesNobodyOrLabelsNoPageGivesNoValue(t *testing.T) {
	l := &valueLoader{r: &run{}}
	for name, load := range map[string]func() error{
		"the starter":       func() error { return l.loadStarter(context.Background()) },
		"a person":          func() error { return l.loadPerson(context.Background()) },
		"a person of a nil": func() error { _, _, err := l.namePerson(context.Background(), nil); return err },
		"a label":           func() error { return l.loadLabel(context.Background()) },
		"a comment":         func() error { return l.loadComment(context.Background()) },
		"a task":            func() error { return l.loadTask(context.Background()) },
		"a file":            func() error { return l.loadAttachment(context.Background()) },
		"a page":            func() error { return l.loadPage(context.Background()) },
	} {
		if err := load(); !errors.Is(err, errNoValue) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestASizeIsWrittenTheWayAPersonReadsIt(t *testing.T) {
	cases := map[int64]string{0: "0 B", 5: "5 B", 1023: "1023 B", 1024: "1.0 KB", 1536: "1.5 KB", 1048576: "1.0 MB",
		12 * 1048576: "12.0 MB", 1073741824: "1.0 GB", 5 * 1073741824 * 1024: "5120.0 GB"}
	for size, want := range cases {
		if got := humanSize(size); got != want {
			t.Errorf("%d is %q, want %q", size, got, want)
		}
	}
}

func TestATextIsCutOnARuneBoundaryAtTheLimit(t *testing.T) {
	long := make([]rune, maxValueRunes+5)
	for i := range long {
		long[i] = 'é'
	}
	got := []rune(clipValue(string(long)))
	if len(got) != maxValueRunes || string(got[len(got)-1]) != cutMark {
		t.Errorf("cut to %d runes, ending in %q", len(got), string(got[len(got)-1]))
	}
	if exact := clipValue(string(long[:maxValueRunes])); []rune(exact)[maxValueRunes-1] != 'é' || len([]rune(exact)) != maxValueRunes {
		t.Error("a text of exactly the limit was cut")
	}
	if clipValue("  short ") != "short" {
		t.Error("the space around a text stayed")
	}
}
