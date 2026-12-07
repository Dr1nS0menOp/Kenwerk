// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"os"
	"testing"
)

// The real Collabora, not a stand-in (ARC-089, spec 115, D7): a Word, an OpenDocument and an RTF
// file open as a PDF through /cool/convert-to/pdf, and the worker finds it by its discovery.
// It runs only where KENWERK_TEST_COLLABORA_URL points to Collabora started with the settings of
// spec 115, D7, as CI's container job starts the CODE image.
func TestTheRealCollaboraOpensOfficeFiles(t *testing.T) {
	address := os.Getenv("KENWERK_TEST_COLLABORA_URL")
	if address == "" {
		t.Skip("KENWERK_TEST_COLLABORA_URL is not set: no real Collabora to try")
	}
	e, owner, space, parent, _ := exportSetup(t)
	e.app.Exchange().SetCollabora(address)
	defer e.app.Exchange().SetCollabora("")

	assertOfficeFilesOpenAsPDF(t, e, owner, space, parent)
	for _, check := range e.app.Exchange().CheckHelpers(t.Context()) {
		if check.Name == "office" && !check.OK {
			t.Fatalf("the worker does not find Collabora: %+v", check)
		}
	}
}
