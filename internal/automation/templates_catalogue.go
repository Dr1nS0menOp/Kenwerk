// SPDX-License-Identifier: Apache-2.0

package automation

import "github.com/google/uuid"

// The templates themselves (spec 127, part 3). Each is made from the triggers, conditions and steps
// of the engine and from nothing else; templates_test.go proves that every one is a rule once its
// choices are made. A choice names the one field it fills, in a function of its own below.

const (
	// maxChoiceTextRunes bounds a text choice: a label or a word.
	maxChoiceTextRunes = 200
	// maxAddressRunes bounds the web address of a step that calls another system.
	maxAddressRunes = 500
	// maxChoiceDays is as far as a number of days a choice may name: ten years, as maxReviewDays.
	maxChoiceDays = maxReviewDays
	// ownerSilenceDays is a year: how long a page may stand unchanged before the first templates speak of it.
	ownerSilenceDays = 365
	// reviewHalfYearDays is half a year, how far ahead a new page is reviewed.
	reviewHalfYearDays = 180
)

func textChoice(name, about string, fill func(d *Definition, text string)) Slot {
	return Slot{Name: name, Kind: SlotText, About: about, maxRunes: maxChoiceTextRunes, fill: func(d *Definition, v choiceValue) { fill(d, v.text) }}
}

// labelChoice is a choice of a label of a page. fill receives it already written as labels.Clean writes it.
func labelChoice(name string, fill func(d *Definition, label string)) Slot {
	return Slot{Name: name, Kind: SlotLabel, About: "label", maxRunes: maxChoiceTextRunes, fill: func(d *Definition, v choiceValue) { fill(d, v.text) }}
}

func optionalText(name, about string, fill func(d *Definition, text string)) Slot {
	s := textChoice(name, about, fill)
	s.Optional = true
	return s
}

func webAddressChoice(fill func(d *Definition, address string)) Slot {
	s := textChoice("address", "address", fill)
	s.maxRunes = maxAddressRunes
	return s
}

func idChoice(name, about string, fill func(d *Definition, id *uuid.UUID)) Slot {
	return Slot{Name: name, Kind: SlotID, About: about, fill: func(d *Definition, v choiceValue) {
		id := v.id
		fill(d, &id)
	}}
}

func idsChoice(name, about string, fill func(d *Definition, ids []uuid.UUID)) Slot {
	return Slot{Name: name, Kind: SlotIDs, About: about, fill: func(d *Definition, v choiceValue) { fill(d, v.ids) }}
}

func daysChoice(name, about string, fill func(d *Definition, days int)) Slot {
	return Slot{Name: name, Kind: SlotDays, About: about, Optional: true, fill: func(d *Definition, v choiceValue) { fill(d, v.days) }}
}

func eventRule(kind string, actions ...Action) Definition {
	return Definition{Trigger: Trigger{Kind: kind}, Actions: actions}
}

func scheduleRule(period, at string, actions ...Action) Definition {
	return Definition{Trigger: Trigger{Kind: TriggerSchedule, Every: period, At: at}, Actions: actions}
}

func (d Definition) when(c Condition) Definition {
	d.Conditions = &c
	return d
}

func notifyOwner(text string) Action { return Action{Type: ActNotify, To: ToOwner, Text: text} }

// needs marks a template that only an installation with the capability can use.
func (t Template) needs(capability string) Template {
	t.Needs = capability
	return t
}

// groupOfStep is the choice of the group the first step tells.
func groupOfStep() Slot {
	return idChoice("group", "group", func(d *Definition, id *uuid.UUID) { d.Actions[0].TargetID = id })
}

// pageTemplateOfStep is the choice of the template the first step makes a page from.
func pageTemplateOfStep() Slot {
	return idChoice("template", "template", func(d *Definition, id *uuid.UUID) { d.Actions[0].TargetID = id })
}

// forEachOf is a For each step over a set, doing the steps inside it on each page.
func forEachOf(set Set, steps ...Action) Action {
	return Action{Type: ActForEach, Set: &set, Steps: steps}
}

