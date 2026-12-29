// SPDX-License-Identifier: Apache-2.0

// Package attachments stores files on pages (spec 003). Access always follows
// the page. Uploaded files are never trusted: the type comes from the content,
// and only a few raster image types are ever shown inline.
package attachments

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/outbox"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/plaintext"
	"github.com/kenwerk/kenwerk/internal/search"
	"github.com/kenwerk/kenwerk/internal/settings"
	"github.com/kenwerk/kenwerk/internal/storage"
	"github.com/kenwerk/kenwerk/internal/trash"
)

// Attachment is a file on a page.
type Attachment struct {
	ID          uuid.UUID `json:"id"`
	PageID      uuid.UUID `json:"page_id"`
	SpaceID     uuid.UUID `json:"space_id"`
	Filename    string    `json:"filename"`
	Version     int       `json:"version"`
	Size        int64     `json:"size"`
	ContentType string    `json:"content_type"`
	Inline      bool      `json:"inline"`
	Office      bool      `json:"office"`
	CreatedBy   uuid.UUID `json:"created_by"`
	UpdatedAt   time.Time `json:"updated_at"`
	// SHA256 is the hash of the current version, in hex. It is the file's ETag.
	SHA256 string `json:"-"`
	// Quarantine is QuarantinePending or QuarantineRejected while the current version cannot
	// be opened because of the virus scanner, and empty otherwise (spec 111).
	Quarantine string `json:"quarantine,omitempty"`
}

// Service manages attachments.
type Service struct {
	pool  db.Pool
	perms *permissions.Service
	// store refuses a file in quarantine; raw does not, and only the scanner and copies that
	// carry the quarantine along read through it (spec 111).
	store      storage.Store
	raw        storage.Store
	settings   *settings.Service
	instanceID uuid.UUID
	changes    ContentChanges
	holdKey    HoldSpace
	scanning   Scanning
	// copyMarks is where a copy remembers the files it stores; see MarkCopiesOver.
	copyMarks db.Pool
}

// NewService creates the service.
func NewService(pool db.Pool, perms *permissions.Service, store storage.Store, st *settings.Service, instanceID uuid.UUID) *Service {
	return &Service{pool: pool, perms: perms, store: gatedStore{Store: store, pool: pool}, raw: store, settings: st, instanceID: instanceID,
		copyMarks: pool}
}

// MarkCopiesOver makes copies remember the files they store through p, a pool apart from the
// one the copy runs on, so a copy holding the last connection of its pool still goes on.
// Without it, the marks take a connection of the pool of the service.
func (s *Service) MarkCopiesOver(p db.Pool) { s.copyMarks = p }

// inlineTypes are the only types a browser may ever display from us. SVG is not
// here: it can carry scripts.
var inlineTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true}

// IsInline reports whether a detected content type may be shown in the browser.
func IsInline(contentType string) bool { return inlineTypes[contentType] }

// IsImageOf reports whether an attachment is an active image on this page, which
// is what a page may show as its header.
func (s *Service) IsImageOf(ctx context.Context, q db.Querier, id, pageID uuid.UUID) (bool, error) {
	var contentType string
	err := q.QueryRow(ctx, `SELECT v.content_type FROM attachments a
		JOIN attachment_versions v ON v.attachment_id = a.id AND v.number = a.current_version
		WHERE a.id = $1 AND a.page_id = $2 AND a.status = 'active'`, id, pageID).Scan(&contentType)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return IsInline(contentType), err
}

// MoveToSpace keeps the files of moved pages in step with their pages, inside the
// transaction of the move. The target must have room for everything they store
// (spec 047, D21).
func (s *Service) MoveToSpace(ctx context.Context, tx pgx.Tx, pageIDs []uuid.UUID, spaceID uuid.UUID) error {
	var size int64
	if err := tx.QueryRow(ctx, movedBytesSQL, pageIDs, spaceID).Scan(&size); err != nil {
		return err
	}
	if err := requireRoom(ctx, tx, spaceID, size); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, "UPDATE attachments SET space_id = $2 WHERE page_id = ANY($1)", pageIDs, spaceID)
	return err
}

// Found is a file that matched a quick search.
type Found struct {
	ID        uuid.UUID `json:"id"`
	Filename  string    `json:"filename"`
	PageID    uuid.UUID `json:"page_id"`
	PageTitle string    `json:"page_title"`
	SpaceName string    `json:"space_name"`
	UpdatedAt time.Time `json:"updated_at"`
}

// fileMatches is how many files by that word count as few: those are sorted as they
// are. More than that means a common word, and the newest files settle it at once.
const fileMatches = 500

// recentFiles is how many of the newest files a common word looks through.
const recentFiles = "2000"

// fileWords matches the index on attachments: the words of a name, split at its signs.
const fileWords = nameWords + ` @@ to_tsquery('simple', $2)`

// nameWords are the words of a name in every spelling, the way the index on attachments holds them.
const nameWords = `search_vector(translate(a.filename, '-_.()[]', '       '))`

