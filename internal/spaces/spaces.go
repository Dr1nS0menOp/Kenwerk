// SPDX-License-Identifier: Apache-2.0

// Package spaces owns spaces (spec 001): the unit of ownership and permissions.
package spaces

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/features"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/outbox"
	"github.com/kenwerk/kenwerk/internal/pages"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/plaintext"
	"github.com/kenwerk/kenwerk/internal/settings"
	"github.com/kenwerk/kenwerk/internal/storage"
	"github.com/kenwerk/kenwerk/internal/trash"
)

// Statuses.
const (
	StatusActive   = "active"
	StatusArchived = "archived"
	StatusTrashed  = "trashed"
)

// Space is a space.
type Space struct {
	ID          uuid.UUID       `json:"id"`
	Key         string          `json:"key"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Icon        string          `json:"icon"`
	Status      string          `json:"status"`
	HomePageID  *uuid.UUID      `json:"home_page_id"`
	CreatedBy   uuid.UUID       `json:"created_by"`
	CreatedAt   time.Time       `json:"created_at"`
	UpdatedAt   time.Time       `json:"updated_at"`
	Favourite   bool            `json:"favourite"`
	Kind        string          `json:"kind"`
	OwnerID     *uuid.UUID      `json:"owner_id"`
	Can         map[string]bool `json:"can,omitempty"`
	// The settings of a space.
	HasIcon          bool            `json:"has_icon"`
	TitleAlign       string          `json:"title_align"`
	ReviewMonths     int             `json:"review_months"`
	ApprovalRequired bool            `json:"approval_required"`
	Features         map[string]bool `json:"features,omitempty"`
	// PairRole is the side of a pair the space is on, draft or published, or empty (spec 073).
	PairRole string `json:"pair_role"`
	// AccessAnswer is what a person without access sees (spec 094), shown to those who may
	// administer the space only.
	AccessAnswer string `json:"access_answer,omitempty"`
	// AccessAskOff says an administrator turned requests for access off for every space, so a
	// space set to ask answers No access (D12). Shown with AccessAnswer.
	AccessAskOff bool `json:"access_ask_off,omitempty"`

	accessAnswer string
}

// Input is what a user fills in.
type Input struct {
	Key         string
	Name        string
	Description string
	Icon        string
	// Document is the starter text of the home page, from the browser, so the words
	// are in the person's language (spec 013, D16). It passes the usual gate.
	Document json.RawMessage
}

// Service manages spaces.
type Service struct {
	pool       db.Pool
	perms      *permissions.Service
	pages      *pages.Service
	settings   *settings.Service
	features   *features.Service
	store      storage.Store
	instanceID uuid.UUID
	// beforePurge readies what another module keeps of a space for its removal, in the transaction of
	// the purge; see BeforePurge.
	beforePurge func(ctx context.Context, tx pgx.Tx, spaceID uuid.UUID) error
}

// BeforePurge sets what runs in the transaction of the purge of a space, before the space goes and the
// foreign keys take what hangs from it: automation forgets the ids of the calls its rules accepted
// there, in the order of their keys (spec 121, D195). It is set once, at the start.
func (s *Service) BeforePurge(f func(ctx context.Context, tx pgx.Tx, spaceID uuid.UUID) error) {
	s.beforePurge = f
}

// HoldKey locks the row of space id in tx against its purge until tx ends, and answers NotFound for a
// space that is gone. The lock is the one a row that points at the space takes anyway, so it waits only
// for a purge. A writer that takes it before locks of its own, as the purge takes the space before what
// hangs from it, never waits in a circle with the purge.
func HoldKey(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	var held int
	err := tx.QueryRow(ctx, "SELECT 1 FROM spaces WHERE id = $1 FOR KEY SHARE", id).Scan(&held)
	if errors.Is(err, pgx.ErrNoRows) {
		return apperr.NotFound()
	}
	return err
}

// NewService creates the service.
func NewService(pool db.Pool, perms *permissions.Service, pg *pages.Service, st *settings.Service, ft *features.Service, store storage.Store, instanceID uuid.UUID) *Service {
	return &Service{pool: pool, perms: perms, pages: pg, settings: st, features: ft, store: store, instanceID: instanceID}
}

// maxIconRunes fits the longest animal, and a few characters of a person's own.
const maxIconRunes = 12

var keyPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{1,31}$`)

