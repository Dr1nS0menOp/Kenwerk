// SPDX-License-Identifier: Apache-2.0

// Package sample is a small HTTP API with every form that a handler of the real one has.
package sample

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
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
