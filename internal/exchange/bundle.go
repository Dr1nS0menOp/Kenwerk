// SPDX-License-Identifier: Apache-2.0

package exchange

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/attachments"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/comments"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/jobs"
	"github.com/kenwerk/kenwerk/internal/outbox"
	"github.com/kenwerk/kenwerk/internal/pages"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/signature"
)

// JobKindBundle is the background job that writes a bundle.
const JobKindBundle = "bundle_export"

const (
	bundleFormat = "kenwerk-bundle"
	// bundleVersion 10 is signed with SLH-DSA (spec 112, D12); version 9 holds template.propose, which spec 074 split off page.create; version 8
	// carries the record of document control and the version readers see of
	// each page (spec 064, DOC-532); version 7 holds space.release, which spec 073 split off
	// space.administer; version 6 space.workflows and page.workflow, which spec 064 split off
	// space.administer and page.edit; version 5 database.edit, which spec 049 split off
	// page.edit; version 4 the create permissions spec 045 split off page.create, version 3
	// the permissions spec 040 split off broader ones, and version 2 those of spec 036. Older
	// versions are still read: see heldSince.
	bundleVersion = 10
	// postQuantumSince is the first version signed with SLH-DSA. Every older one is Ed25519.
	postQuantumSince = 10
	// bundleVersionBeforeSplit is the oldest version read: its grants of a broader
	// permission bring every finer one with them, as migrations 0036, 0040, 0041, 0044 and
	// 0051 did.
	bundleVersionBeforeSplit = 1
	manifestFile             = "manifest.json"
	signatureFile            = "manifest.sig"
	spaceFile                = "space.json"
	pagesFile                = "pages.json"
	commentsFile             = "comments.json"
	filesFile                = "attachments.json"
	peopleFile               = "people.json"
	controlFile              = "control.json"
	// controlSince is the first bundle version with controlFile.
	controlSince   = 8
	bundleFiles    = "files/"
	maxBundleJSON  = 512 << 20
	maxPartEntries = 1_000_000
)

// bundleEntry is one file in a manifest.
type bundleEntry struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// bundleManifest is signed, and says what a bundle holds (D11).
type bundleManifest struct {
	Format    string        `json:"format"`
	Version   int           `json:"version"`
	Instance  uuid.UUID     `json:"instance_id"`
	SpaceID   uuid.UUID     `json:"space_id"`
	CreatedAt time.Time     `json:"created_at"`
	PublicKey string        `json:"public_key"`
	Files     []bundleEntry `json:"files"`
	// SignatureAlgorithm, LegacyPublicKey and Endorsement come with version 10: the algorithm of
	// the signature, the instance's Ed25519 key of before spec 112, and that key's endorsement
	// of PublicKey, so an importer that trusted the old fingerprint can follow it (D12).
	SignatureAlgorithm string `json:"signature_algorithm,omitempty"`
	LegacyPublicKey    string `json:"legacy_public_key,omitempty"`
	Endorsement        string `json:"endorsement,omitempty"`
}

type bundleGrant struct {
	SubjectType string    `json:"subject_type"`
	SubjectID   uuid.UUID `json:"subject_id"`
	Permission  string    `json:"permission"`
}

type bundleRestriction struct {
	PageID      uuid.UUID `json:"page_id"`
	Kind        string    `json:"kind"`
	SubjectType string    `json:"subject_type"`
	SubjectID   uuid.UUID `json:"subject_id"`
}

type bundleLabel struct {
	PageID uuid.UUID `json:"page_id"`
	Label  string    `json:"label"`
}

type bundleGroup struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

type bundleSpace struct {
	ID           uuid.UUID           `json:"id"`
	Origin       uuid.UUID           `json:"origin_instance_id"`
	Key          string              `json:"key"`
	Name         string              `json:"name"`
	Description  string              `json:"description"`
	Icon         string              `json:"icon"`
	HomePageID   *uuid.UUID          `json:"home_page_id"`
	Grants       []bundleGrant       `json:"grants"`
	Restrictions []bundleRestriction `json:"restrictions"`
	Labels       []bundleLabel       `json:"labels"`
	Groups       []bundleGroup       `json:"groups"`
	// LeftOut are the pages left out of releases, which a bundle of a draft space carries; a
	// bundle never carries a pair (spec 073, PUB-1042, PUB-1043).
	LeftOut []LeftOutMark `json:"left_out,omitempty"`
}

