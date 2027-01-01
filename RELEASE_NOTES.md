# Pending methodfilecheck release notes

- Building now requires Go 1.27.5 or later.
- `Check` and `FixPackage` take a `*Package`. Pass `&pkgs[i]` for the packages
  that `ListPackages` returns.
- `-fix` moves only methods and constructors to another file. Before, it also
  moved every declaration between two methods of the receiver, such as helpers,
  tests, types and `//go:embed` variables. Each group of adjacent methods in
  the wrong file is now its own violation, so a file can report more of them.
- The command ignores `nolint` directives: it reports the declarations they
  annotate, and `-fix` moves them. golangci-lint still applies them to what the
  plugin reports.
- Methods with a parenthesized receiver type, such as `func (f (*Foo)) A()`, are
  now checked.
- Methods and constructors split from their type between a file that imports
  `"C"` and one that does not are now checked and moved by the command, except
  those that use `C` or carry an `//export` directive. If a package also
  builds without cgo, add `//go:build cgo` to its cgo files before you run
  `-fix`; otherwise a move can break those builds.
- `-fix` and `FixPackage` have goimports built in and no longer look for it in
  `PATH`. Without an installed goimports, the edited files now also get their
  imports grouped and the missing ones added.
- `Fix.Contents` keeps the source file's imports that only the moved code used.
  Run `imports.Process` from `golang.org/x/tools/imports` on the result to drop
  them, as `FixPackage` does.
- When `-fix` stops because moved code uses an import name that the destination
  declares for another path, run it again: the first run drops the import if it
  is no longer used. If the error persists, resolve the clash by hand.
- `-fix` keeps the package that moved code imports without an alias when its name
  differs from its path, such as package `api` at `example.com/apiv2`, and
  gives that import an explicit name. goimports could pick another package
  named `api`.
- The command runs about twice as fast. It no longer resolves the imports of the
  packages it lists, so a missing dependency no longer stops it.
- Files that their name limits to a platform, such as `foo_linux.go`, are only
  checked against themselves, like files with a `//go:build` constraint. Before,
  `-fix` moved their methods to other files, which broke the other platforms.
