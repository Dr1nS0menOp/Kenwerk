// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"testing"

	"github.com/kenwerk/kenwerk/internal/alerts"
)

// A login refused by the limit writes no audit event, so the alert for failed logins sees at most
// the failures the limit lets through. One address must be able to reach the alert within one
// window of the limit, or a guesser from one address stays below it for good (spec 113, D6).
func TestOneAddressCanReachTheAlertForFailedLogins(t *testing.T) {
	if loginTriesPerAddress < alerts.FailedLoginsBurst {
		t.Fatalf("one address may fail %d times, and the alert needs %d", loginTriesPerAddress, alerts.FailedLoginsBurst)
	}
	if alerts.BurstWindow < loginWindow {
		t.Fatalf("the alert counts %v, and the limit spreads the failures of one address over %v", alerts.BurstWindow, loginWindow)
	}
}
