// SPDX-License-Identifier: Apache-2.0

package exchange

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/attachments"
	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/labels"
	"github.com/kenwerk/kenwerk/internal/pages"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// Limits of what one page brings (spec 119).
const (
	// maxVersionBytes is what all versions of one page may take together; older versions past
	// it stay out, so one page with a long history cannot fill the memory of the job.
	maxVersionBytes = 128 << 20
	untitled        = "Untitled"
	// placeholderNote is the text of a page made for a folder or another kind of content that
	// held pages.
	placeholderNote = "In Confluence, this was a %s. Only its title and the pages below it come along."
	// databaseNote is the text of the page that stands for a database, whose rows are not in a
	// space backup; appNote that of a page that stands for content of an app, named by its key.
	databaseNote = "In Confluence, this was a database. Its rows are not in the backup, so only its title and the pages below it come along."
	// databaseSiteNote is the same for a database read from a site, whose rows come in a later release.
	databaseSiteNote = "In Confluence, this was a database. Its rows do not come along yet, so only its title and the pages below it come along."
	appNote          = "In Confluence, this was content of the app %s. It is not in the backup in a form that can be read here, so only its title and the pages below it come along."
	// emptyComment stands for a comment that holds nothing a comment can hold, such as a drawing.
	emptyComment = "(This comment held nothing that can be shown here.)"
)

// placeholderText is what a page says that stands for content this import does not read: a
// database, content of an app, or another kind of content that held pages (D25).
func placeholderText(it *cfItem) string {
	switch it.placeholder {
	case "database":
		if it.fromSite {
			return databaseSiteNote
		}
		return databaseNote
	case "custom":
		return fmt.Sprintf(appNote, it.plugin)
	}
	return fmt.Sprintf(placeholderNote, it.placeholder)
}

// sourceKey names a row of the backup in import_sources: its kind and its id.
func sourceKey(kind cfKind, id int64) string {
	switch kind {
	case cfComment:
		return fmt.Sprintf("comment:%d", id)
	case cfFile:
		return fmt.Sprintf("file:%d", id)
	}
	return fmt.Sprintf("page:%d", id)
}

// treeOrder puts every page after its parent, siblings in their order. A post, a page whose
// parent does not come along, and a page in a loop of parents go to the top; their parent is
// cleared, so the tree here holds no loop.
func treeOrder(list []*cfItem) (ordered []*cfItem, orphans, loops int) {
	roots, children, orphans := treeOf(list)
	walk := treeWalk{children: children, visited: make(map[int64]bool, len(list))}
	for _, it := range roots {
		walk.visit(it)
	}
	// What is left sits in a loop: each loop is broken at its lowest id.
	rest := make([]*cfItem, 0)
	for _, it := range list {
		if !walk.visited[it.id] {
			rest = append(rest, it)
		}
	}
	sort.Slice(rest, func(i, j int) bool { return rest[i].id < rest[j].id })
	for _, it := range rest {
		if walk.visited[it.id] {
			continue
		}
		it.parent = 0
		loops++
		walk.visit(it)
	}
	return walk.ordered, orphans, loops
}

// treeOf splits the pages into those at the top and the children of each page, each list in
// the order of its siblings. A page whose parent does not come along goes to the top.
func treeOf(list []*cfItem) (roots []*cfItem, children map[int64][]*cfItem, orphans int) {
	byID := make(map[int64]*cfItem, len(list))
	for _, it := range list {
		byID[it.id] = it
	}
	children = map[int64][]*cfItem{}
	for _, it := range list {
		switch {
		case it.kind == cfPost || it.parent == 0:
			it.parent = 0
			roots = append(roots, it)
		case byID[it.parent] == nil:
			it.parent = 0
			orphans++
			roots = append(roots, it)
		default:
			children[it.parent] = append(children[it.parent], it)
		}
	}
	sortSiblings(roots)
	for _, l := range children {
		sortSiblings(l)
	}
	return roots, children, orphans
}

