// Copyright 2026 Marc-Antoine Ruel. All Rights Reserved. Use of this
// source code is governed by the Apache v2 license that can be found in the
// LICENSE file.

// Tests for automatic method placement fixes.

package methodfilecheck

import (
	"bytes"
	"go/format"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestFixPackage(t *testing.T) {
	t.Parallel()
	t.Run("valid", func(t *testing.T) {
		t.Parallel()
		files := map[string]string{"a.go": `package p

type Foo struct{}

func (f *Foo) A() {}
`}
		pkg := pkgFromFiles(t, files)
		if _, err := FixPackage(pkg); err != nil {
			t.Fatal(err)
		}
		wantFiles(t, pkg.Dir, files)
	})
	t.Run("error", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name  string
			files map[string]string
			want  map[string]string
		}{
			{
				"free function between type and methods",
				map[string]string{"a.go": `package p

type Foo struct{}

func helper() {}

func (f *Foo) A() {}
`},
				map[string]string{"a.go": `package p

type Foo struct{}

func (f *Foo) A() {}

func helper() {}
`},
			},
			{
				"method before type",
				map[string]string{"a.go": `package p

func NewFoo() *Foo { return nil }

func (f *Foo) A() {}

type Foo struct{}
`},
				map[string]string{"a.go": `package p

func NewFoo() *Foo { return nil }

type Foo struct{}

func (f *Foo) A() {}
`},
			},
			{
				"interleaved receivers",
				map[string]string{"a.go": `package p

type Foo struct{}

func (f *Foo) A() {}

type Bar struct{}

func (b *Bar) A() {}

func (f *Foo) B() {}
`},
				map[string]string{"a.go": `package p

type Foo struct{}

func (f *Foo) A() {}

func (f *Foo) B() {}

type Bar struct{}

func (b *Bar) A() {}
`},
			},
			{
				"cross file with constructors",
				map[string]string{
					"a.go": `package p

type Foo struct{}

func NewFoo() *Foo { return nil }
`,
					"b.go": `package p

func (f *Foo) A() {}
`,
				},
				map[string]string{
					"a.go": `package p

type Foo struct{}

func NewFoo() *Foo { return nil }

func (f *Foo) A() {}
`,
					"b.go": `package p
`,
				},
			},
			{
				"cross file keeps exported before unexported",
				map[string]string{
					"a.go": `package p

type Foo struct{}

func (f *Foo) a() {}

func (f *Foo) b() {}
`,
					"b.go": `package p

func (f *Foo) C() {}
`,
				},
				map[string]string{
					"a.go": `package p

type Foo struct{}

func (f *Foo) C() {}

func (f *Foo) a() {}

func (f *Foo) b() {}
`,
					"b.go": `package p
`,
				},
			},
			{
				"cross file leaves the declarations between methods",
				map[string]string{
					"a.go": `package p

type Foo struct{}
`,
					"b.go": `package p

func before() {}

// A does things.
func (f *Foo) A() {}

func (f *Foo) B() {}

// helper stays.
func helper() {}

// c does less.
func (f *Foo) c() {}

// Bar stays.
type Bar struct{}

var x = 1

func (f *Foo) D() {}

func after() {}
`,
				},
				map[string]string{
					"a.go": `package p

type Foo struct{}

// A does things.
func (f *Foo) A() {}

func (f *Foo) B() {}

func (f *Foo) D() {}

// c does less.
func (f *Foo) c() {}
`,
					"b.go": `package p

func before() {}

// helper stays.
func helper() {}

// Bar stays.
type Bar struct{}

var x = 1

func after() {}
`,
				},
			},
			{
				"cross file with parenthesized receiver",
				map[string]string{
					"a.go": `package p

type Foo struct{}
`,
					"b.go": `package p

type Bar struct{}

func (b (*Bar)) A() {}

func (f (*Foo)) A() {}
`,
				},
				map[string]string{
					"a.go": `package p

type Foo struct{}

func (f *Foo) A() {}
`,
					"b.go": `package p

type Bar struct{}

func (b *Bar) A() {}
`,
				},
			},
			{
				"cgo file to plain file, code needing the preamble stays",
				map[string]string{
					"a.go": `package p

type Foo struct{}

func (f *Foo) A() {}
`,
					"b.go": `package p

// int one(void);
import "C"

func (f *Foo) B() {}

func (f *Foo) C() { C.one() }

func newFoo() *Foo { C.one(); return nil }

//export fooD
func (f *Foo) D() {}

func (f *Foo) E() {}

func NewFoo() *Foo { return nil }
`,
				},
				map[string]string{
					"a.go": `package p

type Foo struct{}

func NewFoo() *Foo { return nil }

func (f *Foo) A() {}

func (f *Foo) B() {}

func (f *Foo) E() {}
`,
					"b.go": `package p

// int one(void);
import "C"

func (f *Foo) C() { C.one() }

func newFoo() *Foo { C.one(); return nil }

//export fooD
func (f *Foo) D() {}
`,
				},
			},
			{
				"plain file to cgo file",
				map[string]string{
					"a.go": `package p

// int one(void);
import "C"

type Foo struct{ v C.int }
`,
					"b.go": `package p

import "strings"

func (f *Foo) A() string { return strings.ToUpper("a") }

func helper() {}
`,
				},
				map[string]string{
					"a.go": `package p

// int one(void);
import "C"
import "strings"

type Foo struct{ v C.int }

func (f *Foo) A() string { return strings.ToUpper("a") }
`,
					"b.go": `package p

func helper() {}
`,
				},
			},
			{
				"two source files to one destination",
				map[string]string{
					"a.go": "package p\n\ntype Foo struct{}\n",
					"b.go": "package p\n\nfunc (f *Foo) B() {}\n",
					"c.go": "package p\n\nfunc (f *Foo) C() {}\n",
				},
				map[string]string{
					"a.go": "package p\n\ntype Foo struct{}\n\nfunc (f *Foo) B() {}\n\nfunc (f *Foo) C() {}\n",
					"b.go": "package p\n",
					"c.go": "package p\n",
				},
			},
			{
				"one source file to two destinations",
				map[string]string{
					"a.go": "package p\n\ntype Foo struct{}\n",
					"b.go": "package p\n\ntype Bar struct{}\n",
					"c.go": "package p\n\nfunc (f *Foo) A() {}\n\nfunc (b *Bar) B() {}\n",
				},
				map[string]string{
					"a.go": "package p\n\ntype Foo struct{}\n\nfunc (f *Foo) A() {}\n",
					"b.go": "package p\n\ntype Bar struct{}\n\nfunc (b *Bar) B() {}\n",
					"c.go": "package p\n",
				},
			},
			{
				"interleaved with doc comments",
				map[string]string{"a.go": `package p

type Foo struct{}

// A does things.
func (f *Foo) A() {}

type Bar struct{}

// B does other things.
func (b *Bar) B() {}

// C does more.
func (f *Foo) C() {}
`},
				map[string]string{"a.go": `package p

type Foo struct{}

// A does things.
func (f *Foo) A() {}

// C does more.
func (f *Foo) C() {}

type Bar struct{}

// B does other things.
func (b *Bar) B() {}
`},
			},
			{
				"constructor after methods moves below the type",
				map[string]string{"a.go": `package p

type Foo struct{}

// A does things.
func (f *Foo) A() {}

// NewFoo builds a Foo.
func NewFoo() *Foo { return nil }
`},
				map[string]string{"a.go": `package p

type Foo struct{}

// NewFoo builds a Foo.
func NewFoo() *Foo { return nil }

// A does things.
func (f *Foo) A() {}
`},
			},
			{
				"constructor pulled next to its type",
				map[string]string{"a.go": `package p

type Foo struct{}

type Bar struct{}

func NewFoo() *Foo { return nil }

func helper() {}

func (f *Foo) A() {}
`},
				map[string]string{"a.go": `package p

type Foo struct{}

func NewFoo() *Foo { return nil }

func (f *Foo) A() {}

type Bar struct{}

func helper() {}
`},
			},
			{
				"method after grouped type decl",
				map[string]string{"a.go": `package p

type (
	Foo struct{}
	Bar struct{}
)

func NewFoo() *Foo { return nil }

func NewBar() *Bar { return nil }

func (f *Foo) A() {}
`},
				map[string]string{"a.go": `package p

type (
	Foo struct{}
	Bar struct{}
)

func NewFoo() *Foo { return nil }

func (f *Foo) A() {}

func NewBar() *Bar { return nil }
`},
			},
			{
				"constructor in other file",
				map[string]string{
					"a.go": `package p

type Foo struct{}

func (f *Foo) A() {}
`,
					"b.go": `package p

// newFoo builds a Foo.
func newFoo() *Foo { return nil }
`,
				},
				map[string]string{
					"a.go": `package p

type Foo struct{}

// newFoo builds a Foo.
func newFoo() *Foo { return nil }

func (f *Foo) A() {}
`,
					"b.go": `package p
`,
				},
			},
			{
				// Minimized from a configuration file where a method of a type
				// preceded the type declaration and the rest of the methods
				// followed it: the moved run enclosed its own destination.
				"method block around its own type",
				map[string]string{"a.go": `package p

func (f *Foo) A() {}

type Foo struct{}

func NewFoo() *Foo { return nil }

func (f *Foo) B() {}
`},
				map[string]string{"a.go": `package p

type Foo struct{}

func NewFoo() *Foo { return nil }

func (f *Foo) A() {}

func (f *Foo) B() {}
`},
			},
		}
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				t.Parallel()
				pkg := pkgFromFiles(t, c.files)
				vs, err := FixPackage(pkg)
				if err != nil {
					t.Fatalf("violations remaining:\n%s\nerr: %v", joinViolations(vs), err)
				}
				wantFiles(t, pkg.Dir, c.want)
				// Fixing again changes nothing.
				vs, err = FixPackage(pkg)
				if err != nil || len(vs) != 0 {
					t.Fatalf("not idempotent: %v, %v", vs, err)
				}
				wantFiles(t, pkg.Dir, c.want)
			})
		}
	})
}

