// SPDX-License-Identifier: Apache-2.0

// Command kenwerk is the single Kenwerk binary.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/app"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/config"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/events"
	"github.com/kenwerk/kenwerk/internal/example"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/instance"
	"github.com/kenwerk/kenwerk/internal/keys"
	"github.com/kenwerk/kenwerk/internal/pages"
	"github.com/kenwerk/kenwerk/internal/publishing"
	"github.com/kenwerk/kenwerk/internal/restore"
	"github.com/kenwerk/kenwerk/internal/settings"
	"github.com/kenwerk/kenwerk/internal/signature"
	"github.com/kenwerk/kenwerk/internal/version"
)

const usage = `Usage: kenwerk <command> [flags]

Commands:
  serve                     run the server (role from KENWERK_ROLE)
  migrate [--contract] [--without-backup]
                            apply pending migrations; --without-backup upgrades once
                            without a recent backup and records that in the audit log
  user create-admin         create a local administrator (password on stdin)
  setup-code                print a new one-time code for the setup screen of a new install
  audit verify [--witness FILE [--report]]
                            verify the audit log hash chain, and compare it with the
                            checkpoints in an application log (FILE, or - for stdin);
                            --report records the result for the console's audit area
  audit prune               remove audit rows past their retention, as the owner of the tables
  events check              check that the event log lost nothing: no gap in its positions, no
                            cursor past an event it did not hand over, nothing waiting long
                            while a worker runs (spec 068); exits 1 at the first breach
  events switch postgres|nats
                            send the events through PostgreSQL, or back through NATS, from the
                            next relay batch on; postgres waits until no node of an older
                            release runs (spec 068)
  events status             show the transport, whether NATS is drained, and whether the
                            release without NATS may be installed
  backup note               record that a complete backup was just made (scripts/backup.sh runs it)
  backup next|report|restore-checked
                            what the backup worker asks and tells the console; see kenwerk backup
  backup held [--held FILE] how many backups the backup worker holds to, from its own file
  backup restore-request --name BACKUP --confirm INSTALLATION
                            restore a backup over this installation: the backup worker stops
                            every node, makes a safety backup, restores and checks (spec 059)
  backup restore-prepare|restore-run|restore-abort|restore-way-back
                            the steps of a restore, which the backup worker runs
  worker run                the worker (spec 118): every round, at most a minute apart, migrate,
                            sign a checkpoint, report to the console, and back up, restore or
                            write a confirmation code as the console asks; stops on SIGTERM
  worker once               make one backup now and exit with its result
  worker migrate            what the backup service runs every round as the owner of the tables:
                            this release's migrations, and contract migrations after the grace
  worker checkpoint [--key FILE]
                            sign the head of the audit chain with the backup service's key,
                            derived from the backup key FILE (spec 070)
  task request [--key FILE] KIND [PARAMS-AS-JSON]
                            ask the worker for a task from the command line, inside the worker:
                            no console, no mail, and a confirmation code is filled in for you
                            (spec 118)
  key <step>                replace master.key without downtime; see kenwerk key
  signatures verify         verify every electronic signature against its content and its
                            audit entry, such as after a restore; exits 1 when one does not match
  session end --email ADDR  log one person out everywhere, without disabling them
  session end --all         log everyone out, for an incident
  config check [--offline]  check the environment and KENWERK_CONFIG_FILE as a start would,
                            print each setting and where it came from, secrets hidden, and
                            try the mail server, identity provider and publish folder
  check publishing [--fix]  recompute the release status of every page of every pair of draft
                            and published spaces, list what drifted, and fix it with --fix
  healthcheck               ask a running server on this machine whether it is ready
  doctor                    check disk, database, backup, migrations, work, mail, login,
                            release, configuration and keys, and print a report that
                            holds no secret; exits 1 when something needs a person now
  client <command>          use the API of a server with a token; see kenwerk client
  mcp                       serve an assistant over the Model Context Protocol on standard
                            input and output, with a token for an assistant; see kenwerk mcp help
  version                   print the version
`

