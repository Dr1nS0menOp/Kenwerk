// SPDX-License-Identifier: Apache-2.0

package exchange

// What a read of a Confluence Cloud site keeps (spec 125, D4, D9): a list of records, one for each
// item of the space, and the bodies of the texts in a spool, saved together as one object of the
// run's own. Reading goes on from it after a stop or a hand-over, the report is made from it, and
// the later waves write from it, so the token is needed to read the site and to nothing else.
// Everything in it is content of the space, so it goes with the run (the purge removes its object).

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/gob"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"strings"
	"time"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/storage"
)

// The kinds of item a site read keeps, which are the words of the API for them.
const (
	siteKindPage       = "page"
	siteKindPost       = "post"
	siteKindFolder     = "folder"
	siteKindWhiteboard = "whiteboard"
	siteKindDatabase   = "database"
	siteKindEmbed      = "embed"
	siteKindSlide      = "slide"
)

// The phases of a read, in the order they are done.
const (
	phasePages   = "pages"
	phasePosts   = "posts"
	phaseParents = "parents"
	phaseTree    = "tree"
	phaseDetails = "details"
	phaseDone    = "done"
)

// The kinds of restriction an item of a site carries here.
const (
	restrictionView = "view"
	restrictionEdit = "edit"
)

// siteFormat numbers what a snapshot holds: a read of format 2 knows which comments are inline.
const siteFormat = 2

const (
	// maxSiteItems is how many items of one space a read keeps.
	maxSiteItems = 200_000
	// maxPerItem is how many comments, files or labels of one page a read keeps; the rest are counted.
	maxPerItem = 1000
	// maxSnapshotHeader is the largest list of records a snapshot may hold, so a damaged object cannot
	// make the reader ask for more memory than an import may use.
	maxSnapshotHeader = 1 << 30
)

// siteBody is where the text of an item lies in the spool.
type siteBody struct {
	At, Size int64
	Set      bool
	TooLarge bool
}

// siteComment is a comment of a page, as the list of comments gave it.
type siteComment struct {
	ID int64
	// Inline says which of the two lists named it, which its replies are read by.
	Inline  bool
	Author  string
	Created time.Time
	Body    siteBody
}

// siteFile is a file of a page, as the list of files gave it.
type siteFile struct {
	ID      int64
	Name    string
	Size    int64
	Version int
	Author  string
	Created time.Time
}

// siteRecord is one item of the space.
type siteRecord struct {
	ID     int64
	Kind   string
	Parent int64
	// ParentKind is the kind of the parent, in the words of the API, which the read of the parents needs.
	ParentKind string
	Position   int
	Title      string
	Status     string
	Live       bool
	Version    int
	Note       string
	// Author made the current version, Creator the first.
	Author, Creator string
	Created         time.Time
	Modified        time.Time
	Body            siteBody
	Labels          []string
	Comments        []siteComment
	Files           []siteFile
	// Emoji and Appearance are what the properties of the page say of its look.
	Emoji, Appearance string
	// Properties are the names of the properties of the page, for the count of the report.
	Properties []string
	// Restriction is "" for an open item, else the kind of restriction it carries, "view" or "edit".
	Restriction string
}

// siteCounts are what a read counts for the report (spec 125, D26).
type siteCounts struct {
	// NotVisible counts the items the token could not read, by the kind of call. Unusable counts the
	// answers that were not what was expected, by the same.
	NotVisible, Unusable map[string]int
	// Islands counts the parts of texts that the newer editor made, by their kind.
	Islands map[string]int
	// Whiteboards, Databases and Slides count what came as a name and no content.
	Whiteboards, Databases, Slides, Embeds int
	LiveDocs                               int
	// OtherLabels counts the labels that are not global.
	OtherLabels int
	// OlderVersions counts the versions of pages and posts that the write fetches later.
	OlderVersions int
	// Retried and Throttled are what the pace of the read went through.
	Retried, Throttled int
	// ClosedUnread, ClosedNoState and ClosedOrphans count the items that come in closed because their
	// restriction could not be read, cannot be asked for, or because an item above them could not be
	// read (spec 125, D59 and D60).
	ClosedUnread, ClosedNoState, ClosedOrphans int
	// UnderArchived counts the current items below an archived one.
	UnderArchived int
	// What the write found (spec 125, D4): pages with a newer version than was read, and pages whose
	// older versions, or a thread of replies, could not be read. Written says the counts are those of
	// a write. A read leaves all four empty.
	ChangedDuring, VersionsUnread, RepliesUnread int
	// FilesFailed counts the files that could not be downloaded, FileVersionsUnread the older
	// versions of files that could not.
	FilesFailed, FileVersionsUnread int
	// FilesBlocked counts the files the blocked file types keep out, OverLimit the versions, replies
	// and file versions past what one page takes.
	FilesBlocked, OverLimit int
	Written                 bool
}

