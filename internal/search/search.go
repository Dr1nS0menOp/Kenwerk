// SPDX-License-Identifier: Apache-2.0

// Package search is PostgreSQL full-text search (specs 003 and 011). Results only
// come through perm_visible_pages, the same rule lists use, so search cannot show
// more than the user may see.
package search

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/spelling"
)

const (
	// maxBodyBytes keeps the text below PostgreSQL's 1 MiB tsvector limit.
	maxBodyBytes = 400_000
	// totalLimit: an exact count over a large instance costs more than it tells. Past it a
	// search says "more than", and goes on as far as a person keeps asking.
	totalLimit = 200
	// maxSpellingTitles bounds the words a spelling suggestion looks at.
	maxSpellingTitles = 5000
	maxSpellingEdits  = 2
	defaultLimit      = 25
	maxLimit          = 100
	// slotPatience is how long a search waits for its turn.
	slotPatience = time.Second
	// backgroundPatience is how long a search of a rule, in the background, waits for its turn.
	backgroundPatience = 30 * time.Second
	// searchShare: one connection in this many can search at the same time.
	searchShare = 4
	// queryCanceled is PostgreSQL's code for a statement that ran out of time.
	queryCanceled = "57014"
)

// HighlightStart and HighlightEnd surround matches in a snippet. The client
// turns them into highlighting; snippets are plain text, never HTML.
const (
	HighlightStart = "[[["
	HighlightEnd   = "]]]"
)

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}

// Index stores the searchable text of a page, in the caller's transaction.
func Index(ctx context.Context, q db.Querier, pageID uuid.UUID, title, body string) error {
	_, err := q.Exec(ctx, `INSERT INTO search_documents (page_id, title, body) VALUES ($1, $2, $3)
		ON CONFLICT (page_id) DO UPDATE SET title = EXCLUDED.title, body = EXCLUDED.body, updated_at = now()`,
		pageID, title, truncate(body, maxBodyBytes))
	return err
}

// holdEntry locks the readers' entry of a page until the caller's transaction ends. Whoever writes the names
// or the text of a page takes it in a statement of its own first: a statement reads things as they were when
// it began, so one that waited for another change of the page would write them without that change.
func holdEntry(ctx context.Context, q db.Querier, pageID uuid.UUID) error {
	_, err := q.Exec(ctx, "SELECT 1 FROM search_documents WHERE page_id = $1 FOR NO KEY UPDATE", pageID)
	return err
}

// RefreshNames puts the names of the files and the labels of a page in the index: in the
// entry readers match, the names of the version they see, and in the working entry the names
// as they are now (spec 064, DOC-520).
func RefreshNames(ctx context.Context, q db.Querier, pageID uuid.UUID) error {
	if err := holdEntry(ctx, q, pageID); err != nil {
		return err
	}
	if _, err := q.Exec(ctx, "UPDATE search_documents SET attachment_names = left(search_names($1), $2), updated_at = now() WHERE page_id = $1",
		pageID, maxBodyBytes); err != nil {
		return err
	}
	_, err := q.Exec(ctx, "UPDATE search_working SET attachment_names = left(search_working_names($1), $2), updated_at = now() WHERE page_id = $1",
		pageID, maxBodyBytes)
	return err
}

// IndexWorking stores the working version of a controlled page as its second entry, which
// only those who may see that version match (DOC-520). It exists only while the working
// version differs from the approved one (DOC-1302).
func IndexWorking(ctx context.Context, q db.Querier, pageID uuid.UUID, title, body string) error {
	if err := holdEntry(ctx, q, pageID); err != nil {
		return err
	}
	_, err := q.Exec(ctx, `INSERT INTO search_working (page_id, title, body, attachment_names) VALUES ($1, $2, $3, left(search_working_names($1), $4))
		ON CONFLICT (page_id) DO UPDATE SET title = EXCLUDED.title, body = EXCLUDED.body, attachment_names = EXCLUDED.attachment_names, updated_at = now()`,
		pageID, title, truncate(body, maxBodyBytes), maxBodyBytes)
	return err
}

// DropWorking removes the working entry of a page, once nothing differs from what readers
// see.
func DropWorking(ctx context.Context, q db.Querier, pageID uuid.UUID) error {
	_, err := q.Exec(ctx, "DELETE FROM search_working WHERE page_id = $1", pageID)
	return err
}

// excerptRunes is how much of a text a list shows.
const excerptRunes = 240

