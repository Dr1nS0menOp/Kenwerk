// SPDX-License-Identifier: Apache-2.0

// Package linkpreview is the preview gateway (spec 127, EDT-067): it fetches the title, the
// description and the picture of an outside page once, keeps them for a day, and gives them to
// those who show a card of the address. It fetches from the domains a system administrator allowed
// and from nowhere else, so with an empty list, as an installation starts, nothing is fetched.
//
// It knows addresses, not pages or people: who may see the card of a page is decided by the module
// that owns the page, before it asks here.
package linkpreview

import (
	"context"
	"crypto/sha256"
	"errors"
	"log/slog"
	"net/url"
	"sync"
	"time"

	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/outward"
)

const (
	// maxFetchesAMinute is for the whole installation, over all its nodes; the page and the picture
	// of a preview count as one each.
	maxFetchesAMinute = 30
	// maxAtOnce bounds the previews a node fetches at the same time, and so what they hold in
	// memory; a preview above it is not waited for.
	maxAtOnce = 4
	// maxKept bounds the previews that are kept, at most 512 KiB each.
	maxKept = 1000

	// keptFor is how long a preview is shown before it is fetched again, and keptShort how long one
	// that failed or lacks its picture waits for its next try.
	keptFor   = 24 * time.Hour
	keptShort = time.Hour
	// shownPast is how long a preview past its time still shows when no newer one could be made.
	shownPast = time.Hour
	// leaseFor is how long a node may take over one preview before another tries. It is longer than
	// outward.PreviewTime with the drawing of a picture and the store after it.
	leaseFor = 30 * time.Second
	// refusalNotedEvery is how often a node logs the same reason for having no preview: writers and
	// other sites decide how often one comes up, and the log is not theirs to fill.
	refusalNotedEvery = time.Minute
)

// Outside is the way to other sites. *outward.Service is the one there is; a test answers for a site.
type Outside interface {
	PreviewDomain(domain string) (string, error)
	PreviewAddress(address string, domains []string) (outward.PreviewAddress, error)
	Within(page outward.PreviewAddress, reference string) (outward.PreviewAddress, error)
	PreviewPage(ctx context.Context, a outward.PreviewAddress) (page []byte, contentType string, err error)
	PreviewPicture(ctx context.Context, a outward.PreviewAddress) ([]byte, error)
}

// Service is the preview gateway.
type Service struct {
	pool    db.Pool
	outside Outside
	log     *slog.Logger
	// fetching and drawing hold one entry for each preview at work and each picture being decoded.
	fetching chan struct{}
	drawing  chan struct{}

	notedMu sync.Mutex
	// noted holds when each reason for having no preview was last logged. The reasons are a fixed set.
	noted map[string]time.Time
}

// NewService creates the gateway.
func NewService(pool db.Pool, outside Outside, log *slog.Logger) *Service {
	return &Service{pool: pool, outside: outside, log: log, fetching: make(chan struct{}, maxAtOnce), drawing: make(chan struct{}, 1),
		noted: map[string]time.Time{}}
}

// Preview is what a card shows of an outside page: plain text, and the hash of a picture this
// server drew, empty when there is none.
type Preview struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	SiteName    string `json:"site_name"`
	Picture     string `json:"picture"`
}

// orNil makes one answer of everything that has nothing to show, so a reader cannot tell a domain
// that is not allowed from a site that refused, failed or is slow (spec 127, D70).
func (p Preview) orNil() *Preview {
	if p == (Preview{}) {
		return nil
	}
	return &p
}

// Of gives the preview of an address, or nil when there is nothing to show. The caller has checked
// that the person may see the page that names the address. A copy younger than a day answers from
// the database; else this call fetches the page, within outward.PreviewTime. An error is one of
// this installation, never of the other site.
func (s *Service) Of(ctx context.Context, address string) (*Preview, error) {
	a, ok, err := s.allowed(ctx, address)
	if err != nil || !ok {
		return nil, err
	}
	kept, fresh, err := s.kept(ctx, a)
	if err != nil {
		return nil, err
	}
	if fresh {
		return kept.orNil(), nil
	}
	fetched, ok, err := s.refresh(ctx, a)
	if err != nil {
		return nil, err
	}
	if !ok {
		return kept.orNil(), nil
	}
	return fetched.orNil(), nil
}

// TitleOf gives a name for an address: the title of its preview, else its host. It is empty for an
// address without a host, such as one in this installation.
func (s *Service) TitleOf(ctx context.Context, address string) (string, error) {
	p, err := s.Of(ctx, address)
	if err != nil {
		return "", err
	}
	if p != nil && p.Title != "" {
		return p.Title, nil
	}
	u, err := url.Parse(address)
	if err != nil {
		return "", nil // not an address, so it has no host to name it by
	}
	return u.Hostname(), nil
}

