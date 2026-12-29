// SPDX-License-Identifier: Apache-2.0

package exchange

// The files of a page of a site (spec 125, D20). Each is downloaded before the transaction of its
// page and kept in import_staged_files: a row is committed before the object is stored, so that no
// object is ever unknown. A job that hands over, or is stopped, in the middle of a page leaves what
// it downloaded for the next one. The page takes the files up in its transaction. What no page took
// up is queued for removal once the run lost its snapshot.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/attachments"
	"github.com/kenwerk/kenwerk/internal/confluenceapi"
	"github.com/kenwerk/kenwerk/internal/outward"
	"github.com/kenwerk/kenwerk/internal/storage"
)

const (
	// maxFileAttempts is how often a download that a stopped worker cut off is begun.
	maxFileAttempts = 2
	// downloadCheckEvery is how often a download that goes on asks whether it is still wanted, so
	// that removing the connection stops it.
	downloadCheckEvery = 2 * time.Second

	tooMuchFilesReason = "The files of this space are larger than an import takes."
)

// errPageLater says that a job has worked long enough in the middle of the files of a page, which
// the next job goes on with.
var errPageLater = errors.New("exchange: the page is finished by a new job")

// blockedFilesWarning counts the files that the blocked file types of the settings keep out.
const blockedFilesWarning = "%d files are of a type that is not allowed here, and stay out."

// errFileLeftOut says that one file, or one version of it, stays out.
var errFileLeftOut = errors.New("exchange: a file stays out")

// stagedVersion is one downloaded version of a file, with the account that made it.
type stagedVersion struct {
	attachments.StoredFile
	source string
	author string
}

// fileNumber is one version of a file to download.
type fileNumber struct {
	number int
	author string
}

// files downloads what of the files of a page is not downloaded yet, and takes out of the index
// those that stay out, so that no text links to them.
func (w *siteWrite) files(ctx context.Context, it *cfItem) error {
	var kept []*cfItem
	for _, f := range w.x.files[it.id] {
		size, present := w.x.fileSize(f)
		if !present || !withinLimit(size, w.maxUpload) {
			// The planner counts these, and asks for none of them.
			kept = append(kept, f)
			continue
		}
		staged, err := w.fileWithHistory(ctx, it, f)
		if errors.Is(err, errFileLeftOut) {
			w.x.site.FilesFailed++
			continue
		}
		if errors.Is(err, attachments.ErrImportBlocked) {
			w.x.site.FilesBlocked++
			continue
		}
		if err != nil {
			return err
		}
		w.staged[f.id] = staged
		kept = append(kept, f)
	}
	w.x.files[it.id] = kept
	return nil
}

// attach gives the files of a plan their downloaded versions, and returns the sources of those,
// which the transaction of the page marks as taken up.
func (w *siteWrite) attach(p *cfPlanner, plan *cfPagePlan) []string {
	var taken []string
	for i := range plan.files {
		for _, v := range w.staged[plan.files[i].source] {
			stored := v.StoredFile
			stored.Author = p.author(v.author)
			plan.files[i].versions = append(plan.files[i].versions, stored)
			taken = append(taken, v.source)
		}
	}
	return taken
}

// fileWithHistory downloads the current version of a file, and the older ones if they were asked
// for, the oldest first.
func (w *siteWrite) fileWithHistory(ctx context.Context, page, f *cfItem) ([]stagedVersion, error) {
	numbers := []fileNumber{{number: f.version, author: f.creator}}
	if w.olderFiles {
		older, err := w.olderNumbers(ctx, f)
		if err != nil {
			return nil, err
		}
		numbers = append(older, numbers...)
	}
	var out []stagedVersion
	for _, n := range numbers {
		staged, err := w.download(ctx, page, f, n)
		// An older version that stays out does not take the file with it.
		if errors.Is(err, errFileLeftOut) && n.number != f.version {
			w.x.site.FileVersionsUnread++
			continue
		}
		if errors.Is(err, attachments.ErrImportBlocked) && n.number != f.version {
			w.x.site.FilesBlocked++
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, staged)
	}
	return out, nil
}

// olderNumbers lists the versions of a file before its current one.
func (w *siteWrite) olderNumbers(ctx context.Context, f *cfItem) ([]fileNumber, error) {
	var out []fileNumber
	path := confluenceapi.V2 + "/attachments/" + filePrefix + idText(f.id) + "/versions"
	err := w.client.Each(ctx, confluenceapi.CallFileVersions, path, nil, "", func(items []json.RawMessage, _ string) error {
		for _, raw := range items {
			var v confluenceapi.Version
			if json.Unmarshal(raw, &v) != nil {
				w.x.site.Unusable[confluenceapi.CallFileVersions.Kind]++
				continue
			}
			if v.Number < 1 || v.Number >= f.version {
				continue
			}
			if len(out) >= maxPerItem {
				w.x.site.OverLimit++
				continue
			}
			w.x.noteAccounts(v.AuthorID)
			out = append(out, fileNumber{number: v.Number, author: w.x.intern(v.AuthorID)})
		}
		return nil
	})
	if err != nil {
		if !ofItem(err) {
			return nil, err
		}
		w.x.site.FileVersionsUnread++
		return nil, nil
	}
	slices.SortFunc(out, func(a, b fileNumber) int { return a.number - b.number })
	return slices.CompactFunc(out, func(a, b fileNumber) bool { return a.number == b.number }), nil
}

