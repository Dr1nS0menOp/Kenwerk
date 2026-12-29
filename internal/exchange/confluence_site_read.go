// SPDX-License-Identifier: Apache-2.0

package exchange

// The read of a space from a Confluence Cloud site (spec 125, section 9): the lists of pages and
// posts with their bodies, the parents the lists name, the tree below them for the kinds of item that
// are no page, and then, for each page, its comments, files, labels, properties and restrictions.
// It keeps a snapshot (confluence_site_state.go) at the end of each list, every few minutes and when
// it hands the rest to a fresh job, and goes on from it after a stop. It writes nothing but that.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/confluenceapi"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/jobs"
)

const (
	siteSnapshotEvery = 5 * time.Minute
	// treeDepth is how deep one call of the tree reads, which is the most the site allows.
	treeDepth = 10
	// maxNoteRunes cuts the note of a version, as for a backup.
	filePrefix        = "att"
	maxKeptProperties = 100
)

// errSiteRemoved says the connection of a run was removed while it was read: whoever removed it
// ended the run, so the job ends without a word.
var errSiteRemoved = errors.New("exchange: the connection of the run was removed")

// siteReader reads one space.
type siteReader struct {
	s *Service
	// job is the job that reads, which hands the read over to the next one while it owns the run (D49).
	job    jobs.Job
	run    ImportRun
	client *confluenceapi.Client
	st     *siteState
	spool  *os.File
	byID   map[int64]int
	// spoolLimit is how much bodies may take together.
	spoolLimit int64
	// beforePage is what had been counted when the page whose details are read now was begun, and nil
	// between pages.
	beforePage                        *siteCounts
	began, lastProgress, lastSnapshot time.Time
	// connectedAt is when the connection that this read uses was made; see connectionTTL.
	connectedAt time.Time
}

// fetchSite reads the space of a run into its snapshot, from where an earlier job stopped, and ends
// when everything is read. When it has worked long enough it hands the rest to a fresh job, and
// returns errHandedOver.
func (s *Service) fetchSite(ctx context.Context, j jobs.Job, run ImportRun) error {
	conn, err := s.connectionOf(ctx, run.ID)
	if err != nil {
		return err
	}
	if err := s.readMayGoOn(ctx, run, conn.created); err != nil {
		return err
	}
	st, spool, err := s.loadSnapshot(ctx, run)
	if err != nil {
		return err
	}
	defer discard(spool)
	if st.Phase == phaseDone {
		return nil
	}
	limit, err := s.maxUnpacked(ctx)
	if err != nil {
		return err
	}
	client := s.clientOf(conn)
	r := &siteReader{s: s, job: j, run: run, client: client, st: st, spool: spool, byID: map[int64]int{}, spoolLimit: limit,
		began: time.Now(), lastSnapshot: time.Now(), connectedAt: conn.created}
	for i := range st.Records {
		r.byID[st.Records[i].ID] = i
	}
	// A pause of the site can be ten minutes long, and the call after it may be wanted no more.
	client.BeforeRetry(r.stillWanted)
	return r.work(ctx)
}

func (r *siteReader) work(ctx context.Context) error {
	for {
		var err error
		switch r.st.Phase {
		case phasePages:
			err = r.readList(ctx, "pages", confluenceapi.CallPages, siteKindPage, phasePosts)
		case phasePosts:
			err = r.readList(ctx, "blogposts", confluenceapi.CallPosts, siteKindPost, phaseParents)
		case phaseParents:
			err = r.readParents(ctx)
		case phaseTree:
			err = r.readTree(ctx)
		case phaseDetails:
			err = r.readDetails(ctx)
		default:
			r.st.Phase = phaseDone
			return r.save(ctx)
		}
		if err != nil {
			return r.stopped(ctx, err)
		}
	}
}

