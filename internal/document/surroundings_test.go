// SPDX-License-Identifier: Apache-2.0

package document_test

import (
	"fmt"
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
