// SPDX-License-Identifier: Apache-2.0

package exchange

import (
	"archive/zip"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/kenwerk/kenwerk/internal/apperr"
)

// The names of a CSV space backup that this importer reads (spec 119).
const (
	confluenceDescriptor = "exportDescriptor.properties"
	confluenceEntities   = "entities.xml"
	confluenceFiles      = "attachments"
	tableSpaces          = "spaces"
	tableContent         = "content"
	tableBodies          = "bodycontent"
	tableLabel           = "label"
	tableContentLabel    = "content_label"
	tablePermSet         = "content_perm_set"
	tablePerm            = "content_perm"
	tablePermissions     = "content_permissions"
	tableRestrictions    = "content_restriction_states"
	tableSpacePerms      = "spacepermissions"
	tableUsers           = "user_mapping"
	// storageBodyType is the body type of the storage format (assumed, spec 119); others are text.
	storageBodyType = 2
	maxVersionNote  = 500
	globalLabels    = "global"
	currentStatus   = "current"
)

// The formats of a Confluence export, as recognised by their content (D3).
const (
	confluenceCSV   = "csv"
	confluenceXML   = "xml"
	confluenceOther = ""
)

// cfKind is what a row of content is.
type cfKind uint8

const (
	cfPage cfKind = iota + 1
	cfPost
	cfComment
	cfFile
	cfFolder
)

var cfKinds = map[string]cfKind{"PAGE": cfPage, "BLOGPOST": cfPost, "COMMENT": cfComment, "ATTACHMENT": cfFile, "FOLDER": cfFolder}

// holdsPage says whether a row of this kind is an entry of the tree of pages: a page, a post or a
// folder.
func (k cfKind) holdsPage() bool { return k == cfPage || k == cfPost || k == cfFolder }

// hasVersions says whether a row of this kind has older versions, which a folder has not.
func (k cfKind) hasVersions() bool { return k == cfPage || k == cfPost }

// bodySpan is where the body of a row lies in the spool of bodies.
type bodySpan struct {
	at       int64
	size     int64
	kind     int
	set      bool
	tooLarge bool
}

// cfItem is a row of content that the import uses: a page, a post, an older version of one,
// a comment or a file. It holds no body; that stays in the spool (D4).
type cfItem struct {
	id, parent, owner, previous, replyTo int64
	kind                                 cfKind
	version, position                    int
	title, note                          string
	creator, modifier                    string
	created, modified                    time.Time
	body                                 bodySpan
	// placeholder is the kind of content, in lower case, of a row this import does not read
	// that comes in as a page only because it holds pages, such as a folder.
	placeholder string
	// plugin is the technical name of the app that made a row of app content (D25).
	plugin string
	// fromSite says the row was read from a site, which words what a placeholder says.
	fromSite bool
	// archived says the item was archived on the site (spec 125, D19).
	archived bool
}

// author is who made this version: the last to change it, else who made it.
func (it *cfItem) author() string { return firstOf(it.modifier, it.creator) }

// when is the moment of this version.
func (it *cfItem) when() time.Time {
	if !it.modified.IsZero() {
		return it.modified
	}
	return it.created
}

// cfRestriction is one subject on a restriction of a page. An empty subject means the page is
// restricted with nobody named (D12).
type cfRestriction struct {
	kind, userKey, group string
}

// cfGrant is one permission of the space.
type cfGrant struct {
	permission, group, userKey string
	everyone                   bool
}

// cfSpace is the space of the backup.
type cfSpace struct {
	id        int64
	key, name string
	home      int64
}

