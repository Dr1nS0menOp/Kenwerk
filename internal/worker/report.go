// SPDX-License-Identifier: Apache-2.0

// Package worker is the worker of spec 075 in Go (spec 118): the loop that does, every round,
// what the server may not, and the row in ops.workers in which each worker says what it is and
// what it can do. Only the worker writes that row, as the owner of the tables; the console
// reads it.
package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/kenwerk/kenwerk/internal/db"
)

// The platforms a worker runs on (CSL-410). Unknown shows the console every platform's way.
const (
	PlatformCompose    = "compose"
	PlatformKubernetes = "kubernetes"
	PlatformSystemd    = "systemd"
	PlatformUnknown    = "unknown"
)

// The capabilities of a worker of this release (spec 118, D6). The kinds of tasks of spec 075
// join with the waves that build them.
const (
	CapabilityMigrate     = "migrate"
	CapabilityBackup      = "backup"
	CapabilityRestore     = "restore"
	CapabilityCheckpoint  = "checkpoint"
	CapabilityEventsCheck = "events_check"
)

const (
	// LiveWithin is how recently a worker must have been seen for the console to count on it
	// (CSL-410).
	LiveWithin = 2 * time.Minute
	// forgetAfter is how long the row of a worker that went away stays (spec 118, D14).
	forgetAfter = 7 * 24 * time.Hour
	// maxProblem bounds what a worker says about a problem, as the table does.
	maxProblem = 300
)

// Target is a place the worker writes backups to (CSL-410, spec 118 D7). It names no path.
type Target struct {
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	FreeBytes  uint64 `json:"free_bytes"`
	TotalBytes uint64 `json:"total_bytes"`
}

// Setting is one setting the worker started with, as the Configuration page shows it: a
// secret as (set), with where its value came from (CSL-413).
type Setting struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Source string `json:"source"`
}

// Report is what a worker says about itself each round.
type Report struct {
	ID           uuid.UUID
	Platform     string
	Version      string
	MaxMigration int
	// LogLevel is the level the worker runs at, by name.
	LogLevel string
	// KeyFingerprint is the start of a SHA-256 of the backup key; empty without a key.
	KeyFingerprint string
	Capabilities   []string
	Targets        []Target
	// Settings are written when not nil; a worker sends them once, at its start (D13).
	Settings []Setting
	// Problem says in words what keeps the worker from a duty; empty when nothing does.
	Problem string
}

