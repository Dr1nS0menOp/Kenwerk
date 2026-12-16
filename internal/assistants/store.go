// SPDX-License-Identifier: Apache-2.0

package assistants

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"time"

	"authelia.com/provider/oauth2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/ids"
)

// store keeps the state of the library in PostgreSQL. It never stores a code or token, only the
// digest of the signature the library derives from it, and of a stored request only the form
// values the later steps need: never a code, a code verifier or a refresh token.
type store struct {
	pool     db.Pool
	config   *oauth2.Config
	resource string
}

// keptForm are the form values of a request that later steps read: the redirect address and the
// scope for the code's exchange, and the challenge for PKCE.
var keptForm = []string{"redirect_uri", "scope", "resource", "code_challenge", "code_challenge_method", "response_type"}

// The grant of a request lives in its session.
const sessionGrant = "grant"

// digest is how a signature is kept.
func digest(signature string) string {
	sum := sha256.Sum256([]byte(signature))
	return hex.EncodeToString(sum[:])
}

// querier is a transaction or the pool.
type querier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

type txKey struct{}

// db is the transaction the library began for this request, or the pool.
func (s *store) db(ctx context.Context) querier {
	if tx, ok := ctx.Value(txKey{}).(pgx.Tx); ok {
		return tx
	}
	return s.pool
}

// inTx runs fn in the library's transaction when there is one, or in a transaction of its own.
func (s *store) inTx(ctx context.Context, fn func(pgx.Tx) error) error {
	if tx, ok := ctx.Value(txKey{}).(pgx.Tx); ok {
		return fn(tx)
	}
	return pgx.BeginFunc(ctx, s.pool, fn)
}

// BeginTX begins a transaction, or a savepoint inside the one the context already carries.
func (s *store) BeginTX(ctx context.Context) (context.Context, error) {
	var tx pgx.Tx
	var err error
	if outer, ok := ctx.Value(txKey{}).(pgx.Tx); ok {
		tx, err = outer.Begin(ctx)
	} else {
		tx, err = s.pool.Begin(ctx)
	}
	if err != nil {
		return ctx, err
	}
	return context.WithValue(ctx, txKey{}, tx), nil
}

// Commit commits the transaction of the context.
func (s *store) Commit(ctx context.Context) error {
	tx, ok := ctx.Value(txKey{}).(pgx.Tx)
	if !ok {
		return errors.New("assistants: no transaction to commit")
	}
	return tx.Commit(ctx)
}

// Rollback rolls back the transaction of the context.
func (s *store) Rollback(ctx context.Context) error {
	tx, ok := ctx.Value(txKey{}).(pgx.Tx)
	if !ok {
		return errors.New("assistants: no transaction to roll back")
	}
	return tx.Rollback(ctx)
}

// storedRequest is a request of the library as a row keeps it.
type storedRequest struct {
	ID                string          `json:"id"`
	RequestedAt       time.Time       `json:"requested_at"`
	ClientID          string          `json:"client_id"`
	RequestedScope    []string        `json:"requested_scope"`
	GrantedScope      []string        `json:"granted_scope"`
	RequestedAudience []string        `json:"requested_audience"`
	GrantedAudience   []string        `json:"granted_audience"`
	RequestedResource []string        `json:"requested_resource"`
	GrantedResource   []string        `json:"granted_resource"`
	Form              url.Values      `json:"form"`
	Session           json.RawMessage `json:"session"`
}

func encodeRequest(r oauth2.Requester) ([]byte, error) {
	form := url.Values{}
	for _, key := range keptForm {
		if v, ok := r.GetRequestForm()[key]; ok {
			form[key] = v
		}
	}
	session, err := json.Marshal(r.GetSession())
	if err != nil {
		return nil, err
	}
	return json.Marshal(storedRequest{ID: r.GetID(), RequestedAt: r.GetRequestedAt(), ClientID: r.GetClient().GetID(),
		RequestedScope: r.GetRequestedScopes(), GrantedScope: r.GetGrantedScopes(),
		RequestedAudience: r.GetRequestedAudience(), GrantedAudience: r.GetGrantedAudience(),
		RequestedResource: r.GetRequestedResource(), GrantedResource: r.GetGrantedResource(),
		Form: form, Session: session})
}