// fileNameWords is the same match for the Files screen, so a name is found the same way
// everywhere: whole words, and the start of the last word typed (ADR-037).
const fileNameWords = nameWords + ` @@ to_tsquery('simple', $3)`

// asTypedFirst puts the names that hold the words as they were typed before those that hold them in
// another spelling (spec 080, FX55). words is the placeholder for the words as typed.
func asTypedFirst(words string) string { return holdsAsTyped(words) + ` DESC, ` }

// holdsAsTyped finds nothing in another spelling: that stands in nameWords behind a letter of its own.
func holdsAsTyped(words string) string { return nameWords + ` @@ to_tsquery('simple', ` + words + `)` }

// holdsName and nearName are how a name is found past its words, the same in the quick box
// and on the Files screen (spec 047, D14): a name that holds the typed text, and from five
// letters on also a name near the typed words. like and text are placeholders for
// search.LikeOf and search.FoldedText.
func holdsName(like string) string {
	return `(search_fold(a.filename) LIKE ` + like + `)`
}

func nearName(like, text string) string {
	return `(search_fold(a.filename) LIKE ` + like + ` OR search_fold(a.filename) %> ` + text + `)`
}

// pastWords is the condition for typed text: holdsName, or nearName when it is long enough
// to be a typo. The names and the typed text are compared without accents.
func pastWords(text, like, typed string) string {
	if search.TypoLength(text) {
		return nearName(like, typed)
	}
	return holdsName(like)
}

// nearNameOrder puts the names that hold the text before those that are only near it, the
// closest first, then the newest.
func nearNameOrder(like, text string) string {
	return `search_fold(a.filename) LIKE ` + like + ` DESC, word_similarity(` + text + `, search_fold(a.filename)) DESC, a.updated_at DESC, a.id`
}

// withNearThreshold runs a statement that uses %> with the threshold of search, which is
// a setting of the transaction.
func (s *Service) withNearThreshold(ctx context.Context, fn func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SET LOCAL pg_trgm.word_similarity_threshold = "+search.NearThreshold); err != nil {
			return err
		}
		return fn(tx)
	})
}

// fileRows reads the files that meet match, in the given order. match and order speak of
// a file as a, and may use $2 and up; $1 is the person, $3 a space or NULL, and spaces names the
// parameter that holds the spaces of the credential (spec 096). The files
// that match are picked first, and perm_listed_pages is asked once about their pages: as
// a condition on each file it checked the person's spaces again for every one, and took
// up to a second for a common word (spec 050). The same goes for the files that only the
// working version holds: perm_unpinned_files is asked of those pages only, as it read every
// pin of the instance before (spec 122, PF2f).
func fileRows(match, order, spaces string) string {
	return `WITH picked AS MATERIALIZED (
		SELECT a.id, a.filename, a.page_id, a.space_id, a.updated_at FROM attachments a
		WHERE a.status = 'active' AND ($3::uuid IS NULL OR a.space_id = $3) AND ` + match + `)
	SELECT a.id, a.filename, a.page_id, p.title, sp.name, a.updated_at
	FROM picked a
	JOIN pages p ON p.id = a.page_id
	JOIN spaces sp ON sp.id = a.space_id
	WHERE sp.status = 'active'
	  AND a.page_id IN (SELECT v.page_id FROM perm_listed_pages($1, ` + spaces + `) v
		WHERE v.page_id = ANY (ARRAY(SELECT DISTINCT page_id FROM picked)))
	  AND a.id NOT IN (SELECT x.attachment_id FROM perm_unpinned_files($1, ARRAY(SELECT DISTINCT page_id FROM picked)) x)
	ORDER BY ` + order
}

// Find looks for files by the words of their name, or a label, on pages the user may see.
// A zero spaceID means every space. Files in archived spaces stay out of quick search
// (SPC-069). It runs while someone types, so it never reads all files (spec 028). It runs in the
// transaction of the box, which sets the threshold of "near" for the rest of it (spec 122, PF2f).
func (s *Service) Find(ctx context.Context, tx pgx.Tx, c identity.Caller, text string, spaceID uuid.UUID, limit int) ([]Found, error) {
	var within *uuid.UUID
	if spaceID != uuid.Nil {
		within = &spaceID
	}
	found, err := findByWords(ctx, tx, c, text, within, limit)
	if err != nil || len(found) >= limit || !search.NearLength(text) {
		return found, err
	}
	seen := make([]uuid.UUID, len(found))
	for i, f := range found {
		seen[i] = f.ID
	}
	if _, err := tx.Exec(ctx, "SET LOCAL pg_trgm.word_similarity_threshold = "+search.NearThreshold); err != nil {
		return found, err
	}
	rows, err := tx.Query(ctx, fileRows(`a.id <> ALL($6) AND `+pastWords(text, "$2", "$5"), nearNameOrder("$2", "$5")+` LIMIT $4`, "$7"),
		c.UserID, search.LikeOf(text), within, limit-len(found), search.FoldedText(text), seen, permissions.CredentialSpaces(ctx))
	if err != nil {
		return found, err
	}
	more, err := collectFound(rows)
	return append(found, more...), err
}

