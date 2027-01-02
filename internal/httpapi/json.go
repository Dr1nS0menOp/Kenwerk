// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/jsonfault"
)

type errorBody struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		// Fields names the refused fields of a form, each with why (spec 074, TPL-324).
		Fields []apperr.FieldProblem `json:"fields,omitempty"`
		// Details are facts beside the message, such as who holds a whiteboard (spec 128, D75).
		Details map[string]any `json:"details,omitempty"`
		// Scope and ClassicScope name what a token lacks, on a refusal for scope alone: the granular
		// scope of the route and the classic scope that would do as well (spec 129, D16).
		Scope        string `json:"scope,omitempty"`
		ClassicScope string `json:"classic_scope,omitempty"`
		// PendingAction is the action that waits for a person, when the code is approval_required
		// (spec 096).
		PendingAction *pendingRef `json:"pending_action,omitempty"`
	} `json:"error"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(true)
	_ = enc.Encode(v)
}

// writeError sends {"error":{"code":..., "message":...}}. Messages are meant
// for users: never put internal details in them.
func writeError(w http.ResponseWriter, status int, code, message string) {
	writeExpected(w, status, &apperr.Error{Code: code, Message: message})
}

// writeExpected is writeError with all an expected error tells.
func writeExpected(w http.ResponseWriter, status int, e *apperr.Error) {
	var b errorBody
	b.Error.Code, b.Error.Message, b.Error.Fields, b.Error.Details = e.Code, e.Message, e.Fields, e.Details
	writeJSON(w, status, b)
}

// errBodyTooLarge is a body past the limit of its route, which a client may answer by sending less.
var errBodyTooLarge = errors.New("JSON body too large")

// requireJSON refuses a body that does not say it is JSON.
func requireJSON(r *http.Request) error {
	if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		return jsonfault.Refuse("Send the body as JSON, with the header Content-Type: application/json.")
	}
	return nil
}

// decodeJSON reads exactly one JSON object with known fields only. Its error is errBodyTooLarge, or
// says what is wrong with the body in words for the client; badBody answers either.
func decodeJSON(w http.ResponseWriter, r *http.Request, maxBytes int64, dst any) error {
	if err := requireJSON(r); err != nil {
		return err
	}
	var seen firstBytes
	dec := json.NewDecoder(io.TeeReader(http.MaxBytesReader(w, r.Body, maxBytes), &seen))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return errBodyTooLarge
		}
		return jsonfault.Explain(seen.kept.Bytes(), err, reflect.TypeOf(dst).Elem())
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return jsonfault.MoreThanOne()
	}
	return nil
}
