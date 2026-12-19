// SPDX-License-Identifier: Apache-2.0

package worktask

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// The states of a task (CSL-405). A task is open until it is done, failed, refused or cancelled.
const (
	StateRequested    = "requested"
	StateAwaitingCode = "awaiting_code"
	StateConfirmed    = "confirmed"
	StateRunning      = "running"
	StateDone         = "done"
	StateFailed       = "failed"
	StateRefused      = "refused"
	StateCancelled    = "cancelled"
)

// openStates are the states of a task that has not ended, as the partial index of the table
// names them.
var openStates = []string{StateRequested, StateAwaitingCode, StateConfirmed, StateRunning}

// ListLimit is how many tasks the console reads, newest first (CSL-703).
const ListLimit = 50

const (
	// CodeLifetime is how long the code of a task waits for a person, and Tries how many wrong
	// codes end it (CSL-430). They are the numbers of a restore (spec 070).
	CodeLifetime = 30 * time.Minute
	Tries        = 3
	// KeepFinished is how long a task that ended stays in the table (CSL-444).
	KeepFinished = 400 * 24 * time.Hour
)

// Task is a task as the console shows it. It never holds the code that was entered or the seal.
type Task struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Tier  int    `json:"tier"`
	State string `json:"state"`
	// Words says what the task does, in a sentence, as the kind gives it.
	Words string `json:"words"`
	// RequestedBy is the person who asked; empty when the command inside the worker did, and
	// RequestedByName is how they are called.
	RequestedBy     string     `json:"requested_by"`
	RequestedByName string     `json:"requested_by_name"`
	RequestedAt     time.Time  `json:"requested_at"`
	NotBefore       *time.Time `json:"not_before"`
	// CodeShown says the worker wrote the code to its log; CodeValidUntil is when it stops
	// working, and TriesLeft how many wrong codes the task still allows.
	CodeShown      bool       `json:"code_shown"`
	CodeValidUntil *time.Time `json:"code_valid_until"`
	TriesLeft      int        `json:"tries_left"`
	// Step is where the task is, or was when it ended, in words.
	Step       string          `json:"step"`
	Progress   json.RawMessage `json:"progress"`
	Result     json.RawMessage `json:"result"`
	FinishedAt *time.Time      `json:"finished_at"`
}

// Open says whether the task has not ended.
func (t Task) Open() bool {
	return t.State == StateRequested || t.State == StateAwaitingCode || t.State == StateConfirmed || t.State == StateRunning
}

// row is a task as the table holds it, for the worker.
type row struct {
	ID          uuid.UUID
	Kind        string
	Params      Params
	Tier        int
	State       string
	RequestedBy *uuid.UUID
	RequestedAt time.Time
	NotBefore   *time.Time
	CodeEntered *string
	// CodeEnteredAt is the database's time of the entry, which decides whether the code was in time.
	CodeEnteredAt *time.Time
	WrongCodes    int
	CodeShownAt   *time.Time
	Seal          []byte
	ClaimedBy     *uuid.UUID
	ClaimedAt     *time.Time
	Step          string
	Progress      json.RawMessage
	Result        json.RawMessage
	FinishedAt    *time.Time
}

const rowColumns = `id, kind, params, tier, state, requested_by, requested_at, not_before, code_entered, code_entered_at,
	wrong_codes, code_shown_at, seal, claimed_by, claimed_at, step, progress, result, finished_at`

// scanTargets are the fields of a row in the order of rowColumns.
func (t *row) scanTargets() []any {
	return []any{&t.ID, &t.Kind, &t.Params, &t.Tier, &t.State, &t.RequestedBy, &t.RequestedAt, &t.NotBefore,
		&t.CodeEntered, &t.CodeEnteredAt, &t.WrongCodes, &t.CodeShownAt, &t.Seal, &t.ClaimedBy, &t.ClaimedAt, &t.Step,
		&t.Progress, &t.Result, &t.FinishedAt}
}

func scanRow(r pgx.Row) (row, error) {
	var t row
	err := r.Scan(t.scanTargets()...)
	return t, err
}

// show is the task as the console sees it.
func (ks Kinds) show(t row) Task {
	out := Task{ID: t.ID.String(), Kind: t.Kind, Tier: t.Tier, State: t.State, Words: "a task this release does not know",
		RequestedAt: t.RequestedAt, NotBefore: t.NotBefore, CodeShown: t.CodeShownAt != nil,
		TriesLeft: Tries - t.WrongCodes, Step: t.Step, Progress: t.Progress, Result: t.Result, FinishedAt: t.FinishedAt}
	if k := ks.Find(t.Kind); k != nil {
		out.Words = k.Words(t.Params)
	}
	if t.RequestedBy != nil {
		out.RequestedBy = t.RequestedBy.String()
	}
	if t.CodeShownAt != nil && t.State == StateAwaitingCode {
		until := t.CodeShownAt.Add(CodeLifetime)
		out.CodeValidUntil = &until
	}
	return out
}

// IsMissingTable says whether err means ops.tasks does not exist yet: a database whose migration
// 0115 waits, such as for a backup. The reads of the console then show no task.
func IsMissingTable(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "42P01"
}

// exclusion is the code with which the database refuses a task beside a restore, and a restore
// beside a task (migration 0115, CSL-406).
const exclusion = "23P01"

func isExclusion(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == exclusion
}

// List reads the newest tasks for the console (CSL-703): a limit of ListLimit by the time they
// were asked for, so one read stays small however many tasks the table holds.
func (s *Service) List(ctx context.Context) ([]Task, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+rowColumns+" FROM ops.tasks ORDER BY requested_at DESC, id DESC LIMIT $1", ListLimit)
	if IsMissingTable(err) {
		return []Task{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("worktask: read the tasks: %w", err)
	}
	out := []Task{}
	kinds := s.currentKinds()
	collected, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (row, error) { return scanRow(r) })
	if err != nil {
		return nil, fmt.Errorf("worktask: read the tasks: %w", err)
	}
	var askers []uuid.UUID
	for _, t := range collected {
		if t.RequestedBy != nil {
			askers = append(askers, *t.RequestedBy)
		}
	}
	names, err := s.people.DisplayNames(ctx, s.pool, askers)
	if err != nil {
		return nil, fmt.Errorf("worktask: read the names of those who asked: %w", err)
	}
	for _, t := range collected {
		shown := kinds.show(t)
		if t.RequestedBy != nil {
			shown.RequestedByName = names[*t.RequestedBy]
		}
		out = append(out, shown)
	}
	return out, nil
}
