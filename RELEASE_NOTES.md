# Pending methodfilecheck release notes

- Building now requires Go 1.27.5 or later.
- `Check` and `FixPackage` take a `*Package`. Pass `&pkgs[i]` for the packages
  that `ListPackages` returns.
