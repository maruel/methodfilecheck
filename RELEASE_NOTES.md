# Pending methodfilecheck release notes

- Building the plugin requires Go 1.27.3 and golang.org/x/tools v0.52.0.
- A constructor declared in another file than its type is reported when the
  type has methods, and `methodfilecheck -fix` moves it below the type. Expect
  new findings; run `methodfilecheck -fix ./...` to resolve them.
- `const` and `var` declarations of type `T`, conversions `T(x)` and composite
  literals `T{...}` included, and functions whose first result is `[]T` or
  `[N]T` may sit between type `T` and its methods.
- Methods and constructors of a package type declared in a `_test.go` file are
  no longer told to move into the production file; the methods must stay
  contiguous in their test file.
- `methodfilecheck -fix` copies the import specs that moved code uses into the
  destination file and drops them from the source file once unused: aliased
  imports, unaliased imports whose package name matches the one goimports
  assumes from the path, and the embed import of a moved `//go:embed`
  variable. A source embed import left with directives but no use of its name
  becomes `_ "embed"`. Other unaliased, dot and cgo imports still need goimports, as do
  comments on a dropped import spec. A pass writes nothing when one of its
  fixes fails, such as an import name clash. It also converges when
  a method of a type precedes the type declaration while the rest follow it.
