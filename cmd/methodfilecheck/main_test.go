// Copyright 2026 Marc-Antoine Ruel. All Rights Reserved. Use of this
// source code is governed by the Apache v2 license that can be found in the
// LICENSE file.

// Command-line behavior tests for methodfilecheck.

package main

import (
	"bytes"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestMain runs the command instead of the tests when runCommand starts the
// test binary under the command's name. Windows keeps that name too: Go
// builds the child's command line from Args and parses os.Args back from it.
func TestMain(m *testing.M) {
	if filepath.Base(os.Args[0]) == "methodfilecheck" {
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestRun(t *testing.T) {
	t.Parallel()
	valid := map[string]string{"a.go": "package p\n\ntype Foo struct{}\n\nfunc (f *Foo) A() {}\n"}
	misplaced := map[string]string{
		"a.go": "package p\n\ntype Foo struct{}\n\nfunc helper() {}\n\nfunc (f *Foo) A() {}\n",
	}
	t.Run("valid", func(t *testing.T) {
		t.Parallel()
		if out, err := runCommand(t, writeModule(t, valid)); err != nil || out != "" {
			t.Fatalf("got %v, %q", err, out)
		}
	})
	t.Run("violations", func(t *testing.T) {
		t.Parallel()
		out, err := runCommand(t, writeModule(t, misplaced))
		if err == nil || !strings.Contains(out, "1 method file placement violation") {
			t.Fatalf("got %v, %q", err, out)
		}
		if !strings.Contains(out, "re-run with -fix") {
			t.Fatalf("error should suggest -fix, got %q", out)
		}
		if want := "a.go:7: method Foo.A: type declared at line 3"; !strings.HasPrefix(out, want) {
			t.Fatalf("got %q, want prefix %q", out, want)
		}
	})
	t.Run("fix", func(t *testing.T) {
		t.Parallel()
		dir := writeModule(t, misplaced)
		if out, err := runCommand(t, dir, "-fix"); err != nil || out != "" {
			t.Fatalf("got %v, %q", err, out)
		}
		src, err := os.ReadFile(filepath.Join(dir, "a.go")) //nolint:gosec // Test-owned path.
		if err != nil {
			t.Fatal(err)
		}
		if want := "type Foo struct{}\n\nfunc (f *Foo) A() {}\n\nfunc helper() {}\n"; !strings.Contains(string(src), want) {
			t.Fatalf("got:\n%s", src)
		}
	})
	t.Run("fix stuck", func(t *testing.T) {
		t.Parallel()
		// Two types in one grouped decl each with methods cannot both be
		// adjacent to their type; the fixer must stop and say so.
		out, err := runCommand(t, writeModule(t, map[string]string{
			"a.go": "package p\n\ntype (\n\tFoo struct{}\n\tBar struct{}\n)\n\nfunc (f *Foo) A() {}\n\nfunc (b *Bar) A() {}\n",
		}), "-fix")
		if err == nil || !strings.Contains(out, "cycle") {
			t.Fatalf("got %v, %q", err, out)
		}
		if !strings.Contains(out, "a.go:") {
			t.Fatalf("expected the remaining violations, got %q", out)
		}
	})
	t.Run("bad pattern", func(t *testing.T) {
		t.Parallel()
		if out, err := runCommand(t, writeModule(t, valid), "./nope"); err == nil {
			t.Fatalf("expected an error, got %q", out)
		}
	})
}

// writeModule writes a one-package module and returns its directory.
func writeModule(t *testing.T, files map[string]string) string {
	dir := t.TempDir()
	all := map[string]string{"go.mod": "module p\n\ngo 1.27\n"}
	maps.Copy(all, files)
	for name, src := range all {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// runCommand runs methodfilecheck in dir, as go list resolves patterns
// against the working directory, and returns its stderr and exit error.
func runCommand(t *testing.T, dir string, args ...string) (string, error) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), exe, args...)
	cmd.Args[0] = "methodfilecheck"
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err = cmd.Run()
	return stderr.String(), err
}
