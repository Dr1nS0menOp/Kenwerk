// SPDX-License-Identifier: Apache-2.0

package identity

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
)

// The list of every token, for administrators (spec 102, ADM-194 to ADM-196). It shows what is
// stored about a token, never its secret or the hash of it.

const (
	// endedTokensShownDays is how long a token stays in the list after it ended (spec 102, D5).
	endedTokensShownDays = 30
	maxRevokeReason      = 500
	defaultTokenPage     = 100
	maxTokenPage         = 500
)

// The values the list of every token filters and sorts by.
var (
	TokenStates     = []string{"live", "ended"}
	TokenReaches    = []string{"administration", "changes", "reads"}
	TokenStyles     = []string{StyleClassic, StyleGranular, StyleMixed}
	TokenOwnerTypes = []string{TypeMember, TypeGuest, TypeService}
	// TokenSorts are the columns the list sorts by, the default first: last use, never used
	// first (spec 102, D8), and the end date, soonest first.
	TokenSorts = []string{"last_used", "expires"}
)

// TokenFilter selects tokens of the list. Empty fields do not filter.
type TokenFilter struct {
	// Text is found in the token's name, or its owner's name or e-mail address.
	Text  string
	State string
	Reach string
	// Style is classic, granular or mixed, by what the token stores (spec 129, D8).
	Style     string
	OwnerID   uuid.UUID
	OwnerType string
	// Assistant keeps only tokens for an assistant, or only others; nil keeps both.
	Assistant *bool
	// UnusedDays keeps tokens not used, nor made, for this many days.
	UnusedDays int
	// Sort is one of TokenSorts; empty sorts by last use. Reverse turns the order round.
	Sort    string
	Reverse bool
	Limit   int
	Offset  int
}

// TokenSpace is a space a token is limited to.
type TokenSpace struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// TokenOwner is the account a token acts as.
type TokenOwner struct {
	ID          uuid.UUID `json:"id"`
	DisplayName string    `json:"display_name"`
	Email       string    `json:"email"`
	Type        string    `json:"type"`
	Active      bool      `json:"active"`
}

// ListedToken is a token as the administrator's list shows it.
type ListedToken struct {
	ID         uuid.UUID    `json:"id"`
	Name       string       `json:"name"`
	Scopes     []string     `json:"scopes"`
	Style      string       `json:"style"`
	Granular   []string     `json:"granular"`
	Spaces     []TokenSpace `json:"spaces"`
	Assistant  bool         `json:"assistant"`
	CreatedAt  time.Time    `json:"created_at"`
	ExpiresAt  time.Time    `json:"expires_at"`
	LastUsedAt *time.Time   `json:"last_used_at"`
	RevokedAt  *time.Time   `json:"revoked_at"`
	// Ended is true for a token that was revoked or passed its end date.
	Ended bool       `json:"ended"`
	Owner TokenOwner `json:"owner"`
}

// validTokenFilter refuses a value the list does not know, so a typing error is never an
// unfiltered list.
func validTokenFilter(f TokenFilter) error {
	for _, field := range []struct {
		value, refusal string
		choices        []string
	}{
		{f.State, "state is live or ended.", TokenStates},
		{f.Reach, "reach is administration, changes or reads.", TokenReaches},
		{f.Style, "style is classic, granular or mixed.", TokenStyles},
		{f.OwnerType, "owner_type is member, guest or service.", TokenOwnerTypes},
		{f.Sort, "sort is last_used or expires, with - before it for the reverse.", TokenSorts},
	} {
		if field.value != "" && !slices.Contains(field.choices, field.value) {
			return apperr.Invalid(field.refusal)
		}
	}
	if f.UnusedDays < 0 {
		return apperr.Invalid("unused_days is a whole number of at least 0.")
	}
	return nil
}

// stillWorks is true for a token that still works.
const stillWorks = `(t.revoked_at IS NULL AND t.expires_at > now())`

