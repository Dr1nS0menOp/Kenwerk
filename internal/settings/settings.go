// SPDX-License-Identifier: Apache-2.0

// Package settings holds the few options an administrator can change at runtime.
// Everything that holds a secret stays in the environment on purpose.
package settings

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/outbox"
	"github.com/kenwerk/kenwerk/internal/storage"
)

const (
	keyTrashRetentionDays = "trash_retention_days"
	keyMaxUploadMiB       = "max_upload_mib"
	keyMailEnabled        = "mail_enabled"
	keyMailExcerpts       = "mail_excerpts"
	keyReactionsEnabled   = "reactions_enabled"
	keyGroupMentions      = "group_mentions"
	keyBlockedFileTypes   = "blocked_file_types"
)

// fileType is an extension as an administrator lists it, once cleaned.
var fileType = regexp.MustCompile(`^[a-z0-9]{1,16}$`)

// Values are the runtime settings.
type Values struct {
	TrashRetentionDays int  `json:"trash_retention_days"`
	MaxUploadMiB       int  `json:"max_upload_mib"`
	MailEnabled        bool `json:"mail_enabled"`
	MailExcerpts       bool `json:"mail_excerpts"`
	ReactionsEnabled   bool `json:"reactions_enabled"`
	GroupMentions      bool `json:"group_mentions"`
	// BlockedFileTypes are extensions no upload may have, by name or by content.
	BlockedFileTypes []string `json:"blocked_file_types"`
}

// Defaults apply until an administrator changes something (spec 003, spec 010).
var Defaults = Values{TrashRetentionDays: 30, MaxUploadMiB: 100, MailEnabled: true, ReactionsEnabled: true}

// Service reads and writes settings.
type Service struct {
	pool        *pgxpool.Pool
	store       storage.Store
	maintenance maintenanceCache
	appearance  appearanceCache
	// name is the instance name of the configuration and what locks it; set once at start.
	name instanceName
	// loginChanged runs inside every change of the login section (spec 117).
	loginChanged LoginChange
}

// NewService creates the service.
func NewService(pool *pgxpool.Pool, store storage.Store) *Service {
	return &Service{pool: pool, store: store}
}

// Get returns the current values.
func (s *Service) Get(ctx context.Context) (Values, error) {
	return s.GetIn(ctx, s.pool)
}

// GetIn is Get through q. Code that holds a transaction passes it, so it never waits
// for a second connection while holding one (spec 050).
func (s *Service) GetIn(ctx context.Context, q db.Querier) (Values, error) {
	v := Defaults
	v.BlockedFileTypes = []string{}
	rows, err := q.Query(ctx, "SELECT key, value FROM settings WHERE key = ANY($1)",
		[]string{keyTrashRetentionDays, keyMaxUploadMiB, keyMailEnabled, keyMailExcerpts, keyReactionsEnabled, keyGroupMentions, keyBlockedFileTypes})
	if err != nil {
		return v, err
	}
	defer rows.Close()
	numbers := map[string]*int{keyTrashRetentionDays: &v.TrashRetentionDays, keyMaxUploadMiB: &v.MaxUploadMiB}
	switches := map[string]*bool{keyMailEnabled: &v.MailEnabled, keyMailExcerpts: &v.MailExcerpts,
		keyReactionsEnabled: &v.ReactionsEnabled, keyGroupMentions: &v.GroupMentions}
	for rows.Next() {
		var key string
		var raw []byte
		if err := rows.Scan(&key, &raw); err != nil {
			return v, err
		}
		// A damaged value falls back to the default.
		if key == keyBlockedFileTypes {
			var list []string
			if json.Unmarshal(raw, &list) == nil && list != nil {
				v.BlockedFileTypes = list
			}
		} else if target, ok := numbers[key]; ok {
			var n int
			if json.Unmarshal(raw, &n) == nil {
				*target = n
			}
		} else if target, ok := switches[key]; ok {
			var on bool
			if json.Unmarshal(raw, &on) == nil {
				*target = on
			}
		}
	}
	return v, rows.Err()
}

