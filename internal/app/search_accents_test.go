// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/search"
)

// The two ways to write a word that search takes for the same one (spec 080, FX55).
var spelledTwice = []struct{ name, plain, accented string }{
	{"a letter with a mark", "coordinator", "coördinator"},
	{"a letter that stands for two", "strasse", "straße"},
	{"a mark written as a sign of its own", "coordinator", "coo\u0308rdinator"},
	{"a letter with a stroke", "lodz", "łódź"},
}

func snippetsOf(u *user, query string) string {
	u.e.t.Helper()
	_, _, rows := searchAnswer(u, query)
	return fmt.Sprint(rows)
}

func TestAWordIsFoundWithAndWithoutItsAccents(t *testing.T) {
	for _, word := range spelledTwice {
		t.Run(word.name, func(t *testing.T) {
			e := newEnv(t)
			owner, _, viewer, space := e.team("ENG")
			for _, way := range []struct{ written, typed string }{{word.plain, word.accented}, {word.accented, word.plain}} {
				inTitle := owner.page(space, nil, "The "+way.written+" of the week", "x")
				inText := owner.page(space, nil, "Notes", "ask the "+way.written+" first")
				onFile := owner.page(space, nil, "Files", "x")
				file := "list " + way.written + " 2026.txt"
				owner.file(onFile, file, "x")
				typed := url.QueryEscape(way.typed)
				for place, page := range map[string]string{"title": inTitle, "text": inText, "file name": onFile} {
					if found, _ := searchFinds(viewer, page, typed); !found {
						t.Errorf("%q does not find %q in the %s", way.typed, way.written, place)
					}
				}
				if !quickFinds(viewer, inTitle, typed) {
					t.Errorf("the box does not find %q by %q", way.written, way.typed)
				}
				if got := quickFiles(viewer, way.typed); !has(got, file) {
					t.Errorf("the box does not find the file of %q by %q: %v", way.written, way.typed, got)
				}
				if got := screenFiles(viewer, space, way.typed); !has(got, file) {
					t.Errorf("the Files screen does not find the file of %q by %q: %v", way.written, way.typed, got)
				}
			}
		})
	}
}

func TestCommentsAndTasksAreFoundWithAndWithoutAccents(t *testing.T) {
	e := newEnv(t)
	owner, _, viewer, space := e.team("ENG")
	page := owner.page(space, nil, "Plan", "x")
	owner.publish(page, "Plan", 1, taskDoc(map[string]any{"checked": false}, "Bel de coördinator"))
	owner.comment(page, "Vraag het de coördinator")
	for _, kind := range []string{"task", "comment"} {
		for _, typed := range []string{"coordinator", "coördinator", "Coordinator"} {
			out := snippetsOf(viewer, "kind="+kind+"&q="+url.QueryEscape(typed))
			if !strings.Contains(out, "[[[coördinator]]]") {
				t.Errorf("a %s by %q, marked as written: %s", kind, typed, out)
			}
		}
	}
	plain := owner.page(space, nil, "Second", "x")
	owner.publish(plain, "Second", 1, taskDoc(map[string]any{"checked": false}, "Call the cooperator"))
	owner.comment(plain, "Ask the cooperator")
	for _, kind := range []string{"task", "comment"} {
		if out := snippetsOf(viewer, "kind="+kind+"&q="+url.QueryEscape("coöperator")); !strings.Contains(out, "[[[cooperator]]]") {
			t.Errorf("a %s written without the accent that was typed: %s", kind, out)
		}
	}
}

