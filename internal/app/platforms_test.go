// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// readDeploy reads a file of deploy/.
func readDeploy(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile("../../deploy/" + name) // #nosec G304 -- a file of this repository's deploy folder, named by the test.
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// heredoc is the text the LXC script writes into file.
func heredoc(t *testing.T, script, file string) string {
	t.Helper()
	found := regexp.MustCompile(`(?s)cat >` + regexp.QuoteMeta(file) + ` <<ENV\n(.*?)\nENV\n`).FindStringSubmatch(script)
	if found == nil {
		t.Fatalf("the script writes no %s", file)
	}
	return found[1]
}

// setting is the value of one line NAME=value of an environment file, or empty.
func setting(env, name string) string {
	found := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(name) + `=(.*)$`).FindStringSubmatch(env)
	if found == nil {
		return ""
	}
	return found[1]
}

// Under systemd the server holds only the application role; the worker's unit alone holds the
// owner of the tables and the backup key, as its own user with two capabilities and nothing more
// (spec 120, D1, D6, D7).
func TestOnlyTheWorkerHoldsTheOwnerUnderSystemd(t *testing.T) {
	script := readDeploy(t, "install-lxc.sh")
	server, worker := heredoc(t, script, "/etc/kenwerk/kenwerk.env"), heredoc(t, script, "/etc/kenwerk/worker.env")
	if strings.Contains(server, "MIGRATE_DATABASE_URL") || strings.Contains(server, "BACKUP_KEY") {
		t.Errorf("the server's environment holds the owner or the backup key:\n%s", server)
	}
	if setting(server, "KENWERK_MIGRATE_ON_START") != "false" {
		t.Error("the server would try to migrate as the application role")
	}
	if setting(worker, "KENWERK_MIGRATE_DATABASE_URL") == "" || setting(worker, "KENWERK_WORKER_PLATFORM") != "systemd" {
		t.Errorf("the worker cannot migrate, or does not say its platform:\n%s", worker)
	}
	// A backup packs the folder of secrets, and must never carry the key that opens it.
	key, secrets := setting(worker, "KENWERK_BACKUP_KEY_FILE"), setting(worker, "KENWERK_BACKUP_SECRETS_DIR")
	if key == "" || secrets == "" || strings.HasPrefix(key, strings.TrimSuffix(secrets, "/")+"/") {
		t.Errorf("the backup key %q sits in the folder of secrets %q", key, secrets)
	}
	if !regexp.MustCompile(`(?m)^umask 077\ncat >/etc/kenwerk/worker.env`).MatchString(script) {
		t.Error("the worker's environment is written readable by others than root")
	}
}

// The worker ends the server's sessions before a restore makes the tables again; under
// systemd the owner is no superuser, so the script grants it pg_signal_backend, and only that.
func TestTheLXCOwnerMayEndTheServersSessions(t *testing.T) {
	script := readDeploy(t, "install-lxc.sh")
	if !regexp.MustCompile(`(?m)^GRANT pg_signal_backend TO kenwerk_owner;$`).MatchString(script) {
		t.Error("the owner of the tables cannot end the server's sessions, so a restore from the console stops")
	}
	if regexp.MustCompile(`(?im)^(CREATE|ALTER) ROLE kenwerk_owner .*\b(SUPERUSER|CREATEROLE)\b`).MatchString(script) {
		t.Error("the script gives the owner more than pg_signal_backend")
	}
}

// The server's unit reads only its own environment and holds no capability (spec 120, D6).
func TestTheServersUnitHoldsNoOwnerUnderSystemd(t *testing.T) {
	unit := readDeploy(t, "systemd/kenwerk.service")
	for _, never := range []string{"worker.env", "MIGRATE_DATABASE_URL", "AmbientCapabilities"} {
		if strings.Contains(unit, never) {
			t.Errorf("the server's unit holds %q", never)
		}
	}
	for _, want := range []string{"User=kenwerk\n", "CapabilityBoundingSet=\n", "EnvironmentFile=/etc/kenwerk/kenwerk.env\n"} {
		if !strings.Contains(unit, want) {
			t.Errorf("the server's unit lacks %q", want)
		}
	}
}