// ValidKey says whether a key has the form every space key has, for a space that another
// module makes, such as an import (spec 119).
func ValidKey(key string) bool { return keyPattern.MatchString(key) }

func (in *Input) validate() error {
	in.Name = strings.TrimSpace(plaintext.WithoutDirectionMarks(in.Name))
	in.Description = strings.TrimSpace(in.Description)
	in.Icon = strings.TrimSpace(in.Icon)
	switch {
	case in.Name == "" || utf8.RuneCountInString(in.Name) > 200 || strings.ContainsAny(in.Name, "\r\n\x00"):
		return apperr.Invalid("A space needs a name of at most 200 characters.")
	case utf8.RuneCountInString(in.Description) > 2000 || strings.Contains(in.Description, "\x00"):
		return apperr.Invalid("A description can have at most 2000 characters.")
	case utf8.RuneCountInString(in.Icon) > maxIconRunes || strings.ContainsAny(in.Icon, "\r\n\x00<>"):
		return apperr.Invalid("An icon is the name of an animal, one emoji or a few characters.")
	}
	return nil
}

const columns = `id, key, name, description, icon, status, home_page_id, created_by, created_at, updated_at,
	icon_object <> '', title_align, review_months, approval_required, kind, owner_id, COALESCE(pair_role, ''), access_answer`

func scan(r pgx.Row) (Space, error) {
	var s Space
	err := r.Scan(&s.ID, &s.Key, &s.Name, &s.Description, &s.Icon, &s.Status, &s.HomePageID, &s.CreatedBy, &s.CreatedAt, &s.UpdatedAt,
		&s.HasIcon, &s.TitleAlign, &s.ReviewMonths, &s.ApprovalRequired, &s.Kind, &s.OwnerID, &s.PairRole, &s.accessAnswer)
	return s, err
}

func load(ctx context.Context, q db.Querier, id uuid.UUID) (Space, error) {
	s, err := scan(q.QueryRow(ctx, "SELECT "+columns+" FROM spaces WHERE id = $1", id))
	if errors.Is(err, pgx.ErrNoRows) {
		return s, apperr.NotFound()
	}
	return s, err
}

func record(ctx context.Context, tx pgx.Tx, c identity.Caller, action string, s Space, details map[string]any) error {
	if details == nil {
		details = map[string]any{}
	}
	details["key"] = s.Key
	if _, err := audit.Record(ctx, tx, c.Event(action, "space", s.ID.String(), s.ID.String(), details)); err != nil {
		return err
	}
	// The actor lets a listener leave out the person who acted, such as who deleted a space of
	// a pair (spec 073, PUB-1046).
	_, err := outbox.Enqueue(ctx, tx, action, map[string]any{"space_id": s.ID, "actor_id": c.UserID})
	return err
}

// Create makes a space with a published home page. The route requires the
// global "create spaces" permission. The creator becomes space admin.
func (s *Service) Create(ctx context.Context, c identity.Caller, in Input) (Space, error) {
	return s.CreateThen(ctx, c, in, nil)
}

// CreateThen makes a space as Create does and runs then, which may be nil, in the same
// transaction: when it fails, no space stays and its key is free.
func (s *Service) CreateThen(ctx context.Context, c identity.Caller, in Input, then func(pgx.Tx, Space) error) (Space, error) {
	if !keyPattern.MatchString(in.Key) {
		return Space{}, apperr.Invalid("A key has 2 to 32 letters, digits, dashes or underscores.")
	}
	if err := in.validate(); err != nil {
		return Space{}, err
	}
	home := document.Empty()
	if len(in.Document) > 0 {
		var err error
		if home, err = document.NormalizeText(in.Document); err != nil {
			return Space{}, err
		}
	}
	var out Space
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		if out, err = s.create(ctx, tx, c, in, home); err != nil || then == nil {
			return err
		}
		return then(tx, out)
	})
	if err != nil {
		return Space{}, err
	}
	return out, nil
}

