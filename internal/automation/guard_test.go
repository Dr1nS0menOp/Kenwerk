// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"testing"

	"github.com/kenwerk/kenwerk/internal/audit"
)

func TestAChangedRuleIsSwitchedOnByAPersonOrWithAPersonsApproval(t *testing.T) {
	for _, c := range []struct {
		name string
		via  *audit.Via
		want bool
	}{
		{"a person in the browser", nil, true},
		{"a person's own token", &audit.Via{Kind: audit.ViaToken}, true},
		{"an assistant's token", &audit.Via{Kind: audit.ViaToken, Assistant: true}, false},
		{"an app connected through a grant", &audit.Via{Kind: audit.ViaGrant}, false},
		{"a request an assistant made and a person approved", &audit.Via{Kind: audit.ViaToken, Assistant: true, PendingActionID: "p", ApprovedBy: "someone"}, true},
		{"a request a person approved in a session", &audit.Via{Kind: audit.ViaGrant, PendingActionID: "p", ApprovedInSession: "s"}, true},
		{"a request replayed with no one named", &audit.Via{Kind: audit.ViaToken, Assistant: true, PendingActionID: "p"}, false},
		{"an approval named without its request", &audit.Via{Kind: audit.ViaToken, Assistant: true, ApprovedBy: "someone"}, false},
	} {
		if got := seenByAPerson(c.via); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestOnlyAPersonsOwnTryCounts(t *testing.T) {
	for _, c := range []struct {
		name string
		via  *audit.Via
		want bool
	}{
		{"a person in the browser", nil, true},
		{"a person's own token", &audit.Via{Kind: audit.ViaToken}, true},
		{"an assistant's token", &audit.Via{Kind: audit.ViaToken, Assistant: true}, false},
		{"an app connected through a grant", &audit.Via{Kind: audit.ViaGrant}, false},
		{"a request replayed after approval", &audit.Via{Kind: audit.ViaToken, PendingActionID: "p"}, false},
		{"a request a person approved for a credential", &audit.Via{Kind: audit.ViaToken, ApprovedBy: "someone"}, false},
	} {
		if got := triedByAPerson(c.via); got != c.want {
			t.Errorf("%s: counts %v, want %v", c.name, got, c.want)
		}
	}
}
