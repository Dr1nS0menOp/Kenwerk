// SPDX-License-Identifier: Apache-2.0

package spelling

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/testutil"
)

// said is what the database makes of one sign.
type said struct {
	Sign   int32
	Answer string
}

func ask(t *testing.T, sql string, args ...any) []said {
	t.Helper()
	rows, err := testutil.Database(t).Pool.Query(context.Background(), sql, args...)
	if err != nil {
		t.Fatal(err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[said])
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// Every Latin, Greek and Cyrillic letter, alone and with a mark behind it.
func TestTheDatabaseFoldsAsWeDo(t *testing.T) {
	for _, mark := range []string{"", "\u0301"} {
		answers := ask(t, `SELECT n, search_fold(chr(n) || $1) FROM generate_series(1, 8191) n
			WHERE n < 1424 OR n >= 7680`, mark)
		for _, a := range answers {
			if want := Fold(string(a.Sign) + mark); a.Answer != want {
				t.Errorf("%U%q: the database makes %q of it, we make %q", a.Sign, mark, a.Answer, want)
			}
		}
	}
}

// Every sign there is up to the last Chinese ones: the ones the database splits are the ones we do.
func TestTheDatabaseSplitsAsWeDo(t *testing.T) {
	answers := ask(t, `SELECT n, search_split('a' || chr(n) || 'b') FROM generate_series(1, 262143) n
		WHERE n NOT BETWEEN 55296 AND 57343 AND n % 65536 < 65534 AND normalize(chr(n), NFC) = chr(n)`)
	for _, a := range answers {
		if split := a.Answer != "a"+string(a.Sign)+"b"; split != isUnspaced(a.Sign) {
			t.Fatalf("%U: split by the database %v, by us %v", a.Sign, split, isUnspaced(a.Sign))
		}
	}
}

func TestTheWordsAskedForAreTheWordsStored(t *testing.T) {
	pool := testutil.Database(t).Pool
	for _, c := range []struct {
		text, query string
		want        bool
	}{
		{"De coördinator", Term("coordinator", Ask{}), true},
		{"De coo\u0308rdinator", Term("coördinator", Ask{}), true},
		{"The coordinator", Term("coördinator", Ask{}), true},
		{"De coördinator", Term("coordin", Ask{Prefix: true}), true},
		{"De coördinator", Term("coordin", Ask{}), false},
		{"De coördinator", Term("coordinator", Ask{AsTyped: true}), false},
		{"De coördinator", Term("coördinator", Ask{AsTyped: true}), true},
		{"Hauptstraße 12", Term("hauptstrasse", Ask{}), true},
		{"l'été d'Eté", Term("ete", Ask{}), true},
		{`é\ é'' 'é'`, Term("e", Ask{}), true},
		{"明日は東京タワーに行きました。", Term("東京", Ask{}), true},
		{"明日は東京タワーに行きました。", Term("京", Ask{}), true},
		{"明日は東京タワーに行きました。", Term("た", Ask{}), true},
		{"明日は東京タワーに行きました。", Term("京都", Ask{}), false},
		{"東タワ京", Term("東京", Ask{}), false},
		{"東京 plan", Phrase([]string{"東京", "plan"}, ""), true},
		{"東京都 plan", Phrase([]string{"東京", "plan"}, ""), false},
		{"新DB設計書", Term("DB設計", Ask{}), true},
		{"か\u3099っこう", Term("がっこう", Ask{}), true},
		{"서울대학교에서", Term("대학교", Ask{}), true},
		{"ฉันอยู่ที่ประเทศไทย", Term("ประเทศ", Ask{}), true},
	} {
		var got bool
		if err := pool.QueryRow(context.Background(), "SELECT search_vector($1) @@ to_tsquery('simple', $2)", c.text, c.query).Scan(&got); err != nil {
			t.Fatalf("%s: %v", c.query, err)
		}
		if got != c.want {
			t.Errorf("%s in %q: %v, want %v", c.query, c.text, got, c.want)
		}
	}
}

// Words past what PostgreSQL holds in one tsvector must not stop a page from being saved.
func TestAPageWithTooManyWordsKeepsItsWordsAsWritten(t *testing.T) {
	var none bool
	err := testutil.Database(t).Pool.QueryRow(context.Background(), `SELECT search_other_words('Title', '',
		(SELECT string_agg('coördinatie' || n || repeat('x', 40), ' ') FROM generate_series(1, 12000) n)) IS NULL`).Scan(&none)
	if err != nil || !none {
		t.Fatalf("no other spellings %v, error %v", none, err)
	}
}

func TestAnExcerptShowsThePartWithAnotherSpelling(t *testing.T) {
	marks := Marks{Start: "[[[", End: "]]]", Words: []Sought{{Word: "hauptstrasse"}}}
	var got string
	err := testutil.Database(t).Pool.QueryRow(context.Background(), `SELECT search_excerpt(repeat('filler words ', 200) || 'in the HAUPTSTRAẞE now', to_tsquery('simple', $1), $2)`,
		Term("hauptstrasse", Ask{}), marks.Finder()).Scan(&got)
	if err != nil {
		t.Fatal(err)
	}
	if out := marks.Add(got); len(got) > 400 || out == got {
		t.Errorf("the excerpt does not show the word: %q", out)
	}
}
