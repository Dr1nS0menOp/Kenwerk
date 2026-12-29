// SPDX-License-Identifier: Apache-2.0

package exchange

// What the write of a space that was read from a site asks the site for, page by page (spec 125, D4):
// the older versions of the page, the replies to its comments and, last, whether the item is
// restricted now. The read kept everything else in the snapshot. Nothing here happens inside a
// transaction, and everything fetched for one page is dropped after it.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/confluenceapi"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/jobs"
)

// What a write of a site says when it cannot go on; each may go on with a new token.
const (
	tokenNeededReason      = "Give a token to go on."
	creatorGoneWriteReason = "The administrator who started this import is not an administrator any more, so it stopped."
	tokenNeededCode        = "import_token_needed"
	siteOrderNewestFirst   = "-modified-date"
)

// errEnoughVersions ends the list of versions when the page holds as much history as one page may.
var errEnoughVersions = errors.New("exchange: enough versions of this page")

// errNoVersionText says that the list gave a version without its text.
var errNoVersionText = errors.New("exchange: a version without its text")

// siteWrite is the write of one run from a site.
type siteWrite struct {
	s           *Service
	job         jobs.Job
	run         ImportRun
	client      *confluenceapi.Client
	connectedAt time.Time
	x           *cfIndex
	// kept is how much of the spool the read left, and end where the next fetched text goes.
	kept, end int64
	// maxUpload is the limit of one file, maxBytes that of all files of a run, and olderFiles says
	// that older versions of files come along.
	maxUpload, maxBytes int64
	olderFiles          bool
	// staged are the downloaded versions of each file, the oldest first. downloaded counts the files
	// this job downloaded.
	staged     map[int64][]stagedVersion
	downloaded int
	// handOverAt is when this job hands the rest on.
	handOverAt time.Time
}

// openSiteWrite opens the connection that a write of run uses. A run whose token was not given for
// the write, or was wiped since, waits for one.
func (s *Service) openSiteWrite(ctx context.Context, j jobs.Job, run ImportRun, x *cfIndex) (*siteWrite, error) {
	conn, err := s.writeConnectionOf(ctx, run.ID)
	if err != nil {
		return nil, err
	}
	end, err := x.spool.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, err
	}
	values, err := s.settings.Get(ctx)
	if err != nil {
		return nil, err
	}
	maxBytes, err := s.maxUnpacked(ctx)
	if err != nil {
		return nil, err
	}
	m, err := mappingOf(run)
	if err != nil {
		return nil, err
	}
	w := &siteWrite{s: s, job: j, run: run, client: s.clientOf(conn), connectedAt: conn.created, x: x, kept: end, end: end,
		maxUpload: values.MaxUploadBytes(), maxBytes: maxBytes, olderFiles: m.OlderFileVersions != nil && *m.OlderFileVersions,
		staged: map[int64][]stagedVersion{}}
	// A pause of the site can be ten minutes long, and the call after it may be wanted no more.
	w.client.BeforeRetry(w.stillWanted)
	return w, w.stillWanted(ctx)
}

// writeConnectionOf is the connection that was given for the write of a run.
func (s *Service) writeConnectionOf(ctx context.Context, id uuid.UUID) (siteConnection, error) {
	var forWrite bool
	err := s.pool.QueryRow(ctx, `SELECT for_write FROM import_connections WHERE id = $1`, id).Scan(&forWrite)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !forWrite {
		return siteConnection{}, apperr.Conflict(tokenNeededCode, tokenNeededReason)
	}
	if err != nil {
		return siteConnection{}, err
	}
	return s.connectionOf(ctx, id)
}

// stillWanted says, between the steps of a page, that this job still owns the run, that the token is
// still there and has not lived past its day, and that the administrator who made the run still is one.
func (w *siteWrite) stillWanted(ctx context.Context) error {
	present, err := w.s.connectionExists(ctx, w.run.ID)
	if err != nil {
		return err
	}
	owns, err := w.s.ownsRun(ctx, w.job, w.run.ID, importRunning)
	if err != nil {
		return err
	}
	// Whoever removed the connection of a running write ended the run with it, so this job owns it no
	// longer. A connection that went while the job still does leaves a run that nothing else would end.
	if !owns {
		return errNotOwned
	}
	if !present {
		return apperr.Conflict(tokenNeededCode, tokenNeededReason)
	}
	if w.s.now().Sub(w.connectedAt) > connectionTTL {
		return apperr.Invalid(expiredWriteReason)
	}
	administers, err := w.s.administers(ctx, identity.Caller{UserID: w.run.createdBy})
	if err != nil {
		return err
	}
	if !administers {
		return apperr.Invalid(creatorGoneWriteReason)
	}
	return nil
}