// decodeRequest rebuilds a request, its session hydrated into the one the library gave, and its
// app looked up again, so a removed app's codes and tokens stop working.
func (s *store) decodeRequest(ctx context.Context, raw []byte, session oauth2.Session) (*oauth2.Request, error) {
	var in storedRequest
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	if session != nil && len(in.Session) > 0 {
		if err := json.Unmarshal(in.Session, session); err != nil {
			return nil, err
		}
	}
	c, err := oauth2.GetClient(ctx, s.config, s, in.ClientID)
	if err != nil {
		return nil, err
	}
	return &oauth2.Request{ID: in.ID, RequestedAt: in.RequestedAt, Client: c, RequestedScope: in.RequestedScope,
		GrantedScope: in.GrantedScope, RequestedAudience: in.RequestedAudience, GrantedAudience: in.GrantedAudience,
		RequestedResource: in.RequestedResource, GrantedResource: in.GrantedResource, Form: in.Form, Session: session}, nil
}

// grantOf is the grant a request belongs to, from its session.
func grantOf(r oauth2.Requester) (uuid.UUID, error) {
	session, ok := r.GetSession().(*oauth2.DefaultSession)
	if !ok || session == nil {
		return uuid.Nil, errors.New("assistants: a request without its session")
	}
	raw, _ := session.Extra[sessionGrant].(string)
	return uuid.Parse(raw)
}

// expiresAt is when a token of the request ends, or after fallback when the session says nothing.
func expiresAt(r oauth2.Requester, kind oauth2.TokenType, fallback time.Duration) time.Time {
	if at := r.GetSession().GetExpiresAt(kind); !at.IsZero() {
		return at
	}
	return time.Now().UTC().Add(fallback)
}

// GetClient finds an app an administrator added. An app known by its published details is not
// found here: the library resolves it through the resolver, which reads the stored document.
func (s *store) GetClient(ctx context.Context, id string) (oauth2.Client, error) {
	var name string
	var redirects []string
	var trusted bool
	err := s.db(ctx).QueryRow(ctx, `SELECT name, redirect_uris, trusted_admin FROM assistant_clients
		WHERE client_id = $1 AND kind = 'registered' AND removed_at IS NULL`, id).Scan(&name, &redirects, &trusted)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, oauth2.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return newClient(id, name, KindRegistered, redirects, trusted, s.resource), nil
}

// errNoClientAssertions answers the parts of the library's client manager that Kenwerk never
// reaches: every app is public, so no app authenticates with a signed assertion, and nothing
// registers itself (spec 096, D8).
var errNoClientAssertions = errors.New("assistants: apps are public and never sign an assertion")

func (s *store) ClientAssertionJWTValid(context.Context, string, string) error {
	return errNoClientAssertions
}

func (s *store) SetClientAssertionJWT(context.Context, string, string, time.Time) error {
	return errNoClientAssertions
}

func (s *store) CreateClient(context.Context, oauth2.Client) error         { return oauth2.ErrNotFound }
func (s *store) UpdateClient(context.Context, string, oauth2.Client) error { return oauth2.ErrNotFound }
func (s *store) DeleteClient(context.Context, string) error                { return oauth2.ErrNotFound }

// CreateAuthorizeCodeSession keeps the request of a new code.
func (s *store) CreateAuthorizeCodeSession(ctx context.Context, signature string, r oauth2.Requester) error {
	grant, err := grantOf(r)
	if err != nil {
		return err
	}
	raw, err := encodeRequest(r)
	if err != nil {
		return err
	}
	_, err = s.db(ctx).Exec(ctx, `INSERT INTO assistant_codes (signature_digest, grant_id, request, ends_at) VALUES ($1, $2, $3, $4)
		ON CONFLICT (signature_digest) DO UPDATE SET request = EXCLUDED.request`,
		digest(signature), grant, raw, expiresAt(r, oauth2.AuthorizeCode, codeLife))
	return err
}