func newSiteCounts() siteCounts {
	return siteCounts{NotVisible: map[string]int{}, Unusable: map[string]int{}, Islands: map[string]int{}}
}

// ofPages is a copy of the counts that the details of a page add to.
func (c *siteCounts) ofPages() siteCounts {
	return siteCounts{NotVisible: maps.Clone(c.NotVisible), Unusable: maps.Clone(c.Unusable), OtherLabels: c.OtherLabels,
		ClosedUnread: c.ClosedUnread, ClosedNoState: c.ClosedNoState}
}

// restorePages puts back the counts that ofPages kept.
func (c *siteCounts) restorePages(before siteCounts) {
	c.NotVisible, c.Unusable, c.OtherLabels = before.NotVisible, before.Unusable, before.OtherLabels
	c.ClosedUnread, c.ClosedNoState = before.ClosedUnread, before.ClosedNoState
}

// treeRef names a container of the tree that is still to be read for what it holds.
type treeRef struct {
	ID   int64
	Kind string
}

// siteState is everything a read knows, other than the bodies.
type siteState struct {
	// Format is siteFormat for a read this release began, and 0 for one of the release before.
	Format    int
	SpaceID   string
	SpaceKey  string
	SpaceName string
	HomeID    int64
	Phase     string
	// Cursor is where the list of the phase goes on; empty at its start.
	Cursor string
	// Queue and Seen are the containers of the tree still to read, and those read.
	Queue []treeRef
	Seen  map[string]bool
	// Tried are the parents that were asked for already, readable or not.
	Tried map[int64]bool
	// Next is the index of the record the phase of details goes on at.
	Next    int
	Records []siteRecord
	Counts  siteCounts
	// SpoolSize is how much of the spool the records hold.
	SpoolSize int64
	// SiteRests counts the times the read stopped because the site asked for too many pauses or failed
	// too often, and was given a rest; it is kept apart from the tries of a stopped worker.
	SiteRests int
}

func newSiteState() *siteState {
	return &siteState{Format: siteFormat, Phase: phasePages, Seen: map[string]bool{}, Tried: map[int64]bool{}, Counts: newSiteCounts()}
}

// snapshotKey is where the snapshot of a run lies: the key of its upload, which a run from a site
// does not have, so every way the purge removes an upload removes it.
func (r ImportRun) snapshotKey() string { return r.objectKey }

// saveSnapshot stores the state and the spool as the object of the run, in place of the one before.
func (s *Service) saveSnapshot(ctx context.Context, run ImportRun, st *siteState, spool *os.File) error {
	body, err := snapshotReader(st, spool)
	if err != nil {
		return err
	}
	limit, err := s.maxUnpacked(ctx)
	if err != nil {
		return err
	}
	if _, err := s.store.Put(ctx, run.snapshotKey(), body, limit); err != nil {
		if errors.Is(err, storage.ErrTooLarge) {
			return apperr.TooLarge("This space is larger than an import takes.")
		}
		return err
	}
	return nil
}

// snapshotReader is the snapshot as the bytes that are stored: the length of the state, the state,
// and the spool.
func snapshotReader(st *siteState, spool *os.File) (io.Reader, error) {
	var head bytes.Buffer
	if err := gob.NewEncoder(&head).Encode(st); err != nil {
		return nil, fmt.Errorf("exchange: saving a snapshot failed: %w", err)
	}
	var size [8]byte
	binary.BigEndian.PutUint64(size[:], uint64(head.Len())) //nolint:gosec // G115: the length of a buffer is never negative
	return io.MultiReader(bytes.NewReader(size[:]), &head, io.NewSectionReader(spool, 0, st.SpoolSize)), nil
}

// loadSnapshot reads the snapshot of a run into its state and a spool of its own, which the caller
// closes and removes. A run that has none yet gets a new state.
func (s *Service) loadSnapshot(ctx context.Context, run ImportRun) (*siteState, *os.File, error) {
	spool, err := os.CreateTemp(s.tempDir, "import-site-*")
	if err != nil {
		return nil, nil, err
	}
	src, err := s.store.Open(ctx, run.snapshotKey())
	if errors.Is(err, storage.ErrNotFound) {
		return newSiteState(), spool, nil
	}
	if err != nil {
		discard(spool)
		return nil, nil, err
	}
	defer func() { _ = src.Close() }()
	st, err := readSnapshot(src, spool)
	if err != nil {
		discard(spool)
		return nil, nil, err
	}
	return st, spool, nil
}

