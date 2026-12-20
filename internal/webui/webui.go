// SPDX-License-Identifier: Apache-2.0

// Package webui serves the built frontend from inside the binary, so one file is
// all an installation needs.
package webui

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
)

// buildOnce and buildID hold the build id. The embedded files never change while the binary
// runs, so it is worked out once: logically constant data, not shared state.
var (
	buildOnce sync.Once
	buildID   string
)

// Build is a short id of the frontend inside this binary: a hash of index.html, which names
// every asset by its content, so each frontend build gets a new id. An open tab compares it
// to find out that a newer version runs (spec 041). It tells nothing a visitor cannot already
// download. It is empty when the frontend was not built.
func Build() string {
	buildOnce.Do(func() {
		root, err := fs.Sub(dist, "dist")
		if err != nil {
			return
		}
		buildID = buildOf(root)
	})
	return buildID
}

// buildOf hashes index.html of a frontend, or gives "" when there is none.
func buildOf(root fs.FS) string {
	index, err := fs.ReadFile(root, "index.html")
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(index)
	return hex.EncodeToString(sum[:8])
}

// The frontend build writes into dist/. An empty placeholder keeps go:embed
// working when only the backend is built.
//
//go:embed all:dist
var dist embed.FS

// contentPolicy gives the Content Security Policy of the app. Everything comes from
// our own origin and no inline script can run, so an injected <script> does
// nothing even if every other defence fails. Style attributes are allowed
// because the editor sets table column widths that way; they cannot run code.
// ProseMirrorClipboard is the editor's own Trusted Types policy for pasted HTML.
// Only our own viewers may be framed, and a drawing service if an administrator set one.
// A violation goes to the report route, so one in the field is seen (SEC-255), through the
// Reporting API (report-to). The older report-uri is left out: it is deprecated, and the web
// scan of CI counts it as a notice.
func contentPolicy(drawingOrigin, publicOrigin string) string {
	frames := "frame-src " + publicOrigin + "/" + vendorFolder
	if drawingOrigin != "" {
		frames += " " + drawingOrigin
	}
	frames += "; "
	return "default-src 'none'; script-src 'self'; style-src 'self'; style-src-attr 'unsafe-inline'; " +
		"img-src 'self' data: blob:; media-src 'self'; font-src 'self'; connect-src 'self'; manifest-src 'self'; " +
		frames + "base-uri 'none'; form-action 'self'; frame-ancestors 'none'; " +
		"require-trusted-types-for 'script'; trusted-types ProseMirrorClipboard" +
		"; report-to " + cspEndpointName
}

// CSPReportPath is the route that takes what the policy of the app blocked (SEC-255).
const CSPReportPath = "/api/v1/csp-reports"

// cspEndpointName is the name report-to gives the route, in the Reporting-Endpoints header.
const cspEndpointName = "csp"

// reportingEndpoints is the header that tells the Reporting API where the route is.
func reportingEndpoints(publicOrigin string) string {
	return cspEndpointName + `="` + publicOrigin + CSPReportPath + `"`
}

// vendorFolder holds the web builds of PdfCraft and GridCraft (spec 019).
const vendorFolder = "vendor/"

// viewerPolicy runs a viewer in a sandbox with no origin of its own. It cannot read
// the session, open a window, or leave the frame, and a file it opens can only go
// back to the person as a download. Its WebAssembly is why it has its own policy:
// the app itself never gets 'wasm-unsafe-eval'. A sandboxed page has no self, so
// the address is named as well.
func viewerPolicy(publicOrigin string) string {
	return "default-src 'none'; script-src 'self' " + publicOrigin + " 'wasm-unsafe-eval'; connect-src 'self' " + publicOrigin +
		"; style-src 'unsafe-inline'; img-src blob: data:; font-src 'self' " + publicOrigin +
		"; base-uri 'none'; form-action 'none'; frame-ancestors 'self'; sandbox allow-scripts allow-downloads"
}

