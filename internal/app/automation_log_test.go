// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"strings"
	"testing"
)

// The automation service falls back to a logger that discards everything when it has none, so a
// missing Deps.Log never shows: an import that cannot read its rules back would then be lost
// silently. This proves the logger the application wires in is the application's own.
func TestTheAutomationServiceLogsToTheApplicationLog(t *testing.T) {
	e, logs := newEnvWithLog(t)

	log := e.app.Automation().Log
	if log == nil {
		t.Fatal("the automation service was wired without a logger")
	}
	log.Warn("automation log probe")

	if !strings.Contains(logs.String(), "automation log probe") {
		t.Fatalf("the automation logger does not write to the application log:\n%s", logs.String())
	}
}
