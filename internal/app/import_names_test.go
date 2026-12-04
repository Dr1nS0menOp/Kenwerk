// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"testing"

	"github.com/kenwerk/kenwerk/internal/identity"
)

// The name of an imported file shows in the list of imports and in the audit log, so the
// marks that turn text around are gone from it before it is kept (SEC-319). The mark is made
// from its number, so this file holds none as text.
func TestTheNameOfAnImportLosesTheMarksThatTurnTextAround(t *testing.T) {
	e := newEnv(t)
	a := e.user("a@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	space, _ := a.space("ENG")
	a.importFile(space, "Plan"+string(rune(0x202e))+"txt.md", []byte("# Plan\n"))
	if got := e.scalar("SELECT filename FROM import_runs"); got != "Plantxt.md" {
		t.Fatalf("the import keeps the name %q", got)
	}
	if got := onlyEvent(e, "import.started").Details["filename"]; got != "Plantxt.md" {
		t.Fatalf("the audit log keeps the name %q", got)
	}
}
