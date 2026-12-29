// SPDX-License-Identifier: Apache-2.0

// Package exchange moves content in and out (specs 003 and 014). Everything but a
// bundle goes through the public methods of pages and attachments, so exports and
// imports obey the same permission checks as the UI.
package exchange

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"log/slog"
	"path"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/attachments"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/confluenceapi"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/jobs"
	"github.com/kenwerk/kenwerk/internal/keys"
	"github.com/kenwerk/kenwerk/internal/outbox"
	"github.com/kenwerk/kenwerk/internal/outward"
	"github.com/kenwerk/kenwerk/internal/pacing"
	"github.com/kenwerk/kenwerk/internal/pages"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/settings"
	"github.com/kenwerk/kenwerk/internal/storage"
)

// Import limits (spec 003). What a file may unpack to grows with what an
// administrator allows, at this many times its size.
const (
	unpackFactor           = 5
	MaxFiles               = 10_000
	MaxMarkdownBytes int64 = 20 << 20
)

// Service exports and imports.
type Service struct {
	pool        db.Pool
	perms       *permissions.Service
	pages       *pages.Service
	attachments *attachments.Service
	store       storage.Store
	jobs        *jobs.Service
	settings    *settings.Service
	keyring     *keys.Keyring
	instanceID  uuid.UUID
	log         *slog.Logger
	tempDir     string
	// helpers are the helper services in force, which the administration can change while the
	// process runs (spec 101).
	helpers atomic.Pointer[Helpers]
	// leftOut reads and writes the marks that leave pages out of releases, which a bundle carries
	// (spec 073, PUB-1042). The publishing module owns them; nil carries none.
	leftOut *LeftOutMarks
	// twinControl reads the control block of a published page whose draft page is controlled.
	twinControl func(ctx context.Context, pageID uuid.UUID) (*pages.ExportControl, error)
	// isAdministrator says whether a person administers the instance, for the imports only an
	// administrator may start (spec 119, D2). Nil refuses everyone.
	isAdministrator func(ctx context.Context, userID uuid.UUID) (bool, error)
	handOverAfter   time.Duration
	// clock is the time of the life of a connection (connectionTTL); nil is the real time. Tests set it.
	clock atomic.Pointer[func() time.Time]
	// outward makes the calls to a Confluence site (spec 125); nil makes an import from a site
	// impossible.
	outward *outward.Service
	// plainSites says that any host over plain http is the address of a site (Options.PlainSites).
	plainSites bool
	// wrapDoor stands between a client of a site and the door out; tests set it (WrapDoor).
	wrapDoor func(confluenceapi.Getter) confluenceapi.Getter
	// pacer makes an import give way to people before each page (spec 122, M6); nil never yields.
	pacer *pacing.Pacer
}

// PaceWith makes imports yield to people through p before each page they write.
func (s *Service) PaceWith(p *pacing.Pacer) { s.pacer = p }

// LeftOutMark is a page left out of releases, as a bundle carries it (spec 073, PUB-1042).
type LeftOutMark struct {
	PageID       uuid.UUID `json:"page_id"`
	WithChildren bool      `json:"with_children"`
	Reason       string    `json:"reason"`
}

// LeftOutMarks reads the marks of the pages a bundle holds, and writes them onto the pages an
// import made, inside its transaction.
type LeftOutMarks struct {
	Read  func(ctx context.Context, pages []uuid.UUID) ([]LeftOutMark, error)
	Write func(ctx context.Context, tx pgx.Tx, marks []LeftOutMark, by uuid.UUID) error
}

// SetLeftOutMarks gives the module what it needs to carry the left-out marks of a draft space.
func (s *Service) SetLeftOutMarks(m LeftOutMarks) { s.leftOut = &m }

// SetHandOverAfter sets how long one job of an import from Confluence writes before a fresh job
// takes the rest (spec 119, D8). Tests make it tiny, to prove that a run goes on where it stopped.
func (s *Service) SetHandOverAfter(d time.Duration) { s.handOverAfter = d }

// SetClock sets the time by which a connection is found to have lived as long as it may. Tests move
// it a day on, to prove that a read stops there whatever the size of what it reads.
func (s *Service) SetClock(now func() time.Time) { s.clock.Store(&now) }

// now is the time of the life of a connection.
func (s *Service) now() time.Time {
	if f := s.clock.Load(); f != nil {
		return (*f)()
	}
	return time.Now()
}

// WrapStore puts wrap around the store of the service. Tests use it to watch the writes and removals of
// the objects of imports.
func (s *Service) WrapStore(wrap func(storage.Store) storage.Store) { s.store = wrap(s.store) }

// WrapDoor puts wrap around the door that calls to a site go through. Tests use it to answer the
// downloads, which go to a host of the vendor that no test reaches.
func (s *Service) WrapDoor(wrap func(confluenceapi.Getter) confluenceapi.Getter) { s.wrapDoor = wrap }

// SetTwinControl gives the module the reader of what a file of a published page of a controlled
// page says of its approval (spec 073, PUB-731). The publishing module owns it; nil says nothing.
func (s *Service) SetTwinControl(read func(ctx context.Context, pageID uuid.UUID) (*pages.ExportControl, error)) {
	s.twinControl = read
}

