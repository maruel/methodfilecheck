# Pending methodfilecheck release notes

- The constructor rule is narrower. A constructor is now a free function named
  `New*`, `new*`, `Must*` or `must*` (more characters after the prefix) whose
  first result is `T` or `*T`. Other functions that return `T`, such as codec
  decoders, file loaders, `Clone` or `Open*` factories and helpers, are no
  longer reported in another file or after `T`'s methods. They may still sit
  between `T` and its methods. Upgrade: remove the `//nolint:methodfilecheck`
  directives that only covered such functions; `nolintlint` reports them as
  unused. Functions moved beside their type to satisfy the previous rule may
  move back.
- `methodfilecheck` and `methodfilecheck -fix` honor nolint directives that
  cover methodfilecheck (`//nolint:methodfilecheck // reason`, a bare
  `//nolint`, `//nolint:all`) like golangci-lint: the command no longer reports
  the declaration a directive annotates. No fix, standalone or through
  `golangci-lint run --fix`, moves a covered declaration any more. A violation
  whose fix would carry one along, such as a run of methods holding it, is
  reported without a fix; `-fix` leaves it in place, lists it and exits with
  an error. A stuck `-fix` now prints the violations it leaves.
