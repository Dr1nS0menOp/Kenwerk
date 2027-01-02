// SPDX-License-Identifier: Apache-2.0

package apishape

import (
	"go/ast"
	"go/token"
	"go/types"
	"maps"
	"slices"
)

// maxCalls is how deep a handler is followed through the helpers it calls.
const maxCalls = 8

// frame is one function on the way from a handler: what its parameters and type parameters stand
// for in this call.
type frame struct {
	args  map[types.Object]value
	types map[*types.TypeParam]types.Type
	body  ast.Node
	depth int
}

// value is an expression, and the frame that says what the names in it mean.
type value struct {
	expr ast.Expr
	in   *frame
}

// calleeOf is the function a call names, or nil for a call of a variable or a conversion.
func (c *code) calleeOf(call *ast.CallExpr) (*types.Func, *ast.Ident) {
	fun := ast.Unparen(call.Fun)
	switch at := fun.(type) {
	case *ast.IndexExpr:
		fun = at.X
	case *ast.IndexListExpr:
		fun = at.X
	}
	var name *ast.Ident
	switch at := fun.(type) {
	case *ast.Ident:
		name = at
	case *ast.SelectorExpr:
		name = at.Sel
	default:
		return nil, nil
	}
	fn, _ := c.info.Uses[name].(*types.Func)
	return fn, name
}

// bind puts the arguments of a call, seen from its frame, in the parameters of f.
func (c *code) bind(f *frame, params *ast.FieldList, call *ast.CallExpr, from *frame) {
	i := 0
	for _, field := range params.List {
		for _, param := range field.Names {
			if i < len(call.Args) {
				f.args[c.info.Defs[param]] = value{call.Args[i], from}
			}
			i++
		}
	}
}

// enter makes the frame of a call of fn, whose source is decl.
func (c *code) enter(call *ast.CallExpr, name *ast.Ident, decl *ast.FuncDecl, from *frame) *frame {
	f := &frame{args: map[types.Object]value{}, types: map[*types.TypeParam]types.Type{}, body: decl.Body, depth: from.depth + 1}
	c.bind(f, decl.Type.Params, call, from)
	fn, _ := c.info.Uses[name].(*types.Func)
	if instance, ok := c.info.Instances[name]; ok && fn != nil {
		params := fn.Origin().Signature().TypeParams()
		for i := range params.Len() {
			f.types[params.At(i)] = substitute(instance.TypeArgs.At(i), from.types)
		}
	}
	return f
}

// enterLocal makes the frame of a call of a function literal that a local variable holds. It sees
// what its surroundings see.
func (c *code) enterLocal(call *ast.CallExpr, literal *ast.FuncLit, from *frame) *frame {
	f := &frame{args: maps.Clone(from.args), types: from.types, body: from.body, depth: from.depth + 1}
	if f.args == nil {
		f.args = map[types.Object]value{}
	}
	c.bind(f, literal.Type.Params, call, from)
	return f
}

// closures are the function literals that body holds in a local variable and only ever calls. Each
// is read at its calls, where its parameters are known.
func (c *code) closures(body ast.Node) map[types.Object]*ast.FuncLit {
	out := map[types.Object]*ast.FuncLit{}
	if body == nil {
		return out
	}
	called := map[*ast.Ident]bool{}
	var used []*ast.Ident
	ast.Inspect(body, func(n ast.Node) bool {
		switch at := n.(type) {
		case *ast.AssignStmt:
			c.holds(at, out)
		case *ast.CallExpr:
			if name, ok := at.Fun.(*ast.Ident); ok {
				called[name] = true
			}
		case *ast.Ident:
			used = append(used, at)
		}
		return true
	})
	for _, name := range used {
		if !called[name] {
			delete(out, c.info.Uses[name])
		}
	}
	return out
}

// holds adds the literal that a statement gives a new local variable.
func (c *code) holds(at *ast.AssignStmt, out map[types.Object]*ast.FuncLit) {
	if len(at.Lhs) != 1 || len(at.Rhs) != 1 {
		return
	}
	name, isName := at.Lhs[0].(*ast.Ident)
	literal, isLiteral := at.Rhs[0].(*ast.FuncLit)
	if isName && isLiteral && c.info.Defs[name] != nil {
		out[c.info.Defs[name]] = literal
	}
}

