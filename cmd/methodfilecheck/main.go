// Copyright 2026 Marc-Antoine Ruel. All Rights Reserved. Use of this
// source code is governed by the Apache v2 license that can be found in the
// LICENSE file.

// methodfilecheck CLI: package patterns, -fix reordering, violation report on stderr

// Command methodfilecheck reports methods whose receiver type is declared in
// another source file in the same package, and method blocks interleaved with
// other declarations. The package documentation states the complete rules.
//
// Usage: methodfilecheck [-fix] [patterns...]
package main

import (
	"flag"
	"fmt"
	"os"
	"runtime"
	"sync"

	"github.com/maruel/methodfilecheck"
)

func main() {
	fix := flag.Bool("fix", false, "reorder the source files to resolve the violations")
	flag.Parse()
	if err := run(flag.Args(), *fix); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// result is the outcome of checking one package.
type result struct {
	violations []methodfilecheck.Violation
	err        error
}

// run checks the packages matched by patterns, or fixes them in place, and
// writes one diagnostic line per remaining violation to stderr.
func run(patterns []string, fix bool) error {
	pkgs, err := methodfilecheck.ListPackages(patterns)
	if err != nil {
		return err
	}
	checks := make([]result, len(pkgs))
	var wg sync.WaitGroup
	limit := make(chan struct{}, runtime.GOMAXPROCS(0))
	for i := range pkgs {
		wg.Go(func() {
			limit <- struct{}{}
			defer func() { <-limit }()
			checks[i].violations, checks[i].err = methodfilecheck.Check(&pkgs[i])
		})
	}
	wg.Wait()
	var violations int
	for i, c := range checks {
		vs, err := c.violations, c.err
		if fix && err == nil && len(vs) != 0 {
			// Not in parallel: fixing imports may read the other packages.
			vs, err = methodfilecheck.FixPackage(&pkgs[i])
		}
		// A fix that gets stuck still lists the violations left to resolve.
		for i := range vs {
			if _, err := fmt.Fprintln(os.Stderr, vs[i].String()); err != nil {
				return err
			}
		}
		// TODO: go on with the other packages and join the errors. One package that
		// cannot be parsed or fixed hides the violations of those after it, and
		// -fix leaves them unfixed.
		if err != nil {
			return err
		}
		violations += len(vs)
	}
	if violations != 0 && !fix {
		return fmt.Errorf("found %d method file placement violation(s); re-run with -fix to resolve them automatically", violations)
	}
	return nil
}
