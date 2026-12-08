// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"testing"

	"github.com/kenwerk/kenwerk/internal/audit"
)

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
