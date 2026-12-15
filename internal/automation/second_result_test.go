// SPDX-License-Identifier: Apache-2.0

package automation

import "testing"

// Every type of action says whether doing it twice leaves two results, so a new type cannot slip
// past the guard that keeps a retried run from doing such a step again (spec 121, D145).
// actionKinds is the one list of types: a type that is not in it is refused.
func TestEveryActionTypeSaysWhetherDoingItTwiceLeavesTwoResults(t *testing.T) {
	kinds := append([]string{ActForEach}, everyActionType...)
	if len(secondResults) != len(kinds) {
		t.Errorf("%d types say whether they leave a second result, and %d exist", len(secondResults), len(kinds))
	}
	for kind := range actionKinds {
		if _, ok := secondResults[kind]; !ok {
			t.Errorf("%s does not say whether doing it twice leaves two results", kind)
		}
	}
	if _, ok := secondResults[ActForEach]; !ok {
		t.Errorf("%s does not say whether doing it twice leaves two results", ActForEach)
	}
}

// A message posted to a chat twice is two messages: the chat has no call id to drop the second.
func TestAChatMessageLeavesASecondResult(t *testing.T) {
	if !leavesASecondResult(ActChat) {
		t.Fatal("a chat message done twice counts as one result")
	}
}
