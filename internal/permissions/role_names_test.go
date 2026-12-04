// SPDX-License-Identifier: Apache-2.0

package permissions

import "testing"

// A role shows its name wherever access is given, so a character that turns the reading order
// around has no place in it (SEC-319). The marks are made from their numbers, so this file
// holds none of them as text.
func TestARoleNameLosesTheMarksThatTurnTextAround(t *testing.T) {
	override, isolate, popIsolate := string(rune(0x202e)), string(rune(0x2066)), string(rune(0x2069))
	in, err := cleanRole(ScopeSpace, RoleInput{Name: override + "Revi" + isolate + "ewer" + popIsolate, Permissions: []string{SpaceView}})
	if err != nil || in.Name != "Reviewer" {
		t.Fatalf("role name: %q %v", in.Name, err)
	}
}
