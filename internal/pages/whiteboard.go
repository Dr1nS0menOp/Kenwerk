// SPDX-License-Identifier: Apache-2.0

package pages

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/features"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
)

// SetDrawingService says whether a draw.io service is set up. Without one no whiteboard is
// made, since nobody could open it (spec 128, D12). Call it before the service is used.
func (s *Service) SetDrawingService(configured func() bool) { s.hasDrawingService = configured }

// errWhiteboardText refuses the routes that write a page's text on a whiteboard, whose
// drawing changes only through the whiteboard's own saves (spec 128, section 7).
func errWhiteboardText() error {
	return apperr.Conflict("whiteboard", "A whiteboard is changed in the whiteboard editor.")
}

// requireWhiteboardIn refuses a whiteboard that would be new in a space: the part must be
// on, and a space under document control holds none, because a board makes its own
// versions and cannot publish through approval (spec 128, 6.6).
func (s *Service) requireWhiteboardIn(ctx context.Context, q db.Querier, spaceID uuid.UUID) error {
	if err := s.features.RequireExperimental(ctx, q, features.ExperimentalWhiteboards); err != nil {
		return err
	}
	return refuseControlledSpace(ctx, q, spaceID)
}

func refuseControlledSpace(ctx context.Context, q db.Querier, spaceID uuid.UUID) error {
	var controlled bool
	if err := q.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM space_workflows WHERE space_id = $1)", spaceID).Scan(&controlled); err != nil {
		return err
	}
	if controlled {
		return apperr.Conflict("controlled_space", "A space under document control holds no whiteboards and no office documents.")
	}
	return nil
}

// mayMakeWhiteboard answers whether the caller can make a board in a space, before its drawing
// is read. Create asks again under its locks.
func (s *Service) mayMakeWhiteboard(ctx context.Context, c identity.Caller, spaceID uuid.UUID) error {
	if err := s.perms.RequireSpace(ctx, s.pool, c.UserID, spaceID, permissions.CreatePermission(KindWhiteboard)); err != nil {
		return err
	}
	return s.requireWhiteboardService(ctx, s.pool, spaceID)
}

// requireWhiteboardService asks for all a new board needs apart from a permission.
func (s *Service) requireWhiteboardService(ctx context.Context, q db.Querier, spaceID uuid.UUID) error {
	if s.hasDrawingService == nil || !s.hasDrawingService() {
		return apperr.Conflict("no_drawing_service", "Whiteboards need the drawing service, which is not set up.")
	}
	return s.requireWhiteboardIn(ctx, q, spaceID)
}

// WhiteboardOffered reports whether a whiteboard can be made in a space, apart from a permission.
// Without a drawing service it asks nothing.
func (s *Service) WhiteboardOffered(ctx context.Context, spaceID uuid.UUID) (bool, error) {
	err := s.requireWhiteboardService(ctx, s.pool, spaceID)
	if _, refused := apperr.As(err); refused {
		return false, nil
	}
	return err == nil, err
}

// refuseControlOf keeps a whiteboard (spec 128, D65) and an office item (spec 126, D47) out of
// document control.
func refuseControlOf(ctx context.Context, q db.Querier, pageID uuid.UUID) error {
	holds, err := holdUncontrolled(ctx, q, []uuid.UUID{pageID})
	if err != nil {
		return err
	}
	if holds {
		return apperr.Invalid("A whiteboard or an office document cannot be under document control.")
	}
	return nil
}

func holdUncontrolled(ctx context.Context, q db.Querier, pageIDs []uuid.UUID) (bool, error) {
	var holds bool
	err := q.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pages WHERE id = ANY($1) AND kind = ANY($2))", pageIDs, uncontrolledKinds).Scan(&holds)
	return holds, err
}

// refuseUncontrolledInto keeps a branch that holds a whiteboard or an office item out of a
// controlled space.
func refuseUncontrolledInto(ctx context.Context, q db.Querier, pageIDs []uuid.UUID, spaceID uuid.UUID) error {
	holds, err := holdUncontrolled(ctx, q, pageIDs)
	if err != nil {
		return err
	}
	if !holds {
		return nil
	}
	return refuseControlledSpace(ctx, q, spaceID)
}

// Whiteboard is what the read routes tell about a board (spec 128, section 12).
type Whiteboard struct {
	ID       uuid.UUID  `json:"id"`
	Title    string     `json:"title"`
	SpaceID  uuid.UUID  `json:"space_id"`
	ParentID *uuid.UUID `json:"parent_id"`
	Version  int        `json:"version"`
	SavedAt  time.Time  `json:"saved_at"`
	SavedBy  uuid.UUID  `json:"saved_by"`
	// Lock says who edits the board now, or is empty when nobody does.
	Lock *WhiteboardHolder `json:"lock"`
}

// mayReadBoard asks for the part and the right to view.
func (s *Service) mayReadBoard(ctx context.Context, c identity.Caller, id uuid.UUID) error {
	if err := s.features.RequireExperimental(ctx, s.pool, features.ExperimentalWhiteboards); err != nil {
		return err
	}
	return s.perms.RequirePage(ctx, s.pool, c.UserID, id, permissions.ActionPageView, uuid.Nil)
}

// readableWhiteboard is the page of a board the person may view. A page of another kind is
// not found here.
func (s *Service) readableWhiteboard(ctx context.Context, c identity.Caller, id uuid.UUID) (Page, error) {
	if err := s.mayReadBoard(ctx, c, id); err != nil {
		return Page{}, err
	}
	p, err := load(ctx, s.pool, id)
	if err != nil {
		return Page{}, err
	}
	if p.Kind != KindWhiteboard {
		return Page{}, apperr.NotFound()
	}
	return p, nil
}

