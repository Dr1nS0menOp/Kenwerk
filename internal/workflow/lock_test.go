// SPDX-License-Identifier: Apache-2.0

package workflow

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestOnlyAReviewStateLocksEditing is DOC-331: the lock belongs to a state of kind in review,
// and the validator names the state that carries it anywhere else.
func TestOnlyAReviewStateLocksEditing(t *testing.T) {
	for _, at := range []int{0, 2, 3} {
		d := reviewThenApprove()
		d.States[at].LockEditing = true
		err := Validate(d)
		if err == nil {
			t.Fatalf("a state of kind %s locks editing", d.States[at].Kind)
		}
		if rule := ruleOf(t, err); rule != "lock_not_in_review" {
			t.Fatalf("kind %s: rule %s", d.States[at].Kind, rule)
		}
		if p := err.(*Problem); p.Subject != d.States[at].ID {
			t.Fatalf("the problem names %q", p.Subject)
		}
	}
	d := reviewThenApprove()
	d.States[1].LockEditing = true
	if err := Validate(d); err != nil {
		t.Fatalf("a review state with the lock: %v", err)
	}
}

// TestADefinitionSavedBeforeTheLockReadsAsUnlocked is DOC-1411: the lock is off unless a
// workflow sets it, so a stored definition without the field locks nothing, and a definition
// without the lock is stored as before.
func TestADefinitionSavedBeforeTheLockReadsAsUnlocked(t *testing.T) {
	var d Definition
	if err := json.Unmarshal([]byte(`{"states":[{"id":"review","name":"In review","kind":"in_review"}],"transitions":[]}`), &d); err != nil {
		t.Fatal(err)
	}
	if d.States[0].LockEditing {
		t.Fatal("an old definition locks editing")
	}
	out, err := json.Marshal(reviewThenApprove())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "lock_editing") {
		t.Fatalf("an unlocked definition is saved with the field: %s", out)
	}
}
