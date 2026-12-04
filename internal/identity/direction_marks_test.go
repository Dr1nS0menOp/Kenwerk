// SPDX-License-Identifier: Apache-2.0

package identity

import "testing"

// A group or a service account shows its name to everyone who meets it, so a character that
// turns the reading order around has no place in it (SEC-319). The marks are made from their
// numbers, so this file holds none of them as text.
func TestGroupAndServiceAccountNamesLoseTheMarksThatTurnTextAround(t *testing.T) {
	override, pop := string(rune(0x202e)), string(rune(0x202c))
	isolate, popIsolate := string(rune(0x2067)), string(rune(0x2069))
	group, err := cleanGroupName(" Pay" + override + "slor" + pop + " ")
	if err != nil || group != "Payslor" {
		t.Fatalf("group name: %q %v", group, err)
	}
	account, err := cleanServiceAccountName("Back" + isolate + "up" + popIsolate + " robot")
	if err != nil || account != "Backup robot" {
		t.Fatalf("service account name: %q %v", account, err)
	}
	if _, err := cleanServiceAccountName(override + pop); err == nil {
		t.Fatal("a name of marks alone is empty and must be refused")
	}
}
