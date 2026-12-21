// SPDX-License-Identifier: Apache-2.0

package main

import (
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

const maxBody = 100 << 20

// wopiHandler answers the WOPI routes of 5.4 on the listener the engine reaches.
func (a *app) wopiHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /wopi/files/{id}", a.checkFileInfo)
	mux.HandleFunc("GET /wopi/files/{id}/contents", a.getFile)
	mux.HandleFunc("POST /wopi/files/{id}/contents", a.putFile)
	mux.HandleFunc("POST /wopi/files/{id}", a.lockCalls)
	mux.HandleFunc("/eo/download/{id}", a.eoDownload)
	mux.HandleFunc("/eo/callback/{id}", a.eoCallback)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		a.log.event("wopi-404", map[string]any{"method": r.Method, "path": redact(r.URL.RequestURI())})
		http.NotFound(w, r)
	})
	return mux
}

// callHeaders picks the headers worth recording: everything X-WOPI, X-COOL and X-LOOL.
func callHeaders(r *http.Request) map[string]string {
	m := map[string]string{}
	for k, v := range r.Header {
		u := strings.ToUpper(k)
		if strings.HasPrefix(u, "X-WOPI-") || strings.HasPrefix(u, "X-COOL-") || strings.HasPrefix(u, "X-LOOL-") {
			if u == "X-WOPI-PROOF" || u == "X-WOPI-PROOFOLD" {
				m[k] = "<sig>"
				continue
			}
			m[k] = strings.Join(v, ",")
		}
	}
	return m
}

// authorise resolves the token of a call and checks the proof, as the first two steps of 5.4.
func (a *app) authorise(w http.ResponseWriter, r *http.Request, what string) (*document, *token, string, bool) {
	raw := r.URL.Query().Get("access_token")
	t := a.st.lookup(raw)
	fields := map[string]any{"call": what, "method": r.Method, "path": redact(r.URL.RequestURI()), "hdr": callHeaders(r), "ua": r.UserAgent()}
	if t == nil {
		fields["result"] = "401-bad-token"
		a.log.event("wopi", fields)
		http.Error(w, "", http.StatusUnauthorized)
		return nil, nil, "", false
	}
	fields["user"] = t.user
	proof := a.keys.checkProof(r, raw, "http")
	fields["proof"] = proof
	if a.requireProof && !strings.HasPrefix(proof, "ok") {
		fields["result"] = "401-bad-proof"
		a.log.event("wopi", fields)
		http.Error(w, "", http.StatusUnauthorized)
		return nil, nil, "", false
	}
	d := a.st.doc(r.PathValue("id"))
	if d == nil || d.id != t.doc {
		fields["result"] = "404-other-file"
		a.log.event("wopi", fields)
		http.NotFound(w, r)
		return nil, nil, "", false
	}
	a.log.event("wopi", fields)
	return d, t, raw, true
}

func (a *app) checkFileInfo(w http.ResponseWriter, r *http.Request) {
	d, t, _, ok := a.authorise(w, r, "CheckFileInfo")
	if !ok {
		return
	}
	st, err := os.Stat(d.path)
	if err != nil {
		http.Error(w, "", http.StatusInternalServerError)
		return
	}
	d.mu.Lock()
	info := map[string]any{
		"BaseFileName":               d.name,
		"OwnerId":                    "owner",
		"UserId":                     t.user,
		"UserFriendlyName":           strings.ToUpper(t.user[:1]) + t.user[1:],
		"Size":                       st.Size(),
		"Version":                    strconv.Itoa(d.version),
		"LastModifiedTime":           d.iso(),
		"UserCanWrite":               t.mode == "edit",
		"UserCanNotWriteRelative":    true,
		"SupportsLocks":              true,
		"SupportsGetLock":            true,
		"SupportsUpdate":             true,
		"SupportsExtendedLockLength": true,
		"PostMessageOrigin":          a.publicOrigin,
	}
	d.mu.Unlock()
	for f := range t.flags {
		info[f] = true
	}
	writeJSON(w, http.StatusOK, info)
}

func (a *app) getFile(w http.ResponseWriter, r *http.Request) {
	d, _, _, ok := a.authorise(w, r, "GetFile")
	if !ok {
		return
	}
	b, err := os.ReadFile(d.path)
	if err != nil {
		http.Error(w, "", http.StatusInternalServerError)
		return
	}
	d.mu.Lock()
	w.Header().Set("X-WOPI-ItemVersion", strconv.Itoa(d.version))
	d.mu.Unlock()
	w.Header().Set("Content-Type", "application/octet-stream")
	_, _ = w.Write(b)
}