// findByWords finds files by the words of their name, or a label.
func findByWords(ctx context.Context, q db.Querier, c identity.Caller, text string, within *uuid.UUID, limit int) ([]Found, error) {
	words, asTyped := search.Prefixes(text)
	rows, err := q.Query(ctx, `SELECT a.id FROM attachments a WHERE a.status = 'active' AND `+fileWords+`
		UNION SELECT l.attachment_id FROM attachment_labels l WHERE l.label = lower($1) LIMIT $3`, text, words, fileMatches+1)
	if err != nil {
		return nil, err
	}
	few, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return nil, err
	}
	if len(few) > fileMatches {
		// A common word: the newest files hold enough of them, and only those are read.
		rows, err = q.Query(ctx, fileRows(`a.id IN (SELECT a.id FROM (SELECT * FROM attachments ORDER BY updated_at DESC, id LIMIT `+recentFiles+`) a
			WHERE `+fileWords+`)`, asTypedFirst("$6")+`a.updated_at DESC, a.id LIMIT $4`, "$5"), c.UserID, words, within, limit, permissions.CredentialSpaces(ctx), asTyped)
		if err != nil {
			return nil, err
		}
		found, err := collectFound(rows)
		if err != nil || len(found) == limit {
			return found, err
		}
	}
	rows, err = q.Query(ctx, fileRows(`a.id = ANY($2)`, asTypedFirst("$6")+`a.updated_at DESC, a.id LIMIT $4`, "$5"), c.UserID, few, within, limit,
		permissions.CredentialSpaces(ctx), asTyped)
	if err != nil {
		return nil, err
	}
	return collectFound(rows)
}

func collectFound(rows pgx.Rows) ([]Found, error) {
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Found, error) {
		var f Found
		err := r.Scan(&f.ID, &f.Filename, &f.PageID, &f.PageTitle, &f.SpaceName, &f.UpdatedAt)
		return f, err
	})
	if out == nil {
		out = []Found{}
	}
	return out, err
}

// cleanFilename keeps a usable display name. Names are only ever shown, never
// used as a path, but a clean name protects whoever downloads the file.
func cleanFilename(name string) (string, error) {
	name = tidyName(name)
	if name == "" || name == "." || name == ".." || name == "/" {
		return "", apperr.Invalid("The file needs a name.")
	}
	if len(name) > maxNameBytes {
		return "", apperr.Invalid("The file name is longer than 255 bytes.")
	}
	return name, nil
}

// maxNameBytes is how long the name of a file may be.
const maxNameBytes = 255

