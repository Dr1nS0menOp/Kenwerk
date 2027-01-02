// SPDX-License-Identifier: Apache-2.0

// Package app wires the modules together and runs the roles (api, worker, all).
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kenwerk/kenwerk/internal/ai"
	"github.com/kenwerk/kenwerk/internal/alerts"
	"github.com/kenwerk/kenwerk/internal/analytics"
	"github.com/kenwerk/kenwerk/internal/assistants"
	"github.com/kenwerk/kenwerk/internal/attachments"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/automation"
	"github.com/kenwerk/kenwerk/internal/backups"
	"github.com/kenwerk/kenwerk/internal/blocks"
	"github.com/kenwerk/kenwerk/internal/collab"
	"github.com/kenwerk/kenwerk/internal/comments"
	"github.com/kenwerk/kenwerk/internal/config"
	"github.com/kenwerk/kenwerk/internal/connections"
	"github.com/kenwerk/kenwerk/internal/console"
	"github.com/kenwerk/kenwerk/internal/contact"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/events"
	"github.com/kenwerk/kenwerk/internal/example"
	"github.com/kenwerk/kenwerk/internal/exchange"
	"github.com/kenwerk/kenwerk/internal/failures"
	"github.com/kenwerk/kenwerk/internal/features"
	"github.com/kenwerk/kenwerk/internal/feed"
	"github.com/kenwerk/kenwerk/internal/hardening"
	"github.com/kenwerk/kenwerk/internal/headerfooter"
	"github.com/kenwerk/kenwerk/internal/httpapi"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/instance"
	"github.com/kenwerk/kenwerk/internal/jobs"
	"github.com/kenwerk/kenwerk/internal/keys"
	"github.com/kenwerk/kenwerk/internal/linkpreview"
	"github.com/kenwerk/kenwerk/internal/mail"
	"github.com/kenwerk/kenwerk/internal/nextcloud"
	"github.com/kenwerk/kenwerk/internal/notify"
	"github.com/kenwerk/kenwerk/internal/officedocs"
	"github.com/kenwerk/kenwerk/internal/outbox"
	"github.com/kenwerk/kenwerk/internal/outward"
	"github.com/kenwerk/kenwerk/internal/pacing"
	"github.com/kenwerk/kenwerk/internal/pages"
	"github.com/kenwerk/kenwerk/internal/pending"
	"github.com/kenwerk/kenwerk/internal/people"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/presence"
	"github.com/kenwerk/kenwerk/internal/proposals"
	"github.com/kenwerk/kenwerk/internal/publishing"
	"github.com/kenwerk/kenwerk/internal/queue"
	"github.com/kenwerk/kenwerk/internal/savedblocks"
	"github.com/kenwerk/kenwerk/internal/scim"
	"github.com/kenwerk/kenwerk/internal/search"
	"github.com/kenwerk/kenwerk/internal/settings"
	"github.com/kenwerk/kenwerk/internal/setup"
	"github.com/kenwerk/kenwerk/internal/sharing"
	"github.com/kenwerk/kenwerk/internal/sites"
	"github.com/kenwerk/kenwerk/internal/spaces"
	"github.com/kenwerk/kenwerk/internal/sso"
	"github.com/kenwerk/kenwerk/internal/storage"
	"github.com/kenwerk/kenwerk/internal/tasks"
	"github.com/kenwerk/kenwerk/internal/templates"
	"github.com/kenwerk/kenwerk/internal/tlsnote"
	"github.com/kenwerk/kenwerk/internal/tracing"
	"github.com/kenwerk/kenwerk/internal/trash"
	"github.com/kenwerk/kenwerk/internal/version"
	"github.com/kenwerk/kenwerk/internal/virusscan"
	"github.com/kenwerk/kenwerk/internal/watches"
	"github.com/kenwerk/kenwerk/internal/webhooks"
	"github.com/kenwerk/kenwerk/internal/worktask"
)

// NewLogger returns the JSON logger used everywhere. While tracing is on, a line written with
// a context carries the ids of its trace and span (spec 060 D9). A server passes a
// slog.LevelVar, so a log level for a while can change it (spec 075, CSL-571).
func NewLogger(level slog.Leveler) *slog.Logger {
	return slog.New(tracing.LogHandler(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: level})))
}

// App is one running Kenwerk process.
type App struct {
	cfg config.Config
	log *slog.Logger
	// witness writes the copies of audit checkpoints, whatever the log level (ADR-039).
	witness *slog.Logger
	// pools are the pools of each class of work; the modules take every connection from the pool
	// of the class of its context (spec 122, M7).
	pools *db.Pools
	// pool is the pool of requests, which admission divides and readiness reports on.
	pool *pgxpool.Pool
	// pacer makes imports give way to people's requests; nil on a node without the API.
	pacer *pacing.Pacer
	// eventLags times how long after its sequencing and its writing each consumer handled an event.
	eventLags *events.Lags
	// probe is a small pool of its own for readiness, apart from the work of the pool.
	probe *pgxpool.Pool
	// renewals is a small pool of its own for the leases of tasks, the heartbeats of jobs, and
	// the node saying it lives and looking for a restore.
	renewals *pgxpool.Pool
	// fileCopies is a small pool of its own where copies remember the files they store.
	fileCopies *pgxpool.Pool
	queue      *queue.Queue
	identity   *identity.Service
	people     *people.Service
	console    *console.Service
	perms      *permissions.Service
	settings   *settings.Service
	features   *features.Service
	analytics  *analytics.Service
	presence   *presence.Service
	outward    *outward.Service
	assistants *assistants.Service
	pending    *pending.Service
	automation *automation.Service
	webhooks   *webhooks.Service
	collab     *collab.Service
	templates  *templates.Service
	store      storage.Store
	encrypted  *storage.Encrypted
	// tlsNotes keeps what outgoing TLS negotiated, for the Cryptography page (spec 112).
	tlsNotes *tlsnote.Book
	guard    *storage.Guarded
	attach   *attachments.Service
	// scanner is the configured virus scanner, or nil for none (spec 111).
	scanner    *virusscan.Client
	pages      *pages.Service
	spaces     *spaces.Service
	trash      *trash.Service
	jobs       *jobs.Service
	publishing *publishing.Service
	exchange   *exchange.Service
	sites      *sites.Service
	example    *example.Service
	search     *search.Service
	scim       *scim.Service
	sso        *sso.Switch
	// connections are the outside services in force (spec 101).
	connections *connections.Service
	// linkPreviews fetches and keeps what cards show of outside pages (spec 127, EDT-067).
	linkPreviews *linkpreview.Service
	// nextcloud is the connection to an existing Nextcloud and the accounts linked to it (spec 127).
	nextcloud *nextcloud.Service
	// markdownPlaces is shared by pastes and the answers of the AI (spec 127, D92).
	markdownPlaces chan struct{}
	// ai is the AI model an administrator connected (spec 127, wave CR4).
	ai        *ai.Service
	comments  *comments.Service
	proposals *proposals.Service
	watches   *watches.Service
	tasks     *tasks.Service
	failures  *failures.Service
	setup     *setup.Service
	notify    *notify.Service
	backups   *backups.Service
	worktasks *worktask.Service
	mail      *mail.Service
	sharing   *sharing.Service
	office    *officedocs.Service
	// engineListener is the listener of the office engine once Serve started it.
	engineListener atomic.Pointer[engineListener]
	officeEditor   officeEditorUse
	feed           *feed.Service
	keyring        *keys.Keyring
	nodeID         uuid.UUID
	api            *httpapi.Server
	instanceID     uuid.UUID
	migrations     []db.Migration
	draining       atomic.Bool
	// healthCache keeps the facts of the health checks for 30 seconds (spec 051).
	healthCache healthCache
	// security keeps the security overview as long as the health facts it rests on (spec 088).
	security hardening.Cache
	// runtime is the log level for a while and the disk thresholds, reread every few seconds.
	runtime runtimeState
	// headerFooter is the installation's header and footer (spec 089).
	headerFooter *headerfooter.Service
	// contact is the way to reach the administrators (spec 107).
	contact *contact.Service
	// alerts tells the administrators what needs a person (spec 113).
	alerts *alerts.Service
	// startedWith is the configuration as this process read it at its start, so the console
	// can mark what changes at the next restart (spec 075, CSL-601).
	startedWith []config.Setting
	// nodeSettingsSent says the registry holds startedWith for this node (spec 118, D33).
	nodeSettingsSent atomic.Bool
}

