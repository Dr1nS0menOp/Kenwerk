// SPDX-License-Identifier: Apache-2.0

// Package analytics counts what is read (spec 015, part 1). A page view connects a
// named colleague to what they read, so this is a feature with its own switch, and
// counts mode keeps nothing that points at a person once a day has closed.
package analytics

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/features"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/outbox"
	"github.com/kenwerk/kenwerk/internal/pages"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/settings"
)

// The two privacy modes.
const (
	ModeCounts = "counts"
	ModeNames  = "names"
)

const (
	settingsKey          = "analytics"
	defaultRetentionDays = 365
	minRetentionDays     = 30
	maxRetentionDays     = 3650
	saltBytes            = 32
	countAgainAfter      = 30 * time.Minute
	searchTermDays       = 90
	maxTermRunes         = 100
	minTermUses          = 3
	maxListRows          = 200
)

// Settings are what an administrator chooses.
type Settings struct {
	Enabled       bool   `json:"enabled"`
	Mode          string `json:"mode"`
	RetentionDays int    `json:"retention_days"`
}

func defaults() Settings {
	return Settings{Enabled: false, Mode: ModeCounts, RetentionDays: defaultRetentionDays}
}

// Service records and reports.
type Service struct {
	pool     db.Pool
	perms    *permissions.Service
	features *features.Service
	// clock replaces time.Now where a test set one.
	clock atomic.Pointer[func() time.Time]
	// terms are the search terms of the last minute, not yet written (search_terms.go).
	terms pendingTerms
	// counting is whether analytics were on when this process last looked: a search counts its term
	// only then, so a search costs no statement to ask (search_terms.go).
	counting atomic.Bool
	// flushMu orders a flush of the terms, a deletion of all view data and a change of the switch on
	// this node, and guards lastDeletion: the id of the last deletion this node has seen.
	flushMu      sync.Mutex
	lastDeletion string
}

// NewService creates the service.
func NewService(pool db.Pool, perms *permissions.Service, f *features.Service) *Service {
	return &Service{pool: pool, perms: perms, features: f}
}

// SetClock sets the time visits are counted at. Tests pin it, so a test that runs across midnight
// UTC stays within one day.
func (s *Service) SetClock(now func() time.Time) { s.clock.Store(&now) }

// now is the time a visit is counted at.
func (s *Service) now() time.Time {
	if f := s.clock.Load(); f != nil {
		return (*f)()
	}
	return time.Now()
}

func (s *Service) today() time.Time { return s.now().UTC().Truncate(24 * time.Hour) }

func readSettings(ctx context.Context, q db.Querier) (Settings, error) {
	out := defaults()
	err := settings.Load(ctx, q, settingsKey, &out)
	return out, err
}

// Settings returns the choices of the administrator.
func (s *Service) Settings(ctx context.Context) (Settings, error) { return readSettings(ctx, s.pool) }

func (v Settings) validate() error {
	if v.Mode != ModeCounts && v.Mode != ModeNames {
		return apperr.Invalid("Analytics show counts or names.")
	}
	if v.RetentionDays < minRetentionDays || v.RetentionDays > maxRetentionDays {
		return apperr.Invalid("View data is kept for 30 to 3650 days.")
	}
	return nil
}

// SetSettings stores the choices. Leaving name mode deletes every name in the same
// transaction, so going back can never restore them (PLT-003). The route requires
// administrator.
func (s *Service) SetSettings(ctx context.Context, c identity.Caller, v Settings) error {
	if err := v.validate(); err != nil {
		return err
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	// The switch is changed with no flush or deletion in between (search_terms.go), and what this
	// process then counts by is what it stored, with the last deletion it knows of.
	s.flushMu.Lock()
	defer s.flushMu.Unlock()
	var deletion string
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) (err error) {
		deletion, err = storeSettings(ctx, tx, c, v, raw)
		return err
	})
	if err != nil {
		return err
	}
	s.followSwitch(v.Enabled, deletion)
	return nil
}

// storeSettings stores the choices in tx, and gives the id of the last deletion of view data that
// the same transaction saw, which the process that stored them counts by.
func storeSettings(ctx context.Context, tx pgx.Tx, c identity.Caller, v Settings, raw []byte) (string, error) {
	if err := lockTerms(ctx, tx); err != nil {
		return "", err
	}
	deletion, err := readDeletionMark(ctx, tx)
	if err != nil {
		return "", err
	}
	if err := settings.Store(ctx, tx, settingsKey, raw); err != nil {
		return "", err
	}
	if v.Mode != ModeNames {
		if _, err := tx.Exec(ctx, "DELETE FROM page_view_people"); err != nil {
			return "", err
		}
	}
	if _, err := audit.Record(ctx, tx, c.Event("analytics.settings_changed", "settings", "", "",
		map[string]any{"enabled": v.Enabled, "mode": v.Mode, "retention_days": v.RetentionDays})); err != nil {
		return "", err
	}
	_, err = outbox.Enqueue(ctx, tx, "analytics.settings_changed", map[string]any{"mode": v.Mode})
	return deletion, err
}

