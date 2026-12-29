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
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/attachments"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/jobs"
	"github.com/kenwerk/kenwerk/internal/outbox"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/plaintext"
	"github.com/kenwerk/kenwerk/internal/spaces"
	"github.com/kenwerk/kenwerk/internal/storage"
	"github.com/kenwerk/kenwerk/internal/ziplist"
)

// KindConfluence is an import of a space backup from Confluence (spec 119).
const KindConfluence = "confluence"

const (
	// confluenceHandOver is how long one job writes before it hands the rest to a fresh job,
	// so the hour a job may take never ends a large import (spec 119, behaviour 5).
	confluenceHandOver = 40 * time.Minute
	progressEvery      = 2 * time.Second
	maxReportTree      = 500
	maxSpaceNameRunes  = 200
)

// errHandedOver says that a fresh job carries on with the import.
var errHandedOver = errors.New("exchange: the import goes on in a new job")

// ImportSpace is the space an import from another product makes.
type ImportSpace struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

// ConfluenceReport is what an import from Confluence adds to its report: counts only (spec 119).
type ConfluenceReport struct {
	Space        ImportSpace           `json:"space"`
	Posts        int                   `json:"posts"`
	Labels       int                   `json:"labels"`
	Restrictions int                   `json:"restrictions"`
	Authors      int                   `json:"authors"`
	Notes        map[string]int        `json:"notes"`
	Tables       map[string]TableCount `json:"tables"`
	Statuses     map[string]int        `json:"statuses"`
	OtherKinds   map[string]int        `json:"other_kinds"`
	ParentGaps   map[string]int        `json:"parent_gaps"`
	Placeholders int                   `json:"placeholders"`
	Unread       []string              `json:"unread_tables"`
	// Accounts is the people step: each account of the backup with what it touches. It is in the
	// report until the run starts; a finished run keeps the counts and drops the list (D21).
	Accounts []ConfluenceAccount `json:"accounts,omitempty"`
	People   ConfluencePeople    `json:"people"`
	// Groups are the groups of the backup that restrict a page or hold access to the space, each
	// with the group here of the same name as a suggestion that nothing is granted by until an
	// administrator confirms it. Like Accounts, the list is dropped when the run starts (D35).
	Groups []ConfluenceGroup `json:"groups,omitempty"`
	// ClosedPages counts the pages that stay closed because a subject could not be matched.
	ClosedPages int `json:"closed_pages"`
	// Properties counts the content properties by name, Links the links of the pages (D26, D29).
	Properties map[string]int  `json:"properties"`
	Links      ConfluenceLinks `json:"links"`
	// Macros counts every macro of the current texts by name, JiraSites the Jira sites they name
	// by server id (D29). Notes, above, are those that stayed a note.
	Macros    map[string]int `json:"macros"`
	JiraSites map[string]int `json:"jira_sites"`
	// Folders and Databases count the entries that came in as such; Plugins counts the rows of
	// content of apps, which are not in the backup in a form that can be read, by the technical
	// name of the app (D25).
	Folders   int            `json:"folders"`
	Databases int            `json:"databases"`
	Plugins   map[string]int `json:"plugins"`
	// Site is what a read from a site adds (spec 125, D26); a backup has none.
	Site *SiteReport `json:"site,omitempty"`
}

// StartConfluenceImport stores a space backup from Confluence and reads it for the report.
// It makes a new space with history and restrictions, so only an administrator may (D2).
func (s *Service) StartConfluenceImport(ctx context.Context, c identity.Caller, filename string, body io.Reader) (ImportRun, error) {
	if err := s.requireAdministrator(ctx, c); err != nil {
		return ImportRun{}, err
	}
	if !isAny(filename, ".zip") {
		return ImportRun{}, apperr.Invalid("Upload the space backup, which is a .zip file.")
	}
	run := ImportRun{ID: ids.New(), Kind: KindConfluence, State: importReading, Filename: filename, createdBy: c.UserID}
	return s.storeImport(ctx, c, run, JobKindImportRead, body)
}

// administers says whether the caller is an administrator now. Without a way to tell, nobody is.
func (s *Service) administers(ctx context.Context, c identity.Caller) (bool, error) {
	if s.isAdministrator == nil || c.UserID == uuid.Nil {
		return false, nil
	}
	return s.isAdministrator(ctx, c.UserID)
}

// requireAdministrator refuses everyone who is not an administrator now. The route says so too,
// and the credential's scope is checked there, as a module sees only the person.
func (s *Service) requireAdministrator(ctx context.Context, c identity.Caller) error {
	ok, err := s.administers(ctx, c)
	if err != nil {
		return err
	}
	if !ok {
		return apperr.Forbidden()
	}
	return nil
}

// CheckImportSize refuses an upload whose announced size is over the limit, before a byte of
// it is read (spec 119, behaviour 7). An upload that announces nothing is counted as it comes.
func (s *Service) CheckImportSize(ctx context.Context, announced int64) error {
	limits, err := s.Limits(ctx)
	if err != nil {
		return err
	}
	if announced > int64(limits.MaxImportMiB)*mebibyte {
		return apperr.TooLarge(fmt.Sprintf("The upload is larger than the limit of %d MiB.", limits.MaxImportMiB))
	}
	return nil
}

