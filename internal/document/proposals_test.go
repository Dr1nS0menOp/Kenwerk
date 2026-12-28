// SPDX-License-Identifier: Apache-2.0

package document_test

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/document"
)

// Spec 105, wave SG2: the format of proposals, the two gates and the resolver.

const (
	alice = "01937a1e-0000-7000-8000-00000000a11c"
	bruno = "01937a1e-0000-7000-8000-0000000b2c0e"
)

func proposalID(n int) string { return fmt.Sprintf("01937a1e-0000-7000-8000-%012x", n) }

// everyKind is a text with every kind of proposal, by two people.
func everyKind() string {
	return `{"type":"doc","content":[
		{"type":"paragraph","content":[
			{"type":"text","text":"The meeting is on "},
			{"type":"text","text":"Monday","marks":[{"type":"proposedDeletion","attrs":{"id":"` + proposalID(1) + `","by":"` + alice + `"}}]},
			{"type":"text","text":"Tuesday","marks":[{"type":"proposedInsertion","attrs":{"id":"` + proposalID(1) + `","by":"` + alice + `"}}]},
			{"type":"text","text":" at "},
			{"type":"text","text":"noon","marks":[{"type":"bold"},{"type":"proposedFormat","attrs":{"id":"` + proposalID(2) + `","by":"` + bruno + `","was":[{"type":"link","attrs":{"href":"https://example.org/"}}]}}]}]},
		{"type":"paragraph","attrs":{"proposal":{"change":"split","id":"` + proposalID(3) + `","by":"` + alice + `"}},"content":[{"type":"text","text":"Split."}]},
		{"type":"heading","attrs":{"level":2,"proposal":{"change":"attrs","id":"` + proposalID(4) + `","by":"` + bruno + `","was":{"type":"paragraph","attrs":{"align":"center"}}}},"content":[{"type":"text","text":"Was a paragraph"}]},
		{"type":"bulletList","content":[{"type":"listItem","attrs":{"proposal":{"change":"insert","id":"` + proposalID(5) + `","by":"` + alice + `"}},"content":[{"type":"paragraph","content":[{"type":"text","text":"An item"}]}]}]},
		{"type":"table","content":[{"type":"tableRow","attrs":{"proposal":{"change":"delete","id":"` + proposalID(6) + `","by":"` + bruno + `"}},"content":[{"type":"tableCell","content":[{"type":"paragraph","content":[{"type":"text","text":"Cell"}]}]}]}]},
		{"type":"paragraph","content":[{"type":"text","text":"Ask "},{"type":"mention","attrs":{"id":"` + bruno + `","proposal":{"change":"insert","id":"` + proposalID(7) + `","by":"` + alice + `"}}}]}
	]}`
}

func TestTheRefusingGateRefusesEveryProposal(t *testing.T) {
	marks := []string{document.MarkProposedInsertion, document.MarkProposedDeletion, document.MarkProposedFormat}
	for _, mark := range marks {
		raw := `{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"x","marks":[{"type":"` + mark +
			`","attrs":{"id":"` + proposalID(1) + `","by":"` + alice + `"}}]}]}]}`
		if _, err := document.Normalize([]byte(raw)); err == nil {
			t.Errorf("the refusing gate took the mark %s", mark)
		}
	}
	attr := `{"type":"doc","content":[{"type":"paragraph","attrs":{"proposal":{"change":"insert","id":"` + proposalID(1) + `","by":"` + alice + `"}}}]}`
	if _, err := document.Normalize([]byte(attr)); err == nil {
		t.Error("the refusing gate took the attribute of a proposal")
	}
	if _, err := document.Normalize([]byte(everyKind())); err == nil {
		t.Error("the refusing gate took a text with every kind of proposal")
	}
}