// listWhere is the filter of AllTokens. A token is listed while it works and for some days
// after it ended, by revoke or by its date, whichever came first.
const listWhere = ` WHERE ($1 = '' OR position(lower($1) IN lower(t.name)) > 0
		OR position(search_fold($1) IN search_fold(o.display_name)) > 0 OR position(lower($1) IN lower(o.email)) > 0)
	AND ($2 = '' OR ($2 = 'live') = ` + stillWorks + `)
	AND ($3 = '' OR ($3 = 'administration' AND t.scopes && $4::text[]) OR ($3 = 'changes' AND t.scopes && $5::text[])
		OR ($3 = 'reads' AND NOT t.scopes && $4::text[] AND NOT t.scopes && $5::text[]))
	AND ($6::uuid IS NULL OR t.user_id = $6)
	AND ($7 = '' OR o.type = $7)
	AND ($8::boolean IS NULL OR t.assistant = $8)
	AND ($9 = 0 OR COALESCE(t.last_used_at, t.created_at) < now() - make_interval(days => $9))
	AND LEAST(COALESCE(t.revoked_at, t.expires_at), t.expires_at) > now() - make_interval(days => $10)
	AND ($11 = '' OR ($11 = 'classic' AND NOT t.scopes && $12::text[])
		OR ($11 = 'granular' AND t.scopes && $12::text[] AND NOT t.scopes && $13::text[])
		OR ($11 = 'mixed' AND t.scopes && $12::text[] AND t.scopes && $13::text[]))`

// listOrder is static: the column and the direction are parameters, never words built into the
// query. Never used comes first, as the oldest use.
const listOrder = ` ORDER BY
	CASE WHEN $14 = 'last_used' AND NOT $15 THEN t.last_used_at END ASC NULLS FIRST,
	CASE WHEN $14 = 'last_used' AND $15 THEN t.last_used_at END DESC NULLS LAST,
	CASE WHEN $14 = 'expires' AND NOT $15 THEN t.expires_at END ASC,
	CASE WHEN $14 = 'expires' AND $15 THEN t.expires_at END DESC,
	t.created_at DESC, t.id`

// listPageSQL reads one page of the list, with each token's owner.
const listPageSQL = `SELECT t.id, t.name, t.scopes, COALESCE(t.space_ids, '{}'), t.assistant, t.created_at, t.expires_at,
		t.last_used_at, t.revoked_at, NOT ` + stillWorks + `,
		o.id, o.display_name, o.email, o.type, o.status = 'active' AND (o.expires_at IS NULL OR o.expires_at > now())
	FROM api_tokens t JOIN users o ON o.id = t.user_id` + listWhere + listOrder + ` LIMIT $16 OFFSET $17`

// listCountSQL counts what the list holds, before paging.
const listCountSQL = `SELECT count(*) FROM api_tokens t JOIN users o ON o.id = t.user_id` + listWhere

// liveOwnerSQL locks a token that still works and reads its owner.
const liveOwnerSQL = `SELECT t.user_id, u.type, u.email FROM api_tokens t JOIN users u ON u.id = t.user_id
	WHERE t.id = $1 AND ` + stillWorks + ` FOR UPDATE OF t`

// requireAdministrator refuses anyone who does not hold administration, so a call of the module
// outside the router is refused too.
func (s *Service) requireAdministrator(ctx context.Context, c Caller) error {
	held, err := s.HasGlobalPermissionIn(ctx, s.pool, c.UserID, PermAdministrator)
	if err != nil {
		return err
	}
	if !held {
		return apperr.Forbidden()
	}
	return nil
}

// listArgs are the parameters $1 to $13 of the list, with a page of the default size and the
// default sort where the filter names none.
func (f TokenFilter) listArgs() (TokenFilter, []any) {
	if f.Limit <= 0 || f.Limit > maxTokenPage {
		f.Limit = defaultTokenPage
	}
	if f.Sort == "" {
		f.Sort = TokenSorts[0]
	}
	var owner *uuid.UUID
	if f.OwnerID != uuid.Nil {
		owner = &f.OwnerID
	}
	return f, []any{f.Text, f.State, f.Reach, storedReaching(IsAdminScope), storedReaching(changesDirectly), owner, f.OwnerType,
		f.Assistant, f.UnusedDays, endedTokensShownDays, f.Style, storedReaching(IsGranularScope), storedReaching(isClassicName)}
}

