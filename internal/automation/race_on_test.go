// SPDX-License-Identifier: Apache-2.0

//go:build race

package automation

import "time"

// hugePatternBudget is how long a pattern that compiles to a huge program may take to be refused.
// The race detector slows compiling and counting a program several times over, and the loaded
// full suite on a shared runner adds to that, so the bound that holds without it is too tight;
// the refusal itself is checked by its reason, and the run without -race checks the 250 ms.
const hugePatternBudget = 3 * time.Second
