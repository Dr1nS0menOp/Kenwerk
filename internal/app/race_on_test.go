// SPDX-License-Identifier: Apache-2.0

//go:build race

package app_test

// raceDetector says whether the tests run under -race. Under -race inside the full internal/app
// suite on a shared CI runner, the overhead of a tool call over /mcp measures 100 to 120 ms, while
// the test alone measures about 17 ms; the 10 ms aim of spec 096 is checked by the run without race.
const raceDetector = true
