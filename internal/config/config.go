// SPDX-License-Identifier: Apache-2.0

// Package config loads settings from environment variables and, when
// KENWERK_CONFIG_FILE names one, a YAML file. Every setting can instead be read from
// a file of its own by appending _FILE (for Docker/Kubernetes secrets). The order is the
// default, then the file, then the environment (spec 056).
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/kenwerk/kenwerk/internal/virusscan"
)

// Role decides which parts of the binary run in this process.
type Role string

const (
	RoleAll    Role = "all"    // api + worker in one process (small installs)
	RoleAPI    Role = "api"    // HTTP API only
	RoleWorker Role = "worker" // background jobs only
)

// RunsAPI reports whether this process serves the HTTP API.
func (r Role) RunsAPI() bool { return r == RoleAll || r == RoleAPI }

// RunsWorker reports whether this process runs background jobs.
func (r Role) RunsWorker() bool { return r == RoleAll || r == RoleWorker }

// Config is the complete runtime configuration.
type Config struct {
	Role     Role
	HTTPAddr string
	// WOPIAddr is where the office engine calls Kenwerk to read and save files (spec 126). Load always
	// sets it; a Config built by hand without it opens no such listener.
	WOPIAddr string
	// WOPIURL is the address the office engine reaches that listener at. The engine signs it, so it
	// must be the one the engine uses. Nil is WOPIAddr.
	WOPIURL            *url.URL
	PublicURL          *url.URL
	InstanceName       string
	DatabaseURL        string
	MigrateDatabaseURL string // owner of the tables; empty = use DatabaseURL
	// ListenDatabaseURL is the session a worker listens for new events on, with the
	// application role. LISTEN needs a session, so behind PgBouncer in transaction mode it
	// points at the database directly (spec 068 D8). Empty = DatabaseURL.
	ListenDatabaseURL string
	NATSURL           string // empty = embedded NATS (only allowed with role "all")
	// NATSReplicas is how many NATS nodes keep a copy of each event: 1 for the embedded
	// server, 3 or 5 for a cluster, so losing one node loses no event (spec 063).
	NATSReplicas       int
	DataDir            string
	MigrateOnStart     bool
	LogLevel           slog.Level
	SessionIdleTimeout time.Duration
	SessionMaxAge      time.Duration
	TrustedProxies     []netip.Prefix
	ShutdownDelay      time.Duration // time between "not ready" and closing connections
	MasterKeyFile      string        // key-encryption key; empty = DATA_DIR/master.key
	// UpgradeBackupMaxAge is how old the last noted backup may be before a node refuses to
	// migrate the database (blueprint 07, rule 4; ADR-040). It is 24 hours unless set. Zero
	// means the operator switched the check off with "off": only a warning in the log.
	UpgradeBackupMaxAge time.Duration
	// ContractGrace is how long every live node must have run a release before its contract
	// migrations run, the window in which a rollback stays possible (spec 048 D1).
	ContractGrace time.Duration
	// PasswordBlocklistFile holds known bad passwords, one per line. Empty = none.
	PasswordBlocklistFile string
	ExampleSpace          bool // make the example space on a new instance
	// OutwardAllowPrivate lets outgoing calls reach private addresses and plain http,
	// for an instance whose outside systems live on its own network.
	OutwardAllowPrivate bool
	// OutwardAllowLoopbackInTests lets the calls of rules and the event webhooks reach this machine's
	// own loopback address, which they never do otherwise, for tests that run a receiver of their own there. Load never
	// sets it and no setting or variable names it, so no installation has it (spec 121, D110).
	OutwardAllowLoopbackInTests bool
	// CollabURL and CollabToken point at the service for editing together. Empty
	// means it is not installed, and pages keep private drafts.
	CollabURL   string
	CollabToken string
	// MetricsToken is the secret a scraper sends. Empty means no /metrics at all.
	MetricsToken string
	// NextcloudClientSecret is the secret of the OAuth client the Nextcloud connection uses (spec 127).
	// When set it wins over the one stored in the administration, which then shows it locked.
	NextcloudClientSecret string
	// AIKey is the key of the AI connection (spec 127). When set it wins over the one stored in the
	// administration, which then shows it locked.
	AIKey string
	// AIAddress is the address of the AI that AIKey belongs to. The key goes to that server only, so
	// it is required with the key.
	AIAddress string
	// PDFURL is the helper process that makes PDF files. Empty = no PDF.
	PDFURL string
	// PDFPassword is what the PDF helper asks for, sent as basic authentication. Empty =
	// the helper asks nothing, for installs from before it could.
	PDFPassword string
	// CollaboraURL is Collabora, which opens office files as a PDF. Empty = not Collabora.
	CollaboraURL string
	// OfficeURL is the office helper: the office half of Kenwerk's helper image, which opens
	// office files as a PDF with LibreOffice (spec 115, D4). Empty = not the office helper.
	// Only one of CollaboraURL and OfficeURL may be set.
	OfficeURL string
	// OfficePassword is what the office helper asks for, as PDFPassword is for the PDF helper.
	OfficePassword string
	// OfficeEditorURL is Collabora as the program people edit office documents with in the browser
	// (spec 126), apart from CollaboraURL, which makes previews. Empty = the administration sets it.
	OfficeEditorURL string
	// OfficeEditorPublicURL is where the browser reaches that program, through Kenwerk: the scheme
	// of PublicURL with the host name of its own that KENWERK_OFFICE_EDITOR_HOST gives. Nil without
	// OfficeEditorURL.
	OfficeEditorPublicURL *url.URL
	// PublishDir is where public sites go. It is configuration and not a setting,
	// because a person must not be able to write anywhere on the server. Empty = no sites.
	PublishDir string
	// DrawingURL is the optional draw.io service. Nil = off, and nothing is framed.
	DrawingURL *url.URL
	// VirusScannerURL is the virus scanner that files wait for while that experimental part is
	// on: clamd://host:3310, clamd:///path/of/clamd.sock or icap://host:1344/service (spec 111).
	// Empty = none, and files then wait until one is set.
	VirusScannerURL string
	// VirusScannerTimeout bounds the scan of one file.
	VirusScannerTimeout time.Duration
	// VirusScannerMaxFileMiB and VirusScannerMaxScanMiB are what the scanner scans of one file:
	// the file and each file inside it, and all files inside it together. They must not be above
	// the scanner's own limits, for clamd StreamMaxLength, MaxFileSize and MaxScanSize; a file past
	// them is never called clean (spec 111, D18).
	VirusScannerMaxFileMiB int
	VirusScannerMaxScanMiB int
	// Tracing sends traces to an OpenTelemetry collector, which the standard OTEL_EXPORTER_OTLP_*
	// variables name (spec 060). Off by default: then nothing leaves the machine.
	Tracing bool
	// TracingSample is the share of new traces kept, from 0 to 1 (spec 048 D5).
	TracingSample float64
	// RequestLimits are the limits of one person on each node (spec 110, D10).
	RequestLimits RequestLimits
	// BackgroundPools are the sizes of the pools of background work beside the pool of
	// requests (spec 122, M7).
	BackgroundPools BackgroundPools
	OIDC            OIDC
	SMTP            SMTP
}

