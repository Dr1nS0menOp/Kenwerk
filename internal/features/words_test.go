// SPDX-License-Identifier: Apache-2.0

package features_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/features"
)

// TestEveryExperimentalPartHasPlainWords keeps keys off the screen: Organising lists every part
// the server names, in the words of the interface (spec 069).
func TestEveryExperimentalPartHasPlainWords(t *testing.T) {
	raw, err := os.ReadFile("../../web/src/locales/en.json")
	if err != nil {
		t.Fatal(err)
	}
	var words struct {
		Experimental map[string]string `json:"experimental"`
	}
	if err := json.Unmarshal(raw, &words); err != nil {
		t.Fatal(err)
	}
	for _, part := range features.ExperimentalParts {
		if strings.TrimSpace(words.Experimental["part_"+part]) == "" {
			t.Errorf("%s has no name in en.json", part)
		}
	}
}
