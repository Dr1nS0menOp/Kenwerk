// SPDX-License-Identifier: Apache-2.0

package blocks

import (
	"context"
	"runtime"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/identity"
)

func memoryInUse() uint64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

// The kinds of small block that take the most memory for their bytes.
func TestTheMemoryOfAnIncludedTextStaysWithinItsFactor(t *testing.T) {
	for _, block := range []string{
		`{"type":"heading","attrs":{"level":1}}`,
		`{"type":"dynamic","attrs":{"kind":"toc"}}`,
		`{"type":"paragraph","content":[{"type":"hardBreak"}]}`,
		`{"type":"paragraph","content":[{"type":"text","text":"a","marks":[{"type":"bold"}]}]}`,
	} {
		before := memoryInUse()
		raw := []byte(`{"type":"doc","content":[` + strings.Repeat(block+",", 20_000) + block + `]}`)
		doc, err := document.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		shown, err := reader{}.expandAll(context.Background(), doc.Content, nil, 1)
		if err != nil {
			t.Fatal(err)
		}
		filled := fillBlanks(shown, map[string]string{"name": "value"})
		answer, err := document.Marshal(document.Node{Type: document.TypeDoc, Content: filled})
		if err != nil {
			t.Fatal(err)
		}
		used := memoryInUse() - before
		if most := uint64(len(raw)) * memoryPerByte; used > most {
			t.Errorf("%s: %d bytes for %d of text, %d for each", block, used, len(raw), used/uint64(len(raw)))
		}
		runtime.KeepAlive(raw)
		runtime.KeepAlive(doc)
		runtime.KeepAlive(shown)
		runtime.KeepAlive(filled)
		runtime.KeepAlive(answer)
	}
}

// A block that does not fit is not paid for, so the smaller ones after it are answered.
func TestABlockThatDoesNotFitCostsNothing(t *testing.T) {
	left := budget{cost: 3, bytes: 1, memory: 1}
	in := Request{Kind: "people_list", Settings: map[string]any{"people": []any{"a", "b", "c"}}}
	got, err := (&Service{}).onPage(context.Background(), identity.Caller{}, in, func(string) bool { return true }, &left)
	if err != nil || got.NoAnswer != NoAnswerLimit || left.cost != 3 {
		t.Errorf("%+v %v, %d left", got, err, left.cost)
	}
}