// Excerpts gives the start of the text of pages, for a list. The caller has
// already checked that the person may see them.
func Excerpts(ctx context.Context, q db.Querier, ids []uuid.UUID) (map[uuid.UUID]string, error) {
	rows, err := q.Query(ctx, "SELECT page_id, left(body, $2) FROM search_documents WHERE page_id = ANY($1)", ids, excerptRunes)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]string{}
	for rows.Next() {
		var id uuid.UUID
		var text string
		if err := rows.Scan(&id, &text); err != nil {
			return nil, err
		}
		out[id] = text
	}
	return out, rows.Err()
}

// Query is a search request. Zero values mean "no filter".
type Query struct {
	Text         string
	SpaceID      uuid.UUID
	AuthorID     uuid.UUID
	Since        time.Time
	Until        time.Time
	Limit        int
	Offset       int
	Kinds        []string
	Labels       []string
	Contributors []uuid.UUID
	Stage        string
	Below        uuid.UUID
	TitlesOnly   bool
	ByDate       bool
	// IncludeArchived adds what lists leave out: archived pages and spaces (ORG-020).
	IncludeArchived bool
	// MayNamePeople lets author: in the search box match names. It follows "view
	// profiles", and otherwise the field is ignored.
	MayNamePeople bool
	// Quick is the box while typing: titles only, so no snippets, count or spelling.
	Quick bool
	// FromTemplates makes template: a filter (spec 074, TPL-703), and Templates are the
	// templates its names stand for that the reader may see. A name that stands for none
	// finds nothing, without an error.
	FromTemplates bool
	Templates     []uuid.UUID
}

// Crumb is one step of the way to a result.
type Crumb struct {
	ID    uuid.UUID `json:"id"`
	Title string    `json:"title"`
}

// Result is one found page.
type Result struct {
	PageID     uuid.UUID `json:"page_id"`
	SpaceID    uuid.UUID `json:"space_id"`
	SpaceKey   string    `json:"space_key"`
	SpaceName  string    `json:"space_name"`
	Title      string    `json:"title"`
	Emoji      string    `json:"emoji"`
	Kind       string    `json:"kind"`
	StageText  string    `json:"stage_text"`
	StageColor string    `json:"stage_color"`
	Archived   bool      `json:"archived"`
	// Draft marks a result from the draft space of a pair, so a person who sees both copies
	// knows which one readers have (spec 073, PUB-801).
	Draft bool `json:"draft"`
	// Home marks the home page of its space, which a list shows with a mark of its own
	// (NAV-156).
	Home        bool      `json:"home"`
	Snippet     string    `json:"snippet"`
	UpdatedAt   time.Time `json:"updated_at"`
	UpdatedBy   uuid.UUID `json:"updated_by"`
	Breadcrumbs []Crumb   `json:"breadcrumbs"`
	// CommentID is set when a comment was found, and the result links to it.
	CommentID *uuid.UUID `json:"comment_id,omitempty"`
	// Task is set when a task was found (COL-040); the result is then about the page it stands on.
	Task *TaskFacts `json:"task,omitempty"`
}

// TaskFacts is what a task result says about the task, besides its text in the snippet.
type TaskFacts struct {
	ID   uuid.UUID `json:"id"`
	Done bool      `json:"done"`
	// Due is the task's date, as YYYY-MM-DD, or nil without one.
	Due *string `json:"due"`
	// AssigneeName is the name the page shows for the assigned person, or empty.
	AssigneeName string `json:"assignee_name"`
}

// Results is a page of results, with how many there are in all.
type Results struct {
	Results    []Result `json:"results"`
	Total      int      `json:"total"`
	Capped     bool     `json:"capped"`
	Suggestion string   `json:"suggestion"`
	// TimedOut says that the search gave up. No results then means "not known", never
	// "nothing there".
	TimedOut bool `json:"timed_out"`
}

// Service runs searches.
type Service struct {
	pool db.Pool
	// budgets is the share of the connections for search of each class of work, read only once the
	// service is made. However many search at once, the rest stays free for saving and reading
	// (ARC-233), and the searches that rules make in the background never take the slots of people:
	// each class has slots of its own, sized from its own pool.
	budgets map[db.Class]budget
	// spaces keeps the spaces of the people who search, between searches of this node.
	spaces *permissions.SpaceMemo
}

// budget is the slots of one class of work in the search, and how long a search of that class waits
// for one.
type budget struct {
	slots    chan struct{}
	patience time.Duration
}