// The worker's unit runs as its own user with only the two capabilities it needs, and never
// reads the server's environment (spec 120, D7).
func TestTheWorkersUnitHasOnlyTwoCapabilities(t *testing.T) {
	workerUnit := readDeploy(t, "systemd/kenwerk-worker.service")
	for _, want := range []string{
		"ConditionPathExists=/etc/kenwerk/worker.env\n", "User=kenwerk-worker\n", "Group=kenwerk-worker\n",
		"EnvironmentFile=/etc/kenwerk/worker.env\n", "ExecStart=/usr/local/bin/kenwerk worker run\n",
		"AmbientCapabilities=CAP_DAC_OVERRIDE CAP_CHOWN\n", "CapabilityBoundingSet=CAP_DAC_OVERRIDE CAP_CHOWN\n",
		"NoNewPrivileges=true\n", "ProtectSystem=strict\n", "ProtectHome=true\n", "PrivateTmp=true\n",
		"ReadWritePaths=/var/lib/kenwerk /var/lib/kenwerk-backups\n",
	} {
		if !strings.Contains(workerUnit, want) {
			t.Errorf("the worker's unit lacks %q", want)
		}
	}
	if strings.Contains(workerUnit, "kenwerk.env") {
		t.Error("the worker's unit reads the server's environment")
	}
}

// The package ships the worker's unit but never turns it on: an upgrade of the layout before
// keeps the server that migrates until the operator moves (spec 120, D9).
func TestThePackageNeverStartsTheWorkerByItself(t *testing.T) {
	post := readDeploy(t, "packaging/postinstall.sh")
	// What the script prints for the operator is no command it runs.
	commands := regexp.MustCompile(`(?ms)<<'NEXT'\n.*?^NEXT$`).ReplaceAllString(post, "")
	if regexp.MustCompile(`systemctl[^\n]*\b(enable|start)\b[^\n]*kenwerk-worker`).MatchString(commands) {
		t.Error("the package turns the worker on by itself")
	}
	for _, want := range []string{"kenwerk-worker", "/var/lib/kenwerk-backups", "/etc/kenwerk-backup"} {
		if !strings.Contains(post, want) {
			t.Errorf("the package does not make %q", want)
		}
	}
	if !strings.Contains(readDeploy(t, "packaging/preremove.sh"), "kenwerk-worker.service") {
		t.Error("removing the package leaves the worker running")
	}
}

// define is the body of one named template of the chart.
func define(t *testing.T, helpers, name string) string {
	t.Helper()
	found := regexp.MustCompile(`(?ms)^\{\{- define "` + regexp.QuoteMeta(name) + `" -\}\}\n(.*?)^\{\{- end \}\}$`).FindStringSubmatch(helpers)
	if found == nil {
		t.Fatalf("the chart has no template %s", name)
	}
	return found[1]
}

// On Kubernetes the server's containers get only the application role and the master key; the
// owner of the tables, the backup key and the backups reach only the worker's container
// (spec 120, D2 to D5). deploy-check renders the chart and checks the same of what it renders.
func TestOnlyTheWorkerHoldsTheOwnerOnKubernetes(t *testing.T) {
	helpers := readDeploy(t, "helm/kenwerk/templates/_helpers.tpl")
	server, secrets := define(t, helpers, "kenwerk.serverContainer"), define(t, helpers, "kenwerk.serverSecrets")
	for _, never := range []string{"migrate-database-url", "MIGRATE_DATABASE_URL", "backup-key", "backups"} {
		if strings.Contains(server, never) || strings.Contains(secrets, never) {
			t.Errorf("the server's container holds %q", never)
		}
	}
	if !strings.Contains(server, "- name: KENWERK_MIGRATE_ON_START\n      value: \"false\"\n") {
		t.Error("the server would try to migrate as the application role")
	}
	worker := define(t, helpers, "kenwerk.workerContainer")
	for _, want := range []string{"KENWERK_MIGRATE_DATABASE_URL_FILE", "KENWERK_BACKUP_KEY_FILE", "value: kubernetes",
		"mountPath: /backups", "name: worker-tmp"} {
		if !strings.Contains(worker, want) {
			t.Errorf("the worker's container lacks %q", want)
		}
	}
	if strings.Contains(server, "name: worker-tmp") || strings.Contains(worker, "name: tmp\n") {
		t.Error("the server and the worker share a scratch folder")
	}
}