// cfIndex is what an import knows of a backup after reading it once: the rows that matter,
// the places of the bodies in the spool, and the files of the archive by id.
type cfIndex struct {
	space        cfSpace
	items        map[int64]*cfItem
	pages        []*cfItem
	versions     map[int64][]*cfItem
	comments     map[int64][]*cfItem
	files        map[int64][]*cfItem
	labels       map[int64][]string
	restrictions map[int64][]cfRestriction
	grants       []cfGrant
	directory    *cfDirectory
	extras       cfExtras
	entries      map[int64]map[int64]*zip.File
	tables       map[string]TableCount
	unread       []string
	// Counts for the report.
	drafts, oldFiles, undated, otherBodies, orphans, loops int
	statuses                                               map[string]int
	// otherKinds counts the rows of content of a kind this import does not read; gone says why a
	// row did not come along, so a page whose parent stayed out can say why (parentGaps).
	otherKinds, parentGaps map[string]int
	gone                   map[int64]string
	// others are rows of a kind this import does not read that may hold pages; those that do
	// become pages (placeholders), the rest are dropped once the tree is known.
	others       map[int64]*cfItem
	placeholders int
	// folders and databases count the rows that came in as such; plugins counts the rows of app
	// content, by the technical name of the app (D25).
	folders, databases int
	plugins            map[string]int
	// site is what the read of a site counted, and fileSizes the size of each file it listed; both
	// are empty for a backup (spec 125).
	site      *siteCounts
	fileSizes map[int64]int64
	// inline says which comments of a site hang at a piece of text, which their replies are asked by.
	inline map[int64]bool

	spool    *os.File
	budget   *unpackBudget
	interned map[string]string
}

// newConfluenceIndex is an index with nothing in it, which a backup or a read of a site fills.
func newConfluenceIndex(budget *unpackBudget) *cfIndex {
	return &cfIndex{inline: map[int64]bool{}, items: map[int64]*cfItem{}, versions: map[int64][]*cfItem{}, comments: map[int64][]*cfItem{},
		files: map[int64][]*cfItem{}, labels: map[int64][]string{}, restrictions: map[int64][]cfRestriction{},
		directory: newDirectory(), extras: newExtras(), entries: map[int64]map[int64]*zip.File{}, tables: map[string]TableCount{},
		budget: budget, interned: map[string]string{}, statuses: map[string]int{},
		otherKinds: map[string]int{}, parentGaps: map[string]int{}, gone: map[int64]string{}, others: map[int64]*cfItem{}, plugins: map[string]int{}}
}

func (x *cfIndex) close() {
	if x.spool != nil {
		_ = x.spool.Close()
		_ = os.Remove(x.spool.Name())
	}
}

// intern keeps one copy of each person's key, which repeats on every row. The copy is a string
// of its own, so that it does not hold the row it was first read from.
func (x *cfIndex) intern(s string) string {
	if v, ok := x.interned[s]; ok {
		return v
	}
	v := strings.Clone(s)
	x.interned[v] = v
	return v
}

// who is the key of the person a column of a row names, kept once however often it repeats. A key
// that is longer than a key may be, or is no text, names nobody: it is never cut, as a cut key
// could be another person's (D32).
func (x *cfIndex) who(r tableRow, column string) string {
	key := r.text(column)
	if len(key) > maxAccountKeyBytes || !utf8.ValidString(key) {
		return ""
	}
	return x.intern(key)
}

// groupName is the name of a group a column of a row names, cut and kept once.
func (x *cfIndex) groupName(r tableRow, column string) string { return x.intern(cell(r.text(column))) }

// tableFile finds a table, whatever its ending, below the folder the descriptor is in.
func tableFile(files map[string]*zip.File, root, name string) *zip.File {
	for _, ending := range []string{".csv.gz", ".csv"} {
		if f := files[path.Join(root, name+ending)]; f != nil {
			return f
		}
	}
	return nil
}

// confluenceLayout recognises a Confluence export by what it holds, and returns the folder its
// descriptor is in, so a zip of the folder works as well as a zip of its content.
func confluenceLayout(files map[string]*zip.File) (format, root string) {
	for name := range files {
		base := path.Base(name)
		dir := path.Dir(name)
		if dir == "." {
			dir = ""
		}
		switch {
		case strings.HasPrefix(base, confluenceDescriptor) && tableFile(files, dir, tableContent) != nil:
			return confluenceCSV, dir
		case base == confluenceEntities && strings.Count(name, "/") <= 1:
			format = confluenceXML
		}
	}
	return format, ""
}

