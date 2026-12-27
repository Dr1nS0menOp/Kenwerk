// SPDX-License-Identifier: Apache-2.0

package document

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"slices"
	"strings"
)

// maxPictureShapes is how many of the shapes that show a picture are named.
const maxPictureShapes = 20

// Board is a drawing that passed the gate, with the pictures inside it.
type Board struct {
	Drawing  string
	Pictures []BoardPicture
}

// BoardPicture is a picture inside a drawing. The same picture on many shapes is one.
type BoardPicture struct {
	// Hash is the SHA-256 of the bytes, in hex.
	Hash string
	Type string
	Data []byte
	// Shapes are the ids of the shapes that show it, at most maxPictureShapes.
	Shapes []string
}

// ReadBoard is NormalizeBoard for a caller that needs the pictures too: they come out of the walk
// that let them through, so the drawing holds none that is not in the list (spec 128, D92).
func ReadBoard(drawing string) (Board, error) {
	out, err := cleanDrawing(drawing)
	return out, gateError(err)
}

// StoredBoard is the document of a drawing that passed the gate when it was stored. Any other
// drawing goes through NewBoardDocument.
func StoredBoard(drawing string) Node { return boardDocument(drawing) }

// decodedPicture is what a data address of a board holds; its zero value is a picture of draw.io's
// own library, which is no part of the drawing.
type decodedPicture struct {
	mediaType string
	data      []byte
}

// addPicture keeps a picture that was let through, for the shape being cleaned.
func (c *boardCleaner) addPicture(picture decodedPicture) {
	if picture.data == nil {
		return
	}
	sum := sha256.Sum256(picture.data)
	hash := hex.EncodeToString(sum[:])
	i, known := c.known[hash]
	if !known {
		i = len(c.pictures)
		c.known[hash] = i
		c.pictures = append(c.pictures, BoardPicture{Hash: hash, Type: picture.mediaType, Data: picture.data})
	}
	shapes := c.pictures[i].Shapes
	if c.shape != "" && len(shapes) < maxPictureShapes && !slices.Contains(shapes, c.shape) {
		c.pictures[i].Shapes = append(shapes, c.shape)
	}
}

// picture checks a picture of a style and keeps it.
func (c *boardCleaner) picture(source string) error {
	found, err := readBoardPicture(source, false)
	if err != nil {
		return err
	}
	c.addPicture(found)
	return nil
}

// label cleans a text of a shape and keeps the pictures that stay in it. They are read from the
// clean form, where a picture stands in one way only (pictureSource).
func (c *boardCleaner) label(text string, isHTML bool) (string, error) {
	clean, err := cleanBoardLabel(text, isHTML, c.filling())
	if err != nil {
		return "", err
	}
	for _, found := range pictureSource.FindAllString(clean, -1) {
		source := strings.TrimSuffix(strings.TrimPrefix(found, `src="`), `"`)
		picture, err := readBoardPicture(source, true)
		if err != nil {
			return "", err
		}
		c.addPicture(picture)
	}
	return clean, nil
}

// decodeBase64 reads base64 with or without its padding.
func decodeBase64(data string) ([]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		raw, err = base64.RawStdEncoding.DecodeString(data)
	}
	return raw, err
}
