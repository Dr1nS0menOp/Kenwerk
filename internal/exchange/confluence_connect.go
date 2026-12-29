// SPDX-License-Identifier: Apache-2.0

package exchange

// The connection to a Confluence Cloud site (spec 125, EXC-093 to EXC-095): checking an address and
// a token, keeping the token sealed for one read, listing the spaces, starting the read of one, and
// removing the connection. What the read does with the site is in confluence_site_read.go.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/confluenceapi"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/jobs"
	"github.com/kenwerk/kenwerk/internal/outbox"
	"github.com/kenwerk/kenwerk/internal/plaintext"
	"github.com/kenwerk/kenwerk/internal/storage"
)

const (
	// siteHostSuffix ends the address of every site of the cloud product.
	siteHostSuffix = ".atlassian.net"
	// gatewayHost is the host of the gateway a scoped token goes through, with the cloud id of the
	// site in the path.
	gatewayHost    = confluenceapi.GatewayHost
	gatewayPath    = "/ex/confluence/"
	maxSiteAddress = 300
	maxTokenBytes  = 4096
	maxEmailBytes  = 320
	// maxSpacesListed bounds the picker: a site with more spaces than this is not one a person picks from.
	maxSpacesListed = 5000
	// maxResumes is how often a read that a stopped worker left is taken up again before it fails.
	maxResumes = 3
	// resumeRest is how long such a read waits before its fresh job is taken, so a worker that stops again
	// and again does not hand the read on at once.
	resumeRest = time.Minute
	// siteRest is how long the read of a site rests when the site asked for too many pauses or failed too
	// often, and maxSiteRests how many such rests a read has. They are counted apart from resumes: a site
	// that is busy is no sign of a worker that stops. Six rests and the reads between them are well within
	// the day that a connection lives.
	siteRest     = 30 * time.Minute
	maxSiteRests = 6
)

// SiteRequest is what an administrator gives to connect to a site.
type SiteRequest struct {
	// Address is the address of the site, or of the gateway of the vendor with the cloud id in its path.
	Address string `json:"address"`
	// CloudID is the id of the site, for a scoped token, which goes through the gateway. It makes the
	// address of the gateway of it and the Address is not used.
	CloudID string `json:"cloud_id"`
	// Email goes with the token of a person. A token of a service account goes without.
	Email string `json:"email"`
	// Token is hidden in every print and log of the request, by its type.
	Token confluenceapi.Secret `json:"token"`
	// CallsPerMinute is the pace of the read, from 60 to 1200; 0 is 300.
	CallsPerMinute int `json:"calls_per_minute"`
	// AllowHosts confirms that the host of the site is put on the list of hosts this installation calls.
	AllowHosts bool `json:"allow_hosts"`
}

// SiteConnection is what a connection answers with. It never holds the token.
type SiteConnection struct {
	ID uuid.UUID `json:"id"`
	// Account is the name of the person the token belongs to, as the site says it.
	Account string `json:"account"`
	// Host is the host the installation calls for this connection.
	Host string `json:"host"`
	// Scopes are the read scopes a scoped token needs for the whole import.
	Scopes []string `json:"scopes"`
}

// SiteSpace is a space of a site, for the picker.
type SiteSpace struct {
	ID   string `json:"id"`
	Key  string `json:"key"`
	Name string `json:"name"`
	Type string `json:"type"`
}

// SiteScopes lists the scopes a scoped token needs for an import from a site; they only read.
func SiteScopes() []string { return confluenceapi.Scopes() }

// SiteOptionalScopes lists the scopes that make an import fuller and that it does without.
func SiteOptionalScopes() []string { return confluenceapi.OptionalScopes() }

// siteTarget is where a connection calls, and as whom, once its request has been checked.
type siteTarget struct {
	base string
	host string
	cred confluenceapi.Credential
	pace int
	// unlisted are the hosts of the call that an administrator confirmed and that are not on the list
	// of hosts yet. They are put there once the check of the site passed, and not before.
	unlisted []string
}

// ConnectSite checks an address and a token against the site, and keeps the token sealed under the id
// that the run will have. Nothing is kept when the check fails, and a host that was confirmed is put
// on the list of hosts only together with the connection that passed the check.
func (s *Service) ConnectSite(ctx context.Context, c identity.Caller, in SiteRequest) (SiteConnection, error) {
	if err := s.requireAdministrator(ctx, c); err != nil {
		return SiteConnection{}, err
	}
	if s.outward == nil {
		return SiteConnection{}, apperr.Conflict("outward_unavailable", "This installation cannot call other hosts.")
	}
	target, err := s.siteTarget(ctx, in)
	if err != nil {
		return SiteConnection{}, err
	}
	who, err := s.checkSite(ctx, target)
	if err != nil {
		return SiteConnection{}, err
	}
	id := ids.New()
	if err := s.keepConnection(ctx, c, id, target); err != nil {
		return SiteConnection{}, err
	}
	return SiteConnection{ID: id, Account: cell(who.DisplayName), Host: target.host, Scopes: SiteScopes()}, nil
}

