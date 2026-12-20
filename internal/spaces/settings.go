// SPDX-License-Identifier: Apache-2.0

package spaces

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/features"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/settings"
	"github.com/kenwerk/kenwerk/internal/storage"
)

const maxIconBytes = 1 << 20

// iconTypes are the only files a space can have as its picture. SVG is not here,
// for the same reason as with attachments: it can carry scripts.
var iconTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true}

func (s *Service) requireAdmin(ctx context.Context, tx pgx.Tx, c identity.Caller, id uuid.UUID) (Space, error) {
	return s.requirePermission(ctx, tx, c, id, permissions.SpaceAdminister)
}

// requireLook is for the shortcuts, picture, title alignment and home page (spec 040).
func (s *Service) requireLook(ctx context.Context, tx pgx.Tx, c identity.Caller, id uuid.UUID) (Space, error) {
	return s.requirePermission(ctx, tx, c, id, permissions.SpaceLook)
}

func (s *Service) requirePermission(ctx context.Context, tx pgx.Tx, c identity.Caller, id uuid.UUID, permission string) (Space, error) {
	if err := s.perms.RequireSpace(ctx, tx, c.UserID, id, permission); err != nil {
		return Space{}, err
	}
	return load(ctx, tx, id)
}

// maxStorageLimitMiB is a petabyte, far above any real space, and it fits a column.
const maxStorageLimitMiB = 1 << 30

// systemSpaceKey is the space that holds templates of all spaces. It has no grants,
// so nobody can open it, and it is left out of every list.
const systemSpaceKey = "__templates"

// SystemSpace finds that space, and makes it the first time.
func (s *Service) SystemSpace(ctx context.Context, tx pgx.Tx) (uuid.UUID, error) {
	id := ids.New()
	if _, err := tx.Exec(ctx, `INSERT INTO spaces (id, origin_instance_id, key, name, status, created_by, system)
		VALUES ($1, $2, $3, 'Templates', 'active', $4, true) ON CONFLICT DO NOTHING`, id, s.instanceID, systemSpaceKey, uuid.Nil); err != nil {
		return uuid.Nil, err
	}
	err := tx.QueryRow(ctx, "SELECT id FROM spaces WHERE system AND key = $1", systemSpaceKey).Scan(&id)
	return id, err
}

