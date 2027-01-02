// SPDX-License-Identifier: Apache-2.0

package apishape

import (
	"fmt"
	"go/ast"
	"net/http"
	"slices"
	"strconv"
)

// This file reads the statuses and kinds of answer of a handler.

const (
	// done is the status of an answer whose handler names none.
	done = "200"
	// partial is the status of a part of a file.
	partial = "206"
	// anyMedia stands for a kind of answer that the code works out.
	anyMedia = "*/*"
	// writtenByWriteJSON is the kind that writeJSON sets, which its schema describes.
	writtenByWriteJSON = "application/json; charset=utf-8"
)

// statuses gives the keys of the statuses a value can be, without those of failures. Every failure
// is described once for all routes.
func (r *reader) statuses(v value) []string {
	numbers, ok := r.c.numbers(v)
	if !ok {
		r.gap(GapAnswer, v.expr, "a status that is not constant")
		return nil
	}
	var out []string
	for _, n := range numbers {
		if n < http.StatusBadRequest {
			out = append(out, strconv.Itoa(n))
		}
	}
	return out
}

// answered keeps that a status is answered.
func (r *reader) answered(status string) {
	if _, had := r.route.Answers[status]; !had {
		r.route.Answers[status] = nil
	}
}

// answer keeps what is written with a status.
func (r *reader) answer(call *ast.CallExpr, in *frame) {
	statuses := r.statuses(value{call.Args[1], in})
	if r.err != nil || len(statuses) == 0 {
		return
	}
	schema, err := r.ofValue(value{call.Args[2], in}, 0)
	if err != nil {
		r.err = err
		return
	}
	for _, status := range statuses {
		r.route.Answers[status] = either(r.route.Answers[status], schema)
	}
}

// bare keeps a status, for which no JSON may follow.
func (r *reader) bare(status value) {
	for _, key := range r.statuses(status) {
		r.answered(key)
	}
}

// contentType keeps an answer that is a file or a text. The headers of a request that a handler
// makes say nothing of its own answer.
func (r *reader) contentType(call *ast.CallExpr, in *frame) {
	header, ok := r.c.text(value{call.Args[0], in})
	if !ok || header != "Content-Type" || !r.setsAnswerHeader(call, in) {
		return
	}
	kinds, ok := r.c.texts(value{call.Args[1], in})
	if !ok {
		kinds = []string{anyMedia}
	}
	for _, kind := range kinds {
		if kind != writtenByWriteJSON {
			r.media(kind)
		}
	}
}

// setsAnswerHeader reports whether the headers a call writes to are those of the answer. Those of
// a request say nothing of it, and headers of an unknown origin are a gap.
func (r *reader) setsAnswerHeader(call *ast.CallExpr, in *frame) bool {
	sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok {
		return false
	}
	headers := r.c.resolve(value{sel.X, in})
	switch at := headers.expr.(type) {
	case *ast.SelectorExpr:
		if isNamed(r.c.typeOf(value{at.X, headers.in}), "net/http", "Request") {
			return false
		}
	case *ast.CallExpr:
		if method, ok := ast.Unparen(at.Fun).(*ast.SelectorExpr); ok &&
			isNamed(r.c.typeOf(value{method.X, headers.in}), "net/http", "ResponseWriter") {
			return true
		}
	}
	r.gap(GapAnswer, call, "a Content-Type of headers whose origin is not known")
	return false
}
func (r *reader) media(kind string) {
	r.answered(done)
	if r.route.Media == nil {
		r.route.Media = map[string][]string{}
	}
	if !slices.Contains(r.route.Media[done], kind) {
		r.route.Media[done] = append(r.route.Media[done], kind)
		slices.Sort(r.route.Media[done])
	}
}

// either is the schema of a value that fits one of two. A missing schema adds nothing.
func either(a, b Schema) Schema {
	switch {
	case b == nil:
		return a
	case a == nil || equal(a, b):
		return b
	}
	list, ok := a["anyOf"].([]Schema)
	if !ok {
		return Schema{"anyOf": []Schema{a, b}}
	}
	if slices.ContainsFunc(list, func(s Schema) bool { return equal(s, b) }) {
		return a
	}
	return Schema{"anyOf": append(slices.Clone(list), b)}
}

func equal(a, b Schema) bool { return fmt.Sprint(a) == fmt.Sprint(b) }