func main() { os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr)) }

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var err error
	switch args[0] {
	case "version":
		fmt.Fprintln(stdout, version.Version)
		return 0
	case "client":
		return cmdClient(ctx, args[1:], os.Getenv, stdout, stderr)
	case "mcp":
		return cmdMCP(ctx, args[1:], os.Getenv, os.Stdin, os.Stdout, stderr)
	case "serve":
		err = cmdServe(ctx)
	case "migrate":
		err = cmdMigrate(ctx, args[1:], stdout)
	case "user":
		if len(args) < 2 || args[1] != "create-admin" {
			fmt.Fprint(stderr, usage)
			return 2
		}
		err = cmdCreateAdmin(ctx, args[2:], stdin, stdout)
	case "audit":
		switch {
		case len(args) >= 2 && args[1] == "verify":
			err = cmdAuditVerify(ctx, args[2:], stdin, stdout)
		case len(args) >= 2 && args[1] == "prune":
			err = cmdAuditPrune(ctx, stdout)
		default:
			fmt.Fprint(stderr, usage)
			return 2
		}
	case "backup":
		switch {
		case len(args) >= 2 && args[1] == "note":
			err = cmdBackupNote(ctx, stdout)
		case len(args) >= 2 && args[1] == "next":
			err = traced(ctx, "backup next", func(ctx context.Context) error { return cmdBackupNext(ctx, args[2:], stdout, stderr) })
		case len(args) >= 2 && args[1] == "held":
			err = cmdBackupHeld(args[2:], stdout)
		case len(args) >= 2 && args[1] == "report":
			err = traced(ctx, "backup report", func(ctx context.Context) error { return cmdBackupReport(ctx, args[2:], stdout) })
		case len(args) >= 2 && args[1] == "restore-checked":
			err = traced(ctx, "backup restore-checked", func(ctx context.Context) error {
				return cmdBackupRestoreChecked(ctx, args[2:], stdout)
			})
		case len(args) >= 2 && args[1] == "restore-request":
			err = cmdBackupRestoreRequest(ctx, args[2:], stdout)
		case len(args) >= 2 && args[1] == "restore-prepare":
			err = cmdBackupRestorePrepare(ctx, args[2:], stdout)
		case len(args) >= 2 && args[1] == "restore-run":
			err = cmdBackupRestoreRun(ctx, args[2:], stdout)
		case len(args) >= 2 && args[1] == "restore-abort":
			err = cmdBackupRestoreAbort(ctx, args[2:], stdout)
		case len(args) >= 2 && args[1] == "restore-way-back":
			err = cmdBackupRestoreWayBack(ctx, args[2:], stdout)
		default:
			fmt.Fprint(stderr, usage)
			return 2
		}
	case "signatures":
		if len(args) != 2 || args[1] != "verify" {
			fmt.Fprint(stderr, usage)
			return 2
		}
		err = cmdSignaturesVerify(ctx, stdout)
	case "events":
		switch {
		case len(args) == 2 && args[1] == "check":
			err = cmdEventsCheck(ctx, stdout)
		case len(args) == 2 && args[1] == "status":
			err = cmdEventsStatus(ctx, stdout)
		case len(args) == 3 && args[1] == "switch" && (args[2] == string(events.TransportPostgres) || args[2] == string(events.TransportNATS)):
			err = cmdEventsSwitch(ctx, events.Transport(args[2]), stdout)
		default:
			fmt.Fprint(stderr, usage)
			return 2
		}
	case "setup-code":
		err = cmdSetupCode(ctx, stdout)
	case "worker":
		err = cmdWorker(ctx, args[1:], stdout, stderr)
	case "task":
		err = cmdTask(ctx, args[1:], stdout, stderr)
	case "key":
		err = cmdKey(ctx, args[1:], stdout, stderr)
	case "session":
		if len(args) < 2 || args[1] != "end" {
			fmt.Fprint(stderr, usage)
			return 2
		}
		err = cmdEndSessions(ctx, args[2:], stdout)
	case "config":
		if len(args) < 2 || args[1] != "check" {
			fmt.Fprint(stderr, usage)
			return 2
		}
		err = cmdConfigCheck(ctx, args[2:], stdout)
	case "check":
		if len(args) < 2 || args[1] != "publishing" {
			fmt.Fprint(stderr, usage)
			return 2
		}
		err = cmdCheckPublishing(ctx, args[2:], stdout)
	case "healthcheck":
		err = cmdHealthcheck(ctx)
	case "doctor":
		err = cmdDoctor(ctx, stdout)
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
		return 0
	default:
		fmt.Fprintf(stderr, "unknown command %q\n\n%s", args[0], usage)
		return 2
	}
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	return 0
}