// CreateIn makes a space inside tx, as Create does, for a module that makes a space as one
// step of its own (spec 073, PUB-211). The caller checks that c may create spaces.
func (s *Service) CreateIn(ctx context.Context, tx pgx.Tx, c identity.Caller, in Input) (Space, error) {
	if !keyPattern.MatchString(in.Key) {
		return Space{}, apperr.Invalid("A key has 2 to 32 letters, digits, dashes or underscores.")
	}
	if err := in.validate(); err != nil {
		return Space{}, err
	}
	return s.create(ctx, tx, c, in, document.Empty())
}

func (s *Service) create(ctx context.Context, tx pgx.Tx, c identity.Caller, in Input, home document.Node) (Space, error) {
	id := ids.New()
	taken, err := keyTaken(ctx, tx, in.Key, id)
	if err != nil {
		return Space{}, err
	}
	if taken {
		return Space{}, apperr.Conflict("key_taken", "This key is already in use.")
	}
	out, err := scan(tx.QueryRow(ctx, `INSERT INTO spaces (id, origin_instance_id, key, name, description, icon, status, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, 'active', $7) RETURNING `+columns,
		id, s.instanceID, in.Key, in.Name, in.Description, in.Icon, c.UserID))
	if db.IsUniqueViolation(err) {
		return Space{}, apperr.Conflict("key_taken", "This key is already in use.")
	}
	if err != nil {
		return Space{}, err
	}
	if err := permissions.ApplyTemplateTx(ctx, tx, id, permissions.Subject{Type: permissions.SubjectUser, ID: c.UserID}, permissions.TemplateSpaceAdmin); err != nil {
		return Space{}, err
	}
	if err := s.features.Start(ctx, tx, id); err != nil {
		return Space{}, err
	}
	if err := s.startAnswer(ctx, tx, id); err != nil {
		return Space{}, err
	}
	if err := record(ctx, tx, c, "space.created", out, map[string]any{"name": out.Name}); err != nil {
		return Space{}, err
	}
	page, err := s.pages.CreatePublished(ctx, tx, c, id, nil, in.Name, home, c.UserID)
	if err != nil {
		return Space{}, err
	}
	return scan(tx.QueryRow(ctx, "UPDATE spaces SET home_page_id = $2 WHERE id = $1 RETURNING "+columns, id, page.ID))
}

// SetPairRole puts a space on a side of a pair, or takes it off with an empty role (spec
// 073). The publishing module decides; the caller holds the transaction of the change.
func SetPairRole(ctx context.Context, tx pgx.Tx, id uuid.UUID, role string) error {
	_, err := tx.Exec(ctx, "UPDATE spaces SET pair_role = NULLIF($2, ''), updated_at = now() WHERE id = $1", id, role)
	return err
}

// LoadIn reads a space through q, without a check, for a module that has checked already.
func LoadIn(ctx context.Context, q db.Querier, id uuid.UUID) (Space, error) {
	return load(ctx, q, id)
}

// LockForPairing locks the rows of two spaces in a fixed order, so two links made at once
// over the same space take turns (PUB-1060). It also waits for whoever is adding a page or a
// file, an import included, as a link goes on only if the published space is empty. So a caller
// takes it before any page: a change of a file holds its space while it waits for its page.
func LockForPairing(ctx context.Context, tx pgx.Tx, a, b uuid.UUID) error {
	_, err := tx.Exec(ctx, "SELECT id FROM spaces WHERE id = ANY($1) ORDER BY id FOR UPDATE", []uuid.UUID{a, b})
	return err
}