// siteTarget checks the request, and says which host of it is not on the list of hosts yet, when the
// administrator confirmed that it may be. It changes nothing.
func (s *Service) siteTarget(ctx context.Context, in SiteRequest) (siteTarget, error) {
	cred, pace, err := validSiteRequest(in)
	if err != nil {
		return siteTarget{}, err
	}
	base, host, err := siteBase(in.Address, in.CloudID, s.plainSites)
	if err != nil {
		return siteTarget{}, err
	}
	unlisted, err := s.unlistedHosts(ctx, host, in.AllowHosts)
	if err != nil {
		return siteTarget{}, err
	}
	return siteTarget{base: base, host: host, cred: cred, pace: pace, unlisted: unlisted}, nil
}

// checkSite makes the two calls that show the token works, and says whose token it is. A host that is
// confirmed and not yet on the list is called all the same, by a door that trusts it for this check.
func (s *Service) checkSite(ctx context.Context, t siteTarget) (confluenceapi.User, error) {
	var door confluenceapi.Getter = s.outward
	if len(t.unlisted) > 0 {
		door = s.outward.Trusting(t.unlisted)
	}
	client := s.siteClient(door, t.base, t.cred, t.pace)
	var who confluenceapi.User
	if err := client.GetJSON(ctx, confluenceapi.CallCurrentUser, confluenceapi.V1+"/user/current", nil, &who); err != nil {
		return who, siteFailure(err)
	}
	if _, err := client.Page(ctx, confluenceapi.CallSpaces, confluenceapi.V2+"/spaces", url.Values{"limit": {"1"}}, ""); err != nil {
		return who, spacesFailure(err)
	}
	return who, nil
}

// spacesFailure is siteFailure for the list of spaces, the call after which a token with classic scopes
// is known: the site lets it read the account through v1 and refuses it the spaces of v2 with a failed
// scope check.
func spacesFailure(err error) error {
	var e *confluenceapi.Error
	if errors.As(err, &e) && e.Class == confluenceapi.ClassScope && e.ScopeCheck {
		return apperr.Invalid("This token has classic scopes, which cannot read the spaces. Make a token with granular read scopes: the scopes it needs are listed on this screen.")
	}
	return siteFailure(err)
}

