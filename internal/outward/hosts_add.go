// SPDX-License-Identifier: Apache-2.0

package outward

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// AllowsPrivate says whether this installation may call private addresses over plain http, which
// only a test double or an inside network needs.
func (s *Service) AllowsPrivate() bool { return s.options.AllowPrivate }

// MissingHosts lists those of hosts that are not on the list of allowed hosts, in the form the list
// holds them.
func (s *Service) MissingHosts(ctx context.Context, hosts []string) ([]string, error) {
	have, err := s.Hosts(ctx)
	if err != nil {
		return nil, err
	}
	var missing []string
	for _, h := range hosts {
		clean, err := cleanHost(h)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(have, clean) && !slices.Contains(missing, clean) {
			missing = append(missing, clean)
		}
	}
	return missing, nil
}

// AddHosts puts hosts on the list of allowed hosts and leaves the others as they are. Whoever calls
// it has asked an administrator to confirm, and the route requires administrator.
func (s *Service) AddHosts(ctx context.Context, c identity.Caller, hosts []string) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error { return s.AddHostsIn(ctx, tx, c, hosts) })
}

// AddHostsIn is AddHosts inside a transaction of the caller, for a caller whose own change and the
// putting of a host on the list stand or fall together.
func (s *Service) AddHostsIn(ctx context.Context, tx pgx.Tx, c identity.Caller, hosts []string) error {
	clean := make([]string, 0, len(hosts))
	for _, h := range hosts {
		v, err := cleanHost(h)
		if err != nil {
			return err
		}
		clean = append(clean, v)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO outgoing_hosts (host, added_by)
		SELECT h, $2 FROM unnest($1::text[]) AS h ON CONFLICT DO NOTHING`, clean, c.UserID); err != nil {
		return err
	}
	var total int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM outgoing_hosts`).Scan(&total); err != nil {
		return err
	}
	if total > maxHosts {
		return apperr.Invalid("The list holds at most 200 hosts.")
	}
	_, err := audit.Record(ctx, tx, c.Event("outward.hosts_changed", "settings", "", "", map[string]any{"added": clean}))
	return err
}

// Trusting is this service for the check of hosts that an administrator confirmed and that are not on
// the list yet: it calls them as if they were, and every other rule holds. The check comes first so
// that a host is put on the list only when the site behind it proved to be the one that was meant.
// The service it returns is for that check alone and changes nothing in the list.
func (s *Service) Trusting(hosts []string) *Service {
	trusting := *s
	trusting.trusted = make([]string, 0, len(hosts))
	for _, h := range hosts {
		if clean, err := cleanHost(h); err == nil {
			trusting.trusted = append(trusting.trusted, clean)
		}
	}
	return &trusting
}
