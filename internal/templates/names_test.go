// SPDX-License-Identifier: Apache-2.0

package templates

import "testing"

// A template shows its name wherever pages are made, so a character that turns the reading
// order around has no place in it (SEC-319). The marks are made from their numbers, so this
// file holds none of them as text.
func TestATemplateNameLosesTheMarksThatTurnTextAround(t *testing.T) {
	override, pop := string(rune(0x202e)), string(rune(0x202c))
	isolate, popIsolate := string(rune(0x2067)), string(rune(0x2069))
	in := Input{Name: " Meeting" + override + " notes" + pop + " "}
	if err := in.validate(); err != nil || in.Name != "Meeting notes" {
		t.Fatalf("template name: %q %v", in.Name, err)
	}
	if got := cleanName(isolate + "Team space" + popIsolate); got != "Team space" {
		t.Fatalf("space template name: %q", got)
	}
}
