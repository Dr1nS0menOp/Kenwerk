// SPDX-License-Identifier: Apache-2.0

//go:build !race

package app_test

// raceDetector says whether the tests run under -race; see race_on_test.go for why it matters.
const raceDetector = false