// keyTaken reports whether a key belongs to a space or lives on as an old key.
func keyTaken(ctx context.Context, q db.Querier, key string, except uuid.UUID) (bool, error) {
	var taken bool
	err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM spaces WHERE lower(key) = lower($1) AND id <> $2)
		OR EXISTS (SELECT 1 FROM space_key_aliases WHERE alias = lower($1) AND space_id <> $2)`, key, except).Scan(&taken)
	return taken, err
}

// ChangeKey gives a space a new key. The old key keeps working and stays taken.
func (s *Service) ChangeKey(ctx context.Context, c identity.Caller, id uuid.UUID, key string) (Space, error) {
	if !keyPattern.MatchString(key) {
		return Space{}, apperr.Invalid("A key has 2 to 32 letters, digits, dashes or underscores.")
	}
	var out Space
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		sp, err := s.requireAdmin(ctx, tx, c, id)
		if err != nil {
			return err
		}
		taken, err := keyTaken(ctx, tx, key, id)
		if err != nil {
			return err
		}
		if taken {
			return apperr.Conflict("key_taken", "This key is already in use.")
		}
		if strings.EqualFold(sp.Key, key) {
			out = sp
		}
		if err := moveKeyAliases(ctx, tx, id, sp.Key, key); err != nil {
			return err
		}
		out, err = scan(tx.QueryRow(ctx, "UPDATE spaces SET key = $2, updated_at = now() WHERE id = $1 RETURNING "+columns, id, key))
		if db.IsUniqueViolation(err) {
			return apperr.Conflict("key_taken", "This key is already in use.")
		}
		if err != nil {
			return err
		}
		return record(ctx, tx, c, "space.key_changed", out, map[string]any{"from": sp.Key})
	})
	return out, err
}

// moveKeyAliases keeps the space's current key as an old key, unless only its case changes, and
// drops the new key from the old keys, so the key belongs to this space alone.
func moveKeyAliases(ctx context.Context, tx pgx.Tx, id uuid.UUID, oldKey, newKey string) error {
	if !strings.EqualFold(oldKey, newKey) {
		_, err := tx.Exec(ctx, "INSERT INTO space_key_aliases (alias, space_id) VALUES (lower($1), $2) ON CONFLICT DO NOTHING", oldKey, id)
		if db.IsUniqueViolation(err) {
			return apperr.Conflict("key_taken", "This key is already in use.")
		}
		if err != nil {
			return err
		}
	}
	_, err := tx.Exec(ctx, "DELETE FROM space_key_aliases WHERE alias = lower($1) AND space_id = $2", newKey, id)
	return err
}

// ReleaseKey lets go of an old key, so someone else can use it.
func (s *Service) ReleaseKey(ctx context.Context, c identity.Caller, id uuid.UUID, alias string) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		sp, err := s.requireAdmin(ctx, tx, c, id)
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, "DELETE FROM space_key_aliases WHERE alias = lower($1) AND space_id = $2", alias, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return apperr.NotFound()
		}
		return record(ctx, tx, c, "space.key_released", sp, map[string]any{"alias": alias})
	})
}

// OldKeys lists the keys a space used to have.
func (s *Service) OldKeys(ctx context.Context, c identity.Caller, id uuid.UUID) ([]string, error) {
	if err := s.perms.RequireSpace(ctx, s.pool, c.UserID, id, permissions.SpaceAdminister); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, "SELECT alias FROM space_key_aliases WHERE space_id = $1 ORDER BY alias", id)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if out == nil {
		out = []string{}
	}
	return out, err
}

// Person is a name to show, with who it is.
type Person struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// Owners lists who to ask about a space. Those need not hold any rights.
func (s *Service) Owners(ctx context.Context, q db.Querier, id uuid.UUID) ([]Person, error) {
	return ownersIn(ctx, q, id)
}

func ownersIn(ctx context.Context, q db.Querier, id uuid.UUID) ([]Person, error) {
	rows, err := q.Query(ctx, `SELECT o.user_id, u.display_name FROM space_owners o JOIN users u ON u.id = o.user_id
		WHERE o.space_id = $1 ORDER BY lower(u.display_name)`, id)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Person])
	if out == nil {
		out = []Person{}
	}
	return out, err
}

// SetOwners replaces who to ask about a space.
func (s *Service) SetOwners(ctx context.Context, c identity.Caller, id uuid.UUID, users []uuid.UUID) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		sp, err := s.requireAdmin(ctx, tx, c, id)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM space_owners WHERE space_id = $1", id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO space_owners (space_id, user_id)
			SELECT $1, u.id FROM users u WHERE u.id = ANY($2)`, id, users); err != nil {
			return err
		}
		return record(ctx, tx, c, "space.owners_changed", sp, map[string]any{"count": len(users)})
	})
}

// SetHome picks the page a space opens on.
func (s *Service) SetHome(ctx context.Context, c identity.Caller, id, page uuid.UUID) (Space, error) {
	var out Space
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := s.requireLook(ctx, tx, c, id); err != nil {
			return err
		}
		ok, err := s.pages.CanBeHome(ctx, tx, c, page, id)
		if err != nil {
			return err
		}
		if !ok {
			return apperr.Invalid("The home page must be a published page of this space.")
		}
		out, err = scan(tx.QueryRow(ctx, "UPDATE spaces SET home_page_id = $2, updated_at = now() WHERE id = $1 RETURNING "+columns, id, page))
		if err != nil {
			return err
		}
		return record(ctx, tx, c, "space.home_changed", out, map[string]any{"page_id": page})
	})
	return out, err
}

// SetTitleAlign sets how titles start out on new pages of a space.
func (s *Service) SetTitleAlign(ctx context.Context, c identity.Caller, id uuid.UUID, align string) error {
	if align != "start" && align != "center" {
		return apperr.Invalid("A title is aligned to the start or the centre.")
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		sp, err := s.requireLook(ctx, tx, c, id)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE spaces SET title_align = $2 WHERE id = $1", id, align); err != nil {
			return err
		}
		return record(ctx, tx, c, "space.title_align_changed", sp, map[string]any{"align": align})
	})
}