// budgetsFor makes the budget of every class from the number of connections of its pool. The share
// is small because the limit is CPU: a search takes milliseconds, so few at a time still answer many.
// Nobody watches a search in the background, and a rule run that is told "busy" fails where a person
// would try again, so it waits longer for its turn.
func budgetsFor(connections func(db.Class) int) map[db.Class]budget {
	budgets := make(map[db.Class]budget, len(db.Classes()))
	for _, class := range db.Classes() {
		patience := backgroundPatience
		if class == db.Requests {
			patience = slotPatience
		}
		budgets[class] = budget{slots: make(chan struct{}, max(connections(class)/searchShare, 1)), patience: patience}
	}
	return budgets
}

// NewService creates the service.
func NewService(pool db.Pool) *Service {
	budgets := budgetsFor(func(class db.Class) int { return db.MaxConns(db.WithClass(context.Background(), class), pool) })
	return &Service{pool: pool, budgets: budgets, spaces: permissions.NewSpaceMemo()}
}

// enter waits a moment for a slot of the class of ctx and answers how to give it back. A queue that
// grows without end helps nobody: past this the answer is that it is busy, at once, which the person
// can act on (ARC-234).
func (s *Service) enter(ctx context.Context) (leave func(), err error) {
	b := s.budgets[db.ClassOf(ctx)]
	leave = func() { <-b.slots }
	// A free slot is taken at once. Without this, a timer that ran out on a busy machine
	// could win the select below over a slot that was free all along.
	select {
	case b.slots <- struct{}{}:
		return leave, nil
	default:
	}
	timer := time.NewTimer(b.patience)
	defer timer.Stop()
	select {
	case b.slots <- struct{}{}:
		return leave, nil
	case <-timer.C:
		return nil, apperr.Busy("Search is very busy right now. Try again in a moment.")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func optTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func optID(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}

// searchFilters is shared by the results and their count. A kind of template can
// never get here: perm_visible_pages leaves it out.
const searchFilters = `
	JOIN pages p ON p.id = d.page_id AND p.status = 'published'
	JOIN perm_visible_pages($1, $17) v ON v.page_id = p.id
	JOIN spaces s ON s.id = p.space_id` + searchConditions

// searchConditions are the filters of a search by filters: the part of searchFilters that says
// which of the joined rows count. A single page is judged by the same conditions (match.go).
const searchConditions = `
	WHERE ($3::uuid IS NULL OR p.space_id = $3)
	  AND ($4::uuid IS NULL OR p.updated_by = $4)
	  AND ($5::timestamptz IS NULL OR p.updated_at >= $5)
	  AND ($6::timestamptz IS NULL OR p.updated_at < $6)
	  AND ($7::boolean OR (s.status = 'active' AND p.archived_at IS NULL))
	  AND ($8::text[] IS NULL OR p.kind = ANY($8))
	  AND ($9::text[] IS NULL OR EXISTS (SELECT 1 FROM page_labels l WHERE l.page_id = p.id AND l.label = ANY($9))
	       OR EXISTS (SELECT 1 FROM attachments fa JOIN attachment_labels fl ON fl.attachment_id = fa.id
	                  WHERE fa.page_id = p.id AND fa.status = 'active' AND fl.label = ANY($9)))
	  AND ($10::uuid[] IS NULL OR p.created_by = ANY($10)
	       OR EXISTS (SELECT 1 FROM page_versions w WHERE w.page_id = p.id AND w.author_id = ANY($10)))
	  AND ($11 = '' OR p.stage_text = $11)
	  AND ($12::uuid IS NULL OR EXISTS (SELECT 1 FROM page_tree t WHERE t.ancestor_id = $12 AND t.descendant_id = p.id))
	  AND ($13::text[] IS NULL OR lower(s.key) = ANY($13))
	  AND ($14::text[] IS NULL OR EXISTS (SELECT 1 FROM unnest($14::text[]) a
	       JOIN users u ON position(search_fold(a) IN search_fold(u.display_name)) > 0 WHERE u.id = p.updated_by OR u.id = p.created_by))
	  AND ($15::text[] IS NULL OR NOT EXISTS (SELECT 1 FROM unnest($15::text[]) w WHERE NOT (d.title || ' ' || d.body) ~* w))
	  AND ($16::uuid[] IS NULL OR p.id IN (SELECT o.page_id FROM template_origin_pages($16::uuid[]) o))`

// A search with filters alone has no words to pick by, and is read in one go.
const (
	withoutWords = `FROM (SELECT $2::text) AS q(query)
	JOIN search_documents d ON true` + searchFilters

	resultColumns = `SELECT p.id, p.space_id, s.key, s.name, p.title, p.emoji, p.kind, p.stage_text, p.stage_color,
		p.archived_at IS NOT NULL OR s.status <> 'active', s.pair_role IS NOT DISTINCT FROM 'draft', s.home_page_id IS NOT DISTINCT FROM p.id, `
	resultEnd   = `, p.updated_at, p.updated_by `
	orderByDate = ` ORDER BY CASE WHEN $18 THEN 0 ELSE 0 END, p.updated_at DESC, p.id LIMIT $19 OFFSET $20`

	filtersSQL    = resultColumns + "left(d.body, 200)" + resultEnd + withoutWords + orderByDate
	filtersCount  = `SELECT count(*) FROM (SELECT 1 ` + withoutWords + ` LIMIT $18) c`
	statementTime = "SET LOCAL statement_timeout = 3000"
)

// KindComment asks for comments instead of pages (ORG-024).
const KindComment = "comment"

// A comment is found through perm_visible_comments and nothing else, so a thread for
// editors or a comment in the trash stays out (PRM-077). The words are read the way
// the index on comments reads them (comments_other_words_idx).
const (
	commentsFrom = `FROM to_tsquery('simple', $2) AS q(query)
	JOIN comments c ON search_vector(search_comment_text(c.body)) @@ q.query
	JOIN perm_visible_comments($1, $8) v ON v.comment_id = c.id
	JOIN pages p ON p.id = c.page_id
	JOIN spaces s ON s.id = p.space_id
	WHERE ($3::uuid IS NULL OR p.space_id = $3)
	  AND ($4::uuid IS NULL OR c.author_id = $4)
	  AND ($5::timestamptz IS NULL OR c.created_at >= $5)
	  AND ($6::timestamptz IS NULL OR c.created_at < $6)
	  AND ($7::boolean OR (s.status = 'active' AND p.archived_at IS NULL))`
	commentsSQL = `SELECT c.id, p.id, p.space_id, s.key, s.name, p.title, p.emoji, p.kind, p.stage_text, p.stage_color,
		p.archived_at IS NOT NULL OR s.status <> 'active', s.pair_role IS NOT DISTINCT FROM 'draft', s.home_page_id IS NOT DISTINCT FROM p.id,
		search_excerpt(search_comment_text(c.body), to_tsquery('simple', $11), $12),
		c.created_at, c.author_id ` + commentsFrom + ` ORDER BY c.created_at DESC, c.id LIMIT $9 OFFSET $10`
	commentsCount = `SELECT count(*) FROM (SELECT 1 ` + commentsFrom + ` LIMIT $9) n`
)

// KindTask asks for tasks instead of pages (COL-040).
const KindTask = "task"

// A task is found through perm_visible_pages of its page and nothing else, at the moment of the
// search. page_tasks holds the tasks of the version readers see, so a task of a working version
// is found once that version is approved (spec 086, D7). The words are read the way the index
// on tasks reads them (page_tasks_other_words_idx). Open tasks come first, then the nearest date.
const (
	tasksFrom = `FROM to_tsquery('simple', $2) AS q(query)
	JOIN page_tasks t ON search_vector(t.text) @@ q.query
	JOIN perm_visible_pages($1, $6) v ON v.page_id = t.page_id
	JOIN pages p ON p.id = t.page_id AND p.status = 'published'
	JOIN spaces s ON s.id = p.space_id
	LEFT JOIN users u ON u.id = t.assignee_id
	WHERE ($3::uuid IS NULL OR p.space_id = $3)
	  AND ($4::boolean OR (s.status = 'active' AND p.archived_at IS NULL))
	  AND ($5::text[] IS NULL OR lower(s.key) = ANY($5))`
	tasksSQL = `SELECT t.id, t.done, t.due_on::text, COALESCE(u.display_name, ''),
		p.id, p.space_id, s.key, s.name, p.title, p.emoji, p.kind, p.stage_text, p.stage_color,
		p.archived_at IS NOT NULL OR s.status <> 'active', s.pair_role IS NOT DISTINCT FROM 'draft', s.home_page_id IS NOT DISTINCT FROM p.id,
		search_excerpt(t.text, to_tsquery('simple', $9), $10), t.updated_at, p.updated_by ` + tasksFrom + `
		ORDER BY t.done, t.due_on NULLS LAST, t.updated_at DESC, t.id LIMIT $7 OFFSET $8`
	tasksCount = `SELECT count(*) FROM (SELECT 1 ` + tasksFrom + ` LIMIT $7) n`
)

func nilIfEmpty[T any](list []T) []T {
	if len(list) == 0 {
		return nil
	}
	return list
}

// holdsWords is the condition of a search by filters on the words of the page, in any spelling: $2
// is empty for a query without words. held is the parameter with the words as typed (Parsed.held).
func holdsWords(held string) string {
	return `
	  AND ($2 = '' OR COALESCE(d.other_words, d.tsv) @@ to_tsquery('simple', $2) OR d.tsv @@ to_tsquery('simple', ` + held + `))`
}

// excerptMarks are the marks of an excerpt for what a search asked.
func (p Parsed) excerptMarks() spelling.Marks {
	return spelling.Marks{Start: HighlightStart, End: HighlightEnd, Words: p.marks}
}

// marking reads results and marks in their excerpts what PostgreSQL left: it knows the words as
// they were typed, not in another spelling.
func marking(parsed Parsed, scan func(pgx.Rows) ([]Result, error)) func(pgx.Rows) ([]Result, error) {
	return func(rows pgx.Rows) ([]Result, error) {
		found, err := scan(rows)
		marks := parsed.excerptMarks()
		for i := range found {
			found[i].Snippet = marks.Add(found[i].Snippet)
		}
		return found, err
	}
}

// filterArgs are $1 to $17 of a search by filters; $17 holds the spaces of the credential.
func filterArgs(ctx context.Context, userID uuid.UUID, q Query, parsed Parsed) []any {
	return []any{userID, parsed.Wide, optID(q.SpaceID), optID(q.AuthorID), optTime(q.Since), optTime(q.Until), q.IncludeArchived,
		nilIfEmpty(q.Kinds), nilIfEmpty(allLabels(q, parsed)), nilIfEmpty(q.Contributors), q.Stage, optID(q.Below),
		nilIfEmpty(parsed.Spaces), nilIfEmpty(allowedAuthors(q, parsed)), nilIfEmpty(parsed.Patterns), nilIfEmpty(q.Templates),
		permissions.CredentialSpaces(ctx)}
}

// findsNothing says a search names templates through template: and none of them is one the
// reader may see: it finds nothing, and says nothing about why (TPL-703, ORG-032).
func findsNothing(q Query, parsed Parsed) bool {
	return q.FromTemplates && len(parsed.Templates) > 0 && len(q.Templates) == 0
}

func allLabels(q Query, parsed Parsed) []string {
	return append(slices.Clone(q.Labels), parsed.Labels...)
}

func allowedAuthors(q Query, parsed Parsed) []string {
	if q.MayNamePeople {
		return parsed.Authors
	}
	return nil
}

func hasFilters(q Query, parsed Parsed) bool {
	return len(q.Labels)+len(parsed.Labels)+len(parsed.Spaces)+len(q.Contributors)+len(q.Templates) > 0 || q.Stage != "" ||
		q.Below != uuid.Nil
}

func scanResults(rows pgx.Rows) ([]Result, error) {
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Result, error) {
		var v Result
		err := r.Scan(&v.PageID, &v.SpaceID, &v.SpaceKey, &v.SpaceName, &v.Title, &v.Emoji, &v.Kind, &v.StageText, &v.StageColor,
			&v.Archived, &v.Draft, &v.Home, &v.Snippet, &v.UpdatedAt, &v.UpdatedBy)
		return v, err
	})
}

