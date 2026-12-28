// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kenwerk/kenwerk/internal/assistants"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/collab"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/keys"
	"github.com/kenwerk/kenwerk/internal/linkpreview"
	"github.com/kenwerk/kenwerk/internal/mail"
	"github.com/kenwerk/kenwerk/internal/pages"
	"github.com/kenwerk/kenwerk/internal/publishing"
	"github.com/kenwerk/kenwerk/internal/sharing"
	"github.com/kenwerk/kenwerk/internal/worktask"
)

// HTTPServerForTest is the server people reach, with its time limits.
func (a *App) HTTPServerForTest() *http.Server { return a.httpServer() }

// MarkdownPlacesForTest are the places of the texts that are converted.
func (a *App) MarkdownPlacesForTest() chan struct{} { return a.markdownPlaces }

// AddMigrationForTest makes this binary know one more migration.
func (a *App) AddMigrationForTest(m db.Migration) { a.migrations = append(a.migrations, m) }

// InstallationKeysForTest is what the switch to SLH-DSA needs from master.key; its key endorses
// the backup service's key (spec 070, spec 112).
func (a *App) InstallationKeysForTest() audit.SwitchKeys {
	keys, err := SwitchKeys(a.keyring)
	if err != nil {
		panic(err)
	}
	return keys
}

// PreviewsFromForTest has the preview gateway of a running server ask outside instead of the open
// internet, which no test reaches.
func (a *App) PreviewsFromForTest(outside linkpreview.Outside) {
	*a.linkPreviews = *linkpreview.NewService(a.pools, outside, a.log)
}

// FetchAppDetailsWithForTest has a running server fetch the published details of the apps of assistants with client,
// which trusts the certificate of a test. Everything else is as newAssistants makes it.
func (a *App) FetchAppDetailsWithForTest(client *http.Client) error {
	options, err := a.assistantOptions(a.cfg, a.log)
	if err != nil {
		return err
	}
	options.MetadataClient = client
	s, err := assistants.NewService(options)
	if err != nil {
		return err
	}
	s.RestWith(a.identity.TokenRests)
	*a.assistants = *s
	return nil
}

// RunAlertsForTest runs the rules of the alerts once, as the periodic task does (spec 113).
func (a *App) RunAlertsForTest(ctx context.Context) error { return a.alerts.Run(ctx) }

// RenderAlertBodyForTest seals an alert as the queue holds it and writes its mail for recipient.
func (a *App) RenderAlertBodyForTest(ctx context.Context, recipient uuid.UUID, body []byte) (mail.Rendered, error) {
	sealed, err := a.keyring.Seal(body, accountMailContext)
	if err != nil {
		return mail.Rendered{}, err
	}
	return a.renderMail(ctx, mail.Job{Kind: mail.KindAlert, UserID: recipient, Sealed: sealed})
}

// SignCheckpointForTest runs the daily job.
func (a *App) SignCheckpointForTest(ctx context.Context) error { return a.signCheckpoint(ctx) }

// CheckWitnessForTest compares the chain with checkpoints taken from an application log,
// as `kenwerk audit verify --witness` does.
func (a *App) CheckWitnessForTest(ctx context.Context, witness []audit.Checkpoint) (audit.WitnessResult, error) {
	roots, err := InstallationRoots(a.keyring)
	if err != nil {
		return audit.WitnessResult{}, err
	}
	return audit.CompareWitness(ctx, a.pool, roots, witness)
}

// RunSealerForTest runs the sealing loop of a worker until ctx ends.
func (a *App) RunSealerForTest(ctx context.Context, every time.Duration) { a.runSealer(ctx, every) }

// SealEveryForTest is how often a worker seals.
const SealEveryForTest = sealEvery

// VerifyAuditForTest runs the daily job.
func (a *App) VerifyAuditForTest(ctx context.Context) error { return a.verifyAudit(ctx) }

// EncryptStoredFilesForTest runs the job that encrypts files written before encryption.
func (a *App) EncryptStoredFilesForTest(ctx context.Context) error { return a.encryptStoredFiles(ctx) }