// ofItem says whether an error concerns one item only, which the page then goes on without. Every
// other error, such as a refused token or a site that asks to wait again and again, ends the write.
func ofItem(err error) bool {
	var e *confluenceapi.Error
	return errors.As(err, &e) && !e.Stops()
}

// prepare puts what the site holds of one item, beyond the snapshot, in the index. drop takes it out
// of the spool again. The restriction is asked last, so that as little time as can be lies between
// the answer and the write.
func (w *siteWrite) prepare(ctx context.Context, it *cfItem) (drop func() error, err error) {
	read := len(w.x.comments[it.id])
	drop = func() error {
		w.end = w.kept
		clear(w.staged)
		delete(w.x.versions, it.id)
		if list := w.x.comments[it.id]; len(list) > read {
			for _, reply := range list[read:] {
				delete(w.x.items, reply.id)
				delete(w.x.inline, reply.id)
			}
			w.x.comments[it.id] = list[:read]
		}
		return w.x.spool.Truncate(w.kept)
	}
	if err := w.stillWanted(ctx); err != nil {
		return drop, err
	}
	if it.placeholder == "" && (it.kind == cfPage || it.kind == cfPost) {
		if err := w.versions(ctx, it); err != nil {
			return drop, err
		}
		if err := w.replies(ctx, it); err != nil {
			return drop, err
		}
		if err := w.files(ctx, it); err != nil {
			return drop, err
		}
	}
	return drop, w.restriction(ctx, it)
}

// keep puts a fetched text in the spool, after what the read left there.
func (w *siteWrite) keep(text string, bodiless bool) (bodySpan, error) {
	span := bodySpan{kind: storageBodyType, set: bodiless || text != "", tooLarge: bodiless || len(text) > maxStorageBodyBytes}
	if span.tooLarge || text == "" {
		return span, nil
	}
	if _, err := w.x.spool.WriteAt([]byte(text), w.end); err != nil {
		return span, err
	}
	span.at, span.size = w.end, int64(len(text))
	w.end += span.size
	return span, nil
}

// itemPath is the path of an item of the site in the collection of its kind, or "" for a kind that
// cannot be asked about.
func itemPath(it *cfItem) string {
	collection := ""
	switch {
	case it.kind == cfFolder:
		collection = "folders"
	case it.placeholder == siteKindWhiteboard:
		collection = "whiteboards"
	case it.placeholder == siteKindDatabase:
		collection = "databases"
	case it.placeholder != "":
		return ""
	case it.kind == cfPost:
		collection = "blogposts"
	default:
		collection = "pages"
	}
	return confluenceapi.V2 + "/" + collection + "/" + idText(it.id)
}

// versions reads the versions of a page and puts the older ones in the index. A version made since
// the read becomes the current one, and is counted.
func (w *siteWrite) versions(ctx context.Context, it *cfItem) error {
	got, err := w.listVersions(ctx, it)
	if err != nil {
		if !ofItem(err) {
			return err
		}
		w.x.site.VersionsUnread++
		return nil
	}
	slices.SortFunc(got, func(a, b *cfItem) int { return a.version - b.version })
	if n := len(got); n > 0 && got[n-1].version > it.version {
		newest := got[n-1]
		w.x.site.ChangedDuring++
		it.title, it.version, it.note = firstOf(newest.title, it.title), newest.version, newest.note
		it.modifier, it.modified, it.body = newest.modifier, newest.modified, newest.body
	}
	// The list may hold the current version as well, which the page has already.
	w.x.versions[it.id] = slices.DeleteFunc(got, func(v *cfItem) bool { return v.version >= it.version })
	return nil
}