// readMayGoOn ends a read whose connection lived as long as it may, or whose administrator is none any
// more: nobody who may import is behind it then. Either way the run fails and its token is wiped.
func (s *Service) readMayGoOn(ctx context.Context, run ImportRun, connectedAt time.Time) error {
	if s.now().Sub(connectedAt) > connectionTTL {
		return apperr.Invalid(expiredReason)
	}
	administers, err := s.administers(ctx, identity.Caller{UserID: run.createdBy})
	if err != nil {
		return err
	}
	if !administers {
		return apperr.Invalid(creatorGoneReason)
	}
	return nil
}

// stopped says how a read ends on an error. A read that a stop of the worker cut short keeps what it
// has, so the job that goes on from it loses no more than the last minutes. So does a read that
// stopped because the site is too busy or too poorly to go on now, which is given its rest (rest).
func (r *siteReader) stopped(ctx context.Context, err error) error {
	var e *confluenceapi.Error
	switch {
	case errors.Is(err, errHandedOver), errors.Is(err, errSiteRemoved):
		return err
	case ctx.Err() != nil:
		r.saveAfterStop(ctx)
		return err
	case errors.As(err, &e) && e.Resumable():
		return r.rest(ctx, err)
	case errors.As(err, &e):
		// The sentence of the error holds no address and no token, so a person may read it.
		return apperr.Invalid(e.Error())
	}
	return err
}

// rest keeps what a read has when the site would not go on now, and counts the rest. The error comes back
// for the job to rest (siteReadStopped) until the site has had maxSiteRests rests, then the read ends: a
// site that is that busy or poorly is not read now.
func (r *siteReader) rest(ctx context.Context, err error) error {
	r.st.SiteRests++
	r.saveAfterStop(ctx)
	if r.st.SiteRests > maxSiteRests {
		return apperr.Invalid(siteTooOftenReason)
	}
	return err
}

// saveAfterStop keeps what a read has when it is stopped, also when its own context is over.
func (r *siteReader) saveAfterStop(ctx context.Context) {
	saving, cancel := context.WithTimeout(context.WithoutCancel(ctx), finishTimeout)
	defer cancel()
	if err := r.save(saving); err != nil {
		r.s.log.Error("saving a read that was stopped failed", "error", err, "import", r.run.ID)
	}
}

// readList reads a list of the pages or the posts of the space, with their bodies.
func (r *siteReader) readList(ctx context.Context, name string, call confluenceapi.Call, kind, next string) error {
	query := url.Values{"body-format": {"storage"}}
	if kind == siteKindPage {
		query["status"] = []string{"current", "archived"}
	}
	path := confluenceapi.V2 + "/spaces/" + url.PathEscape(r.st.SpaceID) + "/" + name
	err := r.client.EachWithBodies(ctx, call, path, query, r.st.Cursor, func(items []json.RawMessage, cursor string, bodiless bool) error {
		for _, raw := range items {
			if err := r.addContent(raw, kind, bodiless); err != nil {
				return err
			}
		}
		r.st.Cursor = cursor
		if cursor == "" {
			// The end of the list: the next phase saves it. A hand-over here would leave no place in
			// the list to go on from, and the next job would read the list again from its start.
			return nil
		}
		return r.tick(ctx)
	})
	if err != nil {
		return err
	}
	return r.nextPhase(ctx, next)
}

// nextPhase ends a phase and saves what it read, since the next phase starts from the snapshot.
func (r *siteReader) nextPhase(ctx context.Context, phase string) error {
	r.st.Phase, r.st.Cursor = phase, ""
	if phase == phaseDetails {
		r.st.Next = 0
	}
	return r.save(ctx)
}

// addContent keeps one page or post of a list. A bodiless one had a text too large to read.
func (r *siteReader) addContent(raw json.RawMessage, kind string, bodiless bool) error {
	var c confluenceapi.Content
	id, ok := idOf(raw, &c)
	if !ok {
		r.st.Counts.Unusable[kind+"s"]++
		return nil
	}
	if _, known := r.byID[id]; known {
		return nil
	}
	if len(r.st.Records) >= maxSiteItems {
		return apperr.TooLarge("This space has more items than an import takes.")
	}
	rec := recordOf(id, kind, &c)
	body, err := r.keepText(c.Body.Storage.Value, bodiless)
	if err != nil {
		return err
	}
	rec.Body = body
	r.countIslands(c.Body.Storage.Value)
	r.st.Counts.OlderVersions += max(c.Version.Number-1, 0)
	if c.Subtype == "live" {
		rec.Live = true
		r.st.Counts.LiveDocs++
	}
	r.add(rec)
	return nil
}