// List returns the active spaces the user may view. Archived spaces only show in
// the directory, under their own filter (SPC-069).
func (s *Service) List(ctx context.Context, c identity.Caller) ([]Space, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+columns+` FROM spaces
		WHERE status = 'active' AND id IN (SELECT space_id FROM perm_spaces($1, 'space.view', $2))
		ORDER BY lower(name), id`, c.UserID, permissions.CredentialSpaces(ctx))
	return collect(rows, err)
}

func collect(rows pgx.Rows, err error) ([]Space, error) {
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Space, error) { return scan(r) })
	if out == nil {
		out = []Space{}
	}
	return out, err
}

// ListAll returns every space that is not in the trash. The route requires
// administrator. It shows metadata only: administrators get no content access.
func (s *Service) ListAll(ctx context.Context) ([]Space, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+columns+" FROM spaces WHERE status <> 'trashed' AND NOT system ORDER BY lower(name), id")
	return collect(rows, err)
}

// NameFor returns the name of a space for someone who may see it, and costs less than Get,
// for a screen that only names a space (spec 091, E4). A space in the trash is not found.
func (s *Service) NameFor(ctx context.Context, c identity.Caller, id uuid.UUID) (string, error) {
	if err := s.perms.RequireSpace(ctx, s.pool, c.UserID, id, permissions.SpaceView); err != nil {
		return "", err
	}
	sp, err := load(ctx, s.pool, id)
	if err != nil {
		return "", err
	}
	if sp.Status == StatusTrashed {
		return "", apperr.NotFound()
	}
	return sp.Name, nil
}

// Get returns a space by id.
func (s *Service) Get(ctx context.Context, c identity.Caller, id uuid.UUID) (Space, error) {
	if err := s.perms.RequireSpace(ctx, s.pool, c.UserID, id, permissions.SpaceView); err != nil {
		return Space{}, err
	}
	sp, err := load(ctx, s.pool, id)
	if err != nil {
		return sp, err
	}
	err = s.pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM space_favourites WHERE user_id = $1 AND space_id = $2)", c.UserID, id).Scan(&sp.Favourite)
	if err != nil {
		return sp, err
	}
	if sp.Features, err = s.features.ForSpace(ctx, s.pool, id); err != nil {
		return sp, err
	}
	// The access answer replaces this switch (spec 094); the feature stays for the previous release.
	delete(sp.Features, features.AccessRequests)
	// The facts are loaded once and asked about every action, so a capability more costs
	// no query.
	user, err := s.perms.LoadUser(ctx, s.pool, c.UserID)
	if err != nil {
		return sp, err
	}
	facts, err := s.perms.LoadSpace(ctx, s.pool, id)
	if err != nil {
		return sp, err
	}
	sp.Can = map[string]bool{}
	for _, action := range []string{permissions.SpaceAdminister, permissions.PageCreate, permissions.SpaceExport, permissions.SpaceManageAccess, permissions.AnalyticsView,
		permissions.SitePublish, permissions.SpaceAutomation, permissions.SpaceTemplates, permissions.SpaceAudit,
		permissions.SpaceLabels, permissions.SpaceStatuses, permissions.SpaceApprovals, permissions.SpaceBundle, permissions.SpaceLook,
		permissions.SpaceInviteGuests, permissions.PostCreate, permissions.DatabaseCreate, permissions.SpaceWorkflows, permissions.SpaceRelease,
		permissions.TemplatePropose} {
		sp.Can[action] = permissions.Evaluate(permissions.Input{User: user, Space: facts, Action: action}).Allowed
	}
	if sp.Can[permissions.SpaceAdminister] {
		if err := s.fillAccessAnswer(ctx, &sp); err != nil {
			return sp, err
		}
	}
	return sp, nil
}

