// SPDX-License-Identifier: Apache-2.0

package exchange

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/storage"
)

// listOnly is a store that only gives up objects, and remembers which.
type listOnly struct {
	storage.Store
	deleted []string
	fails   error
}

func (l *listOnly) Delete(_ context.Context, key string) error {
	if l.fails != nil {
		return l.fails
	}
	l.deleted = append(l.deleted, key)
	return nil
}

func noPause(context.Context) error { return nil }

// The clean-up takes the kept PDFs of the earlier form and nothing else: no file that someone uploaded,
// no other kind of stored file, no PDF of this release, and no name it does not know.
func TestTheCleanUpOfEarlierPreviewsTakesNothingElse(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	hash, other := strings.Repeat("ab", 32), strings.Repeat("cd", 32)
	earlier := []string{"previews/" + hash + "-pdf", "previews/" + other + "-pdf"}
	listed := []storage.Listed{}
	for _, key := range append([]string{
		"previews/" + hash + "-pdf2", "previews/" + strings.Repeat("ef", 32) + "-pdf2",
		"previews/" + hash, "previews/" + hash + "-png", "previews/" + hash + "-pdf-pdf2", "previews/ab-pdf",
		"previews/" + hash + "00-pdf", "previews/not-a-hash-pdf", "previews/sub/" + hash + "-pdf",
		hash + "-pdf", "019a2f5e-1c1b-7c3a-9d53-0a1b2c3d4e5f", "exports/" + hash + "-pdf", "imports/" + hash + "-pdf",
		"appearance/" + hash + "-pdf", "pictures/" + hash + "-pdf",
	}, earlier...) {
		listed = append(listed, storage.Listed{Key: key, Modified: now.Add(-48 * time.Hour)})
	}
	// One a node of the previous release wrote just now, and one at the border of the age.
	listed = append(listed,
		storage.Listed{Key: "previews/" + strings.Repeat("01", 32) + "-pdf", Modified: now.Add(-time.Hour)},
		storage.Listed{Key: "previews/" + strings.Repeat("02", 32) + "-pdf", Modified: now.Add(-24 * time.Hour)})
	store := &listOnly{}
	if err := (earlierPreviews{store, now.Add(-24 * time.Hour), noPause}).purge(context.Background(), listed); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(store.deleted, earlier) {
		t.Errorf("removed %v, want only %v", store.deleted, earlier)
	}
}

func manyEarlierPreviews(n int) []storage.Listed {
	listed := make([]storage.Listed, 0, n)
	for i := range n {
		listed = append(listed, storage.Listed{Key: fmt.Sprintf("previews/%064x-pdf", i)})
	}
	return listed
}

// The disk gets a rest after every batch, and an end of the context in that rest ends the run.
func TestEarlierPreviewsGoABatchAtATime(t *testing.T) {
	store := &listOnly{}
	after := []int{}
	rest := func(context.Context) error {
		after = append(after, len(store.deleted))
		return nil
	}
	if err := (earlierPreviews{store, time.Now(), rest}).purge(context.Background(), manyEarlierPreviews(250)); err != nil {
		t.Fatal(err)
	}
	if len(store.deleted) != 250 || !slices.Equal(after, []int{100, 200}) {
		t.Errorf("%d removed, with a rest after %v", len(store.deleted), after)
	}

	ended, cancel := context.WithCancel(context.Background())
	cancel()
	store = &listOnly{}
	err := earlierPreviews{store, time.Now(), pauseBetweenBatches}.purge(ended, manyEarlierPreviews(250))
	if !errors.Is(err, context.Canceled) || len(store.deleted) != 100 {
		t.Errorf("a run that was ended removed %d and gave %v", len(store.deleted), err)
	}
}

func TestACleanUpOfEarlierPreviewsThatFailsSaysSo(t *testing.T) {
	broken := errors.New("disk is away")
	err := earlierPreviews{&listOnly{fails: broken}, time.Now(), noPause}.purge(context.Background(), manyEarlierPreviews(1))
	if !errors.Is(err, broken) {
		t.Errorf("got %v, want the error of the store", err)
	}
}
