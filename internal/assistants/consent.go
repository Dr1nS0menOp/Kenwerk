// SPDX-License-Identifier: Apache-2.0

package assistants

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"authelia.com/provider/oauth2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/settings"
)

// The lengths a person may choose for a connection, in days (spec 096, D14).
var grantDays = []int{7, 30, 90}

const defaultGrantDays = 30

// proposedScopes are what the consent screen proposes to an app that asked for nothing the
// instance offers: read only (spec 096, least privilege by default).
var proposedScopes = []string{identity.ScopeContentRead, identity.ScopePeopleRead, identity.ScopeAccountRead}

// Person is who sits at the consent screen: a signed-in session, never a token.
type Person struct {
	UserID    uuid.UUID
	SessionID uuid.UUID
	// ConfirmedAt is when the person last proved who they are in this session.
	ConfirmedAt time.Time
	// Administrator may give an app trusted for it the reading of Administration.
	Administrator bool
}

// Consent is what the consent screen shows.
type Consent struct {
	Client ConsentClient `json:"client"`
	// Requested are the scopes the screen starts with on: what the app asked for, as far as the
	// person may give it, and only reading for an app that asked for everything (spec 129, D81).
	Requested []string `json:"requested"`
	// Offered are every scope the person may give this app; for an app that named a granular
	// scope, only those it asked for (spec 129, D61).
	Offered []string `json:"offered"`
	// ReadOnly says the instance lets assistants only read.
	ReadOnly    bool   `json:"read_only"`
	Days        []int  `json:"days"`
	DefaultDays int    `json:"default_days"`
	Ticket      string `json:"ticket"`
}

// ConsentClient is the app as the consent screen names it: by its name and, in full, the hosts
// of its client id and of the address it sends the person back to.
type ConsentClient struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Kind         string `json:"kind"`
	Host         string `json:"host"`
	RedirectHost string `json:"redirect_host"`
	// LocalOnly warns that this request goes back to the person's computer, where any program can
	// claim the address.
	LocalOnly    bool `json:"local_only"`
	TrustedAdmin bool `json:"trusted_admin"`
}

// Decision is the person's answer on the consent screen.
type Decision struct {
	// Query is the query of the app's authorization request, unchanged.
	Query  string
	Ticket string
	// Approve is Connect; false is Cancel, which issues nothing.
	Approve bool
	Scopes  []string
	// Spaces limits the connection to some spaces; empty is every space the person sees.
	Spaces []uuid.UUID
	Days   int
}

// Prepare checks an authorization request of an app and returns what its consent screen shows,
// or the address the browser goes back to with an error the app understands. A request the app
// cannot be told about, such as an unknown app or a redirect address it did not register, is an
// error for the person instead: sending the browser to such an address could hand it to anyone.
func (s *Service) Prepare(ctx context.Context, who Person, query string) (Consent, string, error) {
	ar, redirect, err := s.authorizeRequest(ctx, query)
	if err != nil || redirect != "" {
		return Consent{}, redirect, err
	}
	a, err := s.assistantSettings(ctx)
	if err != nil {
		return Consent{}, "", err
	}
	if a.InForce() == settings.AssistantsOff {
		return Consent{}, s.errorRedirect(ctx, ar, oauth2.ErrAccessDenied.WithHint("An administrator turned assistants off.")), nil
	}
	name, kind, trusted := clientFor(ar.GetClient())
	asked := []string(ar.GetRequestedScopes())
	offered := offeredScopes(who, trusted, a, asked)
	redirectHost, localOnly := "", false
	if u := ar.GetRedirectURI(); u != nil {
		redirectHost, localOnly = u.Host, oauth2.IsLocalhost(u)
	}
	return Consent{
		Client: ConsentClient{ID: ar.GetClient().GetID(), Name: name, Kind: kind, Host: clientHost(kind, ar.GetClient().GetID()),
			RedirectHost: redirectHost, LocalOnly: localOnly, TrustedAdmin: trusted},
		Requested: startingScopes(asked, offered), Offered: offered, ReadOnly: a.InForce() == settings.AssistantsReadOnly,
		Days: grantDays, DefaultDays: defaultGrantDays, Ticket: s.newTicket(who, query, time.Now()),
	}, "", nil
}

