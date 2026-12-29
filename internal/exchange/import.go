// SPDX-License-Identifier: Apache-2.0

package exchange

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/jobs"
	"github.com/kenwerk/kenwerk/internal/outbox"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/plaintext"
	"github.com/kenwerk/kenwerk/internal/signature"
	"github.com/kenwerk/kenwerk/internal/storage"
	"github.com/kenwerk/kenwerk/internal/ziplist"
)

// The background jobs of an import: reading a file for the report, and carrying it out.
const (
	JobKindImport     = "markdown_import"
	JobKindImportRead = "import_read"
	JobKindSiteRead   = "import_read_site"
	// JobKindSiteWrite writes a space read from a site. It has its own kind so that a node of the
	// previous release leaves it alone, as it does a read of a site (spec 125, D58).
	JobKindSiteWrite = "import_write_site"
)

// The kinds of file an import reads.
const (
	KindMarkdown = "markdown"
	KindWord     = "word"
	KindHTML     = "html"
	KindBundle   = "bundle"
)

// The states of an import.
const (
	importReading = "reading"
	importReady   = "ready"
	importRunning = "running"
	importDone    = "done"
	importFailed  = "failed"
	importUndone  = "undone"
)

const (
	maxWarnings     = 200
	reportLifetime  = 24 * time.Hour
	holdingPage     = "Imported Word files"
	finishTimeout   = 10 * time.Second
	maxTitleRunes   = 255
	maxReportedName = 80
)

// ReportPage is a line of the tree a report shows.
type ReportPage struct {
	Title string `json:"title"`
	Depth int    `json:"depth"`
}

// ImportResult is what the user sees before and after an import.
type ImportResult struct {
	Kind     string       `json:"kind"`
	Pages    int          `json:"pages"`
	Files    int          `json:"files"`
	Comments int          `json:"comments"`
	Versions int          `json:"versions"`
	Tree     []ReportPage `json:"tree"`
	Warnings []string     `json:"warnings"`
	// People are the authors a bundle names, to match with people here.
	People []BundlePerson `json:"people,omitempty"`
	// Signer is who signed a bundle, as a fingerprint.
	Signer string `json:"signer,omitempty"`
	// SignatureAlgorithm is how a bundle was signed: SLH-DSA, or Ed25519 for one of a release
	// before spec 112, which the warnings then call classical.
	SignatureAlgorithm signature.Algorithm `json:"signature_algorithm,omitempty"`
	// EndorsedBy is the fingerprint of the old Ed25519 key that vouched for the signer.
	EndorsedBy string `json:"endorsed_by,omitempty"`
	Reason     string `json:"reason,omitempty"`
	// ReasonCode is the code of the error behind Reason, for a program.
	ReasonCode string `json:"reason_code,omitempty"`
	// Done and Total say how far a long import is, in pages (spec 119).
	Done  int `json:"done,omitempty"`
	Total int `json:"total,omitempty"`
	// Confluence is what an import from Confluence adds: counts only.
	Confluence *ConfluenceReport `json:"confluence,omitempty"`
}

// ImportRun is an import and its state.
type ImportRun struct {
	ID       uuid.UUID  `json:"id"`
	JobID    uuid.UUID  `json:"job_id"`
	SpaceID  *uuid.UUID `json:"space_id"`
	ParentID *uuid.UUID `json:"parent_id"`
	Kind     string     `json:"kind"`
	State    string     `json:"state"`
	Filename string     `json:"filename"`
	// Source says where the content comes from: SourceUpload, or SourceSite for a read of a site
	// (spec 125). SourceSiteAddress is the address the administrator gave for the second.
	Source            string       `json:"source"`
	SourceSiteAddress string       `json:"source_site"`
	Report            ImportResult `json:"report"`
	Touched           []string     `json:"touched"`
	CreatedAt         time.Time    `json:"created_at"`
	objectKey         string
	createdBy         uuid.UUID
	peopleMap         []byte
}

type importPayload struct {
	RunID uuid.UUID `json:"run_id"`
}

func kindOf(filename string) (string, bool) {
	switch strings.ToLower(path.Ext(filename)) {
	case ".md", ".markdown":
		return KindMarkdown, true
	case ".docx":
		return KindWord, true
	case ".doc":
		return KindWord, true
	case ".html", ".htm":
		return KindHTML, true
	case ".zip":
		return "", true
	}
	return "", false
}

// StartImport stores the upload. With report set it stops at the report, and
// nothing changes until the person says so (EXC-033). Without it, it runs at once,
// which is what scripts use.
func (s *Service) StartImport(ctx context.Context, c identity.Caller, spaceID uuid.UUID, parent *uuid.UUID, filename string, report bool, body io.Reader) (ImportRun, error) {
	if err := s.perms.RequireSpace(ctx, s.pool, c.UserID, spaceID, permissions.PageCreate); err != nil {
		return ImportRun{}, err
	}
	if parent != nil {
		if err := s.perms.RequirePage(ctx, s.pool, c.UserID, *parent, permissions.PageCreate, uuid.Nil); err != nil {
			return ImportRun{}, err
		}
	}
	kind, ok := kindOf(filename)
	if !ok {
		return ImportRun{}, apperr.Invalid("Upload a .md, .docx, .html or .zip file.")
	}
	state, job := importRunning, JobKindImport
	if report {
		state, job = importReading, JobKindImportRead
	}
	run := ImportRun{ID: ids.New(), SpaceID: &spaceID, ParentID: parent, Kind: kind, State: state, Filename: filename, createdBy: c.UserID}
	return s.storeImport(ctx, c, run, job, body)
}

