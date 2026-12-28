// SPDX-License-Identifier: Apache-2.0

package officedocs

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kenwerk/kenwerk/internal/apperr"
)

const (
	// engineRoot is the path everything of the engine lives under.
	engineRoot = "/office-engine"
	// FilesPath starts the address of every file on the listener of the engine.
	FilesPath = "/wopi/files/"
	// refetchEvery bounds how often calls with a wrong proof make Kenwerk ask the engine for its keys.
	refetchEvery = 30 * time.Second
)

// editorPage is the only page of the engine that the relay lets a browser open.
var editorPage = regexp.MustCompile(`^` + engineRoot + `/browser/[0-9a-f]+/cool\.html$`)

// WOPI is the adapter of an engine that speaks WOPI, such as Collabora Online.
type WOPI struct {
	engineAddress string
	// hostAddress is the address the engine reaches Kenwerk at. The engine signs the address it
	// calls, and this one is Kenwerk's own: the Host header of a call is never believed.
	hostAddress string
	client      *http.Client
	found       atomic.Pointer[discovery]

	fetching    sync.Mutex
	refetchedAt time.Time
}

// NewWOPI creates the adapter for the engine at engine, which reaches the listener of Kenwerk at host.
// Both are a scheme and a host.
func NewWOPI(engine, host *url.URL) *WOPI {
	return &WOPI{
		engineAddress: originOf(engine),
		hostAddress:   originOf(host),
		client: &http.Client{
			Transport:     &http.Transport{DisableKeepAlives: true},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

// Through makes the adapter reach its engine with client, which must follow no redirect. It is for
// an address that was typed in the administration. Call it before the adapter is in use.
func (w *WOPI) Through(client *http.Client) *WOPI {
	w.client = client
	return w
}

func originOf(u *url.URL) string { return u.Scheme + "://" + u.Host }

// Discover implements Engine. An engine that answers without a key is not trusted any more; one that
// does not answer keeps what it had, since its calls can still be proved.
func (w *WOPI) Discover(ctx context.Context) error {
	w.fetching.Lock()
	defer w.fetching.Unlock()
	return w.fetch(ctx)
}

// fetch reads the list of the engine. The caller holds fetching.
func (w *WOPI) fetch(ctx context.Context) error {
	d, err := readDiscovery(ctx, w.client, w.engineAddress+engineRoot+"/hosting/discovery")
	if err == nil {
		w.found.Store(d)
		return nil
	}
	if errors.Is(err, errNoProofKey) {
		w.found.Store(nil)
	}
	return err
}

// FramePage implements Engine. An engine that lists no page to view a type has one page for both,
// and follows what CheckFileInfo says about the person.
func (w *WOPI) FramePage(in FrameRequest) (string, error) {
	d := w.found.Load()
	if d == nil {
		return "", apperr.Conflict("office_engine_not_ready", "The office editor is not ready. Try again in a moment.")
	}
	page, ok := d.pages[engineAction{extension: in.Extension, mode: in.Mode}]
	if !ok {
		page, ok = d.pages[engineAction{extension: in.Extension, mode: ModeEdit}]
	}
	if !ok {
		return "", apperr.Conflict("office_type_not_supported", "The office editor cannot open this type of file.")
	}
	return page + "WOPISrc=" + url.QueryEscape(w.hostAddress+FilesPath+in.File), nil
}

// OpenToken implements Engine. The protocol names the moment the token expires, in milliseconds.
func (w *WOPI) OpenToken(raw string, expires time.Time) map[string]string {
	return map[string]string{"access_token": raw, "access_token_ttl": strconv.FormatInt(expires.UnixMilli(), 10)}
}

// Upstream implements Engine.
func (w *WOPI) Upstream() Upstream {
	return Upstream{Address: w.engineAddress, FilesAddress: w.hostAddress + FilesPath, Transport: w.client.Transport}
}

// Incoming implements Engine: it checks the signature of the call. When the known keys do not fit it
// asks the engine for its keys once, because the engine may have a new one (D23).
func (w *WOPI) Incoming(ctx context.Context, call IncomingCall) error {
	if !strings.HasPrefix(call.RequestURI, FilesPath) {
		return errProofFailed
	}
	signed, err := readProof(call.Header, call.Token, w.hostAddress+call.RequestURI, time.Now())
	if err != nil {
		return err
	}
	known := w.found.Load()
	if known != nil && known.keys.proves(signed) {
		return nil
	}
	fresh, err := w.refetch(ctx, known)
	if err != nil {
		return err
	}
	if !fresh.keys.proves(signed) {
		return errProofFailed
	}
	return nil
}

// refetch reads the keys again, unless another call did since known was read, or it was done less
// than refetchEvery ago. It goes on when its caller leaves, because the calls after it need the
// answer too.
func (w *WOPI) refetch(ctx context.Context, known *discovery) (*discovery, error) {
	w.fetching.Lock()
	defer w.fetching.Unlock()
	if found := w.found.Load(); found != nil && found != known {
		return found, nil
	}
	if time.Since(w.refetchedAt) < refetchEvery {
		return nil, errProofFailed
	}
	w.refetchedAt = time.Now()
	if err := w.fetch(context.WithoutCancel(ctx)); err != nil {
		return nil, err
	}
	return w.found.Load(), nil
}
