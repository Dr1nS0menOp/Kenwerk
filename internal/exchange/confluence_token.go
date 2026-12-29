// SPDX-License-Identifier: Apache-2.0

package exchange

// The token of the write of a space that was read from a site (spec 125, D50). The token of the read
// was wiped when the read ended, so the administrator who made the run gives one again. It goes to
// the site the run read and nowhere else: the request names no address.

import (
	"context"
	"encoding/binary"
	"encoding/gob"
	"io"
	"net/url"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/confluenceapi"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/outbox"
)

// maxSiteImportsListed bounds the list of unfinished reads: an administrator has few at a time.
const maxSiteImportsListed = 10

// SiteImportItem is one unfinished read of a site, as a screen lists it to go on with.
type SiteImportItem struct {
	ID uuid.UUID `json:"id"`
	// Name is what the run is called: the key of the space and that it came from a site.
	Name  string `json:"name"`
	State string `json:"state"`
}

// SiteImports lists the reads of a site that the caller made and that can still go on, newest first.
// A run counts only while its snapshot is kept, since nothing goes on without one.
func (s *Service) SiteImports(ctx context.Context, c identity.Caller) ([]SiteImportItem, error) {
	if err := s.requireAdministrator(ctx, c); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT id, filename, state FROM import_runs
		WHERE created_by = $1 AND source = $2 AND state = ANY($3) AND object_key <> ''
		ORDER BY created_at DESC, id DESC LIMIT $4`,
		c.UserID, SourceSite, []string{importReading, importReady, importRunning, importFailed}, maxSiteImportsListed)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (SiteImportItem, error) {
		var item SiteImportItem
		return item, r.Scan(&item.ID, &item.Name, &item.State)
	})
}

// SiteTokenRequest is what an administrator gives to write a space that was read.
type SiteTokenRequest struct {
	// Email goes with the token of a person. A token of a service account goes without.
	Email string `json:"email"`
	// Token is hidden in every print and log of the request, by its type.
	Token confluenceapi.Secret `json:"token"`
	// CallsPerMinute is the pace of the write, from 60 to 1200; 0 is 300.
	CallsPerMinute int `json:"calls_per_minute"`
}

// SetSiteToken keeps a token for the write of a run that was read from a site. The token is checked
// against the account and the space that was read, and nothing is kept when a check fails.
func (s *Service) SetSiteToken(ctx context.Context, c identity.Caller, id uuid.UUID, in SiteTokenRequest) (SiteConnection, error) {
	if err := s.requireAdministrator(ctx, c); err != nil {
		return SiteConnection{}, err
	}
	if s.outward == nil {
		return SiteConnection{}, apperr.Conflict("outward_unavailable", "This installation cannot call other hosts.")
	}
	cred, pace, err := validCredential(in.Token, in.Email, in.CallsPerMinute)
	if err != nil {
		return SiteConnection{}, err
	}
	var run ImportRun
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		run, err = s.requireTokenWanted(ctx, tx, c, id, "")
		return err
	})
	if err != nil {
		return SiteConnection{}, err
	}
	target, err := s.readTarget(ctx, run.SourceSiteAddress, cred, pace)
	if err != nil {
		return SiteConnection{}, err
	}
	spaceID, err := s.snapshotSpace(ctx, run)
	if err != nil {
		return SiteConnection{}, err
	}
	who, err := s.checkReadSpace(ctx, target, spaceID)
	if err != nil {
		return SiteConnection{}, err
	}
	if err := s.keepWriteConnection(ctx, c, id, target); err != nil {
		return SiteConnection{}, err
	}
	return SiteConnection{ID: id, Account: cell(who.DisplayName), Host: target.host, Scopes: SiteScopes()}, nil
}

// requireTokenWanted reads a run of the caller from a site and refuses one that does not wait for a
// token: it has its report and its snapshot, it is ready or it stopped, and no job of it waits or
// runs. For anyone but the person who made it the run does not exist. lock is a locking clause.
func (s *Service) requireTokenWanted(ctx context.Context, tx pgx.Tx, c identity.Caller, id uuid.UUID, lock string) (ImportRun, error) {
	run, err := scanImport(tx.QueryRow(ctx, `SELECT `+importColumns+` FROM import_runs WHERE id = $1 AND created_by = $2 AND source = $3 `+lock,
		id, c.UserID, SourceSite))
	if err != nil {
		return run, err
	}
	busy, err := s.hasSiteJob(ctx, tx, id)
	if err != nil {
		return run, err
	}
	return run, tokenRefusal(run, busy)
}

// tokenRefusal is why a run does not wait for a token, if it does not; busy says that a job of it
// waits or runs.
func tokenRefusal(run ImportRun, busy bool) error {
	stopped := !busy && (run.State == importReady || run.State == importFailed)
	if stopped && run.objectKey == "" {
		return apperr.Conflict("import_read_again", "What was read of this space is not kept any more. Read it again.")
	}
	if !stopped || run.objectKey == "" || run.Report.Confluence == nil {
		return apperr.Conflict("import_not_waiting", "This import does not wait for a token.")
	}
	return nil
}

// hasSiteJob says whether a read or a write of a run waits or runs.
func (s *Service) hasSiteJob(ctx context.Context, tx pgx.Tx, id uuid.UUID) (bool, error) {
	for _, kind := range []string{JobKindSiteRead, JobKindSiteWrite} {
		if live, err := s.jobs.LiveForRun(ctx, tx, kind, id); err != nil || live {
			return live, err
		}
	}
	return false, nil
}

// readTarget is where the run read, as it is called now. A host that is not on the list of hosts any
// more is not called, and this request puts none on it.
func (s *Service) readTarget(ctx context.Context, base string, cred confluenceapi.Credential, pace int) (siteTarget, error) {
	u, err := url.Parse(base)
	if err != nil {
		return siteTarget{}, invalidSiteAddress()
	}
	host := u.Hostname()
	missing, err := s.outward.MissingHosts(ctx, []string{host})
	if err != nil {
		return siteTarget{}, err
	}
	if len(missing) > 0 {
		return siteTarget{}, apperr.Conflict("outward_host_missing", "This installation does not call "+host+" any more. An administrator puts it on the list under Outgoing calls.")
	}
	return siteTarget{base: base, host: host, cred: cred, pace: pace}, nil
}

// checkReadSpace shows that a token works and sees the space that was read, and says whose it is.
func (s *Service) checkReadSpace(ctx context.Context, t siteTarget, spaceID string) (confluenceapi.User, error) {
	client := s.siteClient(s.outward, t.base, t.cred, t.pace)
	var who confluenceapi.User
	if err := client.GetJSON(ctx, confluenceapi.CallCurrentUser, confluenceapi.V1+"/user/current", nil, &who); err != nil {
		return who, siteFailure(err)
	}
	var space confluenceapi.Space
	if err := client.GetJSON(ctx, confluenceapi.CallSpace, confluenceapi.V2+"/spaces/"+url.PathEscape(spaceID), nil, &space); err != nil {
		return who, spacesFailure(err)
	}
	if space.ID != spaceID {
		return who, apperr.Invalid("The site did not name the space that was read.")
	}
	return who, nil
}

// snapshotSpace is the id, at the site, of the space a run read.
func (s *Service) snapshotSpace(ctx context.Context, run ImportRun) (string, error) {
	src, err := s.store.Open(ctx, run.snapshotKey())
	if err != nil {
		return "", err
	}
	defer func() { _ = src.Close() }()
	return snapshotSpaceOf(src)
}

// snapshotSpaceOf reads the space of a snapshot from its start, without the rest of it. A snapshot
// of a release before lacks what the write needs.
func snapshotSpaceOf(src io.Reader) (string, error) {
	var size [8]byte
	if _, err := io.ReadFull(src, size[:]); err != nil {
		return "", errBadSnapshot
	}
	n := binary.BigEndian.Uint64(size[:])
	if n == 0 || n > maxSnapshotHeader {
		return "", errBadSnapshot
	}
	var head struct {
		Format  int
		SpaceID string
	}
	if err := gob.NewDecoder(io.LimitReader(src, int64(n))).Decode(&head); err != nil {
		return "", errBadSnapshot
	}
	if _, ok := parseID(head.SpaceID); !ok {
		return "", errBadSnapshot
	}
	if head.Format < siteFormat {
		return "", apperr.Conflict("import_read_again", "This space was read by an earlier release, which did not keep all that writing it needs. Read it again.")
	}
	return head.SpaceID, nil
}

// keepWriteConnection seals the token for the run and records it, in one transaction with the run
// locked and tested again. A token kept before is replaced.
func (s *Service) keepWriteConnection(ctx context.Context, c identity.Caller, id uuid.UUID, t siteTarget) error {
	sealed, err := sealSiteCredential(s.keyring, connectionScope{run: id, owner: c.UserID, site: t.base},
		siteCredential{Email: t.cred.Email, Token: t.cred.Token.Reveal()})
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := s.requireTokenWanted(ctx, tx, c, id, forWrite); err != nil {
			return err
		}
		if err := wipeCredential(ctx, tx, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO import_connections (id, created_by, site, credential, calls_per_minute, for_write)
			VALUES ($1, $2, $3, $4, $5, true)`, id, c.UserID, t.base, sealed, t.pace); err != nil {
			return err
		}
		if _, err := audit.Record(ctx, tx, c.Event("import.connection_set", "import", id.String(), "", map[string]any{"import": id, "host": t.host})); err != nil {
			return err
		}
		_, err := outbox.Enqueue(ctx, tx, "import.connection_set", map[string]any{"import_id": id})
		return err
	})
}
