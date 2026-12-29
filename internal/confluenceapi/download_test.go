// SPDX-License-Identifier: Apache-2.0

package confluenceapi

import (
	"context"
	"errors"
	"io"
	"net/url"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/outward"
)

const downloadPath = "/wiki/rest/api/content/1/child/attachment/att2/download"

func fileReply(body string) reply { return reply{status: 200, body: body, redirected: true} }

func fromDownloadHost(code int) reply { return reply{status: code, redirected: true} }

func (h *harness) download(ctx context.Context) (io.ReadCloser, error) {
	return h.c.Download(ctx, CallDownload, downloadPath, url.Values{"version": {"3"}}, 100)
}

func TestAFileIsStreamedFromTheHostOfDownloadsWithTheLimitAskedFor(t *testing.T) {
	h := newHarness(t, fileReply("content"))
	body, err := h.download(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = body.Close() }()
	got, err := io.ReadAll(body)
	if err != nil || string(got) != "content" {
		t.Fatal(string(got), err)
	}
	req := h.site.requests[0]
	if req.Redirect != outward.DownloadHostOnly || req.MaxBytes != 100 || req.Authorization == "" ||
		req.URL != "https://site.example.com"+downloadPath+"?version=3" {
		t.Fatalf("%+v", req)
	}
}

func TestAnAnswerThatWasNotRedirectedIsNoFile(t *testing.T) {
	h := newHarness(t, ok("<html>log in</html>"))
	body, err := h.download(context.Background())
	if body != nil {
		t.Fatal("a body was handed on")
	}
	wantClass(t, err, ClassHostile)
}

// What the host of downloads says is about its signed address, never about the token.
func TestARefusalOfTheHostOfDownloadsIsAskedAgainAndNeverBlamesTheToken(t *testing.T) {
	for _, code := range []int{301, 400, 401, 403, 500} {
		h := newHarness(t, fromDownloadHost(code), fromDownloadHost(code), fromDownloadHost(code), fromDownloadHost(code))
		_, err := h.download(context.Background())
		wantClass(t, err, ClassTransient)
		if h.site.asked() != 4 {
			t.Fatalf("%d: asked %d times", code, h.site.asked())
		}
		for _, req := range h.site.requests {
			if req.URL != "https://site.example.com"+downloadPath+"?version=3" {
				t.Fatalf("%d: asked at %s", code, req.URL)
			}
		}
	}
}

func TestAFileTheHostOfDownloadsDoesNotHaveIsOneNotSeen(t *testing.T) {
	h := newHarness(t, fromDownloadHost(404))
	_, err := h.download(context.Background())
	wantClass(t, err, ClassNotVisible)
}

func TestARefusalOfTheSiteItselfIsAboutTheToken(t *testing.T) {
	h := newHarness(t, status(401))
	_, err := h.download(context.Background())
	wantClass(t, err, ClassCredential)

	h = newHarness(t, status(403), status(403), status(403), status(403), status(403))
	for range 4 {
		_, err = h.download(context.Background())
		wantClass(t, err, ClassNotVisible)
	}
	_, err = h.download(context.Background())
	wantClass(t, err, ClassScope)

	h = newHarness(t, status(404))
	_, err = h.download(context.Background())
	wantClass(t, err, ClassNotVisible)
}

func TestAFileLargerThanAllowedIsSaidToBeTooLarge(t *testing.T) {
	h := newHarness(t, reply{err: outward.ErrBodyTooLarge})
	_, err := h.download(context.Background())
	if e := wantClass(t, err, ClassHostile); !e.TooLarge {
		t.Fatal("not told as too large")
	}
}

func TestARefusedRedirectStopsAtOnceAndCanBeToldApart(t *testing.T) {
	h := newHarness(t, reply{err: outward.ErrRedirectRefused})
	_, err := h.download(context.Background())
	wantClass(t, err, ClassRefused)
	if !errors.Is(err, outward.ErrRedirectRefused) || h.site.asked() != 1 {
		t.Fatal(err, h.site.asked())
	}
}

// A file takes one of the two places while it comes, and two turns of the pace: the site's answer
// and the file.
func TestAFileHoldsItsPlaceUntilItIsClosedAndCountsTwoCalls(t *testing.T) {
	h := newHarness(t, fileReply("a"), fileReply("b"), fileReply("c"))
	first, err := h.download(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	second, err := h.download(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	full, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := h.download(full); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("a third file came while two were coming:", err)
	}
	_ = first.Close()
	_ = first.Close()
	third, err := h.download(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	_, _ = second.Close(), third.Close()
	// At 600 calls a minute a turn is 100 ms: each file after the first waited for two.
	if want := []time.Duration{200 * time.Millisecond, 200 * time.Millisecond}; len(h.clock.sleeps) != 2 ||
		h.clock.sleeps[0] != want[0] || h.clock.sleeps[1] != want[1] {
		t.Fatal(h.clock.sleeps)
	}
}
