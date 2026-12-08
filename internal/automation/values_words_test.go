// SPDX-License-Identifier: Apache-2.0

package automation

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// The screen has words for every value the server offers, and the guide lists each one, so a person
// is never shown a bare placeholder name, and the help never lacks a value (spec 121, PLT-076).

func TestEveryValueHasWordsOnTheScreen(t *testing.T) {
	raw, err := os.ReadFile("../../web/src/locales/en.json")
	if err != nil {
		t.Fatal(err)
	}
	var words struct {
		RuleChain struct {
			Value     map[string]string `json:"value"`
			ValueKind map[string]string `json:"valueKind"`
		} `json:"ruleChain"`
	}
	if err := json.Unmarshal(raw, &words); err != nil {
		t.Fatal(err)
	}
	for _, def := range catalogue {
		if words.RuleChain.Value[strings.ReplaceAll(def.name, ".", "_")] == "" {
			t.Errorf("the value %s has no words in en.json (ruleChain.value)", def.name)
		}
		if words.RuleChain.ValueKind[def.kind] == "" {
			t.Errorf("the kind %s has no words in en.json (ruleChain.valueKind)", def.kind)
		}
	}
}

func TestTheGuideListsEveryValue(t *testing.T) {
	raw, err := os.ReadFile("../../docs/guide/space-settings.md")
	if err != nil {
		t.Fatal(err)
	}
	guide := string(raw)
	for _, def := range catalogue {
		if !strings.Contains(guide, "`{"+def.name+"}`") {
			t.Errorf("the guide of the settings of a space does not list the value %s", def.name)
		}
	}
}
