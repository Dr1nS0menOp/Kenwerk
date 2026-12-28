// SPDX-License-Identifier: Apache-2.0

package document

import "strings"

// embeddedPicture starts every picture that the gate lets into a drawing, in a style as in a label
// (checkBoardPicture). A drawing that passed the gate is not compressed, so it stands there as is.
const embeddedPicture = "data:image/"

// HasPictureInside reports whether a whiteboard's document, as Normalize gives it, holds a picture
// inside its drawing. A text that only names such an address counts too: an answer that is wrong
// on that side lets nothing through.
func HasPictureInside(n Node) bool {
	drawing, ok := BoardXML(n)
	return ok && strings.Contains(drawing, embeddedPicture)
}
