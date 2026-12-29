// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/keys"
	"github.com/kenwerk/kenwerk/internal/settings"
	"github.com/kenwerk/kenwerk/internal/signature"
	"github.com/kenwerk/kenwerk/internal/tracing"
	"github.com/kenwerk/kenwerk/internal/version"
)

const (
	heartbeatEvery = 15 * time.Second
	// A node that was not seen for this long counts as gone.
	nodeLiveWindow = time.Minute
	// How often the head of the audit chain is signed. It bounds what an owner of the
	// database can remove from the tail before the witness holds a copy (ADR-039).
	checkpointEvery = 5 * time.Minute
	// sealEvery is how often a worker seals the audit events that wait (ADR-041). It is the
	// usual delay between a save and its place in the chain; the health page warns from
	// health.AuditSealWarnAfter.
	sealEvery = time.Second
	// sealOnStop is how long a stopping worker spends sealing what is left.
	sealOnStop = 5 * time.Second
)

// alwaysEnabled passes every record to its handler, whatever level that was set to, so
// a quieter log level cannot drop the witness of the audit log.
type alwaysEnabled struct{ slog.Handler }

func (alwaysEnabled) Enabled(context.Context, slog.Level) bool { return true }

func (a *App) maxMigration() int {
	if n := len(a.migrations); n > 0 {
		return a.migrations[n-1].Version
	}
	return 0
}