func (a *app) putFile(w http.ResponseWriter, r *http.Request) {
	d, t, _, ok := a.authorise(w, r, "PutFile")
	if !ok {
		return
	}
	extra := map[string]any{"user": t.user, "mode": t.mode}
	if t.mode != "edit" {
		extra["result"] = "401-view-token-cannot-save"
		a.log.event("wopi-put", extra)
		http.Error(w, "", http.StatusUnauthorized)
		return
	}
	d.mu.Lock()
	held, heldEnd := d.lock, d.lockEnd
	modified := d.iso()
	d.mu.Unlock()
	if held != "" && time.Now().After(heldEnd) {
		held = ""
	}
	if got := r.Header.Get("X-WOPI-Lock"); held != "" && got != held {
		extra["result"] = "409-lock-mismatch"
		a.log.event("wopi-put", extra)
		w.Header().Set("X-WOPI-Lock", held)
		http.Error(w, "", http.StatusConflict)
		return
	}
	if ts := r.Header.Get("X-COOL-WOPI-Timestamp"); ts != "" && ts != modified {
		extra["result"] = "409-timestamp"
		extra["sent"], extra["have"] = ts, modified
		a.log.event("wopi-put", extra)
		writeJSON(w, http.StatusConflict, map[string]any{"COOLStatusCode": 1010})
		return
	}
	body, err := readLimited(r.Body, maxBody)
	if err != nil {
		http.Error(w, "", http.StatusRequestEntityTooLarge)
		return
	}
	v, err := d.save(a.st.out, body, t.user)
	if err != nil {
		http.Error(w, "", http.StatusInternalServerError)
		return
	}
	extra["result"], extra["bytes"], extra["version"] = "200", len(body), v
	a.log.event("wopi-put", extra)
	d.mu.Lock()
	iso := d.iso()
	d.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"LastModifiedTime": iso})
}

// lockCalls handles LOCK, UNLOCK, REFRESH_LOCK, GET_LOCK and UNLOCK_AND_RELOCK as 5.1 says.
func (a *app) lockCalls(w http.ResponseWriter, r *http.Request) {
	override := r.Header.Get("X-WOPI-Override")
	d, t, _, ok := a.authorise(w, r, override)
	if !ok {
		return
	}
	lock := r.Header.Get("X-WOPI-Lock")
	extra := map[string]any{"override": override, "user": t.user, "lockLen": len(lock)}
	d.mu.Lock()
	defer d.mu.Unlock()
	if time.Now().After(d.lockEnd) {
		d.lock = ""
	}
	conflict := func() {
		w.Header().Set("X-WOPI-Lock", d.lock)
		extra["result"] = "409"
		a.log.event("wopi-lock", extra)
		http.Error(w, "", http.StatusConflict)
	}
	okay := func() {
		extra["result"] = "200"
		a.log.event("wopi-lock", extra)
		w.WriteHeader(http.StatusOK)
	}
	switch override {
	case "LOCK":
		if lock == "" {
			http.Error(w, "", http.StatusBadRequest)
			return
		}
		if d.lock != "" && d.lock != lock {
			conflict()
			return
		}
		d.lock, d.lockEnd = lock, time.Now().Add(30*time.Minute)
		okay()
	case "REFRESH_LOCK":
		if d.lock == "" || d.lock != lock {
			conflict()
			return
		}
		d.lockEnd = time.Now().Add(30 * time.Minute)
		okay()
	case "UNLOCK":
		if d.lock != lock {
			conflict()
			return
		}
		d.lock = ""
		okay()
	case "GET_LOCK":
		w.Header().Set("X-WOPI-Lock", d.lock)
		okay()
	case "UNLOCK_AND_RELOCK":
		old := r.Header.Get("X-WOPI-OldLock")
		if d.lock != old {
			conflict()
			return
		}
		d.lock, d.lockEnd = lock, time.Now().Add(30*time.Minute)
		okay()
	default:
		extra["result"] = "501"
		a.log.event("wopi-lock", extra)
		http.Error(w, "", http.StatusNotImplemented)
	}
}
