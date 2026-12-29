// SPDX-License-Identifier: Apache-2.0

// Package officerelay passes what the office editor needs between a browser and the office engine
// (spec 126, 6.2). The editor has a host name of its own, so it cannot reach Kenwerk's session; the
// engine itself stays on a network the browser does not reach.
//
// The relay writes, it does not forward: path, query, form and headers that reach the engine are
// written from the parts the relay understood. It asks Kenwerk first, so the engine hears nothing of
// a request that is refused.
package officerelay

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/kenwerk/kenwerk/internal/officedocs"
)

// relayMark is the header that marks a request of the relay. One that comes in with it has been
// through a relay already: the engine's address leads back to Kenwerk, and without an end the
// request would go round.
const relayMark = "X-Kenwerk-Office-Relay"

const (
	// maxPageForm is the largest form of the editor's page; the editor sends 92 bytes.
	maxPageForm = 4 << 10
	formType    = "application/x-www-form-urlencoded"
	// closingTime is what the browser's connection gets after the exchange ended, to be told so.
	closingTime = 5 * time.Second
)

// limits bound one exchange, whatever the browser and the engine do.
type limits struct {
	// headers is how long the engine may take to be reached and to begin its answer.
	headers time.Duration
	// exchange is how long everything together may take, such as a large download.
	exchange time.Duration
}

// errNoAnswer ends a request whose answer does not begin in time.
var errNoAnswer = errors.New("officerelay: no answer in time")

// Office is what the relay asks of the office module.
type Office interface {
	Upstream() (officedocs.Upstream, bool)
	CheckOpensWith(ctx context.Context, raw, document string) error
	CheckOpen(ctx context.Context, document string) error
}

// Guesses counts what an address asked for that is not open, so that nobody can go on guessing.
type Guesses interface {
	// Take counts one for the address of a request, and says whether it had one left.
	Take(r *http.Request) bool
	// GiveBack returns one that was no guess.
	GiveBack(r *http.Request)
}

// Options connect the relay to the rest of the installation.
type Options struct {
	Office Office
	// PageGuesses and DownloadGuesses are apart: over plain http another site can make a browser ask
	// for downloads, and that must not keep the office behind its address from opening documents.
	PageGuesses     Guesses
	DownloadGuesses Guesses
	// PublicOrigin is Kenwerk's own origin, which alone may frame the editor and post its page.
	PublicOrigin string
	Log          *slog.Logger
}

// Relay answers the host name of the office editor.
type Relay struct {
	o      Options
	limits limits
}

// New creates the relay.
func New(o Options) *Relay {
	return &Relay{o: o, limits: limits{headers: 30 * time.Second, exchange: 10 * time.Minute}}
}

// Serve answers one request to the editor's own origin, which is where the browser reached it.
func (l *Relay) Serve(w http.ResponseWriter, r *http.Request, origin string) {
	ctx, cancel := context.WithTimeout(r.Context(), l.limits.exchange)
	defer cancel()
	r = r.WithContext(ctx)
	upstream, ok := l.o.Office.Upstream()
	if !ok {
		refuse(w, http.StatusNotFound)
		return
	}
	if r.Header.Get(relayMark) != "" {
		l.o.Log.Warn("a request for the office engine came back to Kenwerk: the address of the engine may be Kenwerk's own")
		refuse(w, http.StatusLoopDetected)
		return
	}
	reads := reader{filesAddress: upstream.FilesAddress}
	in, ok := reads.read(r)
	if !ok || in.kind == kindSocket { // the socket follows with its limits
		refuse(w, http.StatusNotFound)
		return
	}
	if !l.comesFromHere(r, in.kind) {
		refuse(w, http.StatusForbidden)
		return
	}
	var form url.Values
	if in.kind == kindPage {
		if form, ok = readPageForm(w, r); !ok {
			refuse(w, http.StatusBadRequest)
			return
		}
		in.token = form.Get("access_token")
	}
	if !l.mayAsk(w, r, in) {
		return
	}
	l.pass(w, r, passing{upstream: upstream, target: reads.target(in), form: form, origin: origin})
}

// comesFromHere refuses what another site makes a browser send. It asks nothing and counts nothing,
// so a page a colleague visits cannot use up the guesses of their office. Over plain http a browser
// does not say where a GET comes from, so that one goes on.
func (l *Relay) comesFromHere(r *http.Request, k kind) bool {
	switch k {
	case kindPage:
		return r.Header.Get("Origin") == l.o.PublicOrigin
	case kindDownload:
		site := r.Header.Get("Sec-Fetch-Site")
		return site == "" || site == "same-origin"
	default:
		return true
	}
}

// readPageForm reads the token and its end from the form of the page. A field that is not there
// once is refused, and any other field is left out.
func readPageForm(w http.ResponseWriter, r *http.Request) (url.Values, bool) {
	if media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || media != formType {
		return nil, false
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPageForm))
	if err != nil {
		return nil, false
	}
	fields, ok := onceEach(string(body), "access_token", "access_token_ttl")
	if !ok || !milliseconds.MatchString(fields["access_token_ttl"]) {
		return nil, false
	}
	return url.Values{"access_token": {fields["access_token"]}, "access_token_ttl": {fields["access_token_ttl"]}}, true
}