// Options are the parts of the service that are not other modules.
type Options struct {
	TempDir string
	PDFURL  string // the helper process that makes PDF files; empty = no PDF
	// PDFPassword is what the PDF helper asks for. Empty = it asks nothing.
	PDFPassword string
	// CollaboraURL converts office files when it is set.
	CollaboraURL string
	// OfficeURL is the office helper, which converts office files when Collabora is not set;
	// OfficePassword is what it asks for (spec 115, D4).
	OfficeURL      string
	OfficePassword string
	Log            *slog.Logger
	Keyring        *keys.Keyring
	// InstanceID is what a bundle says it came from.
	InstanceID uuid.UUID
	// IsAdministrator says whether a person administers the instance.
	IsAdministrator func(ctx context.Context, userID uuid.UUID) (bool, error)
	// Outward is the one door of the installation to other hosts, for the import from a site.
	Outward *outward.Service
	// PlainSites lets the address of a site be any host over plain http, which only a test double of
	// a site needs. It follows the switch of tests that reach this machine, and never the switch
	// of an operator for private networks, which lets calls go inside a network and no further.
	PlainSites bool
}

// NewService creates the service.
func NewService(pool db.Pool, perms *permissions.Service, pg *pages.Service, att *attachments.Service,
	store storage.Store, jb *jobs.Service, st *settings.Service, o Options) *Service {
	s := &Service{pool: pool, perms: perms, pages: pg, attachments: att, store: store, jobs: jb, settings: st,
		log: o.Log, tempDir: o.TempDir, keyring: o.Keyring, instanceID: o.InstanceID, isAdministrator: o.IsAdministrator,
		handOverAfter: confluenceHandOver, outward: o.Outward, plainSites: o.PlainSites}
	s.UseHelpers(Helpers{PDFURL: o.PDFURL, PDFPassword: o.PDFPassword, CollaboraURL: o.CollaboraURL,
		OfficeURL: o.OfficeURL, OfficePassword: o.OfficePassword})
	jb.RegisterLong(JobKindImport, s.runImport)
	jb.RegisterLong(JobKindImportRead, s.readImport)
	jb.OnInterrupted(JobKindImport, s.settleCarryOut)
	jb.OnInterrupted(JobKindImportRead, s.settleRead)
	// The reads of a site and their counts are a kind of their own: a node of an earlier release
	// leaves a kind it does not know, and so never takes a snapshot for an uploaded file.
	jb.RegisterLong(JobKindSiteRead, s.readImport)
	jb.OnInterrupted(JobKindSiteRead, s.settleSiteImportRead)
	jb.OnCancelled(JobKindSiteRead, s.cancelSiteRead)
	jb.OnRetried(JobKindSiteRead, s.retrySiteRead)
	jb.RegisterLong(JobKindSiteWrite, s.runImport)
	jb.OnInterrupted(JobKindSiteWrite, s.settleSiteWrite)
	jb.OnCancelled(JobKindSiteWrite, s.settleCarryOut)
	jb.OnRetried(JobKindSiteWrite, s.retrySiteWrite)
	jb.RegisterLong(JobKindExport, s.runExport)
	jb.RegisterLong(JobKindBundle, s.runBundle)
	return s
}

// safeName turns a title into a file name that works on every system.
func safeName(title string) string {
	s := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune(`/\:*?"<>|`, r) {
			return '-'
		}
		return r
	}, strings.TrimSpace(title))
	s = strings.Trim(s, ". ")
	if s == "" {
		s = "untitled"
	}
	if r := []rune(s); len(r) > 100 {
		s = string(r[:100])
	}
	return s
}

// attachmentName is the name of an imported file: without what safeName takes out, and as long as a
// file here may be named.
func attachmentName(title string) string {
	name := strings.Trim(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune(`/\:*?"<>|`, r) {
			return '-'
		}
		return r
	}, strings.TrimSpace(title)), ". ")
	if name == "" {
		name = "untitled"
	}
	return attachments.FitName(name)
}

// uniqueFile is unique for the name of a file: the number goes before the extension, and the name
// stays as long as a file here may be named.
func uniqueFile(used map[string]bool, name string) string {
	extension := path.Ext(name)
	stem := strings.TrimSuffix(name, extension)
	candidate := attachments.FitName(name)
	for i := 2; used[strings.ToLower(candidate)]; i++ {
		number := fmt.Sprintf(" (%d)", i)
		room := attachments.FitName(stem + extension)
		cut := []rune(strings.TrimSuffix(room, extension))
		candidate = string(cut) + number + extension
		for len(cut) > 0 && attachments.FitName(candidate) != candidate {
			cut = cut[:len(cut)-1]
			candidate = string(cut) + number + extension
		}
	}
	used[strings.ToLower(candidate)] = true
	return candidate
}

func unique(used map[string]bool, name string) string {
	candidate := name
	for i := 2; used[strings.ToLower(candidate)]; i++ {
		candidate = fmt.Sprintf("%s (%d)", name, i)
	}
	used[strings.ToLower(candidate)] = true
	return candidate
}