// New connects to the database and queue and builds the modules.
func New(ctx context.Context, cfg config.Config, log *slog.Logger) (*App, error) {
	a := &App{cfg: cfg, log: log, witness: slog.New(alwaysEnabled{log.Handler()}),
		security: hardening.Cache{FreshFor: healthFreshFor}}
	a.officeEditor.changed = make(chan struct{}, 1)
	a.runtime.running.Store(int64(cfg.LogLevel))
	// The list is what this process read now; its problems already stopped a start, or
	// show on the Configuration page, which reads them again.
	_, a.startedWith, _ = config.Inspect(os.LookupEnv)
	var err error
	if a.migrations, err = db.Migrations(); err != nil {
		return nil, err
	}
	sizes := cfg.BackgroundPools.OrDefaults()
	if a.pools, err = db.OpenPools(ctx, cfg.DatabaseURL, db.PoolSizes{Order: sizes.Order, Events: sizes.Events, Work: sizes.Work}); err != nil {
		return nil, err
	}
	a.pool = a.pools.Of(db.Requests)
	if a.probe, err = db.OpenSide(ctx, cfg.DatabaseURL, db.ReadinessPool); err != nil {
		a.pools.Close()
		return nil, err
	}
	if a.renewals, err = db.OpenSide(ctx, cfg.DatabaseURL, db.RenewalPool); err != nil {
		a.Close()
		return nil, err
	}
	if a.fileCopies, err = db.OpenSide(ctx, cfg.DatabaseURL, db.FileCopyPool); err != nil {
		a.Close()
		return nil, err
	}
	// The queue opens before migrating, so the checks before an upgrade can see it.
	if a.queue, err = queue.Open(ctx, cfg.NATSURL, cfg.DataDir, cfg.NATSReplicas, log); err != nil {
		a.Close()
		return nil, err
	}
	if err := a.prepareSchema(ctx); err != nil {
		a.Close()
		return nil, err
	}
	if a.instanceID, err = instance.Ensure(ctx, a.pools, cfg.InstanceName); err != nil {
		a.Close()
		return nil, fmt.Errorf("app: instance: %w", err)
	}
	if a.keyring, err = keys.LoadOrCreate(cfg.KeyFile(), cfg.MasterKeyFile == ""); err != nil {
		a.Close()
		return nil, err
	}
	wa, err := identity.NewWebAuthn(cfg.InstanceName, cfg.PublicURL.Hostname(), cfg.PublicOrigin())
	if err != nil {
		a.Close()
		return nil, fmt.Errorf("app: passkeys: %w", err)
	}
	blocklist, err := identity.LoadBlocklist(cfg.PasswordBlocklistFile)
	if err != nil {
		a.Close()
		return nil, err
	}
	a.identity = identity.NewService(a.pools, a.instanceID, identity.Options{
		SessionIdleTimeout: cfg.SessionIdleTimeout,
		SessionMaxAge:      cfg.SessionMaxAge,
		Keyring:            a.keyring,
		WebAuthn:           wa,
		Issuer:             cfg.InstanceName,
		PasswordBlocklist:  blocklist,
	})
	disk, err := storage.NewDisk(filepath.Join(cfg.DataDir, "objects"))
	if err != nil {
		a.Close()
		return nil, err
	}
	a.encrypted = storage.NewEncrypted(disk, a.keyring, encryptionState(a.pools))
	// New files are refused when the disk is nearly full, so the room left goes to text.
	a.guard = storage.NewGuarded(a.encrypted)
	a.guard.FollowRefuseLevel(func() int { return a.thresholds().DiskRefusePercent })
	a.store = a.guard
	a.perms = permissions.NewService(a.pools)
	a.settings = settings.NewService(a.pools, a.store)
	a.settings.UseInstanceName(cfg.InstanceName, instanceNameLock(a.startedWith))
	a.identity.SetIssuerName(a.settings.InstanceName)
	a.identity.SetPolicy(a.accessPolicy())
	a.useProviderRule()
	a.people = people.NewService(a.pools, a.perms, a.store, a.identity)
	a.console = console.NewService(a.pools, a.store, func() int { return a.thresholds().DiskWarnPercent })
	a.features = features.NewService(a.pools, a.settings)
	a.features.HoldWhileOlderReleaseRuns(a.olderReleaseRuns)
	a.headerFooter = headerfooter.NewService(a.pools, a.identity)
	a.features.WhenExperimentalChanges(a.headerFooter.Forget)
	a.jobs = jobs.NewService(a.pools, log)
	a.eventLags = events.NewLags()
	a.jobs.RenewOver(a.renewals)
	a.jobs.HoldWhile(a.inMaintenance)
	a.attach = attachments.NewService(a.pools, a.perms, a.store, a.settings, a.instanceID)
	a.attach.MarkCopiesOver(a.fileCopies)
	if a.scanner, err = virusScannerOf(cfg); err != nil {
		a.Close()
		return nil, err
	}
	a.attach.UseScanner(attachments.Scanning{Client: a.scanner, Timeout: cfg.VirusScannerTimeout, Log: log, TempDir: cfg.DataDir,
		Limits: virusscan.Limits{MaxFile: int64(cfg.VirusScannerMaxFileMiB) << 20, MaxScan: int64(cfg.VirusScannerMaxScanMiB) << 20}})
	a.pages = pages.NewService(a.pools, a.perms, a.attach, a.settings, a.features, a.jobs, a.instanceID)
	// The address in force, which an administrator can set or turn off while the node runs.
	a.pages.SetDrawingService(func() bool { return a.connections.InForce().DrawingOrigin != "" })
	a.attach.SetContentChanges(a.pages)
	a.attach.HoldSpacesWith(spaces.HoldKey)
	a.pages.SetConfirmations(a.identity)
	a.spaces = spaces.NewService(a.pools, a.perms, a.pages, a.settings, a.features, a.store, a.instanceID)
	a.templates = templates.NewService(templates.Deps{Pool: a.pools, Perms: a.perms, Pages: a.pages, Spaces: a.spaces,
		Identity: a.identity, Files: a.attach, Features: a.features, Jobs: a.jobs})
	a.trash = trash.NewService(a.pools, a.perms, a.identity, log)
	a.trash.Register(trash.TypePage, a.pages)
	a.trash.Register(trash.TypeAttachment, a.attach)
	a.trash.Register(trash.TypeSpace, a.spaces)
	a.proposals = proposals.NewService(a.pools, a.perms, a.features)
	a.comments = comments.NewService(a.pools, a.perms, a.settings, a.features, a.pages, a.proposals, a.instanceID)
	a.trash.Register(trash.TypeComment, a.comments)
	a.watches = watches.NewService(a.pools, a.perms)
	a.tasks = tasks.NewService(a.pools)
	a.failures = failures.NewService(a.pools, log)
	a.setup = setup.New(a.pools)
	a.feed = feed.NewService(a.pools)
	a.notify = notify.NewService(a.pools, a.perms, a.settings, a.watches, notify.Options{
		PublicOrigin: cfg.PublicOrigin(), Keyring: a.keyring})
	a.tlsNotes = tlsnote.NewBook(log)
	a.mail = mail.NewService(a.pools, mailSender(cfg, a.tlsNotes), log)
	a.mail.SetRenderer(a.renderMail)
	a.mail.HoldWhile(a.inMaintenance)
	a.mail.UseStoredServer(mail.StoredOptions{Sealer: a.keyring, ListID: listID(cfg),
		Outward: a.outwardOptions(), Environment: cfg.SMTP, Lock: smtpLock(cfg, a.startedWith), TLSNotes: a.tlsNotes})
	// A stored server that cannot be read, such as a password sealed with a key this node lacks,
	// leaves mail off rather than the node down; the reread of runRuntime tries again and logs it.
	if err := a.mail.Reload(ctx); err != nil {
		log.Warn("reading the mail server of the administration failed; mail waits", "error", err)
	}
	// The mail server can be set while the process runs (spec 098), so account mail asks the
	// queue each time whether one is in force.
	mailer := accountMailer{keyring: a.keyring, ready: a.mail.Configured}
	a.identity.SetMailer(mailer, cfg.PublicOrigin())
	a.backups = backups.NewService(a.pools, a.settings, mailer, cfg.PublicOrigin()+"/admin/backups")
	a.worktasks = worktask.NewService(a.pools, worktask.ReleaseKinds(), a.identity, mailer, cfg.PublicOrigin()+"/admin/worker")
	// A message for the administrators goes only while account mail can (spec 107, D6).
	a.contact = contact.NewService(a.pools, a.identity, contactMailer{keyring: a.keyring, ready: a.identity.MailReady})
	a.alerts = alerts.NewService(a.pools, a.identity, alertMailer{keyring: a.keyring, ready: a.identity.MailReady}, cfg.PublicOrigin()+"/admin")
	a.office = officedocs.NewService(officedocs.Deps{Pool: a.pools, Perms: a.perms, Identity: a.identity, Files: a.attach, Pages: a.pages,
		Settings: a.settings, Log: log})
	a.pages.SetOfficeSessions(a.office)
	a.sharing = sharing.NewService(a.pools, a.perms, a.identity, a.settings, a.notify, a.spaces)
	a.search = search.NewService(a.pools)
	a.analytics = analytics.NewService(a.pools, a.perms, a.features)
	a.presence = presence.NewService(a.pools, a.perms, a.identity, a.settings)
	a.outward = outward.NewService(a.pools, a.outwardOptions())
	a.automation = automation.NewService(automation.Deps{Pool: a.pools, Settings: a.settings, Perms: a.perms, Identity: a.identity, Pages: a.pages, Spaces: a.spaces,
		Tasks: a.tasks, Comments: a.comments, Attachments: a.attach, Watches: a.watches, Templates: a.templates, Notify: a.notify, Jobs: a.jobs, Features: a.features,
		Outward: outward.NewService(a.pools, a.ruleCallOptions()), Search: a.search, Keyring: a.keyring, Origin: cfg.PublicOrigin(), Log: a.log})
	a.spaces.BeforePurge(a.automation.ForgetRulesOfSpace)
	a.pages.SetReviewCap(a.automation.RunsPerHour)
	a.webhooks = webhooks.NewService(a.pools, a.perms, a.identity, outward.NewService(a.pools, a.ruleCallOptions()), a.keyring, a.notify)
	a.collab = collab.NewService(a.pools, a.perms, a.identity, collab.Options{URL: cfg.CollabURL, Token: cfg.CollabToken, Keyring: a.keyring,
		LiveStored: a.pages.NoteLiveStore, Unpublished: pages.HoldsUnpublished, CredentialLive: a.credentialLive,
		InstanceID: a.instanceID, Parts: a.features})
	a.pages.SetSharedDrafts(a.collab)
	a.linkPreviews = linkpreview.NewService(a.pools, outward.NewService(a.pools, a.ruleCallOptions()), a.log)
	a.pages.SetAddressNames(a.linkPreviews)
	a.exchange = exchange.NewService(a.pools, a.perms, a.pages, a.attach, a.store, a.jobs, a.settings,
		exchange.Options{TempDir: cfg.DataDir, PDFURL: cfg.PDFURL, PDFPassword: cfg.PDFPassword, CollaboraURL: cfg.CollaboraURL,
			OfficeURL: cfg.OfficeURL, OfficePassword: cfg.OfficePassword, Log: log, Keyring: a.keyring, InstanceID: a.instanceID,
			// The read of a site calls out like a rule does: never the machine itself (spec 125, SEC-357).
			Outward: outward.NewService(a.pools, a.ruleCallOptions()), PlainSites: cfg.OutwardAllowLoopbackInTests,
			IsAdministrator: func(ctx context.Context, userID uuid.UUID) (bool, error) {
				return a.identity.HasGlobalPermission(ctx, userID, identity.PermAdministrator)
			}})
	a.sites = sites.NewService(a.pools, a.perms, a.pages, a.attach, a.exchange, a.jobs,
		sites.Options{PublishDir: cfg.PublishDir, Origin: cfg.PublicOrigin(), Log: log})
	// Runs of more than one page are work of the worker, so every role knows them (spec 073).
	a.publishing = publishing.NewService(a.pools, a.perms, publishing.Deps{Pages: a.pages, Spaces: a.spaces, Attachments: a.attach,
		Jobs: a.jobs, Features: a.features})
	// The health page shows a new check at once, not after the 30 seconds it keeps its facts.
	a.publishing.SetAfterCheck(func() {
		a.healthCache.mu.Lock()
		a.healthCache.readAt = time.Time{}
		a.healthCache.mu.Unlock()
	})
	a.exchange.SetTwinControl(a.publishing.TwinExportControl)
	a.exchange.SetLeftOutMarks(exchange.LeftOutMarks{
		Read: func(ctx context.Context, list []uuid.UUID) ([]exchange.LeftOutMark, error) {
			marks, err := publishing.LeftOutAmong(ctx, a.pools, list)
			out := make([]exchange.LeftOutMark, len(marks))
			for i, m := range marks {
				out[i] = exchange.LeftOutMark{PageID: m.PageID, WithChildren: m.WithChildren, Reason: m.Reason}
			}
			return out, err
		},
		Write: func(ctx context.Context, tx pgx.Tx, marks []exchange.LeftOutMark, by uuid.UUID) error {
			in := make([]publishing.LeftOutMark, len(marks))
			for i, m := range marks {
				in[i] = publishing.LeftOutMark{PageID: m.PageID, WithChildren: m.WithChildren, Reason: m.Reason}
			}
			return publishing.RestoreLeftOut(ctx, tx, in, by)
		},
	})
	a.notify.SetEndedPairs(func(ctx context.Context, space uuid.UUID) (*notify.EndedPair, error) {
		ended, err := a.publishing.EndedByTrash(ctx, space)
		if err != nil || ended == nil {
			return nil, err
		}
		return &notify.EndedPair{SpaceID: ended.SpaceID, Home: ended.Home, Admins: ended.Admins, Side: ended.Side}, nil
	})
	a.notify.SetReleasedPages(func(ctx context.Context, run uuid.UUID) (notify.ReleasedRun, error) {
		r, err := a.publishing.RunPages(ctx, run)
		return notify.ReleasedRun{Released: r.Released, TakenOff: r.TakenOff, PublishedHome: r.PublishedHome, DraftHome: r.DraftHome}, err
	})
	a.example = example.NewService(example.Deps{Pool: a.pools, Identity: a.identity, Settings: a.settings, Spaces: a.spaces,
		Pages: a.pages, Attachments: a.attach, Permissions: a.perms, Comments: a.comments, Templates: a.templates,
		Watches: a.watches, Configured: cfg.ExampleSpace, Lock: exampleSpaceLock(a.startedWith)})
	a.scim = scim.NewService(a.pools, a.identity, cfg.PublicOrigin(), log)
	a.sso = sso.NewSwitch(a.pools, a.identity)
	a.useConnections(ctx)
	a.useNextcloud()
	a.markdownPlaces = make(chan struct{}, httpapi.MarkdownSlots)
	a.useAI()
	if a.assistants, err = a.newAssistants(cfg, log); err != nil {
		a.Close()
		return nil, err
	}
	if a.assistants != nil {
		a.assistants.RestWith(a.identity.TokenRests)
	}
	a.pending = pending.NewService(a.pools)

	if cfg.Role.RunsAPI() {
		a.api, err = httpapi.New(httpapi.Deps{Config: cfg, Pool: a.pool, Identity: a.identity,
			Permissions: a.perms, Spaces: a.spaces, Pages: a.pages, Attachments: a.attach, Blocks: blocks.NewService(a.pools, a.perms, a.people, a.analytics), People: a.people, Console: a.console, Search: a.search,
			Trash: a.trash, Settings: a.settings, Jobs: a.jobs, Exchange: a.exchange, Sites: a.sites, Example: a.example,
			Publishing: a.publishing, Assistants: a.assistants, Pending: a.pending,
			SCIM: a.scim, SSO: a.sso, Connections: a.connections, Nextcloud: a.nextcloud, AI: a.ai, MarkdownPlaces: a.markdownPlaces, LinkPreviews: a.linkPreviews, HeaderFooter: a.headerFooter, Contact: a.contact, Office: a.office, Comments: a.comments, Watches: a.watches, Tasks: a.tasks, Notify: a.notify, Mail: a.mail,
			Sharing: a.sharing, SavedBlocks: savedblocks.NewService(a.pools), Feed: a.feed, Features: a.features, Templates: a.templates,
			Analytics: a.analytics, Presence: a.presence, Outward: a.outward, Automation: a.automation, Webhooks: a.webhooks, Collab: a.collab,
			Proposals: a.proposals, SystemStatus: a.SystemStatus,
			OfficeEditorState: func(ctx context.Context) (any, error) { return a.OfficeEditorState(ctx) },
			HelpersDown:       a.HelpersDown, CheckAudit: a.CheckAudit, Gauges: a.Gauges, Histograms: a.Histograms, Failures: a.failures,
			HealthChecks: a.HealthChecks, ReadyNotes: a.ReadyNotes, Backups: a.backups, WorkerTasks: a.worktasks, SecurityOverview: a.SecurityOverview,
			VirusScanner: httpapi.VirusScanner{View: func(ctx context.Context, c identity.Caller) (any, error) {
				return a.VirusScannerView(ctx, c)
			}, ScanAgain: a.ScanFileAgain, Counts: a.attach.CountQuarantined},
			Installation: httpapi.Installation{Upgrades: a.UpgradeStatus, Events: a.EventsStatus, Audit: a.AuditOverview,
				LogLevel: a.LogLevelState, Cryptography: a.Cryptography, Workers: a.WorkersStatus, Processes: a.Processes, StartedWith: a.startedWith, LastProbe: a.lastProbe},
			Setup: a.setup, InstanceID: a.instanceID, Log: log, Ready: a.Ready})
		if err != nil {
			a.Close()
			return nil, err
		}
		// Only this process's own requests are seen: a worker of its own has none to pace on.
		a.pacer = pacing.New(a.api.PeopleWait)
		a.exchange.PaceWith(a.pacer)
	}
	return a, nil
}

