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
