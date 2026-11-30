// SPDX-License-Identifier: Apache-2.0

package document_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/document"
)

// The administrators' message on the contact page (spec 107, D2): the subset of the header and
// footer, with limits of its own. Refusals first.

func messageProblem(t *testing.T, raw []byte) string {
	t.Helper()
	_, err := document.ContactMessageContent(raw)
	if err == nil {
		return ""
	}
	var refusal *document.HeaderFooterRefusal
	if !errors.As(err, &refusal) {
		t.Fatalf("a refusal of another kind: %v", err)
	}
	if refusal.Reason == "" || strings.Contains(refusal.Reason, "header or footer") {
		t.Fatalf("the refusal does not speak of the message: %q", refusal.Reason)
	}
	return refusal.Problem
}

func TestTheAdministratorsMessageRefusesWhatTheBandRefuses(t *testing.T) {
	cases := map[string][]byte{
		"a heading": hfDoc(t, jsonNode{"type": "heading", "attrs": jsonNode{"level": 2},
			"content": []any{hfText("Help")}}),
		"plain http":      hfDoc(t, hfPara(hfText("desk", hfLink("http://help.example.org/")))),
		"a script link":   hfDoc(t, hfPara(hfText("desk", hfLink("javascript:alert(1)")))),
		"turned text":     hfDoc(t, hfPara(hfText("abc\u202edef"))),
		"a strike mark":   hfDoc(t, hfPara(hfText("old", jsonNode{"type": "strike"}))),
		"a list of steps": hfDoc(t, jsonNode{"type": "bulletList"}),
	}
	for name, raw := range cases {
		if p := messageProblem(t, raw); p == "" {
			t.Errorf("%s: stored", name)
		}
	}
}

func TestTheAdministratorsMessageStaysWithinItsOwnLimits(t *testing.T) {
	limits := document.ContactMessageLimitsInForce()
	band := document.HeaderFooterLimitsInForce()
	if limits.Characters <= band.Characters || limits.Paragraphs <= band.Paragraphs || limits.Links <= band.Links {
		t.Fatalf("the message is no roomier than the band: %+v", limits)
	}
	cases := []struct {
		name  string
		raw   []byte
		fails bool
	}{
		{"as many characters as allowed", hfDoc(t, hfPara(hfText(strings.Repeat("a", limits.Characters)))), false},
		{"one character more", hfDoc(t, hfPara(hfText(strings.Repeat("a", limits.Characters+1)))), true},
		{"as many paragraphs as allowed", repeatParas(t, limits.Paragraphs), false},
		{"one paragraph more", repeatParas(t, limits.Paragraphs+1), true},
		{"as many links as allowed", repeatLinks(t, limits.Links), false},
		{"one link more", repeatLinks(t, limits.Links+1), true},
	}
	for _, c := range cases {
		want := ""
		if c.fails {
			want = document.ProblemTooLong
		}
		if got := messageProblem(t, c.raw); got != want {
			t.Errorf("%s: problem %q, want %q", c.name, got, want)
		}
	}
}

func TestAnEmptyAdministratorsMessageIsNothing(t *testing.T) {
	got, err := document.ContactMessageContent(hfDoc(t, hfPara(hfText("  ")), jsonNode{"type": "paragraph"}))
	if err != nil || got != nil {
		t.Fatalf("an empty message: %v %v", got, err)
	}
}

func TestTheAdministratorsMessageKeepsSimpleFormatting(t *testing.T) {
	raw := hfDoc(t, hfPara(hfText("Write to "), hfText("the desk", hfLink("mailto:help@example.org"), jsonNode{"type": "bold"})),
		hfPara(hfText("or call during office hours.", jsonNode{"type": "italic"})))
	got, err := document.ContactMessageContent(raw)
	if err != nil || got == nil || len(got.Content) != 2 {
		t.Fatalf("simple formatting: %v %v", got, err)
	}
}
