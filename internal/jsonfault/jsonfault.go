// SPDX-License-Identifier: Apache-2.0

// Package jsonfault says what is wrong with JSON that a type refused: which field, and what belongs
// in it. It speaks in words of the API: never with a value that was sent, which may be a secret, and
// never with the types of the program or the words of the JSON package, which are no promise to a
// client. An unknown field is named only when its name has the shape of a field name.
package jsonfault

import (
	"bytes"
	"encoding"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/kenwerk/kenwerk/internal/apperr"
)

// What a field takes, in the words of an answer.
const (
	Text     = "text"
	ID       = "an id"
	yesNo    = "true or false"
	whole    = "a whole number"
	count    = "a whole number of 0 or more"
	number   = "a number"
	moment   = "a date and time such as 2026-01-31T09:00:00Z"
	base64   = "text in base64"
	list     = "a list"
	object   = "an object"
	anything = "a valid value"
)

// Why a field is refused, for a client that acts on it.
const (
	problemType    = "wrong_type"
	problemUnknown = "unknown_field"
	problemMissing = "missing"
)

const (
	// maxFaults is how many fields one refusal names.
	maxFaults = 10
	// maxDepth bounds the work on JSON that nests deeply, because every level is read again.
	maxDepth = 16
	// unnamed stands for a field whose name is not one the API could have.
	unnamed = "?"
)

// invalid opens every refusal of JSON that parses.
const invalid = "The request body is not valid."

// fieldName is what a name of the API looks like. Any other name is not repeated in an answer.
var fieldName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// Refuse makes the refusal of a request that cannot be read.
func Refuse(message string, fields ...apperr.FieldProblem) *apperr.Error {
	return &apperr.Error{Kind: apperr.KindInvalid, Code: "bad_request", Message: message, Fields: fields}
}

// Unreadable is the refusal when nothing more can be told.
func Unreadable() *apperr.Error { return Refuse(invalid) }

// WrongType refuses a field, or a parameter, that takes something else than was sent.
func WrongType(field, takes string) apperr.FieldProblem {
	return apperr.FieldProblem{Field: field, Problem: problemType, Message: "must be " + takes}
}

// Missing refuses a body without a field its route cannot do without.
func Missing(field string) *apperr.Error {
	return refuseFields([]apperr.FieldProblem{{Field: field, Problem: problemMissing, Message: "is missing"}})
}

// Field refuses one field that takes something else than was sent.
func Field(field, takes string) *apperr.Error {
	return refuseFields([]apperr.FieldProblem{WrongType(field, takes)})
}

// MoreThanOne refuses a body with something behind its object.
func MoreThanOne() *apperr.Error {
	return Refuse("The request body holds more than one JSON object, or something after it.")
}

func refuseFields(fields []apperr.FieldProblem) *apperr.Error {
	message := invalid
	for _, f := range fields {
		message += " " + f.Field + " " + f.Message + "."
	}
	return Refuse(message, fields...)
}

// Explain turns err, from decoding raw into a value of type t with unknown fields refused, into the
// refusal a client gets. raw may be cut off, and then no field is named.
func Explain(raw []byte, err error, t reflect.Type) *apperr.Error {
	var syntax *json.SyntaxError
	switch {
	case errors.Is(err, io.EOF):
		return Refuse("The request body is empty. Send a JSON object.")
	case errors.Is(err, io.ErrUnexpectedEOF):
		return Refuse("The request body is not valid JSON: it ends too early.")
	case errors.As(err, &syntax):
		return Refuse(fmt.Sprintf("The request body is not valid JSON: it goes wrong at byte %d.", syntax.Offset))
	}
	var first json.RawMessage
	if json.NewDecoder(bytes.NewReader(raw)).Decode(&first) != nil {
		return Unreadable()
	}
	var f faults
	f.look(place{t: t}, first)
	if len(f.found) == 1 && f.found[0].Field == "" {
		return Refuse("The request body must be a JSON object.")
	}
	return refuseFields(f.found)
}

// faults collects the fields that do not fit the type they are read into.
type faults struct {
	found []apperr.FieldProblem
	// looked counts the members and items the search went through. A sender chooses how many a body
	// holds, so the search ends once it has enough faults, and the tests hold it to that.
	looked int
	// structs keeps the fields of the structs met so far: a list can hold the same one many times.
	structs map[reflect.Type]*structFields
}

// place is where in the JSON the search is, and the type that belongs there.
type place struct {
	path  string
	t     reflect.Type
	depth int
}

func (p place) member(name string, t reflect.Type) place {
	if !fieldName.MatchString(name) {
		name = unnamed
	}
	if p.path != "" {
		name = p.path + "." + name
	}
	return place{path: name, t: t, depth: p.depth + 1}
}