// accessPolicy hands the rules of the Access settings to identity. A failed read
// falls back to the stricter of the two: the configured limit, and the rule on file.
func (a *App) accessPolicy() identity.Policy {
	read := func(ctx context.Context, q db.Querier) settings.Access {
		v := settings.DefaultAccess
		if err := a.settings.ReadSectionIn(ctx, q, settings.SectionAccess, &v); err != nil {
			a.logFailedRead(ctx, "reading access settings failed", err)
		}
		return v
	}
	return identity.Policy{
		IdleLimit: func(ctx context.Context, q db.Querier) time.Duration {
			return time.Duration(read(ctx, q).IdleMinutes) * time.Minute
		},
		// Login asks inside its transaction, so the rule is read through it (spec 050).
		SecondFactor: func(ctx context.Context, q db.Querier) string {
			return a.secondFactorRule(ctx, q, read(ctx, q).SecondFactor)
		},
		// A rule that cannot be read is an error, never an open door (spec 117).
		ProviderOnly: func(ctx context.Context, q db.Querier) (bool, error) {
			login, err := a.settings.ReadLogin(ctx, q)
			return login.ProviderOnly, err
		},
	}
}

// secondFactorRule gives the rule that holds now. A new instance gets time before its
// administrators need a second factor. When its age cannot be read, the rule holds.
func (a *App) secondFactorRule(ctx context.Context, q db.Querier, rule string) string {
	if rule != settings.FactorAfterGrace {
		return rule
	}
	var created time.Time
	if err := q.QueryRow(ctx, "SELECT created_at FROM instance").Scan(&created); err != nil {
		a.logFailedRead(ctx, "reading the age of the instance failed", err)
		return settings.FactorAdministrators
	}
	if time.Since(created) < settings.SecondFactorGrace {
		return settings.FactorNone
	}
	return settings.FactorAdministrators
}