// openConfluence copies the upload to a temporary file and lists its entries. A zip that is
// not a CSV space backup is refused with a sentence that says what it seems to be.
func (s *Service) openConfluence(ctx context.Context, run ImportRun) (map[string]*zip.File, string, func(), error) {
	src, err := s.store.Open(ctx, run.objectKey)
	if err != nil {
		return nil, "", func() {}, err
	}
	defer func() { _ = src.Close() }()
	tmp, err := os.CreateTemp(s.tempDir, "import-*.zip")
	if err != nil {
		return nil, "", func() {}, err
	}
	done := func() { _ = tmp.Close(); _ = os.Remove(tmp.Name()) }
	size, err := io.Copy(tmp, src)
	if err != nil {
		done()
		return nil, "", func() {}, err
	}
	zr, err := ziplist.NewReader(tmp, size, maxConfluenceEntries)
	if err != nil {
		done()
		return nil, "", func() {}, zipRefusal(err, tooManyFilesInConfluence, notAZip)
	}
	files, err := filesOf(zr, maxConfluenceEntries)
	if err != nil {
		done()
		return nil, "", func() {}, err
	}
	format, root := confluenceLayout(files)
	switch format {
	case confluenceCSV:
		return files, root, done, nil
	case confluenceXML:
		done()
		return nil, "", func() {}, apperr.Invalid("This is an XML export from Confluence. This release reads the space backup in CSV form; the XML export follows later.")
	}
	done()
	return nil, "", func() {}, apperr.Invalid("This file is not a Confluence space backup in CSV form.")
}

// confluenceSource is the import's knowledge of a backup: its entries and their index.
type confluenceSource struct {
	x      *cfIndex
	done   func()
	budget *unpackBudget
}

func (s *Service) readConfluenceSource(ctx context.Context, run ImportRun) (confluenceSource, error) {
	maxUnpacked, err := s.maxUnpacked(ctx)
	if err != nil {
		return confluenceSource{done: func() {}}, err
	}
	if run.Source == SourceSite {
		return s.siteSource(ctx, run, maxUnpacked)
	}
	files, root, done, err := s.openConfluence(ctx, run)
	if err != nil {
		return confluenceSource{done: func() {}}, err
	}
	budget := &unpackBudget{left: maxUnpacked}
	x, err := readConfluenceIndex(files, root, budget, s.tempDir)
	if err != nil {
		done()
		return confluenceSource{done: func() {}}, err
	}
	return confluenceSource{x: x, budget: budget, done: func() { x.close(); done() }}, nil
}

func (s *Service) confluencePlanner(ctx context.Context, src confluenceSource, targets map[string]uuid.UUID, m ImportMapping, importer uuid.UUID) (*cfPlanner, error) {
	people, err := s.confluencePeople(ctx, m)
	if err != nil {
		return nil, err
	}
	groups, err := s.confirmedGroups(ctx, m)
	if err != nil {
		return nil, err
	}
	values, err := s.settings.Get(ctx)
	if err != nil {
		return nil, err
	}
	p := newPlanner(src.x, targets, people, groups, importer, s.instanceID, values.MaxUploadBytes())
	p.names, p.jiraSites = m.Names, m.JiraSites
	p.blocked = values.BlockedFileTypes
	return p, nil
}

// readConfluence makes the report of a backup. It runs the planner over every page, and
// writes nothing (EXC-033).
func (s *Service) readConfluence(ctx context.Context, j jobs.Job, run ImportRun) (any, error) {
	if isRecount(run) && run.State != importReading {
		// A job left over from a count that already ended: the report it would make is not wanted.
		return emptyResult(), nil
	}
	result := emptyResult()
	var err error
	if run.Source == SourceSite && !isRecount(run) {
		if err = s.fetchSite(ctx, j, run); err != nil {
			return s.siteReadStopped(ctx, j, run, result, err)
		}
	}
	if err = s.inspectConfluence(ctx, run, result); err != nil {
		return s.reportNotMade(ctx, j, run, result, err)
	}
	_, err = s.endImport(ctx, j, run, result, endsRead(importReady, nil))
	return withoutAccounts(result), err
}

// reportNotMade settles a read job whose report could not be made because of err.
func (s *Service) reportNotMade(ctx context.Context, j jobs.Job, run ImportRun, result *ImportResult, err error) (any, error) {
	if isRecount(run) {
		endErr := s.keepReport(ctx, j, run, err)
		return withoutAccounts(&run.Report), errors.Join(err, endErr)
	}
	// A stop of the worker or the limit of a job does not end a first read of a site: hours of reading
	// are in its snapshot, and the job that takes it up again goes straight to the report.
	if run.Source == SourceSite && ctx.Err() != nil {
		return withoutAccounts(result), err
	}
	// A first read that failed cannot be carried out, so its upload goes with its end: it is never
	// taken up again (D49).
	_, endErr := s.endImport(ctx, j, run, result, endsRead(importFailed, err).withoutUpload())
	return withoutAccounts(result), errors.Join(err, endErr)
}

// withoutAccounts is the result of a job: the report with its counts, but not the list of who
// the accounts of the backup are. That list belongs to the run, where only an administrator reads
// it, and not to the record of the job, which others may see and which stays longer (D21).
func withoutAccounts(result *ImportResult) *ImportResult {
	if result.Confluence == nil {
		return result
	}
	copied, report := *result, *result.Confluence
	report.forgetWho()
	copied.Confluence = &report
	return &copied
}

