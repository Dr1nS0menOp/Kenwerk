// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// composeService is what the rules of spec 115, D1, read of one service of compose.yaml.
type composeService struct {
	Profiles    []string          `yaml:"profiles"`
	Networks    []string          `yaml:"networks"`
	NetworkMode string            `yaml:"network_mode"`
	Ports       []string          `yaml:"ports"`
	Volumes     []string          `yaml:"volumes"`
	Secrets     []string          `yaml:"secrets"`
	ReadOnly    bool              `yaml:"read_only"`
	Tmpfs       []string          `yaml:"tmpfs"`
	CapDrop     []string          `yaml:"cap_drop"`
	CapAdd      []string          `yaml:"cap_add"`
	SecurityOpt []string          `yaml:"security_opt"`
	User        string            `yaml:"user"`
	MemLimit    string            `yaml:"mem_limit"`
	PidsLimit   int               `yaml:"pids_limit"`
	CPUs        string            `yaml:"cpus"`
	Environment map[string]string `yaml:"environment"`
	// StopGracePeriod is how long Compose waits after SIGTERM before it kills the service.
	StopGracePeriod string `yaml:"stop_grace_period"`
}

// composeFile is compose.yaml as the rules read it.
type composeFile struct {
	Services map[string]composeService `yaml:"services"`
	Networks map[string]struct {
		Internal bool `yaml:"internal"`
		IPAM     struct {
			Config []struct {
				Subnet string `yaml:"subnet"`
			} `yaml:"config"`
		} `yaml:"ipam"`
	} `yaml:"networks"`
}

