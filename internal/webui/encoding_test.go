// SPDX-License-Identifier: Apache-2.0

package webui

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
)

// packedAssets is a build that wrote both copies beside one script and none beside a picture.
func packedAssets() fstest.MapFS {
	return fstest.MapFS{
		"index.html":            {Data: []byte("<html>")},
		"assets/app-a1.js":      {Data: []byte("console.log('plain');")},
		"assets/app-a1.js.br":   {Data: []byte("BROTLI-BYTES")},
		"assets/app-a1.js.gz":   {Data: []byte("GZIP-BYTES")},
		"assets/only-b2.css":    {Data: []byte("body{color:red}")},
		"assets/only-b2.css.gz": {Data: []byte("GZIP-CSS")},
		"assets/logo-c3.png":    {Data: []byte("PNG")},
		"animals/bear.png":      {Data: []byte("bear")},
		"animals/bear.png.br":   {Data: []byte("not offered: only assets/ has copies")},
	}
}

// get asks the handler for a file with the given request headers, as name, value pairs.
func get(t *testing.T, method, name string, headers ...string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, name, nil)
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Add(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	appHandler(packedAssets()).ServeHTTP(rec, req)
	return rec
}

func TestABrotliBrowserGetsTheBrotliCopyWithTheTypeOfTheScript(t *testing.T) {
	rec := get(t, http.MethodGet, "/assets/app-a1.js", "Accept-Encoding", "gzip, deflate, br, zstd")
	if rec.Code != http.StatusOK || rec.Body.String() != "BROTLI-BYTES" {
		t.Fatalf("%d %q", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Encoding"); got != "br" {
		t.Fatalf("Content-Encoding %q", got)
	}
	if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/javascript") {
		t.Fatalf("the packed copy must keep the type of the script: %q", got)
	}
	if got := rec.Header().Get("Content-Length"); got != "12" {
		t.Fatalf("the length is that of the copy: %q", got)
	}
}

func TestAGzipOnlyBrowserGetsTheGzipCopy(t *testing.T) {
	rec := get(t, http.MethodGet, "/assets/app-a1.js", "Accept-Encoding", "gzip")
	if rec.Body.String() != "GZIP-BYTES" || rec.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("%q %q", rec.Body.String(), rec.Header().Get("Content-Encoding"))
	}
}

func TestARequestWithoutAcceptEncodingGetsThePlainFile(t *testing.T) {
	rec := get(t, http.MethodGet, "/assets/app-a1.js")
	if rec.Body.String() != "console.log('plain');" {
		t.Fatalf("%q", rec.Body.String())
	}
	if got := rec.Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("Content-Encoding %q", got)
	}
}

func TestAnEncodingRefusedWithWeightZeroIsNeverSent(t *testing.T) {
	rec := get(t, http.MethodGet, "/assets/app-a1.js", "Accept-Encoding", "br;q=0, gzip")
	if rec.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("a refused Brotli must give way to gzip: %q", rec.Header().Get("Content-Encoding"))
	}
	rec = get(t, http.MethodGet, "/assets/app-a1.js", "Accept-Encoding", "br;q=0, gzip;q=0")
	if rec.Header().Get("Content-Encoding") != "" || rec.Body.String() != "console.log('plain');" {
		t.Fatalf("both refused must give the plain file: %q %q", rec.Header().Get("Content-Encoding"), rec.Body.String())
	}
	rec = get(t, http.MethodGet, "/assets/app-a1.js", "Accept-Encoding", "*;q=0")
	if rec.Header().Get("Content-Encoding") != "" {
		t.Fatalf("a star with weight 0 refuses every copy: %q", rec.Header().Get("Content-Encoding"))
	}
}

func TestACopyThatWasNotWrittenIsNotInvented(t *testing.T) {
	rec := get(t, http.MethodGet, "/assets/only-b2.css", "Accept-Encoding", "br, gzip")
	if rec.Header().Get("Content-Encoding") != "gzip" || rec.Body.String() != "GZIP-CSS" {
		t.Fatalf("only gzip was written: %q %q", rec.Header().Get("Content-Encoding"), rec.Body.String())
	}
	rec = get(t, http.MethodGet, "/assets/logo-c3.png", "Accept-Encoding", "br, gzip")
	if rec.Header().Get("Content-Encoding") != "" || rec.Body.String() != "PNG" {
		t.Fatalf("a file that did not shrink is sent as it is: %q %q", rec.Header().Get("Content-Encoding"), rec.Body.String())
	}
}