// forgetWho drops the lists that say who the accounts and the groups of a backup are, and keeps
// their counts (D21).
func (r *ConfluenceReport) forgetWho() { r.Accounts, r.Groups = nil, nil }

func (s *Service) inspectConfluence(ctx context.Context, run ImportRun, result *ImportResult) error {
	result.Kind = KindConfluence
	src, err := s.readConfluenceSource(ctx, run)
	defer src.done()
	if err != nil {
		return err
	}
	m, err := mappingOf(run)
	if err != nil {
		return err
	}
	p, err := s.confluencePlanner(ctx, src, map[string]uuid.UUID{}, m, run.createdBy)
	if err != nil {
		return err
	}
	if p.suggest, err = s.groupsByName(ctx); err != nil {
		return err
	}
	report := newConfluenceReport(src.x)
	depths := map[uuid.UUID]int{}
	for _, it := range src.x.pages {
		if err := ctx.Err(); err != nil {
			return err
		}
		plan, err := p.plan(it)
		if err != nil {
			return err
		}
		countPlan(result, report, plan, it)
		noteTree(result, depths, plan)
	}
	result.Total = len(src.x.pages)
	report.Authors = authorsOf(src.x)
	finishReport(result, report, p, src.x)
	return s.noteKeyTaken(ctx, report.Space.Key, result)
}

func newConfluenceReport(x *cfIndex) *ConfluenceReport {
	return &ConfluenceReport{Space: ImportSpace{Key: x.space.key, Name: x.space.name}, Notes: map[string]int{},
		Tables: x.tables, Statuses: x.statuses, OtherKinds: x.otherKinds, ParentGaps: x.parentGaps,
		Placeholders: x.placeholders, Unread: x.unread}
}

// countPlan adds what one page brings to the counts.
func countPlan(result *ImportResult, report *ConfluenceReport, plan cfPagePlan, it *cfItem) {
	result.Pages++
	if it.kind == cfPost {
		report.Posts++
	}
	result.Versions += len(plan.page.Versions)
	result.Files += len(plan.files)
	result.Comments += len(plan.comments)
	report.Labels += len(plan.labels)
	report.Restrictions += len(plan.restrictions)
}

// noteTree adds a page to the start of the tree the report shows.
func noteTree(result *ImportResult, depths map[uuid.UUID]int, plan cfPagePlan) {
	depth := 0
	if plan.page.ParentID != nil {
		depth = depths[*plan.page.ParentID] + 1
	}
	depths[plan.page.ID] = depth
	if len(result.Tree) < maxReportTree {
		result.Tree = append(result.Tree, ReportPage{Title: plan.page.Title, Depth: depth})
	}
}

// authorsOf counts the people who made pages, versions, comments or files.
func authorsOf(x *cfIndex) int { return authorsWith(x, map[string]bool{}) }

// authorsWith is authorsOf with the accounts in seen as well, which it adds the others to: those
// that a write of a site found beyond its index.
func authorsWith(x *cfIndex, seen map[string]bool) int {
	for _, it := range x.items {
		for _, key := range []string{it.creator, it.modifier} {
			if key != "" {
				seen[x.directory.accountOf(key)] = true
			}
		}
	}
	return len(seen)
}

// fillCounts puts what the planner and the index counted into the report.
func fillCounts(report *ConfluenceReport, p *cfPlanner, x *cfIndex) {
	report.Notes = p.counts.notes
	report.Accounts, report.People = p.accountReport()
	report.Groups = p.groupReport(&report.People)
	report.ClosedPages = p.counts.closedPages
	report.Properties, report.Links = x.extras.properties, x.extras.links
	report.Macros, report.JiraSites = p.counts.macros, p.counts.servers
	report.Folders, report.Databases, report.Plugins = x.folders, x.databases, x.plugins
}

// finishReport writes the warnings of a report. They hold counts, never text of the space.
func finishReport(result *ImportResult, report *ConfluenceReport, p *cfPlanner, x *cfIndex) {
	fillCounts(report, p, x)
	warn := func(n int, format string) {
		if n > 0 && len(result.Warnings) < maxWarnings {
			result.Warnings = append(result.Warnings, fmt.Sprintf(format, n))
		}
	}
	warn(p.counts.missingFiles, "%d files are not in the export, and stay out.")
	warn(p.counts.largeFiles, "%d files are larger than the upload limit, and stay out.")
	warn(p.counts.blockedFiles, blockedFilesWarning)
	warn(p.counts.droppedVersions, "%d old versions of pages with a very long history stay out.")
	warn(p.counts.badLabels, "%d labels have characters a label cannot have here, and stay out.")
	warn(p.counts.unmatched, "%d restrictions name someone who is not here: those pages are closed to you instead.")
	warn(p.counts.keptAsWords, "%d parts of pages could only be kept as words.")
	warn(p.counts.unreadBodies, "%d texts were not in the storage format, or broke off, and are kept as plain text.")
	warn(x.orphans, "%d pages have a parent that does not come along, and go to the top of the tree.")
	warn(x.placeholders, "%d items of another kind that hold pages come in as pages with a note.")
	warn(x.databases, "%d databases come in as pages that say so, because the rows of a database are not in the backup.")
	warn(sumOf(x.plugins), "%d items of apps are not in the backup in a form that can be read here, and are counted by app in the report.")
	warn(x.loops, "%d pages sit in a loop of parents, and go to the top of the tree.")
	warn(x.drafts, "%d drafts and deleted items stay out.")
	warn(x.oldFiles, "%d older versions of files stay out; each file comes in at its current version.")
	warn(x.undated, "%d items have a date that could not be read, and get the time of the import.")
	warn(x.extras.links.Missing, "%d links point to a page that does not come along.")
	warn(sumOf(p.counts.notes), "%d macros have no equal here, and come in as a note that names them.")
	warn(p.counts.macros["document-state"], "%d document-state macros come in as one line each: the state is not in the backup, and a page under a workflow shows its own.")
	for _, count := range x.tables {
		warn(count.Skipped, "%d rows of a table could not be read, and stay out.")
		warn(count.Over, "%d rows of a table are past the number of rows a table keeps, and stay out.")
		if count.Stopped && len(result.Warnings) < maxWarnings {
			result.Warnings = append(result.Warnings, "A table of this export could not be read to its end.")
		}
	}
	if x.site != nil {
		report.Site = siteReportOf(x.site)
		result.Warnings = append(result.Warnings, siteWarnings(x.site)...)
	}
	if _, everyone := p.spaceAccess(); everyone {
		result.Warnings = append(result.Warnings, "The space was open to everyone there. Here, that would mean other people, so it is not.")
	}
	result.Confluence = report
}