// BackgroundPools are the most database connections each class of background work holds on
// one node. The pool of requests keeps its size from pool_max_conns in DATABASE_URL. Zero
// stands for the default, so code that builds a Config by hand gets the defaults.
type BackgroundPools struct {
	// Order is for the sequencer of events and the audit sealer.
	Order int
	// Events is for the lanes and retry loops of the consumers of events.
	Events int
	// Work is for jobs, mail, periodic tasks and the loops of every node.
	Work int
}

// The defaults of BackgroundPools, from spec 122: one connection each for the sequencer and
// the sealer; six for the consumers, whose lanes hold one for about 10 ms an event; one for
// each of the eight job slots, and three for mail and the periodic tasks. Deliveries, at most
// half the pool of work, are not counted: under full load they wait in it.
const (
	DefaultOrderPool  = 2
	DefaultEventsPool = 6
	DefaultWorkPool   = 11
)

// OrDefaults returns the sizes with every zero replaced by its default.
func (b BackgroundPools) OrDefaults() BackgroundPools {
	orDefault := func(n, def int) int {
		if n == 0 {
			return def
		}
		return n
	}
	return BackgroundPools{Order: orDefault(b.Order, DefaultOrderPool), Events: orDefault(b.Events, DefaultEventsPool),
		Work: orDefault(b.Work, DefaultWorkPool)}
}

// RequestLimits are how many requests one person may make in a minute on one node (spec 110).
// Zero stands for the default, so code that builds a Config by hand gets the defaults.
type RequestLimits struct {
	// SessionPerMinute counts every request of all sessions of one person together.
	SessionPerMinute int
	// HeavyPerMinute counts one person's search, exports and reports, through any credential.
	HeavyPerMinute int
}