// keepConnection seals the token for the id of the run to come, its owner and its site, records the
// connection and puts the host of a confirmed address on the list of hosts, in one transaction.
func (s *Service) keepConnection(ctx context.Context, c identity.Caller, id uuid.UUID, t siteTarget) error {
	sealed, err := sealSiteCredential(s.keyring, connectionScope{run: id, owner: c.UserID, site: t.base},
		siteCredential{Email: t.cred.Email, Token: t.cred.Token.Reveal()})
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO import_connections (id, created_by, site, credential, calls_per_minute) VALUES ($1, $2, $3, $4, $5)`,
			id, c.UserID, t.base, sealed, t.pace); err != nil {
			return err
		}
		if len(t.unlisted) > 0 {
			if err := s.outward.AddHostsIn(ctx, tx, c, t.unlisted); err != nil {
				return err
			}
		}
		_, err := audit.Record(ctx, tx, c.Event("import.connection_set", "import", id.String(), "", map[string]any{"import": id, "host": t.host}))
		return err
	})
}

// validSiteRequest checks the credential and the pace of a request to connect.
func validSiteRequest(in SiteRequest) (confluenceapi.Credential, int, error) {
	return validCredential(in.Token, in.Email, in.CallsPerMinute)
}

// validCredential checks the token, the e-mail address and the pace, and makes the credential.
func validCredential(secret confluenceapi.Secret, address string, callsPerMinute int) (confluenceapi.Credential, int, error) {
	token, err := validToken(secret.Reveal())
	if err != nil {
		return confluenceapi.Credential{}, 0, err
	}
	email, err := validEmail(address)
	if err != nil {
		return confluenceapi.Credential{}, 0, err
	}
	pace, err := validPace(callsPerMinute)
	if err != nil {
		return confluenceapi.Credential{}, 0, err
	}
	return confluenceapi.Credential{Email: email, Token: confluenceapi.Secret(token)}, pace, nil
}

// hasControlOrSpace says whether a text holds a character that has no place in a token or an address
// that goes into a header: a control character of any kind, or a space of any kind.
func hasControlOrSpace(text string) bool {
	return strings.ContainsFunc(text, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) })
}

func validToken(raw string) (string, error) {
	token := strings.TrimSpace(raw)
	if token == "" || len(token) > maxTokenBytes || hasControlOrSpace(token) {
		return "", apperr.Invalid("Enter the token of the site.")
	}
	return token, nil
}

// validEmail allows no colon: the address and the token go into one header, joined by one.
func validEmail(raw string) (string, error) {
	email := strings.TrimSpace(raw)
	if len(email) > maxEmailBytes || email != "" && !strings.Contains(email, "@") || hasControlOrSpace(email) || strings.Contains(email, ":") {
		return "", apperr.Invalid("Enter the e-mail address of the token, or leave it empty for the token of a service account.")
	}
	return email, nil
}

func validPace(asked int) (int, error) {
	if asked == 0 {
		return confluenceapi.DefaultCallsPerMinute, nil
	}
	if asked < confluenceapi.MinCallsPerMinute || asked > confluenceapi.MaxCallsPerMinute {
		return 0, apperr.Invalid(fmt.Sprintf("The pace is between %d and %d calls a minute.",
			confluenceapi.MinCallsPerMinute, confluenceapi.MaxCallsPerMinute))
	}
	return asked, nil
}

// siteBase turns what an administrator typed into the address the read calls, and its host. A site
// of the cloud product is at a host under atlassian.net, and a scoped token goes through the
// gateway of the vendor with the cloud id of the site. An installation set up for tests, whose double
// of a site is at any host over plain http, accepts any host. The switch of an operator for private
// networks is not that: an address of a site is always one of the cloud product.
func siteBase(address, cloudID string, plain bool) (base, host string, err error) {
	if id := strings.TrimSpace(cloudID); id != "" {
		parsed, parseErr := uuid.Parse(id)
		if parseErr != nil {
			return "", "", apperr.Invalid("The cloud id is not an id: it is written like 0a1b2c3d-0000-0000-0000-0a1b2c3d4e5f.")
		}
		return gatewayAddress(parsed), gatewayHost, nil
	}
	u, err := siteURL(address, plain)
	if err != nil {
		return "", "", err
	}
	host = strings.ToLower(u.Hostname())
	path := strings.TrimRight(u.Path, "/")
	if plain {
		return u.Scheme + "://" + strings.ToLower(u.Host) + path, host, nil
	}
	return cloudBase(host, path, u.Port())
}

func invalidSiteAddress() error {
	return apperr.Invalid("Enter the address of the site, such as https://your-site.atlassian.net.")
}

func gatewayAddress(cloudID uuid.UUID) string {
	return "https://" + gatewayHost + gatewayPath + cloudID.String()
}

// siteURL parses the address of a site: https, or http where the address of a site may be any host
// over plain http, with nothing in it that a site's address has no use for.
func siteURL(address string, plainAllowed bool) (*url.URL, error) {
	u, plain := plainSiteURL(strings.TrimSpace(address))
	if !plain {
		return nil, invalidSiteAddress()
	}
	if u.Scheme != "https" && !(plainAllowed && u.Scheme == "http") {
		return nil, apperr.Invalid("The address of the site starts with https://.")
	}
	return u, nil
}

// plainSiteURL parses an address and says whether it names a host and holds no user, query, fragment
// or opaque part.
func plainSiteURL(address string) (*url.URL, bool) {
	u, err := url.Parse(address)
	if err != nil || len(address) > maxSiteAddress {
		return nil, false
	}
	return u, u.Host != "" && u.User == nil && u.RawQuery == "" && u.Fragment == "" && u.Opaque == ""
}

// cloudBase is the base of a site of the cloud product, or of the gateway of the vendor.
func cloudBase(host, path, port string) (base, siteHost string, err error) {
	switch {
	case port != "" || !isASCII(host) || strings.ContainsAny(host, ":%"):
		return "", "", invalidSiteAddress()
	case host == gatewayHost:
		return gatewayBase(path)
	case strings.HasSuffix(host, siteHostSuffix) && len(host) > len(siteHostSuffix) && (path == "" || path == "/wiki"):
		return "https://" + host, host, nil
	}
	return "", "", apperr.Invalid("This import reads a site of the cloud product, whose address ends in .atlassian.net.")
}

// gatewayBase is the base for the address of the gateway: its path names the site by its cloud id.
func gatewayBase(path string) (base, host string, err error) {
	id, found := strings.CutPrefix(path, gatewayPath)
	if !found {
		return "", "", invalidSiteAddress()
	}
	parsed, err := uuid.Parse(id)
	if err != nil {
		return "", "", invalidSiteAddress()
	}
	return gatewayAddress(parsed), gatewayHost, nil
}
func isASCII(s string) bool {
	for _, r := range s {
		if r > 0x7f {
			return false
		}
	}
	return true
}

// unlistedHosts says which of the hosts of a call are not on the list of hosts yet. When there is one
// and the administrator did not confirm that it is put there, the call is refused. Nothing is put on
// the list here: that is done once the site answered, with the connection (keepConnection).
func (s *Service) unlistedHosts(ctx context.Context, host string, confirmed bool) ([]string, error) {
	missing, err := s.outward.MissingHosts(ctx, []string{host})
	if err != nil {
		return nil, err
	}
	if len(missing) > 0 && !confirmed {
		return nil, apperr.Conflict("outward_host_missing", "This installation does not call "+host+" yet. Confirm that it may, and the host is put on the list of hosts it calls.")
	}
	return missing, nil
}

func (s *Service) siteClient(door confluenceapi.Getter, base string, cred confluenceapi.Credential, pace int) *confluenceapi.Client {
	if s.wrapDoor != nil {
		door = s.wrapDoor(door)
	}
	return confluenceapi.New(base, cred, door, confluenceapi.Options{CallsPerMinute: pace, Log: s.log})
}

// siteFailure says what failed in words a person may read. The error of the client holds no address
// and no token. A refusal of the token is a mistake of the request and not a lost session, so it is
// never a 401.
func siteFailure(err error) error {
	var e *confluenceapi.Error
	if !errors.As(err, &e) {
		return err
	}
	switch e.Class {
	case confluenceapi.ClassRefused, confluenceapi.ClassTransient, confluenceapi.ClassTooManyFailures, confluenceapi.ClassTooManyPauses:
		return apperr.Conflict("site_unavailable", e.Error())
	}
	return apperr.Invalid(e.Error())
}

// connectionOwned opens the connection of a run for the administrator who made it. For anyone else it
// does not exist, and nothing of it is opened for them. Nor does one that lived past connectionTTL.
func (s *Service) connectionOwned(ctx context.Context, c identity.Caller, id uuid.UUID) (siteConnection, error) {
	stored, err := s.storedConnectionOf(ctx, id)
	if errors.Is(err, errNoCredential) || err == nil && (stored.owner != c.UserID || stored.expired(s.now())) {
		return siteConnection{}, apperr.NotFound()
	}
	if err != nil {
		return siteConnection{}, err
	}
	return s.open(stored)
}

// SiteSpaces lists the spaces the token may read, for the picker.
func (s *Service) SiteSpaces(ctx context.Context, c identity.Caller, id uuid.UUID) ([]SiteSpace, error) {
	if err := s.requireAdministrator(ctx, c); err != nil {
		return nil, err
	}
	conn, err := s.connectionOwned(ctx, c, id)
	if err != nil {
		return nil, err
	}
	client := s.clientOf(conn)
	spaces := []SiteSpace{}
	err = client.Each(ctx, confluenceapi.CallSpaces, confluenceapi.V2+"/spaces", url.Values{"status": {"current"}}, "", func(items []json.RawMessage, _ string) error {
		for _, raw := range items {
			var sp confluenceapi.Space
			if json.Unmarshal(raw, &sp) != nil || sp.ID == "" || sp.Key == "" {
				continue
			}
			if len(spaces) >= maxSpacesListed {
				return apperr.TooLarge("This site has more spaces than the list can show.")
			}
			spaces = append(spaces, SiteSpace{ID: sp.ID, Key: cell(sp.Key), Name: cell(sp.Name), Type: cell(sp.Type)})
		}
		return nil
	})
	if err != nil {
		return nil, siteFailure(err)
	}
	return spaces, nil
}

// StartSiteImport reads the space an administrator chose, for the report. The run takes the id of
// the connection, which is what binds the sealed token to it. Only one space is read at a time.
func (s *Service) StartSiteImport(ctx context.Context, c identity.Caller, id uuid.UUID, spaceID string) (ImportRun, error) {
	if err := s.requireAdministrator(ctx, c); err != nil {
		return ImportRun{}, err
	}
	if _, ok := parseID(spaceID); !ok {
		return ImportRun{}, apperr.Invalid("Choose a space of the site.")
	}
	conn, err := s.connectionOwned(ctx, c, id)
	if err != nil {
		return ImportRun{}, err
	}
	state, err := s.firstSiteState(ctx, conn, spaceID)
	if err != nil {
		return ImportRun{}, err
	}
	run := ImportRun{ID: id, Kind: KindConfluence, State: importReading, Source: SourceSite, SourceSiteAddress: conn.base,
		Filename: plaintext.WithoutDirectionMarks(state.SpaceKey) + " (site)", createdBy: c.UserID, objectKey: siteObjectKey(id)}
	return s.enqueueSiteRead(ctx, c, run, state)
}

// firstSiteState reads the space the administrator chose, so the first snapshot knows what it holds.
func (s *Service) firstSiteState(ctx context.Context, conn siteConnection, spaceID string) (*siteState, error) {
	client := s.clientOf(conn)
	var sp confluenceapi.Space
	if err := client.GetJSON(ctx, confluenceapi.CallSpace, confluenceapi.V2+"/spaces/"+spaceID, nil, &sp); err != nil {
		return nil, siteFailure(err)
	}
	if sp.ID != spaceID || sp.Key == "" {
		return nil, apperr.Invalid("The site did not name this space.")
	}
	st := newSiteState()
	st.SpaceID, st.SpaceKey, st.SpaceName = sp.ID, cell(sp.Key), cell(sp.Name)
	st.HomeID, _ = parseID(sp.HomepageID)
	return st, nil
}

// keepFirstSnapshot stores the snapshot a read starts from: the space, and nothing read yet.
func (s *Service) keepFirstSnapshot(ctx context.Context, run ImportRun, st *siteState) error {
	spool, err := os.CreateTemp(s.tempDir, "import-site-*")
	if err != nil {
		return err
	}
	defer discard(spool)
	return s.saveSnapshot(ctx, run, st, spool)
}

// enqueueSiteRead makes the run and queues its read, in one transaction. A site read is at most one
// at a time: two would share the pace the site allows its token. The first snapshot is written only
// once the run is known to be the first of its connection, and a start that fails takes it away while it
// still holds the lock, so it can touch no snapshot but its own. A client that goes away does not cut the
// transaction short, so it never leaves a snapshot without a run.
func (s *Service) enqueueSiteRead(ctx context.Context, c identity.Caller, run ImportRun, first *siteState) (ImportRun, error) {
	start, cancel := context.WithTimeout(context.WithoutCancel(ctx), finishTimeout)
	defer cancel()
	err := pgx.BeginFunc(start, s.pool, func(tx pgx.Tx) error {
		if err := s.claimSiteSlot(start, tx, run.ID); err != nil {
			return err
		}
		err := s.keepFirstSnapshot(start, run, first)
		if err == nil {
			// In a savepoint: a statement that fails outside one would give up the lock at once.
			err = pgx.BeginFunc(start, tx, func(tx pgx.Tx) error { return s.queueSiteRead(start, tx, c, &run) })
		}
		if err != nil {
			s.removeUpload(start, run)
		}
		return err
	})
	return run, err
}

// claimSiteSlot refuses a run when its connection has a run already, or when another space of a site is
// being read or written: one import from a site at a time (spec 125, D17). It takes the lock that makes
// the answer hold until the transaction ends.
func (s *Service) claimSiteSlot(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	busy := s.requireNoOtherSiteImport(ctx, tx, id)
	if _, refused := apperr.As(busy); busy != nil && !refused {
		return busy
	}
	var started bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM import_runs WHERE id = $1)`, id).Scan(&started); err != nil {
		return err
	}
	if started {
		return apperr.Conflict("site_import_started", "A space is being read with this connection already. Connect again to read another.")
	}
	return busy
}