func discard(f *os.File) {
	_ = f.Close()
	_ = os.Remove(f.Name())
}

var errBadSnapshot = errors.New("exchange: a snapshot of a read could not be read")

// readSnapshot decodes a snapshot, and copies its spool into spool.
func readSnapshot(src io.Reader, spool *os.File) (*siteState, error) {
	var size [8]byte
	if _, err := io.ReadFull(src, size[:]); err != nil {
		return nil, errBadSnapshot
	}
	n := binary.BigEndian.Uint64(size[:])
	if n == 0 || n > maxSnapshotHeader {
		return nil, errBadSnapshot
	}
	st := &siteState{}
	if err := gob.NewDecoder(io.LimitReader(src, int64(n))).Decode(st); err != nil {
		return nil, errBadSnapshot
	}
	if st.Seen == nil {
		st.Seen = map[string]bool{}
	}
	if st.Tried == nil {
		st.Tried = map[int64]bool{}
	}
	if copied, err := io.Copy(spool, src); err != nil || copied != st.SpoolSize {
		return nil, errBadSnapshot
	}
	return st, nil
}

// SiteReport is what the report of a read from a site adds to the counts of a backup: what the token
// could not read, what was no use, and what comes in as a name only (spec 125, D26). Counts only.
type SiteReport struct {
	// NotVisible counts the items the token could not read and Unusable the answers that were not what
	// was expected, each by the kind of call.
	NotVisible map[string]int `json:"not_visible"`
	Unusable   map[string]int `json:"unusable"`
	// Islands counts the parts of pages the newer editor made, by their kind.
	Islands map[string]int `json:"islands"`
	// Whiteboards, Slides and Embeds come in as pages that name them; Databases, in the report above.
	Whiteboards int `json:"whiteboards"`
	Slides      int `json:"slides"`
	Embeds      int `json:"embeds"`
	// LiveDocs are pages of the live kind, which are read as pages.
	LiveDocs int `json:"live_docs"`
	// OtherLabels counts the labels that are not global, which stay out.
	OtherLabels int `json:"other_labels"`
	// OlderVersions counts the versions of pages and posts that are read when the space is written.
	OlderVersions int `json:"older_versions"`
	// Retried and Throttled are what the pace of the read went through.
	Retried   int `json:"retried"`
	Throttled int `json:"throttled"`
	// ClosedUnread, ClosedNoState and ClosedOrphans are items that come in closed (D59, D60).
	ClosedUnread  int `json:"closed_unread"`
	ClosedNoState int `json:"closed_no_state"`
	ClosedOrphans int `json:"closed_orphans"`
	// UnderArchived are current items below an archived one, which keep their place.
	UnderArchived int `json:"under_archived"`
	// ChangedDuring, VersionsUnread and RepliesUnread are what the write found.
	ChangedDuring  int `json:"changed_during"`
	VersionsUnread int `json:"versions_unread"`
	RepliesUnread  int `json:"replies_unread"`
	// FilesFailed and FileVersionsUnread are downloads that did not come.
	FilesFailed        int `json:"files_failed"`
	FileVersionsUnread int `json:"file_versions_unread"`
	// FilesBlocked and OverLimit are what the settings and the limits of a page left out.
	FilesBlocked int `json:"files_blocked"`
	OverLimit    int `json:"over_limit"`
}

func siteReportOf(c *siteCounts) *SiteReport {
	return &SiteReport{NotVisible: c.NotVisible, Unusable: c.Unusable, Islands: c.Islands, Whiteboards: c.Whiteboards,
		Slides: c.Slides, Embeds: c.Embeds, LiveDocs: c.LiveDocs, OtherLabels: c.OtherLabels, OlderVersions: c.OlderVersions,
		Retried: c.Retried, Throttled: c.Throttled, ClosedUnread: c.ClosedUnread, ClosedNoState: c.ClosedNoState,
		ClosedOrphans: c.ClosedOrphans, UnderArchived: c.UnderArchived, ChangedDuring: c.ChangedDuring,
		VersionsUnread: c.VersionsUnread, RepliesUnread: c.RepliesUnread, FilesFailed: c.FilesFailed,
		FileVersionsUnread: c.FileVersionsUnread, FilesBlocked: c.FilesBlocked, OverLimit: c.OverLimit}
}