// noteKeyTaken warns when the key of the backup is in use here.
func (s *Service) noteKeyTaken(ctx context.Context, key string, result *ImportResult) error {
	if !spaces.ValidKey(key) {
		result.Warnings = append(result.Warnings, "The key of this space cannot be used here. Choose a new one.")
		return nil
	}
	free, err := spaces.KeyFreeIn(ctx, s.pool, key)
	if err != nil {
		return err
	}
	if !free {
		result.Warnings = append(result.Warnings, fmt.Sprintf("The key %s is in use here. Choose a new one.", key))
	}
	return nil
}

// runConfluence carries out an import, or goes on with one that stopped (D8).
func (s *Service) runConfluence(ctx context.Context, j jobs.Job, run ImportRun) (any, error) {
	result := emptyResult()
	// A job left over from before a stop, or one that comes late after another job took the run, has
	// nothing to do: only the job queued for the run last goes on with it (D49).
	if owns, err := s.ownsRun(ctx, j, run.ID, importRunning); err != nil || !owns {
		return result, err
	}
	err := s.writeConfluence(ctx, j, &run, result, time.Now())
	switch {
	case errors.Is(err, errHandedOver), errors.Is(err, errNotOwned):
		return result, nil
	case err == nil:
		_, endErr := s.endImport(ctx, j, run, result, endsCarryOut(importDone, nil).withoutUpload())
		return result, endErr
	}
	// The upload stays, so the import can go on from where it stopped (D8).
	_, endErr := s.endImport(ctx, j, run, result, endsCarryOut(importFailed, err))
	return result, errors.Join(err, endErr)
}

// errNotOwned says that another job has the run now (D49): the job that finds it ends nothing.
var errNotOwned = errors.New("exchange: another job has the import now")

func (s *Service) writeConfluence(ctx context.Context, j jobs.Job, run *ImportRun, result *ImportResult, started time.Time) error {
	result.Kind = KindConfluence
	// The report of the read of a site stays on the run while it is written: a write that stops takes a
	// new token from it, and shows it (spec 125, D50).
	if run.Source == SourceSite {
		// Without who the accounts are: the result is stored on the job as well, which may not hold
		// them (spec 119, D21).
		if read := run.Report.Confluence; read != nil {
			kept := *read
			kept.forgetWho()
			result.Confluence = &kept
		}
	}
	c := callerOf(run.createdBy, j)
	src, err := s.readConfluenceSource(ctx, *run)
	defer src.done()
	if err != nil {
		return err
	}
	// Before the space is made: a write that may not go on, for lack of a token or of the role, leaves
	// nothing behind.
	site, err := s.mayMakeSpace(ctx, j, *run, src.x)
	if err != nil {
		return siteWriteFailure(err)
	}
	p, spaceID, err := s.prepareConfluence(ctx, j, run, src)
	if err != nil {
		return err
	}
	done, err := s.pagesDone(ctx, run.ID)
	if err != nil {
		return err
	}
	report := newConfluenceReport(src.x)
	result.Total = len(src.x.pages)
	w := confluenceWriter{s: s, c: c, job: j, run: run, spaceID: spaceID, budget: src.budget, result: result, lastSaved: time.Now(), authors: map[string]bool{}, site: site}
	if err := w.pages(ctx, cfWork{planner: p, done: done, report: report, started: started}); err != nil {
		return siteWriteFailure(err)
	}
	report.Authors = authorsWith(src.x, w.authors)
	result.Warnings = []string{}
	finishReport(result, report, p, src.x)
	// The run holds the counts of the people, never who they are (D21).
	report.forgetWho()
	return w.finish(ctx, p)
}

