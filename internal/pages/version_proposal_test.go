// SPDX-License-Identifier: Apache-2.0

package pages

import (
	"context"
	"errors"
	"testing"

	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// Spec 105, principle 1: a version never holds a proposal. Every caller takes them out first; a
// caller that forgot is stopped before anything is written, so this needs no database.
func TestAVersionThatStillHoldsAProposalIsRefused(t *testing.T) {
	raw := `{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"unapproved","marks":[` +
		`{"type":"proposedInsertion","attrs":{"id":"01937a1e-0000-7000-8000-000000000001","by":"01937a1e-0000-7000-8000-00000000a11c"}}]}]}]}`
	doc, err := document.NormalizeWorking([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	_, err = (&Service{}).appendVersion(context.Background(), nil, identity.Caller{}, Page{Kind: KindPage}, newVersion{Title: "x", Doc: doc})
	if !errors.Is(err, errVersionWithProposal) {
		t.Fatalf("got %v", err)
	}
}