type bundleComment struct {
	ID       uuid.UUID       `json:"id"`
	Origin   uuid.UUID       `json:"origin_instance_id"`
	PageID   uuid.UUID       `json:"page_id"`
	ParentID *uuid.UUID      `json:"parent_id"`
	AuthorID uuid.UUID       `json:"author_id"`
	Body     json.RawMessage `json:"body"`
	Status   string          `json:"status"`
	Editors  bool            `json:"editors_only"`
	Created  time.Time       `json:"created_at"`
}

type bundleFile struct {
	ID       uuid.UUID `json:"id"`
	Origin   uuid.UUID `json:"origin_instance_id"`
	PageID   uuid.UUID `json:"page_id"`
	Filename string    `json:"filename"`
	Author   uuid.UUID `json:"created_by"`
}

// BundlePerson is someone the content refers to, and nothing else about them (G6).
type BundlePerson struct {
	ID      uuid.UUID  `json:"id"`
	Name    string     `json:"name"`
	Email   string     `json:"email"`
	Matched *uuid.UUID `json:"matched,omitempty"`
}

// StartBundle queues a bundle of a space. It holds everything, so it needs both
// administer and export (PRM-095).
func (s *Service) StartBundle(ctx context.Context, c identity.Caller, spaceID uuid.UUID) (ExportRun, error) {
	if err := s.perms.RequireSpace(ctx, s.pool, c.UserID, spaceID, permissions.SpaceBundle); err != nil {
		return ExportRun{}, err
	}
	if err := s.perms.RequireSpace(ctx, s.pool, c.UserID, spaceID, permissions.SpaceExport); err != nil {
		return ExportRun{}, err
	}
	allowed, err := s.mayUseFormat(ctx, c.UserID, FormatBundle)
	if err != nil {
		return ExportRun{}, err
	}
	if !allowed {
		return ExportRun{}, apperr.Forbidden()
	}
	return s.queueExport(ctx, c, ExportRequest{SpaceID: spaceID, Format: FormatBundle}, JobKindBundle)
}

// BundleKey is this instance's public key, so another one can trust it.
type BundleKey struct {
	PublicKey   string              `json:"public_key"`
	Fingerprint string              `json:"fingerprint"`
	Algorithm   signature.Algorithm `json:"algorithm"`
	// PreviousFingerprint is the fingerprint of the Ed25519 key that signed this instance's
	// bundles before spec 112. Another instance that trusts it follows it to the new key.
	PreviousFingerprint string `json:"previous_fingerprint"`
}

func fingerprintOf(public []byte) string {
	sum := sha256.Sum256(public)
	return hex.EncodeToString(sum[:])
}

// OwnBundleKey gives the key this instance signs bundles with.
func (s *Service) OwnBundleKey() (BundleKey, error) {
	keys, err := s.keyring.PublicKeys()
	if err != nil {
		return BundleKey{}, err
	}
	return BundleKey{PublicKey: base64.StdEncoding.EncodeToString(keys.Current.Key), Fingerprint: fingerprintOf(keys.Current.Key),
		Algorithm: keys.Current.Algorithm, PreviousFingerprint: fingerprintOf(keys.Legacy.Key)}, nil
}

// bundleWriter adds files to a zip and keeps the sums for the manifest.
type bundleWriter struct {
	zw      *zip.Writer
	entries []bundleEntry
}

func (b *bundleWriter) add(name string, src io.Reader) error {
	f, err := b.zw.Create(name)
	if err != nil {
		return err
	}
	sum := sha256.New()
	size, err := io.Copy(io.MultiWriter(f, sum), src)
	if err != nil {
		return err
	}
	b.entries = append(b.entries, bundleEntry{Path: name, SHA256: hex.EncodeToString(sum.Sum(nil)), Size: size})
	return nil
}

func (b *bundleWriter) addJSON(name string, v any) error {
	f, err := b.zw.Create(name)
	if err != nil {
		return err
	}
	sum := sha256.New()
	counter := &countingWriter{}
	if err := json.NewEncoder(io.MultiWriter(f, sum, counter)).Encode(v); err != nil {
		return err
	}
	b.entries = append(b.entries, bundleEntry{Path: name, SHA256: hex.EncodeToString(sum.Sum(nil)), Size: counter.n})
	return nil
}

type countingWriter struct{ n int64 }

func (c *countingWriter) Write(p []byte) (int, error) {
	c.n += int64(len(p))
	return len(p), nil
}

