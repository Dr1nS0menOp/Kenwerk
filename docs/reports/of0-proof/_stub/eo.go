// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

var b64 = base64.RawURLEncoding

func jwtSign(secret []byte, claims any) (string, error) {
	h, err := json.Marshal(map[string]string{"alg": "HS256", "typ": "JWT"})
	if err != nil {
		return "", err
	}
	p, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	in := b64.EncodeToString(h) + "." + b64.EncodeToString(p)
	m := hmac.New(sha256.New, secret)
	m.Write([]byte(in))
	return in + "." + b64.EncodeToString(m.Sum(nil)), nil
}

func jwtVerify(secret []byte, tok string) (map[string]any, error) {
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		return nil, errors.New("not a JWT")
	}
	m := hmac.New(sha256.New, secret)
	m.Write([]byte(parts[0] + "." + parts[1]))
	want := b64.EncodeToString(m.Sum(nil))
	if !hmac.Equal([]byte(want), []byte(parts[2])) {
		return nil, errors.New("bad signature")
	}
	raw, err := b64.DecodeString(parts[1])
	if err != nil {
		return nil, err
	}
	var claims map[string]any
	if err := json.Unmarshal(raw, &claims); err != nil {
		return nil, err
	}
	return claims, nil
}

func bearer(r *http.Request) string {
	return strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
}

func documentType(ext string) string {
	switch strings.TrimPrefix(ext, ".") {
	case "pptx", "odp", "ppsx":
		return "slide"
	case "xlsx", "ods", "csv":
		return "cell"
	}
	return "word"
}

// eoTicket makes the signed editor configuration for one person and one document and keeps it
// under a one-time ticket, so the host page under the relay needs no cookie.
func (a *app) eoTicket(w http.ResponseWriter, r *http.Request) {
	if _, err := r.Cookie("kenwerk_session"); err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "no session"})
		return
	}
	q := r.URL.Query()
	d := a.st.doc(q.Get("doc"))
	if d == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "no such document"})
		return
	}
	mode := q.Get("perm")
	if mode == "" {
		mode = "edit"
	}
	flags := map[string]bool{}
	for _, f := range strings.Split(q.Get("flags"), ",") {
		if f != "" {
			flags[f] = true
		}
	}
	tok, t := a.st.issue(q.Get("user"), d.id, mode, flags)
	d.mu.Lock()
	key := fmt.Sprintf("k%s-%s-v%d", d.id, a.runID(), d.version)
	d.mu.Unlock()
	ext := strings.TrimPrefix(extOf(d.name), ".")
	cfg := map[string]any{
		"documentType": documentType(d.name),
		"document": map[string]any{
			"fileType": ext, "key": key, "title": d.name,
			"url":         a.wopiBase + "/eo/download/" + d.id + "?t=" + tok,
			"permissions": map[string]any{"edit": mode == "edit", "download": !flags["DisableExport"], "print": !flags["DisablePrint"], "copy": !flags["DisableCopy"]},
		},
		"editorConfig": map[string]any{
			"callbackUrl":   a.wopiBase + "/eo/callback/" + d.id + "?t=" + tok,
			"mode":          map[bool]string{true: "edit", false: "view"}[mode == "edit"],
			"user":          map[string]any{"id": t.user, "name": strings.ToUpper(t.user[:1]) + t.user[1:]},
			"lang":          "en",
			"customization": map[string]any{"autosave": true, "forcesave": true},
		},
		"width": "100%", "height": "100%",
	}
	a.mu.Lock()
	a.eoKeys[d.id] = key
	a.mu.Unlock()
	a.log.event("eo-ticket", map[string]any{"key": key, "user": t.user, "doc": d.id, "mode": mode})
	signed, err := jwtSign(a.jwtSecret, cfg)
	if err != nil {
		http.Error(w, "", http.StatusInternalServerError)
		return
	}
	cfg["token"] = signed
	ticket := randomHex(12)
	a.mu.Lock()
	a.tickets[ticket] = cfg
	a.mu.Unlock()
	via := q.Get("via")
	if via == "" {
		via = "C"
	}
	writeJSON(w, http.StatusOK, map[string]any{"frameURL": a.frameURL(via, "/office-engine/_kenwerk/eo-host?ticket="+ticket), "sandbox": a.sandboxAttr(via)})
}

