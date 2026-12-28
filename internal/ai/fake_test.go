// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// randomKey is a key made while the test runs, so nothing in the source looks like one.
func randomKey() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return "key" + hex.EncodeToString(b)
}

// seen is one call the fake provider got.
type seen struct {
	path, authorization, userAgent, contentType string
	body                                        struct {
		Model    string              `json:"model"`
		Stream   bool                `json:"stream"`
		Messages []map[string]string `json:"messages"`
	}
	raw string
}

// fakeProvider speaks the chat completions protocol as its public documentation describes it
// (spec 127, Provenance). It is on this machine; no test reaches a real provider.
type fakeProvider struct {
	srv *httptest.Server

	mu     sync.Mutex
	calls  []seen
	answer http.HandlerFunc
	// left is closed when a caller went away while the fake was still answering.
	left chan struct{}
}

func newFake(t *testing.T) *fakeProvider {
	t.Helper()
	f := &fakeProvider{left: make(chan struct{})}
	f.answer = streamOf(pieces("# A plan\n\n", "First step.")...)
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeProvider) serve(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	call := seen{path: r.Method + " " + r.URL.Path, authorization: r.Header.Get("Authorization"),
		userAgent: r.Header.Get("User-Agent"), contentType: r.Header.Get("Content-Type"), raw: string(raw)}
	_ = json.Unmarshal(raw, &call.body)
	f.mu.Lock()
	f.calls = append(f.calls, call)
	answer := f.answer
	f.mu.Unlock()
	answer(w, r)
}

func (f *fakeProvider) answers(h http.HandlerFunc) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answer = h
}

func (f *fakeProvider) got() []seen {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]seen(nil), f.calls...)
}

// neverEnding sends one piece and then nothing, until its caller leaves.
func (f *fakeProvider) neverEnding(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	_, _ = io.WriteString(w, piece("Only the start"))
	w.(http.Flusher).Flush()
	select {
	case <-r.Context().Done():
		close(f.left)
	case <-time.After(20 * time.Second):
	}
}

// chunk is one event of the stream with a choice as the protocol writes it.
func chunk(delta map[string]any, finish any) string {
	b, _ := json.Marshal(map[string]any{"id": "c1", "object": "chat.completion.chunk", "created": 1, "model": "fake-model-1",
		"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}}})
	return "data: " + string(b) + "\n\n"
}

func piece(text string) string { return chunk(map[string]any{"content": text}, nil) }

const doneLine = "data: [DONE]\n\n"

// pieces is a whole answer: the role, the texts, the end and the last line.
func pieces(texts ...string) []string {
	out := []string{chunk(map[string]any{"role": "assistant", "content": ""}, nil)}
	for _, text := range texts {
		out = append(out, piece(text))
	}
	return append(out, chunk(map[string]any{}, "stop"), doneLine)
}

func streamOf(events ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		_, _ = io.WriteString(w, strings.Join(events, ""))
	}
}

func statusOf(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}