// allowed checks an address against the list as it is now; ok is false for one that gives no preview.
func (s *Service) allowed(ctx context.Context, address string) (a outward.PreviewAddress, ok bool, err error) {
	domains, err := s.Domains(ctx)
	if err != nil {
		return a, false, err
	}
	if len(domains) == 0 {
		return a, false, nil
	}
	a, err = s.outside.PreviewAddress(address, domains)
	// Every error here is a refusal of the address, and a refused address has no preview.
	return a, err == nil, nil
}

func hashOf(a outward.PreviewAddress) []byte {
	h := sha256.Sum256([]byte(a.String()))
	return h[:]
}

// refresh fetches the preview of an address and stores it. ok is false when this call did not do so:
// another one is at it, too much is going on, or the domain left the list meanwhile.
func (s *Service) refresh(ctx context.Context, a outward.PreviewAddress) (p Preview, ok bool, err error) {
	select {
	case s.fetching <- struct{}{}:
		defer func() { <-s.fetching }()
	default:
		s.noteRefused(a, "this node fetches as many as it may")
		return p, false, nil
	}
	// A reader who goes away does not end the fetch: the next one would only start it again.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), leaseFor)
	defer cancel()
	lease, ok, err := s.claim(ctx, a)
	if err != nil || !ok {
		return p, false, err
	}
	f, err := s.fetch(ctx, a)
	if errors.Is(err, errTooMany) {
		s.noteRefused(a, err.Error())
		return p, false, s.release(ctx, a, lease)
	}
	if err != nil {
		return p, false, err
	}
	p, err = s.store(ctx, a, lease, f)
	return p, err == nil, err
}

// errTooMany says the installation fetched as much as it may in a minute.
var errTooMany = errors.New("the limit of fetches a minute is reached")

// found is what a fetch brought, and how long it is kept.
type found struct {
	described
	png  []byte
	keep time.Duration
}

// fetch gets a page and its picture. What the other site refuses, or answers wrongly, is no error:
// the preview then lacks it. An error is errTooMany before anything was fetched, or the database's.
func (s *Service) fetch(ctx context.Context, a outward.PreviewAddress) (found, error) {
	ctx, cancel := context.WithTimeout(ctx, outward.PreviewTime)
	defer cancel()
	if err := s.takeTurn(ctx); err != nil {
		return found{}, err
	}
	page, contentType, err := s.outside.PreviewPage(ctx, a)
	if err != nil {
		s.noteFailed(a, err)
		return found{keep: keptShort}, nil
	}
	f := found{described: describe(page, contentType), keep: keptFor}
	if f.picture == "" {
		return f, nil
	}
	f.png, err = s.fetchPicture(ctx, a, f.picture)
	if err != nil {
		s.noteFailed(a, err)
		f.keep = keptShort
	}
	return f, nil
}

// fetchPicture gets the picture a page names, from the allowed domain of the page only, and draws it again.
func (s *Service) fetchPicture(ctx context.Context, page outward.PreviewAddress, reference string) ([]byte, error) {
	a, err := s.outside.Within(page, reference)
	if err != nil {
		return nil, err
	}
	if err := s.takeTurn(ctx); err != nil {
		return nil, err
	}
	file, err := s.outside.PreviewPicture(ctx, a)
	if err != nil {
		return nil, err
	}
	select {
	case s.drawing <- struct{}{}:
		defer func() { <-s.drawing }()
	case <-ctx.Done():
		return nil, outward.PreviewUnreachable
	}
	return redraw(ctx, file)
}

// noteFailed tells the operator why a preview lacks its page or its picture.
func (s *Service) noteFailed(a outward.PreviewAddress, err error) {
	var refusal outward.PreviewRefusal
	switch {
	case errors.As(err, &refusal):
		s.noteRefused(a, string(refusal))
	case errors.Is(err, errPicture), errors.Is(err, errTooMany):
		s.noteRefused(a, err.Error())
	default:
		// Not a word of the other site: only this server's own errors come here.
		s.log.Warn("a preview of an outside page went wrong on this server", "domain", a.Domain(), "error", err)
	}
}

// noteRefused says in fixed words why a card shows no more than its address. It names the entry of
// the administrator's list and never the address, which a writer chose and which may hold a secret.
// The same reason is said once in refusalNotedEvery, whatever the domain.
func (s *Service) noteRefused(a outward.PreviewAddress, reason string) {
	if !s.isDueToNote(reason) {
		return
	}
	s.log.Info("no preview of an outside page", "domain", a.Domain(), "reason", reason)
}

// isDueToNote says whether a reason was not logged for refusalNotedEvery, and then counts it as logged now.
func (s *Service) isDueToNote(reason string) bool {
	s.notedMu.Lock()
	defer s.notedMu.Unlock()
	if last, ok := s.noted[reason]; ok && time.Since(last) < refusalNotedEvery {
		return false
	}
	s.noted[reason] = time.Now()
	return true
}
