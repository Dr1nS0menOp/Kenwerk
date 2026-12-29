// SPDX-License-Identifier: Apache-2.0

package document

import (
	"strings"
	"testing"
)

const aFilterList = `{"type":"dynamic","attrs":{"kind":"filter_list","settings":{"labels":["a|b","<c> & d"],"max":10,"this_space":true},"width":"wide"}}`

// throughMarkdown writes a document with its live blocks as code and reads it back.
func throughMarkdown(t *testing.T, doc, before Node) (string, Node, []string) {
	t.Helper()
	markdown := ToMarkdown(LiveBlocksAsCode(doc), nil)
	read, warnings := FromMarkdown([]byte(markdown), nil)
	read, more := LiveBlocksFromCode(read, before)
	raw, err := Marshal(read)
	if err != nil {
		t.Fatal(err)
	}
	again, err := Normalize(raw)
	if err != nil {
		t.Fatalf("%v\n%s", err, markdown)
	}
	return markdown, again, append(warnings, more...)
}

func TestALiveBlockComesBackAsItWas(t *testing.T) {
	for name, blocks := range map[string]string{
		"on the page":        aFilterList,
		"without settings":   `{"type":"dynamic","attrs":{"kind":"toc"}}`,
		"in a list":          `{"type":"bulletList","content":[{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"x"}]},` + aFilterList + `]}]}`,
		"in a task":          `{"type":"taskList","content":[{"type":"taskItem","attrs":{"checked":false},"content":[{"type":"paragraph","content":[{"type":"text","text":"x"}]},` + aFilterList + `]}]}`,
		"in a panel":         `{"type":"panel","attrs":{"kind":"info"},"content":[` + aFilterList + `]}`,
		"in a cell":          tableOf(rowOf(headOf("A"), headOf("B")), rowOf(`{"type":"tableCell","content":[`+aFilterList+`]}`, cellOf("1"))),
		"in a cell of lines": tableOf(rowOf(headOf("A")), rowOf(`{"type":"tableCell","content":[{"type":"paragraph","content":[{"type":"text","text":"x"},{"type":"hardBreak"},{"type":"text","text":"y"}]},`+aFilterList+`]}`)),
		"in a cell of text":  tableOf(rowOf(headOf("A")), rowOf(`{"type":"tableCell","content":[{"type":"paragraph","content":[{"type":"text","text":"x"}]},`+aFilterList+`,{"type":"paragraph","content":[{"type":"text","text":"y"}]}]}`)),
	} {
		first := normalized(t, blocks)
		markdown, again, warnings := throughMarkdown(t, first, Node{})
		if asJSON(t, again) != asJSON(t, first) || len(warnings) != 0 {
			t.Errorf("%s: %v\n%s\nfirst:  %s\nsecond: %s", name, warnings, markdown, asJSON(t, first), asJSON(t, again))
		}
		if left := NotInMarkdown(LiveBlocksAsCode(first)); len(left) != 0 {
			t.Errorf("%s: said to be left out: %v", name, left)
		}
	}
}

func TestCodeAPersonWroteDoesNotBecomeALiveBlock(t *testing.T) {
	first := normalized(t, `{"type":"codeBlock","attrs":{"language":"`+LiveBlockLanguage+`"},"content":[{"type":"text","text":"{\"kind\":\"toc\"}"}]}`)
	if _, again, _ := throughMarkdown(t, first, first); len(LiveBlocks(again)) != 0 {
		t.Fatalf("code became a live block: %s", asJSON(t, again))
	}
}

// Code in a cell has no language, so what a person typed there is told apart by a space.
func TestCodeAPersonTypedInACellDoesNotBecomeALiveBlock(t *testing.T) {
	for _, typed := range []string{`kenwerk-block {\"kind\":\"toc\"}`, `kenwerk-block  {\"kind\":\"toc\"}`} {
		code := `{"type":"paragraph","content":[{"type":"text","text":"` + typed + `","marks":[{"type":"code"}]}]}`
		first := normalized(t, tableOf(rowOf(headOf("A")), rowOf(`{"type":"tableCell","content":[`+code+`]}`)))
		if markdown, again, warnings := throughMarkdown(t, first, first); asJSON(t, again) != asJSON(t, first) || len(warnings) != 0 {
			t.Errorf("%v\n%s\nfirst:  %s\nsecond: %s", warnings, markdown, asJSON(t, first), asJSON(t, again))
		}
	}
}

// A code block in a cell is written as lines of code, which is told when the page is read.
func TestACodeBlockInACellDoesNotBecomeALiveBlock(t *testing.T) {
	for name, attrs := range map[string]string{"plain": "", "in the language": `"attrs":{"language":"` + LiveBlockLanguage + `"},`} {
		code := `{"type":"codeBlock",` + attrs + `"content":[{"type":"text","text":"one\nkenwerk-block {\"kind\":\"toc\"}"}]}`
		first := normalized(t, tableOf(rowOf(headOf("A")), rowOf(`{"type":"tableCell","content":[`+code+`]}`)))
		markdown, again, _ := throughMarkdown(t, first, first)
		if len(LiveBlocks(again)) != 0 || !strings.Contains(asJSON(t, again), `kenwerk-block {\"kind\":\"toc\"}`) {
			t.Errorf("%s: %s\n%s", name, markdown, asJSON(t, again))
		}
	}
}

func TestOnlyAButtonThePageHadComesBack(t *testing.T) {
	button := func(rule string) Node {
		return normalized(t, `{"type":"dynamic","attrs":{"kind":"rule_button","settings":{"label":"Go","rule":"`+rule+`"}}}`)
	}
	mine, other := button("0193a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b"), button("0193a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5c")
	if _, again, warnings := throughMarkdown(t, mine, mine); len(LiveBlocks(again)) != 1 || len(warnings) != 0 {
		t.Errorf("the button of the page is gone: %v %s", warnings, asJSON(t, again))
	}
	for name, before := range map[string]Node{"a new page": {}, "a page with another button": other} {
		if _, again, warnings := throughMarkdown(t, mine, before); len(LiveBlocks(again)) != 0 || len(warnings) != 1 || !strings.Contains(warnings[0], "button") {
			t.Errorf("%s: a button was added: %v %s", name, warnings, asJSON(t, again))
		}
	}
}

func TestALiveBlockThatCannotBeReadStaysCodeAndIsReported(t *testing.T) {
	for code, said := range map[string]string{
		"not json":                 "stays code",
		`{"kind":"no_such_block"}`: "stays code",
		`{"kind":"child_pages","settings":{"max":10,"colour":"red"}}`: "left out",
		`{"kind":"child_pages","settings":{"max":10000,"levels":2}}`:  "left out",
	} {
		doc, _ := FromMarkdown([]byte("```"+LiveBlockLanguage+"\n"+code+"\n```\n"), nil)
		got, warnings := LiveBlocksFromCode(doc, Node{})
		if len(warnings) != 1 || !strings.Contains(warnings[0], said) || (len(LiveBlocks(got)) == 1) != (said == "left out") {
			t.Errorf("%s: %v %s", code, warnings, asJSON(t, got))
		}
	}
}

// Whoever does not ask for it gets no live blocks from Markdown: an AI answer, a paste, an import.
func TestReadingMarkdownAloneMakesNoLiveBlock(t *testing.T) {
	doc, _ := FromMarkdown([]byte("```"+LiveBlockLanguage+"\n{\"kind\":\"toc\"}\n```\n"), nil)
	if len(LiveBlocks(doc)) != 0 || doc.Content[0].Type != TypeCodeBlock {
		t.Fatalf("read as %s", asJSON(t, doc))
	}
}