// logFailedRead logs a rule that could not be read. A read of a request that the browser broke off
// is no fault of the server, so it is no error.
func (a *App) logFailedRead(ctx context.Context, message string, err error) {
	level := slog.LevelError
	if errors.Is(err, context.Canceled) && errors.Is(ctx.Err(), context.Canceled) {
		level = slog.LevelDebug
	}
	a.log.Log(ctx, level, message, "error", err)
}

// credentialLive says whether the credential of a request still works, and holds it until tx ends, as an
// approval holds the credential that asked.
func (a *App) credentialLive(ctx context.Context, tx pgx.Tx, via *audit.Via) (bool, error) {
	if via.GrantID != "" {
		id, err := uuid.Parse(via.GrantID)
		if err != nil {
			return false, err
		}
		return a.assistants.LockLiveGrant(ctx, tx, id)
	}
	id, err := uuid.Parse(via.TokenID)
	if err != nil {
		return false, err
	}
	return a.identity.LockLiveToken(ctx, tx, id)
}

func (a *App) inMaintenance(ctx context.Context) (bool, error) {
	state, err := a.settings.Maintenance(ctx)
	return state.On, err
}

// mailSender is the mail server, or nothing, and then mail waits in the queue.
func mailSender(cfg config.Config, notes *tlsnote.Book) mail.Sender {
	if cfg.SMTP.Host == "" {
		return nil
	}
	return mail.SMTP{Config: cfg.SMTP, ListID: listID(cfg), Notes: notes}
}

