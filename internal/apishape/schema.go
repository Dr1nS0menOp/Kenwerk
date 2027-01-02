// SPDX-License-Identifier: Apache-2.0

package apishape

import (
	"fmt"
	"go/types"
	"reflect"
	"strings"
	"unicode"
)

// Schema is a JSON Schema, as OpenAPI 3.1 holds one.
type Schema = map[string]any

const componentPath = "#/components/schemas/"

// schemas makes a schema of each type and keeps those with a name once.
type schemas struct {
	named map[string]Schema
	// from holds the type behind each name, so two types never share one.
	from map[string]types.Type
}

func anything() Schema { return Schema{} }

// kinds are the types that read and write themselves, or that say more than their kind.
var kinds = map[string]Schema{
	"github.com/google/uuid.UUID":     {"type": "string", "format": "uuid"},
	"time.Time":                       {"type": "string", "format": "date-time"},
	"encoding/json.RawMessage":        {},
	"encoding/json.Number":            {"type": "number"},
	"github.com/google/uuid.NullUUID": {"type": []string{"string", "null"}, "format": "uuid"},
}

// of is the schema of a type, as encoding/json writes and reads it.
func (s *schemas) of(t types.Type) (Schema, error) {
	switch at := types.Unalias(t).(type) {
	case *types.Named:
		return s.ofNamed(at)
	case *types.Pointer:
		inner, err := s.of(at.Elem())
		return orNull(inner), err
	case *types.Basic:
		return ofBasic(at)
	case *types.Slice:
		return s.ofSlice(at)
	case *types.Array:
		return s.listOf(at.Elem())
	case *types.Map:
		values, err := s.of(at.Elem())
		return Schema{"type": "object", "additionalProperties": values}, err
	case *types.Struct:
		fields := Schema{}
		err := s.fields(at, fields)
		return Schema{"type": "object", "properties": fields}, err
	case *types.Interface:
		return anything(), nil
	}
	return nil, fmt.Errorf("no JSON for the type %s", t)
}

// ofSlice is a list, or for bytes the text they are written as.
func (s *schemas) ofSlice(t *types.Slice) (Schema, error) {
	if b, ok := t.Elem().Underlying().(*types.Basic); ok && b.Kind() == types.Uint8 {
		return Schema{"type": "string", "contentEncoding": "base64"}, nil
	}
	return s.listOf(t.Elem())
}

func (s *schemas) listOf(element types.Type) (Schema, error) {
	items, err := s.of(element)
	return Schema{"type": "array", "items": items}, err
}

// orNull says that a value may be null as well.
func orNull(inner Schema) Schema {
	if len(inner) == 0 {
		return inner
	}
	if kind, ok := inner["type"].(string); ok {
		out := Schema{}
		for key, v := range inner {
			out[key] = v
		}
		out["type"] = []string{kind, "null"}
		return out
	}
	return Schema{"anyOf": []Schema{inner, {"type": "null"}}}
}

func ofBasic(b *types.Basic) (Schema, error) {
	switch {
	case b.Info()&types.IsString != 0:
		return Schema{"type": "string"}, nil
	case b.Info()&types.IsBoolean != 0:
		return Schema{"type": "boolean"}, nil
	case b.Info()&types.IsInteger != 0:
		return Schema{"type": "integer"}, nil
	case b.Info()&types.IsFloat != 0:
		return Schema{"type": "number"}, nil
	case b.Kind() == types.UntypedNil:
		return Schema{"type": "null"}, nil
	}
	return nil, fmt.Errorf("no JSON for the type %s", b)
}

// ownWriting is the schema of a type that says more than its kind, or writes itself.
func ownWriting(t *types.Named) (Schema, bool) {
	path := t.Obj().Name()
	if t.Obj().Pkg() != nil {
		path = t.Obj().Pkg().Path() + "." + path
	}
	if known, ok := kinds[path]; ok {
		return known, true
	}
	if writesItself(t, "MarshalJSON") || writesItself(t, "UnmarshalJSON") {
		return anything(), true
	}
	if writesItself(t, "MarshalText") || writesItself(t, "UnmarshalText") {
		return Schema{"type": "string"}, true
	}
	return nil, false
}

