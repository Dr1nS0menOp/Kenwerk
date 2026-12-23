// SPDX-License-Identifier: Apache-2.0

package linkpreview

import (
	"strings"
	"testing"
	"unicode/utf8"
)

const utf8Page = "text/html; charset=utf-8"

// Everything a page says of itself is hostile until it is plain text: nothing that looks like markup is
// more than characters, and nothing turns the reading order or breaks the line.
func TestTheWordsOfAPageAreOneLineOfPlainText(t *testing.T) {
	d := describe([]byte("<head><title> A\n\tB\u202e\x00C &lt;script&gt;alert(1)&lt;/script&gt;</title>"+
		"<meta name=description content='one\r\ntwo\u2066 &amp; &quot;three&quot;\x1b[31m'></head>"), utf8Page)
	if want := "A B\ufffdC <script>alert(1)</script>"; d.title != want {
		t.Errorf("the title is %q, want %q", d.title, want)
	}
	if want := `one two & "three" [31m`; d.description != want {
		t.Errorf("the description is %q, want %q", d.description, want)
	}
}

// Characters nobody sees can hide words or make two names look alike. The two joiners stay, since
// Persian, Hindi and joined emoji need them.
func TestCharactersNobodySeesLeaveTheWordsOfAPage(t *testing.T) {
	if got := plain("a\u200bb\u00adc\ufeffd\u2060e\U000e0041f\u061cg"); got != "abcdefg" {
		t.Errorf("got %q", got)
	}
	if joined := "\u0645\u06cc\u200c\u062e\u0648\u0627\u0647\u0645 \U0001f469\u200d\U0001f4bb"; plain(joined) != joined {
		t.Errorf("%q became %q", joined, plain(joined))
	}
}

func TestALongTextOfAPageIsCut(t *testing.T) {
	d := describe([]byte("<title>"+strings.Repeat("\u00e9", 5000)+"</title>"), utf8Page)
	if n := utf8.RuneCountInString(d.title); n != maxWords || !strings.HasSuffix(d.title, "\u2026") {
		t.Errorf("the title has %d characters and ends in %q", n, d.title[len(d.title)-3:])
	}
}

// Only the head counts: what a visitor wrote in the text of the page cannot name its card.
func TestOnlyTheHeadOfAPageNamesItsCard(t *testing.T) {
	for _, page := range []string{
		`<head></head><title>late</title><meta property="og:title" content="late">`,
		`<body><title>late</title><meta property="og:title" content="late">`,
		`<head><script>document.write('<title>late</title>')</script></head>`,
		`<head><!-- <title>late</title> --></head>`,
	} {
		if d := describe([]byte(page), utf8Page); d != (described{}) {
			t.Errorf("%s gave %+v", page, d)
		}
	}
}

func TestTheWordsAPageGivesForACardComeBeforeItsTitle(t *testing.T) {
	d := describe([]byte(`<!doctype html><html><head><title>Plain</title><title>Second</title>
		<meta name="Description" content="for search"><meta property="og:description" content="for a card">
		<meta property=og:title content="Card"><meta property=og:title content="Second card">
		<meta property="og:site_name" content="Site"><meta property="og:image" content=" /p.png "></head>`), utf8Page)
	want := described{title: "Card", description: "for a card", siteName: "Site", picture: "/p.png"}
	if d != want {
		t.Errorf("got %+v, want %+v", d, want)
	}
	if d := describe([]byte(`<title>Plain</title><meta name=description content="for search">`), utf8Page); d.title != "Plain" || d.description != "for search" {
		t.Errorf("without words for a card: %+v", d)
	}
}

func TestAPageInAnotherEncodingIsReadInIt(t *testing.T) {
	if d := describe([]byte("<title>caf\xe9</title>"), "text/html; charset=iso-8859-1"); d.title != "caf\u00e9" {
		t.Errorf("from the header: %q", d.title)
	}
	if d := describe([]byte("<meta charset=windows-1251><title>\xc4\xe0</title>"), "text/html"); d.title != "\u0414\u0430" {
		t.Errorf("from the page: %q", d.title)
	}
	if d := describe([]byte("<title>a\xff\xfeb</title>"), utf8Page); !utf8.ValidString(d.title) {
		t.Errorf("a broken page gave broken text: %q", d.title)
	}
}

func TestAPageThatNeverEndsItsHeadIsReadUpToALimit(t *testing.T) {
	page := strings.Repeat("<meta>", maxTokens) + "<title>late</title>"
	if d := describe([]byte(page), utf8Page); d.title != "" {
		t.Errorf("read past the limit: %q", d.title)
	}
}
