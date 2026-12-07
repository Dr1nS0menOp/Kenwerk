// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// startHelper runs the start script of the helper image with role, in place of Gotenberg a
// script that prints the flags it was given, and returns what it printed and whether it started.
func startHelper(t *testing.T, role string) (string, bool) {
	t.Helper()
	bin := t.TempDir()
	fake := "#!/bin/sh\nprintf '%s\\n' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "gotenberg"), []byte(fake), 0o755); err != nil { //nolint:gosec // G306: the stand-in must be executable
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "../../deploy/pdf/start.sh")
	cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin"}
	if role != "" {
		cmd.Env = append(cmd.Env, "KENWERK_HELPER_ROLE="+role)
	}
	out, err := cmd.CombinedOutput()
	return string(out), err == nil
}

// One image, two halves that never meet (SEC-513, spec 115, D4): the export half turns
// LibreOffice off, the office half turns Chromium off, and a role it does not know stops it.
func TestTheHelperImageStartsAsOneHalfOnly(t *testing.T) {
	if out, started := startHelper(t, "both"); started || !strings.Contains(out, "KENWERK_HELPER_ROLE") {
		t.Fatalf("an unknown role started the helper: %s", out)
	}
	for role, want := range map[string]struct{ off, on string }{
		"":       {"--libreoffice-disable-routes", "--chromium-disable-routes"},
		"export": {"--libreoffice-disable-routes", "--chromium-disable-routes"},
		"office": {"--chromium-disable-routes", "--libreoffice-disable-routes"},
	} {
		out, started := startHelper(t, role)
		flags := strings.Split(strings.TrimSpace(out), "\n")
		if !started || !slices.Contains(flags, want.off) || slices.Contains(flags, want.on) {
			t.Errorf("role %q: started %v with %v", role, started, flags)
		}
	}
}

// clamd gets the limits of one file that the server checks, from the same settings, so a file
// the server sends is one clamd reads whole (spec 111, D18).
func TestClamdGetsTheLimitsOfTheServer(t *testing.T) {
	raw, err := os.ReadFile("../../compose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	clamd := regexp.MustCompile(`(?m)^  clamd:\n(?:(?:    .*|)\n)*`).FindString(text)
	for _, want := range []string{
		"CLAMD_CONF_StreamMaxLength: ${KENWERK_VIRUS_SCANNER_MAX_FILE_MIB:-100}M\n",
		"CLAMD_CONF_MaxFileSize: ${KENWERK_VIRUS_SCANNER_MAX_FILE_MIB:-100}M\n",
		"CLAMD_CONF_MaxScanSize: ${KENWERK_VIRUS_SCANNER_MAX_SCAN_MIB:-400}M\n",
		`CLAMD_CONF_AlertExceedsMax: "yes"` + "\n",
	} {
		if !strings.Contains(clamd, want) {
			t.Errorf("clamd lacks %q:\n%s", want, clamd)
		}
	}
	for _, want := range []string{"KENWERK_VIRUS_SCANNER_MAX_FILE_MIB: ${KENWERK_VIRUS_SCANNER_MAX_FILE_MIB:-}\n",
		"KENWERK_VIRUS_SCANNER_MAX_SCAN_MIB: ${KENWERK_VIRUS_SCANNER_MAX_SCAN_MIB:-}\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("the server lacks %q", want)
		}
	}
}