// tidyName takes out of a name what no file name holds.
func tidyName(name string) string {
	name = strings.ReplaceAll(plaintext.WithoutDirectionMarks(name), `\`, "/")
	name = path.Base(strings.TrimSpace(name))
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == utf8.RuneError {
			return -1
		}
		return r
	}, name)
	return strings.TrimSpace(name)
}

// FitName cuts the name of an imported file to what a file here may have, between two characters,
// and keeps its extension.
func FitName(name string) string {
	if len(name) <= maxNameBytes {
		return name
	}
	extension := path.Ext(name)
	if len(extension) >= maxNameBytes {
		extension = ""
	}
	keep := maxNameBytes - len(extension)
	for keep > 0 && !utf8.RuneStart(name[keep]) {
		keep--
	}
	return name[:keep] + extension
}

// importedName is cleanFilename for a file of an import, whose long name is cut instead of refused.
func importedName(name string) (string, error) { return cleanFilename(FitName(tidyName(name))) }

func (s *Service) pageSpace(ctx context.Context, q db.Querier, pageID uuid.UUID) (uuid.UUID, error) {
	var spaceID uuid.UUID
	err := q.QueryRow(ctx, "SELECT space_id FROM pages WHERE id = $1", pageID).Scan(&spaceID)
	if errors.Is(err, pgx.ErrNoRows) {
		return spaceID, apperr.NotFound()
	}
	return spaceID, err
}

func (s *Service) reindexNames(ctx context.Context, tx pgx.Tx, pageID uuid.UUID) error {
	return search.RefreshNames(ctx, tx, pageID)
}

// reindexPages is reindexNames for several pages, by id: two requests that write the search rows of the same
// pages then take turns at the first.
func (s *Service) reindexPages(ctx context.Context, tx pgx.Tx, pageIDs ...uuid.UUID) error {
	slices.SortFunc(pageIDs, byID)
	for _, id := range slices.Compact(pageIDs) {
		if err := s.reindexNames(ctx, tx, id); err != nil {
			return err
		}
	}
	return nil
}

// incoming is a file in storage that no page holds yet.
type incoming struct {
	key         string
	contentType string
	size        int64
	sha256      []byte
}

// receive stores what came in, after looking for a blocked type in the content and in
// each of the names. The caller removes it again if it does not end up on a page.
func (s *Service) receive(ctx context.Context, spaceID uuid.UUID, names []string, body io.Reader) (incoming, error) {
	limit, err := s.allowanceFor(ctx, spaceID)
	if err != nil {
		return incoming{}, err
	}
	if limit.bytes <= 0 {
		return incoming{}, limit.refusal
	}
	reader := bufio.NewReaderSize(body, 512)
	head, err := reader.Peek(512)
	if err != nil && !errors.Is(err, io.EOF) {
		return incoming{}, err
	}
	contentType, _, _ := strings.Cut(http.DetectContentType(head), ";")
	blocked, err := s.settings.BlockedFileTypes(ctx)
	if err != nil {
		return incoming{}, err
	}
	for _, name := range names {
		if isBlocked(blocked, name, contentType, head) {
			return incoming{}, errBlocked()
		}
	}
	key := "attachments/" + ids.New().String()
	obj, err := s.store.Put(ctx, key, reader, limit.bytes)
	if errors.Is(err, storage.ErrTooLarge) {
		return incoming{}, limit.refusal
	}
	if err != nil {
		return incoming{}, err
	}
	return incoming{key: key, contentType: contentType, size: obj.Size, sha256: obj.SHA256}, nil
}

// addVersion makes a stored file the next version, with all that goes with it, and announces it.
func (s *Service) addVersion(ctx context.Context, tx pgx.Tx, c identity.Caller, a Attachment, in incoming) error {
	if err := s.addVersionUnannounced(ctx, tx, c, a, in); err != nil {
		return err
	}
	if _, err := audit.Record(ctx, tx, c.Event("attachment.uploaded", "attachment", a.ID.String(), a.SpaceID.String(), map[string]any{
		"page_id": a.PageID, "filename": a.Filename, "version": a.Version, "size": in.size, "content_type": in.contentType})); err != nil {
		return err
	}
	_, err := outbox.Enqueue(ctx, tx, "attachment.uploaded", map[string]any{"attachment_id": a.ID, "page_id": a.PageID, "space_id": a.SpaceID, "actor_id": c.UserID})
	return err
}

// addVersionUnannounced is addVersion without the audit event and the event for rules and webhooks.
func (s *Service) addVersionUnannounced(ctx context.Context, tx pgx.Tx, c identity.Caller, a Attachment, in incoming) error {
	if _, err := tx.Exec(ctx, `INSERT INTO attachment_versions (id, attachment_id, number, object_key, sha256, size, content_type, uploaded_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, ids.New(), a.ID, a.Version, in.key, in.sha256, in.size, in.contentType, c.UserID); err != nil {
		return err
	}
	if err := quarantineNew(ctx, tx, a.ID, in.key); err != nil {
		return err
	}
	if err := s.reindexNames(ctx, tx, a.PageID); err != nil {
		return err
	}
	action := eventVersion
	if a.Version == 1 {
		action = eventAdded
	}
	return addEvent(ctx, tx, c, a.PageID, a.ID, a.Filename, action)
}

// Upload stores a file on a page. A file with the same name gets a new version.
func (s *Service) Upload(ctx context.Context, c identity.Caller, pageID uuid.UUID, filename string, body io.Reader) (Attachment, error) {
	if err := s.perms.RequirePage(ctx, s.pool, c.UserID, pageID, permissions.AttachmentAdd, uuid.Nil); err != nil {
		return Attachment{}, err
	}
	// The kind of a page with a file of its own never changes, so asking once is enough.
	if err := refuseOfficeItem(ctx, s.pool, pageID); err != nil {
		return Attachment{}, err
	}
	name, err := cleanFilename(filename)
	if err != nil {
		return Attachment{}, err
	}
	spaceID, err := s.pageSpace(ctx, s.pool, pageID)
	if err != nil {
		return Attachment{}, err
	}
	in, err := s.receive(ctx, spaceID, []string{name}, body)
	if err != nil {
		return Attachment{}, err
	}
	var a Attachment
	err = s.inPlace(ctx, func(tx pgx.Tx) error {
		// Checked again: the rights may have changed during a long upload.
		if err := s.perms.RequirePage(ctx, tx, c.UserID, pageID, permissions.AttachmentAdd, uuid.Nil); err != nil {
			return err
		}
		target, err := s.holdTarget(ctx, tx, pageID, name, in.size)
		if err != nil {
			return err
		}
		if err := s.writeUpload(ctx, tx, c, &target); err != nil {
			return err
		}
		if err := s.addVersion(ctx, tx, c, target, in); err != nil {
			return err
		}
		if err := s.fileChanged(ctx, tx, c, pageID, target.ID); err != nil {
			return err
		}
		a, err = get(ctx, tx, target.ID)
		return err
	})
	if err != nil {
		return Attachment{}, errors.Join(err, storage.QueueRolledBack(ctx, s.pool, []string{in.key}))
	}
	return a, nil
}

// holdTarget locks what an upload to a page writes, after a check that the space has room for it. It gives
// the file as the upload makes it: the next version of the file with this name, or version 1 of a file
// without an id.
func (s *Service) holdTarget(ctx context.Context, tx pgx.Tx, pageID uuid.UUID, name string, size int64) (Attachment, error) {
	spaceID, err := s.pageSpace(ctx, tx, pageID)
	if err != nil {
		return Attachment{}, err
	}
	if err := requireRoom(ctx, tx, spaceID, size); err != nil {
		return Attachment{}, err
	}
	if err := s.holdSpace(ctx, tx, spaceID); err != nil {
		return Attachment{}, err
	}
	a := Attachment{PageID: pageID, SpaceID: spaceID, Filename: name, Version: 1}
	err = tx.QueryRow(ctx, `SELECT id, current_version + 1 FROM attachments
		WHERE page_id = $1 AND lower(filename) = lower($2) AND status = 'active' FOR NO KEY UPDATE`, pageID, name).Scan(&a.ID, &a.Version)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return Attachment{}, err
	}
	return a, s.holdPageIn(ctx, tx, pageID, spaceID)
}

