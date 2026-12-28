// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/outward"
	"github.com/kenwerk/kenwerk/internal/settings"
)

// The limits of the form (spec 127, part 1, "Write with {name}").
const (
	maxNameRunes  = 40
	maxModelRunes = 200
	maxGroups     = 100
	maxDailyLimit = 1000
	// MaxAtOnce is the most requests an installation can have at once.
	MaxAtOnce = 20
)

// Connection is the AI connection as the administration shows it. It never holds the key, its sealed
// form or its length.
type Connection struct {
	ID              uuid.UUID   `json:"id"`
	Kind            string      `json:"kind"`
	Name            string      `json:"name"`
	Address         string      `json:"address"`
	Model           string      `json:"model"`
	KeySet          bool        `json:"key_set"`
	InternalNetwork bool        `json:"internal_network"`
	Who             string      `json:"who"`
	Groups          []uuid.UUID `json:"groups"`
	DailyLimit      int         `json:"daily_limit"`
	AtOnce          int         `json:"at_once"`
	Enabled         bool        `json:"enabled"`
	noticeID        uuid.UUID
	sealedKey       []byte
}

// Change is what a system administrator saves. The key is never read back: the form says whether to
// keep, replace or remove it (spec 098, D2).
type Change struct {
	Kind            string                `json:"kind"`
	Name            string                `json:"name"`
	Address         string                `json:"address"`
	Model           string                `json:"model"`
	Key             settings.SecretChange `json:"key"`
	InternalNetwork bool                  `json:"internal_network"`
	Who             string                `json:"who"`
	Groups          []uuid.UUID           `json:"groups"`
	DailyLimit      int                   `json:"daily_limit"`
	AtOnce          int                   `json:"at_once"`
}

// safeFields keep their values in the audit row; the key is recorded only as changed.
var safeFields = settings.SafeFields{"kind", "name", "address", "model", "internal_network", "who", "groups", "daily_limit", "at_once"}

// errNoConnection answers the administration when no AI is connected.
func errNoConnection() error {
	return &apperr.Error{Kind: apperr.KindNotFound, Code: "no_connection", Message: "No AI is connected to this instance."}
}

const selectConnection = `SELECT id, kind, name, base_url, model, key_sealed, internal_network, groups, daily_limit, at_once,
	enabled, notice_id FROM ai_connections`

func readConnection(ctx context.Context, q db.Querier, query string) (Connection, error) {
	var c Connection
	err := q.QueryRow(ctx, query).Scan(&c.ID, &c.Kind, &c.Name, &c.Address, &c.Model, &c.sealedKey, &c.InternalNetwork, &c.Groups,
		&c.DailyLimit, &c.AtOnce, &c.Enabled, &c.noticeID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Connection{}, errNoConnection()
	}
	if err != nil {
		return Connection{}, err
	}
	c.Who = ChosenGroups
	if c.Groups == nil {
		c.Who, c.Groups = EveryoneButGuests, []uuid.UUID{}
	}
	return c, nil
}

// current is the one connection, or errNoConnection.
func (s *Service) current(ctx context.Context, q db.Querier) (Connection, error) {
	c, err := readConnection(ctx, q, selectConnection)
	c.KeySet = c.sealedKey != nil
	if s.o.KeyLock != nil {
		c.KeySet = s.o.EnvironmentKey != ""
	}
	return c, err
}

// Overview is what the section of the administration shows.
type Overview struct {
	Connection *Connection    `json:"connection"`
	KeyLocked  *settings.Lock `json:"key_locked"`
}

// Overview reads the connection for the administration, if there is one.
func (s *Service) Overview(ctx context.Context) (Overview, error) {
	out := Overview{KeyLocked: s.o.KeyLock}
	c, err := s.current(ctx, s.pool)
	if apperr.IsNotFound(err) {
		return out, nil
	}
	if err != nil {
		return Overview{}, err
	}
	out.Connection = &c
	return out, nil
}

// key is the key in force: the environment's when it locks it, and none when the model needs none.
// Every call to a provider asks for it here, so a connection that was stored before the operator set
// the key, or by another node, does not get it either (D86).
func (s *Service) key(c Connection) (string, error) {
	if s.o.KeyLock != nil {
		if !outward.SameServer(s.o.EnvironmentAddress, c.Address) {
			return "", errOtherServer
		}
		return s.o.EnvironmentKey, nil
	}
	if c.sealedKey == nil {
		return "", nil
	}
	plain, err := s.o.Sealer.Open(c.sealedKey, KeyContext(c.ID.String()))
	if err != nil {
		// The error names the key, never its value.
		return "", errors.New("ai: the key of the connection does not open")
	}
	return string(plain), nil
}

// isLine says whether text is one line of 1 to limit characters without control characters.
func isLine(text string, limit int) bool {
	return text != "" && utf8.ValidString(text) && utf8.RuneCountInString(text) <= limit && !strings.ContainsFunc(text, unicode.IsControl)
}

