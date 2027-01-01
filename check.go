// Copyright 2026 Marc-Antoine Ruel. All Rights Reserved. Use of this
// source code is governed by the Apache v2 license that can be found in the
// LICENSE file.

// Checks that Go methods are grouped with their owning type.

package methodfilecheck

import (
	"fmt"
	"go/ast"
	"go/build"
	"go/token"
	"io"
	"path/filepath"
	"slices"
	"strings"
)

// Violation is one method placement violation and the move that resolves it.
type Violation struct {
	File    string // absolute path of the misplaced method
	Line    int    // 1-based line of the misplaced method
	Pos     token.Pos
	Message string
	Fix     *Fix
}

// crossFileViolation reports adjacent methods r whose receiver type is
// declared in another file of the same package.
func crossFileViolation(r *run, t *typeDecl, b *block) *Violation {
	fix := &Fix{SrcFile: r.file.path, SrcStart: r.start, SrcEnd: r.end}
	var reason string
	switch {
	case b == nil:
		fix.DstFile, fix.DstLine = t.file.path, t.endLine
		reason = "after " + r.receiver + " declaration and any constructors"
	case r.lastExp == 0:
		fix.DstFile, fix.DstLine = t.file.path, b.lastEnd
		reason = "after last " + r.receiver + " method"
	case b.lastExp != 0:
		fix.DstFile, fix.DstLine = t.file.path, b.lastExp
		reason = "after last exported " + r.receiver + " method"
	default:
		fix.DstFile, fix.DstLine, fix.Above = t.file.path, b.firstDoc, true
		reason = "before " + r.receiver + " methods (exported first)"
	}
	verb := "after"
	if fix.Above {
		verb = "above"
	}
	return &Violation{
		File: r.file.path,
		Line: r.first,
		Pos:  r.fn.Pos(),
		Message: fmt.Sprintf("method %s.%s: move %s %s:%d (%s)", r.receiver,
			r.fn.Name.Name, verb, rel(fix.DstFile), fix.DstLine, reason),
		Fix: fix,
	}
}

// String renders the violation as a diagnostic line with a path relative to
// the working directory when possible.
func (v *Violation) String() string {
	return fmt.Sprintf("%s:%d: %s", rel(v.File), v.Line, v.Message)
}

// file is one parsed source file of a package group.
type file struct {
	fset    *token.FileSet
	path    string // absolute, cleaned
	f       *ast.File
	guarded bool // only some builds include it, by its name or //go:build
	test    bool // a _test.go file
	cgo     bool // imports "C"
}

func newFile(fset *token.FileSet, f *ast.File) *file {
	path := cleanPath(fset.Position(f.Pos()).Filename)
	return &file{
		fset:    fset,
		path:    path,
		f:       f,
		guarded: hasBuildConstraint(path, f),
		test:    strings.HasSuffix(path, "_test.go"),
		cgo:     slices.ContainsFunc(f.Imports, func(imp *ast.ImportSpec) bool { return newImportSpec(imp).Path == "C" }),
	}
}

// needsPreamble reports whether fn depends on the cgo preamble of its file,
// because it uses C or is exported to C, so it cannot move to another file.
//
// TODO: keep -fix from breaking a package that also builds without cgo when its
// cgo files lack //go:build cgo. Keep a method or constructor in place when it
// uses a declaration that only cgo files hold, such as a helper that wraps a C
// call; when it is in a cgo file and a !cgo file declares it too; or when its
// type is in a cgo file and a !cgo file declares that type too. Check all three
// by building with CGO_ENABLED=0 after -fix, then remove the advice to add the
// constraint from the package doc and README.md.
func (f *file) needsPreamble(fn *ast.FuncDecl) bool {
	if !f.cgo {
		return false
	}
	if fn.Doc != nil && slices.ContainsFunc(fn.Doc.List, func(c *ast.Comment) bool { return strings.HasPrefix(c.Text, "//export ") }) {
		return true
	}
	_, ok := usedNames(fn)["C"]
	return ok
}

// run is a sequence of methods with the same receiver in one file.
//
// collectRuns returns maximal runs: other declarations between the methods do
// not split them, except another receiver's methods and the receiver's own type
// declaration. adjacent returns the parts that can move to another file.
type run struct {
	receiver string
	file     *file
	fn       *ast.FuncDecl // first method of the run
	start    int           // first line, doc comment of the first method included
	first    int           // line of the first func declaration
	end      int           // end line of the last method
	lastExp  int           // end line of the last exported method, 0 if none
}