func TestTheEditorsEmptyProposalOnEveryNodeIsNoProposal(t *testing.T) {
	raw := `{"type":"doc","content":[{"type":"paragraph","attrs":{"proposal":null,"align":null},"content":[{"type":"text","text":"x"}]}]}`
	n, err := document.Normalize([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if document.HasProposals(n) || n.Content[0].Attrs != nil {
		t.Fatalf("an empty proposal was kept: %+v", n.Content[0])
	}
}

// workingEveryKind is everyKind after the working gate.
func workingEveryKind(t *testing.T) document.Node {
	t.Helper()
	n, err := document.NormalizeWorking([]byte(everyKind()))
	if err != nil {
		t.Fatal(err)
	}
	if !document.HasProposals(n) {
		t.Fatal("the proposals were dropped")
	}
	return n
}

func TestTheWorkingGateKeepsWellFormedProposals(t *testing.T) {
	n := workingEveryKind(t)
	got := document.Proposals(n)
	kinds := map[string]string{}
	for _, p := range got {
		kinds[p.ID.String()] = p.Kind
	}
	want := map[string]string{proposalID(1): document.KindReplace, proposalID(2): document.KindFormat, proposalID(3): document.KindStructure,
		proposalID(4): document.KindAttrs, proposalID(5): document.KindInsert, proposalID(6): document.KindDelete, proposalID(7): document.KindInsert}
	if !reflect.DeepEqual(kinds, want) {
		t.Fatalf("kinds %v, want %v", kinds, want)
	}
	if got[0].Before != "Monday" || got[0].After != "Tuesday" || got[0].By.String() != alice {
		t.Fatalf("the replacement reads %+v", got[0])
	}
}

// What passed once passes again unchanged, as every store of the shared draft does.
func TestWhatTheWorkingGateTookItTakesAgainUnchanged(t *testing.T) {
	n := workingEveryKind(t)
	raw, err := document.Marshal(n)
	if err != nil {
		t.Fatal(err)
	}
	again, err := document.NormalizeWorking(raw)
	if err != nil || !reflect.DeepEqual(again, n) {
		t.Fatalf("a second pass changed the text: %v", err)
	}
}

// wordWith is a page of one paragraph whose one word carries the given marks.
func wordWith(marks string) string {
	return `{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"x","marks":[` + marks + `]}]}]}`
}

func insertion(id, by string) string {
	return `{"type":"proposedInsertion","attrs":{"id":"` + id + `","by":"` + by + `"}}`
}

func TestTheWorkingGateRefusesEachMalformedProposal(t *testing.T) {
	many := make([]string, 0, document.MaxProposalsAtGate+1)
	for i := range document.MaxProposalsAtGate + 1 {
		many = append(many, `{"type":"paragraph","content":[{"type":"text","text":"x","marks":[`+insertion(proposalID(i+1), alice)+`]}]}`)
	}
	cases := map[string]string{
		"an id that is no UUID":     wordWith(insertion("not-an-id", alice)),
		"an author that is no UUID": wordWith(insertion(proposalID(1), "Alice")),
		"two removals on one text":  wordWith(`{"type":"proposedDeletion","attrs":{"id":"` + proposalID(1) + `","by":"` + alice + `"}},{"type":"proposedDeletion","attrs":{"id":"` + proposalID(2) + `","by":"` + bruno + `"}}`),
		"an unknown word":           `{"type":"doc","content":[{"type":"paragraph","attrs":{"proposal":{"change":"approve","id":"` + proposalID(1) + `","by":"` + alice + `"}}}]}`,
		"a was that holds a proposal mark": wordWith(`{"type":"proposedFormat","attrs":{"id":"` + proposalID(1) + `","by":"` + alice +
			`","was":[` + insertion(proposalID(2), alice) + `]}}`),
		"a was with a javascript link": wordWith(`{"type":"proposedFormat","attrs":{"id":"` + proposalID(1) + `","by":"` + alice +
			`","was":[{"type":"link","attrs":{"href":"javascript:alert(1)"}}]}}`),
		"a was with more than ten marks": wordWith(`{"type":"proposedFormat","attrs":{"id":"` + proposalID(1) + `","by":"` + alice +
			`","was":[` + strings.Repeat(`{"type":"bold"},`, 10) + `{"type":"bold"}]}}`),
		"a join on a block that holds no text": `{"type":"doc","content":[{"type":"paragraph"},{"type":"blockquote","attrs":{"proposal":{"change":"join","id":"` +
			proposalID(1) + `","by":"` + alice + `"}},"content":[{"type":"paragraph"}]}]}`,
		"a proposal on the page itself":   `{"type":"doc","attrs":{"proposal":{"change":"delete","id":"` + proposalID(1) + `","by":"` + alice + `"}},"content":[{"type":"paragraph"}]}`,
		"a proposal inside code":          `{"type":"doc","content":[{"type":"codeBlock","content":[{"type":"text","text":"x","marks":[` + insertion(proposalID(1), alice) + `]}]}]}`,
		"a heading proposed from a table": `{"type":"doc","content":[{"type":"table","attrs":{"proposal":{"change":"attrs","id":"` + proposalID(1) + `","by":"` + alice + `","was":{"type":"heading","attrs":{"level":1}}}},"content":[{"type":"tableRow","content":[{"type":"tableCell","content":[{"type":"paragraph"}]}]}]}]}`,
		"settings that fail their cleaner": `{"type":"doc","content":[{"type":"heading","attrs":{"level":2,"proposal":{"change":"attrs","id":"` + proposalID(1) + `","by":"` + alice +
			`","was":{"type":"heading","attrs":{"level":9}}}}}]}`,
		"an object that is no proposal": `{"type":"doc","content":[{"type":"paragraph","attrs":{"proposal":"insert"}}]}`,
		"more than the limit":           `{"type":"doc","content":[` + strings.Join(many, ",") + `]}`,
	}
	for name, raw := range cases {
		if _, err := document.NormalizeWorking([]byte(raw)); err == nil {
			t.Errorf("%s was taken", name)
		}
	}
}

// Deleting the first block, or accepting that it goes, leaves the break before the second with
// nothing before it. The store of a shared draft must take that text, or everyone editing loses it.
func TestABreakWithNothingBeforeItAnyMoreIsLeftOutAndTheTextIsTaken(t *testing.T) {
	for _, change := range []string{"split", "join"} {
		n, err := document.NormalizeWorking([]byte(`{"type":"doc","content":[` + breakBlock(change) + `]}`))
		if err != nil {
			t.Fatalf("%s: %v", change, err)
		}
		if document.HasProposals(n) || document.Text(n) != "Second.\n" {
			t.Fatalf("%s: %+v", change, n)
		}
		n, err = document.NormalizeWorking([]byte(`{"type":"doc","content":[{"type":"paragraph"},` + breakBlock(change) + `]}`))
		if err != nil || !document.HasProposals(n) {
			t.Fatalf("%s after a paragraph is not kept: %v", change, err)
		}
	}
}

// breakBlock is a paragraph with a proposal about the break before it.
func breakBlock(change string) string {
	return `{"type":"paragraph","attrs":{"proposal":{"change":"` + change + `","id":"` + proposalID(1) + `","by":"` + alice + `"}},"content":[{"type":"text","text":"Second."}]}`
}

func TestAcceptingThatTheBlockBeforeABreakGoesGivesATextTheGateTakes(t *testing.T) {
	raw := `{"type":"doc","content":[{"type":"paragraph","attrs":{"proposal":{"change":"delete","id":"` + proposalID(2) + `","by":"` + alice + `"}}},` + breakBlock("split") + `]}`
	n, err := document.NormalizeWorking([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	decided, err := document.Marshal(document.Decide(n, func(id string) document.Outcome {
		if id == proposalID(2) {
			return document.Accept
		}
		return document.Open
	}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := document.NormalizeWorking(decided); err != nil {
		t.Fatalf("a decision makes a text the gate refuses: %v", err)
	}
}

func TestALinkThatAFormattingProposalRemembersIsCleanedAsALiveOne(t *testing.T) {
	raw := wordWith(`{"type":"proposedFormat","attrs":{"id":"` + proposalID(1) + `","by":"` + alice +
		`","was":[{"type":"link","attrs":{"href":"https://example.org/","title":"Elsewhere"}}]}}`)
	n, err := document.NormalizeWorking([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	was := n.Content[0].Content[0].Marks[0].Attrs["was"].([]any)
	if got, _ := json.Marshal(was); string(got) != `[{"attrs":{"href":"https://example.org/"},"type":"link"}]` {
		t.Fatalf("was %s", got)
	}
}

// sharedCase is one case both resolvers are held to (testdata/proposals).
type sharedCase struct {
	Doc    json.RawMessage `json:"doc"`
	Accept json.RawMessage `json:"accept"`
	Reject json.RawMessage `json:"reject"`
	Result json.RawMessage `json:"result"`
}

// names reads a list of ids, or "all".
func names(t *testing.T, raw json.RawMessage) (all bool, ids []string) {
	t.Helper()
	if string(raw) == `"all"` {
		return true, nil
	}
	if err := json.Unmarshal(raw, &ids); err != nil {
		t.Fatal(err)
	}
	return false, ids
}

func (c sharedCase) decider(t *testing.T) document.Decider {
	allAccepted, accepted := names(t, c.Accept)
	allRejected, rejected := names(t, c.Reject)
	return func(id string) document.Outcome {
		switch {
		case allAccepted || slices.Contains(accepted, id):
			return document.Accept
		case allRejected || slices.Contains(rejected, id):
			return document.Reject
		}
		return document.Open
	}
}

// sameDocument compares two documents as JSON, whatever the types of their numbers.
func sameDocument(t *testing.T, got document.Node, want json.RawMessage) bool {
	t.Helper()
	raw, err := document.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var a, b any
	if json.Unmarshal(raw, &a) != nil || json.Unmarshal(want, &b) != nil {
		t.Fatal("not JSON")
	}
	return reflect.DeepEqual(a, b)
}

// sharedCasesFile holds the cases both resolvers are held to; the editor's tests read it too.
const sharedCasesFile = "testdata/proposals/cases.json"

func readSharedCases(tb testing.TB) map[string]sharedCase {
	tb.Helper()
	raw, err := os.ReadFile(sharedCasesFile)
	if err != nil {
		tb.Fatal(err)
	}
	out := map[string]sharedCase{}
	if err := json.Unmarshal(raw, &out); err != nil {
		tb.Fatal(err)
	}
	if len(out) < 20 {
		tb.Fatalf("only %d shared cases", len(out))
	}
	return out
}

func TestDecideGivesEverySharedCase(t *testing.T) {
	for name, c := range readSharedCases(t) {
		t.Run(name, func(t *testing.T) {
			n, err := document.NormalizeWorking(c.Doc)
			if err != nil {
				t.Fatalf("the case does not pass the working gate: %v", err)
			}
			got := document.Decide(n, c.decider(t))
			if !sameDocument(t, got, c.Result) {
				raw, _ := document.Marshal(got)
				t.Fatalf("got  %s\nwant %s", raw, c.Result)
			}
			if _, err := document.NormalizeWorking(c.Result); err != nil {
				t.Fatalf("the result does not pass the working gate: %v", err)
			}
		})
	}
}

func TestDecideLeavesTheTextItWasGiven(t *testing.T) {
	n, err := document.NormalizeWorking([]byte(everyKind()))
	if err != nil {
		t.Fatal(err)
	}
	before, _ := document.Marshal(n)
	document.Decide(n, document.AcceptAll)
	after, _ := document.Marshal(n)
	if string(before) != string(after) {
		t.Fatal("deciding changed the text it was given")
	}
}

func TestPublishingLeavesEveryProposalOut(t *testing.T) {
	n, err := document.NormalizeWorking([]byte(everyKind()))
	if err != nil {
		t.Fatal(err)
	}
	published, err := document.ForPublish(n)
	if err != nil {
		t.Fatal(err)
	}
	if document.HasProposals(published) {
		t.Fatal("a version would hold a proposal")
	}
	text := document.Text(published)
	for _, unapproved := range []string{"Tuesday", "An item"} {
		if strings.Contains(text, unapproved) {
			t.Errorf("readers would get %q: %q", unapproved, text)
		}
	}
	for _, kept := range []string{"The meeting is on Monday at noonSplit.", "Cell"} {
		if !strings.Contains(text, kept) {
			t.Errorf("readers would miss %q: %q", kept, text)
		}
	}
}

// Every reader of a version gets the published text: none of a proposal's words is in what search,
// Markdown, HTML, the comparison or the mail of changes make from it (spec 105, AC-2).
func TestNoReaderOfAPublishedTextGetsTheWordsOfAProposal(t *testing.T) {
	working, err := document.NormalizeWorking([]byte(everyKind()))
	if err != nil {
		t.Fatal(err)
	}
	published, err := document.ForPublish(working)
	if err != nil {
		t.Fatal(err)
	}
	blocks := document.Compare(document.Empty(), published)
	readers := map[string]string{
		"search":       document.Text(published),
		"markdown":     document.ToMarkdown(published, func(uuid.UUID) string { return "file" }),
		"html":         document.ToHTML(published, document.HTMLOptions{}),
		"changes":      document.ChangesText(blocks, document.ChangeLabels{}),
		"changes html": document.ChangesHTML(blocks, document.ChangeLabels{}),
	}
	for reader, out := range readers {
		for _, unapproved := range []string{"Tuesday", "An item", "proposed", "proposal"} {
			if strings.Contains(out, unapproved) {
				t.Errorf("%s holds %q: %s", reader, unapproved, out)
			}
		}
	}
}

// Whatever the working gate takes, both outcomes of deciding everything pass the refusing gate,
// so a version made from them never holds a proposal or anything the gate would refuse.
func FuzzWhatTheWorkingGateTakesDecidesIntoWhatTheRefusingGateTakes(f *testing.F) {
	f.Add([]byte(everyKind()))
	for _, c := range readSharedCases(f) {
		f.Add([]byte(c.Doc))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		n, err := document.NormalizeWorking(raw)
		if err != nil {
			return
		}
		for _, decide := range []document.Decider{document.AcceptAll, document.RejectAll} {
			out, err := document.Marshal(document.Decide(n, decide))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := document.Normalize(out); err != nil {
				t.Fatalf("a decided text fails the refusing gate: %v\n%s", err, out)
			}
		}
	})
}

// The working gate is called from the stores of working text alone: saving a draft, storing the
// shared draft, and publishing, which takes proposals out before a version is written and passes the
// text once more after settling what others decided (spec 105, section 4.4, AC-5). A new caller must be
// named here on purpose. The automatic versions of a live document read the shared draft as a publish
// does (spec 127), and a decision by the server checks the text it gives before it stores it (spec 105, 4.9).
// The fingerprint of proposals passes the gate so that one text is always written one way; it stores nothing (D122).
func TestOnlyTheStoresOfWorkingTextCallTheWorkingGate(t *testing.T) {
	want := map[string]int{"collab/collab.go": 1, "pages/live.go": 1, "pages/share_proposals.go": 1, "pages/versions.go": 2, "proposals/server.go": 2}
	got := map[string]int{}
	internal := os.DirFS("..")
	err := fs.WalkDir(internal, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		raw, err := fs.ReadFile(internal, path)
		if err != nil {
			return err
		}
		if count := strings.Count(string(raw), "document.NormalizeWorking("); count > 0 {
			got[path] = count
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("the working gate is called from %v, want %v", got, want)
	}
}
