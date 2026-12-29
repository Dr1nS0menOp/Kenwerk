// SPDX-License-Identifier: Apache-2.0

package spelling

import (
	"slices"
	"strings"
	"unicode"
)

// Sought is a word to mark in a text, the way a search asked for it.
type Sought struct {
	Word string
	Ask  Ask
}

// Marks are the words a search marks in a text that PostgreSQL has marked already: it knows words
// as they were typed only, and a word inside a run of signs not at all.
type Marks struct {
	// Start and End stand around a marked word.
	Start, End string
	Words      []Sought
}

// Add marks what is not marked yet. The text keeps every letter as it was written.
func (m Marks) Add(text string) string {
	if len(m.Words) == 0 {
		return text
	}
	var out strings.Builder
	for text != "" {
		open, marked, found := strings.Cut(text, m.Start)
		out.WriteString(m.inPlain(open))
		if !found {
			break
		}
		word, rest, closed := strings.Cut(marked, m.End)
		out.WriteString(m.Start + word)
		if !closed {
			break
		}
		out.WriteString(m.End)
		text = rest
	}
	return out.String()
}

// inPlain marks the words of text that holds no marks.
func (m Marks) inPlain(text string) string {
	var out strings.Builder
	at := 0
	for _, word := range Words(text, nil) {
		start := at + strings.Index(text[at:], word)
		out.WriteString(text[at:start])
		for _, r := range runsOf(word) {
			if r.unspaced {
				out.WriteString(m.inSigns(r.text))
			} else {
				out.WriteString(m.wholeWord(r.text))
			}
		}
		at = start + len(word)
	}
	out.WriteString(text[at:])
	return out.String()
}

func (m Marks) wholeWord(word string) string {
	if slices.ContainsFunc(m.Words, func(s Sought) bool { return s.is(word) }) {
		return m.Start + word + m.End
	}
	return word
}

// is says whether the sought word finds a written one.
func (s Sought) is(written string) bool {
	runs := runsOf(Normal(s.Word))
	for i, r := range runs {
		if r.unspaced {
			continue
		}
		have, asked := s.compared(written, r.text, len(runs) == 1)
		mayGoOn := s.Ask.Prefix && i == len(runs)-1
		if slices.Contains(asked, have) || (mayGoOn && slices.ContainsFunc(asked, func(form string) bool { return strings.HasPrefix(have, form) })) {
			return true
		}
	}
	return false
}

// compared is a written word, and what the sought one may be, both in the spelling to compare them
// in. The forms are those of a whole word, so they need the sought text to be one.
func (s Sought) compared(written, sought string, whole bool) (have string, asked []string) {
	if !s.Ask.AsTyped {
		have, asked = Fold(written), []string{Fold(sought)}
		if s.Ask.Forms != nil && whole {
			asked = s.Ask.Forms(asked[0])
		}
		return have, asked
	}
	return Normal(written), []string{sought}
}

// inSigns marks the sought runs inside a run of signs without spaces.
func (m Marks) inSigns(text string) string {
	var out strings.Builder
	for text != "" {
		at, length := m.nextRun(text)
		if at < 0 {
			break
		}
		out.WriteString(text[:at] + m.Start + text[at:at+length] + m.End)
		text = text[at+length:]
	}
	out.WriteString(text)
	return out.String()
}

// nextRun is where the first sought run stands in text and how long it is, the longest where
// several start at one place, or -1.
func (m Marks) nextRun(text string) (at, length int) {
	at = -1
	for _, s := range m.Words {
		for _, r := range runsOf(Normal(s.Word)) {
			if !r.unspaced {
				continue
			}
			if i := strings.Index(text, r.text); i >= 0 && (at < 0 || i < at || (i == at && len(r.text) > length)) {
				at, length = i, len(r.text)
			}
		}
	}
	return at, length
}

// writtenAs are the signs a letter without accents may stand for, as a set of a regular
// expression, and pairs the signs that are written as two letters.
var writtenAs, pairs = writtenForms()

func writtenForms() (letters, two map[string]string) {
	letters, two = map[string]string{}, map[string]string{}
	for _, scope := range [][2]rune{{0x00c0, 0x024f}, {0x0370, 0x03ff}, {0x0400, 0x045f}, {0x1e00, 0x1fff}} {
		for r := scope[0]; r <= scope[1]; r++ {
			if !unicode.IsLetter(r) {
				continue
			}
			sign, folded := string(r), Fold(string(r))
			switch {
			case folded == strings.ToLower(sign):
			case len([]rune(folded)) == 1:
				letters[folded] += sign
			case len([]rune(folded)) == 2:
				two[folded] += sign
			}
		}
	}
	return letters, two
}

// anyMark stands for the marks that may follow a letter as signs of their own.
const anyMark = `[\u0300-\u036f]*`

// Pattern is a regular expression of PostgreSQL that finds a letter-by-letter spelling of word,
// with or without accents. Letters and digits are all that ever gets into it.
func Pattern(word string) string {
	var out strings.Builder
	signs := []rune(Fold(word))
	for i := 0; i < len(signs); i++ {
		if i+1 < len(signs) {
			if joined := pairs[string(signs[i:i+2])]; joined != "" {
				out.WriteString(`(?:[` + joined + `]|` + letterPattern(signs[i]) + letterPattern(signs[i+1]) + `)` + anyMark)
				i++
				continue
			}
		}
		out.WriteString(letterPattern(signs[i]))
	}
	return out.String()
}

func letterPattern(r rune) string {
	if isUnspaced(r) || unicode.IsDigit(r) {
		return string(r)
	}
	return `[` + string(r) + writtenAs[string(r)] + `]` + anyMark
}

const (
	// maxPatternSigns is how much of a word a regular expression holds: a letter is a set of all
	// its accents there, up to 200 bytes.
	maxPatternSigns = 64
	// maxFinderBytes bounds the whole regular expression of a Finder.
	maxFinderBytes = 16 << 10
)

// StartOf is the part of a word that a regular expression holds, and whether that is all of it.
func StartOf(word string) (start string, whole bool) {
	signs := []rune(word)
	if len(signs) <= maxPatternSigns {
		return word, true
	}
	return string(signs[:maxPatternSigns]), false
}

// Finder is a regular expression of PostgreSQL that finds the first of the sought words, or empty
// when there are none. Words past what it may hold are left out: an excerpt then starts elsewhere.
func (m Marks) Finder() string {
	var out strings.Builder
	for _, s := range m.Words {
		for _, way := range s.patterns() {
			if out.Len()+len(way) >= maxFinderBytes {
				return out.String()
			}
			if out.Len() > 0 {
				out.WriteString("|")
			}
			out.WriteString(way)
		}
	}
	return out.String()
}

// patterns are the regular expressions of a word: as typed, or one for each of its forms.
func (s Sought) patterns() []string {
	word, whole := StartOf(s.Word)
	if HasUnspaced(word) {
		return []string{Normal(word)}
	}
	end := `\M`
	if s.Ask.Prefix || !whole {
		end = ""
	}
	if s.Ask.AsTyped {
		return []string{`\m` + Normal(word) + end}
	}
	forms := []string{Fold(word)}
	if s.Ask.Forms != nil {
		forms = s.Ask.Forms(forms[0])
	}
	out := make([]string, len(forms))
	for i, form := range forms {
		out[i] = `\m` + Pattern(form) + end
	}
	return out
}