func newRun(src *file, receiver string, fn *ast.FuncDecl) *run {
	r := &run{receiver: receiver, file: src, fn: fn, start: docStart(src.fset, fn), first: src.fset.Position(fn.Pos()).Line}
	r.extend(fn)
	return r
}

// extend makes fn the last method of the run.
func (r *run) extend(fn *ast.FuncDecl) {
	r.end = r.file.fset.Position(fn.End()).Line
	if fn.Name.IsExported() {
		r.lastExp = r.end
	}
}

// adjacent returns the groups of adjacent methods of the run that can move to
// another file. Methods that need the cgo preamble of their file and the
// declarations between the methods stay behind, and split the run.
func (r *run) adjacent() []*run {
	var parts []*run
	var current *run
	for _, decl := range r.file.f.Decls {
		if line := r.file.fset.Position(decl.Pos()).Line; line < r.first || line > r.end {
			continue
		}
		fn, ok := decl.(*ast.FuncDecl)
		switch {
		case !ok || fn.Recv == nil || r.file.needsPreamble(fn):
			current = nil
		case current == nil:
			current = newRun(r.file, r.receiver, fn)
			parts = append(parts, current)
		default:
			current.extend(fn)
		}
	}
	return parts
}

// typeDecl is a declared type with the companions that directly follow it.
type typeDecl struct {
	file    *file
	line    int // line of the type spec
	endLine int // end line of the type and its directly following companions
}

// block summarizes a receiver's methods within one file, enough to pick a
// funcorder-safe insertion point (exported methods must precede unexported
// ones).
type block struct {
	firstDoc int // first line of the first method, doc comment included
	lastEnd  int // end line of the last method
	lastExp  int // end line of the last exported method, 0 if none
}

// checkGroup reports violations for one package group. All files must belong
// to the same package: methods of the external test package never move to the
// outer package's files, so callers must not mix them.
func checkGroup(files []*file) []Violation {
	types := map[string]*typeDecl{}
	runsByFile := map[*file][]*run{}
	var runs []*run
	for _, src := range files {
		collectTypes(src, types)
	}
	methods := map[string]struct{}{}
	for _, src := range files {
		rs := collectRuns(src, types)
		runsByFile[src] = rs
		runs = append(runs, rs...)
		for _, r := range rs {
			// Test-only methods do not tie the package's constructors to the type.
			if t := types[r.receiver]; !r.file.test || t != nil && t.file.test {
				methods[r.receiver] = struct{}{}
			}
		}
	}
	blocks := map[string]*block{}
	for _, r := range runs {
		key := r.receiver + "\x00" + r.file.path
		b := blocks[key]
		if b == nil {
			b = &block{firstDoc: r.start}
		}
		b.lastEnd = r.end // The runs of a file are in source order.
		if r.lastExp > b.lastExp {
			b.lastExp = r.lastExp
		}
		blocks[key] = b
	}
	var vs []Violation
	for _, src := range files {
		firstRun := map[string]*run{}
		for _, r := range runsByFile[src] {
			if firstRun[r.receiver] == nil {
				firstRun[r.receiver] = r
			}
		}
		vs = append(vs, checkAdjacency(src, types, firstRun)...)
		vs = append(vs, checkConstructors(src, types, firstRun, methods)...)
		vs = append(vs, checkInterleaved(src, types, runsByFile[src])...)
	}
	for _, r := range runs {
		if t := types[r.receiver]; movable(r.file, t) {
			for _, part := range r.adjacent() {
				vs = append(vs, *crossFileViolation(part, t, blocks[r.receiver+"\x00"+t.file.path]))
			}
		}
	}
	return vs
}

// movable reports whether a declaration in src belonging to type t declared in
// another file must move to t's file. Files with build constraints are only
// checked against themselves, and test-only code stays in its _test.go file.
func movable(src *file, t *typeDecl) bool {
	return t != nil && t.file != src && !t.file.guarded && !src.guarded && (!src.test || t.file.test)
}

