// Copyright 2026 Marc-Antoine Ruel. All Rights Reserved. Use of this
// source code is governed by the Apache v2 license that can be found in the
// LICENSE file.

// Checker entry point: package listing, syntax checks, violation reporting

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
// whole check is auto-fixable with [FixPackage].
//
// A method or constructor that uses cgo's C, or that an //export directive
// exports to C, depends on the preamble of its file and may stay there. Other
// methods and constructors move into and out of files that import "C". Such
// files are only built with cgo enabled, so a move can break a package that also
// builds without cgo. Mark its cgo files with //go:build cgo: a file with a
// build constraint is only checked against itself.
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
	"sync"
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
	// -find skips resolving the imports, which takes most of the time.
	out, err := goList("", append([]string{"-find", "-json=ImportPath,Dir,GoFiles,CgoFiles,TestGoFiles,XTestGoFiles,Error"}, patterns...))
	if err != nil {
		return nil, err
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
// run is one.
func Check(pkg *Package) ([]Violation, error) {
	fset := token.NewFileSet()
	var violations []Violation
	for _, names := range [][]string{slices.Concat(pkg.GoFiles, pkg.CgoFiles), pkg.TestGoFiles, pkg.XTestGoFiles} {
		files := make([]*ast.File, len(names))
		errs := make([]error, len(names))
		var wg sync.WaitGroup
		for i, name := range names {
			wg.Go(func() {
				path := filepath.Join(pkg.Dir, name)
				var err error
				if files[i], err = parser.ParseFile(fset, path, nil, parser.ParseComments); err != nil {
					errs[i] = fmt.Errorf("parse %s: %w", path, err)
				}
			})
		}
		wg.Wait()
		if err := errors.Join(errs...); err != nil {
			return nil, err
		}
		violations = append(violations, CheckSyntax(fset, files)...)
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
// in fset must be absolute. It does not sort the violations.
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

// goList runs go list in dir, or in the working directory when dir is "", and
// returns its output.
func goList(dir string, args []string) ([]byte, error) {
	cmd := exec.Command("go", append([]string{"list"}, args...)...) //nolint:noctx // The exported functions have no caller context.
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg := bytes.TrimSpace(stderr.Bytes())
		if len(msg) == 0 {
			msg = bytes.TrimSpace(out)
		}
		return nil, fmt.Errorf("go list %s: %w\n%s", strings.Join(args, " "), err, msg)
	}
	return out, nil
}