// download is one version of a file, from the staged files or from the site.
func (w *siteWrite) download(ctx context.Context, page, f *cfItem, n fileNumber) (stagedVersion, error) {
	source := fmt.Sprintf("%s:%d", sourceKey(cfFile, f.id), n.number)
	out := stagedVersion{source: source, author: n.author}
	var attempts int
	var ready bool
	err := w.s.pool.QueryRow(ctx, `SELECT object_key, sha256, size, content_type, ready, attempts FROM import_staged_files
		WHERE run_id = $1 AND source = $2`, w.run.ID, source).Scan(&out.Key, &out.SHA256, &out.Size, &out.ContentType, &ready, &attempts)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return out, err
	}
	if ready {
		return out, nil
	}
	if attempts >= maxFileAttempts {
		return out, errFileLeftOut
	}
	// Between two files the job may hand the rest of the page on, once it has got further.
	if w.downloaded > 0 && time.Now().After(w.handOverAt) {
		return out, errPageLater
	}
	if err := w.stillWanted(ctx); err != nil {
		return out, err
	}
	out.Key = attachments.NewImportKey()
	if err := w.stage(ctx, source, out.Key); err != nil {
		return out, err
	}
	stored, err := w.fetch(ctx, page, f, n.number, out.Key)
	if err != nil {
		return out, w.cutShort(ctx, source, out.Key, err)
	}
	out.StoredFile = stored
	w.downloaded++
	return out, w.staging(ctx, source, stored)
}

// cutShort records that a download did not come to its end because of cause, which it returns.
func (w *siteWrite) cutShort(ctx context.Context, source, key string, cause error) error {
	// A file that takes longer than a job may keeps its row, and with it the count of the tries:
	// otherwise it would be begun again for ever.
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return cause
	}
	// The stop of a download is recorded also when the context of the job is over.
	cleaning, cancel := context.WithTimeout(context.WithoutCancel(ctx), finishTimeout)
	defer cancel()
	return errors.Join(cause, w.unstage(cleaning, source, key))
}

// staging marks the download of a version as done, if the row is still that of this download.
// Another job that took the run over has put its own key there (spec 119, D49).
func (w *siteWrite) staging(ctx context.Context, source string, stored attachments.StoredFile) error {
	tag, err := w.s.pool.Exec(ctx, `UPDATE import_staged_files SET ready = true, sha256 = $4, size = $5, content_type = $6
		WHERE run_id = $1 AND source = $2 AND object_key = $3`, w.run.ID, source, stored.Key, stored.SHA256, stored.Size, stored.ContentType)
	if err != nil || tag.RowsAffected() > 0 {
		return err
	}
	// The other job queued this key when it took the row, maybe before the object was there.
	err = pgx.BeginFunc(ctx, w.s.pool, func(tx pgx.Tx) error { return storage.QueueDeletion(ctx, tx, stored.Key) })
	return errors.Join(errNotOwned, err)
}