func sortSiblings(l []*cfItem) {
	sort.SliceStable(l, func(i, j int) bool {
		if l[i].position != l[j].position {
			return l[i].position < l[j].position
		}
		return l[i].id < l[j].id
	})
}

// treeWalk visits a tree depth first, each page once, without recursion, so a deep tree cannot
// exhaust the stack.
type treeWalk struct {
	children map[int64][]*cfItem
	visited  map[int64]bool
	ordered  []*cfItem
}

func (w *treeWalk) visit(start *cfItem) {
	stack := []*cfItem{start}
	for len(stack) > 0 {
		it := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if w.visited[it.id] {
			continue
		}
		w.visited[it.id] = true
		w.ordered = append(w.ordered, it)
		kids := w.children[it.id]
		for i := len(kids) - 1; i >= 0; i-- {
			stack = append(stack, kids[i])
		}
	}
}

// cfFilePlan is a file of a page and where it lies in the archive.
type cfFilePlan struct {
	id     uuid.UUID
	name   string
	author uuid.UUID
	entry  *zip.File
	// A file of a site has no entry: it is named by its id there, and its versions are downloaded
	// already.
	source   int64
	versions []attachments.StoredFile
}

// cfRestrictionPlan is one row of page_restrictions.
type cfRestrictionPlan struct {
	kind        string
	subjectType string
	subject     uuid.UUID
}

// cfCommentPlan is one comment, ready to write.
type cfCommentPlan struct {
	id      uuid.UUID
	parent  *uuid.UUID
	author  uuid.UUID
	body    []byte
	created time.Time
}

// cfPagePlan is everything one page brings, written in one transaction (D8).
type cfPagePlan struct {
	source       int64
	page         pages.ImportedPage
	files        []cfFilePlan
	labels       []string
	restrictions []cfRestrictionPlan
	comments     []cfCommentPlan
}

// cfCounts are what a plan found, for the report. Counts only, never text.
type cfCounts struct {
	missingFiles, largeFiles, blockedFiles, droppedVersions, badLabels, unmatched, keptAsWords, unreadBodies int
	// closedPages counts the pages that stay closed to everyone but the importer because a
	// subject of a restriction could not be matched (D21).
	closedPages int
	// notes counts the macros that stayed a note, macros every macro, servers the Jira sites
	// that macros name; each by name.
	notes, macros, servers map[string]int
}

// cfPlanner turns the rows of one page into what is written. The report and the run use the
// same planner, so what the report says is what the run does.
type cfPlanner struct {
	x         *cfIndex
	targets   map[string]uuid.UUID
	titles    map[string]int64
	people    map[string]uuid.UUID
	groups    map[string]uuid.UUID
	importer  uuid.UUID
	origin    uuid.UUID
	maxUpload int64
	// blocked are the file types the settings keep out.
	blocked []string
	counts  cfCounts
	now     time.Time
	// archivedAt is when the archived items of this import were archived here: one time for the whole
	// run, so that they come back together.
	archivedAt time.Time
	pageTitles map[int64]string
	// names are display names given to accounts that are no person here (D19), jiraSites the
	// address of each Jira site by its server id (D24).
	names, jiraSites map[string]string
	// stats counts what each account touches; met is what the page being planned touches.
	stats *accountStats
	met   touched
	// groupUse counts what each group of the backup restricts, by its name in small letters;
	// suggest are the groups here, by the same, which the report offers and nothing uses (D35).
	groupUse map[string]*groupUse
	suggest  map[string]HereGroup
}

func newPlanner(x *cfIndex, targets map[string]uuid.UUID, people, groups map[string]uuid.UUID, importer, origin uuid.UUID, maxUpload int64) *cfPlanner {
	p := &cfPlanner{x: x, targets: targets, titles: map[string]int64{}, people: people, groups: groups,
		importer: importer, origin: origin, maxUpload: maxUpload, counts: cfCounts{notes: map[string]int{}, macros: map[string]int{}, servers: map[string]int{}}, now: time.Now().UTC(),
		pageTitles: map[int64]string{}, stats: newAccountStats(), met: touched{}, groupUse: map[string]*groupUse{}}
	for _, it := range x.pages {
		key := strings.ToLower(strings.TrimSpace(it.title))
		if _, taken := p.titles[key]; !taken {
			p.titles[key] = it.id
		}
		p.pageTitles[it.id] = it.title
	}
	return p
}

