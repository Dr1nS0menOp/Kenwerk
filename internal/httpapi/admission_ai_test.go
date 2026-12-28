// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kenwerk/kenwerk/internal/ai"
	"github.com/kenwerk/kenwerk/internal/mcp"
)

// A request that has the AI write stays open for as long as the AI writes. It has places of its own,
// so it never takes the room of people who save (spec 127, D98).

// everySaveGetsIn fails unless as many saves as the class allows run beside what is held already.
func everySaveGetsIn(t *testing.T, a *admission, handler http.Handler) {
	t.Helper()
	for n := range a.gates[classSave].size() {
		if refusedWithin(handler, http.MethodPost, "/api/v1/pages", 20*time.Millisecond+a.gates[classSave].patience) {
			t.Fatalf("save %d was turned away because the AI is writing", n+1)
		}
	}
}

// saysAIBusy fails unless the next request at path is refused at once in the words of the AI. One that
// gets in waits on the held handler, so the test reports it instead of hanging.
func saysAIBusy(t *testing.T, handler http.Handler, path string) {
	t.Helper()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- answer(handler, http.MethodPost, path) }()
	select {
	case rec := <-done:
		if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" || !strings.Contains(rec.Body.String(), "ai_all_busy") {
			t.Fatalf("a request past the places of the AI got %d %s", rec.Code, rec.Body)
		}
	case <-time.After(time.Second):
		t.Fatal("a request past the places of the AI got in")
	}
}

func TestNoLimitAroundARequestToTheAICutsItOff(t *testing.T) {
	for name, limit := range map[string]time.Duration{"the stream": aiStreamTime, "the call of an assistant": mcp.CallTimeout} {
		if limit <= ai.MaxDuration {
			t.Errorf("%s ends after %s, and the AI may take %s", name, limit, ai.MaxDuration)
		}
	}
}

func TestSavingStaysPossibleWithEveryPlaceOfTheAITaken(t *testing.T) {
	a := quickAdmission(40)
	h := newHold()
	defer close(h.release)
	handler := a.middleware(h)
	fill(t, handler, http.MethodPost, aiWritePath, a.ai.size(), h.in)

	saysAIBusy(t, handler, aiWritePath)
	everySaveGetsIn(t, a, handler)
}

func TestMessagesOfAssistantsThatHaveTheAIWriteLeaveSavingFree(t *testing.T) {
	a := quickAdmission(40)
	h := newHold()
	defer close(h.release)
	inner := a.innerMiddleware(h)
	outer := a.middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/mcp" {
			h.ServeHTTP(w, r)
			return
		}
		inner.ServeHTTP(w, httptest.NewRequest(http.MethodPost, aiWritePath, nil).WithContext(r.Context()))
	}))
	fill(t, outer, http.MethodPost, "/mcp", a.ai.size(), h.in)

	saysAIBusy(t, outer, "/mcp")
	everySaveGetsIn(t, a, outer)
}

func TestTheAILeavesEveryPlaceOnceWhenItIsDone(t *testing.T) {
	a := quickAdmission(2)
	done := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	inner := a.innerMiddleware(done)
	outer := a.middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Two in one message: the second finds the place of the message given up already.
		for range 2 {
			inner.ServeHTTP(w, httptest.NewRequest(http.MethodPost, aiWritePath, nil).WithContext(r.Context()))
		}
	}))
	for range 2 * a.ai.size() {
		// Giving up a place that is not held waits for ever, so the test ends that wait itself.
		code := make(chan int, 1)
		go func() { code <- answer(outer, http.MethodPost, "/mcp").Code }()
		select {
		case got := <-code:
			if got != http.StatusOK {
				t.Fatalf("a message was refused while none was running: %d", got)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("a message never ended: it gave up a place it no longer held")
		}
	}
	if saving, writing := len(a.gates[classSave].slots), len(a.ai.slots); saving != 0 || writing != 0 {
		t.Fatalf("%d place(s) of saving and %d of the AI are still held", saving, writing)
	}
}