// requireNoOtherSiteImport refuses while another run than id reads or writes from a site. It takes the
// lock that makes the answer hold until the transaction ends.
func (s *Service) requireNoOtherSiteImport(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('kenwerk-site-import'))`); err != nil {
		return err
	}
	var busy bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM import_runs WHERE source = $1 AND state = ANY($2) AND id <> $3)`,
		SourceSite, []string{importReading, importRunning}, id).Scan(&busy); err != nil {
		return err
	}
	if busy {
		return siteImportBusy()
	}
	return nil
}

func siteImportBusy() error {
	return apperr.Conflict("site_import_busy", "Another space of a site is being read or imported. Wait until it is done.")
}

// queueSiteRead inserts the run, queues its read and records both.
func (s *Service) queueSiteRead(ctx context.Context, tx pgx.Tx, c identity.Caller, run *ImportRun) error {
	var err error
	if run.JobID, err = s.jobs.EnqueueFor(ctx, tx, JobKindSiteRead, importPayload{RunID: run.ID}, c); err != nil {
		return err
	}
	// The run names its job, as every import does, so only that job may write it (D49).
	if _, err := tx.Exec(ctx, `INSERT INTO import_runs (id, kind, state, object_key, filename, created_by, source, source_site, job_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`, run.ID, run.Kind, run.State, run.objectKey, run.Filename, c.UserID, run.Source, run.SourceSiteAddress, run.JobID); err != nil {
		return err
	}
	if _, err := audit.Record(ctx, tx, c.Event("import.started", "import", run.ID.String(), "",
		map[string]any{"filename": run.Filename, "job": run.JobID, "import": run.ID, "source": run.Source})); err != nil {
		return err
	}
	_, err = outbox.Enqueue(ctx, tx, "import.started", map[string]any{"job_id": run.JobID, "import_id": run.ID, "space_id": run.SpaceID})
	return err
}

