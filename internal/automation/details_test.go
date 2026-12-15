// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"slices"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/pending"
)

func text(s string) *string { return &s }

func list(s ...string) *[]string { return &s }

func TestADetailTheRequestLeavesOutStaysAsItIs(t *testing.T) {
	r := Rule{Description: "kept", Labels: []string{"kept"}, WhoMayChange: ChangeManagers, FailureNotice: NoticeNever}
	change, err := r.applyDetails(Input{})
	if err != nil || !change.none() {
		t.Fatalf("change %+v, error %v", change, err)
	}
	if r.Description != "kept" || !slices.Equal(r.Labels, []string{"kept"}) || r.WhoMayChange != ChangeManagers || r.FailureNotice != NoticeNever {
		t.Fatalf("the rule changed: %+v", r)
	}
}

func TestBadDetailsAreRefusedAndLeaveTheRuleAlone(t *testing.T) {
	tooMany := make([]string, maxRuleLabels+1)
	for i := range tooMany {
		tooMany[i] = "label" + strings.Repeat("x", i+1)
	}
	for name, in := range map[string]Input{
		"a long description":  {Description: text(strings.Repeat("é", maxDescriptionRunes+1))},
		"too many labels":     {Labels: &tooMany},
		"an empty label":      {Labels: list("  ")},
		"a label with a dot":  {Labels: list("a.b")},
		"an unknown who":      {WhoMayChange: text("nobody")},
		"an unknown notice":   {FailureNotice: text("sometimes")},
		"an empty who":        {WhoMayChange: text("")},
		"a notice in capital": {FailureNotice: text("Never")},
	} {
		r := Rule{Description: "kept", Labels: []string{"kept"}, WhoMayChange: ChangeOwnerOnly, FailureNotice: NoticeFirst}
		if _, err := r.applyDetails(in); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestADescriptionWithAControlCharacterOrInvalidTextIsRefusedButLinesAreKept(t *testing.T) {
	for _, bad := range []string{"a\x00b", "a\x1bb", "a\u202eb", "a\xffb", "a\u0085b"} {
		r := Rule{Description: "kept"}
		if _, err := r.applyDetails(Input{Description: text(bad)}); err == nil || r.Description != "kept" {
			t.Errorf("%q was accepted or changed the rule", bad)
		}
	}
	r := Rule{}
	if _, err := r.applyDetails(Input{Description: text("one\r\ntwo\tthree")}); err != nil || r.Description != "one\r\ntwo\tthree" {
		t.Fatalf("lines and tabs: %q, %v", r.Description, err)
	}
}

func TestADescriptionOfExactlyTheLongestLengthIsKept(t *testing.T) {
	r := Rule{}
	longest := strings.Repeat("é", maxDescriptionRunes)
	change, err := r.applyDetails(Input{Description: text("  " + longest + "  ")})
	if err != nil || r.Description != longest || !change.has("description") {
		t.Fatalf("description of %d runes, change %+v, error %v", len([]rune(r.Description)), change, err)
	}
}

func TestLabelsAreCleanedSortedOnceEachAndTheChangeNamesWhatCameAndWent(t *testing.T) {
	r := Rule{Labels: []string{"keep", "old"}}
	change, err := r.applyDetails(Input{Labels: list("New  One", "keep", "KEEP")})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"keep", "new-one"}; !slices.Equal(r.Labels, want) {
		t.Fatalf("labels %v, want %v", r.Labels, want)
	}
	if !slices.Equal(change.added, []string{"new-one"}) || !slices.Equal(change.removed, []string{"old"}) || !change.has("labels") {
		t.Fatalf("change %+v", change)
	}
	again, err := r.applyDetails(Input{Labels: list("new-one", "keep")})
	if err != nil || !again.none() {
		t.Fatalf("the same labels in another order changed something: %+v, %v", again, err)
	}
}

func TestOnlyTheHoldersChoicesAreHolderDetails(t *testing.T) {
	r := Rule{WhoMayChange: ChangeOwnerOnly, FailureNotice: NoticeFirst}
	if r.holderDetailsDiffer(Input{Description: text("x"), Labels: list("x")}) {
		t.Error("a description and labels are not the holder's")
	}
	if r.holderDetailsDiffer(Input{WhoMayChange: text(ChangeOwnerOnly), FailureNotice: text(NoticeFirst)}) {
		t.Error("the same choices differ")
	}
	if !r.holderDetailsDiffer(Input{WhoMayChange: text(ChangeManagers)}) || !r.holderDetailsDiffer(Input{FailureNotice: text(NoticeEvery)}) {
		t.Error("another choice does not differ")
	}
}

func TestAReasonIsNeededAndShortAndTrimmed(t *testing.T) {
	bad := []string{"", " \n\t ", strings.Repeat("a", pending.MaxReason+1),
		"a\x00b", "a\nb", "a\rb", "a\x1bb", "a\u202eb", "a\u2066b", "a\xffb"}
	for _, reason := range bad {
		if _, err := cleanReason(reason); err == nil {
			t.Errorf("%q was accepted", reason)
		}
	}
	got, err := cleanReason("  " + strings.Repeat("é", pending.MaxReason) + " ")
	if err != nil || len([]rune(got)) != pending.MaxReason {
		t.Fatalf("the longest reason: %d runes, %v", len([]rune(got)), err)
	}
}

func TestATemplateIsNamedByLettersAndDigits(t *testing.T) {
	for _, good := range []string{"", "labelNew", "a1", "  askReview "} {
		if _, err := cleanTemplateKey(good); err != nil {
			t.Errorf("%q was refused: %v", good, err)
		}
	}
	for _, bad := range []string{"Label", "1a", "a b", "a-b", "../x", strings.Repeat("a", maxTemplateKeyRunes+1)} {
		if _, err := cleanTemplateKey(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestOnlyManagersChangeARuleThatSaysSo(t *testing.T) {
	if (Rule{WhoMayChange: ChangeOwnerOnly}).mayBeChangedByManagers() || !(Rule{WhoMayChange: ChangeManagers}).mayBeChangedByManagers() {
		t.Fatal("the choice of who may change a rule is not followed")
	}
	// A rule with no choice, as it was before the column, is the owner's alone.
	if (Rule{}).mayBeChangedByManagers() {
		t.Fatal("a rule that says nothing is open to managers")
	}
}
