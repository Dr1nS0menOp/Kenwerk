// SPDX-License-Identifier: Apache-2.0

package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/config"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/restore"
	"github.com/kenwerk/kenwerk/internal/worktask"
)

// cmdTask is `kenwerk task request KIND [PARAMS]` (spec 118, CSL-434): the road for an operator who
// has the machine and no console. Run inside the worker, which holds the owner of the tables and
// the backup key, it needs no code carried by a person.
func cmdTask(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 || args[0] != "request" {
		return errors.New("usage: kenwerk task request [--key FILE] KIND [PARAMS-AS-JSON]")
	}
	fs := flag.NewFlagSet("task request", flag.ContinueOnError)
	fs.SetOutput(stderr)
	keyPath := fs.String("key", workerSetting(os.LookupEnv, settingBackupKeyFile, defaultBackupKey),
		"the backup key; a task that needs a confirmation code needs it")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	cfg, err := config.FromEnvironment()
	if err != nil {
		return err
	}
	url, err := ownerURL(cfg)
	if err != nil {
		return err
	}
	pool, err := db.Open(ctx, url)
	if err != nil {
		return err
	}
	defer pool.Close()
	return askForTask(ctx, pool, worktask.ReleaseKinds(), workerGate(*keyPath, io.Discard), fs.Args(), stdout)
}

// askForTask reads the kind and the params of the command line and asks for the task as the worker
// that runs here would.
func askForTask(ctx context.Context, owner *pgxpool.Pool, kinds worktask.Kinds, gate restore.Gate, args []string,
	stdout io.Writer) error {
	w := worktask.NewWorker(owner, kinds, uuid.New(), gate, func(string) {}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if len(args) == 0 || len(args) > 2 {
		return fmt.Errorf("usage: kenwerk task request [--key FILE] KIND [PARAMS-AS-JSON]; the kinds of this release: %s", w.KindList())
	}
	// At most one more word follows the kind; none means no params.
	kind, params := args[0], cmp.Or(strings.Join(args[1:], ""), "{}")
	task, err := w.AskByCommand(ctx, kind, worktask.Params(params))
	if e, ok := apperr.As(err); ok {
		return errors.New(e.Message)
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "task %s of kind %s asked for; the worker takes it within a minute\n", task.ID, task.Kind)
	return nil
}