// refuseConfluenceExport stops a Confluence export sent to the import of a space, with a
// sentence that says where it goes (spec 119, behaviour 8). The HTML export is a zip of HTML
// pages, which that import reads.
func refuseConfluenceExport(entries []entry) error {
	for _, e := range entries {
		base := path.Base(e.name)
		switch {
		case strings.HasPrefix(base, confluenceDescriptor):
			return apperr.Invalid("This is a space backup from Confluence. An administrator imports it in Administration, Import a space.")
		case base == confluenceEntities:
			return apperr.Invalid("This is an XML export from Confluence. This release reads the space backup in CSV form, in Administration, Import a space; the XML export follows later.")
		}
	}
	return nil
}

// filesOf lists the entries of a zip by their cleaned name. A name that climbs out is never
// listed, so it can never be read (SEC: path traversal).
func filesOf(zr *zip.Reader, maxEntries int) (map[string]*zip.File, error) {
	if len(zr.File) > maxEntries {
		return nil, apperr.TooLarge(tooManyFilesInConfluence)
	}
	out := make(map[string]*zip.File, len(zr.File))
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		if clean, ok := cleanEntryName(f.Name); ok {
			out[clean] = f
		}
	}
	return out, nil
}

// cfStep is one table of a backup and how its rows are read.
type cfStep struct {
	table    string
	required bool
	read     func(tableRow) error
}

// readConfluenceIndex reads a backup once: the people, the space, the content rows and the
// bodies of those rows, labels, restrictions and the grants of the space. Bodies go to a
// spool file in dir.
func readConfluenceIndex(files map[string]*zip.File, root string, budget *unpackBudget, dir string) (*cfIndex, error) {
	x := newConfluenceIndex(budget)
	spool, err := os.CreateTemp(dir, "import-confluence-*")
	if err != nil {
		return nil, err
	}
	x.spool = spool
	if err := x.readTables(files, root); err != nil {
		x.close()
		return nil, err
	}
	x.indexFiles(files, root)
	x.noteUnread(files, root)
	x.sortContent()
	return x, nil
}

// steps are the tables in the order they are read: a table that refers to another comes after it.
func (x *cfIndex) steps() []cfStep {
	labelNames := map[int64]string{}
	permSets := map[int64]cfPermSet{}
	return []cfStep{
		{tableUsers, false, x.readUser},
		{tableSpaces, true, x.readSpace},
		{tableContent, true, x.readContent},
		{tableBodies, false, x.bodyReader()},
		{tableLabel, false, readLabelName(labelNames)},
		{tableContentLabel, false, x.labelReader(labelNames)},
		{tablePermSet, false, readPermSet(permSets)},
		{tablePerm, false, x.permReader(permSets)},
		{tablePermissions, false, x.readPermission},
		{tableRestrictions, false, x.readRestrictionState},
		{tableSpacePerms, false, x.readSpacePermission},
		{tableProperties, false, x.readProperty},
		{tableLinks, false, x.readLink},
		{tableInlineTasks, false, x.readInlineTask},
	}
}

func (x *cfIndex) readTables(files map[string]*zip.File, root string) error {
	for _, step := range x.steps() {
		f := tableFile(files, root, step.table)
		if f == nil {
			if step.required {
				return apperr.Invalid("This export misses the table " + step.table + ".")
			}
			continue
		}
		if err := x.readOne(f, step.table, step.read); err != nil {
			return err
		}
	}
	if x.space.key == "" {
		return apperr.Invalid("This export names no space.")
	}
	return nil
}
func (x *cfIndex) readOne(f *zip.File, table string, read func(tableRow) error) error {
	rc, err := openTable(f, x.budget)
	if err != nil {
		return err
	}
	defer func() { _ = rc.Close() }()
	count, err := readTable(rc, confluenceTableLimits, read)
	count.Skipped += x.extras.skipped[table]
	count.Over += x.extras.over[table]
	x.tables[table] = count
	return err
}