// idOf decodes an item and says whether it has an id this import can use.
func idOf(raw json.RawMessage, into *confluenceapi.Content) (int64, bool) {
	if err := json.Unmarshal(raw, into); err != nil {
		return 0, false
	}
	return parseID(into.ID)
}

// unknownParent stands for a parent that is named and cannot be told. No record has it, so what
// hangs below it comes in closed (D60) and is never taken for an item at the top.
const unknownParent int64 = -1

// parentOf is the parent an item names: 0, the top, only when it names none at all.
func parentOf(parentID, parentKind string) int64 {
	if parentID == "" && parentKind == "" {
		return 0
	}
	if id, ok := parseID(parentID); ok && id > 0 {
		return id
	}
	return unknownParent
}

func recordOf(id int64, kind string, c *confluenceapi.Content) siteRecord {
	parent := parentOf(c.ParentID, c.ParentType)
	return siteRecord{ID: id, Kind: kind, Parent: parent, ParentKind: c.ParentType, Position: c.Position, Title: cell(c.Title),
		Status: strings.ToLower(c.Status), Version: max(c.Version.Number, 1), Note: string(cutRunes([]rune(cell(c.Version.Message)), maxVersionNote)),
		Author: firstOf(c.Version.AuthorID, c.AuthorID), Creator: c.AuthorID, Created: moment(c.CreatedAt), Modified: moment(c.Version.CreatedAt)}
}

// moment is a time of the API, or the zero time when it cannot be read.
func moment(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}
	}
	return t.UTC()
}

func (r *siteReader) add(rec siteRecord) {
	r.byID[rec.ID] = len(r.st.Records)
	r.st.Records = append(r.st.Records, rec)
}

// keepText is keepBody for an item of a list, which may have come without a text too large to read.
func (r *siteReader) keepText(text string, bodiless bool) (siteBody, error) {
	if bodiless {
		return siteBody{Set: true, TooLarge: true}, nil
	}
	return r.keepBody(text)
}

// keepBody puts a text in the spool, where the report and the writer find it again.
func (r *siteReader) keepBody(text string) (siteBody, error) {
	if text == "" {
		return siteBody{}, nil
	}
	if len(text) > maxStorageBodyBytes {
		return siteBody{Set: true, TooLarge: true}, nil
	}
	if r.st.SpoolSize+int64(len(text)) > r.spoolLimit {
		return siteBody{}, apperr.TooLarge("This space is larger than an import takes.")
	}
	if _, err := r.spool.WriteAt([]byte(text), r.st.SpoolSize); err != nil {
		return siteBody{}, err
	}
	body := siteBody{At: r.st.SpoolSize, Size: int64(len(text)), Set: true}
	r.st.SpoolSize += body.Size
	return body, nil
}

// islandElement finds the parts of a text that the newer editor made. The storage format wraps each in
// an element of its own that names its kind in a type attribute; the element around it that
// carries the extension is not counted a second time.
var (
	islandElement = regexp.MustCompile(`<ac:adf-node\b([^>]*)>`)
	islandType    = regexp.MustCompile(`\btype="([A-Za-z0-9._:-]{1,40})"`)
)

// maxIslandsCounted bounds the elements one text is searched for, so a text made of them costs no more than a text.
const maxIslandsCounted = 10_000