// clamd reads hostile files, so like the other helpers it sits on an internal network of its
// own that only the app shares: no database, no internet (spec 111, spec 115, D3).
func TestClamdReachesOnlyTheApp(t *testing.T) {
	raw, err := os.ReadFile("../../compose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	clamd := regexp.MustCompile(`(?m)^  clamd:\n(?:(?:    .*|)\n)*`).FindString(text)
	if !strings.Contains(clamd, "    networks: [clamd]\n") {
		t.Errorf("clamd is not on its own network:\n%s", clamd)
	}
	if !regexp.MustCompile(`(?m)^networks:\n(?:  .*\n)*  clamd:\n    internal: true$`).MatchString(text) {
		t.Error("the network of clamd must be internal")
	}
	sharing := regexp.MustCompile(`(?m)^    networks: \[(?:.*, )?clamd(?:, .*)?\]$`).FindAllStringIndex(text, -1)
	if len(sharing) != 2 {
		t.Errorf("%d services share the network of clamd, want clamd and the app", len(sharing))
	}
}

// The PDF helper reads hostile files, so its image starts it with only what Kenwerk calls,
// and compose.yaml runs that image read-only and without rights (ARC-085, ARC-094).
func TestThePDFHelperStartsLockedDown(t *testing.T) {
	start, err := os.ReadFile("../../deploy/pdf/start.sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, flag := range []string{
		"--api-disable-download-from", "--chromium-deny-private-ips", "--chromium-deny-public-ips",
		"--chromium-disable-javascript", "--libreoffice-deny-private-ips", "--libreoffice-deny-public-ips",
		"--pdf-disable-routes", "--pdf-disable-stages", "--webhook-disable",
	} {
		if !regexp.MustCompile(`(?m)^  ` + regexp.QuoteMeta(flag) + ` \\$`).Match(start) {
			t.Errorf("the helper starts without %s", flag)
		}
	}
	if strings.Contains(string(start), "--libreoffice-enable-macros") {
		t.Error("the helper runs the macros of files")
	}
	raw, err := os.ReadFile("../../compose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	pdf := regexp.MustCompile(`(?m)^  pdf:\n(?:(?:    .*|\s*)\n)*`).FindString(string(raw))
	for _, want := range []string{"    build: ./deploy/pdf\n", "    read_only: true\n", "    cap_drop: [ALL]\n",
		`    security_opt: ["no-new-privileges:true"]` + "\n", "GOTENBERG_API_BASIC_AUTH_PASSWORD: ${KENWERK_PDF_PASSWORD:-}"} {
		if !strings.Contains(pdf, want) {
			t.Errorf("the pdf service lacks %q:\n%s", want, pdf)
		}
	}
	for _, own := range []string{"    entrypoint:", "    command:"} {
		if strings.Contains(pdf, own) {
			t.Errorf("the pdf service replaces the start of its image with %q", own)
		}
	}
}

// The server holds only the application role; the backup service alone holds the owner of
// the tables, and migrates (spec 070).
func TestOnlyTheBackupServiceHoldsTheOwnerOfTheTables(t *testing.T) {
	raw, err := os.ReadFile("../../compose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	service := func(name string) string {
		found := regexp.MustCompile(`(?m)^  ` + name + `:\n(?:(?:    .*|\s*)\n)*`).FindString(string(raw))
		if found == "" {
			t.Fatalf("no service %s", name)
		}
		return found
	}
	server, backup := service("kenwerk"), service("backup")
	if strings.Contains(server, "migrate_database_url") || strings.Contains(server, "MIGRATE_DATABASE_URL") {
		t.Errorf("the server holds the owner of the tables:\n%s", server)
	}
	if !strings.Contains(server, `KENWERK_MIGRATE_ON_START: "false"`) {
		t.Error("the server would try to migrate as the application role")
	}
	if !strings.Contains(backup, "migrate_database_url") {
		t.Error("the backup service cannot migrate")
	}
}

// The app speaks plain http, so by default only a proxy on the same machine reaches it (SEC-627).
func TestEveryPublishedPortListensOnThisMachineByDefault(t *testing.T) {
	raw, err := os.ReadFile("../../compose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	ports := regexp.MustCompile(`(?m)^    ports: \[(.*)\]$`).FindAllStringSubmatch(string(raw), -1)
	if len(ports) == 0 {
		t.Fatal("no published port found")
	}
	for _, p := range ports {
		if !strings.HasPrefix(p[1], `"${KENWERK_BIND:-127.0.0.1}:`) {
			t.Errorf("a port listens on every address by default: %s", p[1])
		}
	}
}