// versionList is the list of the versions of one page as far as it has come.
type versionList struct {
	rows []*cfItem
	seen map[int]bool
	size int64
	// read counts the entries of the list, and oldest is the lowest version number among them.
	read, oldest int
	// textless says that a version other than the one that was read came without its text.
	textless bool
}

// listVersions reads the list of versions, newest first, up to as much as a page may keep. The older
// ones are not asked for: their number follows from that of the oldest one read.
func (w *siteWrite) listVersions(ctx context.Context, it *cfItem) ([]*cfItem, error) {
	list := &versionList{seen: map[int]bool{}}
	query := url.Values{"body-format": {"storage"}, "sort": {siteOrderNewestFirst}}
	err := w.client.EachWithBodies(ctx, confluenceapi.CallVersions, itemPath(it)+"/versions", query, "",
		func(items []json.RawMessage, _ string, bodiless bool) error {
			for _, raw := range items {
				if err := w.takeVersion(list, raw, it, bodiless); err != nil {
					return err
				}
			}
			return nil
		})
	if errors.Is(err, errEnoughVersions) {
		err = nil
		if list.oldest == 0 {
			list.oldest = it.version
		}
		w.x.site.OverLimit += max(list.oldest-1, 0)
	}
	// The text that was read stays the text of the page; an empty one would not be true.
	if err == nil && list.textless {
		w.x.site.VersionsUnread++
	}
	return list.rows, err
}

// takeVersion adds one entry of the list of versions, and says when the page has as much as it may
// keep: a page with a very long history must not use up the time of every job that tries it.
func (w *siteWrite) takeVersion(list *versionList, raw json.RawMessage, it *cfItem, bodiless bool) error {
	if err := w.addVersion(list, raw, it, bodiless); err != nil {
		return err
	}
	list.read++
	if list.read >= maxPerItem || list.size > maxVersionBytes {
		return errEnoughVersions
	}
	return nil
}

// addVersion adds one entry of the list of versions, or counts why it stays out.
func (w *siteWrite) addVersion(list *versionList, raw json.RawMessage, it *cfItem, bodiless bool) error {
	row, err := w.versionRow(raw, it, bodiless)
	if row != nil && (list.oldest == 0 || row.version < list.oldest) {
		list.oldest = row.version
	}
	if errors.Is(err, errNoVersionText) {
		list.textless = list.textless || row.version != it.version
		return nil
	}
	if err != nil {
		return err
	}
	if row == nil || list.seen[row.version] {
		w.x.site.Unusable[confluenceapi.CallVersions.Kind]++
		return nil
	}
	list.seen[row.version] = true
	list.rows = append(list.rows, row)
	list.size += row.body.size
	return nil
}

// versionRow is one entry of the list of versions as a row of the index, or nil for one that is no use.
func (w *siteWrite) versionRow(raw json.RawMessage, it *cfItem, bodiless bool) (*cfItem, error) {
	var v confluenceapi.ContentVersion
	if json.Unmarshal(raw, &v) != nil || v.Number < 1 {
		return nil, nil
	}
	content := v.Page
	if it.kind == cfPost {
		content = v.Blogpost
	}
	var title, text string
	if content != nil && content.Body.Storage != nil {
		title, text = cell(content.Title), content.Body.Storage.Value
	} else if !bodiless {
		return &cfItem{version: v.Number}, errNoVersionText
	}
	body, err := w.keep(text, bodiless)
	if err != nil {
		return nil, err
	}
	author := w.x.intern(v.AuthorID)
	w.x.noteAccounts(v.AuthorID)
	return &cfItem{id: it.id, kind: it.kind, version: v.Number, title: title, note: string(cutRunes([]rune(cell(v.Message)), maxVersionNote)),
		creator: author, modifier: author, created: moment(v.CreatedAt), modified: moment(v.CreatedAt), body: body}, nil
}

// replies reads the replies of each comment of a page, and the replies to those, up to as many
// comments as a page keeps.
func (w *siteWrite) replies(ctx context.Context, it *cfItem) error {
	// The list grows while it is walked, so that the replies to a reply are asked for too.
	for i := 0; i < len(w.x.comments[it.id]); i++ {
		parent := w.x.comments[it.id][i]
		if err := w.stillWanted(ctx); err != nil {
			return err
		}
		err := w.repliesTo(ctx, it, parent)
		if err == nil {
			continue
		}
		if !ofItem(err) {
			return err
		}
		w.x.site.RepliesUnread++
	}
	return nil
}