func TestFix(t *testing.T) {
	t.Parallel()
	t.Run("Contents", func(t *testing.T) {
		t.Parallel()
		t.Run("valid", func(t *testing.T) {
			t.Parallel()
			// The destination gets the imports the moved method uses, aliases
			// included, and only those; goimports cannot infer an alias.
			pkg := pkgFromFiles(t, map[string]string{
				"a.go": `package p

import "fmt"

type Foo struct{}

func (f *Foo) A() string { return fmt.Sprint() }
`,
				"b.go": `package p

import (
	"os"
	"strings"

	fooapi "example.com/foo/api"
	yaml "gopkg.in/yaml.v3"
)

func (f *Foo) B(os fooapi.Option) string {
	_ = yaml.Marshal
	return strings.Repeat(fmt.Sprint(os.Name), 2)
}

func helper() { os.Exit(0) }
`,
			})
			vs, err := Check(pkg)
			if err != nil || len(vs) != 1 {
				t.Fatalf("got %v, %v", vs, err)
			}
			got, err := vs[0].Fix.Contents()
			if err != nil {
				t.Fatal(err)
			}
			// goimports regroups the standard library imports afterwards.
			want := `package p

import (
	fooapi "example.com/foo/api"
	"fmt"
	yaml "gopkg.in/yaml.v3"
	"strings"
)

type Foo struct{}

func (f *Foo) A() string { return fmt.Sprint() }

func (f *Foo) B(os fooapi.Option) string {
	_ = yaml.Marshal
	return strings.Repeat(fmt.Sprint(os.Name), 2)
}
`
			if g := string(got[filepath.Join(pkg.Dir, "a.go")]); g != want {
				t.Fatalf("got:\n%s\nwant:\n%s", g, want)
			}
		})
		t.Run("error", func(t *testing.T) {
			t.Parallel()
			f := &Fix{SrcFile: filepath.Join(t.TempDir(), "a.go"), SrcStart: 1, SrcEnd: 2, DstFile: "a.go", DstLine: 1}
			if _, err := f.Contents(); err == nil {
				t.Error("expected a read error")
			}
			dir := t.TempDir()
			path := filepath.Join(dir, "a.go")
			if err := os.WriteFile(path, []byte("package p\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			dst := filepath.Join(dir, "b.go")
			if err := os.WriteFile(dst, []byte("package p\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			for _, f := range []Fix{
				{SrcFile: path, SrcStart: 5, SrcEnd: 6, DstFile: path, DstLine: 1},
				{SrcFile: path, SrcStart: 2, SrcEnd: 1, DstFile: path, DstLine: 1},
				// Inserting before the package clause does not parse.
				{SrcFile: path, SrcStart: 1, SrcEnd: 1, DstFile: dst, DstLine: 0},
			} {
				if _, err := f.Contents(); err == nil {
					t.Errorf("%+v: expected an error", f)
				}
			}
			// The destination imports another package under the name the moved
			// code uses.
			pkg := pkgFromFiles(t, map[string]string{
				"a.go": `package p

import api "example.com/bar/api"

type Foo struct{}

var _ api.Option
`,
				"b.go": `package p

import api "example.com/foo/api"

func (f *Foo) B(o api.Option) {}
`,
			})
			vs, err := Check(pkg)
			if err != nil || len(vs) != 1 {
				t.Fatalf("got %v, %v", vs, err)
			}
			if _, err := vs[0].Fix.Contents(); err == nil || !strings.Contains(err.Error(), `moved code uses api from "example.com/foo/api"`) {
				t.Fatalf("got %v", err)
			}
		})
	})
	t.Run("LineEdit", func(t *testing.T) {
		t.Parallel()
		// For every same-file fix, splicing the LineEdit ranges into the file must
		// produce the same result as Contents.
		cases := []struct {
			name  string
			files map[string]string
		}{
			{"free function between type and methods", map[string]string{"a.go": "package p\n\ntype Foo struct{}\n\nfunc helper() {}\n\nfunc (f *Foo) A() {}\n"}},
			{"method before type", map[string]string{"a.go": "package p\n\nfunc (f *Foo) A() {}\n\ntype Foo struct{}\n"}},
			{"constructor after methods", map[string]string{"a.go": "package p\n\ntype Foo struct{}\n\nfunc (f *Foo) A() {}\n\nfunc NewFoo() *Foo { return nil }\n"}},
			{"interleaved receivers", map[string]string{"a.go": "package p\n\ntype Foo struct{}\n\nfunc (f *Foo) A() {}\n\ntype Bar struct{}\n\nfunc (b *Bar) A() {}\n\nfunc (f *Foo) B() {}\n"}},
		}
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				t.Parallel()
				pkg := pkgFromFiles(t, c.files)
				vs, err := Check(pkg)
				if err != nil || len(vs) == 0 {
					t.Fatalf("expected violations, got %v, %v", vs, err)
				}
				for _, v := range vs {
					if v.Fix.SrcFile != v.Fix.DstFile {
						continue
					}
					start, end, replacement, ok := v.Fix.LineEdit()
					if !ok {
						t.Fatal("LineEdit returned false for a same-file fix")
					}
					lines := strings.Split(strings.TrimSuffix(read(t, v.Fix.SrcFile), "\n"), "\n")
					var out []string
					out = append(out, lines[:start-1]...)
					out = append(out, replacement...)
					out = append(out, lines[end:]...)
					want, err := v.Fix.Contents()
					if err != nil {
						t.Fatal(err)
					}
					got, err := format.Source([]byte(strings.Join(out, "\n") + "\n"))
					if err != nil {
						t.Fatalf("spliced file does not parse: %v\n%s", err, strings.Join(out, "\n"))
					}
					if !bytes.Equal(got, want[v.Fix.SrcFile]) {
						t.Fatalf("LineEdit splice disagrees with Contents:\n%s\nwant:\n%s", got, want[v.Fix.SrcFile])
					}
				}
			})
		}
	})
}