func cmdHealthcheck(ctx context.Context) error {
	addr := os.Getenv("KENWERK_HTTP_ADDR")
	if addr == "" {
		addr = ":8080"
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	if host == "" {
		host = "127.0.0.1"
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+net.JoinHostPort(host, port)+"/readyz", nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		// The body says why, such as a node waiting before an upgrade; docker inspect shows it.
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("not ready: status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

func cmdServe(ctx context.Context) error {
	cfg, err := config.FromEnvironment()
	if err != nil {
		return err
	}
	stopTracing, err := startTracing(ctx, cfg)
	if err != nil {
		return err
	}
	defer stopTracing()
	level := new(slog.LevelVar)
	level.Set(cfg.LogLevel)
	log := app.NewLogger(level)
	// Settings used only later are tried now, in the background, so a wrong one shows
	// before the mail, login or publish that needs it (OPS-101). A warning never stops a start.
	// The Configuration page shows the last try (spec 075, CSL-608).
	probes := &config.ProbeRecord{}
	go func() {
		warnings := config.Probe(ctx, cfg)
		probes.Keep(time.Now(), warnings)
		for _, w := range warnings {
			log.Warn("a setting does not work yet", "setting", "KENWERK_"+w.Setting, "reason", w.Message)
		}
	}()
	// SIGHUP asks a waiting node to check again at once; backup.sh sends it after a backup.
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	defer signal.Stop(hup)
	for {
		// A restore from the console keeps every node off the database until it is done
		// (spec 059), also a node that starts while it runs.
		if err := app.WaitWhileRestoring(ctx, cfg.DatabaseURL, cfg.HTTPAddr, log); err != nil {
			return stoppedCleanly(err)
		}
		stopBeat := sayStarting(ctx, cfg.DatabaseURL)
		a, err := app.New(ctx, cfg, log)
		stopBeat()
		var refused *app.UpgradeRefused
		if errors.As(err, &refused) {
			if err := waitBeforeUpgrade(ctx, cfg.HTTPAddr, refused, hup, log); err != nil {
				return stoppedCleanly(err)
			}
			continue
		}
		if err != nil {
			return err
		}
		a.ControlLogLevel(level)
		a.UseProbes(probes)
		err = a.Run(ctx)
		a.Close()
		if errors.Is(err, app.ErrRestoring) {
			continue
		}
		return err
	}
}

// sayStarting tells the restore worker every few seconds that a node is starting, so it
// never restores under a node that migrates or opens its modules (spec 059). It returns
// the function that stops it.
func sayStarting(ctx context.Context, databaseURL string) func() {
	beatCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		pool, err := db.Open(beatCtx, databaseURL)
		if err != nil {
			return
		}
		defer pool.Close()
		node := uuid.New()
		tick := time.NewTicker(5 * time.Second)
		defer tick.Stop()
		for {
			_ = restore.Seen(beatCtx, pool, node, restore.ModeStarting)
			select {
			case <-beatCtx.Done():
				// The node's own row takes over once it serves; this one ends now.
				leave, stop := context.WithTimeout(context.WithoutCancel(beatCtx), 2*time.Second)
				// A row left behind ends on its own after restore.NodeGoneAfter, so a failure
				// here only makes a restore wait that long.
				_ = restore.Leave(leave, pool, node)
				stop()
				return
			case <-tick.C:
			}
		}
	}()
	return func() { cancel(); <-done }
}

// waitBeforeUpgrade serves the waiting page until it is time to look again (a minute, or a
// few seconds while only migrations elsewhere are awaited) or SIGHUP arrives.
func waitBeforeUpgrade(ctx context.Context, addr string, refused *app.UpgradeRefused, hup <-chan os.Signal, log *slog.Logger) error {
	retry := make(chan struct{})
	timer := time.NewTimer(refused.RetryAfter())
	defer timer.Stop()
	waitCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-timer.C:
		case <-hup:
		case <-waitCtx.Done():
			return
		}
		close(retry)
	}()
	return app.WaitWhileRefused(ctx, addr, refused, retry, log)
}

// stoppedCleanly turns the end of a waiting node by a stop signal into a clean exit.
func stoppedCleanly(err error) error {
	if errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}

func cmdMigrate(ctx context.Context, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("migrate", flag.ContinueOnError)
	contract := fs.Bool("contract", false, "also apply contract migrations (only after every node runs this version)")
	withoutBackup := fs.Bool("without-backup", false, "upgrade this once without a recent backup; the audit log records it")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := config.FromEnvironment()
	if err != nil {
		return err
	}
	migs, err := db.Migrations()
	if err != nil {
		return err
	}
	log := app.NewLogger(cfg.LogLevel)
	override := app.BackupRequired
	if *withoutBackup {
		override = app.WithoutBackupOnce
	}
	// The backup check runs under the migration lock, so a database another node is making
	// is never taken for one that needs a backup.
	check := func(ctx context.Context, conn db.Conn) error {
		return app.CheckBackupBeforeMigrating(ctx, conn, migs, cfg.UpgradeBackupMaxAge, override, log)
	}
	rep, err := migrateDatabase(ctx, cfg, migs, db.Options{IncludeContract: *contract, Log: log, Check: check})
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "applied %d migration(s); %d contract migration(s) pending\n", len(rep.Applied), len(rep.PendingContract))
	return nil
}

