// SPDX-License-Identifier: Apache-2.0

package testutil

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// OfficeEngine stands in for an office engine that speaks WOPI (spec 126): it lists its pages and
// keys, and signs calls as an engine does. It was written from the protocol, not from the code that
// checks it.
type OfficeEngine struct {
	t      *testing.T
	server *httptest.Server

	mu       sync.Mutex
	current  *rsa.PrivateKey
	previous *rsa.PrivateKey
	asked    int
	answer   http.HandlerFunc
	// listener is where the engine really reaches Kenwerk, or empty for an engine that cannot. The
	// address it is told and signs is another one.
	listener string
	// forges makes the engine sign its calls with a key that it does not list.
	forges bool
}

// officeKeys are made once for all tests, because making one takes long.
var officeKeys = [3]func() *rsa.PrivateKey{sync.OnceValue(newOfficeKey), sync.OnceValue(newOfficeKey), sync.OnceValue(newOfficeKey)}

func newOfficeKey() *rsa.PrivateKey {
	key, err := rsa.GenerateKey(rand.Reader, 3072)
	if err != nil {
		panic(err)
	}
	return key
}

// NewOfficeEngine starts an engine with one key.
func NewOfficeEngine(t *testing.T) *OfficeEngine {
	t.Helper()
	e := &OfficeEngine{t: t, current: officeKeys[0]()}
	e.answer = e.listPages
	mux := http.NewServeMux()
	mux.HandleFunc("GET /office-engine/hosting/discovery", func(w http.ResponseWriter, r *http.Request) {
		e.mu.Lock()
		e.asked++
		answer := e.answer
		e.mu.Unlock()
		answer(w, r)
	})
	mux.HandleFunc("POST /office-engine/browser/0123abcd/cool.html", e.openPage)
	mux.HandleFunc("GET /office-engine/cool/{document}/download/{id}", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("a file the engine made"))
	})
	e.server = httptest.NewServer(mux)
	t.Cleanup(e.server.Close)
	return e
}

// URL is where the engine answers.
func (e *OfficeEngine) URL() *url.URL {
	u, err := url.Parse(e.server.URL)
	if err != nil {
		e.t.Fatal(err)
	}
	return u
}

// Asked is how often the engine was asked for its pages and keys.
func (e *OfficeEngine) Asked() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.asked
}

// AnswerWith replaces what the engine answers when it is asked for its pages and keys.
func (e *OfficeEngine) AnswerWith(h http.HandlerFunc) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.answer = h
}

// ReachKenwerkAt makes the engine call Kenwerk at the address of its listener whenever somebody opens
// its page; empty makes it call nobody.
func (e *OfficeEngine) ReachKenwerkAt(listener string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.listener = listener
}

// ForgeCalls makes the engine sign those calls with a key it does not list.
func (e *OfficeEngine) ForgeCalls() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.forges = true
}

// checkedFile is the path of the file Kenwerk names when it checks an engine.
const checkedFile = "/wopi/files/check"

// openPage does what the page of an engine starts: the engine asks Kenwerk about the file with the
// token of the form. It does so only for the file of a check, and calls no address it was sent.
func (e *OfficeEngine) openPage(w http.ResponseWriter, r *http.Request) {
	e.mu.Lock()
	listener, forges := e.listener, e.forges
	e.mu.Unlock()
	source := r.URL.Query().Get("WOPISrc")
	if listener == "" || !strings.HasSuffix(source, checkedFile) {
		return
	}
	token := r.PostFormValue("access_token")
	query := "?access_token=" + url.QueryEscape(token)
	signer := e
	if forges {
		signer = &OfficeEngine{t: e.t, current: officeKeys[2]()}
	}
	call, err := http.NewRequestWithContext(r.Context(), http.MethodGet, listener+checkedFile+query, nil) //nolint:gosec // G704: the listener the test names
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	call.Header = signer.Sign(token, source+query, time.Now())
	resp, err := http.DefaultClient.Do(call) //nolint:gosec // G704: the listener the test names
	if err != nil {
		return
	}
	_ = resp.Body.Close()
}

// RotateKey gives the engine a new key and keeps listing the one before.
func (e *OfficeEngine) RotateKey() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.previous, e.current = e.current, officeKeys[1]()
}

// ReplaceKey gives the engine a new key and forgets the one before.
func (e *OfficeEngine) ReplaceKey() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.previous, e.current = nil, officeKeys[2]()
}

// ListPages writes what the engine lists, for a test that changes a part of it.
func (e *OfficeEngine) ListPages(w http.ResponseWriter) { e.listPages(w, nil) }

func (e *OfficeEngine) listPages(w http.ResponseWriter, _ *http.Request) {
	e.mu.Lock()
	defer e.mu.Unlock()
	w.Header().Set("Content-Type", "text/xml")
	const page = "http://engine.example/office-engine/browser/0123abcd/cool.html?"
	_, _ = fmt.Fprintf(w, `<wopi-discovery><net-zone name="external-http">
		<app name="writer"><action name="edit" ext="docx" urlsrc="%[1]s"/><action name="view" ext="odt" urlsrc="%[1]s"/></app>
		<app name="impress"><action name="edit" ext="pptx" urlsrc="%[1]s"/></app>
		<app name="calc"><action name="edit" ext="xlsx" urlsrc="%[1]s"/></app>
		</net-zone><proof-key %[2]s %[3]s/></wopi-discovery>`, page, keyAttributes("", e.current), keyAttributes("old", e.previous))
}

func keyAttributes(prefix string, key *rsa.PrivateKey) string {
	if key == nil {
		return ""
	}
	return fmt.Sprintf(`%[1]smodulus="%[2]s" %[1]sexponent="%[3]s"`, prefix, base64.StdEncoding.EncodeToString(key.N.Bytes()),
		base64.StdEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()))
}

// Sign makes the headers by which a call to address with token proves that the engine made it at the
// moment at.
func (e *OfficeEngine) Sign(token, address string, at time.Time) http.Header {
	e.mu.Lock()
	defer e.mu.Unlock()
	ticks := (at.Unix()+62_135_596_800)*10_000_000 + int64(at.Nanosecond()/100)
	moment := new(big.Int).SetInt64(ticks).FillBytes(make([]byte, 8))
	var signed []byte
	for _, part := range []string{token, strings.ToUpper(address), string(moment)} {
		length := new(big.Int).SetInt64(int64(len(part))).FillBytes(make([]byte, 4))
		signed = append(append(signed, length...), part...)
	}
	h := http.Header{}
	h.Set("X-WOPI-TimeStamp", strconv.FormatInt(ticks, 10))
	h.Set("X-WOPI-Proof", e.signature(e.current, signed))
	old := e.previous
	if old == nil {
		old = e.current
	}
	h.Set("X-WOPI-ProofOld", e.signature(old, signed))
	return h
}

func (e *OfficeEngine) signature(key *rsa.PrivateKey, signed []byte) string {
	digest := sha256.Sum256(signed)
	out, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		e.t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(out)
}
