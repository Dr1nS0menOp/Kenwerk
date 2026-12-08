// SPDX-License-Identifier: Apache-2.0

package exchange

import (
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/document"
)

// The tables CI1b reads on top of those of CI1 (spec 119, D26). Each is read defensively: it comes
// from an archive that nobody here vouches for.
const (
	tableProperties  = "contentproperties"
	tableLinks       = "links"
	tableInlineTasks = "AO_BAF3AA_AOINLINE_TASK"

	// maxExtraRows is how many rows of one of these tables are kept; the rest are counted.
	maxExtraRows = 500_000
	// maxDirectoryRows is how many rows of user_mapping are kept. A row holds up to four names of
	// 200 bytes, so the directory stays within about 100 MB.
	maxDirectoryRows = 100_000
	// maxCellBytes is how long a value of one of these tables may be, in bytes.
	maxCellBytes = 1000
	// maxCountedKeys is how many different names a count of the report holds; every other name
	// is counted as "other", so a crafted backup cannot grow the stored report.
	maxCountedKeys = 100
	maxEmojiCode   = 64
	otherName      = "other"
)

// The names of the properties of a page that Kenwerk has an equal for.
const (
	propertyEmoji      = "titleEmoji"
	propertyAppearance = "contentAppearance"
	propertyPublished  = "content-appearance-published"
	appearanceWide     = "full-width"
)

// cfLook is how a page looks, as the content properties of the page say (spec 009).
type cfLook struct {
	emoji string
	// appearance is what contentAppearance says, published what the published form says; the
	// published one wins.
	appearance, published string
}

func (l cfLook) fullWidth() bool {
	if l.published != "" {
		return l.published == appearanceWide
	}
	return l.appearance == appearanceWide
}

// cfInlineTask is what the table of the task add-on says of one task of a page.
type cfInlineTask struct {
	assignee string
	due      string
	checked  bool
}

// cfTaskKey names a task: the page it is on and its number there.
type cfTaskKey struct{ page, task int64 }

// ConfluenceLinks counts the links of the pages of the space (D26): counts only.
type ConfluenceLinks struct {
	// Checked are the links to a page of this space, Missing those among them that point to a page
	// that does not come along, OtherSpace the links to another space, which are no problem.
	Checked    int `json:"checked"`
	Missing    int `json:"missing"`
	OtherSpace int `json:"other_space"`
}

// cfExtras is what the tables of CI1b gave.
type cfExtras struct {
	looks      map[int64]cfLook
	properties map[string]int
	inline     map[cfTaskKey]cfInlineTask
	links      ConfluenceLinks
	titles     map[string]bool
	rows       map[string]int
	// skipped counts the rows of a table that could not be read, over those past its limit.
	skipped, over map[string]int
}

func newExtras() cfExtras {
	return cfExtras{looks: map[int64]cfLook{}, properties: map[string]int{}, inline: map[cfTaskKey]cfInlineTask{},
		rows: map[string]int{}, skipped: map[string]int{}, over: map[string]int{}}
}

// room says whether a table may keep one more row, and counts the row as over the limit when it
// may not.
func (e *cfExtras) room(table string, limit int) bool {
	if e.rows[table] >= limit {
		e.over[table]++
		return false
	}
	e.rows[table]++
	return true
}

// cell cuts a value of these tables to a length the import works with, at a character boundary,
// and copies it, so that a value kept does not hold the row it came from.
func cell(s string) string {
	if len(s) > maxCellBytes {
		s = s[:maxCellBytes]
	}
	return strings.Clone(strings.ToValidUTF8(s, ""))
}

// digitRun is a long number in the name of a property, such as an id.
var digitRun = regexp.MustCompile(`[0-9]{6,}`)

// technicalName is a name from the archive as a report may count by it: short, and made of the
// characters of a technical name, else "other" (spec 119, D29).
func technicalName(raw string, longest int) string {
	name := strings.TrimSpace(raw)
	if name == "" || len(name) > longest || strings.Trim(name, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._:#-") != "" {
		return otherName
	}
	return strings.Clone(name)
}

// countName adds one to a name in a count that holds at most maxCountedKeys names.
func countName(counts map[string]int, name string) {
	if _, known := counts[name]; !known && len(counts) >= maxCountedKeys {
		name = otherName
	}
	counts[name]++
}

// sumOf is the total of a count by name.
func sumOf(counts map[string]int) int {
	total := 0
	for _, n := range counts {
		total += n
	}
	return total
}

// addCounts adds the counts of one text to the counts of the space, with the same cap on names.
func addCounts(into, from map[string]int) {
	for name, n := range from {
		if _, known := into[name]; !known && len(into) >= maxCountedKeys {
			name = otherName
		}
		into[name] += n
	}
}

func (x *cfIndex) readProperty(r tableRow) error {
	if !x.extras.room(tableProperties, maxExtraRows) {
		return nil
	}
	name := strings.TrimSpace(cell(r.text("propertyname")))
	countName(x.extras.properties, technicalName(digitRun.ReplaceAllString(name, "#"), maxReportKey))
	page, ok := r.number("contentid")
	if !ok {
		return nil
	}
	look := x.extras.looks[page]
	value := strings.TrimSpace(cell(r.text("stringval")))
	switch name {
	case propertyEmoji:
		look.emoji = emojiOf(value)
	case propertyAppearance:
		look.appearance = value
	case propertyPublished:
		look.published = value
	default:
		return nil
	}
	x.extras.looks[page] = look
	return nil
}

