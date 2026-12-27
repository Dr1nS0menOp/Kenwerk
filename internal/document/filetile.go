// SPDX-License-Identifier: Apache-2.0

package document

import "github.com/google/uuid"

// NewFileDocument returns the document that shows one file and nothing else, which is the text of an
// office item (spec 126, D46).
func NewFileDocument(attachmentID uuid.UUID, filename string) Node {
	return Node{Type: TypeDoc, Content: []Node{{Type: TypeFile, Attrs: map[string]any{FileAttribute: attachmentID.String(), "filename": filename}}}}
}

// IsFileDocument reports whether a document shows one file and nothing else.
func IsFileDocument(n Node) bool {
	return len(n.Content) == 1 && n.Content[0].Type == TypeFile
}
