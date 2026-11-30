// SPDX-License-Identifier: Apache-2.0

package permissions_test

import (
	"os"
	"testing"

	"github.com/kenwerk/kenwerk/internal/testutil"
)

// TestMain migrates one database and copies it for every test that wants a migrated one, so
// the migrations run once for the package and not once per test and per person of the matrix.
func TestMain(m *testing.M) {
	os.Exit(testutil.MainWithTemplate(m))
}
