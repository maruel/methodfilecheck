// Copyright 2026 Marc-Antoine Ruel. All Rights Reserved. Use of this
// source code is governed by the Apache v2 license that can be found in the
// LICENSE file.

// Automatic fixes for misplaced Go methods.

package methodfilecheck

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/tools/go/ast/astutil"
	"golang.org/x/tools/imports"
)

// maxFixPasses bounds the fix loop. Each pass applies every fix whose files do
// not collide with another applied fix, so a file needs about one pass per
// group of adjacent methods that leaves or enters it, far below this bound.
const maxFixPasses = 1024

// FixPackage reorders the package files on disk until [Check] reports no violation.
// It returns the violations that remain when it cannot make progress. Each
// moved block keeps its doc comment and the edited files are rewritten gofmt
// clean. The destination gets the import specs that the moved code uses. An
// unaliased import gets an explicit name when its package name differs from the
// one goimports assumes from the import path. On every return path, FixPackage
// then fixes and groups the imports of the edited files the way the goimports
// command does, which drops those the source no longer uses. A pass computes all
// its edits before writing any, so an edit that fails leaves the files of its
// pass untouched. An edit fails when the moved code uses an import name that the
// destination declares for another path, even if only code that an earlier pass
// moved away used that import. Since the import is then dropped, a second call
// succeeds.
func FixPackage(pkg *Package) (vs []Violation, err error) {
	var touched []string
	names := packageNames{dir: pkg.Dir}
	defer func() {
		err = errors.Join(err, fixImports(touched))
	}()
	seen := map[string]struct{}{}
	for range maxFixPasses {
		if vs, err = Check(pkg); err != nil {
			return nil, err
		}
		if len(vs) == 0 {
			return nil, nil
		}
		state, err := hashPackage(pkg)
		if err != nil {
			return vs, err
		}
		if _, ok := seen[state]; ok {
			return vs, errors.New("fixes cycle without converging; resolve the remaining violations by hand")
		}
		seen[state] = struct{}{}
		// Apply every fix whose files no other applied fix touches this pass;
		// line numbers of untouched files stay valid.
		edits := map[string][]byte{}
		for i := range vs {
			fix := vs[i].Fix
			if _, ok := edits[fix.SrcFile]; ok {
				continue
			}
			if _, ok := edits[fix.DstFile]; ok {
				continue
			}
			contents, err := fix.contents(&names)
			if err != nil {
				return vs, err
			}
			maps.Copy(edits, contents)
		}
		for p, content := range edits {
			// The file exists, so it keeps its mode.
			if err := os.WriteFile(p, content, 0o600); err != nil {
				return vs, err
			}
			if !slices.Contains(touched, p) {
				touched = append(touched, p)
			}
		}
	}
	if vs, err = Check(pkg); err != nil {
		return nil, err
	}
	return vs, fmt.Errorf("did not converge after %d fix passes", maxFixPasses)
}

// hashPackage summarizes the package source files so repeated states, e.g.
// two methods of one grouped type decl fighting over the same insertion
// point, can be detected.
func hashPackage(pkg *Package) (string, error) {
	h := sha256.New()
	for _, name := range slices.Concat(pkg.GoFiles, pkg.CgoFiles, pkg.TestGoFiles, pkg.XTestGoFiles) {
		src, err := os.ReadFile(filepath.Join(pkg.Dir, name)) //nolint:gosec // The user names the packages to read.
		if err != nil {
			return "", err
		}
		fmt.Fprintf(h, "%s\x00%d\x00", name, len(src)) //nolint:errcheck // writes to a hash
		h.Write(src)
	}
	return string(h.Sum(nil)), nil
}

// Fix moves a block of lines to make the code pass the check.
type Fix struct {
	SrcFile          string // absolute path of the file holding the block
	SrcStart, SrcEnd int    // 1-based inclusive line range to move, doc comment included
	DstFile          string // absolute path of the destination file
	DstLine          int    // 1-based anchor line in DstFile, doc comment included when Above
	Above            bool   // insert above DstLine instead of below
}

