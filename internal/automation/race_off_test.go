// SPDX-License-Identifier: Apache-2.0

//go:build !race

package automation

import "time"

// hugePatternBudget is how long a pattern that compiles to a huge program may take to be refused;
// see race_on_test.go for the run under -race.
const hugePatternBudget = 250 * time.Millisecond
