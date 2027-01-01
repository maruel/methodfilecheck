# Pending methodfilecheck release notes

- Building now requires Go 1.27.5 or later.
- `Check` and `FixPackage` take a `*Package`. Pass `&pkgs[i]` for the packages
  that `ListPackages` returns.
- `-fix` moves only methods and constructors to another file. Before, it also
  moved every declaration between two methods of the receiver, such as helpers,
  tests, types and `//go:embed` variables. Each group of adjacent methods in
  the wrong file is now its own violation, so a file can report more of them.
- A `//nolint:methodfilecheck` on the first method in the wrong file no longer
  covers the methods that follow another declaration. Add a directive to the
  first method of each group that must stay, or let `-fix` move the group.
- Methods with a parenthesized receiver type, such as `func (f (*Foo)) A()`, are
  now checked.
