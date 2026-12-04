# Pending methodfilecheck release notes

- `ListPackages` now reads only stdout from `go list -json`, keeping stderr progress lines such as `go: downloading ...` from breaking JSON decoding on a cold module cache.
