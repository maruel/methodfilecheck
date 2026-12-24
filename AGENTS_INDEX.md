# File index

Generated from first-line comments by `scripts/update_agents_file_index.py`. Do not edit below the heading.

- `.custom-gcl.yml`: Build the golangci-lint binary with the shared project linters.
- `.github/workflows/ci.yml`: Run tests and linters on pushes, pull requests, and automation requests.
- `.github/workflows/release-start.yml`: Publish the Go module through the shared maruel/release workflow after push CI.
- `.golangci.yml`: Static analysis and formatting rules for the Go code.
- `AGENTS.md`: methodfilecheck
- `Makefile`: Fix, verify, and test the Go linter and its file index.
- `README.md`: methodfilecheck
- `RELEASE_NOTES.md`: Pending methodfilecheck release notes
- `check.go`: Checks that Go methods are grouped with their owning type.
- `check_test.go`: Tests for method placement checks.
- `cmd/methodfilecheck/main.go`: methodfilecheck CLI: package patterns, -fix reordering, violation report on stderr
- `cmd/methodfilecheck/main_test.go`: Command-line behavior tests for methodfilecheck.
- `fix.go`: Automatic fixes for misplaced Go methods.
- `fix_test.go`: Tests for automatic method placement fixes.
- `list_test.go`: Tests for Go package discovery.
- `methodfilecheck.go`: Checker entry point: package listing, syntax and type checks, violation reporting
- `plugin.go`: This file provides methodfilecheck as a golangci-lint module plugin. Point
- `plugin_test.go`: Tests for golangci-lint plugin registration.
- `pyproject.toml`: Locked Python development tools and repository script checks.
- `scripts/check-staged.sh`: Checks that the staged snapshot has a current file index.
- `scripts/install-git-hooks.sh`: Configures this checkout to run the repository's versioned Git hooks.
- `scripts/lint_binaries.py`: Lint git-tracked files for unexpected binary data and executable files.
- `scripts/update_agents_file_index.py`: AGENTS_INDEX.md generation, first-line topic validation