func TestFixPackagePreservesFileMode(t *testing.T) {
	t.Parallel()
	pkg := pkgFromFiles(t, map[string]string{"a.go": "package p\n\ntype Foo struct{}\n\nfunc helper() {}\n\nfunc (f *Foo) A() {}\n"})
	path := filepath.Join(pkg.Dir, "a.go")
	if err := os.Chmod(path, 0o644); err != nil { //nolint:gosec // testing that modes are preserved.
		t.Fatal(err)
	}
	if _, err := FixPackage(pkg); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o644 {
		t.Fatalf("got mode %v, want 0o644", got)
	}
}

func TestFixPackageBatchesAcrossFiles(t *testing.T) {
	t.Parallel()
	pkg := pkgFromFiles(t, map[string]string{
		"a.go": "package p\n\ntype Foo struct{}\n\nfunc helper() {}\n\nfunc (f *Foo) A() {}\n",
		"b.go": "package p\n\ntype Bar struct{}\n\nfunc helper2() {}\n\nfunc (b *Bar) B() {}\n",
	})
	vs, err := FixPackage(pkg)
	if err != nil {
		t.Fatalf("violations remaining:\n%s\nerr: %v", joinViolations(vs), err)
	}
	for _, name := range []string{"a.go", "b.go"} {
		out := read(t, filepath.Join(pkg.Dir, name))
		if !strings.Contains(out, "type Foo struct{}\n\nfunc (f *Foo) A() {}") && !strings.Contains(out, "type Bar struct{}\n\nfunc (b *Bar) B() {}") {
			t.Fatalf("%s was not fixed:\n%s", name, out)
		}
	}
}