// ruleTemplates is the catalogue: logically constant data, in the order each section lists it.
var ruleTemplates = []Template{
	// Keep order
	{Key: "remindOwner", Section: SectionOrder, Title: "Remind the owner of pages not updated for a year",
		Description: "Every week, tells the owner of each page that has not changed for a year.",
		build: func() Definition {
			return scheduleRule(EveryWeek, "09:00", Action{Type: ActFind, OlderDays: ownerSilenceDays},
				notifyOwner("{found.title} has not changed for a year."))
		}},
	{Key: "labelNew", Section: SectionOrder, Title: "Label new pages", Description: "Puts the label new on every page that is published.",
		build: func() Definition { return eventRule("page.published", Action{Type: ActAddLabel, Label: "new"}) }},
	{Key: "askReview", Section: SectionOrder, Title: "Ask for review when a status changes",
		Description: "Tells the owner when the status of a page changes.",
		build:       func() Definition { return eventRule("page.status_changed", notifyOwner("Please review {page.title}.")) }},
	{Key: "archiveInactive", Section: SectionOrder, Title: "Archive pages that have not been active for a chosen time",
		Description: "Every week, archives pages that have not changed for a year. You choose how long.",
		Slots:       []Slot{daysChoice("days", "days", func(d *Definition, days int) { d.Actions[0].OlderDays = days })},
		build: func() Definition {
			return scheduleRule(EveryWeek, "09:00", Action{Type: ActFind, OlderDays: ownerSilenceDays}, Action{Type: ActArchive})
		}},
	{Key: "replaceLabel", Section: SectionOrder, Title: "Replace one label by another",
		Description: "Every week, finds pages with one label and gives them another. You choose both labels.",
		Slots: []Slot{
			labelChoice("from", func(d *Definition, label string) { d.Actions[0].Label, d.Actions[1].Label = label, label }),
			labelChoice("to", func(d *Definition, label string) { d.Actions[2].Label = label }),
		},
		build: func() Definition {
			return scheduleRule(EveryWeek, "09:00", Action{Type: ActFind}, Action{Type: ActDropLabel}, Action{Type: ActAddLabel})
		}},
	{Key: "archiveLabelled", Section: SectionOrder, Place: ForSpace, Title: "Archive the pages labelled archive",
		Description: "Every night, archives every page of the space that someone labelled archive.",
		build: func() Definition {
			scope := Set{Kind: SetScope, Of: ScopeCriteria, Criteria: []Criterion{{Kind: CritLabel, Value: "archive"}}}
			return scheduleRule(EveryDay, "02:00", forEachOf(scope, Action{Type: ActArchive}))
		}},
	{Key: "reviewOnPublish", Section: SectionOrder, Title: "Set a review date on every new page",
		Description: "Sets the next review of every page that is published to half a year ahead.",
		build: func() Definition {
			return eventRule("page.published", Action{Type: ActSetReview, Mode: ModeSet, Days: reviewHalfYearDays})
		}},
	{Key: "markOutdated", Section: SectionOrder, Title: "Mark pages nobody touched for a year as outdated",
		Description: "Every week, gives pages that have not been active for 12 months the status Outdated, and tells their owners.",
		build: func() Definition {
			return scheduleRule(EveryWeek, "09:00", forEachOf(Set{Kind: SetInactive, Months: 12},
				Action{Type: ActStatus, Text: "Outdated"}, notifyOwner("{page.title} was marked as outdated.")))
		}},
	{Key: "labelMeetingNotes", Section: SectionOrder, Title: "Label pages that are meeting notes",
		Description: "Puts the label meeting-notes on every page that is published with a word of your choice in its title.",
		Slots:       []Slot{optionalText("word", "word", func(d *Definition, word string) { d.Conditions.Value = word })},
		build: func() Definition {
			return eventRule("page.published", Action{Type: ActAddLabel, Label: "meeting-notes"}).when(Condition{Kind: CondTitle, Value: "meeting"})
		}},
	{Key: "fileMeetingNotes", Section: SectionOrder, Title: "Move new meeting notes under one page",
		Description: "Moves each published page that has the label meeting-notes below the page you choose.",
		Slots:       []Slot{idChoice("page", "page", func(d *Definition, id *uuid.UUID) { d.Actions[0].ParentID = id })},
		build: func() Definition {
			return eventRule("page.published", Action{Type: ActMove}).when(Condition{Kind: CondLabel, Value: "meeting-notes"})
		}},
	{Key: "closeCommentsArchived", Section: SectionOrder, Title: "Close the comments of a page when it is archived",
		Description: "When a page is archived, closes its comments.",
		build:       func() Definition { return eventRule("page.archived", Action{Type: ActCommentsClosed, Mode: ModeClose}) }},

	// Work together
	{Key: "newOwner", Section: SectionTogether, Title: "Give pages a new owner when their owner is disabled",
		Description: "Every day, goes through the pages whose owner is disabled. You choose the new owner.",
		Slots:       []Slot{idChoice("owner", "person", func(d *Definition, id *uuid.UUID) { d.Actions[0].Steps[0].TargetID = id })},
		build: func() Definition {
			return scheduleRule(EveryDay, "09:00", forEachOf(Set{Kind: SetOwnerDisabled}, Action{Type: ActOwner}))
		}},
	{Key: "ownerOnMove", Section: SectionTogether, Title: "Change the owner of a page that is moved",
		Description: "When a page is moved, makes someone else its owner. You choose who.",
		Slots:       []Slot{idChoice("owner", "person", func(d *Definition, id *uuid.UUID) { d.Actions[0].TargetID = id })},
		build:       func() Definition { return eventRule("page.moved", Action{Type: ActOwner}) }},
	{Key: "labelByPeople", Section: SectionTogether, Title: "Label the pages that chosen people publish",
		Description: "Adds a label to pages published by the people you choose. You choose the people and the label.",
		Slots: []Slot{
			idsChoice("people", "people", func(d *Definition, ids []uuid.UUID) { d.Conditions.People = ids }),
			labelChoice("label", func(d *Definition, label string) { d.Actions[0].Label = label }),
		},
		build: func() Definition {
			return eventRule("page.published", Action{Type: ActAddLabel}).when(Condition{Kind: CondPerson, Who: WhoAuthor})
		}},
	{Key: "approvalOnLabel", Section: SectionTogether, Title: "Ask for approval when a page is labelled needs-approval",
		Description: "When a page gets the label needs-approval, asks the approvers of the space to look at it.",
		build: func() Definition {
			return eventRule("page.labelled", Action{Type: ActAskApproval, Text: "{page.title} is waiting for your approval."}).
				when(Condition{Kind: CondLabel, Value: "needs-approval"})
		}},
	{Key: "watchBranch", Section: SectionTogether, Title: "Make a person watch every new page below a page",
		Description: "When a page is published below the page you choose, makes the person you choose watch it.",
		Slots: []Slot{
			idChoice("page", "page", func(d *Definition, id *uuid.UUID) { d.Conditions.Value = id.String() }),
			idChoice("person", "person", func(d *Definition, id *uuid.UUID) { d.Actions[0].TargetID = id }),
		},
		build: func() Definition {
			return eventRule("page.published", Action{Type: ActWatch, To: ToUser}).when(Condition{Kind: CondBelow})
		}},
	{Key: "checklistOnRequirements", Section: SectionTogether, Title: "Add a checklist to new requirements pages",
		Description: "Adds a comment with a short checklist to each page published with the label requirements.",
		build: func() Definition {
			return eventRule("page.published", Action{Type: ActComment,
				Text: "Before this goes further: can each requirement be tested, does each have an owner, and is each one clear?"}).
				when(Condition{Kind: CondLabel, Value: "requirements"})
		}},

	{Key: "weeklyMeetingPage", Section: SectionTogether, Place: ForSpace, Title: "Start a page for the weekly meeting",
		Description: "Every week at 08:00, makes a page for the meeting from the template you choose, with the day in its title.",
		Slots:       []Slot{pageTemplateOfStep()},
		build: func() Definition {
			return scheduleRule(EveryWeek, "08:00", Action{Type: ActTemplate, Title: "Team meeting {run.date}"})
		}},
	{Key: "reviewDueTask", Section: SectionTogether, Title: "Give the owner a task when a page is due for review",
		Description: "When the review date of a page arrives, gives its owner a task on the page.",
		build: func() Definition {
			return eventRule(TriggerReviewDue, Action{Type: ActTask, To: ToOwner, Text: "Review {page.title}"})
		}},

	// Keep people informed
	{Key: "tellOnPost", Section: SectionInformed, Title: "Tell the owner about a new blog post",
		Description: "Tells the owner when a blog post is published.",
		build:       func() Definition { return eventRule("blog.published", notifyOwner("New blog post: {page.title}")) }},
	{Key: "manyComments", Section: SectionInformed, Title: "Tell the owner about new comments",
		Description: "Tells the owner when a page gets a comment.",
		build:       func() Definition { return eventRule("page.commented", notifyOwner("{page.title} has a new comment.")) }},
	{Key: "tellOwnerDeleted", Section: SectionInformed, Title: "Tell the owner when their page is deleted",
		Description: "Tells the owner of a page when someone moves it to the trash.",
		build: func() Definition {
			return eventRule("page.deleted", notifyOwner("{page.title} went to the trash."))
		}},
	{Key: "tellOwnerArchived", Section: SectionInformed, Title: "Tell the owner when their page is archived",
		Description: "Tells the owner of a page when someone archives it.",
		build:       func() Definition { return eventRule("page.archived", notifyOwner("{page.title} was archived.")) }},
	{Key: "readyForReview", Section: SectionInformed, Title: "Tell a group when a page is ready for review",
		Description: "When the status of a page becomes Ready for review, tells the group you choose.",
		Slots:       []Slot{idChoice("group", "group", func(d *Definition, id *uuid.UUID) { d.Actions[0].TargetID = id })},
		build: func() Definition {
			return eventRule("page.status_changed", Action{Type: ActNotify, To: ToGroup, Text: "{page.title} is ready for review."}).
				when(Condition{Kind: CondStatus, Value: "Ready for review"})
		}},
	{Key: "openTasksWeekly", Section: SectionInformed, Title: "Remind owners of pages with open tasks",
		Description: "Every week, tells the owner of each page that still holds open tasks.",
		build: func() Definition {
			return scheduleRule(EveryWeek, "09:00", forEachOf(Set{Kind: SetWithTasks}, notifyOwner("{page.title} still has open tasks.")))
		}},

	{Key: "welcomeMember", Section: SectionInformed, Place: ForInstance, Title: "Welcome a person who joins a group",
		Description: "When a person is added to the group you choose, sends that person a welcome.",
		Slots:       []Slot{idChoice("group", "group", func(d *Definition, id *uuid.UUID) { d.Conditions.Value = id.String() })},
		build: func() Definition {
			return eventRule("group.member_added", Action{Type: ActNotify, To: ToPerson, Text: "Welcome, {person.name}."}).
				when(Condition{Kind: CondGroupIs})
		}},
	{Key: "mailSpaceArchived", Section: SectionInformed, Title: "Mail a group when a space is archived",
		Description: "When a space is archived, sends an e-mail to the group you choose.",
		Slots:       []Slot{groupOfStep()},
		build: func() Definition {
			return eventRule("space.archived", Action{Type: ActMail, To: ToGroup, Text: "{space.name} was archived."})
		}},

	// Other tools
	{Key: "sendPublished", Section: SectionTools, Title: "Send every published page to another system",
		Description: "When a page is published, sends its title and link to the web address you choose.",
		Slots:       []Slot{webAddressChoice(func(d *Definition, address string) { d.Actions[0].Address = address })},
		build: func() Definition {
			return eventRule("page.published", Action{Type: ActWebhook, Body: `{"title": "{page.title}", "url": "{page.url}"}`})
		}},
	{Key: "chatOnBranch", Section: SectionTools, Title: "Post to a chat room when a page below a page changes",
		Description: "When a page below the page you choose is edited, posts a line to the chat room you choose.",
		Slots: []Slot{
			idChoice("page", "page", func(d *Definition, id *uuid.UUID) { d.Conditions.Value = id.String() }),
			webAddressChoice(func(d *Definition, address string) { d.Actions[0].Address = address }),
		},
		build: func() Definition {
			return eventRule("page.edited", Action{Type: ActChat, Text: "{page.title} changed: {page.url}"}).when(Condition{Kind: CondBelow})
		}},
	{Key: "incomingNotice", Section: SectionTools, Title: "Tell a group when another system calls",
		Description: "When another system calls the address of the rule, tells the group you choose the summary it sent.",
		Slots:       []Slot{groupOfStep()},
		build: func() Definition {
			d := eventRule(TriggerIncoming, Action{Type: ActNotify, To: ToGroup, Text: "{hook.summary}"})
			d.Trigger.Fields = []BodyField{{Name: "summary", Path: "/summary"}}
			return d
		}},
	{Key: "sendToChatByHand", Section: SectionTools, Title: "Let readers send a page to a chat room",
		Description: "Adds a manual run to every page that posts the title and link of the page to the chat room you choose.",
		Slots:       []Slot{webAddressChoice(func(d *Definition, address string) { d.Actions[0].Address = address })},
		build: func() Definition {
			return eventRule(TriggerManual, Action{Type: ActChat, Text: "{page.title}: {page.url}"})
		}},
	{Key: "newDatabaseNote", Section: SectionTools, Title: "Ask for a description of every new database",
		Description: "Adds a comment to each new database that asks what each column holds.",
		build: func() Definition {
			return eventRule("database.created", Action{Type: ActComment, Text: "Say what each column holds."})
		}},

	// Care and safety
	{Key: "restrictOnMove", Section: SectionCare, Title: "Change who may see a page that is moved",
		Description: "When a page is moved, restricts who may see it. You choose the group.",
		Slots:       []Slot{idChoice("group", "group", func(d *Definition, id *uuid.UUID) { d.Actions[0].TargetID = id })},
		build:       func() Definition { return eventRule("page.moved", Action{Type: ActRestrict, Restricted: "view"}) }},
	{Key: "restrictConfidential", Section: SectionCare, Title: "Restrict a page labelled confidential",
		Description: "When a page gets the label confidential, restricts viewing to the group you choose and tells the owner.",
		Slots:       []Slot{idChoice("group", "group", func(d *Definition, id *uuid.UUID) { d.Actions[0].TargetID = id })},
		build: func() Definition {
			return eventRule("page.labelled", Action{Type: ActRestrict, Restricted: "view"}, notifyOwner("{page.title} is now restricted.")).
				when(Condition{Kind: CondLabel, Value: "confidential"})
		}},
	{Key: "guestEditTellsOwner", Section: SectionCare, Title: "Tell the owner when a guest changes a page",
		Description: "When a person of the group you choose edits a page, tells the owner.",
		Slots:       []Slot{idChoice("group", "group", func(d *Definition, id *uuid.UUID) { d.Conditions.Groups = []uuid.UUID{*id} })},
		build: func() Definition {
			return eventRule("page.edited", notifyOwner("{page.title} was changed by a guest.")).when(Condition{Kind: CondPerson, Who: WhoEditor})
		}},
	Template{Key: "refusedFileAlert", Section: SectionCare, Title: "Tell a group when the virus scanner refuses a file",
		Description: "When the virus scanner refuses a file, tells the group you choose which page it was on.",
		Slots:       []Slot{groupOfStep()},
		build: func() Definition {
			return eventRule(TriggerScanRejected, Action{Type: ActNotify, To: ToGroup, Text: "A file on {page.title} was refused by the virus scanner."})
		}}.needs(needVirusScanner),
	{Key: "starterPagesInNewSpace", Section: SectionCare, Place: ForInstance, Title: "Put a starting page into every new space",
		Description: "When a space is made, adds a page from the template you choose. The person who holds the rule must be allowed to make pages there.",
		Slots:       []Slot{pageTemplateOfStep()},
		build: func() Definition {
			return eventRule("space.created", Action{Type: ActTemplate, Mode: ModeTriggerSpace, Title: "Start here"})
		}},
}