// countIslands counts the islands of a text by kind (spec 125, D26).
func (r *siteReader) countIslands(text string) {
	if !strings.Contains(text, "<ac:adf-node") {
		return
	}
	for _, m := range islandElement.FindAllStringSubmatch(text, maxIslandsCounted) {
		name := "node"
		if kind := islandType.FindStringSubmatch(m[1]); kind != nil {
			name = kind[1]
		}
		countName(r.st.Counts.Islands, technicalName(name, maxReportKey))
	}
}

// readParents reads the folders, whiteboards, databases and smart links that the pages hang below,
// and the parents of those, until every chain reaches the top or an item that cannot be read.
func (r *siteReader) readParents(ctx context.Context) error {
	for i := 0; i < len(r.st.Records); i++ {
		rec := r.st.Records[i]
		if rec.Parent <= 0 || r.hasRecord(rec.Parent) || r.st.Tried[rec.Parent] {
			continue
		}
		call, path, kind := parentCall(rec.ParentKind, rec.Parent)
		if call == nil {
			continue
		}
		var c confluenceapi.Content
		if err := r.item(r.client.GetJSON(ctx, *call, path, nil, &c)); err != nil {
			return err
		}
		// A parent that was asked for is asked once, by whatever job reads on; a call that was cut off is not.
		r.st.Tried[rec.Parent] = true
		if c.ID == "" {
			continue
		}
		c.ID = strconv.FormatInt(rec.Parent, 10)
		if len(r.st.Records) >= maxSiteItems {
			return apperr.TooLarge("This space has more items than an import takes.")
		}
		r.add(recordOf(rec.Parent, kind, &c))
		r.countKind(kind)
		if err := r.tick(ctx); err != nil {
			return err
		}
	}
	return r.nextPhase(ctx, phaseTree)
}

func (r *siteReader) hasRecord(id int64) bool {
	_, ok := r.byID[id]
	return ok
}

// parentCall is the call that reads a parent of the kind the list named, or nil for a kind that no
// call reads, such as a page that is not current.
func parentCall(parentKind string, id int64) (*confluenceapi.Call, string, string) {
	n := strconv.FormatInt(id, 10)
	switch parentKind {
	case siteKindFolder:
		return &confluenceapi.CallFolder, confluenceapi.V2 + "/folders/" + n, siteKindFolder
	case siteKindWhiteboard:
		return &confluenceapi.CallWhiteboard, confluenceapi.V2 + "/whiteboards/" + n, siteKindWhiteboard
	case siteKindDatabase:
		return &confluenceapi.CallDatabase, confluenceapi.V2 + "/databases/" + n, siteKindDatabase
	case siteKindEmbed:
		return &confluenceapi.CallEmbed, confluenceapi.V2 + "/embeds/" + n, siteKindEmbed
	}
	return nil, "", ""
}

// countKind counts an item that is a name and no content.
func (r *siteReader) countKind(kind string) {
	switch kind {
	case siteKindWhiteboard:
		r.st.Counts.Whiteboards++
	case siteKindDatabase:
		r.st.Counts.Databases++
	case siteKindEmbed:
		r.st.Counts.Embeds++
	case siteKindSlide:
		r.st.Counts.Slides++
	}
}

// containers are the kinds of item that may hold others.
var containers = map[string]string{siteKindPage: "pages", siteKindFolder: "folders", siteKindWhiteboard: "whiteboards",
	siteKindDatabase: "databases", siteKindEmbed: "embeds"}

func containerKey(kind string, id int64) string { return kind + ":" + strconv.FormatInt(id, 10) }

// readTree reads what hangs below the items at the top, ten levels a call, for the items that are no
// page: a whiteboard in a folder is in no list, and only the tree names it (spec 125, D26).
func (r *siteReader) readTree(ctx context.Context) error {
	if len(r.st.Queue) == 0 && len(r.st.Seen) == 0 {
		for i := range r.st.Records {
			if rec := &r.st.Records[i]; rec.Parent <= 0 && containers[rec.Kind] != "" {
				r.queue(rec.Kind, rec.ID)
			}
		}
	}
	for len(r.st.Queue) > 0 {
		ref := r.st.Queue[0]
		if err := r.item(r.readBelow(ctx, ref)); err != nil {
			return err
		}
		r.st.Queue = r.st.Queue[1:]
		if err := r.tick(ctx); err != nil {
			return err
		}
	}
	return r.nextPhase(ctx, phaseDetails)
}

