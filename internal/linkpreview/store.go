// SPDX-License-Identifier: Apache-2.0

package linkpreview

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/outward"
)

const (
	maxDomains = 100
	// foreignKeyViolation is the PostgreSQL error code of a row that names one that is not there.
	foreignKeyViolation = "23503"
	// domainsLockName is the lock that makes two changes of the list of domains take turns.
	domainsLockName = "link preview domains"
)

// Domains lists the domains previews are fetched from. An entry covers every name below it.
func (s *Service) Domains(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, "SELECT domain FROM link_preview_domains ORDER BY domain LIMIT $1", maxDomains)
	if err != nil {
		return nil, fmt.Errorf("linkpreview: read the domains: %w", err)
	}
	domains, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if domains == nil {
		domains = []string{}
	}
	return domains, err
}

// SetDomains replaces the list and gives it back as it is kept. The previews of a domain that
// leaves it go in the same transaction. The route requires a system administrator.
func (s *Service) SetDomains(ctx context.Context, c identity.Caller, domains []string) ([]string, error) {
	if len(domains) > maxDomains {
		return nil, apperr.Invalid(fmt.Sprintf("The list holds at most %d domains.", maxDomains))
	}
	clean := make([]string, 0, len(domains))
	for _, d := range domains {
		v, err := s.outside.PreviewDomain(d)
		if err != nil {
			return nil, err
		}
		clean = append(clean, v)
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// Two lists saved at once would else merge: neither sees the entries the other is adding.
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext($1))", domainsLockName); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM link_preview_domains WHERE NOT domain = ANY ($1)", clean); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO link_preview_domains (domain) SELECT unnest($1::text[]) ON CONFLICT DO NOTHING", clean); err != nil {
			return err
		}
		_, err := audit.Record(ctx, tx, c.Event("link_previews.domains_changed", "settings", "", "", map[string]any{"domains": clean}))
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("linkpreview: store the domains: %w", err)
	}
	return s.Domains(ctx)
}

// kept reads the copy of a preview. fresh says it may answer as it is; a copy past its time comes back
// too, for when no newer one can be made now.
func (s *Service) kept(ctx context.Context, a outward.PreviewAddress) (p Preview, fresh bool, err error) {
	err = s.pool.QueryRow(ctx, `SELECT title, description, site_name, COALESCE(encode(sha256(picture), 'hex'), ''), expires_at > now()
		FROM link_previews WHERE address_hash = $1 AND fetched_at IS NOT NULL AND expires_at > now() - $2::interval`,
		hashOf(a), shownPast).Scan(&p.Title, &p.Description, &p.SiteName, &p.Picture, &fresh)
	if errors.Is(err, pgx.ErrNoRows) {
		return Preview{}, false, nil
	}
	if err != nil {
		return Preview{}, false, fmt.Errorf("linkpreview: read a preview: %w", err)
	}
	return p, fresh, nil
}

// Picture gives the picture of an address that was drawn before, and its hash. It fetches nothing.
// The caller has checked that the person may see the page that names the address.
func (s *Service) Picture(ctx context.Context, address string) (picture []byte, hash string, err error) {
	a, ok, err := s.allowed(ctx, address)
	if err != nil {
		return nil, "", err
	}
	if !ok {
		return nil, "", apperr.NotFound()
	}
	err = s.pool.QueryRow(ctx, `SELECT picture, encode(sha256(picture), 'hex') FROM link_previews
		WHERE address_hash = $1 AND picture IS NOT NULL AND expires_at > now() - $2::interval`, hashOf(a), shownPast).Scan(&picture, &hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, "", apperr.NotFound()
	}
	if err != nil {
		return nil, "", fmt.Errorf("linkpreview: read a picture: %w", err)
	}
	return picture, hash, nil
}

// claim takes the lease of one address, in one statement, so two readers of a card fetch its page once.
func (s *Service) claim(ctx context.Context, a outward.PreviewAddress) (lease uuid.UUID, ok bool, err error) {
	lease = ids.New()
	done, err := s.pool.Exec(ctx, `INSERT INTO link_previews (address_hash, domain, expires_at, fetching_until, fetch_id)
		VALUES ($1, $2, now(), now() + $3::interval, $4)
		ON CONFLICT (address_hash) DO UPDATE SET fetching_until = EXCLUDED.fetching_until, fetch_id = EXCLUDED.fetch_id
		WHERE link_previews.expires_at <= now() AND (link_previews.fetching_until IS NULL OR link_previews.fetching_until <= now())`,
		hashOf(a), a.Domain(), leaseFor, lease)
	if isGone(err) {
		return lease, false, nil
	}
	if err != nil {
		return lease, false, fmt.Errorf("linkpreview: start a fetch: %w", err)
	}
	return lease, done.RowsAffected() == 1, nil
}

