// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"regexp"
	"strings"
)

func decodeJSON(r *http.Request, v any) error {
	b, err := readLimited(r.Body, 1<<16)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

var hashSegment = regexp.MustCompile(`[0-9a-fA-F]{12,}|%[0-9A-Fa-f]{2}[^/]*`)

func normalisePath(p string) string {
	return hashSegment.ReplaceAllString(p, "{x}")
}

// rewriteCSP keeps the engine's own directives but replaces its frame-ancestors with Kenwerk's
// origin, and adds the sandbox policy for option C (6.2, 9.3).
func rewriteCSP(engine []string, frameAncestor string, sandbox bool) string {
	var parts []string
	for _, header := range engine {
		for _, d := range strings.Split(header, ";") {
			d = strings.TrimSpace(d)
			low := strings.ToLower(d)
			if d == "" || strings.HasPrefix(low, "frame-ancestors") || strings.HasPrefix(low, "sandbox") {
				continue
			}
			parts = append(parts, d)
		}
	}
	parts = append(parts, "frame-ancestors "+frameAncestor)
	if sandbox {
		parts = append(parts, "sandbox allow-scripts allow-forms allow-popups allow-downloads")
	}
	return strings.Join(parts, "; ")
}

// relay passes the engine's paths under /office-engine/, as Kenwerk's relay of 6.2 would.
func (a *app) relay() http.Handler {
	target, err := url.Parse(a.engineURL)
	if err != nil {
		panic(err)
	}
	strip := os.Getenv("STRIP_PREFIX") == "1"
	second, _ := url.Parse(a.secondOrigin)
	build := func(via string) *httputil.ReverseProxy {
		return &httputil.ReverseProxy{
			FlushInterval: -1,
			Rewrite: func(pr *httputil.ProxyRequest) {
				pr.SetURL(target)
				pr.Out.Header.Del("Cookie")
				pr.Out.Header.Del("Authorization")
				if strip {
					pr.Out.URL.Path = strings.TrimPrefix(pr.In.URL.Path, "/office-engine")
					pr.Out.URL.RawPath = ""
					pr.Out.Host = target.Host
					pr.SetXForwarded()
					pr.Out.Header.Set("X-Forwarded-Host", pr.In.Host+"/office-engine")
					pr.Out.Header.Set("X-Forwarded-Proto", "http")
				} else {
					pr.Out.Host = pr.In.Host
					pr.SetXForwarded()
				}
				a.mu.Lock()
				rewrite := a.rewriteWSOrigin
				a.mu.Unlock()
				if rewrite && strings.EqualFold(pr.In.Header.Get("Upgrade"), "websocket") {
					pr.Out.Header.Set("Origin", a.publicOrigin)
				}
			},
			ModifyResponse: func(resp *http.Response) error {
				a.mu.Lock()
				mode := a.mode
				a.mu.Unlock()
				ancestor := a.publicOrigin
				if via == "B" {
					// Euro-Office's editor is a frame inside the host page that is itself served on the
					// second host name, and every ancestor of a frame is checked, not only the top one.
					ancestor += " " + a.secondOrigin
				}
				h := resp.Header
				csp := h.Values("Content-Security-Policy")
				h.Del("X-Frame-Options")
				h.Del("Set-Cookie")
				h.Set("Content-Security-Policy", rewriteCSP(csp, ancestor, via == "C" && mode == "C"))
				// An opaque origin may read a same-site answer only if the answer allows every origin.
				// The engine's static files are not secret; nothing with a token in it gets this.
				if via == "C" && mode == "C" && a.corsStatic && strings.Contains(resp.Request.URL.Path, "/browser/") && resp.Request.Method == http.MethodGet {
					h.Set("Access-Control-Allow-Origin", "*")
				}
				a.log.event("relay", map[string]any{"via": via, "path": normalisePath(resp.Request.URL.Path), "status": resp.StatusCode,
					"ct": h.Get("Content-Type"), "origin": resp.Request.Header.Get("Origin"), "upgrade": resp.Request.Header.Get("Upgrade"), "engineCSPHeaders": len(csp)})
				return nil
			},
			ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
				a.log.event("relay-error", map[string]any{"path": normalisePath(r.URL.Path), "err": err.Error()})
				http.Error(w, "", http.StatusBadGateway)
			},
		}
	}
	rpC, rpB := build("C"), build("B")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		via := "C"
		if second != nil && r.Host == second.Host {
			via = "B"
		}
		a.mu.Lock()
		allow := a.allow
		key := fmt.Sprintf("%s %s", r.Method, normalisePath(r.URL.Path))
		a.relayPaths[key]++
		a.mu.Unlock()
		if allow != nil && !allow.MatchString(r.URL.Path) {
			a.log.event("relay-denied", map[string]any{"path": normalisePath(r.URL.Path)})
			http.NotFound(w, r)
			return
		}
		if via == "B" {
			rpB.ServeHTTP(w, r)
			return
		}
		rpC.ServeHTTP(w, r)
	})
}