// checkAdjacency reports each receiver whose first method in src does not
// directly follow the type declaration and its companions, and fixes it by
// moving the receiver's first run right below the type's companions.
func checkAdjacency(src *file, types map[string]*typeDecl, firstRun map[string]*run) []Violation {
	typeIndexes := map[string]int{}
	for i, decl := range src.f.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.TYPE {
			continue
		}
		for _, spec := range gen.Specs {
			t := spec.(*ast.TypeSpec) //nolint:forcetypeassert // A type declaration contains only type specs.
			typeIndexes[t.Name.Name] = i
		}
	}
	var vs []Violation
	seen := map[string]struct{}{}
	for i, decl := range src.f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv == nil || len(fn.Recv.List) == 0 {
			continue
		}
		receiver := receiverTypeName(fn.Recv.List[0].Type)
		if receiver == "" {
			continue
		}
		if _, ok := seen[receiver]; ok {
			continue
		}
		seen[receiver] = struct{}{}
		typeIndex, ok := typeIndexes[receiver]
		if !ok || i > typeIndex && onlyCompanions(src.f.Decls[typeIndex+1:i], receiver) {
			continue
		}
		t, r := types[receiver], firstRun[receiver]
		vs = append(vs, Violation{
			File: src.path,
			Line: src.fset.Position(fn.Pos()).Line,
			Pos:  fn.Pos(),
			Message: fmt.Sprintf("method %s.%s: type declared at line %d is separated from its first method; keep the type, its constructors, and its complete method block together",
				receiver, fn.Name.Name, t.line),
			Fix: &Fix{
				SrcFile:  r.file.path,
				SrcStart: r.start,
				SrcEnd:   r.end,
				DstFile:  t.file.path,
				DstLine:  t.endLine,
			},
		})
	}
	return vs
}

// checkConstructors reports each constructor of a type with methods that sits
// in another file than the type, or after the type's first method in the
// type's file, and fixes it by moving it directly below the type declaration
// and its leading companions. Constructors keep their doc comment and stay
// ahead of the methods, the way funcorder orders them, so fixing stays
// compatible with funcorder-enabled projects. methods holds the receivers that
// have methods in the package group, test-only methods excluded.
//
// TODO: a constructor above its type in the type's file is accepted however
// far it sits from the type, because only constructors after the type's first
// method are reported. A probe with NewFoo, unrelated declarations, then type
// Foo and its methods reports nothing, which contradicts keeping a type, its
// constructors and its methods together; the behavior predates the
// cross-file constructor rule. Report such a constructor and move it below
// the type's leading companions, then sweep the consumer repositories for the
// new findings.
func checkConstructors(src *file, types map[string]*typeDecl, firstRun map[string]*run, methods map[string]struct{}) []Violation {
	var vs []Violation
	for _, d := range src.f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Recv != nil {
			continue
		}
		name := constructedType(fn)
		if name == "" {
			continue
		}
		t, ok := types[name]
		if !ok {
			continue
		}
		line := src.fset.Position(fn.Pos()).Line
		if t.file == src {
			// A constructor among the type's leading companions is in place even
			// when a method sits above the type: checkAdjacency moves that one.
			if r := firstRun[name]; r == nil || line < r.first || t.line <= line && line <= t.endLine {
				continue
			}
		} else if _, ok := methods[name]; !ok || !movable(src, t) || src.needsPreamble(fn) {
			continue
		}
		vs = append(vs, Violation{
			File: src.path,
			Line: line,
			Pos:  fn.Pos(),
			Message: fmt.Sprintf("constructor %s for %s: move after %s:%d (before %s methods)",
				fn.Name.Name, name, rel(t.file.path), t.endLine, name),
			Fix: &Fix{
				SrcFile:  src.path,
				SrcStart: docStart(src.fset, fn),
				SrcEnd:   src.fset.Position(fn.End()).Line,
				DstFile:  t.file.path,
				DstLine:  t.endLine,
			},
		})
	}
	return vs
}

// docStart returns the first line of the function declaration, doc comment
// included.
func docStart(fset *token.FileSet, fn *ast.FuncDecl) int {
	if fn.Doc != nil {
		return fset.Position(fn.Doc.Pos()).Line
	}
	return fset.Position(fn.Pos()).Line
}