// GetAuthorizeCodeSession reads the request of a code. A code used before answers with its
// request and ErrInvalidatedAuthorizeCode, so the library ends what its first use issued; a code
// of a connection that ended is not found.
func (s *store) GetAuthorizeCodeSession(ctx context.Context, signature string, session oauth2.Session) (oauth2.Requester, error) {
	var raw []byte
	var used *time.Time
	err := s.db(ctx).QueryRow(ctx, `SELECT c.request, c.used_at FROM assistant_codes c
		JOIN assistant_grants g ON g.id = c.grant_id
		WHERE c.signature_digest = $1 AND c.request IS NOT NULL AND g.ended_at IS NULL`, digest(signature)).Scan(&raw, &used)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, oauth2.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	r, err := s.decodeRequest(ctx, raw, session)
	if err != nil {
		return nil, err
	}
	if used != nil {
		noteReuse(ctx, reuseOfCode)
		return r, oauth2.ErrInvalidatedAuthorizeCode
	}
	return r, nil
}

// InvalidateAuthorizeCodeSession marks a code used. Two exchanges of one code meet at its row:
// the second waits for the first and then finds it used.
func (s *store) InvalidateAuthorizeCodeSession(ctx context.Context, signature string) error {
	tag, err := s.db(ctx).Exec(ctx, `UPDATE assistant_codes SET used_at = now()
		WHERE signature_digest = $1 AND used_at IS NULL`, digest(signature))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return oauth2.ErrSerializationFailure
	}
	return nil
}

// GetPKCERequestSession reads the challenge of a code.
func (s *store) GetPKCERequestSession(ctx context.Context, signature string, session oauth2.Session) (oauth2.Requester, error) {
	var raw []byte
	err := s.db(ctx).QueryRow(ctx, `SELECT pkce FROM assistant_codes WHERE signature_digest = $1 AND pkce IS NOT NULL`,
		digest(signature)).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, oauth2.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return s.decodeRequest(ctx, raw, session)
}

// CreatePKCERequestSession keeps the challenge of a new code.
func (s *store) CreatePKCERequestSession(ctx context.Context, signature string, r oauth2.Requester) error {
	grant, err := grantOf(r)
	if err != nil {
		return err
	}
	raw, err := encodeRequest(r)
	if err != nil {
		return err
	}
	_, err = s.db(ctx).Exec(ctx, `INSERT INTO assistant_codes (signature_digest, grant_id, pkce, ends_at) VALUES ($1, $2, $3, $4)
		ON CONFLICT (signature_digest) DO UPDATE SET pkce = EXCLUDED.pkce`,
		digest(signature), grant, raw, expiresAt(r, oauth2.AuthorizeCode, codeLife))
	return err
}

// DeletePKCERequestSession forgets the challenge of a code once it was checked.
func (s *store) DeletePKCERequestSession(ctx context.Context, signature string) error {
	_, err := s.db(ctx).Exec(ctx, `UPDATE assistant_codes SET pkce = NULL WHERE signature_digest = $1`, digest(signature))
	return err
}

// SetPKCEChallengeUsed refuses a challenge the app used before, until that use ends.
func (s *store) SetPKCEChallengeUsed(ctx context.Context, clientID, challenge string, until time.Time) error {
	tag, err := s.db(ctx).Exec(ctx, `INSERT INTO assistant_challenges (client_id, challenge_digest, ends_at) VALUES ($1, $2, $3)
		ON CONFLICT (client_id, challenge_digest) DO UPDATE SET ends_at = EXCLUDED.ends_at
		WHERE assistant_challenges.ends_at < now()`, clientID, digest(challenge), until)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return oauth2.ErrPKCEChallengeReused
	}
	return nil
}

func (s *store) createToken(ctx context.Context, kind, signature, accessSignature string, r oauth2.Requester, life time.Duration) error {
	grant, err := grantOf(r)
	if err != nil {
		return err
	}
	raw, err := encodeRequest(r)
	if err != nil {
		return err
	}
	tokenType := oauth2.AccessToken
	if kind == kindRefresh {
		tokenType = oauth2.RefreshToken
	}
	var access *string
	if accessSignature != "" {
		d := digest(accessSignature)
		access = &d
	}
	_, err = s.db(ctx).Exec(ctx, `INSERT INTO assistant_tokens (signature_digest, kind, request_id, grant_id, access_signature_digest, request, ends_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`, digest(signature), kind, r.GetID(), grant, access, raw, expiresAt(r, tokenType, life))
	return err
}