// migrateDatabase applies migrations, as the owner of the tables when one is
// configured, and gives the application role its rights. Safe to run next to a
// starting server: an advisory lock makes them take turns.
func migrateDatabase(ctx context.Context, cfg config.Config, migs []db.Migration, opts db.Options) (db.Report, error) {
	url, err := ownerURL(cfg)
	if err != nil {
		return db.Report{}, err
	}
	pool, err := db.Open(ctx, url)
	if err != nil {
		return db.Report{}, err
	}
	defer pool.Close()
	rep, err := db.Migrate(ctx, pool, migs, opts)
	if err != nil {
		return rep, err
	}
	// A database restored into a fresh one lost what 0050 set, though it is recorded.
	if err := db.ApplySessionSettings(ctx, pool); err != nil {
		return rep, err
	}
	if cfg.MigrateDatabaseURL == "" {
		return rep, nil
	}
	role, err := db.RoleOf(cfg.DatabaseURL)
	if err != nil {
		return rep, err
	}
	return rep, db.GrantApp(ctx, pool, role)
}

func cmdCreateAdmin(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	fs := flag.NewFlagSet("user create-admin", flag.ContinueOnError)
	email := fs.String("email", "", "email address (required)")
	name := fs.String("name", "", "display name (required)")
	organisation := fs.String("organisation", "", "name of the company or person this instance is for (optional)")
	noWelcome := fs.Bool("no-welcome-space", false, "start empty: do not make the Welcome space by itself")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *email == "" || *name == "" {
		return errors.New("--email and --name are required")
	}
	fmt.Fprintf(stdout, "Password (at least %d characters), then Enter: ", identity.MinPasswordLength)
	line, err := bufio.NewReader(io.LimitReader(stdin, identity.MaxPasswordBytes+2)).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	fmt.Fprintln(stdout)
	password := strings.TrimRight(line, "\r\n")

	cfg, err := config.FromEnvironment()
	if err != nil {
		return err
	}
	migs, err := db.Migrations()
	if err != nil {
		return err
	}
	// The server may still be starting, so this does not rely on it having migrated. Where
	// another process migrates (spec 070), it waits for that instead of trying as the
	// application role.
	if !cfg.LeavesMigrations() {
		if _, err := migrateDatabase(ctx, cfg, migs, db.Options{}); err != nil {
			return err
		}
	}
	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := requireMigrated(ctx, pool, migs); err != nil {
		return err
	}
	instID, err := instance.Ensure(ctx, pool, cfg.InstanceName)
	if err != nil {
		return err
	}
	if *noWelcome {
		// Before the administrator, so the worker never decides between the two (spec 104).
		if err := example.ChooseBeforeSetup(ctx, settings.NewService(pool, nil), identity.SystemCaller("cli"), false); err != nil {
			return err
		}
		fmt.Fprintln(stdout, "the Welcome space is not made by itself (KENWERK_EXAMPLE_SPACE, when set, decides instead)")
	}
	svc := identity.NewService(pool, instID, identity.Options{SessionIdleTimeout: cfg.SessionIdleTimeout, SessionMaxAge: cfg.SessionMaxAge})
	u, err := svc.CreateLocalUser(ctx, identity.NewUser{
		Email: *email, DisplayName: *name, Type: identity.TypeMember, Password: password,
		GlobalPermissions: identity.AllGlobalPermissions,
		// The names of the instance and of the organisation, which a password may not hold (SEC-106).
		ContextWords: []string{cfg.InstanceName, *organisation},
	}, identity.SystemActor("cli"), identity.RequestMeta{})
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "administrator %s created (id %s)\n", u.Email, u.ID)
	if *organisation == "" {
		return nil
	}
	if err := settings.NewService(pool, nil).SetOrganisationName(ctx, identity.SystemCaller("cli"), *organisation); err != nil {
		return fmt.Errorf("the administrator exists, but the organisation name was refused: %w", err)
	}
	fmt.Fprintf(stdout, "organisation: %s\n", *organisation)
	return nil
}

