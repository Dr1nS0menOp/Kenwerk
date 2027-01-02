// SPDX-License-Identifier: Apache-2.0

package apishape

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"slices"
)

// This file reads the names, kinds and statuses that a handler can use: constants, and what only
// ever holds constants.

// text is the one constant text a value stands for.
func (c *code) text(v value) (string, bool) {
	all, ok := c.texts(v)
	if !ok || len(all) != 1 {
		return "", false
	}
	return all[0], true
}

// texts are all the constant texts a value can stand for, if it can stand for nothing else.
func (c *code) texts(v value) ([]string, bool) {
	found, ok := c.constants(v, 0)
	if !ok {
		return nil, false
	}
	var out []string
	for _, one := range found {
		if one.Kind() != constant.String {
			return nil, false
		}
		out = append(out, constant.StringVal(one))
	}
	return out, true
}

// numbers are all the whole numbers a value can stand for, if it can stand for nothing else.
func (c *code) numbers(v value) ([]int, bool) {
	found, ok := c.constants(v, 0)
	if !ok {
		return nil, false
	}
	var out []int
	for _, one := range found {
		n, exact := constant.Int64Val(one)
		if !exact {
			return nil, false
		}
		out = append(out, int(n))
	}
	return out, true
}

func (c *code) constants(v value, depth int) ([]constant.Value, bool) {
	v.expr = ast.Unparen(v.expr)
	if at := c.info.Types[v.expr]; at.Value != nil {
		return []constant.Value{at.Value}, true
	}
	if depth >= maxCalls {
		return nil, false
	}
	switch at := v.expr.(type) {
	case *ast.BinaryExpr:
		return c.sums(at, v.in, depth)
	case *ast.Ident:
		return c.ofName(c.info.Uses[at], v.in, depth)
	}
	return nil, false
}

// sums are the texts put together with +.
func (c *code) sums(sum *ast.BinaryExpr, in *frame, depth int) ([]constant.Value, bool) {
	left, known := c.constants(value{sum.X, in}, depth+1)
	right, alsoKnown := c.constants(value{sum.Y, in}, depth+1)
	if sum.Op != token.ADD || !known || !alsoKnown {
		return nil, false
	}
	var out []constant.Value
	for _, a := range left {
		for _, b := range right {
			if a.Kind() != constant.String || b.Kind() != constant.String {
				return nil, false
			}
			out = append(out, constant.BinaryOp(a, token.ADD, b))
		}
	}
	return out, true
}

// ofName follows a name: to the argument of the call, to what a loop over a literal gives it, or to
// what it is set to.
func (c *code) ofName(obj types.Object, in *frame, depth int) ([]constant.Value, bool) {
	if arg, ok := in.args[obj]; ok {
		return c.constants(arg, depth+1)
	}
	set, ok := c.rangedOver(obj, in)
	if !ok {
		set = c.assigned(obj, in.body)
		if len(set) == 0 || c.setByTuple(obj, in.body) {
			return nil, false
		}
	}
	var out []constant.Value
	for _, one := range set {
		found, ok := c.constants(value{one, in}, depth+1)
		if !ok {
			return nil, false
		}
		out = append(out, found...)
	}
	return out, true
}

// rangedOver lists what a loop over a literal of a map or a list gives a variable.
func (c *code) rangedOver(obj types.Object, in *frame) ([]ast.Expr, bool) {
	loop := c.loopOver(obj, in.body)
	if loop == nil {
		return nil, false
	}
	over := c.resolve(value{loop.X, in})
	literal, ok := over.expr.(*ast.CompositeLit)
	if !ok {
		return nil, false
	}
	_, keyed := c.typeOf(over).Underlying().(*types.Map)
	isKey := c.defines(loop.Key, obj)
	if keyed != isKey {
		return nil, false
	}
	var out []ast.Expr
	for _, element := range literal.Elts {
		if pair, ok := element.(*ast.KeyValueExpr); ok && keyed {
			element = pair.Key
		}
		out = append(out, element)
	}
	return out, true
}

// loopOver is the range loop that declares obj.
func (c *code) loopOver(obj types.Object, body ast.Node) *ast.RangeStmt {
	var out *ast.RangeStmt
	if obj == nil || body == nil {
		return nil
	}
	ast.Inspect(body, func(n ast.Node) bool {
		if loop, ok := n.(*ast.RangeStmt); ok &&
			slices.ContainsFunc([]ast.Expr{loop.Key, loop.Value}, func(e ast.Expr) bool { return c.defines(e, obj) }) {
			out = loop
		}
		return true
	})
	return out
}

func (c *code) defines(e ast.Expr, obj types.Object) bool {
	name, ok := e.(*ast.Ident)
	return ok && c.info.Defs[name] == obj
}