// outwardOptions is what every outgoing call may reach, and where its TLS is noted (spec 112).
func (a *App) outwardOptions() outward.Options {
	return outward.Options{AllowPrivate: a.cfg.OutwardAllowPrivate, TLSNotes: a.tlsNotes, PublicURL: a.cfg.PublicURL}
}

// ruleCallOptions is what the calls of rules and the event webhooks may reach: what every outgoing
// call may, and never the machine itself, whatever the setting for private addresses says. Mail and
// the connections keep reaching a relay on this machine (spec 121, D110). Only a test, through a
// configuration field that nothing loads, lets one of them call a receiver on this machine.
func (a *App) ruleCallOptions() outward.Options {
	o := a.outwardOptions()
	o.RefuseLoopback = !a.cfg.OutwardAllowLoopbackInTests
	o.Log = a.log
	return o
}

// listID names the mail of this instance for filters (RFC 2919).
func listID(cfg config.Config) string {
	return cfg.InstanceName + " <notifications." + cfg.PublicURL.Hostname() + ">"
}

// smtpHostSetting is the setting that, when set, holds the mail server in the environment.
const smtpHostSetting = "SMTP_HOST"

// smtpLock names what holds the mail server outside the administration, or nil when nothing
// does: the environment's server wins as a whole (spec 098, D1).
func smtpLock(cfg config.Config, started []config.Setting) *mail.Lock {
	if cfg.SMTP.Host == "" {
		return nil
	}
	return environmentLock(smtpHostSetting, started)
}

// mailBackupFailures mails failed backups while a mail server is in force; without one they
// wait, marked as not yet mailed, until one is.
func (a *App) mailBackupFailures(ctx context.Context) error {
	if !a.mail.Configured() {
		return nil
	}
	return a.backups.MailFailures(ctx)
}

// migrate applies migrations, as the owner of the tables when one is configured.
func (a *App) migrate(ctx context.Context, opts db.Options) error {
	return a.asOwner(ctx, func(owner *pgxpool.Pool) error {
		if _, err := db.Migrate(ctx, owner, a.migrations, opts); err != nil {
			return err
		}
		return db.ApplySessionSettings(ctx, owner)
	})
}

// asOwner runs work with the pool of the owner of the tables when one is configured, and
// then gives the application role its rights: before that, it may not even read what a
// migration made. Without an owner, work gets the pool of the class of ctx, so a worker
// migrates on its pool of work (spec 122).
func (a *App) asOwner(ctx context.Context, work func(*pgxpool.Pool) error) error {
	if a.cfg.MigrateDatabaseURL == "" {
		return work(a.pools.For(ctx))
	}
	owner, err := db.Open(ctx, a.cfg.MigrateDatabaseURL)
	if err != nil {
		return err
	}
	defer owner.Close()
	if err := work(owner); err != nil {
		return err
	}
	role, err := db.RoleOf(a.cfg.DatabaseURL)
	if err != nil {
		return err
	}
	return db.GrantApp(ctx, owner, role)
}

// Identity exposes the identity service (used by the CLI and tests).
func (a *App) Identity() *identity.Service { return a.identity }

// Setup returns the guard of the first setup.
func (a *App) Setup() *setup.Service { return a.setup }

// Pool exposes the pool of requests (used by the CLI and tests).
func (a *App) Pool() *pgxpool.Pool { return a.pool }

// Pools exposes the pools of every class of work (used by tests).
func (a *App) Pools() *db.Pools { return a.pools }

// ImportPacer is what makes imports give way to people's requests (used by tests).
func (a *App) ImportPacer() *pacing.Pacer { return a.pacer }

// Backups is the backups module, for "kenwerk backup" and tests.
func (a *App) Backups() *backups.Service { return a.backups }

// Pending keeps the requests of credentials that wait for a person's approval (spec 096).
func (a *App) Pending() *pending.Service { return a.pending }

// StoreGuard is the guard in front of the stored files, which refuses new files when the
// disk is nearly full (spec 051).
func (a *App) StoreGuard() *storage.Guarded { return a.guard }

// Routes lists the API routes and their access rules (nil for role=worker).
func (a *App) Routes() []httpapi.Route {
	if a.api == nil {
		return nil
	}
	return a.api.Routes()
}

// Handler returns the HTTP handler for this role.
func (a *App) Handler() http.Handler {
	if a.api != nil {
		return a.api.Handler()
	}
	return httpapi.HealthOnly(a.Ready, a.ReadyNotes, a.log)
}

// EngineHandler answers the office engine on its own listener, or is nil for role=worker.
func (a *App) EngineHandler() http.Handler {
	if a.api == nil {
		return nil
	}
	return a.api.EngineHandler()
}

// EngineRoutes lists the routes of that listener (nil for role=worker).
func (a *App) EngineRoutes() []httpapi.Route {
	if a.api == nil {
		return nil
	}
	return a.api.EngineRoutes()
}

// Office exposes the office add-on (used by tests).
func (a *App) Office() *officedocs.Service { return a.office }

// Ready reports whether this node should receive traffic.
// needsQueueToBeReady says whether a queue outage takes this node out of service.
// An API node only writes to the outbox, which waits in the database, so it can go
// on serving people (ARC-216).
func needsQueueToBeReady(role config.Role) bool { return role.RunsWorker() }