// writeUpload writes the row of a file as holdTarget gave it, and gives a new file its id.
func (s *Service) writeUpload(ctx context.Context, tx pgx.Tx, c identity.Caller, a *Attachment) error {
	if a.ID != uuid.Nil {
		// The existing row keeps its creator; "delete own" follows who started it.
		_, err := tx.Exec(ctx, "UPDATE attachments SET current_version = $2, updated_at = now() WHERE id = $1", a.ID, a.Version)
		return err
	}
	a.ID = ids.New()
	_, err := tx.Exec(ctx, `INSERT INTO attachments (id, origin_instance_id, space_id, page_id, filename, status, created_by)
		VALUES ($1, $2, $3, $4, $5, 'active', $6)`, a.ID, s.instanceID, a.SpaceID, a.PageID, a.Filename, c.UserID)
	return takenOr(err) // someone may have given a file this name while the upload waited for the page
}

// AddVersion makes a file the next version of one that exists, whatever it was called
// (FIL-013). The name stays, so tiles and links stay right, but the name it came with
// still counts for blocked types.
func (s *Service) AddVersion(ctx context.Context, c identity.Caller, id uuid.UUID, droppedName string, body io.Reader) (Attachment, error) {
	current, err := get(ctx, s.pool, id)
	if err != nil {
		return Attachment{}, err
	}
	if err := s.perms.RequirePage(ctx, s.pool, c.UserID, current.PageID, permissions.AttachmentAdd, uuid.Nil); err != nil {
		return Attachment{}, err
	}
	if err := refuseOfficeItem(ctx, s.pool, current.PageID); err != nil {
		return Attachment{}, err
	}
	name, err := cleanFilename(droppedName)
	if err != nil {
		return Attachment{}, err
	}
	in, err := s.receive(ctx, current.SpaceID, []string{current.Filename, name}, body)
	if err != nil {
		return Attachment{}, err
	}
	var out Attachment
	err = s.inPlace(ctx, func(tx pgx.Tx) error {
		if err := s.holdToGrow(ctx, tx, id); err != nil {
			return err
		}
		a, err := get(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := s.addReceived(ctx, tx, c, a, in, PlaceNew); err != nil {
			return err
		}
		out, err = get(ctx, tx, id)
		return err
	})
	if err != nil {
		return Attachment{}, errors.Join(err, storage.QueueRolledBack(ctx, s.pool, []string{in.key}))
	}
	return out, nil
}

const (
	selectColumns = `a.id, a.page_id, a.space_id, a.filename, a.current_version, v.size, v.content_type, a.created_by, a.updated_at, encode(v.sha256, 'hex'),
		COALESCE(q.state, '')`
	selectFrom = `FROM attachments a JOIN attachment_versions v ON v.attachment_id = a.id AND v.number = a.current_version
		LEFT JOIN file_quarantine q ON q.object_key = v.object_key`
	selectSQL = `SELECT ` + selectColumns + ` ` + selectFrom
	labelsSQL = `COALESCE((SELECT array_agg(l.label ORDER BY l.label) FROM attachment_labels l WHERE l.attachment_id = a.id), '{}')`
)

func scan(r pgx.Row) (Attachment, error) {
	var a Attachment
	err := r.Scan(&a.ID, &a.PageID, &a.SpaceID, &a.Filename, &a.Version, &a.Size, &a.ContentType, &a.CreatedBy, &a.UpdatedAt, &a.SHA256, &a.Quarantine)
	a.Inline = IsInline(a.ContentType)
	a.Office = IsOffice(a.Filename)
	return a, err
}

func get(ctx context.Context, q db.Querier, id uuid.UUID) (Attachment, error) {
	a, err := scan(q.QueryRow(ctx, selectSQL+" WHERE a.id = $1 AND a.status = 'active'", id))
	if errors.Is(err, pgx.ErrNoRows) {
		return a, apperr.NotFound()
	}
	return a, err
}

// List returns a page's files, as this person gets them: a reader of a controlled page gets
// the files of the approved version (DOC-510).
func (s *Service) List(ctx context.Context, c identity.Caller, pageID uuid.UUID) ([]Attachment, error) {
	if err := s.perms.RequirePage(ctx, s.pool, c.UserID, pageID, permissions.ActionPageView, uuid.Nil); err != nil {
		return nil, err
	}
	list, err := s.ListForPage(ctx, pageID)
	if err != nil {
		return nil, err
	}
	p, err := s.pinsFor(ctx, s.pool, c, pageID)
	if err != nil {
		return nil, err
	}
	return keepPinned(ctx, s.pool, list, p, func(a *Attachment) *Attachment { return a })
}

// ListForPage lists without a check, for callers that have already checked.
func (s *Service) ListForPage(ctx context.Context, pageID uuid.UUID) ([]Attachment, error) {
	rows, err := s.pool.Query(ctx, selectSQL+" WHERE a.page_id = $1 AND a.status = 'active' ORDER BY lower(a.filename)", pageID)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Attachment, error) { return scan(r) })
	if out == nil {
		out = []Attachment{}
	}
	return out, err
}

