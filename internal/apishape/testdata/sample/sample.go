// SPDX-License-Identifier: Apache-2.0

// Package sample is a small HTTP API with the forms of handlers that the generator is tested on.
package sample

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

const base = "/api/things"

type router struct{}

func (router) HandleFunc(string, string, http.HandlerFunc) {}

type server struct{ router router }

type base1 struct {
	ID   uuid.UUID `json:"id"`
	Kind string    `json:"kind"`
}

// Thing and Part are exported, as a named type must be.
type Thing = thing

// Part is one part of a thing.
type Part = part

type thing struct {
	base1
	Kind    int             `json:"kind"`
	Made    *time.Time      `json:"made"`
	Parts   []part          `json:"parts"`
	Raw     json.RawMessage `json:"raw"`
	Skipped string          `json:"-"`
	hidden  string
}

type part struct {
	Of *thing `json:"of,omitempty"`
}

func (s *server) routes(on func(http.HandlerFunc) http.HandlerFunc) {
	r := s.router
	r.HandleFunc("GET "+base, "any", s.list)
	r.HandleFunc("POST "+base, "any", on(s.make))
	r.HandleFunc("GET "+base+"/{id}", "any", s.one)
	r.HandleFunc("DELETE "+base+"/{id}", "any", s.remove(true))
	r.HandleFunc("GET "+base+"/{id}/file", "any", s.file)
	r.HandleFunc("GET "+base+"/{id}/count", "any", s.count)
	r.HandleFunc("GET "+base+"/{id}/run", "any", s.running)
	r.HandleFunc("GET "+base+"/{id}/wired", "any", s.wired(s.load))
	r.HandleFunc("GET "+base+"/{id}/period", "any", s.period)
	r.HandleFunc("GET "+base+"/{id}/unread", "any", s.unread)
	r.HandleFunc("GET "+base+"/{id}/ranged", "any", s.ranged)
	r.HandleFunc("GET "+base+"/{id}/passed", "any", s.passed)
	r.HandleFunc("GET "+base+"/{id}/raw", "any", s.raw)
	r.HandleFunc("POST "+base+"/{id}/form", "any", s.posted)
	r.HandleFunc("PUT "+base+"/{id}/inner", "any", s.inner)
	r.HandleFunc("GET "+base+"/{id}/export", "any", s.export)
	r.HandleFunc("GET "+base+"/{id}/computed", "any", s.computed)
	r.HandleFunc("GET "+base+"/{id}/either", "any", s.either)
	r.HandleFunc("GET "+base+"/{id}/content", "any", s.content)
	r.HandleFunc("GET "+base+"/{id}/status", "any", s.status)
	r.HandleFunc("GET "+base+"/{id}/deep", "any", s.deep)
	r.HandleFunc("POST "+base+"/{id}/kept", "any", s.kept)
	r.HandleFunc("POST "+base+"/{id}/upload", "any", s.upload)
	r.HandleFunc("GET "+base+"/{id}/look", "any", s.look)
	r.HandleFunc("GET "+base+"/{id}/hidden", "any", s.hiddenMap)
	r.HandleFunc("GET "+base+"/{id}/next", "any", s.next)
	r.HandleFunc("GET "+base+"/{id}/asked", "any", s.asked)
	r.HandleFunc("GET "+base+"/{id}/parsed", "any", s.parsed)
	r.HandleFunc("GET "+base+"/{id}/keys", "any", s.keys)
	r.HandleFunc("GET "+base+"/{id}/function", "any", s.function)
	r.HandleFunc("GET "+base+"/{id}/headers", "any", s.headers)
	r.HandleFunc("POST "+base+"/{id}/held", "any", s.held)
	r.HandleFunc("GET "+base+"/silent", "any", func(http.ResponseWriter, *http.Request) {})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func decodeJSON(_ http.ResponseWriter, r *http.Request, _ int64, dst any) error {
	return json.NewDecoder(r.Body).Decode(dst)
}

func readJSON(w http.ResponseWriter, r *http.Request, most int64, dst any) bool {
	if decodeJSON(w, r, most, dst) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "bad"})
		return false
	}
	return true
}

func body[T any](w http.ResponseWriter, r *http.Request, v *T) bool { return readJSON(w, r, 1, v) }

func answer[T any](w http.ResponseWriter, _ *http.Request, run func(context.Context) (T, error)) {
	out, err := run(context.Background())
	if err != nil {
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func moment(r *http.Request, key string) time.Time {
	at, _ := time.Parse(time.RFC3339, r.URL.Query().Get(key))
	return at
}

func (s *server) list(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	_, _, _ = limit, moment(r, "since"), r.URL.Query()["label"]
	out := []thing{}
	writeJSON(w, http.StatusOK, map[string]any{"things": out, "total": len(out)})
}

func (s *server) make(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if !body(w, r, &in) {
		return
	}
	found := map[string]any{"name": in.Name}
	found["ready"] = true
	writeJSON(w, http.StatusCreated, found)
}

func (s *server) one(w http.ResponseWriter, r *http.Request) {
	answer(w, r, func(context.Context) (thing, error) { return thing{hidden: "x"}, nil })
}

func (s *server) remove(bool) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }
}

func (s *server) file(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	_, _ = w.Write([]byte("a,b"))
}