// timedOut is PostgreSQL saying that a statement ran out of time.
func timedOut(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == queryCanceled
}

// beginner is the pool or a transaction of it: both run queries and begin a transaction, which
// inside a transaction is a savepoint, so running out of time rolls back that part only.
type beginner interface {
	db.Querier
	Begin(ctx context.Context) (pgx.Tx, error)
}

// run does the two queries of a search without a way to pick rows first. Running out of
// time gives no error, because a search never does (ORG-032), but it does not pass for
// an empty answer either: TimedOut says so.
func run(ctx context.Context, from beginner, sqlText, countText string, args, page []any, scan func(pgx.Rows) ([]Result, error)) (Results, error) {
	out := Results{Results: []Result{}}
	err := pgx.BeginFunc(ctx, from, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, statementTime); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, sqlText, append(slices.Clone(args), page...)...)
		if err != nil {
			return err
		}
		if out.Results, err = scan(rows); err != nil {
			return err
		}
		total := 0
		if err := tx.QueryRow(ctx, countText, append(slices.Clone(args), totalLimit+1)...).Scan(&total); err != nil {
			return err
		}
		out.Total = min(total, totalLimit)
		out.Capped = total > totalLimit
		return nil
	})
	if timedOut(err) {
		return Results{Results: []Result{}, TimedOut: true}, nil
	}
	if out.Results == nil {
		out.Results = []Result{}
	}
	return out, err
}

