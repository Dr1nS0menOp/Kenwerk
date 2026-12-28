// SPDX-License-Identifier: Apache-2.0

// Package officefile knows the files an office item is made of (spec 126, wave OF2): which formats
// there are, what a blank one looks like, whether a file is what its name says, and the words in it.
// It uses the standard library and internal/ziplist only, and treats every file as hostile.
package officefile

import (
	"archive/zip"
	"errors"
	"io"
	"path"
	"strings"

	"github.com/kenwerk/kenwerk/internal/ziplist"
)

// Format is what an office item is, whatever file it came as.
type Format string

// The formats of office items.
const (
	Presentation Format = "presentation"
	Text         Format = "text"
	Spreadsheet  Format = "spreadsheet"
)

var (
	// ErrNotTheFormat means a file is not what its name says, or not an office file at all.
	ErrNotTheFormat = errors.New("officefile: the content does not match the name")
	// ErrTooMuch means a file unpacks to more than is read of one.
	ErrTooMuch = errors.New("officefile: the file unpacks to more than is read")
)

// container is how a kind of file is packed.
type container struct {
	format Format
	// main is the part that holds the content; a file without it is another kind of file.
	main string
	// mimetype is what an Open Document file says of itself in its part of that name.
	mimetype string
}

const (
	openDocumentMain = "content.xml"
	mimetypePart     = "mimetype"
	// maxMimetypeBytes is far past the longest type of an Open Document file.
	maxMimetypeBytes = 256
)

var containers = map[string]container{
	"pptx": {format: Presentation, main: "ppt/presentation.xml"},
	"docx": {format: Text, main: "word/document.xml"},
	"xlsx": {format: Spreadsheet, main: "xl/workbook.xml"},
	"odp":  {format: Presentation, main: openDocumentMain, mimetype: "application/vnd.oasis.opendocument.presentation"},
	"odt":  {format: Text, main: openDocumentMain, mimetype: "application/vnd.oasis.opendocument.text"},
	"ods":  {format: Spreadsheet, main: openDocumentMain, mimetype: "application/vnd.oasis.opendocument.spreadsheet"},
}

// newExtensions are the extensions a new item starts with (spec 126, D13).
var newExtensions = map[Format]string{Presentation: "pptx", Text: "docx", Spreadsheet: "xlsx"}

// IsFormat reports whether there are office items of a format.
func IsFormat(f Format) bool { return newExtensions[f] != "" }

// NewExtension is the extension of the file a new item of a format starts with.
func NewExtension(f Format) string { return newExtensions[f] }

// ExtensionOf is the extension of a file name, in lower case and without its dot.
func ExtensionOf(filename string) string {
	return strings.TrimPrefix(strings.ToLower(path.Ext(filename)), ".")
}

// FormatOf tells the format of a file by its name; false means no office item takes it.
func FormatOf(filename string) (Format, bool) {
	c, ok := containers[ExtensionOf(filename)]
	return c.format, ok
}

// Check refuses a file whose content is not what its name says. It reads the list of parts, up to
// the number a file may have, and unpacks no more than a few bytes, so it is safe on a file no virus
// scanner has seen.
func Check(filename string, file io.ReaderAt, size int64) error {
	want, ok := containers[ExtensionOf(filename)]
	if !ok {
		return ErrNotTheFormat
	}
	archive, err := ziplist.NewReader(file, size, maxParts)
	if errors.Is(err, ziplist.ErrTooMany) {
		return ErrTooMuch
	}
	if err != nil {
		return ErrNotTheFormat
	}
	if partNamed(archive, want.main) == nil {
		return ErrNotTheFormat
	}
	if want.mimetype != "" && !saysType(partNamed(archive, mimetypePart), want.mimetype) {
		return ErrNotTheFormat
	}
	return nil
}

func partNamed(archive *zip.Reader, name string) *zip.File {
	for _, part := range archive.File {
		if part.Name == name {
			return part
		}
	}
	return nil
}

func saysType(part *zip.File, want string) bool {
	if part == nil {
		return false
	}
	r, err := part.Open()
	if err != nil {
		return false
	}
	defer func() { _ = r.Close() }() // only read from
	said, err := io.ReadAll(io.LimitReader(r, maxMimetypeBytes))
	return err == nil && strings.TrimSpace(string(said)) == want
}