// Decide carries out the person's answer and returns the address the browser goes to next: the
// app's redirect address with a code, or with access_denied when the person refused, in which
// case nothing was stored.
func (s *Service) Decide(ctx context.Context, c identity.Caller, who Person, d Decision) (string, error) {
	if !s.ticketHolds(d.Ticket, who, d.Query, time.Now()) {
		return "", &apperr.Error{Kind: apperr.KindForbidden, Code: "consent_expired",
			Message: "This consent screen is no longer valid. Start connecting again from the app."}
	}
	ar, redirect, err := s.authorizeRequest(ctx, d.Query)
	if err != nil || redirect != "" {
		return redirect, err
	}
	if !d.Approve {
		return s.errorRedirect(ctx, ar, oauth2.ErrAccessDenied.WithHint("The person did not connect the app.")), nil
	}
	a, err := s.assistantSettings(ctx)
	if err != nil {
		return "", err
	}
	if a.InForce() == settings.AssistantsOff {
		return s.errorRedirect(ctx, ar, oauth2.ErrAccessDenied.WithHint("An administrator turned assistants off.")), nil
	}
	_, _, trusted := clientFor(ar.GetClient())
	// What the app asked comes from its request, which the ticket binds, never from the answer.
	scopes, err := validDecision(d, offeredScopes(who, trusted, a, ar.GetRequestedScopes()), who)
	if err != nil {
		return "", err
	}
	return s.connect(ctx, c, who, ar, d, scopes)
}

// connect stores the connection the person approved and returns the app's redirect address
// with its code. The two stand or fall together: a request the library gives no code for, such as
// one whose approval was sent before, leaves no connection.
func (s *Service) connect(ctx context.Context, c identity.Caller, who Person, ar oauth2.AuthorizeRequester, d Decision, scopes []string) (string, error) {
	name, _, _ := clientFor(ar.GetClient())
	in := newGrant{userID: who.UserID, clientID: ar.GetClient().GetID(), clientName: name,
		scopes: scopes, spaces: d.Spaces, endsAt: time.Now().UTC().Add(time.Duration(d.Days) * 24 * time.Hour)}
	var response oauth2.AuthorizeResponder
	var refused error
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		grant, err := s.createGrant(ctx, tx, c, in)
		if err != nil {
			return err
		}
		response, refused = s.authorize(context.WithValue(ctx, txKey{}, tx), ar, in, grant)
		return refused
	})
	if refused != nil {
		return s.errorRedirect(ctx, ar, refused), nil
	}
	if err != nil {
		return "", err
	}
	rec := newLocationRecorder()
	s.provider.WriteAuthorizeResponse(ctx, rec, ar, response)
	return rec.location(), nil
}

// authorize has the library answer the app's request with a code for the connection grant, in the
// transaction ctx carries.
func (s *Service) authorize(ctx context.Context, ar oauth2.AuthorizeRequester, in newGrant, grant uuid.UUID) (oauth2.AuthorizeResponder, error) {
	session := &oauth2.DefaultSession{Subject: in.userID.String(), Extra: map[string]any{sessionGrant: grant.String()}}
	session.SetExpiryDeadline(in.endsAt)
	for _, scope := range in.scopes {
		ar.GrantScope(scope)
	}
	if ar.GetRequestedScopes().Has(scopeOfflineAccess) {
		ar.GrantScope(scopeOfflineAccess)
	}
	ar.GrantResource(s.resource)
	return s.provider.NewAuthorizeResponse(ctx, ar, session)
}

// clientHost is the host of the address an app publishes its details at; an app an administrator
// added has an id and no host.
func clientHost(kind, id string) string {
	if kind != KindMetadata {
		return ""
	}
	return hostOf(id)
}

// offeredScopes are the scopes this person may give an app that asked for asked. Of everything
// an app may ask for: Administration only to an administrator, for an app an administrator
// trusted for it (D9), and asking for its changes only while administration through assistants is
// on (D10, D59); on a read-only instance only the scopes that read. An app that named a granular
// scope is offered nothing it did not ask for, so the person narrows and never widens (spec 129,
// D15). No scope is offered beside the classic scope that holds it (D80), so an app that named no
// granular scope keeps the screen of spec 096, with the classic scopes alone (D61).
func offeredScopes(who Person, trustedAdmin bool, a settings.Assistants, asked []string) []string {
	leftOut := leftOutBy(asked)
	offered := slices.DeleteFunc(slices.Clone(OfferedScopes), func(scope string) bool {
		if leftOut(scope) {
			return true
		}
		if identity.IsAdminScope(scope) && (!trustedAdmin || !who.Administrator) {
			return true
		}
		// admin:write and every granular scope inside it.
		if identity.ClassicScopeOf(scope) == identity.ScopeAdminWrite && !a.AdministrationAllowed() {
			return true
		}
		// A read-only instance offers only the scopes that read (spec 129, D9).
		return a.InForce() == settings.AssistantsReadOnly && !identity.ScopeIs(scope, identity.ClassReads)
	})
	return withoutCovered(offered)
}