// Open returns a file for reading. Downloads are audited; inline display of an
// image inside a page is not, as it counts as viewing the page.
func (s *Service) Open(ctx context.Context, c identity.Caller, id uuid.UUID, download bool) (Attachment, io.ReadSeekCloser, error) {
	a, err := s.viewable(ctx, c, id)
	if err != nil {
		return a, nil, err
	}
	f, err := s.OpenUnchecked(ctx, a)
	if err != nil {
		return a, nil, err
	}
	if download {
		err := audit.RecordStandalone(ctx, s.pool, c.Event("attachment.downloaded", "attachment", id.String(), a.SpaceID.String(),
			map[string]any{"page_id": a.PageID, "filename": a.Filename, "version": a.Version}))
		if err != nil {
			_ = f.Close()
			return a, nil, err
		}
	}
	return a, f, nil
}

// OpenOfPages opens a file that belongs to one of several pages, such as the hidden pages
// of a template and its entries (spec 074). It is for a module with a rule of its own,
// such as templates, whose pages the access rule refuses on purpose. A file of any other
// page is not found.
func (s *Service) OpenOfPages(ctx context.Context, pageIDs []uuid.UUID, id uuid.UUID) (Attachment, io.ReadSeekCloser, error) {
	a, err := get(ctx, s.pool, id)
	if err != nil {
		return a, nil, err
	}
	if !slices.Contains(pageIDs, a.PageID) {
		return a, nil, apperr.NotFound()
	}
	f, err := s.OpenUnchecked(ctx, a)
	return a, f, err
}

// OpenUnchecked reads the current version, for callers that have already checked.
func (s *Service) OpenUnchecked(ctx context.Context, a Attachment) (io.ReadSeekCloser, error) {
	var key string
	if err := s.pool.QueryRow(ctx, "SELECT object_key FROM attachment_versions WHERE attachment_id = $1 AND number = $2", a.ID, a.Version).Scan(&key); err != nil {
		return nil, err
	}
	f, err := s.store.Open(ctx, key)
	if errors.Is(err, storage.ErrNotFound) {
		return nil, apperr.NotFound()
	}
	return f, err
}

// Delete sends a file to the trash.
func (s *Service) Delete(ctx context.Context, c identity.Caller, id uuid.UUID) error {
	retention, err := s.settings.TrashRetention(ctx)
	if err != nil {
		return err
	}
	return s.inPlace(ctx, func(tx pgx.Tx) error {
		// The rights come first, so nobody waits without them, and again on the page the file is on after the wait.
		seen, err := get(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := s.perms.RequirePage(ctx, tx, c.UserID, seen.PageID, permissions.ActionAttachmentDelete, seen.CreatedBy); err != nil {
			return err
		}
		a, err := s.holdToDelete(ctx, tx, seen)
		if err != nil {
			return err
		}
		if err := s.perms.RequirePage(ctx, tx, c.UserID, a.PageID, permissions.ActionAttachmentDelete, a.CreatedBy); err != nil {
			return err
		}
		if err := refuseOfficeItem(ctx, tx, a.PageID); err != nil {
			return err
		}
		if err := requireNotPinned(ctx, tx, a, 0); err != nil {
			return err
		}
		return s.trashOne(ctx, tx, c, a, retention)
	})
}

// trashOne does the work of a delete. The caller holds the file, read it after that, and has checked the rights.
func (s *Service) trashOne(ctx context.Context, tx pgx.Tx, c identity.Caller, a Attachment, retention time.Duration) error {
	if err := s.trashUnindexed(ctx, tx, c, a, retention); err != nil {
		return err
	}
	return s.reindexNames(ctx, tx, a.PageID)
}

// trashUnindexed is trashOne for a caller that takes the name out of the search itself.
func (s *Service) trashUnindexed(ctx context.Context, tx pgx.Tx, c identity.Caller, a Attachment, retention time.Duration) error {
	item, err := trash.Add(ctx, tx, trash.Item{SpaceID: a.SpaceID, ObjectType: trash.TypeAttachment, ObjectID: a.ID,
		Title: a.Filename, DeletedBy: c.UserID}, retention)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "UPDATE attachments SET status = 'trashed', trash_item_id = $2, updated_at = now() WHERE id = $1", a.ID, item); err != nil {
		return err
	}
	if _, err := audit.Record(ctx, tx, c.Event("attachment.trashed", "attachment", a.ID.String(), a.SpaceID.String(),
		map[string]any{"page_id": a.PageID, "filename": a.Filename})); err != nil {
		return err
	}
	if _, err := outbox.Enqueue(ctx, tx, "attachment.trashed", map[string]any{"attachment_id": a.ID, "page_id": a.PageID, "space_id": a.SpaceID, "actor_id": c.UserID}); err != nil {
		return err
	}
	return addEvent(ctx, tx, c, a.PageID, a.ID, a.Filename, eventRemoved)
}

