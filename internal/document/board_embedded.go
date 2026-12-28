// SPDX-License-Identifier: Apache-2.0

package document

// checkedBoard is a drawing that passed the gate.
type checkedBoard struct {
	drawing string
	// hasPicture says that the gate let a picture inside the drawing through.
	hasPicture bool
}

// HasPictureInside reports whether a whiteboard's document holds a picture inside its drawing. The
// gate itself says so, as it lets each one through: a search of its own could miss a way of writing
// one that the gate takes.
func HasPictureInside(n Node) (bool, error) {
	drawing, ok := BoardXML(n)
	if !ok {
		return false, nil
	}
	board, err := cleanDrawing(drawing)
	return board.hasPicture, gateError(err)
}

// picture checks a picture of a style and notes it.
func (c *boardCleaner) picture(source string) error {
	if err := checkBoardPicture(source, false); err != nil {
		return err
	}
	c.notePicture(source)
	return nil
}

// label cleans a text of a shape and notes the pictures that stay in it.
func (c *boardCleaner) label(text string, isHTML bool) (string, error) {
	clean, pictures, err := cleanBoardLabel(text, isHTML, c.filling())
	if err != nil {
		return "", err
	}
	for _, source := range pictures {
		c.notePicture(source)
	}
	return clean, nil
}

// notePicture notes a picture the gate let through. One of draw.io's own library is no part of the
// drawing.
func (c *boardCleaner) notePicture(source string) {
	c.hasPicture = c.hasPicture || !isLibraryPicture(source)
}
