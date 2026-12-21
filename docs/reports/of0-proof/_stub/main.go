// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
)

// app is the stand-in for Kenwerk: a main listener for people, a WOPI listener for the engine.
type app struct {
	engine       string // collabora or eo
	engineURL    string // internal address of the engine
	publicOrigin string // what the browser sees as Kenwerk's origin
	secondOrigin string // option B: the second host name
	wopiBase     string // how the engine reaches the WOPI listener
	jwtSecret    []byte
	requireProof bool
	st           *store
	log          *logger
	keys         *proofKeys

	mu              sync.Mutex
	mode            string // plain, C
	allow           *regexp.Regexp
	rewriteWSOrigin bool
	corsStatic      bool
	tickets         map[string]map[string]any
	eoKeys          map[string]string
	relayPaths      map[string]int
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func main() {
	if len(os.Args) == 3 && os.Args[1] == "blanks" {
		if err := writeBlanks(os.Args[2]); err != nil {
			fmt.Fprintln(os.Stderr, "blanks:", err)
			os.Exit(1)
		}
		return
	}
	out := env("OUT_DIR", "/out")
	st, err := newStore(env("DATA_DIR", "/data"), out)
	if err != nil {
		fmt.Fprintln(os.Stderr, "store:", err)
		os.Exit(1)
	}
	lg, err := newLogger(out + "/stub.log")
	if err != nil {
		fmt.Fprintln(os.Stderr, "log:", err)
		os.Exit(1)
	}
	a := &app{
		engine:          env("ENGINE", "collabora"),
		engineURL:       env("ENGINE_URL", "http://office-engine:9980"),
		publicOrigin:    env("PUBLIC_ORIGIN", "http://kenwerk:8080"),
		secondOrigin:    env("SECOND_ORIGIN", "http://office.kenwerk:8080"),
		wopiBase:        env("WOPI_BASE", "http://kenwerk:8081"),
		jwtSecret:       []byte(env("JWT_SECRET", "")),
		requireProof:    env("REQUIRE_PROOF", "1") == "1",
		st:              st,
		log:             lg,
		mode:            env("MODE", "C"),
		tickets:         map[string]map[string]any{},
		eoKeys:          map[string]string{},
		relayPaths:      map[string]int{},
		rewriteWSOrigin: env("REWRITE_WS_ORIGIN", "0") == "1",
		corsStatic:      env("CORS_STATIC", "1") == "1",
	}
	a.keys = &proofKeys{base: a.engineURL, path: env("DISCOVERY_PATH", "/hosting/discovery")}
	if re := os.Getenv("RELAY_ALLOW"); re != "" {
		a.allow = regexp.MustCompile(re)
	}
	go func() {
		// A local proof stub on an internal container network; Kenwerk's real WOPI listener is OF1's.
		// nosemgrep: go.lang.security.audit.net.use-tls.use-tls
		if err := http.ListenAndServe(env("WOPI_ADDR", ":8081"), a.wopiHandler()); err != nil {
			fmt.Fprintln(os.Stderr, "wopi listener:", err)
			os.Exit(1)
		}
	}()
	srv := &http.Server{Addr: env("MAIN_ADDR", ":8080"), Handler: a.mainHandler(), ReadHeaderTimeout: 10 * time.Second}
	fmt.Fprintln(os.Stderr, "stub up, engine", a.engine, a.engineURL)
	if err := srv.ListenAndServe(); err != nil {
		fmt.Fprintln(os.Stderr, "main listener:", err)
		os.Exit(1)
	}
}

func (a *app) mainHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /login", func(w http.ResponseWriter, r *http.Request) {
		user := r.URL.Query().Get("user")
		// Not Secure: the proof stub is served over plain HTTP inside the proof network.
		// nosemgrep: go.lang.security.audit.net.cookie-missing-secure.cookie-missing-secure
		http.SetCookie(w, &http.Cookie{Name: "kenwerk_session", Value: "session-of-" + user, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
		fmt.Fprint(w, "ok")
	})
	mux.HandleFunc("GET /api/whoami", func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie("kenwerk_session")
		if err != nil {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "no session"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"session": c.Value})
	})
	mux.HandleFunc("POST /api/session", a.session)
	mux.HandleFunc("GET /host", a.hostPage)
	mux.HandleFunc("GET /api/mode", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		if m := r.URL.Query().Get("m"); m != "" {
			a.mode = m
		}
		if v := r.URL.Query().Get("allow"); v != "" {
			if v == "none" {
				a.allow = nil
			} else {
				a.allow = regexp.MustCompile(v)
			}
		}
		if v := r.URL.Query().Get("wsorigin"); v != "" {
			a.rewriteWSOrigin = v == "1"
		}
		out := map[string]any{"mode": a.mode, "wsOriginRewrite": a.rewriteWSOrigin}
		a.mu.Unlock()
		writeJSON(w, http.StatusOK, out)
	})
	mux.HandleFunc("POST /api/msg", func(w http.ResponseWriter, r *http.Request) {
		b, _ := readLimited(r.Body, 1<<16)
		a.log.event("postmessage", map[string]any{"body": string(b)})
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /api/newdoc", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if err := a.st.clone(q.Get("from"), q.Get("id")); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})
	mux.HandleFunc("GET /api/external-edit", a.externalEdit)
	mux.HandleFunc("GET /api/revoke", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"revoked": a.st.revoke(r.URL.Query().Get("doc"))})
	})
	mux.HandleFunc("GET /api/state", a.state)
	mux.HandleFunc("GET /api/discovery", func(w http.ResponseWriter, r *http.Request) {
		if _, err := a.keys.fetch(); err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
			return
		}
		w.Header().Set("Content-Type", "text/xml")
		fmt.Fprint(w, a.keys.raw)
	})
	mux.HandleFunc("GET /api/eo/ticket", a.eoTicket)
	mux.HandleFunc("GET /api/eo/key", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		key := a.eoKeys[r.URL.Query().Get("doc")]
		a.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"key": key})
	})
	mux.HandleFunc("GET /api/eo/command", a.command)
	mux.HandleFunc("GET /office-engine/_kenwerk/eo-host", a.eoHostPage)
	mux.Handle("/office-engine/", a.relay())
	mux.HandleFunc("/wopi/", func(w http.ResponseWriter, r *http.Request) {
		a.log.event("wopi-on-main-listener", map[string]any{"path": redact(r.URL.RequestURI())})
		http.NotFound(w, r)
	})
	root := http.NewServeMux()
	root.Handle("/", mux)
	// The second host name of option B reaches only the relay.
	second, _ := url.Parse(a.secondOrigin)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if second != nil && r.Host == second.Host {
			if strings.HasPrefix(r.URL.Path, "/office-engine/_kenwerk/eo-host") {
				a.eoHostPage(w, r)
				return
			}
			a.relay().ServeHTTP(w, r)
			return
		}
		root.ServeHTTP(w, r)
	})
}