func (a *App) Ready(ctx context.Context) error {
	if a.draining.Load() {
		return httpapi.ReadyError("draining")
	}
	// A full pool still serves, so it is no reason to take this node out; the probe has a
	// connection of its own, so a full pool neither delays the check nor hides a database
	// that is gone (ARC-235).
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := a.probe.Ping(ctx); err != nil {
		a.log.Warn("readiness: database unreachable", "error", err)
		return httpapi.ReadyError("database")
	}
	n, err := db.PendingExpand(ctx, a.probe, a.migrations)
	if err != nil || n > 0 {
		return httpapi.ReadyError("migrations")
	}
	if needsQueueToBeReady(a.cfg.Role) && !a.queue.Healthy() {
		return httpapi.ReadyError("queue")
	}
	if err := a.store.Healthy(ctx); err != nil {
		a.log.Warn("readiness: storage unavailable", "error", err)
		return httpapi.ReadyError("storage")
	}
	return nil
}

// Run serves until ctx is cancelled, then shuts down gracefully: first report
// "not ready" so load balancers stop sending traffic, then finish open requests.
func (a *App) Run(ctx context.Context) error {
	ln, err := net.Listen("tcp", a.cfg.HTTPAddr)
	if err != nil {
		return err
	}
	return a.Serve(ctx, ln)
}

// httpServer serves people and their programs. A request that may last longer than these limits moves
// its own ones, as a request that has the AI write does (spec 127, D98).
func (a *App) httpServer() *http.Server {
	return &http.Server{
		Handler:           a.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      120 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    64 << 10,
		ErrorLog:          slog.NewLogLogger(a.log.Handler(), slog.LevelWarn),
	}
}

// Serve is Run on an existing listener (tests use port 0).
func (a *App) Serve(ctx context.Context, ln net.Listener) error {
	// A node that starts while a restore runs must not serve a single request (spec 059). What
	// the node does for itself at its start is work, not a person's request.
	startCtx := db.WithClass(ctx, db.Work)
	if a.restoreBegan(startCtx) {
		_ = ln.Close()
		return ErrRestoring
	}
	if a.nodeID == [16]byte{} {
		a.nodeID = ids.New()
	}
	var wg sync.WaitGroup
	stopped, stopWork := context.WithCancel(context.Background())
	defer stopWork()
	// Every background loop takes its connections from the pool of its class, never from the
	// pool of requests (spec 122, M7): the loops that keep order, the consumers of events, and
	// the rest of the work.
	orderCtx := db.WithClass(stopped, db.Order)
	eventsCtx := db.WithClass(stopped, db.Events)
	workCtx := db.WithClass(stopped, db.Work)
	// The node says it lives before any work starts, on the pool of renewals, so work that fills
	// the other pools never makes it look gone.
	restoreStarted := make(chan struct{})
	wg.Add(2)
	go func() { defer wg.Done(); a.watchRestore(workCtx, restoreStarted) }()
	go func() { defer wg.Done(); a.heartbeat(workCtx) }()

	// A folder for public sites that cannot be read is no reason not to start.
	if err := a.sites.ReportUnknownFolders(startCtx); err != nil {
		a.log.Error("the folder for public sites cannot be read", "error", err)
	}

	if a.cfg.Role.RunsWorker() {
		// What a worker left behind when it stopped at the wrong moment goes first (SEC-355). A
		// failure is recorded and the worker starts anyway: the hourly sweep tries again.
		if err := a.exchange.SweepTempFiles(startCtx); err != nil {
			a.log.Error("sweeping temporary files failed", "error", err)
		}
		relay := &outbox.Relay{Pool: a.pools, Publisher: a.queue, Log: a.log, Refused: func(ctx context.Context, tx pgx.Tx, data []byte, cause error) error {
			return failures.RecordIn(ctx, tx, "relay", data, cause)
		}, Sequencer: events.Sequencer{}}
		wg.Add(6)
		go func() { defer wg.Done(); a.runSealer(orderCtx, sealEvery) }()
		go func() { defer wg.Done(); relay.Run(orderCtx) }()
		go func() { defer wg.Done(); a.runEventLog(eventsCtx) }()
		go func() { defer wg.Done(); a.jobs.Run(workCtx) }()
		go func() { defer wg.Done(); a.jobs.RunPeriodic(workCtx, a.PeriodicTasks()) }()
		go func() { defer wg.Done(); a.mail.Run(workCtx) }()
		for durable, handle := range a.eventListeners() {
			wg.Add(1)
			go func() {
				defer wg.Done()
				listener := queue.Listener{Durable: durable, Handle: handle, GiveUp: a.failures.Record}
				if err := a.queue.Consume(eventsCtx, listener); err != nil {
					a.log.Error("event consumer stopped", "consumer", durable, "error", err)
				}
			}()
		}
	}

	wg.Add(5)
	go func() { defer wg.Done(); a.office.SummariseRefusals(workCtx) }()
	go func() { defer wg.Done(); a.runSearchTerms(workCtx) }()
	go func() { defer wg.Done(); a.watchCascadeSwitch(workCtx) }()
	go func() { defer wg.Done(); a.runRuntime(workCtx) }()
	go func() { defer wg.Done(); a.runTLSNotes(workCtx) }()
	if a.cfg.Role.RunsAPI() {
		wg.Add(1)
		go func() { defer wg.Done(); a.followOfficeEngine(workCtx) }()
	}

	srv := a.httpServer()
	stopEngineListener := a.serveEngine()
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ln) }()
	a.log.Info("kenwerk started", "version", version.Version, "role", a.cfg.Role, "addr", ln.Addr().String(),
		"instance_id", a.instanceID)
	if a.cfg.Role.RunsAPI() {
		a.announceSetup(startCtx)
	}
	if a.cfg.PlainToOthers() {
		a.log.Warn("KENWERK_PUBLIC_URL is plain http on another host: cookies go without Secure and no HSTS is sent. Set it to the https address people use.",
			"public_origin", a.cfg.PublicOrigin())
	}

	var runErr error
	select {
	case <-ctx.Done():
	case err := <-serveErr:
		if !errors.Is(err, http.ErrServerClosed) {
			runErr = err
		}
	case <-restoreStarted:
		runErr = ErrRestoring
	}

	a.draining.Store(true)
	a.log.Info("shutting down", "delay", a.cfg.ShutdownDelay)
	if !errors.Is(runErr, ErrRestoring) {
		// A restore waits for every node; requests in flight still finish below.
		time.Sleep(a.cfg.ShutdownDelay)
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	// Side by side, so a save of the office engine has all of this time, however long people's requests take.
	engineStopped := make(chan error, 1)
	go func() { engineStopped <- stopEngineListener(shutdownCtx) }()
	if err := errors.Join(srv.Shutdown(shutdownCtx), <-engineStopped); err != nil && runErr == nil {
		runErr = err
	}
	stopWork()
	wg.Wait()
	a.log.Info("stopped")
	return runErr
}

// notificationConsumer is the durable name of the fan-out in the event stream.
const notificationConsumer = "notifications"

// The durable names of the consumers that match events to rules and to webhooks.
const (
	automationConsumer = "automation"
	webhookConsumer    = "webhooks"
	collabConsumer     = "collab"
)