func (s *Service) storeImport(ctx context.Context, c identity.Caller, run ImportRun, job string, body io.Reader) (ImportRun, error) {
	// The name shows in the list of imports and in the audit log (SEC-319).
	run.Filename = strings.TrimSpace(plaintext.WithoutDirectionMarks(run.Filename))
	limits, err := s.Limits(ctx)
	if err != nil {
		return run, err
	}
	run.objectKey = "imports/" + run.ID.String()
	if _, err := s.store.Put(ctx, run.objectKey, body, int64(limits.MaxImportMiB)*mebibyte); err != nil {
		if errors.Is(err, storage.ErrTooLarge) {
			return run, apperr.TooLarge(fmt.Sprintf("The upload is larger than the limit of %d MiB.", limits.MaxImportMiB))
		}
		return run, err
	}
	object := spaceText(run.SpaceID)
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		run.JobID, err = s.jobs.EnqueueFor(ctx, tx, job, importPayload{RunID: run.ID}, c)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO import_runs (id, space_id, parent_id, kind, state, object_key, filename, created_by, job_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`, run.ID, run.SpaceID, run.ParentID, run.Kind, run.State, run.objectKey, run.Filename, c.UserID, run.JobID); err != nil {
			return err
		}
		if _, err := audit.Record(ctx, tx, c.Event("import.started", "space", object, object,
			map[string]any{"filename": run.Filename, "job": run.JobID, "import": run.ID})); err != nil {
			return err
		}
		_, err = outbox.Enqueue(ctx, tx, "import.started", map[string]any{"job_id": run.JobID, "import_id": run.ID, "space_id": run.SpaceID})
		return err
	})
	if err != nil {
		_ = s.store.Delete(context.WithoutCancel(ctx), run.objectKey)
	}
	return run, err
}

const importColumns = `id, space_id, parent_id, kind, state, object_key, filename, report, people_map, created_by, created_at, source, source_site`

// The places an import's content comes from.
const (
	SourceUpload = "upload"
	SourceSite   = "site"
)

func scanImport(row pgx.Row) (ImportRun, error) {
	var r ImportRun
	var report []byte
	err := row.Scan(&r.ID, &r.SpaceID, &r.ParentID, &r.Kind, &r.State, &r.objectKey, &r.Filename, &report, &r.peopleMap, &r.createdBy, &r.CreatedAt,
		&r.Source, &r.SourceSiteAddress)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, apperr.NotFound()
	}
	if err != nil {
		return r, err
	}
	if err := json.Unmarshal(report, &r.Report); err != nil {
		return r, fmt.Errorf("exchange: read import report: %v", err)
	}
	return r, nil
}

// Import returns a person's own import, with the pages others touched since. For
// anyone else it does not exist.
func (s *Service) Import(ctx context.Context, c identity.Caller, id uuid.UUID) (ImportRun, error) {
	run, err := scanImport(s.pool.QueryRow(ctx, `SELECT `+importColumns+` FROM import_runs WHERE id = $1 AND created_by = $2`, id, c.UserID))
	if err != nil {
		return run, err
	}
	touched, err := s.touched(ctx, c, id)
	if err != nil {
		return run, err
	}
	run.Touched = make([]string, 0, len(touched))
	for _, t := range touched {
		run.Touched = append(run.Touched, t.title)
	}
	return run, s.listAccountsForAdministrators(ctx, c, &run)
}

// listAccountsForAdministrators keeps the list of who the accounts of a backup are on a run only
// when the caller is an administrator now: it names people who may not be here, and an
// administrator who was made an ordinary person since must not read it (spec 119, D21).
func (s *Service) listAccountsForAdministrators(ctx context.Context, c identity.Caller, run *ImportRun) error {
	if run.Report.Confluence == nil || len(run.Report.Confluence.Accounts)+len(run.Report.Confluence.Groups) == 0 {
		return nil
	}
	ok, err := s.administers(ctx, c)
	if err != nil {
		return err
	}
	if !ok {
		// A copy of the report, so that nothing shared is changed.
		report := *run.Report.Confluence
		report.forgetWho()
		run.Report.Confluence = &report
	}
	return nil
}

// WithoutPeople is the run without the lists that say who the accounts and the groups of a backup
// are, for a credential that may not read Administration (spec 119, D21). The run itself is not
// changed.
func (r ImportRun) WithoutPeople() ImportRun {
	if r.Report.Confluence == nil {
		return r
	}
	report := *r.Report.Confluence
	report.forgetWho()
	r.Report.Confluence = &report
	return r
}

// RunImport carries out an import after its report.
func (s *Service) RunImport(ctx context.Context, c identity.Caller, id uuid.UUID) (ImportRun, error) {
	run, err := s.Import(ctx, c, id)
	if err != nil {
		return run, err
	}
	if err := s.mayStart(ctx, c, run); err != nil {
		return run, err
	}
	from, resumable := startStates(run)
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// Before the row of the run is locked, as the start of a read takes the lock before it writes one.
		if run.Source == SourceSite {
			if err := s.requireNoOtherSiteImport(ctx, tx, id); err != nil {
				return err
			}
		}
		// The job is queued first, so the change names it as the one job that may write the run
		// (D49). A run that cannot start rolls the job back with it.
		run.JobID, err = s.jobs.EnqueueFor(ctx, tx, carryOutKind(run), importPayload{RunID: id}, c)
		if err != nil {
			return err
		}
		// The upload is tested in the change, not only above: a run whose upload the clean-up removed
		// since it was read is not started, whatever state it is in. The test for a live job leaves out
		// the job just queued.
		tag, err := tx.Exec(ctx, `UPDATE import_runs SET state = $3, job_id = $6 WHERE id = $1 AND object_key <> '' AND (state = ANY($2)
			OR $4 AND state = $3 AND NOT EXISTS (SELECT 1 FROM jobs WHERE kind = ANY($5) AND status IN ('queued', 'running')
				AND payload->>'run_id' = $1::text AND id <> $6))`, id, from, importRunning, resumable, carryOutKinds, run.JobID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return apperr.Conflict("import_not_ready", "This import cannot start now.")
		}
		return nil
	})
	if err != nil {
		return run, err
	}
	run.State = importRunning
	return run, nil
}

// mayStart says whether the caller may carry out a run. An import from Confluence makes a space in
// the name of the person, so they are asked for before it starts, and again by its job.
func (s *Service) mayStart(ctx context.Context, c identity.Caller, run ImportRun) error {
	if run.Kind == KindConfluence {
		if err := s.requireAdministrator(ctx, c); err != nil {
			return err
		}
	}
	return s.mayCarryOut(ctx, run)
}

// startStates are the states a run may be started from, and whether it may be started again while it
// counts as running: an import from Confluence that stopped goes on where it stopped (spec 119, D8),
// after a failure, or when the worker stopped and no job of the run is queued or running.
func startStates(run ImportRun) (from []string, resumable bool) {
	if run.Kind == KindConfluence && run.objectKey != "" {
		return []string{importReady, importFailed}, true
	}
	return []string{importReady}, false
}

// carryOutKinds are the kinds of job that write a run.
var carryOutKinds = []string{JobKindImport, JobKindSiteWrite}

// carryOutKind is the kind of job that writes run.
func carryOutKind(run ImportRun) string {
	if run.Source == SourceSite {
		return JobKindSiteWrite
	}
	return JobKindImport
}

// mayCarryOut refuses a run that cannot be carried out now: one read from a site that has no token
// for its write (spec 125, D50), and a bundle whose key is not trusted.
func (s *Service) mayCarryOut(ctx context.Context, run ImportRun) error {
	if run.Source == SourceSite {
		var forWrite bool
		err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM import_connections WHERE id = $1 AND for_write)`, run.ID).Scan(&forWrite)
		if err != nil {
			return err
		}
		if !forWrite {
			return apperr.Conflict(tokenNeededCode, tokenNeededReason)
		}
		return nil
	}
	if run.Kind == KindBundle {
		return s.checkBundleTrust(ctx, run)
	}
	return nil
}

