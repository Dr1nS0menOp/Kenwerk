// SPDX-License-Identifier: Apache-2.0

package officerelay

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// kind is what a browser asks the engine for. Only what is listed here is passed on.
type kind int

const (
	// kindNone is a path the relay does not know: it does not exist.
	kindNone kind = iota
	// kindStatic is a file of the editor itself, which holds nothing of a person.
	kindStatic
	// kindPage is the page of the editor for one document.
	kindPage
	// kindSocket is the connection the document is edited over.
	kindSocket
	// kindDownload is a file the engine made of the document, to keep or to print.
	kindDownload
)

const (
	engineRoot   = "/office-engine"
	browserRoot  = engineRoot + "/browser/"
	socketPath   = engineRoot + "/cool/ws"
	documentRoot = engineRoot + "/cool/"
	downloadStep = "/download/"
	pageName     = "cool.html"
)

var (
	// staticFile is a release of the engine and a file in it, without anything encoded.
	staticFile = regexp.MustCompile(`^[0-9a-f]+(/[A-Za-z0-9_-][A-Za-z0-9_.-]*)+$`)
	// downloadID is what the engine calls a file it made; it works once.
	downloadID = regexp.MustCompile(`^[A-Za-z0-9]{1,128}$`)
	// documentName is the name Kenwerk gives a file in the engine: an identifier, and the version for an
	// older one.
	documentName = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}(-v[1-9][0-9]{0,9})?$`)
	// milliseconds is the moment a token ends, as the editor repeats it.
	milliseconds = regexp.MustCompile(`^[0-9]{1,16}$`)
)

// asked is a request the relay understood. The request to the engine is written from it, never from
// what the browser sent.
type asked struct {
	kind kind
	// path is the path on the engine for a static file or the page.
	path string
	// document is the name of the file in the engine, for everything but a static file.
	document string
	// download is the engine's name of the file to fetch.
	download string
	// token and expires come from the address of a socket.
	token   string
	expires string
}

// reader reads requests for the engine that calls Kenwerk at filesAddress, which every document's
// address starts with.
type reader struct{ filesAddress string }

// read understands a request, or says that what it asks for does not exist.
func (d reader) read(r *http.Request) (asked, bool) {
	raw := r.URL.EscapedPath()
	switch {
	case strings.HasPrefix(raw, browserRoot):
		return d.readBrowser(r, raw)
	case raw == socketPath:
		return d.readSocket(r)
	case strings.HasPrefix(raw, documentRoot):
		return d.readDownload(r, raw)
	}
	return asked{}, false
}

// readBrowser reads a file of the editor, or its page. The page is only ever posted, with a token.
func (d reader) readBrowser(r *http.Request, raw string) (asked, bool) {
	name := strings.TrimPrefix(raw, browserRoot)
	if !staticFile.MatchString(name) || strings.Contains(name, "/admin/") {
		return asked{}, false
	}
	if _, file, _ := strings.Cut(name, "/"); file != pageName {
		return asked{kind: kindStatic, path: raw}, r.Method == http.MethodGet
	}
	query, ok := onceEach(r.URL.RawQuery, "WOPISrc")
	document, known := d.documentAt(query["WOPISrc"])
	return asked{kind: kindPage, path: raw, document: document}, ok && known && r.Method == http.MethodPost
}

func (d reader) readSocket(r *http.Request) (asked, bool) {
	query, ok := onceEach(r.URL.RawQuery, "WOPISrc", "access_token", "access_token_ttl")
	document, known := d.documentAt(query["WOPISrc"])
	if !ok || !known || r.Method != http.MethodGet || !isUpgrade(r) || !milliseconds.MatchString(query["access_token_ttl"]) {
		return asked{}, false
	}
	return asked{kind: kindSocket, document: document, token: query["access_token"], expires: query["access_token_ttl"]}, true
}

// readDownload reads /cool/<address of the document>/download/<id>. The address is one segment, so
// its slashes are encoded; it is decoded once and must then be an address that Kenwerk gave out. The
// same address stands in the query.
func (d reader) readDownload(r *http.Request, raw string) (asked, bool) {
	segment, id, ok := strings.Cut(strings.TrimPrefix(raw, documentRoot), downloadStep)
	if !ok || r.Method != http.MethodGet || !downloadID.MatchString(id) {
		return asked{}, false
	}
	address, err := url.PathUnescape(segment)
	if err != nil || strings.Contains(segment, "/") {
		return asked{}, false
	}
	document, known := d.documentAt(address)
	query, ok := onceEach(r.URL.RawQuery, "WOPISrc")
	again, same := d.documentAt(query["WOPISrc"])
	return asked{kind: kindDownload, document: document, download: id}, ok && known && same && again == document
}

// documentAt is the document an address of Kenwerk's own names, or false for any other address.
func (d reader) documentAt(address string) (string, bool) {
	name, ok := strings.CutPrefix(address, d.filesAddress)
	return name, ok && documentName.MatchString(name)
}

// onceEach reads the named parameters of a query, decoded once. One that is given twice, or a query
// that cannot be read, is refused: the engine might take another one than the relay checked.
func onceEach(rawQuery string, names ...string) (map[string]string, bool) {
	query, err := url.ParseQuery(rawQuery)
	if err != nil {
		return nil, false
	}
	found := map[string]string{}
	for _, name := range names {
		values := query[name]
		if len(values) != 1 {
			return nil, false
		}
		found[name] = values[0]
	}
	return found, true
}

func isUpgrade(r *http.Request) bool { return strings.EqualFold(r.Header.Get("Upgrade"), "websocket") }

// target is the path and query on the engine, written from the parts that were checked.
func (d reader) target(a asked) string {
	source := url.QueryEscape(d.filesAddress + a.document)
	switch a.kind {
	case kindPage:
		return a.path + "?WOPISrc=" + source
	case kindSocket:
		return socketPath + "?WOPISrc=" + source + "&access_token=" + url.QueryEscape(a.token) +
			"&access_token_ttl=" + a.expires + "&no_auth_header=&compat="
	case kindDownload:
		return documentRoot + source + downloadStep + a.download + "?WOPISrc=" + source + "&compat=/ws"
	default:
		return a.path
	}
}
