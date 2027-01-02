// SPDX-License-Identifier: Apache-2.0

package apishape

import (
	"cmp"
	"errors"
	"fmt"
	"go/ast"
	"go/types"
	"slices"
)

// Param is one query parameter of a route.
type Param struct {
	Name   string `json:"name"`
	Schema Schema `json:"schema"`
}

// The parts of a route that the generator can fail to read.
const (
	GapQuery  = "query"
	GapBody   = "body"
	GapAnswer = "answer"
)

// Route is what one route takes and answers.
type Route struct {
	// Body is the JSON body, if the route reads one.
	Body Schema `json:"body,omitempty"`
	// OtherBody is the kind of a body that Body does not describe, such as a file.
	OtherBody string  `json:"other_body,omitempty"`
	Query     []Param `json:"query,omitempty"`
	// Answers holds the JSON of each status, and nil for a status that answers no JSON.
	Answers map[string]Schema `json:"answers"`
	// Media are the kinds of answer that are no JSON, by status.
	Media map[string][]string `json:"media,omitempty"`
	// Gaps names the parts that the code handles in a way the generator cannot read. The API
	// description refuses a gap that nothing written by hand fills.
	Gaps []string `json:"gaps,omitempty"`
}

// Description is what the handlers say of every route, by its method and path.
type Description struct {
	Routes  map[string]*Route `json:"routes"`
	Schemas map[string]Schema `json:"schemas"`
	// Log says where each gap was found.
	Log []string `json:"-"`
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
				problems = append(problems, c.registered(s, f, &out)...)
			}
		}
	}
	problems = append(problems, c.name(s, named, out.Routes))
	if failure := c.pkg.Scope().Lookup(failureType); failure != nil {
		_, err := s.of(failure.Type())
		problems = append(problems, err)
	}
	slices.Sort(out.Log)
	return out, errors.Join(problems...)
}

// failureType is the type every failure is answered with.
const failureType = "errorBody"

// registered describes the routes that f registers: the calls of Handle and HandleFunc with a
// pattern, a rule and a handler.
func (c *code) registered(s *schemas, f *ast.FuncDecl, out *Description) []error {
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
		r := c.describe(s, call.Args[2], in)
		if r.err != nil {
			problems = append(problems, fmt.Errorf("%s: %w", pattern, r.err))
		}
		for _, found := range r.log {
			out.Log = append(out.Log, pattern+": "+found)
		}
		out.Routes[pattern] = r.route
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

func (c *code) describe(s *schemas, handler ast.Expr, in *frame) *reader {
	r := &reader{c: c, s: s, route: &Route{Answers: map[string]Schema{}}}
	r.follow(handler, in)
	r.finish()
	return r
}

// finish settles what only the whole handler says.
func (r *reader) finish() {
	slices.SortFunc(r.route.Query, func(a, b Param) int { return cmp.Compare(a.Name, b.Name) })
	// A body that is read as a type in one place says what a look at it elsewhere did not.
	if r.route.Body != nil {
		r.route.closeGap(GapBody)
	}
	if r.sniffed {
		r.servedContent()
	}
}

// servedContent adds what http.ServeContent does by itself: it finds the kind of a file when the
// handler set none, and answers a request for a range with that part of it.
func (r *reader) servedContent() {
	if len(r.route.Media[done]) == 0 {
		r.media(anyMedia)
	}
	r.answered(partial)
	r.route.Media[partial] = slices.Clone(r.route.Media[done])
}

func (r *Route) closeGap(part string) {
	r.Gaps = slices.DeleteFunc(r.Gaps, func(had string) bool { return had == part })
	if len(r.Gaps) == 0 {
		r.Gaps = nil
	}
}