// target is the id here of a row of the backup. A report has no stored ids, so it makes them.
func (p *cfPlanner) target(kind cfKind, id int64) uuid.UUID {
	key := sourceKey(kind, id)
	if v, ok := p.targets[key]; ok {
		return v
	}
	v := ids.New()
	p.targets[key] = v
	return v
}

// author is who wrote something here: the person the mapping names, else the importer (D7).
func (p *cfPlanner) author(userKey string) uuid.UUID {
	p.met.add(p.account(userKey, ""), metAsAuthor)
	if id, ok := p.person(userKey, ""); ok {
		return id
	}
	return p.importer
}

// account is the key of the account that a user key or an account id names (D20).
func (p *cfPlanner) account(userKey, accountID string) string {
	return p.x.directory.accountOf(firstOf(accountID, userKey))
}

func (p *cfPlanner) person(userKey, accountID string) (uuid.UUID, bool) {
	id, ok := p.people[p.account(userKey, accountID)]
	return id, ok
}

// nameOf is the display name given to an account that is no person here, else "". A person
// matched here always wins over a name (D19).
func (p *cfPlanner) nameOf(userKey, accountID string) string {
	account := p.account(userKey, accountID)
	if _, isPerson := p.people[account]; isPerson {
		return ""
	}
	return p.names[account]
}

// mentioned counts a mention of an account on the page being planned.
func (p *cfPlanner) mentioned(userKey, accountID string) {
	p.met.add(p.account(userKey, accountID), metAsMention)
}

// fileFor finds the file a body points to: by name on the page itself, or on the page named.
func (p *cfPlanner) fileFor(page *cfItem, name, onPage string) (uuid.UUID, bool) {
	owner := page.id
	if onPage != "" {
		id, ok := p.titles[strings.ToLower(strings.TrimSpace(onPage))]
		if !ok {
			return uuid.Nil, false
		}
		owner = id
	}
	for _, f := range p.x.files[owner] {
		if f.title == name && p.usable(f) {
			return p.target(cfFile, f.id), true
		}
	}
	return uuid.Nil, false
}

// usable says whether a file comes along: it is in the archive and within the upload limit.
func (p *cfPlanner) usable(f *cfItem) bool {
	size, present := p.x.fileSize(f)
	return present && withinLimit(size, p.maxUpload) && !p.refused(f)
}

// refused says whether the blocked file types keep a file of a backup out. A file of a site is
// looked at when it is downloaded.
func (p *cfPlanner) refused(f *cfItem) bool {
	entry := p.x.entryOf(f)
	if entry == nil || len(p.blocked) == 0 {
		return false
	}
	var head []byte
	// A file that cannot be read is refused when it is written.
	if r, err := entry.Open(); err == nil {
		head, _ = io.ReadAll(io.LimitReader(r, 512))
		_ = r.Close()
	}
	return attachments.ImportRefuses(p.blocked, f.title, head)
}

// withinLimit says whether a file of this size is at most limit bytes.
func withinLimit(size uint64, limit int64) bool {
	return limit >= 0 && size <= uint64(limit) // #nosec G115 -- limit is checked not negative just before.
}