// The defaults of RequestLimits: far above a person in a browser, and a bound on a script
// (spec 110, D1 and D2).
const (
	DefaultSessionRequestsPerMinute = 1200
	DefaultHeavyRequestsPerMinute   = 120
)

// DefaultSessionMaxAge is the absolute limit of a session: 8 hours after it opened, used or not
// (SEC-176, ADR-056 answer 5, spec 117 D16).
const DefaultSessionMaxAge = 8 * time.Hour

// The ways a connection to a mail server is encrypted.
const (
	SMTPTLSStart    = "starttls"
	SMTPTLSImplicit = "implicit"
	SMTPTLSNone     = "none"
)

// SMTP is the mail server. Host empty = mail is off, and waits in the queue.
type SMTP struct {
	Host     string
	Port     int
	Username string
	Password string
	From     string
	ReplyTo  string
	TLS      string
}

// OIDC configures login through an identity provider. Issuer empty = off.
type OIDC struct {
	Issuer       string
	ClientID     string
	ClientSecret string
	DisplayName  string
	// AutoCreate makes an account at the first login of someone the provider lets in.
	AutoCreate bool
	// AllowUnverifiedEmail lets AutoCreate take an address the provider does not state as
	// verified, for a provider that never sends email_verified.
	AllowUnverifiedEmail bool
	GroupsClaim          string
}

// SecureCookies reports whether cookies must carry the Secure flag.
func (c Config) SecureCookies() bool { return c.PublicURL.Scheme == "https" }

// PlainToOthers reports whether the public address is plain http on a host other than this
// machine. Cookies then go without Secure and no HSTS is sent, which is only right for a trial
// on one's own machine (SEC-257).
func (c Config) PlainToOthers() bool {
	if c.SecureCookies() {
		return false
	}
	// Load refuses an IP address here, so a name is all that can come: only localhost
	// stays on this machine.
	return !strings.EqualFold(c.PublicURL.Hostname(), "localhost")
}

// isAddress reports whether a host is an IP address rather than a name.
func isAddress(host string) bool {
	_, err := netip.ParseAddr(host)
	return err == nil
}

// KeyFile is where the master key lives.
func (c Config) KeyFile() string {
	if c.MasterKeyFile != "" {
		return c.MasterKeyFile
	}
	return filepath.Join(c.DataDir, "master.key")
}

// LeavesMigrations says whether another process migrates the database: this one does not
// migrate on start and holds no owner of the tables, as the server of compose.yaml since
// spec 070, where the backup service migrates. Such a process runs no migration at all.
func (c Config) LeavesMigrations() bool {
	return !c.MigrateOnStart && c.MigrateDatabaseURL == ""
}

// ListenURL is where a worker listens for new events: LISTEN_DATABASE_URL, else the
// database the pool uses.
func (c Config) ListenURL() string {
	if c.ListenDatabaseURL != "" {
		return c.ListenDatabaseURL
	}
	return c.DatabaseURL
}

// PublicOrigin returns scheme://host[:port] of the public URL.
func (c Config) PublicOrigin() string { return c.PublicURL.Scheme + "://" + c.PublicURL.Host }

// DrawingOrigin returns scheme://host[:port] of the drawing service, or empty when off.
func (c Config) DrawingOrigin() string {
	if c.DrawingURL == nil {
		return ""
	}
	return c.DrawingURL.Scheme + "://" + c.DrawingURL.Host
}

// OfficeEditorOrigin returns scheme://host[:port] where the browser reaches the office editor, or
// empty when the environment sets none.
func (c Config) OfficeEditorOrigin() string {
	if c.OfficeEditorPublicURL == nil {
		return ""
	}
	return c.OfficeEditorPublicURL.String()
}

// LookupFunc matches os.LookupEnv. Tests pass a map-backed function.
type LookupFunc func(key string) (string, bool)

const prefix = "KENWERK_"

// FromEnvironment loads the configuration from the process environment.
func FromEnvironment() (Config, error) { return Load(os.LookupEnv) }

// Load builds a Config, collecting every problem instead of stopping at the first.
func Load(lookup LookupFunc) (Config, error) {
	c, _, err := Inspect(lookup)
	return c, err
}