func TestFixPackageCycles(t *testing.T) {
	t.Parallel()
	// Two types in one grouped decl each with methods cannot both be adjacent
	// to their type; the fixer must stop instead of looping forever.
	pkg := pkgFromFiles(t, map[string]string{"a.go": `package p

type (
	Foo struct{}
	Bar struct{}
)

func (f *Foo) A() {}

func (b *Bar) A() {}
`})
	vs, err := FixPackage(pkg)
	if err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("expected a cycle error, got %v (violations: %s)", err, joinViolations(vs))
	}
	if len(vs) == 0 {
		t.Fatal("expected remaining violations")
	}
}

func TestFixPackageWithoutGoimports(t *testing.T) {
	// Without goimports the fixer alone keeps both files compiling: the
	// destination gains the imports the moved code uses, aliases included, and
	// the source drops those it no longer uses.
	t.Setenv("PATH", t.TempDir())
	pkg := pkgFromFiles(t, map[string]string{
		"a.go": `package p

type Foo struct{}

func (f *Foo) A() {}
`,
		"b.go": `package p

import (
	"os"
	"strings"

	fooapi "example.com/foo/api"
)

func (f *Foo) B(o fooapi.Option) string { return strings.ToUpper(o.Name) }

func helper() string { return strings.ToUpper(os.Args[0]) }
`,
	})
	vs, err := FixPackage(pkg)
	if err != nil {
		t.Fatalf("violations remaining:\n%s\nerr: %v", joinViolations(vs), err)
	}
	wantFiles(t, pkg.Dir, map[string]string{
		"a.go": `package p

import (
	fooapi "example.com/foo/api"
	"strings"
)

type Foo struct{}

func (f *Foo) A() {}

func (f *Foo) B(o fooapi.Option) string { return strings.ToUpper(o.Name) }
`,
		"b.go": `package p

import (
	"os"
	"strings"
)

func helper() string { return strings.ToUpper(os.Args[0]) }
`,
	})
}