// requireMigrated refuses a database whose migrations of this release have not run yet.
func requireMigrated(ctx context.Context, q db.Querier, migs []db.Migration) error {
	st, err := db.Status(ctx, q, migs)
	if errors.Is(err, db.ErrNotGranted) {
		return errors.New("this database role may not read the tables yet: wait until the backup service is done " +
			"migrating (docker compose logs backup), then try again")
	}
	if err != nil {
		return err
	}
	if st.PendingExpand > 0 {
		return fmt.Errorf("the database waits for %d migration(s) of this release: wait until the backup service ran them "+
			"(docker compose logs backup), then try again", st.PendingExpand)
	}
	return nil
}

// installationKeys loads the keys of this installation, without starting anything else:
// this runs beside a server, also in restore.sh.
func installationKeys(cfg config.Config) (*keys.Keyring, error) {
	return keys.LoadOrCreate(cfg.KeyFile(), false)
}

// installationSigner loads the SLH-DSA key of this installation, as installationKeys does.
func installationSigner(cfg config.Config) (*signature.Signer, error) {
	keyring, err := installationKeys(cfg)
	if err != nil {
		return nil, err
	}
	return keyring.InstallationSigner()
}

// cmdAuditPrune removes rows past the retention set in the console. It needs the owner
// of the tables: the application role has no right to do this (spec 013, D11).
func cmdAuditPrune(ctx context.Context, stdout io.Writer) error {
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
	days, err := settings.AuditDays(ctx, pool)
	if err != nil {
		return err
	}
	if days == 0 {
		return errors.New("audit retention is not set in the console, so nothing may be removed")
	}
	key, err := installationSigner(cfg)
	if err != nil {
		return err
	}
	cut := time.Now().AddDate(0, 0, -days)
	// The records of document control are kept: signatures and the audit entries of controlled
	// pages and workflows stay, and so does every entry after the first of them, so the chain
	// still holds them (spec 064, DOC-770, DOC-1002).
	kept, err := pages.OldestControlRecord(ctx, pool)
	if err != nil {
		return err
	}
	if kept != nil && kept.Before(cut) {
		cut = *kept
		fmt.Fprintf(stdout, "keeping the audit log from %s on, where the records of document control begin\n", cut.UTC().Format(time.RFC3339))
	}
	res, err := audit.Prune(ctx, pool, cut, key)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "removed %d audit rows, up to %d\n", res.Removed, res.AnchorSeq)
	return nil
}