func TestNamesAreFoundWithAndWithoutAccents(t *testing.T) {
	e := newEnv(t)
	root := e.user("root@example.com", identity.AllGlobalPermissions...)
	picker := e.user("picker@example.com", identity.PermUseProduct, identity.PermViewProfiles)
	joerg := e.user("jm@example.com", identity.PermUseProduct)
	zoe := e.user("zs@example.com", identity.PermUseProduct)
	e.rename(joerg, "Jörg Müller")
	e.rename(zoe, "Zoe Strasser")
	root.ok("POST", "/api/v1/admin/groups", map[string]any{"name": "Coördinatie"})
	for typed, want := range map[string][]string{
		"jorg":     {"Jörg Müller"},
		"muller j": {"Jörg Müller"},
		"zoë":      {"Zoe Strasser"},
		"straß":    {"Zoe Strasser"},
		"coordi":   {"Coördinatie"},
	} {
		if got := sortedNames(picker.ok("GET", "/api/v1/directory?q="+url.QueryEscape(typed), nil), "entries"); !slices.Equal(got, want) {
			t.Errorf("a field for %q finds %v, want %v", typed, got, want)
		}
		if out := picker.want(200, "GET", "/api/v1/search/quick?q="+url.QueryEscape(typed), nil); want[0] != "Coördinatie" && !strings.Contains(out, want[0]) {
			t.Errorf("the box for %q does not find %v: %s", typed, want, out)
		}
	}
	if out := root.want(200, "GET", "/api/v1/people?q=muller", nil); !strings.Contains(out, "Jörg Müller") {
		t.Errorf("the people screen: %s", out)
	}
	if out := root.want(200, "GET", "/api/v1/admin/users?q=muller", nil); !strings.Contains(out, "Jörg Müller") {
		t.Errorf("the list of users: %s", out)
	}
}

func TestAPageIsFoundByTheNamesOnItWithoutTheirAccents(t *testing.T) {
	e := newEnv(t)
	root := e.user("root@example.com", identity.AllGlobalPermissions...)
	joerg := e.user("jm@example.com", identity.PermUseProduct)
	e.rename(joerg, "Jörg Müller")
	space, _ := root.space("PPL")
	page := root.page(space, nil, "Mentions", "x")
	root.publish(page, "Mentions", 1, map[string]any{"type": "doc", "content": []any{
		map[string]any{"type": "paragraph", "content": []any{mention(joerg.id, "Jörg")}}}})
	if found, _ := searchFinds(root, page, "muller"); !found {
		t.Error("a page is not found by the name it mentions")
	}
	if _, _, rows := searchAnswer(root, "q="+url.QueryEscape("mentions author:test")); len(rows) != 1 {
		t.Errorf("author: with a name as written: %v", rows)
	}
	e.rename(root, "André Root")
	if _, _, rows := searchAnswer(root, "q="+url.QueryEscape("mentions author:andre")); len(rows) != 1 {
		t.Errorf("author: without the accent: %v", rows)
	}
}

func TestAWordAsTypedStandsBeforeTheSameWordWithOtherAccents(t *testing.T) {
	e := newEnv(t)
	owner, _, viewer, space := e.team("ENG")
	owner.page(space, nil, "The coordinator", "x")
	owner.page(space, nil, "First text", "ask the coordinator")
	owner.page(space, nil, "De coördinator", "x")
	owner.page(space, nil, "Second text", "vraag de coördinator")
	want := []string{"The coordinator", "De coördinator", "First text", "Second text"}
	if got := fullTitles(viewer, "coordinator"); !slices.Equal(got, want) {
		t.Errorf("without the accent: %v, want %v", got, want)
	}
	want = []string{"De coördinator", "The coordinator", "Second text", "First text"}
	if got := fullTitles(viewer, "coördinator"); !slices.Equal(got, want) {
		t.Errorf("with the accent: %v, want %v", got, want)
	}
	total, _, _ := searchAnswer(viewer, "q=coordinator")
	if total != 4 {
		t.Errorf("each page counts once: %v", total)
	}
	if _, _, rows := searchAnswer(viewer, "q=coordinator&sort=date"); len(rows) != 4 || rows[0]["title"] != "Second text" {
		t.Errorf("by date: %v", rows)
	}
}

