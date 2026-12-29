// SPDX-License-Identifier: Apache-2.0

package pages

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/attachments"
	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/search"
	"github.com/kenwerk/kenwerk/internal/tasks"
)

// ImportedVersion is a version from a bundle. Its author and date come from
// another instance, and nobody here can vouch for them (SEC-353).
type ImportedVersion struct {
	Number    int             `json:"number"`
	Title     string          `json:"title"`
	Document  json.RawMessage `json:"document"`
	AuthorID  uuid.UUID       `json:"author_id"`
	Summary   string          `json:"summary"`
	CreatedAt time.Time       `json:"created_at"`
}

// ImportedPage is a page from a bundle, parents first.
type ImportedPage struct {
	ID        uuid.UUID         `json:"id"`
	Origin    uuid.UUID         `json:"origin_instance_id"`
	ParentID  *uuid.UUID        `json:"parent_id"`
	Position  int               `json:"position"`
	Title     string            `json:"title"`
	Kind      string            `json:"kind"`
	CreatedBy uuid.UUID         `json:"created_by"`
	CreatedAt time.Time         `json:"created_at"`
	Versions  []ImportedVersion `json:"versions"`
	// Current is the version readers saw, which on a controlled page can be older than the
	// newest (spec 064, DOC-532). Zero, as in bundles before version 7, means the newest.
	Current int `json:"current_version,omitempty"`
	// Emoji and FullWidth are how the page looks (spec 009), for an import from another product
	// that knows both. An emoji that is not one is left out.
	Emoji     string `json:"emoji,omitempty"`
	FullWidth bool   `json:"full_width,omitempty"`
	// ArchivedBy, when set, imports the page as archived by that person. It is for an import that reads
	// another product itself: a bundle cannot set it.
	ArchivedBy *uuid.UUID `json:"-"`
	// ArchivedAt is when that was, and now when it is zero. Pages archived at the same time are
	// brought back together.
	ArchivedAt time.Time `json:"-"`
}

// BundleVersions reads every version of a page, for a bundle.
func (s *Service) BundleVersions(ctx context.Context, q pgx.Tx, id uuid.UUID) ([]ImportedVersion, error) {
	rows, err := q.Query(ctx, `SELECT number, title, document, author_id, summary, created_at FROM page_versions WHERE page_id = $1 ORDER BY number`, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (ImportedVersion, error) {
		var v ImportedVersion
		err := r.Scan(&v.Number, &v.Title, &v.Document, &v.AuthorID, &v.Summary, &v.CreatedAt)
		return v, err
	})
}

