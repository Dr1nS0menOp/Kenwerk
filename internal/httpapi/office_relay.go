// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/kenwerk/kenwerk/internal/config"
	"github.com/kenwerk/kenwerk/internal/officerelay"
)

// The relay of the office editor (spec 126, 6.2) answers a host name of its own, in front of
// everything that knows a session.

// officeGuessesPerMinute is how often one address may name a document or a token that is not open
// before the database is asked nothing more for it.
const officeGuessesPerMinute = 60

// officeGuesses counts those per network address.
type officeGuesses struct{ byAddress *limiter }

func (g officeGuesses) Spent(r *http.Request) bool {
	return g.byAddress.spent(addressKey(ClientIPFrom(r.Context())))
}

func (g officeGuesses) Count(r *http.Request) {
	g.byAddress.allow(addressKey(ClientIPFrom(r.Context())))
}

// withOfficeRelay hands the requests to the host name of the office editor to the relay, and none
// of them to Kenwerk. The host in force can change while the node runs.
func (s *Server) withOfficeRelay() func(http.Handler) http.Handler {
	relay := officerelay.New(officerelay.Options{Office: s.deps.Office, PublicOrigin: s.deps.Config.PublicOrigin(), Log: s.deps.Log,
		Guesses: officeGuesses{byAddress: newLimiter(officeGuessesPerMinute, time.Minute)}})
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := s.deps.Connections.InForce().OfficeEditor.PublicURL
			if s.deps.Office == nil || !reaches(r, origin) {
				next.ServeHTTP(w, r)
				return
			}
			chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { relay.Serve(w, r, origin) }),
				withAcquireLimit, withQueryLimit).ServeHTTP(w, r)
		})
	}
}

// reaches says whether a request came in under the host of an origin.
func reaches(r *http.Request, origin string) bool {
	if origin == "" {
		return false
	}
	u, err := url.Parse(origin)
	return err == nil && strings.EqualFold(config.WithoutUsualPort(u.Scheme, r.Host), u.Host)
}
