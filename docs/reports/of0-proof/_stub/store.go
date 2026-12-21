// SPDX-License-Identifier: Apache-2.0

// Throwaway proof material of wave OF0 (spec 126). It is not part of Kenwerk's build: the folder
// name starts with an underscore, so `go ./...` skips it. It stands in for Kenwerk as a WOPI host
// and as the host of the Document Server API, to watch the real engines on the wire.
package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// document is one stored office file with its version, lock and saved copies.
type document struct {
	mu       sync.Mutex
	id       string
	name     string
	path     string
	version  int
	modified time.Time
	lock     string
	lockEnd  time.Time
	saves    []string
}

// token is what Kenwerk's office_tokens row would be: one person, one file, one mode.
type token struct {
	user    string
	doc     string
	mode    string // edit or view
	flags   map[string]bool
	expires time.Time
}

type store struct {
	mu     sync.Mutex
	docs   map[string]*document
	tokens map[string]*token
	data   string
	out    string
}

func newStore(data, out string) (*store, error) {
	s := &store{docs: map[string]*document{}, tokens: map[string]*token{}, data: data, out: out}
	if err := os.MkdirAll(filepath.Join(out, "saves"), 0o755); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(data)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		id := strings.TrimSuffix(e.Name(), filepath.Ext(e.Name()))
		s.docs[id] = &document{id: id, name: e.Name(), path: filepath.Join(data, e.Name()), version: 1, modified: time.Now().UTC().Truncate(time.Second)}
	}
	return s, nil
}

func (s *store) doc(id string) *document {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.docs[id]
}

func (s *store) clone(from, id string) error {
	src := s.doc(from)
	if src == nil {
		return fmt.Errorf("no document %q", from)
	}
	b, err := os.ReadFile(src.path)
	if err != nil {
		return err
	}
	name := id + filepath.Ext(src.name)
	path := filepath.Join(s.data, name)
	if err := os.WriteFile(path, b, 0o644); err != nil {
		return err
	}
	s.mu.Lock()
	s.docs[id] = &document{id: id, name: name, path: path, version: 1, modified: time.Now().UTC().Truncate(time.Second)}
	s.mu.Unlock()
	return nil
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func (s *store) issue(user, doc, mode string, flags map[string]bool) (string, *token) {
	t := &token{user: user, doc: doc, mode: mode, flags: flags, expires: time.Now().Add(8 * time.Hour)}
	v := randomHex(24)
	s.mu.Lock()
	s.tokens[v] = t
	s.mu.Unlock()
	return v, t
}

func (s *store) lookup(v string) *token {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.tokens[v]
	if t == nil || time.Now().After(t.expires) {
		return nil
	}
	return t
}

// revoke ends every token of a document, as Kenwerk's session end of 9.4 would.
func (s *store) revoke(doc string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for k, t := range s.tokens {
		if t.doc == doc {
			delete(s.tokens, k)
			n++
		}
	}
	return n
}

func (d *document) iso() string { return d.modified.Format("2006-01-02T15:04:05.0000000Z") }

// save stores new bytes as the newest version and keeps a copy of every save for inspection.
func (d *document) save(out string, body []byte, by string) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := os.MkdirAll(filepath.Join(out, "saves"), 0o755); err != nil {
		return 0, err
	}
	d.version++
	d.modified = time.Now().UTC().Truncate(time.Second)
	if err := os.WriteFile(d.path, body, 0o644); err != nil {
		return 0, err
	}
	copyName := filepath.Join(out, "saves", fmt.Sprintf("%s-v%d-%s%s", d.id, d.version, by, filepath.Ext(d.name)))
	if err := os.WriteFile(copyName, body, 0o644); err != nil {
		return 0, err
	}
	d.saves = append(d.saves, copyName)
	return d.version, nil
}

func readLimited(r io.Reader, limit int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("body over %d bytes", limit)
	}
	return b, nil
}

// logger writes one JSON line per event. Access tokens never reach it.
type logger struct {
	mu sync.Mutex
	f  *os.File
}

func newLogger(path string) (*logger, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, err
	}
	return &logger{f: f}, nil
}

func (l *logger) event(kind string, fields map[string]any) {
	fields["t"] = time.Now().UTC().Format("15:04:05.000")
	fields["kind"] = kind
	b, err := json.Marshal(fields)
	if err != nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	_, _ = l.f.Write(append(b, '\n'))
}

// redact removes the access token from a request URI before it is logged.
func redact(uri string) string {
	if i := strings.Index(uri, "access_token="); i >= 0 {
		j := strings.IndexAny(uri[i:], "&")
		if j < 0 {
			return uri[:i] + "access_token=<x>"
		}
		return uri[:i] + "access_token=<x>" + uri[i+j:]
	}
	return uri
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