// RemoveSiteConnection wipes the token of a connection. Any administrator may: a token must not stay
// because the person who made it is gone or away, and the audit entry says whose it was and who
// removed it. A read that is running ends as failed, and its snapshot goes with it. A write that is
// running ends as failed and keeps what was read, so it can go on with a new token.
func (s *Service) RemoveSiteConnection(ctx context.Context, c identity.Caller, id uuid.UUID) error {
	if err := s.requireAdministrator(ctx, c); err != nil {
		return err
	}
	var run ImportRun
	var reading bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// The run is locked before its connection, as every other end of a run does it, so two of them
		// never wait for each other.
		if _, err := tx.Exec(ctx, `SELECT 1 FROM import_runs WHERE id = $1 FOR UPDATE`, id); err != nil {
			return err
		}
		var owner uuid.UUID
		err := tx.QueryRow(ctx, `DELETE FROM import_connections WHERE id = $1 RETURNING created_by`, id).Scan(&owner)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound()
		}
		if err != nil {
			return err
		}
		run, reading, err = s.stopSiteRun(ctx, tx, id, removedReason)
		if err != nil {
			return err
		}
		if err := s.stopSiteWrite(ctx, tx, c, id, removedWriteReason); err != nil {
			return err
		}
		if err := queueRunlessSnapshot(ctx, tx, id); err != nil {
			return err
		}
		_, err = audit.Record(ctx, tx, c.Event("import.connection_removed", "import", id.String(), "", map[string]any{"import": id, "owner": owner}))
		return err
	})
	if err == nil && reading {
		s.removeUpload(ctx, run)
	}
	return err
}