// LineEdit describes a same-file fix in original file coordinates: the lines
// [start, end] are replaced by replacement, which relocates the misplaced
// block, blank line padding included, to its destination. ok is false for
// two-file fixes, which golangci-lint's fixer cannot apply, and when the fix
// is stale.
func (fix *Fix) LineEdit() (start, end int, replacement []string, ok bool) {
	if fix.SrcFile != fix.DstFile {
		return 0, 0, nil, false
	}
	lines, err := readLines(fix.SrcFile)
	if err != nil || fix.SrcStart < 1 || fix.SrcStart > fix.SrcEnd || fix.SrcEnd > len(lines) {
		return 0, 0, nil, false
	}
	block := slices.Clone(lines[fix.SrcStart-1 : fix.SrcEnd])
	orig := insertIndex(fix, len(lines))
	shift := min(max(orig, fix.SrcStart-1), fix.SrcEnd) - (fix.SrcStart - 1)
	idx := orig - shift
	rest := slices.Delete(slices.Clone(lines), fix.SrcStart-1, fix.SrcEnd)
	padded := paddedBlock(rest, idx, block)
	switch {
	case idx == fix.SrcStart-1:
		return 0, 0, nil, false // already in place
	case idx < fix.SrcStart-1: // the block moves up
		start, end = idx+1, fix.SrcEnd
		replacement = append(slices.Clone(padded), lines[idx:fix.SrcStart-1]...)
	default: // the block moves down
		start, end = fix.SrcStart, orig
		replacement = append(slices.Clone(lines[fix.SrcEnd:orig]), padded...)
	}
	return start, end, replacement, true
}

// Contents returns the gofmt-clean replacement contents for the files the fix
// touches, keyed by absolute path. The files on disk are left untouched. The
// source keeps the imports that only the moved code used; [FixPackage] drops them.
func (fix *Fix) Contents() (map[string][]byte, error) {
	return fix.contents(&packageNames{dir: filepath.Dir(fix.SrcFile)})
}

func (fix *Fix) contents(names *packageNames) (map[string][]byte, error) {
	srcLines, err := readLines(fix.SrcFile)
	if err != nil {
		return nil, err
	}
	if fix.SrcStart < 1 || fix.SrcStart > fix.SrcEnd || fix.SrcEnd > len(srcLines) {
		return nil, fmt.Errorf("%s: invalid block to move: lines %d-%d of %d", fix.SrcFile, fix.SrcStart, fix.SrcEnd, len(srcLines))
	}
	block := slices.Clone(srcLines[fix.SrcStart-1 : fix.SrcEnd])
	if fix.SrcFile == fix.DstFile {
		idx := insertIndex(fix, len(srcLines))
		// Adjust the insertion point for the lines removed below.
		shift := min(max(idx, fix.SrcStart-1), fix.SrcEnd) - (fix.SrcStart - 1)
		rest := slices.Delete(slices.Clone(srcLines), fix.SrcStart-1, fix.SrcEnd)
		content, err := formatLines(fix.DstFile, insertBlock(rest, idx-shift, block))
		if err != nil {
			return nil, err
		}
		return map[string][]byte{fix.DstFile: content}, nil
	}
	dstLines, err := readLines(fix.DstFile)
	if err != nil {
		return nil, err
	}
	idx := insertIndex(fix, len(dstLines))
	dst, err := formatLines(fix.DstFile, insertBlock(dstLines, idx, block))
	if err != nil {
		return nil, err
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, fix.SrcFile, strings.Join(srcLines, "\n")+"\n", parser.ParseComments)
	if err != nil {
		return nil, err
	}
	if err := names.nameImports(f); err != nil {
		return nil, err
	}
	moved := slices.DeleteFunc(slices.Clone(f.Decls), func(d ast.Decl) bool {
		return fset.Position(d.Pos()).Line < fix.SrcStart || fset.Position(d.End()).Line > fix.SrcEnd
	})
	specs := importsNamed(f, usedNames(moved...))
	if dst, err = names.addImports(fix.DstFile, dst, specs); err != nil {
		return nil, err
	}
	src, err := formatLines(fix.SrcFile, slices.Delete(slices.Clone(srcLines), fix.SrcStart-1, fix.SrcEnd))
	if err != nil {
		return nil, err
	}
	return map[string][]byte{fix.DstFile: dst, fix.SrcFile: src}, nil
}

