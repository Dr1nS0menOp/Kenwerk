// SPDX-License-Identifier: Apache-2.0

package spelling

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/db"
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
		if split := a.Sign != ' ' && strings.Contains(a.Answer, " "); split != isUnspaced(a.Sign) {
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
		{"De coo\u0308rdinator", Term("coördinator", Ask{AsTyped: true}), true},
		{"De coördinator", Term(wordOf(2047, "x"), Ask{}), false},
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

// wordOf is one word of size bytes that ends in sign.
func wordOf(size int, sign string) string { return strings.Repeat("x", size-len(sign)) + sign }

// PostgreSQL takes a word of 2,046 bytes, and the made spelling of one can be longer than that. It is
// left out then, and nothing else is.
func TestAWordAtTheLimitOfAnIndexIsKept(t *testing.T) {
	pool := testutil.Database(t).Pool
	for _, sign := range []string{"é", "ß", "ά", "ﬀ", "x"} {
		for size := 2042; size <= 2048; size++ {
			var small, other bool
			if err := pool.QueryRow(context.Background(), `SELECT search_vector($1) @@ to_tsquery('simple', $2),
				search_other_words('t', 'é', $1) @@ to_tsquery('simple', $2)`, "café "+wordOf(size, sign), Term("cafe", Ask{})).Scan(&small, &other); err != nil {
				t.Fatalf("a word of %d bytes that ends in %s: %v", size, sign, err)
			}
			if !small || !other {
				t.Errorf("beside a word of %d bytes that ends in %s, the others lose their spellings: %v %v", size, sign, small, other)
			}
		}
	}
}

// A comment and a task with such a word may be there already when an installation is upgraded: the
// indexes of this wave must be built over them, or the node does not start.
func TestAnUpgradeBuildsItsIndexesOverAWordAtTheLimit(t *testing.T) {
	ctx, pool := context.Background(), testutil.EmptyDatabase(t).Pool
	migs, err := db.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	first := slices.IndexFunc(migs, func(m db.Migration) bool { return strings.Contains(m.SQL, "FUNCTION search_folded_beside") })
	if _, err := db.Migrate(ctx, pool, migs[:first], db.Options{}); err != nil {
		t.Fatal(err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	for _, sql := range []string{
		"SET LOCAL session_replication_role = replica", // the rows stand alone here, without their page
		`INSERT INTO comments (id, origin_instance_id, space_id, page_id, author_id, body)
			SELECT gen_random_uuid(), gen_random_uuid(), gen_random_uuid(), gen_random_uuid(), gen_random_uuid(),
				jsonb_build_object('type', 'text', 'text', repeat('x', 2046 - octet_length(s)) || s) FROM unnest('{é,ß,ά}'::text[]) s`,
		`INSERT INTO page_tasks (id, page_id, space_id, text, creator_id, position)
			SELECT gen_random_uuid(), gen_random_uuid(), gen_random_uuid(), repeat('x', 2046 - octet_length(s)) || s, gen_random_uuid(), 0
			FROM unnest('{é,ß,ά}'::text[]) s`,
	} {
		if _, err := tx.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(ctx, pool, migs, db.Options{}); err != nil {
		t.Fatalf("the upgrade stops: %v", err)
	}
}

// A restore sets no search path, and calls the functions that stand in indexes for every row.
func TestTheIndexesCanBeBuiltWithoutASearchPath(t *testing.T) {
	err := pgx.BeginFunc(context.Background(), testutil.Database(t).Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(context.Background(), "SET LOCAL search_path = ''"); err != nil {
			return err
		}
		_, err := tx.Exec(context.Background(), `SELECT public.search_vector(public.search_comment_text(jsonb_build_object('text', n))), public.search_fold(n)
			FROM unnest('{coördinator,東京タワー}'::text[]) n`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// A list that no index helps calls search_fold for every row, so PostgreSQL has to write it into the query.
func TestFoldingANameIsPartOfTheQuery(t *testing.T) {
	rows, err := testutil.Database(t).Pool.Query(context.Background(), "EXPLAIN (VERBOSE, COSTS OFF) SELECT 1 FROM users WHERE search_fold(display_name) = 'x'")
	if err != nil {
		t.Fatal(err)
	}
	plan, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(plan, "\n"), "search_fold") {
		t.Errorf("a call for every row:\n%s", strings.Join(plan, "\n"))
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
