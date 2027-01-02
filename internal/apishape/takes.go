// SPDX-License-Identifier: Apache-2.0

package apishape

import (
	"go/ast"
	"go/types"
	"slices"
)

// This file reads what a handler takes: its query parameters and a body that is not JSON.

const (
	octetMedia = "application/octet-stream"
	formMedia  = "application/x-www-form-urlencoded"
)

// bodyReaders are what is handed a body as it is, and the kind of body each reads. An empty kind
// only throws the body away. Anything else that is handed a body is a gap.
var bodyReaders = map[string]string{
	"AddVersion": octetMedia, "ImportFont": octetMedia, "SetIcon": octetMedia, "SetLogo": octetMedia,
	"SetPicture": octetMedia, "StartBundleImport": octetMedia, "StartConfluenceImport": octetMedia,
	"StartImport": octetMedia, "Upload": octetMedia, "WordIntoDraft": octetMedia, "SaveRequest": octetMedia,
	"NewItem": octetMedia, "ParseImport": "text/csv", "Copy": "",
}

// wrappers pass a body on as it is, so what they are handed to reads it.
var wrappers = []string{"net/http.MaxBytesReader", "io.LimitReader", "io.NopCloser", "io.TeeReader"}

// requestTakers are the functions of other packages that may be handed a whole request without
// reading a query parameter that the route offers.
var requestTakers = []string{"net/http.ServeContent", "net/http.Redirect", "(net/http.Handler).ServeHTTP",
	"(*github.com/modelcontextprotocol/go-sdk/mcp.StreamableHTTPHandler).ServeHTTP"}

// handedOn looks at what a call hands on of the request.
func (r *reader) handedOn(call *ast.CallExpr, in *frame) {
	fn, _ := r.c.calleeOf(call)
	if fn != nil && slices.Contains(wrappers, fn.FullName()) {
		return
	}
	for _, arg := range call.Args {
		if r.isBody(value{arg, in}) {
			r.reads(calleeName(call), arg)
		}
		r.hidesNames(call, fn, value{arg, in})
	}
}

// hidesNames notes an argument by which code that is not followed reads parameters.
func (r *reader) hidesNames(call *ast.CallExpr, fn *types.Func, arg value) {
	if sel, ok := ast.Unparen(arg.expr).(*ast.SelectorExpr); ok && sel.Sel.Name == "RawQuery" {
		r.gap(GapQuery, arg.expr, "the raw query is handed on")
		return
	}
	t := r.c.typeOf(arg)
	values := isNamed(t, "net/url", "Values")
	if (values || isNamed(t, "net/http", "Request")) && r.unfollowed(call, fn, values) {
		r.gap(GapQuery, arg.expr, "handed to "+calleeName(call))
	}
}

// unfollowed reports whether a call goes to code whose reading of parameters is not seen. A
// request handed to a function value is not one: such a value is a handler, which is followed
// where it is named.
func (r *reader) unfollowed(call *ast.CallExpr, fn *types.Func, values bool) bool {
	if fn == nil {
		_, literal := ast.Unparen(call.Fun).(*ast.FuncLit)
		return values && !literal && r.c.info.Types[call.Fun].IsValue()
	}
	if fn.Pkg() == r.c.pkg {
		return r.c.funcs[fn.Origin()] == nil
	}
	return !slices.Contains(requestTakers, fn.FullName())
}

// calleeName is the last name of what is called, also when it is a field that holds a function.
func calleeName(call *ast.CallExpr) string {
	switch fun := ast.Unparen(call.Fun).(type) {
	case *ast.Ident:
		return fun.Name
	case *ast.SelectorExpr:
		return fun.Sel.Name
	}
	return ""
}

// isBody reports whether a value is the body of the request, as it is or wrapped.
func (r *reader) isBody(v value) bool {
	// A local variable can hold the body before it is handed on.
	v = r.c.resolve(v)
	switch at := ast.Unparen(v.expr).(type) {
	case *ast.SelectorExpr:
		return at.Sel.Name == "Body" && isNamed(r.c.typeOf(value{at.X, v.in}), "net/http", "Request")
	case *ast.CallExpr:
		fn, _ := r.c.calleeOf(at)
		return fn != nil && slices.Contains(wrappers, fn.FullName()) &&
			slices.ContainsFunc(at.Args, func(arg ast.Expr) bool { return r.isBody(value{arg, v.in}) })
	}
	return false
}

// reads keeps what kind of body the reader of that name takes.
func (r *reader) reads(name string, at ast.Node) {
	if r.route.OtherBody == jsonBody {
		return
	}
	kind, known := bodyReaders[name]
	if !known {
		r.gap(GapBody, at, "the body is handed to "+name)
		return
	}
	if kind != "" {
		r.route.OtherBody = kind
	}
}