func (p *cfPlanner) links(page *cfItem) storageLinks {
	return storageLinks{
		page: func(title, spaceKey string) (uuid.UUID, bool) {
			if spaceKey != "" && !strings.EqualFold(spaceKey, p.x.space.key) {
				return uuid.Nil, false
			}
			id, ok := p.titles[strings.ToLower(strings.TrimSpace(title))]
			if !ok {
				return uuid.Nil, false
			}
			return p.target(cfPage, id), true
		},
		file: func(name, onPage string) (uuid.UUID, bool) { return p.fileFor(page, name, onPage) },
		person: func(userKey, accountID string) (uuid.UUID, bool) {
			p.mentioned(userKey, accountID)
			return p.person(userKey, accountID)
		},
		name: p.nameOf,
		task: func(number string) (taskExtra, bool) { return p.taskExtra(page, number) },
		self: func() uuid.UUID { return p.target(cfPage, page.id) },
		parent: func() (uuid.UUID, bool) {
			if page.parent == 0 {
				return uuid.Nil, false
			}
			return p.target(cfPage, page.parent), true
		},
		jira: func(serverID string) (string, bool) {
			site, ok := p.jiraSites[serverID]
			return site, ok
		},
		spaceKey: p.x.space.key,
	}
}

// documentOf turns the body of one row into a document that passes the gate.
func (p *cfPlanner) documentOf(page, it *cfItem) (document.Node, error) {
	if it.kind == cfFolder {
		return document.Empty(), nil
	}
	if it.placeholder != "" {
		return noteOf(placeholderText(it)), nil
	}
	if it.body.tooLarge {
		return noteOf(bodyTooLarge), nil
	}
	body, err := p.x.bodyOf(it)
	if err != nil {
		return document.Node{}, err
	}
	if it.body.set && it.body.kind != storageBodyType {
		p.counts.unreadBodies++
		return textDocument(body), nil
	}
	got := storageToDocument(body, p.links(page))
	p.countText(page, it, got)
	var warnings []string
	doc := checked(got.doc, &warnings)
	if len(warnings) > 0 {
		p.counts.keptAsWords++
	}
	return doc, nil
}

// countText adds what the reader found in one text to the counts of the run. The report counts
// what the space holds now: its current texts and its comments, not each older version again.
func (p *cfPlanner) countText(page, it *cfItem, got storageResult) {
	if it == page || it.kind == cfComment {
		addCounts(p.counts.notes, got.notes)
		addCounts(p.counts.macros, got.macros)
		addCounts(p.counts.servers, got.servers)
	}
	p.counts.keptAsWords += got.kept
	if got.unread {
		p.counts.unreadBodies++
	}
}

func (p *cfPlanner) moment(t time.Time) time.Time {
	if t.IsZero() {
		return p.now
	}
	return t
}

// plan reads one page: its versions, files, labels, restrictions and comments.
func (p *cfPlanner) plan(it *cfItem) (cfPagePlan, error) {
	out := cfPagePlan{source: it.id}
	p.met = touched{}
	defer func() { p.stats.settle(p.met) }()
	kind := pages.KindPage
	switch it.kind {
	case cfPost:
		kind = pages.KindPost
	case cfFolder:
		kind = pages.KindFolder
	}
	var parent *uuid.UUID
	if it.parent != 0 {
		id := p.target(cfPage, it.parent)
		parent = &id
	}
	versions, err := p.versions(it)
	if err != nil {
		return out, err
	}
	look := p.x.extras.looks[it.id]
	out.page = pages.ImportedPage{ID: p.target(cfPage, it.id), Origin: p.origin, ParentID: parent, Position: it.position,
		Title: titleOr(it.title), Kind: kind, CreatedBy: p.author(it.creator), CreatedAt: p.moment(it.created), Versions: versions,
		Emoji: look.emoji, FullWidth: look.fullWidth()}
	if it.archived {
		out.page.ArchivedBy, out.page.ArchivedAt = &p.importer, p.archivedAt
	}
	out.files = p.filesOf(it)
	out.labels = p.labelsOf(it)
	out.restrictions = p.restrictionsOf(it)
	out.comments, err = p.commentsOf(it)
	return out, err
}

func titleOr(title string) string {
	if t := strings.TrimSpace(title); t != "" {
		return cutTitle(t)
	}
	return untitled
}