// cmdSignaturesVerify runs the full verification of every electronic signature, such as
// after a restore (spec 064, DOC-741, DOC-772). It fails when one does not match.
func cmdSignaturesVerify(ctx context.Context, stdout io.Writer) error {
	cfg, err := config.FromEnvironment()
	if err != nil {
		return err
	}
	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	res, err := pages.VerifyAllSignatures(ctx, pool)
	if err != nil {
		return err
	}
	for _, m := range res.Mismatches {
		fmt.Fprintf(stdout, "does not match: signature %s of version %d of page %s: %s\n", m.ID, m.Version, m.PageID, m.Reason)
	}
	fmt.Fprintf(stdout, "%d signatures checked, %d do not match\n", res.Checked, len(res.Mismatches))
	if len(res.Mismatches) > 0 {
		return errors.New("signatures do not match")
	}
	return nil
}

// cmdEventsCheck runs the ledger rules of the event log (spec 068, 2.10).
func cmdEventsCheck(ctx context.Context, stdout io.Writer) error {
	cfg, err := config.FromEnvironment()
	if err != nil {
		return err
	}
	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	breach, err := events.Check(ctx, pool)
	if err != nil {
		return err
	}
	if breach != nil {
		return fmt.Errorf("the event log breaks %s", breach)
	}
	fmt.Fprintln(stdout, "the event log holds: no gap, no cursor past a lost event, nothing waiting long")
	return nil
}

// cmdEventsSwitch sends the events through PostgreSQL or back through NATS (spec 068, 2.11).
func cmdEventsSwitch(ctx context.Context, to events.Transport, stdout io.Writer) error {
	cfg, err := config.FromEnvironment()
	if err != nil {
		return err
	}
	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	changed, err := app.SwitchEvents(ctx, pool, to)
	if err != nil {
		return err
	}
	switch {
	case changed:
		fmt.Fprintf(stdout, "switched to %s: the next relay batch takes that way, and the workers start or keep the consumers within seconds\n", to)
	case to == events.TransportPostgres:
		fmt.Fprintln(stdout, "already on postgres: the drain of NATS starts anew")
	default:
		fmt.Fprintln(stdout, "already on nats")
	}
	return nil
}