const (
	kindAccess  = "access"
	kindRefresh = "refresh"
)

// CreateAccessTokenSession keeps the request of a new access token.
func (s *store) CreateAccessTokenSession(ctx context.Context, signature string, r oauth2.Requester) error {
	return s.createToken(ctx, kindAccess, signature, "", r, AccessTokenLife)
}

// GetAccessTokenSession reads the request of an access token that still works.
func (s *store) GetAccessTokenSession(ctx context.Context, signature string, session oauth2.Session) (oauth2.Requester, error) {
	var raw []byte
	err := s.db(ctx).QueryRow(ctx, `SELECT t.request FROM assistant_tokens t JOIN assistant_grants g ON g.id = t.grant_id
		WHERE t.signature_digest = $1 AND t.kind = 'access' AND t.ended_at IS NULL AND t.ends_at > now()
		  AND g.ended_at IS NULL AND g.ends_at > now()`, digest(signature)).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, oauth2.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return s.decodeRequest(ctx, raw, session)
}

// DeleteAccessTokenSession forgets an access token.
func (s *store) DeleteAccessTokenSession(ctx context.Context, signature string) error {
	_, err := s.db(ctx).Exec(ctx, `DELETE FROM assistant_tokens WHERE signature_digest = $1 AND kind = 'access'`, digest(signature))
	return err
}

// CreateRefreshTokenSession keeps the request of a new refresh token, paired with its access token.
func (s *store) CreateRefreshTokenSession(ctx context.Context, signature, accessSignature string, r oauth2.Requester) error {
	return s.createToken(ctx, kindRefresh, signature, accessSignature, r, refreshUnused)
}

// GetRefreshTokenSession reads the request of a refresh token. One that was rotated or ended
// answers with its request and ErrInactiveToken: whoever holds it now is not the app the person
// connected, or the app lost track, and the library ends the whole connection.
func (s *store) GetRefreshTokenSession(ctx context.Context, signature string, session oauth2.Session) (oauth2.Requester, error) {
	var raw []byte
	var rotated, ended *time.Time
	var grantEnded bool
	err := s.db(ctx).QueryRow(ctx, `SELECT t.request, t.rotated_at, t.ended_at, g.ended_at IS NOT NULL OR g.ends_at <= now()
		FROM assistant_tokens t JOIN assistant_grants g ON g.id = t.grant_id
		WHERE t.signature_digest = $1 AND t.kind = 'refresh'`, digest(signature)).Scan(&raw, &rotated, &ended, &grantEnded)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, oauth2.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	r, err := s.decodeRequest(ctx, raw, session)
	if err != nil {
		return nil, err
	}
	switch {
	case grantEnded || ended != nil:
		return r, oauth2.ErrInactiveToken
	case rotated != nil:
		noteReuse(ctx, reuseOfRefresh)
		return r, oauth2.ErrInactiveToken
	}
	return r, nil
}

// DeleteRefreshTokenSession forgets a refresh token.
func (s *store) DeleteRefreshTokenSession(ctx context.Context, signature string) error {
	_, err := s.db(ctx).Exec(ctx, `DELETE FROM assistant_tokens WHERE signature_digest = $1 AND kind = 'refresh'`, digest(signature))
	return err
}

// UpdateRefreshTokenSession replaces the request a refresh token keeps.
func (s *store) UpdateRefreshTokenSession(ctx context.Context, signature string, r oauth2.Requester) error {
	raw, err := encodeRequest(r)
	if err != nil {
		return err
	}
	tag, err := s.db(ctx).Exec(ctx, `UPDATE assistant_tokens SET request = $2 WHERE signature_digest = $1 AND kind = 'refresh'`,
		digest(signature), raw)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return oauth2.ErrNotFound
	}
	return nil
}