// mayMakeSpace refuses a job of an import from Confluence whose person is no administrator any more.
// For a run of a site it also opens the connection that the write uses, which stands for the same check
// and for the token; it returns nil for a backup.
func (s *Service) mayMakeSpace(ctx context.Context, j jobs.Job, run ImportRun, x *cfIndex) (*siteWrite, error) {
	if run.Source != SourceSite {
		administers, err := s.administers(ctx, identity.Caller{UserID: run.createdBy})
		if err != nil {
			return nil, err
		}
		if !administers {
			return nil, apperr.Invalid(creatorGoneWriteReason)
		}
		return nil, nil
	}
	site, err := s.openSiteWrite(ctx, j, run, x)
	if err != nil {
		return nil, err
	}
	x.site.Written = true
	// D20: what stays behind is counted.
	if !site.olderFiles {
		x.oldFiles = olderVersionsOfFiles(x)
	}
	return site, nil
}

// olderVersionsOfFiles counts the versions that the files of an index had before their current one.
func olderVersionsOfFiles(x *cfIndex) int {
	n := 0
	for _, files := range x.files {
		for _, f := range files {
			n += max(f.version-1, 0)
		}
	}
	return n
}

// prepareConfluence makes the space, or finds it again for a run that goes on, and the planner.
func (s *Service) prepareConfluence(ctx context.Context, j jobs.Job, run *ImportRun, src confluenceSource) (*cfPlanner, uuid.UUID, error) {
	m, err := mappingOf(*run)
	if err != nil {
		return nil, uuid.Nil, err
	}
	targets, spaceID, err := s.confluenceSpace(ctx, j, run, src.x, m)
	if err != nil {
		return nil, uuid.Nil, err
	}
	p, err := s.confluencePlanner(ctx, src, targets, m, run.createdBy)
	if err != nil {
		return nil, uuid.Nil, err
	}
	p.archivedAt = run.CreatedAt
	return p, spaceID, nil
}

// cfWork is what the pages of one job are written with.
type cfWork struct {
	planner *cfPlanner
	// done are the pages written already, each with its tally if it was written from a site.
	done    map[uuid.UUID]*pageTally
	report  *ConfluenceReport
	started time.Time
}

// pages writes every page not yet done, and hands the rest over to a fresh job when this one
// has worked long enough.
func (w *confluenceWriter) pages(ctx context.Context, work cfWork) error {
	written := 0
	for _, it := range work.planner.x.pages {
		if err := ctx.Err(); err != nil {
			return err
		}
		if tally, done := work.done[work.planner.target(cfPage, it.id)]; done {
			if err := w.countDone(work, it, tally); err != nil {
				return err
			}
			w.result.Done++
			continue
		}
		// Each job writes at least one page, so handing over always makes progress.
		if written > 0 && time.Since(work.started) > w.s.handOverAfter {
			return w.handOver(ctx)
		}
		if err := w.write(ctx, work, it); err != nil {
			return fmt.Errorf("exchange: import page %d: %w", it.id, err)
		}
		written++
		w.result.Done++
		w.saveProgress(ctx)
	}
	return nil
}

// countDone counts a page written by an earlier job, so the report of a run that went on is the same
// as that of a run in one go. A page of a site is not planned again: what it was planned from was
// fetched for it alone, so its tally is counted instead.
func (w *confluenceWriter) countDone(work cfWork, it *cfItem, tally *pageTally) error {
	if w.site != nil {
		if tally == nil {
			return errors.New("exchange: a page written from a site has no tally")
		}
		work.planner.replay(tally)
		w.addAuthors(tally)
		tally.count(w.result, work.report, it)
		return nil
	}
	plan, err := work.planner.plan(it)
	if err != nil {
		return err
	}
	countPlan(w.result, work.report, plan, it)
	return nil
}

func (w *confluenceWriter) addAuthors(t *pageTally) {
	for _, account := range t.Authors {
		w.authors[account] = true
	}
}

// write plans one page, with what the site holds of it beyond its snapshot, and writes it.
func (w *confluenceWriter) write(ctx context.Context, work cfWork, it *cfItem) error {
	if w.site == nil {
		plan, err := work.planner.plan(it)
		if err != nil {
			return err
		}
		if err := w.page(ctx, plan, nil, nil); err != nil {
			return err
		}
		countPlan(w.result, work.report, plan, it)
		return nil
	}
	before := totalsOf(work.planner.x.site)
	w.site.handOverAt = work.started.Add(w.s.handOverAfter)
	drop, err := w.site.prepare(ctx, it)
	if errors.Is(err, errPageLater) {
		return errors.Join(drop(), w.handOver(ctx))
	}
	if err != nil {
		return errors.Join(err, drop())
	}
	plan, tally, err := work.planner.planSite(it, before)
	if err != nil {
		return errors.Join(err, drop())
	}
	taken := w.site.attach(work.planner, &plan)
	sources, targets := replySources(work.planner, it)
	if err := w.page(ctx, plan, tally, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO import_sources (run_id, source, target_id) SELECT $1, unnest($2::text[]), unnest($3::uuid[])
			ON CONFLICT DO NOTHING`, w.run.ID, sources, targets); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE import_staged_files SET consumed = true WHERE run_id = $1 AND source = ANY($2)`, w.run.ID, taken)
		return err
	}); err != nil {
		return errors.Join(err, drop())
	}
	w.addAuthors(tally)
	tally.count(w.result, work.report, it)
	return drop()
}