// resolve follows a name to what it stands for: the argument of the call, or the one thing a local
// variable is ever set to.
func (c *code) resolve(v value) value {
	for range maxCalls {
		v.expr = ast.Unparen(v.expr)
		name, ok := v.expr.(*ast.Ident)
		if !ok {
			return v
		}
		obj := c.info.Uses[name]
		if arg, ok := v.in.args[obj]; ok {
			v = arg
			continue
		}
		set := c.assigned(obj, v.in.body)
		if len(set) != 1 {
			return v
		}
		v.expr = set[0]
	}
	return v
}

// assigned lists what a local variable is set to in body.
func (c *code) assigned(obj types.Object, body ast.Node) []ast.Expr {
	var out []ast.Expr
	if obj == nil || body == nil {
		return nil
	}
	ast.Inspect(body, func(n ast.Node) bool {
		switch at := n.(type) {
		case *ast.AssignStmt:
			out = append(out, c.setBy(obj, at)...)
		case *ast.ValueSpec:
			out = append(out, c.declaredBy(obj, at)...)
		}
		return true
	})
	return out
}

func (c *code) setBy(obj types.Object, at *ast.AssignStmt) []ast.Expr {
	if len(at.Lhs) != len(at.Rhs) {
		return nil
	}
	var out []ast.Expr
	for i, left := range at.Lhs {
		if name, ok := left.(*ast.Ident); ok && (c.info.Defs[name] == obj || c.info.Uses[name] == obj) {
			out = append(out, at.Rhs[i])
		}
	}
	return out
}

func (c *code) declaredBy(obj types.Object, at *ast.ValueSpec) []ast.Expr {
	var out []ast.Expr
	for i, name := range at.Names {
		if c.info.Defs[name] == obj && i < len(at.Values) {
			out = append(out, at.Values[i])
		}
	}
	return out
}

// declaredEmpty reports whether body declares the variable with var and no value.
func (c *code) declaredEmpty(obj types.Object, body ast.Node) bool {
	found := false
	if obj == nil || body == nil {
		return false
	}
	ast.Inspect(body, func(n ast.Node) bool {
		if at, ok := n.(*ast.ValueSpec); ok && len(at.Values) == 0 {
			found = found || slices.ContainsFunc(at.Names, func(name *ast.Ident) bool { return c.info.Defs[name] == obj })
		}
		return true
	})
	return found
}

// setByTuple reports whether a variable is set to one of several results of a call.
func (c *code) setByTuple(obj types.Object, body ast.Node) bool {
	call, _ := c.tupleFrom(obj, body)
	return call != nil
}

// tupleFrom is a call that gives obj as one of its several results, and which one, if there is one.
func (c *code) tupleFrom(obj types.Object, body ast.Node) (*ast.CallExpr, int) {
	var out *ast.CallExpr
	result := 0
	if obj == nil || body == nil {
		return nil, 0
	}
	ast.Inspect(body, func(n ast.Node) bool {
		at, ok := n.(*ast.AssignStmt)
		if !ok || len(at.Lhs) < 2 || len(at.Rhs) != 1 {
			return true
		}
		for i, left := range at.Lhs {
			if name, ok := left.(*ast.Ident); ok && (c.info.Defs[name] == obj || c.info.Uses[name] == obj) {
				out, _ = at.Rhs[0].(*ast.CallExpr)
				result = i
			}
		}
		return true
	})
	return out, result
}

// handedBack follows out, err := run(), where run is a function literal the caller gave, to what
// the literal returns.
func (c *code) handedBack(v value) (value, bool) {
	name, ok := v.expr.(*ast.Ident)
	if !ok {
		return v, false
	}
	call, result := c.tupleFrom(c.info.Uses[name], v.in.body)
	if call == nil {
		return v, false
	}
	literal, given, ok := c.given(call, v.in)
	if !ok {
		return v, false
	}
	returned := results(literal.Body, result)
	if len(returned) == 0 {
		return v, false
	}
	in := &frame{body: literal.Body, args: given.args, types: given.types, depth: given.depth + 1}
	return value{returned[len(returned)-1], in}, true
}