// bodyInLiteral notes a body that is put in a struct, which its module reads.
func (r *reader) bodyInLiteral(literal *ast.CompositeLit, in *frame) {
	name := ""
	if n, ok := types.Unalias(r.c.typeOf(value{literal, in})).(*types.Named); ok {
		name = n.Obj().Name()
	}
	for _, element := range literal.Elts {
		if pair, ok := element.(*ast.KeyValueExpr); ok && r.isBody(value{pair.Value, in}) {
			r.reads(name, pair)
		}
	}
}

func (r *reader) upload(*ast.CallExpr, *frame) { r.route.OtherBody = "multipart/form-data" }

func (r *reader) formValue(call *ast.CallExpr, _ *frame) {
	r.gap(GapQuery, call, "a value of the form or the query")
}

// Where a url.Values comes from.
type origin int

const (
	unknownValues origin = iota
	queryValues
	formValues
)

func (r *reader) originOf(v value) origin {
	made := r.c.resolve(v)
	switch at := made.expr.(type) {
	case *ast.CallExpr:
		if sel, ok := ast.Unparen(at.Fun).(*ast.SelectorExpr); ok && sel.Sel.Name == "Query" &&
			isNamed(r.c.typeOf(value{sel.X, made.in}), "net/url", "URL") {
			return queryValues
		}
	case *ast.SelectorExpr:
		if (at.Sel.Name == "PostForm" || at.Sel.Name == "Form") &&
			isNamed(r.c.typeOf(value{at.X, made.in}), "net/http", "Request") {
			return formValues
		}
	}
	return unknownValues
}

// parameter reads one use of a url.Values by the name in key. schema gives what the value holds.
func (r *reader) parameter(values, key value, schema func() Schema) {
	switch r.originOf(values) {
	case formValues:
		r.route.OtherBody = formMedia
		return
	case unknownValues:
		r.gap(GapQuery, values.expr, "values of which the origin is not known")
		return
	}
	names, ok := r.c.texts(key)
	if !ok {
		r.gap(GapQuery, key.expr, "a parameter whose name is not constant")
		return
	}
	for _, name := range names {
		r.param(name, schema())
	}
}

func (r *reader) namedParam(call *ast.CallExpr, in *frame) {
	sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok {
		return
	}
	r.parameter(value{sel.X, in}, value{call.Args[0], in}, func() Schema { return r.c.takes(call, in) })
}

// indexedQuery keeps a parameter read as query["name"], which may be given more than once.
func (r *reader) indexedQuery(at *ast.IndexExpr, in *frame) {
	if !isNamed(r.c.typeOf(value{at.X, in}), "net/url", "Values") {
		return
	}
	r.parameter(value{at.X, in}, value{at.Index, in},
		func() Schema { return Schema{"type": "array", "items": Schema{"type": "string"}} })
}

// rangedQuery notes a loop over all parameters, which takes any name.
func (r *reader) rangedQuery(at *ast.RangeStmt, in *frame) {
	if isNamed(r.c.typeOf(value{at.X, in}), "net/url", "Values") {
		r.gap(GapQuery, at, "a loop over every parameter")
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

var (
	idSchema      = Schema{"type": "string", "format": "uuid"}
	integerSchema = Schema{"type": "integer"}
)

// readers are the functions that turn the text of a parameter into something else, and what they
// take.
var readers = map[string]Schema{
	"github.com/google/uuid.Parse": idSchema,
	"optionalID":                   idSchema,
	"optionalUUID":                 idSchema,
	"strconv.Atoi":                 integerSchema,
	"strconv.ParseInt":             integerSchema,
	"parseCount":                   integerSchema,
	"strconv.ParseBool":            {"type": "boolean"},
	"parseDay":                     {"type": "string", "format": "date"},
}

// layouts are the formats of the layouts of time.Parse that have one.
var layouts = map[string]string{
	"2006-01-02T15:04:05Z07:00": "date-time", "2006-01-02T15:04:05.999999999Z07:00": "date-time", "2006-01-02": "date",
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
			if reads, ok := c.readerOf(value{call, in}); ok && c.isGiven(call, get, held) {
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

// readerOf says what a call reads its text as.
func (c *code) readerOf(v value) (Schema, bool) {
	call, ok := v.expr.(*ast.CallExpr)
	if !ok {
		return nil, false
	}
	fn, _ := c.calleeOf(call)
	if fn == nil {
		return nil, false
	}
	if fn.FullName() == "time.Parse" {
		layout, _ := c.text(value{call.Args[0], v.in})
		format, known := layouts[layout]
		return Schema{"type": "string", "format": format}, known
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