// cmdEventsStatus shows where the switch stands and whether the release without NATS may be
// installed.
func cmdEventsStatus(ctx context.Context, stdout io.Writer) error {
	cfg, err := config.FromEnvironment()
	if err != nil {
		return err
	}
	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	s, err := events.ReadState(ctx, pool)
	if err != nil {
		return err
	}
	problem, err := events.NATSRemovalProblem(ctx, pool)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "transport: %s, since %s\n", s.Transport, s.ChangedAt.UTC().Format(time.RFC3339))
	switch {
	case s.Transport == events.TransportNATS:
		fmt.Fprintln(stdout, "NATS: in use")
	case s.DrainedAt.IsZero():
		fmt.Fprintln(stdout, "NATS: not drained yet; a worker notes it within a minute of NATS being empty")
	default:
		fmt.Fprintf(stdout, "NATS: drained at %s\n", s.DrainedAt.UTC().Format(time.RFC3339))
	}
	for _, n := range s.OlderNodes {
		fmt.Fprintf(stdout, "node of an older release: %s (role %s, migration %d)\n", n.Version, n.Role, n.MaxMigration)
	}
	if problem != "" {
		fmt.Fprintf(stdout, "release without NATS: not yet: %s\n", problem)
		return nil
	}
	fmt.Fprintln(stdout, "release without NATS: may be installed")
	return nil
}

// cmdBackupNote tells the checks before the next upgrade that a backup exists. It does not
// check the backup: scripts/backup.sh runs it only after every part was written.
func cmdBackupNote(ctx context.Context, stdout io.Writer) error {
	cfg, err := config.FromEnvironment()
	if err != nil {
		return err
	}
	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := app.NoteBackup(ctx, pool); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "backup noted in the audit log")
	return nil
}

func cmdAuditVerify(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	fs := flag.NewFlagSet("audit verify", flag.ContinueOnError)
	witnessPath := fs.String("witness", "", "an application log holding audit checkpoints, or - for standard input")
	report := fs.Bool("report", false, "record the result of the comparison with the witness, for the console")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *report && *witnessPath == "" {
		return errors.New("--report records the comparison with a witness log: give it with --witness FILE")
	}
	var witness []audit.Checkpoint
	if *witnessPath != "" {
		var err error
		if witness, err = readWitness(*witnessPath, stdin); err != nil {
			return err
		}
	}
	cfg, err := config.FromEnvironment()
	if err != nil {
		return err
	}
	// A report is recorded as the owner of the tables (spec 077), so a process without it
	// says so before it compares anything.
	var reportURL string
	if *report {
		if reportURL, err = witnessReportURL(cfg); err != nil {
			return err
		}
	}
	keyring, err := installationKeys(cfg)
	if err != nil {
		return err
	}
	roots, err := app.InstallationRoots(keyring)
	if err != nil {
		return err
	}
	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	// Seal what waits first, so the check covers every event committed before it ran.
	if _, err := audit.SealWaiting(ctx, pool); err != nil {
		return err
	}
	res, err := audit.Check(ctx, pool, roots)
	if err != nil {
		return err
	}
	compared := audit.WitnessResult{OK: true}
	if res.OK && witness != nil {
		if compared, err = audit.CompareWitness(ctx, pool, roots, witness); err != nil {
			return err
		}
	}
	whole := res.OK && compared.OK
	details := map[string]any{"ok": whole, "checked": res.Checked, "checkpoints": res.Checkpoints}
	if witness != nil {
		details["witness_compared"] = compared.Compared
	}
	result := audit.ResultSuccess
	if !whole {
		result = audit.ResultFailure
	}
	if err := audit.RecordStandalone(ctx, pool, audit.Event{ActorType: audit.ActorSystem, ActorID: "cli",
		Action: "audit.verified", ObjectType: "audit_log", Result: result, Details: details}); err != nil {
		return err
	}
	if *report {
		if err := recordWitnessReport(ctx, reportURL, witnessReport(res, compared)); err != nil {
			return err
		}
		fmt.Fprintln(stdout, "witness result reported to the console")
	}
	if !res.OK {
		return fmt.Errorf("audit chain BROKEN at seq %d: %s (checked %d events)", res.FirstBadSeq, res.Reason, res.Checked)
	}
	if !compared.OK {
		return fmt.Errorf("audit chain does not match the witness log at seq %d: %s", compared.FirstBadSeq, compared.Reason)
	}
	fmt.Fprintf(stdout, "audit chain OK (%d events and %d signed checkpoints checked)\n", res.Checked, res.Checkpoints)
	if witness != nil {
		fmt.Fprintf(stdout, "witness log OK (%d checkpoints match the chain, %d from before the retention period)\n",
			compared.Compared, compared.Pruned)
	}
	return nil
}