// A cache must keep the copies apart, so every answer about an asset says that it depends on the
// header, the plain one and the one for a missing header too.
func TestEveryAnswerAboutAnAssetVariesByAcceptEncoding(t *testing.T) {
	for _, accept := range [][]string{nil, {"Accept-Encoding", "br"}, {"Accept-Encoding", "gzip"}, {"Accept-Encoding", "identity"}} {
		for _, name := range []string{"/assets/app-a1.js", "/assets/logo-c3.png"} {
			rec := get(t, http.MethodGet, name, accept...)
			if got := rec.Header().Values("Vary"); len(got) != 1 || got[0] != "Accept-Encoding" {
				t.Errorf("%s with %v: Vary %q", name, accept, got)
			}
		}
	}
}

func TestHeadAnswersLikeGetWithoutABody(t *testing.T) {
	got := get(t, http.MethodGet, "/assets/app-a1.js", "Accept-Encoding", "br")
	head := get(t, http.MethodHead, "/assets/app-a1.js", "Accept-Encoding", "br")
	if head.Code != http.StatusOK || head.Body.Len() != 0 {
		t.Fatalf("%d, body of %d bytes", head.Code, head.Body.Len())
	}
	for _, header := range []string{"Content-Encoding", "Content-Length", "Content-Type", "Vary", "Cache-Control"} {
		if head.Header().Get(header) != got.Header().Get(header) {
			t.Errorf("%s: HEAD %q, GET %q", header, head.Header().Get(header), got.Header().Get(header))
		}
	}
}

// A range counts the bytes of the file as it is. The browsers do not ask for one on a script, and
// a download manager that does gets what it got before the copies existed.
func TestARangeIsAnsweredFromThePlainFile(t *testing.T) {
	rec := get(t, http.MethodGet, "/assets/app-a1.js", "Accept-Encoding", "br", "Range", "bytes=0-6")
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "console" {
		t.Fatalf("%d %q", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Content-Encoding") != "" {
		t.Fatalf("a range of the plain file carries no encoding: %q", rec.Header().Get("Content-Encoding"))
	}
	if rec.Header().Get("Content-Range") != "bytes 0-6/21" {
		t.Fatalf("Content-Range %q", rec.Header().Get("Content-Range"))
	}
}

// The copy is sent whole, so it must not offer ranges: a client that took the offer would count
// bytes of the packed file against a length it never saw as plain bytes.
func TestACopyDoesNotOfferRanges(t *testing.T) {
	rec := get(t, http.MethodGet, "/assets/app-a1.js", "Accept-Encoding", "br")
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Encoding") != "br" {
		t.Fatalf("%d with encoding %q", rec.Code, rec.Header().Get("Content-Encoding"))
	}
	if got := rec.Header().Get("Accept-Ranges"); got == "bytes" {
		t.Fatalf("Accept-Ranges %q on an answer that cannot be ranged", got)
	}
}

// A condition the file has no tag to meet is answered 412 by the plain file. The copy must not
// start an answer it then cannot finish: a length and an encoding with no body.
func TestAnIfMatchRequestIsAnsweredFromThePlainFile(t *testing.T) {
	rec := get(t, http.MethodGet, "/assets/app-a1.js", "Accept-Encoding", "br", "If-Match", `"some-tag"`)
	if rec.Code != http.StatusPreconditionFailed {
		t.Fatalf("status %d, want 412", rec.Code)
	}
	if rec.Header().Get("Content-Encoding") != "" {
		t.Fatalf("a refusal of the plain file carries no encoding: %q", rec.Header().Get("Content-Encoding"))
	}
	if length := rec.Header().Get("Content-Length"); length != "" && length != strconv.Itoa(rec.Body.Len()) {
		t.Fatalf("Content-Length %s promises more than the %d bytes sent", length, rec.Body.Len())
	}
}

// Apart from the encoding and the length, the copy is answered as the file is. The plain file
// offers ranges and the copy does not (TestACopyDoesNotOfferRanges).
func TestACopyIsAnsweredWithTheHeadersOfThePlainFile(t *testing.T) {
	plain := get(t, http.MethodGet, "/assets/app-a1.js")
	packed := get(t, http.MethodGet, "/assets/app-a1.js", "Accept-Encoding", "br")
	skipped := map[string]bool{"Content-Encoding": true, "Content-Length": true, "Accept-Ranges": true}
	for header, values := range plain.Header() {
		if skipped[header] {
			continue
		}
		if strings.Join(values, ",") != strings.Join(packed.Header().Values(header), ",") {
			t.Errorf("%s: plain %q, packed %q", header, values, packed.Header().Values(header))
		}
	}
	for header := range packed.Header() {
		if !skipped[header] && plain.Header().Get(header) == "" {
			t.Errorf("%s is only on the packed answer", header)
		}
	}
}

