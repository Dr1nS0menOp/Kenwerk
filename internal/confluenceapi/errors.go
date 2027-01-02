// SPDX-License-Identifier: Apache-2.0

// Package confluenceapi reads a Confluence Cloud site through its public REST API (spec 125). It
// holds what is the same for every call: the credential's header, the pace, the error classes, the
// paging and the scopes. What the answers mean for an import is the business of internal/exchange.
//
// Every call is a read, so every call may be tried again. The package never writes to a site.
package confluenceapi

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/outward"
)

// Class says what an import does about an error (spec 125, D18).
type Class uint8

// The classes of error, in the words of the spec.
const (
	// ClassCredential: the token was refused, or has no access: a 401, or on the first calls the 403 or
	// the 404 that Confluence Cloud answers a wrong or missing credential with. The run stops as failed; a new
	// token may resume it.
	ClassCredential Class = iota + 1
	// ClassScope: a call the scopes should allow was refused. The run stops with the scope it lacked.
	ClassScope
	// ClassNotVisible: one item cannot be read by this token. It is counted and left out.
	ClassNotVisible
	// ClassGone: the space is gone. The run stops.
	ClassGone
	// ClassTransient: the site did not answer well, after the retries. The item is a warning.
	ClassTransient
	// ClassTooManyFailures: ten calls in a row failed as ClassTransient. The run stops, resumable.
	ClassTooManyFailures
	// ClassOurMistake: the site refused the form of a request (400). The run stops: the API changed
	// or this importer is wrong.
	ClassOurMistake
	// ClassHostile: an answer was not the JSON expected, or was too large. The item is a warning.
	ClassHostile
	// ClassRefused: this installation does not call that address (host not allowed, private address).
	ClassRefused
	// ClassGateway: a token with scopes was sent to the address of the site. Such a token works only
	// through the gateway of the vendor, which needs the cloud id of the site.
	ClassGateway
	// ClassTooManyPauses: the site asked for a pause more often in a row than a read waits for. The
	// run stops, resumable.
	ClassTooManyPauses
)

// tooLarge says whether an error is an answer larger than is read.
func tooLarge(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.TooLarge
}

// Error is a failed call. Its text names the call and what to do, never the address, the query, an
// answer or a credential: those can hold secrets or other people's words (SEC-356, SEC-357).
type Error struct {
	Class  Class
	Call   Call
	Status int
	// Missing are the scopes a ClassScope error says the token lacks.
	Missing []string
	// ScopeCheck says that the site answered with a scope check that failed. It never names the
	// scope, so the sentence lists every scope the import needs.
	ScopeCheck bool
	// TooLarge says that a ClassHostile answer was larger than is read. A list may then be asked for in
	// smaller parts (EachWithBodies).
	TooLarge bool
	cause    error
}

// classText is the sentence of the classes whose words need nothing of the call.
var classText = map[Class]string{ //nolint:gosec // G101: sentences for the screen, not a credential, though one is about a token.
	ClassCredential:      "The token was refused, or it has no access to the site: it expired, was revoked, or the address and e-mail do not belong together.",
	ClassGone:            "The space is gone: it was deleted, this token may not see it, or the site no longer accepts the token.",
	ClassTooManyFailures: "The site failed ten calls in a row, so the read stopped. It can go on later.",
	ClassGateway:         "A token with scopes works only through the gateway of the vendor. Give the cloud id of the site as well: the site shows it at its address followed by /_edge/tenant_info.",
	ClassTooManyPauses:   "The site kept asking for a pause, so the read stopped. It can go on later.",
}

// forbiddenAtFirstSentence is the words for a 403 on a call that checks a connection. It claims no
// missing scope, because the site did not say that one is missing.
const forbiddenAtFirstSentence = "The site did not accept the e-mail address and the token together, or the account of the token has no access."

// refusedSentence is what a refused call says when the module that refused it names nothing of its own.
// The error of a refused dial holds the address it was refused, which is not for a screen or a log.
const refusedSentence = "it is not an address this installation may call."

func (e *Error) Error() string {
	if e.Class == ClassCredential && e.Status == http.StatusForbidden {
		return forbiddenAtFirstSentence
	}
	if text, ok := classText[e.Class]; ok {
		return text
	}
	switch e.Class {
	case ClassScope:
		return e.scopeText()
	case ClassNotVisible:
		return "The token cannot see one of the " + e.Call.What + "."
	case ClassTransient:
		return "The site did not answer well enough when reading " + e.Call.What + "."
	case ClassOurMistake:
		return fmt.Sprintf("The site refused a request for %s (status %d). The import may be out of date with the site.", e.Call.What, e.Status)
	case ClassHostile:
		return "An answer about " + e.Call.What + " was not what was expected, and was left out."
	case ClassRefused:
		return "This installation does not call that address: " + e.refusal()
	}
	return "The site could not be read."
}

// scopeText says which scope a refused call needs, or, when the site only said that a check failed,
// every scope the import needs.
func (e *Error) scopeText() string {
	if e.ScopeCheck {
		return "The site says the token lacks a scope, and does not say which. A token for this import needs all of these: " + strings.Join(Scopes(), ", ") + "."
	}
	return "The token may not read " + e.Call.What + ". It needs the scope " + strings.Join(e.Missing, " and ") + "."
}

func (e *Error) Unwrap() error { return e.cause }

// refusal is the reason a call was refused. A sentence that the installation wrote for a person (an
// apperr) is given as it is. The error of a refused dial is not: it holds the address that was
// refused, so it is replaced by a fixed sentence.
func (e *Error) refusal() string {
	var written *apperr.Error
	if errors.As(e.cause, &written) && !errors.Is(e.cause, outward.ErrRefused) {
		return written.Error()
	}
	return refusedSentence
}

// Stops says whether a run ends on this error, as the table of D18 says.
func (e *Error) Stops() bool {
	switch e.Class {
	case ClassCredential, ClassScope, ClassGone, ClassTooManyFailures, ClassOurMistake, ClassRefused, ClassGateway, ClassTooManyPauses:
		return true
	}
	return false
}

// Resumable says whether the error is the site's being too busy or too poorly to go on now, so that
// the read may be taken up again from what it has kept, after a pause, in a fresh job.
func (e *Error) Resumable() bool {
	return e.Class == ClassTooManyFailures || e.Class == ClassTooManyPauses
}

// ClassOf is the class of an error of this package, or 0 for any other.
func ClassOf(err error) Class {
	var e *Error
	if errors.As(err, &e) {
		return e.Class
	}
	return 0
}