// session makes one token for a person, a document and a mode, and the address of the frame.
func (a *app) session(w http.ResponseWriter, r *http.Request) {
	if _, err := r.Cookie("kenwerk_session"); err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "no session"})
		return
	}
	var req struct {
		Doc, User, Mode, Flags, Via string
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	d := a.st.doc(req.Doc)
	if d == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "no such document"})
		return
	}
	flags := map[string]bool{}
	for _, f := range strings.Split(req.Flags, ",") {
		if f != "" {
			flags[f] = true
		}
	}
	tok, t := a.st.issue(req.User, req.Doc, req.Mode, flags)
	resp := map[string]any{"ttl": t.expires.UnixMilli()}
	if a.engine == "collabora" {
		disc := a.keys.current()
		if disc == nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": "no discovery"})
			return
		}
		action := "edit"
		if req.Mode != "edit" {
			action = "view"
		}
		ext := strings.TrimPrefix(extOf(d.name), ".")
		src := disc.urlsrc(ext, action)
		if src == "" && action == "view" {
			src = disc.urlsrc(ext, "edit")
		}
		if src == "" {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "no action for " + ext})
			return
		}
		resp["token"] = tok
		resp["frameURL"] = a.frameURL(req.Via, urlWithoutHost(src)) + wopiSrcParam(src, a.wopiBase+"/wopi/files/"+req.Doc)
	}
	resp["sandbox"] = a.sandboxAttr(req.Via)
	writeJSON(w, http.StatusOK, resp)
}

func extOf(name string) string {
	if i := strings.LastIndex(name, "."); i >= 0 {
		return name[i:]
	}
	return ""
}

func wopiSrcParam(_, wopiSrc string) string {
	return "WOPISrc=" + url.QueryEscape(wopiSrc)
}

func (a *app) sandboxAttr(via string) string {
	switch via {
	case "C":
		return "allow-scripts allow-forms allow-popups allow-downloads"
	case "B":
		return "allow-scripts allow-forms allow-popups allow-downloads allow-same-origin"
	}
	return ""
}

// frameURL puts the engine's path behind the right origin and prefix for the chosen way.
func (a *app) frameURL(via, path string) string {
	if !strings.HasPrefix(path, "/office-engine/") {
		path = "/office-engine" + path
	}
	if via == "B" {
		return a.secondOrigin + path
	}
	return path
}

func (a *app) externalEdit(w http.ResponseWriter, r *http.Request) {
	d := a.st.doc(r.URL.Query().Get("doc"))
	if d == nil {
		http.NotFound(w, r)
		return
	}
	d.mu.Lock()
	d.version++
	d.modified = time.Now().UTC().Truncate(time.Second).Add(time.Second)
	v := d.version
	d.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"version": v})
}

func (a *app) state(w http.ResponseWriter, r *http.Request) {
	a.st.mu.Lock()
	defer a.st.mu.Unlock()
	docs := []map[string]any{}
	for id, d := range a.st.docs {
		d.mu.Lock()
		docs = append(docs, map[string]any{"id": id, "version": d.version, "lock": d.lock != "", "saves": len(d.saves)})
		d.mu.Unlock()
	}
	a.mu.Lock()
	paths := map[string]int{}
	for k, v := range a.relayPaths {
		paths[k] = v
	}
	mode := a.mode
	a.mu.Unlock()
	out := map[string]any{"docs": docs, "tokens": len(a.st.tokens), "mode": mode}
	if r.URL.Query().Get("paths") == "1" {
		out["relayPaths"] = paths
	}
	writeJSON(w, http.StatusOK, out)
}
