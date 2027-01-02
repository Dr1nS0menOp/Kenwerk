// SPDX-License-Identifier: Apache-2.0

package apishape

import (
	"cmp"
	"errors"
	"fmt"
	"go/ast"
	"go/types"
	"net/http"
	"slices"
	"strconv"
)

// Param is one query parameter of a route.
type Param struct {
	Name   string `json:"name"`
	Schema Schema `json:"schema"`
}

// Route is what one route takes and answers. A schema under an answer is nil when the answer has
// no body.
type Route struct {
	// Body is the JSON body, if the route reads one.
	Body Schema `json:"body,omitempty"`
	// OtherBody is the kind of a body that Body does not describe, such as a file.
	OtherBody string            `json:"other_body,omitempty"`
	Query     []Param           `json:"query,omitempty"`
	Answers   map[string]Schema `json:"answers"`
}

// Description is what the handlers say of every route, by its method and path.
type Description struct {
	Routes  map[string]*Route `json:"routes"`
	Schemas map[string]Schema `json:"schemas"`
}

// Read describes the routes that the package at pattern, seen from dir, registers, with the types in
// named where a handler does not show them. Its error names every route it cannot type.
func Read(dir, pattern string, named map[string]Named) (Description, error) {
	c, err := load(dir, pattern, packagesOf(named))
	if err != nil {
		return Description{}, err
	}
	s := &schemas{named: map[string]Schema{}, from: map[string]types.Type{}}
	out := Description{Routes: map[string]*Route{}, Schemas: s.named}
	var problems []error
	for _, file := range c.files {
		for _, decl := range file.Decls {
			if f, ok := decl.(*ast.FuncDecl); ok && f.Body != nil {
				problems = append(problems, c.registered(s, f, out.Routes)...)
			}
		}
	}
	problems = append(problems, c.name(s, named, out.Routes))
	if failure := c.pkg.Scope().Lookup(failureType); failure != nil {
		_, err := s.of(failure.Type())
		problems = append(problems, err)
	}
	return out, errors.Join(problems...)
}

// failureType is the type every failure is answered with.
const failureType = "errorBody"

// registered describes the routes that f registers: the calls of Handle and HandleFunc with a
// pattern, a rule and a handler.
func (c *code) registered(s *schemas, f *ast.FuncDecl, routes map[string]*Route) []error {
	var problems []error
	ast.Inspect(f.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		in := &frame{body: f.Body}
		pattern, ok := c.registration(call, in)
		if !ok {
			return true
		}
		route, err := c.describe(s, call.Args[2], in)
		if err != nil {
			problems = append(problems, fmt.Errorf("%s: %w", pattern, err))
		}
		routes[pattern] = route
		return true
	})
	return problems
}

// registration gives the pattern of a call that registers a route.
func (c *code) registration(call *ast.CallExpr, in *frame) (string, bool) {
	if len(call.Args) != 3 {
		return "", false
	}
	fn, _ := c.calleeOf(call)
	if fn == nil || (fn.Name() != "HandleFunc" && fn.Name() != "Handle") {
		return "", false
	}
	return c.text(value{call.Args[0], in})
}

// reader collects what one handler takes and answers.
type reader struct {
	c     *code
	s     *schemas
	route *Route
	err   error
}

func (c *code) describe(s *schemas, handler ast.Expr, in *frame) (*Route, error) {
	r := &reader{c: c, s: s, route: &Route{Answers: map[string]Schema{}}}
	c.follow(handler, in, r.see)
	slices.SortFunc(r.route.Query, func(a, b Param) int { return cmp.Compare(a.Name, b.Name) })
	return r.route, r.err
}

// see takes in one node of a handler or of a helper it calls.
func (r *reader) see(n ast.Node, in *frame) {
	switch at := n.(type) {
	case *ast.CallExpr:
		if fn, _ := r.c.calleeOf(at); fn != nil {
			r.call(at, fn, in)
		}
	case *ast.IndexExpr:
		r.indexedQuery(at, in)
	case *ast.SelectorExpr:
		r.rawBody(at, in)
	}
}

