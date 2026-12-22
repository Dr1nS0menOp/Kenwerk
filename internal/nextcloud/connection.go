// SPDX-License-Identifier: Apache-2.0

package nextcloud

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/outbox"
	"github.com/kenwerk/kenwerk/internal/settings"
)

// Who may link an account, and where the connection is offered (PLT-196).
const (
	LinkEveryoneButGuests = "everyone_but_guests"
	LinkChosenGroups      = "chosen_groups"
	SpacesEvery           = "every"
	SpacesChosen          = "chosen"
)

// The limits of the form (spec 127, "The connection").
const (
	maxNameRunes     = 60
	maxClientIDRunes = 255
	maxLinkGroups    = 100
	maxSpaces        = 500
	defaultShareDays = 30
	maxShareDays     = 365
	// failuresBeforeNotReachable is how many failed checks in a row change the status (Failure modes).
	failuresBeforeNotReachable = 3
)

// Connection is the Nextcloud connection as the administration shows it. It never holds the
// client secret, its sealed form or its length.
type Connection struct {
	ID                    uuid.UUID      `json:"id"`
	Kind                  string         `json:"kind"`
	Name                  string         `json:"name"`
	Address               string         `json:"address"`
	ClientID              string         `json:"client_id"`
	ClientSecretSet       bool           `json:"client_secret_set"`
	ClientSecretLocked    *settings.Lock `json:"client_secret_locked"`
	InternalNetwork       bool           `json:"internal_network"`
	LinkWho               string         `json:"link_who"`
	LinkGroups            []uuid.UUID    `json:"link_groups"`
	SpacesWhere           string         `json:"spaces_where"`
	Spaces                []uuid.UUID    `json:"spaces"`
	AllowCopy             bool           `json:"allow_copy"`
	ShareLinks            bool           `json:"share_links"`
	ShareMaxDays          int            `json:"share_max_days"`
	SharePasswordRequired bool           `json:"share_password_required"`
	Status                string         `json:"status"`
	Version               string         `json:"version"`
	CheckedAt             *time.Time     `json:"checked_at"`
	LinkedAccounts        int            `json:"linked_accounts"`
	failedChecks          int
	sealedSecret          []byte
}

// Change is what a system administrator saves for the connection. The secret is never read back:
// the form says whether to keep, replace or remove it (spec 098, D2).
type Change struct {
	Name                  string                `json:"name"`
	Address               string                `json:"address"`
	ClientID              string                `json:"client_id"`
	ClientSecret          settings.SecretChange `json:"client_secret"`
	InternalNetwork       bool                  `json:"internal_network"`
	LinkWho               string                `json:"link_who"`
	LinkGroups            []uuid.UUID           `json:"link_groups"`
	SpacesWhere           string                `json:"spaces_where"`
	Spaces                []uuid.UUID           `json:"spaces"`
	AllowCopy             bool                  `json:"allow_copy"`
	ShareLinks            bool                  `json:"share_links"`
	ShareMaxDays          int                   `json:"share_max_days"`
	SharePasswordRequired bool                  `json:"share_password_required"`
}

// safeFields keep their values in the audit row; the secret is recorded only as changed.
var safeFields = settings.SafeFields{"name", "address", "client_id", "internal_network", "link_who", "link_groups",
	"spaces_where", "spaces", "allow_copy", "share_links", "share_max_days", "share_password_required"}

const selectConnection = `SELECT c.id, c.kind, c.name, c.base_url, c.client_id, c.client_secret_sealed, c.internal_network,
	c.link_groups, c.spaces, c.allow_copy, c.share_links, c.share_max_days, c.share_password_required, c.status,
	c.failed_checks, c.version, c.checked_at, (SELECT count(*) FROM tool_accounts a WHERE a.connection_id = c.id)
	FROM tool_connections c`

