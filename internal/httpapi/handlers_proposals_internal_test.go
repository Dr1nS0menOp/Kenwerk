// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"errors"
	"testing"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/proposals"
)

// A run of a pending action that a person approved is not that person's browser, so it may not
// report decisions as applied in an editor either (spec 105, section 5.2).
func TestOnlyABrowsersOwnRequestSaysItAppliedDecisions(t *testing.T) {
	applied := true
	body := decisionsBody{Applied: &applied}
	for name, p := range map[string]*identity.Principal{
		"a credential":            {ViaToken: true},
		"an approved pending run": {Approved: &audit.Via{}},
	} {
		_, _, err := body.decisions(p)
		var ae *apperr.Error
		if !errors.As(err, &ae) || ae.Code != "applied_from_a_browser_only" {
			t.Errorf("%s reporting applied decisions: got %v, want applied_from_a_browser_only", name, err)
		}
	}
	_, by, err := body.decisions(&identity.Principal{})
	if err != nil || by != proposals.AppliedInEditor {
		t.Errorf("a browser reporting applied decisions: got %q, %v; want %q", by, err, proposals.AppliedInEditor)
	}
}