// pagesDone lists the pages a run has written: each is logged in the transaction of its page, with
// its tally if it was written from a site.
func (s *Service) pagesDone(ctx context.Context, runID uuid.UUID) (map[uuid.UUID]*pageTally, error) {
	rows, err := s.pool.Query(ctx, `SELECT page_id, tally FROM import_items WHERE run_id = $1`, runID)
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID]*pageTally{}
	var id uuid.UUID
	var raw []byte
	_, err = pgx.ForEachRow(rows, []any{&id, &raw}, func() error {
		var tally *pageTally
		if raw != nil {
			if err := json.Unmarshal(raw, &tally); err != nil {
				return fmt.Errorf("exchange: read the tally of a page: %w", err)
			}
		}
		out[id] = tally
		return nil
	})
	return out, err
}

// confluenceSpace makes the space and gives every page, comment and file its id here, once.
// A run that goes on reads both back (D8).
func (s *Service) confluenceSpace(ctx context.Context, j jobs.Job, run *ImportRun, x *cfIndex, m ImportMapping) (map[string]uuid.UUID, uuid.UUID, error) {
	if run.SpaceID != nil {
		targets, err := s.loadTargets(ctx, run.ID)
		return targets, *run.SpaceID, err
	}
	key := firstOf(strings.TrimSpace(m.SpaceKey), x.space.key)
	if !spaces.ValidKey(key) {
		return nil, uuid.Nil, apperr.Invalid("A key has 2 to 32 letters, digits, dashes or underscores. Choose a new one.")
	}
	name := strings.TrimSpace(plaintext.WithoutDirectionMarks(firstOf(x.space.name, key)))
	if r := []rune(name); len(r) > maxSpaceNameRunes {
		name = string(r[:maxSpaceNameRunes])
	}
	sources, targets := newTargets(x)
	space := cfNewSpace{id: ids.New(), key: key, name: name, sources: sources, targets: targetList(sources, targets)}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// Only the job that owns the run makes its space: one that came late makes none (D49).
		if err := s.requireRunning(ctx, tx, j, run.ID, forWrite); err != nil {
			return err
		}
		return s.insertConfluenceSpace(ctx, tx, callerOf(run.createdBy, j), run.ID, space)
	})
	if isUniqueViolation(err) {
		return nil, uuid.Nil, apperr.Conflict("key_taken", "This key is already in use.")
	}
	if err != nil {
		return nil, uuid.Nil, err
	}
	run.SpaceID = &space.id
	return targets, space.id, nil
}

// cfNewSpace is the space an import makes, and the ids here of the rows of the backup.
type cfNewSpace struct {
	id        uuid.UUID
	key, name string
	sources   []string
	targets   []uuid.UUID
}

func (s *Service) insertConfluenceSpace(ctx context.Context, tx pgx.Tx, c identity.Caller, runID uuid.UUID, space cfNewSpace) error {
	free, err := spaces.KeyFreeIn(ctx, tx, space.key)
	if err != nil {
		return err
	}
	if !free {
		return apperr.Conflict("key_taken", "This key is already in use.")
	}
	if _, err := tx.Exec(ctx, `INSERT INTO spaces (id, origin_instance_id, key, name, description, icon, status, created_by)
		VALUES ($1, $2, $3, $4, '', '', 'active', $5)`, space.id, s.instanceID, space.key, space.name, c.UserID); err != nil {
		return err
	}
	// The space is the importer's alone while pages come in (D13).
	if err := permissions.ApplyTemplateTx(ctx, tx, space.id, permissions.Subject{Type: permissions.SubjectUser, ID: c.UserID}, permissions.TemplateSpaceAdmin); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO import_sources (run_id, source, target_id) SELECT $1, unnest($2::text[]), unnest($3::uuid[])`,
		runID, space.sources, space.targets); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE import_runs SET space_id = $2 WHERE id = $1`, runID, space.id); err != nil {
		return err
	}
	if _, err := audit.Record(ctx, tx, c.Event("space.imported", "space", space.id.String(), space.id.String(),
		map[string]any{"import": runID, "format": KindConfluence, "imported_history": true})); err != nil {
		return err
	}
	_, err = outbox.Enqueue(ctx, tx, "space.imported", map[string]any{"space_id": space.id, "import_id": runID})
	return err
}

// newTargets gives every page, comment and file of a backup a new id, in a stable order.
func newTargets(x *cfIndex) ([]string, map[string]uuid.UUID) {
	targets := map[string]uuid.UUID{}
	for _, it := range x.pages {
		targets[sourceKey(cfPage, it.id)] = ids.New()
		for _, c := range x.comments[it.id] {
			targets[sourceKey(cfComment, c.id)] = ids.New()
		}
		for _, f := range x.files[it.id] {
			targets[sourceKey(cfFile, f.id)] = ids.New()
		}
	}
	sources := make([]string, 0, len(targets))
	for key := range targets {
		sources = append(sources, key)
	}
	sort.Strings(sources)
	return sources, targets
}

func targetList(sources []string, targets map[string]uuid.UUID) []uuid.UUID {
	out := make([]uuid.UUID, len(sources))
	for i, key := range sources {
		out[i] = targets[key]
	}
	return out
}

func (s *Service) loadTargets(ctx context.Context, runID uuid.UUID) (map[string]uuid.UUID, error) {
	rows, err := s.pool.Query(ctx, `SELECT source, target_id FROM import_sources WHERE run_id = $1`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]uuid.UUID{}
	for rows.Next() {
		var source string
		var id uuid.UUID
		if err := rows.Scan(&source, &id); err != nil {
			return nil, err
		}
		out[source] = id
	}
	return out, rows.Err()
}