func (a *app) runID() string { return env("RUN_ID", "r0") }

// eoHostPage is the small page that loads api.js and makes the editor. It is served under the
// relay, so it runs in the engine's opaque or separate origin and never with Kenwerk's (4.5).
func (a *app) eoHostPage(w http.ResponseWriter, r *http.Request) {
	ticket := r.URL.Query().Get("ticket")
	a.mu.Lock()
	cfg, ok := a.tickets[ticket]
	delete(a.tickets, ticket)
	mode := a.mode
	a.mu.Unlock()
	if !ok {
		http.Error(w, "unknown ticket", http.StatusNotFound)
		return
	}
	second, _ := url.Parse(a.secondOrigin)
	viaB := second != nil && r.Host == second.Host
	w.Header().Set("Content-Security-Policy", rewriteCSP(nil, a.publicOrigin, !viaB && mode == "C"))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-store")
	var page bytes.Buffer
	if err := eoHostTemplate.Execute(&page, map[string]any{"Beacon": a.publicOrigin + "/api/msg", "Config": cfg}); err != nil {
		http.Error(w, "", http.StatusInternalServerError)
		return
	}
	_, _ = w.Write(page.Bytes())
}

// eoHostTemplate is parsed by html/template, which escapes the beacon address and the editor
// configuration for the script context, so no value is pasted into the page by hand.
var eoHostTemplate = template.Must(template.New("eo-host").Parse(`<!doctype html><meta charset=utf-8><title>editor</title>
<style>html,body,#ph{margin:0;height:100%}</style><div id=ph></div>
<script src="/office-engine/web-apps/apps/api/documents/api.js"></script>
<script>
window.__events = [];
const note = (n, d) => { window.__events.push({n, d: d === undefined ? null : JSON.stringify(d).slice(0, 300)});
  navigator.sendBeacon({{.Beacon}}, JSON.stringify({eo: n, d: d === undefined ? null : JSON.stringify(d).slice(0, 300)})); };
const cfg = {{.Config}};
cfg.events = {onAppReady: () => note('onAppReady'), onDocumentReady: () => note('onDocumentReady'),
  onError: (e) => note('onError', e && e.data), onWarning: (e) => note('onWarning', e && e.data),
  onDocumentStateChange: (e) => note('onDocumentStateChange', e && e.data)};
try { window.__editor = new DocsAPI.DocEditor('ph', cfg); note('constructed'); } catch (e) { note('construct-failed', String(e)); }
</script>`))

func (a *app) eoDownload(w http.ResponseWriter, r *http.Request) {
	tok := a.st.lookup(r.URL.Query().Get("t"))
	fields := map[string]any{"call": "eo-download", "path": redact(r.URL.RequestURI()), "ua": r.UserAgent()}
	claims, err := jwtVerify(a.jwtSecret, bearer(r))
	fields["jwt"] = errString(err)
	if err == nil {
		keys := []string{}
		for k := range claims {
			keys = append(keys, k)
		}
		fields["jwtClaims"] = keys
	}
	d := a.st.doc(r.PathValue("id"))
	if tok == nil || d == nil || d.id != tok.doc || err != nil {
		fields["result"] = "401"
		a.log.event("eo", fields)
		http.Error(w, "", http.StatusUnauthorized)
		return
	}
	b, rerr := os.ReadFile(d.path)
	if rerr != nil {
		http.Error(w, "", http.StatusInternalServerError)
		return
	}
	fields["result"], fields["user"] = "200", tok.user
	a.log.event("eo", fields)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+d.name+`"`)
	_, _ = w.Write(b)
}

func errString(err error) string {
	if err == nil {
		return "ok"
	}
	return err.Error()
}