// GetByKey resolves a key, current or old and in any case, and then behaves like Get; the answer
// carries the current key. Who may not see the space is told what the space chose (spec 094).
func (s *Service) GetByKey(ctx context.Context, c identity.Caller, key string) (Space, error) {
	var id uuid.UUID
	err := s.pool.QueryRow(ctx, `SELECT id FROM spaces WHERE lower(key) = lower($1)
		UNION ALL SELECT space_id FROM space_key_aliases WHERE alias = lower($1) LIMIT 1`, key).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Space{}, apperr.NotFound()
	}
	if err != nil {
		return Space{}, err
	}
	sp, err := s.Get(ctx, c, id)
	if !apperr.IsNotFound(err) {
		return sp, err
	}
	answer, answerErr := s.AnswerFor(ctx, s.pool, id)
	if answerErr != nil {
		return Space{}, answerErr
	}
	return Space{}, Refusal(answer, err)
}

// Update changes the details of a space. The key stays: it identifies the space.
func (s *Service) Update(ctx context.Context, c identity.Caller, id uuid.UUID, in Input) (Space, error) {
	if err := in.validate(); err != nil {
		return Space{}, err
	}
	var out Space
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.perms.RequireSpace(ctx, tx, c.UserID, id, permissions.SpaceAdminister); err != nil {
			return err
		}
		var err error
		out, err = scan(tx.QueryRow(ctx, `UPDATE spaces SET name = $2, description = $3, icon = $4, updated_at = now()
			WHERE id = $1 RETURNING `+columns, id, in.Name, in.Description, in.Icon))
		if err != nil {
			return err
		}
		return record(ctx, tx, c, "space.updated", out, map[string]any{"name": in.Name})
	})
	return out, err
}

func (s *Service) setStatus(ctx context.Context, c identity.Caller, id uuid.UUID, from, to, action string) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.perms.RequireSpace(ctx, tx, c.UserID, id, permissions.SpaceAdminister); err != nil {
			return err
		}
		sp, err := scan(tx.QueryRow(ctx, "UPDATE spaces SET status = $2, updated_at = now() WHERE id = $1 AND status = $3 RETURNING "+columns, id, to, from))
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.Conflict("wrong_status", "The space is not "+from+".")
		}
		if err != nil {
			return err
		}
		return record(ctx, tx, c, action, sp, nil)
	})
}

// Archive makes a space read-only.
func (s *Service) Archive(ctx context.Context, c identity.Caller, id uuid.UUID) error {
	return s.setStatus(ctx, c, id, StatusActive, StatusArchived, "space.archived")
}

// Unarchive makes a space writable again.
func (s *Service) Unarchive(ctx context.Context, c identity.Caller, id uuid.UUID) error {
	return s.setStatus(ctx, c, id, StatusArchived, StatusActive, "space.unarchived")
}

// Delete sends a space to the trash.
func (s *Service) Delete(ctx context.Context, c identity.Caller, id uuid.UUID) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.perms.RequireSpace(ctx, tx, c.UserID, id, permissions.SpaceAdminister); err != nil {
			return err
		}
		return s.TrashIn(ctx, tx, c, id)
	})
}

// TrashIn sends a space to the trash inside tx. The caller has checked space.administer.
func (s *Service) TrashIn(ctx context.Context, tx pgx.Tx, c identity.Caller, id uuid.UUID) error {
	retention, err := s.settings.TrashRetention(ctx)
	if err != nil {
		return err
	}
	sp, err := load(ctx, tx, id)
	if err != nil {
		return err
	}
	if _, err := trash.Add(ctx, tx, trash.Item{SpaceID: id, ObjectType: trash.TypeSpace, ObjectID: id,
		Title: sp.Name, DeletedBy: c.UserID}, retention); err != nil {
		return err
	}
	// This can wait for another delete, which then has the space in the trash.
	tag, err := tx.Exec(ctx, "UPDATE spaces SET status = 'trashed', updated_at = now() WHERE id = $1 AND status <> 'trashed'", id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return apperr.NotFound()
	}
	return record(ctx, tx, c, "space.trashed", sp, nil)
}