// entry is one file of an import.
type entry struct {
	name string // cleaned path, forward slashes, never used on disk
	open func() (io.ReadCloser, error)
	size uint64
}

// cleanEntryName normalises a path from a zip. A path that tries to climb out
// is refused. Paths are only used as labels, but a label should not lie.
func cleanEntryName(name string) (string, bool) {
	name = strings.ReplaceAll(name, `\`, "/")
	clean := path.Clean("/" + name)[1:]
	if clean == "" || strings.Contains(name, "\x00") {
		return "", false
	}
	for _, part := range strings.Split(name, "/") {
		if part == ".." {
			return "", false
		}
	}
	for _, part := range strings.Split(clean, "/") {
		if strings.HasPrefix(part, ".") || part == "__MACOSX" {
			return "", false
		}
	}
	return clean, true
}

// What a person is told about an upload that is no zip, or that lists more files than an import of its
// kind takes.
const (
	notAZip                  = "The file is not a valid zip archive."
	tooManyFiles             = "The archive has more than 10,000 files."
	tooManyFilesInBundle     = "This bundle has too many files."
	tooManyFilesInConfluence = "This export has more files than an import takes."
)

// zipRefusal says why the zip of an import did not open.
func zipRefusal(err error, tooMany, noZip string) error {
	if errors.Is(err, ziplist.ErrTooMany) {
		return apperr.TooLarge(tooMany)
	}
	return apperr.Invalid(noZip)
}

// zipEntries checks the limits a zip claims. The real size is enforced again
// while reading, because headers can lie.
func zipEntries(zr *zip.Reader, result *ImportResult, maxUnpacked int64) ([]entry, error) {
	if len(zr.File) > MaxFiles {
		return nil, apperr.TooLarge(tooManyFiles)
	}
	var total uint64
	var out []entry
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		clean, ok := cleanEntryName(f.Name)
		if !ok {
			if strings.Contains(f.Name, "..") && len(result.Warnings) < 100 {
				result.Warnings = append(result.Warnings, fmt.Sprintf("Skipped the unsafe path %q.", truncate(f.Name, maxReportedName)))
			}
			continue
		}
		total += f.UncompressedSize64
		if total > uint64(maxUnpacked) {
			return nil, apperr.TooLarge("The archive unpacks to more than the limit.")
		}
		out = append(out, entry{name: clean, open: f.Open, size: f.UncompressedSize64})
	}
	return out, nil
}

func truncate(s string, n int) string {
	if len(s) > n {
		return strings.ToValidUTF8(s[:n], "")
	}
	return s
}

// openEntries gives the files of an upload. The caller calls done when finished.
func (s *Service) openEntries(ctx context.Context, run ImportRun, result *ImportResult, maxUnpacked int64) ([]entry, func(), error) {
	src, err := s.store.Open(ctx, run.objectKey)
	if err != nil {
		return nil, func() {}, err
	}
	if !strings.HasSuffix(strings.ToLower(run.Filename), ".zip") {
		name := path.Base(strings.ReplaceAll(run.Filename, `\`, "/"))
		spool, err := s.spool(src)
		_ = src.Close()
		if err != nil {
			return nil, func() {}, err
		}
		open := func() (io.ReadCloser, error) { return os.Open(spool) }
		return []entry{{name: name, open: open}}, func() { _ = os.Remove(spool) }, nil
	}
	tmp, err := os.CreateTemp(s.tempDir, "import-*.zip")
	if err != nil {
		_ = src.Close()
		return nil, func() {}, err
	}
	done := func() { _ = tmp.Close(); _ = os.Remove(tmp.Name()) }
	size, err := io.Copy(tmp, src)
	_ = src.Close()
	if err != nil {
		done()
		return nil, func() {}, err
	}
	zr, err := ziplist.NewReader(tmp, size, MaxFiles)
	if err != nil {
		done()
		return nil, func() {}, zipRefusal(err, tooManyFiles, notAZip)
	}
	entries, err := zipEntries(zr, result, maxUnpacked)
	if err != nil {
		done()
		return nil, func() {}, err
	}
	return entries, done, nil
}

func (s *Service) spool(src io.Reader) (string, error) {
	tmp, err := os.CreateTemp(s.tempDir, "import-*")
	if err != nil {
		return "", err
	}
	defer func() { _ = tmp.Close() }()
	if _, err := io.Copy(tmp, src); err != nil {
		_ = os.Remove(tmp.Name())
		return "", err
	}
	return tmp.Name(), nil
}

// sink is where a plan goes. The report uses one that writes nothing, so what it
// says comes from the same code that does the work (D8).
type sink interface {
	create(ctx context.Context, parent *uuid.UUID, title string) (uuid.UUID, error)
	publish(ctx context.Context, id uuid.UUID, title string, doc document.Node, base int) (int, error)
	upload(ctx context.Context, pageID uuid.UUID, name string, data []byte) (uuid.UUID, error)
	label(ctx context.Context, id uuid.UUID, label string) error
	stage(ctx context.Context, id uuid.UUID, text string) error
	closeToImporter(ctx context.Context, id uuid.UUID) error
}

func (s *Service) maxUnpacked(ctx context.Context) (int64, error) {
	limits, err := s.Limits(ctx)
	return int64(limits.MaxImportMiB) * mebibyte * unpackFactor, err
}

func spaceText(id *uuid.UUID) string {
	if id == nil {
		return ""
	}
	return id.String()
}

func emptyResult() *ImportResult { return &ImportResult{Warnings: []string{}, Tree: []ReportPage{}} }

func callerOf(user uuid.UUID, j jobs.Job) identity.Caller {
	return identity.Caller{UserID: user, Meta: j.Meta()}
}

// readImport makes the report.
func (s *Service) readImport(ctx context.Context, j jobs.Job) (any, error) {
	var in importPayload
	if err := json.Unmarshal(j.Payload, &in); err != nil {
		return nil, err
	}
	run, err := scanImport(s.pool.QueryRow(ctx, `SELECT `+importColumns+` FROM import_runs WHERE id = $1`, in.RunID))
	if err != nil {
		return nil, err
	}
	if run.Kind == KindConfluence {
		return s.readConfluence(ctx, j, run)
	}
	result := emptyResult()
	if run.Kind == KindBundle {
		err = s.readBundle(ctx, run, result)
	} else {
		err = s.plan(ctx, callerOf(run.createdBy, j), run, &dryRun{result: result}, result, nil)
	}
	if err != nil {
		// Nobody can carry this out any more, so the upload has no reason to stay: it goes with the end,
		// and only when the end was this job's to write.
		_, endErr := s.endImport(ctx, j, run, result, endsRead(importFailed, err).withoutUpload())
		return result, errors.Join(err, endErr)
	}
	_, err = s.endImport(ctx, j, run, result, endsRead(importReady, nil))
	return result, err
}

func (s *Service) runImport(ctx context.Context, j jobs.Job) (any, error) {
	var in importPayload
	if err := json.Unmarshal(j.Payload, &in); err != nil {
		return nil, err
	}
	run, err := scanImport(s.pool.QueryRow(ctx, `SELECT `+importColumns+` FROM import_runs WHERE id = $1`, in.RunID))
	if err != nil {
		return nil, err
	}
	if run.Kind == KindConfluence {
		// It keeps its upload until it is done, so it can go on after a stop (spec 119, D8).
		return s.runConfluence(ctx, j, run)
	}
	// A job that comes late, after an undo, a clean-up or another job took the run over, writes no page
	// and leaves the upload to whoever has the run now.
	if owns, err := s.ownsRun(ctx, j, run.ID, importRunning); err != nil || !owns {
		return emptyResult(), err
	}
	result := emptyResult()
	err = s.writeImport(ctx, j, &run, result)
	// A job that lost the run between two pages leaves its end to the job that has it now.
	if errors.Is(err, errNotOwned) {
		return result, nil
	}
	state := importDone
	if err != nil {
		state = importFailed
	}
	// Such an import cannot go on after a failure, so its upload goes with either end.
	_, endErr := s.endImport(ctx, j, run, result, endsCarryOut(state, err).withoutUpload())
	return result, errors.Join(err, endErr)
}

// writeImport writes the pages of a markdown or bundle import that job j carries out, and logs the
// pages of a markdown import as items of the run, also when it stopped half way.
func (s *Service) writeImport(ctx context.Context, j jobs.Job, run *ImportRun, result *ImportResult) error {
	c := callerOf(run.createdBy, j)
	if run.Kind == KindBundle {
		return s.writeBundle(ctx, c, run, result)
	}
	items := &itemLog{}
	err := s.plan(ctx, c, *run, &liveSink{s: s, c: c, spaceID: *run.SpaceID, job: j, runID: run.ID}, result, items)
	if saveErr := s.saveItems(context.WithoutCancel(ctx), run.ID, items); saveErr != nil && err == nil {
		err = saveErr
	}
	return err
}

func (s *Service) saveItems(ctx context.Context, runID uuid.UUID, items *itemLog) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		for _, item := range items.list {
			if _, err := tx.Exec(ctx, `INSERT INTO import_items (run_id, page_id, source, version) VALUES ($1, $2, $3, $4)
				ON CONFLICT (run_id, page_id) DO UPDATE SET version = EXCLUDED.version`, runID, item.page, item.source, item.version); err != nil {
				return err
			}
		}
		return nil
	})
}

// recordReason puts the words and the code of an error into the report of a run that ends in a state
// that needs them. A run that is ready again after a count that failed has nothing to explain: its report is
// the earlier one, and the failure is a warning on it.
func recordReason(result *ImportResult, state string, cause error) {
	if a, ok := apperr.As(cause); ok && state != importReady {
		result.Reason, result.ReasonCode = a.Message, a.Code
	}
}

// importEnd is how a job ends a run: from the state its kind of job works in (a read ends a run that is
// reading, a carry-out one that is running) to the state it ends in, and the error that ended it, if any.
type importEnd struct {
	from, state string
	cause       error
	// dropUpload says that the run cannot be taken up again after this end, so its upload goes with it.
	dropUpload bool
}

// endsRead and endsCarryOut start the ending of a job of each kind.
func endsRead(state string, cause error) importEnd {
	return importEnd{from: importReading, state: state, cause: cause}
}

func endsCarryOut(state string, cause error) importEnd {
	return importEnd{from: importRunning, state: state, cause: cause}
}

// withoutUpload is the end with the run's upload going with it.
func (end importEnd) withoutUpload() importEnd {
	end.dropUpload = true
	return end
}

// ownedBy is the SQL test of a run that the job whose id is the parameter param may write (D49): the
// job queued for the run last, which the run names. A run that names no job that waits or runs, being
// of a release before or having had a job queued by an older node, may be written by the job that has
// it, as before.
func ownedBy(param string) string {
	return `(import_runs.job_id = ` + param + ` OR NOT EXISTS (SELECT 1 FROM jobs WHERE jobs.id = import_runs.job_id
		AND jobs.status IN ('queued', 'running')))`
}

// Locks lockRun takes on a run.
const (
	forWrite = "FOR NO KEY UPDATE"
	forShare = "FOR SHARE"
)

// lockRun locks the row of a run in tx, in a statement of its own, and reports whether it exists. A
// statement that waits for a row tests other tables as they were when it began, so the test of
// ownedBy must come in the next statement: it then sees a job that a transaction which held the row
// queued and named, such as the start of the run again in another job (D49).
func lockRun(ctx context.Context, tx pgx.Tx, runID uuid.UUID, mode string) (bool, error) {
	var locked int
	err := tx.QueryRow(ctx, `SELECT 1 FROM import_runs WHERE id = $1 `+mode, runID).Scan(&locked)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// ownsRun says whether job j may write the run now: the run is in the state the job's kind works in,
// j is the job queued for it last, and j still runs under the claim that started it. A job that comes
// late, or whose claim was taken over, writes nothing.
func (s *Service) ownsRun(ctx context.Context, j jobs.Job, runID uuid.UUID, state string) (bool, error) {
	var owns bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM import_runs WHERE id = $1 AND state = $2 AND `+ownedBy("$3")+`)`,
		runID, state, j.ID).Scan(&owns)
	if err != nil || !owns {
		return false, err
	}
	return s.jobs.Claimed(ctx, s.pool, j)
}