// AllTokens lists the tokens of every account for an administrator, and how many match in all.
func (s *Service) AllTokens(ctx context.Context, c Caller, f TokenFilter) ([]ListedToken, int, error) {
	if err := s.requireAdministrator(ctx, c); err != nil {
		return nil, 0, err
	}
	if err := validTokenFilter(f); err != nil {
		return nil, 0, err
	}
	f, args := f.listArgs()
	var total int
	if err := s.pool.QueryRow(ctx, listCountSQL, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	list, err := s.readTokenPage(ctx, append(args, f.Sort, f.Reverse, f.Limit, max(f.Offset, 0)))
	return list, total, err
}

// readTokenPage reads one page of the list, and names the spaces of its limited tokens.
func (s *Service) readTokenPage(ctx context.Context, args []any) ([]ListedToken, error) {
	rows, err := s.pool.Query(ctx, listPageSQL, args...)
	if err != nil {
		return nil, err
	}
	// limits[i] holds the spaces of list[i], named after the page is read.
	var limits [][]uuid.UUID
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (ListedToken, error) {
		var t ListedToken
		var stored []string
		var limited []uuid.UUID
		err := r.Scan(&t.ID, &t.Name, &stored, &limited, &t.Assistant, &t.CreatedAt, &t.ExpiresAt, &t.LastUsedAt, &t.RevokedAt,
			&t.Ended, &t.Owner.ID, &t.Owner.DisplayName, &t.Owner.Email, &t.Owner.Type, &t.Owner.Active)
		t.Scopes, t.Style, t.Granular = ExpandScopes(stored), ScopeStyleOf(stored), GrantedScopes(stored).Names()
		limits = append(limits, limited)
		return t, err
	})
	if err != nil {
		return nil, err
	}
	if err := s.nameTokenSpaces(ctx, list, limits); err != nil {
		return nil, err
	}
	if list == nil {
		list = []ListedToken{}
	}
	return list, nil
}

// nameTokenSpaces gives each listed token the names of the spaces it is limited to, in one read
// for the whole page; a page without a limited token reads nothing.
func (s *Service) nameTokenSpaces(ctx context.Context, list []ListedToken, limits [][]uuid.UUID) error {
	var all []uuid.UUID
	for _, ids := range limits {
		all = append(all, ids...)
	}
	names := map[uuid.UUID]string{}
	if len(all) > 0 {
		rows, err := s.pool.Query(ctx, "SELECT id, name FROM spaces WHERE id = ANY($1)", all)
		if err != nil {
			return err
		}
		spaces, err := pgx.CollectRows(rows, pgx.RowToStructByPos[TokenSpace])
		if err != nil {
			return err
		}
		for _, sp := range spaces {
			names[sp.ID] = sp.Name
		}
	}
	for i := range list {
		list[i].Spaces = []TokenSpace{}
		for _, id := range limits[i] {
			list[i].Spaces = append(list[i].Spaces, TokenSpace{ID: id, Name: names[id]})
		}
	}
	return nil
}

// changesDirectly says whether a scope changes something without asking, as the filter of reach
// counts it: a change of Administration only asks, and a person approves it (spec 096, MC5).
func changesDirectly(scope string) bool {
	return ScopeIs(scope, ClassChanges) && !ScopeIs(scope, ClassAdministration)
}

// CheckRevokeReason refuses a reason an administrator's revoke cannot take: empty, too long, or
// with a NUL. The route checks it before it asks for the second factor, so a typing error costs
// no code.
func CheckRevokeReason(reason string) error {
	reason = strings.TrimSpace(reason)
	if reason == "" || utf8.RuneCountInString(reason) > maxRevokeReason || strings.ContainsRune(reason, 0) {
		return apperr.Invalid("Give a reason of at most 500 characters.")
	}
	return nil
}

// RevokeTokenOf ends someone's token for an administrator (ADM-196): recorded with the reason,
// and the owner told by mail, except a service account, which has no mailbox. A token of an
// account that holds system administration needs a system administrator. The route asks for a
// fresh login and a second factor first.
func (s *Service) RevokeTokenOf(ctx context.Context, c Caller, id uuid.UUID, reason string) error {
	if err := CheckRevokeReason(reason); err != nil {
		return err
	}
	if err := s.requireAdministrator(ctx, c); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var owner uuid.UUID
		var ownerType, email string
		err := tx.QueryRow(ctx, liveOwnerSQL, id).Scan(&owner, &ownerType, &email)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound()
		}
		if err != nil {
			return err
		}
		if err := s.mayActOn(ctx, tx, c, owner); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE api_tokens SET revoked_at = now() WHERE id = $1", id); err != nil {
			return err
		}
		err = s.record(ctx, tx, c, "token.revoked", "user", owner.String(), map[string]any{"token_id": id,
			"by_administrator": true, "reason": strings.TrimSpace(reason)})
		if err != nil || ownerType == TypeService {
			return err
		}
		return s.send(ctx, tx, AccountMail{To: email, Kind: MailTokenRevoked, Link: s.origin + "/me/tokens"})
	})
}
