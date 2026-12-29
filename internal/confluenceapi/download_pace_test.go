// SPDX-License-Identifier: Apache-2.0

package confluenceapi

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/outward"
)

// How a file that comes from a site may fail: too slowly, cut off, or not at all for a while.

// trickle is a body that takes every while to give each piece of size bytes, on the clock of a test.
type trickle struct {
	clock *fakeClock
	every time.Duration
	size  int
	left  int
	// ends is what the body ends with, io.EOF when it is nil.
	ends error
}

func (s *trickle) Read(p []byte) (int, error) {
	if s.left == 0 {
		if s.ends != nil {
			return 0, s.ends
		}
		return 0, io.EOF
	}
	s.left--
	_ = s.clock.Sleep(context.Background(), s.every)
	return copy(p, strings.Repeat("x", s.size)), nil
}

func (s *trickle) Close() error { return nil }

func (h *harness) readDownload(t *testing.T, body *trickle) error {
	t.Helper()
	body.clock = h.clock
	h.site.replies = append(h.site.replies, reply{status: 200, redirected: true, stream: body})
	got, err := h.download(context.Background())
	if err != nil {
		return err
	}
	defer func() { _ = got.Close() }()
	// io.Discard alone reads in pieces of 8 KiB, fewer than the test gives.
	_, err = io.Copy(struct{ io.Writer }{io.Discard}, got)
	return err
}

func TestAFileThatComesTooSlowlyIsGivenUp(t *testing.T) {
	h := newHarness(t)
	err := h.readDownload(t, &trickle{every: 20 * time.Second, size: 1, left: 1000})
	if !errors.Is(err, outward.ErrBodyStalled) {
		t.Fatalf("a byte every 20 seconds went on: %v", err)
	}
}

func TestAFileThatComesAtTheLeastSpeedGoesOn(t *testing.T) {
	h := newHarness(t)
	// 20 KiB every 20 seconds is just the least that a file may come at.
	if err := h.readDownload(t, &trickle{every: 20 * time.Second, size: 20 << 10, left: 30}); err != nil {
		t.Fatal(err)
	}
}

// The time that this side takes between two reads, to store what came, is not the site's.
func TestTheTimeToStoreAFileIsNotHeldAgainstTheSite(t *testing.T) {
	h := newHarness(t)
	body := &trickle{clock: h.clock, every: time.Second, size: 2 << 10, left: 200}
	h.site.replies = append(h.site.replies, reply{status: 200, redirected: true, stream: body})
	got, err := h.download(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = got.Close() }()
	buffer := make([]byte, 4<<10)
	for {
		_, err := got.Read(buffer)
		if errors.Is(err, io.EOF) {
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		_ = h.clock.Sleep(context.Background(), 10*time.Minute)
	}
}

func TestTenFilesThatBreakInARowStopTheRunAlsoWithGoodCallsBetween(t *testing.T) {
	h := newHarness(t)
	cut := errors.New("cut off")
	for i := 1; i < failuresInARow; i++ {
		err := h.readDownload(t, &trickle{size: 1, left: 1, ends: cut})
		if e := wantClass(t, err, ClassTransient); e.Stops() {
			t.Fatalf("stopped at %d", i)
		}
		h.site.replies = append(h.site.replies, ok(`{"id":"1"}`))
		if _, err := h.get(CallPages); err != nil {
			t.Fatal(err)
		}
	}
	wantClass(t, h.readDownload(t, &trickle{size: 1, left: 1, ends: cut}), ClassTooManyFailures)
}

func TestAWholeFileStartsTheCountOfBrokenFilesAgain(t *testing.T) {
	h := newHarness(t)
	cut := errors.New("cut off")
	for range failuresInARow - 1 {
		wantClass(t, h.readDownload(t, &trickle{size: 1, left: 1, ends: cut}), ClassTransient)
	}
	if err := h.readDownload(t, &trickle{size: 1 << 20, left: 1}); err != nil {
		t.Fatal(err)
	}
	wantClass(t, h.readDownload(t, &trickle{size: 1, left: 1, ends: cut}), ClassTransient)
}

func TestAFileThatGrowsPastTheLimitIsNoFailureOfTheSite(t *testing.T) {
	h := newHarness(t)
	for range failuresInARow + 1 {
		if err := h.readDownload(t, &trickle{size: 1, left: 1, ends: outward.ErrBodyTooLarge}); !errors.Is(err, outward.ErrBodyTooLarge) {
			t.Fatal(err)
		}
	}
}

func TestTenFilesThatDoNotStartInARowStopTheRun(t *testing.T) {
	h := newHarness(t)
	for i := 1; i <= failuresInARow; i++ {
		h.site.replies = append(h.site.replies, fromDownloadHost(500), fromDownloadHost(500), fromDownloadHost(500), fromDownloadHost(500),
			ok(`{"id":"1"}`))
		_, err := h.download(context.Background())
		if i < failuresInARow {
			wantClass(t, err, ClassTransient)
		} else {
			wantClass(t, err, ClassTooManyFailures)
			return
		}
		if _, err := h.get(CallPages); err != nil {
			t.Fatal(err)
		}
	}
}

// The token goes to the site again with each try, so the caller is asked before each.
func TestADownloadAsksItsCallerBeforeATryAgain(t *testing.T) {
	h := newHarness(t, withHeader(fromDownloadHost(429), "Retry-After", "7"), fileReply("content"))
	h.c.BeforeRetry(func(context.Context) error { return errNoLongerWanted })
	if _, err := h.download(context.Background()); !errors.Is(err, errNoLongerWanted) {
		t.Fatal(err)
	}
	if h.site.asked() != 1 {
		t.Fatalf("%d calls were made with the credential, want 1", h.site.asked())
	}
}

func TestAPauseTheHostOfDownloadsAsksForIsObeyed(t *testing.T) {
	for _, code := range []int{429, 503} {
		h := newHarness(t, withHeader(fromDownloadHost(code), "Retry-After", "7"), fileReply("content"))
		body, err := h.download(context.Background())
		if err != nil {
			t.Fatal(code, err)
		}
		_ = body.Close()
		if h.site.asked() != 2 || !slices.Contains(h.clock.sleeps, 7*time.Second) {
			t.Fatalf("%d: asked %d times, waited %v", code, h.site.asked(), h.clock.sleeps)
		}
		if got := h.c.Stats(); got.Throttled != 1 || got.Retried != 0 {
			t.Fatalf("%d: %+v", code, got)
		}
	}
}