func (r *siteReader) queue(kind string, id int64) {
	key := containerKey(kind, id)
	if r.st.Seen[key] {
		return
	}
	r.st.Seen[key] = true
	r.st.Queue = append(r.st.Queue, treeRef{ID: id, Kind: kind})
}

// readBelow reads the tree below one item, all of it, and keeps what no list named.
func (r *siteReader) readBelow(ctx context.Context, ref treeRef) error {
	path := confluenceapi.V2 + "/" + containers[ref.Kind] + "/" + strconv.FormatInt(ref.ID, 10) + "/descendants"
	return r.client.Each(ctx, confluenceapi.CallDescendants, path, url.Values{"depth": {strconv.Itoa(treeDepth)}}, "",
		func(items []json.RawMessage, _ string) error {
			for _, raw := range items {
				if err := r.addBelow(raw); err != nil {
					return err
				}
			}
			return nil
		})
}

// addBelow keeps one entry of the tree, if no list had it, and queues it to be read in its turn when
// it lies at the foot of what one call reads.
func (r *siteReader) addBelow(raw json.RawMessage) error {
	var d confluenceapi.Descendant
	if err := json.Unmarshal(raw, &d); err != nil {
		r.st.Counts.Unusable["tree"]++
		return nil
	}
	id, ok := parseID(d.ID)
	if !ok {
		r.st.Counts.Unusable["tree"]++
		return nil
	}
	kind := kindOfEntry(d.Type)
	if !r.hasRecord(id) && kind != siteKindPage {
		if len(r.st.Records) >= maxSiteItems {
			return apperr.TooLarge("This space has more items than an import takes.")
		}
		// An entry of the tree lies below another, so one that names no parent has one that is not known.
		parent := parentOf(d.ParentID, kind)
		r.add(siteRecord{ID: id, Kind: kind, Parent: parent, Position: d.ChildPosition, Title: cell(d.Title), Status: strings.ToLower(d.Status), Version: 1})
		r.countKind(kind)
	}
	if d.Depth >= treeDepth && containers[kind] != "" {
		r.queue(kind, id)
	}
	return nil
}

// kindOfEntry is the kind of an entry of the tree. A kind this import does not know comes in as a
// page that names it, so the pages below it keep their place.
func kindOfEntry(apiType string) string {
	switch apiType {
	case siteKindPage, siteKindFolder, siteKindWhiteboard, siteKindDatabase, siteKindEmbed, siteKindSlide:
		return apiType
	}
	return placeholderKind(strings.ToLower(apiType))
}

// readDetails reads what each page has besides its text.
func (r *siteReader) readDetails(ctx context.Context) error {
	for r.st.Next < len(r.st.Records) {
		rec := &r.st.Records[r.st.Next]
		before := r.st.Counts.ofPages()
		r.beforePage = &before
		if err := r.readRecordDetails(ctx, rec); err != nil {
			return err
		}
		r.beforePage = nil
		r.st.Next++
		if err := r.tick(ctx); err != nil {
			return err
		}
	}
	return r.nextPhase(ctx, phaseDone)
}

func idText(id int64) string { return strconv.FormatInt(id, 10) }

// readRecordDetails reads what one item has besides its name and text. An item of a kind whose
// restriction cannot be asked for, such as a smart link, comes in closed (spec 125, D59).
func (r *siteReader) readRecordDetails(ctx context.Context, rec *siteRecord) error {
	switch rec.Kind {
	case siteKindPage, siteKindPost:
		return r.readPageDetails(ctx, rec)
	case siteKindFolder:
		return r.readState(ctx, rec, confluenceapi.CallFolderState, "folders")
	case siteKindWhiteboard:
		return r.readState(ctx, rec, confluenceapi.CallWhiteboardState, "whiteboards")
	case siteKindDatabase:
		return r.readState(ctx, rec, confluenceapi.CallDatabaseState, "databases")
	}
	rec.Restriction = restrictionView
	r.st.Counts.ClosedNoState++
	return nil
}