// confluenceWriter writes the pages of one run.
type confluenceWriter struct {
	s *Service
	c identity.Caller
	// job is the job that writes, which must own the run for every write (D49).
	job       jobs.Job
	run       *ImportRun
	spaceID   uuid.UUID
	budget    *unpackBudget
	result    *ImportResult
	lastSaved time.Time
	// site is the write of a space read from a site, and nil for a backup. authors are the accounts
	// found beyond its index.
	site    *siteWrite
	authors map[string]bool
}

// page writes one page with its versions, files, labels, restrictions and comments in one
// transaction, and logs it as done in the same transaction (D8). A file that is refused, such
// as one past the upload limit, stays out; anything else fails the page.
func (w *confluenceWriter) page(ctx context.Context, plan cfPagePlan, tally *pageTally, more func(pgx.Tx) error) error {
	// Before the transaction, so a yield holds no connection.
	if err := w.s.pacer.Yield(ctx); err != nil {
		return err
	}
	var stored []string
	err := pgx.BeginFunc(ctx, w.s.pool, func(tx pgx.Tx) error {
		if err := w.holdRun(ctx, tx); err != nil {
			return err
		}
		if err := w.s.pages.InsertImported(ctx, tx, w.spaceID, plan.page); err != nil {
			return err
		}
		for _, f := range plan.files {
			key, err := w.file(ctx, tx, plan, f)
			if key != "" {
				stored = append(stored, key)
			}
			if err != nil {
				return err
			}
		}
		if err := w.around(ctx, tx, plan); err != nil {
			return err
		}
		return w.logPage(ctx, tx, plan, tally, more)
	})
	if err != nil {
		w.forget(ctx, stored)
	}
	return err
}

// holdRun takes a shared lock on the run in the transaction of a page, if the writer's job still owns
// it under its claim and it is running, and answers errNotOwned otherwise. Whatever hands the run to
// another job changes its row, so it waits for the page, and a page that waited for such a change sees
// it and writes nothing: a job that came late never writes a page beside the job that has the run
// (D49). The space is held first, as its purge takes the space before the run, so the two never wait in
// a circle.
func (w *confluenceWriter) holdRun(ctx context.Context, tx pgx.Tx) error {
	if err := spaces.HoldKey(ctx, tx, w.spaceID); err != nil {
		return err
	}
	return w.s.requireRunning(ctx, tx, w.job, w.run.ID, forShare)
}

// requireRunning locks a run in tx with mode and answers errNotOwned unless it is running, job j owns
// it, and j still runs under the claim that started it. The tests come in statements after the lock,
// so they see what a transaction that held the run committed (D49). A run whose job was failed and
// claimed again, or failed for good, still names the job, so only the claim tells that the job is no
// longer the one that may write.
func (s *Service) requireRunning(ctx context.Context, tx pgx.Tx, j jobs.Job, runID uuid.UUID, mode string) error {
	return s.requireOwned(ctx, tx, j, runID, importRunning, mode)
}

