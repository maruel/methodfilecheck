# methodfilecheck

methodfilecheck reports Go methods whose receiver type is declared in another
source file of the same package, and method blocks interleaved with other
declarations. Constructors — free functions named `New*`, `new*`, `Must*` or
`must*` whose first result is `T` or `*T` — and other companions of type `T`
may sit between `T` and its methods.

Every violation comes with a mechanical fix, so the code can be reordered
automatically: moved blocks keep their doc comments and the import specs they
use, aliases included, the source file drops the imports it no longer uses,
edited files are rewritten gofmt clean, and their imports are fixed and grouped
the way goimports does. goimports itself does not need to be installed.

A move to another file takes only methods and constructors. Other declarations
between the methods, such as helpers, tests, types and variables, stay in their
file. A move within a file keeps the declarations between the methods with them.

## Command line

```bash
# Check the module in the current directory.
go install github.com/maruel/methodfilecheck/cmd/methodfilecheck@latest
methodfilecheck ./...

# Reorder the code in place to resolve the violations.
methodfilecheck -fix ./...
```

## golangci-lint

The package ships a [golangci-lint module
plugin](https://golangci-lint.run/docs/plugins/module-plugins/). The checked-in
[plugin config](.custom-gcl.yml) and [linter config](.golangci.yml) are the
current examples. Run `make custom-gcl && ./custom-gcl run ./...` here.

The plugin carries suggested fixes for same-file violations, so
`./custom-gcl run --fix` reorders the code automatically. Cross-file moves are
report-only there; apply them with `methodfilecheck -fix`. Only the command
checks files that import `"C"`: golangci-lint passes cgo's generated copies of
them to the plugin, which skips generated files.

## What it checks

- A method must live in the same file as its receiver type, directly after the
  type declaration and its companions: free functions whose first result is
  `T`, `*T`, `[]T` or `[N]T`, and `const` or `var` declarations of type `T`.
- A constructor of a type that has methods lives in the type's file, before
  the type's first method, so the type, its constructors, and its methods stay
  together. A constructor is a free function whose name is `New`, `new`,
  `Must` or `must` followed by more characters, as in funcorder but unexported
  names included, and whose first result is `T` or `*T`. Factories with other
  names, such as `Clone`, `Open*` or `Load*`, decoders, loaders, and helpers
  that return a `T` may sit in any file.
- All methods of one receiver must form one contiguous block; free helpers and
  constructors may sit inside it, another receiver's methods may not.
- Test-only methods and constructors of a package type stay in their
  `_test.go` file; their methods must be contiguous there.
- A method or constructor that uses cgo's `C`, or that `//export` exports to C,
  needs the preamble of its file and may stay there. Others must join their type,
  into or out of a file that imports `"C"`. If the package also builds without
  cgo, mark its cgo files with `//go:build cgo`; otherwise `-fix` can break those
  builds.
- Files with `//go:build` constraints, and files that their name limits to a
  platform, such as `foo_linux.go`, are only checked against themselves, and
  generated files are skipped. XTest files form their own package group, since
  methods cannot move between them.

## License

Apache 2.0; see the LICENSE file.