// queueRunlessSnapshot queues the removal of the snapshot of a connection that has no run, which a start
// whose commit failed may have left. It is called once the connection is gone, so no start can write it
// again.
func queueRunlessSnapshot(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	var hasRun bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM import_runs WHERE id = $1)`, id).Scan(&hasRun); err != nil || hasRun {
		return err
	}
	return storage.QueueDeletion(ctx, tx, siteObjectKey(id))
}

// notCounting leaves out a run that is reading only to count its report again. A count calls nothing,
// so nothing that ends the connection ends it.
const notCounting = `NOT COALESCE(report->'confluence' ? 'site', false)`

// stopSiteWrite ends the write of a run from a site, if one is running, as failed with the reason. Its
// snapshot stays, so it can go on where it stopped with a new token (spec 125, D50). The job that
// writes finds the run over before its next page. The end is recorded as the caller c.
func (s *Service) stopSiteWrite(ctx context.Context, tx pgx.Tx, c identity.Caller, id uuid.UUID, reason string) error {
	var spaceID *uuid.UUID
	err := tx.QueryRow(ctx, `UPDATE import_runs SET state = $2, finished_at = now(),
		report = report || jsonb_build_object('reason', $3::text) WHERE id = $1 AND source = $4 AND state = $5 RETURNING space_id`,
		id, importFailed, reason, SourceSite, importRunning).Scan(&spaceID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := wipeCredential(ctx, tx, id); err != nil {
		return err
	}
	object := spaceText(spaceID)
	if _, err := audit.Record(ctx, tx, c.Event("import.finished", "space", object, object, map[string]any{"import": id, "ok": false})); err != nil {
		return err
	}
	_, err = outbox.Enqueue(ctx, tx, "import.finished", map[string]any{"import_id": id, "space_id": spaceID})
	return err
}

// stopSiteRun ends the run of a connection that was taken away, if it is still being read, as failed
// with the reason, and says so.
func (s *Service) stopSiteRun(ctx context.Context, tx pgx.Tx, id uuid.UUID, reason string) (ImportRun, bool, error) {
	run, err := scanImport(tx.QueryRow(ctx, `SELECT `+importColumns+` FROM import_runs WHERE id = $1 AND source = $2 AND state = $3 AND `+notCounting+` FOR UPDATE`,
		id, SourceSite, importReading))
	if apperr.IsNotFound(err) {
		return ImportRun{}, false, nil
	}
	if err != nil {
		return ImportRun{}, false, err
	}
	// The snapshot goes with the end, as the upload of any run that cannot go on does (D49): the run no
	// longer points at it, and its removal is queued in the same transaction.
	// Who the accounts of the space are goes too: the clean-up takes no failed run without an upload (D21).
	if _, err = tx.Exec(ctx, `UPDATE import_runs SET state = $2, finished_at = now(), object_key = '', people_map = '{}',
		report = (report #- '{confluence,accounts}' #- '{confluence,groups}') || jsonb_build_object('reason', $3::text) WHERE id = $1`,
		id, importFailed, reason); err != nil {
		return ImportRun{}, false, err
	}
	if run.objectKey != "" {
		if err := storage.QueueDeletion(ctx, tx, run.objectKey); err != nil {
			return ImportRun{}, false, err
		}
	}
	return run, true, nil
}

// failSiteRun ends the read of a site that goes on no longer, in the caller's transaction, and wipes its
// token with it. A run that is not being read is left as it is: whatever ended it wiped the token.
func (s *Service) failSiteRun(ctx context.Context, tx pgx.Tx, id uuid.UUID, reason string) (ImportRun, bool, error) {
	run, reading, err := s.stopSiteRun(ctx, tx, id, reason)
	if err != nil || !reading {
		return run, reading, err
	}
	return run, true, wipeCredential(ctx, tx, id)
}

// The reasons that a read of a site ends for, besides the answers of the site.
const (
	// removedReason is what a read says when its connection was removed under it.
	removedReason = "The connection was removed, so the read stopped."
	// expiredReason is what a read says when its connection lived as long as it may.
	expiredReason = "The connection lived as long as it may, so the read stopped. Connect again to start over."
	// cancelledReason is what a read says when its job was cancelled before it began.
	cancelledReason = "The read was cancelled before it began."
	// removedWriteReason is what a write says when its connection was removed under it.
	removedWriteReason = "The connection was removed, so the import stopped. Give a token again to go on."
	// expiredWriteReason is what a write says when its connection lived as long as it may.
	expiredWriteReason = "The connection lived as long as it may, so the import stopped. Give a token again to go on."
	// creatorGoneReason is what a read says when the administrator who started it is none any more.
	creatorGoneReason = "The administrator who started this read is not an administrator any more, so the read stopped."
	// siteTooOftenReason is what a read says when the site asked for pauses or failed so often that the rests it was given are used up.
	siteTooOftenReason = "The site asked for pauses or failed too often, so the read stopped. Connect again to start over."
)

// purgeConnections wipes the tokens that nothing needs. Those of a read go once the run is no longer
// being read, or after a day when no run took them up. Those of a write go when the run is done, or
// after an hour in which the write was not started or did not go on. A read or a write whose
// connection lived past that day ends as failed first, so a token is never kept longer than
// connectionTTL.
func (s *Service) purgeConnections(ctx context.Context) error {
	// A run that cannot be ended now is not a reason to leave the tokens of the others: the sweep goes
	// on, and the errors are returned together.
	overdueErr := errors.Join(s.failOverdueReads(ctx), s.failOverdueWrites(ctx))
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error { return wipeUnneededConnections(ctx, tx) })
	return errors.Join(overdueErr, err)
}

// wipeUnneededConnections wipes the connections that nothing needs, and queues the removal of the
// snapshot of each that has no run: a start whose commit failed may have left one.
func wipeUnneededConnections(ctx context.Context, tx pgx.Tx) error {
	rows, err := tx.Query(ctx, `DELETE FROM import_connections c
		WHERE NOT c.for_write AND (EXISTS (SELECT 1 FROM import_runs r WHERE r.id = c.id AND r.state <> $1)
			OR (c.created_at < now() - $2::interval AND NOT EXISTS (SELECT 1 FROM import_runs r WHERE r.id = c.id AND r.state = $1)))
		OR c.for_write AND (NOT EXISTS (SELECT 1 FROM import_runs r WHERE r.id = c.id)
			OR EXISTS (SELECT 1 FROM import_runs r WHERE r.id = c.id AND (r.state = ANY($3)
				OR r.state = ANY($4) AND c.created_at < now() - $5::interval)))
		RETURNING c.id, EXISTS (SELECT 1 FROM import_runs r WHERE r.id = c.id)`,
		importReading, connectionTTL.String(), []string{importDone, importUndone}, []string{importReady, importFailed}, unusedTokenTTL.String())
	if err != nil {
		return err
	}
	var runless []uuid.UUID
	var id uuid.UUID
	var hasRun bool
	if _, err := pgx.ForEachRow(rows, []any{&id, &hasRun}, func() error {
		if !hasRun {
			runless = append(runless, id)
		}
		return nil
	}); err != nil {
		return err
	}
	for _, id := range runless {
		if err := storage.QueueDeletion(ctx, tx, siteObjectKey(id)); err != nil {
			return err
		}
	}
	return nil
}