// stillOwns answers errNotOwned when job j may no longer write its running run, checked before each
// page of an import that writes its pages one by one, outside one transaction.
func (s *Service) stillOwns(ctx context.Context, j jobs.Job, runID uuid.UUID) error {
	owns, err := s.ownsRun(ctx, j, runID, importRunning)
	if err != nil {
		return err
	}
	if !owns {
		return errNotOwned
	}
	return nil
}

// endImport ends a run as job j's end says, and reports whether it wrote. It writes only while j
// still holds its claim and owns the run, and while the run is in the state j's kind works in, so a
// job that comes late changes nothing (D49). An end that takes the upload along removes it only once
// that end is written: the run then no longer points at it, and the removal is queued in the same
// transaction, so it happens even when the removal right after fails.
func (s *Service) endImport(ctx context.Context, j jobs.Job, run ImportRun, result *ImportResult, end importEnd) (bool, error) {
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), finishTimeout)
	defer cancel()
	var ended bool
	err := pgx.BeginFunc(finish, s.pool, func(tx pgx.Tx) error {
		held, err := s.jobs.Holds(finish, tx, j)
		if err != nil || !held {
			return err
		}
		ended, err = s.writeEnd(finish, tx, j, run, result, end)
		return err
	})
	if err != nil {
		return false, fmt.Errorf("exchange: record the end of import %s: %w", run.ID, err)
	}
	if ended && end.dropUpload {
		s.removeUpload(finish, run)
		// What a write of a site downloaded and no page took goes with the upload; the clean-up
		// tries again if this fails.
		if run.Source == SourceSite {
			if err := s.sweepStagedFiles(finish); err != nil {
				s.log.Error("removing the staged files of an import failed", "error", err, "import", run.ID)
			}
		}
	}
	return ended, nil
}

