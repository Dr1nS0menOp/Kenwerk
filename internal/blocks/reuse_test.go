// SPDX-License-Identifier: Apache-2.0

package blocks

import (
	"fmt"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/document"
)

func filledText(text string, values map[string]string) string {
	nodes := []document.Node{{Type: document.TypeParagraph, Content: []document.Node{{Type: document.TypeText, Text: text}}}}
	return fillBlanks(nodes, values)[0].Content[0].Text
}

func TestABlankGetsItsValue(t *testing.T) {
	got := filledText("Dear {{name}}, {{day}} at {{time}}. {{unknown}}", map[string]string{"name": "Ada", "day": "Monday", "time": ""})
	if want := "Dear Ada, Monday at . {{unknown}}"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestAValueThatHoldsABlankIsNotFilledAgain(t *testing.T) {
	got := filledText("{{a}} {{b}}", map[string]string{"a": "{{b}}{{b}}", "b": "{{a}}{{a}}"})
	if want := "{{b}}{{b}} {{a}}{{a}}"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestFilledTextsStayWithinTheirLimitTogether(t *testing.T) {
	value := strings.Repeat("x", 200)
	line := strings.Repeat("{{a}}", 100)
	nodes := make([]document.Node, 200)
	for i := range nodes {
		nodes[i] = document.Node{Type: document.TypeText, Text: line}
	}
	size, left := 0, 0
	for i, n := range fillBlanks(nodes, map[string]string{"a": value, "b": "never asked"}) {
		switch n.Text {
		case line:
			left++
		case strings.Repeat(value, 100):
			size += len(n.Text)
		default:
			t.Fatalf("text %d is filled halfway: %d bytes", i, len(n.Text))
		}
	}
	if size > maxFilledText || size < maxFilledText-100*len(value) || left == 0 {
		t.Errorf("filled %d bytes and left %d texts as they were, the limit is %d", size, left, maxFilledText)
	}
}

func TestManyValuesThatNameEachOtherKeepATextSmall(t *testing.T) {
	values := map[string]string{}
	for i := range 12 {
		values[fmt.Sprintf("n%d", i)] = fmt.Sprintf("{{n%d}}{{n%d}}", (i+1)%12, (i+5)%12)
	}
	if got := filledText("{{n0}}", values); got != values["n0"] {
		t.Errorf("one blank became %d bytes", len(got))
	}
}
