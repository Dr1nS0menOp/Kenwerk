// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/labels"
	"github.com/kenwerk/kenwerk/internal/pending"
	"github.com/kenwerk/kenwerk/internal/plaintext"
)

// Who may change a rule that someone else holds (spec 121, PLT-082).
const (
	// ChangeOwnerOnly lets only the holder change the rule. Everyone else who manages automation may
	// switch it off, or take it over.
	ChangeOwnerOnly = "owner"
	// ChangeManagers lets anyone who manages automation there change the rule. A change by one who
	// does not hold it always leaves the rule off (D24): only the holder switches it on again.
	ChangeManagers = "managers"
)

// What the owner is told when a run fails (PLT-080).
const (
	// NoticeFirst tells the owner of the first failure after a run that went well.
	NoticeFirst = "first"
	// NoticeEvery tells the owner of every failure, at most once an hour.
	NoticeEvery = "every"
	// NoticeNever tells the owner nothing; the log of the rule still shows it.
	NoticeNever = "never"
)

const (
	maxDescriptionRunes = 1000
	maxRuleLabels       = 20
	maxTemplateKeyRunes = 40
)

// templateKey is what a template is called: letters and digits, starting with a letter, as the
// keys of the templates the screen offers are.
var templateKey = regexp.MustCompile(`^[a-z][A-Za-z0-9]*$`)

// detailChange is what a request changed of the details of a rule, for the audit events: the names
// of the fields, and the labels that were added and removed. Never the text of a description.
type detailChange struct {
	fields  []string
	added   []string
	removed []string
}

// none says whether the request changed nothing of the details.
func (c detailChange) none() bool { return len(c.fields) == 0 }

// has says whether a field changed.
func (c detailChange) has(field string) bool { return slices.Contains(c.fields, field) }

// applyDetails sets the details a request names on the rule and says what changed. A detail the
// request leaves out stays as it is, so a client that does not know them never wipes them. Who may
// change the rule and what failures tell the owner are the holder's: a caller that does not hold
// the rule checks holderDetailsDiffer first and refuses.
func (r *Rule) applyDetails(in Input) (detailChange, error) {
	var change detailChange
	if err := r.applyDescription(in, &change); err != nil {
		return change, err
	}
	if err := r.applyLabels(in, &change); err != nil {
		return change, err
	}
	if err := r.applyHolderDetails(in, &change); err != nil {
		return change, err
	}
	return change, nil
}

func (r *Rule) applyDescription(in Input, change *detailChange) error {
	if in.Description == nil {
		return nil
	}
	text := strings.TrimSpace(*in.Description)
	if utf8.RuneCountInString(text) > maxDescriptionRunes {
		return apperr.Invalid("A description has at most 1000 characters.")
	}
	// Lines and tabs stay: a description is written in a text area.
	if holdsUnsafeCharacter(text, "\n\r\t") {
		return apperr.Invalid("A description is plain text, without control characters.")
	}
	if text != r.Description {
		r.Description = text
		change.fields = append(change.fields, "description")
	}
	return nil
}

func (r *Rule) applyLabels(in Input, change *detailChange) error {
	if in.Labels == nil {
		return nil
	}
	cleaned, err := cleanRuleLabels(*in.Labels)
	if err != nil {
		return err
	}
	if slices.Equal(cleaned, r.Labels) {
		return nil
	}
	for _, label := range cleaned {
		if !slices.Contains(r.Labels, label) {
			change.added = append(change.added, label)
		}
	}
	for _, label := range r.Labels {
		if !slices.Contains(cleaned, label) {
			change.removed = append(change.removed, label)
		}
	}
	r.Labels = cleaned
	change.fields = append(change.fields, "labels")
	return nil
}

