// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"os"
	"regexp"
	"strconv"
	"testing"
	"time"
)

// workerStopGrace is how long the worker may take to finish a backup that began when it is told
// to stop (spec 118, D20): the TimeoutStopSec of deploy/systemd/kenwerk-worker.service.
const workerStopGrace = 30 * time.Minute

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