// cleanProblem keeps a problem to one short line of printable text.
func cleanProblem(p string) string {
	p = strings.Join(strings.FieldsFunc(p, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
	if r := []rune(p); len(r) > maxProblem {
		p = string(r[:maxProblem])
	}
	return p
}

// IsMissingTable says whether err means that the table of the worker's row does not exist yet:
// a database whose migrations of this release wait, such as for a backup (spec 118, rolling
// upgrades). The worker then goes on without its row.
func IsMissingTable(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "42P01"
}

// Beat writes the worker's row and returns the database's time, by which the worker judges
// every time that matters (CSL-905). In the same statement it removes the rows of workers not
// seen for a week. q must be the owner of the tables: the application role may only read.
func Beat(ctx context.Context, q db.Querier, r Report) (time.Time, error) {
	if r.Capabilities == nil {
		r.Capabilities = []string{}
	}
	if r.Targets == nil {
		r.Targets = []Target{}
	}
	targets, err := json.Marshal(r.Targets)
	if err != nil {
		return time.Time{}, err
	}
	var settings []byte
	if r.Settings != nil {
		if settings, err = json.Marshal(r.Settings); err != nil {
			return time.Time{}, err
		}
	}
	var now time.Time
	err = q.QueryRow(ctx, `WITH gone AS (
			DELETE FROM ops.workers WHERE seen_at < now() - make_interval(secs => $11) AND id <> $1)
		INSERT INTO ops.workers (id, platform, version, max_migration, log_level, key_fingerprint, capabilities,
			targets, settings, problem)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (id) DO UPDATE SET seen_at = now(), platform = EXCLUDED.platform, version = EXCLUDED.version,
			max_migration = EXCLUDED.max_migration, log_level = EXCLUDED.log_level,
			key_fingerprint = EXCLUDED.key_fingerprint, capabilities = EXCLUDED.capabilities,
			targets = EXCLUDED.targets, settings = COALESCE(EXCLUDED.settings, ops.workers.settings),
			problem = EXCLUDED.problem
		RETURNING now()`,
		r.ID, r.Platform, r.Version, r.MaxMigration, r.LogLevel, r.KeyFingerprint, r.Capabilities, targets, settings,
		cleanProblem(r.Problem), forgetAfter.Seconds()).Scan(&now)
	if err != nil {
		return time.Time{}, fmt.Errorf("worker: write the row of this worker: %w", err)
	}
	return now, nil
}

// Leave removes the worker's row, when it stops.
func Leave(ctx context.Context, q db.Querier, id uuid.UUID) error {
	_, err := q.Exec(ctx, "DELETE FROM ops.workers WHERE id = $1", id)
	return err
}

// RecordEventsCheck notes when the worker checked the event log, and the rule it found broken,
// empty when the log holds (CSL-591).
func RecordEventsCheck(ctx context.Context, q db.Querier, id uuid.UUID, breach string) error {
	_, err := q.Exec(ctx, "UPDATE ops.workers SET events_checked_at = now(), events_breach = $2 WHERE id = $1",
		id, cleanProblem(breach))
	return err
}

// Status is a worker as the console shows it.
type Status struct {
	ID           string    `json:"id"`
	Platform     string    `json:"platform"`
	Version      string    `json:"version"`
	MaxMigration int       `json:"max_migration"`
	StartedAt    time.Time `json:"started_at"`
	SeenAt       time.Time `json:"seen_at"`
	Live         bool      `json:"live"`
	LogLevel     string    `json:"log_level"`
	KeyPresent   bool      `json:"key_present"`
	// KeyFingerprint shows that the key changed, without saying anything about it.
	KeyFingerprint string   `json:"key_fingerprint"`
	Capabilities   []string `json:"capabilities"`
	Targets        []Target `json:"targets"`
	Problem        string   `json:"problem"`
	// EventsCheckedAt is when the worker last checked the event log; EventsBreach the rule it
	// found broken, empty when the log held.
	EventsCheckedAt *time.Time `json:"events_checked_at"`
	EventsBreach    string     `json:"events_breach"`
	// Settings are what the worker started with (D13); nil for a worker that did not report them.
	// The Worker section does not show them: the Configuration page does.
	Settings []Setting `json:"-"`
}

// Can says whether the worker can do capability.
func (s Status) Can(capability string) bool { return slices.Contains(s.Capabilities, capability) }

// List reads every worker that reported in the last week, the oldest start first. Live is
// judged by the database's clock.
func List(ctx context.Context, q db.Querier) ([]Status, error) {
	rows, err := q.Query(ctx, `SELECT id::text, platform, version, max_migration, started_at, seen_at,
			seen_at > now() - make_interval(secs => $1), log_level, key_fingerprint, capabilities, targets, problem,
			events_checked_at, events_breach, settings
		FROM ops.workers ORDER BY started_at, id`, LiveWithin.Seconds())
	if err != nil {
		return nil, fmt.Errorf("worker: read the workers: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Status, error) {
		var s Status
		var targets, settings []byte
		err := r.Scan(&s.ID, &s.Platform, &s.Version, &s.MaxMigration, &s.StartedAt, &s.SeenAt, &s.Live, &s.LogLevel,
			&s.KeyFingerprint, &s.Capabilities, &targets, &s.Problem, &s.EventsCheckedAt, &s.EventsBreach, &settings)
		if err != nil {
			return s, err
		}
		s.KeyPresent = s.KeyFingerprint != ""
		if err := json.Unmarshal(targets, &s.Targets); err != nil {
			return s, fmt.Errorf("worker: read the targets of %s: %v", s.ID, err)
		}
		if settings != nil {
			if err := json.Unmarshal(settings, &s.Settings); err != nil {
				return s, fmt.Errorf("worker: read the settings of %s: %v", s.ID, err)
			}
		}
		return s, nil
	})
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []Status{}
	}
	return out, nil
}

// LatestEventsCheck is the newest check of the event log any worker made: when, and the rule
// it found broken. A zero time means no worker of this release has checked yet.
func LatestEventsCheck(ctx context.Context, q db.Querier) (time.Time, string, error) {
	var at *time.Time
	var breach string
	err := q.QueryRow(ctx, `SELECT events_checked_at, events_breach FROM ops.workers
		WHERE events_checked_at IS NOT NULL ORDER BY events_checked_at DESC LIMIT 1`).Scan(&at, &breach)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, "", nil
	}
	if err != nil {
		return time.Time{}, "", fmt.Errorf("worker: read the last events check: %w", err)
	}
	return *at, breach, nil
}