func TestATitleInAnotherSpellingIsFoundBesideTheWordAsTypedInTheText(t *testing.T) {
	e := newEnv(t)
	owner, _, viewer, space := e.team("ENG")
	owner.page(space, nil, "De coördinator", "ask the coordinator")
	for _, typed := range []string{"coordinator", "coördinator"} {
		if got := fullTitles(viewer, typed); !slices.Equal(got, []string{"De coördinator"}) {
			t.Errorf("%q finds %v", typed, got)
		}
	}
}

func TestQuotesAndTheSyntaxKeepTheirMeaningWithAccents(t *testing.T) {
	e := newEnv(t)
	owner, _, viewer, space := e.team("ENG")
	owner.page(space, nil, "Plain", "the head coordinator decides on the budget")
	owner.page(space, nil, "Accented", "de head coördinator beslist over het budget")
	for typed, want := range map[string][]string{
		`"coordinator"`:                 {"Plain"},
		`"coördinator"`:                 {"Accented"},
		`"head coordinator"`:            {"Plain"},
		`"head coördinator" budget`:     {"Accented"},
		`budget NOT coordinator`:        {},
		`budget NOT coördinator`:        {},
		`budget NOT "coordinator"`:      {"Accented"},
		`budget NOT "coördinator"`:      {"Plain"},
		`coordinator OR nothing`:        {"Accented", "Plain"},
		`"coordinator" OR coördinator`:  {"Accented", "Plain"},
		`co*rdinator`:                   {"Accented", "Plain"},
		`coord*`:                        {"Accented", "Plain"},
		`(head coordinator) budget`:     {"Accented", "Plain"},
		`title:accented AND coordinat*`: {"Accented"},
	} {
		got := fullTitles(viewer, typed)
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s finds %v, want %v", typed, got, want)
		}
	}
}

func TestAnExcerptMarksTheWordAsItIsWritten(t *testing.T) {
	e := newEnv(t)
	owner, _, viewer, space := e.team("ENG")
	owner.page(space, nil, "Far", strings.Repeat("filler words come first ", 200)+"then the Coördinator speaks in the Hauptstraße")
	for typed, want := range map[string]string{
		"coordinator":        "[[[Coördinator]]]",
		"hauptstrasse":       "[[[Hauptstraße]]]",
		"filler coordinator": "[[[filler]]]",
	} {
		if out := snippetsOf(viewer, "q="+url.QueryEscape(typed)); !strings.Contains(out, want) {
			t.Errorf("%q does not mark %s: %s", typed, want, out)
		}
	}
	// Quotes ask for the word as typed, so another spelling in the same text is not marked.
	owner.page(space, nil, "Both", "the coordinator and the coördinator")
	if out := snippetsOf(viewer, "q="+url.QueryEscape(`"coordinator"`)); !strings.Contains(out, "[[[coordinator]]]") || strings.Contains(out, "[[[coördinator]]]") {
		t.Errorf("a quoted word: %s", out)
	}
}

// The same rule on the rows shown decides, whichever way a word is spelled (ORG-011).
func TestAPageHiddenFromAReaderIsNotFoundByAnotherSpelling(t *testing.T) {
	e := newEnv(t)
	owner, _, viewer, space := e.team("ENG")
	closed, _ := owner.space("HR")
	hidden := owner.page(space, nil, "De coördinator", "coördinator 東京タワー")
	owner.restrict(hidden, "view", owner.id)
	owner.file(hidden, "coördinator.txt", "x")
	owner.comment(hidden, "coördinator")
	elsewhere := owner.page(closed, nil, "Een coördinator", "coördinator 東京タワー")
	owner.publish(elsewhere, "Een coördinator", 1, taskDoc(map[string]any{"checked": false}, "coördinator"))
	for _, query := range []string{"q=coordinator", "q=coordinator&sort=date", "q=coordinatr", "q=coordinator&kind=comment", "q=coordinator&kind=task",
		"q=" + url.QueryEscape("京タ"), "q=" + url.QueryEscape("coord* OR ordinator")} {
		if total, _, rows := searchAnswer(viewer, query); total != 0 || len(rows) != 0 {
			t.Errorf("%s shows or counts what the reader may not see: %v %v", query, total, rows)
		}
	}
	for _, typed := range []string{"coordinator", "ordinat"} {
		if pages, files := quickTitles(viewer, typed), quickFiles(viewer, typed); len(pages)+len(files) != 0 {
			t.Errorf("the box shows %v %v for %q", pages, files, typed)
		}
	}
	if total, _, _ := searchAnswer(owner, "q=coordinator"); total != 2 {
		t.Errorf("the owner finds both: %v", total)
	}
}

