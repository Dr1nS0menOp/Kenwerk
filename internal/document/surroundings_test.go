// SPDX-License-Identifier: Apache-2.0

package document_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/document"
)

func paragraphOf(runs string) string { return `{"type":"paragraph","content":[` + runs + `]}` }

func plainRun(text string) string { return fmt.Sprintf(`{"type":"text","text":%q}`, text) }

// aroundFirst is the fingerprint of the blocks around proposal 1 in a page of these blocks.
func aroundFirst(t *testing.T, blocks string) string {
	t.Helper()
	n, err := document.NormalizeWorking([]byte(`{"type":"doc","content":[` + blocks + `]}`))
	if err != nil {
		t.Fatal(err)
	}
	around, err := document.Surroundings(n)
	if err != nil {
		t.Fatal(err)
	}
	return around[uuid.MustParse(proposalID(1))]
}

func TestTheSurroundingsOfAProposalAreItsOwnBlocks(t *testing.T) {
	by := proposalID(9)
	run := `{"type":"text","text":"not ","marks":[` + insertion(proposalID(1), by) + `]}`
	block := `{"type":"paragraph","attrs":{"proposal":{"change":"insert","id":"` + proposalID(1) + `","by":"` + by + `"}},"content":[` + plainRun("New.") + `]}`
	do, pay, last := paragraphOf(plainRun("We do ")), paragraphOf(plainRun("We pay ")), paragraphOf(plainRun("Last."))
	words := aroundFirst(t, paragraphOf(plainRun("We do ")+","+run)+","+pay)
	whole := aroundFirst(t, do+","+block+","+pay)
	if words == "" || whole == "" {
		t.Fatal("a proposal has no surroundings")
	}
	for name, c := range map[string]struct {
		before, blocks string
		same           bool
	}{
		"words, another block changed": {words, paragraphOf(plainRun("We do ")+","+run) + "," + last, true},
		"words in another sentence":    {words, do + "," + paragraphOf(plainRun("We pay ")+","+run), false},
		"a block, a later one changed": {whole, do + "," + block + "," + last, true},
		"a block after another one":    {whole, do + "," + pay + "," + block, false},
	} {
		if got := aroundFirst(t, c.blocks); (got == c.before) != c.same {
			t.Errorf("%s: the same is %v, want %v", name, got == c.before, c.same)
		}
	}
}

func tableOf(rows ...[]string) string {
	out := []string{}
	for _, row := range rows {
		cells := []string{}
		for _, one := range row {
			cells = append(cells, `{"type":"tableCell","content":[`+one+`]}`)
		}
		out = append(out, `{"type":"tableRow","content":[`+strings.Join(cells, ",")+`]}`)
	}
	return `{"type":"table","content":[` + strings.Join(out, ",") + `]}`
}

func listOf(items ...string) string {
	return `{"type":"bulletList","content":[` + strings.Join(items, ",") + `]}`
}

func itemOf(attrs, text string) string {
	return `{"type":"listItem",` + attrs + `"content":[` + paragraphOf(plainRun(text)) + `]}`
}

func say(text string) string { return paragraphOf(plainRun(text)) }

func headingOf(text string) string {
	return `{"type":"heading","attrs":{"level":2},"content":[` + plainRun(text) + `]}`
}

// proposedAfter is a paragraph that ends with a word of proposal 1. With no runs before it, the word is
// all it holds.
func proposedAfter(runs string) string {
	return paragraphOf(runs + `{"type":"text","text":"approved","marks":[` + insertion(proposalID(1), proposalID(9)) + `]}`)
}

// placeCase is one text before and after a change, and whether proposal 1 still stands in the same place.
type placeCase struct {
	before, after string
	same          bool
}

func checkPlaces(t *testing.T, cases map[string]placeCase) {
	t.Helper()
	for name, c := range cases {
		if same := aroundFirst(t, c.before) == aroundFirst(t, c.after); same != c.same {
			t.Errorf("%s: the same is %v, want %v", name, same, c.same)
		}
	}
}

func TestTheSurroundingsOfAProposalSayWhereItStandsInATable(t *testing.T) {
	only, price, empty := proposedAfter(""), proposedAfter(plainRun("Price: ")+","), paragraphOf("")
	head := []string{say("Plan"), say("June"), say("July")}
	second := []string{say("Plan B"), empty, empty}
	table := tableOf(head, []string{say("Plan A"), only, empty}, second)
	last := tableOf(head, []string{say("Plan A"), say("no"), only}, second)
	inCell := func(first, then string) string {
		return tableOf([]string{say("x"), say("For") + "," + first + "," + say("Against") + "," + then})
	}
	checkPlaces(t, map[string]placeCase{
		"another row":                       {table, tableOf(head, []string{say("Plan A"), empty, empty}, []string{say("Plan B"), only, empty}), false},
		"another column":                    {table, tableOf(head, []string{say("Plan A"), empty, only}, second), false},
		"another row that starts the same":  {tableOf([]string{say("x"), only}, []string{say("x"), empty}), tableOf([]string{say("x"), empty}, []string{say("x"), only}), false},
		"other words before it in its cell": {inCell(only, empty), inCell(empty, only), false},
		"the row has another start":         {tableOf(head, []string{say("Plan A"), price}), tableOf(head, []string{say("Plan C"), price}), false},
		"the column has another start":      {table, tableOf([]string{say("Plan"), say("May"), say("July")}, []string{say("Plan A"), only, empty}, second), false},

		"typing in a later cell of the row":    {table, tableOf(head, []string{say("Plan A"), only, say("later")}, second), true},
		"typing in an earlier cell of the row": {last, tableOf(head, []string{say("Plan A"), say("yes"), only}, second), true},
		"typing in another row":                {table, tableOf(head, []string{say("Plan A"), only, empty}, []string{say("Plan B"), say("no"), empty}), true},
		"blocks before the table":              {table, empty + "," + say("New.") + "," + empty + "," + table, true},
	})
}

// The words of a proposal can be all that its block holds, or the rest of the block can stand elsewhere
// too. Then what is near it tells the place.
func TestTheSurroundingsOfAProposalSayWhereItStands(t *testing.T) {
	only, status, empty, bare := proposedAfter(""), proposedAfter(plainRun("Status: ")+","), paragraphOf(""), say("Status: ")
	item := itemOf(`"attrs":{"proposal":{"change":"insert","id":"`+proposalID(1)+`","by":"`+proposalID(9)+`"}},`, "New")
	lists := say("Do") + "," + listOf(item, itemOf("", "a")) + "," + say("Do not") + "," + listOf(itemOf("", "b"))
	sections := headingOf("A") + "," + status + "," + headingOf("B") + "," + bare
	checkPlaces(t, map[string]placeCase{
		"the first of another list":        {lists, say("Do") + "," + listOf(itemOf("", "a")) + "," + say("Do not") + "," + listOf(item, itemOf("", "b")), false},
		"another line with the same words": {status + "," + bare, bare + "," + status, false},
		"another heading above":            {sections, headingOf("C") + "," + status + "," + headingOf("B") + "," + bare, false},
		"a new heading above":              {lists, headingOf("Title") + "," + lists, false},
		"another empty line":               {say("x") + "," + only + "," + empty, say("x") + "," + empty + "," + only, false},

		"blocks far before the list":  {lists, say("New.") + "," + empty + "," + lists, true},
		"blocks far before the words": {sections, say("New.") + "," + empty + "," + sections, true},
		"another line of the page":    {sections, headingOf("A") + "," + status + "," + headingOf("B") + "," + say("Status: later"), true},
	})
}