// CheckNew checks the key and name of a space to be made, as CreateIn does, before any work.
func CheckNew(in Input) error {
	if !keyPattern.MatchString(in.Key) {
		return apperr.Invalid("A key has 2 to 32 letters, digits, dashes or underscores.")
	}
	return in.validate()
}

// KeyFreeIn says, through q, whether a new space may take a key. The old keys of a space stay
// taken.
func KeyFreeIn(ctx context.Context, q db.Querier, key string) (bool, error) {
	taken, err := keyTaken(ctx, q, key, uuid.Nil)
	return !taken, err
}

// Restore implements trash.Handler.
func (s *Service) Restore(ctx context.Context, tx pgx.Tx, c identity.Caller, it trash.Item) error {
	sp, err := scan(tx.QueryRow(ctx, "UPDATE spaces SET status = 'active', updated_at = now() WHERE id = $1 RETURNING "+columns, it.ObjectID))
	if err != nil {
		return err
	}
	return record(ctx, tx, c, "space.restored", sp, nil)
}

// holdAlone locks a space until tx ends. It is a statement of its own, so what follows sees what a restore or
// an upload that held the space has made of it. The lock is the one the delete of the space takes, so nothing
// comes in after it.
func holdAlone(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	_, err := tx.Exec(ctx, "SELECT 1 FROM spaces WHERE id = $1 FOR UPDATE", id)
	return err
}

// trashedUnder says whether a space that tx holds is in the trash under an item. A space does not name its
// item: it is the newest one of the space.
func trashedUnder(ctx context.Context, tx pgx.Tx, it trash.Item) (bool, error) {
	var trashed bool
	err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM spaces WHERE id = $1 AND status = 'trashed')", it.ObjectID).Scan(&trashed)
	if err != nil || !trashed {
		return false, err
	}
	return trash.IsNewest(ctx, tx, it)
}

// Purge implements trash.Handler. A space that is not in the trash under this item stays as it is.
func (s *Service) Purge(ctx context.Context, tx pgx.Tx, c identity.Caller, it trash.Item) error {
	if err := holdAlone(ctx, tx, it.ObjectID); err != nil {
		return err
	}
	if under, err := trashedUnder(ctx, tx, it); err != nil || !under {
		return err
	}
	return s.remove(ctx, tx, c, it.ObjectID)
}

// ErrSignedRecords refuses to delete a space for good that holds a signed record, which is kept until its
// retention ends (DOC-770).
var ErrSignedRecords = errors.New("spaces: the space holds signed records")

// RemoveIn deletes a space for good inside tx, past the trash, or gives ErrSignedRecords. The caller has
// checked who may.
func (s *Service) RemoveIn(ctx context.Context, tx pgx.Tx, c identity.Caller, id uuid.UUID) error {
	if err := holdAlone(ctx, tx, id); err != nil {
		return err
	}
	if err := pages.HoldForRemoval(ctx, tx, id); err != nil {
		return err
	}
	kept, err := trash.HoldsSignedRecords(ctx, tx, trash.Item{SpaceID: id, ObjectType: trash.TypeSpace, ObjectID: id})
	if err != nil {
		return err
	}
	if kept {
		return ErrSignedRecords
	}
	return s.remove(ctx, tx, c, id)
}

// remove deletes a space that tx holds alone, and what hangs from it.
func (s *Service) remove(ctx context.Context, tx pgx.Tx, c identity.Caller, id uuid.UUID) error {
	sp, err := load(ctx, tx, id)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO storage_deletions (object_key)
		SELECT v.object_key FROM attachment_versions v JOIN attachments a ON a.id = v.attachment_id
		WHERE a.space_id = $1 ON CONFLICT DO NOTHING`, id); err != nil {
		return err
	}
	if s.beforePurge != nil {
		if err := s.beforePurge(ctx, tx, id); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, "DELETE FROM spaces WHERE id = $1", id); err != nil {
		return err
	}
	return record(ctx, tx, c, "space.purged", sp, map[string]any{"name": sp.Name})
}