// given is the literal that the caller gave for the parameter a call names.
func (c *code) given(call *ast.CallExpr, in *frame) (*ast.FuncLit, *frame, bool) {
	fun, ok := call.Fun.(*ast.Ident)
	if !ok {
		return nil, nil, false
	}
	arg, ok := in.args[c.info.Uses[fun]]
	if !ok {
		return nil, nil, false
	}
	arg = c.resolve(arg)
	literal, ok := arg.expr.(*ast.FuncLit)
	return literal, arg.in, ok
}

// typeOf is the type of a value, with the type parameters of its frame filled in.
func (c *code) typeOf(v value) types.Type {
	t := c.info.TypeOf(v.expr)
	if t == nil {
		return types.Typ[types.Invalid]
	}
	return substitute(types.Default(t), v.in.types)
}

// substitute fills in type parameters.
func substitute(t types.Type, with map[*types.TypeParam]types.Type) types.Type {
	if len(with) == 0 {
		return t
	}
	switch at := t.(type) {
	case *types.TypeParam:
		if filled, ok := with[at]; ok {
			return filled
		}
	case *types.Pointer:
		return types.NewPointer(substitute(at.Elem(), with))
	case *types.Slice:
		return types.NewSlice(substitute(at.Elem(), with))
	case *types.Map:
		return types.NewMap(substitute(at.Key(), with), substitute(at.Elem(), with))
	case *types.Named:
		return substituteNamed(at, with)
	}
	return t
}

// substituteNamed fills in the type parameters of a generic type's arguments.
func substituteNamed(t *types.Named, with map[*types.TypeParam]types.Type) types.Type {
	if t.TypeArgs().Len() == 0 {
		return t
	}
	var args []types.Type
	for arg := range t.TypeArgs().Types() {
		args = append(args, substitute(arg, with))
	}
	made, err := types.Instantiate(nil, t.Origin(), args, false)
	if err != nil {
		return t
	}
	return made
}

// isNamed reports whether t is the type path.name, or a pointer to it.
func isNamed(t types.Type, path, name string) bool {
	if p, ok := types.Unalias(t).(*types.Pointer); ok {
		t = p.Elem()
	}
	n, ok := types.Unalias(t).(*types.Named)
	return ok && n.Obj().Name() == name && n.Obj().Pkg() != nil && n.Obj().Pkg().Path() == path
}

// handlesRequests reports whether a function takes or gives a part of an HTTP request, and so is
// worth following.
func handlesRequests(fn *types.Func) bool {
	sig := fn.Signature()
	for _, list := range []*types.Tuple{sig.Params(), sig.Results()} {
		for v := range list.Variables() {
			if isRequestPart(v.Type()) {
				return true
			}
		}
	}
	return false
}

func isRequestPart(t types.Type) bool {
	if isNamed(t, "net/url", "Values") {
		return true
	}
	return slices.ContainsFunc([]string{"ResponseWriter", "Request", "HandlerFunc", "Handler"},
		func(name string) bool { return isNamed(t, "net/http", name) })
}

// errorAnswers are the helpers that answer a failure. Every route can, and the description says so
// once.
var errorAnswers = []string{"writeExpected", "fail", "internalError", "failEngine", "failEngineExpected"}

// follow visits every call that serving a request can lead to, from body on, with the frame it
// stands in.
func (r *reader) follow(body ast.Node, f *frame) {
	local := r.c.closures(f.body)
	skipped := map[*ast.FuncLit]bool{}
	for _, literal := range local {
		skipped[literal] = true
	}
	called := map[*ast.Ident]bool{}
	ast.Inspect(body, func(n ast.Node) bool {
		if literal, ok := n.(*ast.FuncLit); n == nil || (ok && skipped[literal]) {
			return false
		}
		r.see(n, f)
		switch at := n.(type) {
		case *ast.CallExpr:
			if name := r.followCall(at, f, local); name != nil {
				called[name] = true
			}
		case *ast.Ident:
			if !called[at] {
				r.followWrapped(at, f)
			}
		}
		return true
	})
}