func (s *Service) runBundle(ctx context.Context, j jobs.Job) (any, error) {
	var in exportPayload
	if err := json.Unmarshal(j.Payload, &in); err != nil {
		return nil, err
	}
	run, err := scanRun(s.pool.QueryRow(ctx, `SELECT `+runColumns+` FROM export_runs WHERE id = $1`, in.RunID))
	if err != nil {
		return nil, err
	}
	c := identity.Caller{UserID: run.createdBy, Meta: identity.RequestMeta{RequestID: "job-" + j.ID.String()}}
	report := &ExportReport{Drafts: []string{}, Failed: []string{}}
	if err := s.buildBundle(ctx, c, &run, report); err != nil {
		s.failExport(ctx, c, run, report, err)
		return report, err
	}
	return report, nil
}

// bundlePages reads all pages. One the person cannot see stops the bundle, because
// a bundle that silently misses pages would be worse (G6).
func (s *Service) bundlePages(ctx context.Context, c identity.Caller, spaceID uuid.UUID) ([]pages.ImportedPage, pages.ControlRecord, error) {
	var hidden int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM pages p WHERE p.space_id = $1 AND p.status = 'published'
		AND p.id NOT IN (SELECT page_id FROM perm_visible_pages($2, $3))`, spaceID, c.UserID, permissions.CredentialSpaces(ctx)).Scan(&hidden); err != nil {
		return nil, pages.ControlRecord{}, err
	}
	if hidden > 0 {
		return nil, pages.ControlRecord{}, apperr.Conflict("bundle_hidden_pages", "This space holds pages you cannot see, so a bundle would be incomplete. Ask for access first.")
	}
	var out []pages.ImportedPage
	var control pages.ControlRecord
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT p.id, p.origin_instance_id, p.parent_id, p.position, p.title, p.kind, p.created_by, p.created_at,
				p.current_version
			FROM pages p WHERE p.space_id = $1 AND p.status = 'published'
			ORDER BY (SELECT count(*) FROM page_tree a WHERE a.descendant_id = p.id), p.position, p.id`, spaceID)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (pages.ImportedPage, error) {
			var p pages.ImportedPage
			err := r.Scan(&p.ID, &p.Origin, &p.ParentID, &p.Position, &p.Title, &p.Kind, &p.CreatedBy, &p.CreatedAt, &p.Current)
			return p, err
		})
		if err != nil {
			return err
		}
		for i := range out {
			if out[i].Versions, err = s.pages.BundleVersions(ctx, tx, out[i].ID); err != nil {
				return err
			}
		}
		control, err = s.pages.BundleControl(ctx, tx, spaceID)
		return err
	})
	return out, control, err
}

func (s *Service) bundleSpaceOf(ctx context.Context, spaceID uuid.UUID) (bundleSpace, error) {
	var sp bundleSpace
	if err := s.pool.QueryRow(ctx, `SELECT id, origin_instance_id, key, name, description, icon, home_page_id FROM spaces WHERE id = $1`, spaceID).
		Scan(&sp.ID, &sp.Origin, &sp.Key, &sp.Name, &sp.Description, &sp.Icon, &sp.HomePageID); err != nil {
		return sp, err
	}
	rows, err := s.pool.Query(ctx, `SELECT subject_type, subject_id, permission FROM space_grants WHERE space_id = $1`, spaceID)
	if err != nil {
		return sp, err
	}
	if sp.Grants, err = pgx.CollectRows(rows, pgx.RowToStructByPos[bundleGrant]); err != nil {
		return sp, err
	}
	rows, err = s.pool.Query(ctx, `SELECT r.page_id, r.kind, r.subject_type, r.subject_id FROM page_restrictions r
		JOIN pages p ON p.id = r.page_id WHERE p.space_id = $1 AND p.status = 'published'`, spaceID)
	if err != nil {
		return sp, err
	}
	if sp.Restrictions, err = pgx.CollectRows(rows, pgx.RowToStructByPos[bundleRestriction]); err != nil {
		return sp, err
	}
	rows, err = s.pool.Query(ctx, `SELECT l.page_id, l.label FROM page_labels l JOIN pages p ON p.id = l.page_id
		WHERE p.space_id = $1 AND p.status = 'published'`, spaceID)
	if err != nil {
		return sp, err
	}
	if sp.Labels, err = pgx.CollectRows(rows, pgx.RowToStructByPos[bundleLabel]); err != nil {
		return sp, err
	}
	rows, err = s.pool.Query(ctx, `SELECT g.id, g.name FROM groups g WHERE g.id IN (
			SELECT subject_id FROM space_grants WHERE space_id = $1 AND subject_type = 'group'
			UNION SELECT r.subject_id FROM page_restrictions r JOIN pages p ON p.id = r.page_id
				WHERE p.space_id = $1 AND r.subject_type = 'group')`, spaceID)
	if err != nil {
		return sp, err
	}
	sp.Groups, err = pgx.CollectRows(rows, pgx.RowToStructByPos[bundleGroup])
	return sp, err
}

