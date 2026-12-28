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

// The words of a proposal can be all that its block holds, or the rest of the block can stand elsewhere
// too. Then what is near it tells the place.
func TestTheSurroundingsOfAProposalSayWhereItStands(t *testing.T) {
	by := proposalID(9)
	only := paragraphOf(`{"type":"text","text":"approved","marks":[` + insertion(proposalID(1), by) + `]}`)
	status := paragraphOf(plainRun("Status: ") + `,{"type":"text","text":"approved","marks":[` + insertion(proposalID(1), by) + `]}`)
	empty, bare := paragraphOf(""), paragraphOf(plainRun("Status: "))
	say := func(text string) string { return paragraphOf(plainRun(text)) }
	heading := func(text string) string {
		return `{"type":"heading","attrs":{"level":2},"content":[` + plainRun(text) + `]}`
	}
	head, item := []string{say("Plan"), say("June"), say("July")}, itemOf(`"attrs":{"proposal":{"change":"insert","id":"`+proposalID(1)+`","by":"`+by+`"}},`, "New")
	table := tableOf(head, []string{say("Plan A"), only, empty}, []string{say("Plan B"), empty, empty})
	lists := say("Do") + "," + listOf(item, itemOf("", "a")) + "," + say("Do not") + "," + listOf(itemOf("", "b"))
	sections := heading("A") + "," + status + "," + heading("B") + "," + bare
	for name, c := range map[string]struct {
		before, after string
		same          bool
	}{
		"another row":                       {table, tableOf(head, []string{say("Plan A"), empty, empty}, []string{say("Plan B"), only, empty}), false},
		"another column":                    {table, tableOf(head, []string{say("Plan A"), empty, only}, []string{say("Plan B"), empty, empty}), false},
		"the row has another start":         {table, tableOf(head, []string{say("Plan C"), only, empty}, []string{say("Plan B"), empty, empty}), false},
		"the column has another start":      {table, tableOf([]string{say("Plan"), say("May"), say("July")}, []string{say("Plan A"), only, empty}, []string{say("Plan B"), empty, empty}), false},
		"another row that starts the same":  {tableOf([]string{say("x"), only}, []string{say("x"), empty}), tableOf([]string{say("x"), empty}, []string{say("x"), only}), false},
		"other words before it in its cell": {tableOf([]string{say("x"), say("For") + "," + only + "," + say("Against") + "," + empty}), tableOf([]string{say("x"), say("For") + "," + empty + "," + say("Against") + "," + only}), false},
		"the first of another list":         {lists, say("Do") + "," + listOf(itemOf("", "a")) + "," + say("Do not") + "," + listOf(item, itemOf("", "b")), false},
		"another line with the same words":  {sections, heading("A") + "," + bare + "," + heading("B") + "," + status, false},
		"another heading above":             {sections, heading("C") + "," + status + "," + heading("B") + "," + bare, false},
		"another empty line":                {say("x") + "," + only + "," + empty, say("x") + "," + empty + "," + only, false},

		"typing in another cell of the row": {table, tableOf(head, []string{say("Plan A"), only, say("later")}, []string{say("Plan B"), empty, empty}), true},
		"typing in another row":             {table, tableOf(head, []string{say("Plan A"), only, empty}, []string{say("Plan B"), say("no"), empty}), true},
		"blocks before the table":           {table, empty + "," + say("New.") + "," + empty + "," + table, true},
		"a new heading above":               {lists, heading("Title") + "," + lists, false},
		"empty lines far before the list":   {lists, say("New.") + "," + empty + "," + lists, true},
		"blocks far before the words":       {sections, say("New.") + "," + empty + "," + sections, true},
		"another line of the page":          {sections, heading("A") + "," + status + "," + heading("B") + "," + say("Status: later"), true},
	} {
		if same := aroundFirst(t, c.before) == aroundFirst(t, c.after); same != c.same {
			t.Errorf("%s: the same is %v, want %v", name, same, c.same)
		}
	}
}
