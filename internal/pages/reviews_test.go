// SPDX-License-Identifier: Apache-2.0

package pages

import (
	"testing"
	"time"
)

// The runs of a rule are counted over the last hour, so passes closer together than that would add
// up to more than one pass may tell.
func TestPassesOfDuePagesAreMoreThanAnHourApart(t *testing.T) {
	if ReviewsEvery <= time.Hour {
		t.Fatalf("a pass every %v", ReviewsEvery)
	}
}
