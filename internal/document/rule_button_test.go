// SPDX-License-Identifier: Apache-2.0

package document

import (
	"strings"
	"testing"
)

const aRule = "018f0000-0000-7000-8000-000000000001"

func ruleButtonDoc(settings string) []byte {
	return []byte(`{"type":"doc","content":[{"type":"dynamic","attrs":{"kind":"rule_button","settings":` + settings + `}},
		{"type":"paragraph","content":[{"type":"text","text":"Around it."}]}]}`)
}

func TestARuleButtonKeepsItsRuleAndItsWordsOnly(t *testing.T) {
	for name, c := range map[string]struct{ settings, want string }{
		"a rule and words":       {`{"rule":"` + strings.ToUpper(aRule) + `","label":"Ready","page":"` + aRule + `"}`, `"settings":{"label":"Ready","rule":"` + aRule + `"}`},
		"a rule that is no id":   {`{"rule":"../admin","label":"Ready"}`, `"settings":{"label":"Ready"}`},
		"a rule that is no text": {`{"rule":7}`, `"attrs":{"kind":"rule_button"}`},
	} {
		n, err := Normalize(ruleButtonDoc(c.settings))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		raw, err := Marshal(n)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), c.want) {
			t.Errorf("%s: %s", name, raw)
		}
	}
}

// The rule is an id of its own kind: a release and a copy rewrite the settings that name pages.
func TestTheRuleOfAButtonIsNoPage(t *testing.T) {
	if single, lists := DynamicPageSettings(KindRuleButton); len(single)+len(lists) != 0 {
		t.Fatalf("pages of a rule button: %v %v", single, lists)
	}
}

// People without the button would find its words in a snippet, and a file or a public site shows a
// button that does nothing (spec 121, D205).
func TestTheWordsOfARuleButtonReachNoSearchNorFile(t *testing.T) {
	n, err := Normalize(ruleButtonDoc(`{"rule":"` + aRule + `","label":"Readyword"}`))
	if err != nil {
		t.Fatal(err)
	}
	for name, out := range map[string]string{"search": Text(n), "html": ToHTML(n, HTMLOptions{}), "markdown": ToMarkdown(n, nil)} {
		if !strings.Contains(out, "Around it.") {
			t.Fatalf("%s lost the text around the button: %q", name, out)
		}
		for _, hidden := range []string{"Readyword", aRule, "<button"} {
			if strings.Contains(out, hidden) {
				t.Errorf("%s holds %q: %s", name, hidden, out)
			}
		}
	}
}

func TestARuleButtonIsFoundWhereverItStands(t *testing.T) {
	inside, err := Normalize([]byte(`{"type":"doc","content":[{"type":"panel","attrs":{"kind":"info"},"content":[
		{"type":"dynamic","attrs":{"kind":"rule_button"}}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if !HasRuleButton(inside) {
		t.Error("a button in a panel is not found")
	}
	other, err := Normalize([]byte(`{"type":"doc","content":[{"type":"dynamic","attrs":{"kind":"back_to_top"}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if HasRuleButton(other) {
		t.Error("another block counts as a rule button")
	}
}