// siteWarnings are the warnings a read of a site adds. They hold counts, never text of the space.
func siteWarnings(c *siteCounts) []string {
	var out []string
	add := func(n int, format string) {
		if n > 0 {
			out = append(out, fmt.Sprintf(format, n))
		}
	}
	add(sumOfLeftOut(c.NotVisible), "%d items could not be read with this token, and stay out.")
	add(sumOfLeftOut(c.Unusable), "%d answers of the site were not what was expected, and stay out.")
	add(sumOf(c.Islands), "%d parts of pages were made by the newer editor, and come in as words.")
	add(c.LiveDocs, "%d live documents are read as pages.")
	add(c.OtherLabels, "%d labels are not ordinary labels, and stay out.")
	if c.Written {
		add(c.ChangedDuring, "%d pages were changed on the site while the space was imported, and come in as they were then.")
		add(c.VersionsUnread, "%d pages have older versions that could not be read.")
		add(c.RepliesUnread, "%d threads of replies could not be read.")
		add(c.FilesFailed, "%d files could not be downloaded, and stay out.")
		add(c.FileVersionsUnread, "%d times older versions of a file could not be downloaded.")
		add(c.FilesBlocked, blockedFilesWarning)
		add(c.OverLimit, "%d versions and replies are more than one page takes, and stay out.")
		out = append(out, "What changes on the site after a page was written is not followed.")
	} else {
		add(c.OlderVersions, "%d older versions of pages come along with the import.")
	}
	add(c.UnderArchived, "%d current items lie below an archived one, and show at the top of the tree until it is restored.")
	add(c.Throttled, "The site asked the read to wait %d times.")
	add(c.ClosedUnread, "%d items have restrictions that could not be read, and come in closed to all but you.")
	add(c.ClosedNoState, "%d items cannot say whether they are restricted, and come in closed to all but you.")
	add(c.ClosedOrphans, "%d items lie below one that could not be read, and come in closed to all but you.")
	return out
}

// siteSource is the index of a read of a site, made from the snapshot of its run.
func (s *Service) siteSource(ctx context.Context, run ImportRun, limit int64) (confluenceSource, error) {
	st, spool, err := s.loadSnapshot(ctx, run)
	if err != nil {
		return confluenceSource{done: func() {}}, err
	}
	if st.SpaceKey == "" || st.Phase != phaseDone {
		discard(spool)
		return confluenceSource{done: func() {}}, errBadSnapshot
	}
	budget := &unpackBudget{left: limit}
	x := buildSiteIndex(st, spool, budget)
	return confluenceSource{x: x, budget: budget, done: x.close}, nil
}

// buildSiteIndex makes the index of a backup out of a snapshot, so that everything that reads a
// backup reads a space from a site: the planner, the report, the people step and the recount.
func buildSiteIndex(st *siteState, spool *os.File, budget *unpackBudget) *cfIndex {
	x := newConfluenceIndex(budget)
	x.spool = spool
	x.site = &st.Counts
	x.fileSizes = map[int64]int64{}
	x.space = cfSpace{key: st.SpaceKey, name: st.SpaceName, home: st.HomeID}
	x.space.id, _ = parseID(st.SpaceID)
	orphans := orphanedRecords(st.Records)
	st.Counts.ClosedOrphans = len(orphans)
	st.Counts.UnderArchived = underArchived(st.Records)
	for i := range st.Records {
		rec := st.Records[i]
		if orphans[rec.ID] {
			rec.Restriction = restrictionView
		}
		x.addRecord(&rec)
	}
	x.sortContent()
	return x
}

const statusArchived = "archived"

// underArchived counts the items that are not archived and hang below one that is.
func underArchived(records []siteRecord) int {
	archived := make(map[int64]bool, len(records))
	for _, r := range records {
		archived[r.ID] = r.Status == statusArchived
	}
	n := 0
	for _, r := range records {
		if !archived[r.ID] && archived[r.Parent] {
			n++
		}
	}
	return n
}

