// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"os"
	"testing"

	"github.com/kenwerk/kenwerk/internal/testutil"
)

// TestMain migrates one database and copies it for every test that wants a migrated one.
func TestMain(m *testing.M) {
	os.Exit(testutil.MainWithTemplate(m))
}
