// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/automation"
)

// The incoming calls of rules (spec 121, PLT-179 to PLT-181). Both /hooks/ routes are public: an
// outside system has no session here. The unsigned route's permission is the token in its path,
// the signed route's is the signature. Every refusal of the signed route answers alike, and the
// counts of a network address come before anything of a call is read.

const (
	// hookWindow is the window of the counts of incoming calls.
	hookWindow = time.Minute
	// hookCallsPerNode bounds the calls one node takes on the /hooks/ routes a minute, from every
	// network address together, before it asks the database anything of them (spec 121, D190).
	hookCallsPerNode = 3000
	// hookNodeKey is the one key of the count of the node.
	hookNodeKey = "node"
)

// registerHookRoutes registers the two public routes of incoming calls; on keeps them behind the
// experimental part of automation.
func (s *Server) registerHookRoutes(on func(http.HandlerFunc) http.HandlerFunc) {
	// Public: an outside system has no session here. The 256-bit token in the address
	// is the permission, it is stored hashed, an unknown token is a plain 404, and the
	// rule still acts only as its account, within its limit of runs per hour. The calls of a
	// network address are counted first, as for the signed route (spec 121, D173).
	s.router.HandleFunc("POST /hooks/{token}", Public, s.hookLimits(s.hookCallers(on(s.handleIncomingHook))))
	// Public, for the same reason: the address id is not a secret, and the only permission is the
	// signature of Standard Webhooks over the call, with the secret of that address (spec 121,
	// PLT-179). Every refusal answers alike, and the counts bound the cost of a flood (PLT-180).
	s.router.HandleFunc("POST /hooks/in/{address}", Public,
		s.hookLimits(s.signedAddressLimit(s.hookCallers(on(s.handleSignedHook)))))
}

// hookLimits counts a call against what this node takes on the /hooks/ routes, before the database
// is asked anything (spec 121, D173, D190): the calls of its network address first, so one address
// cannot use up the count of the node, then those of the node.
func (s *Server) hookLimits(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.hookCallsByAddress.allow(addressKey(metaFrom(r).IP)) || !s.hookCallsAll.allow(hookNodeKey) {
			refuseTooManyCalls(w)
			return
		}
		next(w, r)
	}
}

// signedAddressLimit counts a call against the calls its signed address takes on this node, whether
// the address exists or not, so a flood on one address costs the database nothing past the count
// (D190). What is no address, as an id writes it, is refused like every other call; it has spent
// the counts of its network address and of the node, but no count of an address and nothing in
// the database.
func (s *Server) signedAddressLimit(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		address := r.PathValue("address")
		if id, err := uuid.Parse(address); err != nil || id.String() != address {
			refuseCall(w)
			return
		}
		if !s.hookCallsByHook.allow(address) {
			refuseTooManyCalls(w)
			return
		}
		next(w, r)
	}
}

// hookCallers counts a call of a network address against the /hooks/ routes on every node, through
// the database (spec 121, D173).
func (s *Server) hookCallers(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key := addressKey(metaFrom(r).IP)
		err := s.deps.Automation.CountHookCaller(r.Context(), key)
		if errors.Is(err, automation.ErrTooManyCalls) {
			refuseTooManyCalls(w)
			return
		}
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		next(w, r)
	}
}

// handleSignedHook takes a call signed as Standard Webhooks says. The body is read as raw bytes,
// at most automation.MaxHookBody of them, because the signature is over those very bytes.
func (s *Server) handleSignedHook(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, automation.MaxHookBody))
	if err != nil {
		refuseCall(w)
		return
	}
	err = s.deps.Automation.ReceiveSigned(r.Context(), automation.SignedCall{
		Address:   r.PathValue("address"),
		MessageID: r.Header.Get("webhook-id"),
		Timestamp: r.Header.Get("webhook-timestamp"),
		Signature: r.Header.Get("webhook-signature"),
		Body:      body,
	})
	switch {
	case err == nil:
		w.WriteHeader(http.StatusAccepted)
	case errors.Is(err, automation.ErrCallRefused):
		refuseCall(w)
	case errors.Is(err, automation.ErrTooManyCalls):
		refuseTooManyCalls(w)
	default:
		s.internalError(w, r, err)
	}
}

// refuseCall is the one answer of every refusal of a signed call, so a caller learns nothing about
// which check failed (spec 121, D172).
func refuseCall(w http.ResponseWriter) {
	writeError(w, http.StatusUnauthorized, "call_refused", "This call is refused.")
}

// refuseTooManyCalls answers a call past a count of a minute.
func refuseTooManyCalls(w http.ResponseWriter) {
	w.Header().Set("Retry-After", strconv.Itoa(int(hookWindow.Seconds())))
	writeError(w, http.StatusTooManyRequests, "too_many_calls", "Too many calls. Try again in a minute.")
}