func (x *cfIndex) readSpace(r tableRow) error {
	if x.space.key != "" {
		return apperr.Invalid("This export holds more than one space. Export one space at a time.")
	}
	id, _ := r.number("spaceid")
	home, _ := r.number("homepage")
	x.space = cfSpace{id: id, key: strings.TrimSpace(r.text("spacekey")), name: strings.TrimSpace(r.text("spacename")), home: home}
	return nil
}

// readContent keeps the rows of pages, posts, comments and files that are current, and the
// older versions of pages and posts. Drafts and the trash stay out.
func (x *cfIndex) readContent(r tableRow) error {
	id, ok := r.number("contentid")
	if !ok {
		return nil
	}
	rawKind := strings.ToUpper(strings.TrimSpace(r.text("contenttype")))
	kind, ok := cfKinds[rawKind]
	if !ok {
		x.otherKinds[kindName(rawKind)]++
		x.gone[id] = goneKind
		x.keepAsParent(r, id, rawKind)
		return nil
	}
	previous, _ := r.number("prevver")
	if why := x.dropReason(r, kind, previous); why != "" {
		x.gone[id] = why
		return nil
	}
	x.items[id] = x.itemOf(r, id, kind, previous)
	return nil
}

// keepAsParent keeps a current row of a kind this import does not read, in case pages hang
// below it: a folder, say, would otherwise flatten its part of the tree.
func (x *cfIndex) keepAsParent(r tableRow, id int64, rawKind string) {
	if previous, _ := r.number("prevver"); previous != 0 {
		return
	}
	status := strings.ToLower(strings.TrimSpace(r.text("content_status")))
	if !keptStatus(status, false) {
		return
	}
	if x.inOtherSpace(r) {
		return
	}
	it := &cfItem{id: id, kind: cfPage, title: cell(r.text("title")), placeholder: strings.ToLower(kindName(rawKind)),
		creator: x.who(r, "creator"), modifier: x.who(r, "lastmodifier")}
	it.position, _ = r.smallNumber("child_position")
	it.parent, _ = r.number("parentid")
	it.created, _ = r.moment("creationdate")
	it.modified, _ = r.moment("lastmoddate")
	switch rawKind {
	case rawDatabase:
		// A database always comes in, as a page that says what it was: its rows are not in the
		// backup (D25).
		x.items[id] = it
		x.databases++
		delete(x.gone, id)
		return
	case rawCustom:
		it.plugin = technicalName(r.text("pluginkey"), maxPluginKey)
		countName(x.plugins, it.plugin)
	}
	x.others[id] = it
}

// inOtherSpace says whether a row names a space other than the one of the backup.
func (x *cfIndex) inOtherSpace(r tableRow) bool {
	space, ok := r.number("spaceid")
	return ok && x.space.id != 0 && space != x.space.id
}

// adoptParents makes a page of each kept row of another kind that holds a page, up the tree,
// and lets go of the rest.
func (x *cfIndex) adoptParents() {
	for i := 0; i < len(x.pages); i++ {
		for at := x.pages[i].parent; at != 0 && x.items[at] == nil; {
			holder := x.others[at]
			if holder == nil {
				break
			}
			delete(x.others, at)
			x.items[at] = holder
			x.pages = append(x.pages, holder)
			x.placeholders++
			at = holder.parent
		}
	}
	x.others = nil
}

// The kinds of content of another product that this import knows by name.
const (
	rawDatabase = "DATABASE"
	rawCustom   = "CUSTOM"
	// maxPluginKey is the longest name of an app that a report counts by.
	maxPluginKey = 128
)

// Why a row of content did not come along, as counted in parent_gaps of the report.
const (
	goneKind   = "kind"
	goneStatus = "status"
	goneOld    = "older_version"
	goneSpace  = "other_space"
	goneAbsent = "absent"
	goneOther  = "not_a_page"
)

// kindName is a kind of content as the report may name it: the letters of the product's own
// word for it, never text of the space.
func kindName(raw string) string {
	if raw == "" || len(raw) > 32 || strings.Trim(raw, "ABCDEFGHIJKLMNOPQRSTUVWXYZ_") != "" {
		return "OTHER"
	}
	return raw
}

