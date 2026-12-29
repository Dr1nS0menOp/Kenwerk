// SPDX-License-Identifier: Apache-2.0

// Package apperr holds the errors that modules return for expected situations.
// The HTTP layer turns them into status codes; anything else is a 500.
package apperr

import "errors"

// Kind classifies an error.
type Kind int

// Kinds of expected errors.
const (
	KindInvalid Kind = iota + 1
	KindNotFound
	KindForbidden
	KindConflict
	KindTooLarge
	KindBusy
	KindNoRoom
	KindTooMany
	KindRefusedText
	KindUnreachable
)

// Denied describes a refused action, so it can be audited after the
// transaction it happened in has rolled back.
type Denied struct {
	Action     string
	ObjectType string
	ObjectID   string
	SpaceID    string
}

// FieldProblem is one field of a form that was refused, so the form can show the words
// next to that field and keep every other answer (spec 074, TPL-324). Problem is a code
// the browser translates; Message is the same in English, for any other client.
type FieldProblem struct {
	Field   string            `json:"field"`
	Problem string            `json:"problem"`
	Params  map[string]string `json:"params,omitempty"`
	Message string            `json:"message"`
}

// Error is an expected failure with a message that is safe to show to users.
type Error struct {
	Kind    Kind
	Code    string
	Message string
	Denied  *Denied
	// Fields names each field of a form that was refused, when the failure is about fields.
	Fields []FieldProblem
	// Details are facts beside the message that a client shows or acts on, such as who holds a lock.
	Details map[string]any
}

// InvalidFields means some fields of a form were refused, each named with why.
func InvalidFields(code string, problems []FieldProblem) *Error {
	message := "Some answers need a change."
	for _, p := range problems {
		message += " " + p.Field + ": " + p.Message
	}
	return &Error{Kind: KindInvalid, Code: code, Message: message, Fields: problems}
}

// BaseVersionMissing means a change did not say which version it was made on, so nobody can tell
// whether it would undo the work of someone else.
func BaseVersionMissing() *Error {
	const field = "base_version"
	return &Error{Kind: KindInvalid, Code: field + "_missing",
		Message: "base_version is missing: send the number of the version you made this change on, as you read it.",
		Fields:  []FieldProblem{{Field: field, Problem: "missing", Message: "Send the version you made this change on."}}}
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// Invalid means the input was wrong.
func Invalid(message string) *Error {
	return &Error{Kind: KindInvalid, Code: "invalid_input", Message: message}
}

// NotFound means the object does not exist or may not be seen.
func NotFound() *Error {
	return &Error{Kind: KindNotFound, Code: "not_found", Message: "Not found."}
}

// Forbidden means the user can see the object but may not do this.
func Forbidden() *Error {
	return &Error{Kind: KindForbidden, Code: "forbidden", Message: "You do not have permission to do this."}
}

// Conflict means the action does not fit the current state.
func Conflict(code, message string) *Error {
	return &Error{Kind: KindConflict, Code: code, Message: message}
}

// TooLarge means the input exceeded a limit.
func TooLarge(message string) *Error {
	return &Error{Kind: KindTooLarge, Code: "too_large", Message: message}
}

// Busy means there is too much work right now, and the same request can work in a moment.
func Busy(message string) *Error {
	return &Error{Kind: KindBusy, Code: "busy", Message: message}
}

// NoRoom means the server has too little disk left to store this, while smaller work,
// such as saving text, still goes on (spec 051, D4).
func NoRoom(message string) *Error {
	return &Error{Kind: KindNoRoom, Code: "no_room", Message: message}
}

// TooMany means a person reached a limit on how many of something they may have at once.
func TooMany(code, message string) *Error {
	return &Error{Kind: KindTooMany, Code: code, Message: message}
}

// RefusedText means the text that would be the result does not pass the gate of documents.
func RefusedText() *Error {
	return &Error{Kind: KindRefusedText, Code: "document_refused", Message: "The text this would give is not a valid page. Nothing changed."}
}

// Unreachable means a service beside the application gave no usable answer.
func Unreachable(code, message string) *Error {
	return &Error{Kind: KindUnreachable, Code: code, Message: message}
}

// As extracts an *Error from err.
func As(err error) (*Error, bool) {
	var e *Error
	ok := errors.As(err, &e)
	return e, ok
}

// IsNotFound reports whether err is a not-found error.
func IsNotFound(err error) bool {
	e, ok := As(err)
	return ok && e.Kind == KindNotFound
}