func TestFixPackageEmbedWithoutGoimports(t *testing.T) {
	// A //go:embed variable between methods stays. When the methods were the last
	// users of the embed import's name or alias, the directive keeps the import,
	// which becomes blank.
	t.Setenv("PATH", t.TempDir())
	pkg := pkgFromFiles(t, map[string]string{
		"a.go": `package p

type Foo struct{}
`,
		"b.go": `package p

import "embed"

func (f *Foo) A(fs embed.FS) {}

//go:embed a.go
var single string

func (f *Foo) B() string { return single }
`,
		"c.go": `package p

type Bar struct{}
`,
		"d.go": `package p

import em "embed"

func (b *Bar) A(fs em.FS) {}

//go:embed c.go
var aliased string
`,
	})
	vs, err := FixPackage(pkg)
	if err != nil {
		t.Fatalf("violations remaining:\n%s\nerr: %v", joinViolations(vs), err)
	}
	wantFiles(t, pkg.Dir, map[string]string{
		"a.go": `package p

import "embed"

type Foo struct{}

func (f *Foo) A(fs embed.FS) {}

func (f *Foo) B() string { return single }
`,
		"b.go": `package p

import _ "embed"

//go:embed a.go
var single string
`,
		"c.go": `package p

import em "embed"

type Bar struct{}

func (b *Bar) A(fs em.FS) {}
`,
		"d.go": `package p

import _ "embed"

//go:embed c.go
var aliased string
`,
	})
}