func counted() map[string]any { return map[string]any{"count": 1} }

func (s *server) count(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, counted())
}

func ran(w http.ResponseWriter, status int, run func() (map[string]any, error)) {
	out, err := run()
	if err != nil {
		return
	}
	writeJSON(w, status, out)
}

func (s *server) running(w http.ResponseWriter, _ *http.Request) {
	ran(w, http.StatusAccepted, func() (map[string]any, error) {
		things := []thing{}
		return map[string]any{"things": things}, nil
	})
}

func (s *server) wired(read func() (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		v, err := read()
		if err != nil {
			return
		}
		writeJSON(w, http.StatusOK, v)
	}
}

func (s *server) load() (any, error) { return s, nil }

func parseCount(raw string) int {
	n, _ := strconv.Atoi(raw)
	return n
}

// period reads parameters whose names come from a local function and from a loop.
func (s *server) period(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	parse := func(key string) time.Time {
		at, _ := time.Parse(time.RFC3339, q.Get(key))
		return at
	}
	_, _ = parse("since"), parse("until")
	for name, into := range map[string]*time.Time{"from": nil, "to": nil} {
		at, _ := time.Parse(time.DateOnly, r.URL.Query().Get(name))
		_, _ = at, into
	}
	_ = parseCount(q.Get("min"))
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) unread(w http.ResponseWriter, r *http.Request) {
	_ = r.URL.Query().Get(r.PathValue("which"))
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) ranged(w http.ResponseWriter, r *http.Request) {
	for name := range r.URL.Query() {
		_ = name
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) passed(w http.ResponseWriter, r *http.Request) {
	_ = fmt.Sprint(r.URL.Query())
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) raw(w http.ResponseWriter, r *http.Request) {
	_ = strings.TrimSpace(r.URL.RawQuery)
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) posted(w http.ResponseWriter, r *http.Request) {
	_ = r.PostForm.Get("token")
	w.WriteHeader(http.StatusNoContent)
}

// inner sets a header of a request it makes, which says nothing of the answer.
func (s *server) inner(w http.ResponseWriter, r *http.Request) {
	again := r.Clone(r.Context())
	again.Header.Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) export(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("format") != "csv" {
		writeJSON(w, http.StatusOK, thing{})
		return
	}
	w.Header().Set("Content-Type", "text/csv")
}

func (s *server) computed(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", r.PathValue("kind"))
}

func (s *server) either(w http.ResponseWriter, r *http.Request) {
	kind := "text/csv"
	if r.PathValue("kind") != "" {
		kind = "application/jsonl"
	}
	w.Header().Set("Content-Type", kind)
}

func (s *server) content(w http.ResponseWriter, r *http.Request) {
	http.ServeContent(w, r, "", time.Time{}, strings.NewReader(""))
}

func (s *server) status(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, parseCount(r.PathValue("status")), thing{})
}

func (s *server) deep(w http.ResponseWriter, r *http.Request) { s.deep(w, r) }

func keep(io.Reader) {}

func (s *server) kept(w http.ResponseWriter, r *http.Request) {
	keep(r.Body)
	w.WriteHeader(http.StatusNoContent)
}

// Upload is a name the generator knows as a reader of a file.
func Upload(io.Reader) {}

func (s *server) upload(w http.ResponseWriter, r *http.Request) {
	Upload(http.MaxBytesReader(w, r.Body, 1))
	w.WriteHeader(http.StatusNoContent)
}

func looks() (map[string]any, string) {
	out := map[string]any{"font": nil, "name": "x"}
	out["font"] = part{}
	return out, ""
}

func (s *server) look(w http.ResponseWriter, _ *http.Request) {
	out, revision := looks()
	out["revision"] = revision
	writeJSON(w, http.StatusOK, out)
}

var elsewhere = func() (map[string]any, string) { return nil, "" }

func (s *server) hiddenMap(w http.ResponseWriter, _ *http.Request) {
	out, revision := elsewhere()
	out["revision"] = revision
	writeJSON(w, http.StatusOK, out)
}

func (s *server) next(w http.ResponseWriter, _ *http.Request) {
	var next any
	if parseCount("") > 0 {
		next = 1
	}
	writeJSON(w, http.StatusOK, map[string]any{"next": next})
}

func (s *server) asked(w http.ResponseWriter, r *http.Request) {
	_ = r.FormValue("a")
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) parsed(w http.ResponseWriter, _ *http.Request) {
	q, _ := url.ParseQuery("")
	_ = q.Get("x")
	w.WriteHeader(http.StatusNoContent)
}

// keys answers a member whose name only the request knows.
func (s *server) keys(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{}
	out[r.PathValue("key")] = 1
	writeJSON(w, http.StatusOK, out)
}

var readElsewhere = func(url.Values) {}

func (s *server) function(w http.ResponseWriter, r *http.Request) {
	readElsewhere(r.URL.Query())
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) headers(w http.ResponseWriter, _ *http.Request) {
	h := http.Header{}
	h.Set("Content-Type", "text/csv")
	w.WriteHeader(http.StatusNoContent)
}

// held hands on the body by way of a local variable.
func (s *server) held(w http.ResponseWriter, r *http.Request) {
	limited := http.MaxBytesReader(w, r.Body, 1)
	keep(limited)
	w.WriteHeader(http.StatusNoContent)
}
