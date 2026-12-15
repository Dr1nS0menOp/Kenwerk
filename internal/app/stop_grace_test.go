// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// workerStopGrace is how long the worker may take to finish a backup that began when it is told
// to stop (spec 118, D20): the TimeoutStopSec of deploy/systemd/kenwerk-worker.service.
const workerStopGrace = 30 * time.Minute

// databaseStopGrace is how long PostgreSQL may take to stop: its shutdown checkpoint writes every
// changed buffer at once, at most shared_buffers, which can take minutes on a slow disk.
const databaseStopGrace = 5 * time.Minute

// The worker finishes a backup or a restore that began before it stops, so the platform must
// wait for it: Compose kills a service ten seconds after SIGTERM unless told otherwise, which
// cut a running backup (wave FX17).
func TestComposeLetsTheBackupServiceFinishARunningBackup(t *testing.T) {
	f := readCompose(t)
	raw := f.Services["backup"].StopGracePeriod
	if raw == "" {
		t.Fatal("the backup service has no stop_grace_period, so Compose kills it after 10 seconds")
	}
	got, err := time.ParseDuration(raw)
	if err != nil {
		t.Fatalf("stop_grace_period %q: %v", raw, err)
	}
	if got < workerStopGrace {
		t.Errorf("the backup service gets %s to stop, less than the %s of the worker's systemd unit", got, workerStopGrace)
	}
}

// The most each platform lets a worker take to stop, below the workerStopGrace of Compose. The
// templates set exactly this, and their guides say so:
//   - ECS on Fargate: stopTimeout of a container, 120 seconds at most (Amazon ECS API reference,
//     ContainerDefinition). The EC2 launch type has no such maximum, and Fargate is what the template runs.
//   - Azure Container Apps: terminationGracePeriodSeconds of the template, 600 seconds at most (the
//     limit Microsoft's guidance on graceful shutdown names; its resource reference states none).
const (
	fargateStopTimeout       = 120
	containerAppsStopTimeout = 600
)

// A task of the AWS template stops the backup container after the longest time Fargate allows,
// and the guide says that a backup running at that moment is cut.
func TestTheAWSTemplateGivesTheWorkerAsLongToStopAsFargateAllows(t *testing.T) {
	raw, err := os.ReadFile("../../deploy/aws/kenwerk.yaml")
	if err != nil {
		t.Fatal(err)
	}
	found := regexp.MustCompile(`(?s)- Name: backup\n.*?StopTimeout: (\d+)\n`).FindSubmatch(raw)
	if found == nil {
		t.Fatal("the backup container of the AWS template has no StopTimeout, so Fargate stops it after 30 seconds")
	}
	if got, _ := strconv.Atoi(string(found[1])); got != fargateStopTimeout {
		t.Errorf("StopTimeout is %s, want %d, the most Fargate allows", found[1], fargateStopTimeout)
	}
	guideSaysTheLimit(t, "../../docs/operations/deploy-aws.md", "120 seconds")
}

// The Azure template, and the JSON built from it, give the replica the longest grace Container
// Apps allows.
func TestTheAzureTemplateGivesTheWorkerAsLongToStopAsContainerAppsAllows(t *testing.T) {
	for file, pattern := range map[string]string{
		"../../deploy/azure/main.bicep":       `terminationGracePeriodSeconds: (\d+)`,
		"../../deploy/azure/azuredeploy.json": `"terminationGracePeriodSeconds": (\d+)`,
	} {
		raw, err := os.ReadFile(filepath.Clean(file))
		if err != nil {
			t.Fatal(err)
		}
		found := regexp.MustCompile(pattern).FindSubmatch(raw)
		if found == nil {
			t.Errorf("%s has no terminationGracePeriodSeconds, so Container Apps stops the worker after 30 seconds", file)
			continue
		}
		if got, _ := strconv.Atoi(string(found[1])); got != containerAppsStopTimeout {
			t.Errorf("%s: terminationGracePeriodSeconds is %s, want %d", file, found[1], containerAppsStopTimeout)
		}
	}
	guideSaysTheLimit(t, "../../docs/operations/deploy-azure.md", "600 seconds")
}

// guideSaysTheLimit fails when the guide at path does not name the platform's limit.
func guideSaysTheLimit(t *testing.T, path, limit string) {
	t.Helper()
	guide, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(guide), limit) {
		t.Errorf("%s does not name the limit of %s on how long a backup may run while its worker stops", path, limit)
	}
}

// The same holds for the pods of the chart that run the worker.
func TestTheChartLetsAWorkerPodFinishARunningBackup(t *testing.T) {
	raw, err := os.ReadFile("../../deploy/helm/kenwerk/templates/_helpers.tpl")
	if err != nil {
		t.Fatal(err)
	}
	found := regexp.MustCompile(`(?s)\{\{- if \.worker \}\}\s*(?:#[^\n]*\n\s*)*terminationGracePeriodSeconds: (\d+)\s*\{\{- end \}\}`).FindSubmatch(raw)
	if found == nil {
		t.Fatal("a pod that runs the worker has no terminationGracePeriodSeconds, so Kubernetes kills it after 30 seconds")
	}
	seconds, err := strconv.Atoi(string(found[1]))
	if err != nil {
		t.Fatal(err)
	}
	if got := time.Duration(seconds) * time.Second; got < workerStopGrace {
		t.Errorf("a worker pod gets %s to stop, less than %s", got, workerStopGrace)
	}
}

// PostgreSQL writes a checkpoint when it stops. Compose kills it ten seconds after the signal
// unless told otherwise, which cuts the checkpoint off and makes the next start recover.
func TestComposeLetsPostgreSQLFinishItsShutdownCheckpoint(t *testing.T) {
	raw := readCompose(t).Services["postgres"].StopGracePeriod
	got, err := time.ParseDuration(raw)
	if err != nil {
		t.Fatalf("the postgres service has stop_grace_period %q, so Compose may kill it in its checkpoint: %v", raw, err)
	}
	if got < databaseStopGrace {
		t.Errorf("postgres gets %s to stop, less than %s", got, databaseStopGrace)
	}
}