func (s *schemas) ofNamed(t *types.Named) (Schema, error) {
	if own, ok := ownWriting(t); ok {
		return own, nil
	}
	fields, ok := t.Underlying().(*types.Struct)
	if !ok {
		return s.of(t.Underlying())
	}
	if t.Obj().Parent() != t.Obj().Pkg().Scope() {
		return s.of(fields) // a type of one function
	}
	return s.component(t, fields)
}

// component keeps a named struct once and refers to it.
func (s *schemas) component(t *types.Named, fields *types.Struct) (Schema, error) {
	name := componentName(t)
	if had, ok := s.from[name]; ok {
		if !types.Identical(had, t) {
			return nil, fmt.Errorf("%s and %s would both be called %s", had, t, name)
		}
		return Schema{"$ref": componentPath + name}, nil
	}
	s.from[name] = t
	whole := Schema{}
	s.named[name] = Schema{"type": "object", "properties": whole}
	return Schema{"$ref": componentPath + name}, s.fields(fields, whole)
}

// writesItself reports whether a type, or a pointer to it, has the method.
func writesItself(t types.Type, method string) bool {
	found, _, _ := types.LookupFieldOrMethod(types.NewPointer(t), true, nil, method)
	_, ok := found.(*types.Func)
	return ok
}

// componentName is the name of a type in the description: that of its package and its own, and for
// a type of the API itself only its own.
func componentName(t *types.Named) string {
	name := upperFirst(t.Obj().Name())
	if pkg := t.Obj().Pkg().Name(); pkg != "httpapi" {
		name = pkg + "." + name
	}
	for arg := range t.TypeArgs().Types() {
		part := types.TypeString(arg, func(p *types.Package) string { return p.Name() })
		name += "_" + strings.Map(func(r rune) rune {
			if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' {
				return r
			}
			return '_'
		}, part)
	}
	return name
}

func upperFirst(s string) string { return strings.ToUpper(s[:1]) + s[1:] }

// fields puts the members of a struct in out, by the names encoding/json gives them. A field of the
// struct itself goes before one of a struct embedded in it.
func (s *schemas) fields(t *types.Struct, out Schema) error {
	var embedded []*types.Struct
	for i := range t.NumFields() {
		inner, err := s.field(t.Field(i), t.Tag(i), out)
		if err != nil {
			return err
		}
		if inner != nil {
			embedded = append(embedded, inner)
		}
	}
	for _, inner := range embedded {
		if err := s.beneath(inner, out); err != nil {
			return err
		}
	}
	return nil
}

// field puts one field in out. A struct embedded without a name is given back, for its members come
// after those of the struct itself.
func (s *schemas) field(field *types.Var, tag string, out Schema) (*types.Struct, error) {
	name, options, _ := strings.Cut(reflect.StructTag(tag).Get("json"), ",")
	if name == "-" && options == "" {
		return nil, nil
	}
	if field.Embedded() && name == "" {
		if inner, ok := structOf(field.Type()); ok {
			return inner, nil
		}
	}
	if !field.Exported() {
		return nil, nil
	}
	if name == "" {
		name = field.Name()
	}
	schema, err := s.of(field.Type())
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	if strings.Contains(options, "string") {
		schema = Schema{"type": "string"}
	}
	out[name] = schema
	return nil, nil
}

// beneath adds the members of an embedded struct that out does not name yet.
func (s *schemas) beneath(t *types.Struct, out Schema) error {
	deeper := Schema{}
	if err := s.fields(t, deeper); err != nil {
		return err
	}
	for name, schema := range deeper {
		if _, taken := out[name]; !taken {
			out[name] = schema
		}
	}
	return nil
}

// structOf gives the struct an embedded field holds, unless its type writes itself.
func structOf(t types.Type) (*types.Struct, bool) {
	if p, ok := types.Unalias(t).(*types.Pointer); ok {
		t = p.Elem()
	}
	if writesItself(t, "MarshalJSON") {
		return nil, false
	}
	inner, ok := t.Underlying().(*types.Struct)
	return inner, ok
}
