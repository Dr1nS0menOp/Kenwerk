// SPDX-License-Identifier: Apache-2.0

package apishape

import (
	"fmt"
	"go/ast"
	"go/types"
	"slices"
)

// reader collects what one handler takes and answers.
type reader struct {
	c     *code
	s     *schemas
	route *Route
	err   error
	// log says where each gap of the route was found.
	log []string
	// sniffed marks an answer whose kind http.ServeContent finds.
	sniffed bool
}

// gap keeps that the generator cannot read a part of the route, which it saw at the node.
func (r *reader) gap(part string, at ast.Node, what string) {
	if !slices.Contains(r.route.Gaps, part) {
		r.route.Gaps = append(r.route.Gaps, part)
		slices.Sort(r.route.Gaps)
	}
	found := fmt.Sprintf("%s at %s: %s", part, r.c.fset.Position(at.Pos()), what)
	if !slices.Contains(r.log, found) {
		r.log = append(r.log, found)
	}
}

// see takes in one node of a handler or of a helper it calls.
func (r *reader) see(n ast.Node, in *frame) {
	switch at := n.(type) {
	case *ast.CallExpr:
		r.handedOn(at, in)
		if fn, _ := r.c.calleeOf(at); fn != nil {
			r.call(at, fn, in)
		}
	case *ast.IndexExpr:
		r.indexedQuery(at, in)
	case *ast.RangeStmt:
		r.rangedQuery(at, in)
	case *ast.CompositeLit:
		r.bodyInLiteral(at, in)
	}
}

// effects says what a call of a function of the standard library adds to a route.
var effects = map[string]func(*reader, *ast.CallExpr, *frame){
	"(net/http.ResponseWriter).WriteHeader": func(r *reader, call *ast.CallExpr, in *frame) { r.bare(value{call.Args[0], in}) },
	"net/http.Redirect":                     func(r *reader, call *ast.CallExpr, in *frame) { r.bare(value{call.Args[3], in}) },
	"net/http.ServeContent":                 func(r *reader, _ *ast.CallExpr, _ *frame) { r.sniffed = true; r.answered(done) },
	"(net/http.Header).Set":                 (*reader).contentType,
	"(net/url.Values).Get":                  (*reader).namedParam,
	"(net/url.Values).Has":                  (*reader).namedParam,
	"(*net/http.Request).FormValue":         (*reader).formValue,
	"(*net/http.Request).PostFormValue":     (*reader).formValue,
	"(*net/http.Request).FormFile":          (*reader).upload,
	"(*net/http.Request).MultipartReader":   (*reader).upload,
}

func (r *reader) call(call *ast.CallExpr, fn *types.Func, in *frame) {
	if fn.Pkg() == r.c.pkg {
		r.ownCall(call, fn.Name(), in)
		return
	}
	if effect, ok := effects[fn.FullName()]; ok {
		effect(r, call, in)
	}
}

// bodyAt says which argument of the helpers that read a JSON body it is read into.
var bodyAt = map[string]int{"decodeJSON": 3, "readJSON": 3, "body": 2, "decodeConfirmed": 2}

// ownCall takes in a call of a helper of the API itself.
func (r *reader) ownCall(call *ast.CallExpr, name string, in *frame) {
	if name == "writeJSON" {
		r.answer(call, in)
		return
	}
	at, reads := bodyAt[name]
	switch {
	case !reads || at >= len(call.Args):
	case name == "decodeConfirmed":
		r.body(value{call.Args[at], in}, r.confirmed)
	default:
		r.body(value{call.Args[at], in}, r.s.of)
	}
}

// jsonBody marks a body that Body describes, so that a look at the raw body adds nothing.
const jsonBody = "application/json"

// body keeps the type a JSON body is read into, described by schemaOf. The innermost helper is met
// last and reads the same value, so the first one counts.
func (r *reader) body(into value, schemaOf func(types.Type) (Schema, error)) {
	r.route.OtherBody = jsonBody
	if r.route.Body != nil || r.err != nil {
		return
	}
	t := r.c.typeOf(into)
	if _, ok := types.Unalias(t).(*types.Pointer); !ok {
		t = r.c.typeOf(r.c.resolve(into))
	}
	if p, ok := types.Unalias(t).(*types.Pointer); ok {
		t = p.Elem()
	}
	r.route.Body, r.err = schemaOf(t)
}

// confirmed is the body of a change that is sent beside the code that confirms it.
func (r *reader) confirmed(t types.Type) (Schema, error) {
	fields, ok := t.Underlying().(*types.Struct)
	if !ok {
		return nil, fmt.Errorf("%s is no confirmed change", t)
	}
	change, ok := structOf(fields.Field(0).Type())
	if !ok {
		return nil, fmt.Errorf("%s holds no change", t)
	}
	properties := Schema{"code": Schema{"type": "string"}}
	err := r.s.fields(change, properties)
	return Schema{"type": "object", "properties": properties}, err
}