// siteObjectKey is where the snapshot of the run that a connection starts lies.
func siteObjectKey(connection uuid.UUID) string { return "imports/" + connection.String() }

// failOverdueReads ends the reads of a site whose connection is older than connectionTTL, the oldest
// first. It goes on after a read it cannot end, and returns what failed, each with the run it was for.
func (s *Service) failOverdueReads(ctx context.Context) error {
	overdue, err := s.overdueRuns(ctx, importReading)
	if err != nil {
		return err
	}
	var failed []error
	for _, id := range overdue {
		if err := s.failOverdueRead(ctx, id); err != nil {
			failed = append(failed, fmt.Errorf("ending the read of import %s past its day: %w", id, err))
		}
	}
	return errors.Join(failed...)
}

// overdueRuns are the runs of a site in a state whose connection is older than connectionTTL, the
// oldest first. A count of a report is left out: it calls nothing.
func (s *Service) overdueRuns(ctx context.Context, state string) ([]uuid.UUID, error) {
	rows, err := s.pool.Query(ctx, `SELECT r.id FROM import_runs r JOIN import_connections c ON c.id = r.id
		WHERE r.source = $1 AND r.state = $2 AND c.created_at < now() - $3::interval AND ($2 = $4 OR NOT COALESCE(r.report->'confluence' ? 'site', false))
		ORDER BY r.created_at`, SourceSite, state, connectionTTL.String(), importRunning)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

// failOverdueWrites ends the writes of a site whose connection is older than connectionTTL. They keep
// their snapshot and can go on with a new token.
func (s *Service) failOverdueWrites(ctx context.Context) error {
	overdue, err := s.overdueRuns(ctx, importRunning)
	if err != nil {
		return err
	}
	var failed []error
	for _, id := range overdue {
		err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			var owner uuid.UUID
			if err := tx.QueryRow(ctx, `SELECT created_by FROM import_runs WHERE id = $1 FOR UPDATE`, id).Scan(&owner); err != nil {
				return err
			}
			c := identity.Caller{UserID: owner, Meta: identity.RequestMeta{RequestID: "task-purge-imports"}}
			return s.stopSiteWrite(ctx, tx, c, id, expiredWriteReason)
		})
		if err != nil {
			failed = append(failed, fmt.Errorf("ending the write of import %s past its day: %w", id, err))
		}
	}
	return errors.Join(failed...)
}

// failOverdueRead ends one read of a site whose connection lived past its day, and wipes its token.
func (s *Service) failOverdueRead(ctx context.Context, id uuid.UUID) error {
	var run ImportRun
	var reading bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		if run, reading, err = s.failSiteRun(ctx, tx, id, expiredReason); err != nil || !reading {
			return err
		}
		return s.recordPurge(ctx, tx, run)
	})
	if err == nil && reading {
		s.removeUpload(ctx, run)
	}
	return err
}

// settleSiteRead is told of a read of a site that a stopped worker left, or that failed. A first
// read that still has its connection goes on in a fresh job, up to maxResumes times; any other ends
// as failed with its token wiped. A job of any other import is left as it was.
func (s *Service) settleSiteRead(ctx context.Context, tx pgx.Tx, j jobs.Job) error {
	var in importPayload
	if err := json.Unmarshal(j.Payload, &in); err != nil {
		return nil
	}
	if locked, err := lockRun(ctx, tx, in.RunID, forWrite); err != nil || !locked {
		return err
	}
	// Only the job that owns the run settles it (D49): a job that was left behind by another one, which
	// the run names now, neither takes the read up again nor ends it.
	var firstRead bool
	var createdBy uuid.UUID
	err := tx.QueryRow(ctx, `SELECT NOT (report ? 'confluence'), created_by FROM import_runs
		WHERE id = $1 AND source = $2 AND state = $3 AND `+ownedBy("$4"),
		in.RunID, SourceSite, importReading, j.ID).Scan(&firstRead, &createdBy)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !firstRead {
		return nil
	}
	if err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `UPDATE import_connections SET resumes = resumes + 1 WHERE id = $1 AND resumes < $2`, in.RunID, maxResumes)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 1 {
		return s.queueSiteResume(ctx, tx, in.RunID, callerOf(createdBy, j))
	}
	_, _, err = s.failSiteRun(ctx, tx, in.RunID, interruptedReason)
	return err
}

