// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"errors"
	"net/http"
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

func TestTheRefusalsOfDecidingHaveAStatusOfTheirOwn(t *testing.T) {
	for want, err := range map[int]error{
		http.StatusUnprocessableEntity: apperr.RefusedText(),
		http.StatusServiceUnavailable:  apperr.Unreachable("editing_service_unreachable", "Away."),
		http.StatusConflict:            proposals.Closed(),
	} {
		if e, ok := apperr.As(err); !ok || statusOf(e.Kind) != want {
			t.Errorf("%v does not answer %d", err, want)
		}
	}
}

// Whoever approves a decision must see which proposals it is about, also when a stored request says "all".
func TestARequestThatAPersonApprovesNamesItsProposals(t *testing.T) {
	body := decisionsBody{Accept: []byte(`"all"`)}
	for name, p := range map[string]*identity.Principal{
		"an assistant":            {ViaToken: true, Assistant: true},
		"an approved pending run": {Approved: &audit.Via{}},
	} {
		_, _, err := body.decisions(p)
		if ae, ok := apperr.As(err); !ok || ae.Code != "name_the_proposals" {
			t.Errorf("%s: got %v, want name_the_proposals", name, err)
		}
	}
	if req, _, err := body.decisions(&identity.Principal{ViaToken: true}); err != nil || req.All != proposals.ListAccept {
		t.Errorf("a script: got %q, %v", req.All, err)
	}
}

func TestOnlyABrowsersOwnRequestSharesProposals(t *testing.T) {
	generation := 1
	body := sharingBody{ProposalGeneration: &generation}
	for name, p := range map[string]*identity.Principal{
		"a credential":            {ViaToken: true},
		"an approved pending run": {Approved: &audit.Via{}},
	} {
		_, err := body.share(p)
		var ae *apperr.Error
		if !errors.As(err, &ae) || ae.Code != "proposals_from_a_browser_only" {
			t.Errorf("%s sharing proposals: got %v, want proposals_from_a_browser_only", name, err)
		}
		if in, err := (sharingBody{}).share(p); in != nil || err != nil {
			t.Errorf("%s publishing without a word of proposals: got %v, %v", name, in, err)
		}
	}
	in, err := body.share(&identity.Principal{})
	if err != nil || in == nil || in.Generation != generation {
		t.Errorf("a browser sharing proposals: got %v, %v", in, err)
	}
	if _, err := (sharingBody{OnlyProposals: true}).share(&identity.Principal{}); err == nil {
		t.Error("a share that names no generation was taken")
	}
}
