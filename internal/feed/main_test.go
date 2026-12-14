// SPDX-License-Identifier: Apache-2.0

package feed

import (
	"os"
	"testing"

	"github.com/kenwerk/kenwerk/internal/testutil"
)

func TestMain(m *testing.M) { os.Exit(testutil.MainWithTemplate(m)) }