// olderReleaseRuns says whether a live node knows fewer migrations than this one: a
// previous release still running beside it during an upgrade (spec 074, TPL-1103). It reads
// through q, so a caller that holds a transaction needs no second connection.
func (a *App) olderReleaseRuns(ctx context.Context, q db.Querier) (bool, error) {
	var older bool
	err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM nodes
		WHERE last_seen_at > now() - make_interval(secs => $1) AND max_migration < $2)`,
		nodeLiveWindow.Seconds(), a.maxMigration()).Scan(&older)
	return older, err
}

// RegisterNode records this process in the node registry, within livenessTimeout. It writes on the
// pool of renewals, so work that fills the node's other pools never makes the node look gone.
func (a *App) RegisterNode(ctx context.Context) error {
	if a.nodeID == [16]byte{} {
		a.nodeID = ids.New()
	}
	register, cancel := context.WithTimeout(ctx, livenessTimeout)
	defer cancel()
	// The level this node runs at goes in the update it already makes, so the console shows
	// where a log level for a while took (spec 075, CSL-572 and CSL-701).
	// The settings this process started with do not change while it runs, so they are written with
	// the first heartbeat that succeeds, not with every one (spec 118, D33).
	var started []byte
	if !a.nodeSettingsSent.Load() {
		var err error
		if started, err = a.nodeSettingsJSON(); err != nil {
			return fmt.Errorf("app: write down the settings of this node: %w", err)
		}
	}
	_, err := a.renewals.Exec(register, `INSERT INTO nodes (id, role, version, max_migration, log_level, settings,
			office_listener, office_called_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, now() - make_interval(secs => $8))
		ON CONFLICT (id) DO UPDATE SET last_seen_at = now(), log_level = EXCLUDED.log_level,
			settings = COALESCE(EXCLUDED.settings, nodes.settings), office_listener = EXCLUDED.office_listener,
			office_called_at = EXCLUDED.office_called_at`,
		a.nodeID, string(a.cfg.Role), version.Version, a.maxMigration(), settings.LevelName(a.runningLevel()), started,
		a.officeListenerState(), a.sinceOfficeCall())
	if err == nil {
		a.nodeSettingsSent.Store(true)
	}
	return err
}

func (a *App) heartbeat(ctx context.Context) {
	for {
		if err := a.RegisterNode(ctx); err != nil && ctx.Err() == nil {
			a.log.Warn("node heartbeat failed", "error", err)
		}
		select {
		case <-ctx.Done():
			// Leave the registry at once, so a contract migration need not wait for us.
			leave, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
			defer cancel()
			_, _ = a.renewals.Exec(leave, "DELETE FROM nodes WHERE id = $1", a.nodeID)
			return
		case <-time.After(heartbeatEvery):
		}
	}
}

// RunContractMigrations applies pending contract migrations once every live node
// knows them, so no node still needs what they remove (docs/blueprint/07). A node that
// leaves migrations to another process runs none: in Compose the backup service does (spec
// 070). It is exported for tests.
func (a *App) RunContractMigrations(ctx context.Context) (int, error) {
	if a.cfg.LeavesMigrations() {
		return 0, nil
	}
	pending, due, err := contractDue(ctx, a.pools, a.migrations, a.cfg.ContractGrace)
	if err != nil || !due {
		return 0, err
	}
	if err := a.migrate(ctx, db.Options{IncludeContract: true, Log: a.log}); err != nil {
		return 0, err
	}
	return len(pending), recordContracts(ctx, a.pools, "worker", pending)
}

// contractDue lists the pending contract migrations and says whether they may run now:
// every live node knows them, and every node has run this release for the grace period
// (KENWERK_CONTRACT_GRACE), so a problem found the next day can still be rolled back
// (spec 048 D1).
func contractDue(ctx context.Context, q db.Querier, migs []db.Migration, grace time.Duration) ([]db.Migration, bool, error) {
	pending, err := db.PendingContract(ctx, q, migs)
	if err != nil || len(pending) == 0 {
		return nil, false, err
	}
	var oldest int
	var youngestStart *time.Time
	err = q.QueryRow(ctx, `SELECT COALESCE(min(max_migration), 0), max(started_at) FROM nodes
		WHERE last_seen_at > now() - make_interval(secs => $1)`, nodeLiveWindow.Seconds()).Scan(&oldest, &youngestStart)
	if err != nil {
		return nil, false, err
	}
	if oldest < pending[len(pending)-1].Version {
		return pending, false, nil // an older node is still alive, or no node reported yet
	}
	if youngestStart != nil && time.Since(*youngestStart) < grace {
		return pending, false, nil
	}
	return pending, true, nil
}

// recordContracts writes each contract migration that ran into the audit log.
func recordContracts(ctx context.Context, pool db.Pool, actor string, ran []db.Migration) error {
	for _, m := range ran {
		if err := audit.RecordStandalone(ctx, pool, audit.Event{ActorType: audit.ActorSystem, ActorID: actor,
			Action: "system.contract_migrated", ObjectType: "migration", ObjectID: fmt.Sprintf("%04d_%s", m.Version, m.Name),
			Result: audit.ResultSuccess}); err != nil {
			return err
		}
	}
	return nil
}

func (a *App) runContractMigrations(ctx context.Context) error {
	_, err := a.RunContractMigrations(ctx)
	return err
}

// SealAudit puts the audit events that wait into the chain now.
func (a *App) SealAudit(ctx context.Context) error {
	ctx, end := tracing.Span(ctx, "audit seal", "")
	sealed, err := audit.SealWaiting(ctx, a.pools)
	tracing.Count(ctx, "kenwerk.audit.sealed", sealed)
	end(err)
	return err
}

// runSealer seals the waiting audit events every interval until ctx ends, then once more,
// so a worker that stops leaves as little as it can for the next one. Every worker runs it;
// the lock of the chain lets one seal at a time.
func (a *App) runSealer(ctx context.Context, interval time.Duration) {
	for {
		if err := a.SealAudit(ctx); err != nil && ctx.Err() == nil {
			a.log.Error("sealing the audit log failed", "error", err)
		}
		select {
		case <-ctx.Done():
			last, cancel := context.WithTimeout(context.WithoutCancel(ctx), sealOnStop)
			defer cancel()
			if err := a.SealAudit(last); err != nil {
				a.log.Warn("sealing the audit log on stop failed", "error", err)
			}
			return
		case <-time.After(interval):
		}
	}
}

// CheckAudit seals what waits, then verifies the chain and the signatures on its
// checkpoints, so the answer covers every event committed before it was asked.
func (a *App) CheckAudit(ctx context.Context) (audit.VerifyResult, error) {
	if err := a.SealAudit(ctx); err != nil {
		return audit.VerifyResult{}, err
	}
	roots, err := InstallationRoots(a.keyring)
	if err != nil {
		return audit.VerifyResult{}, err
	}
	return audit.Check(ctx, a.pools, roots)
}

// InstallationRoots are the installation's two public keys, derived from the root of
// master.key, from which every verification of the audit chain starts (spec 112).
func InstallationRoots(k *keys.Keyring) (audit.Installation, error) {
	public, err := k.PublicKeys()
	return audit.Installation(public), err
}

// postQuantumMigration is the first migration of spec 112. A node that knows fewer signs with
// Ed25519 and cannot read SLH-DSA, so nothing switches while one is alive (spec 112, D8).
const postQuantumMigration = 92

// ReleaseBeforePostQuantumRuns says whether a live node of a release before spec 112 runs. The
// backup service asks it too, before it makes the switch.
func ReleaseBeforePostQuantumRuns(ctx context.Context, q db.Querier) (bool, error) {
	var older bool
	err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM nodes
		WHERE last_seen_at > now() - make_interval(secs => $1) AND max_migration < $2)`,
		nodeLiveWindow.Seconds(), postQuantumMigration).Scan(&older)
	return older, err
}