// stage records the key a download goes to, before anything is stored under it. An object that a
// job before left unfinished is queued for removal.
func (w *siteWrite) stage(ctx context.Context, source, key string) error {
	return pgx.BeginFunc(ctx, w.s.pool, func(tx pgx.Tx) error {
		if err := w.s.requireRunning(ctx, tx, w.job, w.run.ID, forShare); err != nil {
			return err
		}
		var total int64
		if err := tx.QueryRow(ctx, `SELECT COALESCE(sum(size), 0) FROM import_staged_files WHERE run_id = $1`, w.run.ID).Scan(&total); err != nil {
			return err
		}
		if total >= w.maxBytes {
			return apperr.TooLarge(tooMuchFilesReason)
		}
		var before string
		err := tx.QueryRow(ctx, `SELECT object_key FROM import_staged_files WHERE run_id = $1 AND source = $2 FOR UPDATE`, w.run.ID, source).Scan(&before)
		if errors.Is(err, pgx.ErrNoRows) {
			_, err = tx.Exec(ctx, `INSERT INTO import_staged_files (run_id, source, object_key) VALUES ($1, $2, $3)`, w.run.ID, source, key)
			return err
		}
		if err != nil {
			return err
		}
		if err := storage.QueueDeletion(ctx, tx, before); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE import_staged_files SET object_key = $3, attempts = attempts + 1 WHERE run_id = $1 AND source = $2`,
			w.run.ID, source, key)
		return err
	})
}

// unstage drops the row of a download that did not come to its end, and queues its object.
func (w *siteWrite) unstage(ctx context.Context, source, own string) error {
	return pgx.BeginFunc(ctx, w.s.pool, func(tx pgx.Tx) error {
		var key string
		err := tx.QueryRow(ctx, `DELETE FROM import_staged_files WHERE run_id = $1 AND source = $2 AND object_key = $3 AND NOT ready
			RETURNING object_key`, w.run.ID, source, own).Scan(&key)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		return storage.QueueDeletion(ctx, tx, key)
	})
}

// fetch streams one version of a file from the site into the storage.
func (w *siteWrite) fetch(ctx context.Context, page, f *cfItem, number int, key string) (attachments.StoredFile, error) {
	path := confluenceapi.V1 + "/content/" + idText(page.id) + "/child/attachment/" + filePrefix + idText(f.id) + "/download"
	body, err := w.client.Download(ctx, confluenceapi.CallDownload, path, url.Values{"version": {strconv.Itoa(number)}}, w.maxUpload)
	if err != nil {
		return attachments.StoredFile{}, refused(err)
	}
	defer func() { _ = body.Close() }()
	watched := &wantedReader{r: body, wanted: func() error { return w.stillWanted(ctx) }, checked: time.Now()}
	stored, err := w.s.attachments.StoreImported(ctx, w.s.pool, f.title, key, watched)
	err = downloadEnd(ctx, watched, err)
	if err == nil && number == f.version && !w.asListed(f, stored.Size) {
		// The current version has the size the site listed, or it is not that file: a download cut
		// short, or a page of an error. The site lists no size for older versions.
		return stored, errFileLeftOut
	}
	return stored, err
}

// downloadEnd says what the end of a download means: err is that of storing what came.
func downloadEnd(ctx context.Context, watched *wantedReader, err error) error {
	switch {
	case watched.stopped != nil:
		return watched.stopped
	// A file that turns out larger than a file may be stays out, also when the site did not say.
	case errors.Is(watched.broken, outward.ErrBodyTooLarge):
		return errFileLeftOut
	// Too many files in a row broke off: the write stops, and can go on later.
	case watched.broken != nil && !ofItem(watched.broken):
		return watched.broken
	// The site sent less, or more, than a file may be: that file stays out, and the write goes on.
	case watched.broken != nil, isTooLarge(err):
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errFileLeftOut
	}
	return err
}

// asListed says whether a download is as large as the site listed the file. A size of nought may be
// one that was not listed.
func (w *siteWrite) asListed(f *cfItem, size int64) bool {
	listed, _ := w.x.fileSize(f)
	return listed == 0 || uint64(max(size, 0)) == listed
}

// refused says what a download that did not start means. A file the site does not give stays out,
// however many there are: a token without the scope is refused by the site with a 403, which the
// client stops at.
func refused(err error) error {
	if !ofItem(err) {
		return err
	}
	return errFileLeftOut
}

func isTooLarge(err error) bool {
	a, ok := apperr.As(err)
	return ok && a.Kind == apperr.KindTooLarge
}

// wantedReader reads a download, and stops it when it is wanted no more.
type wantedReader struct {
	r       io.Reader
	wanted  func() error
	checked time.Time
	// stopped is why the download was stopped on this side, broken the error the site's end gave.
	stopped, broken error
}

func (r *wantedReader) Read(p []byte) (int, error) {
	if time.Since(r.checked) >= downloadCheckEvery {
		r.checked = time.Now()
		if err := r.wanted(); err != nil {
			r.stopped = err
			return 0, err
		}
	}
	n, err := r.r.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		r.broken = err
	}
	return n, err
}

// sweepStagedFiles forgets the staged files of the runs that have no snapshot any more, which can
// go on no longer, and queues the removal of those that no page took up.
func (s *Service) sweepStagedFiles(ctx context.Context) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `DELETE FROM import_staged_files f
			WHERE NOT EXISTS (SELECT 1 FROM import_runs r WHERE r.id = f.run_id AND r.object_key <> '')
			RETURNING object_key, consumed`)
		if err != nil {
			return err
		}
		var unused []string
		var key string
		var consumed bool
		if _, err := pgx.ForEachRow(rows, []any{&key, &consumed}, func() error {
			if !consumed {
				unused = append(unused, key)
			}
			return nil
		}); err != nil {
			return err
		}
		for _, key := range unused {
			if err := storage.QueueDeletion(ctx, tx, key); err != nil {
				return err
			}
		}
		return nil
	})
}