// requireOwned is requireRunning for a run in any state: a read of a site writes while its run is being
// read.
func (s *Service) requireOwned(ctx context.Context, tx pgx.Tx, j jobs.Job, runID uuid.UUID, state string, mode string) error {
	locked, err := lockRun(ctx, tx, runID, mode)
	if err != nil {
		return err
	}
	if !locked {
		return errNotOwned
	}
	var owned bool
	err = tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM import_runs WHERE id = $1 AND state = $2 AND `+ownedBy("$3")+`)`,
		runID, state, j.ID).Scan(&owned)
	if err != nil {
		return err
	}
	if !owned {
		return errNotOwned
	}
	claimed, err := s.jobs.Claimed(ctx, tx, j)
	if err != nil {
		return err
	}
	if !claimed {
		return errNotOwned
	}
	return nil
}

// around writes the labels, restrictions and comments of a page.
func (w *confluenceWriter) around(ctx context.Context, tx pgx.Tx, plan cfPagePlan) error {
	for _, label := range plan.labels {
		if _, err := tx.Exec(ctx, `INSERT INTO page_labels (page_id, label, created_by) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`,
			plan.page.ID, label, w.c.UserID); err != nil {
			return err
		}
	}
	for _, r := range plan.restrictions {
		if _, err := tx.Exec(ctx, `INSERT INTO page_restrictions (page_id, kind, subject_type, subject_id) VALUES ($1, $2, $3, $4)
			ON CONFLICT DO NOTHING`, plan.page.ID, r.kind, r.subjectType, r.subject); err != nil {
			return err
		}
	}
	for _, cm := range plan.comments {
		if _, err := tx.Exec(ctx, `INSERT INTO comments (id, origin_instance_id, space_id, page_id, parent_id, author_id, body, status, editors_only, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, 'open', false, $8)`, cm.id, w.s.instanceID, w.spaceID, plan.page.ID, cm.parent,
			cm.author, cm.body, cm.created); err != nil {
			return err
		}
	}
	return nil
}

// forget queues the stored files of a page that rolled back, which belong to nothing now, for
// removal. When that fails it is logged, so the page itself still fails with its own error.
func (w *confluenceWriter) forget(ctx context.Context, stored []string) {
	if err := storage.QueueRolledBack(ctx, w.s.pool, stored); err != nil {
		w.s.log.Error("queueing the files of a failed page for removal failed", "error", err, "import", w.run.ID)
	}
}

// logPage does what else a page writes in its transaction, and logs it as done, with its tally if it
// was written from a site.
func (w *confluenceWriter) logPage(ctx context.Context, tx pgx.Tx, plan cfPagePlan, tally *pageTally, more func(pgx.Tx) error) error {
	if more != nil {
		if err := more(tx); err != nil {
			return err
		}
	}
	var counted []byte
	if tally != nil {
		var err error
		if counted, err = json.Marshal(tally); err != nil {
			return err
		}
	}
	_, err := tx.Exec(ctx, `INSERT INTO import_items (run_id, page_id, source, version, tally) VALUES ($1, $2, $3, $4, $5)`,
		w.run.ID, plan.page.ID, sourceKey(cfPage, plan.source), len(plan.page.Versions), counted)
	return err
}

// file stores one file of a page. Its bytes count against what the archive may unpack to.
func (w *confluenceWriter) file(ctx context.Context, tx pgx.Tx, plan cfPagePlan, f cfFilePlan) (string, error) {
	file := attachments.ImportedFile{ID: f.id, Origin: w.s.instanceID, SpaceID: w.spaceID,
		PageID: plan.page.ID, Filename: f.name, Author: f.author}
	if w.site != nil {
		// The objects are stored already, and stay staged when the page is rolled back.
		return "", w.s.attachments.RecordImported(ctx, tx, file, f.versions)
	}
	rc, err := f.entry.Open()
	if err != nil {
		return "", apperr.Invalid("A file of this export cannot be read.")
	}
	defer func() { _ = rc.Close() }()
	key, err := w.s.attachments.AddImported(ctx, tx, file, &countedReader{r: rc, budget: w.budget})
	if w.budget.left < 0 {
		return key, tooMuchUnpacked()
	}
	// The planner leaves these out and counts them; the settings may have changed since.
	if errors.Is(err, attachments.ErrImportBlocked) {
		return "", nil
	}
	return key, err
}

// saveProgress writes how far the run is, at most every two seconds.
func (w *confluenceWriter) saveProgress(ctx context.Context) {
	if time.Since(w.lastSaved) < progressEvery {
		return
	}
	w.lastSaved = time.Now()
	raw, err := json.Marshal(w.result)
	if err != nil {
		w.s.log.Error("saving the progress of an import failed", "error", err, "import", w.run.ID)
		return
	}
	// Progress is shown, not relied on: a failed write only delays what the screen shows. A job that no
	// longer owns the run, or a run that ended meanwhile, such as one settled with its reason, gets none
	// (D49); the job finds out at its next page.
	err = pgx.BeginFunc(ctx, w.s.pool, func(tx pgx.Tx) error {
		if err := w.s.requireRunning(ctx, tx, w.job, w.run.ID, forWrite); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE import_runs SET report = $2 WHERE id = $1`, w.run.ID, raw)
		return err
	})
	if err != nil && !errors.Is(err, errNotOwned) {
		w.s.log.Error("saving the progress of an import failed", "error", err, "import", w.run.ID)
	}
}

// handOver saves the progress and queues a fresh job for the rest, in one transaction, and names that
// job as the one that may write the run now (D49). Only the job that owns the run, under the claim it
// started with, hands it over: one that came late answers errNotOwned and queues nothing.
func (w *confluenceWriter) handOver(ctx context.Context) error {
	raw, err := json.Marshal(w.result)
	if err != nil {
		return err
	}
	err = pgx.BeginFunc(ctx, w.s.pool, func(tx pgx.Tx) error {
		held, err := w.s.jobs.Holds(ctx, tx, w.job)
		if err != nil {
			return err
		}
		if !held {
			return errNotOwned
		}
		if _, err := lockRun(ctx, tx, w.run.ID, forWrite); err != nil {
			return err
		}
		next, err := w.s.jobs.EnqueueFor(ctx, tx, carryOutKind(*w.run), importPayload{RunID: w.run.ID}, w.c)
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE import_runs SET report = $2, job_id = $3 WHERE id = $1 AND state = $4 AND `+ownedBy("$5"),
			w.run.ID, raw, next, importRunning, w.job.ID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errNotOwned
		}
		return nil
	})
	if err != nil {
		return err
	}
	return errHandedOver
}

// finish gives the space its home page and opens it to whom the backup names, last (D13), only while
// the writer's job owns the run under its claim (D49).
func (w *confluenceWriter) finish(ctx context.Context, p *cfPlanner) error {
	access, _ := p.spaceAccess()
	return pgx.BeginFunc(ctx, w.s.pool, func(tx pgx.Tx) error {
		if err := w.holdRun(ctx, tx); err != nil {
			return err
		}
		// A folder cannot be the home page of a space, so a space whose home is a folder has none.
		if home := p.x.space.home; home != 0 && p.x.items[home] != nil && p.x.items[home].kind != cfFolder {
			if id, ok := p.targets[sourceKey(cfPage, home)]; ok {
				if _, err := tx.Exec(ctx, `UPDATE spaces SET home_page_id = $2 WHERE id = $1
					AND EXISTS (SELECT 1 FROM pages WHERE id = $2)`, w.spaceID, id); err != nil {
					return err
				}
			}
		}
		for _, a := range access {
			if err := permissions.ApplyTemplateTx(ctx, tx, w.spaceID, a.subject, a.template); err != nil {
				return err
			}
		}
		return nil
	})
}