// With no extension to name the type, ServeContent would look at the packed bytes and guess wrong.
func TestACopyOfAFileWithNoKnownTypeIsSentAsBytes(t *testing.T) {
	files := packedAssets()
	files["assets/blob-d4"] = &fstest.MapFile{Data: []byte("plain bytes of a file with no extension")}
	files["assets/blob-d4.br"] = &fstest.MapFile{Data: []byte("<html>looks like a page</html>")}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/assets/blob-d4", nil)
	req.Header.Set("Accept-Encoding", "br")
	appHandler(files).ServeHTTP(rec, req)
	if got := rec.Header().Get("Content-Type"); got != "application/octet-stream" {
		t.Fatalf("Content-Type %q", got)
	}
}

func TestOnlyTheAssetFolderHasCopies(t *testing.T) {
	rec := get(t, http.MethodGet, "/animals/bear.png", "Accept-Encoding", "br")
	if rec.Header().Get("Content-Encoding") != "" || rec.Body.String() != "bear" {
		t.Fatalf("%q %q", rec.Header().Get("Content-Encoding"), rec.Body.String())
	}
}

func TestTheChoiceOfEncoding(t *testing.T) {
	both := []encoding{{"br", ".br"}, {"gzip", ".gz"}}
	for _, c := range []struct {
		name      string
		header    []string
		available []encoding
		want      string
	}{
		{"nothing asked", nil, both, ""},
		{"Brotli first on a tie", []string{"gzip, br"}, both, "br"},
		{"a higher weight wins", []string{"br;q=0.5, gzip;q=0.9"}, both, "gzip"},
		{"weight 0 refuses", []string{"br;q=0, gzip;q=0.1"}, both, "gzip"},
		{"upper case and spaces", []string{" GZIP ; Q=1 , BR ; q = 0 "}, both, "gzip"},
		{"x-gzip is gzip", []string{"x-gzip"}, both, "gzip"},
		{"a star lets the rest in", []string{"*"}, both, "br"},
		{"a named coding beats the star", []string{"br;q=0, *"}, both, "gzip"},
		{"a star with weight 0", []string{"gzip, *;q=0"}, both, "gzip"},
		{"identity alone", []string{"identity"}, both, ""},
		{"only what was written", []string{"br, gzip"}, both[1:], "gzip"},
		{"a bad weight is left out", []string{"br;q=2, gzip"}, both, "gzip"},
		{"a weight that is not a number", []string{"br;q=NaN, gzip;q=abc"}, both, ""},
		{"several headers count together", []string{"gzip", "br;q=0.1"}, both, "gzip"},
		{"nothing written", []string{"br, gzip"}, nil, ""},
		{"an empty part", []string{",, gzip,"}, both, "gzip"},
	} {
		got, ok := chooseEncoding(c.header, c.available)
		if (c.want == "") == ok || got.Token != c.want {
			t.Errorf("%s: %q gave %q (%v), want %q", c.name, c.header, got.Token, ok, c.want)
		}
	}
}

// A file of public/ has no hash in its name, so it is checked again after a day, and the check is
// answered without a body when it has not changed.
func TestAFileOutsideAssetsIsRevalidatedWithItsTag(t *testing.T) {
	first := get(t, http.MethodGet, "/animals/bear.png")
	tag := first.Header().Get("ETag")
	if tag == "" || !strings.HasPrefix(tag, `"`) || strings.HasPrefix(tag, "W/") {
		t.Fatalf("a strong tag: %q", tag)
	}
	if got := first.Header().Get("Cache-Control"); got != "public, max-age=86400" {
		t.Fatalf("Cache-Control %q", got)
	}
	again := get(t, http.MethodGet, "/animals/bear.png", "If-None-Match", tag)
	if again.Code != http.StatusNotModified || again.Body.Len() != 0 {
		t.Fatalf("a matching tag: %d, %d bytes", again.Code, again.Body.Len())
	}
	other := get(t, http.MethodGet, "/animals/bear.png", "If-None-Match", `"someone-else"`)
	if other.Code != http.StatusOK || other.Body.String() != "bear" {
		t.Fatalf("a tag that does not match: %d %q", other.Code, other.Body.String())
	}
	files := packedAssets()
	files["animals/bear.png"] = &fstest.MapFile{Data: []byte("a different bear")}
	rec := httptest.NewRecorder()
	appHandler(files).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/animals/bear.png", nil))
	if rec.Header().Get("ETag") == tag {
		t.Fatal("a changed picture must get another tag")
	}
}

// The app page keeps its own rule: it names the assets of the build, so it is never kept.
func TestTheAppPageAndTheAssetsKeepTheirCacheRules(t *testing.T) {
	if got := get(t, http.MethodGet, "/").Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("app page: %q", got)
	}
	if got := get(t, http.MethodGet, "/assets/app-a1.js", "Accept-Encoding", "br").Header().Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
		t.Errorf("asset: %q", got)
	}
	if got := get(t, http.MethodGet, "/assets/app-a1.js", "Accept-Encoding", "br").Header().Get("Content-Security-Policy"); got == "" {
		t.Error("a copy is answered with the policy of the app too")
	}
}
