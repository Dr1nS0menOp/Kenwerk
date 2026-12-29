// SPDX-License-Identifier: Apache-2.0

package search

import (
	"context"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/spelling"
)

// window is how many of the newest pages a search reads word by word before it goes to
// the index of words. For a common word that finds a page of results at once.
const window = "2000"

// mentionLimit bounds the pages found through a name, as a name can be on many pages.
const mentionLimit = 2000

// tier is a step in the order of the results. Within a tier, newest first. Nothing is left
// out, however old: it only stands further on.
type tier struct {
	match string
	// readsText says that the tier needs the words of the page, which cost far more to
	// read than the row in search_pages.
	readsText bool
	// byWords is the tier for the index of words: what is left to check once the index has
	// given its rows. Empty for a tier that the index of words does not serve.
	byWords string
	// order replaces newest first, for a tier that sorts by something else first.
	order string
	// asTyped says that the tier matches the words as they were typed. With NOT, a page may hold
	// what was left out in another spelling, so such a tier then asks for all spellings too.
	asTyped bool
	// others is the tier of the pages that hold the words in another spelling only.
	others bool
}

// other_words holds every word of a page in all its spellings, where there are any: with and
// without accents, and the signs of a script without spaces two by two (migration 0151). Where it
// is empty, tsv and words are all there is.
const (
	matchesWords = `to_tsquery('simple', @words)`
	matchesWide  = `to_tsquery('simple', @wide)`
	// matchesHeld is the words as typed where they help to say what is found (Parsed.held).
	matchesHeld = `to_tsquery('simple', @held)`
	notAsTyped  = ` AND lower(w.title) <> lower(@text)`
	// titleHolds and textHolds say whether a title or a page holds the words in any spelling. A title
	// is too short to need the words as typed beside it. The words of a page are asked once where that
	// says enough (sqlOf.apart), because unpacking them is most of the work. Never NULL: NOT stands in
	// front of both.
	titleHolds = `COALESCE(w.other_words, w.words) @@ ` + matchesWide
	textHolds  = `(d.tsv @@ ` + matchesHeld + ` OR (d.other_words IS NOT NULL AND d.other_words @@ ` + matchesWide + `) OR (@apart AND d.other_words IS NULL AND d.tsv @@ ` + matchesWide + `))`
)

var (
	// exactTier is the title as it was typed.
	exactTier = tier{match: `lower(w.title) = lower(@text)`}
	// titleTier is every word in the title. A title holds all the words of plain typing.
	titleTier = tier{match: `w.words @@ ` + matchesWords + notAsTyped}
	// languageTitleTier checks the rest of the page too: NOT looks at more than the title.
	languageTitleTier = tier{match: `w.words @@ ` + matchesWords + ` AND d.tsv @@ ` + matchesWords, readsText: true, asTyped: true}
	// otherTitleTier and languageOtherTitleTier are the titles that hold the words in another
	// spelling. They come after those that hold them as typed (spec 080, FX55).
	otherTitleTier         = tier{match: `NOT w.words @@ ` + matchesWords + notAsTyped, others: true}
	languageOtherTitleTier = tier{match: textHolds + ` AND NOT (w.words @@ ` + matchesWords + ` AND d.tsv @@ ` + matchesWords + `)`, readsText: true, others: true}
	textTier               = tier{match: `d.tsv @@ ` + matchesWords + ` AND NOT ` + titleHolds, readsText: true, byWords: `NOT ` + titleHolds, asTyped: true}
	// otherTextTier asks the index at once: the pages with other spellings are few.
	otherTextTier = tier{byWords: `NOT ` + titleHolds, others: true}
	// anyTier takes every spelling at once: a list by date puts none of them first.
	anyTier = tier{match: textHolds, readsText: true, byWords: `true`}
	// mentionTier stands apart: an OR with the words would keep the index of words from
	// being used, for every search that matches a name.
	mentionTier = tier{match: `w.page_id = ANY(@mentioned) AND NOT ` + textHolds, readsText: true}
	// workingTier is the working version of a controlled page, for its authors: its entry was
	// matched in prepare, and only for pages the person may edit (spec 064, DOC-520). Everything
	// else about the page, its space and the filters, still decides here.
	workingTier = tier{match: `w.page_id = ANY(@authored)`}
	// containsTier is a title that holds the typed text inside a word, such as "port" in
	// "Quarterly report", through the index of trigrams (spec 047, D13). Accents do not count.
	containsTier = tier{match: `search_fold(w.title) LIKE @like AND NOT ` + titleHolds + notAsTyped}
	// nearTier is a title near the typed words: a letter dropped, doubled, swapped or wrong.
	// The closest come first, and within the same closeness the newest.
	nearTier = tier{match: `search_fold(w.title) %> @folded AND search_fold(w.title) NOT LIKE @like AND NOT ` + titleHolds + notAsTyped,
		order: ` ORDER BY word_similarity(@folded, search_fold(w.title)) DESC, w.updated_at DESC, w.page_id DESC LIMIT @need`}
)