// hexCode is how Confluence writes an emoji as numbers: one code, or several joined by dashes.
var hexCode = regexp.MustCompile(`^[0-9a-fA-F]{2,8}(-[0-9a-fA-F]{2,8}){0,7}$`)

// emojiOf is the emoji a property holds: the character itself, or the character of its code.
// Whatever it is, the page checks it again before it is kept.
func emojiOf(value string) string {
	if len(value) > maxEmojiCode {
		return ""
	}
	if !hexCode.MatchString(value) {
		return value
	}
	var out strings.Builder
	for _, part := range strings.Split(value, "-") {
		code, err := strconv.ParseUint(part, 16, 32)
		if err != nil || code > 0x10FFFF {
			return ""
		}
		out.WriteRune(rune(code))
	}
	return out.String()
}

func (x *cfIndex) readLink(r tableRow) error {
	if !x.extras.room(tableLinks, maxExtraRows) {
		return nil
	}
	from, ok := r.number("contentid")
	if !ok {
		x.extras.skipped[tableLinks]++
		return nil
	}
	if it := x.items[from]; it == nil || it.previous != 0 || !it.kind.holdsPage() {
		return nil
	}
	space := strings.TrimSpace(cell(r.text("destspacekey")))
	if space != "" && !strings.EqualFold(space, x.space.key) {
		x.extras.links.OtherSpace++
		return nil
	}
	x.extras.links.Checked++
	if !x.hasTitle(cell(r.text("destpagetitle"))) {
		x.extras.links.Missing++
	}
	return nil
}

// hasTitle says whether a page or a post of the space has this title, as a link finds it (D26).
func (x *cfIndex) hasTitle(title string) bool {
	if x.extras.titles == nil {
		x.extras.titles = make(map[string]bool, len(x.items))
		for _, it := range x.items {
			if it.previous == 0 && it.kind.holdsPage() {
				x.extras.titles[strings.ToLower(strings.TrimSpace(it.title))] = true
			}
		}
	}
	return x.extras.titles[strings.ToLower(strings.TrimSpace(title))]
}

// The years between which the date of a task is believed.
const (
	firstTaskYear = 1990
	lastTaskYear  = 2100
)

// dayOf is the day a date of a text names: its first ten characters when they are a day between
// the years a date is believed. A date in a text can be a year in the far past, which is no date.
func dayOf(raw string) (string, bool) {
	if len(raw) < len(time.DateOnly) {
		return "", false
	}
	day, err := time.Parse(time.DateOnly, raw[:len(time.DateOnly)])
	if err != nil || day.Year() < firstTaskYear || day.Year() > lastTaskYear {
		return "", false
	}
	return day.Format(time.DateOnly), true
}

// taskExtra is what the table of the task add-on adds to a task of a text (D26).
type taskExtra struct {
	person    uuid.UUID
	hasPerson bool
	due       string
	checked   bool
}

// taskExtra finds the row of the add-on for the task with this number on a page.
func (p *cfPlanner) taskExtra(page *cfItem, number string) (taskExtra, bool) {
	n, err := strconv.ParseInt(strings.TrimSpace(number), 10, 64)
	if err != nil {
		return taskExtra{}, false
	}
	row, ok := p.x.extras.inline[cfTaskKey{page: page.id, task: n}]
	if !ok {
		return taskExtra{}, false
	}
	out := taskExtra{due: row.due, checked: row.checked}
	if row.assignee != "" {
		p.mentioned(row.assignee, "")
		out.person, out.hasPerson = p.person(row.assignee, "")
	}
	return out, true
}

// fillTask puts the person and the date of a task into its line when the text holds none, so a
// task that its text names without them still has an assignee and a date (D26). The content
// starts with a paragraph.
func fillTask(content []document.Node, extra taskExtra) []document.Node {
	line := &content[0]
	hasPerson, hasDate := false, false
	document.Walk(*line, func(n document.Node) {
		hasPerson = hasPerson || n.Type == document.TypeMention
		hasDate = hasDate || n.Type == document.TypeDate
	})
	if extra.hasPerson && !hasPerson {
		appendInline(line, document.Node{Type: document.TypeMention, Attrs: map[string]any{"id": extra.person.String()}})
	}
	if extra.due != "" && !hasDate {
		appendInline(line, document.Node{Type: document.TypeDate, Attrs: map[string]any{"value": extra.due}})
	}
	return content
}

// appendInline puts a node at the end of a line, after a space unless the line is empty.
func appendInline(line *document.Node, n document.Node) {
	if len(line.Content) > 0 {
		line.Content = append(line.Content, document.Node{Type: document.TypeText, Text: " "})
	}
	line.Content = append(line.Content, n)
}

func (x *cfIndex) readInlineTask(r tableRow) error {
	if !x.extras.room(tableInlineTasks, maxExtraRows) {
		return nil
	}
	page, okPage := r.number("content_id")
	task, okTask := r.number("id")
	if !okPage || !okTask {
		x.extras.skipped[tableInlineTasks]++
		return nil
	}
	row := cfInlineTask{assignee: x.who(r, "assignee_user_key"),
		checked: strings.EqualFold(strings.TrimSpace(cell(r.text("task_status"))), "CHECKED")}
	if due, ok := r.moment("due_date"); ok && due.Year() >= firstTaskYear && due.Year() <= lastTaskYear {
		row.due = due.Format(time.DateOnly)
	}
	x.extras.inline[cfTaskKey{page: page, task: task}] = row
	return nil
}
