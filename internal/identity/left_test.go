// SPDX-License-Identifier: Apache-2.0

package identity

import (
	"fmt"
	"strings"
	"testing"
)

// The account's own answer and the attention list speak of the same days (spec 114, D11).
func TestAnAccountIsLeftLongAgoAfterTheSameDaysTheAttentionListCounts(t *testing.T) {
	if want := fmt.Sprintf("interval '%d days'", LeftLongAgoDays); !strings.Contains(userDetailSQL, want) {
		t.Fatalf("userDetailSQL does not spell out %s", want)
	}
}
