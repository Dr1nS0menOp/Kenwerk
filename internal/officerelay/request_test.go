// SPDX-License-Identifier: Apache-2.0

package officerelay

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

const (
	files    = "http://kenwerk:8081/wopi/files/"
	document = "0199a0c4-1111-7222-8333-444455556666"
	other    = "0199a0c4-9999-7222-8333-444455556666"
	download = "yr9RBusPEqVQyNn8te1ry46wnsVRosBgFRtJqJGrEEmDJsAXLjT6CULYNMQUSGzR"
)

var encoded = url.QueryEscape(files + document)

func request(method, target string) *http.Request { return httptest.NewRequest(method, target, nil) }

func socket(target string) *http.Request {
	r := request(http.MethodGet, target)
	r.Header.Set("Connection", "Upgrade")
	r.Header.Set("Upgrade", "websocket")
	return r
}

// engineRoutes are the routes of the pinned engine that a browser has no business with.
var engineRoutes = []string{"/", "/robots.txt", "/favicon.ico", "/livez", "/readyz", "/hosting/discovery", "/hosting/capabilities",
	"/hosting/wopiAccessCheck", "/cool/getMetrics", "/cool/adminws", "/cool/convert-to", "/cool/extract-link-targets",
	"/cool/extract-document-structure", "/cool/transform-document-structure", "/cool/get-thumbnail", "/cool/render-search-result",
	"/cool/mcp", "/cool/preview", "/cool/signin", "/cool/signin/callback", "/cool/collab", "/cool/collab/fetch", "/cool/collab/put",
	"/cool/collab/avatar", "/cool/media", "/cool/status", "/coolws/forkit", "/coolws/newchild", "/browser/0123abcd/admin/admin.html",
	"/browser/admin-templates", "/wasm/x", "/browsersetting/browsersetting.json", "/lool/convert-to", "/cool/" + encoded + "/ws"}

func TestARouteThatIsNotOnTheListDoesNotExist(t *testing.T) {
	d := reader{filesAddress: files}
	query := "?WOPISrc=" + encoded + "&access_token=x&access_token_ttl=1"
	for _, route := range append(engineRoutes, "/../api/v1/me") {
		for _, prefix := range []string{"", engineRoot} {
			for _, r := range []*http.Request{request(http.MethodGet, prefix+route+query), request(http.MethodPost, prefix+route+query), socket(prefix + route + query)} {
				if got, ok := d.read(r); ok {
					t.Errorf("%s %s was read as %+v", r.Method, r.URL.Path, got)
				}
			}
		}
	}
}

func TestAnAddressThatHidesAnotherOneIsRefused(t *testing.T) {
	d := reader{filesAddress: files}
	twice := url.QueryEscape(encoded)
	src := "?WOPISrc=" + encoded
	for _, target := range []string{
		"/browser/0123abcd/../../hosting/discovery", "/browser/0123abcd/%2e%2e/%2e%2e/hosting/discovery", "/browser/0123abcd/..%2f..%2fhosting",
		"/browser/0123abcd//x.js", "/browser/0123abcd/a%5cb.js", "/browser/0123abcd/%61.js", "/browser/0123abcd/.hidden",
		"/cool/" + twice + "/download/" + download + src,
		"/cool/" + encoded + "%2f..%2fconvert-to/download/x" + src,
		"/cool/" + files + document + "/download/" + download + src,
		"/cool/" + encoded + "/download/../../../hosting/discovery" + src,
		"/cool/" + encoded + "/download/%2e%2e%2fhosting" + src,
		"/cool/" + encoded + "/download/" + download,
		"/cool/" + encoded + "/download/" + download + "?WOPISrc=" + url.QueryEscape(files+other),
		"/cool/" + encoded + "/download/" + download + "?WOPISrc=" + twice,
		"/cool/" + encoded + "/download/" + download + src + "&WOPISrc=" + encoded,
		"/cool/" + url.QueryEscape("http://other:8081/wopi/files/"+document) + "/download/" + download + src,
		"/cool/" + url.QueryEscape(files+"../"+document) + "/download/" + download + src,
	} {
		if got, ok := d.read(request(http.MethodGet, engineRoot+target)); ok {
			t.Errorf("%s was read as %+v", target, got)
		}
	}
	for _, query := range []string{"", src, src + "&access_token=a&access_token=b&access_token_ttl=1", src + "&access_token=a&access_token_ttl=x",
		src + "&access_token=a&access_token_ttl=1&WOPISrc=" + encoded, "?WOPISrc=" + twice + "&access_token=a&access_token_ttl=1",
		src + "&access_token=a&access_token_ttl=1;x"} {
		if got, ok := d.read(socket(socketPath + query)); ok {
			t.Errorf("a socket with %s was read as %+v", query, got)
		}
	}
}

func TestOnlyTheRightMethodReachesTheEngine(t *testing.T) {
	d := reader{filesAddress: files}
	page := engineRoot + "/browser/0123abcd/cool.html?WOPISrc=" + encoded
	for name, r := range map[string]*http.Request{
		"the page without a post":     request(http.MethodGet, page),
		"a post to a file":            request(http.MethodPost, engineRoot+"/browser/0123abcd/bundle.js"),
		"a post to a download":        request(http.MethodPost, engineRoot+"/cool/"+encoded+"/download/"+download+"?WOPISrc="+encoded),
		"a socket that is no upgrade": request(http.MethodGet, socketPath+"?WOPISrc="+encoded+"&access_token=a&access_token_ttl=1"),
	} {
		if got, ok := d.read(r); ok {
			t.Errorf("%s was read as %+v", name, got)
		}
	}
}

func TestWhatTheEditorAsksIsWrittenFromItsParts(t *testing.T) {
	d := reader{filesAddress: files}
	lower := strings.ReplaceAll(strings.ReplaceAll(encoded, "%3A", "%3a"), "%2F", "%2f")
	older := url.QueryEscape(files + document + "-v3")
	for name, c := range map[string]struct {
		request *http.Request
		want    string
	}{
		"a file": {request(http.MethodGet, engineRoot+"/browser/0123abcd/l10n/uno/nl.json?x=1"), "/office-engine/browser/0123abcd/l10n/uno/nl.json"},
		"the page": {request(http.MethodPost, engineRoot+"/browser/0123abcd/cool.html?WOPISrc="+encoded+"&debug=true"),
			"/office-engine/browser/0123abcd/cool.html?WOPISrc=" + encoded},
		"an older version": {request(http.MethodPost, engineRoot+"/browser/0123abcd/cool.html?WOPISrc="+older),
			"/office-engine/browser/0123abcd/cool.html?WOPISrc=" + older},
		"the socket": {socket(socketPath + "?WOPISrc=" + encoded + "&access_token=a%26b&access_token_ttl=17&no_auth_header=&compat=&extra=1"),
			socketPath + "?WOPISrc=" + encoded + "&access_token=a%26b&access_token_ttl=17&no_auth_header=&compat="},
		"a download, in small hex": {request(http.MethodGet, engineRoot+"/cool/"+lower+"/download/"+download+"?WOPISrc="+encoded+"&compat=/ws"),
			"/office-engine/cool/" + encoded + "/download/" + download + "?WOPISrc=" + encoded + "&compat=/ws"},
	} {
		got, ok := d.read(c.request)
		if !ok || d.target(got) != c.want {
			t.Errorf("%s: %v\n got %s\nwant %s", name, ok, d.target(got), c.want)
		}
	}
}