// handleEvent turns one event from the stream into notifications.
func (a *App) handleEvent(ctx context.Context, data []byte) error {
	var m outbox.Message
	if err := json.Unmarshal(data, &m); err != nil {
		return err
	}
	if err := a.notify.Handle(ctx, m); err != nil {
		return err
	}
	if err := a.sites.Handle(ctx, m); err != nil {
		return err
	}
	if err := a.worktasks.Handle(ctx, m); err != nil {
		return err
	}
	// Approval and withdrawal in a draft space release or take off, after they committed
	// (spec 073, PUB-711, PUB-720). Notifications are kept once per person and event, so a
	// retry of this event tells nobody twice.
	return a.publishing.FollowWorkflow(ctx, m)
}

// Notify exposes notifications (used by tests).
func (a *App) Notify() *notify.Service { return a.notify }

// Mail exposes the mail queue (used by tests).
func (a *App) Mail() *mail.Service { return a.mail }

// Connections exposes the connections in force (used by tests).
func (a *App) Connections() *connections.Service { return a.connections }

// HeaderFooter is the installation's header and footer, for tests that call the service itself.
func (a *App) HeaderFooter() *headerfooter.Service { return a.headerFooter }

// Contact is the way to reach the administrators, for tests that call the service itself.
func (a *App) Contact() *contact.Service { return a.contact }

// Logger exposes the logger (used by tests).
func (a *App) Logger() *slog.Logger { return a.log }

// everyConsumer hands an event to all consumers at once, as the stream does.
type everyConsumer struct{ a *App }

// Publish implements the publisher of the relay.
func (e everyConsumer) Publish(ctx context.Context, _ string, data []byte, _ string) error {
	if err := e.a.handleEvent(ctx, data); err != nil {
		return err
	}
	if err := e.a.automation.Handle(ctx, data); err != nil {
		return err
	}
	if err := e.a.webhooks.Handle(ctx, data); err != nil {
		return err
	}
	return e.a.collab.Handle(ctx, data)
}

// DeliverEvents hands every waiting event straight to the notifications, as the
// worker does through the queue. Tests use it to stay in step.
func (a *App) DeliverEvents(ctx context.Context) error {
	relay := &outbox.Relay{Pool: a.pools, Publisher: everyConsumer{a}, Log: a.log}
	for {
		n, err := relay.RunOnce(ctx)
		if err != nil || n == 0 {
			return err
		}
	}
}

// Jobs exposes the job runner (used by tests).
func (a *App) Jobs() *jobs.Service { return a.jobs }

// Publishing exposes draft and published spaces (used by tests).
func (a *App) Publishing() *publishing.Service { return a.publishing }

// Trash exposes the trash (used by tests).
func (a *App) Trash() *trash.Service { return a.trash }

// Pages exposes pages (used by tests).
func (a *App) Pages() *pages.Service { return a.pages }

// Proposals gives the proposals module, for its tasks in tests.
func (a *App) Proposals() *proposals.Service { return a.proposals }

// Tasks exposes tasks (used by tests).
func (a *App) Tasks() *tasks.Service { return a.tasks }

// Comments exposes comments (used by tests).
func (a *App) Comments() *comments.Service { return a.comments }

// Spaces exposes spaces (used by tests).
func (a *App) Spaces() *spaces.Service { return a.spaces }

// Templates exposes templates (used by tests).
func (a *App) Templates() *templates.Service { return a.templates }

// Exchange exposes import and export (used by tests).
func (a *App) Exchange() *exchange.Service { return a.exchange }

// Sites exposes public sites (used by tests).
func (a *App) Sites() *sites.Service { return a.sites }

// Search exposes the search (used by tests).
func (a *App) Search() *search.Service { return a.search }

// Attachments exposes attachments (used by tests).
func (a *App) Attachments() *attachments.Service { return a.attach }

// exampleSpaceCheck is short, because the first person logs in right after
// creating the administrator. Once decided, a check only reads one setting.
const exampleSpaceCheck = 10 * time.Second

// Automation exposes rules (used by tests).
func (a *App) Automation() *automation.Service { return a.automation }

// Webhooks exposes webhooks (used by tests).
func (a *App) Webhooks() *webhooks.Service { return a.webhooks }

// SetAnalyticsClock sets the time visits are counted at, for tests.
func (a *App) SetAnalyticsClock(now func() time.Time) { a.analytics.SetClock(now) }

// CloseAnalyticsDays runs the daily closing now, for tests and for operators.
func (a *App) CloseAnalyticsDays(ctx context.Context) error { return a.analytics.CloseDays(ctx) }

// eventListeners are the durable consumers, by name.
func (a *App) eventListeners() map[string]failures.Handler {
	return map[string]failures.Handler{
		notificationConsumer: a.handleEvent, automationConsumer: a.automation.Handle,
		webhookConsumer: a.webhooks.Handle, collabConsumer: a.collab.Handle,
	}
}

// Failures exposes the events listeners gave up on (used by tests).
func (a *App) Failures() *failures.Service { return a.failures }

// ReplayEvents runs the replays that were asked for.
func (a *App) ReplayEvents(ctx context.Context) error {
	return a.failures.RunReplays(ctx, a.eventListeners())
}

