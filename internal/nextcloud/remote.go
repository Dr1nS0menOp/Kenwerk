// SPDX-License-Identifier: Apache-2.0

package nextcloud

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/oauth2"
)

// Everything this package asks of Nextcloud is in this file, so the facts that were read in
// Nextcloud's public documentation but not yet tried against a running Nextcloud are in one place
// (spec 127, part 4, "Unverified points"): the addresses of the OAuth app under index.php, the
// client credentials in the body of the token request, status.php as the source of the version,
// and the OCS route of the signed-in user. No answer of Nextcloud is trusted beyond its size cap,
// and only plain text of it is kept.

const (
	// callTimeout bounds every call to Nextcloud; it is shorter than the lease of a refresh, so a
	// refresh always ends, one way or another, before another node may take the lease.
	callTimeout = 10 * time.Second
	// maxAnswer bounds an answer of status.php or of the OCS user route.
	maxAnswer = 64 << 10
	// maxRemoteText bounds a name or version taken from an answer.
	maxRemoteText = 255
	// defaultTokenLife is the life of an access token whose answer names none: Nextcloud's is an hour.
	defaultTokenLife = time.Hour
	// maxTokenLife bounds the life an answer claims, so a hostile answer cannot keep a token for ever.
	maxTokenLife = 24 * time.Hour
)

// The addresses of Nextcloud's OAuth app. Under index.php they work whether or not the Nextcloud
// rewrites its addresses, and the client follows no redirect.
const (
	authorizePath = "/index.php/apps/oauth2/authorize"
	tokenPath     = "/index.php/apps/oauth2/api/v1/token" //nolint:gosec // G101: an address of Nextcloud's OAuth app, no credential
	statusPath    = "/status.php"
	userPath      = "/ocs/v2.php/cloud/user?format=json"
)

// oauthConfig is the OAuth client of a connection. The credentials go in the body, as Nextcloud's
// documentation shows; naming the style keeps the library from trying the token request twice.
func oauthConfig(base *url.URL, clientID, secret, redirect string) *oauth2.Config {
	root := strings.TrimRight(base.String(), "/")
	return &oauth2.Config{ClientID: clientID, ClientSecret: secret, RedirectURL: redirect,
		Endpoint: oauth2.Endpoint{AuthURL: root + authorizePath, TokenURL: root + tokenPath, AuthStyle: oauth2.AuthStyleInParams}}
}

// withClient makes the OAuth library call through the connection's client and nothing else.
func withClient(ctx context.Context, client *http.Client) context.Context {
	return context.WithValue(ctx, oauth2.HTTPClient, client)
}

// tokens is a pair Nextcloud gave, checked: both tokens present and an end within a day.
type tokens struct {
	access, refresh string
	expires         time.Time
}

// errNoPair says an answer of the token route lacked a token; it is never more specific, so no
// part of the answer reaches a log.
var errNoPair = errors.New("nextcloud: the answer holds no token pair")

func pairOf(t *oauth2.Token, now time.Time) (tokens, error) {
	if t == nil || t.AccessToken == "" || t.RefreshToken == "" {
		return tokens{}, errNoPair
	}
	expires := t.Expiry
	if expires.IsZero() {
		expires = now.Add(defaultTokenLife)
	}
	if expires.After(now.Add(maxTokenLife)) {
		expires = now.Add(maxTokenLife)
	}
	return tokens{access: t.AccessToken, refresh: t.RefreshToken, expires: expires}, nil
}

// The reasons a token request failed, as the audit and the log name them. A RetrieveError prints
// the body of Nextcloud's answer, so it is mapped here and never wrapped, logged or returned.
const (
	reasonInvalidGrant  = "invalid_grant"
	reasonInvalidClient = "invalid_client"
	reasonRefused       = "token_refused"
	reasonUnreachable   = "not_reachable"
	reasonNoPair        = "no_token_pair"
)

func tokenFailure(err error) string {
	var re *oauth2.RetrieveError
	if errors.As(err, &re) {
		return refusalOf(re)
	}
	// A call that went nowhere is a *url.Error of the client; any other failure is an answer the
	// library could not take as a pair, such as one without an access token.
	var ue *url.Error
	if errors.As(err, &ue) || errors.Is(err, context.DeadlineExceeded) {
		return reasonUnreachable
	}
	return reasonNoPair
}