// Inspect builds a Config as Load does, and also says which value each setting has and
// where it came from, with secrets hidden, for kenwerk config check. Load and Inspect
// are one validator, so the server and the check cannot disagree.
func Inspect(lookup LookupFunc) (Config, []Setting, error) {
	l := loader{lookup: lookup, asked: map[string]bool{}, origins: map[string]origin{}}
	if path, ok := lookup(prefix + "CONFIG_FILE"); ok && path != "" {
		f, errs := readConfigFile(path)
		l.file, l.errs = &f, append(l.errs, errs...)
	}
	c := l.load()
	l.checkFile()
	if len(l.errs) > 0 {
		return Config{}, l.settings, errors.Join(l.errs...)
	}
	return c, l.settings, nil
}

// oneAddress reads an address to listen on that names one host. "Every address" is refused: the app
// stands on several networks, and this listener is for one of them (spec 126, D27). What a name
// resolves to is known only when the listener opens, and is checked there.
func (l *loader) oneAddress(key, def string) string {
	address := l.str(key, def)
	host, port, err := net.SplitHostPort(address)
	if err != nil || port == "" {
		l.fail(key, fmt.Errorf("must be a host and a port, such as %s", def))
		return address
	}
	ip, err := netip.ParseAddr(host)
	if host == "" || (err == nil && ip.Unmap().WithZone("").IsUnspecified()) {
		l.fail(key, errors.New("must name one address, not every address of the machine"))
	}
	return address
}

// checkAI refuses a key of an AI without the server it belongs to: Kenwerk could then only guess where
// it may be sent. The address never shows in an error, because one with a password in it is refused here.
func (l *loader) checkAI(c Config) {
	if c.AIAddress == "" {
		if c.AIKey != "" {
			l.fail("AI_KEY", errors.New("needs AI_ADDRESS as well: the key is only sent to that server"))
		}
		return
	}
	u, err := url.Parse(c.AIAddress)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		l.fail("AI_ADDRESS", errors.New("must look like https://ai.example.com/v1 (no query or credentials)"))
	}
}