// boardInfoSQL is all that GetWhiteboard tells, in one statement, because every open reading screen
// asks for it again and again (spec 128, D101). It holds when the drawing that readers see was
// saved, and by whom: a rename makes a version too, but saves no drawing. A screen compares the time
// to learn of a newer save, so it stays the same when a version is made of that save (spec 128,
// 7.5). When an administrator removed every version of the drawing, only renames are left, and the
// current one stands in. A lease that ran out holds nothing.
const boardInfoSQL = `SELECT p.id, p.title, p.space_id, p.parent_id, p.current_version,
		COALESCE(CASE WHEN w.latest_waits_for = '[]' THEN w.latest_saved_at ELSE w.clean_saved_at END, v.created_at, c.created_at),
		COALESCE(CASE WHEN w.latest_waits_for = '[]' THEN w.latest_saved_by ELSE w.clean_saved_by END, v.author_id, c.author_id),
		l.user_id, COALESCE(h.display_name, ''), l.taken_at, l.last_save_at
	FROM pages p
	JOIN page_versions c ON c.page_id = p.id AND c.number = p.current_version
	LEFT JOIN LATERAL (SELECT created_at, author_id FROM page_versions
		WHERE page_id = p.id AND NOT title_only ORDER BY number DESC LIMIT 1) v ON true
	LEFT JOIN whiteboard_working w ON w.page_id = p.id
	LEFT JOIN whiteboard_locks l ON l.page_id = p.id AND l.expires_at > clock_timestamp()
	LEFT JOIN users h ON h.id = l.user_id
	WHERE p.id = $1 AND p.kind = $2`

// GetWhiteboard tells what a board is, when readers' drawing was saved, and who edits it.
func (s *Service) GetWhiteboard(ctx context.Context, c identity.Caller, id uuid.UUID) (Whiteboard, error) {
	if err := s.mayReadBoard(ctx, c, id); err != nil {
		return Whiteboard{}, err
	}
	var out Whiteboard
	var holder *uuid.UUID
	var takenAt *time.Time
	var held WhiteboardHolder
	err := s.pool.QueryRow(ctx, boardInfoSQL, id, KindWhiteboard).Scan(&out.ID, &out.Title, &out.SpaceID, &out.ParentID, &out.Version,
		&out.SavedAt, &out.SavedBy, &holder, &held.Holder.Name, &takenAt, &held.LastSavedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Whiteboard{}, apperr.NotFound()
	}
	if err != nil {
		return Whiteboard{}, err
	}
	if holder != nil && takenAt != nil {
		held.Holder.ID, held.TakenAt = *holder, *takenAt
		out.Lock = &held
	}
	return out, nil
}

// BoardVersion is the drawing of one version of a whiteboard.
type BoardVersion struct {
	Title   string
	Number  int
	Drawing string
}

// WhiteboardDrawing returns the drawing of a version, or when number is nil the one readers see:
// the latest clean save, which may be newer than the current version.
func (s *Service) WhiteboardDrawing(ctx context.Context, c identity.Caller, id uuid.UUID, number *int) (BoardVersion, error) {
	p, err := s.readableWhiteboard(ctx, c, id)
	if err != nil {
		return BoardVersion{}, err
	}
	if number == nil {
		return readersBoard(ctx, s.pool, p.ID)
	}
	v, err := s.version(ctx, c, id, *number)
	if err != nil {
		return BoardVersion{}, err
	}
	return BoardVersion{Title: v.Title, Number: v.Number}.withDrawingOf(v.Document)
}

// readersBoard is the board as readers see it. One statement reads the number of the version, the
// version and the saves after it: a session that ends between two would give the drawing before it.
func readersBoard(ctx context.Context, q db.Querier, id uuid.UUID) (BoardVersion, error) {
	var out BoardVersion
	var saved *string
	var raw []byte
	err := q.QueryRow(ctx, `SELECT p.title, p.current_version, `+readersDrawingSQL+`, v.document
		FROM pages p JOIN page_versions v ON v.page_id = p.id AND v.number = p.current_version
		LEFT JOIN whiteboard_working w ON w.page_id = p.id WHERE p.id = $1`, id).Scan(&out.Title, &out.Number, &saved, &raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return BoardVersion{}, apperr.NotFound()
	}
	if err != nil {
		return BoardVersion{}, err
	}
	if saved != nil {
		out.Drawing = *saved
		return out, nil
	}
	return out.withDrawingOf(raw)
}

// withDrawingOf takes the drawing out of a stored version.
func (out BoardVersion) withDrawingOf(raw json.RawMessage) (BoardVersion, error) {
	drawing, ok, err := storedDrawing(raw)
	if err != nil {
		return BoardVersion{}, err
	}
	// A version from before the page was a whiteboard cannot exist: a kind never changes to
	// whiteboard.
	if !ok {
		return BoardVersion{}, apperr.NotFound()
	}
	out.Drawing = drawing
	return out, nil
}

func storedDrawing(raw json.RawMessage) (string, bool, error) {
	doc, err := document.Parse(raw)
	if err != nil {
		return "", false, err
	}
	drawing, ok := document.BoardXML(doc)
	return drawing, ok, nil
}

// copyRefused refuses a copy of a whiteboard or an office item into a space that cannot take one.
func (s *Service) copyRefused(ctx context.Context, tx pgx.Tx, p Page, spaceID uuid.UUID) error {
	if p.Kind == KindOffice {
		return s.requireOfficeIn(ctx, tx, spaceID)
	}
	if p.Kind != KindWhiteboard {
		return nil
	}
	return s.requireWhiteboardIn(ctx, tx, spaceID)
}
