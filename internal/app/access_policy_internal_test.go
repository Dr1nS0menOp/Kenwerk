// SPDX-License-Identifier: Apache-2.0

package app

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/settings"
)

// A request the browser broke off is not an error of the server; the stricter rule still holds.

// failingRead is a database that answers every row with err.
type failingRead struct {
	db.Querier
	err error
}

func (f failingRead) QueryRow(context.Context, string, ...any) pgx.Row { return f }

func (f failingRead) Scan(...any) error { return f.err }

// readRules asks both rules of the Access settings through a database that fails, and gives
// what was logged.
func readRules(ctx context.Context, t *testing.T, err error) string {
	t.Helper()
	var out bytes.Buffer
	a := &App{log: slog.New(slog.NewJSONHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug})),
		settings: settings.NewService(nil, nil)}
	want := time.Duration(settings.DefaultAccess.IdleMinutes) * time.Minute
	if got := a.accessPolicy().IdleLimit(ctx, failingRead{err: err}); got != want {
		t.Errorf("the idle limit without the settings: %v, want %v", got, want)
	}
	if got := a.secondFactorRule(ctx, failingRead{err: err}, settings.FactorAfterGrace); got != settings.FactorAdministrators {
		t.Errorf("the stricter rule did not hold: %q", got)
	}
	return out.String()
}

func TestAReadOfARuleThatTheBrowserBrokeOffIsNoError(t *testing.T) {
	gone, giveUp := context.WithCancel(context.Background())
	giveUp()
	if log := readRules(gone, t, context.Canceled); strings.Contains(log, `"level":"ERROR"`) {
		t.Errorf("logged as an error: %s", log)
	}
}

func TestAReadOfARuleThatFailsIsStillAnError(t *testing.T) {
	gone, giveUp := context.WithCancel(context.Background())
	giveUp()
	for _, ctx := range []context.Context{context.Background(), gone} {
		if log := readRules(ctx, t, errors.New("the table is gone")); strings.Count(log, `"level":"ERROR"`) != 2 {
			t.Errorf("not logged as errors: %s", log)
		}
	}
}