func TestFixPackageImportClash(t *testing.T) {
	t.Parallel()
	// The second fix of the pass clashes on the import name api; the first
	// fix of the pass must not be written either.
	files := map[string]string{
		"a.go": `package p

import api "strings"

type Foo struct{}

var _ = api.ToUpper
`,
		"a1.go": `package p

import "strings"

func (b *Bar) X() string { return strings.ToUpper("") }
`,
		"a2.go": `package p

type Bar struct{}
`,
		"b.go": `package p

import api "bytes"

func (f *Foo) B() { _ = api.ToUpper }
`,
	}
	pkg := pkgFromFiles(t, files)
	if _, err := FixPackage(pkg); err == nil || !strings.Contains(err.Error(), `moved code uses api from "bytes", the file imports it from "strings"`) {
		t.Fatalf("got %v", err)
	}
	wantFiles(t, pkg.Dir, files)
}

func TestFixPackageImports(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("goimports"); err != nil {
		t.Skip("goimports is not installed")
	}
	pkg := pkgFromFiles(t, map[string]string{
		"a.go": `package p

type Foo struct{}

func NewFoo() *Foo { return nil }
`,
		"b.go": `package p

import "fmt"

func (f *Foo) A() string { return fmt.Sprint("A") }
`,
	})
	vs, err := FixPackage(pkg)
	if err != nil {
		t.Fatalf("violations remaining:\n%s\nerr: %v", joinViolations(vs), err)
	}
	out := read(t, filepath.Join(pkg.Dir, "a.go"))
	if !strings.Contains(out, `"fmt"`) {
		t.Fatalf("a.go is missing the fmt import:\n%s", out)
	}
	if out := read(t, filepath.Join(pkg.Dir, "b.go")); strings.Contains(out, `"fmt"`) {
		t.Fatalf("b.go still imports fmt:\n%s", out)
	}
}

func TestRunGoimports(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("goimports"); err != nil {
		t.Skip("goimports is not installed")
	}
	path := filepath.Join(t.TempDir(), "a.go")
	if err := os.WriteFile(path, []byte("package p\n\nvar _ = fmt.Stringer(nil)\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := runGoimports([]string{path}); err != nil {
		t.Fatal(err)
	}
	if out := read(t, path); !strings.Contains(out, `"fmt"`) {
		t.Fatalf("goimports did not add the import:\n%s", out)
	}
	if err := runGoimports(nil); err != nil {
		t.Fatal(err)
	}
}

func wantFiles(t *testing.T, dir string, want map[string]string) {
	names := make([]string, 0, len(want))
	for name := range want {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		if got := read(t, filepath.Join(dir, name)); got != want[name] {
			t.Errorf("%s:\ngot:\n%s\nwant:\n%s", name, got, want[name])
		}
	}
}

func read(t *testing.T, path string) string {
	out, err := os.ReadFile(path) //nolint:gosec // Test-owned path.
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func joinViolations(vs []Violation) string {
	out := make([]string, len(vs))
	for i, v := range vs {
		out[i] = v.String()
	}
	return strings.Join(out, "\n")
}