// Typed text of fewer letters has too few trigrams to mean anything, and longer text is
// no name (spec 047, D15). A typo needs more: below five letters, a word that only starts
// with the same two letters already counts as near ("week" and "Welcome").
const (
	minNearRunes = 3
	minTypoRunes = 5
	maxNearRunes = 64
)

// NearThreshold is how close a title must be to count as a typo of the typed words. It was
// settled on the pairs and decoys in testdata/typos.txt (spec 047, D16): at 0.4, 42 of 45
// typos are found and no decoy comes above 0.25; at 0.5 only 37 were found.
const NearThreshold = "0.4"

// wantsNear says whether the near tiers run: plain typing of a sensible length. The search
// syntax keeps its exact meaning (D18).
func wantsNear(parsed Parsed, text string) bool {
	return parsed.Plain && NearLength(text)
}

// NearLength says whether typed text has a length worth looking for inside names.
func NearLength(text string) bool {
	n := utf8.RuneCountInString(strings.TrimSpace(text))
	return n >= minNearRunes && n <= maxNearRunes
}

// TypoLength says whether typed text is long enough to look for names it is a typo of.
func TypoLength(text string) bool {
	n := utf8.RuneCountInString(strings.TrimSpace(text))
	return n >= minTypoRunes && n <= maxNearRunes
}

// FoldedText is the typed text as search_fold writes a title or a name, to compare the two.
func FoldedText(text string) string { return spelling.Fold(strings.TrimSpace(text)) }

// LikeOf is the typed text as a LIKE pattern that holds it anywhere, for text that search_fold
// wrote. % and _ are taken as letters.
func LikeOf(text string) string {
	escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(FoldedText(text))
	return "%" + escaped + "%"
}

// rowScope is what can be told from search_pages alone, so a walk through the newest
// pages counts only pages this search can show.
const rowScope = `w.space_id = ANY(@spaces) AND w.published AND w.kind <> 'template'
	AND (@archived::boolean OR NOT w.archived)
	AND (@since::timestamptz IS NULL OR w.updated_at >= @since)
	AND (@until::timestamptz IS NULL OR w.updated_at < @until)
	AND (@kinds::text[] IS NULL OR w.kind = ANY(@kinds))`

// notHidden is here for speed. The rule that counts is perm_visible_pages in pickedRows,
// which every result passes.
const notHidden = ` AND w.page_id NOT IN (SELECT unnest(@hidden::uuid[]))`

// pageFilters need the page itself. Most searches have none of them.
const pageFilters = `
	AND (@author::uuid IS NULL OR p.updated_by = @author)
	AND (@labels::text[] IS NULL OR EXISTS (SELECT 1 FROM page_labels l WHERE l.page_id = p.id AND l.label = ANY(@labels))
	     OR EXISTS (SELECT 1 FROM attachments fa JOIN attachment_labels fl ON fl.attachment_id = fa.id
	                WHERE fa.page_id = p.id AND fa.status = 'active' AND fl.label = ANY(@labels)))
	AND (@contributors::uuid[] IS NULL OR p.created_by = ANY(@contributors)
	     OR EXISTS (SELECT 1 FROM page_versions pv WHERE pv.page_id = p.id AND pv.author_id = ANY(@contributors)))
	AND (@stage = '' OR p.stage_text = @stage)
	AND (@below::uuid IS NULL OR EXISTS (SELECT 1 FROM page_tree t WHERE t.ancestor_id = @below AND t.descendant_id = p.id))
	AND (@spacekeys::text[] IS NULL OR w.space_id IN (SELECT ks.id FROM spaces ks WHERE lower(ks.key) = ANY(@spacekeys)))
	AND (@authors::text[] IS NULL OR EXISTS (SELECT 1 FROM unnest(@authors::text[]) a
	     JOIN users u ON position(search_fold(a) IN search_fold(u.display_name)) > 0 WHERE u.id = p.updated_by OR u.id = p.created_by))
	AND (@templates::uuid[] IS NULL OR p.id IN (SELECT o.page_id FROM template_origin_pages(@templates::uuid[]) o))`