func (w *siteWrite) repliesTo(ctx context.Context, page, parent *cfItem) error {
	collection := "footer-comments"
	if w.x.inline[parent.id] {
		collection = "inline-comments"
	}
	path := confluenceapi.V2 + "/" + collection + "/" + idText(parent.id) + "/children"
	return w.client.EachWithBodies(ctx, confluenceapi.CallReplies, path, url.Values{"body-format": {"storage"}}, "",
		func(items []json.RawMessage, _ string, bodiless bool) error {
			for _, raw := range items {
				var c confluenceapi.Comment
				if json.Unmarshal(raw, &c) != nil {
					w.x.site.Unusable[confluenceapi.CallReplies.Kind]++
					continue
				}
				id, ok := parseID(c.ID)
				// A comment already known is not taken twice, which also ends a loop of replies.
				if !ok || w.x.items[id] != nil {
					continue
				}
				if len(w.x.comments[page.id]) >= maxPerItem {
					w.x.site.OverLimit++
					continue
				}
				body, err := w.keep(c.Body.Storage.Value, bodiless)
				if err != nil {
					return err
				}
				w.x.noteAccounts(c.Version.AuthorID)
				reply := &cfItem{id: id, kind: cfComment, owner: page.id, replyTo: parent.id, creator: w.x.intern(c.Version.AuthorID),
					created: moment(c.Version.CreatedAt), body: body}
				w.x.items[id] = reply
				w.x.inline[id] = w.x.inline[parent.id]
				w.x.comments[page.id] = append(w.x.comments[page.id], reply)
			}
			return nil
		})
}

// restriction asks again whether an item is restricted, and keeps the more closed of what the read
// found and what the site says now. Only a clear answer that it is open leaves it open (spec 125, D59).
func (w *siteWrite) restriction(ctx context.Context, it *cfItem) error {
	path := itemPath(it)
	before := w.restrictionOf(it)
	if path == "" || before == restrictionView {
		return nil
	}
	var state confluenceapi.RestrictionState
	err := w.client.GetJSON(ctx, stateCallOf(it), path+"/restriction-state", nil, &state)
	if err != nil {
		if !ofItem(err) {
			return err
		}
		state.State = ""
	}
	switch state.State {
	case confluenceapi.StateOpen:
		return nil
	case confluenceapi.StateEditRestricted:
		w.x.restrictions[it.id] = []cfRestriction{{kind: restrictionEdit}}
		return nil
	case confluenceapi.StateViewRestricted:
	default:
		w.x.site.ClosedUnread++
	}
	w.x.restrictions[it.id] = []cfRestriction{{kind: restrictionView}}
	return nil
}

func (w *siteWrite) restrictionOf(it *cfItem) string {
	if list := w.x.restrictions[it.id]; len(list) > 0 {
		return list[0].kind
	}
	return ""
}

func stateCallOf(it *cfItem) confluenceapi.Call {
	switch {
	case it.kind == cfFolder:
		return confluenceapi.CallFolderState
	case it.placeholder == siteKindWhiteboard:
		return confluenceapi.CallWhiteboardState
	case it.placeholder == siteKindDatabase:
		return confluenceapi.CallDatabaseState
	}
	return confluenceapi.CallRestrictionState
}

// siteWriteFailure is what a write of a site ends with for err: the sentence of the site's client, which
// holds no address and no token, and any other error as it is.
func siteWriteFailure(err error) error {
	var e *confluenceapi.Error
	if errors.As(err, &e) {
		return apperr.Invalid(e.Error())
	}
	return err
}

// replySources are the source keys and ids here of the replies of a page, which the space did not
// have when its ids were made. They are recorded with the page, for a later catch-up.
func replySources(p *cfPlanner, it *cfItem) (sources []string, targets []uuid.UUID) {
	for _, c := range p.x.comments[it.id] {
		if c.replyTo != 0 {
			sources = append(sources, sourceKey(cfComment, c.id))
			targets = append(targets, p.target(cfComment, c.id))
		}
	}
	return sources, targets
}