// indexedQuery keeps a parameter read as query["name"], which may be given more than once.
func (r *reader) indexedQuery(at *ast.IndexExpr, in *frame) {
	if !isNamed(r.c.typeOf(value{at.X, in}), "net/url", "Values") {
		return
	}
	if name, ok := r.c.text(value{at.Index, in}); ok {
		r.param(name, Schema{"type": "array", "items": Schema{"type": "string"}})
	}
}

// rawBody notes a handler that reads the body itself.
func (r *reader) rawBody(at *ast.SelectorExpr, in *frame) {
	if at.Sel.Name == "Body" && isNamed(r.c.typeOf(value{at.X, in}), "net/http", "Request") && r.route.OtherBody == "" {
		r.route.OtherBody = "application/octet-stream"
	}
}

// bodyAt says which argument of the helpers that read a JSON body it is read into.
var bodyAt = map[string]int{"decodeJSON": 3, "readJSON": 3, "body": 2, "decodeConfirmed": 2}

// effects says what a call of a function of the standard library adds to a route.
var effects = map[string]func(*reader, *ast.CallExpr, *frame){
	"(net/http.ResponseWriter).WriteHeader": func(r *reader, call *ast.CallExpr, in *frame) { r.bare(value{call.Args[0], in}) },
	"net/http.Redirect":                     func(r *reader, call *ast.CallExpr, in *frame) { r.bare(value{call.Args[3], in}) },
	"net/http.ServeContent":                 func(r *reader, _ *ast.CallExpr, _ *frame) { r.file("application/octet-stream") },
	"(net/http.Header).Set":                 (*reader).contentType,
	"(net/url.Values).Get":                  (*reader).namedParam,
	"(net/url.Values).Has":                  (*reader).namedParam,
	"(*net/http.Request).FormFile":          (*reader).form,
	"(*net/http.Request).MultipartReader":   (*reader).form,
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

// ownCall takes in a call of a helper of the API itself.
func (r *reader) ownCall(call *ast.CallExpr, name string, in *frame) {
	if name == "writeJSON" {
		r.answer(call, in)
		return
	}
	if at, reads := bodyAt[name]; reads && at < len(call.Args) {
		r.body(value{call.Args[at], in}, name == "decodeConfirmed")
	}
}

func (r *reader) namedParam(call *ast.CallExpr, in *frame) {
	if name, ok := r.c.text(value{call.Args[0], in}); ok {
		r.param(name, r.c.takes(call, in))
	}
}

func (r *reader) form(*ast.CallExpr, *frame) { r.route.OtherBody = "multipart/form-data" }

// body keeps the type a JSON body is read into. The innermost helper is met last and reads the same
// value, so the first one counts.
func (r *reader) body(into value, confirmed bool) {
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
	if confirmed {
		r.route.Body, r.err = r.confirmed(t)
		return
	}
	r.route.Body, r.err = r.s.of(t)
}

// jsonBody marks a body that Body describes, so that a look at the raw body adds nothing.
const jsonBody = "application/json"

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

// answer keeps what is written with a status. A failure is the same for every route.
func (r *reader) answer(call *ast.CallExpr, in *frame) {
	if r.err != nil {
		return
	}
	status, known := r.c.number(value{call.Args[1], in})
	if !known {
		status = http.StatusOK
	}
	if status >= http.StatusBadRequest {
		return
	}
	schema, err := r.c.ofValue(r.s, value{call.Args[2], in}, 0)
	if err != nil {
		r.err = err
		return
	}
	key := strconv.Itoa(status)
	r.route.Answers[key] = either(r.route.Answers[key], schema)
}

// either is the schema of a value that fits one of two.
func either(a, b Schema) Schema {
	if a == nil || equal(a, b) {
		return b
	}
	if list, ok := a["anyOf"].([]Schema); ok {
		if slices.ContainsFunc(list, func(s Schema) bool { return equal(s, b) }) {
			return a
		}
		return Schema{"anyOf": append(slices.Clone(list), b)}
	}
	return Schema{"anyOf": []Schema{a, b}}
}

func equal(a, b Schema) bool { return fmt.Sprint(a) == fmt.Sprint(b) }

// bare keeps an answer without JSON.
func (r *reader) bare(status value) {
	n, known := r.c.number(status)
	if !known || n >= http.StatusBadRequest {
		return
	}
	key := strconv.Itoa(n)
	if _, had := r.route.Answers[key]; !had {
		r.route.Answers[key] = nil
	}
}

// contentType keeps an answer that is a file or a text.
func (r *reader) contentType(call *ast.CallExpr, in *frame) {
	header, ok := r.c.text(value{call.Args[0], in})
	if !ok || header != "Content-Type" {
		return
	}
	kind, ok := r.c.text(value{call.Args[1], in})
	if !ok {
		kind = "application/octet-stream"
	}
	if kind == "application/json; charset=utf-8" {
		return // writeJSON
	}
	r.file(kind)
}

// mediaKey holds, in the schema of an answer that is no JSON, what it is.
const mediaKey = "contentMediaType"

func (r *reader) file(kind string) {
	const done = "200"
	if had := r.route.Answers[done]; had == nil {
		r.route.Answers[done] = Schema{"type": "string", mediaKey: kind}
	}
}

func (r *reader) param(name string, schema Schema) {
	for i, had := range r.route.Query {
		if had.Name == name {
			if had.Schema["format"] == nil && had.Schema["type"] == "string" {
				r.route.Query[i].Schema = schema
			}
			return
		}
	}
	r.route.Query = append(r.route.Query, Param{Name: name, Schema: schema})
}

// readers are the functions that turn the text of a parameter into something else, and what they
// take.
var readers = map[string]Schema{
	"github.com/google/uuid.Parse": {"type": "string", "format": "uuid"},
	"optionalID":                   {"type": "string", "format": "uuid"},
	"optionalUUID":                 {"type": "string", "format": "uuid"},
	"strconv.Atoi":                 {"type": "integer"},
	"strconv.ParseInt":             {"type": "integer"},
	"strconv.ParseBool":            {"type": "boolean"},
	"time.Parse":                   {"type": "string", "format": "date-time"},
}

// takes says what a parameter holds, by what the text that get reads is given to.
func (c *code) takes(get *ast.CallExpr, in *frame) Schema {
	out := Schema{"type": "string"}
	if in.body == nil {
		return out
	}
	held := c.heldIn(get, in.body)
	ast.Inspect(in.body, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			if reads, ok := c.readerOf(call); ok && c.isGiven(call, get, held) {
				out = reads
			}
		}
		return true
	})
	return out
}

// heldIn is the variable that body sets to what get reads, if any.
func (c *code) heldIn(get *ast.CallExpr, body ast.Node) types.Object {
	var held types.Object
	ast.Inspect(body, func(n ast.Node) bool {
		if at, ok := n.(*ast.AssignStmt); ok && len(at.Rhs) == 1 && at.Rhs[0] == ast.Expr(get) {
			if name, ok := at.Lhs[0].(*ast.Ident); ok {
				held = c.info.Defs[name]
			}
		}
		return true
	})
	return held
}

func (c *code) readerOf(call *ast.CallExpr) (Schema, bool) {
	fn, _ := c.calleeOf(call)
	if fn == nil {
		return nil, false
	}
	name := fn.FullName()
	if fn.Pkg() == c.pkg {
		name = fn.Name()
	}
	reads, known := readers[name]
	return reads, known
}

// isGiven reports whether a call takes what get reads, directly or by the variable that holds it.
func (c *code) isGiven(call, get *ast.CallExpr, held types.Object) bool {
	return slices.ContainsFunc(call.Args, func(arg ast.Expr) bool {
		name, isName := arg.(*ast.Ident)
		return arg == ast.Expr(get) || (isName && held != nil && c.info.Uses[name] == held)
	})
}