// isGone says whether a statement failed because its domain left the list a moment before.
func isGone(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == foreignKeyViolation
}

// release gives a lease back when nothing was fetched, so the next reader may try at once.
func (s *Service) release(ctx context.Context, a outward.PreviewAddress, lease uuid.UUID) error {
	if _, err := s.pool.Exec(ctx, "DELETE FROM link_previews WHERE address_hash = $1 AND fetch_id = $2 AND fetched_at IS NULL", hashOf(a), lease); err != nil {
		return fmt.Errorf("linkpreview: end a fetch: %w", err)
	}
	if _, err := s.pool.Exec(ctx, "UPDATE link_previews SET fetching_until = NULL, fetch_id = NULL WHERE address_hash = $1 AND fetch_id = $2", hashOf(a), lease); err != nil {
		return fmt.Errorf("linkpreview: end a fetch: %w", err)
	}
	return nil
}

// store keeps what a fetch brought, under its lease, and gives it. When the domain left the list
// meanwhile, the row is gone with it, and nothing is kept or given.
func (s *Service) store(ctx context.Context, a outward.PreviewAddress, lease uuid.UUID, f found) (Preview, error) {
	p := Preview{Title: f.title, Description: f.description, SiteName: f.siteName}
	err := s.pool.QueryRow(ctx, `UPDATE link_previews SET title = $3, description = $4, site_name = $5, picture = $6, fetched_at = now(),
			expires_at = now() + $7::interval, fetching_until = NULL, fetch_id = NULL
		WHERE address_hash = $1 AND fetch_id = $2 RETURNING COALESCE(encode(sha256(picture), 'hex'), '')`,
		hashOf(a), lease, f.title, f.description, f.siteName, f.png, f.keep).Scan(&p.Picture)
	if errors.Is(err, pgx.ErrNoRows) {
		return Preview{}, nil
	}
	if err != nil {
		return Preview{}, fmt.Errorf("linkpreview: keep a preview: %w", err)
	}
	return p, s.dropOldest(ctx)
}

// dropOldest keeps the table within maxKept. It passes over a row another statement holds, which
// the next store drops.
func (s *Service) dropOldest(ctx context.Context) error {
	if _, err := s.pool.Exec(ctx, `DELETE FROM link_previews WHERE address_hash IN (
			SELECT address_hash FROM link_previews WHERE address_hash IN (
				SELECT address_hash FROM link_previews WHERE fetched_at IS NOT NULL ORDER BY fetched_at DESC, address_hash OFFSET $1)
			FOR UPDATE SKIP LOCKED)`, maxKept); err != nil {
		return fmt.Errorf("linkpreview: drop the oldest previews: %w", err)
	}
	return nil
}

// takeTurn counts one request to an outside site, or answers errTooMany when the last minute had as
// many as the installation may make. The row lock makes nodes take turns, and is held for this
// statement only.
func (s *Service) takeTurn(ctx context.Context) error {
	done, err := s.pool.Exec(ctx, `UPDATE link_preview_pace SET sent = array_append(
			ARRAY(SELECT t FROM unnest(sent) AS t WHERE t > clock_timestamp() - interval '1 minute'), clock_timestamp())
		WHERE (SELECT count(*) FROM unnest(sent) AS t WHERE t > clock_timestamp() - interval '1 minute') < $1`, maxFetchesAMinute)
	if err != nil {
		return fmt.Errorf("linkpreview: count a fetch: %w", err)
	}
	if done.RowsAffected() == 0 {
		return errTooMany
	}
	return nil
}

// Purge removes the previews nobody renewed and the traces of fetches that never ended.
func (s *Service) Purge(ctx context.Context) error {
	if _, err := s.pool.Exec(ctx, `DELETE FROM link_previews WHERE expires_at <= now() - $1::interval
		AND (fetching_until IS NULL OR fetching_until <= now())`, shownPast); err != nil {
		return fmt.Errorf("linkpreview: remove old previews: %w", err)
	}
	return nil
}