// Restore implements trash.Handler.
func (s *Service) Restore(ctx context.Context, tx pgx.Tx, c identity.Caller, it trash.Item) error {
	var pageID uuid.UUID
	var pageStatus, filename string
	err := tx.QueryRow(ctx, `SELECT a.page_id, p.status, a.filename FROM attachments a JOIN pages p ON p.id = a.page_id WHERE a.id = $1`, it.ObjectID).
		Scan(&pageID, &pageStatus, &filename)
	if errors.Is(err, pgx.ErrNoRows) {
		return apperr.NotFound()
	}
	if err != nil {
		return err
	}
	if pageStatus == "trashed" {
		return apperr.Conflict("parent_in_trash", "The page of this file is in the trash. Restore the page first.")
	}
	tag, err := tx.Exec(ctx, "UPDATE attachments SET status = 'active', trash_item_id = NULL, updated_at = now() WHERE id = $1", it.ObjectID)
	if db.IsUniqueViolation(err) {
		return apperr.Conflict("name_taken", "A file with this name exists on the page. Rename or delete it first.")
	}
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return apperr.NotFound() // it went for good while this waited
	}
	if err := s.reindexNames(ctx, tx, pageID); err != nil {
		return err
	}
	if _, err := audit.Record(ctx, tx, c.Event("attachment.restored", "attachment", it.ObjectID.String(), it.SpaceID.String(),
		map[string]any{"page_id": pageID, "filename": filename})); err != nil {
		return err
	}
	if _, err := outbox.Enqueue(ctx, tx, "attachment.restored", map[string]any{"attachment_id": it.ObjectID, "page_id": pageID}); err != nil {
		return err
	}
	return addEvent(ctx, tx, c, pageID, it.ObjectID, filename, eventRestored)
}

// Purge implements trash.Handler. A file that is not in the trash under this item stays as it is.
func (s *Service) Purge(ctx context.Context, tx pgx.Tx, c identity.Caller, it trash.Item) error {
	// The file before its stored files, as the purge of its page takes them.
	if _, err := lockFile(ctx, tx, it.ObjectID); apperr.IsNotFound(err) {
		return nil // it went with its page
	} else if err != nil {
		return err
	}
	var ours bool
	err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM attachments WHERE id = $1 AND trash_item_id = $2)", it.ObjectID, it.ID).Scan(&ours)
	if err != nil || !ours {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO storage_deletions (object_key)
		SELECT object_key FROM attachment_versions WHERE attachment_id = $1 ON CONFLICT DO NOTHING`, it.ObjectID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM attachments WHERE id = $1", it.ObjectID); err != nil {
		return err
	}
	if _, err := audit.Record(ctx, tx, c.Event("attachment.purged", "attachment", it.ObjectID.String(), it.SpaceID.String(),
		map[string]any{"filename": it.Title})); err != nil {
		return err
	}
	_, err = outbox.Enqueue(ctx, tx, "attachment.purged", map[string]any{"attachment_id": it.ObjectID})
	return err
}

// HoldOfPages locks the files of some pages until tx ends, for a move or a purge of those pages.
func HoldOfPages(ctx context.Context, tx pgx.Tx, pageIDs []uuid.UUID) error {
	_, err := tx.Exec(ctx, "SELECT 1 FROM attachments WHERE page_id = ANY($1) ORDER BY id FOR NO KEY UPDATE", pageIDs)
	return err
}

// QueueDeletionForPages schedules the stored files of pages for removal, inside
// the transaction that purges them.
func QueueDeletionForPages(ctx context.Context, tx pgx.Tx, pageIDs []uuid.UUID) error {
	_, err := tx.Exec(ctx, `INSERT INTO storage_deletions (object_key)
		SELECT v.object_key FROM attachment_versions v JOIN attachments a ON a.id = v.attachment_id
		WHERE a.page_id = ANY($1) ON CONFLICT DO NOTHING`, pageIDs)
	return err
}

// CopyAll gives a new page its own attachment rows pointing at new copies of
// the current files. It returns the mapping from old to new ids.
func (s *Service) CopyAll(ctx context.Context, tx pgx.Tx, c identity.Caller, from, to, spaceID uuid.UUID) (map[uuid.UUID]uuid.UUID, error) {
	return s.CopyAllExcept(ctx, tx, c, from, to, spaceID, nil)
}

// CopyAllExcept copies the current files of a page as CopyAll does, leaving out the files
// skip names, such as those only a removed section of a template showed (spec 074, TPL-422).
func (s *Service) CopyAllExcept(ctx context.Context, tx pgx.Tx, c identity.Caller, from, to, spaceID uuid.UUID, skip []uuid.UUID) (map[uuid.UUID]uuid.UUID, error) {
	if err := requireRoomForCopy(ctx, tx, from, spaceID); err != nil {
		return nil, err
	}
	if skip == nil {
		skip = []uuid.UUID{}
	}
	rows, err := tx.Query(ctx, `SELECT a.id, a.filename, v.object_key, v.content_type FROM attachments a
		JOIN attachment_versions v ON v.attachment_id = a.id AND v.number = `+copiedVersionSQL+`
		WHERE a.page_id = $1 AND a.status = 'active' AND NOT (a.id = ANY($2))`, from, skip)
	if err != nil {
		return nil, err
	}
	type source struct {
		id                 uuid.UUID
		filename, key, typ string
	}
	sources, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (source, error) {
		var v source
		err := r.Scan(&v.id, &v.filename, &v.key, &v.typ)
		return v, err
	})
	if err != nil {
		return nil, err
	}
	limit := int64(1) << 42 // already stored once; the upload limit does not apply again
	mapping := map[uuid.UUID]uuid.UUID{}
	for _, src := range sources {
		// Past the gate: the copy carries the quarantine of its source along, below.
		f, err := s.raw.Open(ctx, src.key)
		if err != nil {
			return nil, err
		}
		key := "attachments/" + ids.New().String()
		// The stored copy outlives a rollback of tx, so it is remembered first, on its own,
		// and forgotten by tx when tx commits (TPL-821).
		if err := s.markCopy(ctx, key); err != nil {
			_ = f.Close()
			return nil, err
		}
		obj, err := s.store.Put(ctx, key, f, limit)
		_ = f.Close()
		if err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM pending_file_copies WHERE object_key = $1", key); err != nil {
			return nil, err
		}
		id := ids.New()
		if _, err := tx.Exec(ctx, `INSERT INTO attachments (id, origin_instance_id, space_id, page_id, filename, status, created_by)
			VALUES ($1, $2, $3, $4, $5, 'active', $6)`, id, s.instanceID, spaceID, to, src.filename, c.UserID); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO attachment_versions (id, attachment_id, number, object_key, sha256, size, content_type, uploaded_by)
			VALUES ($1, $2, 1, $3, $4, $5, $6, $7)`, ids.New(), id, key, obj.SHA256, obj.Size, src.typ, c.UserID); err != nil {
			return nil, err
		}
		if err := carryQuarantine(ctx, tx, src.key, key, id); err != nil {
			return nil, err
		}
		mapping[src.id] = id
	}
	if len(mapping) > 0 {
		if err := s.reindexNames(ctx, tx, to); err != nil {
			return nil, err
		}
	}
	return mapping, nil
}