// crumbRows are the ways back to the shown results, each ancestor marked when it is a controlled
// page that waits for its first approval or was withdrawn. A restriction to view is inherited,
// so such an ancestor is the only kind the rule can hide above a page the person may see; a key
// lookup tells them apart, and the rule is asked only when there is one (NAV-005, spec 080).
const crumbRows = `SELECT t.descendant_id, p.id, p.title, EXISTS (SELECT 1 FROM page_control pc
		WHERE pc.page_id = p.id AND (pc.approved_version IS NULL OR pc.state_kind = 'obsolete'))
	FROM page_tree t JOIN pages p ON p.id = t.ancestor_id
	WHERE t.descendant_id = ANY($1) AND t.depth > 0 ORDER BY t.descendant_id, t.depth DESC`

// hiddenCrumbs are the marked ancestors the person may not see.
const hiddenCrumbs = `SELECT c.page_id FROM perm_control_hidden_pages($1) c WHERE c.page_id = ANY($2)`

// crumbRow is one ancestor of a result, before the rule has looked at it.
type crumbRow struct {
	page   uuid.UUID
	crumb  Crumb
	marked bool
}

// addBreadcrumbs reads the way back to each result through q, which is the transaction of the
// search where the search holds one, so the way back needs no connection of its own.
func addBreadcrumbs(ctx context.Context, q db.Querier, userID uuid.UUID, list []Result) error {
	if len(list) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, len(list))
	for i, r := range list {
		ids[i] = r.PageID
	}
	rows, err := q.Query(ctx, crumbRows, ids)
	if err != nil {
		return err
	}
	found, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (crumbRow, error) {
		var c crumbRow
		err := r.Scan(&c.page, &c.crumb.ID, &c.crumb.Title, &c.marked)
		return c, err
	})
	if err != nil {
		return err
	}
	hidden, err := hiddenAncestors(ctx, q, userID, found)
	if err != nil {
		return err
	}
	crumbs := map[uuid.UUID][]Crumb{}
	for _, c := range found {
		if !hidden[c.crumb.ID] {
			crumbs[c.page] = append(crumbs[c.page], c.crumb)
		}
	}
	for i := range list {
		list[i].Breadcrumbs = crumbs[list[i].PageID]
		if list[i].Breadcrumbs == nil {
			list[i].Breadcrumbs = []Crumb{}
		}
	}
	return nil
}