// clean checks a change and returns it cleaned, with the address as it is stored.
func (s *Service) clean(ch Change) (Change, error) {
	ch.Name, ch.Model = strings.TrimSpace(ch.Name), strings.TrimSpace(ch.Model)
	if ch.Kind != KindOpenAICompatible {
		return ch, apperr.Invalid("The kind of connection is openai_compatible.")
	}
	if !isLine(ch.Name, maxNameRunes) {
		return ch, apperr.Invalid("The name is one line of 1 to 40 characters.")
	}
	if !isLine(ch.Model, maxModelRunes) {
		return ch, apperr.Invalid("The model is one line of 1 to 200 characters, as the provider names it.")
	}
	u, err := s.o.Outward.ConnectionTarget(strings.TrimSpace(ch.Address), ch.InternalNetwork)
	if err != nil {
		return ch, err
	}
	ch.Address = strings.TrimRight(u.String(), "/")
	if err := settings.CheckSecret(ch.Key, "key"); err != nil {
		return ch, err
	}
	return cleanUse(ch)
}

// cleanUse checks who may use the AI and how much.
func cleanUse(ch Change) (Change, error) {
	switch ch.Who {
	case EveryoneButGuests:
		ch.Groups = nil
	case ChosenGroups:
		if len(ch.Groups) == 0 || len(ch.Groups) > maxGroups {
			return ch, apperr.Invalid("Choose 1 to 100 groups whose members may use the AI.")
		}
	default:
		return ch, apperr.Invalid("Say who may use the AI: everyone but guests, or chosen groups.")
	}
	if ch.DailyLimit < 1 || ch.DailyLimit > maxDailyLimit {
		return ch, apperr.Invalid("The limit per person is 1 to 1000 requests a day.")
	}
	if ch.AtOnce < 1 || ch.AtOnce > MaxAtOnce {
		return ch, apperr.Invalid("The number of requests at once is 1 to 20.")
	}
	return ch, nil
}

// errOtherServer refuses to use or store a connection with another server than the one the operator's
// key belongs to (D86).
var errOtherServer = apperr.Conflict("ai_key_other_server", "The key comes from KENWERK_AI_KEY and only goes to the server of "+
	"KENWERK_AI_ADDRESS, which is another one than this connection's. Nothing was sent. An administrator sets both to the same server.")

// nextKey is the sealed key after a change. No key, stored or set by the operator, is ever sent to
// another server than the one it was given for (D86).
func (s *Service) nextKey(before, after Connection, change settings.SecretChange) ([]byte, error) {
	moved := before.Address != "" && !outward.SameServer(before.Address, after.Address)
	if s.o.KeyLock != nil {
		if !outward.SameServer(s.o.EnvironmentAddress, after.Address) {
			return nil, errOtherServer
		}
		if moved {
			// The stored key is of the server before; it would come into force again without the lock.
			return nil, nil
		}
		return before.sealedKey, nil
	}
	if moved && before.sealedKey != nil && change.Action == settings.SecretKeep {
		return nil, apperr.Invalid("Another address needs the key again, or none: the stored one is never sent to another server.")
	}
	return settings.NewSealed(s.o.Sealer, before.sealedKey, change, KeyContext(after.ID.String()))
}

// auditFields are the fields a change compares; the key is its sealed form, so it shows only as changed.
func auditFields(c Connection) map[string]any {
	return map[string]any{"kind": c.Kind, "name": c.Name, "address": c.Address, "model": c.Model, "key": c.sealedKey,
		"internal_network": c.InternalNetwork, "who": c.Who, "groups": c.Groups, "daily_limit": c.DailyLimit, "at_once": c.AtOnce}
}

// after is the connection a change makes of before. A new address gets a new notice, so everyone is
// asked again (D87).
func (ch Change) after(before Connection) Connection {
	c := before
	if c.ID == uuid.Nil {
		c.ID = ids.New()
	}
	if before.Address != ch.Address {
		c.noticeID = ids.New()
	}
	c.Kind, c.Name, c.Address, c.Model, c.InternalNetwork = ch.Kind, ch.Name, ch.Address, ch.Model, ch.InternalNetwork
	c.Who, c.Groups, c.DailyLimit, c.AtOnce = ch.Who, ch.Groups, ch.DailyLimit, ch.AtOnce
	return c
}

// Save connects an AI or changes the one there is. A new connection is off. The route makes sure the
// caller is a system administrator who logged in again and gave a second factor.
func (s *Service) Save(ctx context.Context, c identity.Caller, ch Change) (Overview, error) {
	clean, err := s.clean(ch)
	if err != nil {
		return Overview{}, err
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		before, err := readConnection(ctx, tx, selectConnection+" FOR UPDATE")
		if err != nil && !apperr.IsNotFound(err) {
			return err
		}
		after := clean.after(before)
		if after.sealedKey, err = s.nextKey(before, after, clean.Key); err != nil {
			return err
		}
		if err := store(ctx, tx, after); err != nil {
			return err
		}
		fields := map[string]any{}
		if before.ID != uuid.Nil {
			fields = auditFields(before)
		}
		changes, err := settings.Changes(fields, auditFields(after), safeFields)
		if err != nil {
			return err
		}
		return recordConnection(ctx, tx, c, ActionConnectionChanged, after.ID, map[string]any{"changes": changes})
	})
	if err != nil {
		return Overview{}, err
	}
	return s.Overview(ctx)
}