// PeriodicTasks is the work the worker does on a schedule.
func (a *App) PeriodicTasks() []jobs.Task {
	tasks := []jobs.Task{
		{Name: "close-analytics-days", Every: time.Hour, Run: a.analytics.CloseDays},
		{Name: "forget-presence", Every: time.Minute, Run: a.presence.Forget},
		{Name: "trim-recent-pages", Every: time.Hour, Run: a.pages.TrimRecent},
		{Name: "replay-events", Every: time.Minute, Run: a.ReplayEvents},
		{Name: "note-nats-drained", Every: time.Minute, Run: a.noteNATSDrained},
		{Name: "purge-event-failures", Every: 24 * time.Hour, Run: a.failures.Purge},
		{Name: "run-schedules", Every: time.Minute, Run: a.automation.RunSchedules},
		{Name: "purge-rule-runs", Every: 24 * time.Hour, Run: a.automation.PurgeRuns},
		{Name: "resume-sweeps", Every: time.Minute, Run: a.automation.ResumeSweeps},
		{Name: "forget-replaced-rule-secrets", Every: 24 * time.Hour, Run: a.automation.PurgeSecrets},
		// The ids, counts and replaced secrets that incoming calls left behind (spec 121, PLT-180).
		{Name: "forget-incoming-calls", Every: 10 * time.Minute, Run: a.automation.PurgeIncoming},
		{Name: "tell-owners-of-skipped-values", Every: time.Hour, Run: a.automation.NotifySkippedValues},
		// Often, so a delivery waits seconds; a run goes on while deliveries are due (spec 015, H10).
		{Name: "deliver-webhooks", Every: 5 * time.Second, Run: a.webhooks.DeliverDue},
		{Name: "purge-webhook-log", Every: 24 * time.Hour, Run: a.webhooks.PurgeLog},
		{Name: "purge-trash", Every: time.Hour, Run: func(ctx context.Context) error {
			n, err := a.trash.PurgeExpired(ctx)
			if n > 0 {
				a.log.Info("purged expired trash", "items", n)
			}
			return err
		}},
		// Every five seconds, so a file waits for the scanner about ten seconds (spec 111, D6).
		{Name: "scan-files", Every: 5 * time.Second, Run: a.attach.ScanWaiting},
		// Ends whiteboard sessions within two minutes after their last sign of life (spec 128, D86).
		{Name: "sweep-whiteboards", Every: 30 * time.Second, Run: a.pages.SweepWhiteboards},
		{Name: "drain-storage", Every: time.Minute, Run: func(ctx context.Context) error {
			_, err := a.attach.DrainDeletions(ctx)
			return err
		}},
		{Name: "collect-pending-copies", Every: 10 * time.Minute, Run: a.attach.CollectPendingCopies},
		{Name: "encrypt-stored-files", Every: 10 * time.Minute, Run: a.encryptStoredFiles},
		// Moves secrets and files written before the switch of spec 112 into the cascade (D15, D16).
		{Name: "move-to-cascade", Every: cascadeEvery, Run: a.moveToCascade},
		// Brings search entries written before this release up to its text, once (spec 087).
		{Name: "refresh-search-text", Every: time.Minute, Run: a.refreshSearchText},
		// Every minute, so a job a stopped worker left is settled within a few minutes.
		{Name: "fail-stale-jobs", Every: time.Minute, Run: a.jobs.FailStale},
		{Name: "purge-identity", Every: 10 * time.Minute, Run: a.identity.PurgeExpired},
		// Codes, tokens and connections of assistants' apps that no request can use any more (spec 096).
		{Name: "purge-assistants", Every: 10 * time.Minute, Run: a.assistants.Purge},
		// Pending actions past their time, cut-off runs, and answers kept past their hour (spec 096).
		{Name: "purge-pending-actions", Every: 5 * time.Minute, Run: a.pending.Purge},
		// The tokens and sessions of files that were open in the office engine (spec 126).
		{Name: "purge-office-tokens", Every: 10 * time.Minute, Run: a.office.Purge},
		// The words of office documents, for search (spec 126, D57).
		{Name: "read-office-words", Every: time.Minute, Run: a.office.ReadWords},
		{Name: "end-expired-accounts", Every: 10 * time.Minute, Run: a.identity.EndExpiredAccounts},
		{Name: "purge-outbox", Every: time.Hour, Run: func(ctx context.Context) error {
			return outbox.PurgePublished(ctx, a.pools, 7*24*time.Hour)
		}},
		{Name: "clean-up-event-log", Every: time.Hour, Run: a.cleanUpEventLog},
		{Name: "audit-verify", Every: 24 * time.Hour, Run: a.verifyAudit},
		{Name: "audit-checkpoint", Every: checkpointEvery, Run: a.signCheckpoint},
		{Name: "contract-migrations", Every: time.Minute, Run: a.runContractMigrations},
		{Name: "publish-scheduled", Every: time.Minute, Run: a.pages.PublishDue},
		{Name: "remind-reviews", Every: pages.ReviewsEvery, Run: a.pages.RemindReviews},
		// Due dates, reminders, escalation, review dates and late readers of document control
		// (spec 064, DC5); each worker runs it, and it claims each item once.
		{Name: "control-due", Every: time.Minute, Run: a.pages.RunControlDue},
		{Name: "expire-drafts", Every: 24 * time.Hour, Run: a.pages.ExpireDrafts},
		{Name: "task-reminders", Every: time.Hour, Run: a.notify.RemindDue},
		{Name: "notification-digests", Every: time.Hour, Run: a.notify.SendDigests},
		{Name: "purge-notifications", Every: 24 * time.Hour, Run: a.notify.Purge},
		// Proposals and their outcomes reach people some minutes later, and go after 90 days (spec 105).
		{Name: "tell-proposals", Every: 5 * time.Minute, Run: a.proposals.Tell},
		{Name: "purge-proposals", Every: 24 * time.Hour, Run: a.proposals.Purge},
		// Previews of outside pages that nobody renewed (spec 127, EDT-067).
		{Name: "purge-link-previews", Every: time.Hour, Run: a.linkPreviews.Purge},
		{Name: "purge-exports", Every: 10 * time.Minute, Run: a.exchange.PurgeExports},
		{Name: "purge-previews", Every: 24 * time.Hour, Run: a.exchange.PurgePreviews},
		{Name: "purge-imports", Every: time.Hour, Run: a.exchange.PurgeImports},
		// Each node also sweeps its own folder when its worker starts (SEC-355).
		{Name: "sweep-temp-files", Every: time.Hour, Run: a.exchange.SweepTempFiles},
		{Name: "build-sites", Every: time.Minute, Run: a.sites.RunDue},
		{Name: "build-sites-daily", Every: 24 * time.Hour, Run: a.sites.RunDaily},
		// For what no event closed: one that was given up, or one that a node of the previous
		// release handled during an upgrade.
		{Name: "check-public-sites", Every: 10 * time.Minute, Run: a.sites.CheckRegularly},
		{Name: "check-helpers", Every: time.Minute, Run: a.checkHelpers},
		{Name: "check-office-editor", Every: officeCheckEvery, Run: a.checkOfficeEditor},
		{Name: "sample-database-size", Every: time.Hour, Run: a.sampleDatabaseSize},
		{Name: "purge-finished-work", Every: 24 * time.Hour, Run: a.purgeFinishedWork},
		{Name: "mail-backup-failures", Every: 5 * time.Minute, Run: a.mailBackupFailures},
		{Name: "mail-worker-task-failures", Every: 5 * time.Minute, Run: a.worktasks.MailFailures},
		// What needs a person reaches the administrators (spec 113).
		{Name: "security-alerts", Every: time.Minute, Run: a.alerts.Run},
		// The check of draft and published spaces runs once a week, and once after the part
		// was turned on again; asking every hour finds both (spec 073, PUB-343, PUB-1305).
		{Name: "check-publishing", Every: time.Hour, Run: a.publishing.SelfCheck},
	}
	// Always there: the setting of the administration may turn it on (spec 104), and once decided
	// a check reads one row.
	tasks = append(tasks, a.liveTasks()...)
	return append(tasks, jobs.Task{Name: "example-space", Every: exampleSpaceCheck, Run: a.example.OnNewInstance})
}

// liveTasks are the periodic work of live documents (spec 127).
func (a *App) liveTasks() []jobs.Task {
	return []jobs.Task{
		{Name: "publish-live", Every: 30 * time.Second, Run: a.pages.PublishLive},
		{Name: "live-digests", Every: 5 * time.Minute, Run: a.pages.SendLiveDigests},
		{Name: "thin-live-versions", Every: 24 * time.Hour, Run: a.pages.ThinLiveVersions},
	}
}

// Close releases connections.
func (a *App) Close() {
	if a.queue != nil {
		a.queue.Close()
	}
	if a.probe != nil {
		a.probe.Close()
	}
	if a.renewals != nil {
		a.renewals.Close()
	}
	if a.fileCopies != nil {
		a.fileCopies.Close()
	}
	if a.pools != nil {
		a.pools.Close()
	}
}
