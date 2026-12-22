// SPDX-License-Identifier: Apache-2.0

package pages

import (
	"testing"

	"github.com/kenwerk/kenwerk/internal/document"
)

// Every new version of a page passes this check, whatever made its text.
func TestOnlyAWhiteboardTakesABoard(t *testing.T) {
	if err := checkDocumentKind(KindPage, document.EmptyBoard()); err == nil {
		t.Error("a page takes a board")
	}
	if err := checkDocumentKind(KindWhiteboard, document.EmptyBoard()); err != nil {
		t.Errorf("a whiteboard refuses its board: %v", err)
	}
}
