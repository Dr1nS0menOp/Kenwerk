// SPDX-License-Identifier: Apache-2.0

package document

import "testing"

func TestWikiLinksAreReadWhereTheyAreMeant(t *testing.T) {
	links := Links{Title: func(title string) (string, bool) { return "/pages/" + title, title == "Gamma" }}
	const linked = `{"type":"link","attrs":{"href":"/pages/Gamma"}}`
	for source, want := range map[string]string{
		"[[Gamma]]":            `[{"type":"text","text":"Gamma","marks":[` + linked + `]}]`,
		"[[ Gamma | that ]]":   `[{"type":"text","text":"that","marks":[` + linked + `]}]`,
		"see [[Nope]]":         `[{"type":"text","text":"see Nope"}]`,
		"![[Gamma]]":           `[{"type":"text","text":"!"},{"type":"text","text":"Gamma","marks":[` + linked + `]}]`,
		`\[\[Gamma\]\]`:        `[{"type":"text","text":"[[Gamma]]"}]`,
		`\[[Gamma]]`:           `[{"type":"text","text":"[[Gamma]]"}]`,
		"`[[Gamma]]`":          `[{"type":"text","text":"[[Gamma]]","marks":[{"type":"code"}]}]`,
		"[[1]](https://a.com)": `[{"type":"text","text":"[1]","marks":[{"type":"link","attrs":{"href":"https://a.com"}}]}]`,
	} {
		n, _ := FromMarkdownLinked([]byte(source), nil, links)
		if got := asJSON(t, Node{Type: TypeParagraph, Content: n.Content[0].Content}); got != `{"type":"paragraph","content":`+want+`}` {
			t.Errorf("%s was read as %s", source, got)
		}
	}
	cell, _ := FromMarkdownLinked([]byte("| A |\n| --- |\n| [[Gamma\\|that]] |\n"), nil, links)
	if BlockText(cell) != "A that" {
		t.Errorf("in a cell it was read as %q", BlockText(cell))
	}
}

// Brackets a person typed are written with backslashes, so an export that is imported keeps them.
func TestTypedBracketsAreNoWikiLinkAfterAnExport(t *testing.T) {
	links := Links{Title: func(string) (string, bool) { return "/pages/x", true }}
	first := normalized(t, `{"type":"paragraph","content":[{"type":"text","text":"type [[Gamma]] here"}]}`)
	again, _ := FromMarkdownLinked([]byte(ToMarkdown(first, nil)), nil, links)
	if asJSON(t, again) != asJSON(t, first) {
		t.Fatalf("became %s", asJSON(t, again))
	}
}
