// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"bytes"
	"errors"
	"net/http"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/jsonfault"
)

// maxExplainedBody is how much of a body is kept to say what is wrong with it. The rare larger one
// is refused without naming a field, so that a whole document is not held twice.
const maxExplainedBody = 1 << 20

// firstBytes keeps the start of what is written to it.
type firstBytes struct{ kept bytes.Buffer }

func (f *firstBytes) Write(p []byte) (int, error) {
	f.kept.Write(p[:min(len(p), maxExplainedBody-f.kept.Len())])
	return len(p), nil
}

// badBody answers a body that could not be read: 413 when it was past the limit of its route, and
// 400 with what is wrong when it is not valid.
func badBody(w http.ResponseWriter, err error) {
	if errors.Is(err, errBodyTooLarge) {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", "The request body is larger than this route takes.")
		return
	}
	refusal, ok := apperr.As(err)
	if !ok {
		refusal = jsonfault.Unreadable()
	}
	writeExpected(w, http.StatusBadRequest, refusal)
}

// readJSON reads a JSON body of at most maxBytes into dst, and answers for itself when it cannot.
func readJSON(w http.ResponseWriter, r *http.Request, maxBytes int64, dst any) bool {
	if err := decodeJSON(w, r, maxBytes, dst); err != nil {
		badBody(w, err)
		return false
	}
	return true
}

// badQuery refuses a query parameter by its name, with what it takes.
func badQuery(w http.ResponseWriter, name, takes string) {
	writeExpected(w, http.StatusBadRequest,
		jsonfault.Refuse("The query parameter "+name+" must be "+takes+".", jsonfault.WrongType(name, takes)))
}

func badQueryID(w http.ResponseWriter, name string) { badQuery(w, name, jsonfault.ID) }