// writeEnd writes the end of a run in tx, if job j owns the run and the run is in the state j's kind
// works in, and reports whether it did. An end that takes the upload along also queues its removal.
func (s *Service) writeEnd(ctx context.Context, tx pgx.Tx, j jobs.Job, run ImportRun, result *ImportResult, end importEnd) (bool, error) {
	raw, err := endReport(result, end)
	if err != nil {
		return false, err
	}
	if locked, err := lockRun(ctx, tx, run.ID, forWrite); err != nil || !locked {
		return false, err
	}
	// A run that is done needs its choices no more, and they say who people were (D21). One that
	// failed keeps them, so that it can go on where it stopped, until it is purged; one that cannot
	// go on loses them with its upload. A report that is counted again keeps the end of its first read,
	// so the accounts it lists are cleared a day after that read however often it is counted (spec 119,
	// D45). A job that ends after something else took the run over, such as the clean-up of a read that
	// took too long or another job, writes nothing: a job ends a run only from the state its kind of job
	// works in, and only while it is the run's job (D49).
	tag, err := tx.Exec(ctx, `UPDATE import_runs SET state = $2, report = $3,
		finished_at = CASE WHEN $2 = $5 THEN COALESCE(finished_at, now()) ELSE now() END,
		people_map = CASE WHEN $2 = $4 OR $8 THEN '{}'::jsonb ELSE people_map END,
		object_key = CASE WHEN $8 THEN '' ELSE object_key END
		WHERE id = $1 AND state = $6 AND `+ownedBy("$7"),
		run.ID, end.state, raw, importDone, importReady, end.from, j.ID, end.dropUpload)
	if err != nil || tag.RowsAffected() == 0 {
		return false, err
	}
	// The end of a read or a write, in any way, is the end of the token of a run from a site (spec 125,
	// D9), in the same transaction, so a run never ends and keeps its token. A job that did not write the
	// end wipes nothing: the token belongs to the job that has the run. The end of a count of a report
	// keeps it: a count calls nothing, and the token may wait for the write (D50).
	if count := end.from == importReading && isRecount(run); !count {
		if err := wipeCredential(ctx, tx, run.ID); err != nil {
			return false, err
		}
	}
	// The key is the one the job read: while the job owns the run and it is in the job's state, the
	// clean-up of uploads leaves it alone, so nothing else has changed it.
	if end.dropUpload && run.objectKey != "" {
		if err := storage.QueueDeletion(ctx, tx, run.objectKey); err != nil {
			return false, err
		}
	}
	return true, recordEnd(ctx, tx, j, run, result, end)
}