// RotateRefreshToken uses a refresh token up and ends the access tokens of its request. A token
// another request rotated first is inactive, which the library treats as reuse.
func (s *store) RotateRefreshToken(ctx context.Context, requestID, signature string) error {
	db := s.db(ctx)
	tag, err := db.Exec(ctx, `UPDATE assistant_tokens SET rotated_at = now()
		WHERE signature_digest = $1 AND kind = 'refresh' AND rotated_at IS NULL AND ended_at IS NULL`, digest(signature))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		var exists bool
		if err := db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM assistant_tokens WHERE signature_digest = $1 AND kind = 'refresh')`,
			digest(signature)).Scan(&exists); err != nil {
			return err
		}
		if exists {
			return oauth2.ErrInactiveToken
		}
		return oauth2.ErrNotFound
	}
	_, err = db.Exec(ctx, `UPDATE assistant_tokens SET ended_at = now()
		WHERE request_id = $1 AND kind = 'access' AND ended_at IS NULL`, requestID)
	return err
}

// RevokeRefreshToken ends every refresh token of a request, and its connection with it.
func (s *store) RevokeRefreshToken(ctx context.Context, requestID string) error {
	return s.revoke(ctx, requestID, kindRefresh)
}

// RevokeAccessToken ends every access token of a request, and its connection with it.
func (s *store) RevokeAccessToken(ctx context.Context, requestID string) error {
	return s.revoke(ctx, requestID, kindAccess)
}

// revoke ends the tokens of one kind of a request and the connection they belong to. It runs
// when the app revokes a token, and when a code or a refresh token came back a second time.
func (s *store) revoke(ctx context.Context, requestID, kind string) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE assistant_tokens SET ended_at = now()
			WHERE request_id = $1 AND kind = $2 AND ended_at IS NULL`, requestID, kind); err != nil {
			return err
		}
		var grant uuid.UUID
		err := tx.QueryRow(ctx, `SELECT grant_id FROM assistant_tokens WHERE request_id = $1
			UNION ALL SELECT grant_id FROM assistant_codes WHERE request->>'id' = $1 LIMIT 1`, requestID).Scan(&grant)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		// The library revokes both kinds of token; the connection ends, and says why, once.
		var live bool
		if err := tx.QueryRow(ctx, `SELECT ended_at IS NULL FROM assistant_grants WHERE id = $1 FOR UPDATE`, grant).Scan(&live); err != nil || !live {
			return err
		}
		reason, reused := reasonRevoked, reuseFrom(ctx)
		if reused != "" {
			reason = reasonReused
			if err := recordReuse(ctx, tx, grant, reused); err != nil {
				return err
			}
		}
		return endGrant(ctx, tx, identity.SystemCaller(auditComponent), reason, grant)
	})
}

// jsonUnmarshal reads a stored request and its session.
func jsonUnmarshal(raw []byte, stored *storedRequest, session oauth2.Session) error {
	if err := json.Unmarshal(raw, stored); err != nil {
		return err
	}
	return json.Unmarshal(stored.Session, session)
}

// auditComponent is the actor of what the authorization server does by itself.
const auditComponent = "assistants"

// recordReuse notes that a code or refresh token came back after it was used: one of its two
// holders stole it (spec 096).
func recordReuse(ctx context.Context, tx pgx.Tx, grant uuid.UUID, what string) error {
	action := "assistant.refresh_reused"
	if what == reuseOfCode {
		action = "assistant.code_reused"
	}
	_, err := audit.Record(ctx, tx, identity.SystemCaller(auditComponent).Event(action, "assistant_grant", grant.String(), "", nil))
	return err
}

// GetClientIDMetadataDocument reads the stored document of an app known by its published details.
func (s *store) GetClientIDMetadataDocument(ctx context.Context, id string) (*oauth2.ClientIDMetadataDocumentRecord, error) {
	var raw []byte
	err := s.db(ctx).QueryRow(ctx, `SELECT document FROM assistant_clients
		WHERE client_id = $1 AND kind = 'metadata' AND removed_at IS NULL`, id).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, oauth2.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	var record oauth2.ClientIDMetadataDocumentRecord
	if err := json.Unmarshal(raw, &record); err != nil {
		return nil, err
	}
	return &record, nil
}