// A reader never finds a controlled page by a word only its working version holds (DOC-520).
func TestAnotherSpellingInAWorkingVersionIsFoundByItsAuthorsOnly(t *testing.T) {
	e := newEnv(t)
	w := newControlWorld(e, "DCS")
	page := w.controlled("Calibration", "approved words")
	w.approve(page)
	w.publishDoc(page, "Calibration", para("de coördinator van 東京タワー"))
	for _, typed := range []string{"coordinator", "京タ"} {
		if found, _ := searchFinds(w.reader, page, url.QueryEscape(typed)); found {
			t.Errorf("a reader finds the working version by %q", typed)
		}
		if found, _ := searchFinds(w.author, page, url.QueryEscape(typed)); !found {
			t.Errorf("the author does not find the working version by %q", typed)
		}
	}
}

func TestAPartOfATitleAndATypoAreFoundWithoutAccents(t *testing.T) {
	e := newEnv(t)
	owner, _, viewer, space := e.team("ENG")
	page := owner.page(space, nil, "Coördinatoren", "x")
	owner.file(page, "vergaderingcoördinator.txt", "x")
	for _, typed := range []string{"ordinatoren", "coordnatoren"} {
		if got := quickTitles(viewer, typed); !has(got, "Coördinatoren") {
			t.Errorf("%q: %v", typed, got)
		}
	}
	// Four letters are too few for a typo, so only a part of the word that holds an accent finds these.
	owner.page(space, nil, "Überprüfung", "x")
	for _, typed := range []string{"pruf", "PRÜF"} {
		if got := quickTitles(viewer, typed); !has(got, "Überprüfung") {
			t.Errorf("%q: %v", typed, got)
		}
	}
	if got := quickFiles(viewer, "coor"); !has(got, "vergaderingcoördinator.txt") {
		t.Errorf("a part of a file name: %v", got)
	}
}

// sentencePages are pages that hold one sentence, each in a place of its own.
type sentencePages struct {
	viewer *user
	file   string
	// text is the page with the sentence in its text; places has that one and the others.
	text   string
	places map[string]string
}

func pagesWithSentence(t *testing.T, sentence string) sentencePages {
	e := newEnv(t)
	owner, _, viewer, space := e.team("ENG")
	pages := sentencePages{viewer: viewer, file: sentence + ".txt", text: owner.page(space, nil, "Notes", "x "+sentence)}
	onFile := owner.page(space, nil, "Files", "x")
	owner.file(onFile, pages.file, "x")
	tasked := owner.page(space, nil, "Task", "x")
	owner.publish(tasked, "Task", 1, taskDoc(map[string]any{"checked": false}, sentence))
	owner.comment(tasked, sentence)
	pages.places = map[string]string{"title": owner.page(space, nil, sentence, "x"), "text": pages.text, "file name": onFile, "task": tasked}
	return pages
}

func (p sentencePages) checkFound(t *testing.T, typed string) {
	t.Helper()
	query := url.QueryEscape(typed)
	for place, page := range p.places {
		if found, _ := searchFinds(p.viewer, page, query); !found {
			t.Errorf("%s does not find the %s", typed, place)
		}
	}
	if found, _ := searchFinds(p.viewer, p.text, url.QueryEscape(`"`+typed+`"`)); !found {
		t.Errorf("%s in quotes does not find the text", typed)
	}
	if got := quickFiles(p.viewer, typed); !has(got, p.file) {
		t.Errorf("%s does not find the file in the box: %v", typed, got)
	}
	for _, kind := range []string{"task", "comment", "page"} {
		if out := snippetsOf(p.viewer, "kind="+kind+"&q="+query); !strings.Contains(out, "[[["+typed) {
			t.Errorf("%s is not marked in a %s: %s", typed, kind, out)
		}
	}
}