// Read fills v with one stored value, and leaves it alone when there is none.
func (s *Service) Read(ctx context.Context, key string, v any) error {
	return s.ReadIn(ctx, s.pool, key, v)
}

// ReadIn is Read through q, for code that holds a transaction.
func (s *Service) ReadIn(ctx context.Context, q db.Querier, key string, v any) error {
	return Load(ctx, q, key, v)
}

// Load fills v with one stored value through q, and leaves it alone when there is none.
// Other modules read their own choices here through this, as they write them through
// Store, so only settings names its table (ARC-027).
func Load(ctx context.Context, q db.Querier, key string, v any) error {
	var raw []byte
	err := q.QueryRow(ctx, "SELECT value FROM settings WHERE key = $1", key).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, v)
}

// LoadEach reads the stored values of keys through q in one statement, as raw JSON by key. A key
// without a value is absent from the answer. A reader that needs several values on every request,
// such as the installation's header and footer, pays one statement for all of them.
func LoadEach(ctx context.Context, q db.Querier, keys ...string) (map[string][]byte, error) {
	return loadEach(ctx, q, "SELECT key, value FROM settings WHERE key = ANY($1)", keys)
}

// LoadEachLocked is LoadEach inside the caller's transaction, and locks the rows it read until
// that transaction ends, so a change compares with what no one else changes meanwhile.
func LoadEachLocked(ctx context.Context, tx pgx.Tx, keys ...string) (map[string][]byte, error) {
	return loadEach(ctx, tx, "SELECT key, value FROM settings WHERE key = ANY($1) FOR UPDATE", keys)
}

func loadEach(ctx context.Context, q db.Querier, query string, keys []string) (map[string][]byte, error) {
	rows, err := q.Query(ctx, query, keys)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]byte{}
	for rows.Next() {
		var key string
		var raw []byte
		if err := rows.Scan(&key, &raw); err != nil {
			return nil, err
		}
		out[key] = raw
	}
	return out, rows.Err()
}

// Store writes one stored value inside the caller's transaction. Other modules keep
// their own choices here through this, so only settings writes its table (ARC-027).
// The caller audits the change and decides who may make it.
func Store(ctx context.Context, tx pgx.Tx, key string, raw []byte) error {
	_, err := tx.Exec(ctx, `INSERT INTO settings (key, value) VALUES ($1, $2)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = now()`, key, raw)
	return err
}

// Write stores one value, and audits who did it with what changed: the values before and
// after of the fields safe names, and every other changed field without its values (spec 090).
// The route decides who may.
func (s *Service) Write(ctx context.Context, c identity.Caller, key string, v any, safe SafeFields) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error { return s.WriteIn(ctx, tx, c, key, v, safe) })
	if err == nil {
		s.forgetAppearance()
	}
	return err
}

// WriteIn does what Write does inside tx, for a module that stores the value together with the
// change it belongs to: the value, its audit event and its outbox event stand or fall with tx.
func (s *Service) WriteIn(ctx context.Context, tx pgx.Tx, c identity.Caller, key string, v any, safe SafeFields) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	var before []byte
	err = tx.QueryRow(ctx, "SELECT value FROM settings WHERE key = $1 FOR UPDATE", key).Scan(&before)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if err := Store(ctx, tx, key, raw); err != nil {
		return err
	}
	changes, err := Changes(before, raw, safe)
	if err != nil {
		return err
	}
	if _, err := audit.Record(ctx, tx, c.Event("settings.updated", "settings", key, "",
		map[string]any{"key": key, "changes": changes})); err != nil {
		return err
	}
	_, err = outbox.Enqueue(ctx, tx, "settings.updated", map[string]any{"key": key})
	return err
}

// Forget deletes one stored value inside the caller's transaction, so a module can take back
// what it stored together with a change it then undoes. The caller audits it.
func Forget(ctx context.Context, tx pgx.Tx, key string) error {
	_, err := tx.Exec(ctx, "DELETE FROM settings WHERE key = $1", key)
	return err
}