// DeleteData removes all view data. The route requires administrator.
//
// The terms of this node's last minute go with it, and so do those counted while it ran. Every
// other node drops the terms it holds when it sees the new id of the deletion (search_terms.go).
func (s *Service) DeleteData(ctx context.Context, c identity.Caller) error {
	s.flushMu.Lock()
	defer s.flushMu.Unlock()
	var deletion string
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) (err error) {
		deletion, err = deleteViewData(ctx, tx, c)
		return err
	})
	if err != nil {
		return err
	}
	s.lastDeletion = deletion
	s.forgetPendingTerms()
	return nil
}

// deleteViewData deletes all view data in tx and gives the id that tells the other nodes so.
func deleteViewData(ctx context.Context, tx pgx.Tx, c identity.Caller) (string, error) {
	if err := lockTerms(ctx, tx); err != nil {
		return "", err
	}
	for _, statement := range []string{"DELETE FROM page_view_days", "DELETE FROM page_view_seen", "DELETE FROM analytics_salts",
		"DELETE FROM page_view_people", "DELETE FROM page_view_links", "DELETE FROM analytics_days", "DELETE FROM search_terms"} {
		if _, err := tx.Exec(ctx, statement); err != nil {
			return "", err
		}
	}
	deletion, err := markDeletion(ctx, tx)
	if err != nil {
		return "", err
	}
	if _, err := audit.Record(ctx, tx, c.Event("analytics.data_deleted", "settings", "", "", nil)); err != nil {
		return "", err
	}
	_, err = outbox.Enqueue(ctx, tx, "analytics.data_deleted", map[string]any{})
	return deletion, err
}

type pageFacts struct {
	spaceID uuid.UUID
	owner   uuid.UUID
	version int
	active  bool
}

func loadFacts(ctx context.Context, q db.Querier, id uuid.UUID) (pageFacts, error) {
	var f pageFacts
	err := q.QueryRow(ctx, `SELECT p.space_id, COALESCE(p.owner_id, p.created_by), p.current_version,
			s.status = 'active' AND p.status = 'published' AND p.archived_at IS NULL
		FROM pages p JOIN spaces s ON s.id = p.space_id WHERE p.id = $1`, id).
		Scan(&f.spaceID, &f.owner, &f.version, &f.active)
	if errors.Is(err, pgx.ErrNoRows) {
		return f, apperr.NotFound()
	}
	return f, err
}

// Visit is one report from a reading screen.
type Visit struct {
	PageID  uuid.UUID
	From    *uuid.UUID
	Engaged bool
}

func (s *Service) daySalt(ctx context.Context, tx pgx.Tx, day time.Time) ([]byte, error) {
	salt := make([]byte, saltBytes)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, "INSERT INTO analytics_salts (day, salt) VALUES ($1, $2) ON CONFLICT DO NOTHING", day, salt); err != nil {
		return nil, err
	}
	err := tx.QueryRow(ctx, "SELECT salt FROM analytics_salts WHERE day = $1", day).Scan(&salt)
	return salt, err
}

func readerHash(salt []byte, user uuid.UUID) []byte {
	mac := hmac.New(sha256.New, salt)
	mac.Write(user[:])
	return mac.Sum(nil)
}

// Record counts a visit, when analytics are on for this page. It is private to the
// person and not audited: page views stay out of the audit log on purpose.
func (s *Service) Record(ctx context.Context, c identity.Caller, v Visit) error {
	if err := s.perms.RequirePage(ctx, s.pool, c.UserID, v.PageID, permissions.ActionPageView, uuid.Nil); err != nil {
		return err
	}
	st, f, counts, err := s.counted(ctx, c, v)
	if err != nil || !counts {
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		day := s.today()
		salt, err := s.daySalt(ctx, tx, day)
		if err != nil {
			return err
		}
		reader := readerHash(salt, c.UserID)
		if v.Engaged {
			return s.markEngaged(ctx, tx, day, reader, v.PageID)
		}
		return s.countOpen(ctx, tx, st, c.UserID, day, reader, f, v)
	})
}

// counted says whether a visit counts: analytics on for the instance and the space, a
// page that is active, and a reader who is not its owner. It returns the settings and the
// facts of the page that counting needs.
func (s *Service) counted(ctx context.Context, c identity.Caller, v Visit) (Settings, pageFacts, bool, error) {
	st, err := s.Settings(ctx)
	if err != nil || !st.Enabled {
		return Settings{}, pageFacts{}, false, err
	}
	f, err := loadFacts(ctx, s.pool, v.PageID)
	if err != nil {
		return Settings{}, pageFacts{}, false, err
	}
	on, err := s.features.Enabled(ctx, s.pool, f.spaceID, features.Analytics)
	if err != nil || !on || !f.active || f.owner == c.UserID {
		return Settings{}, pageFacts{}, false, err
	}
	// The version this person read: an author of a controlled page reads its working
	// version, a reader the approved one (spec 064, DOC-571).
	if f.version, err = pages.VersionSeen(ctx, s.pool, s.perms, c.UserID, v.PageID); err != nil {
		return Settings{}, pageFacts{}, false, err
	}
	return st, f, true, nil
}