// verifyAudit raises the alarm when the audit log does not hold. The console shows the
// result of this job, so a failure reaches a person and not only the log.
func (a *App) verifyAudit(ctx context.Context) error {
	res, err := a.CheckAudit(ctx)
	if err != nil {
		return err
	}
	if !res.OK {
		a.log.Error("AUDIT LOG TAMPERING DETECTED", "first_bad_seq", res.FirstBadSeq, "reason", res.Reason)
	}
	return audit.RecordStandalone(ctx, a.pools, audit.Event{ActorType: audit.ActorSystem, ActorID: "worker",
		Action: "audit.verified", ObjectType: "audit_log", Result: resultOf(res.OK),
		Details: map[string]any{"ok": res.OK, "checked": res.Checked, "first_bad_seq": res.FirstBadSeq}})
}

func resultOf(ok bool) string {
	if ok {
		return audit.ResultSuccess
	}
	return audit.ResultFailure
}

// signCheckpoint signs the current head of the audit chain. Someone who rewrites
// the whole chain cannot forge these without the key. Each checkpoint also goes to the
// application log once it is committed, as the witness outside the database (ADR-039):
// a line for a checkpoint that was rolled back would look like a removed tail.
//
// Once the backup service signs with a key of its own, this job stops by itself (spec 070).
func (a *App) signCheckpoint(ctx context.Context) error {
	signer, err := a.keyring.InstallationSigner()
	if err != nil {
		return err
	}
	if err := a.switchSigning(ctx, signer); err != nil {
		return err
	}
	// The node that made the switch seals secrets in both layers at once; the others learn it
	// within a heartbeat (spec 112, D16).
	if err := noteCascadeSwitch(ctx, a.pools, a.keyring); err != nil {
		return err
	}
	// Then seal, so the checkpoint covers what happened up to now, the record of a switch just
	// made included, and not only what the sealer already reached.
	if err := a.SealAudit(ctx); err != nil {
		return err
	}
	cp, signed, err := audit.SignCheckpoint(ctx, a.pools, signer)
	switch {
	case errors.Is(err, audit.ErrNotSwitched):
		a.log.Debug("audit checkpoints wait for the switch to SLH-DSA")
		return nil
	case errors.Is(err, audit.ErrKeyNotInForce):
		a.log.Debug("the backup service signs the audit checkpoints")
		return nil
	}
	if err != nil || !signed {
		return err
	}
	a.witness.Info(audit.WitnessMessage, cp.WitnessAttrs()...)
	return nil
}

// switchSigning makes the switch to SLH-DSA once no node of an older release runs (spec 112,
// D8). Where a backup service brought its own key in, it makes the switch itself (D9).
func (a *App) switchSigning(ctx context.Context, signer *signature.Signer) error {
	switched, _, err := audit.Switched(ctx, a.pools)
	if err != nil || switched {
		return err
	}
	if _, backupSigns, err := audit.KeyInForce(ctx, a.pools); err != nil || backupSigns {
		return err
	}
	if older, err := ReleaseBeforePostQuantumRuns(ctx, a.pools); err != nil || older {
		return err
	}
	keys, err := SwitchKeys(a.keyring)
	if err != nil {
		return err
	}
	from, done, err := audit.Switch(ctx, a.pools, keys)
	if err == nil && done {
		a.log.Info("audit checkpoints are signed with SLH-DSA from now on", "from_seq", from)
	}
	return err
}