// SetClientIDMetadataDocument keeps a document fetched and checked, and records the fetch.
func (s *store) SetClientIDMetadataDocument(ctx context.Context, record *oauth2.ClientIDMetadataDocumentRecord) error {
	raw, err := json.Marshal(record)
	if err != nil {
		return err
	}
	name := hostOf(record.ID)
	if record.Metadata != nil && record.Metadata.ClientName != "" {
		name = truncate(record.Metadata.ClientName, maxClientName)
	}
	var redirects []string
	if record.Metadata != nil {
		redirects = record.Metadata.RedirectURIs
	}
	return s.inTx(ctx, func(tx pgx.Tx) error {
		var id uuid.UUID
		err := tx.QueryRow(ctx, `INSERT INTO assistant_clients (id, client_id, kind, name, redirect_uris, document, domain, fetched_at, document_ends_at)
			VALUES ($1, $2, 'metadata', $3, $4, $5, $6, $7, $8)
			ON CONFLICT (client_id) DO UPDATE SET name = EXCLUDED.name, redirect_uris = EXCLUDED.redirect_uris,
				document = EXCLUDED.document, domain = EXCLUDED.domain, fetched_at = EXCLUDED.fetched_at,
				document_ends_at = EXCLUDED.document_ends_at, removed_at = NULL
			WHERE assistant_clients.kind = 'metadata'
			RETURNING id`, ids.New(), record.ID, name, redirects, raw, record.Domain, record.FetchedAt, record.ExpiresAt).Scan(&id)
		if err != nil {
			return err
		}
		_, err = audit.Record(ctx, tx, identity.SystemCaller(auditComponent).Event("assistant.client_fetched", "assistant_client",
			id.String(), "", map[string]any{"client_id": record.ID, "redirect_uris": redirects}))
		return err
	})
}

// DeleteClientIDMetadataDocument forgets a stored document.
func (s *store) DeleteClientIDMetadataDocument(ctx context.Context, id string) error {
	_, err := s.db(ctx).Exec(ctx, `DELETE FROM assistant_clients WHERE client_id = $1 AND kind = 'metadata'`, id)
	return err
}

// DeleteExpiredClientIDMetadataDocuments forgets documents whose time ran out.
func (s *store) DeleteExpiredClientIDMetadataDocuments(ctx context.Context, before time.Time) error {
	_, err := s.db(ctx).Exec(ctx, `DELETE FROM assistant_clients WHERE kind = 'metadata' AND document_ends_at < $1`, before)
	return err
}

// RevokeClientIDMetadataDocumentRefreshTokens ends the refresh tokens of an app whose address
// now publishes another app.
func (s *store) RevokeClientIDMetadataDocumentRefreshTokens(ctx context.Context, id string) error {
	_, err := s.db(ctx).Exec(ctx, `UPDATE assistant_tokens SET ended_at = now()
		WHERE kind = 'refresh' AND ended_at IS NULL AND grant_id IN (SELECT g.id FROM assistant_grants g WHERE g.client_id = $1)`, id)
	return err
}

// CountClientIDMetadataDocuments counts the stored documents of one domain.
func (s *store) CountClientIDMetadataDocuments(ctx context.Context, domain string) (int, error) {
	var n int
	err := s.db(ctx).QueryRow(ctx, `SELECT count(*) FROM assistant_clients WHERE kind = 'metadata' AND domain = $1`, domain).Scan(&n)
	return n, err
}

func truncate(s string, runes int) string {
	r := []rune(s)
	if len(r) <= runes {
		return s
	}
	return string(r[:runes])
}

// What came back a second time, noted while the token endpoint answers one request.
const (
	reuseOfCode    = "code"
	reuseOfRefresh = "refresh"
)

type reuseKey struct{}

// reuseNote is where the store notes, for the request it serves, that a code or refresh token
// came back after it was used, so ending the connection says why.
type reuseNote struct{ what string }

func withReuseNote(ctx context.Context) context.Context {
	return context.WithValue(ctx, reuseKey{}, &reuseNote{})
}

func noteReuse(ctx context.Context, what string) {
	if note, ok := ctx.Value(reuseKey{}).(*reuseNote); ok {
		note.what = what
	}
}

func reuseFrom(ctx context.Context) string {
	if note, ok := ctx.Value(reuseKey{}).(*reuseNote); ok {
		return note.what
	}
	return ""
}