const wildcardFilter = `
	AND NOT EXISTS (SELECT 1 FROM unnest(@patterns::text[]) pt WHERE NOT (d.title || ' ' || d.body) ~* pt)`

const (
	newestFirst = ` ORDER BY w.updated_at DESC, w.page_id DESC`
	newest      = newestFirst + ` LIMIT @need`
	// everyRowOrder sorts on an expression on purpose. On the plain column the planner
	// may walk the dates and read the text of all pages, for a common word that only old
	// pages hold. Here it has to start from the index of words (spec 028, D3).
	everyRowOrder = ` ORDER BY w.updated_at + interval '0' DESC, w.page_id DESC LIMIT @need`
	recentRows    = `(SELECT * FROM search_pages w WHERE ` + rowScope + ` ORDER BY w.updated_at DESC, w.page_id DESC LIMIT ` + window + `) w`
)

// sqlOf puts together the statement of one step. Everything in it is a constant of this
// file: what was typed only ever travels as an argument.
type sqlOf struct {
	pageFilter bool
	wildcards  bool
	// negated is what the typed words say (Parsed), and apart what follows from them.
	negated bool
	apart   bool
}

// apart says whether a page without other spellings can match in any spelling and not as typed: it can
// only hold a word that was typed with an accent, or meet a NOT inside a NOT.
func apart(parsed Parsed) bool { return parsed.Accented || parsed.Negated }

// holdsOthers is the condition for another spelling, in the shape the index of other words serves.
func (s sqlOf) holdsOthers(others, words string) string {
	if !s.apart {
		return others + ` @@ ` + matchesWide
	}
	return s.holdsAny(others, words)
}

// holdsAny is the condition for any spelling, in a shape that both indexes of words serve.
func (s sqlOf) holdsAny(others, words string) string {
	holds := others + ` @@ ` + matchesWide + ` OR ` + words + ` @@ ` + matchesHeld
	if s.apart {
		holds += ` OR (` + others + ` IS NULL AND ` + words + ` @@ ` + matchesWide + `)`
	}
	return `(` + holds + `)`
}

func (s sqlOf) readsText(t tier) bool {
	return t.readsText || s.wildcards || (t.asTyped && s.negated)
}

func (s sqlOf) tail(t tier) string {
	where := t.match + notHidden
	if t.asTyped && s.negated {
		where += ` AND ` + textHolds
	}
	if s.pageFilter {
		where += pageFilters
	}
	if s.wildcards {
		where += wildcardFilter
	}
	return where
}

func (s sqlOf) joins(t tier) string {
	out := ""
	if s.readsText(t) {
		out += ` JOIN search_documents d ON d.page_id = w.page_id`
	}
	if s.pageFilter {
		out += ` JOIN pages p ON p.id = w.page_id`
	}
	return out
}

func (s sqlOf) recent(t tier) string {
	return `SELECT w.page_id FROM ` + recentRows + s.joins(t) + ` WHERE ` + s.tail(t) + newest
}

// wordHits asks the index of words and nothing else, once. Kept apart, so the planner cannot
// read the words of every page instead, which took 200 ms. MATERIALIZED makes it once: as a
// subquery it was asked again for every page of the space whenever the statistics still
// counted that space as small, as after an import of many pages, which took 2.4 s for 2,100
// pages and ran past the time of a search.
func (s sqlOf) wordHits(t tier) string {
	return `WITH h AS MATERIALIZED (SELECT x.page_id FROM search_documents x WHERE ` + s.hits(t) + `) `
}