// InsertImported writes a page with its history, within the transaction of the
// import. Every version passes the same gate as a publish, because a signed bundle
// only proves who made it, not that it is harmless.
func (s *Service) InsertImported(ctx context.Context, tx pgx.Tx, spaceID uuid.UUID, in ImportedPage) error {
	if len(in.Versions) == 0 {
		return apperr.Invalid("A page in the bundle has no versions.")
	}
	last := in.Versions[len(in.Versions)-1]
	for _, v := range in.Versions {
		if v.Number == in.Current {
			last = v
		}
	}
	kind := in.Kind
	if !isKnownKind(kind) {
		kind = KindPage
	}
	if kind == KindWhiteboard {
		if err := s.requireWhiteboardIn(ctx, tx, spaceID); err != nil {
			return err
		}
	}
	// A look that is not an emoji is left out: it must not cost the page.
	emoji, err := cleanEmoji(in.Emoji)
	if err != nil {
		emoji = ""
	}
	if _, err := tx.Exec(ctx, `INSERT INTO pages (id, origin_instance_id, space_id, parent_id, position, title, status, current_version,
			created_by, updated_by, owner_id, kind, created_at, updated_at, published_at, emoji, full_width, archived_by, archived_at)
		VALUES ($1, $2, $3, $4, $5, $6, 'published', $7, $8, $9, $8, $10, $11, $12, $11, $13, $14, $15,
			CASE WHEN $15::uuid IS NULL THEN NULL ELSE COALESCE($16::timestamptz, now()) END)`,
		in.ID, in.Origin, spaceID, in.ParentID, in.Position, last.Title, last.Number, in.CreatedBy, last.AuthorID, kind, in.CreatedAt, last.CreatedAt,
		emoji, in.FullWidth, in.ArchivedBy, timeOrNull(in.ArchivedAt)); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO page_tree (ancestor_id, descendant_id, depth)
		SELECT ancestor_id, $2::uuid, depth + 1 FROM page_tree WHERE descendant_id = $1
		UNION ALL SELECT $2::uuid, $2::uuid, 0`, in.ParentID, in.ID); err != nil {
		return err
	}
	var current document.Node
	for _, v := range in.Versions {
		doc, err := document.Normalize(v.Document)
		if err != nil {
			return err
		}
		if err := checkImportedBoard(ctx, tx, kind, doc); err != nil {
			return err
		}
		if v.Number == last.Number {
			if err := tasks.AssignIDs(ctx, tx, in.ID, &doc); err != nil {
				return err
			}
			current = doc
		}
		raw, err := document.Marshal(doc)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO page_versions (id, origin_instance_id, page_id, number, title, document, schema_version,
				author_id, summary, created_at, imported)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, true)`, ids.New(), in.Origin, in.ID, v.Number, v.Title, raw,
			document.SchemaVersion, v.AuthorID, v.Summary, v.CreatedAt); err != nil {
			return err
		}
		if err := attachments.RecordUse(ctx, tx, in.ID, v.Number, doc); err != nil {
			return err
		}
	}
	// An imported page is new, so a button in what it shows is its first (spec 121, D198).
	if err := s.refuseFirstButton(ctx, tx, Page{ID: in.ID}, current); err != nil {
		return err
	}
	if kind == KindTemplate {
		return nil
	}
	if err := search.Index(ctx, tx, in.ID, last.Title, document.Text(current)); err != nil {
		return err
	}
	if err := syncLinks(ctx, tx, in.ID, current); err != nil {
		return err
	}
	// The reports of page properties and the list of pages that show a page read these (spec 119, D28).
	if err := syncBlocks(ctx, tx, in.ID, current); err != nil {
		return err
	}
	if _, _, err := syncMentions(ctx, tx, in.ID, current); err != nil {
		return err
	}
	if _, err := tasks.Sync(ctx, tx, in.ID, spaceID, last.AuthorID, current); err != nil {
		return err
	}
	// A date that has passed is history here, not a reminder for a person (spec 119, D27).
	return tasks.SettleOverdue(ctx, tx, in.ID)
}

// checkImportedBoard holds a version from a bundle to what its kind may hold: a bundle proves who
// made it, not that its board is where a board belongs. It keeps out a picture inside a drawing
// while new files wait for the virus scanner, because nothing would hold back what is no file
// (spec 111, D21).
func checkImportedBoard(ctx context.Context, tx pgx.Tx, kind string, doc document.Node) error {
	if (kind == KindWhiteboard) != document.IsBoardDocument(doc) || (kind != KindWhiteboard && document.HasBoard(doc)) {
		return apperr.Invalid("Only a whiteboard holds a board, and it holds nothing else.")
	}
	// Asked first: looking for a picture reads the whole drawing.
	scans, err := attachments.ScansNewFiles(ctx, tx)
	if err != nil || !scans {
		return err
	}
	pictured, err := document.HasPictureInside(doc)
	if err != nil || !pictured {
		return err
	}
	return apperr.Conflict("board_pictures_not_scanned", "This whiteboard has pictures in its drawing or in an older version of it, and an import cannot have those checked for viruses. "+
		"Where the bundle was made, move the whiteboard to another space or to the trash, and make the bundle again.")
}

func isKnownKind(kind string) bool {
	switch kind {
	case KindPage, KindPost, KindFolder, KindLink, KindTemplate, KindWhiteboard:
		return true
	}
	return false
}

// timeOrNull is a time as a column takes it, NULL for the zero time.
func timeOrNull(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}
