// SPDX-License-Identifier: Apache-2.0

// Package apishape reads from the code of the HTTP API what each route takes and answers: the type
// of its body, its query parameters and its answers. The API description is made from that (spec
// 015), so it follows the handlers and cannot drift. Only tests use this package, and it needs the
// Go command.
package apishape

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
)

// code is one type-checked package with its source.
type code struct {
	pkg   *types.Package
	info  *types.Info
	funcs map[*types.Func]*ast.FuncDecl
	files []*ast.File
	// fset places what is read, for the log of the gaps.
	fset *token.FileSet
	// imports gives the packages the checked one imports, and those asked for beside it.
	imports types.Importer
}

// listed is a package as the Go command lists it.
type listed struct {
	ImportPath, Dir, Export string
	GoFiles                 []string
	// Match are the patterns asked for that name this package.
	Match []string
}

// load type-checks the package at pattern, seen from dir. The packages it imports, and those in
// beside, come from the build cache as the compiler left them there.
func load(dir, pattern string, beside []string) (*code, error) {
	args := append([]string{"list", "-export", "-deps", "-json=ImportPath,Dir,Export,GoFiles,Match", pattern}, beside...)
	cmd := exec.Command("go", args...) //nolint:gosec // the patterns are ours
	cmd.Dir = dir
	var problems bytes.Buffer
	cmd.Stderr = &problems
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list: %w: %s", err, problems.String())
	}
	exports := map[string]string{}
	var target listed
	for dec := json.NewDecoder(bytes.NewReader(out)); ; {
		var p listed
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, fmt.Errorf("read the list of packages: %w", err)
		}
		exports[p.ImportPath] = p.Export
		if slices.Contains(p.Match, pattern) {
			target = p
		}
	}
	return check(target, exports)
}

func check(p listed, exports map[string]string) (*code, error) {
	fset := token.NewFileSet()
	c := &code{fset: fset, funcs: map[*types.Func]*ast.FuncDecl{}, info: &types.Info{
		Types: map[ast.Expr]types.TypeAndValue{}, Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{},
		Selections: map[*ast.SelectorExpr]*types.Selection{}, Instances: map[*ast.Ident]types.Instance{}}}
	for _, name := range p.GoFiles {
		file, err := parser.ParseFile(fset, filepath.Join(p.Dir, name), nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		c.files = append(c.files, file)
	}
	c.imports = importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) {
		return os.Open(exports[path])
	})
	conf := types.Config{Importer: c.imports}
	var err error
	if c.pkg, err = conf.Check(p.ImportPath, fset, c.files, c.info); err != nil {
		return nil, fmt.Errorf("type-check %s: %w", p.ImportPath, err)
	}
	for _, file := range c.files {
		for _, d := range file.Decls {
			if f, ok := d.(*ast.FuncDecl); ok && f.Body != nil {
				if fn, ok := c.info.Defs[f.Name].(*types.Func); ok {
					c.funcs[fn] = f
				}
			}
		}
	}
	return c, nil
}