// hits is what a tier asks the index of words: the words as typed, another spelling and not as
// typed, or any spelling. EXCEPT lets the index answer "not as typed" as well: a condition would
// unpack the words of every page that holds them.
func (s sqlOf) hits(t tier) string {
	switch {
	case t.asTyped:
		return `x.tsv @@ ` + matchesWords
	case t.others:
		return s.holdsOthers(`x.other_words`, `x.tsv`) + ` EXCEPT SELECT y.page_id FROM search_documents y WHERE y.tsv @@ ` + matchesWords
	}
	return s.holdsAny(`x.other_words`, `x.tsv`)
}

// titles reads a title tier in one step. A title is small, so even a walk past many of them
// costs little, and the index of titles settles the rest. The planner may choose here.
func (s sqlOf) titles(t tier) string {
	order := newest
	if t.order != "" {
		order = t.order
	}
	return `SELECT w.page_id` + s.titleRows(t) + order
}

func (s sqlOf) titleRows(t tier) string {
	where := rowScope
	if t.others {
		where += ` AND ` + s.holdsOthers(`w.other_words`, `w.words`)
	}
	return ` FROM search_pages w` + s.joins(t) + ` WHERE ` + where + ` AND ` + s.tail(t)
}

// titlesBefore reads a title tier and then next, in one round trip. The limit of next is what the
// first left of it, and a limit of 0 reads nothing, so next costs nothing once the first filled it.
func (s sqlOf) titlesBefore(next tier) func(tier) string {
	return func(first tier) string {
		return `WITH before AS MATERIALIZED (SELECT 1 AS step, w.updated_at, w.page_id` + s.titleRows(first) + newestFirst + ` LIMIT @need),
			after AS MATERIALIZED (SELECT 2 AS step, w.updated_at, w.page_id` + s.titleRows(next) + newestFirst + `
				LIMIT greatest(@need - (SELECT count(*) FROM before), 0))
			SELECT f.page_id FROM (SELECT * FROM before UNION ALL SELECT * FROM after) f ORDER BY f.step, f.updated_at DESC, f.page_id DESC`
	}
}

func (s sqlOf) every(t tier) string {
	if t.byWords == "" {
		return `SELECT w.page_id FROM search_pages w` + s.joins(t) + ` WHERE ` + rowScope + ` AND ` + s.tail(t) + everyRowOrder
	}
	rest := tier{match: t.byWords, asTyped: t.asTyped}
	return s.wordHits(t) + `SELECT w.page_id FROM h JOIN search_pages w ON w.page_id = h.page_id` + s.joins(rest) + ` WHERE ` + rowScope + ` AND ` +
		s.tail(rest) + everyRowOrder
}

// windowIsFull tells whether the newest pages run past the window. If not, the window
// held every page of this search, and there is no need to look further.
const windowIsFull = `SELECT count(*) >= ` + window + ` FROM (SELECT 1 FROM search_pages w WHERE ` + rowScope + ` LIMIT ` + window + `) c`

// The spaces a person may view and the pages hidden from them only narrow the search. The rule
// itself is applied to every picked row, in pickedRows.
const (
	visibleActiveSpaces = `SELECT g.space_id FROM perm_spaces(@user, 'space.view', @credential) g JOIN spaces s ON s.id = g.space_id
		WHERE s.status = 'active'`
	visibleEverySpace = `SELECT g.space_id FROM perm_spaces(@user, 'space.view', @credential) g`
	hiddenPages       = `SELECT h.page_id FROM perm_hidden_pages(@user) h`
)

// searchSettings are the settings of a search, set for the rest of its transaction. A cached plan
// cannot know how common a word is, and the right plan for a word in every page is the wrong one
// for a word in ten. A search is short and many run at once, so workers only take CPU from
// everyone else. Statements after the one that sets them are planned under them, so the picking
// reads (and everything else of the transaction) run with them; enable_seqscan is for picking
// only: on the small tables around it, a scan is the right plan, so whatever else a screen asks
// beside a search is asked before it.
const searchSettings = `cfg AS MATERIALIZED (SELECT set_config('statement_timeout', '3000', true) AS timeout,
		set_config('plan_cache_mode', 'force_custom_plan', true) AS plans,
		set_config('max_parallel_workers_per_gather', '0', true) AS workers,
		set_config('pg_trgm.word_similarity_threshold', '` + NearThreshold + `', true) AS threshold,
		set_config('enable_seqscan', 'off', true) AS scans)`

