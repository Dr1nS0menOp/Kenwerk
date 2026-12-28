// SPDX-License-Identifier: Apache-2.0

package config

import (
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func env(m map[string]string) LookupFunc {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

func TestDefaults(t *testing.T) {
	c, err := Load(env(map[string]string{"KENWERK_DATABASE_URL": "postgres://x"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.Role != RoleAll || !c.Role.RunsAPI() || !c.Role.RunsWorker() {
		t.Errorf("role = %q", c.Role)
	}
	if c.HTTPAddr != ":8080" || !c.MigrateOnStart || c.SessionIdleTimeout != 8*time.Hour {
		t.Errorf("unexpected defaults: %+v", c)
	}
	if c.SecureCookies() {
		t.Error("http public URL must not use secure cookies")
	}
	if c.PublicOrigin() != "http://localhost:8080" {
		t.Errorf("origin = %q", c.PublicOrigin())
	}
}

// The listener of the office engine is for one network (spec 126, D27): an address that opens it on
// every network of the machine stops the start.
func TestTheListenerOfTheOfficeEngineNamesOneAddress(t *testing.T) {
	load := func(address string) (Config, error) {
		return Load(env(map[string]string{"KENWERK_DATABASE_URL": "postgres://x", "KENWERK_WOPI_ADDR": address}))
	}
	if c, err := load(""); err != nil || c.WOPIAddr != "127.0.0.1:8081" {
		t.Fatalf("by default it listens on %q, %v", c.WOPIAddr, err)
	}
	for _, address := range []string{"172.30.0.2:8081", "[fd00::2]:8081", "kenwerk.engine:8081"} {
		if c, err := load(address); err != nil || c.WOPIAddr != address {
			t.Errorf("%q: %q, %v", address, c.WOPIAddr, err)
		}
	}
	for _, address := range []string{":8081", "0.0.0.0:8081", "[::]:8081", "[::ffff:0.0.0.0]:8081", "[::%lo]:8081", "[::%1]:8081", "127.0.0.1", "127.0.0.1:", "8081"} {
		if _, err := load(address); err == nil || !strings.Contains(err.Error(), "WOPI_ADDR") {
			t.Errorf("%q was taken: %v", address, err)
		}
	}
}

// A session ends 8 hours after it started, however busy (spec 117, D16). An operator who set
// only a longer idle time keeps a server that starts, with that time as the absolute limit too;
// one who set both the wrong way round is told.
func TestASessionEndsEightHoursAfterItStartedUnlessTheOperatorSaysOtherwise(t *testing.T) {
	load := func(vars map[string]string) (Config, error) {
		vars["KENWERK_DATABASE_URL"] = "postgres://x"
		return Load(env(vars))
	}
	c, err := load(map[string]string{})
	if err != nil || c.SessionMaxAge != 8*time.Hour {
		t.Fatalf("default absolute limit: %v %v", c.SessionMaxAge, err)
	}
	c, err = load(map[string]string{"KENWERK_SESSION_IDLE_TIMEOUT": "24h"})
	if err != nil || c.SessionMaxAge != 24*time.Hour {
		t.Fatalf("an idle time longer than the default limit: %v %v", c.SessionMaxAge, err)
	}
	if _, err := load(map[string]string{"KENWERK_SESSION_IDLE_TIMEOUT": "24h", "KENWERK_SESSION_MAX_AGE": "12h"}); err == nil {
		t.Fatal("an idle time longer than the absolute limit the operator set was taken")
	}
}

// Single sign-on makes no account until an operator says so, and then only for an address
// the provider verified, unless the operator says that too.
func TestSingleSignOnMakesNoAccountsByDefault(t *testing.T) {
	c, err := Load(env(map[string]string{"KENWERK_DATABASE_URL": "postgres://x"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.OIDC.AutoCreate || c.OIDC.AllowUnverifiedEmail {
		t.Fatalf("defaults: %+v", c.OIDC)
	}
	c, err = Load(env(map[string]string{"KENWERK_DATABASE_URL": "postgres://x",
		"KENWERK_OIDC_AUTO_CREATE": "true", "KENWERK_OIDC_ALLOW_UNVERIFIED_EMAIL": "true"}))
	if err != nil {
		t.Fatal(err)
	}
	if !c.OIDC.AutoCreate || !c.OIDC.AllowUnverifiedEmail {
		t.Fatalf("switched on: %+v", c.OIDC)
	}
}

func TestFileVariant(t *testing.T) {
	p := filepath.Join(t.TempDir(), "db")
	if err := os.WriteFile(p, []byte("postgres://from-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(env(map[string]string{"KENWERK_DATABASE_URL_FILE": p}))
	if err != nil {
		t.Fatal(err)
	}
	if c.DatabaseURL != "postgres://from-file" {
		t.Errorf("DatabaseURL = %q", c.DatabaseURL)
	}
}

func TestBothVariantsIsAnError(t *testing.T) {
	_, err := Load(env(map[string]string{
		"KENWERK_DATABASE_URL":      "a",
		"KENWERK_DATABASE_URL_FILE": "/nonexistent",
	}))
	if err == nil || !strings.Contains(err.Error(), "not both") {
		t.Fatalf("want 'not both' error, got %v", err)
	}
}

func TestErrorsAreCollected(t *testing.T) {
	_, err := Load(env(map[string]string{
		"KENWERK_ROLE":            "api", // also requires NATS_URL
		"KENWERK_PUBLIC_URL":      "https://wiki.example.com/sub/path",
		"KENWERK_LOG_LEVEL":       "loud",
		"KENWERK_TRUSTED_PROXIES": "10.0.0.0/8, nonsense",
	}))
	if err == nil {
		t.Fatal("expected errors")
	}
	for _, want := range []string{"DATABASE_URL", "NATS_URL", "PUBLIC_URL", "LOG_LEVEL", "TRUSTED_PROXIES"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error does not mention %s: %v", want, err)
		}
	}
}

// ADR-040: an upgrade asks for a backup of at most 24 hours unless the operator switches
// the check off on purpose with "off". Zero or a negative age is a mistake, not "off".
func TestTheBackupAgeForAnUpgradeIsADayByDefaultAndOffOnlyOnPurpose(t *testing.T) {
	c, err := Load(env(map[string]string{"KENWERK_DATABASE_URL": "postgres://x"}))
	if err != nil || c.UpgradeBackupMaxAge != 24*time.Hour {
		t.Fatalf("default %v, err %v", c.UpgradeBackupMaxAge, err)
	}
	c, err = Load(env(map[string]string{"KENWERK_DATABASE_URL": "postgres://x", "KENWERK_UPGRADE_BACKUP_MAX_AGE": "26h"}))
	if err != nil || c.UpgradeBackupMaxAge != 26*time.Hour {
		t.Fatalf("set %v, err %v", c.UpgradeBackupMaxAge, err)
	}
	c, err = Load(env(map[string]string{"KENWERK_DATABASE_URL": "postgres://x", "KENWERK_UPGRADE_BACKUP_MAX_AGE": "off"}))
	if err != nil || c.UpgradeBackupMaxAge != 0 {
		t.Fatalf("off %v, err %v", c.UpgradeBackupMaxAge, err)
	}
	for _, bad := range []string{"-1h", "0", "0s", "never", "yes"} {
		_, err = Load(env(map[string]string{"KENWERK_DATABASE_URL": "postgres://x", "KENWERK_UPGRADE_BACKUP_MAX_AGE": bad}))
		// An age that is no duration above zero is refused as such, not as one that is too short.
		if err == nil || !strings.Contains(err.Error(), "UPGRADE_BACKUP_MAX_AGE") || !strings.Contains(err.Error(), "off") ||
			!strings.Contains(err.Error(), "positive duration") {
			t.Fatalf("%q: want a refusal that names off and a positive duration, got %v", bad, err)
		}
	}
}

// A backup age shorter than a backup takes can never be met: the worker would back up round after
// round and the upgrade would still wait. Such an age is a mistake and is refused at the start; the
// shortest one allowed is five minutes.
func TestABackupAgeForAnUpgradeShorterThanABackupTakesIsRefused(t *testing.T) {
	for _, tooShort := range []string{"1s", "30s", "4m59s"} {
		_, err := Load(env(map[string]string{"KENWERK_DATABASE_URL": "postgres://x", "KENWERK_UPGRADE_BACKUP_MAX_AGE": tooShort}))
		if err == nil || !strings.Contains(err.Error(), "UPGRADE_BACKUP_MAX_AGE") || !strings.Contains(err.Error(), "5m") {
			t.Errorf("%q: want a refusal that names the setting and the shortest age, got %v", tooShort, err)
		}
	}
	c, err := Load(env(map[string]string{"KENWERK_DATABASE_URL": "postgres://x", "KENWERK_UPGRADE_BACKUP_MAX_AGE": "5m"}))
	if err != nil || c.UpgradeBackupMaxAge != 5*time.Minute {
		t.Fatalf("five minutes: %v, err %v", c.UpgradeBackupMaxAge, err)
	}
}

// Spec 048 D1: a contract migration waits a day by default, so a problem found the next
// working day can still be rolled back. Zero is for a test installation; negative is a mistake.
func TestContractMigrationsWaitADayByDefault(t *testing.T) {
	for _, bad := range []string{"-1h", "soon"} {
		_, err := Load(env(map[string]string{"KENWERK_DATABASE_URL": "postgres://x", "KENWERK_CONTRACT_GRACE": bad}))
		if err == nil || !strings.Contains(err.Error(), "CONTRACT_GRACE") {
			t.Fatalf("%q: want a refusal, got %v", bad, err)
		}
	}
	c, err := Load(env(map[string]string{"KENWERK_DATABASE_URL": "postgres://x"}))
	if err != nil || c.ContractGrace != 24*time.Hour {
		t.Fatalf("default %v, err %v", c.ContractGrace, err)
	}
	c, err = Load(env(map[string]string{"KENWERK_DATABASE_URL": "postgres://x", "KENWERK_CONTRACT_GRACE": "0s"}))
	if err != nil || c.ContractGrace != 0 {
		t.Fatalf("zero %v, err %v", c.ContractGrace, err)
	}
}

// Spec 060 D1: tracing is off unless switched on, keeps one new trace in ten, and a share
// outside 0 to 1 is a typing mistake that refuses the start.
func TestTracingIsOffByDefaultAndItsShareIsFromZeroToOne(t *testing.T) {
	for _, bad := range []string{"1.5", "-0.1", "NaN", "Inf", "ten", "10%"} {
		_, err := Load(env(map[string]string{"KENWERK_DATABASE_URL": "postgres://x", "KENWERK_TRACING_SAMPLE": bad}))
		if err == nil || !strings.Contains(err.Error(), "TRACING_SAMPLE") {
			t.Fatalf("%q: want a refusal, got %v", bad, err)
		}
	}
	if _, err := Load(env(map[string]string{"KENWERK_DATABASE_URL": "postgres://x", "KENWERK_TRACING": "sometimes"})); err == nil {
		t.Fatal("a switch that is not true or false was taken")
	}
	c, err := Load(env(map[string]string{"KENWERK_DATABASE_URL": "postgres://x"}))
	if err != nil || c.Tracing || c.TracingSample != 0.1 {
		t.Fatalf("default on=%v share=%v, err %v", c.Tracing, c.TracingSample, err)
	}
	for value, want := range map[string]float64{"0": 0, "1": 1, "0.25": 0.25} {
		c, err := Load(env(map[string]string{"KENWERK_DATABASE_URL": "postgres://x",
			"KENWERK_TRACING": "true", "KENWERK_TRACING_SAMPLE": value}))
		if err != nil || !c.Tracing || c.TracingSample != want {
			t.Fatalf("%q: on=%v share=%v, err %v", value, c.Tracing, c.TracingSample, err)
		}
	}
}

// Spec 111 D18: the limits of one file for the virus scanner are clamd's defaults, and limits
// that cannot hold a file are a typing mistake that refuses the start.
func TestTheVirusScannerLimitsDefaultToClamdsAndMustHoldAFile(t *testing.T) {
	c, err := Load(env(map[string]string{"KENWERK_DATABASE_URL": "postgres://x"}))
	if err != nil || c.VirusScannerMaxFileMiB != 100 || c.VirusScannerMaxScanMiB != 400 {
		t.Fatalf("defaults %d and %d, err %v", c.VirusScannerMaxFileMiB, c.VirusScannerMaxScanMiB, err)
	}
	for _, bad := range []map[string]string{
		{"KENWERK_VIRUS_SCANNER_MAX_FILE_MIB": "0"},
		{"KENWERK_VIRUS_SCANNER_MAX_FILE_MIB": "-5"},
		{"KENWERK_VIRUS_SCANNER_MAX_FILE_MIB": "500"},
		{"KENWERK_VIRUS_SCANNER_MAX_SCAN_MIB": "50"},
		{"KENWERK_VIRUS_SCANNER_MAX_SCAN_MIB": "a lot"},
	} {
		bad["KENWERK_DATABASE_URL"] = "postgres://x"
		if _, err := Load(env(bad)); err == nil || !strings.Contains(err.Error(), "VIRUS_SCANNER_MAX_") {
			t.Errorf("%v: want a refusal, got %v", bad, err)
		}
	}
}

func TestHTTPSAndProxies(t *testing.T) {
	c, err := Load(env(map[string]string{
		"KENWERK_DATABASE_URL":    "postgres://x",
		"KENWERK_PUBLIC_URL":      "https://wiki.example.com",
		"KENWERK_TRUSTED_PROXIES": "10.1.2.3/8,::1/128",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if !c.SecureCookies() {
		t.Error("https must use secure cookies")
	}
	if len(c.TrustedProxies) != 2 || c.TrustedProxies[0].String() != "10.0.0.0/8" {
		t.Errorf("proxies = %v", c.TrustedProxies)
	}
}

// Cookies and HSTS follow the public address, so a plain address that others reach must be
// said out loud (SEC-257). On this machine alone, plain http is how people try it out.
func TestAPlainAddressIsWeakOnlyWhenOthersReachIt(t *testing.T) {
	for address, weak := range map[string]bool{
		"http://wiki.example.com":  true,
		"http://wiki.lan:8080":     true,
		"https://wiki.example.com": false,
		"http://localhost:8080":    false,
		"http://LocalHost:8080":    false,
	} {
		c, err := Load(env(map[string]string{"KENWERK_DATABASE_URL": "postgres://x", "KENWERK_PUBLIC_URL": address}))
		if err != nil {
			t.Fatalf("%s: %v", address, err)
		}
		if got := c.PlainToOthers(); got != weak {
			t.Errorf("%s: plain to others = %v, want %v", address, got, weak)
		}
	}
}

// An IP address cannot carry passkeys, which a browser binds to a name. Refused here, it
// is one clear message at the start instead of a loop of restarts (spec 050).
func TestAnIPAddressIsRefusedAsThePublicAddress(t *testing.T) {
	for _, address := range []string{"http://192.0.2.10:8080", "https://192.0.2.10", "http://127.0.0.1:8080", "http://[::1]:8080", "http://[2001:db8::1]"} {
		_, err := Load(env(map[string]string{"KENWERK_DATABASE_URL": "postgres://x", "KENWERK_PUBLIC_URL": address}))
		if err == nil || !strings.Contains(err.Error(), "host name") {
			t.Errorf("%s: got %v, want a refusal that asks for a host name", address, err)
		}
	}
}

// One installation has one office converter (spec 115, D4): Collabora or the office helper,
// each read with its own setting, and both together refuse the start.
func TestOneInstallationHasOneOfficeConverter(t *testing.T) {
	load := func(extra map[string]string) (Config, error) {
		values := map[string]string{"KENWERK_DATABASE_URL": "postgres://x", "KENWERK_PUBLIC_URL": "https://wiki.example.com"}
		maps.Copy(values, extra)
		return Load(env(values))
	}
	_, err := load(map[string]string{"KENWERK_COLLABORA_URL": "http://collabora:9980", "KENWERK_OFFICE_URL": "http://office:3000"})
	if err == nil || !strings.Contains(err.Error(), "OFFICE_URL") {
		t.Fatalf("both converters must refuse the start, got %v", err)
	}
	c, err := load(map[string]string{"KENWERK_OFFICE_URL": "http://office:3000", "KENWERK_OFFICE_PASSWORD": "pw"})
	if err != nil || c.OfficeURL != "http://office:3000" || c.OfficePassword != "pw" || c.CollaboraURL != "" {
		t.Fatalf("the office helper: %+v %v", c, err)
	}
	if c, err = load(map[string]string{"KENWERK_COLLABORA_URL": "http://collabora:9980"}); err != nil || c.CollaboraURL == "" || c.OfficeURL != "" {
		t.Fatalf("Collabora: %+v %v", c, err)
	}
}

func loadAI(key, address string) (Config, error) {
	return Load(env(map[string]string{"KENWERK_DATABASE_URL": "postgres://x", "KENWERK_PUBLIC_URL": "https://wiki.example.com",
		"KENWERK_AI_KEY": key, "KENWERK_AI_ADDRESS": address}))
}

func TestAKeyOfTheAINeedsTheServerItBelongsTo(t *testing.T) {
	if _, err := loadAI("k", ""); err == nil || !strings.Contains(err.Error(), "AI_ADDRESS") {
		t.Fatalf("a key without an address must refuse the start, got %v", err)
	}
	for _, address := range []string{"ai.example.com/v1", "ftp://ai.example.com", "https://", "https://me:hidden@ai.example.com",
		"https://ai.example.com?q=hidden", "https://ai.example.com#hidden", "https://ai.example.com:hidden"} {
		_, err := loadAI("k", address)
		if err == nil || !strings.Contains(err.Error(), "AI_ADDRESS") || strings.Contains(err.Error(), "hidden") {
			t.Errorf("%s: got %v", address, err)
		}
	}
}

func TestAnAddressOfTheAIIsReadWithAndWithoutItsKey(t *testing.T) {
	for key, address := range map[string]string{"k": "https://ai.example.com/v1", "": ""} {
		if c, err := loadAI(key, address); err != nil || c.AIKey != key || c.AIAddress != address {
			t.Errorf("key %q and address %q: %+v %v", key, address, c, err)
		}
	}
	if _, err := loadAI("", "https://ai.example.com/v1"); err != nil {
		t.Errorf("an address alone does nothing and refuses nothing, got %v", err)
	}
}

func TestTheDrawingServiceIsOptionalAndNeverOurOwnOrigin(t *testing.T) {
	load := func(address string) (Config, error) {
		return Load(env(map[string]string{
			"KENWERK_DATABASE_URL": "postgres://x",
			"KENWERK_PUBLIC_URL":   "https://wiki.example.com",
			"KENWERK_DRAWING_URL":  address,
		}))
	}
	c, err := load("")
	if err != nil || c.DrawingOrigin() != "" {
		t.Fatalf("off by default: %q %v", c.DrawingOrigin(), err)
	}
	c, err = load("https://draw.example.com")
	if err != nil || c.DrawingOrigin() != "https://draw.example.com" {
		t.Fatalf("own address: %q %v", c.DrawingOrigin(), err)
	}
	for _, bad := range []string{"https://wiki.example.com", "HTTPS://WIKI.example.com", "ftp://draw.example.com",
		"https://draw.example.com/path", "https://user@draw.example.com", "https://draw.example.com?a=1", "draw.example.com"} {
		if _, err := load(bad); err == nil || !strings.Contains(err.Error(), "DRAWING_URL") {
			t.Errorf("%s: want a DRAWING_URL error, got %v", bad, err)
		}
	}
}

func TestAPlainOriginIsWrittenAsABrowserDoes(t *testing.T) {
	for address, want := range map[string]string{
		"https://Draw.Example.com/":                              "https://draw.example.com",
		"https://draw.example.com:443":                           "https://draw.example.com",
		"http://draw.example.com:80":                             "http://draw.example.com",
		"http://draw.example.com:443":                            "http://draw.example.com:443",
		"http://draw_io:8080":                                    "http://draw_io:8080",
		"http://192.0.2.7:8080":                                  "http://192.0.2.7:8080",
		"https://draw.example.com:65535":                         "https://draw.example.com:65535",
		"https://7.draw2.example":                                "https://7.draw2.example",
		"https://" + strings.Repeat("a.", maxHostLength/2) + "a": "https://" + strings.Repeat("a.", maxHostLength/2) + "a",
		"https://xn--mnchen-3ya.example/":                        "https://xn--mnchen-3ya.example",
	} {
		if got, err := parsePlainOrigin(address); err != nil || got.String() != want {
			t.Errorf("%s: want %s, got %v %v", address, want, got, err)
		}
	}
}

func TestAnAddressThatIsNoPlainOriginIsRefused(t *testing.T) {
	for _, address := range []string{"", "draw.example.com", "//draw.example.com", "ftp://draw.example.com", "https://", "https://:443",
		"https://draw.example.com/path", "https://draw.example.com?", "https://draw.example.com?a=1", "https://draw.example.com#a",
		"https://user:pw@draw.example.com", "https://draw!.example.com", "https://draw.example.com.", "https://-draw.example.com",
		"https://draw.example.com:", "https://draw.example.com:123456", "https://[2001:db8::7]", "https://münchen.example",
		"https://draw.example.com:0", "https://draw.example.com:65536",
		"http://192.0.2", "http://192.0.2.007", "http://3221225991", "http://192.0.2.0x7",
		"https://" + strings.Repeat("a.", maxHostLength/2) + "aa"} {
		if got, err := parsePlainOrigin(address); err == nil {
			t.Errorf("%q was read as %s", address, got)
		}
	}
}

func TestTheUsualPortMakesNoOtherOrigin(t *testing.T) {
	for public, address := range map[string]string{
		"https://wiki.example.com":      "https://wiki.example.com:443",
		"https://wiki.example.com:443":  "https://wiki.example.com",
		"http://wiki.example.com:80":    "http://wiki.example.com",
		"http://wiki.example.com":       "http://wiki.example.com:080",
		"https://wiki.example.com:0443": "https://wiki.example.com",
		"https://wiki.example.com:8443": "https://wiki.example.com:08443",
	} {
		own, err := url.Parse(public)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := ParseDrawingURL(address, own); err == nil {
			t.Errorf("%s beside %s was accepted as %s", address, public, got)
		}
	}
}