// load reads every setting. Every setting it asks for is a key the file may hold.
func (l *loader) load() Config {
	c := Config{
		Role:                   Role(l.str("ROLE", string(RoleAll))),
		HTTPAddr:               l.str("HTTP_ADDR", ":8080"),
		WOPIAddr:               l.oneAddress("WOPI_ADDR", "127.0.0.1:8081"),
		InstanceName:           l.str("INSTANCE_NAME", "Kenwerk"),
		DatabaseURL:            l.str("DATABASE_URL", ""),
		MigrateDatabaseURL:     l.str("MIGRATE_DATABASE_URL", ""),
		ListenDatabaseURL:      l.str("LISTEN_DATABASE_URL", ""),
		NATSURL:                l.str("NATS_URL", ""),
		NATSReplicas:           l.integer("NATS_REPLICAS", 1),
		DataDir:                l.str("DATA_DIR", "./data"),
		MigrateOnStart:         l.boolean("MIGRATE_ON_START", true),
		SessionIdleTimeout:     l.duration("SESSION_IDLE_TIMEOUT", 8*time.Hour),
		SessionMaxAge:          l.duration("SESSION_MAX_AGE", DefaultSessionMaxAge),
		ShutdownDelay:          l.duration("SHUTDOWN_DELAY", 5*time.Second),
		MasterKeyFile:          l.str("MASTER_KEY_FILE", ""),
		UpgradeBackupMaxAge:    l.backupAge("UPGRADE_BACKUP_MAX_AGE"),
		ContractGrace:          l.notNegative("CONTRACT_GRACE", defaultContractGrace),
		PasswordBlocklistFile:  l.str("PASSWORD_BLOCKLIST_FILE", ""),
		ExampleSpace:           l.boolean("EXAMPLE_SPACE", true),
		OutwardAllowPrivate:    l.boolean("OUTWARD_ALLOW_PRIVATE", false),
		CollabURL:              l.str("COLLAB_URL", ""),
		CollabToken:            l.str("COLLAB_TOKEN", ""),
		MetricsToken:           l.str("METRICS_TOKEN", ""),
		NextcloudClientSecret:  l.str("NEXTCLOUD_CLIENT_SECRET", ""),
		AIKey:                  l.str("AI_KEY", ""),
		AIAddress:              l.str("AI_ADDRESS", ""),
		PDFURL:                 l.str("PDF_URL", ""),
		PDFPassword:            l.str("PDF_PASSWORD", ""),
		CollaboraURL:           l.str("COLLABORA_URL", ""),
		OfficeURL:              l.str("OFFICE_URL", ""),
		OfficePassword:         l.str("OFFICE_PASSWORD", ""),
		PublishDir:             l.str("PUBLISH_DIR", ""),
		VirusScannerURL:        l.str("VIRUS_SCANNER_URL", ""),
		VirusScannerTimeout:    l.duration("VIRUS_SCANNER_TIMEOUT", defaultVirusScannerTimeout),
		VirusScannerMaxFileMiB: l.integer("VIRUS_SCANNER_MAX_FILE_MIB", defaultVirusScannerMaxFileMiB),
		VirusScannerMaxScanMiB: l.integer("VIRUS_SCANNER_MAX_SCAN_MIB", defaultVirusScannerMaxScanMiB),
		Tracing:                l.boolean("TRACING", false),
		TracingSample:          l.fraction("TRACING_SAMPLE", defaultTracingSample),
		RequestLimits: RequestLimits{
			SessionPerMinute: l.positive("SESSION_REQUESTS_PER_MINUTE", DefaultSessionRequestsPerMinute),
			HeavyPerMinute:   l.positive("HEAVY_REQUESTS_PER_MINUTE", DefaultHeavyRequestsPerMinute),
		},
		BackgroundPools: BackgroundPools{
			Order:  l.positive("DB_POOL_ORDER", DefaultOrderPool),
			Events: l.positive("DB_POOL_EVENTS", DefaultEventsPool),
			Work:   l.positive("DB_POOL_WORK", DefaultWorkPool),
		},
		OIDC: OIDC{
			Issuer:       l.str("OIDC_ISSUER", ""),
			ClientID:     l.str("OIDC_CLIENT_ID", ""),
			ClientSecret: l.str("OIDC_CLIENT_SECRET", ""),
			DisplayName:  l.str("OIDC_DISPLAY_NAME", "Single sign-on"),
			// Off by default: an operator opens the installation to everyone at the provider
			// on purpose (docs/operations/identity-providers.md).
			AutoCreate:           l.boolean("OIDC_AUTO_CREATE", false),
			AllowUnverifiedEmail: l.boolean("OIDC_ALLOW_UNVERIFIED_EMAIL", false),
			GroupsClaim:          l.str("OIDC_GROUPS_CLAIM", ""),
		},
		SMTP: SMTP{
			Host:     l.str("SMTP_HOST", ""),
			Port:     l.integer("SMTP_PORT", 587),
			Username: l.str("SMTP_USERNAME", ""),
			Password: l.str("SMTP_PASSWORD", ""),
			From:     l.str("SMTP_FROM", ""),
			ReplyTo:  l.str("SMTP_REPLY_TO", ""),
			TLS:      l.str("SMTP_TLS", SMTPTLSStart),
		},
	}
	if c.SMTP.Host != "" && c.SMTP.From == "" {
		l.fail("SMTP_HOST", errors.New("needs SMTP_FROM as well"))
	}
	switch c.SMTP.TLS {
	case SMTPTLSStart, SMTPTLSImplicit, SMTPTLSNone:
	default:
		l.fail("SMTP_TLS", fmt.Errorf("must be starttls, implicit or none, got %q", c.SMTP.TLS))
	}
	if c.OIDC.Issuer != "" && (c.OIDC.ClientID == "" || c.OIDC.ClientSecret == "") {
		l.fail("OIDC_ISSUER", errors.New("needs OIDC_CLIENT_ID and OIDC_CLIENT_SECRET as well"))
	}
	l.checkAI(c)
	if c.MasterKeyFile == "" && c.Role != RoleAll {
		l.fail("MASTER_KEY_FILE", errors.New("is required when ROLE is api or worker: every node needs the same key"))
	}

	switch c.Role {
	case RoleAll, RoleAPI, RoleWorker:
	default:
		l.fail("ROLE", fmt.Errorf("must be all, api or worker, got %q", c.Role))
	}
	if c.DatabaseURL == "" {
		l.fail("DATABASE_URL", errors.New("is required"))
	}
	if c.NATSURL == "" && c.Role != RoleAll {
		l.fail("NATS_URL", errors.New("is required when ROLE is api or worker (embedded NATS only works with ROLE=all)"))
	}
	// JetStream keeps an odd number of copies, so a majority can always agree; a cluster
	// of more than five gains nothing for one stream.
	switch {
	case c.NATSReplicas != 1 && c.NATSReplicas != 3 && c.NATSReplicas != 5:
		l.fail("NATS_REPLICAS", fmt.Errorf("must be 1, 3 or 5, got %d", c.NATSReplicas))
	case c.NATSReplicas > 1 && c.NATSURL == "":
		l.fail("NATS_REPLICAS", errors.New("above 1 needs a NATS cluster in NATS_URL: the embedded server is one node"))
	}
	// An operator who chose a longer idle time before the absolute limit became 8 hours keeps a
	// server that starts: without an absolute limit of their own, the idle time is that limit too.
	if _, set := l.origins["SESSION_MAX_AGE"]; !set && c.SessionIdleTimeout > c.SessionMaxAge {
		c.SessionMaxAge = c.SessionIdleTimeout
	}
	if c.SessionIdleTimeout <= 0 || c.SessionMaxAge <= 0 || c.SessionIdleTimeout > c.SessionMaxAge {
		l.fail("SESSION_IDLE_TIMEOUT", errors.New("must be positive and not longer than SESSION_MAX_AGE"))
	}
	if c.ShutdownDelay < 0 {
		l.fail("SHUTDOWN_DELAY", errors.New("must not be negative"))
	}

	pub := l.str("PUBLIC_URL", "http://localhost:8080")
	u, err := url.Parse(pub)
	switch {
	case err != nil:
		l.fail("PUBLIC_URL", err)
	case (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.User != nil:
		l.fail("PUBLIC_URL", errors.New("must look like https://wiki.example.com (no path, query or credentials)"))
	case isAddress(u.Hostname()):
		// Passkeys are bound to a name, and a browser refuses an address as that name, so
		// an address here would only fail later, in a loop of restarts (spec 050).
		l.fail("PUBLIC_URL", errors.New("must use a host name, not an IP address: passkeys are bound to a name. "+
			"On this machine use http://localhost:8080; on a network, a name from DNS or the hosts file"))
	default:
		c.PublicURL = u
	}

	if c.VirusScannerURL != "" {
		if _, err := virusscan.Parse(c.VirusScannerURL); err != nil {
			l.fail("VIRUS_SCANNER_URL", err)
		}
	}
	if c.VirusScannerTimeout <= 0 {
		l.fail("VIRUS_SCANNER_TIMEOUT", errors.New("must be positive"))
	}
	if c.VirusScannerMaxFileMiB <= 0 {
		l.fail("VIRUS_SCANNER_MAX_FILE_MIB", errors.New("must be positive"))
	}
	if c.VirusScannerMaxScanMiB < c.VirusScannerMaxFileMiB {
		l.fail("VIRUS_SCANNER_MAX_SCAN_MIB", errors.New("must be at least VIRUS_SCANNER_MAX_FILE_MIB"))
	}
	if c.CollaboraURL != "" && c.OfficeURL != "" {
		l.fail("OFFICE_URL", errors.New("and KENWERK_COLLABORA_URL are both set: choose one program for office files"))
	}

	if address := l.str("DRAWING_URL", ""); address != "" {
		drawing, err := ParseDrawingURL(address, c.PublicURL)
		if err != nil {
			l.fail("DRAWING_URL", err)
		}
		c.DrawingURL = drawing
	}
	l.officeEditor(&c)
	c.WOPIURL = l.engineCallsAt()

	switch lvl := strings.ToLower(l.str("LOG_LEVEL", "info")); lvl {
	case "debug":
		c.LogLevel = slog.LevelDebug
	case "info":
		c.LogLevel = slog.LevelInfo
	case "warn":
		c.LogLevel = slog.LevelWarn
	case "error":
		c.LogLevel = slog.LevelError
	default:
		l.fail("LOG_LEVEL", fmt.Errorf("must be debug, info, warn or error, got %q", lvl))
	}

	for _, s := range strings.Split(l.str("TRUSTED_PROXIES", ""), ",") {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		p, err := netip.ParsePrefix(s)
		if err != nil {
			l.fail("TRUSTED_PROXIES", fmt.Errorf("%q is not a CIDR range: %w", s, err))
			continue
		}
		c.TrustedProxies = append(c.TrustedProxies, p.Masked())
	}
	return c
}

type loader struct {
	lookup   LookupFunc
	file     *configFile // nil = no configuration file
	errs     []error
	asked    map[string]bool   // every setting load asked for, and its _FILE variant
	origins  map[string]origin // where the value of each setting came from
	settings []Setting         // in the order load asked, for the report
}

// origin is where the value of a setting came from.
type origin struct {
	source   string // sourceDefault, sourceFile or sourceEnvironment
	line     int    // the line in the configuration file, when it came from there
	overruns bool   // the environment set it and the file did too
}

const (
	sourceDefault     = "default"
	sourceFile        = "file"
	sourceEnvironment = "environment"
)

func (l *loader) fail(key string, err error) {
	if o := l.origins[key]; o.source == sourceFile {
		// The variable name says which setting, the line where to look in the file.
		l.errs = append(l.errs, fmt.Errorf("%s%s (config file line %d): %w", prefix, key, o.line, err))
		return
	}
	l.errs = append(l.errs, fmt.Errorf("%s%s: %w", prefix, key, err))
}

// raw returns the value of a setting: from the environment, KEY or the file named by
// KEY_FILE, or else from the configuration file, key or key_file.
func (l *loader) raw(key string) (string, bool) {
	l.asked[key], l.asked[key+"_FILE"] = true, true
	v, ok := l.lookup(prefix + key)
	f, fok := l.lookup(prefix + key + "_FILE")
	if ok && fok {
		l.fail(key, errors.New("set either the variable or its _FILE variant, not both"))
		return "", false
	}
	// An empty variable has always meant the default, and Compose passes most settings as
	// one, so it leaves the file in effect.
	if (ok && v != "") || fok {
		l.origins[key] = origin{source: sourceEnvironment, overruns: l.fileHas(key)}
		if fok {
			return l.readSecret(key, f)
		}
		return v, ok
	}
	if l.file == nil {
		return "", false
	}
	e, has := l.file.entries[key]
	ef, hasFile := l.file.entries[key+"_FILE"]
	switch {
	case has && hasFile:
		l.origins[key] = origin{source: sourceFile, line: ef.line}
		l.fail(key, fmt.Errorf("set either %s or %s in the config file, not both", e.key, ef.key))
		return "", false
	case hasFile:
		l.origins[key] = origin{source: sourceFile, line: ef.line}
		if ef.text == "" {
			return "", false
		}
		return l.readSecret(key, ef.text)
	case has:
		l.origins[key] = origin{source: sourceFile, line: e.line}
		return e.text, true
	}
	return "", false
}

// fileHas reports whether the configuration file sets key, directly or through key_file.
func (l *loader) fileHas(key string) bool {
	if l.file == nil {
		return false
	}
	_, has := l.file.entries[key]
	_, hasFile := l.file.entries[key+"_FILE"]
	return has || hasFile
}

// readSecret reads the value of a setting from the file at path.
func (l *loader) readSecret(key, path string) (string, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		l.fail(key+"_FILE", err)
		return "", false
	}
	return strings.TrimRight(string(b), "\r\n"), true
}