func (s *Service) bundleComments(ctx context.Context, spaceID uuid.UUID) ([]bundleComment, error) {
	rows, err := s.pool.Query(ctx, `SELECT c.id, c.origin_instance_id, c.page_id, c.parent_id, c.author_id, c.body, c.status, c.editors_only, c.created_at
		FROM comments c JOIN pages p ON p.id = c.page_id
		WHERE c.space_id = $1 AND p.status = 'published' AND c.trash_item_id IS NULL AND NOT c.purged AND `+comments.NotOnProposal+`
		ORDER BY c.created_at, c.id`, spaceID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[bundleComment])
}

// bundlePeople lists names and addresses of those the content refers to.
func (s *Service) bundlePeople(ctx context.Context, list []uuid.UUID) ([]BundlePerson, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, display_name, email FROM users WHERE id = ANY($1)`, list)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (BundlePerson, error) {
		var p BundlePerson
		err := r.Scan(&p.ID, &p.Name, &p.Email)
		return p, err
	})
}

type peopleSet map[uuid.UUID]bool

func (p peopleSet) list() []uuid.UUID {
	out := make([]uuid.UUID, 0, len(p))
	for id := range p {
		out = append(out, id)
	}
	return out
}

func peopleIn(sp bundleSpace, list []pages.ImportedPage, written []bundleComment, files []bundleFile) peopleSet {
	people := peopleSet{}
	for _, p := range list {
		people[p.CreatedBy] = true
		for _, v := range p.Versions {
			people[v.AuthorID] = true
		}
	}
	for _, c := range written {
		people[c.AuthorID] = true
	}
	for _, f := range files {
		people[f.Author] = true
	}
	for _, g := range sp.Grants {
		if g.SubjectType == permissions.SubjectUser {
			people[g.SubjectID] = true
		}
	}
	for _, r := range sp.Restrictions {
		if r.SubjectType == permissions.SubjectUser {
			people[r.SubjectID] = true
		}
	}
	return people
}

// addControlPeople adds who the record of document control names: approvers, those who took
// a step, reviewers and the writers of review comments.
func addControlPeople(people peopleSet, rec pages.ControlRecord) {
	for _, pc := range rec.Pages {
		if pc.ApprovedBy != nil {
			people[*pc.ApprovedBy] = true
		}
	}
	for _, r := range rec.Rounds {
		for _, a := range r.Answers {
			if a.UserID != nil {
				people[*a.UserID] = true
			}
		}
		for _, rv := range r.Reviewers {
			people[rv.UserID] = true
		}
		for _, c := range r.Comments {
			people[c.UserID] = true
		}
	}
}

func (s *Service) buildBundle(ctx context.Context, c identity.Caller, run *ExportRun, report *ExportReport) error {
	list, control, err := s.bundlePages(ctx, c, run.SpaceID)
	if err != nil {
		return err
	}
	sp, err := s.bundleSpaceOf(ctx, run.SpaceID)
	if err != nil {
		return err
	}
	if s.leftOut != nil {
		bundled := make([]uuid.UUID, len(list))
		for i, p := range list {
			bundled[i] = p.ID
		}
		if sp.LeftOut, err = s.leftOut.Read(ctx, bundled); err != nil {
			return err
		}
	}
	written, err := s.bundleComments(ctx, run.SpaceID)
	if err != nil {
		return err
	}
	limits, err := s.Limits(ctx)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.tempDir, "bundle-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()); _ = tmp.Close() }()
	maxBytes := int64(limits.MaxExportMiB) * mebibyte
	zw := zip.NewWriter(&limitedWriter{w: tmp, left: maxBytes})
	b := &bundleWriter{zw: zw}
	files, err := s.addBundleFiles(ctx, b, list)
	if err != nil {
		return err
	}
	named := peopleIn(sp, list, written, files)
	addControlPeople(named, control)
	people, err := s.bundlePeople(ctx, named.list())
	if err != nil {
		return err
	}
	for name, v := range map[string]any{spaceFile: sp, pagesFile: list, commentsFile: written, filesFile: files, peopleFile: people,
		controlFile: control} {
		if err := b.addJSON(name, v); err != nil {
			return err
		}
	}
	if err := s.signBundle(b, run.SpaceID); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	size, err := tmp.Seek(0, io.SeekCurrent)
	if err != nil {
		return err
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return err
	}
	run.objectKey = "exports/" + run.ID.String()
	if _, err := s.store.Put(ctx, run.objectKey, tmp, maxBytes); err != nil {
		return err
	}
	run.Filename, run.Size = safeName(sp.Name)+".bundle.zip", size
	items := make([]exportItem, 0, len(list))
	for _, p := range list {
		items = append(items, exportItem{page: pages.ExportPage{ID: p.ID}})
	}
	if len(items) == 0 {
		return apperr.Invalid("This space has no published pages.")
	}
	report.Pages = len(items)
	return s.finishExport(ctx, c, *run, items, report)
}

func (s *Service) addBundleFiles(ctx context.Context, b *bundleWriter, list []pages.ImportedPage) ([]bundleFile, error) {
	files := []bundleFile{}
	for _, p := range list {
		stored, err := s.attachments.ListForReaders(ctx, p.ID)
		if err != nil {
			return nil, err
		}
		for _, a := range stored {
			err := s.addBundleFile(ctx, b, a)
			if apperr.IsNotFound(err) {
				// A file that is gone, or in the quarantine of the virus scanner (spec 111), stays
				// out of the bundle and its list, as it stays out of every export.
				continue
			}
			if err != nil {
				return nil, err
			}
			files = append(files, bundleFile{ID: a.ID, Origin: p.Origin, PageID: p.ID, Filename: a.Filename, Author: a.CreatedBy})
		}
	}
	return files, nil
}

func (s *Service) addBundleFile(ctx context.Context, b *bundleWriter, a attachments.Attachment) error {
	src, err := s.attachments.OpenUnchecked(ctx, a)
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()
	return b.add(bundleFiles+a.ID.String(), src)
}

// signBundle writes the manifest and its SLH-DSA signature, about 2 s of work (spec 112, D12).
func (s *Service) signBundle(b *bundleWriter, spaceID uuid.UUID) error {
	signer, err := s.keyring.InstallationSigner()
	if err != nil {
		return err
	}
	keys, err := s.keyring.PublicKeys()
	if err != nil {
		return err
	}
	endorsement, err := s.keyring.SwitchEndorsement()
	if err != nil {
		return err
	}
	encode := base64.StdEncoding.EncodeToString
	raw, err := json.Marshal(bundleManifest{Format: bundleFormat, Version: bundleVersion, Instance: s.instanceID, SpaceID: spaceID,
		CreatedAt: time.Now().UTC(), PublicKey: encode(keys.Current.Key), Files: b.entries,
		SignatureAlgorithm: string(keys.Current.Algorithm), LegacyPublicKey: encode(keys.Legacy.Key), Endorsement: encode(endorsement)})
	if err != nil {
		return err
	}
	f, err := b.zw.Create(manifestFile)
	if err != nil {
		return err
	}
	if _, err := f.Write(raw); err != nil {
		return err
	}
	sig, err := b.zw.Create(signatureFile)
	if err != nil {
		return err
	}
	signed, err := signer.Sign(signature.ContextBundle, raw)
	if err != nil {
		return err
	}
	_, err = sig.Write(signed)
	return err
}

// recordBundle audits the import of a bundle, with who signed it.
func recordBundle(ctx context.Context, tx pgx.Tx, c identity.Caller, b openedBundle, spaceID uuid.UUID, result *ImportResult) error {
	details := map[string]any{"signer": b.signer, "source_instance": b.manifest.Instance, "pages": result.Pages,
		"versions": result.Versions, "comments": result.Comments, "files": result.Files, "imported_history": true,
		"signature_algorithm": string(b.algorithm)}
	if b.endorsedBy != "" {
		details["endorsed_by"] = b.endorsedBy
	}
	if _, err := audit.Record(ctx, tx, c.Event("bundle.imported", "space", spaceID.String(), spaceID.String(), details)); err != nil {
		return err
	}
	_, err := outbox.Enqueue(ctx, tx, "bundle.imported", map[string]any{"space_id": spaceID})
	return err
}