// applyHolderDetails sets who may change the rule and what failures tell the owner: the two that
// shape how the rule is run and looked after, so they belong to its holder.
func (r *Rule) applyHolderDetails(in Input, change *detailChange) error {
	if in.WhoMayChange != nil {
		if !slices.Contains([]string{ChangeOwnerOnly, ChangeManagers}, *in.WhoMayChange) {
			return apperr.Invalid("Choose who may change the rule: its owner, or everyone who manages automation.")
		}
		if *in.WhoMayChange != r.WhoMayChange {
			r.WhoMayChange = *in.WhoMayChange
			change.fields = append(change.fields, "who_may_change")
		}
	}
	if in.FailureNotice != nil {
		if !slices.Contains([]string{NoticeFirst, NoticeEvery, NoticeNever}, *in.FailureNotice) {
			return apperr.Invalid("Choose what a failure tells the owner: the first, every one, or none.")
		}
		if *in.FailureNotice != r.FailureNotice {
			r.FailureNotice = *in.FailureNotice
			change.fields = append(change.fields, "failure_notice")
		}
	}
	return nil
}

// holderDetailsDiffer says whether a request asks for another value of what only the holder
// chooses.
func (r Rule) holderDetailsDiffer(in Input) bool {
	return (in.WhoMayChange != nil && *in.WhoMayChange != r.WhoMayChange) ||
		(in.FailureNotice != nil && *in.FailureNotice != r.FailureNotice)
}

// cleanRuleLabels writes labels the one way a label is written, once each and in order, and
// refuses a list longer than a rule may have.
func cleanRuleLabels(raw []string) ([]string, error) {
	out := make([]string, 0, len(raw))
	for _, label := range raw {
		cleaned, err := labels.Clean(label)
		if err != nil {
			return nil, err
		}
		out = append(out, cleaned)
	}
	slices.Sort(out)
	out = slices.Compact(out)
	if len(out) > maxRuleLabels {
		return nil, apperr.Invalid("A rule has at most 20 labels.")
	}
	return out, nil
}

// cleanTemplateKey checks the name of the template a rule was made from. An empty key is none. A key
// that names no template of the catalogue is dropped and not kept: a request, a file of rules or a
// release that no longer has the template cannot make the badge and the audit log say a rule came from
// something that is not there.
func cleanTemplateKey(raw string) (string, error) {
	key := strings.TrimSpace(raw)
	if key == "" {
		return "", nil
	}
	if utf8.RuneCountInString(key) > maxTemplateKeyRunes || !templateKey.MatchString(key) {
		return "", apperr.Invalid("A template is named by letters and digits, at most 40.")
	}
	if _, known := templateByKey(key); !known {
		return "", nil
	}
	return key, nil
}

// cleanReason checks the reason a person gives for taking a rule over: it is needed, and it is one
// line of plain text of at most 500 characters, as the reason of an assistant is (pending.CleanReason),
// without control characters or characters that turn text around. The reason is shown in the audit
// log, so it must not be able to pass for something else there.
func cleanReason(raw string) (string, error) {
	reason, err := pending.CleanReason(raw)
	if err != nil || reason == "" || holdsUnsafeCharacter(reason, "") {
		return "", apperr.Invalid("Say why you take this rule over: one line of plain text, at most 500 characters.")
	}
	return reason, nil
}

// holdsUnsafeCharacter says whether text holds text that is not text: invalid UTF-8, a control
// character other than those in allowed, or a character that changes the direction text is read in.
func holdsUnsafeCharacter(text, allowed string) bool {
	if !utf8.ValidString(text) || plaintext.WithoutDirectionMarks(text) != text {
		return true
	}
	return strings.ContainsFunc(text, func(r rune) bool { return unicode.IsControl(r) && !strings.ContainsRune(allowed, r) })
}

// mayBeChangedByManagers says whether someone who does not hold the rule may still change it: its
// holder let everyone who manages automation do so (PLT-082).
func (r Rule) mayBeChangedByManagers() bool { return r.WhoMayChange == ChangeManagers }