// importSpec is an import of a file. Name is the alias, "" when the import
// has none.
type importSpec struct {
	Name string
	Path string
}

func newImportSpec(imp *ast.ImportSpec) importSpec {
	// The parser rejects an import path that does not unquote.
	p, _ := strconv.Unquote(imp.Path.Value)
	s := importSpec{Path: p}
	if imp.Name != nil {
		s.Name = imp.Name.Name
	}
	return s
}

// localName returns the name the import declares in the file: its alias, or
// the package name assumed from the import path the way goimports assumes
// it.
func (s *importSpec) localName() string {
	if s.Name != "" {
		return s.Name
	}
	base := path.Base(s.Path)
	if len(base) > 1 && base[0] == 'v' && strings.Trim(base[1:], "0123456789") == "" && strings.Contains(s.Path, "/") {
		base = path.Base(path.Dir(s.Path))
	}
	base = strings.TrimPrefix(base, "go-")
	if i := strings.IndexFunc(base, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' }); i >= 0 {
		base = base[:i]
	}
	return base
}

// usedNames returns the package names that the declarations reference.
func usedNames(decls ...ast.Decl) map[string]struct{} {
	used := map[string]struct{}{}
	for _, d := range decls {
		ast.Inspect(d, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok {
				// The parser resolves identifiers declared in the file and leaves
				// package names unresolved. go/types' Info.Uses would replace the
				// deprecated Obj but needs the whole package type-checked.
				if id, ok := sel.X.(*ast.Ident); ok && id.Obj == nil {
					used[id.Name] = struct{}{}
				}
			}
			return true
		})
	}
	return used
}

// packageNames resolves import paths to package names, as seen from dir.
type packageNames struct {
	dir   string
	names map[string]string // by import path, "" when the package is not found
}

// nameImports gives an explicit name to the unaliased imports of f whose
// package name differs from the assumed one, such as package api at
// example.com/apiv2, so that the name can be matched with the code that uses it.
// It only runs go list when f uses a name that no import declares while another
// import looks unused.
//
// TODO: resolve an import whose assumed name f uses for something else, such as
// a variable apiv2 of another file. The import does not look unused then, so -fix
// can leave a file that does not compile. Load the names of all unaliased
// imports when f uses a name that neither an import nor the package declares;
// testing only the former would run go list for every use of a package variable.
func (p *packageNames) nameImports(f *ast.File) error {
	missing := usedNames(f.Decls...)
	var unused []*ast.ImportSpec
	for _, imp := range f.Imports {
		s := newImportSpec(imp)
		if _, ok := missing[s.localName()]; ok {
			delete(missing, s.localName())
		} else if s.Name == "" && s.Path != "C" {
			unused = append(unused, imp)
		}
	}
	if len(missing) == 0 || len(unused) == 0 {
		return nil
	}
	var unknown []string
	for _, imp := range unused {
		s := newImportSpec(imp)
		if _, ok := p.names[s.Path]; !ok {
			unknown = append(unknown, s.Path)
		}
	}
	if err := p.load(unknown); err != nil {
		return err
	}
	for _, imp := range unused {
		name := p.names[newImportSpec(imp).Path]
		if _, ok := missing[name]; ok {
			// The position keeps the comments and groups of the imports in place.
			imp.Name = &ast.Ident{Name: name, NamePos: imp.Pos()}
		}
	}
	return nil
}