// SetStorageLimit sets how much a space may store, in MiB, and zero means no limit. The
// route requires administrator: a limit its space could raise would be none (FIL-020).
func (s *Service) SetStorageLimit(ctx context.Context, c identity.Caller, id uuid.UUID, mib int) error {
	if mib < 0 || mib > maxStorageLimitMiB {
		return apperr.Invalid("A limit is a number of MiB, and 0 means no limit.")
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		sp, err := load(ctx, tx, id)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE spaces SET storage_limit_mib = $2 WHERE id = $1", id, mib); err != nil {
			return err
		}
		return record(ctx, tx, c, "space.storage_limit_set", sp, map[string]any{"limit_mib": mib})
	})
}

// SetFeatures turns features on and off. Nothing is deleted: turning one back on
// brings everything back.
func (s *Service) SetFeatures(ctx context.Context, c identity.Caller, id uuid.UUID, values map[string]bool) error {
	if _, set := values[features.AccessRequests]; set {
		return apperr.Invalid("Requests for access follow what someone without access sees: set that instead.")
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		sp, err := s.requireAdmin(ctx, tx, c, id)
		if err != nil {
			return err
		}
		if err := s.features.Set(ctx, tx, id, values); err != nil {
			return err
		}
		return record(ctx, tx, c, "space.features_changed", sp, map[string]any{"features": values})
	})
}

// iconKey is where an upload of a picture of a space is stored: a key of its own for every upload,
// which carries the hash of the bytes. A key is never written twice, so the bytes under a key and the
// hash it carries always agree, whatever order two uploads end in, and a key that is replaced can be
// queued for removal without a later upload of the same picture losing its file.
func iconKey(id uuid.UUID, sum string) string {
	return iconKeyPrefix(id) + sum + "-" + ids.New().String()
}

func iconKeyPrefix(id uuid.UUID) string { return "space-icons/" + id.String() + "-" }

// legacyIconKey is the one key a release before kept the picture of a space under, through every
// upload. A node of such a release may still write it, so it is never queued for removal.
func legacyIconKey(id uuid.UUID) string { return "space-icons/" + id.String() }

// hashOfIconKey gives the hash that the key of a picture carries, or "" for a key without one, such as
// that of a release before.
func hashOfIconKey(id uuid.UUID, key string) string {
	rest, ok := strings.CutPrefix(key, iconKeyPrefix(id))
	if !ok || len(rest) < sha256.Size*2 {
		return ""
	}
	sum := rest[:sha256.Size*2]
	if _, err := hex.DecodeString(sum); err != nil {
		return ""
	}
	return sum
}

// SetIcon stores an uploaded picture for a space. The type comes from the bytes,
// never from what the upload claims.
func (s *Service) SetIcon(ctx context.Context, c identity.Caller, id uuid.UUID, body io.Reader) error {
	raw, err := io.ReadAll(io.LimitReader(body, maxIconBytes+1))
	if err != nil {
		return err
	}
	if len(raw) > maxIconBytes {
		return apperr.TooLarge("A space picture can be at most 1 MiB.")
	}
	if !iconTypes[http.DetectContentType(raw)] {
		return apperr.Invalid("A space picture is a PNG, JPEG, GIF or WebP file.")
	}
	if err := s.perms.RequireSpace(ctx, s.pool, c.UserID, id, permissions.SpaceLook); err != nil {
		return err
	}
	sum := sha256.Sum256(raw)
	key := iconKey(id, hex.EncodeToString(sum[:]))
	// A change that fails after this leaves the stored file behind, pointed at by nothing. The console
	// lists it among the unused files a day later, for an administrator to remove.
	if _, err := s.store.Put(ctx, key, bytes.NewReader(raw), maxIconBytes); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		sp, err := s.requireLook(ctx, tx, c, id)
		if err != nil {
			return err
		}
		if err := replaceIconObject(ctx, tx, id, key); err != nil {
			return err
		}
		return record(ctx, tx, c, "space.icon_changed", sp, nil)
	})
}

// replaceIconObject points a space at the stored picture key, or at none for "", and queues the file
// it pointed at before for removal, in tx. The row is locked before it is read, so of two changes at
// once the second queues the file of the first.
func replaceIconObject(ctx context.Context, tx pgx.Tx, id uuid.UUID, key string) error {
	var old string
	err := tx.QueryRow(ctx, "SELECT icon_object FROM spaces WHERE id = $1 FOR NO KEY UPDATE", id).Scan(&old)
	if errors.Is(err, pgx.ErrNoRows) {
		return apperr.NotFound()
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "UPDATE spaces SET icon_object = $2 WHERE id = $1", id, key); err != nil {
		return err
	}
	if old == "" || old == legacyIconKey(id) {
		return nil
	}
	return storage.QueueDeletion(ctx, tx, old)
}