// eoCallback handles the engine's status calls. For status 2 and 6 it fetches the file from the
// engine's own origin only, whatever host the callback names (D16).
func (a *app) eoCallback(w http.ResponseWriter, r *http.Request) {
	body, err := readLimited(r.Body, 1<<20)
	if err != nil {
		http.Error(w, "", http.StatusRequestEntityTooLarge)
		return
	}
	fields := map[string]any{"call": "eo-callback", "path": redact(r.URL.RequestURI())}
	claims, jerr := jwtVerify(a.jwtSecret, bearer(r))
	fields["jwt"] = errString(jerr)
	var cb map[string]any
	if err := json.Unmarshal(body, &cb); err != nil {
		http.Error(w, "", http.StatusBadRequest)
		return
	}
	if jerr == nil {
		if p, ok := claims["payload"].(map[string]any); ok {
			cb = p
			fields["jwtPayloadWrapped"] = true
		}
	}
	tok := a.st.lookup(r.URL.Query().Get("t"))
	d := a.st.doc(r.PathValue("id"))
	status, _ := cb["status"].(float64)
	fields["status"], fields["key"], fields["users"], fields["actions"] = status, cb["key"], cb["users"], cb["actions"]
	fields["forcesavetype"] = cb["forcesavetype"]
	if tok == nil || d == nil || d.id != tok.doc || jerr != nil {
		fields["result"] = "401"
		a.log.event("eo", fields)
		http.Error(w, "", http.StatusUnauthorized)
		return
	}
	fields["user"] = tok.user
	if status == 2 || status == 6 {
		raw, _ := cb["url"].(string)
		u, perr := url.Parse(raw)
		if perr != nil {
			fields["result"] = "bad-url"
			a.log.event("eo", fields)
			writeJSON(w, http.StatusOK, map[string]any{"error": 1})
			return
		}
		fields["urlHost"], fields["urlScheme"], fields["urlPathShape"] = u.Host, u.Scheme, normalisePath(u.Path)
		// Never the host the callback names: only the engine's own origin, without redirects.
		// The engine builds the address from the host name the editor's browser used, so under the relay
		// the path starts with the relay's prefix, which the engine itself does not have.
		get, _ := http.NewRequest(http.MethodGet, a.engineURL+strings.TrimPrefix(u.RequestURI(), "/office-engine"), nil)
		fields["fetchedFrom"] = a.engineURL
		client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }, Timeout: 60 * time.Second}
		resp, ferr := client.Do(get)
		if ferr != nil || resp.StatusCode != http.StatusOK {
			code := 0
			if resp != nil {
				code = resp.StatusCode
			}
			fields["result"], fields["fetchError"], fields["fetchStatus"] = "fetch-failed", errString(ferr), code
			a.log.event("eo", fields)
			writeJSON(w, http.StatusOK, map[string]any{"error": 1})
			return
		}
		saved, rerr := readLimited(resp.Body, maxBody)
		_ = resp.Body.Close()
		if rerr != nil {
			writeJSON(w, http.StatusOK, map[string]any{"error": 1})
			return
		}
		v, serr := d.save(a.st.out, saved, tok.user)
		if serr != nil {
			writeJSON(w, http.StatusOK, map[string]any{"error": 1})
			return
		}
		fields["bytes"], fields["version"] = len(saved), v
	}
	fields["result"] = "200"
	a.log.event("eo", fields)
	writeJSON(w, http.StatusOK, map[string]any{"error": 0})
}

// command calls the engine's command service (info, drop, forcesave) with a signed body.
func (a *app) command(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	payload := map[string]any{"c": q.Get("c"), "key": q.Get("key")}
	if u := q.Get("users"); u != "" {
		payload["users"] = strings.Split(u, ",")
	}
	signed, err := jwtSign(a.jwtSecret, payload)
	if err != nil {
		http.Error(w, "", http.StatusInternalServerError)
		return
	}
	payload["token"] = signed
	b, _ := json.Marshal(payload)
	req, _ := http.NewRequest(http.MethodPost, a.engineURL+"/coauthoring/CommandService.ashx", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+signed)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
		return
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	a.log.event("eo-command", map[string]any{"c": q.Get("c"), "status": resp.StatusCode, "body": string(out)})
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(out)
}