// dropReason says why a row of content stays out, or "" when it comes along, and counts it.
func (x *cfIndex) dropReason(r tableRow, kind cfKind, previous int64) string {
	status := strings.ToLower(strings.TrimSpace(r.text("content_status")))
	x.statuses[reportKey(status)]++
	if !keptStatus(status, previous != 0) {
		x.drafts++
		return goneStatus
	}
	if previous != 0 && (kind == cfComment || kind == cfFile) {
		if kind == cfFile {
			x.oldFiles++
		}
		return goneOld
	}
	if previous != 0 || kind == cfComment {
		return ""
	}
	if x.inOtherSpace(r) {
		return goneSpace
	}
	return ""
}

// itemOf reads the fields of a row of content that the import uses.
func (x *cfIndex) itemOf(r tableRow, id int64, kind cfKind, previous int64) *cfItem {
	it := &cfItem{id: id, kind: kind, previous: previous, title: cell(r.text("title")),
		creator: x.who(r, "creator"), modifier: x.who(r, "lastmodifier")}
	it.note = string(cutRunes([]rune(cell(r.text("versioncomment"))), maxVersionNote))
	it.version, _ = r.smallNumber("version")
	it.position, _ = r.smallNumber("child_position")
	it.parent, _ = r.number("parentid")
	it.owner, _ = r.number("pageid")
	it.replyTo, _ = r.number("parentcommentid")
	var dated bool
	if it.created, dated = r.moment("creationdate"); !dated {
		x.undated++
	}
	it.modified, _ = r.moment("lastmoddate")
	return it
}