func (r *siteReader) readState(ctx context.Context, rec *siteRecord, call confluenceapi.Call, collection string) error {
	return r.readRestriction(ctx, rec, call, confluenceapi.V2+"/"+collection+"/"+idText(rec.ID)+"/restriction-state")
}

// item turns an error that concerns one item into nothing, and leaves the others as they are. A
// hidden item is counted by the client, an answer that is no use here.
func (r *siteReader) item(err error) error {
	var e *confluenceapi.Error
	if err == nil || !errors.As(err, &e) || e.Stops() {
		return err
	}
	if e.Class == confluenceapi.ClassTransient || e.Class == confluenceapi.ClassHostile {
		r.st.Counts.Unusable[e.Call.Kind]++
	}
	return nil
}

// readPageDetails reads the comments, files, labels, properties and restrictions of one page or post.
func (r *siteReader) readPageDetails(ctx context.Context, rec *siteRecord) error {
	home := confluenceapi.V2 + "/pages/"
	if rec.Kind == siteKindPost {
		home = confluenceapi.V2 + "/blogposts/"
	}
	home += idText(rec.ID)
	// A job that stopped in this page may have kept a part of it, which is read again from the start.
	rec.Comments, rec.Files, rec.Labels, rec.Properties = nil, nil, nil, nil
	steps := []func() error{
		func() error {
			return r.readComments(ctx, rec, confluenceapi.CallFooterComments, home+"/footer-comments")
		},
		func() error {
			return r.readComments(ctx, rec, confluenceapi.CallInlineComments, home+"/inline-comments")
		},
		func() error { return r.readFiles(ctx, rec, home+"/attachments") },
		func() error { return r.readLabels(ctx, rec, home+"/labels") },
		func() error { return r.readProperties(ctx, rec, home+"/properties") },
		func() error {
			return r.readRestriction(ctx, rec, confluenceapi.CallRestrictionState, home+"/restriction-state")
		},
	}
	for _, step := range steps {
		if err := r.item(step()); err != nil {
			return err
		}
	}
	return nil
}

func (r *siteReader) readComments(ctx context.Context, rec *siteRecord, call confluenceapi.Call, path string) error {
	inline := call.Kind == confluenceapi.CallInlineComments.Kind
	return r.client.EachWithBodies(ctx, call, path, url.Values{"body-format": {"storage"}}, "", func(items []json.RawMessage, _ string, bodiless bool) error {
		for _, raw := range items {
			var c confluenceapi.Comment
			if json.Unmarshal(raw, &c) != nil {
				r.st.Counts.Unusable[call.Kind]++
				continue
			}
			id, ok := parseID(c.ID)
			if !ok || len(rec.Comments) >= maxPerItem {
				continue
			}
			body, err := r.keepText(c.Body.Storage.Value, bodiless)
			if err != nil {
				return err
			}
			rec.Comments = append(rec.Comments, siteComment{ID: id, Inline: inline, Author: c.Version.AuthorID, Created: moment(c.Version.CreatedAt), Body: body})
		}
		return nil
	})
}

func (r *siteReader) readFiles(ctx context.Context, rec *siteRecord, path string) error {
	return r.client.Each(ctx, confluenceapi.CallAttachments, path, nil, "", func(items []json.RawMessage, _ string) error {
		for _, raw := range items {
			var f confluenceapi.File
			if json.Unmarshal(raw, &f) != nil {
				r.st.Counts.Unusable[confluenceapi.CallAttachments.Kind]++
				continue
			}
			id, ok := parseID(strings.TrimPrefix(f.ID, filePrefix))
			if !ok || len(rec.Files) >= maxPerItem {
				continue
			}
			rec.Files = append(rec.Files, siteFile{ID: id, Name: cell(f.Title), Size: max(f.FileSize, 0), Version: max(f.Version.Number, 1),
				Author: f.Version.AuthorID, Created: moment(f.CreatedAt)})
		}
		return nil
	})
}