// TrashRetention is how long deleted items are kept.
func (s *Service) TrashRetention(ctx context.Context) (time.Duration, error) {
	return s.TrashRetentionIn(ctx, s.pool)
}

// TrashRetentionIn is TrashRetention through q, for code that holds a transaction (spec 122).
func (s *Service) TrashRetentionIn(ctx context.Context, q db.Querier) (time.Duration, error) {
	v, err := s.GetIn(ctx, q)
	return time.Duration(v.TrashRetentionDays) * 24 * time.Hour, err
}

// MaxUploadBytes is the largest attachment accepted.
func (s *Service) MaxUploadBytes(ctx context.Context) (int64, error) {
	v, err := s.Get(ctx)
	return v.MaxUploadBytes(), err
}

// MaxUploadBytes is the largest attachment these values accept.
func (v Values) MaxUploadBytes() int64 {
	return int64(v.MaxUploadMiB) << 20
}

// BlockedFileTypes are the extensions no upload may have.
func (s *Service) BlockedFileTypes(ctx context.Context) ([]string, error) {
	v, err := s.Get(ctx)
	return v.BlockedFileTypes, err
}

// cleanFileTypes accepts what people write, such as ".EXE", and refuses what is no type.
func cleanFileTypes(types []string) ([]string, error) {
	out := []string{}
	for _, raw := range types {
		kind := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(raw), "."))
		if kind == "" || slices.Contains(out, kind) {
			continue
		}
		if !fileType.MatchString(kind) {
			return nil, apperr.Invalid("A blocked file type is an extension, such as exe.")
		}
		out = append(out, kind)
	}
	return out, nil
}

// HasMark reports whether something the instance only does once has been done.
func (s *Service) HasMark(ctx context.Context, name string) (bool, error) {
	var found bool
	err := s.pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM settings WHERE key = $1)", name).Scan(&found)
	return found, err
}

// SetMark remembers that something the instance only does once has been done.
func (s *Service) SetMark(ctx context.Context, name string) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO settings (key, value) VALUES ($1, 'true') ON CONFLICT (key) DO NOTHING`, name)
	return err
}

// Update stores new values. The caller must be an administrator (route rule).
func (s *Service) Update(ctx context.Context, c identity.Caller, v Values) error {
	if v.TrashRetentionDays < 1 || v.TrashRetentionDays > 3650 {
		return apperr.Invalid("Trash retention must be between 1 and 3650 days.")
	}
	if v.MaxUploadMiB < 1 || v.MaxUploadMiB > 10240 {
		return apperr.Invalid("The maximum upload size must be between 1 MiB and 10 GiB.")
	}
	blocked, err := cleanFileTypes(v.BlockedFileTypes)
	if err != nil {
		return err
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		before, err := s.GetIn(ctx, tx)
		if err != nil {
			return err
		}
		stored := map[string]any{keyTrashRetentionDays: v.TrashRetentionDays, keyMaxUploadMiB: v.MaxUploadMiB,
			keyMailEnabled: v.MailEnabled, keyMailExcerpts: v.MailExcerpts,
			keyReactionsEnabled: v.ReactionsEnabled, keyGroupMentions: v.GroupMentions, keyBlockedFileTypes: blocked}
		for key, value := range stored {
			if _, err := tx.Exec(ctx, `INSERT INTO settings (key, value) VALUES ($1, $2)
				ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = now()`, key, value); err != nil {
				return err
			}
		}
		changes, err := Changes(before, stored, valuesSafeFields)
		if err != nil {
			return err
		}
		if _, err := audit.Record(ctx, tx, c.Event("settings.updated", "settings", "", "", map[string]any{"changes": changes})); err != nil {
			return err
		}
		_, err = outbox.Enqueue(ctx, tx, "settings.updated", v)
		return err
	})
	if err == nil {
		s.forgetAppearance()
	}
	return err
}