// checkInterleaved reports each receiver run that reopens after another
// receiver's methods in the same file, and fixes it by moving the reopening
// run next to the previous run of the same receiver. A run reopening after
// the receiver's own type declaration is left to checkAdjacency, which moves
// the earlier run below the type.
func checkInterleaved(src *file, types map[string]*typeDecl, runs []*run) []Violation {
	prev := map[string]*run{}
	var vs []Violation
	for _, r := range runs {
		p := prev[r.receiver]
		prev[r.receiver] = r
		if p == nil {
			continue
		}
		if t := types[r.receiver]; t != nil && t.file == src && p.end < t.line && t.line < r.first {
			continue
		}
		fix := &Fix{SrcFile: r.file.path, SrcStart: r.start, SrcEnd: r.end, DstFile: p.file.path}
		switch {
		case r.lastExp == 0:
			fix.DstLine = p.end
		case p.lastExp != 0:
			fix.DstLine = p.lastExp
		default:
			fix.DstLine, fix.Above = p.start, true
		}
		verb := "after"
		if fix.Above {
			verb = "above"
		}
		vs = append(vs, Violation{
			File: src.path,
			Line: r.first,
			Pos:  r.fn.Pos(),
			Message: fmt.Sprintf("method %s.%s: move %s %s:%d to keep %s methods contiguous",
				r.receiver, r.fn.Name.Name, verb, rel(fix.DstFile), fix.DstLine, r.receiver),
			Fix: fix,
		})
	}
	return vs
}

// collectTypes records each type declared in src, along with the companions
// that directly follow it.
func collectTypes(src *file, types map[string]*typeDecl) {
	for i, decl := range src.f.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.TYPE {
			continue
		}
		for _, spec := range gen.Specs {
			ts := spec.(*ast.TypeSpec) //nolint:forcetypeassert // A type declaration contains only type specs.
			if _, ok := types[ts.Name.Name]; ok {
				continue
			}
			end := src.fset.Position(gen.End()).Line // covers the closing paren of a grouped decl
			for _, next := range src.f.Decls[i+1:] {
				if companionType(next) != ts.Name.Name {
					break
				}
				end = src.fset.Position(next.End()).Line
			}
			types[ts.Name.Name] = &typeDecl{file: src, line: src.fset.Position(ts.Pos()).Line, endLine: end}
		}
	}
}

// collectRuns splits the methods of src into maximal same-receiver runs.
func collectRuns(src *file, types map[string]*typeDecl) []*run {
	var runs []*run
	var current *run
	for _, decl := range src.f.Decls {
		if current != nil && declaresType(src, decl, types[current.receiver]) {
			current = nil
			continue
		}
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv == nil || len(fn.Recv.List) == 0 {
			continue
		}
		receiver := receiverTypeName(fn.Recv.List[0].Type)
		if receiver == "" {
			continue
		}
		if current == nil || current.receiver != receiver {
			current = newRun(src, receiver, fn)
			runs = append(runs, current)
			continue
		}
		current.extend(fn)
	}
	return runs
}

// declaresType reports whether decl in src is the declaration of t.
func declaresType(src *file, decl ast.Decl, t *typeDecl) bool {
	gen, ok := decl.(*ast.GenDecl)
	return ok && gen.Tok == token.TYPE && t != nil && t.file == src &&
		src.fset.Position(gen.Pos()).Line <= t.line && t.line <= src.fset.Position(gen.End()).Line
}

// onlyCompanions reports whether every decl is a companion of type name.
func onlyCompanions(decls []ast.Decl, name string) bool {
	for _, d := range decls {
		if companionType(d) != name {
			return false
		}
	}
	return true
}

// companionType returns T when decl may sit between type T and its methods:
// a free function whose first result is T, *T, []T or [N]T, or a const or var
// declaration whose specs all have type T. A const spec without type and value
// repeats the previous spec. It returns "" otherwise.
func companionType(decl ast.Decl) string {
	gen, ok := decl.(*ast.GenDecl)
	if !ok {
		return resultName(decl, elemTypeName)
	}
	if gen.Tok != token.CONST && gen.Tok != token.VAR {
		return ""
	}
	name := ""
	for _, spec := range gen.Specs {
		vs := spec.(*ast.ValueSpec) //nolint:forcetypeassert // A const or var declaration contains only value specs.
		if gen.Tok == token.CONST && vs.Type == nil && len(vs.Values) == 0 && name != "" {
			continue
		}
		n := valueSpecType(vs)
		if n == "" || name != "" && n != name {
			return ""
		}
		name = n
	}
	return name
}

