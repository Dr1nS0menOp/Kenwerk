// SPDX-License-Identifier: Apache-2.0

package analytics

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/settings"
)

// maxPendingTerms bounds what one process keeps between two flushes: a flood of different terms
// cannot grow the memory, and a term past the bound is not counted until the next flush. A term
// that is already counted still counts.
const maxPendingTerms = 5000

type termKey struct {
	day  time.Time
	term string
}

type termCount struct{ searches, empty int }

// pendingTerms holds the search terms counted since the last flush, under the day of the search.
// Counting a search used to be a write per keystroke of every picker (spec 122, PF2f).
type pendingTerms struct {
	mu     sync.Mutex
	counts map[termKey]termCount
}

func (p *pendingTerms) add(key termKey, found int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.counts == nil {
		p.counts = map[termKey]termCount{}
	}
	count, known := p.counts[key]
	if !known && len(p.counts) >= maxPendingTerms {
		return
	}
	count.searches++
	if found == 0 {
		count.empty++
	}
	p.counts[key] = count
}

// take empties the memory and gives what it held.
func (p *pendingTerms) take() map[termKey]termCount {
	p.mu.Lock()
	defer p.mu.Unlock()
	taken := p.counts
	p.counts = nil
	return taken
}

// putBack returns what a flush could not write, next to what was counted since.
func (p *pendingTerms) putBack(back map[termKey]termCount) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.counts == nil {
		p.counts = map[termKey]termCount{}
	}
	for key, count := range back {
		known, isKnown := p.counts[key]
		if !isKnown && len(p.counts) >= maxPendingTerms {
			continue
		}
		known.searches += count.searches
		known.empty += count.empty
		p.counts[key] = known
	}
}

// RecordSearch counts a search term, without any person, in memory: the terms are written once a
// minute by FlushSearchTerms. Whether analytics are on is what this process last saw, so a search
// costs the database nothing for it: a switch made on another node counts from that node's next
// flush, and a term counted just before a switch off is dropped by the flush that sees it.
func (s *Service) RecordSearch(text string, found int) {
	if !s.counting.Load() {
		return
	}
	// The text is checked before it is lowercased: lowercasing turns every invalid byte into a valid
	// replacement character, which would pass.
	if !utf8.ValidString(text) {
		return
	}
	term := strings.ToLower(strings.TrimSpace(text))
	if term == "" || utf8.RuneCountInString(term) > maxTermRunes {
		return
	}
	s.terms.add(termKey{day: s.today(), term: term}, found)
}

// termsLockName names the advisory lock that orders the writers of search terms against the changes
// that must not be overtaken by them: a deletion of all view data and a change of the switch of
// analytics. Each takes it inside its transaction, on any node, so a flush that has read the switch
// and the deletions writes its terms before such a change commits, or after it has seen it.
const termsLockName = "analytics search terms"

// deletionKey is where the id of the last deletion of all view data is kept. A node that counted
// terms before that id changed drops them: they are from before the deletion, which another node
// made and this one could not forget in memory.
const deletionKey = "analytics_data_deleted"

type deletionMark struct {
	ID string `json:"id"`
}

func lockTerms(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext($1))", termsLockName)
	return err
}

// readDeletionMark gives the id of the last deletion of all view data, empty before the first.
func readDeletionMark(ctx context.Context, q db.Querier) (string, error) {
	var mark deletionMark
	err := settings.Load(ctx, q, deletionKey, &mark)
	return mark.ID, err
}

// markDeletion stores a new id, so that every node can tell that a deletion happened.
func markDeletion(ctx context.Context, tx pgx.Tx) (string, error) {
	mark := deletionMark{ID: uuid.NewString()}
	raw, err := json.Marshal(mark)
	if err != nil {
		return "", err
	}
	return mark.ID, settings.Store(ctx, tx, deletionKey, raw)
}

// termsSeen is what a flush found in the database: whether analytics are on, and the last deletion.
type termsSeen struct {
	enabled  bool
	deletion string
}

// FlushSearchTerms reads whether analytics are on, which RecordSearch relies on, and writes the
// terms counted since the last flush, in one statement, with the terms in a fixed order so that two
// processes that flush together never wait on each other in turns. When analytics are off, or the
// view data was deleted since this node last looked, the terms are dropped: nothing counted before
// the switch off or the deletion is kept. A failure puts the terms back for the next flush.
//
// The flush, a deletion and a change of the switch are one at a time on this node (flushMu) and on
// all nodes (the advisory lock), from taking the terms until their outcome is settled; otherwise a
// deletion could pass between taking and writing, and the terms would come back after it.
func (s *Service) FlushSearchTerms(ctx context.Context) error {
	s.flushMu.Lock()
	defer s.flushMu.Unlock()
	taken := s.terms.take()
	var seen termsSeen
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) (err error) {
		seen, err = s.writeTerms(ctx, tx, taken)
		return err
	})
	if err != nil {
		s.terms.putBack(taken)
		return err
	}
	s.followSwitch(seen.enabled, seen.deletion)
	return nil
}

// writeTerms writes the terms in tx, when they may be written, and says what it found.
func (s *Service) writeTerms(ctx context.Context, tx pgx.Tx, taken map[termKey]termCount) (termsSeen, error) {
	if err := lockTerms(ctx, tx); err != nil {
		return termsSeen{}, err
	}
	st, err := readSettings(ctx, tx)
	if err != nil {
		return termsSeen{}, err
	}
	deletion, err := readDeletionMark(ctx, tx)
	if err != nil {
		return termsSeen{}, err
	}
	seen := termsSeen{enabled: st.Enabled, deletion: deletion}
	// A node that was not counting holds nothing from before the deletion; one that was, and has not
	// seen it, does.
	deletedSince := s.counting.Load() && deletion != s.lastDeletion
	if len(taken) == 0 || !st.Enabled || deletedSince {
		return seen, nil
	}
	return seen, insertTerms(ctx, tx, taken)
}

func insertTerms(ctx context.Context, tx pgx.Tx, taken map[termKey]termCount) error {
	keys := make([]termKey, 0, len(taken))
	for key := range taken {
		keys = append(keys, key)
	}
	slices.SortFunc(keys, func(a, b termKey) int {
		if c := a.day.Compare(b.day); c != 0 {
			return c
		}
		return strings.Compare(a.term, b.term)
	})
	days, terms, searches, empty := make([]time.Time, len(keys)), make([]string, len(keys)), make([]int, len(keys)), make([]int, len(keys))
	for i, key := range keys {
		days[i], terms[i] = key.day, key.term
		searches[i], empty[i] = taken[key].searches, taken[key].empty
	}
	_, err := tx.Exec(ctx, `INSERT INTO search_terms (day, term, searches, empty)
		SELECT * FROM unnest($1::date[], $2::text[], $3::int[], $4::int[])
		ON CONFLICT (day, term) DO UPDATE SET searches = search_terms.searches + EXCLUDED.searches,
			empty = search_terms.empty + EXCLUDED.empty`, days, terms, searches, empty)
	return err
}

// forgetPendingTerms drops what is counted in memory, for the deletion of all view data.
func (s *Service) forgetPendingTerms() { s.terms.take() }

// followSwitch is what this process does when it has seen the switch of analytics and the last
// deletion of view data: it counts as the switch says from the next search, and what it counted
// before a switch off is dropped. The caller holds flushMu.
func (s *Service) followSwitch(enabled bool, deletion string) {
	s.counting.Store(enabled)
	s.lastDeletion = deletion
	if !enabled {
		s.forgetPendingTerms()
	}
}