// versions are the page's older versions and its current one, numbered from 1 in their order.
// Versions past maxVersionBytes, the oldest first, stay out.
func (p *cfPlanner) versions(it *cfItem) ([]pages.ImportedVersion, error) {
	rows := append(append([]*cfItem{}, p.x.versions[it.id]...), it)
	var kept []pages.ImportedVersion
	var total int64
	for i := len(rows) - 1; i >= 0; i-- {
		row := rows[i]
		total += row.body.size
		if total > maxVersionBytes && len(kept) > 0 {
			p.counts.droppedVersions += i + 1
			break
		}
		doc, err := p.documentOf(it, row)
		if err != nil {
			return nil, err
		}
		raw, err := json.Marshal(doc)
		if err != nil {
			return nil, err
		}
		kept = append(kept, pages.ImportedVersion{Title: titleOr(firstOf(row.title, it.title)), Document: raw,
			AuthorID: p.author(row.author()), Summary: row.note, CreatedAt: p.moment(row.when())})
	}
	out := make([]pages.ImportedVersion, 0, len(kept))
	for i := len(kept) - 1; i >= 0; i-- {
		v := kept[i]
		v.Number = len(out) + 1
		out = append(out, v)
	}
	return out, nil
}

func (p *cfPlanner) filesOf(it *cfItem) []cfFilePlan {
	var out []cfFilePlan
	used := map[string]bool{}
	for _, f := range p.x.files[it.id] {
		size, present := p.x.fileSize(f)
		switch {
		case !present:
			p.counts.missingFiles++
			continue
		case !withinLimit(size, p.maxUpload):
			p.counts.largeFiles++
			continue
		case p.refused(f):
			p.counts.blockedFiles++
			continue
		}
		out = append(out, cfFilePlan{id: p.target(cfFile, f.id), name: uniqueFile(used, attachmentName(f.title)), author: p.author(f.creator), entry: p.x.entryOf(f), source: f.id})
	}
	return out
}

func (p *cfPlanner) labelsOf(it *cfItem) []string {
	var out []string
	seen := map[string]bool{}
	for _, raw := range p.x.labels[it.id] {
		label, err := labels.Clean(raw)
		if err != nil {
			p.counts.badLabels++
			continue
		}
		if !seen[label] {
			seen[label] = true
			out = append(out, label)
		}
	}
	return out
}

// restrictionsOf keeps a page at least as closed as it was. A subject without a match here
// becomes the importer, so the list never empties and the page never opens up (D12, GAP-011).
func (p *cfPlanner) restrictionsOf(it *cfItem) []cfRestrictionPlan {
	var out []cfRestrictionPlan
	seen := map[cfRestrictionPlan]bool{}
	unmatchedBefore, withoutSubject := p.counts.unmatched, false
	defer p.countClosedPage(unmatchedBefore, &withoutSubject)
	for _, r := range p.x.restrictions[it.id] {
		p.countRestriction(r)
		withoutSubject = withoutSubject || r.group == "" && r.userKey == ""
		plan := cfRestrictionPlan{kind: r.kind, subjectType: permissions.SubjectUser, subject: p.importer}
		switch {
		case r.group != "":
			p.countGroupRestriction(r.group)
			if id, ok := p.groups[strings.ToLower(r.group)]; ok {
				plan.subjectType, plan.subject = permissions.SubjectGroup, id
			} else {
				p.counts.unmatched++
			}
		case r.userKey != "":
			if id, ok := p.person(r.userKey, ""); ok {
				plan.subject = id
			} else {
				p.counts.unmatched++
			}
		}
		if !seen[plan] {
			seen[plan] = true
			out = append(out, plan)
		}
	}
	return out
}

// countClosedPage counts a page as closed when one of its restrictions named nobody, or someone
// who did not match, since unmatchedBefore (D21).
func (p *cfPlanner) countClosedPage(unmatchedBefore int, withoutSubject *bool) {
	if *withoutSubject || p.counts.unmatched > unmatchedBefore {
		p.counts.closedPages++
	}
}