// withoutCovered is offered without the granular scopes whose classic scope it also holds. Such a
// scope would be a switch that does nothing: off, the app could still do it through the other.
func withoutCovered(offered []string) []string {
	return slices.DeleteFunc(slices.Clone(offered), func(scope string) bool {
		return identity.IsGranularScope(scope) && slices.Contains(offered, identity.ClassicScopeOf(scope))
	})
}

// startingScopes are the scopes the screen starts with on: what the app asked for of what is
// offered, and of an app that asks for everything only what reads, outside Administration (spec
// 129, D81). An app that asked for nothing on offer gets the proposal to read. For an app that
// named a granular scope, offered holds only what it asked, so the proposal adds nothing to it.
func startingScopes(asked, offered []string) []string {
	starts := among(asked, offered)
	if asksForEverything(asked) {
		starts = slices.DeleteFunc(starts, func(scope string) bool {
			return !identity.ScopeIs(scope, identity.ClassReads) || identity.IsAdminScope(scope)
		})
	}
	if len(starts) == 0 {
		return among(proposedScopes, offered)
	}
	return starts
}

// asksForEverything says whether asked names something of every classic scope outside
// Administration. An app that does so did not choose, so its request says nothing about what it
// needs; counting by kind keeps one scope left out from making it look like a choice.
func asksForEverything(asked []string) bool {
	for _, kind := range identity.ChoosableScopes {
		named := slices.ContainsFunc(asked, func(scope string) bool {
			return identity.ClassicScopeOf(scope) == kind
		})
		if !named && !identity.IsAdminScope(kind) {
			return false
		}
	}
	return true
}

// leftOutBy says which scopes a request of an app leaves off the screen: one that names a granular
// scope, everything it did not ask for; any other, nothing.
func leftOutBy(asked []string) func(scope string) bool {
	if slices.ContainsFunc(asked, identity.IsGranularScope) {
		return func(scope string) bool { return !slices.Contains(asked, scope) }
	}
	return func(string) bool { return false }
}

// among are the names of want that offered holds, in want's order and never nil, as the screen
// reads it as a list.
func among(want, offered []string) []string {
	out := []string{}
	for _, name := range want {
		if slices.Contains(offered, name) {
			out = append(out, name)
		}
	}
	return out
}

// validDecision checks the person's answer against what the screen offered, and returns the
// scopes in their fixed order.
func validDecision(d Decision, offered []string, who Person) ([]string, error) {
	if len(d.Scopes) == 0 {
		return nil, apperr.Invalid("Choose at least one thing the app may do.")
	}
	for _, scope := range d.Scopes {
		if !slices.Contains(offered, scope) {
			return nil, apperr.Invalid("The app may not be given " + scope + ".")
		}
	}
	if !slices.Contains(grantDays, d.Days) {
		return nil, apperr.Invalid("A connection lasts 7, 30 or 90 days.")
	}
	if err := validSpaces(d.Spaces); err != nil {
		return nil, err
	}
	if slices.ContainsFunc(d.Scopes, identity.IsAdminScope) {
		if err := validAdminDecision(d, who); err != nil {
			return nil, err
		}
	}
	return identity.ExpandScopes(d.Scopes), nil
}

// validSpaces checks the spaces a connection is limited to: at most 50, each named once.
func validSpaces(spaces []uuid.UUID) error {
	if len(spaces) > identity.MaxTokenSpaces {
		return apperr.Invalid("A connection can be limited to at most 50 spaces.")
	}
	seen := map[uuid.UUID]bool{}
	for _, id := range spaces {
		if id == uuid.Nil || seen[id] {
			return apperr.Invalid("Name each space once.")
		}
		seen[id] = true
	}
	return nil
}

// validAdminDecision holds a connection that reads Administration to every space, at most 30
// days, and a login at most ten minutes old (spec 096, Consent).
func validAdminDecision(d Decision, who Person) error {
	switch {
	case len(d.Spaces) > 0:
		return apperr.Invalid("A connection limited to some spaces cannot reach Administration.")
	case d.Days > maxAdminGrantDays:
		return apperr.Invalid("A connection that reaches Administration lasts at most 30 days.")
	case time.Since(who.ConfirmedAt) > identity.ReauthWindow:
		return &apperr.Error{Kind: apperr.KindForbidden, Code: "reauth_required", Message: "Confirm who you are to do this."}
	}
	return nil
}