// hiddenAncestors asks the rule about the marked ancestors, and about nothing when none is
// marked, which is nearly always.
func hiddenAncestors(ctx context.Context, q db.Querier, userID uuid.UUID, found []crumbRow) (map[uuid.UUID]bool, error) {
	var marked []uuid.UUID
	for _, c := range found {
		if c.marked {
			marked = append(marked, c.crumb.ID)
		}
	}
	hidden := map[uuid.UUID]bool{}
	if len(marked) == 0 {
		return hidden, nil
	}
	rows, err := q.Query(ctx, hiddenCrumbs, userID, marked)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	for _, id := range ids {
		hidden[id] = true
	}
	return hidden, err
}

// Search returns the pages the user may view that match the query.
func (s *Service) Search(ctx context.Context, userID uuid.UUID, q Query) (Results, error) {
	leave, err := s.enter(ctx)
	if err != nil {
		return Results{Results: []Result{}}, err
	}
	defer leave()
	q.Text = read(q.Text)
	parsed := parse(q.Text, q.TitlesOnly, q.FromTemplates)
	if q.Limit <= 0 || q.Limit > maxLimit {
		q.Limit = defaultLimit
	}
	if findsNothing(q, parsed) {
		return Results{Results: []Result{}}, nil
	}
	if slices.Contains(q.Kinds, KindComment) {
		return s.searchComments(ctx, userID, q, parsed)
	}
	if slices.Contains(q.Kinds, KindTask) {
		return s.searchTasks(ctx, userID, q)
	}
	if hidden, err := s.belowHidden(ctx, userID, q.Below); err != nil || hidden {
		return Results{Results: []Result{}}, err
	}
	if parsed.TSQuery == "" {
		return searchWithoutWords(ctx, s.pool, userID, q, parsed)
	}
	out, err := s.searchWords(ctx, userID, q, parsed)
	if err != nil {
		return out, err
	}
	if out.Total == 0 && !out.TimedOut && !q.Quick {
		out.Suggestion, err = s.spelling(ctx, userID, wordsToSpell(q.Text))
	}
	return out, err
}