// followCall follows into the function a call names, and gives that name.
func (r *reader) followCall(call *ast.CallExpr, f *frame, local map[types.Object]*ast.FuncLit) *ast.Ident {
	if name, ok := call.Fun.(*ast.Ident); ok {
		if literal := local[r.c.info.Uses[name]]; literal != nil {
			r.follow(literal.Body, r.c.enterLocal(call, literal, f))
			return name
		}
	}
	fn, name := r.c.calleeOf(call)
	if fn == nil {
		return nil
	}
	if decl := r.worthFollowing(fn, f, call); decl != nil {
		r.follow(decl.Body, r.c.enter(call, name, decl, f))
	}
	return name
}

// followWrapped follows into a handler given to a wrapper, which is named and not called.
func (r *reader) followWrapped(name *ast.Ident, f *frame) {
	fn, ok := r.c.info.Uses[name].(*types.Func)
	if !ok {
		return
	}
	if decl := r.worthFollowing(fn, f, name); decl != nil {
		r.follow(decl.Body, &frame{body: decl.Body, depth: f.depth + 1})
	}
}

// worthFollowing gives the source of a function of the package that handles requests. Where the
// way is too long to follow, the answer is a gap.
func (r *reader) worthFollowing(fn *types.Func, f *frame, at ast.Node) *ast.FuncDecl {
	if slices.Contains(errorAnswers, fn.Name()) || !handlesRequests(fn.Origin()) {
		return nil
	}
	decl := r.c.funcs[fn.Origin()]
	if decl != nil && f.depth >= maxCalls {
		for _, part := range []string{GapAnswer, GapBody, GapQuery} {
			r.gap(part, at, "the calls go deeper than they are followed")
		}
		return nil
	}
	return decl
}

// members is what is put in the map or list that a local variable holds, after it is made:
// x["key"] = v, or x = append(x, v).
type members struct {
	keys  map[string][]value
	items []value
	// unread is the first name of a member that is not constant.
	unread ast.Expr
}

func (c *code) setMembers(v value) members {
	out := members{keys: map[string][]value{}}
	name, ok := ast.Unparen(v.expr).(*ast.Ident)
	if !ok || v.in.body == nil {
		return out
	}
	obj := c.info.Uses[name]
	ast.Inspect(v.in.body, func(n ast.Node) bool {
		at, ok := n.(*ast.AssignStmt)
		if !ok || len(at.Lhs) != 1 || len(at.Rhs) != 1 || at.Tok != token.ASSIGN {
			return true
		}
		switch left := at.Lhs[0].(type) {
		case *ast.IndexExpr:
			c.keyed(obj, left, value{at.Rhs[0], v.in}, &out)
		case *ast.Ident:
			out.items = append(out.items, c.appended(obj, left, value{at.Rhs[0], v.in})...)
		}
		return true
	})
	return out
}

// keyed keeps what x[key] = member puts in the map obj.
func (c *code) keyed(obj types.Object, left *ast.IndexExpr, member value, put *members) {
	held, ok := left.X.(*ast.Ident)
	if !ok || c.info.Uses[held] != obj {
		return
	}
	names, ok := c.texts(value{left.Index, member.in})
	if !ok {
		put.unread = left.Index
		return
	}
	for _, name := range names {
		put.keys[name] = append(put.keys[name], member)
	}
}

// appended gives what x = append(x, item) adds to the list obj.
func (c *code) appended(obj types.Object, left *ast.Ident, right value) []value {
	call, ok := right.expr.(*ast.CallExpr)
	if !ok || c.info.Uses[left] != obj || len(call.Args) != 2 || call.Ellipsis.IsValid() {
		return nil
	}
	if fun, ok := call.Fun.(*ast.Ident); !ok || fun.Name != "append" {
		return nil
	}
	return []value{{call.Args[1], right.in}}
}