// authorizeRequest has the library check an authorization request. A request it refuses comes
// back as the address of the app with the error, when the library trusts that address, or as an
// error for the person when it does not.
func (s *Service) authorizeRequest(ctx context.Context, query string) (oauth2.AuthorizeRequester, string, error) {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, s.origin+AuthorizePath+"?"+query, http.NoBody)
	if err != nil {
		return nil, "", apperr.Invalid("The app sent a request Kenwerk cannot read.")
	}
	// The library reads an address that ends in a bare # as one without a fragment.
	if strings.Contains(r.URL.Query().Get("redirect_uri"), "#") {
		return nil, "", refusedRequest(oauth2.ErrInvalidRequest.WithHint("The redirect address has a fragment."))
	}
	ar, err := s.provider.NewAuthorizeRequest(ctx, r)
	if err != nil {
		if ar != nil && ar.IsRedirectURIValid() {
			return nil, s.errorRedirect(ctx, ar, err), nil
		}
		return nil, "", refusedRequest(err)
	}
	form := ar.GetRequestForm()
	// The answer goes back in the query of the redirect address; the browser carries it.
	if mode := form.Get("response_mode"); mode != "" && mode != "query" {
		return nil, s.errorRedirect(ctx, ar, oauth2.ErrInvalidRequest.WithHint("Kenwerk answers in the query of the redirect address only.")), nil
	}
	// Only a person approves a connection: an app cannot ask to skip the screen.
	if slices.Contains(strings.Fields(form.Get("prompt")), "none") {
		return nil, s.errorRedirect(ctx, ar, oauth2.ErrConsentRequired.WithHint("A person must approve every connection.")), nil
	}
	return ar, "", nil
}

// refusedRequest is a refused request the person is told about, in the words of the protocol.
func refusedRequest(err error) error {
	rfc := oauth2.ErrorToRFC6749Error(err)
	message := "The app sent a request Kenwerk cannot accept"
	if rfc.HintField != "" {
		message += ": " + rfc.HintField
	}
	return &apperr.Error{Kind: apperr.KindInvalid, Code: "oauth_" + rfc.ErrorField, Message: message}
}

// errorRedirect is the app's redirect address with the error of err, state and iss.
func (s *Service) errorRedirect(ctx context.Context, ar oauth2.AuthorizeRequester, err error) string {
	rec := newLocationRecorder()
	s.provider.WriteAuthorizeError(ctx, rec, ar, err)
	return rec.location()
}

// locationRecorder keeps the redirect the library writes, so the web app can follow it.
type locationRecorder struct {
	header http.Header
}

func newLocationRecorder() *locationRecorder { return &locationRecorder{header: http.Header{}} }

func (l *locationRecorder) Header() http.Header         { return l.header }
func (l *locationRecorder) Write(b []byte) (int, error) { return len(b), nil }
func (l *locationRecorder) WriteHeader(int)             {}
func (l *locationRecorder) location() string            { return l.header.Get("Location") }

// A ticket binds a consent screen to the session that opened it and to the app's exact request,
// for ten minutes: a page elsewhere cannot answer for the person, and an answer cannot be moved
// to another request (CSRF).
func (s *Service) newTicket(who Person, query string, now time.Time) string {
	until := strconv.FormatInt(now.Add(consentTicketLife).Unix(), 10)
	return base64.RawURLEncoding.EncodeToString(s.ticketMAC(who, query, until)) + "." + until
}

func (s *Service) ticketHolds(ticket string, who Person, query string, now time.Time) bool {
	macPart, until, ok := strings.Cut(ticket, ".")
	if !ok {
		return false
	}
	mac, err := base64.RawURLEncoding.DecodeString(macPart)
	if err != nil {
		return false
	}
	end, err := strconv.ParseInt(until, 10, 64)
	return err == nil && now.Unix() <= end && hmac.Equal(mac, s.ticketMAC(who, query, until))
}

func (s *Service) ticketMAC(who Person, query, until string) []byte {
	mac := hmac.New(sha256.New, s.ticket)
	sum := sha256.Sum256([]byte(query))
	mac.Write(who.SessionID[:])
	mac.Write(who.UserID[:])
	mac.Write(sum[:])
	mac.Write([]byte(until))
	return mac.Sum(nil)
}