// SwitchKeys is what the switch to SLH-DSA needs from the keyring.
func SwitchKeys(k *keys.Keyring) (audit.SwitchKeys, error) {
	signer, err := k.InstallationSigner()
	if err != nil {
		return audit.SwitchKeys{}, err
	}
	legacy, err := k.LegacyInstallationKey()
	if err != nil {
		return audit.SwitchKeys{}, err
	}
	endorsement, err := k.SwitchEndorsement()
	return audit.SwitchKeys{Signer: signer, Legacy: legacy, Endorsement: endorsement}, err
}

// NodeStatus is one row of the admin console's node list.
type NodeStatus struct {
	ID           string    `json:"id"`
	Role         string    `json:"role"`
	Version      string    `json:"version"`
	MaxMigration int       `json:"max_migration"`
	StartedAt    time.Time `json:"started_at"`
	LastSeenAt   time.Time `json:"last_seen_at"`
	Live         bool      `json:"live"`
	// LogLevel is the level the node runs at; empty for a node of a release before spec 075.
	LogLevel string `json:"log_level"`
}

// listNodes reads the node registry, oldest start first.
func listNodes(ctx context.Context, q db.Querier) ([]NodeStatus, error) {
	rows, err := q.Query(ctx, `SELECT id::text, role, version, max_migration, started_at, last_seen_at,
			last_seen_at > now() - make_interval(secs => $1), log_level
		FROM nodes ORDER BY started_at`, nodeLiveWindow.Seconds())
	if err != nil {
		return nil, err
	}
	nodes, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (NodeStatus, error) {
		var n NodeStatus
		err := r.Scan(&n.ID, &n.Role, &n.Version, &n.MaxMigration, &n.StartedAt, &n.LastSeenAt, &n.Live, &n.LogLevel)
		return n, err
	})
	if nodes == nil {
		nodes = []NodeStatus{}
	}
	return nodes, err
}

// ownState says how the node that answers finds its file store and whether it takes traffic.
func (a *App) ownState(ctx context.Context) (storageState, ready string) {
	storageState, ready = "ok", "ready"
	if err := a.store.Healthy(ctx); err != nil {
		storageState = "error"
	}
	if err := a.Ready(ctx); err != nil {
		ready = err.Error()
	}
	return storageState, ready
}

// SystemStatus is what the admin console shows under system health.
func (a *App) SystemStatus(ctx context.Context) (any, error) {
	nodes, err := listNodes(ctx, a.pools)
	if err != nil {
		return nil, err
	}
	var unpublished, failedJobs, queuedJobs, storageQueue, trashItems int
	var applied int
	err = a.pools.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM outbox_events WHERE published_at IS NULL),
		(SELECT count(*) FROM jobs WHERE status = 'failed' AND created_at > now() - interval '7 days'),
		(SELECT count(*) FROM jobs WHERE status = 'queued'),
		(SELECT count(*) FROM storage_deletions),
		(SELECT count(*) FROM trash_items),
		(SELECT COALESCE(max(version), 0) FROM schema_migrations)`).
		Scan(&unpublished, &failedJobs, &queuedJobs, &storageQueue, &trashItems, &applied)
	if err != nil {
		return nil, err
	}
	pending, err := db.PendingContract(ctx, a.pools.For(ctx), a.migrations)
	if err != nil {
		return nil, err
	}
	storageState, ready := a.ownState(ctx)
	helpers, err := a.HelperStates(ctx)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"helpers": slices.DeleteFunc(helpers, waitsForOfficeEditor),
		"version": version.Version, "build_date": version.Date, "ready": ready, "storage": storageState, "queue_healthy": a.queue.Healthy(),
		"nodes": nodes, "migrations_applied": applied, "contract_pending": len(pending),
		"outbox_unpublished": unpublished, "jobs_queued": queuedJobs, "jobs_failed_7d": failedJobs,
		"storage_queue": storageQueue, "trash_items": trashItems,
		"oidc_configured": a.sso.Provider() != nil,
		// Of the node that answers, as ready and storage are.
		"office_listener": a.EngineListenerState(),
	}, nil
}