// endReport is the report a run keeps after end: with the reason of its error, and without the list of
// who the accounts of a backup are, which is for the form of the people step and so stays on a run
// only while the run waits for its choices (D21).
func endReport(result *ImportResult, end importEnd) ([]byte, error) {
	recordReason(result, end.state, end.cause)
	if end.state != importReady && result.Confluence != nil {
		result.Confluence.forgetWho()
	}
	return json.Marshal(result)
}

// recordEnd writes the audit entry and the event of the end of a run, in the transaction of the end.
func recordEnd(ctx context.Context, tx pgx.Tx, j jobs.Job, run ImportRun, result *ImportResult, end importEnd) error {
	action := "import.finished"
	if end.state == importReady {
		action = "import.read"
	}
	c := callerOf(run.createdBy, j)
	object := spaceText(run.SpaceID)
	ev := c.Event(action, "space", object, object, map[string]any{"import": run.ID, "pages": result.Pages, "files": result.Files, "ok": end.cause == nil})
	if _, err := audit.Record(ctx, tx, ev); err != nil {
		return err
	}
	_, err := outbox.Enqueue(ctx, tx, action, map[string]any{"import_id": run.ID, "space_id": run.SpaceID})
	return err
}

// removeUpload removes the upload of a run whose end let it go, at once. Its removal is queued too, so
// a failure here is logged and the queue removes it later.
func (s *Service) removeUpload(ctx context.Context, run ImportRun) {
	if run.objectKey == "" {
		return
	}
	if err := s.store.Delete(ctx, run.objectKey); err != nil && !errors.Is(err, storage.ErrNotFound) {
		s.log.Error("removing an upload failed; it is queued for removal", "error", err, "import", run.ID)
	}
}