// prepareSQL works out in one round trip what every step of a search uses: the settings above,
// the spaces of the person (only when the memo of this node does not hold them under the
// generation that is current, which is what @memogen is: the database says so inside the snapshot
// that would read them), the hidden pages, the pages found through a name and the working
// versions of the person. The planner does not count what it costs to unpack the words of a row.
// For a word in a fifth of the pages it reads them all, 175 ms against 13 ms through the index.
const prepareSQL = `WITH ` + searchSettings + `, gen AS (SELECT n, n IS DISTINCT FROM @memogen::bigint AS changed FROM permission_generation)
	SELECT gen.n, gen.changed,
		CASE WHEN gen.changed THEN ARRAY(` + visibleActiveSpaces + `) END,
		CASE WHEN gen.changed THEN ARRAY(` + visibleEverySpace + `) END,
		ARRAY(` + hiddenPages + `), ARRAY(` + mentionHits + `), ARRAY(` + workingMatches + `)
	FROM gen CROSS JOIN cfg`

// mentionHits finds pages through the names they mention. The index holds no names, so a
// rename and an anonymised person are followed (spec 010, D6). It starts from people whose
// name holds a typed word, so a search for anything else costs next to nothing.
const mentionHits = `SELECT n.page_id FROM (
		SELECT m.page_id, search_vector(string_agg(COALESCE(u.display_name, g.name, ''), ' ')) AS tsv
		FROM page_mentions m
		LEFT JOIN users u ON u.id = m.user_id
		LEFT JOIN groups g ON g.id = m.user_id
		WHERE m.page_id IN (SELECT f.page_id FROM page_mentions f WHERE f.user_id IN (
			SELECT x.id FROM users x WHERE search_vector(x.display_name) @@ to_tsquery('simple', @names)
			UNION ALL
			SELECT y.id FROM groups y WHERE search_vector(y.name) @@ to_tsquery('simple', @names)))
		GROUP BY m.page_id
	) n JOIN search_documents x ON x.page_id = n.page_id
	WHERE (COALESCE(x.other_words, x.tsv) || n.tsv) @@ ` + matchesWide + ` OR (x.tsv || n.tsv) @@ ` + matchesHeld + ` LIMIT @mentionlimit`

// pickedRows reads every picked row that the rule lets through, in the order of the picking.
// perm_visible_pages is the rule, for each row on its own and at this moment, so a permission
// that just changed counts at once. The rows are named inside the subquery, so the rule looks
// at those rows and not at every page there is. The picking narrows by restrictions alone, so
// a page the rule hides otherwise, such as a controlled page the reader may not see, can be
// picked: asking the rule about every picked row keeps it out of the total as well as the page
// of results, at the cost of one rule for the whole search (spec 080, SR1). Only the rows of
// this page of results, places @from to @to, get an excerpt, which is what costs. An author of
// a page with a working version sees its working title and excerpt (DOC-520): the rule of
// editing is asked only about the picked rows that have a working entry.
const pickedRows = `SELECT p.id, p.space_id, s.key, s.name, COALESCE(sw.title, p.title), p.emoji, p.kind, p.stage_text, p.stage_color,
		p.archived_at IS NOT NULL OR s.status <> 'active', s.pair_role IS NOT DISTINCT FROM 'draft', s.home_page_id IS NOT DISTINCT FROM p.id,
		CASE WHEN @snippets AND o.place > @from AND o.place <= @to
			THEN search_excerpt(COALESCE(sw.body, d.body), ` + matchesWords + `, @finder) ELSE '' END` + resultEnd + `
	FROM (SELECT o.id, row_number() OVER (ORDER BY o.place) AS place
		FROM unnest(@ids::uuid[]) WITH ORDINALITY o(id, place)
		JOIN pages q ON q.id = o.id AND q.status = 'published'
		JOIN (SELECT v.page_id FROM perm_visible_pages(@user, @credential) v WHERE v.page_id = ANY(@ids)) v ON v.page_id = o.id) o
	JOIN pages p ON p.id = o.id
	JOIN spaces s ON s.id = p.space_id
	JOIN search_documents d ON d.page_id = p.id
	LEFT JOIN search_working sw ON sw.page_id = p.id AND p.id IN (SELECT e.page_id FROM perm_editable_pages(@user, @credential) e
		WHERE e.page_id = ANY (ARRAY(SELECT x.page_id FROM search_working x WHERE x.page_id = ANY(@ids))))
	ORDER BY o.place`