// EncryptStoredFilesWithinForTest runs the encryption job with a budget of its own.
func (a *App) EncryptStoredFilesWithinForTest(ctx context.Context, budget time.Duration) error {
	return a.encryptStoredFilesWithin(ctx, budget)
}

// MoveToCascadeWithinForTest runs the move of secrets and files into the cascade with a budget
// of its own.
func (a *App) MoveToCascadeWithinForTest(ctx context.Context, budget time.Duration) error {
	return a.moveToCascadeWithin(ctx, budget)
}

// NoteCascadeSwitchForTest asks, as each node does, whether k seals secrets in both layers.
func NoteCascadeSwitchForTest(ctx context.Context, pool *pgxpool.Pool, k *keys.Keyring) error {
	return noteCascadeSwitch(ctx, pool, k)
}

// RefreshSearchTextForTest runs the pass that brings search entries up to date, with its own
// budget and size of a batch.
func (a *App) RefreshSearchTextForTest(ctx context.Context, budget time.Duration, batch int) error {
	return a.refreshSearchTextWithin(ctx, textPassRun{budget: budget, batch: batch})
}

// TextPassBatchForTest and TextPassRestForTest are the size of a batch of the pass and how many
// times as long as a batch it rests, so a measurement runs it as the worker does.
const (
	TextPassBatchForTest = textPassBatch
	TextPassRestForTest  = textPassRest
)

// RefreshSearchTextNowForTest runs the pass as the worker does.
func (a *App) RefreshSearchTextNowForTest(ctx context.Context) error { return a.refreshSearchText(ctx) }

// ResealWithHookForTest runs ResealKeys with a function that runs between reading a value and
// replacing it, so a test can change the value meanwhile.
func ResealWithHookForTest(ctx context.Context, t *KeyTools, hook func(table, column, id string)) (ResealReport, error) {
	r := resealer{pool: t.Pool, store: t.Store, keyring: t.Keyring, deadline: time.Now().Add(time.Hour),
		outOfDate:    func(sealed []byte) bool { return !t.Keyring.SealedAsNow(sealed) },
		beforeUpdate: func(c sealedColumn, id string) { hook(c.table, c.column, id) }}
	return r.run(ctx)
}

// UseMailForTest sends account mail through the queue, as with a mail server.
func (a *App) UseMailForTest() {
	a.identity.SetMailer(accountMailer{keyring: a.keyring}, "http://example.test")
}

// UseWorkerKindsForTest gives the tasks of the worker the kinds a test made: no kind of task
// exists in a release before waves CS3 to CS5, so the route is tested with its own.
func (a *App) UseWorkerKindsForTest(kinds worktask.Kinds) { a.worktasks.UseKinds(kinds) }

// RenderMailForTest writes a mail from the queue.
func (a *App) RenderMailForTest(ctx context.Context, j mail.Job) (mail.Rendered, error) {
	return a.renderMail(ctx, j)
}

// EventListenersForTest gives every durable listener of the queue by name.
func (a *App) EventListenersForTest() map[string]func(context.Context, []byte) error {
	out := map[string]func(context.Context, []byte) error{}
	for name, handle := range a.eventListeners() {
		out[name] = handle
	}
	return out
}

// SharingForTest is the sharing module, for a test that calls it without the HTTP layer.
func (a *App) SharingForTest() *sharing.Service { return a.sharing }

// PublishingForTest lets a test lower the limits of release runs (spec 073).
func (a *App) PublishingForTest() *publishing.Service { return a.publishing }

// PagesForTest gives tests the pages service, to write twins as a release does.
func (a *App) PagesForTest() *pages.Service { return a.pages }

// CollabForTest gives the service that answers the editing service.
func (a *App) CollabForTest() *collab.Service { return a.collab }

// NoteNATSDrainedForTest runs the task that notes the drain of NATS after the switch.
func (a *App) NoteNATSDrainedForTest(ctx context.Context) error { return a.noteNATSDrained(ctx) }

// InMaintenanceForTest tells whether mail and jobs wait.
func (a *App) InMaintenanceForTest(ctx context.Context) (bool, error) { return a.inMaintenance(ctx) }
