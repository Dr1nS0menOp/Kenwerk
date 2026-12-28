// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/identity"
)

// limitsScale is by how much the tests below shorten the time limits of the server: reading ends after
// 2 seconds in place of 60, and writing after 4 in place of 120.
const limitsScale = 30

// behindRealLimits puts the instance behind the server people reach, with its own limits scaled down,
// so a limit that is changed or added there is met here as well.
func (w *aiWorld) behindRealLimits() {
	w.t.Helper()
	limited := w.e.app.HTTPServerForTest()
	if limited.ReadTimeout < time.Minute || limited.WriteTimeout < time.Minute {
		w.t.Fatalf("the server reads for %s and writes for %s: scale these tests again", limited.ReadTimeout, limited.WriteTimeout)
	}
	limited.ReadTimeout /= limitsScale
	limited.WriteTimeout /= limitsScale
	srv := httptest.NewUnstartedServer(nil)
	srv.Config = limited
	srv.Start()
	w.t.Cleanup(srv.Close)
	w.e.srv = srv
}

// answersAfter lets the AI be silent after its first piece for longer than both limits.
func (w *aiWorld) answersAfter(d time.Duration) {
	hold := w.stub.holds()
	time.AfterFunc(d, func() { close(hold) })
}

func TestPeopleSaveWhileTheAIWritesForAsManyAsTheNodeHasPlaces(t *testing.T) {
	const pool = 4 // as many places for saving as there are people writing with the AI
	w := newAIWorldWith(t, smallPool(pool))
	saver := w.e.user("saver@example.com", identity.PermUseProduct, identity.PermCreateSpace)
	space, _ := saver.space("SAV")
	hold := w.stub.holds()
	var writing sync.WaitGroup
	for n := range pool {
		u := w.e.user(fmt.Sprintf("writer%d@example.com", n), identity.PermUseProduct, identity.PermCreateSpace)
		request := w.request()
		request["space_id"], _ = u.space(fmt.Sprintf("W%d", n))
		w.accept(u)
		writing.Go(func() { u.do("POST", aiWriteRoute, request) })
	}
	defer writing.Wait()
	defer close(hold)
	w.eventually("a call for each person", func() bool { return len(w.stub.requests()) == pool })
	if status, out := saver.do("POST", "/api/v1/pages", map[string]any{"space_id": space, "title": "Mine"}); status != http.StatusCreated {
		t.Fatalf("nobody could make a page while the AI wrote: %d %s", status, out)
	}
}

func TestTheAIAndPastesShareThePlacesForMarkdown(t *testing.T) {
	w := newAIWorld(t)
	places := w.e.app.MarkdownPlacesForTest()
	for range cap(places) {
		places <- struct{}{}
	}
	w.ann.want(http.StatusTooManyRequests, "POST", "/api/v1/markdown/document", map[string]any{"markdown": "# Hi"})
	answered := make(chan string, 1)
	go func() {
		_, out := w.ann.do("POST", aiWriteRoute, w.request())
		answered <- out
	}()
	select {
	case out := <-answered:
		t.Fatalf("an answer was converted while every place was taken: %s", out)
	case <-time.After(2 * time.Second):
	}
	<-places
	if out := <-answered; !strings.Contains(out, "event: done") {
		t.Fatalf("no page once a place was free: %s", out)
	}
}

// breaking is a response whose handler panics once it holds text.
type breaking struct {
	*httptest.ResponseRecorder
	text string
}

func (b breaking) Write(p []byte) (int, error) {
	if strings.Contains(string(p), b.text) {
		panic("a fault while the AI writes")
	}
	return b.ResponseRecorder.Write(p)
}

func TestAFaultWhileTheAIWritesLeavesNothingThatWritesOn(t *testing.T) {
	w := newAIWorld(t)
	raw, _ := json.Marshal(w.request())
	req := httptest.NewRequest(http.MethodPost, aiWriteRoute, strings.NewReader(string(raw)))
	req.Header.Set("Content-Type", "application/json")
	address, _ := url.Parse(w.e.srv.URL)
	for _, cookie := range w.ann.c.Jar.Cookies(address) {
		req.AddCookie(cookie)
	}
	out := breaking{ResponseRecorder: httptest.NewRecorder(), text: "First step"}
	w.e.app.Handler().ServeHTTP(out, req)
	if !strings.Contains(out.Body.String(), "Release plan") {
		t.Fatalf("the stream did not start: %d %s", out.Code, out.Body)
	}
	w.eventually("the end of the comments", func() bool {
		stacks := make([]byte, 4<<20)
		return !strings.Contains(string(stacks[:runtime.Stack(stacks, true)]), "aiStream).keepAlive")
	})
	if n := w.e.count("SELECT count(*) FROM ai_requests WHERE running_until > clock_timestamp()"); n != 0 {
		t.Errorf("%d place(s) are still held", n)
	}
}

func TestAnAnswerThatTakesLongerThanEveryOtherRequestMayArrives(t *testing.T) {
	w := newAIWorld(t)
	w.behindRealLimits()
	past := w.e.srv.Config.WriteTimeout + time.Second

	w.answersAfter(past)
	events := aiEvents(t, w.ann.want(http.StatusOK, "POST", aiWriteRoute, w.request()))
	if last := events[len(events)-1]; last.name != "done" {
		t.Fatalf("the answer was cut off: %v", events)
	}

	// Through /mcp the request has no connection of its own: the one of its message must last.
	token := assistantToken(w.ann, []string{"content:read", "content:write"}, "")
	w.answersAfter(past)
	_, out := w.e.mcpMessage(token, "tools/call", "call_api", map[string]any{"name": "call_api",
		"arguments": map[string]any{"method": "POST", "path": aiWriteRoute, "body": w.request()}})
	if !strings.Contains(out, "event: done") {
		t.Fatalf("the answer for an assistant was cut off: %s", out)
	}
}