// note keeps the value in effect of a setting for the report.
func (l *loader) note(key, value string) {
	o, ok := l.origins[key]
	if !ok {
		o.source = sourceDefault
	}
	l.settings = append(l.settings, Setting{Name: key, Value: shown(key, value), Source: o.describe()})
}

func (l *loader) str(key, def string) string {
	v, ok := l.raw(key)
	if !ok || v == "" {
		v = def
		delete(l.origins, key) // an empty value means the default, wherever it was written
	}
	l.note(key, v)
	return v
}

func (l *loader) boolean(key string, def bool) bool {
	b := def
	if v, ok := l.raw(key); ok && v != "" {
		parsed, err := strconv.ParseBool(v)
		if err != nil {
			l.fail(key, fmt.Errorf("must be true or false, got %q", v))
		} else {
			b = parsed
		}
	} else {
		delete(l.origins, key)
	}
	l.note(key, strconv.FormatBool(b))
	return b
}

func (l *loader) integer(key string, def int) int {
	n := def
	if v, ok := l.raw(key); ok && v != "" {
		parsed, err := strconv.Atoi(v)
		if err != nil {
			l.fail(key, fmt.Errorf("must be a number, got %q", v))
		} else {
			n = parsed
		}
	} else {
		delete(l.origins, key)
	}
	l.note(key, strconv.Itoa(n))
	return n
}

