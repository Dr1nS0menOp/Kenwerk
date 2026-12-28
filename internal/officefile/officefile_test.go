// SPDX-License-Identifier: Apache-2.0

package officefile

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
)

type part struct{ name, body string }

func pack(t testing.TB, parts ...part) []byte {
	t.Helper()
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	for _, p := range parts {
		f, err := w.Create(p.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(p.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func check(filename string, raw []byte) error {
	return Check(filename, bytes.NewReader(raw), int64(len(raw)))
}

func words(filename string, raw []byte) (string, error) {
	return Words(filename, bytes.NewReader(raw), int64(len(raw)))
}

func TestABlankFileIsWellFormedAndPassesItsOwnCheck(t *testing.T) {
	for _, format := range []Format{Presentation, Text, Spreadsheet} {
		raw, err := Blank(format)
		if err != nil {
			t.Fatal(err)
		}
		name := "new." + NewExtension(format)
		if err := check(name, raw); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if got, err := words(name, raw); got != "" || err != nil {
			t.Errorf("%s holds the words %q, %v", name, got, err)
		}
		archive, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
		if err != nil {
			t.Fatal(err)
		}
		if first := archive.File[0].Name; first != contentTypesPart {
			t.Errorf("%s starts with %s", name, first)
		}
		for _, p := range archive.File {
			wantWellFormed(t, name, p)
		}
	}
	if _, err := Blank("drawing"); err == nil {
		t.Error("there is a blank file for a format nobody knows")
	}
}

func wantWellFormed(t *testing.T, name string, p *zip.File) {
	t.Helper()
	r, err := p.Open()
	if err != nil {
		t.Fatal(err)
	}
	for dec := xml.NewDecoder(r); ; {
		if _, err := dec.Token(); errors.Is(err, io.EOF) {
			return
		} else if err != nil {
			t.Fatalf("%s, %s: %v", name, p.Name, err)
		}
	}
}

func TestAFileThatIsNotWhatItsNameSaysIsRefused(t *testing.T) {
	docx := pack(t, part{"word/document.xml", "<d/>"})
	odt := pack(t, part{"mimetype", "application/vnd.oasis.opendocument.text"}, part{"content.xml", "<d/>"})
	for name, raw := range map[string][]byte{
		"a program.exe":    docx,
		"no extension":     docx,
		"a page.docx":      []byte("<html>"),
		"an empty.docx":    {},
		"a deck.pptx":      docx,
		"a sheet.xlsx":     docx,
		"another.odp":      odt,
		"untyped.odt":      pack(t, part{"content.xml", "<d/>"}),
		"with macros.docm": docx,
	} {
		if err := check(name, raw); !errors.Is(err, ErrNotTheFormat) {
			t.Errorf("%s: %v, want ErrNotTheFormat", name, err)
		}
	}
	if err := check("A.DOCX", docx); err != nil {
		t.Errorf("a name in capitals: %v", err)
	}
	if err := check("a.odt", odt); err != nil {
		t.Errorf("an Open Document file: %v", err)
	}
}

func TestTheWordsOfEachKindOfFileAreFound(t *testing.T) {
	odf := func(kind, body string) []byte {
		return pack(t, part{"mimetype", "application/vnd.oasis.opendocument." + kind},
			part{"content.xml", `<office:body xmlns:text="t"><text:p>` + body + `</text:p><x>hidden</x></office:body>`})
	}
	for name, tc := range map[string]struct {
		raw  []byte
		want string
	}{
		"a.docx": {pack(t, part{"word/footnotes.xml", `<w:p><w:t>below</w:t></w:p>`},
			part{"word/document.xml", `<w:p><w:r><w:t>Hel</w:t></w:r><w:r><w:t>lo</w:t></w:r></w:p><w:p><w:delText>gone</w:delText><w:t>there</w:t></w:p>`}),
			"Hello there below"},
		"a.pptx": {pack(t, part{"ppt/slides/slide10.xml", `<a:p><a:t>ten</a:t></a:p>`}, part{"ppt/slides/slide2.xml", `<a:p><a:t>two</a:t></a:p>`},
			part{"ppt/notesSlides/notesSlide1.xml", `<a:p><a:t>note</a:t></a:p>`}, part{"ppt/slideLayouts/slideLayout1.xml", `<a:p><a:t>layout</a:t></a:p>`}),
			"two ten note"},
		"a.xlsx": {pack(t, part{"xl/sharedStrings.xml", `<si><t>Total</t></si><si><r><t>Net</t></r><rPh><t>aid</t></rPh></si>`},
			part{"xl/worksheets/sheet1.xml", `<c><v>42</v></c><c t="str"><v>made</v></c><c t="inlineStr"><is><t>typed</t></is></c>`}),
			"Total Net made typed"},
		"a.odt": {odf("text", `one<text:tab/>two &amp; three`), "one two & three"},
		"a.odp": {odf("presentation", "slide"), "slide"},
		"a.ods": {odf("spreadsheet", "cell"), "cell"},
	} {
		got, err := words(name, tc.raw)
		if err != nil || strings.Join(strings.Fields(got), " ") != tc.want {
			t.Errorf("%s: %q, %v, want %q", name, got, err, tc.want)
		}
	}
}

func TestAFileThatUnpacksToTooMuchIsNotReadToItsEnd(t *testing.T) {
	spaces := strings.Repeat(" ", int(maxUnpackedBytes)+1)
	if _, err := words("a.docx", pack(t, part{"word/document.xml", "<a>" + spaces + "</a>"})); !errors.Is(err, ErrTooMuch) {
		t.Errorf("one large part: %v", err)
	}
	half := strings.Repeat(" ", int(maxUnpackedBytes)/2+1)
	two := pack(t, part{"word/document.xml", "<a>" + half + "</a>"}, part{"word/footnotes.xml", "<a>" + half + "</a>"})
	if _, err := words("a.docx", two); !errors.Is(err, ErrTooMuch) {
		t.Errorf("two parts that are too large together: %v", err)
	}
	deep := strings.Repeat("<a>", maxNesting+1)
	if _, err := words("a.docx", pack(t, part{"word/document.xml", deep})); !errors.Is(err, ErrTooMuch) {
		t.Errorf("elements in elements: %v", err)
	}
	many := make([]part, maxParts+1)
	for i := range many {
		many[i] = part{fmt.Sprintf("word/%d.xml", i), ""}
	}
	many[0].name = "word/document.xml"
	raw := pack(t, many...)
	if _, err := words("a.docx", raw); !errors.Is(err, ErrTooMuch) {
		t.Errorf("words of too many parts: %v", err)
	}
	if err := check("a.docx", raw); !errors.Is(err, ErrTooMuch) {
		t.Errorf("a check of too many parts: %v", err)
	}
}

// measured counts the bytes read from a file.
type measured struct {
	io.ReaderAt
	read int
}

func (m *measured) ReadAt(p []byte, offset int64) (int, error) {
	n, err := m.ReaderAt.ReadAt(p, offset)
	m.read += n
	return n, err
}

// The list of parts takes several times its size in memory once it is read, so a file with far too many
// parts is refused before that.
func TestTheListOfTooManyPartsIsNotReadToItsEnd(t *testing.T) {
	many := []part{{"word/document.xml", "<d/>"}}
	for i := range 60_000 {
		many = append(many, part{fmt.Sprintf("word/%d.xml", i), ""})
	}
	raw := pack(t, many...)
	for name, read := range map[string]func(file io.ReaderAt, size int64) error{
		"Check": func(file io.ReaderAt, size int64) error { return Check("a.docx", file, size) },
		"Words": func(file io.ReaderAt, size int64) error { _, err := Words("a.docx", file, size); return err },
	} {
		file := &measured{ReaderAt: bytes.NewReader(raw)}
		if err := read(file, int64(len(raw))); !errors.Is(err, ErrTooMuch) {
			t.Errorf("%s: %v, want ErrTooMuch", name, err)
		}
		if file.read > 512<<10 {
			t.Errorf("%s read %d of %d bytes", name, file.read, len(raw))
		}
	}
}

func TestWordsStopAtTheirLimitOnAWholeCharacter(t *testing.T) {
	text := "x" + strings.Repeat("é", maxWordsBytes)
	got, err := words("a.docx", pack(t, part{"word/document.xml", "<w:t>" + text + "</w:t>"}))
	if err != nil || len(got) != maxWordsBytes-1 || !strings.HasPrefix(text, got) {
		t.Errorf("%d bytes, %v, want %d", len(got), err, maxWordsBytes-1)
	}
}

func TestABrokenPartGivesNoWords(t *testing.T) {
	for name, body := range map[string]string{"cut off": "<w:t>a</w:t><w:", "no XML": "<<<"} {
		if _, err := words("a.docx", pack(t, part{"word/document.xml", body})); !errors.Is(err, ErrNotTheFormat) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := words("a.odt", pack(t, part{"other.xml", "<a/>"})); !errors.Is(err, ErrNotTheFormat) {
		t.Errorf("an Open Document file without its content: %v", err)
	}
}

func FuzzWords(f *testing.F) {
	for _, format := range []Format{Presentation, Text, Spreadsheet} {
		raw, err := Blank(format)
		if err != nil {
			f.Fatal(err)
		}
		f.Add("a."+NewExtension(format), raw)
	}
	f.Add("a.odt", pack(f, part{"content.xml", `<text:p>a</text:p>`}))
	f.Fuzz(func(t *testing.T, name string, raw []byte) {
		got, err := words(name, raw)
		if err == nil && len(got) > maxWordsBytes {
			t.Errorf("%d bytes of words", len(got))
		}
		_ = check(name, raw) // it only must not panic
	})
}
