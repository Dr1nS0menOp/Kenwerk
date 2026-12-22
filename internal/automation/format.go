// SPDX-License-Identifier: Apache-2.0

package automation

import "slices"

// The format of a rule (spec 091, "The format of a rule"; spec 121, D21 and D33). During a
// rolling upgrade a node of the previous release reads the same rows: it drops every field it
// does not know, and judges an unknown kind as a problem, so it never runs a rule it does not
// understand. A rule therefore stays in format 1 whenever it can, and a definition that uses a
// kind of a newer format is saved only once no node of an older release runs.

const (
	formatOne = 1
	// formatThree is the format of wave AT2 (spec 127).
	formatThree = 3
	// formatNewest is the newest format this release knows. An import that says it is newer is
	// refused whole, rather than read with parts left out.
	formatNewest = formatThree
	// hookFieldsFormat is the format that brought the fields of the body of an incoming call
	// (spec 121, wave AU9), the same release as format 2 (D35).
	hookFieldsFormat = 2
)

// actionFormats and conditionFormats name, for each kind that format 1 did not have, the format
// that brought it. A wave that adds a kind adds its line here, with the format of the release it
// lands in (D35); TestEveryNewKindHasAFormatAboveOne fails until it does.
var (
	actionFormats = map[string]int{ActForEach: 2, ActRename: 2, ActUnarchive: 2, ActSetReview: 2, ActAskApproval: 2,
		ActCommentsClosed: 2}
	conditionFormats = map[string]int{CondCompare: 2, CondPage: 2, CondPerson: 2, CondQuery: 2, CondGroupIs: formatThree}
	// triggerFormats does the same for the triggers that format 1 did not know (spec 121, PLT-059,
	// PLT-060): a node of the previous release reads their kind as unknown, so it runs nothing.
	triggerFormats = map[string]int{
		"database.created": 2, "folder.created": 2, "task.reopened": 2, "task.changed": 2,
		"attachment.added_page": 2, "attachment.added_post": 2, "attachment.removed_page": 2, "attachment.removed_post": 2,
		TriggerReviewDue: formatThree, TriggerScanRejected: formatThree,
	}
)

// partsOfFormatThree says whether an action uses a part that came with format 3 and is not a
// kind of its own. A node of the previous release drops the field or reads the word as unknown.
func (a Action) partsOfFormatThree() bool {
	return a.To == ToPerson || a.Type == ActTemplate && a.Mode == ModeTriggerSpace ||
		slices.Contains(a.usedValues(), valueRunDate)
}

// Format works out the format of a definition from what it uses. It is never taken from a
// client: a client that said format 1 for a For each step would get past the hold.
func (d Definition) Format() int {
	format := max(formatOne, triggerFormats[d.Trigger.Kind])
	if len(d.Trigger.Fields) > 0 {
		// The previous release would drop the fields of the body when it saves the rule (D175).
		format = max(format, hookFieldsFormat)
	}
	d.walkSteps(func(at stepAt) {
		format = max(format, actionFormats[at.action.Type])
		if at.action.partsOfFormatThree() {
			format = max(format, formatThree)
		}
	})
	d.walkConditions(func(c Condition) { format = max(format, conditionFormats[c.Kind]) })
	if d.tellsWithoutAPage() {
		format = max(format, formatThree)
	}
	return format
}