// addImports adds the import specs missing from the file contents src and
// returns the result gofmt clean. It fails when the file already declares one
// of their names for another import path.
//
// TODO: when a name clashes, remove the existing import if the file did not use
// it before the move, so that FixPackage no longer stops and needs a second
// call. Keeping both imports does not compile. Then remove that case from the
// FixPackage doc.
func (p *packageNames) addImports(name string, src []byte, specs []importSpec) ([]byte, error) {
	if len(specs) == 0 {
		return src, nil
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.ParseComments)
	if err != nil {
		return nil, err
	}
	if err := p.nameImports(f); err != nil {
		return nil, err
	}
	for _, s := range specs {
		if present, err := hasImport(f, s); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		} else if !present {
			astutil.AddNamedImport(fset, f, s.Name, s.Path)
		}
	}
	var buf bytes.Buffer
	if err := format.Node(&buf, fset, f); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (p *packageNames) load(paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	if p.names == nil {
		p.names = map[string]string{}
	}
	out, err := goList(p.dir, append([]string{"-e", "-find", "-f", "{{.ImportPath}} {{.Name}}", "--"}, paths...))
	if err != nil {
		return err
	}
	for line := range strings.Lines(string(out)) {
		importPath, name, _ := strings.Cut(strings.TrimSpace(line), " ")
		p.names[importPath] = name
	}
	return nil
}

// importsNamed returns the import specs of f that declare one of names.
func importsNamed(f *ast.File, names map[string]struct{}) []importSpec {
	var specs []importSpec
	for _, imp := range f.Imports {
		s := newImportSpec(imp)
		if _, ok := names[s.localName()]; ok {
			specs = append(specs, s)
		}
	}
	return specs
}

// hasImport reports whether f declares the name of s for its path. It fails
// when f declares the name for another path.
func hasImport(f *ast.File, s importSpec) (bool, error) {
	for _, imp := range f.Imports {
		have := newImportSpec(imp)
		if have.localName() == s.localName() {
			if have.Path != s.Path {
				return false, fmt.Errorf("moved code uses %s from %q, the file imports it from %q", s.localName(), s.Path, have.Path)
			}
			return true, nil
		}
	}
	return false, nil
}

// formatLines validates that the edited lines still parse and returns the file
// contents gofmt clean.
func formatLines(name string, lines []string) ([]byte, error) {
	formatted, err := format.Source([]byte(strings.Join(lines, "\n") + "\n"))
	if err != nil {
		return nil, fmt.Errorf("format %s after edit: %w", name, err)
	}
	return formatted, nil
}

// insertIndex returns the 0-based index in lines before which the block must
// be inserted. Above inserts before the anchor line, below after it.
func insertIndex(fix *Fix, size int) int {
	idx := fix.DstLine
	if fix.Above {
		idx = fix.DstLine - 1
	}
	return min(max(idx, 0), size)
}

// paddedBlock adds blank lines around block so it stays separated from the
// lines before and after its insertion point idx.
func paddedBlock(lines []string, idx int, block []string) []string {
	if idx > 0 && lines[idx-1] != "" {
		block = append([]string{""}, block...)
	}
	if idx < len(lines) && lines[idx] != "" {
		block = append(block, "")
	}
	return block
}

// insertBlock splices block into lines at idx, adding blank lines so the
// block stays separated from the surrounding declarations.
func insertBlock(lines []string, idx int, block []string) []string {
	return slices.Insert(lines, idx, paddedBlock(lines, idx, block)...)
}

func readLines(name string) ([]string, error) {
	src, err := os.ReadFile(name) //nolint:gosec // The user names the packages to read.
	if err != nil {
		return nil, err
	}
	lines := bytes.Split(bytes.TrimSuffix(src, []byte("\n")), []byte("\n"))
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = string(l)
	}
	return out, nil
}

// fixImports rewrites each file with its imports fixed and grouped the way the
// goimports command does.
func fixImports(paths []string) error {
	var errs []error
	for _, p := range paths {
		content, err := imports.Process(p, nil, nil)
		if err == nil {
			// The file exists, so it keeps its mode.
			err = os.WriteFile(p, content, 0o600)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("fix imports: %w", err))
		}
	}
	return errors.Join(errs...)
}