// RemoveIcon goes back to the character or the first letter.
func (s *Service) RemoveIcon(ctx context.Context, c identity.Caller, id uuid.UUID) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		sp, err := s.requireLook(ctx, tx, c, id)
		if err != nil {
			return err
		}
		if err := replaceIconObject(ctx, tx, id, ""); err != nil {
			return err
		}
		return record(ctx, tx, c, "space.icon_changed", sp, map[string]any{"removed": true})
	})
}

// SpacePicture is the picture of a space as its row names it. Its bytes are read only by OpenIcon, so a
// browser that confirms its kept copy costs the access check and that one row.
type SpacePicture struct {
	// SHA256 is the hash of the bytes in hexadecimal, which tells a browser whether its kept copy is
	// out of date.
	SHA256 string
	// raw holds the bytes when they had to be read for the hash, for a picture of a release before.
	raw []byte
	key string
}

// Icon finds the picture of a space for someone who may view it, without reading it: the key of the
// picture carries its hash. Only a picture stored by a release before, under a key without a hash, is
// read here, for its hash.
func (s *Service) Icon(ctx context.Context, c identity.Caller, id uuid.UUID) (SpacePicture, error) {
	if err := s.perms.RequireSpace(ctx, s.pool, c.UserID, id, permissions.SpaceView); err != nil {
		return SpacePicture{}, err
	}
	var key string
	err := s.pool.QueryRow(ctx, "SELECT icon_object FROM spaces WHERE id = $1", id).Scan(&key)
	if errors.Is(err, pgx.ErrNoRows) || key == "" {
		return SpacePicture{}, apperr.NotFound()
	}
	if err != nil {
		return SpacePicture{}, err
	}
	if sum := hashOfIconKey(id, key); sum != "" {
		return SpacePicture{SHA256: sum, key: key}, nil
	}
	raw, err := s.readIcon(ctx, key)
	if err != nil {
		return SpacePicture{}, err
	}
	sum := sha256.Sum256(raw)
	return SpacePicture{SHA256: hex.EncodeToString(sum[:]), raw: raw, key: key}, nil
}

// OpenIcon reads a picture that Icon found, with its type, which comes from the bytes, never from the
// name or the upload.
func (s *Service) OpenIcon(ctx context.Context, p SpacePicture) (*bytes.Reader, string, error) {
	raw := p.raw
	if raw == nil {
		var err error
		if raw, err = s.readIcon(ctx, p.key); err != nil {
			return nil, "", err
		}
	}
	return bytes.NewReader(raw), http.DetectContentType(raw), nil
}

// readIcon reads a stored picture whole: an upload is at most maxIconBytes.
func (s *Service) readIcon(ctx context.Context, key string) ([]byte, error) {
	f, err := s.store.Open(ctx, key)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	raw, err := io.ReadAll(io.LimitReader(f, maxIconBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxIconBytes {
		return nil, fmt.Errorf("spaces: the picture under %s is larger than %d bytes", key, maxIconBytes)
	}
	return raw, nil
}

const defaultPresetKey = "default_space_preset"

// StartingPreset is the permission set of a new space: what the person chose, or
// the default an administrator set. Empty keeps a space private to its creator.
func (s *Service) StartingPreset(ctx context.Context, chosen string) (string, error) {
	if chosen == "private" {
		return "", nil
	}
	if chosen != "" {
		return chosen, nil
	}
	var preset string
	err := s.settings.Read(ctx, defaultPresetKey, &preset)
	return preset, err
}

// DefaultPreset reads the default permission set of new spaces.
func (s *Service) DefaultPreset(ctx context.Context) (string, error) {
	return s.StartingPreset(ctx, "")
}

// SetDefaultPreset sets it. The route requires administrator.
func (s *Service) SetDefaultPreset(ctx context.Context, c identity.Caller, preset string) error {
	if preset != "" && preset != permissions.PresetTeamSpace && preset != permissions.PresetReadOnly {
		return apperr.Invalid("That is not a permission set.")
	}
	return s.settings.Write(ctx, c, defaultPresetKey, preset, settings.SafeFields{settings.WholeValue})
}
