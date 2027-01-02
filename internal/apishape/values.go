// SPDX-License-Identifier: Apache-2.0

package apishape

import (
	"fmt"
	"go/ast"
	"go/types"
	"maps"
	"slices"
)

// This file reads what a handler answers where the type is loose, such as map[string]any: then the
// values say what the type does not.

// isLoose reports whether a type says nothing of what is in it, so that the value has to.
func isLoose(t types.Type) bool {
	switch at := types.Unalias(t).Underlying().(type) {
	case *types.Interface:
		return true
	case *types.Map:
		return isLoose(at.Elem())
	case *types.Slice:
		return isLoose(at.Elem())
	}
	return false
}

// ofValue is the schema of what a value holds.
func (r *reader) ofValue(v value, depth int) (Schema, error) {
	t := r.c.typeOf(v)
	if !isLoose(t) {
		return r.s.of(t)
	}
	if depth > maxCalls {
		r.gap(GapAnswer, v.expr, "a value that is followed too far")
		return r.s.of(t)
	}
	if name, ok := ast.Unparen(v.expr).(*ast.Ident); ok && r.c.declaredEmpty(r.c.info.Uses[name], v.in.body) {
		return r.ofLaterValues(r.c.info.Uses[name], v.in, depth)
	}
	made := r.c.resolve(v)
	if back, ok := r.c.handedBack(made); ok {
		return r.ofValue(back, depth+1)
	}
	if !isLoose(r.c.typeOf(made)) {
		return r.s.of(r.c.typeOf(made))
	}
	return r.ofLoose(v, made, depth)
}

// ofLaterValues is the schema of an any declared without a value: null, or what it is set to.
func (r *reader) ofLaterValues(obj types.Object, in *frame, depth int) (Schema, error) {
	out := Schema{"type": "null"}
	for _, set := range r.c.assigned(obj, in.body) {
		schema, err := r.ofValue(value{set, in}, depth+1)
		if err != nil {
			return nil, err
		}
		out = either(out, schema)
	}
	if r.c.setByTuple(obj, in.body) {
		out = either(out, anything())
	}
	return out, nil
}

// ofLoose is the schema of a loose map, list or any, by where it comes from and what is put in it.
func (r *reader) ofLoose(v, made value, depth int) (Schema, error) {
	put := r.c.setMembers(v)
	base, known, err := r.origin(made, depth)
	if err != nil {
		return nil, err
	}
	if literal, ok := made.expr.(*ast.CompositeLit); ok {
		r.c.written(literal, made, &put)
		known = true
	}
	if put.unread != nil {
		r.gap(GapAnswer, put.unread, "a member whose name is not constant")
	}
	if _, list := r.c.typeOf(made).Underlying().(*types.Slice); base == nil && (list || len(put.items) > 0) {
		return r.ofItems(put.items, depth)
	}
	if len(put.keys) == 0 {
		if base != nil {
			return base, nil
		}
		return r.s.of(r.c.typeOf(v))
	}
	added, err := r.ofKeys(put.keys, depth)
	if !known {
		r.gap(GapAnswer, v.expr, "members are added to a map of which the origin is not known")
	}
	return r.merged(base, added, v), err
}

// origin is the schema of what a function gives that a loose value comes from. known says that
// nothing else can be in the value but what is put in later.
func (r *reader) origin(made value, depth int) (base Schema, known bool, err error) {
	if r.c.info.Types[made.expr].IsNil() {
		return Schema{"type": "null"}, true, nil
	}
	call, result, ok := r.c.madeBy(made)
	if !ok {
		return nil, false, nil
	}
	if fun, isName := call.Fun.(*ast.Ident); isName && fun.Name == "make" {
		return nil, true, nil
	}
	return r.ofReturned(call, result, made.in, depth)
}

// madeBy is the call that gives a value, and which of its results it is.
func (c *code) madeBy(made value) (*ast.CallExpr, int, bool) {
	if call, ok := made.expr.(*ast.CallExpr); ok {
		return call, 0, true
	}
	name, ok := made.expr.(*ast.Ident)
	if !ok {
		return nil, 0, false
	}
	call, result := c.tupleFrom(c.info.Uses[name], made.in.body)
	return call, result, call != nil
}

// merged adds the members put in a map later to those it came with.
func (r *reader) merged(base, added Schema, at value) Schema {
	if base == nil {
		return added
	}
	had, ok := base["properties"].(Schema)
	if !ok {
		r.gap(GapAnswer, at.expr, "members are added to a value of several shapes")
		return added
	}
	properties := maps.Clone(had)
	members, _ := added["properties"].(Schema)
	for key, member := range members {
		before, _ := properties[key].(Schema)
		after, _ := member.(Schema)
		properties[key] = either(before, after)
	}
	return Schema{"type": "object", "properties": properties}
}

// written adds what a literal of a map or a list holds.
func (c *code) written(literal *ast.CompositeLit, made value, put *members) {
	_, list := c.typeOf(made).Underlying().(*types.Slice)
	for _, element := range literal.Elts {
		if list {
			put.items = append(put.items, value{element, made.in})
			continue
		}
		pair, ok := element.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		key, ok := c.text(value{pair.Key, made.in})
		if !ok {
			put.unread = pair.Key
			continue
		}
		put.keys[key] = append([]value{{pair.Value, made.in}}, put.keys[key]...)
	}
}

func (r *reader) ofKeys(keys map[string][]value, depth int) (Schema, error) {
	properties := Schema{}
	for _, key := range slices.Sorted(maps.Keys(keys)) {
		var held Schema
		for _, v := range keys[key] {
			schema, err := r.ofValue(v, depth+1)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", key, err)
			}
			held = either(held, schema)
		}
		properties[key] = held
	}
	return Schema{"type": "object", "properties": properties}, nil
}

func (r *reader) ofItems(items []value, depth int) (Schema, error) {
	if len(items) == 0 {
		return Schema{"type": "array", "items": anything()}, nil
	}
	item, err := r.ofValue(items[0], depth+1)
	return Schema{"type": "array", "items": item}, err
}

// ofReturned is the schema of one result of a function of the package, over all that it returns.
func (r *reader) ofReturned(call *ast.CallExpr, result int, in *frame, depth int) (Schema, bool, error) {
	fn, name := r.c.calleeOf(call)
	if fn == nil || r.c.funcs[fn.Origin()] == nil {
		return nil, false, nil
	}
	decl := r.c.funcs[fn.Origin()]
	callee := r.c.enter(call, name, decl, in)
	var out Schema
	for _, returned := range results(decl.Body, result) {
		schema, err := r.ofValue(value{returned, callee}, depth+1)
		if err != nil {
			return nil, false, err
		}
		out = either(out, schema)
	}
	return out, out != nil, nil
}

// results lists what a function gives as one of its results. A nil beside other results is the
// path of a failure, which is answered as every failure is.
func results(body ast.Node, result int) []ast.Expr {
	var out []ast.Expr
	ast.Inspect(body, func(n ast.Node) bool {
		if _, inner := n.(*ast.FuncLit); inner {
			return false
		}
		at, ok := n.(*ast.ReturnStmt)
		if !ok || result >= len(at.Results) {
			return true
		}
		if name, isName := at.Results[result].(*ast.Ident); !isName || name.Name != "nil" || len(at.Results) == 1 {
			out = append(out, at.Results[result])
		}
		return true
	})
	return out
}