// positive reads a number that must be at least one.
func (l *loader) positive(key string, def int) int {
	n := l.integer(key, def)
	if n < 1 {
		l.fail(key, fmt.Errorf("must be at least 1, got %d", n))
		return def
	}
	return n
}

func (l *loader) duration(key string, def time.Duration) time.Duration {
	d := def
	if v, ok := l.raw(key); ok && v != "" {
		parsed, err := time.ParseDuration(v)
		if err != nil {
			l.fail(key, fmt.Errorf("must be a duration like 30s or 8h, got %q", v))
		} else {
			d = parsed
		}
	} else {
		delete(l.origins, key)
	}
	l.note(key, d.String())
	return d
}

// defaultVirusScannerTimeout leaves a scanner two minutes for one file: clamd reads a file of the
// default upload limit, 100 MiB, in seconds, and a large archive in well under a minute.
const defaultVirusScannerTimeout = 2 * time.Minute

// The limits of one file for the virus scanner are clamd's own defaults (MaxFileSize and
// StreamMaxLength 100M, MaxScanSize 400M), which compose.yaml and the Helm chart give clamd.
const (
	defaultVirusScannerMaxFileMiB = 100
	defaultVirusScannerMaxScanMiB = 400
)

// defaultTracingSample keeps one new trace in ten (spec 048 D5).
const defaultTracingSample = 0.1

