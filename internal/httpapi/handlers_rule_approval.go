// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/automation"
	"github.com/kenwerk/kenwerk/internal/jsonfault"
)

// ruleSwitchOnWaits answers an assistant's request to switch on a rule with a dangerous step
// with a pending action, which waits until its person approves it in Kenwerk (spec 121,
// PLT-184, ADR-053). It reports whether it answered. Only the module knows whether a save
// switches such steps on, so it decides, with the same guard as the save: a request that the
// save would refuse (no dry run of the holder's, no confirmation) is refused as the save would
// refuse it, and never becomes something a person is asked to approve. Every other request, and
// every other credential, goes on to the save, which holds the guard for all of them. A body that
// cannot be read or parsed is answered here as the save would, and never passed on.
func (s *Server) ruleSwitchOnWaits(w http.ResponseWriter, r *http.Request, id uuid.UUID) bool {
	p := PrincipalFrom(r.Context())
	if p == nil || !p.ViaToken || !p.Assistant {
		return false
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxSmallBody))
	if err != nil {
		answerUnreadableBody(w, err)
		return true
	}
	// The save reads the body again, and so does the pending action: whatever was read stays.
	r.Body = io.NopCloser(bytes.NewReader(body))
	var in automation.Input
	if err := json.Unmarshal(body, &in); err != nil {
		badBody(w, jsonfault.Explain(body, err, reflect.TypeFor[automation.Input]()))
		return true
	}
	waits, err := s.deps.Automation.NeedsApproval(r.Context(), s.caller(r), id, in)
	if err != nil {
		s.fail(w, r, err)
		return true
	}
	if !waits {
		return false
	}
	s.createPending(w, r, p)
	return true
}

// answerUnreadableBody answers a body that could not be read: too large, or broken on the way.
func answerUnreadableBody(w http.ResponseWriter, err error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", "The request body is too large.")
		return
	}
	badBody(w, err)
}