// mayAsk asks Kenwerk whether the document is open for whoever asks, and answers the request when it
// is not. A file of the editor itself is nobody's.
func (l *Relay) mayAsk(w http.ResponseWriter, r *http.Request, in asked) bool {
	if in.kind == kindStatic {
		return true
	}
	guesses := l.o.PageGuesses
	if in.kind == kindDownload {
		guesses = l.o.DownloadGuesses
	}
	// Counted before the question: requests at the same time would else all ask before one counts.
	if !guesses.Take(r) {
		w.Header().Set("Retry-After", "60")
		refuse(w, http.StatusTooManyRequests)
		return false
	}
	err := l.ask(r.Context(), in)
	if errors.Is(err, officedocs.ErrNotOpen) {
		refuse(w, http.StatusForbidden)
		return false
	}
	guesses.GiveBack(r)
	if err != nil {
		if !browserLeft(r.Context()) {
			l.o.Log.Error("the relay of the office editor could not ask whether a document is open", "error", err)
		}
		refuse(w, http.StatusServiceUnavailable)
		return false
	}
	return true
}

func (l *Relay) ask(ctx context.Context, in asked) error {
	if in.kind == kindDownload {
		return l.o.Office.CheckOpen(ctx, in.document)
	}
	return l.o.Office.CheckOpensWith(ctx, in.token, in.document)
}

// browserLeft says that an exchange ended because nobody waits for it, and not at a limit.
func browserLeft(ctx context.Context) bool { return errors.Is(context.Cause(ctx), context.Canceled) }

// passing is a request that may go to the engine.
type passing struct {
	upstream officedocs.Upstream
	target   string
	form     url.Values
	origin   string
}

// pass sends a request to the engine and its answer to the browser.
func (l *Relay) pass(w http.ResponseWriter, r *http.Request, p passing) {
	l.keepBrowser(w, r)
	ctx, end := context.WithCancelCause(r.Context())
	defer end(nil)
	// One limit for finding, reaching and greeting the engine and for the start of its answer, so it
	// holds for every transport.
	slow := time.AfterFunc(l.limits.headers, func() { end(errNoAnswer) })
	defer slow.Stop()
	out, err := outgoing(r.WithContext(ctx), p)
	if err == nil {
		var resp *http.Response
		if resp, err = p.upstream.Transport.RoundTrip(out); err == nil {
			slow.Stop()
			l.answer(ctx, w, resp)
			return
		}
	}
	if !browserLeft(ctx) {
		// The address of a request can hold a token, and an error of net/http can hold the address.
		l.o.Log.Warn("the office engine does not answer the relay", "error", withoutAddress(err))
	}
	refuse(w, http.StatusBadGateway)
}

// keepBrowser gives the browser's connection the time of the exchange. The server's own limits are
// shorter, and the one for reading would end the exchange although the request was read long ago.
func (l *Relay) keepBrowser(w http.ResponseWriter, r *http.Request) {
	until, _ := r.Context().Deadline()
	controller := http.NewResponseController(w)
	_ = controller.SetReadDeadline(until.Add(closingTime))
	_ = controller.SetWriteDeadline(until.Add(closingTime))
}

// answer passes the engine's answer on. A redirect would lead the browser where the relay did not
// look, so it is no answer.
func (l *Relay) answer(ctx context.Context, w http.ResponseWriter, resp *http.Response) {
	defer func() { _ = resp.Body.Close() }()
	redirects := resp.StatusCode/100 == 3 && resp.StatusCode != http.StatusNotModified
	if redirects || resp.StatusCode < http.StatusOK {
		refuse(w, http.StatusBadGateway)
		return
	}
	writeHeaders(w.Header(), resp.Header, l.o.PublicOrigin)
	w.WriteHeader(resp.StatusCode)
	if _, err := io.Copy(w, resp.Body); err != nil {
		if !browserLeft(ctx) {
			l.o.Log.Warn("passing on an answer of the office engine stopped", "error", withoutAddress(err))
		}
		// The status is sent already; only breaking off tells the browser that this is not all.
		panic(http.ErrAbortHandler)
	}
}

// outgoing writes the request to the engine.
func outgoing(r *http.Request, p passing) (*http.Request, error) {
	var body io.Reader
	method := http.MethodGet
	if p.form != nil {
		method, body = http.MethodPost, strings.NewReader(p.form.Encode())
	}
	out, err := http.NewRequestWithContext(r.Context(), method, p.upstream.Address+p.target, body)
	if err != nil {
		return nil, err
	}
	seen, err := url.Parse(p.origin)
	if err != nil {
		return nil, err
	}
	// The engine writes addresses of its own page from these.
	out.Host = seen.Host
	out.Header.Set("X-Forwarded-Host", seen.Host)
	out.Header.Set("X-Forwarded-Proto", seen.Scheme)
	out.Header.Set(relayMark, "1")
	// Named, or net/http would unpack an answer the browser did not ask for packed.
	out.Header.Set("Accept-Encoding", "identity")
	for _, name := range []string{"Accept", "Accept-Encoding", "Accept-Language", "If-None-Match", "If-Modified-Since", "User-Agent"} {
		if value := r.Header.Get(name); value != "" {
			out.Header.Set(name, value)
		}
	}
	if p.form != nil {
		out.Header.Set("Content-Type", formType)
	}
	return out, nil
}

// withoutAddress is the cause of an error of net/http without the address it names.
func withoutAddress(err error) error {
	var named *url.Error
	if errors.As(err, &named) {
		return named.Err
	}
	return err
}

// refuse answers with a status and no words: the browser shows them to nobody.
func refuse(w http.ResponseWriter, status int) {
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(status)
}