// orphanedRecords are the items whose chain of parents does not reach the top: one above them could
// not be read, or the chain loops. What such an item inherited from above is not known, so it comes
// in closed (spec 125, D60).
func orphanedRecords(records []siteRecord) map[int64]bool {
	parents := make(map[int64]int64, len(records))
	for _, r := range records {
		parents[r.ID] = r.Parent
	}
	reaches := make(map[int64]bool, len(records))
	orphans := map[int64]bool{}
	for _, r := range records {
		var chain []int64
		at, top := r.ID, false
		for {
			if known, seen := reaches[at]; seen {
				top = known
				break
			}
			parent, present := parents[at]
			if !present {
				break
			}
			// Marked while it is walked, so that a loop ends here as one that does not reach the top.
			reaches[at] = false
			chain = append(chain, at)
			if parent == 0 {
				top = true
				break
			}
			at = parent
		}
		for _, id := range chain {
			reaches[id] = top
			if !top {
				orphans[id] = true
			}
		}
	}
	return orphans
}

// addRecord puts one item of the space in the index, with its comments, files and labels.
func (x *cfIndex) addRecord(r *siteRecord) {
	it := x.itemFor(r)
	if it == nil {
		return
	}
	x.items[r.ID] = it
	x.statuses[reportKey(r.Status)]++
	x.noteAccounts(r.Creator, r.Author)
	if len(r.Labels) > 0 {
		x.labels[r.ID] = r.Labels
	}
	if r.Restriction != "" {
		x.restrictions[r.ID] = []cfRestriction{{kind: r.Restriction}}
	}
	if r.Emoji != "" || r.Appearance != "" {
		x.extras.looks[r.ID] = cfLook{emoji: r.Emoji, published: r.Appearance}
	}
	for _, name := range r.Properties {
		countName(x.extras.properties, name)
	}
	for _, c := range r.Comments {
		x.noteAccounts(c.Author)
		comment := &cfItem{id: c.ID, kind: cfComment, owner: r.ID, creator: x.intern(c.Author), created: c.Created, body: spanOf(c.Body, storageBodyType)}
		x.items[c.ID], x.inline[c.ID] = comment, c.Inline
	}
	for _, f := range r.Files {
		x.noteAccounts(f.Author)
		x.items[f.ID] = &cfItem{id: f.ID, kind: cfFile, owner: r.ID, title: f.Name, version: f.Version, creator: x.intern(f.Author), created: f.Created}
		x.fileSizes[f.ID] = f.Size
	}
}

// itemFor is the row of the index that stands for an item. Everything that is not a page, a post or
// a folder comes in as a page that says what it was, so that the pages below it keep their place.
func (x *cfIndex) itemFor(r *siteRecord) *cfItem {
	it := &cfItem{id: r.ID, kind: cfPage, parent: r.Parent, position: r.Position, title: r.Title, version: r.Version, note: r.Note,
		creator: x.intern(r.Creator), modifier: x.intern(r.Author), created: r.Created, modified: r.Modified, body: spanOf(r.Body, storageBodyType),
		archived: r.Status == statusArchived}
	switch r.Kind {
	case siteKindPage:
	case siteKindPost:
		it.kind = cfPost
	case siteKindFolder:
		it.kind = cfFolder
	default:
		it.placeholder = placeholderKind(r.Kind)
		it.fromSite = true
		if r.Kind == siteKindDatabase {
			x.databases++
		} else {
			x.placeholders++
		}
	}
	return it
}

// placeholderKind is the word a page that stands for another kind of item names it by.
func placeholderKind(kind string) string {
	if kind == "" || len(kind) > 32 || strings.Trim(kind, "abcdefghijklmnopqrstuvwxyz-_") != "" {
		return "item"
	}
	return kind
}

func spanOf(b siteBody, kind int) bodySpan {
	return bodySpan{at: b.At, size: b.Size, kind: kind, set: b.Set, tooLarge: b.TooLarge}
}

// noteAccounts makes the people an item names known to the directory, by their account ids.
func (x *cfIndex) noteAccounts(ids ...string) {
	for _, id := range ids {
		if id == "" || len(id) > maxAccountKeyBytes {
			continue
		}
		x.directory.add(x.intern(id), "", "", x.intern(id))
	}
}

// parseID is the number of an id of the API, which the sites write as a string of digits.
func parseID(id string) (int64, bool) {
	var n int64
	if id == "" || len(id) > 18 {
		return 0, false
	}
	for _, c := range id {
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int64(c-'0')
	}
	return n, true
}

// sumOfLeftOut counts what stays out by the answers about it. An item whose restrictions could not be
// read does not stay out: it comes in closed, which is told by itself.
func sumOfLeftOut(counts map[string]int) int {
	n := 0
	for kind, count := range counts {
		if !strings.HasSuffix(kind, "restrictions") {
			n += count
		}
	}
	return n
}