// serveViewerFile sends one file of a viewer. Its name holds a hash of its content,
// and a sandboxed frame needs an open door to load it, which is safe for public code.
func serveViewerFile(w http.ResponseWriter, r *http.Request, root fs.FS, name, publicOrigin string, notFound http.HandlerFunc) {
	stored := name
	packed := false
	if path.Ext(name) == ".wasm" {
		stored, packed = name+".gz", true
	}
	data, err := fs.ReadFile(root, stored)
	if err != nil {
		notFound(w, r)
		return
	}
	h := w.Header()
	h.Del("X-Frame-Options")
	h.Set("Content-Security-Policy", viewerPolicy(publicOrigin))
	h.Set("Cross-Origin-Resource-Policy", "cross-origin")
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Cache-Control", "public, max-age=31536000, immutable")
	if path.Ext(name) == ".html" {
		h.Set("Cache-Control", "no-cache")
	}
	if packed {
		h.Set("Content-Encoding", "gzip")
		h.Set("Content-Type", "application/wasm")
	} else if contentType := mime.TypeByExtension(path.Ext(name)); contentType != "" {
		h.Set("Content-Type", contentType)
	}
	_, _ = w.Write(data) // #nosec G705 -- data is a file of the embedded build, not input: the path only picks it, fs.FS refuses "..", and viewerPolicy confines it.
}

// Handler serves static assets and falls back to index.html, so client-side
// routes work on reload. notFound answers everything the app does not own. drawingOrigin is
// the drawing service in force, which the administration can change while the process runs
// (spec 101), so the policy is made for each answer.
func Handler(notFound http.HandlerFunc, drawingOrigin func() string, publicOrigin string) http.Handler {
	root, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err)
	}
	return newHandler(root, notFound, drawingOrigin, publicOrigin)
}

// assetFolder holds the files Vite names by a hash of their content, and their compressed copies.
const assetFolder = "assets/"

// publicFileMaxAge is how long a browser keeps a file that is outside assets/, such as a picture
// of public/. Its name holds no hash, so after this it asks again with the ETag (a 304 sends no
// body); a changed picture reaches people within this time.
const publicFileMaxAge = "public, max-age=86400"

func newHandler(root fs.FS, notFound http.HandlerFunc, drawingOrigin func() string, publicOrigin string) http.Handler {
	files := http.FileServerFS(root)
	etags := &etagCache{}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !ownedByApp(r) {
			notFound(w, r)
			return
		}
		h := w.Header()
		h.Set("Content-Security-Policy", contentPolicy(drawingOrigin(), publicOrigin))
		h.Set("Reporting-Endpoints", reportingEndpoints(publicOrigin))
		// root is an fs.FS, which refuses any name with ".." in it, so Clean only tidies here.
		// nosemgrep: go.lang.security.filepath-clean-misuse.filepath-clean-misuse
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if strings.HasPrefix(name, vendorFolder) {
			serveViewerFile(w, r, root, name, publicOrigin, notFound)
			return
		}
		if name != "" && name != "index.html" {
			if isFile(root, name) {
				serveStaticFile(w, r, root, name, files, etags)
				return
			}
			// A missing asset must not turn into the app page.
			if path.Ext(name) != "" {
				notFound(w, r)
				return
			}
		}
		serveIndex(w, root)
	})
}

// serveStaticFile sends a file of the build that exists: an asset, which never changes under its
// name, or another file of public/, which is checked again after a day.
func serveStaticFile(w http.ResponseWriter, r *http.Request, root fs.FS, name string, files http.Handler, etags *etagCache) {
	h := w.Header()
	if strings.HasPrefix(name, assetFolder) {
		// Vite puts a content hash in these names, so they never change.
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
		// Which copy is sent depends on the request, so a cache must keep them apart.
		h.Add("Vary", "Accept-Encoding")
		if serveCompressed(w, r, root, name) {
			return
		}
	} else {
		h.Set("Cache-Control", publicFileMaxAge)
		if tag := etags.of(root, name); tag != "" {
			h.Set("ETag", tag)
		}
	}
	files.ServeHTTP(w, r)
}