func scanConnection(row pgx.Row) (Connection, error) {
	var c Connection
	err := row.Scan(&c.ID, &c.Kind, &c.Name, &c.Address, &c.ClientID, &c.sealedSecret, &c.InternalNetwork,
		&c.LinkGroups, &c.Spaces, &c.AllowCopy, &c.ShareLinks, &c.ShareMaxDays, &c.SharePasswordRequired, &c.Status,
		&c.failedChecks, &c.Version, &c.CheckedAt, &c.LinkedAccounts)
	if err != nil {
		return Connection{}, err
	}
	c.LinkWho, c.SpacesWhere = LinkEveryoneButGuests, SpacesEvery
	if c.LinkGroups != nil {
		c.LinkWho = LinkChosenGroups
	} else {
		c.LinkGroups = []uuid.UUID{}
	}
	if c.Spaces != nil {
		c.SpacesWhere = SpacesChosen
	} else {
		c.Spaces = []uuid.UUID{}
	}
	return c, nil
}

// withSecretState fills in whether a secret is in force and what locks it.
func (s *Service) withSecretState(c Connection) Connection {
	c.ClientSecretLocked = s.o.SecretLock
	c.ClientSecretSet = c.sealedSecret != nil
	if s.o.SecretLock != nil {
		c.ClientSecretSet = s.o.EnvironmentSecret != ""
	}
	return c
}

// List shows the connections, which in these waves is one at most.
func (s *Service) List(ctx context.Context) ([]Connection, error) {
	rows, err := s.pool.Query(ctx, selectConnection+" ORDER BY c.created_at")
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Connection, error) { return scanConnection(r) })
	if err != nil {
		return nil, err
	}
	out := make([]Connection, 0, len(list))
	for _, c := range list {
		out = append(out, s.withSecretState(c))
	}
	return out, nil
}

// current is the one connection, or errNoConnection.
func (s *Service) current(ctx context.Context, q db.Querier) (Connection, error) {
	c, err := scanConnection(q.QueryRow(ctx, selectConnection+" WHERE c.kind = $1", Kind))
	if errors.Is(err, pgx.ErrNoRows) {
		return Connection{}, errNoConnection()
	}
	return c, err
}

// byID reads one connection.
func (s *Service) byID(ctx context.Context, q db.Querier, id uuid.UUID) (Connection, error) {
	return oneConnection(ctx, q, selectConnection+" WHERE c.id = $1", id)
}

// lockedByID reads one connection and holds its row until the transaction ends.
func (s *Service) lockedByID(ctx context.Context, tx pgx.Tx, id uuid.UUID) (Connection, error) {
	return oneConnection(ctx, tx, selectConnection+" WHERE c.id = $1 FOR UPDATE OF c", id)
}