// markTimeout bounds the wait for a connection to remember a copy: a copy fails rather than
// hanging when that pool stays full.
const markTimeout = 10 * time.Second

// markCopy remembers a stored copy until the transaction that refers to it commits.
func (s *Service) markCopy(ctx context.Context, key string) error {
	ctx, cancel := context.WithTimeout(ctx, markTimeout)
	defer cancel()
	_, err := s.copyMarks.Exec(ctx, "INSERT INTO pending_file_copies (object_key) VALUES ($1)", key)
	return err
}

// pendingCopyAge is how long a stored copy may wait for the transaction that refers to it.
// A set's transaction stops after 60 seconds (TPL-826), so an hour leaves wide room.
const pendingCopyAge = time.Hour

// CollectPendingCopies hands the stored copies whose transaction rolled back to the
// storage deletions (TPL-821). A copy that a committed file version refers to is kept.
func (s *Service) CollectPendingCopies(ctx context.Context) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `DELETE FROM pending_file_copies
			WHERE queued_at < now() - make_interval(secs => $1) RETURNING object_key`, pendingCopyAge.Seconds())
		if err != nil {
			return err
		}
		keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil || len(keys) == 0 {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO storage_deletions (object_key)
			SELECT k FROM unnest($1::text[]) AS k
			WHERE NOT EXISTS (SELECT 1 FROM attachment_versions v WHERE v.object_key = k)
			ON CONFLICT DO NOTHING`, keys)
		return err
	})
}

// deletionGrace is how long a stored file stays after its removal was queued. A backup dumps the
// database before it packs the files, so a file removed after the dump could be one the dump
// still points at; while the backup takes less than this, every such file is still there.
const deletionGrace = 6 * time.Hour

// DrainDeletions removes stored files queued by purges, once their grace has passed. Runs in the
// worker.
func (s *Service) DrainDeletions(ctx context.Context) (int, error) {
	rows, err := s.pool.Query(ctx, `SELECT object_key FROM storage_deletions
		WHERE queued_at < now() - make_interval(secs => $1) ORDER BY queued_at LIMIT 1000`, deletionGrace.Seconds())
	if err != nil {
		return 0, err
	}
	keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return 0, err
	}
	n := 0
	for _, key := range keys {
		if err := s.store.Delete(ctx, key); err != nil {
			return n, err
		}
		if _, err := s.pool.Exec(ctx, "DELETE FROM storage_deletions WHERE object_key = $1", key); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}
