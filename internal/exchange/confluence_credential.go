// SPDX-License-Identifier: Apache-2.0

package exchange

// The credential of an import from a Confluence Cloud site, and its whole life (spec 125, D9,
// SEC-356): sealed with the installation's keyring in both layers, in a context bound to the run, its
// owner and its site, in the run's own row; never read back by any route; opened only by the job that
// reads the site, and by the administrator who made it; wiped by deleting the row, which every end of
// a run does.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/confluenceapi"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/settings"
)

// unusedTokenTTL is how long a token given for a write waits for the write to start, or to go on.
const unusedTokenTTL = time.Hour

// connectionTTL is how long a connection lives at the most, from the moment it was made, whatever
// is read with it, however often the read is handed on and however it is stopped: past it the read
// fails and the token is wiped. A read of the largest space an import takes ends long before.
const connectionTTL = 24 * time.Hour

// errNoCredential says a run has no credential: it was never made, or was wiped.
var errNoCredential = errors.New("exchange: the run has no credential")

// siteCredential is what a connection seals: the token, and the address of the person it belongs to
// when it is the token of a person (basic authentication), else nothing (bearer, a service account).
type siteCredential struct {
	Email string `json:"email,omitempty"`
	Token string `json:"token"`
}

// String and GoString keep the credential out of any message that holds it by mistake.
func (siteCredential) String() string { return "exchange.siteCredential{}" }

// GoString is the same for %#v.
func (siteCredential) GoString() string { return "exchange.siteCredential{}" }

// connectionScope is what a sealed credential is bound to: the run it is for, the administrator who
// made it and the site it is sent to. A value copied to the row of another run does not open there,
// and neither does one in a row whose owner or site was changed afterwards.
type connectionScope struct {
	run, owner uuid.UUID
	site       string
}

func (c connectionScope) context() string {
	return ConnectionSealContext(c.run, c.owner, c.site)
}

// ConnectionSealContext is the context of the sealed credential of a connection: its run, its owner
// and its site.
func ConnectionSealContext(run, owner uuid.UUID, site string) string {
	return "import-connection:" + run.String() + ":" + owner.String() + ":" + site
}

// ConnectionRowKey is the SQL expression that names a row of import_connections for the change of
// master key (spec 034): the three things its credential is sealed for, as ConnectionRowContext reads
// them.
const ConnectionRowKey = `(id::text || '|' || created_by::text || '|' || site)`

// ConnectionRowContext is the context of the credential of the row that ConnectionRowKey names.
func ConnectionRowContext(key string) (string, error) {
	parts := strings.SplitN(key, "|", 3)
	if len(parts) != 3 {
		return "", errors.New("exchange: the row of a connection is not named by its run, owner and site")
	}
	run, err := uuid.Parse(parts[0])
	if err != nil {
		return "", err
	}
	owner, err := uuid.Parse(parts[1])
	if err != nil {
		return "", err
	}
	return ConnectionSealContext(run, owner, parts[2]), nil
}

func sealSiteCredential(k settings.Sealer, scope connectionScope, c siteCredential) ([]byte, error) {
	plain, err := json.Marshal(c)
	if err != nil {
		return nil, errors.New("exchange: sealing a credential failed")
	}
	// The plain form is written over as soon as it is sealed.
	defer clear(plain)
	sealed, err := k.Seal(plain, scope.context())
	if err != nil {
		return nil, fmt.Errorf("exchange: sealing a credential failed: %w", err)
	}
	return sealed, nil
}

func openSiteCredential(k settings.Sealer, scope connectionScope, sealed []byte) (siteCredential, error) {
	plain, err := k.Open(sealed, scope.context())
	if err != nil {
		// Not the error of the keyring: it says nothing that helps and could name a key.
		return siteCredential{}, errors.New("exchange: the credential of a run did not open")
	}
	defer clear(plain)
	var c siteCredential
	if err := json.Unmarshal(plain, &c); err != nil || c.Token == "" {
		return siteCredential{}, errors.New("exchange: the credential of a run did not open")
	}
	return c, nil
}

// siteConnection is what a read of a site needs: where, with what, and how fast.
type siteConnection struct {
	base    string
	cred    siteCredential
	pace    int
	owner   uuid.UUID
	created time.Time
}

// expired says whether the connection lived as long as it may.
func (c siteConnection) expired(now time.Time) bool { return now.Sub(c.created) > connectionTTL }

// clientOf makes the client that reads the site of a connection.
func (s *Service) clientOf(conn siteConnection) *confluenceapi.Client {
	return s.siteClient(s.outward, conn.base, confluenceapi.Credential{Email: conn.cred.Email, Token: confluenceapi.Secret(conn.cred.Token)}, conn.pace)
}

// storedConnection is the row of a connection with its credential still sealed, so that whose it is
// can be checked before anything is opened.
type storedConnection struct {
	run    uuid.UUID
	sealed []byte
	siteConnection
}

// storedConnectionOf reads the row of the connection of a run, and opens nothing. A run without one
// gets errNoCredential.
func (s *Service) storedConnectionOf(ctx context.Context, runID uuid.UUID) (storedConnection, error) {
	stored := storedConnection{run: runID}
	err := s.pool.QueryRow(ctx, `SELECT credential, site, calls_per_minute, created_by, created_at FROM import_connections WHERE id = $1`, runID).
		Scan(&stored.sealed, &stored.base, &stored.pace, &stored.owner, &stored.created)
	if errors.Is(err, pgx.ErrNoRows) {
		return storedConnection{}, errNoCredential
	}
	return stored, err
}

// open opens the credential of a stored connection, for the run, owner and site it was sealed for.
func (s *Service) open(stored storedConnection) (siteConnection, error) {
	conn := stored.siteConnection
	var err error
	conn.cred, err = openSiteCredential(s.keyring, connectionScope{run: stored.run, owner: conn.owner, site: conn.base}, stored.sealed)
	return conn, err
}

// connectionOf opens the connection of a run, for the job that reads it. A run without one gets
// errNoCredential.
func (s *Service) connectionOf(ctx context.Context, runID uuid.UUID) (siteConnection, error) {
	stored, err := s.storedConnectionOf(ctx, runID)
	if err != nil {
		return siteConnection{}, err
	}
	return s.open(stored)
}

// connectionExists says whether a run still has its connection, without opening it.
func (s *Service) connectionExists(ctx context.Context, runID uuid.UUID) (bool, error) {
	var exists bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM import_connections WHERE id = $1)`, runID).Scan(&exists)
	return exists, err
}

// wipeCredential removes the credential of a run. It is called inside the transaction that ends the
// run, so a run never ends and keeps its token, nor loses its token and stays running.
func wipeCredential(ctx context.Context, q db.Conn, runID uuid.UUID) error {
	_, err := q.Exec(ctx, `DELETE FROM import_connections WHERE id = $1`, runID)
	return err
}
