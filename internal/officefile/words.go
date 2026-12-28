// SPDX-License-Identifier: Apache-2.0

package officefile

import (
	"archive/zip"
	"encoding/xml"
	"errors"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/kenwerk/kenwerk/internal/ziplist"
)

// What is read of one file (spec 126, 7.4). A small file can unpack to far more than it is.
const (
	maxWordsBytes          = 1 << 20
	maxUnpackedBytes int64 = 50 << 20
	maxParts               = 2000
	maxNesting             = 256
)

// partKinds name the parts of a Microsoft file that hold words, in the order they are read.
var partKinds = map[string][]*regexp.Regexp{
	"docx": {regexp.MustCompile(`^word/document()\.xml$`), regexp.MustCompile(`^word/header(\d*)\.xml$`),
		regexp.MustCompile(`^word/footer(\d*)\.xml$`), regexp.MustCompile(`^word/footnotes()\.xml$`), regexp.MustCompile(`^word/endnotes()\.xml$`)},
	"pptx": {regexp.MustCompile(`^ppt/slides/slide(\d+)\.xml$`), regexp.MustCompile(`^ppt/notesSlides/notesSlide(\d+)\.xml$`)},
	"xlsx": {regexp.MustCompile(`^xl/sharedStrings()\.xml$`), regexp.MustCompile(`^xl/worksheets/sheet(\d+)\.xml$`)},
}

// Words reads the words of a file for search: the slides and their notes, the text of a document, or
// the text in the cells of a spreadsheet. Past 1 MiB of words the rest is left out.
func Words(filename string, file io.ReaderAt, size int64) (string, error) {
	extension := ExtensionOf(filename)
	kind, ok := containers[extension]
	if !ok {
		return "", ErrNotTheFormat
	}
	archive, err := ziplist.NewReader(file, size, maxParts)
	if errors.Is(err, ziplist.ErrTooMany) {
		return "", ErrTooMuch
	}
	if err != nil {
		return "", ErrNotTheFormat
	}
	reader := wordReader{budget: maxUnpackedBytes, isWord: isWordOfMicrosoft}
	parts := partsOf(archive, partKinds[extension])
	if kind.mimetype != "" {
		reader.isWord = isWordOfOpenDocument
		parts = []*zip.File{partNamed(archive, openDocumentMain)}
	}
	for _, part := range parts {
		if part == nil {
			return "", ErrNotTheFormat
		}
		if err := reader.readPart(part); err != nil {
			return "", err
		}
		if reader.isFull() {
			break
		}
	}
	return reader.words(), nil
}

// partsOf gives the parts that match, kind by kind and by the number in their name.
func partsOf(archive *zip.Reader, kinds []*regexp.Regexp) []*zip.File {
	var out []*zip.File
	for _, kind := range kinds {
		numbers := map[*zip.File]int{}
		var found []*zip.File
		for _, part := range archive.File {
			if match := kind.FindStringSubmatch(part.Name); match != nil {
				// A name without a number comes first; one too long to be a number does too.
				numbers[part], _ = strconv.Atoi(match[1])
				found = append(found, part)
			}
		}
		slices.SortStableFunc(found, func(a, b *zip.File) int { return numbers[a] - numbers[b] })
		out = append(out, found...)
	}
	return out
}

// wordReader gathers the words of the parts of one file.
type wordReader struct {
	text strings.Builder
	// budget is how many bytes may still be unpacked, over all parts together.
	budget int64
	// isWord says whether text directly inside these elements is shown to a reader.
	isWord func(open []xml.StartElement) bool
}

func (r *wordReader) isFull() bool { return r.text.Len() >= maxWordsBytes }

// words gives what was read, cut at a whole character.
func (r *wordReader) words() string {
	text := strings.ToValidUTF8(r.text.String(), "")
	if len(text) > maxWordsBytes {
		text = text[:maxWordsBytes]
		for !utf8.ValidString(text) {
			text = text[:len(text)-1]
		}
	}
	return strings.TrimSpace(text)
}

func (r *wordReader) readPart(part *zip.File) error {
	body, err := part.Open()
	if err != nil {
		return ErrNotTheFormat
	}
	defer func() { _ = body.Close() }() // only read from
	limited := &io.LimitedReader{R: body, N: r.budget + 1}
	err = r.readWords(xml.NewDecoder(limited))
	r.budget = limited.N - 1
	if r.budget < 0 {
		return ErrTooMuch
	}
	return err
}

// breaks are the elements after which a new word begins.
var breaks = []string{"p", "h", "tab", "br", "cr", "s", "line-break", "si", "is", "v", "table-cell", "tc"}

func (r *wordReader) readWords(dec *xml.Decoder) error {
	dec.Strict = false
	// A part in another encoding is read as it is: its markup is still plain, and wrong letters in
	// search are better than none.
	dec.CharsetReader = func(_ string, input io.Reader) (io.Reader, error) { return input, nil }
	var open []xml.StartElement
	for !r.isFull() {
		token, err := dec.RawToken()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return ErrNotTheFormat
		}
		if open, err = r.take(token, open); err != nil {
			return err
		}
	}
	return nil
}

// take reads one token among the elements that are open, and gives those that are open after it.
func (r *wordReader) take(token xml.Token, open []xml.StartElement) ([]xml.StartElement, error) {
	switch t := token.(type) {
	case xml.StartElement:
		if len(open) == maxNesting {
			return nil, ErrTooMuch
		}
		return append(open, t.Copy()), nil
	case xml.EndElement:
		if slices.Contains(breaks, t.Name.Local) {
			r.text.WriteByte('\n')
		}
		if len(open) > 0 {
			return open[:len(open)-1], nil
		}
	case xml.CharData:
		if r.isWord(open) {
			r.text.Write(t)
		}
	}
	return open, nil
}

// isWordOfMicrosoft takes the text runs of a document and a slide, and the strings of a sheet. A
// number in a cell is no word, and a reading aid above a word is not part of it.
func isWordOfMicrosoft(open []xml.StartElement) bool {
	if len(open) == 0 || slices.ContainsFunc(open, func(e xml.StartElement) bool { return e.Name.Local == "rPh" }) {
		return false
	}
	switch open[len(open)-1].Name.Local {
	case "t":
		return true
	case "v":
		return len(open) > 1 && attributeOf(open[len(open)-2], "t") == "str"
	}
	return false
}

// isWordOfOpenDocument takes what stands in a paragraph or a heading.
func isWordOfOpenDocument(open []xml.StartElement) bool {
	return slices.ContainsFunc(open, func(e xml.StartElement) bool {
		return e.Name.Space == "text" && (e.Name.Local == "p" || e.Name.Local == "h")
	})
}

func attributeOf(e xml.StartElement, name string) string {
	for _, a := range e.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}