// PurgeImports removes uploads that were read and never carried out, and those of imports
// from Confluence that stopped and were not taken up again (spec 119, D8).
func (s *Service) PurgeImports(ctx context.Context) error {
	if err := s.purgeConnections(ctx); err != nil {
		return err
	}
	rows, err := s.pool.Query(ctx, `SELECT `+importColumns+` FROM import_runs WHERE `+runIsDue, purgeArgs()...)
	if err != nil {
		return err
	}
	due, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (ImportRun, error) { return scanImport(r) })
	if err != nil {
		return err
	}
	for _, run := range due {
		if err := s.purgeRun(ctx, run); err != nil {
			return err
		}
	}
	return s.sweepStagedFiles(ctx)
}

// A read that no job makes any more has no end to count the lifetime of a report from. It is cleared
// when it is older than a job may run (an hour) with room for the queue to settle a lost job.
const stuckReadLimit = 2 * time.Hour

// staleReadReason is what a person sees of a first read that was cleared for taking too long.
const staleReadReason = "The file was not read in time, so the upload was removed. Upload it again."

// runIsDue is the test of a run whose upload goes, with the arguments of purgeArgs. One condition
// serves the list and the change of each run, so a run that went on after it was listed is left alone.
//   - A report that was read and never carried out, a day after its read.
//   - An import from Confluence that stopped and was not taken up again.
//   - A run that is reading again, for a count of its report, whose job is gone (cancelled, lost to a
//     crash, or its last write failed): it would stay reading for good, with its upload and the
//     accounts of its report. One whose job is queued or running is left to that job.
//   - A first read whose job is gone, past the limit of a job.
const runIsDue = `((finished_at < now() - $2::interval AND (state = $1
		OR state = $3 AND kind = $4 AND object_key <> ''
		OR state = $5 AND kind = $4 AND object_key <> '' AND jsonb_typeof(report->'confluence') = 'object'
			AND ` + noReadJobWaits + `))
	OR (state = $5 AND finished_at IS NULL AND object_key <> '' AND created_at < now() - $7::interval
		AND ` + noReadJobWaits + `))`

// noReadJobWaits is true for a run whose read job is neither queued nor running.
const noReadJobWaits = `NOT EXISTS (SELECT 1 FROM jobs WHERE kind = ANY($6) AND status IN ('queued', 'running')
	AND payload->>'run_id' = import_runs.id::text)`

func purgeArgs() []any {
	return []any{importReady, reportLifetime.String(), importFailed, KindConfluence, importReading, []string{JobKindImportRead, JobKindSiteRead}, stuckReadLimit.String()}
}

// purgeRun removes the upload of a run and ends it, if it is still due once its row is locked. The
// change comes first, in one transaction with the removal and its record: a run that was taken up
// again meanwhile changes nothing and keeps its upload, and a removal that fails leaves the run as
// it was.
func (s *Service) purgeRun(ctx context.Context, run ImportRun) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// The row is locked in a statement of its own. The test of the next one then sees what a
		// transaction that held the row committed, such as a job queued for a count: a statement that
		// waits for a lock tests its other tables as they were when it began.
		var locked int
		err := tx.QueryRow(ctx, `SELECT 1 FROM import_runs WHERE id = $1 FOR UPDATE`, run.ID).Scan(&locked)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		// Nobody can take the run up again, so the choices and the list of accounts go with its upload (D21).
		tag, err := tx.Exec(ctx, `UPDATE import_runs SET state = $3, object_key = '', people_map = '{}', finished_at = COALESCE(finished_at, now()),
			report = CASE WHEN state = $5 AND finished_at IS NULL THEN report || jsonb_build_object('reason', $9::text) ELSE report END #- '{confluence,accounts}' #- '{confluence,groups}'
			WHERE id = $8 AND `+runIsDue, append(purgeArgs(), run.ID, staleReadReason)...)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return nil
		}
		if err := wipeCredential(ctx, tx, run.ID); err != nil {
			return err
		}
		if err := s.recordPurge(ctx, tx, run); err != nil {
			return err
		}
		if err := s.store.Delete(ctx, run.objectKey); err != nil && !errors.Is(err, storage.ErrNotFound) {
			return err
		}
		return nil
	})
}

