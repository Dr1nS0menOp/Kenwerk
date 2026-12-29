// SPDX-License-Identifier: Apache-2.0

package pages

import (
	"encoding/json"
	"testing"
)

func TestABundleCannotImportAPageAsArchived(t *testing.T) {
	var p ImportedPage
	raw := `{"archived_by":"00000000-0000-0000-0000-000000000001","ArchivedBy":"00000000-0000-0000-0000-000000000001"}`
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatal(err)
	}
	if p.ArchivedBy != nil {
		t.Fatal("a bundle set who archived the page")
	}
}
