// SPDX-License-Identifier: Apache-2.0

package features_test

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/kenwerk/kenwerk/internal/features"
	"github.com/kenwerk/kenwerk/internal/testutil"
)

// The test database turns on every experimental part, so each suite tests the part
// itself; a part added to the list without it would be off in every suite. The one exception is
// named, with its reason, in testutil.
func TestTheTestDatabaseTurnsOnEveryExperimentalPart(t *testing.T) {
	var v features.Experimental
	if err := json.Unmarshal([]byte(testutil.AllExperimentalOn), &v); err != nil {
		t.Fatal(err)
	}
	want := slices.DeleteFunc(slices.Clone(features.ExperimentalParts), func(part string) bool {
		return part == testutil.ExperimentalOffInTests
	})
	slices.Sort(want)
	slices.Sort(v.On)
	if !slices.Equal(v.On, want) {
		t.Fatalf("testutil turns on %v, the parts are %v", v.On, want)
	}
}