// searchWithoutWords lists what filters alone find, with the way back to each.
func searchWithoutWords(ctx context.Context, from beginner, userID uuid.UUID, q Query, parsed Parsed) (Results, error) {
	if !hasFilters(q, parsed) {
		return Results{Results: []Result{}}, nil
	}
	out, err := run(ctx, from, filtersSQL, filtersCount, filterArgs(ctx, userID, q, parsed), []any{q.ByDate, q.Limit, max(q.Offset, 0)}, scanResults)
	if err != nil {
		return out, err
	}
	return out, addBreadcrumbs(ctx, from, userID, out.Results)
}

// Within runs fn in a read transaction that holds a place in the share of search, for a screen
// that asks other things beside a search: all of it takes one connection, and the transaction ends
// with a rollback, because it writes nothing and a search that ran out of time leaves it unusable
// (spec 122, PF2f). Search is asked through Quick, with the transaction.
func (s *Service) Within(ctx context.Context, fn func(tx pgx.Tx) error) error {
	leave, err := s.enter(ctx)
	if err != nil {
		return err
	}
	defer leave()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	fnErr := fn(tx)
	if err := tx.Rollback(ctx); err != nil && fnErr == nil && !errors.Is(err, pgx.ErrTxClosed) {
		return err
	}
	return fnErr
}

// Quick is the search of the box while typing, in the transaction of Within: the pages whose titles
// match, and no snippets, count or spelling. It finds what Search finds for the same query. Run it
// last in the transaction: a search that ran out of time leaves the transaction unusable.
func (s *Service) Quick(ctx context.Context, tx pgx.Tx, userID uuid.UUID, q Query) (Results, error) {
	q.Quick, q.Text = true, read(q.Text)
	if q.Limit <= 0 || q.Limit > maxLimit {
		q.Limit = defaultLimit
	}
	parsed := parse(q.Text, q.TitlesOnly, false)
	if parsed.TSQuery == "" {
		return searchWithoutWords(ctx, tx, userID, q, parsed)
	}
	return s.searchWordsIn(ctx, tx, userID, q, parsed)
}

func scanComments(rows pgx.Rows) ([]Result, error) {
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Result, error) {
		var v Result
		var id uuid.UUID
		err := r.Scan(&id, &v.PageID, &v.SpaceID, &v.SpaceKey, &v.SpaceName, &v.Title, &v.Emoji, &v.Kind, &v.StageText, &v.StageColor,
			&v.Archived, &v.Draft, &v.Home, &v.Snippet, &v.UpdatedAt, &v.UpdatedBy)
		v.CommentID = &id
		return v, err
	})
}

// searchComments needs words: a comment has no filters of its own to list it by.
func (s *Service) searchComments(ctx context.Context, userID uuid.UUID, q Query, parsed Parsed) (Results, error) {
	if parsed.TSQuery == "" {
		return Results{Results: []Result{}}, nil
	}
	args := []any{userID, parsed.Wide, optID(q.SpaceID), optID(q.AuthorID), optTime(q.Since), optTime(q.Until), q.IncludeArchived,
		permissions.CredentialSpaces(ctx)}
	page := []any{q.Limit, max(q.Offset, 0), parsed.TSQuery, parsed.excerptMarks().Finder()}
	out, err := run(ctx, s.pool, commentsSQL, commentsCount, args, page, marking(parsed, scanComments))
	if err != nil {
		return out, err
	}
	return out, addBreadcrumbs(ctx, s.pool, userID, out.Results)
}

func scanTasks(rows pgx.Rows) ([]Result, error) {
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Result, error) {
		var v Result
		var task TaskFacts
		err := r.Scan(&task.ID, &task.Done, &task.Due, &task.AssigneeName,
			&v.PageID, &v.SpaceID, &v.SpaceKey, &v.SpaceName, &v.Title, &v.Emoji, &v.Kind, &v.StageText, &v.StageColor,
			&v.Archived, &v.Draft, &v.Home, &v.Snippet, &v.UpdatedAt, &v.UpdatedBy)
		v.Task = &task
		return v, err
	})
}