// recordPurge writes the audit entry and the event of an upload that was removed. They name the
// import and its space, never a file or a person.
func (s *Service) recordPurge(ctx context.Context, tx pgx.Tx, run ImportRun) error {
	const action = "import.purged"
	c := identity.Caller{UserID: run.createdBy, Meta: identity.RequestMeta{RequestID: "task-purge-imports"}}
	object := spaceText(run.SpaceID)
	if _, err := audit.Record(ctx, tx, c.Event(action, "space", object, object, map[string]any{"import": run.ID})); err != nil {
		return err
	}
	_, err := outbox.Enqueue(ctx, tx, action, map[string]any{"import_id": run.ID, "space_id": run.SpaceID})
	return err
}

// touchedPage is an imported page that someone else has changed since.
type touchedPage struct {
	id    uuid.UUID
	title string
}

// touched lists imported pages someone worked on since: a newer version, a comment
// by another person, or a page of theirs below it (D10).
func (s *Service) touched(ctx context.Context, c identity.Caller, runID uuid.UUID) ([]touchedPage, error) {
	rows, err := s.pool.Query(ctx, `SELECT p.id, p.title FROM import_items i JOIN pages p ON p.id = i.page_id
		WHERE i.run_id = $1 AND p.status <> 'trashed' AND (
			p.current_version <> i.version
			OR EXISTS (SELECT 1 FROM comments m WHERE m.page_id = p.id AND m.author_id <> $2 AND m.trash_item_id IS NULL)
			OR EXISTS (SELECT 1 FROM page_tree t JOIN pages d ON d.id = t.descendant_id
				WHERE t.ancestor_id = p.id AND t.depth > 0 AND d.status <> 'trashed'
				AND d.id NOT IN (SELECT page_id FROM import_items WHERE run_id = $1)))
		ORDER BY p.title`, runID, c.UserID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (touchedPage, error) {
		var t touchedPage
		err := r.Scan(&t.id, &t.title)
		return t, err
	})
}

func (s *Service) keptByUndo(ctx context.Context, runID uuid.UUID, touched []touchedPage) (map[uuid.UUID]bool, error) {
	kept := map[uuid.UUID]bool{}
	list := make([]uuid.UUID, 0, len(touched))
	for _, t := range touched {
		list = append(list, t.id)
	}
	// A page above one that stays must stay too, or the trash would take it along.
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT t.ancestor_id FROM page_tree t
		JOIN import_items i ON i.page_id = t.ancestor_id AND i.run_id = $1 WHERE t.descendant_id = ANY($2)`, runID, list)
	if err != nil {
		return nil, err
	}
	above, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return nil, err
	}
	for _, id := range above {
		kept[id] = true
	}
	return kept, nil
}

// UndoResult says what an undo did.
type UndoResult struct {
	Undone int      `json:"undone"`
	Kept   []string `json:"kept"`
}

// UndoImport moves the pages of an import to the trash (D10). When someone else
// worked on some of them it refuses, unless the person asked to undo the rest.
func (s *Service) UndoImport(ctx context.Context, c identity.Caller, id uuid.UUID, rest bool) (UndoResult, error) {
	run, err := s.Import(ctx, c, id)
	if err != nil {
		return UndoResult{}, err
	}
	// A bundle and an import from Confluence make a space of their own, which is deleted instead.
	if run.Kind == KindBundle || run.Kind == KindConfluence || (run.State != importDone && run.State != importFailed) {
		return UndoResult{}, apperr.Conflict("import_not_done", "This import cannot be undone now.")
	}
	touched, err := s.touched(ctx, c, id)
	if err != nil {
		return UndoResult{}, err
	}
	if len(touched) > 0 && !rest {
		return UndoResult{}, apperr.Conflict("import_touched", "Others worked on some of these pages.")
	}
	kept, err := s.keptByUndo(ctx, id, touched)
	if err != nil {
		return UndoResult{}, err
	}
	// The deepest pages first, so each page leaves on its own.
	rows, err := s.pool.Query(ctx, `SELECT p.id FROM import_items i JOIN pages p ON p.id = i.page_id
		WHERE i.run_id = $1 AND p.status <> 'trashed'
		ORDER BY (SELECT count(*) FROM page_tree a WHERE a.descendant_id = p.id) DESC`, id)
	if err != nil {
		return UndoResult{}, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return UndoResult{}, err
	}
	out := UndoResult{Kept: run.Touched}
	for _, page := range list {
		if kept[page] {
			continue
		}
		if err := s.pages.Delete(ctx, c, page); err != nil {
			return out, err
		}
		out.Undone++
	}
	object := spaceText(run.SpaceID)
	return out, pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE import_runs SET state = $2 WHERE id = $1`, id, importUndone); err != nil {
			return err
		}
		if _, err := audit.Record(ctx, tx, c.Event("import.undone", "space", object, object,
			map[string]any{"import": id, "pages": out.Undone, "kept": len(touched)})); err != nil {
			return err
		}
		_, err := outbox.Enqueue(ctx, tx, "import.undone", map[string]any{"import_id": id, "space_id": run.SpaceID})
		return err
	})
}

// sortShallowFirst puts a parent before its children.
func sortShallowFirst(list []planPage) {
	sort.SliceStable(list, func(i, j int) bool {
		a, b := strings.Count(list[i].key, "/"), strings.Count(list[j].key, "/")
		if a != b {
			return a < b
		}
		return list[i].key < list[j].key
	})
}

func isAny(name string, extensions ...string) bool {
	return slices.Contains(extensions, strings.ToLower(path.Ext(name)))
}