const collaboraHost = `<!doctype html><meta charset=utf-8><title>kenwerk host</title>
<div id=bar style="height:24px;font:12px sans-serif">host page <span id=st></span></div>
<iframe id=of name=of style="position:fixed;top:24px;left:0;width:100%;height:calc(100% - 24px);border:0" allow="clipboard-read *; clipboard-write *"></iframe>
<form id=f method=post target=of><input type=hidden name=access_token><input type=hidden name=access_token_ttl></form>
<script>
(async () => {
  const q = new URLSearchParams(location.search);
  window.__msgs = [];
  const r = await fetch('/api/session', {method: 'POST', headers: {'content-type': 'application/json'},
    body: JSON.stringify({doc: q.get('doc'), user: q.get('user'), mode: q.get('perm') || 'edit', flags: q.get('flags') || '', via: q.get('via') || 'C'})});
  const s = await r.json();
  document.getElementById('st').textContent = JSON.stringify({status: r.status, secure: window.isSecureContext});
  if (!r.ok) return;
  const fr = document.getElementById('of');
  if (s.sandbox) fr.setAttribute('sandbox', s.sandbox);
  const f = document.getElementById('f');
  f.action = s.frameURL; f.access_token.value = s.token; f.access_token_ttl.value = s.ttl;
  window.addEventListener('message', (e) => {
    let d = e.data; try { if (typeof d === 'string') d = JSON.parse(d); } catch (x) {}
    const m = {user: q.get('user'), origin: e.origin, fromFrame: e.source === fr.contentWindow, id: d && d.MessageId,
      values: d && d.Values ? JSON.stringify(d.Values).slice(0, 200) : ''};
    window.__msgs.push(m);
    navigator.sendBeacon('/api/msg', JSON.stringify(m));
    if (d && d.MessageId === 'App_LoadingStatus' && d.Values && d.Values.Status === 'Frame_Ready') {
      fr.contentWindow.postMessage(JSON.stringify({MessageId: 'Host_PostmessageReady'}), '*');
    }
  });
  window.__send = (o) => fr.contentWindow.postMessage(JSON.stringify(o), '*');
  f.submit();
})();
</script>`

const eoOuterHost = `<!doctype html><meta charset=utf-8><title>kenwerk host (document server)</title>
<div id=bar style="height:24px;font:12px sans-serif">host page <span id=st></span></div>
<iframe id=of name=of style="position:fixed;top:24px;left:0;width:100%;height:calc(100% - 24px);border:0"></iframe>
<script>
(async () => {
  const q = new URLSearchParams(location.search);
  const r = await fetch('/api/eo/ticket?' + q.toString());
  const s = await r.json();
  document.getElementById('st').textContent = JSON.stringify({status: r.status, secure: window.isSecureContext});
  if (!r.ok) return;
  const fr = document.getElementById('of');
  if (s.sandbox) fr.setAttribute('sandbox', s.sandbox);
  fr.src = s.frameURL;
})();
</script>`

func (a *app) hostPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-store")
	if a.engine == "eo" {
		fmt.Fprint(w, eoOuterHost)
		return
	}
	fmt.Fprint(w, collaboraHost)
}
