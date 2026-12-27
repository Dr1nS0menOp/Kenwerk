// SPDX-License-Identifier: Apache-2.0

package document

// HasPictureInside reports whether a whiteboard's document holds a picture inside its drawing. The
// gate itself says so, as it lets each one through: a search of its own could miss a way of writing
// one that the gate takes.
func HasPictureInside(n Node) (bool, error) {
	drawing, ok := BoardXML(n)
	if !ok {
		return false, nil
	}
	board, err := ReadBoard(drawing)
	return len(board.Pictures) > 0, err
}