func (r *siteReader) readLabels(ctx context.Context, rec *siteRecord, path string) error {
	return r.client.Each(ctx, confluenceapi.CallLabels, path, nil, "", func(items []json.RawMessage, _ string) error {
		for _, raw := range items {
			var l confluenceapi.Label
			if json.Unmarshal(raw, &l) != nil || l.Name == "" {
				continue
			}
			if l.Prefix != "" && l.Prefix != "global" {
				r.st.Counts.OtherLabels++
				continue
			}
			if len(rec.Labels) < maxPerItem {
				rec.Labels = append(rec.Labels, cell(l.Name))
			}
		}
		return nil
	})
}

// The properties of a page that say how it looks, by their names on a site.
const (
	siteEmojiProperty      = "emoji-title-published"
	siteAppearanceProperty = "content-appearance-published"
)

func (r *siteReader) readProperties(ctx context.Context, rec *siteRecord, path string) error {
	return r.client.Each(ctx, confluenceapi.CallProperties, path, nil, "", func(items []json.RawMessage, _ string) error {
		for _, raw := range items {
			var p confluenceapi.Property
			if json.Unmarshal(raw, &p) != nil || p.Key == "" {
				continue
			}
			if len(rec.Properties) < maxKeptProperties {
				rec.Properties = append(rec.Properties, technicalName(digitRun.ReplaceAllString(cell(p.Key), "#"), maxReportKey))
			}
			var text string
			if json.Unmarshal(p.Value, &text) != nil {
				continue
			}
			switch p.Key {
			case siteEmojiProperty:
				rec.Emoji = emojiOf(strings.TrimSpace(cell(text)))
			case siteAppearanceProperty:
				rec.Appearance = strings.TrimSpace(cell(text))
			}
		}
		return nil
	})
}

// readRestriction reads whether an item carries a restriction of its own. Who it names is read in a
// later wave; until then an item with a restriction stays closed to everyone but the importer,
// which is the reading of the backup too (spec 119, D12). Only a state that says it is open opens
// an item: one that cannot be read, or that this importer does not know, comes in closed (spec
// 125, D59).
func (r *siteReader) readRestriction(ctx context.Context, rec *siteRecord, call confluenceapi.Call, path string) error {
	var state confluenceapi.RestrictionState
	err := r.client.GetJSON(ctx, call, path, nil, &state)
	if fatal := r.item(err); fatal != nil {
		return fatal
	}
	if err != nil {
		state.State = ""
	}
	switch state.State {
	case confluenceapi.StateOpen:
	case confluenceapi.StateEditRestricted:
		rec.Restriction = restrictionEdit
	case confluenceapi.StateViewRestricted:
		rec.Restriction = restrictionView
	default:
		rec.Restriction = restrictionView
		r.st.Counts.ClosedUnread++
	}
	return nil
}

// tick is called between small steps of work. It ends a read whose connection was removed, hands the
// rest to a fresh job when this one has worked long enough, and otherwise shows progress and saves
// the snapshot now and then.
func (r *siteReader) tick(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if time.Since(r.began) > r.s.handOverAfter {
		return r.handOver(ctx)
	}
	if time.Since(r.lastProgress) < progressEvery {
		return nil
	}
	r.lastProgress = time.Now()
	if err := r.stillWanted(ctx); err != nil {
		return err
	}
	if err := r.showProgress(ctx); err != nil {
		return err
	}
	if time.Since(r.lastSnapshot) > siteSnapshotEvery {
		return r.save(ctx)
	}
	return nil
}