// queueSiteResume queues the job that takes a read of a site up again after a rest, and names it as the
// job that may write the run now (D49).
func (s *Service) queueSiteResume(ctx context.Context, tx pgx.Tx, runID uuid.UUID, c identity.Caller) error {
	next, err := s.jobs.EnqueueIn(ctx, tx, JobKindSiteRead, importPayload{RunID: runID}, c, resumeRest)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE import_runs SET job_id = $2 WHERE id = $1`, runID, next)
	return err
}

// settleSiteImportRead settles a job of a site that did not end well: a first read is taken up again or
// ends with its token wiped (spec 125), and a count of its report goes back to the report it had, as any
// count does (spec 119, D49).
func (s *Service) settleSiteImportRead(ctx context.Context, tx pgx.Tx, j jobs.Job) error {
	var in importPayload
	if err := json.Unmarshal(j.Payload, &in); err != nil {
		return s.settleRead(ctx, tx, j)
	}
	counting, err := isCounting(ctx, tx, in.RunID)
	if err != nil {
		return err
	}
	if counting {
		return s.settleRead(ctx, tx, j)
	}
	return s.settleSiteRead(ctx, tx, j)
}

// interruptedReason is what a read says when it was stopped more often than it is taken up again.
const interruptedReason = "The read stopped too often and was not taken up again. Connect again to start over."

// cancelSiteRead is told that a job that was to read a site was cancelled before it began. Nothing will
// read with the token now, so the run of a first read ends as failed and the token is wiped, in the
// transaction of the cancel, and not when the clean-up finds the run hours later. A cancelled count of
// the report goes back to the report it had (spec 119, D49).
func (s *Service) cancelSiteRead(ctx context.Context, tx pgx.Tx, j jobs.Job) error {
	var in importPayload
	if err := json.Unmarshal(j.Payload, &in); err != nil {
		return nil
	}
	counting, err := isCounting(ctx, tx, in.RunID)
	if err != nil {
		return err
	}
	if counting {
		return s.settleRead(ctx, tx, j)
	}
	_, _, err = s.failSiteRun(ctx, tx, in.RunID, cancelledReason)
	return err
}

// isCounting says whether a run has its report already, so that its read is a count of it.
func isCounting(ctx context.Context, tx pgx.Tx, runID uuid.UUID) (bool, error) {
	var counting bool
	err := tx.QueryRow(ctx, `SELECT COALESCE(report ? 'confluence', false) FROM import_runs WHERE id = $1`, runID).Scan(&counting)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return counting, err
}

// retrySiteRead refuses to put a failed job that read a site back in the queue when its run is over,
// or goes on in another job: a second job would read with the token at the same time as the first. The
// run is locked before it is tested, so of two retries at once the second sees the job of the first,
// and the run names the job that was put back (spec 119, D49).
func (s *Service) retrySiteRead(ctx context.Context, tx pgx.Tx, j jobs.Job) error {
	var in importPayload
	if err := json.Unmarshal(j.Payload, &in); err != nil {
		return nil
	}
	if locked, err := lockRun(ctx, tx, in.RunID, forWrite); err != nil || !locked {
		return err
	}
	reading, goesOn, err := runOfRetriedJob(ctx, tx, in.RunID, importReading, JobKindSiteRead, j.ID)
	if err != nil {
		return err
	}
	if !reading || goesOn {
		return apperr.Conflict("site_read_over", "This read is over, or goes on in another job, so this job is not put back.")
	}
	_, err = tx.Exec(ctx, `UPDATE import_runs SET job_id = $2 WHERE id = $1`, in.RunID, j.ID)
	return err
}

// runOfRetriedJob says whether a run is still in state, and whether a job of kind other than the one
// that is put back is queued or running for it (spec 119, D49).
func runOfRetriedJob(ctx context.Context, tx pgx.Tx, run uuid.UUID, state, kind string, retried uuid.UUID) (inState, goesOn bool, err error) {
	err = tx.QueryRow(ctx, `SELECT r.state = $2, EXISTS (SELECT 1 FROM jobs WHERE kind = $3 AND status IN ('queued', 'running')
		AND payload->>'run_id' = r.id::text AND id <> $4) FROM import_runs r WHERE r.id = $1`,
		run, state, kind, retried).Scan(&inState, &goesOn)
	return inState, goesOn, err
}

// siteReadStopped settles the end of a read of a site that did not come to its end. A read that was
// handed over, whose connection was removed, or whose run another job has now, ends nothing here. One that was cut short by a stop
// of the worker keeps its snapshot, for the job that goes on from it: its job fails, and the settling of a
// failed job (settleSiteRead) takes the read up again a few times, after a short rest, before it ends. One
// that stopped because the site was too busy or too poorly to go on now keeps its snapshot too, and its job
// rests for half an hour (siteRest) and is taken again, up to maxSiteRests times (the reader counts them).
// Any other ends the run as failed, which wipes the token with it.
func (s *Service) siteReadStopped(ctx context.Context, j jobs.Job, run ImportRun, result *ImportResult, err error) (any, error) {
	var siteErr *confluenceapi.Error
	switch {
	case errors.Is(err, errHandedOver), errors.Is(err, errSiteRemoved), errors.Is(err, errNotOwned):
		return result, nil
	case ctx.Err() != nil:
		return result, err
	case errors.As(err, &siteErr) && siteErr.Resumable():
		// The site is given its rest: the same job goes back to the queue and is taken again later.
		return result, jobs.NotYetFor(siteRest)
	}
	if _, ok := apperr.As(err); !ok {
		// The error is not shown: it is not made for a person, and the log has it.
		s.log.Error("reading a site failed", "error", err, "import", run.ID)
		err = apperr.Invalid("The read stopped because of an error on this side. The log has it.")
	}
	// The snapshot goes with the end: a read of a site that failed is not taken up again, the person connects again.
	_, endErr := s.endImport(ctx, j, run, result, endsRead(importFailed, err).withoutUpload())
	return result, errors.Join(err, endErr)
}
