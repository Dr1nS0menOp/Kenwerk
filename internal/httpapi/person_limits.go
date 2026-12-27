// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"net/http"
	"strconv"
	"time"

	"github.com/kenwerk/kenwerk/internal/config"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// The limits of one person on top of what admission does for a node (spec 110), unless the
// operator sets others (D10). Each node counts them in memory: a shared count would write once
// for every request (D3).
const (
	// sessionCallsPerMinute counts every request of one person's sessions together, so ten
	// sessions are not ten times the room of one. A browser in normal use makes a few dozen.
	sessionCallsPerMinute = config.DefaultSessionRequestsPerMinute
	// heavyCallsPerMinute counts one person's search, exports and reports, through any
	// credential: the class that admission gives a quarter of the connections (ARC-233).
	heavyCallsPerMinute = config.DefaultHeavyRequestsPerMinute
)

// Names of the limits of a person, as the audit log and the error code give them.
const (
	limitSession = "session"
	limitHeavy   = "heavy"
)

// personLimits are the counters of spec 110.
type personLimits struct {
	sessions *limiter
	heavy    *limiter
}

// newPersonLimits counts with the operator's limits; a limit of zero is the default.
func newPersonLimits(set config.RequestLimits) personLimits {
	return personLimits{
		sessions: newLimiter(orDefault(set.SessionPerMinute, sessionCallsPerMinute), time.Minute),
		heavy:    newLimiter(orDefault(set.HeavyPerMinute, heavyCallsPerMinute), time.Minute),
	}
}

func orDefault(n, def int) int {
	if n < 1 {
		return def
	}
	return n
}

// heavyOverLimit counts one request of a person against the limit of heavy work, if the
// request is heavy, and reports whether it is past it.
func (s *Server) heavyOverLimit(r *http.Request, p *identity.Principal) bool {
	return classOf(r) == classHeavy && !s.personLimits.heavy.allow(p.User.ID.String())
}

// sessionOverLimit counts one request of a session against the limits of its person and
// names the first it is past, or "" when it may go on.
func (s *Server) sessionOverLimit(r *http.Request, p *identity.Principal) string {
	switch {
	case !s.personLimits.sessions.allow(p.User.ID.String()):
		return limitSession
	case s.heavyOverLimit(r, p):
		return limitHeavy
	}
	return ""
}

// sessionMayGoOn applies the limits of a session's person, and answers the request when it
// refuses.
func (s *Server) sessionMayGoOn(w http.ResponseWriter, r *http.Request, p *identity.Principal) bool {
	limit := s.sessionOverLimit(r, p)
	if limit == "" {
		return true
	}
	s.refuseOverLimit(w, r, p, limit)
	return false
}

// refuseOverLimit answers a request past a limit, of a token or of a session's person, and notes it.
func (s *Server) refuseOverLimit(w http.ResponseWriter, r *http.Request, p *identity.Principal, limit string) {
	if p.ViaToken {
		s.refuseRate(w, r, p, limit)
		return
	}
	// One note a minute per person, so a runaway page or script does not fill the log.
	if s.credentialLimits.refusalNotes.allow("person:" + p.User.ID.String()) {
		if err := s.deps.Identity.RecordSessionRateLimited(r.Context(), s.caller(r), limit); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	w.Header().Set("Retry-After", strconv.Itoa(rateLimitedRetrySeconds))
	writeError(w, http.StatusTooManyRequests, "too_many_requests", "Too many requests. Wait a minute.")
}