func cutRunes(s []rune, n int) []rune {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// keptStatus says whether a row of this status comes along. A current or archived row does;
// an older version does unless it is a draft or deleted. Drafts and the trash stay out. Which
// states an export writes is not documented, so the report counts them (assumed, spec 119).
func keptStatus(status string, older bool) bool {
	switch status {
	case currentStatus, "archived", "":
		return true
	case "draft", "deleted":
		return false
	}
	return older
}

// bodyReader writes the body of every row the index holds to the spool, and keeps its place.
func (x *cfIndex) bodyReader() func(tableRow) error {
	w := x.spool
	var at int64
	return func(r tableRow) error {
		id, ok := r.number("contentid")
		if !ok {
			return nil
		}
		it := x.items[id]
		if it == nil || it.kind == cfFile {
			return nil
		}
		body := r.text("body")
		kind, _ := r.smallNumber("bodytypeid")
		if kind != storageBodyType {
			x.otherBodies++
		}
		if len(body) > maxStorageBodyBytes {
			it.body = bodySpan{tooLarge: true, set: true}
			return nil
		}
		if _, err := w.WriteString(body); err != nil {
			return err
		}
		it.body = bodySpan{at: at, size: int64(len(body)), kind: kind, set: true}
		at += int64(len(body))
		return nil
	}
}

// bodyOf reads a body back from the spool.
func (x *cfIndex) bodyOf(it *cfItem) (string, error) {
	if !it.body.set || it.body.tooLarge || it.body.size == 0 {
		return "", nil
	}
	buf := make([]byte, it.body.size)
	if _, err := x.spool.ReadAt(buf, it.body.at); err != nil {
		return "", err
	}
	return string(buf), nil
}

func readLabelName(names map[int64]string) func(tableRow) error {
	return func(r tableRow) error {
		id, ok := r.number("labelid")
		if ok && strings.EqualFold(firstOf(r.text("namespace"), globalLabels), globalLabels) {
			names[id] = cell(r.text("name"))
		}
		return nil
	}
}

func (x *cfIndex) labelReader(names map[int64]string) func(tableRow) error {
	return func(r tableRow) error {
		label, _ := r.number("labelid")
		content, ok := r.number("contentid")
		if name, known := names[label]; ok && known && name != "" {
			x.labels[content] = append(x.labels[content], name)
		}
		return nil
	}
}

// cfPermSet is one restriction of a page: its kind, before the subjects on it are read.
type cfPermSet struct {
	content int64
	kind    string
}

func restrictionKind(raw string) string {
	raw = strings.ToLower(raw)
	if strings.Contains(raw, "edit") || strings.Contains(raw, "update") {
		return "edit"
	}
	// Anything else is read as the more closed kind (D12).
	return "view"
}

func readPermSet(sets map[int64]cfPermSet) func(tableRow) error {
	return func(r tableRow) error {
		id, ok := r.number("id")
		content, known := r.number("content_id")
		if ok && known {
			sets[id] = cfPermSet{content: content, kind: restrictionKind(r.text("cont_perm_type"))}
		}
		return nil
	}
}

func (x *cfIndex) permReader(sets map[int64]cfPermSet) func(tableRow) error {
	return func(r tableRow) error {
		set, ok := r.number("cps_id")
		if !ok {
			return nil
		}
		s, known := sets[set]
		if !known {
			return nil
		}
		x.addRestriction(s.content, cfRestriction{kind: s.kind, userKey: x.who(r, "username"), group: x.groupName(r, "groupname")})
		return nil
	}
}

func (x *cfIndex) addRestriction(content int64, r cfRestriction) {
	for _, have := range x.restrictions[content] {
		if have == r {
			return
		}
	}
	x.restrictions[content] = append(x.restrictions[content], r)
}

// readPermission reads the second shape of restrictions (D12). A row that was deleted counts
// for nothing.
func (x *cfIndex) readPermission(r tableRow) error {
	content, ok := r.number("content_id")
	if !ok || strings.TrimSpace(r.text("deleted_id")) != "" && r.text("deleted_id") != "0" {
		return nil
	}
	rule := cfRestriction{kind: restrictionKind(r.text("permission_type")), group: x.groupName(r, "groupname")}
	if strings.Contains(strings.ToLower(r.text("principal_type")), "user") {
		rule.userKey = x.who(r, "principal_id")
	}
	x.addRestriction(content, rule)
	return nil
}

// readRestrictionState marks a page as restricted, so it stays closed even when no subject of
// its restriction can be read (D12).
func (x *cfIndex) readRestrictionState(r tableRow) error {
	content, ok := r.number("content_id")
	state := strings.ToLower(r.text("content_restriction_state"))
	if !ok || state == "" || strings.Contains(state, "unrestricted") || strings.Contains(state, "none") ||
		strings.TrimSpace(r.text("deleted_id")) != "" && r.text("deleted_id") != "0" {
		return nil
	}
	x.addRestriction(content, cfRestriction{kind: restrictionKind(state)})
	return nil
}

func (x *cfIndex) readSpacePermission(r tableRow) error {
	if active := strings.ToLower(strings.TrimSpace(r.text("active"))); active == "f" || active == "false" || active == "0" {
		return nil
	}
	x.grants = append(x.grants, cfGrant{permission: strings.ToUpper(cell(r.text("permtype"))), group: x.groupName(r, "permgroupname"),
		userKey: x.who(r, "permusername"), everyone: strings.TrimSpace(r.text("permalluserssubject")) != ""})
	return nil
}

// indexFiles finds the files of the archive by their id and version: attachments/<page>/<file>/<version> (D9).
func (x *cfIndex) indexFiles(files map[string]*zip.File, root string) {
	prefix := path.Join(root, confluenceFiles) + "/"
	for name, f := range files {
		if !strings.HasPrefix(name, prefix) {
			continue
		}
		parts := strings.Split(strings.TrimPrefix(name, prefix), "/")
		if len(parts) != 3 {
			continue
		}
		id, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil {
			continue
		}
		version, err := strconv.ParseInt(parts[2], 10, 64)
		if err != nil {
			version = 0
		}
		if x.entries[id] == nil {
			x.entries[id] = map[int64]*zip.File{}
		}
		x.entries[id][version] = f
	}
}

// fileSize says how large a file is, and whether it is there to be read: an entry of the backup, or
// a file that the site listed.
func (x *cfIndex) fileSize(f *cfItem) (uint64, bool) {
	if size, listed := x.fileSizes[f.id]; listed {
		return uint64(max(size, 0)), true
	}
	entry := x.entryOf(f)
	if entry == nil {
		return 0, false
	}
	return entry.UncompressedSize64, true
}

// entryOf is the archive's file for a file of a page: its own version, else the highest.
func (x *cfIndex) entryOf(it *cfItem) *zip.File {
	versions := x.entries[it.id]
	if f := versions[int64(it.version)]; f != nil {
		return f
	}
	var best *zip.File
	var highest int64 = -1
	for v, f := range versions {
		if v > highest {
			best, highest = f, v
		}
	}
	return best
}

// readTables are the tables this importer reads; the report names the others (spec 119).
var readTables = map[string]bool{tableUsers: true, tableSpaces: true, tableContent: true, tableBodies: true, tableLabel: true,
	tableContentLabel: true, tablePermSet: true, tablePerm: true, tablePermissions: true, tableRestrictions: true, tableSpacePerms: true,
	tableProperties: true, tableLinks: true, tableInlineTasks: true}

func (x *cfIndex) noteUnread(files map[string]*zip.File, root string) {
	for name := range files {
		dir := path.Dir(name)
		if dir == "." {
			dir = ""
		}
		base := path.Base(name)
		if dir != root || !strings.Contains(base, ".csv") {
			continue
		}
		table := base[:strings.Index(base, ".csv")]
		if !readTables[table] {
			x.unread = append(x.unread, table)
		}
	}
	sort.Strings(x.unread)
}

// sortContent sorts the rows into pages, versions, comments and files, each list in its order,
// and the pages into the order of the tree.
func (x *cfIndex) sortContent() {
	for _, it := range x.items {
		x.place(it)
	}
	for _, list := range x.versions {
		sort.Slice(list, func(i, j int) bool { return versionBefore(list[i], list[j]) })
	}
	for _, list := range x.comments {
		sort.Slice(list, func(i, j int) bool {
			return list[i].created.Before(list[j].created) || list[i].created.Equal(list[j].created) && list[i].id < list[j].id
		})
	}
	for _, list := range x.files {
		sort.Slice(list, func(i, j int) bool { return list[i].id < list[j].id })
	}
	x.adoptParents()
	sort.Slice(x.pages, func(i, j int) bool { return x.pages[i].id < x.pages[j].id })
	x.countParentGaps()
	x.pages, x.orphans, x.loops = treeOrder(x.pages)
}

// place puts one row in its list. An older version whose current page or post does not come
// along is dropped.
func (x *cfIndex) place(it *cfItem) {
	isPage := it.kind.holdsPage()
	switch {
	case it.previous != 0:
		if head := x.items[it.previous]; head != nil && head.previous == 0 && head.kind.hasVersions() {
			x.versions[head.id] = append(x.versions[head.id], it)
		}
	case isPage:
		if it.kind == cfFolder {
			x.folders++
		}
		x.pages = append(x.pages, it)
	case it.kind == cfComment:
		x.comments[it.owner] = append(x.comments[it.owner], it)
	case it.kind == cfFile:
		x.files[it.owner] = append(x.files[it.owner], it)
	}
}

// countParentGaps counts, for each page whose parent does not come along, why that parent
// stayed out. Counts only: the report never names the parent.
func (x *cfIndex) countParentGaps() {
	for _, it := range x.pages {
		if it.kind == cfPost || it.parent == 0 {
			continue
		}
		parent := x.items[it.parent]
		switch {
		case parent != nil && parent.previous == 0 && parent.kind.holdsPage():
			continue
		case parent != nil:
			x.parentGaps[goneOther]++
		case x.gone[it.parent] != "":
			x.parentGaps[x.gone[it.parent]]++
		default:
			x.parentGaps[goneAbsent]++
		}
	}
}

func versionBefore(a, b *cfItem) bool {
	if a.version != b.version {
		return a.version < b.version
	}
	return a.id < b.id
}