func (s *Service) markEngaged(ctx context.Context, tx pgx.Tx, day time.Time, reader []byte, page uuid.UUID) error {
	tag, err := tx.Exec(ctx, `UPDATE page_view_seen SET engaged = true
		WHERE day = $1 AND reader = $2 AND page_id = $3 AND NOT engaged`, day, reader, page)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	_, err = tx.Exec(ctx, "UPDATE page_view_days SET engaged = engaged + 1 WHERE page_id = $1 AND day = $2", page, day)
	return err
}

func (s *Service) countOpen(ctx context.Context, tx pgx.Tx, st Settings, user uuid.UUID, day time.Time, reader []byte, f pageFacts, v Visit) error {
	now := s.now()
	var last time.Time
	err := tx.QueryRow(ctx, "SELECT last_at FROM page_view_seen WHERE day = $1 AND reader = $2 AND page_id = $3 FOR UPDATE",
		day, reader, v.PageID).Scan(&last)
	first := errors.Is(err, pgx.ErrNoRows)
	if err != nil && !first {
		return err
	}
	if !first && now.Sub(last) < countAgainAfter {
		return nil
	}
	if _, err := tx.Exec(ctx, `INSERT INTO page_view_seen (day, reader, page_id, last_at) VALUES ($1, $2, $3, $4)
		ON CONFLICT (day, reader, page_id) DO UPDATE SET last_at = EXCLUDED.last_at`, day, reader, v.PageID, now); err != nil {
		return err
	}
	readers := 0
	if first {
		readers = 1
	}
	if _, err := tx.Exec(ctx, `INSERT INTO page_view_days (page_id, day, views, readers) VALUES ($1, $2, 1, $3)
		ON CONFLICT (page_id, day) DO UPDATE SET views = page_view_days.views + 1, readers = page_view_days.readers + $3`,
		v.PageID, day, readers); err != nil {
		return err
	}
	if err := countLink(ctx, tx, day, v); err != nil {
		return err
	}
	if st.Mode != ModeNames {
		return nil
	}
	_, err = tx.Exec(ctx, `INSERT INTO page_view_people (page_id, user_id, first_at, last_at, last_version) VALUES ($1, $2, $3, $3, $4)
		ON CONFLICT (page_id, user_id) DO UPDATE SET last_at = EXCLUDED.last_at, views = page_view_people.views + 1,
			last_version = EXCLUDED.last_version`, v.PageID, user, now, f.version)
	return err
}

// countLink counts the way from the page a visit came from, when it came from another one.
func countLink(ctx context.Context, tx pgx.Tx, day time.Time, v Visit) error {
	if v.From == nil || *v.From == v.PageID {
		return nil
	}
	_, err := tx.Exec(ctx, `INSERT INTO page_view_links (day, from_id, to_id) SELECT $1, id, $3 FROM pages WHERE id = $2
		ON CONFLICT (day, from_id, to_id) DO UPDATE SET count = page_view_links.count + 1`, day, *v.From, v.PageID)
	return err
}

// CloseDays is the daily task: it rolls up finished days and removes the hashes and
// salts of those days, after which nothing can be traced back. The terms still in memory
// are written first, so the count of a day that just ended holds them.
func (s *Service) CloseDays(ctx context.Context) error {
	if err := s.FlushSearchTerms(ctx); err != nil {
		return err
	}
	st, err := s.Settings(ctx)
	if err != nil {
		return err
	}
	today := s.today()
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO analytics_days (day, active_users, views, new_pages, comments, searches)
			SELECT d.day,
				(SELECT count(DISTINCT reader) FROM page_view_seen s WHERE s.day = d.day),
				COALESCE((SELECT sum(views) FROM page_view_days v WHERE v.day = d.day), 0),
				(SELECT count(*) FROM pages p WHERE p.created_at::date = d.day),
				(SELECT count(*) FROM comments c WHERE c.created_at::date = d.day),
				COALESCE((SELECT sum(searches) FROM search_terms t WHERE t.day = d.day), 0)
			FROM (SELECT day FROM analytics_salts WHERE day < $1) d
			ON CONFLICT (day) DO UPDATE SET active_users = EXCLUDED.active_users, views = EXCLUDED.views,
				new_pages = EXCLUDED.new_pages, comments = EXCLUDED.comments, searches = EXCLUDED.searches`, today); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM page_view_seen WHERE day < $1", today); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM analytics_salts WHERE day < $1", today); err != nil {
			return err
		}
		keepFrom := today.AddDate(0, 0, -st.RetentionDays)
		for _, statement := range []string{"DELETE FROM page_view_days WHERE day < $1", "DELETE FROM page_view_links WHERE day < $1",
			"DELETE FROM analytics_days WHERE day < $1", "DELETE FROM page_view_people WHERE last_at < $1"} {
			if _, err := tx.Exec(ctx, statement, keepFrom); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, "DELETE FROM search_terms WHERE day < $1", today.AddDate(0, 0, -searchTermDays))
		return err
	})
}