func readCompose(t *testing.T) composeFile {
	t.Helper()
	raw, err := os.ReadFile("../../compose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var f composeFile
	if err := yaml.Unmarshal(raw, &f); err != nil {
		t.Fatalf("compose.yaml: %v", err)
	}
	return f
}

// optionalServices are the services of compose.yaml behind a profile (spec 115, D1).
func optionalServices(t *testing.T, f composeFile) map[string]composeService {
	t.Helper()
	out := map[string]composeService{}
	for name, s := range f.Services {
		if len(s.Profiles) > 0 {
			out[name] = s
		}
	}
	if len(out) == 0 {
		t.Fatal("compose.yaml has no optional service, so the rules would check nothing")
	}
	return out
}

// ownNetworkExceptions are the services that rule 1 leaves out, each with its reason (spec 115, D10).
var ownNetworkExceptions = map[string]string{
	"clamav-update": "fetches the signatures from their mirror and reaches nothing of Kenwerk",
}

// volumeExceptions are the one volume that rule 2 lets a service mount, each with its reason, so
// the exception is named rather than a hole in the rule (spec 115, D10). The two services of the
// virus scanner (spec 111) share the volume of signatures: the updater writes it, which is its
// job, and the scanner, which reads hostile files, only reads it.
var volumeExceptions = map[string]struct{ mount, reason string }{
	"clamd":         {"clamav:/var/lib/clamav:ro", "reads the signatures, and cannot write them"},
	"clamav-update": {"clamav:/var/lib/clamav", "writes the signatures, which is its job"},
}

// Rules 2 to 6 of spec 115, D1, for every service behind a profile: nothing published or
// mounted but the exceptions above, read-only with a size on each tmpfs, no capabilities,
// limits, and not as root.
func TestEveryOptionalServiceIsKeptApart(t *testing.T) {
	f := readCompose(t)
	for name, s := range optionalServices(t, f) {
		for _, broken := range append(exposure(name, s), privileges(s)...) {
			t.Errorf("%s %s", name, broken)
		}
	}
}

// Of every service that mounts the volume of signatures, only the updater may write it.
func TestOnlyTheUpdaterWritesTheSignatures(t *testing.T) {
	f := readCompose(t)
	for name, s := range f.Services {
		for _, volume := range s.Volumes {
			if !strings.HasPrefix(volume, "clamav:") {
				continue
			}
			if writes := !strings.HasSuffix(volume, ":ro"); writes != (name == "clamav-update") {
				t.Errorf("%s mounts %s: writes %v", name, volume, writes)
			}
		}
	}
}

// Both services of the virus scanner name their user, so no start script of the image can put
// them back to root: the image's clamav user, 100:101.
func TestTheScannerServicesRunAsTheClamavUser(t *testing.T) {
	f := readCompose(t)
	for _, name := range []string{"clamd", "clamav-update"} {
		if got := f.Services[name].User; got != "100:101" {
			t.Errorf("%s runs as %q, not the clamav user 100:101", name, got)
		}
	}
}

// exposure is what of rules 2 and 3 one service breaks: what it shows and what it may write.
func exposure(name string, s composeService) []string {
	var broken []string
	if len(s.Ports) > 0 || s.NetworkMode != "" {
		broken = append(broken, fmt.Sprintf("is reachable from outside its network: ports %v, network_mode %q", s.Ports, s.NetworkMode))
	}
	allowed := []string{}
	if exception, ok := volumeExceptions[name]; ok {
		allowed = append(allowed, exception.mount)
	}
	if !slices.Equal(s.Volumes, allowed) || len(s.Secrets) > 0 {
		broken = append(broken, fmt.Sprintf("mounts volumes %v, which are not %v, or secrets %v", s.Volumes, allowed, s.Secrets))
	}
	if !s.ReadOnly {
		broken = append(broken, "does not run read-only")
	}
	for _, tmpfs := range s.Tmpfs {
		if !strings.Contains(tmpfs, "size=") {
			broken = append(broken, "has a tmpfs without a size: "+tmpfs)
		}
	}
	return broken
}

// privileges is what of rules 4 to 6 one service breaks: its rights and its limits.
func privileges(s composeService) []string {
	var broken []string
	if !slices.Equal(s.CapDrop, []string{"ALL"}) || len(s.CapAdd) > 0 {
		broken = append(broken, fmt.Sprintf("keeps capabilities: drop %v, add %v", s.CapDrop, s.CapAdd))
	}
	if !slices.Contains(s.SecurityOpt, "no-new-privileges:true") {
		broken = append(broken, fmt.Sprintf("may gain privileges: %v", s.SecurityOpt))
	}
	if s.MemLimit == "" || s.PidsLimit <= 0 || s.CPUs == "" {
		broken = append(broken, fmt.Sprintf("has no limit on memory (%q), processes (%d) or CPU (%q)", s.MemLimit, s.PidsLimit, s.CPUs))
	}
	if s.User == "root" || s.User == "0" || strings.HasPrefix(s.User, "0:") {
		broken = append(broken, "runs as root")
	}
	return broken
}

// Rule 1 of spec 115, D1: each optional service is on one internal network of its own, which
// only the app shares, so a helper that a file takes over meets the app and nobody else.
func TestEveryOptionalServiceHasANetworkOfItsOwn(t *testing.T) {
	f := readCompose(t)
	members := map[string][]string{}
	for name, s := range f.Services {
		for _, network := range s.Networks {
			members[network] = append(members[network], name)
		}
	}
	for name, s := range optionalServices(t, f) {
		if _, exempt := ownNetworkExceptions[name]; exempt {
			continue
		}
		if len(s.Networks) != 1 {
			t.Errorf("%s is on networks %v, not on one of its own", name, s.Networks)
			continue
		}
		network := s.Networks[0]
		if !f.Networks[network].Internal {
			t.Errorf("the network %s of %s has a way out", network, name)
		}
		shared := members[network]
		slices.Sort(shared)
		if want := []string{"kenwerk", name}; !slices.Equal(shared, sortedCopy(want)) {
			t.Errorf("the network %s of %s holds %v, not only it and the app", network, name, shared)
		}
	}
}

func sortedCopy(in []string) []string {
	out := slices.Clone(in)
	slices.Sort(out)
	return out
}

// Office files and exports never share a container (SEC-513): the export half of the image
// starts without LibreOffice's routes, the office half without Chromium's, and the office
// half has a password of its own (spec 115, D4).
func TestTheTwoHalvesOfTheHelperRunApart(t *testing.T) {
	f := readCompose(t)
	pdf, office := f.Services["pdf"], f.Services["office"]
	if pdf.Environment["KENWERK_HELPER_ROLE"] != "export" {
		t.Errorf("the pdf service does not start as the export half: %v", pdf.Environment)
	}
	if office.Environment["KENWERK_HELPER_ROLE"] != "office" {
		t.Errorf("the office service does not start as the office half: %v", office.Environment)
	}
	if got := office.Environment["GOTENBERG_API_BASIC_AUTH_PASSWORD"]; got != "${KENWERK_OFFICE_PASSWORD:-}" {
		t.Errorf("the office service does not ask for its own password: %q", got)
	}
	app := f.Services["kenwerk"].Environment
	for _, setting := range []string{"KENWERK_OFFICE_URL", "KENWERK_OFFICE_PASSWORD"} {
		if _, ok := app[setting]; !ok {
			t.Errorf("the app is not given %s", setting)
		}
	}
}
