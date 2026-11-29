// SPDX-License-Identifier: Apache-2.0

package assistants

import (
	"os"
	"testing"

	"github.com/kenwerk/kenwerk/internal/testutil"
)

// TestMain migrates one database and copies it for every test.
func TestMain(m *testing.M) {
	os.Exit(testutil.MainWithTemplate(m))
}
