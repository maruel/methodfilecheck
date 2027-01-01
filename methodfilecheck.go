// Copyright 2026 Marc-Antoine Ruel. All Rights Reserved. Use of this
// source code is governed by the Apache v2 license that can be found in the
// LICENSE file.

// Checker entry point: package listing, syntax and type checks, violation reporting

// Package methodfilecheck reports methods whose receiver type is declared in
// another source file in the same package, and method blocks interleaved with
// other declarations. Constructors — free functions named New*, new*, Must*
// or must* whose first result is T or *T — must live in T's file before T's
// first method when T has methods, so that the type, its constructors, and
// its methods stay together. They and T's other companions, free functions
// whose first result is T, *T, []T or [N]T and const or var declarations of
// type T, may sit between type T and its methods. Test-only methods and
// constructors stay in their _test.go file.
//
// Violations come with a [Fix] that moves the misplaced block of code, so the
// whole check is auto-fixable with [Fix], except that no fix moves a
// declaration that a nolint directive naming methodfilecheck covers. [Check]
// and [FixPackage] honor these directives the way golangci-lint does.
package methodfilecheck

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// Package describes one Go package to check or fix.
type Package struct {
	ImportPath   string
	Dir          string
	GoFiles      []string
	CgoFiles     []string
	TestGoFiles  []string
	XTestGoFiles []string
}

// ListPackages resolves the patterns like `go list` does and returns each
// package, including its in-package test files. XTest files are checked as
// their own package group, since they cannot hold methods on the outer
// package's types.
func ListPackages(patterns []string) ([]Package, error) {
	if len(patterns) == 0 {
		patterns = []string{"./..."}
	}
	args := append([]string{"list", "-json"}, patterns...)
	cmd := exec.Command("go", args...) //nolint:noctx // Package listing has no caller context.
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg := bytes.TrimSpace(stderr.Bytes())
		if len(msg) == 0 {
			msg = bytes.TrimSpace(out)
		}
		return nil, fmt.Errorf("go %s: %w\n%s", strings.Join(args, " "), err, msg)
	}
	dec := jsontext.NewDecoder(bytes.NewReader(out))
	var pkgs []Package
	for {
		var raw struct {
			Package

			Error *struct{ Err string }
		}
		if err := json.UnmarshalDecode(dec, &raw); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, fmt.Errorf("decode go list JSON: %w", err)
		}
		if raw.Error != nil {
			return nil, fmt.Errorf("%s: %s", raw.ImportPath, raw.Error.Err)
		}
		pkgs = append(pkgs, raw.Package)
	}
	return pkgs, nil
}

// Check parses the package files and returns the misplaced methods and
// constructors, sorted by file then line. Each group of adjacent methods in
// another file than their type is one [Violation]; within a file, each method
// run is one. Check drops the violations that a nolint
// directive naming methodfilecheck suppresses, the way golangci-lint does: the
// directive covers the declaration it annotates or the line it ends. A
// violation whose fix would move a covered declaration, such as a group of
// methods holding one, keeps no [Fix], so [FixPackage] leaves it in place and
// reports it.
func Check(pkg *Package) ([]Violation, error) {
	fset := token.NewFileSet()
	var violations []Violation
	for _, group := range []struct {
		names []string
		xtest bool
	}{
		{pkg.GoFiles, false},
		{pkg.CgoFiles, false},
		{pkg.TestGoFiles, false},
		{pkg.XTestGoFiles, true},
	} {
		var files []*file
		for _, name := range group.names {
			path := filepath.Join(pkg.Dir, name)
			f, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
			if err != nil {
				return nil, fmt.Errorf("parse %s: %w", path, err)
			}
			if ast.IsGenerated(f) {
				continue
			}
			files = append(files, newFile(fset, f))
		}
		byPath := map[string]*file{}
		for _, f := range files {
			byPath[f.path] = f
		}
		for _, v := range checkGroup(files) {
			if !byPath[v.File].covered(v.Line) {
				violations = append(violations, v)
			}
		}
	}
	slices.SortFunc(violations, func(a, b Violation) int {
		if c := strings.Compare(a.File, b.File); c != 0 {
			return c
		}
		return a.Line - b.Line
	})
	return violations, nil
}

// CheckSyntax reports violations for already parsed files belonging to one
// package, skipping generated files. It is meant for integrations like
// golangci-lint module plugins that parse the code themselves. The file names
// in fset must be absolute. It does not sort the violations, and it reports
// the ones nolint directives cover: golangci-lint filters them and needs them
// to detect unused directives. As with [Check], no fix moves a covered
// declaration.
func CheckSyntax(fset *token.FileSet, files []*ast.File) []Violation {
	var parsed []*file
	for _, f := range files {
		if ast.IsGenerated(f) {
			continue
		}
		parsed = append(parsed, newFile(fset, f))
	}
	return checkGroup(parsed)
}
