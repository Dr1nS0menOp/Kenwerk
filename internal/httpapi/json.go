// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/kenwerk/kenwerk/internal/apperr"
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

var (
	errBadJSON = errors.New("invalid JSON body")
	// errBodyTooLarge is a body past the limit of its route, which a client may answer by sending less.
	errBodyTooLarge = errors.New("JSON body too large")
)

// decodeJSON reads exactly one JSON object with known fields only.
func decodeJSON(w http.ResponseWriter, r *http.Request, maxBytes int64, dst any) error {
	if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		return errBadJSON
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return errBodyTooLarge
		}
		return errBadJSON
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errBadJSON
	}
	return nil
}
