// SPDX-License-Identifier: Apache-2.0

package identity_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/identity"
)

// The server has no translations: the screens take the words of every scope and resource from
// the web's translation file, keyed by the names the catalogue gives (spec 129, D26). This test
// is what fails when a scope or a resource gets no words.

type scopeTexts struct {
	Words     map[string]string `json:"scopeWords"`
	Resources map[string]struct {
		Name  string `json:"name"`
		About string `json:"about"`
	} `json:"scopeResources"`
	Actions map[string]string `json:"scopeActions"`
}

func readScopeTexts(t *testing.T) scopeTexts {
	t.Helper()
	raw, err := os.ReadFile("../../web/src/locales/en.json")
	if err != nil {
		t.Fatal(err)
	}
	var texts scopeTexts
	if err := json.Unmarshal(raw, &texts); err != nil {
		t.Fatal(err)
	}
	return texts
}

// wordKey is the key of a name in the translation file: a colon or a dot would split it.
var wordKey = strings.NewReplacer(":", "_", ".", "_").Replace

func TestEveryScopeOfTheCatalogueHasWords(t *testing.T) {
	texts := readScopeTexts(t)
	seen := map[string]bool{}
	for _, scope := range identity.Catalogue() {
		seen[wordKey(scope.Name)] = true
		if texts.Words[wordKey(scope.Name)] == "" {
			t.Errorf("scope %s has no words", scope.Name)
		}
		if scope.Style == identity.StyleGranular && texts.Actions[scope.Action] == "" {
			t.Errorf("action %s has no word", scope.Action)
		}
	}
	for key := range texts.Words {
		if !seen[key] {
			t.Errorf("words for %s, which is no scope", key)
		}
	}
}

func TestEveryResourceOfTheCatalogueHasANameOfItsOwnAndALineOfWords(t *testing.T) {
	texts := readScopeTexts(t)
	seen, names := map[string]bool{}, map[string]string{}
	for _, resource := range identity.ScopeResources() {
		key := wordKey(resource.Name)
		seen[key] = true
		words := texts.Resources[key]
		if words.Name == "" || words.About == "" {
			t.Errorf("resource %s has no name or no words", resource.Name)
		}
		// The boxes of the matrix are named by their resource and action.
		if other, twice := names[words.Name]; twice {
			t.Errorf("resources %s and %s have the same name %q", other, resource.Name, words.Name)
		}
		names[words.Name] = resource.Name
	}
	for key := range texts.Resources {
		if !seen[key] {
			t.Errorf("words for %s, which is no resource", key)
		}
	}
}