func (f *faults) add(found apperr.FieldProblem) { f.found = append(f.found, found) }

// look finds what in raw does not fit: the innermost field, not the object around it. It adds at most
// one fault itself, so the loops that call it are what stops at maxFaults.
func (f *faults) look(at place, raw json.RawMessage) {
	if at.depth > maxDepth || fits(raw, at.t) {
		return
	}
	for at.t.Kind() == reflect.Pointer {
		at.t = at.t.Elem()
	}
	switch {
	case readsItself(at.t):
		f.add(WrongType(at.path, Words(at.t)))
	case at.t.Kind() == reflect.Struct || at.t.Kind() == reflect.Map:
		f.lookInObject(at, raw)
	case at.t.Kind() == reflect.Slice && at.t.Elem().Kind() != reflect.Uint8:
		f.lookInList(at, raw)
	default:
		f.add(WrongType(at.path, Words(at.t)))
	}
}

func (f *faults) lookInObject(at place, raw json.RawMessage) {
	var members map[string]json.RawMessage
	if json.Unmarshal(raw, &members) != nil {
		f.add(WrongType(at.path, object))
		return
	}
	typeOf := func(string) reflect.Type { return at.t.Elem() }
	if at.t.Kind() == reflect.Struct {
		typeOf = f.fieldsOf(at.t).typeOf
	}
	for _, name := range slices.Sorted(maps.Keys(members)) {
		if len(f.found) == maxFaults {
			return
		}
		f.looked++
		t := typeOf(name)
		if t == nil {
			f.add(apperr.FieldProblem{Field: at.member(name, nil).path, Problem: problemUnknown,
				Message: "is an unknown field, the known ones are: " + f.fieldsOf(at.t).names})
			continue
		}
		f.look(at.member(name, t), members[name])
	}
}

func (f *faults) lookInList(at place, raw json.RawMessage) {
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		f.add(WrongType(at.path, list))
		return
	}
	for i, item := range items {
		if len(f.found) == maxFaults {
			return
		}
		f.looked++
		f.look(place{path: fmt.Sprintf("%s[%d]", at.path, i), t: at.t.Elem(), depth: at.depth + 1}, item)
	}
}

// fits reports whether raw reads as a t with unknown fields refused.
func fits(raw json.RawMessage, t reflect.Type) bool {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	return dec.Decode(reflect.New(t).Interface()) == nil
}

var (
	jsonReader = reflect.TypeFor[json.Unmarshaler]()
	textReader = reflect.TypeFor[encoding.TextUnmarshaler]()
)

// readsItself reports whether a type has its own way to read JSON, which hides what is inside it.
func readsItself(t reflect.Type) bool {
	p := reflect.PointerTo(t)
	return p.Implements(jsonReader) || p.Implements(textReader)
}

// structFields are the members encoding/json reads into a struct.
type structFields struct {
	fields []structField
	// names lists them all, for an answer.
	names string
}

type structField struct {
	name string
	t    reflect.Type
}

// typeOf finds the type of a member as encoding/json does, whatever its case, and nil when there is
// none of that name.
func (s *structFields) typeOf(name string) reflect.Type {
	for _, field := range s.fields {
		if strings.EqualFold(field.name, name) {
			return field.t
		}
	}
	return nil
}

// fieldsOf reads the members of a struct once, however often the search meets it.
func (f *faults) fieldsOf(t reflect.Type) *structFields {
	if known, ok := f.structs[t]; ok {
		return known
	}
	if f.structs == nil {
		f.structs = map[reflect.Type]*structFields{}
	}
	f.structs[t] = readFields(t)
	return f.structs[t]
}

func readFields(t reflect.Type) *structFields {
	out := &structFields{}
	names := []string{}
	for _, field := range reflect.VisibleFields(t) {
		tagged, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		if !field.IsExported() || tagged == "-" || (field.Anonymous && tagged == "") {
			continue
		}
		if tagged == "" {
			tagged = field.Name
		}
		out.fields = append(out.fields, structField{name: tagged, t: field.Type})
		names = append(names, tagged)
	}
	slices.Sort(names)
	out.names = strings.Join(names, ", ")
	return out
}

// Words says what a field of a type takes.
func Words(t reflect.Type) string {
	switch t {
	case reflect.TypeFor[uuid.UUID]():
		return ID
	case reflect.TypeFor[time.Time]():
		return moment
	}
	if readsItself(t) {
		return anything
	}
	switch t.Kind() {
	case reflect.String:
		return Text
	case reflect.Bool:
		return yesNo
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return whole
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return count
	case reflect.Float32, reflect.Float64:
		return number
	case reflect.Slice:
		return base64
	}
	return anything
}