func (s *Service) recordExport(ctx context.Context, c identity.Caller, action, objType string, objID, spaceID uuid.UUID, pageCount int) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := audit.Record(ctx, tx, c.Event(action, objType, objID.String(), spaceID.String(),
			map[string]any{"pages": pageCount, "format": "markdown"})); err != nil {
			return err
		}
		_, err := outbox.Enqueue(ctx, tx, action, map[string]any{"object_id": objID, "space_id": spaceID})
		return err
	})
}

// PageMarkdown exports one page. It returns a file name and the content.
func (s *Service) PageMarkdown(ctx context.Context, c identity.Caller, pageID uuid.UUID) (string, []byte, error) {
	spaceID, err := s.pages.SpaceOf(ctx, c, pageID)
	if err != nil {
		return "", nil, err
	}
	list, err := s.pages.ForExport(ctx, c, spaceID, &pageID)
	if err != nil {
		return "", nil, err
	}
	for _, p := range list {
		if p.ID != pageID {
			continue
		}
		doc, err := s.parseForExport(ctx, c, p.Document)
		if err != nil {
			return "", nil, err
		}
		files, err := s.attachments.List(ctx, c, pageID)
		if err != nil {
			return "", nil, err
		}
		names := map[uuid.UUID]string{}
		for _, f := range files {
			names[f.ID] = f.Filename
		}
		md := document.ToMarkdown(doc, func(id uuid.UUID) string {
			if n, ok := names[id]; ok {
				return escapePath(n)
			}
			return id.String()
		})
		if err := s.recordExport(ctx, c, "page.exported", "page", pageID, spaceID, 1); err != nil {
			return "", nil, err
		}
		return safeName(p.Title) + ".md", []byte(md), nil
	}
	return "", nil, apperr.NotFound()
}

func escapePath(p string) string {
	return strings.NewReplacer(" ", "%20", "(", "%28", ")", "%29").Replace(p)
}

// Archive writes a zip with the page tree. With root nil, the whole space.
// Layout: Title.md, its files in "Title.files/", its children in "Title/".
func (s *Service) Archive(ctx context.Context, c identity.Caller, spaceID uuid.UUID, root *uuid.UUID, w io.Writer) error {
	list, err := s.pages.ForExport(ctx, c, spaceID, root)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		return apperr.NotFound()
	}
	if root != nil {
		if err := s.recordExport(ctx, c, "page.exported", "page", *root, spaceID, len(list)); err != nil {
			return err
		}
	} else if err := s.recordExport(ctx, c, "space.exported", "space", spaceID, spaceID, len(list)); err != nil {
		return err
	}

	zw := zip.NewWriter(w)
	if err := s.writeMarkdownTree(ctx, c, zw, list); err != nil {
		return err
	}
	return zw.Close()
}

func exportPagesOf(items []exportItem) []pages.ExportPage {
	out := make([]pages.ExportPage, 0, len(items))
	for _, item := range items {
		out = append(out, item.page)
	}
	return out
}

// writeMarkdownTree adds pages to a zip. Parents must come first.
func (s *Service) writeMarkdownTree(ctx context.Context, c identity.Caller, zw *zip.Writer, list []pages.ExportPage) error {
	dirs := map[uuid.UUID]string{}         // page id -> folder for its children
	usedIn := map[string]map[string]bool{} // folder -> names taken
	for _, p := range list {
		folder := ""
		if p.ParentID != nil {
			folder = dirs[*p.ParentID] // parents come first; a hidden parent means the top level
		}
		if usedIn[folder] == nil {
			usedIn[folder] = map[string]bool{}
		}
		name := unique(usedIn[folder], safeName(p.Title))
		dirs[p.ID] = path.Join(folder, name)

		doc, err := s.parseForExport(ctx, c, p.Document)
		if err != nil {
			return err
		}
		files, err := s.attachments.List(ctx, c, p.ID)
		if err != nil {
			return err
		}
		names := map[uuid.UUID]string{}
		for _, f := range files {
			names[f.ID] = name + ".files/" + f.Filename
		}
		md := document.ToMarkdown(doc, func(id uuid.UUID) string {
			if n, ok := names[id]; ok {
				return escapePath(n)
			}
			return id.String()
		})
		f, err := zw.Create(path.Join(folder, name+".md"))
		if err != nil {
			return err
		}
		if _, err := io.WriteString(f, md); err != nil {
			return err
		}
		for _, a := range files {
			if err := s.addFile(ctx, zw, path.Join(folder, name+".files", a.Filename), a); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Service) addFile(ctx context.Context, zw *zip.Writer, name string, a attachments.Attachment) error {
	src, err := s.attachments.OpenUnchecked(ctx, a)
	if err != nil {
		if apperr.IsNotFound(err) {
			return nil // a missing file must not stop the export of everything else
		}
		return err
	}
	defer func() { _ = src.Close() }()
	dst, err := zw.Create(name)
	if err != nil {
		return err
	}
	_, err = io.Copy(dst, src)
	return err
}