// valueSpecType returns T when the const or var spec declares type T or
// every value is a conversion T(x) or a composite literal T{...}, and ""
// otherwise. A call of a function cannot pass for a conversion: a function
// and a type of the package never share a name.
func valueSpecType(vs *ast.ValueSpec) string {
	if vs.Type != nil {
		return receiverTypeName(vs.Type)
	}
	name := ""
	for _, v := range vs.Values {
		n := ""
		switch v := v.(type) {
		case *ast.CallExpr:
			if id, ok := v.Fun.(*ast.Ident); ok && len(v.Args) == 1 {
				n = id.Name
			}
		case *ast.CompositeLit:
			if v.Type != nil {
				n = receiverTypeName(v.Type)
			}
		}
		if n == "" || name != "" && n != name {
			return ""
		}
		name = n
	}
	return name
}

// constructedType returns T when fn is a constructor of T, and "" otherwise.
// A constructor is a free function whose name starts with New, new, Must or
// must followed by more characters and whose first result is T or *T. This is
// funcorder's rule, unexported names included. A free function of another
// name that returns T is no constructor, so it may sit in any file; it may
// still sit between T and its methods as a companion.
//
// TODO: factories with domain names, such as Clone, Open*, Load* or
// Discover*, are not checked. The previous rule took every free function
// whose first result is T or *T for a constructor, and flagged such
// factories in consumer repositories along with codec decoders beside their
// encoders, file loaders and helpers that return a value of the type.
// Follow-up: an opt-in way to mark a domain-named factory as a constructor,
// such as a directive comment on the function.
func constructedType(fn *ast.FuncDecl) string {
	for _, prefix := range []string{"New", "new", "Must", "must"} {
		if len(fn.Name.Name) > len(prefix) && strings.HasPrefix(fn.Name.Name, prefix) {
			return resultName(fn, receiverTypeName)
		}
	}
	return ""
}

// resultName returns the type name that nameOf finds in the first result of
// the free function decl. It returns "" when decl is not a free function with
// results, or the name is one of its type parameters.
func resultName(decl ast.Decl, nameOf func(ast.Expr) string) string {
	fn, ok := decl.(*ast.FuncDecl)
	if !ok || fn.Recv != nil || fn.Type.Results == nil || len(fn.Type.Results.List) == 0 {
		return ""
	}
	name := nameOf(fn.Type.Results.List[0].Type)
	if fn.Type.TypeParams != nil {
		for _, field := range fn.Type.TypeParams.List {
			for _, id := range field.Names {
				if id.Name == name {
					return ""
				}
			}
		}
	}
	return name
}

// hasBuildConstraint reports whether the file f at path has a //go:build
// constraint or a name that limits it to a platform, such as foo_linux.go.
func hasBuildConstraint(path string, f *ast.File) bool {
	// A name that limits a file to a platform never matches the platform "none".
	// The fixed contents leave only the name to decide.
	ctxt := build.Context{
		GOOS:   "none",
		GOARCH: "none",
		OpenFile: func(string) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader("package p\n")), nil
		},
	}
	if ok, _ := ctxt.MatchFile(filepath.Split(path)); !ok { // Reading the fixed contents cannot fail.
		return true
	}
	for _, group := range f.Comments {
		for _, comment := range group.List {
			if strings.HasPrefix(comment.Text, "//go:build") {
				return true
			}
		}
	}
	return false
}

// elemTypeName returns T for T or *T, as is or as slice or array elements, and
// "" for other types.
func elemTypeName(expr ast.Expr) string {
	if a, ok := expr.(*ast.ArrayType); ok {
		return elemTypeName(a.Elt)
	}
	return receiverTypeName(expr)
}

func receiverTypeName(expr ast.Expr) string {
	switch expr := expr.(type) {
	case *ast.Ident:
		return expr.Name
	case *ast.ParenExpr:
		return receiverTypeName(expr.X)
	case *ast.StarExpr:
		return receiverTypeName(expr.X)
	case *ast.IndexExpr:
		return receiverTypeName(expr.X)
	case *ast.IndexListExpr:
		return receiverTypeName(expr.X)
	default:
		return ""
	}
}

func cleanPath(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return filepath.Clean(path)
	}
	return abs
}

// rel renders path relative to the working directory when it is a subpath,
// leaving it absolute otherwise.
func rel(path string) string {
	wd, err := filepath.Abs(".")
	if err != nil {
		return path
	}
	r, err := filepath.Rel(wd, path)
	if err != nil || strings.HasPrefix(r, ".."+string(filepath.Separator)) || r == ".." {
		return path
	}
	return r
}