// fraction reads a share from 0 to 1. Anything else is a typing mistake and refuses the start.
func (l *loader) fraction(key string, def float64) float64 {
	f := def
	if v, ok := l.raw(key); ok && v != "" {
		parsed, err := strconv.ParseFloat(v, 64)
		// Written so NaN fails too: every comparison with it is false.
		if err != nil || !(parsed >= 0 && parsed <= 1) {
			l.fail(key, fmt.Errorf("must be a number from 0 to 1, such as 0.1, got %q", v))
		} else {
			f = parsed
		}
	} else {
		delete(l.origins, key)
	}
	l.note(key, strconv.FormatFloat(f, 'g', -1, 64))
	return f
}

// defaultContractGrace leaves a working day to notice a bad upgrade and roll it back
// before a contract migration removes what the previous release needs (spec 048 D1).
const defaultContractGrace = 24 * time.Hour

// notNegative reads a duration that may be zero but not below.
func (l *loader) notNegative(key string, def time.Duration) time.Duration {
	d := l.duration(key, def)
	if d < 0 {
		l.fail(key, fmt.Errorf("must not be negative, got %v", d))
		return def
	}
	return d
}

// defaultUpgradeBackupMaxAge is how old the last backup may be before an upgrade, unless the
// operator says otherwise (ADR-040).
const defaultUpgradeBackupMaxAge = 24 * time.Hour

// shortestUpgradeBackupMaxAge is the shortest age allowed: the age counts from the time a backup
// was noted, and a backup of a real database takes minutes, so a shorter age could not be met even
// by a backup made at once before the upgrade. time.Duration prints it as "5m0s".
const shortestUpgradeBackupMaxAge = 5 * time.Minute

// backupOff is the value that switches the backup check before an upgrade off on purpose.
const backupOff = "off"

// backupAge reads the backup age for an upgrade: a positive duration, or "off", which
// gives zero. A zero or negative duration is refused rather than read as "off", so the
// check is never switched off by a typing mistake.
func (l *loader) backupAge(key string) time.Duration {
	v, ok := l.raw(key)
	if !ok || v == "" {
		delete(l.origins, key)
		l.note(key, defaultUpgradeBackupMaxAge.String())
		return defaultUpgradeBackupMaxAge
	}
	if strings.EqualFold(strings.TrimSpace(v), backupOff) {
		l.note(key, backupOff)
		return 0
	}
	d, err := time.ParseDuration(v)
	switch {
	case err != nil || d <= 0:
		l.fail(key, fmt.Errorf("must be a positive duration like 24h, or %s to upgrade without a recent backup, got %q", backupOff, v))
		d = defaultUpgradeBackupMaxAge
	case d < shortestUpgradeBackupMaxAge:
		l.fail(key, fmt.Errorf("must be at least %s, because a backup takes longer than a shorter age allows, or %s to upgrade without a recent backup, got %q",
			shortestUpgradeBackupMaxAge, backupOff, v))
		d = defaultUpgradeBackupMaxAge
	}
	l.note(key, d.String())
	return d
}

// ParseDrawingURL checks the address of the drawing service. A frame on our own origin
// would reach our session, so the service must live on another one (SEC-521). The
// administration checks an address with it too (spec 101).
func ParseDrawingURL(address string, public *url.URL) (*url.URL, error) {
	u, err := parsePlainOrigin(address)
	if err != nil {
		return nil, errors.New("must look like https://draw.example.com (no path, query or credentials)")
	}
	if public != nil && strings.EqualFold(u.Scheme, public.Scheme) && u.Host == WithoutUsualPort(u.Scheme, public.Host) {
		return nil, errors.New("must be another origin than PUBLIC_URL")
	}
	return u, nil
}