// errNoReportOwner says that this process cannot record a witness report.
var errNoReportOwner = errors.New("--report records as the owner of the tables (KENWERK_MIGRATE_DATABASE_URL), " +
	"which this process lacks; in Compose the backup service holds it: " +
	"docker compose run --rm -T --entrypoint kenwerk backup audit verify --witness - --report")

// witnessReportURL is the address a witness report is recorded with: the owner of the tables.
func witnessReportURL(cfg config.Config) (string, error) {
	url, err := ownerURL(cfg)
	if errors.Is(err, errNoOwner) {
		return "", errNoReportOwner
	}
	return url, err
}

// recordWitnessReport records a report as the owner of the tables at url.
func recordWitnessReport(ctx context.Context, url string, w audit.WitnessCheck) error {
	owner, err := db.Open(ctx, url)
	if err != nil {
		return err
	}
	defer owner.Close()
	return audit.RecordWitnessCheck(ctx, owner, w)
}

// witnessReport is what the console is told of a check: a chain that is broken in itself
// fails the comparison too, at the position the chain breaks.
func witnessReport(chain audit.VerifyResult, compared audit.WitnessResult) audit.WitnessCheck {
	if !chain.OK {
		return audit.WitnessCheck{FirstBadSeq: chain.FirstBadSeq, Reason: "the chain itself does not hold: " + chain.Reason}
	}
	return audit.WitnessCheck{OK: compared.OK, Compared: compared.Compared, Pruned: compared.Pruned,
		FirstBadSeq: compared.FirstBadSeq, Reason: compared.Reason}
}

// readWitness reads the checkpoints from an application log. A log without any is an
// error: checkpoints are made every few minutes, so none means the wrong file, or a
// collector that kept nothing.
func readWitness(path string, stdin io.Reader) ([]audit.Checkpoint, error) {
	in := stdin
	if path != "-" {
		f, err := os.Open(path) // #nosec G304 -- the operator names the log to read.
		if err != nil {
			return nil, err
		}
		defer func() { _ = f.Close() }()
		in = f
	}
	witness, err := audit.ReadWitness(in)
	if err != nil {
		return nil, err
	}
	if len(witness) == 0 {
		return nil, errors.New("the witness log holds no audit checkpoints")
	}
	return witness, nil
}

// cmdCheckPublishing is the consistency check of draft and published spaces (spec 073,
// PUB-343, PUB-921): it recomputes every status from the versions, lists what drifted and twin
// versions no release wrote, and fixes the statuses with --fix.
func cmdCheckPublishing(ctx context.Context, args []string, stdout io.Writer) error {
	fix := slices.Contains(args, "--fix")
	cfg, err := config.FromEnvironment()
	if err != nil {
		return err
	}
	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	results, err := publishing.CheckAll(ctx, pool, fix)
	if err != nil {
		return err
	}
	found := 0
	for _, r := range results {
		fmt.Fprintf(stdout, "pair %s: %d pages, %d differences\n", r.PairID, r.Pages, len(r.Found))
		for _, item := range r.Found {
			fmt.Fprintf(stdout, "  %s version %d: %s\n", item.PageID, item.Version, item.What)
		}
		found += len(r.Found)
	}
	switch {
	case found == 0:
		fmt.Fprintln(stdout, "every pair is consistent")
	case fix:
		fmt.Fprintln(stdout, "the statuses were recomputed; a twin version no release wrote stays, for a person to look at")
	default:
		return fmt.Errorf("%d differences; run with --fix to recompute the statuses", found)
	}
	return nil
}