// workingMatches are the working entries a search may use (DOC-520): those that match, and
// then only of pages the person may edit, so the rule is asked about the few rows of drafts
// in progress, in one query.
const workingMatches = `SELECT e.page_id FROM perm_editable_pages(@user, @credential) e WHERE e.page_id = ANY (ARRAY(
	SELECT x.page_id FROM search_working x WHERE COALESCE(x.other_words, x.tsv) @@ ` + matchesWide + ` OR x.tsv @@ ` + matchesHeld + ` OR (@plain AND search_fold(x.title) LIKE @like)))`

// firstOfEach keeps the first place of each page in a list.
func firstOfEach(list []uuid.UUID) []uuid.UUID {
	seen := make(map[uuid.UUID]bool, len(list))
	out := list[:0:0]
	for _, id := range list {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// picking is one search for words on its way through the tiers.
type picking struct {
	tx   pgx.Tx
	args pgx.NamedArgs
	sql  sqlOf
	// page is the rows this request shows. want looks further, for the total.
	page int
	want int
	ids  []uuid.UUID
	// full is whether the window ran out before the pages did, once that is known.
	full *bool
	// stopped says that the page was filled before the total was known.
	stopped bool
}

func (p *picking) read(ctx context.Context, sql string, need int) ([]uuid.UUID, error) {
	p.args["need"] = need
	rows, err := p.tx.Query(ctx, sql, p.args)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

func (p *picking) windowFull(ctx context.Context) (bool, error) {
	if p.full != nil {
		return *p.full, nil
	}
	var full bool
	if err := p.tx.QueryRow(ctx, windowIsFull, p.args).Scan(&full); err != nil {
		return false, err
	}
	p.full = &full
	return full, nil
}

// add takes what one tier finds. First the newest pages, which settles a common word in
// milliseconds. A word that does not fill the page there is rare among them, so the index
// of words has few rows to give, whatever their age.
func (p *picking) add(ctx context.Context, t tier) error {
	need := p.want - len(p.ids)
	if need <= 0 || p.stopped {
		return nil
	}
	found, err := p.read(ctx, p.sql.recent(t), need)
	if err != nil {
		return err
	}
	if len(found) < need && len(p.ids)+len(found) >= p.page {
		// The window is the start of the whole list, so these rows are right as they are.
		// Going on would cost far more than a total is worth.
		p.ids = append(p.ids, found...)
		p.stopped = true
		return nil
	}
	if len(found) < need {
		full, err := p.windowFull(ctx)
		if err != nil {
			return err
		}
		if full {
			if found, err = p.read(ctx, p.sql.every(t), need); err != nil {
				return err
			}
		}
	}
	p.ids = append(p.ids, found...)
	return nil
}

// addAll takes a tier that is small by nature, so there is no need for the window.
func (p *picking) addAll(ctx context.Context, sql func(tier) string, t tier) error {
	need := p.want - len(p.ids)
	if need <= 0 || p.stopped {
		return nil
	}
	found, err := p.read(ctx, sql(t), need)
	if err != nil {
		return err
	}
	p.ids = append(p.ids, found...)
	return nil
}

func wordArgs(userID uuid.UUID, q Query, parsed Parsed) pgx.NamedArgs {
	finder := ""
	if !q.Quick {
		finder = parsed.excerptMarks().Finder()
	}
	return pgx.NamedArgs{
		"user": userID, "words": parsed.TSQuery, "wide": parsed.Wide, "held": parsed.held(), "apart": apart(parsed), "names": parsed.AnyTerm, "text": strings.TrimSpace(q.Text),
		"folded": FoldedText(q.Text), "finder": finder,
		"space": optID(q.SpaceID), "author": optID(q.AuthorID), "since": optTime(q.Since), "until": optTime(q.Until),
		"archived": q.IncludeArchived, "kinds": nilIfEmpty(q.Kinds), "labels": nilIfEmpty(allLabels(q, parsed)),
		"contributors": nilIfEmpty(q.Contributors), "stage": q.Stage, "below": optID(q.Below),
		"spacekeys": nilIfEmpty(parsed.Spaces), "authors": nilIfEmpty(allowedAuthors(q, parsed)),
		"patterns": nilIfEmpty(parsed.Patterns), "mentionlimit": mentionLimit, "snippets": !q.Quick,
		"like": LikeOf(q.Text), "plain": parsed.Plain && NearLength(q.Text), "templates": nilIfEmpty(q.Templates),
	}
}

func hasPageFilter(q Query, parsed Parsed) bool {
	return q.AuthorID != uuid.Nil || len(allLabels(q, parsed)) > 0 || len(q.Contributors) > 0 || q.Stage != "" ||
		q.Below != uuid.Nil || len(parsed.Spaces) > 0 || len(allowedAuthors(q, parsed)) > 0 || len(q.Templates) > 0
}

// narrowedSpaces are the spaces a search looks in: those the person may view, without the
// archived ones unless the search asks for them, and only the one it is narrowed to.
func narrowedSpaces(set permissions.ViewableSpaces, archived bool, only uuid.UUID) []uuid.UUID {
	spaces := set.Active
	if archived {
		spaces = set.All
	}
	if only == uuid.Nil {
		return spaces
	}
	if slices.Contains(spaces, only) {
		return []uuid.UUID{only}
	}
	return []uuid.UUID{}
}

// prepare works out once what every step of the search uses, in one round trip, and says whether
// there is anything to search: a person who may view no space finds nothing (prepareSQL).
func (s *Service) prepare(ctx context.Context, tx db.Querier, userID uuid.UUID, q Query, args pgx.NamedArgs) (bool, error) {
	limit := permissions.CredentialSpaces(ctx)
	known, memoGen, memoed := s.spaces.Lookup(userID, limit)
	args["memogen"] = nil
	if memoed {
		args["memogen"] = memoGen
	}
	var gen int64
	var changed bool
	var active, every, hidden, mentioned, authored []uuid.UUID
	if err := tx.QueryRow(ctx, prepareSQL, args).Scan(&gen, &changed, &active, &every, &hidden, &mentioned, &authored); err != nil {
		return false, err
	}
	if changed {
		known = permissions.ViewableSpaces{Active: active, All: every}
		s.spaces.Keep(gen, userID, limit, known)
	}
	spaces := narrowedSpaces(known, q.IncludeArchived, q.SpaceID)
	if len(spaces) == 0 {
		return false, nil
	}
	args["spaces"], args["hidden"], args["mentioned"], args["authored"] = spaces, hidden, mentioned, authored
	return true, nil
}

// pick walks the tiers. A search by date has one tier: all of it.
func (p *picking) pick(ctx context.Context, q Query, parsed Parsed) error {
	// An author looking for what they are writing finds it first (DOC-520).
	if authored, ok := p.args["authored"].([]uuid.UUID); ok && len(authored) > 0 {
		if err := p.addAll(ctx, p.sql.titles, workingTier); err != nil {
			return err
		}
	}
	if q.ByDate {
		if err := p.add(ctx, anyTier); err != nil {
			return err
		}
		return p.addMentioned(ctx)
	}
	title, otherTitle := languageTitleTier, languageOtherTitleTier
	if parsed.Plain {
		title, otherTitle = titleTier, otherTitleTier
		if err := p.addAll(ctx, p.sql.every, exactTier); err != nil {
			return err
		}
	}
	if err := p.addAll(ctx, p.sql.titlesBefore(otherTitle), title); err != nil {
		return err
	}
	near := wantsNear(parsed, q.Text)
	if near {
		if err := p.addAll(ctx, p.sql.titles, containsTier); err != nil {
			return err
		}
	}
	// In the box a typo in a title is what is looked for; in a full search a real word in
	// the text is the surer find (spec 047, D13).
	typos := near && TypoLength(q.Text)
	if typos && q.Quick {
		if err := p.addAll(ctx, p.sql.titles, nearTier); err != nil {
			return err
		}
	}
	if err := p.add(ctx, textTier); err != nil {
		return err
	}
	if err := p.addAll(ctx, p.sql.every, otherTextTier); err != nil {
		return err
	}
	if typos && !q.Quick {
		if err := p.addAll(ctx, p.sql.titles, nearTier); err != nil {
			return err
		}
	}
	return p.addMentioned(ctx)
}

func (p *picking) addMentioned(ctx context.Context) error {
	if mentioned, ok := p.args["mentioned"].([]uuid.UUID); !ok || len(mentioned) == 0 {
		return nil
	}
	return p.addAll(ctx, p.sql.every, mentionTier)
}

// searchWords finds pages by their words (spec 028). Rows are picked by what is cheap to
// know, and only the rows of this page of results are read in full. The picking looks a
// little past the page, which is also how the total is known.
func (s *Service) searchWords(ctx context.Context, userID uuid.UUID, q Query, parsed Parsed) (Results, error) {
	var out Results
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		out, err = s.searchWordsIn(ctx, tx, userID, q, parsed)
		if err == nil && out.TimedOut {
			// The transaction is unusable and cannot be committed: end it with a rollback.
			return errRanOutOfTime
		}
		return err
	})
	if errors.Is(err, errRanOutOfTime) {
		err = nil
	}
	return out, err
}

// errRanOutOfTime ends the transaction of a search that ran out of time; the search itself says so
// in its results, and never as an error (ORG-032).
var errRanOutOfTime = errors.New("search ran out of time")

// searchWordsIn is searchWords in the transaction of the caller, which may be beside others of a
// screen (Quick). The way back to each result is read in it too, so a search holds one connection
// from start to end. A search that ran out of time says so, and leaves the transaction unusable:
// the caller ends it.
func (s *Service) searchWordsIn(ctx context.Context, tx pgx.Tx, userID uuid.UUID, q Query, parsed Parsed) (Results, error) {
	out, err := s.pickAndRead(ctx, tx, userID, q, parsed)
	if timedOut(err) {
		return Results{Results: []Result{}, TimedOut: true}, nil
	}
	if err != nil {
		return out, err
	}
	return out, addBreadcrumbs(ctx, tx, userID, out.Results)
}

func (s *Service) pickAndRead(ctx context.Context, tx pgx.Tx, userID uuid.UUID, q Query, parsed Parsed) (Results, error) {
	out := Results{Results: []Result{}}
	offset := max(q.Offset, 0)
	args := wordArgs(userID, q, parsed)
	args["credential"] = permissions.CredentialSpaces(ctx)
	want := offset + q.Limit
	if !q.Quick {
		want = max(want+1, totalLimit+1)
	}
	ok, err := s.prepare(ctx, tx, userID, q, args)
	if err != nil || !ok {
		return out, err
	}
	p := &picking{tx: tx, args: args, page: offset + q.Limit, want: want,
		sql: sqlOf{pageFilter: hasPageFilter(q, parsed), wildcards: len(parsed.Patterns) > 0, negated: parsed.Negated, apart: apart(parsed)}}
	if err := p.pick(ctx, q, parsed); err != nil {
		return out, err
	}
	// A page found by its working entry may be found again by the entry readers match.
	p.ids = firstOfEach(p.ids)
	if len(p.ids) == 0 {
		return out, nil
	}
	args["ids"], args["from"], args["to"] = p.ids, offset, offset+q.Limit
	rows, err := tx.Query(ctx, pickedRows, args)
	if err != nil {
		return out, err
	}
	// The total counts what the rule lets through, never what was only picked. Capped comes from the
	// same rows, but also says that the picking stopped early, and the picking is narrowed by the
	// remembered spaces: so a stale memory may cost a result, and make the total smaller than the
	// truth, but never counts or shows a page the rule does not let through.
	visible, err := marking(parsed, scanResults)(rows)
	if err != nil {
		return out, err
	}
	out.Total = min(len(visible), totalLimit)
	out.Capped = len(visible) > totalLimit || p.stopped
	out.Results = visible[min(offset, len(visible)):min(offset+q.Limit, len(visible))]
	if out.Results == nil {
		out.Results = []Result{}
	}
	return out, nil
}