// searchTasks needs words, like comments: a task has no filters of its own to list it by. A
// task has no title, so titles only does not narrow it.
func (s *Service) searchTasks(ctx context.Context, userID uuid.UUID, q Query) (Results, error) {
	parsed := parse(q.Text, false, false)
	if parsed.TSQuery == "" {
		return Results{Results: []Result{}}, nil
	}
	args := []any{userID, parsed.Wide, optID(q.SpaceID), q.IncludeArchived, nilIfEmpty(parsed.Spaces),
		permissions.CredentialSpaces(ctx)}
	page := []any{q.Limit, max(q.Offset, 0), parsed.TSQuery, parsed.excerptMarks().Finder()}
	out, err := run(ctx, s.pool, tasksSQL, tasksCount, args, page, marking(parsed, scanTasks))
	if err != nil {
		return out, err
	}
	return out, addBreadcrumbs(ctx, s.pool, userID, out.Results)
}

// belowHidden says that the page a search is narrowed to is one the person may not see. For
// them nothing is below it, as if it did not exist (NAV-005, ORG-015), so its branch never
// shows what lies under a hidden page.
func (s *Service) belowHidden(ctx context.Context, userID, below uuid.UUID) (bool, error) {
	if below == uuid.Nil {
		return false, nil
	}
	var visible bool
	err := s.pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM perm_visible_pages($1, $3) v WHERE v.page_id = $2)", userID, below, permissions.CredentialSpaces(ctx)).Scan(&visible)
	return !visible, err
}

// spelling looks for a similar word in titles the person may see, and nowhere else:
// a word from all text would reveal what is on hidden pages (spec 011, D20).
func (s *Service) spelling(ctx context.Context, userID uuid.UUID, text string) (string, error) {
	rows, err := s.pool.Query(ctx, `SELECT w.title FROM search_pages w
		WHERE w.published AND NOT w.archived AND w.kind <> 'template'
		  AND w.space_id IN (SELECT g.space_id FROM perm_spaces($1, 'space.view', $3) g)
		  AND w.page_id NOT IN (SELECT h.page_id FROM perm_hidden_pages($1) h)
		  AND w.page_id NOT IN (SELECT c.page_id FROM perm_control_hidden_pages($1) c)
		ORDER BY w.updated_at DESC, w.page_id DESC LIMIT $2`, userID, maxSpellingTitles, permissions.CredentialSpaces(ctx))
	if err != nil {
		return "", err
	}
	titles, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return "", err
	}
	return suggest(text, titles), nil
}

// wordsToSpell is the typed text without the filters of the syntax (label:, space:, author:),
// which name what to narrow by, not words to spell; the value of title: is a word to find and
// stays (spec 080).
func wordsToSpell(text string) string {
	kept := []string{}
	for _, token := range strings.Fields(text) {
		m := fieldPattern.FindStringSubmatch(token)
		switch {
		case m == nil:
			kept = append(kept, token)
		case m[1] == "title":
			kept = append(kept, m[2])
		}
	}
	return strings.Join(kept, " ")
}

// suggest replaces words that are close to a word in a title. It answers with
// nothing when no word changed.
func suggest(text string, titles []string) string {
	known := map[string]bool{}
	for _, title := range titles {
		for _, word := range words(title) {
			known[strings.ToLower(word)] = true
		}
	}
	changed := false
	typed := words(text)
	out := make([]string, len(typed))
	for i, word := range typed {
		lower := strings.ToLower(word)
		out[i] = lower
		if known[lower] {
			continue
		}
		if close := closestWord(lower, known); close != "" {
			out[i] = close
			changed = true
		}
	}
	if !changed {
		return ""
	}
	return strings.Join(out, " ")
}

func closestWord(word string, known map[string]bool) string {
	best, bestEdits := "", maxSpellingEdits+1
	for candidate := range known {
		edits := editDistance(word, candidate)
		if edits < bestEdits || (edits == bestEdits && candidate < best) {
			best, bestEdits = candidate, edits
		}
	}
	return best
}

// editDistance counts the changes between two words.
func editDistance(a, b string) int {
	x, y := []rune(a), []rune(b)
	previous := make([]int, len(y)+1)
	for j := range previous {
		previous[j] = j
	}
	for i := 1; i <= len(x); i++ {
		current := make([]int, len(y)+1)
		current[0] = i
		for j := 1; j <= len(y); j++ {
			cost := 1
			if x[i-1] == y[j-1] {
				cost = 0
			}
			current[j] = min(previous[j]+1, current[j-1]+1, previous[j-1]+cost)
		}
		previous = current
	}
	return previous[len(y)]
}