func oneConnection(ctx context.Context, q db.Querier, query string, id uuid.UUID) (Connection, error) {
	c, err := scanConnection(q.QueryRow(ctx, query, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Connection{}, apperr.NotFound()
	}
	return c, err
}

// secret is the client secret in force for a connection: the environment's when it locks it.
func (s *Service) secret(c Connection) (string, error) {
	if s.o.SecretLock != nil {
		return s.o.EnvironmentSecret, nil
	}
	if c.sealedSecret == nil {
		return "", nil
	}
	plain, err := s.o.Sealer.Open(c.sealedSecret, ClientSecretContext(c.ID.String()))
	if err != nil {
		// The error names the secret, never its value.
		return "", errors.New("nextcloud: the client secret does not open")
	}
	return string(plain), nil
}

// clean checks a change and returns it cleaned, with the address as it is stored.
func (s *Service) clean(ch Change) (Change, error) {
	ch.Name, ch.ClientID = strings.TrimSpace(ch.Name), strings.TrimSpace(ch.ClientID)
	if ch.Name == "" || !oneLineOf(ch.Name, maxNameRunes) {
		return ch, apperr.Invalid("The name is one line of 1 to 60 characters.")
	}
	u, err := s.o.Outward.ConnectionTarget(strings.TrimSpace(ch.Address), ch.InternalNetwork)
	if err != nil {
		return ch, err
	}
	ch.Address = strings.TrimRight(u.String(), "/")
	if ch.ClientID == "" || !oneLineOf(ch.ClientID, maxClientIDRunes) || strings.ContainsAny(ch.ClientID, " \t") {
		return ch, apperr.Invalid("The client ID is one word of at most 255 characters, as Nextcloud shows it.")
	}
	if err := settings.CheckSecret(ch.ClientSecret, "client secret"); err != nil {
		return ch, err
	}
	return cleanReach(ch)
}

// cleanReach checks who may link an account.
func cleanReach(ch Change) (Change, error) {
	switch ch.LinkWho {
	case LinkEveryoneButGuests:
		ch.LinkGroups = nil
	case LinkChosenGroups:
		if len(ch.LinkGroups) == 0 || len(ch.LinkGroups) > maxLinkGroups {
			return ch, apperr.Invalid("Choose 1 to 100 groups whose members may link an account.")
		}
	default:
		return ch, apperr.Invalid("Say who may link an account: everyone but guests, or chosen groups.")
	}
	return cleanWhere(ch)
}

// cleanWhere checks where the connection is offered and how long share links last.
func cleanWhere(ch Change) (Change, error) {
	switch ch.SpacesWhere {
	case SpacesEvery:
		ch.Spaces = nil
	case SpacesChosen:
		if len(ch.Spaces) == 0 || len(ch.Spaces) > maxSpaces {
			return ch, apperr.Invalid("Choose 1 to 500 spaces where the connection is offered.")
		}
	default:
		return ch, apperr.Invalid("Say where the connection is offered: every space, or chosen spaces.")
	}
	if ch.ShareMaxDays == 0 {
		ch.ShareMaxDays = defaultShareDays
	}
	if ch.ShareMaxDays < 1 || ch.ShareMaxDays > maxShareDays {
		return ch, apperr.Invalid("Share links last at most 1 to 365 days.")
	}
	return ch, nil
}

func oneLineOf(text string, limit int) bool {
	return utf8.RuneCountInString(text) <= limit && !strings.ContainsAny(text, "\r\n\x00")
}

// auditFields are the fields a change compares; the secret is its sealed form, so it shows as
// changed exactly when a new one was sealed or it was removed, never with a value.
func auditFields(c Connection) map[string]any {
	return map[string]any{"name": c.Name, "address": c.Address, "client_id": c.ClientID, "client_secret": c.sealedSecret,
		"internal_network": c.InternalNetwork, "link_who": c.LinkWho, "link_groups": c.LinkGroups,
		"spaces_where": c.SpacesWhere, "spaces": c.Spaces, "allow_copy": c.AllowCopy, "share_links": c.ShareLinks,
		"share_max_days": c.ShareMaxDays, "share_password_required": c.SharePasswordRequired}
}

func applyChange(c *Connection, ch Change) {
	c.Name, c.Address, c.ClientID, c.InternalNetwork = ch.Name, ch.Address, ch.ClientID, ch.InternalNetwork
	c.LinkWho, c.LinkGroups, c.SpacesWhere, c.Spaces = ch.LinkWho, ch.LinkGroups, ch.SpacesWhere, ch.Spaces
	c.AllowCopy, c.ShareLinks, c.ShareMaxDays, c.SharePasswordRequired = ch.AllowCopy, ch.ShareLinks, ch.ShareMaxDays, ch.SharePasswordRequired
}

var errNeedsSecret = apperr.Invalid("A connection needs the client secret of its OAuth client in Nextcloud.")

// errMovedUnderLock refuses a move while the operator's setting holds the secret: that secret
// belongs to the OAuth client at the current address, and would go to the new server at the first
// check (D50).
var errMovedUnderLock = apperr.Invalid("The client secret comes from KENWERK_NEXTCLOUD_CLIENT_SECRET, which belongs to " +
	"the current address and client ID. To move the connection, the operator first removes that setting; then enter the " +
	"new address with the new secret here, and the operator may set the new secret again after the move.")

// Add connects a Nextcloud. The route makes sure the caller is a system administrator who logged in
// again and gave a second factor; one Nextcloud per instance (D24).
func (s *Service) Add(ctx context.Context, c identity.Caller, ch Change) (Connection, error) {
	clean, err := s.clean(ch)
	if err != nil {
		return Connection{}, err
	}
	id := ids.New()
	var sealed []byte
	if s.o.SecretLock == nil {
		if clean.ClientSecret.Action != settings.SecretSet {
			return Connection{}, errNeedsSecret
		}
		if sealed, err = s.o.Sealer.Seal([]byte(clean.ClientSecret.Value), ClientSecretContext(id.String())); err != nil {
			return Connection{}, err
		}
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO tool_connections (id, kind, name, base_url, client_id, client_secret_sealed,
			internal_network, link_groups, spaces, allow_copy, share_links, share_max_days, share_password_required)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)`,
			id, Kind, clean.Name, clean.Address, clean.ClientID, sealed, clean.InternalNetwork, clean.LinkGroups, clean.Spaces,
			clean.AllowCopy, clean.ShareLinks, clean.ShareMaxDays, clean.SharePasswordRequired)
		if db.IsUniqueViolation(err) {
			return apperr.Conflict("connection_exists", "A Nextcloud is already connected. Change that one, or remove it first.")
		}
		if err != nil {
			return err
		}
		after := Connection{sealedSecret: sealed}
		applyChange(&after, clean)
		changes, err := settings.Changes(map[string]any{}, auditFields(after), safeFields)
		if err != nil {
			return err
		}
		_, err = audit.Record(ctx, tx, c.Event(ActionConnectionAdded, "tool_connection", id.String(), "",
			map[string]any{"kind": Kind, "changes": changes}))
		return err
	})
	if err != nil {
		return Connection{}, err
	}
	return s.get(ctx, id)
}

func (s *Service) get(ctx context.Context, id uuid.UUID) (Connection, error) {
	conn, err := s.byID(ctx, s.pool, id)
	if err != nil {
		return Connection{}, err
	}
	return s.withSecretState(conn), nil
}

// sameServer says whether two addresses reach the same server: scheme, host and port. A path that
// changes keeps the server; another server does not get the secret or anyone's tokens (D50).
func sameServer(a, b string) bool {
	ua, errA := url.Parse(a)
	ub, errB := url.Parse(b)
	if errA != nil || errB != nil {
		return false
	}
	return ua.Scheme == ub.Scheme && strings.EqualFold(ua.Hostname(), ub.Hostname()) && portOrDefault(ua) == portOrDefault(ub)
}

// movedFrom says whether a change moves the connection to another server or another OAuth client.
func movedFrom(before, after Connection) bool {
	return !sameServer(before.Address, after.Address) || before.ClientID != after.ClientID
}

func portOrDefault(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	if u.Scheme == "http" {
		return "80"
	}
	return "443"
}

// Change stores a change of the connection. When it moves to another server or another OAuth
// client, the stored secret is not kept and every linked account is removed: their tokens belong
// to the old one, and no other server may receive them (D50).
func (s *Service) Change(ctx context.Context, c identity.Caller, id uuid.UUID, ch Change) (Connection, error) {
	clean, err := s.clean(ch)
	if err != nil {
		return Connection{}, err
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		before, err := s.lockedByID(ctx, tx, id)
		if err != nil {
			return err
		}
		after := before
		applyChange(&after, clean)
		if after.sealedSecret, err = s.nextSecret(before, after, clean.ClientSecret); err != nil {
			return err
		}
		removed, err := storeChange(ctx, tx, before, after)
		if err != nil {
			return err
		}
		changes, err := settings.Changes(auditFields(before), auditFields(after), safeFields)
		if err != nil {
			return err
		}
		_, err = audit.Record(ctx, tx, c.Event(ActionConnectionChanged, "tool_connection", id.String(), "",
			map[string]any{"kind": Kind, "changes": changes, "accounts_removed": removed}))
		return err
	})
	if err != nil {
		return Connection{}, err
	}
	return s.get(ctx, id)
}

// nextSecret is the sealed secret after a change: kept, replaced or removed as the form says, and
// none at all while the environment holds it. A connection is never left without one, and one that
// moved to another server or client needs the secret again: no secret, stored or set by the
// operator, is ever sent to another server than the one it was given for (D50).
func (s *Service) nextSecret(before, after Connection, change settings.SecretChange) ([]byte, error) {
	moved := movedFrom(before, after)
	if s.o.SecretLock != nil {
		if moved {
			return nil, errMovedUnderLock
		}
		return before.sealedSecret, nil
	}
	if moved {
		if change.Action != settings.SecretSet {
			return nil, apperr.Invalid("Another address or client ID needs the client secret again: " +
				"the stored one is never sent to another server.")
		}
		before.sealedSecret = nil
	}
	sealed, err := settings.NewSealed(s.o.Sealer, before.sealedSecret, change, ClientSecretContext(before.ID.String()))
	if err != nil {
		return nil, err
	}
	if sealed == nil {
		return nil, errNeedsSecret
	}
	return sealed, nil
}

// storeChange writes a change. A connection that moved loses every linked account, since their
// tokens belong to the old server or client, and starts again as not checked (D50).
func storeChange(ctx context.Context, tx pgx.Tx, before, after Connection) (int64, error) {
	moved := movedFrom(before, after)
	removed := int64(0)
	if moved {
		tag, err := tx.Exec(ctx, "DELETE FROM tool_accounts WHERE connection_id = $1", after.ID)
		if err != nil {
			return 0, err
		}
		removed = tag.RowsAffected()
	}
	_, err := tx.Exec(ctx, `UPDATE tool_connections SET name = $2, base_url = $3, client_id = $4,
		client_secret_sealed = $5, internal_network = $6, link_groups = $7, spaces = $8, allow_copy = $9,
		share_links = $10, share_max_days = $11, share_password_required = $12, updated_at = now(),
		status = CASE WHEN $13 THEN 'not_checked' ELSE status END, failed_checks = CASE WHEN $13 THEN 0 ELSE failed_checks END
		WHERE id = $1`, after.ID, after.Name, after.Address, after.ClientID, after.sealedSecret, after.InternalNetwork,
		after.LinkGroups, after.Spaces, after.AllowCopy, after.ShareLinks, after.ShareMaxDays, after.SharePasswordRequired,
		moved)
	return removed, err
}

// Remove disconnects the Nextcloud: every person's tokens for it go with it, in the same
// transaction, and an outbox event lets the modules that show cards drop what they keep.
func (s *Service) Remove(ctx context.Context, c identity.Caller, id uuid.UUID) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		conn, err := s.lockedByID(ctx, tx, id)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM tool_accounts WHERE connection_id = $1", id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM tool_connections WHERE id = $1", id); err != nil {
			return err
		}
		if _, err := audit.Record(ctx, tx, c.Event(ActionConnectionRemoved, "tool_connection", id.String(), "",
			map[string]any{"kind": Kind, "name": conn.Name, "linked_accounts": conn.LinkedAccounts})); err != nil {
			return err
		}
		_, err = outbox.Enqueue(ctx, tx, ActionConnectionRemoved, map[string]any{"object_id": id.String(), "kind": Kind})
		return err
	})
}

// Check reads the version Nextcloud reports from status.php and records whether it answers. The
// status changes to Not reachable only after three failed checks in a row, never after one.
func (s *Service) Check(ctx context.Context, c identity.Caller, id uuid.UUID) (Connection, error) {
	conn, err := s.byID(ctx, s.pool, id)
	if err != nil {
		return Connection{}, err
	}
	base, err := url.Parse(conn.Address)
	if err != nil {
		return Connection{}, err
	}
	version, reason := readStatus(ctx, s.client(base, conn.InternalNetwork), base)
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if reason == "" {
			if _, err := tx.Exec(ctx, `UPDATE tool_connections SET version = $2, failed_checks = 0, checked_at = now(),
				status = CASE WHEN status = 'not_reachable' THEN 'not_checked' ELSE status END WHERE id = $1`, id, version); err != nil {
				return err
			}
		} else if _, err := tx.Exec(ctx, `UPDATE tool_connections SET failed_checks = failed_checks + 1, checked_at = now(),
			status = CASE WHEN failed_checks + 1 >= $2 THEN 'not_reachable' ELSE status END WHERE id = $1`,
			id, failuresBeforeNotReachable); err != nil {
			return err
		}
		details := map[string]any{"kind": Kind, "answers": reason == "", "version": version}
		if reason != "" {
			details["reason"] = reason
		}
		_, err := audit.Record(ctx, tx, c.Event(ActionConnectionChecked, "tool_connection", id.String(), "", details))
		return err
	})
	if err != nil {
		return Connection{}, err
	}
	return s.get(ctx, id)
}

// Answers says whether the last check found Nextcloud answering, so the sign-in of a Check is started
// only then.
func (c Connection) Answers() bool { return c.CheckedAt != nil && c.failedChecks == 0 }

// setStatus records what the sign-in of a check proved: Working, or Refused.
func (s *Service) setStatus(ctx context.Context, tx pgx.Tx, id uuid.UUID, status string) error {
	_, err := tx.Exec(ctx, "UPDATE tool_connections SET status = $2, failed_checks = 0, checked_at = now() WHERE id = $1", id, status)
	return err
}