// stillWanted says, between small steps, that this job still owns the run, that the connection of the
// read is still there and has not lived past its day, and that the administrator who started the read
// still is one.
func (r *siteReader) stillWanted(ctx context.Context) error {
	present, err := r.s.connectionExists(ctx, r.run.ID)
	if err != nil {
		return err
	}
	if !present {
		return errSiteRemoved
	}
	owns, err := r.s.ownsRun(ctx, r.job, r.run.ID, importReading)
	if err != nil {
		return err
	}
	if !owns {
		return errNotOwned
	}
	return r.s.readMayGoOn(ctx, r.run, r.connectedAt)
}

// whileOwned runs write in a transaction that holds the row of the run, and only while the job of this
// read still owns the run, as its start, hand-over and end do (spec 119, D49). A job that lost the run
// gets errNotOwned, writes nothing over the read of the job that has it, and stops.
func (r *siteReader) whileOwned(ctx context.Context, write func(tx pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, r.s.pool, func(tx pgx.Tx) error {
		if err := r.s.requireOwned(ctx, tx, r.job, r.run.ID, importReading, forWrite); err != nil {
			return err
		}
		return write(tx)
	})
}

// showProgress writes how far the read is, for the screen to show. It is shown, not relied on, so only
// the loss of the run is an error for the read.
func (r *siteReader) showProgress(ctx context.Context) error {
	progress := ImportResult{Kind: KindConfluence, Warnings: []string{}, Tree: []ReportPage{}, Total: len(r.st.Records)}
	if r.st.Phase == phaseDetails {
		progress.Done = r.st.Next
	}
	raw, err := json.Marshal(progress)
	if err != nil {
		r.s.log.Error("saving the progress of a read failed", "error", err, "import", r.run.ID)
		return nil
	}
	err = r.whileOwned(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE import_runs SET report = $2 WHERE id = $1 AND NOT (report ? 'confluence')`, r.run.ID, raw)
		return err
	})
	if errors.Is(err, errNotOwned) {
		return err
	}
	if err != nil {
		r.s.log.Error("saving the progress of a read failed", "error", err, "import", r.run.ID)
	}
	return nil
}

// save stores the snapshot, with what the pace of the client went through so far.
func (r *siteReader) save(ctx context.Context) error {
	taken := r.client.TakeStats()
	r.st.Counts.Retried += taken.Retried
	r.st.Counts.Throttled += taken.Throttled
	for kind, n := range taken.Hidden {
		r.st.Counts.NotVisible[kind] += n
	}
	// The job that goes on reads a half read page again, so what this one counted in it is not kept.
	if r.beforePage != nil {
		r.st.Counts.restorePages(*r.beforePage)
	}
	// The row of the run is held while the snapshot is stored, so no other job takes the run over in between.
	write := func(pgx.Tx) error { return r.s.saveSnapshot(ctx, r.run, r.st, r.spool) }
	if err := r.whileOwned(ctx, write); err != nil {
		return fmt.Errorf("exchange: saving the read of a site: %w", err)
	}
	r.lastSnapshot = time.Now()
	return nil
}

// handOver saves the read and queues a fresh job for the rest, in one transaction with nothing else.
func (r *siteReader) handOver(ctx context.Context) error {
	if err := r.save(ctx); err != nil {
		return err
	}
	err := pgx.BeginFunc(ctx, r.s.pool, func(tx pgx.Tx) error {
		held, err := r.s.jobs.Holds(ctx, tx, r.job)
		if err != nil {
			return err
		}
		if !held {
			return errNotOwned
		}
		if locked, err := lockRun(ctx, tx, r.run.ID, forWrite); err != nil || !locked {
			return err
		}
		next, err := r.s.jobs.EnqueueFor(ctx, tx, JobKindSiteRead, importPayload{RunID: r.run.ID}, callerOf(r.run.createdBy, r.job))
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE import_runs SET job_id = $2 WHERE id = $1 AND state = $3 AND `+ownedBy("$4"),
			r.run.ID, next, importReading, r.job.ID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errNotOwned
		}
		return nil
	})
	if err != nil {
		return err
	}
	return errHandedOver
}