// serveCompressed sends the compressed copy of an asset that the request accepts, and reports
// whether it did. It sends nothing, and the caller sends the plain file, when the request accepts
// no copy the build wrote, or makes a request that is more than a plain read of the whole file: a
// range counts bytes of the file as it is, and a precondition (If-Match, which an asset has no tag
// to meet) is judged by the plain file's handler. Answering both from the plain file keeps them
// exactly as they were before copies existed, and keeps this function to a whole 200 answer it
// writes itself, with no range offered.
func serveCompressed(w http.ResponseWriter, r *http.Request, root fs.FS, name string) bool {
	if r.Header.Get("Range") != "" || r.Header.Get("If-Match") != "" {
		return false
	}
	packed, best, ok := openCopy(root, name, r.Header.Values("Accept-Encoding"))
	if !ok {
		return false
	}
	defer func() { _ = packed.Close() }()
	info, err := packed.Stat()
	if err != nil {
		return false
	}
	h := w.Header()
	h.Set("Content-Encoding", best.Token)
	// The length is set here so a large answer is not chunked, which would hide its size from the
	// browser and from a proxy.
	h.Set("Content-Length", strconv.FormatInt(info.Size(), 10))
	h.Set("Content-Type", typeOfFile(name))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return true
	}
	// The status and headers are out, so a failure here can only end the connection early, and the
	// client sees a body shorter than Content-Length. There is nobody left to tell.
	_, _ = io.Copy(w, packed)
	return true
}

// openCopy opens the copy of a file that the request accepts and that the build wrote, the one
// the choice of encoding prefers. It reports false when the request accepts none of them.
func openCopy(root fs.FS, name string, accepted []string) (fs.File, encoding, bool) {
	var written []encoding
	for _, candidate := range encodings {
		if isFile(root, name+candidate.Suffix) {
			written = append(written, candidate)
		}
	}
	best, ok := chooseEncoding(accepted, written)
	if !ok {
		return nil, encoding{}, false
	}
	packed, err := root.Open(name + best.Suffix)
	if err != nil {
		return nil, encoding{}, false
	}
	return packed, best, true
}

// typeOfFile is the media type of a file by its extension, and bytes when it has no known one. A
// copy is sent with the type of the file it stands for, not of the packed bytes.
func typeOfFile(name string) string {
	if known := mime.TypeByExtension(path.Ext(name)); known != "" {
		return known
	}
	return "application/octet-stream"
}

// etagCache holds the entity tag of each file of public/, worked out from its bytes on first use.
// The embedded files never change while the binary runs, so a tag is kept for good: a private
// cache of logically constant data, bounded by the number of files in the build.
type etagCache struct {
	tags sync.Map // file name -> entity tag
}

// of gives the strong entity tag of a file: a quoted prefix of the SHA-256 of its bytes, or ""
// when it cannot be read, in which case the file is sent without one.
func (c *etagCache) of(root fs.FS, name string) string {
	if cached, ok := c.tags.Load(name); ok {
		tag, _ := cached.(string)
		return tag
	}
	data, err := fs.ReadFile(root, name)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	tag := `"` + hex.EncodeToString(sum[:16]) + `"`
	c.tags.Store(name, tag)
	return tag
}

// ownedByApp reports whether the app answers r: a read outside the API and SCIM.
func ownedByApp(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	return !strings.HasPrefix(r.URL.Path, "/api/") && !strings.HasPrefix(r.URL.Path, "/scim/")
}

// isFile reports whether name is a file in root, not a folder.
func isFile(root fs.FS, name string) bool {
	f, err := root.Open(name)
	if err != nil {
		return false
	}
	info, statErr := f.Stat()
	_ = f.Close()
	return statErr == nil && !info.IsDir()
}

// serveIndex answers with the app page, which is never cached because it names the assets of
// the current build.
func serveIndex(w http.ResponseWriter, root fs.FS) {
	index, err := fs.ReadFile(root, "index.html")
	if err != nil {
		http.Error(w, "The frontend was not built. Run: make web", http.StatusServiceUnavailable)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	_, _ = w.Write(index)
}
