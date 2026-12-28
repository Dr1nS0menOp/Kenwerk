// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/exchange"
)

// collabLivePath is where the editing service says it runs (collab/server.mjs).
const collabLivePath = "/livez"

// HelperState is one optional helper as the console shows it (ARC-072).
type HelperState struct {
	Name      string    `json:"name"`
	OK        bool      `json:"ok"`
	Detail    string    `json:"detail"`
	CheckedAt time.Time `json:"checked_at"`
	// address and lastOK are kept for the office editor only: what was checked, and when it last
	// was ready.
	address string
	lastOK  *time.Time
	// stale is a check so old that the worker must have stopped looking.
	stale bool
}

// checkHelpers is the worker's minute task: it asks each configured helper whether it
// answers, and keeps the answer for the console. A helper that is no longer configured
// is forgotten. The office editor has a task of its own (checkOfficeEditor), which keeps its row.
func (a *App) checkHelpers(ctx context.Context) error {
	checks := append(a.exchange.CheckHelpers(ctx), a.checkScanner(ctx)...)
	if a.cfg.CollabURL != "" {
		checks = append(checks, exchange.ProbeURL(ctx, "collaboration", strings.TrimRight(a.cfg.CollabURL, "/")+collabLivePath))
	}
	names := []string{officeEditorHelper}
	return pgx.BeginFunc(ctx, a.pools, func(tx pgx.Tx) error {
		for _, c := range checks {
			names = append(names, c.Name)
			if _, err := tx.Exec(ctx, `INSERT INTO helper_health (name, ok, detail, checked_at) VALUES ($1, $2, $3, now())
				ON CONFLICT (name) DO UPDATE SET ok = EXCLUDED.ok, detail = EXCLUDED.detail, checked_at = EXCLUDED.checked_at`,
				c.Name, c.OK, c.Detail); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, "DELETE FROM helper_health WHERE NOT (name = ANY($1))", names)
		return err
	})
}

// HelperStates lists what the last check found.
func (a *App) HelperStates(ctx context.Context) ([]HelperState, error) {
	rows, err := a.pools.Query(ctx, `SELECT name, ok, detail, checked_at, address, last_ok_at,
		checked_at < now() - make_interval(secs => $1) FROM helper_health ORDER BY name`, officeCheckAge.Seconds())
	if err != nil {
		return nil, err
	}
	states, err := pgx.CollectRows(rows, scanHelper)
	if states == nil {
		states = []HelperState{}
	}
	return states, err
}

// HelpersDown names the helpers that did not answer their last check. The office editor is down until
// a check found it ready.
func (a *App) HelpersDown(ctx context.Context) (map[string]bool, error) {
	states, err := a.HelperStates(ctx)
	if err != nil {
		return nil, err
	}
	down := map[string]bool{}
	for _, h := range states {
		if !h.OK {
			down[h.Name] = true
		}
	}
	if a.officeEditorIn(states).State != OfficeEditorReady {
		down[officeEditorHelper] = true
	}
	return down, nil
}
