// SPDX-License-Identifier: Apache-2.0

package document

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

const (
	wordingID = "01937a1e-0000-7000-8000-000000000001"
	wordingBy = "01937a1e-0000-7000-8000-0000000000aa"
)

func wordingOf(t *testing.T, content string) string {
	t.Helper()
	n, err := NormalizeWorking([]byte(`{"type":"doc","content":[` + content + `]}`))
	if err != nil {
		t.Fatal(err)
	}
	all, err := Wordings(n)
	if err != nil || len(all) != 1 {
		t.Fatalf("%v, %v", all, err)
	}
	return all[uuid.MustParse(wordingID)]
}

func TestTheWordingOfAProposalChangesWithEverythingItWouldDo(t *testing.T) {
	inserted := func(words, more string) string {
		return `{"type":"paragraph","content":[{"type":"text","text":"Around "},{"type":"text","text":"` + words +
			`","marks":[` + more + `{"type":"proposedInsertion","attrs":{"id":"` + wordingID + `","by":"` + wordingBy + `"}}]}]}`
	}
	node := func(change, attrs, words string) string {
		return `{"type":"heading","attrs":{` + attrs + `"proposal":{"change":"` + change + `","id":"` + wordingID + `","by":"` + wordingBy +
			`","was":{"attrs":{"level":1}}}},"content":[{"type":"text","text":"` + words + `"}]}`
	}
	long := strings.Repeat("words ", 100)
	first := `{"type":"paragraph"},`
	for name, pair := range map[string][2]string{
		"far into long words":            {inserted(long+"one", ""), inserted(long+"two", "")},
		"formatting":                     {inserted("word", ""), inserted("word", `{"type":"bold"},`)},
		"what an added block says":       {node("insert", `"level":2,`, "One"), node("insert", `"level":2,`, "Two")},
		"the settings of an added block": {node("insert", `"level":2,`, "One"), node("insert", `"level":3,`, "One")},
		"settings":                       {node("attrs", `"level":2,`, "One"), node("attrs", `"level":3,`, "One")},
	} {
		if wordingOf(t, pair[0]) == wordingOf(t, pair[1]) {
			t.Errorf("%s: a change is not seen", name)
		}
	}
	for name, pair := range map[string][2]string{
		"words around it":                {inserted("word", ""), `{"type":"paragraph","content":[{"type":"text","text":"Before"}]},` + inserted("word", "")},
		"words of a block with settings": {node("attrs", `"level":2,`, "One"), node("attrs", `"level":2,`, "Two")},
		"words after a proposed break":   {first + node("split", `"level":2,`, "One"), first + node("split", `"level":2,`, "Two")},
	} {
		if wordingOf(t, pair[0]) != wordingOf(t, pair[1]) {
			t.Errorf("%s: something it would not do counts as a change", name)
		}
	}
}