// refusalOf names the reason of an answer that refused a token request.
func refusalOf(re *oauth2.RetrieveError) string {
	code := re.ErrorCode
	if code == "" {
		// The library reads the code only from an answer it takes for JSON by its content type;
		// a code in a JSON body under another type still counts.
		var body struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(re.Body, &body) == nil {
			code = body.Error
		}
	}
	switch {
	case code == reasonInvalidGrant:
		return reasonInvalidGrant
	case code == reasonInvalidClient || (re.Response != nil && re.Response.StatusCode == http.StatusUnauthorized):
		return reasonInvalidClient
	default:
		return reasonRefused
	}
}

// grant is the code of a return and the PKCE verifier of its round trip (RFC 7636, S256).
type grant struct {
	code, verifier string
}

// exchange trades the code of a return from Nextcloud for a token pair, with the verifier that
// proves the code was asked for here. It answers a reason when it failed, and nothing else of the
// failure.
func exchange(ctx context.Context, client *http.Client, conf *oauth2.Config, g grant, now time.Time) (tokens, string) {
	ctx, cancel := context.WithTimeout(withClient(ctx, client), callTimeout)
	defer cancel()
	t, err := conf.Exchange(ctx, g.code, oauth2.VerifierOption(g.verifier))
	if err != nil {
		return tokens{}, tokenFailure(err)
	}
	pair, err := pairOf(t, now)
	if err != nil {
		return tokens{}, tokenFailure(err)
	}
	return pair, ""
}

// refresh spends a refresh token once. The token source is used for this one call and dropped, so
// nothing refreshes outside the lease. An answer that hands back the refresh token it was sent is
// not a new pair: Nextcloud rotates it on every refresh, and the library keeps the old one when an
// answer names none.
func refresh(ctx context.Context, client *http.Client, conf *oauth2.Config, refreshToken string, now time.Time) (tokens, string) {
	ctx, cancel := context.WithTimeout(withClient(ctx, client), callTimeout)
	defer cancel()
	t, err := conf.TokenSource(ctx, &oauth2.Token{RefreshToken: refreshToken, Expiry: time.Unix(1, 0)}).Token()
	if err != nil {
		return tokens{}, tokenFailure(err)
	}
	pair, err := pairOf(t, now)
	if err != nil {
		return tokens{}, tokenFailure(err)
	}
	if pair.refresh == refreshToken {
		return tokens{}, reasonNoPair
	}
	return pair, ""
}

// readStatus reads the version of status.php. It answers a reason when Nextcloud did not answer
// as an installed Nextcloud does.
func readStatus(ctx context.Context, client *http.Client, base *url.URL) (version, reason string) {
	var answer struct {
		Installed     bool   `json:"installed"`
		VersionString string `json:"versionstring"`
	}
	if reason := getJSON(ctx, client, strings.TrimRight(base.String(), "/")+statusPath, "", &answer); reason != "" {
		return "", reason
	}
	if !answer.Installed {
		return "", "not_installed"
	}
	return plainText(answer.VersionString, 40), ""
}

// currentUser reads the user id of the account a token belongs to.
func currentUser(ctx context.Context, client *http.Client, base *url.URL, accessToken string) (string, string) {
	var answer struct {
		OCS struct {
			Data struct {
				ID string `json:"id"`
			} `json:"data"`
		} `json:"ocs"`
	}
	if reason := getJSON(ctx, client, strings.TrimRight(base.String(), "/")+userPath, accessToken, &answer); reason != "" {
		return "", reason
	}
	id := plainText(answer.OCS.Data.ID, maxRemoteText)
	if id == "" {
		return "", "no_user"
	}
	return id, ""
}

// getJSON reads one JSON answer of at most maxAnswer bytes. The reason it answers on failure is a
// fixed word, never a part of the answer.
func getJSON(ctx context.Context, client *http.Client, address, bearer string, into any) string {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return "bad_address"
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("OCS-APIRequest", "true")
	req.Header.Set("User-Agent", "Kenwerk")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := client.Do(req)
	if err != nil {
		return reasonUnreachable
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "status_" + strconv.Itoa(resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer+1))
	if err != nil {
		return reasonUnreachable
	}
	if len(body) > maxAnswer || json.Unmarshal(body, into) != nil {
		return "bad_answer"
	}
	return ""
}

// plainText keeps a string of an answer as one line of printable characters, at most limit runes.
func plainText(s string, limit int) string {
	var b strings.Builder
	n := 0
	for _, r := range strings.TrimSpace(s) {
		if n == limit {
			break
		}
		if !unicode.IsPrint(r) {
			continue
		}
		b.WriteRune(r)
		n++
	}
	return b.String()
}
