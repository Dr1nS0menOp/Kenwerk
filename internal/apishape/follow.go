// SPDX-License-Identifier: Apache-2.0

package apishape

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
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

// enter makes the frame of a call of fn, whose source is decl.
func (c *code) enter(call *ast.CallExpr, name *ast.Ident, decl *ast.FuncDecl, from *frame) *frame {
	f := &frame{args: map[types.Object]value{}, types: map[*types.TypeParam]types.Type{}, body: decl.Body, depth: from.depth + 1}
	i := 0
	for _, field := range decl.Type.Params.List {
		for _, param := range field.Names {
			if i < len(call.Args) {
				f.args[c.info.Defs[param]] = value{call.Args[i], from}
			}
			i++
		}
	}
	fn, _ := c.info.Uses[name].(*types.Func)
	if instance, ok := c.info.Instances[name]; ok && fn != nil {
		params := fn.Origin().Signature().TypeParams()
		for i := range params.Len() {
			f.types[params.At(i)] = substitute(instance.TypeArgs.At(i), from.types)
		}
	}
	return f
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

// handedBack follows out, err := run(), where run is a function literal the caller gave, to what
// the literal returns.
func (c *code) handedBack(v value) (value, bool) {
	name, ok := v.expr.(*ast.Ident)
	if !ok {
		return v, false
	}
	call := c.tupleFrom(c.info.Uses[name], v.in.body)
	if call == nil {
		return v, false
	}
	fun, ok := call.Fun.(*ast.Ident)
	if !ok {
		return v, false
	}
	given, ok := v.in.args[c.info.Uses[fun]]
	if !ok {
		return v, false
	}
	given = c.resolve(given)
	literal, ok := given.expr.(*ast.FuncLit)
	if !ok {
		return v, false
	}
	last := lastReturn(literal.Body)
	if last == nil {
		return v, false
	}
	in := &frame{body: literal.Body, args: given.in.args, types: given.in.types, depth: given.in.depth + 1}
	return value{last.Results[0], in}, true
}

// tupleFrom is the call whose first result obj is declared with, if there is one.
func (c *code) tupleFrom(obj types.Object, body ast.Node) *ast.CallExpr {
	var out *ast.CallExpr
	if obj == nil || body == nil {
		return nil
	}
	ast.Inspect(body, func(n ast.Node) bool {
		at, ok := n.(*ast.AssignStmt)
		if !ok || len(at.Lhs) < 2 || len(at.Rhs) != 1 {
			return true
		}
		if name, ok := at.Lhs[0].(*ast.Ident); ok && c.info.Defs[name] == obj {
			out, _ = at.Rhs[0].(*ast.CallExpr)
		}
		return true
	})
	return out
}

// text is the constant text a value stands for, also when it is put together from such texts.
func (c *code) text(v value) (string, bool) {
	v = c.resolve(v)
	at := c.info.Types[v.expr]
	if sum, ok := v.expr.(*ast.BinaryExpr); ok && at.Value == nil && sum.Op == token.ADD {
		left, known := c.text(value{sum.X, v.in})
		right, alsoKnown := c.text(value{sum.Y, v.in})
		return left + right, known && alsoKnown
	}
	if at.Value == nil || at.Value.Kind() != constant.String {
		return "", false
	}
	return constant.StringVal(at.Value), true
}

// number is the constant number a value stands for.
func (c *code) number(v value) (int, bool) {
	at := c.info.Types[c.resolve(v).expr]
	if at.Value == nil || at.Value.Kind() != constant.Int {
		return 0, false
	}
	n, exact := constant.Int64Val(at.Value)
	return int(n), exact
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
var errorAnswers = []string{"writeExpected", "fail", "internalError"}

// follow visits every call that serving a request can lead to, from body on, with the frame it
// stands in.
func (c *code) follow(body ast.Node, f *frame, visit func(ast.Node, *frame)) {
	called := map[*ast.Ident]bool{}
	ast.Inspect(body, func(n ast.Node) bool {
		if n == nil {
			return false
		}
		visit(n, f)
		switch at := n.(type) {
		case *ast.CallExpr:
			if name := c.followCall(at, f, visit); name != nil {
				called[name] = true
			}
		case *ast.Ident:
			if !called[at] {
				c.followWrapped(at, f, visit)
			}
		}
		return true
	})
}

// followCall follows into the function a call names, and gives that name.
func (c *code) followCall(call *ast.CallExpr, f *frame, visit func(ast.Node, *frame)) *ast.Ident {
	fn, name := c.calleeOf(call)
	if fn == nil {
		return nil
	}
	if decl := c.worthFollowing(fn, f); decl != nil {
		c.follow(decl.Body, c.enter(call, name, decl, f), visit)
	}
	return name
}

// followWrapped follows into a handler given to a wrapper, which is named and not called.
func (c *code) followWrapped(name *ast.Ident, f *frame, visit func(ast.Node, *frame)) {
	fn, ok := c.info.Uses[name].(*types.Func)
	if !ok {
		return
	}
	if decl := c.worthFollowing(fn, f); decl != nil {
		c.follow(decl.Body, &frame{body: decl.Body, depth: f.depth + 1}, visit)
	}
}

// worthFollowing gives the source of a function of the package that handles requests.
func (c *code) worthFollowing(fn *types.Func, f *frame) *ast.FuncDecl {
	if f.depth >= maxCalls || slices.Contains(errorAnswers, fn.Name()) || !handlesRequests(fn.Origin()) {
		return nil
	}
	return c.funcs[fn.Origin()]
}

// members is what is put in the map or list that a local variable holds, after it is made:
// x["key"] = v, or x = append(x, v).
type members struct {
	keys  map[string]value
	items []value
}

func (c *code) setMembers(v value) members {
	out := members{keys: map[string]value{}}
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
			c.keyed(obj, left, value{at.Rhs[0], v.in}, out.keys)
		case *ast.Ident:
			out.items = append(out.items, c.appended(obj, left, value{at.Rhs[0], v.in})...)
		}
		return true
	})
	return out
}

// keyed keeps what x[key] = member puts in the map obj.
func (c *code) keyed(obj types.Object, left *ast.IndexExpr, member value, keys map[string]value) {
	held, ok := left.X.(*ast.Ident)
	if !ok || c.info.Uses[held] != obj {
		return
	}
	if key, ok := c.text(value{left.Index, member.in}); ok {
		keys[key] = member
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