// Text without spaces between words: a word in the middle of a sentence is found, marked, and
// never taken for the same signs further apart (spec 080, FX55).
func TestAWordInsideASentenceWithoutSpacesIsFound(t *testing.T) {
	for _, text := range []struct {
		language, sentence string
		finds, not         []string
	}{
		{"Latin letters in Japanese", "明日はCRMを使います。", []string{"CRM"}, []string{"CRN"}},
		{"Japanese", "明日は東京タワーに行きました。", []string{"東京", "タワー", "東京タワー", "京", "行きました", "明日は東京タワーに行きました"}, []string{"東タワ", "京都", "行東"}},
		{"Chinese", "我们在北京大学学习。", []string{"北京", "大学", "北京大学", "学"}, []string{"京北", "北大", "大京"}},
		{"Korean", "저는 서울대학교에서 공부합니다", []string{"서울", "대학교", "서울대학교"}, []string{"울서", "서대"}},
		{"Thai", "ฉันอยู่ที่ประเทศไทย", []string{"ประเทศ", "ไทย", "ที่"}, []string{"ไทยประเทศ", "เทศไท่"}},
	} {
		t.Run(text.language, func(t *testing.T) {
			// A world for each language: one person may search only so often in a minute.
			pages := pagesWithSentence(t, text.sentence)
			for _, typed := range text.finds {
				pages.checkFound(t, typed)
			}
			for _, typed := range text.not {
				if found, _ := searchFinds(pages.viewer, pages.text, url.QueryEscape(typed)); found {
					t.Errorf("%s finds a text that does not hold it", typed)
				}
			}
		})
	}
}

// An entry written before this release has no other spellings yet. The search finds it by the
// words as written, and by the others once the pass came by.
func TestThePassGivesOlderEntriesTheirOtherSpellings(t *testing.T) {
	e := newEnv(t)
	owner, _, viewer, space := e.team("ENG")
	page := owner.page(space, nil, "De coördinator", "vraag het in 東京タワー")
	e.sql("UPDATE search_documents SET other_words = NULL")
	e.sql("UPDATE search_pages SET other_words = NULL")
	e.sql("UPDATE search_state SET text_version = 2")
	for _, typed := range []string{"coordinator", "京タ"} {
		if found, _ := searchFinds(viewer, page, url.QueryEscape(typed)); found && typed == "京タ" {
			t.Fatalf("%q finds the page before the pass; the test sets nothing up", typed)
		}
	}
	if found, _ := searchFinds(viewer, page, url.QueryEscape("coördinator")); !found {
		t.Fatal("the word as written is not found before the pass")
	}
	e.textPass()
	for _, typed := range []string{"coordinator", "京タ"} {
		if found, _ := searchFinds(viewer, page, url.QueryEscape(typed)); !found {
			t.Errorf("%q does not find the page after the pass", typed)
		}
	}
	if e.count("SELECT count(*) FROM search_pages WHERE other_words IS NOT NULL") != 1 {
		t.Error("the pass did not give the title its other spellings")
	}
	if e.textVersion() != search.TextVersion {
		t.Errorf("the pass is through: version %d", e.textVersion())
	}
}

// Text that is the same word for word holds nothing extra, so it costs no room.
func TestTextWithoutOtherSpellingsStoresNothingMore(t *testing.T) {
	e := newEnv(t)
	owner, _, _, space := e.team("ENG")
	owner.page(space, nil, "Plain words – “quoted”", "plain text … with other signs — and no accents")
	if n := e.count("SELECT count(*) FROM search_documents WHERE other_words IS NOT NULL"); n != 0 {
		t.Errorf("%d entries hold other spellings", n)
	}
}