// commentsOf lists the comments of a page. A reply hangs under the first comment of its thread,
// as replies do here.
func (p *cfPlanner) commentsOf(it *cfItem) ([]cfCommentPlan, error) {
	list := p.x.comments[it.id]
	byID := make(map[int64]*cfItem, len(list))
	for _, c := range list {
		byID[c.id] = c
	}
	out := make([]cfCommentPlan, 0, len(list))
	for _, c := range list {
		doc, err := p.documentOf(it, c)
		if err != nil {
			return nil, err
		}
		doc = commentFit(doc)
		raw, err := document.Marshal(doc)
		if err != nil {
			return nil, err
		}
		p.countComment(c.creator)
		plan := cfCommentPlan{id: p.target(cfComment, c.id), author: p.author(c.creator), body: raw, created: p.moment(c.created)}
		if root := threadRoot(c, byID); root != c.id {
			id := p.target(cfComment, root)
			plan.parent = &id
		}
		out = append(out, plan)
	}
	// A reply points at the first comment of its thread, which must be written before it, even
	// when the dates of the export say otherwise.
	sort.SliceStable(out, func(i, j int) bool { return out[i].parent == nil && out[j].parent != nil })
	return out, nil
}

// commentFit keeps a body that a comment can hold as it is, and otherwise keeps its words, so a
// comment that holds a table or a date never fails the page that it is on (D30).
func commentFit(doc document.Node) document.Node {
	if document.FitsComment(doc) {
		return doc
	}
	words := textDocument(document.Text(doc))
	if len(words.Content) == 0 {
		return textDocument(emptyComment)
	}
	return words
}

// threadRoot follows replies up to the first comment of the thread on the same page. A loop
// of replies ends where it closes.
func threadRoot(c *cfItem, byID map[int64]*cfItem) int64 {
	seen := map[int64]bool{c.id: true}
	at := c
	for at.replyTo != 0 {
		up := byID[at.replyTo]
		if up == nil || seen[up.id] {
			break
		}
		seen[up.id] = true
		at = up
	}
	return at.id
}

// cfAccess is the template each subject gets on the space at the end (D13).
type cfAccess struct {
	subject  permissions.Subject
	template string
}

// spaceTemplates are the permissions of a Confluence space that lead to a template here. Every
// other permission, such as to comment, to delete or to administer, adds nothing: a subject
// gets no more than it had to view or to write pages (D13, the more closed reading).
var spaceTemplates = map[string]string{"VIEWSPACE": permissions.TemplateViewer,
	"EDITSPACE": permissions.TemplateEditor, "EDITBLOG": permissions.TemplateEditor}

// spaceAccess reads the grants of the space: Viewer for viewing, Editor for writing pages, and
// never the administration of the space. Grants to everyone are named in the report instead.
func (p *cfPlanner) spaceAccess() (out []cfAccess, everyone bool) {
	best := map[permissions.Subject]string{}
	for _, g := range p.x.grants {
		if g.everyone {
			everyone = true
			continue
		}
		subject, matched := p.grantee(g)
		template, maps := spaceTemplates[g.permission]
		if !matched || !maps {
			continue
		}
		if best[subject] != permissions.TemplateEditor {
			best[subject] = template
		}
	}
	for subject, template := range best {
		out = append(out, cfAccess{subject: subject, template: template})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].subject.ID.String() < out[j].subject.ID.String() })
	return out, everyone
}

// grantee is the subject here of a grant of the space: a matched group, or a matched person
// other than the importer, who holds the space anyway.
func (p *cfPlanner) grantee(g cfGrant) (permissions.Subject, bool) {
	switch {
	case g.group != "":
		id, ok := p.groups[strings.ToLower(g.group)]
		return permissions.Subject{Type: permissions.SubjectGroup, ID: id}, ok
	case g.userKey != "":
		id, ok := p.person(g.userKey, "")
		return permissions.Subject{Type: permissions.SubjectUser, ID: id}, ok && id != p.importer
	}
	return permissions.Subject{}, false
}