// store writes the connection, and drops the acceptances of an address it no longer has.
func store(ctx context.Context, tx pgx.Tx, c Connection) error {
	_, err := tx.Exec(ctx, `INSERT INTO ai_connections (id, kind, name, base_url, model, key_sealed, internal_network, groups,
			daily_limit, at_once, notice_id) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		ON CONFLICT (id) DO UPDATE SET kind = EXCLUDED.kind, name = EXCLUDED.name, base_url = EXCLUDED.base_url,
			model = EXCLUDED.model, key_sealed = EXCLUDED.key_sealed, internal_network = EXCLUDED.internal_network,
			groups = EXCLUDED.groups, daily_limit = EXCLUDED.daily_limit, at_once = EXCLUDED.at_once,
			notice_id = EXCLUDED.notice_id, updated_at = now()`,
		c.ID, c.Kind, c.Name, c.Address, c.Model, c.sealedKey, c.InternalNetwork, c.Groups, c.DailyLimit, c.AtOnce, c.noticeID)
	if db.IsUniqueViolation(err) {
		return apperr.Conflict("connection_exists", "An AI was connected a moment ago. Load the page again to change it.")
	}
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "DELETE FROM ai_acceptances WHERE connection_id = $1 AND notice_id <> $2", c.ID, c.noticeID)
	return err
}

func recordConnection(ctx context.Context, tx pgx.Tx, c identity.Caller, action string, id uuid.UUID, details map[string]any) error {
	_, err := audit.Record(ctx, tx, c.Event(action, "ai_connection", id.String(), "", details))
	return err
}

// Switch turns the connection on or off. It is off until this turns it on (D86).
func (s *Service) Switch(ctx context.Context, c identity.Caller, enabled bool) (Overview, error) {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var id uuid.UUID
		err := tx.QueryRow(ctx, "UPDATE ai_connections SET enabled = $1, updated_at = now() RETURNING id", enabled).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNoConnection()
		}
		if err != nil {
			return err
		}
		return recordConnection(ctx, tx, c, ActionConnectionSwitched, id, map[string]any{"enabled": enabled})
	})
	if err != nil {
		return Overview{}, err
	}
	return s.Overview(ctx)
}

// Remove disconnects the AI: its key and every acceptance go with it.
func (s *Service) Remove(ctx context.Context, c identity.Caller) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var id uuid.UUID
		var name string
		err := tx.QueryRow(ctx, "DELETE FROM ai_connections RETURNING id, name").Scan(&id, &name)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNoConnection()
		}
		if err != nil {
			return err
		}
		return recordConnection(ctx, tx, c, ActionConnectionRemoved, id, map[string]any{"name": name})
	})
}

// Checked is what a check found: the model that answered and how long it took, or why it did not.
type Checked struct {
	Works        bool    `json:"works"`
	Model        string  `json:"model,omitempty"`
	Milliseconds int64   `json:"milliseconds"`
	Code         Failure `json:"code,omitempty"`
	Message      string  `json:"message,omitempty"`
}

// checkPrompt is all a check sends; it says nothing of the installation.
var checkPrompt = Prompt{Instructions: "Answer with the one word OK.", Text: "Is this connection working?"}

// Check sends one tiny request to the stored connection, whether it is on or off, and says what came
// back. It counts for nobody's limit; one check runs at a time on a node.
func (s *Service) Check(ctx context.Context, c identity.Caller) (Checked, error) {
	select {
	case s.checking <- struct{}{}:
		defer func() { <-s.checking }()
	default:
		return Checked{}, apperr.Busy("A check is already running. Try again in a moment.")
	}
	conn, err := s.current(ctx, s.pool)
	if err != nil {
		return Checked{}, err
	}
	provider, err := s.provider(conn, checkTimeout)
	if err != nil {
		return Checked{}, err
	}
	call, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	started := time.Now()
	length := 0
	model, err := provider.Write(call, checkPrompt, func(piece string) error {
		if length += len(piece); length > maxAnswerRunes {
			return FailTooLong
		}
		return nil
	})
	out := Checked{Works: err == nil, Model: model, Milliseconds: time.Since(started).Milliseconds()}
	var failure Failure
	if err != nil {
		if !errors.As(err, &failure) {
			return Checked{}, err
		}
		out.Code, out.Message = failure, failure.Message()
	}
	return out, pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		return recordConnection(ctx, tx, c, ActionConnectionChecked, conn.ID, map[string]any{"works": out.Works, "reason": string(out.Code)})
	})
}
